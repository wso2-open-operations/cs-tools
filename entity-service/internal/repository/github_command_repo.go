// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The outbound half of the product discussion write-back (migration 0312_product_discussions.sql): portal
// actions queued for GitHub in github_command, and what the worker records about
// each attempt. Identity: the methods that serve a portal request (Insert*, Get,
// ListForWorkItem, Retry) run under the caller's identity; the worker's (ClaimDue,
// Mark*, Reschedule, LinkForCommand, SetBoardItemID) run
// under the system identity, as the GitHub sync does. Nothing here changes
// github_issue_link's stored state except board_item_id.

// Command kinds, statuses and the pending limits of github_command.
const (
	CommandAddComment     = "ADD_COMMENT"
	CommandSetBoardStatus = "SET_BOARD_STATUS"
	CommandSetState       = "SET_STATE"

	CommandPending   = "PENDING"
	CommandFailed    = "FAILED"
	CommandCancelled = "CANCELLED"

	commandLease = 5 * time.Minute
	// commandOrderingGrace bounds how long an older command holds the younger ones of its
	// discussion back (see ClaimDue).
	commandOrderingGrace = 15 * time.Minute
	commandRecentOthers  = 10
	commandMaxErrorChars = 300
	pendingKindIndexName = "github_command_one_pending_per_kind_key"
	// commentIDIndexName is the unique index that lets one GitHub comment id belong to
	// one command.
	commentIDIndexName = "uq_github_command_github_comment_id"

	// cancelledCommentShownFor is how long a cancelled portal comment stays in the
	// detail's pendingComments.
	cancelledCommentShownFor = 7 * 24 * time.Hour
)

var (
	// ErrCommandPending means the work item already has an open (PENDING) move or
	// close command; the new one was not written.
	ErrCommandPending = errors.New("github command: a pending command of this kind exists")
	// ErrIdempotencyKeyReused means the Idempotency-Key was already used on the work
	// item for another kind of command.
	ErrIdempotencyKeyReused = errors.New("github command: the idempotency key was used for another request")
	// ErrCommandNotFound means no command with that id on that work item.
	ErrCommandNotFound = errors.New("github command: not found")
	// ErrCommandNotFailed means Retry was asked for a command that is not FAILED.
	ErrCommandNotFailed = errors.New("github command: not failed")
	// ErrGitHubCommentRecorded means another command already carries the GitHub comment
	// id a delivery tried to record (unique violation on github_comment_id); nothing was
	// written.
	ErrGitHubCommentRecorded = errors.New("github command: the github comment id is recorded on another command")
)

// GitHubCommand is one github_command row.
type GitHubCommand struct {
	ID, WorkItemID, Kind, Status string
	Payload                      json.RawMessage
	// GitHubCommentID is the GitHub id of the posted comment (ADD_COMMENT, once
	// DELIVERED); nil before.
	GitHubCommentID *int64
	Attempts        int
	// DeliveryAttempted is set before the first call to the engineering entity and
	// never reset: the action may already be on GitHub.
	DeliveryAttempted    bool
	NextAttemptOn        time.Time
	LastError            *string
	GitHubStatus         *int
	IdempotencyKey       *string
	RequestedBy          string
	CreatedOn, UpdatedOn time.Time
	DeliveredOn          *time.Time
	WindowStartedOn      time.Time
	// Expected is what the command expected to find on GitHub when it was queued (a move,
	// close or re-open: {"githubState", "boardStatusRaw"}); nil for older rows and for
	// ADD_COMMENT.
	Expected json.RawMessage
}

// NewGitHubCommand is a command to queue.
type NewGitHubCommand struct {
	WorkItemID string
	Kind       string
	// Payload is the JSON document stored as-is (see the 0312 column comment).
	Payload        json.RawMessage
	IdempotencyKey string // "" for none
	RequestedBy    string
	// Expected is stored in the expected column; empty stores SQL NULL.
	Expected json.RawMessage
}

// PortalCommentInput is a comment written in the portal and queued for GitHub. Only
// the command is stored: no comment row.
type PortalCommentInput struct {
	WorkItemID string
	// Text is the user's own text, without the attribution line (the payload text).
	Text string
	// GitHubBody is the exact text sent to GitHub (the payload body).
	GitHubBody     string
	IdempotencyKey string
	RequestedBy    string
}

// ReopenInput is a re-open with its reason, queued together.
type ReopenInput struct {
	WorkItemID string
	// Text is the reason comment without the attribution line; GitHubBody is the
	// exact text sent to GitHub.
	Text, GitHubBody string
	// StatePayload is the SET_STATE command's payload; StateExpected its expected column.
	StatePayload   json.RawMessage
	StateExpected  json.RawMessage
	IdempotencyKey string
	RequestedBy    string
}

// SetStatePayloadState returns the lowercase "state" of a SET_STATE payload. An empty or
// unparseable payload, or one with no state, is "closed": rows written before
// re-open existed always meant close.
func SetStatePayloadState(payload []byte) string {
	var p struct {
		State string `json:"state"`
	}
	if len(payload) == 0 || json.Unmarshal(payload, &p) != nil {
		return "closed"
	}
	if st := strings.ToLower(strings.TrimSpace(p.State)); st != "" {
		return st
	}
	return "closed"
}

// PortalCommentResult is what InsertPortalComment wrote (or found).
type PortalCommentResult struct {
	Command GitHubCommand
	// Existed is true when the Idempotency-Key matched an earlier request: nothing
	// new was written.
	Existed bool
}

// CommandLink is what the worker needs of a product discussion's GitHub link.
type CommandLink struct {
	WorkItemID, Owner, Repository string
	IssueNumber                   int
	NodeID, BoardItemID           *string
	BoardStatus                   *string
	// BoardStatusRaw is the board column name as GitHub last reported it to the link.
	BoardStatusRaw         *string
	GitHubState, LinkState string
	// Org is the organisation the engineering entity is called with: the link's
	// owner, the one the webhook branch requires a board event to name.
	Org string
	// BoardProjectNumber is the product's tracking board: a board_project_number of
	// a product_repo_mapping row for the link's repository (as the webhook branch's
	// IsTrackingBoard reads it). When several rows differ, the link's own last known
	// board wins, then active mappings, then the lowest number. nil: none mapped.
	BoardProjectNumber *int
}

// GitHubCommandRepository is the queue the write-back worker drains.
type GitHubCommandRepository interface {
	// InsertCommand queues a command under the caller's identity in its own
	// transaction. existed is true when the Idempotency-Key matched (the first row
	// is returned). ErrCommandPending for a second open move/close.
	InsertCommand(ctx context.Context, in NewGitHubCommand) (cmd GitHubCommand, existed bool, err error)
	// InsertPortalComment writes the ADD_COMMENT command (payload body and text) and
	// nothing else.
	InsertPortalComment(ctx context.Context, in PortalCommentInput) (PortalCommentResult, error)
	// InsertReopen queues a re-open in one transaction: the SET_STATE command (payload
	// StatePayload, keyed by IdempotencyKey) and the reason as a portal comment with its
	// ADD_COMMENT command (no key of its own); no comment row is written. existed: the key matched an earlier
	// SET_STATE command; nothing new is written. ErrCommandPending when a close or
	// re-open is already pending (nothing is written).
	InsertReopen(ctx context.Context, in ReopenInput) (GitHubCommand, bool, error)

	// ClaimDue takes up to limit due PENDING commands, at most one per discussion, and
	// leases them for 5 minutes (leased_until, next_attempt_on). A command is claimable only
	// while no older command of its discussion is PENDING and fresh (never attempted and
	// due, or its window began less than 15 minutes ago) and no other command of it is leased, so
	// a discussion's commands are delivered one at a time, in order, and a long failure
	// does not freeze it. Claiming a never-attempted command starts its 24 h window.
	ClaimDue(ctx context.Context, limit int) ([]GitHubCommand, error)
	// MarkDelivered, MarkFailed, MarkCancelled and Reschedule record an attempt's
	// outcome. They act on PENDING rows only (a command cancelled or retried
	// meanwhile is left alone). reason is cut to 300 characters; attempts is the
	// number of calls made so far. githubStatus is X-GitHub-Status, else the
	// engineering entity's status (nil: no answer).
	// MarkDelivered also stamps github_issue_link.content_changed_on in the same
	// transaction, after locking the link row (the webhook paths' order: link, then command).
	// Each of them logs a WARN with the command id when it changed no row, and clears leased_until. MarkCommentDelivered is MarkDelivered for an ADD_COMMENT: one
	// update sets DELIVERED and github_comment_id and removes body and text from the
	// payload.
	MarkDelivered(ctx context.Context, id string, attempts int, githubStatus *int) error
	// updated is false when the command was no longer PENDING (cancelled, retried or
	// adopted by an echo meanwhile): nothing was written. ErrGitHubCommentRecorded: another
	// command already carries githubCommentID; nothing was written.
	MarkCommentDelivered(ctx context.Context, id string, attempts int, githubCommentID int64) (updated bool, err error)
	MarkFailed(ctx context.Context, id string, attempts int, reason string, githubStatus *int) error
	MarkCancelled(ctx context.Context, id string, reason string) error
	Reschedule(ctx context.Context, id string, attempts int, next time.Time, reason string, githubStatus *int) error
	// BeginAttempt records, before the first call of a run, that the action may now
	// be on GitHub (delivery_attempted, never reset) and the attempt number, and
	// renews the lease for a full 5 minutes. ok is false (nothing written) when the
	// command is no longer PENDING, its claim lease has already run out, or the lease
	// is no longer the one the caller was given by ClaimDue (claimedLease: another
	// worker re-claimed the command): the run must then not call out.
	BeginAttempt(ctx context.Context, id string, attempts int, claimedLease time.Time) (ok bool, err error)
	// Retry puts a FAILED command of the work item back to PENDING (attempts 0,
	// due now, a fresh 24 h window; a CANCELLED reason comment that depends on it, see InsertReopen, is queued again too). The command keeps its original creation time, so
	// once PENDING again it is fresh (never attempted) and holds the younger pending commands
	// of its discussion back until it is attempted for 15 minutes, is delivered, fails or is
	// cancelled; it is not claimed while another command of the discussion is leased. ErrCommandNotFound, ErrCommandNotFailed,
	// ErrCommandPending (another open command of the kind).
	Retry(ctx context.Context, workItemID, id string) (GitHubCommand, error)

	// Get returns (nil, nil) for an unknown id.
	Get(ctx context.Context, id string) (*GitHubCommand, error)
	// ListForWorkItem returns every PENDING and FAILED command plus the 10 newest
	// others, newest first.
	ListForWorkItem(ctx context.Context, workItemID string) ([]GitHubCommand, error)

	// FindCommandByKey returns the command an Idempotency-Key was used for on the
	// work item, nil when none.
	FindCommandByKey(ctx context.Context, workItemID, key string) (*GitHubCommand, error)
	// CommandCommentRecorded reports whether some command already has this GitHub
	// comment id (the posted-comment lookup must not claim a comment twice).
	CommandCommentRecorded(ctx context.Context, githubCommentID int64) (bool, error)
	// UserDisplayName is the portal's name for the person with this email: the
	// user's name, else first and last name; "" when unknown.
	UserDisplayName(ctx context.Context, email string) (string, error)

	// LinkForCommand reads the link fields the worker needs; ErrProductDiscussionLinkNotFound.
	LinkForCommand(ctx context.Context, workItemID string) (*CommandLink, error)
	// SetBoardItemID stores the board item id found for the issue (that column
	// only), under the link lock the webhook paths take.
	SetBoardItemID(ctx context.Context, workItemID, itemID string) error
}

type githubCommandRepo struct{ db *Scoped }

// NewGitHubCommandRepository returns the Postgres implementation.
func NewGitHubCommandRepository(db *Scoped) GitHubCommandRepository {
	return &githubCommandRepo{db: db}
}

const githubCommandColumns = `id::TEXT, work_item_id::TEXT, kind, status, payload, github_comment_id, attempts, delivery_attempted, next_attempt_on,
		last_error, github_status, idempotency_key, requested_by, created_on, updated_on, delivered_on, window_started_on, expected`

func scanGitHubCommand(row pgx.Row) (GitHubCommand, error) {
	var c GitHubCommand
	err := row.Scan(&c.ID, &c.WorkItemID, &c.Kind, &c.Status, &c.Payload, &c.GitHubCommentID, &c.Attempts, &c.DeliveryAttempted, &c.NextAttemptOn,
		&c.LastError, &c.GitHubStatus, &c.IdempotencyKey, &c.RequestedBy, &c.CreatedOn, &c.UpdatedOn, &c.DeliveredOn, &c.WindowStartedOn, &c.Expected)
	return c, err
}

func isUniqueOn(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}

// lockIdempotencyKey serialises two requests with the same key on one item, so the
// second sees the first's row.
func lockIdempotencyKey(ctx context.Context, tx pgx.Tx, workItemID, key string) error {
	if key == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "github_command:"+workItemID+":"+key); err != nil {
		return fmt.Errorf("github command: lock idempotency key: %w", err)
	}
	return nil
}

func commandByKey(ctx context.Context, tx pgx.Tx, workItemID, key string) (*GitHubCommand, error) {
	if key == "" {
		return nil, nil
	}
	c, err := scanGitHubCommand(tx.QueryRow(ctx, `SELECT `+githubCommandColumns+` FROM github_command
		WHERE work_item_id = $1::uuid AND idempotency_key = $2`, workItemID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("github command: look up idempotency key: %w", err)
	}
	return &c, nil
}

// InsertGitHubCommandTx queues a command inside tx. The insert runs in a savepoint,
// so tx stays usable after ErrCommandPending. existed: see InsertCommand.
func InsertGitHubCommandTx(ctx context.Context, tx pgx.Tx, in NewGitHubCommand) (GitHubCommand, bool, error) {
	if err := lockIdempotencyKey(ctx, tx, in.WorkItemID, in.IdempotencyKey); err != nil {
		return GitHubCommand{}, false, err
	}
	if prev, err := commandByKey(ctx, tx, in.WorkItemID, in.IdempotencyKey); err != nil || prev != nil {
		if err != nil {
			return GitHubCommand{}, false, err
		}
		if prev.Kind != in.Kind {
			return GitHubCommand{}, false, ErrIdempotencyKeyReused
		}
		return *prev, true, nil
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return GitHubCommand{}, false, fmt.Errorf("github command: savepoint: %w", err)
	}
	c, err := scanGitHubCommand(sp.QueryRow(ctx, `
		INSERT INTO github_command (work_item_id, kind, payload, idempotency_key, requested_by, expected)
		VALUES ($1::uuid, $2, $3::jsonb, NULLIF($4, ''), $5, $6::jsonb)
		RETURNING `+githubCommandColumns, in.WorkItemID, in.Kind, []byte(in.Payload), in.IdempotencyKey, in.RequestedBy, expectedArg(in.Expected)))
	if err != nil {
		_ = sp.Rollback(ctx)
		if isUniqueOn(err, pendingKindIndexName) {
			return GitHubCommand{}, false, ErrCommandPending
		}
		return GitHubCommand{}, false, fmt.Errorf("github command: insert: %w", err)
	}
	if err := sp.Commit(ctx); err != nil {
		return GitHubCommand{}, false, fmt.Errorf("github command: release savepoint: %w", err)
	}
	return c, false, nil
}

// expectedArg is the expected column's value: SQL NULL (not JSON null) for none.
func expectedArg(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}

// InsertCommand implements GitHubCommandRepository.
func (r *githubCommandRepo) InsertCommand(ctx context.Context, in NewGitHubCommand) (GitHubCommand, bool, error) {
	var (
		c       GitHubCommand
		existed bool
	)
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		var err error
		c, existed, err = InsertGitHubCommandTx(ctx, tx, in)
		return err
	})
	if err != nil {
		return GitHubCommand{}, false, err
	}
	return c, existed, nil
}

// InsertPortalComment implements GitHubCommandRepository. The payload keeps the text
// sent to GitHub (body) and the user's own text (text) until the comment is delivered.
func (r *githubCommandRepo) InsertPortalComment(ctx context.Context, in PortalCommentInput) (PortalCommentResult, error) {
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (PortalCommentResult, error) {
		if err := lockIdempotencyKey(ctx, tx, in.WorkItemID, in.IdempotencyKey); err != nil {
			return PortalCommentResult{}, err
		}
		if prev, err := commandByKey(ctx, tx, in.WorkItemID, in.IdempotencyKey); err != nil {
			return PortalCommentResult{}, err
		} else if prev != nil {
			if prev.Kind != CommandAddComment {
				return PortalCommentResult{}, ErrIdempotencyKeyReused
			}
			return PortalCommentResult{Command: *prev, Existed: true}, nil
		}
		payload, err := portalCommentPayload(in.GitHubBody, in.Text)
		if err != nil {
			return PortalCommentResult{}, err
		}
		cmd, _, err := InsertGitHubCommandTx(ctx, tx, NewGitHubCommand{
			WorkItemID: in.WorkItemID, Kind: CommandAddComment, Payload: payload,
			IdempotencyKey: in.IdempotencyKey, RequestedBy: in.RequestedBy,
		})
		if err != nil {
			return PortalCommentResult{}, err
		}
		return PortalCommentResult{Command: cmd}, nil
	})
}

// portalCommentPayload is the ADD_COMMENT payload: the text sent to GitHub, the user's
// own text, and the hash of the body (it stays after the delivery removes body and
// text, so a second copy of the comment is still recognised as the portal's).
func portalCommentPayload(githubBody, text string) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"body": githubBody, "text": text, "bodySha256": commentBodyHash(githubBody)})
}

// reopenCommentPayload is portalCommentPayload plus "after": the id of the SET_STATE command
// (the re-open) the comment depends on. The delivery strips body and text only, so "after"
// stays on the row.
func reopenCommentPayload(githubBody, text, after string) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"body": githubBody, "text": text, "bodySha256": commentBodyHash(githubBody), "after": after})
}

// commentBodyHash is the hex SHA-256 of a comment body with CRLF read as LF, the
// line-ending rule the echo adoption compares bodies by.
func commentBodyHash(body string) string {
	sum := sha256.Sum256([]byte(strings.ReplaceAll(body, "\r\n", "\n")))
	return hex.EncodeToString(sum[:])
}

// PendingComment is the command as a pending comment of the detail and of the
// add-comment answer; nil for a command that is not an ADD_COMMENT or is DELIVERED
// (its content is on GitHub, not here).
func (c GitHubCommand) PendingComment() *domain.ProductDiscussionPendingComment {
	if c.Kind != CommandAddComment {
		return nil
	}
	switch c.Status {
	case CommandPending, CommandFailed, CommandCancelled:
	default:
		return nil
	}
	var p struct {
		Body string `json:"body"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(c.Payload, &p)
	text := p.Text
	if text == "" {
		// A row queued before the payload carried the user's own text.
		text = p.Body
	}
	return &domain.ProductDiscussionPendingComment{
		CommandID: c.ID, Body: text, Author: c.RequestedBy, CreatedOn: c.CreatedOn, Status: c.Status,
	}
}

// InsertReopen implements GitHubCommandRepository. The comment's payload names the state
// command ("after"): the worker posts the reason only once the re-open was delivered. The two commands are inserted in one
// transaction, state first: they share created_on (the transaction's start) and the
// state command's uuidv7 id is the smaller one (ids rise within a session), so the
// claim order (created_on, id) delivers the re-open before its reason comment.
func (r *githubCommandRepo) InsertReopen(ctx context.Context, in ReopenInput) (GitHubCommand, bool, error) {
	type result struct {
		cmd     GitHubCommand
		existed bool
	}
	res, err := InTxReturning(ctx, r.db, func(tx pgx.Tx) (result, error) {
		stateCmd, existed, err := InsertGitHubCommandTx(ctx, tx, NewGitHubCommand{
			WorkItemID: in.WorkItemID, Kind: CommandSetState, Payload: in.StatePayload,
			IdempotencyKey: in.IdempotencyKey, RequestedBy: in.RequestedBy, Expected: in.StateExpected,
		})
		if err != nil {
			return result{}, err
		}
		if existed {
			// A key already used by a close must never replay as a re-open.
			if SetStatePayloadState(stateCmd.Payload) != "open" {
				return result{}, ErrIdempotencyKeyReused
			}
			return result{cmd: stateCmd, existed: true}, nil
		}
		payload, err := reopenCommentPayload(in.GitHubBody, in.Text, stateCmd.ID)
		if err != nil {
			return result{}, err
		}
		if _, _, err := InsertGitHubCommandTx(ctx, tx, NewGitHubCommand{
			WorkItemID: in.WorkItemID, Kind: CommandAddComment, Payload: payload, RequestedBy: in.RequestedBy,
		}); err != nil {
			return result{}, err
		}
		return result{cmd: stateCmd}, nil
	})
	if err != nil {
		return GitHubCommand{}, false, err
	}
	return res.cmd, res.existed, nil
}

// claimableSQL is the claim condition of a command g ($2: the ordering grace in seconds).
// A command is claimable when it is PENDING and due, no older command of its discussion is
// still "fresh" (never attempted AND due, i.e. next in line, or its attempt window began less
// than the grace ago), and no OTHER command of the discussion is leased to a worker. A
// never-attempted command that is parked in the future (a re-open's reason comment waiting
// for its re-open is rescheduled with attempts = 0) does not hold the younger ones back.
const claimableSQL = `g.status = 'PENDING' AND g.next_attempt_on <= NOW()
	   AND NOT EXISTS (SELECT 1 FROM github_command o
	                    WHERE o.work_item_id = g.work_item_id AND o.status = 'PENDING'
	                      AND (o.created_on, o.id) < (g.created_on, g.id)
	                      AND ((o.attempts = 0 AND o.next_attempt_on <= NOW()) OR o.window_started_on > NOW() - make_interval(secs => $2::int)))
	   AND NOT EXISTS (SELECT 1 FROM github_command l
	                    WHERE l.work_item_id = g.work_item_id AND l.id <> g.id AND l.status = 'PENDING'
	                      AND l.leased_until > NOW())`

// ClaimDue implements GitHubCommandRepository. One discussion has at most one command in
// flight, delivered oldest first, and the claim is one transaction of three statements:
//
//	(a) pick the work items that have a claimable command (at most limit, oldest-due first);
//	(b) take a transaction-scoped advisory lock per picked work item (try-lock: an item whose
//	    lock another claim holds is skipped for this tick);
//	(c) claim the oldest claimable command of each locked work item.
//
// (c) is a separate statement because a READ COMMITTED statement reads the snapshot taken
// when it starts: a claim that committed (and released its lock) after (a) began would be
// invisible to its lease check. (c) starts after the locks are held, so it sees every claim
// committed before them, and a claim still running holds the lock and is skipped in (b).
// Ordering protects a discussion against short transient failures (a command in backoff
// holds the younger ones back) but a long failure must not freeze it: an older command only
// holds the younger ones back while it is fresh, i.e. has never been attempted or its
// attempt window began less than commandOrderingGrace ago; after that it keeps retrying on
// its own schedule without blocking. Claiming a never-attempted command starts its 24 h
// window (a command that waited behind another is not already old). The claim sets
// leased_until (cleared by every completion or reschedule) and moves next_attempt_on
// forward by the same lease, so a worker that dies mid-call leaves the row due again on its own.
func (r *githubCommandRepo) ClaimDue(ctx context.Context, limit int) ([]GitHubCommand, error) {
	ctx = WithSystemIdentity(ctx)
	grace := int(commandOrderingGrace.Seconds())
	var out []GitHubCommand
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		out = nil
		rows, err := tx.Query(ctx, `
			SELECT w.work_item_id::TEXT FROM (
				SELECT DISTINCT ON (g.work_item_id) g.work_item_id, g.next_attempt_on, g.id
				  FROM github_command g
				 WHERE `+claimableSQL+`
				 ORDER BY g.work_item_id, g.created_on, g.id
			) w
			ORDER BY w.next_attempt_on, w.id
			LIMIT $1`, limit, grace)
		if err != nil {
			return fmt.Errorf("github command: claim candidates: %w", err)
		}
		var items []string
		for rows.Next() {
			var wi string
			if err := rows.Scan(&wi); err != nil {
				rows.Close()
				return fmt.Errorf("github command: scan candidate: %w", err)
			}
			items = append(items, wi)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("github command: claim candidates: %w", err)
		}
		if len(items) == 0 {
			return nil
		}
		// The call is in the projection, so it runs exactly once per item.
		lrows, err := tx.Query(ctx, `
			SELECT w::TEXT, pg_try_advisory_xact_lock(hashtextextended('github-command:' || w::TEXT, 0))
			  FROM unnest($1::uuid[]) AS w`, items)
		if err != nil {
			return fmt.Errorf("github command: claim lock: %w", err)
		}
		var locked []string
		for lrows.Next() {
			var wi string
			var ok bool
			if err := lrows.Scan(&wi, &ok); err != nil {
				lrows.Close()
				return fmt.Errorf("github command: scan lock: %w", err)
			}
			if ok {
				locked = append(locked, wi)
			}
		}
		lrows.Close()
		if err := lrows.Err(); err != nil {
			return fmt.Errorf("github command: claim lock: %w", err)
		}
		if len(locked) == 0 {
			return nil
		}
		crows, err := tx.Query(ctx, `
			WITH pick AS (
				SELECT DISTINCT ON (g.work_item_id) g.id
				  FROM github_command g
				 WHERE g.work_item_id = ANY($3::uuid[]) AND `+claimableSQL+`
				 ORDER BY g.work_item_id, g.created_on, g.id
			), due AS (
				SELECT g.id FROM github_command g JOIN pick ON pick.id = g.id
				 WHERE g.status = 'PENDING' AND g.next_attempt_on <= NOW()
				 ORDER BY g.next_attempt_on, g.id
				 FOR UPDATE OF g SKIP LOCKED
			)
			UPDATE github_command g
			   SET next_attempt_on = NOW() + make_interval(secs => $1::int),
			       leased_until = NOW() + make_interval(secs => $1::int),
			       window_started_on = CASE WHEN g.attempts = 0 THEN NOW() ELSE g.window_started_on END
			  FROM due
			 WHERE g.id = due.id
			RETURNING g.id::TEXT, g.work_item_id::TEXT, g.kind, g.status, g.payload, g.github_comment_id, g.attempts, g.delivery_attempted, g.next_attempt_on,
			          g.last_error, g.github_status, g.idempotency_key, g.requested_by, g.created_on, g.updated_on, g.delivered_on, g.window_started_on, g.expected`,
			int(commandLease.Seconds()), grace, locked)
		if err != nil {
			return fmt.Errorf("github command: claim due: %w", err)
		}
		defer crows.Close()
		for crows.Next() {
			c, err := scanGitHubCommand(crows)
			if err != nil {
				return fmt.Errorf("github command: scan claimed: %w", err)
			}
			out = append(out, c)
		}
		return crows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// MarkDelivered implements GitHubCommandRepository. An ADD_COMMENT is never completed
// here: its delivery always records the GitHub comment id (MarkCommentDelivered).
func (r *githubCommandRepo) MarkDelivered(ctx context.Context, id string, attempts int, githubStatus *int) error {
	updated, err := r.markDelivered(ctx, id, attempts, githubStatus, nil)
	if err == nil && !updated {
		slog.WarnContext(ctx, "git internals: a delivered command was no longer pending (or is a comment without an id); nothing was recorded", "command", id)
	}
	return err
}

// MarkCommentDelivered implements GitHubCommandRepository.
func (r *githubCommandRepo) MarkCommentDelivered(ctx context.Context, id string, attempts int, githubCommentID int64) (bool, error) {
	return r.markDelivered(ctx, id, attempts, nil, &githubCommentID)
}

// markDelivered completes a PENDING command in one update (an ADD_COMMENT gets its
// github_comment_id and loses body and text) and stamps the link's content_changed_on
// in the same transaction. The link row is locked first, as the webhook paths do (link,
// then command): the opposite order deadlocks against an echo adoption of the same command.
// ErrGitHubCommentRecorded when another command already carries githubCommentID.
func (r *githubCommandRepo) markDelivered(ctx context.Context, id string, attempts int, githubStatus *int, githubCommentID *int64) (bool, error) {
	ctx = WithSystemIdentity(ctx)
	updated := false
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		if err := lockLinkOfCommand(ctx, tx, id); err != nil {
			return err
		}
		var workItemID string
		err := tx.QueryRow(ctx, `
			UPDATE github_command
			   SET status = 'DELIVERED', delivered_on = NOW(), updated_on = NOW(), attempts = $2, last_error = NULL, github_status = $3, leased_until = NULL,
			       github_comment_id = COALESCE($4, github_comment_id),
			       payload = CASE WHEN kind = 'ADD_COMMENT' THEN payload - 'body' - 'text' ELSE payload END
			 WHERE id = $1::uuid AND status = 'PENDING'
			   AND (kind <> 'ADD_COMMENT' OR $4::bigint IS NOT NULL)
			RETURNING work_item_id::TEXT`, id, attempts, githubStatus, githubCommentID).Scan(&workItemID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if isUniqueOn(err, commentIDIndexName) {
			return ErrGitHubCommentRecorded
		}
		if err != nil {
			return err
		}
		updated = true
		return markContentChangedInTx(ctx, tx, workItemID)
	})
	if errors.Is(err, ErrGitHubCommentRecorded) {
		return false, err
	}
	if err != nil {
		return false, fmt.Errorf("github command: mark delivered %s: %w", id, err)
	}
	return updated, nil
}

// lockLinkOfCommand locks the github_issue_link row of a command's work item (nothing
// when the command or the link is gone), the first lock of every worker transaction that
// touches both the command and the link.
func lockLinkOfCommand(ctx context.Context, tx pgx.Tx, commandID string) error {
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM github_issue_link
		 WHERE work_item_id = (SELECT work_item_id FROM github_command WHERE id = $1::uuid) FOR UPDATE`, commandID); err != nil {
		return fmt.Errorf("github command: lock link of command %s: %w", commandID, err)
	}
	return nil
}

// MarkFailed implements GitHubCommandRepository. A single-row update of the command: it
// takes no link lock and holds no lock while it waits for one, so it cannot deadlock.
func (r *githubCommandRepo) MarkFailed(ctx context.Context, id string, attempts int, reason string, githubStatus *int) error {
	ctx = WithSystemIdentity(ctx)
	tag, err := r.db.Exec(ctx, `
		UPDATE github_command
		   SET status = 'FAILED', updated_on = NOW(), attempts = $2, last_error = $3, github_status = $4, leased_until = NULL
		 WHERE id = $1::uuid AND status = 'PENDING'`, id, attempts, truncateColumn(reason, commandMaxErrorChars), githubStatus)
	if err != nil {
		return fmt.Errorf("github command: mark failed %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		slog.WarnContext(ctx, "git internals: a failed command was no longer pending; nothing was recorded", "command", id)
	}
	return nil
}

// MarkCancelled implements GitHubCommandRepository.
func (r *githubCommandRepo) MarkCancelled(ctx context.Context, id string, reason string) error {
	ctx = WithSystemIdentity(ctx)
	tag, err := r.db.Exec(ctx, `
		UPDATE github_command
		   SET status = 'CANCELLED', updated_on = NOW(), last_error = $2, leased_until = NULL
		 WHERE id = $1::uuid AND status = 'PENDING'`, id, truncateColumn(reason, commandMaxErrorChars))
	if err != nil {
		return fmt.Errorf("github command: mark cancelled %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		slog.WarnContext(ctx, "git internals: a cancelled command was no longer pending; nothing was recorded", "command", id)
	}
	return nil
}

// Reschedule implements GitHubCommandRepository.
func (r *githubCommandRepo) Reschedule(ctx context.Context, id string, attempts int, next time.Time, reason string, githubStatus *int) error {
	ctx = WithSystemIdentity(ctx)
	tag, err := r.db.Exec(ctx, `
		UPDATE github_command
		   SET attempts = $2, next_attempt_on = $3, last_error = NULLIF($4, ''), github_status = $5, updated_on = NOW(), leased_until = NULL
		 WHERE id = $1::uuid AND status = 'PENDING'`, id, attempts, next, truncateColumn(reason, commandMaxErrorChars), githubStatus)
	if err != nil {
		return fmt.Errorf("github command: reschedule %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		slog.WarnContext(ctx, "git internals: a rescheduled command was no longer pending; nothing was recorded", "command", id)
	}
	return nil
}

// BeginAttempt implements GitHubCommandRepository.
func (r *githubCommandRepo) BeginAttempt(ctx context.Context, id string, attempts int, claimedLease time.Time) (bool, error) {
	ctx = WithSystemIdentity(ctx)
	// Only while the claim's lease is still running and is the one ClaimDue returned to
	// this caller: past it, another worker may have claimed the row, and a re-claim writes
	// a different NOW()-based lease value, so a stale claimant is refused.
	tag, err := r.db.Exec(ctx, `
		UPDATE github_command
		   SET attempts = $2, delivery_attempted = TRUE, updated_on = NOW(),
		       next_attempt_on = NOW() + make_interval(secs => $3::int),
		       leased_until = NOW() + make_interval(secs => $3::int)
		 WHERE id = $1::uuid AND status = 'PENDING' AND next_attempt_on > NOW()
		   AND next_attempt_on = $4::timestamptz`, id, attempts, int(commandLease.Seconds()), claimedLease)
	if err != nil {
		return false, fmt.Errorf("github command: begin attempt %s: %w", id, err)
	}
	return tag.RowsAffected() == 1, nil
}

// Retry implements GitHubCommandRepository. last_error stays until the next attempt.
func (r *githubCommandRepo) Retry(ctx context.Context, workItemID, id string) (GitHubCommand, error) {
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (GitHubCommand, error) {
		sp, err := tx.Begin(ctx)
		if err != nil {
			return GitHubCommand{}, fmt.Errorf("github command: savepoint: %w", err)
		}
		c, err := scanGitHubCommand(sp.QueryRow(ctx, `
			UPDATE github_command
			   SET status = 'PENDING', attempts = 0, next_attempt_on = NOW(), window_started_on = NOW(), updated_on = NOW()
			 WHERE id = $1::uuid AND work_item_id = $2::uuid AND status = 'FAILED'
			RETURNING `+githubCommandColumns, id, workItemID))
		if err == nil {
			if err := sp.Commit(ctx); err != nil {
				return GitHubCommand{}, err
			}
			// A re-open's reason comment cancelled because the re-open failed is queued again
			// (fresh window, no attempts), so the note follows the re-open once it succeeds.
			if _, err := tx.Exec(ctx, `
				UPDATE github_command
				   SET status = 'PENDING', attempts = 0, next_attempt_on = NOW(), window_started_on = NOW(), updated_on = NOW(), last_error = NULL, leased_until = NULL
				 WHERE work_item_id = $2::uuid AND kind = 'ADD_COMMENT' AND status = 'CANCELLED' AND payload->>'after' = $1`, id, workItemID); err != nil {
				return GitHubCommand{}, fmt.Errorf("github command: revive the comment of retried command %s: %w", id, err)
			}
			return c, nil
		}
		_ = sp.Rollback(ctx)
		if isUniqueOn(err, pendingKindIndexName) {
			return GitHubCommand{}, ErrCommandPending
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return GitHubCommand{}, fmt.Errorf("github command: retry %s: %w", id, err)
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM github_command WHERE id = $1::uuid AND work_item_id = $2::uuid)`, id, workItemID).Scan(&exists); err != nil {
			return GitHubCommand{}, fmt.Errorf("github command: retry %s: %w", id, err)
		}
		if !exists {
			return GitHubCommand{}, ErrCommandNotFound
		}
		return GitHubCommand{}, ErrCommandNotFailed
	})
}

// Get implements GitHubCommandRepository.
func (r *githubCommandRepo) Get(ctx context.Context, id string) (*GitHubCommand, error) {
	c, err := scanGitHubCommand(r.db.QueryRow(ctx, `SELECT `+githubCommandColumns+` FROM github_command WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("github command: get %s: %w", id, err)
	}
	return &c, nil
}

// ListForWorkItem implements GitHubCommandRepository.
func (r *githubCommandRepo) ListForWorkItem(ctx context.Context, workItemID string) ([]GitHubCommand, error) {
	return listGitHubCommands(ctx, r.db, workItemID)
}

func listGitHubCommands(ctx context.Context, db *Scoped, workItemID string) ([]GitHubCommand, error) {
	rows, err := db.Query(ctx, `
		(SELECT `+githubCommandColumns+` FROM github_command
		  WHERE work_item_id = $1::uuid AND status IN ('PENDING', 'FAILED'))
		UNION ALL
		(SELECT `+githubCommandColumns+` FROM github_command
		  WHERE work_item_id = $1::uuid AND status NOT IN ('PENDING', 'FAILED')
		  ORDER BY created_on DESC, id DESC LIMIT $2)
		ORDER BY created_on DESC, id DESC`, workItemID, commandRecentOthers)
	if err != nil {
		return nil, fmt.Errorf("github command: list for work item: %w", err)
	}
	defer rows.Close()
	out := []GitHubCommand{}
	for rows.Next() {
		c, err := scanGitHubCommand(rows)
		if err != nil {
			return nil, fmt.Errorf("github command: scan: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Domain is the command as the routes show it.
func (c GitHubCommand) Domain() domain.GitHubCommand {
	out := domain.GitHubCommand{
		ID: c.ID, Kind: c.Kind, Status: c.Status, Attempts: c.Attempts, LastError: c.LastError,
		RequestedBy: c.RequestedBy, CreatedOn: c.CreatedOn, DeliveredOn: c.DeliveredOn, GitHubCommentID: c.GitHubCommentID,
	}
	if c.Status == CommandPending {
		next := c.NextAttemptOn
		out.NextAttemptOn = &next
	}
	if c.Kind == CommandSetBoardStatus {
		var p struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(c.Payload, &p) == nil && p.Status != "" {
			out.TargetStatus = &p.Status
		}
	}
	if c.Kind == CommandSetState {
		st := "CLOSED"
		if SetStatePayloadState(c.Payload) == "open" {
			st = "OPEN"
		}
		out.TargetState = &st
	}
	return out
}

// FindCommandByKey implements GitHubCommandRepository.
func (r *githubCommandRepo) FindCommandByKey(ctx context.Context, workItemID, key string) (*GitHubCommand, error) {
	if key == "" {
		return nil, nil
	}
	c, err := scanGitHubCommand(r.db.QueryRow(ctx, `SELECT `+githubCommandColumns+` FROM github_command
		WHERE work_item_id = $1::uuid AND idempotency_key = $2`, workItemID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("github command: find by key: %w", err)
	}
	return &c, nil
}

// CommandCommentRecorded implements GitHubCommandRepository.
func (r *githubCommandRepo) CommandCommentRecorded(ctx context.Context, githubCommentID int64) (bool, error) {
	ctx = WithSystemIdentity(ctx)
	var ok bool
	if err := r.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM github_command WHERE github_comment_id = $1)`, githubCommentID).Scan(&ok); err != nil {
		return false, fmt.Errorf("github command: check github comment id: %w", err)
	}
	return ok, nil
}

// UserDisplayName implements GitHubCommandRepository.
func (r *githubCommandRepo) UserDisplayName(ctx context.Context, email string) (string, error) {
	ctx = WithSystemIdentity(ctx)
	var name *string
	err := r.db.QueryRow(ctx, `
		SELECT COALESCE(NULLIF(btrim(name), ''), NULLIF(btrim(concat_ws(' ', first_name, last_name)), ''))
		  FROM "user" WHERE lower(email) = lower($1)
		 ORDER BY is_active DESC NULLS LAST, created_on DESC, id LIMIT 1`, email).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && name == nil) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("github command: read user name: %w", err)
	}
	return *name, nil
}

// PortalCommandEchoByID reports whether some github_command of workItemID already
// carries githubCommentID: the comment is the portal's own, posted by the worker.
func PortalCommandEchoByID(ctx context.Context, tx pgx.Tx, workItemID string, githubCommentID int64) (bool, error) {
	var ok bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM github_command WHERE work_item_id = $1::uuid AND github_comment_id = $2)`,
		workItemID, githubCommentID).Scan(&ok); err != nil {
		return false, fmt.Errorf("github command: look up comment echo: %w", err)
	}
	return ok, nil
}

// PortalCommandEchoByBodyHash reports whether the SHA-256 of body (CRLF read as LF)
// equals the bodySha256 of any ADD_COMMENT command of workItemID, whatever its status:
// a second copy of a portal comment (a retry posted it twice) is the portal's own too.
// It changes nothing.
func PortalCommandEchoByBodyHash(ctx context.Context, tx pgx.Tx, workItemID, body string) (bool, error) {
	var ok bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM github_command
		                WHERE work_item_id = $1::uuid AND kind = 'ADD_COMMENT' AND payload->>'bodySha256' = $2)`,
		workItemID, commentBodyHash(body)).Scan(&ok); err != nil {
		return false, fmt.Errorf("github command: look up comment echo by hash: %w", err)
	}
	return ok, nil
}

// AdoptPendingPortalCommand records a GitHub comment that echoes a portal comment
// (contract section 5): the oldest ADD_COMMENT command of workItemID that is
// PENDING (a PENDING command wins over a FAILED one of the same text: it is the one that
// posted; a FAILED one is adopted only when no PENDING one matches, since GitHub has the
// comment and a retry would post it twice) and
// whose payload body equals body (line endings compared as LF) is marked
// DELIVERED, gets githubCommentID and loses body and text from its payload, and the
// link's content_changed_on is stamped. It reports whether a command was adopted.
// It waits for a row a worker is updating, then (the row no longer pending)
// matches nothing.
func AdoptPendingPortalCommand(ctx context.Context, tx pgx.Tx, workItemID, body string, githubCommentID int64) (bool, error) {
	// A stored payload never holds a NUL, and the database refuses one as text: such a
	// body cannot be a portal comment's echo.
	if strings.ContainsRune(body, 0) {
		return false, nil
	}
	// A savepoint: a unique violation (another command already carries this comment id)
	// must not abort the caller's transaction.
	sp, err := tx.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("github command: adopt savepoint: %w", err)
	}
	var adoptedWorkItem string
	err = sp.QueryRow(ctx, `
		UPDATE github_command
		   SET status = 'DELIVERED', github_comment_id = $3, delivered_on = NOW(), updated_on = NOW(), last_error = NULL, leased_until = NULL,
		       payload = payload - 'body' - 'text'
		 WHERE id = (SELECT g.id
		               FROM github_command g
		              WHERE g.work_item_id = $1::uuid AND g.kind = 'ADD_COMMENT' AND g.status IN ('PENDING', 'FAILED')
		                AND replace(g.payload->>'body', E'\r\n', E'\n') = replace($2::text, E'\r\n', E'\n')
		              ORDER BY (g.status <> 'PENDING'), g.created_on, g.id
		              LIMIT 1
		                FOR UPDATE)
		   AND status IN ('PENDING', 'FAILED')
		RETURNING work_item_id::TEXT`, workItemID, body, githubCommentID).Scan(&adoptedWorkItem)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, sp.Commit(ctx)
	}
	if isUniqueOn(err, commentIDIndexName) {
		_ = sp.Rollback(ctx)
		// Not an adoptable echo: the comment already belongs to another command.
		slog.WarnContext(ctx, "git internals: a comment echo was not adopted, its id is recorded on another command",
			"workItem", workItemID, "githubCommentId", githubCommentID)
		return false, nil
	}
	if err != nil {
		_ = sp.Rollback(ctx)
		return false, fmt.Errorf("github command: adopt portal command: %w", err)
	}
	if err := sp.Commit(ctx); err != nil {
		return false, fmt.Errorf("github command: adopt release savepoint: %w", err)
	}
	if err := markContentChangedInTx(ctx, tx, adoptedWorkItem); err != nil {
		return false, err
	}
	return true, nil
}

// LinkForCommand implements GitHubCommandRepository.
func (r *githubCommandRepo) LinkForCommand(ctx context.Context, workItemID string) (*CommandLink, error) {
	ctx = WithSystemIdentity(ctx)
	var l CommandLink
	err := r.db.QueryRow(ctx, `
		SELECT l.work_item_id::TEXT, l.owner, l.repository, l.issue_number, l.node_id, l.board_item_id, l.board_status,
		       l.board_status_raw, l.github_state, l.link_state,
		       (SELECT m.board_project_number FROM product_repo_mapping m
		         WHERE lower(btrim(m.owner)) = lower(btrim(l.owner)) AND lower(btrim(m.repository)) = lower(btrim(l.repository))
		           AND m.board_project_number IS NOT NULL
		         ORDER BY (m.board_project_number = l.board_project_number) DESC NULLS LAST, m.is_active DESC, m.board_project_number
		         LIMIT 1)
		  FROM github_issue_link l
		  JOIN work_item wi ON wi.id = l.work_item_id AND wi.type = 'PRODUCT_DISCUSSION'
		 WHERE l.work_item_id = $1::uuid`, workItemID).
		Scan(&l.WorkItemID, &l.Owner, &l.Repository, &l.IssueNumber, &l.NodeID, &l.BoardItemID, &l.BoardStatus,
			&l.BoardStatusRaw, &l.GitHubState, &l.LinkState, &l.BoardProjectNumber)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrProductDiscussionLinkNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("github command: read link: %w", err)
	}
	l.Org = l.Owner
	return &l, nil
}

// SetBoardItemID implements GitHubCommandRepository.
func (r *githubCommandRepo) SetBoardItemID(ctx context.Context, workItemID, itemID string) error {
	ctx = WithSystemIdentity(ctx)
	return r.db.InTx(ctx, func(tx pgx.Tx) error {
		if _, _, _, _, err := lockLink(ctx, tx, workItemID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE github_issue_link SET board_item_id = $2 WHERE work_item_id = $1::uuid`, workItemID, itemID); err != nil {
			return fmt.Errorf("github command: set board item id: %w", err)
		}
		return nil
	})
}

// CommentBodyHash is the bodySha256 an ADD_COMMENT payload stores for a GitHub body
// (see commentBodyHash); the write service compares a replayed comment with it.
func CommentBodyHash(body string) string { return commentBodyHash(body) }
