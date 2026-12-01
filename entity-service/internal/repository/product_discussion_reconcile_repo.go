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
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Reconciliation and backfill of product discussions (git internals): the database
// half of POST /product-work-items/reconcile and /backfill. They reuse the
// inbound webhook branch's building blocks (InsertStatusEvent,
// ResolveBoardStatus, lockLink, insertProductDiscussionRows) with the sources
// RECONCILE and BACKFILL, so the rows are the ones a webhook would have written.
// Every write runs under the system identity, one transaction per issue, and a
// pass that finds nothing to change writes only the link's last_synced_on.

// statusEventTolerance is how far apart two board events of the same issue,
// column and kind may be and still count as one move: GitHub stamps the same move
// a second apart in a webhook and in the timeline history, so events keyed by
// different ids (a delivery id, a timeline node id) would otherwise be recorded
// twice.
const statusEventTolerance = time.Minute

// BoardCurrentMode says when BoardSync moves the link's current board status.
type BoardCurrentMode int

const (
	// BoardCurrentIfDifferent sets the link's board columns whenever the board's
	// current column (or project number) differs from what is stored.
	BoardCurrentIfDifferent BoardCurrentMode = iota
	// BoardCurrentIfUnset sets them only while the link has no board status yet,
	// so a fill never overrides what a webhook or reconciliation wrote.
	BoardCurrentIfUnset
)

// BoardHistoryChange is one Status change from the board's timeline.
type BoardHistoryChange struct {
	// EventKey is the dedupe key: the timeline event's node id.
	EventKey string
	// FromRaw is the column before ("" for the first placement), ToRaw after.
	FromRaw, ToRaw string
	OccurredAt     time.Time
	Actor          string
}

// BoardSync is what one board says about one issue.
type BoardSync struct {
	ProjectNumber int
	// CurrentRaw is the issue's current Status column; "" when it has none.
	CurrentRaw string
	// Changes are recorded as events (deduped by key and by tolerance).
	Changes []BoardHistoryChange
	Source  string
	Mode    BoardCurrentMode
	// Synthetic records one event stamped Now (key reconcile:<work item>:<to>:<UTC
	// date>) when the link's current column is changed and no recorded board event
	// ends in that column: the change happened but the history does not show it.
	Synthetic bool
	Now       time.Time
}

// ReconcileParams are one linked issue's refresh.
type ReconcileParams struct {
	WorkItemID string
	// Issue refreshes title, labels, priority, category and state; nil leaves them.
	Issue *IssueSnapshot
	// Board brings the board status up to date; nil leaves it.
	Board *BoardSync
}

// ReconcileResult says what a refresh wrote.
type ReconcileResult struct {
	// Changed is true when any field of the issue, link or board status moved.
	Changed bool
	// Stale is true when the issue read was older than what is stored and its
	// issue fields were left alone.
	Stale         bool
	EventsWritten int
}

// ReconcileBoard is one tracking board: its organisation and project number.
type ReconcileBoard struct {
	Owner         string
	ProjectNumber int
}

// BackfillCreateParams register one GitHub issue that has no work item yet.
type BackfillCreateParams struct {
	// CaseID is the matched case. Unmatched registers the issue with no case (no
	// account, project or AFFECTS link) and requires CaseID to be "".
	CaseID    string
	Unmatched bool
	Actor     string

	Title, Priority, Category, OpenedByEmail, ABTTeam, PublicIssueURL string
	Issue                                                             GitHubIssueRef
	State, StateReason                                                string
	Labels                                                            []string
	CreatedOn, UpdatedOn, ClosedOn                                    *time.Time

	// Board is the issue's board history on its product's tracking board, or nil.
	Board *BoardSync
}

// BackfillCreateResult is what registering an issue wrote.
type BackfillCreateResult struct {
	WorkItemID, Number string
	// AlreadyLinked is true when another writer linked the issue first; nothing
	// was written.
	AlreadyLinked bool
	EventsWritten int
}

// BackfillFillResult is what filling a known issue's gaps wrote.
type BackfillFillResult struct {
	EventsWritten int
}

// ProductDiscussionReconcileRepository is the database side of reconciliation and
// backfill. It also carries the link lookups of the webhook branch.
type ProductDiscussionReconcileRepository interface {
	LinkByIssue(ctx context.Context, owner, repository string, number int) (*LinkedIssue, error)
	LinkByNodeID(ctx context.Context, nodeID string) (*LinkedIssue, error)
	IsTrackingBoard(ctx context.Context, owner, repository string, projectNumber int) (bool, error)
	SetLinkState(ctx context.Context, workItemID, state string) error
	// SetLinkStateIf moves the link from one state to another only while it is still in the first
	// (compare-and-set); false means a concurrent writer changed it and nothing was written.
	SetLinkStateIf(ctx context.Context, workItemID, from, to string) (bool, error)

	// DatabaseNow is the database's clock. A reconciliation run stamps its start from
	// it: links are marked synced with the database's NOW(), so the two must share a
	// clock (the application's may differ by seconds).
	DatabaseNow(ctx context.Context) (time.Time, error)
	// ListBoards returns the distinct (owner, board_project_number) pairs of
	// product_repo_mapping, rows without a board skipped, ordered by owner
	// (case-insensitive) then number.
	ListBoards(ctx context.Context) ([]ReconcileBoard, error)
	// ListLinksNotSeen returns ACTIVE links of repositories tracked on the board
	// that no pass has synced since startedBefore, after the work item id afterID,
	// by id. A link that sits on another board of a shared repository is left out,
	// and a CLOSED link is only returned when it was last synced over a week before
	// startedBefore.
	ListLinksNotSeen(ctx context.Context, owner string, board int, startedBefore time.Time, afterID string, limit int) ([]LinkedIssue, error)
	// ListBoardlessLinksNotSeen lists the ACTIVE links of repositories whose product_repo_mapping
	// rows have no board at all (ListBoards never returns them): an open link when its
	// last_synced_on is NULL or over 23 hours before startedBefore (daily), a CLOSED one over 7 days
	// before it. A repository with a board is never listed here, so a link seen on a board is not
	// read twice.
	ListBoardlessLinksNotSeen(ctx context.Context, startedBefore time.Time, afterID string, limit int) ([]LinkedIssue, error)
	// ListInaccessibleLinksDue returns INACCESSIBLE links not looked at for 23 hours
	// (last_synced_on NULL or older), after the work item id afterID, by id.
	ListInaccessibleLinksDue(ctx context.Context, afterID string, limit int) ([]LinkedIssue, error)
	// TakeLinksNeedingAttention is the number of INACCESSIBLE or TRANSFERRED links when it is due
	// to be reported (the 'link_attention' marker of product_discussion_sync_state is absent or
	// older than 23 hours) and above 0, else 0; reporting moves the marker, in the same transaction.
	TakeLinksNeedingAttention(ctx context.Context) (int, error)
	// ListLinksForStatusHistory returns ACTIVE, OPEN links of repositories with a board whose
	// status_history_checked_on is NULL or older than 23 hours, after afterID, by id.
	ListLinksForStatusHistory(ctx context.Context, afterID string, limit int) ([]StatusHistoryLink, error)
	// ApplyStatusHistory records the board's missing status events for one link (board may be
	// nil: the issue is on none of the boards) and stamps status_history_checked_on, in one
	// transaction under the link lock. It returns the events inserted and whether the link's
	// current board column moved.
	ApplyStatusHistory(ctx context.Context, workItemID string, board *BoardSync) (events int, changed bool, err error)
	// CommandAlertCounts returns the alert counts of the portal's commands since the last report:
	// FAILED commands updated, and PENDING commands that crossed two hours of age, in the window
	// (marker 'command_alerts', or 65 minutes back when absent, never over 24 hours back; to the
	// database's now). The marker moves to the window's end in the transaction that counts, so a
	// late, skipped or repeated run reports each command once.
	CommandAlertCounts(ctx context.Context) (failed, stuck int, err error)
	// MarkFirstResponseChecked stamps first_response_checked_on (never backwards) of a link whose
	// comments could not be read to the end, so it is read again by the 24 hour or content rule.
	MarkFirstResponseChecked(ctx context.Context, workItemID string, checkedOn time.Time) error
	// ReconcileLink refreshes one linked issue in one transaction.
	ReconcileLink(ctx context.Context, p ReconcileParams) (ReconcileResult, error)

	// TryReconcileLock takes the session advisory lock one reconcile call holds; ok is
	// false when another call holds it. release must be called once when ok is true.
	TryReconcileLock(ctx context.Context) (release func(), ok bool, err error)
	// ListLinksForFirstResponse returns the links the first-response pass reads on the
	// board, after afterID, by id: ACTIVE, with no first_response_on, OPEN or closed
	// within 7 days of started.
	ListLinksForFirstResponse(ctx context.Context, owner string, board int, started time.Time, afterID string, limit int) ([]FirstResponseLink, error)
	// RecordFirstResponseCandidate considers one GitHub comment as the issue's first
	// reply under the link lock (an echo of a portal comment does not count). No
	// delivery row is written.
	RecordFirstResponseCandidate(ctx context.Context, c FirstResponseComment) (FirstResponseOutcome, error)
	// LoadCommentCommands reads, once per link, what the portal's ADD_COMMENT commands say
	// about GitHub comments, so the first-response phase can tell echoes in memory.
	LoadCommentCommands(ctx context.Context, workItemID string) (*CommentCommands, error)
	// FinishFirstResponseRead ends one link's first-response read in ONE transaction under
	// the link lock: adopts the echoes of pending commands, records the earliest qualifying
	// reply and stamps first_response_checked_on.
	FinishFirstResponseRead(ctx context.Context, r FirstResponseRead) (FirstResponseOutcome, error)

	// MappedRepository returns the owner and repository as spelled by the first
	// matching product_repo_mapping row, and whether one exists.
	MappedRepository(ctx context.Context, owner, repository string) (owner2, repository2 string, ok bool, err error)
	// BoardsForRepository returns the tracking board numbers of the repository's mapping rows.
	BoardsForRepository(ctx context.Context, owner, repository string) ([]int, error)
	// CaseIDByWSO2ID and CaseIDByNumber resolve a case-like work item; "" when
	// there is none or the value is ambiguous.
	CaseIDByWSO2ID(ctx context.Context, wso2ID string) (string, error)
	CaseIDByNumber(ctx context.Context, number string) (string, error)
	// BackfillCreate registers an issue and its board history in one transaction.
	BackfillCreate(ctx context.Context, p BackfillCreateParams) (BackfillCreateResult, error)
	// BackfillAttachCase links a known product discussion to the case its footer names:
	// an AFFECTS link (source BACKFILL). It does nothing (false) when the issue has
	// any link row to that case, active or not, so an unlink is never undone; other
	// links are never touched. The case's account and project are copied onto the
	// work item only when the issue had no active link (otherwise it keeps its
	// originating case's).
	BackfillAttachCase(ctx context.Context, workItemID, caseID, actor string) (bool, error)
	// BackfillFill adds the board events a known issue lacks.
	BackfillFill(ctx context.Context, workItemID string, board *BoardSync) (BackfillFillResult, error)
}

// productDiscussionReconcileLockKey is the session advisory lock one reconcile call holds,
// so two calls (an overlapping scheduled run, an operator's call) never work at once.
const productDiscussionReconcileLockKey int64 = 0x7064_7263_0000_0001

// FirstResponseLink is a linked issue the reconcile first-response pass reads.
type FirstResponseLink struct {
	WorkItemID, Owner, Repository string
	IssueNumber                   int
}

// StatusHistoryLink is an open linked issue whose board history the status-history pass
// reads; Boards are the board numbers of its repository's mapping rows.
type StatusHistoryLink struct {
	WorkItemID, Owner, Repository string
	IssueNumber                   int
	Boards                        []int
	// BoardProjectNumber is the board the link sits on, nil while it has none; the history of
	// that board alone is read when set.
	BoardProjectNumber *int
}

// CommentCommands is what the portal's own commands of one work item say about GitHub
// comments. Only ids, hashes and the bodies of commands still waiting are held, in memory
// for one link's read.
type CommentCommands struct {
	// CommentIDs are the github_comment_id values of the work item's commands.
	CommentIDs map[int64]bool
	// BodyHashes are the bodySha256 values of its ADD_COMMENT commands, whatever their status.
	BodyHashes map[string]bool
	// Open are its PENDING, then FAILED, ADD_COMMENT commands (oldest first) with their body.
	Open []OpenCommentCommand
}

// OpenCommentCommand is an ADD_COMMENT command that is PENDING or FAILED.
type OpenCommentCommand struct{ ID, Body string }

// CommentMatch says what a GitHub comment is, judged against CommentCommands.
type CommentMatch int

const (
	// CommentIsReply: not the portal's own.
	CommentIsReply CommentMatch = iota
	// CommentIsEcho: the portal's own (a command carries its id, or a delivered one its body hash).
	CommentIsEcho
	// CommentIsEchoToAdopt: the echo of a PENDING or FAILED command, which must be adopted.
	CommentIsEchoToAdopt
)

// Match judges one comment with the order of recordFirstResponseInTx: the id, then a
// waiting command's body (consumed: it is adopted once), then the body hash.
func (c *CommentCommands) Match(commentID int64, body string) CommentMatch {
	if c == nil {
		return CommentIsReply
	}
	if c.CommentIDs[commentID] {
		return CommentIsEcho
	}
	if !strings.ContainsRune(body, 0) {
		lf := strings.ReplaceAll(body, "\r\n", "\n")
		for i, o := range c.Open {
			if strings.ReplaceAll(o.Body, "\r\n", "\n") == lf {
				c.Open = append(c.Open[:i:i], c.Open[i+1:]...)
				return CommentIsEchoToAdopt
			}
		}
	}
	if c.BodyHashes[commentBodyHash(body)] {
		return CommentIsEcho
	}
	return CommentIsReply
}

// FirstResponseRead is the end of one link's first-response read. CheckedOn is the database
// time taken before the first page was requested.
type FirstResponseRead struct {
	WorkItemID string
	CheckedOn  time.Time
	// Adopt are the echoes of waiting portal commands the read found.
	Adopt []FirstResponseComment
	// Reply is the earliest qualifying comment, or nil.
	Reply *FirstResponseComment
}

type productDiscussionReconcileRepo struct {
	*productDiscussionSyncRepo
}

// NewProductDiscussionReconcileRepository returns the Postgres implementation.
func NewProductDiscussionReconcileRepository(db *Scoped) ProductDiscussionReconcileRepository {
	return &productDiscussionReconcileRepo{productDiscussionSyncRepo: &productDiscussionSyncRepo{db: db}}
}

// DatabaseNow implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) DatabaseNow(ctx context.Context) (time.Time, error) {
	ctx = WithSystemIdentity(ctx)
	var now time.Time
	if err := r.db.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return time.Time{}, fmt.Errorf("read database time: %w", err)
	}
	return now.UTC(), nil
}

// ListBoards implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) ListBoards(ctx context.Context) ([]ReconcileBoard, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT MIN(btrim(owner)), board_project_number
		  FROM product_repo_mapping
		 WHERE board_project_number IS NOT NULL
		 GROUP BY lower(btrim(owner)), board_project_number
		 ORDER BY lower(btrim(owner)), board_project_number`)
	if err != nil {
		return nil, fmt.Errorf("list tracking boards: %w", err)
	}
	defer rows.Close()
	var out []ReconcileBoard
	for rows.Next() {
		var b ReconcileBoard
		if err := rows.Scan(&b.Owner, &b.ProjectNumber); err != nil {
			return nil, fmt.Errorf("scan tracking board: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ListLinksNotSeen implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) ListLinksNotSeen(ctx context.Context, owner string, board int, startedBefore time.Time, afterID string, limit int) ([]LinkedIssue, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT l.work_item_id::TEXT, l.owner, l.repository, l.issue_number, l.node_id, l.link_state, l.github_state,
		       l.board_status, l.board_status_raw, l.board_project_number, l.github_updated_on
		  FROM github_issue_link l
		 WHERE l.link_state = 'ACTIVE'
		   AND lower(l.owner) = lower($1)
		   AND EXISTS (SELECT 1 FROM product_repo_mapping m
		                WHERE lower(btrim(m.owner)) = lower(btrim(l.owner)) AND lower(btrim(m.repository)) = lower(btrim(l.repository))
		                  AND m.board_project_number = $2)
		   AND (l.board_project_number IS NULL OR l.board_project_number = $2)
		   AND (l.last_synced_on IS NULL OR l.last_synced_on < $3)
		   AND (l.github_state = 'OPEN' OR l.last_synced_on IS NULL OR l.last_synced_on < $3 - interval '7 days')
		   AND ($4 = '' OR l.work_item_id > $4::uuid)
		 ORDER BY l.work_item_id
		 LIMIT $5`, strings.TrimSpace(owner), board, startedBefore, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list links not seen on the board: %w", err)
	}
	return scanLinkedIssues(rows)
}

const aliasedLinkedIssueColumns = `l.work_item_id::TEXT, l.owner, l.repository, l.issue_number, l.node_id, l.link_state, l.github_state,
			       l.board_status, l.board_status_raw, l.board_project_number, l.github_updated_on`

func scanLinkedIssues(rows pgx.Rows) ([]LinkedIssue, error) {
	defer rows.Close()
	var out []LinkedIssue
	for rows.Next() {
		var l LinkedIssue
		if err := rows.Scan(&l.WorkItemID, &l.Owner, &l.Repository, &l.IssueNumber, &l.NodeID, &l.LinkState, &l.GitHubState,
			&l.BoardStatus, &l.BoardStatusRaw, &l.BoardProjectNumber, &l.GitHubUpdatedOn); err != nil {
			return nil, fmt.Errorf("scan link: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ListBoardlessLinksNotSeen implements ProductDiscussionReconcileRepository. Nothing but this
// phase and webhooks ever syncs a boardless link, so an open one is read daily (last_synced_on
// NULL or older than 23 hours before the run start, not on every hourly run) and a closed one
// weekly. Repositories with no mapping row at all are not listed.
func (r *productDiscussionReconcileRepo) ListBoardlessLinksNotSeen(ctx context.Context, startedBefore time.Time, afterID string, limit int) ([]LinkedIssue, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT `+aliasedLinkedIssueColumns+`
		  FROM github_issue_link l
		 WHERE l.link_state = 'ACTIVE'
		   AND EXISTS (SELECT 1 FROM product_repo_mapping m
		                WHERE lower(btrim(m.owner)) = lower(l.owner) AND lower(btrim(m.repository)) = lower(l.repository))
		   AND NOT EXISTS (SELECT 1 FROM product_repo_mapping m
		                    WHERE lower(btrim(m.owner)) = lower(l.owner) AND lower(btrim(m.repository)) = lower(l.repository)
		                      AND m.board_project_number IS NOT NULL)
		   AND (l.last_synced_on IS NULL
		        OR (l.github_state = 'OPEN' AND l.last_synced_on < $1::timestamptz - interval '23 hours')
		        OR (l.github_state <> 'OPEN' AND l.last_synced_on < $1::timestamptz - interval '7 days'))
		   AND ($2 = '' OR l.work_item_id > $2::uuid)
		 ORDER BY l.work_item_id
		 LIMIT $3`, startedBefore, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list links of repositories without a board: %w", err)
	}
	return scanLinkedIssues(rows)
}

// ListInaccessibleLinksDue implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) ListInaccessibleLinksDue(ctx context.Context, afterID string, limit int) ([]LinkedIssue, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT `+aliasedLinkedIssueColumns+`
		  FROM github_issue_link l
		 WHERE l.link_state = 'INACCESSIBLE'
		   AND (l.last_synced_on IS NULL OR l.last_synced_on < NOW() - interval '23 hours')
		   AND ($1 = '' OR l.work_item_id > $1::uuid)
		 ORDER BY l.work_item_id
		 LIMIT $2`, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list inaccessible links due: %w", err)
	}
	return scanLinkedIssues(rows)
}

// Markers of product_discussion_sync_state.
const (
	syncMarkerCommandAlerts = "command_alerts"
	syncMarkerLinkAttention = "link_attention"
	// commandAlertFirstWindow is how far back a missing marker reaches, commandAlertMaxLookback the
	// most any marker does.
	commandAlertFirstWindow = 65 * time.Minute
	commandAlertMaxLookback = 24 * time.Hour
	linkAttentionInterval   = 23 * time.Hour
)

// readSyncMarker reads (and locks) a marker; nil when absent.
func readSyncMarker(ctx context.Context, tx pgx.Tx, key string) (*time.Time, error) {
	var at time.Time
	err := tx.QueryRow(ctx, `SELECT reported_on FROM product_discussion_sync_state WHERE key = $1 FOR UPDATE`, key).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read sync marker %s: %w", key, err)
	}
	return &at, nil
}

func writeSyncMarker(ctx context.Context, tx pgx.Tx, key string, at time.Time) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO product_discussion_sync_state (key, reported_on) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET reported_on = EXCLUDED.reported_on, updated_on = NOW()`, key, at); err != nil {
		return fmt.Errorf("write sync marker %s: %w", key, err)
	}
	return nil
}

// TakeLinksNeedingAttention implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) TakeLinksNeedingAttention(ctx context.Context) (int, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (int, error) {
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return 0, fmt.Errorf("read database time: %w", err)
		}
		last, err := readSyncMarker(ctx, tx, syncMarkerLinkAttention)
		if err != nil {
			return 0, err
		}
		if last != nil && last.After(now.Add(-linkAttentionInterval)) {
			return 0, nil
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM github_issue_link WHERE link_state IN ('INACCESSIBLE', 'TRANSFERRED')`).Scan(&n); err != nil {
			return 0, fmt.Errorf("count links needing attention: %w", err)
		}
		if n == 0 {
			return 0, nil
		}
		if err := writeSyncMarker(ctx, tx, syncMarkerLinkAttention, now); err != nil {
			return 0, err
		}
		return n, nil
	})
}

// ListLinksForStatusHistory implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) ListLinksForStatusHistory(ctx context.Context, afterID string, limit int) ([]StatusHistoryLink, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT l.work_item_id::TEXT, l.owner, l.repository, l.issue_number, l.board_project_number,
		       ARRAY(SELECT DISTINCT m.board_project_number FROM product_repo_mapping m
		              WHERE lower(btrim(m.owner)) = lower(l.owner) AND lower(btrim(m.repository)) = lower(l.repository)
		                AND m.board_project_number IS NOT NULL ORDER BY 1)::int[]
		  FROM github_issue_link l
		 WHERE l.link_state = 'ACTIVE' AND l.github_state = 'OPEN'
		   AND (l.status_history_checked_on IS NULL OR l.status_history_checked_on < NOW() - interval '23 hours')
		   AND EXISTS (SELECT 1 FROM product_repo_mapping m
		                WHERE lower(btrim(m.owner)) = lower(l.owner) AND lower(btrim(m.repository)) = lower(l.repository)
		                  AND m.board_project_number IS NOT NULL)
		   AND ($1 = '' OR l.work_item_id > $1::uuid)
		 ORDER BY l.work_item_id
		 LIMIT $2`, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list links for status history: %w", err)
	}
	defer rows.Close()
	var out []StatusHistoryLink
	for rows.Next() {
		var l StatusHistoryLink
		if err := rows.Scan(&l.WorkItemID, &l.Owner, &l.Repository, &l.IssueNumber, &l.BoardProjectNumber, &l.Boards); err != nil {
			return nil, fmt.Errorf("scan status history link: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ApplyStatusHistory implements ProductDiscussionReconcileRepository. It uses applyBoardSync
// (the dedupe by event node id and by column and time of the board-difference path), without
// the synthetic "current" event, and moves the link's current column only while it has none.
func (r *productDiscussionReconcileRepo) ApplyStatusHistory(ctx context.Context, workItemID string, board *BoardSync) (int, bool, error) {
	ctx = WithSystemIdentity(ctx)
	type applied struct {
		events  int
		changed bool
	}
	out, err := InTxReturning(ctx, r.db, func(tx pgx.Tx) (applied, error) {
		if _, _, _, err := lockLink(ctx, tx, workItemID); err != nil {
			return applied{}, err
		}
		var linkState string
		if err := tx.QueryRow(ctx, `SELECT link_state FROM github_issue_link WHERE work_item_id = $1::uuid`, workItemID).Scan(&linkState); err != nil {
			return applied{}, fmt.Errorf("read link state: %w", err)
		}
		if linkState != LinkStateActive {
			return applied{}, nil
		}
		var a applied
		if board != nil {
			b := *board
			b.Mode, b.Synthetic = BoardCurrentIfUnset, false
			var err error
			if a.events, a.changed, err = applyBoardSync(ctx, tx, workItemID, b); err != nil {
				return applied{}, err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE github_issue_link SET status_history_checked_on = NOW() WHERE work_item_id = $1::uuid`, workItemID); err != nil {
			return applied{}, fmt.Errorf("stamp status history checked: %w", err)
		}
		return a, nil
	})
	return out.events, out.changed, err
}

// CommandAlertCounts implements ProductDiscussionReconcileRepository. Window = (M, T]: M is the
// marker (65 minutes before T when absent, never more than 24 hours before T), T the database's
// now. FAILED commands are counted by updated_on, PENDING ones by the instant their two-hour mark
// fell. The marker moves to T in the same transaction.
func (r *productDiscussionReconcileRepo) CommandAlertCounts(ctx context.Context) (int, int, error) {
	ctx = WithSystemIdentity(ctx)
	type counts struct{ failed, stuck int }
	out, err := InTxReturning(ctx, r.db, func(tx pgx.Tx) (counts, error) {
		var c counts
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return c, fmt.Errorf("read database time: %w", err)
		}
		from := now.Add(-commandAlertFirstWindow)
		marker, err := readSyncMarker(ctx, tx, syncMarkerCommandAlerts)
		if err != nil {
			return c, err
		}
		if marker != nil {
			from = *marker
		}
		if floor := now.Add(-commandAlertMaxLookback); from.Before(floor) {
			from = floor
		}
		if err := tx.QueryRow(ctx, `
			SELECT COUNT(*) FILTER (WHERE status = 'FAILED'), COUNT(*) FILTER (WHERE status = 'PENDING')
			  FROM github_command
			 WHERE (status = 'FAILED' AND updated_on > $1 AND updated_on <= $2)
			    OR (status = 'PENDING' AND created_on + interval '2 hours' > $1 AND created_on + interval '2 hours' <= $2)`,
			from, now).Scan(&c.failed, &c.stuck); err != nil {
			return c, fmt.Errorf("count command alerts: %w", err)
		}
		if err := writeSyncMarker(ctx, tx, syncMarkerCommandAlerts, now); err != nil {
			return c, err
		}
		return c, nil
	})
	return out.failed, out.stuck, err
}

// MarkFirstResponseChecked implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) MarkFirstResponseChecked(ctx context.Context, workItemID string, checkedOn time.Time) error {
	ctx = WithSystemIdentity(ctx)
	_, err := r.db.Exec(ctx, `
		UPDATE github_issue_link SET first_response_checked_on = $2
		 WHERE work_item_id = $1::uuid AND (first_response_checked_on IS NULL OR first_response_checked_on < $2)`, workItemID, checkedOn)
	if err != nil {
		return fmt.Errorf("stamp first response checked: %w", err)
	}
	return nil
}

// ReconcileLink implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) ReconcileLink(ctx context.Context, p ReconcileParams) (ReconcileResult, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (ReconcileResult, error) {
		var out ReconcileResult
		if _, _, _, err := lockLink(ctx, tx, p.WorkItemID); err != nil {
			return out, err
		}
		var linkState string
		if err := tx.QueryRow(ctx, `SELECT link_state FROM github_issue_link WHERE work_item_id = $1::uuid`, p.WorkItemID).Scan(&linkState); err != nil {
			return out, fmt.Errorf("read link state: %w", err)
		}
		if linkState != LinkStateActive {
			return out, nil
		}
		if p.Issue != nil {
			changed, stale, stateEvents, err := reconcileIssueInTx(ctx, tx, p.WorkItemID, *p.Issue)
			if err != nil {
				return out, err
			}
			out.Changed, out.Stale = changed, stale
			out.EventsWritten += stateEvents
		}
		if p.Board != nil {
			events, changed, err := applyBoardSync(ctx, tx, p.WorkItemID, *p.Board)
			if err != nil {
				return out, err
			}
			out.EventsWritten += events
			out.Changed = out.Changed || changed || events > 0
		}
		// Seen by this pass, changed or not: what ListLinksNotSeen leaves out.
		if _, err := tx.Exec(ctx, `UPDATE github_issue_link SET last_synced_on = NOW() WHERE work_item_id = $1::uuid`, p.WorkItemID); err != nil {
			return out, fmt.Errorf("mark github issue link synced: %w", err)
		}
		return out, nil
	})
}

// reconcileIssueInTx brings the issue fields of a locked link up to s, writing
// only what differs. An issue read older than the stored update time is stale.
func reconcileIssueInTx(ctx context.Context, tx pgx.Tx, workItemID string, s IssueSnapshot) (changed, stale bool, stateEvents int, err error) {
	var prevState string
	var prevBoard *string
	var storedUpdated *time.Time
	if err = tx.QueryRow(ctx, `SELECT github_state, github_updated_on, board_status FROM github_issue_link WHERE work_item_id = $1::uuid`, workItemID).
		Scan(&prevState, &storedUpdated, &prevBoard); err != nil {
		return false, false, 0, fmt.Errorf("read github issue link: %w", err)
	}
	if s.UpdatedOn != nil && storedUpdated != nil && s.UpdatedOn.Before(*storedUpdated) {
		return false, true, 0, nil
	}
	if s.Title != "" {
		tag, err := tx.Exec(ctx, `
			UPDATE work_item SET subject = $2, updated_on = NOW(), updated_by = $3
			 WHERE id = $1::uuid AND subject IS DISTINCT FROM $2`, workItemID, s.Title, githubSyncActor)
		if err != nil {
			return false, false, 0, fmt.Errorf("update product discussion subject: %w", err)
		}
		changed = changed || tag.RowsAffected() > 0
	}
	labels := s.Labels
	if labels == nil {
		labels = []string{}
	}
	labelsJSON, err := marshalLabels(labels)
	if err != nil {
		return false, false, 0, err
	}
	state := s.State
	if state != "OPEN" && state != "CLOSED" {
		state = prevState
	}
	tag, err := tx.Exec(ctx, `
		UPDATE github_issue_link l
		   SET labels = n.labels, github_state = n.state, state_reason = n.reason, github_closed_on = n.closed,
		       github_updated_on = n.updated, last_synced_on = NOW(), updated_on = NOW()
		  FROM (SELECT $2::jsonb AS labels, $3::text AS state, NULLIF($4::text, '') AS reason,
		               CASE WHEN $3::text = 'OPEN' THEN NULL::timestamptz
		                    ELSE COALESCE($5::timestamptz, (SELECT github_closed_on FROM github_issue_link WHERE work_item_id = $1::uuid)) END AS closed,
		               COALESCE($6::timestamptz, (SELECT github_updated_on FROM github_issue_link WHERE work_item_id = $1::uuid)) AS updated) n
		 WHERE l.work_item_id = $1::uuid
		   AND (l.labels IS DISTINCT FROM n.labels OR l.github_state IS DISTINCT FROM n.state
		        OR l.state_reason IS DISTINCT FROM n.reason OR l.github_closed_on IS DISTINCT FROM n.closed
		        OR l.github_updated_on IS DISTINCT FROM n.updated)`,
		workItemID, labelsJSON, state, s.StateReason, s.ClosedOn, s.UpdatedOn)
	if err != nil {
		return false, false, 0, fmt.Errorf("update github issue link: %w", err)
	}
	changed = changed || tag.RowsAffected() > 0
	if state != prevState {
		// The flip was found by this pass, not carried by a closed/reopened delivery:
		// record it once, at a fixed instant (same key shape as a webhook snapshot, so
		// the two never record it twice).
		written, _, err := recordStateFlipInTx(ctx, tx, workItemID, state, prevBoard, s.ClosedOn, s.UpdatedOn, githubSyncActor, StatusSourceReconcile)
		if err != nil {
			return false, false, 0, err
		}
		if written {
			changed = true
			stateEvents = 1
		}
	}
	tag, err = tx.Exec(ctx, `
		UPDATE product_discussion SET priority = NULLIF($2, ''), category = NULLIF($3, '')
		 WHERE id = $1::uuid AND (priority IS DISTINCT FROM NULLIF($2, '') OR category IS DISTINCT FROM NULLIF($3, ''))`,
		workItemID, truncateColumn(s.Priority, 50), truncateColumn(s.Category, 100))
	if err != nil {
		return false, false, 0, fmt.Errorf("update product discussion labels: %w", err)
	}
	return changed || tag.RowsAffected() > 0, false, stateEvents, nil
}

// boardEventRecorded reports whether the issue already has an event for the
// same column within statusEventTolerance of at: the same move recorded under
// another source's key.
func boardEventRecorded(ctx context.Context, tx pgx.Tx, workItemID, raw string, at time.Time) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM work_item_status_event
		                WHERE work_item_id = $1::uuid AND raw_status IS NOT NULL
		                  AND lower(btrim(raw_status)) = lower(btrim($2))
		                  AND occurred_on BETWEEN $3::timestamptz - make_interval(secs => $4::float8)
		                                      AND $3::timestamptz + make_interval(secs => $4::float8))`,
		workItemID, raw, at, statusEventTolerance.Seconds()).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check recorded board event: %w", err)
	}
	return ok, nil
}

// applyBoardSync records the board's changes as status events and, per b.Mode,
// moves the link's current board status. The link row must be locked by the caller.
func applyBoardSync(ctx context.Context, tx pgx.Tx, workItemID string, b BoardSync) (events int, linkChanged bool, err error) {
	var storedRaw, storedStatus *string
	var storedProject *int
	if err = tx.QueryRow(ctx, `SELECT board_status_raw, board_status, board_project_number FROM github_issue_link WHERE work_item_id = $1::uuid`, workItemID).
		Scan(&storedRaw, &storedStatus, &storedProject); err != nil {
		return 0, false, fmt.Errorf("read link board status: %w", err)
	}
	changes := append([]BoardHistoryChange(nil), b.Changes...)
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].OccurredAt.Before(changes[j].OccurredAt) })
	for _, ch := range changes {
		to := strings.TrimSpace(ch.ToRaw)
		if to == "" || strings.TrimSpace(ch.EventKey) == "" {
			continue // a cleared Status is not a column; a change with no key cannot be deduped
		}
		if seen, err := boardEventRecorded(ctx, tx, workItemID, to, ch.OccurredAt); err != nil {
			return events, false, err
		} else if seen {
			continue
		}
		toStatus, err := ResolveBoardStatus(ctx, tx, to)
		if err != nil {
			return events, false, err
		}
		var from *string
		if prev := strings.TrimSpace(ch.FromRaw); prev != "" {
			fromStatus, err := ResolveBoardStatus(ctx, tx, prev)
			if err != nil {
				return events, false, err
			}
			from = &fromStatus.Status
		}
		inserted, err := InsertStatusEvent(ctx, tx, StatusEventInput{
			WorkItemID: workItemID, From: from, To: toStatus.Status, WaitsOn: toStatus.WaitsOn, OccurredAt: ch.OccurredAt,
			Actor: ch.Actor, Source: b.Source, DedupeKey: ch.EventKey, RawStatus: to,
		})
		if err != nil {
			return events, false, err
		}
		if inserted {
			events++
		}
	}

	current := strings.TrimSpace(b.CurrentRaw)
	if current == "" {
		return events, false, nil
	}
	differs := storedRaw == nil || !strings.EqualFold(strings.TrimSpace(*storedRaw), current) ||
		storedProject == nil || *storedProject != b.ProjectNumber
	if b.Mode == BoardCurrentIfUnset {
		// Only while the link has no column, and never onto another board than the one it sits on.
		differs = storedRaw == nil && (storedProject == nil || *storedProject == b.ProjectNumber)
	}
	if !differs {
		return events, false, nil
	}
	mapped, err := ResolveBoardStatus(ctx, tx, current)
	if err != nil {
		return events, false, err
	}
	if b.Synthetic {
		var latest *string
		err := tx.QueryRow(ctx, `
			SELECT raw_status FROM work_item_status_event
			 WHERE work_item_id = $1::uuid AND raw_status IS NOT NULL
			 ORDER BY occurred_on DESC, created_on DESC LIMIT 1`, workItemID).Scan(&latest)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return events, false, fmt.Errorf("read latest board event: %w", err)
		}
		if latest == nil || !strings.EqualFold(strings.TrimSpace(*latest), current) {
			inserted, err := InsertStatusEvent(ctx, tx, StatusEventInput{
				WorkItemID: workItemID, From: storedStatus, To: mapped.Status, WaitsOn: mapped.WaitsOn, OccurredAt: b.Now.UTC(),
				Source: b.Source, RawStatus: current,
				DedupeKey: fmt.Sprintf("reconcile:%s:%s:%s", workItemID, mapped.Status, b.Now.UTC().Format("2006-01-02")),
			})
			if err != nil {
				return events, false, err
			}
			if inserted {
				events++
			}
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE github_issue_link
		   SET board_status_raw = $2, board_status = $3, board_project_number = $4, last_synced_on = NOW(), updated_on = NOW()
		 WHERE work_item_id = $1::uuid`, workItemID, current, mapped.Status, b.ProjectNumber); err != nil {
		return events, false, fmt.Errorf("update github issue link board status: %w", err)
	}
	return events, true, nil
}

// MappedRepository implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) MappedRepository(ctx context.Context, owner, repository string) (string, string, bool, error) {
	ctx = WithSystemIdentity(ctx)
	var o, rp string
	err := r.db.QueryRow(ctx, `
		SELECT btrim(owner), btrim(repository) FROM product_repo_mapping
		 WHERE lower(btrim(owner)) = lower($1) AND lower(btrim(repository)) = lower($2)
		 ORDER BY is_active DESC, created_on LIMIT 1`, strings.TrimSpace(owner), strings.TrimSpace(repository)).Scan(&o, &rp)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("find product repo mapping: %w", err)
	}
	return o, rp, true, nil
}

// BoardsForRepository implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) BoardsForRepository(ctx context.Context, owner, repository string) ([]int, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT DISTINCT board_project_number FROM product_repo_mapping
		 WHERE board_project_number IS NOT NULL
		   AND lower(btrim(owner)) = lower($1) AND lower(btrim(repository)) = lower($2)
		 ORDER BY board_project_number`, strings.TrimSpace(owner), strings.TrimSpace(repository))
	if err != nil {
		return nil, fmt.Errorf("list boards of repository: %w", err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, fmt.Errorf("scan board number: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r *productDiscussionReconcileRepo) caseID(ctx context.Context, column, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `SELECT id::TEXT FROM work_item WHERE `+column+` = $1 AND type = ANY(`+caseLikeWorkItemTypes+`) LIMIT 2`, value)
	if err != nil {
		return "", fmt.Errorf("find case by %s: %w", column, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", fmt.Errorf("scan case id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(ids) != 1 {
		return "", nil // none, or ambiguous: not a match
	}
	return ids[0], nil
}

// CaseIDByWSO2ID implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) CaseIDByWSO2ID(ctx context.Context, wso2ID string) (string, error) {
	return r.caseID(ctx, "wso2_id", wso2ID)
}

// CaseIDByNumber implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) CaseIDByNumber(ctx context.Context, number string) (string, error) {
	return r.caseID(ctx, "number", number)
}

// BackfillCreate implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) BackfillCreate(ctx context.Context, p BackfillCreateParams) (BackfillCreateResult, error) {
	ctx = WithSystemIdentity(ctx)
	res, err := InTxReturning(ctx, r.db, func(tx pgx.Tx) (BackfillCreateResult, error) {
		var out BackfillCreateResult
		id, number, err := insertProductDiscussionRows(ctx, tx, productDiscussionRows{
			CaseID: p.CaseID, Unmatched: p.Unmatched, Actor: p.Actor, Title: p.Title, Priority: p.Priority, Category: p.Category,
			OpenedByEmail: p.OpenedByEmail, ABTTeam: p.ABTTeam, PublicIssueURL: p.PublicIssueURL,
			Issue: p.Issue, State: p.State, StateReason: p.StateReason, Labels: p.Labels,
			GitHubCreatedOn: p.CreatedOn, GitHubUpdatedOn: p.UpdatedOn, GitHubClosedOn: p.ClosedOn,
			// The footer's email is read from a user-editable body: stored for display,
			// never resolved to a user id (as the manual link does).
			LinkSource: "BACKFILL", ResolveOpenedByUser: false,
		})
		if err != nil {
			return out, err
		}
		out.WorkItemID, out.Number = id, number
		if p.Board != nil {
			b := *p.Board
			b.Mode, b.Synthetic = BoardCurrentIfUnset, false
			events, _, err := applyBoardSync(ctx, tx, id, b)
			if err != nil {
				return out, err
			}
			out.EventsWritten += events
		}
		return out, nil
	})
	if errors.Is(err, ErrGitHubIssueAlreadyLinked) {
		return BackfillCreateResult{AlreadyLinked: true}, nil
	}
	return res, err
}

// BackfillAttachCase implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) BackfillAttachCase(ctx context.Context, workItemID, caseID, actor string) (bool, error) {
	if strings.TrimSpace(caseID) == "" {
		return false, errProductDiscussionCaseRequired
	}
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (bool, error) {
		if _, _, _, err := lockLink(ctx, tx, workItemID); err != nil {
			return false, err
		}
		var hadLink, hadActive bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM work_item_link WHERE from_id = $1::uuid AND to_id = $2::uuid AND kind = 'AFFECTS'),
			       EXISTS (SELECT 1 FROM work_item_link WHERE from_id = $1::uuid AND kind = 'AFFECTS' AND is_active)`,
			workItemID, caseID).Scan(&hadLink, &hadActive); err != nil {
			return false, fmt.Errorf("read existing links: %w", err)
		}
		if hadLink {
			return false, nil
		}
		var linkID string
		err := tx.QueryRow(ctx, `
			INSERT INTO work_item_link (from_id, to_id, kind, source, created_by, updated_by)
			VALUES ($1::uuid, $2::uuid, 'AFFECTS', 'BACKFILL', $3, $3)
			ON CONFLICT (from_id, to_id) WHERE kind = 'AFFECTS' AND is_active DO NOTHING
			RETURNING id::TEXT`, workItemID, caseID, actor).Scan(&linkID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("insert work item link: %w", err)
		}
		if !hadActive {
			if _, err := tx.Exec(ctx, `
				UPDATE work_item wi SET account_id = c.account_id, project_id = c.project_id, updated_on = NOW(), updated_by = $3
				  FROM work_item c WHERE wi.id = $1::uuid AND c.id = $2::uuid`, workItemID, caseID, actor); err != nil {
				return false, fmt.Errorf("copy account and project from the case: %w", err)
			}
		}
		return true, nil
	})
}

// BackfillFill implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) BackfillFill(ctx context.Context, workItemID string, board *BoardSync) (BackfillFillResult, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (BackfillFillResult, error) {
		var out BackfillFillResult
		if _, _, _, err := lockLink(ctx, tx, workItemID); err != nil {
			return out, err
		}
		if board != nil {
			b := *board
			b.Mode, b.Synthetic = BoardCurrentIfUnset, false
			events, _, err := applyBoardSync(ctx, tx, workItemID, b)
			if err != nil {
				return out, err
			}
			out.EventsWritten += events
		}
		return out, nil
	})
}

func marshalLabels(labels []string) ([]byte, error) {
	b, err := json.Marshal(labels)
	if err != nil {
		return nil, fmt.Errorf("marshal labels: %w", err)
	}
	return b, nil
}

// TryReconcileLock implements ProductDiscussionReconcileRepository.
func (r *productDiscussionReconcileRepo) TryReconcileLock(ctx context.Context) (release func(), ok bool, err error) {
	return r.db.TryAdvisoryLock(ctx, productDiscussionReconcileLockKey)
}

// ListLinksForFirstResponse implements ProductDiscussionReconcileRepository. Eligible =
// ACTIVE, no first response yet, OPEN or closed within 7 days of the run start (a closed
// issue's comments are followed for a week, then left; a closed link with no
// github_closed_on counts from github_updated_on, so it is not dropped). Once a link has
// a first response it drops out, so a resumed cursor stays idempotent; a link with none
// stays eligible for the next run, except that first_response_checked_on (the database time
// before the last completed read began) is a watermark: a link is read again only after its
// content changed (a webhook, an adopted echo) or after 24 hours. Deliberately not
// ListLinksNotSeen's last_synced_on rule: the items and missing phases set last_synced_on.
func (r *productDiscussionReconcileRepo) ListLinksForFirstResponse(ctx context.Context, owner string, board int, started time.Time, afterID string, limit int) ([]FirstResponseLink, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT l.work_item_id::TEXT, l.owner, l.repository, l.issue_number
		  FROM github_issue_link l
		 WHERE l.link_state = 'ACTIVE'
		   AND l.first_response_on IS NULL
		   AND (l.first_response_checked_on IS NULL OR l.content_changed_on > l.first_response_checked_on
		        OR l.first_response_checked_on < NOW() - interval '24 hours')
		   AND lower(l.owner) = lower($1)
		   AND EXISTS (SELECT 1 FROM product_repo_mapping m
		                WHERE lower(btrim(m.owner)) = lower(btrim(l.owner)) AND lower(btrim(m.repository)) = lower(btrim(l.repository))
		                  AND m.board_project_number = $2)
		   AND (l.board_project_number IS NULL OR l.board_project_number = $2)
		   AND (l.github_state = 'OPEN' OR (l.github_state = 'CLOSED' AND COALESCE(l.github_closed_on, l.github_updated_on) >= $3::timestamptz - interval '7 days'))
		   AND ($4 = '' OR l.work_item_id > $4::uuid)
		 ORDER BY l.work_item_id
		 LIMIT $5`, strings.TrimSpace(owner), board, started, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list links for first response: %w", err)
	}
	defer rows.Close()
	var out []FirstResponseLink
	for rows.Next() {
		var l FirstResponseLink
		if err := rows.Scan(&l.WorkItemID, &l.Owner, &l.Repository, &l.IssueNumber); err != nil {
			return nil, fmt.Errorf("scan first response link: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LoadCommentCommands implements ProductDiscussionReconcileRepository. One query: the
// work item's commands that carry a comment id or are ADD_COMMENT commands.
func (r *productDiscussionReconcileRepo) LoadCommentCommands(ctx context.Context, workItemID string) (*CommentCommands, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT g.id::TEXT, g.kind, g.status, g.github_comment_id, g.payload->>'bodySha256', g.payload->>'body'
		  FROM github_command g
		 WHERE g.work_item_id = $1::uuid AND (g.github_comment_id IS NOT NULL OR g.kind = 'ADD_COMMENT')
		 ORDER BY (g.status <> 'PENDING'), g.created_on, g.id`, workItemID)
	if err != nil {
		return nil, fmt.Errorf("list comment commands: %w", err)
	}
	defer rows.Close()
	out := &CommentCommands{CommentIDs: map[int64]bool{}, BodyHashes: map[string]bool{}}
	for rows.Next() {
		var id, kind, status string
		var commentID *int64
		var hash, body *string
		if err := rows.Scan(&id, &kind, &status, &commentID, &hash, &body); err != nil {
			return nil, fmt.Errorf("scan comment command: %w", err)
		}
		if commentID != nil {
			out.CommentIDs[*commentID] = true
		}
		if kind != CommandAddComment {
			continue
		}
		if hash != nil {
			out.BodyHashes[*hash] = true
		}
		if (status == "PENDING" || status == "FAILED") && body != nil {
			out.Open = append(out.Open, OpenCommentCommand{ID: id, Body: *body})
		}
	}
	return out, rows.Err()
}

// FinishFirstResponseRead implements ProductDiscussionReconcileRepository: one transaction
// per link. The reply was chosen from a snapshot of the commands, so it is checked again here
// (recordFirstResponseInTx); when it turns out to be an echo (a worker delivered a command
// while the comments were read) nothing is stamped and the next run reads the link again.
func (r *productDiscussionReconcileRepo) FinishFirstResponseRead(ctx context.Context, in FirstResponseRead) (FirstResponseOutcome, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (FirstResponseOutcome, error) {
		var out FirstResponseOutcome
		if _, _, _, err := lockLink(ctx, tx, in.WorkItemID); err != nil {
			return out, err
		}
		var linkState string
		if err := tx.QueryRow(ctx, `SELECT link_state FROM github_issue_link WHERE work_item_id = $1::uuid`, in.WorkItemID).Scan(&linkState); err != nil {
			return out, fmt.Errorf("read link state: %w", err)
		}
		if linkState != LinkStateActive {
			out.Inactive = true
			return out, nil
		}
		adopted := false
		for _, a := range in.Adopt {
			ok, err := AdoptPendingPortalCommand(ctx, tx, in.WorkItemID, a.Body, a.CommentID)
			if err != nil {
				return out, err
			}
			adopted = adopted || ok
		}
		if in.Reply != nil {
			c := *in.Reply
			c.WorkItemID = in.WorkItemID
			res, err := recordFirstResponseInTx(ctx, tx, c)
			if err != nil {
				return out, err
			}
			if res.Echo {
				out.Echo = true
				return out, nil
			}
			out.Changed = res.Changed
		}
		// An adoption stamps content_changed_on = NOW(), later than CheckedOn: the watermark takes
		// that instant too, or the next run would read the link again for its own adoption.
		if _, err := tx.Exec(ctx, `
			UPDATE github_issue_link l SET first_response_checked_on = v.t
			  FROM (SELECT GREATEST($2::timestamptz, CASE WHEN $3::boolean THEN content_changed_on END) AS t
			          FROM github_issue_link WHERE work_item_id = $1::uuid) v
			 WHERE l.work_item_id = $1::uuid AND (l.first_response_checked_on IS NULL OR l.first_response_checked_on < v.t)`,
			in.WorkItemID, in.CheckedOn, adopted); err != nil {
			return out, fmt.Errorf("stamp first response checked: %w", err)
		}
		return out, nil
	})
}
