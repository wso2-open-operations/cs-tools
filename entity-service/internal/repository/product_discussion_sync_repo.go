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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The inbound half of the product discussion sync: what a GitHub webhook (and, later,
// reconciliation and backfill) writes to a product discussion's GitHub-side rows.
// Every write runs under the system identity in ONE transaction and never touches
// work_item.github_* (migration 0206's trigger would push the comments of a work
// item that has them to a customer repository).
//
// InsertStatusEvent takes the caller's transaction, and it and ResolveBoardStatus
// carry no webhook assumptions (source and dedupe key are arguments), so
// reconciliation and backfill reuse them with their own.

// Statuses and sources of work_item_status_event (migration 0312_product_discussions.sql).
const (
	StatusOther           = "OTHER"
	StatusClosed          = "CLOSED"
	StatusReopened        = "REOPENED"
	WaitsOnProductTeam    = "PRODUCT_TEAM"
	WaitsOnNobody         = "NOBODY"
	StatusSourceWebhook   = "WEBHOOK"
	StatusSourceReconcile = "RECONCILE"
	StatusSourceBackfill  = "BACKFILL"
	LinkStateActive       = "ACTIVE"
	LinkStateDeleted      = "DELETED"
	LinkStateInaccessible = "INACCESSIBLE"
	LinkStateTransferred  = "TRANSFERRED"
)

// ErrProductDiscussionLinkNotFound means the work item has no github_issue_link row.
var ErrProductDiscussionLinkNotFound = errors.New("product discussion: no github issue link for the work item")

// ErrProductDiscussionLinkInactive is returned by a webhook writer that found, after taking the link
// lock, that the link is no longer ACTIVE (a concurrent delivery or reconcile moved it). The write's
// transaction is rolled back, so nothing is applied and the delivery's claim is not recorded, as for a
// delivery the service skips because it saw a non-ACTIVE link.
var ErrProductDiscussionLinkInactive = errors.New("product discussion: the github issue link is not active")

// DeliveryClaim is the webhook delivery a write belongs to.
type DeliveryClaim struct {
	ID, Event, Action string
}

type deliveryClaimKey struct{}

// WithDeliveryClaim makes every write method below insert the delivery's
// github_webhook_delivery row (the table and semantics of
// GithubSyncRepository.ClaimDelivery) as the first statement of its own
// transaction. The claim then commits or rolls back with the write: a failed or
// interrupted write leaves no claim, so GitHub's retry is processed, and a
// replay of a committed delivery gets ErrDeliverySeen.
func WithDeliveryClaim(ctx context.Context, c DeliveryClaim) context.Context {
	return context.WithValue(ctx, deliveryClaimKey{}, c)
}

// claimDeliveryInTx inserts the claim carried by ctx, if any.
func claimDeliveryInTx(ctx context.Context, tx pgx.Tx) error {
	c, ok := ctx.Value(deliveryClaimKey{}).(DeliveryClaim)
	if !ok {
		return nil
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO github_webhook_delivery (delivery_id, event, action)
		VALUES ($1, $2, NULLIF($3, ''))
		ON CONFLICT (delivery_id) DO NOTHING`, c.ID, c.Event, c.Action)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrDeliverySeen
		}
		return fmt.Errorf("github: claim delivery %s: %w", c.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrDeliverySeen
	}
	return nil
}

// LinkedIssue is the github_issue_link row a delivery was matched to.
type LinkedIssue struct {
	WorkItemID        string
	Owner, Repository string
	IssueNumber       int
	NodeID            *string
	LinkState         string
	GitHubState       string
	BoardStatus       *string
	// BoardStatusRaw is the column name as GitHub spells it.
	BoardStatusRaw     *string
	BoardProjectNumber *int
	GitHubUpdatedOn    *time.Time
}

// IssueSnapshot is the issue as an issues delivery reports it.
type IssueSnapshot struct {
	WorkItemID  string
	Title       string // already cut to the work_item.subject column; "" leaves the subject alone
	State       string // OPEN or CLOSED
	StateReason string
	Labels      []string
	// Priority and Category are derived from Labels by the caller; "" clears them.
	Priority, Category string
	UpdatedOn          *time.Time
	ClosedOn           *time.Time
	// ContentChanged (an issues "edited" delivery) stamps github_issue_link.content_changed_on
	// in the snapshot's transaction.
	ContentChanged bool

	// RecordStateEvent (a closed or reopened delivery) records a status event when
	// the open/closed state changed, keyed by DedupeKey.
	RecordStateEvent bool
	DedupeKey, Actor string
	OccurredAt       time.Time
}

// SnapshotOutcome says what ApplyIssueSnapshot did.
type SnapshotOutcome struct {
	// Stale is true when the delivery is older than what is stored: only
	// last_synced_on moved.
	Stale        bool
	StateChanged bool
	EventWritten bool
	// EventNewest is true when EventWritten and no stored status event is later than
	// the one written (the same ordering the SLA engine rebuilds by).
	EventNewest bool
	// PriorityChanged is true when the stored product priority differs after the write.
	PriorityChanged bool
}

// StatusEventInput is one work_item_status_event row.
type StatusEventInput struct {
	WorkItemID string
	From       *string
	To         string
	WaitsOn    string
	OccurredAt time.Time
	Actor      string
	Source     string
	// DedupeKey is unique across all sources (a webhook's delivery id; a timeline
	// event node id for reconciliation and backfill).
	DedupeKey string
	RawStatus string
}

// BoardStatusParams is a board Status change to record.
type BoardStatusParams struct {
	WorkItemID    string
	ProjectNumber int
	ItemID        string
	RawStatus     string
	DedupeKey     string
	Source        string
	Actor         string
	OccurredAt    time.Time
}

// BoardStatusOutcome says what RecordBoardStatus did.
type BoardStatusOutcome struct {
	// Inserted is true when the event row was new, Applied when the link's board
	// columns moved (false for an out-of-order event older than the latest).
	Inserted, Applied bool
	// Adopted is true when the delivery corrected a reconciliation's synthetic
	// event instead of inserting a new one (nothing inserted, the timeline moved).
	Adopted bool
	Status  string
}

// BoardStatus is the board status map's reading of a raw column name.
type BoardStatus struct {
	Status  string
	WaitsOn string
	// Mapped is false for a column the map does not know (status OTHER).
	Mapped bool
}

// ProductDiscussionSyncRepository is what the inbound webhook branch reads and writes.
type ProductDiscussionSyncRepository interface {
	// LinkByIssue and LinkByNodeID find the link a delivery concerns; (nil, nil)
	// when there is none, which sends the delivery down the customer-repository path.
	LinkByIssue(ctx context.Context, owner, repository string, number int) (*LinkedIssue, error)
	LinkByNodeID(ctx context.Context, nodeID string) (*LinkedIssue, error)
	// IsTrackingBoard reports whether projectNumber is the board of a
	// product_repo_mapping row for owner/repository.
	IsTrackingBoard(ctx context.Context, owner, repository string, projectNumber int) (bool, error)

	ApplyIssueSnapshot(ctx context.Context, s IssueSnapshot) (SnapshotOutcome, error)
	// SetLinkState marks the link DELETED or TRANSFERRED (history is kept).
	SetLinkState(ctx context.Context, workItemID, state string) error

	// RecordComment applies an issue_comment delivery: content_changed_on moves, and a
	// qualifying created reply may set first_response_on. Nothing of the comment is stored.
	RecordComment(ctx context.Context, d CommentDelivery) (FirstResponseOutcome, error)
	// MarkContentChanged stamps content_changed_on alone (a delivery that is otherwise ignored).
	MarkContentChanged(ctx context.Context, workItemID string) error

	// RecordBoardStatus maps the raw status, writes the status event and moves the
	// link's board columns.
	RecordBoardStatus(ctx context.Context, p BoardStatusParams) (BoardStatusOutcome, error)
	// RecordBoardItem stores the board item id and project number only.
	RecordBoardItem(ctx context.Context, workItemID, itemID string, projectNumber int) error
}

type productDiscussionSyncRepo struct {
	db *Scoped
}

// NewProductDiscussionSyncRepository returns the Postgres implementation.
func NewProductDiscussionSyncRepository(db *Scoped) ProductDiscussionSyncRepository {
	return &productDiscussionSyncRepo{db: db}
}

const linkedIssueColumns = `work_item_id::TEXT, owner, repository, issue_number, node_id, link_state, github_state,
		board_status, board_status_raw, board_project_number, github_updated_on`

func scanLinkedIssue(row pgx.Row) (*LinkedIssue, error) {
	var l LinkedIssue
	err := row.Scan(&l.WorkItemID, &l.Owner, &l.Repository, &l.IssueNumber, &l.NodeID, &l.LinkState, &l.GitHubState,
		&l.BoardStatus, &l.BoardStatusRaw, &l.BoardProjectNumber, &l.GitHubUpdatedOn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan github issue link: %w", err)
	}
	return &l, nil
}

// LinkByIssue implements ProductDiscussionSyncRepository.
func (r *productDiscussionSyncRepo) LinkByIssue(ctx context.Context, owner, repository string, number int) (*LinkedIssue, error) {
	ctx = WithSystemIdentity(ctx)
	return scanLinkedIssue(r.db.QueryRow(ctx, `
		SELECT `+linkedIssueColumns+` FROM github_issue_link
		 WHERE lower(owner) = lower($1) AND lower(repository) = lower($2) AND issue_number = $3`, owner, repository, number))
}

// LinkByNodeID implements ProductDiscussionSyncRepository.
func (r *productDiscussionSyncRepo) LinkByNodeID(ctx context.Context, nodeID string) (*LinkedIssue, error) {
	if nodeID == "" {
		return nil, nil
	}
	ctx = WithSystemIdentity(ctx)
	return scanLinkedIssue(r.db.QueryRow(ctx, `SELECT `+linkedIssueColumns+` FROM github_issue_link WHERE node_id = $1`, nodeID))
}

// IsTrackingBoard implements ProductDiscussionSyncRepository. Any mapping row for the
// repository counts, active or not, as the manual link does.
func (r *productDiscussionSyncRepo) IsTrackingBoard(ctx context.Context, owner, repository string, projectNumber int) (bool, error) {
	ctx = WithSystemIdentity(ctx)
	var ok bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM product_repo_mapping
		                WHERE lower(btrim(owner)) = lower(btrim($1)) AND lower(btrim(repository)) = lower(btrim($2)) AND board_project_number = $3)`,
		owner, repository, projectNumber).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check tracking board: %w", err)
	}
	return ok, nil
}

// lockLink reads the link row FOR UPDATE; the writers of one issue serialise on it. It returns the
// issue's GitHub state, the link's own state (link_state, which a writer re-checks after the lock:
// a webhook may have moved it since the caller looked), the board status and github_updated_on.
func lockLink(ctx context.Context, tx pgx.Tx, workItemID string) (githubState, linkState string, boardStatus *string, updatedOn *time.Time, err error) {
	err = tx.QueryRow(ctx, `
		SELECT github_state, link_state, board_status, github_updated_on FROM github_issue_link WHERE work_item_id = $1::uuid FOR UPDATE`,
		workItemID).Scan(&githubState, &linkState, &boardStatus, &updatedOn)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil, nil, ErrProductDiscussionLinkNotFound
	}
	if err != nil {
		return "", "", nil, nil, fmt.Errorf("lock github issue link: %w", err)
	}
	return githubState, linkState, boardStatus, updatedOn, nil
}

// touchLink records that the link was synced now, and moves github_updated_on
// forward (never back) when updatedOn is set. Only a writer that applied the
// issue fields may pass updatedOn: github_updated_on is the watermark
// ApplyIssueSnapshot compares an issues delivery against, so comment deliveries
// pass nil.
func touchLink(ctx context.Context, tx pgx.Tx, workItemID string, updatedOn *time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE github_issue_link
		   SET last_synced_on = NOW(), updated_on = NOW(),
		       github_updated_on = GREATEST(github_updated_on, $2::timestamptz)
		 WHERE work_item_id = $1::uuid`, workItemID, updatedOn); err != nil {
		return fmt.Errorf("touch github issue link: %w", err)
	}
	return nil
}

// ApplyIssueSnapshot implements ProductDiscussionSyncRepository.
func (r *productDiscussionSyncRepo) ApplyIssueSnapshot(ctx context.Context, s IssueSnapshot) (SnapshotOutcome, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (SnapshotOutcome, error) {
		if err := claimDeliveryInTx(ctx, tx); err != nil {
			return SnapshotOutcome{}, err
		}
		var out SnapshotOutcome
		prevState, linkState, prevBoard, storedUpdated, err := lockLink(ctx, tx, s.WorkItemID)
		if err != nil {
			return out, err
		}
		if linkState != LinkStateActive {
			return out, ErrProductDiscussionLinkInactive
		}
		if s.ContentChanged {
			if err := markContentChangedInTx(ctx, tx, s.WorkItemID); err != nil {
				return out, err
			}
		}
		// Deliveries can arrive out of order; every one carries the whole issue, so an
		// older one must not overwrite a newer.
		if s.UpdatedOn != nil && storedUpdated != nil && s.UpdatedOn.Before(*storedUpdated) {
			out.Stale = true
			return out, touchLink(ctx, tx, s.WorkItemID, nil)
		}
		// GitHub stamps updated_at to the second, so a closed issue that is labeled in
		// the same second carries the same instant, and the order of the two deliveries
		// is unknown. A delivery at the stored instant may still update title, labels
		// and priority, but only a closed or reopened one may change the open/closed
		// state, its reason or the close date.
		stateMayChange := s.RecordStateEvent || s.UpdatedOn == nil || storedUpdated == nil || s.UpdatedOn.After(*storedUpdated)
		if s.Title != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE work_item SET subject = $2, updated_on = NOW(), updated_by = $3
				 WHERE id = $1::uuid AND subject IS DISTINCT FROM $2`, s.WorkItemID, s.Title, githubSyncActor); err != nil {
				return out, fmt.Errorf("update product discussion subject: %w", err)
			}
		}
		labels := s.Labels
		if labels == nil {
			labels = []string{}
		}
		labelsJSON, err := json.Marshal(labels)
		if err != nil {
			return out, fmt.Errorf("marshal labels: %w", err)
		}
		state := s.State
		if (state != "OPEN" && state != "CLOSED") || !stateMayChange {
			state = prevState
		}
		if _, err := tx.Exec(ctx, `
			UPDATE github_issue_link
			   SET labels = $2::jsonb, github_state = $3::text,
			       state_reason = CASE WHEN $7::boolean THEN NULLIF($4, '') ELSE state_reason END,
			       github_closed_on = CASE WHEN NOT $7::boolean THEN github_closed_on
			                               WHEN $3::text = 'OPEN' THEN NULL
			                               ELSE COALESCE($5::timestamptz, github_closed_on) END,
			       github_updated_on = COALESCE($6::timestamptz, github_updated_on),
			       last_synced_on = NOW(), updated_on = NOW()
			 WHERE work_item_id = $1::uuid`,
			s.WorkItemID, labelsJSON, state, s.StateReason, s.ClosedOn, s.UpdatedOn, stateMayChange); err != nil {
			return out, fmt.Errorf("update github issue link: %w", err)
		}
		var prevPriority *string
		if err := tx.QueryRow(ctx, `SELECT priority FROM product_discussion WHERE id = $1::uuid`, s.WorkItemID).Scan(&prevPriority); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, fmt.Errorf("read product discussion priority: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE product_discussion SET priority = NULLIF($2, ''), category = NULLIF($3, '') WHERE id = $1::uuid`,
			s.WorkItemID, truncateColumn(s.Priority, 50), truncateColumn(s.Category, 100)); err != nil {
			return out, fmt.Errorf("update product discussion labels: %w", err)
		}
		prev := ""
		if prevPriority != nil {
			prev = *prevPriority
		}
		out.PriorityChanged = prev != truncateColumn(s.Priority, 50)
		out.StateChanged = state != prevState
		if out.StateChanged && s.RecordStateEvent {
			if out.EventWritten, err = insertStateEventInTx(ctx, tx, s.WorkItemID, state, prevBoard, s.OccurredAt, s.Actor, StatusSourceWebhook, s.DedupeKey); err != nil {
				return out, err
			}
			if out.EventWritten {
				if out.EventNewest, err = isNewestStatusEvent(ctx, tx, s.WorkItemID, s.OccurredAt); err != nil {
					return out, err
				}
			}
		} else if out.StateChanged {
			// The flip was seen through a delivery that is not closed/reopened: record it
			// once, at a fixed instant, so the history and the open rule know about it.
			var at time.Time
			if out.EventWritten, at, err = recordStateFlipInTx(ctx, tx, s.WorkItemID, state, prevBoard, s.ClosedOn, s.UpdatedOn, s.Actor, StatusSourceWebhook); err != nil {
				return out, err
			}
			if out.EventWritten {
				if out.EventNewest, err = isNewestStatusEvent(ctx, tx, s.WorkItemID, at); err != nil {
					return out, err
				}
			}
		}
		return out, nil
	})
}

func truncateColumn(v string, n int) string {
	r := []rune(v)
	if len(r) <= n {
		return v
	}
	return string(r[:n])
}

// SetLinkState implements ProductDiscussionSyncRepository.
func (r *productDiscussionSyncRepo) SetLinkState(ctx context.Context, workItemID, state string) error {
	ctx = WithSystemIdentity(ctx)
	return r.db.InTx(ctx, func(tx pgx.Tx) error {
		if err := claimDeliveryInTx(ctx, tx); err != nil {
			return err
		}
		if _, _, _, _, err := lockLink(ctx, tx, workItemID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE github_issue_link SET link_state = $2, last_synced_on = NOW(), updated_on = NOW()
			 WHERE work_item_id = $1::uuid`, workItemID, state); err != nil {
			return fmt.Errorf("set github issue link state: %w", err)
		}
		return nil
	})
}

// SetLinkStateIf is SetLinkState as a compare-and-set: the state moves from `from` to `to` only
// while the link is still in `from` (a concurrent webhook may have changed it), and false means
// nothing was written. from == to stamps last_synced_on of a link still in that state.
func (r *productDiscussionSyncRepo) SetLinkStateIf(ctx context.Context, workItemID, from, to string) (bool, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (bool, error) {
		if err := claimDeliveryInTx(ctx, tx); err != nil {
			return false, err
		}
		if _, _, _, _, err := lockLink(ctx, tx, workItemID); err != nil {
			return false, err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE github_issue_link SET link_state = $3, last_synced_on = NOW(), updated_on = NOW()
			 WHERE work_item_id = $1::uuid AND link_state = $2`, workItemID, from, to)
		if err != nil {
			return false, fmt.Errorf("set github issue link state if: %w", err)
		}
		return tag.RowsAffected() > 0, nil
	})
}

// InsertStatusEvent writes one status event inside tx; false when its dedupe key
// is already recorded (nothing is changed then).
func InsertStatusEvent(ctx context.Context, tx pgx.Tx, in StatusEventInput) (bool, error) {
	if strings.TrimSpace(in.DedupeKey) == "" {
		return false, errors.New("status event needs a dedupe key")
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO work_item_status_event (work_item_id, from_status, to_status, waits_on, occurred_on, actor, source, dedupe_key, raw_status)
		VALUES ($1::uuid, $2, $3, $4, $5, NULLIF($6, ''), $7, $8, NULLIF($9, ''))
		ON CONFLICT (dedupe_key) DO NOTHING`,
		in.WorkItemID, in.From, in.To, in.WaitsOn, in.OccurredAt, in.Actor, in.Source, in.DedupeKey, in.RawStatus)
	if err != nil {
		return false, fmt.Errorf("insert status event: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// insertStateEventInTx writes the GitHub CLOSED (toState "CLOSED") or REOPENED
// status event. RawStatus stays empty (NULL) so the open rule counts it.
func insertStateEventInTx(ctx context.Context, tx pgx.Tx, workItemID, toState string, prevBoard *string, at time.Time, actor, source, dedupeKey string) (bool, error) {
	ev := StatusEventInput{WorkItemID: workItemID, OccurredAt: at, Actor: actor, Source: source, DedupeKey: dedupeKey}
	if toState == "CLOSED" {
		ev.From, ev.To, ev.WaitsOn = prevBoard, StatusClosed, WaitsOnNobody
	} else {
		closed := StatusClosed
		ev.From, ev.To, ev.WaitsOn = &closed, StatusReopened, WaitsOnProductTeam
	}
	return InsertStatusEvent(ctx, tx, ev)
}

// recordStateFlipInTx records an open/closed flip that no closed/reopened
// delivery carried (a snapshot from another delivery, or a reconciliation). The
// event gets a fixed instant (the close date or the issue's update time, never
// in the future and never before the work item's latest status event) and a key
// derived from the work item, state and instant, so seeing the same flip again
// writes nothing. It returns whether an event was written and its instant.
func recordStateFlipInTx(ctx context.Context, tx pgx.Tx, workItemID, toState string, prevBoard *string, closedOn, updatedOn *time.Time, actor, source string) (bool, time.Time, error) {
	// "Now" is the database clock, as elsewhere in the reconcile: it is part of the
	// dedupe key, so replicas whose clocks differ must still agree on it.
	var latest *time.Time
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT MAX(occurred_on), clock_timestamp() FROM work_item_status_event WHERE work_item_id = $1::uuid`, workItemID).Scan(&latest, &now); err != nil {
		return false, time.Time{}, fmt.Errorf("read latest status event: %w", err)
	}
	now = now.UTC()
	at := now
	if toState == "CLOSED" && closedOn != nil {
		at = *closedOn
	} else if updatedOn != nil {
		at = *updatedOn
	}
	at = at.UTC().Truncate(time.Second)
	if at.After(now) {
		at = now.Truncate(time.Second)
	}
	if latest != nil && at.Before(*latest) {
		at = latest.UTC().Truncate(time.Second)
		if at.Before(*latest) {
			at = at.Add(time.Second)
		}
	}
	kind := StatusReopened
	if toState == "CLOSED" {
		kind = StatusClosed
	}
	key := fmt.Sprintf("state:%s:%s:%s", workItemID, kind, at.Format(time.RFC3339))
	written, err := insertStateEventInTx(ctx, tx, workItemID, toState, prevBoard, at, actor, source, key)
	return written, at, err
}

// isNewestStatusEvent reports whether no status event of the work item is later than at.
func isNewestStatusEvent(ctx context.Context, tx pgx.Tx, workItemID string, at time.Time) (bool, error) {
	var newest bool
	if err := tx.QueryRow(ctx, `
		SELECT NOT EXISTS (SELECT 1 FROM work_item_status_event WHERE work_item_id = $1::uuid AND occurred_on > $2::timestamptz)`,
		workItemID, at).Scan(&newest); err != nil {
		return false, fmt.Errorf("read newest status event: %w", err)
	}
	return newest, nil
}

// boardStatusEntry is one project board column the portal knows.
type boardStatusEntry struct {
	Raw        string
	Status     string
	WaitsOn    string
	IsTerminal bool
}

// boardStatusMap is the one global map from a project board column, as GitHub spells it,
// to the normalised status. A column that is not here is OTHER (ResolveBoardStatus).
// Adding a column is a code change.
var boardStatusMap = []boardStatusEntry{
	{"Open", "OPEN", WaitsOnProductTeam, false},
	{"In Progress", "IN_PROGRESS", WaitsOnProductTeam, false},
	{"WOW", "WAITING_ON_PRODUCT_TEAM", WaitsOnProductTeam, false},
	{"WOC", "WAITING_ON_CS", "CS", false},
	{"Resolved", "RESOLVED", WaitsOnNobody, true},
	{"Reopened", StatusReopened, WaitsOnProductTeam, false},
}

// ResolveBoardStatus reads a raw board column through boardStatusMap (case and
// surrounding spaces ignored). An unknown column is OTHER, waiting on the product
// team, and Mapped is false.
func ResolveBoardStatus(raw string) BoardStatus {
	key := strings.ToLower(strings.TrimSpace(raw))
	for _, e := range boardStatusMap {
		if strings.ToLower(e.Raw) == key {
			return BoardStatus{Status: e.Status, WaitsOn: e.WaitsOn, Mapped: true}
		}
	}
	return BoardStatus{Status: StatusOther, WaitsOn: WaitsOnProductTeam}
}

// timelineBoardEventRecorded reports whether the move to raw at about at is
// already recorded from the board's own timeline (a reconciliation or a
// backfill), with no board event of another column between that event and at.
// A delivery-sourced event never matches, so two real moves into the same
// column within the tolerance are both recorded.
func timelineBoardEventRecorded(ctx context.Context, tx pgx.Tx, workItemID, raw string, at time.Time) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1 FROM work_item_status_event e
		   WHERE e.work_item_id = $1::uuid AND e.raw_status IS NOT NULL
		     AND e.source IN ($5, $6)
		     AND lower(btrim(e.raw_status)) = lower(btrim($2))
		     AND e.occurred_on BETWEEN $3::timestamptz - make_interval(secs => $4::float8)
		                           AND $3::timestamptz + make_interval(secs => $4::float8)
		     AND NOT EXISTS (
		       SELECT 1 FROM work_item_status_event o
		        WHERE o.work_item_id = e.work_item_id AND o.raw_status IS NOT NULL
		          AND lower(btrim(o.raw_status)) <> lower(btrim($2))
		          AND o.occurred_on > LEAST(e.occurred_on, $3::timestamptz)
		          AND o.occurred_on < GREATEST(e.occurred_on, $3::timestamptz)))`,
		workItemID, raw, at, statusEventTolerance.Seconds(), StatusSourceReconcile, StatusSourceBackfill).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check timeline board event: %w", err)
	}
	return ok, nil
}

// RecordBoardStatus implements ProductDiscussionSyncRepository.
func (r *productDiscussionSyncRepo) RecordBoardStatus(ctx context.Context, p BoardStatusParams) (BoardStatusOutcome, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (BoardStatusOutcome, error) {
		if err := claimDeliveryInTx(ctx, tx); err != nil {
			return BoardStatusOutcome{}, err
		}
		var out BoardStatusOutcome
		_, linkState, prev, _, err := lockLink(ctx, tx, p.WorkItemID)
		if err != nil {
			return out, err
		}
		if linkState != LinkStateActive {
			return out, ErrProductDiscussionLinkInactive
		}
		mapped := ResolveBoardStatus(p.RawStatus)
		out.Status = mapped.Status
		// The newest board event already recorded (the GitHub close/reopen events carry
		// no raw status), to tell an out-of-order delivery from a new move.
		var latest *time.Time
		if err := tx.QueryRow(ctx, `
			SELECT MAX(occurred_on) FROM work_item_status_event WHERE work_item_id = $1::uuid AND raw_status IS NOT NULL`,
			p.WorkItemID).Scan(&latest); err != nil {
			return out, fmt.Errorf("read latest board event: %w", err)
		}
		outOfOrder := latest != nil && p.OccurredAt.Before(*latest)
		from := prev
		if outOfOrder {
			// An older move was not made from where the link stands now: it was made from
			// the status the latest board event before it moved to (none: no from).
			from = nil
			var before string
			err := tx.QueryRow(ctx, `
				SELECT to_status FROM work_item_status_event
				 WHERE work_item_id = $1::uuid AND raw_status IS NOT NULL AND occurred_on < $2
				 ORDER BY occurred_on DESC, created_on DESC LIMIT 1`, p.WorkItemID, p.OccurredAt).Scan(&before)
			if err == nil {
				from = &before
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return out, fmt.Errorf("read previous board event: %w", err)
			}
		}
		// A reconciliation that found the link in this column before the delivery
		// arrived recorded the move with its own time (a synthetic event, key
		// reconcile:...). The delivery carries the real time: correct that event
		// instead of recording the move twice.
		if merged, err := adoptSyntheticEvent(ctx, tx, p, mapped.Status, from); err != nil || merged {
			if merged {
				out.Adopted = true
				err = touchLink(ctx, tx, p.WorkItemID, nil)
			}
			return out, err
		}
		// The same move may already be recorded from the board's timeline (a
		// reconciliation or backfill, keyed by the timeline node id): match it by
		// tolerance instead of recording the move twice.
		// Only a timeline event with no other column in between counts: a real
		// move back to a column the card left a moment ago is a new move.
		if seen, err := timelineBoardEventRecorded(ctx, tx, p.WorkItemID, p.RawStatus, p.OccurredAt); err != nil {
			return out, err
		} else if seen {
			if outOfOrder {
				return out, nil
			}
			// The move is the newest one: keep the link in step with it.
			if _, err := tx.Exec(ctx, `
				UPDATE github_issue_link
				   SET board_status_raw = $2, board_status = $3, board_item_id = COALESCE(NULLIF($4, ''), board_item_id),
				       board_project_number = $5, last_synced_on = NOW(), updated_on = NOW()
				 WHERE work_item_id = $1::uuid
				   AND (board_status IS DISTINCT FROM $3 OR board_status_raw IS DISTINCT FROM $2)`,
				p.WorkItemID, p.RawStatus, mapped.Status, p.ItemID, p.ProjectNumber); err != nil {
				return out, fmt.Errorf("update github issue link board status: %w", err)
			}
			return out, nil
		}
		out.Inserted, err = InsertStatusEvent(ctx, tx, StatusEventInput{
			WorkItemID: p.WorkItemID, From: from, To: mapped.Status, WaitsOn: mapped.WaitsOn,
			OccurredAt: p.OccurredAt, Actor: p.Actor, Source: p.Source, DedupeKey: p.DedupeKey, RawStatus: p.RawStatus,
		})
		if err != nil || !out.Inserted {
			return out, err
		}
		if outOfOrder {
			return out, touchLink(ctx, tx, p.WorkItemID, nil)
		}
		out.Applied = true
		if _, err := tx.Exec(ctx, `
			UPDATE github_issue_link
			   SET board_status_raw = $2, board_status = $3, board_item_id = COALESCE(NULLIF($4, ''), board_item_id),
			       board_project_number = $5, last_synced_on = NOW(), updated_on = NOW()
			 WHERE work_item_id = $1::uuid`,
			p.WorkItemID, p.RawStatus, mapped.Status, p.ItemID, p.ProjectNumber); err != nil {
			return out, fmt.Errorf("update github issue link board status: %w", err)
		}
		return out, nil
	})
}

// syntheticEventWindow is how much later than the real move a reconciliation's
// synthetic event may be stamped and still be taken for that move.
const syntheticEventWindow = 24 * time.Hour

// adoptSyntheticEvent moves a reconciliation's synthetic status event (source
// RECONCILE, key reconcile:...) to the time of the webhook's move when it is the
// same move: the same status and raw column, stamped later than the webhook's
// time and within syntheticEventWindow of it. from, when known, replaces the
// event's from_status. It reports whether an event was adopted.
func adoptSyntheticEvent(ctx context.Context, tx pgx.Tx, p BoardStatusParams, to string, from *string) (bool, error) {
	var id string
	err := tx.QueryRow(ctx, `
		SELECT id::TEXT FROM work_item_status_event
		 WHERE work_item_id = $1::uuid AND source = 'RECONCILE' AND dedupe_key LIKE 'reconcile:%'
		   AND to_status = $2 AND raw_status IS NOT NULL AND lower(btrim(raw_status)) = lower(btrim($3))
		   AND occurred_on > $4::timestamptz AND occurred_on <= $4::timestamptz + make_interval(secs => $5::float8)
		 ORDER BY occurred_on LIMIT 1 FOR UPDATE`,
		p.WorkItemID, to, p.RawStatus, p.OccurredAt, syntheticEventWindow.Seconds()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find synthetic board event: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE work_item_status_event SET occurred_on = $2, from_status = COALESCE($3, from_status) WHERE id = $1::uuid`,
		id, p.OccurredAt, from); err != nil {
		return false, fmt.Errorf("correct synthetic board event: %w", err)
	}
	return true, nil
}

// RecordBoardItem implements ProductDiscussionSyncRepository.
func (r *productDiscussionSyncRepo) RecordBoardItem(ctx context.Context, workItemID, itemID string, projectNumber int) error {
	ctx = WithSystemIdentity(ctx)
	return r.db.InTx(ctx, func(tx pgx.Tx) error {
		if err := claimDeliveryInTx(ctx, tx); err != nil {
			return err
		}
		_, linkState, _, _, err := lockLink(ctx, tx, workItemID)
		if err != nil {
			return err
		}
		if linkState != LinkStateActive {
			return ErrProductDiscussionLinkInactive
		}
		if _, err := tx.Exec(ctx, `
			UPDATE github_issue_link
			   SET board_item_id = $2, board_project_number = $3, last_synced_on = NOW(), updated_on = NOW()
			 WHERE work_item_id = $1::uuid`, workItemID, itemID, projectNumber); err != nil {
			return fmt.Errorf("record board item: %w", err)
		}
		return nil
	})
}

// CommentDelivery is an issue_comment delivery about a linked product discussion.
// Nothing of the comment is stored: the delivery moves content_changed_on and,
// for a qualifying new reply, first_response_on.
type CommentDelivery struct {
	WorkItemID string
	// Reply is set only for a created comment whose sender and author are not the
	// portal's own accounts; it is then checked against the portal's own commands
	// (an echo never counts) and may set first_response_on.
	Reply *FirstResponseComment
	// EchoOnly: Reply is the portal's own account's comment. It is only matched against
	// the portal's pending commands (adopted when one matches); first_response_on is
	// never written.
	EchoOnly bool
}

// FirstResponseComment is one GitHub comment considered as the issue's first reply.
type FirstResponseComment struct {
	WorkItemID string
	CommentID  int64
	Body       string
	Author     string // GitHub login
	CreatedOn  time.Time
}

// FirstResponseOutcome says what considering a comment as a first reply did.
type FirstResponseOutcome struct {
	// Echo is true when the comment is the portal's own (a command carries its id, or
	// its body matches a pending ADD_COMMENT command, which is adopted): it does not count.
	Echo bool
	// Changed is true when first_response_on (and first_response_by) moved.
	Changed bool
	// Inactive is true when the link is no longer ACTIVE: nothing was written.
	Inactive bool
}

// IsBracketBotLogin reports whether a GitHub login ends with [bot] (case-insensitive): an app
// account. Its comments never count as an issue's first reply.
func IsBracketBotLogin(login string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(login)), "[bot]")
}

// recordFirstResponseInTx applies a comment that may be the issue's first reply: an
// echo of a portal comment is adopted and ignored, any other lowers first_response_on
// to the comment's creation time when it is earlier than the stored one (or none is
// stored). The caller holds the link lock and has already left bots out.
func recordFirstResponseInTx(ctx context.Context, tx pgx.Tx, c FirstResponseComment) (FirstResponseOutcome, error) {
	var out FirstResponseOutcome
	echo, err := PortalCommandEchoByID(ctx, tx, c.WorkItemID, c.CommentID)
	if err != nil {
		return out, err
	}
	if !echo {
		if echo, err = AdoptPendingPortalCommand(ctx, tx, c.WorkItemID, c.Body, c.CommentID); err != nil {
			return out, err
		}
	}
	if !echo {
		// A second copy of a delivered portal comment (a retry posted it twice).
		if echo, err = PortalCommandEchoByBodyHash(ctx, tx, c.WorkItemID, c.Body); err != nil {
			return out, err
		}
	}
	if echo {
		out.Echo = true
		return out, nil
	}
	// A GitHub App's or Actions' own comment (login ending in [bot]) is automation, never a reply.
	if IsBracketBotLogin(c.Author) {
		return out, nil
	}
	created := c.CreatedOn
	if created.IsZero() {
		created = time.Now().UTC()
	}
	tag, err := tx.Exec(ctx, `
		UPDATE github_issue_link
		   SET first_response_on = $2::timestamptz, first_response_by = NULLIF($3::text, ''), updated_on = NOW()
		 WHERE work_item_id = $1::uuid AND (first_response_on IS NULL OR first_response_on > $2::timestamptz)`,
		c.WorkItemID, created, truncateColumn(c.Author, 255))
	if err != nil {
		return out, fmt.Errorf("set first response: %w", err)
	}
	out.Changed = tag.RowsAffected() == 1
	return out, nil
}

// RecordComment implements ProductDiscussionSyncRepository.
func (r *productDiscussionSyncRepo) RecordComment(ctx context.Context, d CommentDelivery) (FirstResponseOutcome, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (FirstResponseOutcome, error) {
		if err := claimDeliveryInTx(ctx, tx); err != nil {
			return FirstResponseOutcome{}, err
		}
		// The writers of one issue serialise on the link lock.
		_, linkState, _, _, err := lockLink(ctx, tx, d.WorkItemID)
		if err != nil {
			return FirstResponseOutcome{}, err
		}
		if linkState != LinkStateActive {
			return FirstResponseOutcome{}, ErrProductDiscussionLinkInactive
		}
		if err := markContentChangedInTx(ctx, tx, d.WorkItemID); err != nil {
			return FirstResponseOutcome{}, err
		}
		if d.Reply == nil {
			return FirstResponseOutcome{}, nil
		}
		c := *d.Reply
		c.WorkItemID = d.WorkItemID
		if d.EchoOnly {
			echo, err := PortalCommandEchoByID(ctx, tx, c.WorkItemID, c.CommentID)
			if err == nil && !echo {
				echo, err = AdoptPendingPortalCommand(ctx, tx, c.WorkItemID, c.Body, c.CommentID)
			}
			return FirstResponseOutcome{Echo: echo}, err
		}
		return recordFirstResponseInTx(ctx, tx, c)
	})
}

// RecordFirstResponseCandidate implements ProductDiscussionReconcileRepository's
// first-response pass: the comment is considered under the link lock, with no
// delivery row.
func (r *productDiscussionSyncRepo) RecordFirstResponseCandidate(ctx context.Context, c FirstResponseComment) (FirstResponseOutcome, error) {
	ctx = WithSystemIdentity(ctx)
	return InTxReturning(ctx, r.db, func(tx pgx.Tx) (FirstResponseOutcome, error) {
		_, linkState, _, _, err := lockLink(ctx, tx, c.WorkItemID)
		if err != nil {
			return FirstResponseOutcome{}, err
		}
		if linkState != LinkStateActive {
			return FirstResponseOutcome{Inactive: true}, nil
		}
		return recordFirstResponseInTx(ctx, tx, c)
	})
}

// MarkContentChanged implements ProductDiscussionSyncRepository.
func (r *productDiscussionSyncRepo) MarkContentChanged(ctx context.Context, workItemID string) error {
	ctx = WithSystemIdentity(ctx)
	return r.db.InTx(ctx, func(tx pgx.Tx) error { return markContentChangedInTx(ctx, tx, workItemID) })
}

// markContentChangedInTx stamps content_changed_on: the issue's body or a comment
// changed on GitHub, so a cached copy of either is stale.
func markContentChangedInTx(ctx context.Context, tx pgx.Tx, workItemID string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE github_issue_link SET content_changed_on = NOW(), updated_on = NOW() WHERE work_item_id = $1::uuid`, workItemID); err != nil {
		return fmt.Errorf("mark github content changed: %w", err)
	}
	return nil
}
