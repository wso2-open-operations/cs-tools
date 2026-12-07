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
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// SMEGitIssueObservation is what one GitHub issues or issue_comment delivery
// says about an issue.
type SMEGitIssueObservation struct {
	// Repository is "owner/name", any letter case.
	Repository string
	Number     int
	// NodeID is the issue's GraphQL node id, which project board events name
	// it by; empty when the delivery had none.
	NodeID      string
	AuthorLogin string
	// State is GitHub's "open" or "closed".
	State     string
	Assignees []string
	// UpdatedAt is the issue's updated_at; zero when the delivery had none.
	UpdatedAt time.Time
}

// SMEGitIssueBoardObservation is what one projects_v2_item delivery (from an
// organization webhook) says about an issue's item on a project board.
type SMEGitIssueBoardObservation struct {
	ItemNodeID    string
	IssueNodeID   string
	ProjectNodeID string
	// Removed is true when the item was deleted or archived, false when it
	// was added, converted or restored, nil when the delivery does not say.
	Removed *bool
	// UpdatedAt is the item's updated_at; zero when the delivery had none.
	UpdatedAt time.Time
	// Field is the single-select field the delivery changed, if any.
	Field *SMEGitIssueBoardFieldChange
	// Draft is true for a draft item (no issue yet): IssueNodeID is empty and
	// the event is held under the item until the draft is converted.
	Draft bool
	// Converted is true when the delivery converted a draft item into the
	// issue IssueNodeID: what was held for the draft moves to the issue.
	Converted bool
}

// SMEGitIssueBoardFieldChange is a single-select field's new value: the
// option's name, empty when the field was cleared.
type SMEGitIssueBoardFieldChange struct {
	FieldNodeID string
	FieldName   string
	Value       string
	// RenameOnly is set for an edit to a field not named Status: it records
	// the field's name as of the delivery (a renamed Status field stops
	// counting) and creates no value, but orders its value into one the item
	// already has for the field (recordRenameOnly).
	RenameOnly bool
}

// smeGitIssueInProgress is the board option that, with an assignee, takes
// the issue; compared ignoring case and surrounding spaces.
const smeGitIssueInProgress = "in progress"

// smeGitIssueStatusField is the only board field whose option counts: a
// field of another name set to "In Progress" does not take the issue.
// Compared ignoring case and surrounding spaces.
const smeGitIssueStatusField = "status"

// smeGitIssueBoardPendingTTL is how long a board event for an issue not yet
// recorded (or a draft not yet converted) is held: GitHub's redelivery
// window, after which nothing more about the issue can be on its way late.
// A held event older than this is never applied.
const smeGitIssueBoardPendingTTL = "3 days"

// smeGitIssueDraftKey is the pending key of a draft item's held events.
func smeGitIssueDraftKey(itemNodeID string) string { return "draft:" + itemNodeID }

// SMEGitIssueStateRepository keeps what GitHub's webhooks told us about the
// issues in SME teams' repositories and their project board items
// (migrations 0315, 0322, 0324).
type SMEGitIssueStateRepository interface {
	// Record stores the observation when an SME team owns the repository;
	// owned is false, and nothing is written, when none does. A newer
	// UpdatedAt replaces the issue's state, author and assignees; an equal
	// one cannot be ordered, so only the assignees both name are kept and
	// the issue is closed only when both say closed (a tie never stops the
	// calls). An older one changes nothing. Board events held for the issue
	// (RecordBoard) are applied, in arrival order, once its node id is known.
	Record(ctx context.Context, o SMEGitIssueObservation) (owned bool, err error)
	// RecordBoard stores the observation when its issue is one Record
	// stored. Otherwise known is false and the observation is only held,
	// for Record to apply if the issue arrives (GitHub does not deliver in
	// order; the organization webhook sends every board's events); held
	// rows older than GitHub's redelivery window are deleted and never
	// applied. Removal and each field's value are replaced by a newer
	// UpdatedAt; an equal one cannot be ordered, so the item stays removed if
	// either says removed, and a value stays only if both agree (else it is
	// cleared): a tie never stops the calls. A field's name is the field's,
	// not a value's: every delivery that names it (a RenameOnly one too) is
	// ordered by its UpdatedAt in the same way, and at one second it stays
	// Status only when both say Status. A RenameOnly delivery also updates a
	// value the item already has for the field, stored or held, and never
	// creates one. A draft's events are held under the
	// item and move to the issue when it is converted; one delivered after
	// the conversion goes to the issue.
	RecordBoard(ctx context.Context, b SMEGitIssueBoardObservation) (known bool, err error)
	// Status reads one issue; Found is false when the webhook never told us
	// about it.
	Status(ctx context.Context, repository string, number int) (domain.SMEGitIssueStatus, error)
}

type smeGitIssueStateRepository struct{ db *Scoped }

// NewSMEGitIssueStateRepository constructs the repository.
func NewSMEGitIssueStateRepository(db *Scoped) SMEGitIssueStateRepository {
	return &smeGitIssueStateRepository{db: db}
}

// orderedAt is a delivery's own timestamp for the database: nil when it had
// none, which is then never ordered against what is stored.
func orderedAt(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

// lockIssueNode serializes Record and RecordBoard for one issue node id, so a
// board event never sees the issue as unknown, holds itself, and commits after
// Record already applied what was held (it would then be held forever).
func lockIssueNode(ctx context.Context, tx pgx.Tx, nodeID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0::bigint))`, "sme-git-issue-node:"+nodeID)
	return err
}

// Record implements SMEGitIssueStateRepository.
func (r *smeGitIssueStateRepository) Record(ctx context.Context, o SMEGitIssueObservation) (bool, error) {
	owned := false
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM sme_git_issue_team WHERE lower(repository) = lower($1))`,
			o.Repository).Scan(&owned); err != nil || !owned {
			return err
		}
		if o.NodeID != "" {
			if err := lockIssueNode(ctx, tx, o.NodeID); err != nil {
				return err
			}
		}
		assignees := o.Assignees
		if assignees == nil {
			assignees = []string{}
		}
		// A delivery with no updated_at still creates the row, but never
		// replaces one: it cannot be ordered against what is stored. GitHub's
		// updated_at is whole seconds, so two snapshots can share one; then
		// neither wins outright (see the interface), failing toward the
		// calls going on until a later delivery settles it.
		if _, err := tx.Exec(ctx, `
			INSERT INTO sme_git_issue_state AS s (repository, issue_number, node_id, author_login, state, assignees, issue_updated_at)
			VALUES (lower($1), $2, NULLIF($3, ''), $4, $5, $6, $7)
			ON CONFLICT (repository, issue_number) DO UPDATE SET
				author_login     = EXCLUDED.author_login,
				state            = CASE
				                     WHEN s.issue_updated_at IS NULL OR EXCLUDED.issue_updated_at > s.issue_updated_at THEN EXCLUDED.state
				                     WHEN s.state = 'closed' AND EXCLUDED.state = 'closed' THEN 'closed'
				                     ELSE 'open' END,
				assignees        = CASE
				                     WHEN s.issue_updated_at IS NULL OR EXCLUDED.issue_updated_at > s.issue_updated_at THEN EXCLUDED.assignees
				                     ELSE ARRAY(SELECT a FROM unnest(s.assignees) WITH ORDINALITY AS x(a, n)
				                                 WHERE a = ANY (EXCLUDED.assignees) ORDER BY n) END,
				issue_updated_at = EXCLUDED.issue_updated_at,
				updated_on       = NOW()
			WHERE EXCLUDED.issue_updated_at IS NOT NULL
			  AND (s.issue_updated_at IS NULL OR EXCLUDED.issue_updated_at >= s.issue_updated_at)`,
			o.Repository, o.Number, o.NodeID, o.AuthorLogin, o.State, assignees, orderedAt(o.UpdatedAt)); err != nil {
			return err
		}
		// The node id never changes for an issue, so any delivery that has
		// it may fill it in, ordered or not.
		if o.NodeID == "" {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE sme_git_issue_state SET node_id = $3, updated_on = NOW()
			 WHERE repository = lower($1) AND issue_number = $2 AND node_id IS DISTINCT FROM $3`,
			o.Repository, o.Number, o.NodeID); err != nil {
			return err
		}
		return adoptPendingBoard(ctx, tx, o.NodeID)
	})
	return owned, err
}

// adoptPendingBoard applies the board events held for the issue, in the order
// they arrived, and deletes them. One held past its lifetime is deleted and
// not applied: what it said may long since have changed.
func adoptPendingBoard(ctx context.Context, tx pgx.Tx, nodeID string) error {
	rows, err := tx.Query(ctx, `
		DELETE FROM sme_git_issue_board_pending WHERE issue_node_id = $1
		RETURNING id, item_node_id, project_node_id, removed, field_node_id, field_name, value, observed_updated_at,
		          created_on >= NOW() - $2::interval`, nodeID, smeGitIssueBoardPendingTTL)
	if err != nil {
		return err
	}
	type held struct {
		id    int64
		fresh bool
		b     SMEGitIssueBoardObservation
	}
	pending, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (held, error) {
		var (
			h       held
			fieldID *string
			name    string
			value   string
			at      *time.Time
		)
		if err := row.Scan(&h.id, &h.b.ItemNodeID, &h.b.ProjectNodeID, &h.b.Removed, &fieldID, &name, &value, &at, &h.fresh); err != nil {
			return h, err
		}
		h.b.IssueNodeID = nodeID
		if fieldID != nil {
			h.b.Field = &SMEGitIssueBoardFieldChange{FieldNodeID: *fieldID, FieldName: name, Value: value}
		}
		if at != nil {
			h.b.UpdatedAt = *at
		}
		return h, nil
	})
	if err != nil {
		return err
	}
	// DELETE ... RETURNING has no order.
	sort.Slice(pending, func(i, j int) bool { return pending[i].id < pending[j].id })
	for _, h := range pending {
		if !h.fresh {
			continue
		}
		if err := applyBoard(ctx, tx, h.b); err != nil {
			return err
		}
	}
	return nil
}

// RecordBoard implements SMEGitIssueStateRepository.
func (r *smeGitIssueStateRepository) RecordBoard(ctx context.Context, b SMEGitIssueBoardObservation) (bool, error) {
	known := false
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		if f := b.Field; f != nil && f.RenameOnly {
			return recordRenameOnly(ctx, tx, b)
		}
		if b.Draft {
			// A draft has no issue yet; hold its event under the item, unless
			// the item was converted already (GitHub does not deliver in
			// order): then it goes to the issue. The draft key is locked
			// first, as the conversion locks it, so the two never cross.
			key := smeGitIssueDraftKey(b.ItemNodeID)
			if err := lockIssueNode(ctx, tx, key); err != nil {
				return err
			}
			issue, err := convertedIssue(ctx, tx, b.ItemNodeID)
			if err != nil {
				return err
			}
			if issue == "" {
				b.IssueNodeID = key
				return holdBoard(ctx, tx, b)
			}
			b.IssueNodeID, b.Draft = issue, false
		}
		if b.Converted {
			// Lock the draft's key first, as a draft event does, so a draft
			// event still in flight either moves with the rest or comes after.
			if err := lockIssueNode(ctx, tx, smeGitIssueDraftKey(b.ItemNodeID)); err != nil {
				return err
			}
		}
		if err := lockIssueNode(ctx, tx, b.IssueNodeID); err != nil {
			return err
		}
		if b.Converted {
			if _, err := tx.Exec(ctx,
				`UPDATE sme_git_issue_board_pending SET issue_node_id = $2 WHERE issue_node_id = $1`,
				smeGitIssueDraftKey(b.ItemNodeID), b.IssueNodeID); err != nil {
				return err
			}
			if err := rememberConversion(ctx, tx, b.ItemNodeID, b.IssueNodeID); err != nil {
				return err
			}
		}
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM sme_git_issue_state WHERE node_id = $1)`,
			b.IssueNodeID).Scan(&known); err != nil {
			return err
		}
		if !known {
			return holdBoard(ctx, tx, b)
		}
		if b.Converted {
			// The draft's held events come before the conversion itself.
			if err := adoptPendingBoard(ctx, tx, b.IssueNodeID); err != nil {
				return err
			}
		}
		return applyBoard(ctx, tx, b)
	})
	return known, err
}

// recordFieldName records a field's name as one delivery showed it. GitHub
// sends no event when a field is renamed, only the current name on the
// field's next edit, so a Status field renamed to something else stops
// counting from then on. Ordered by the delivery's updated_at, so a delayed
// older delivery never renames the field back, and a Status edit made before
// a rename never brings the old name back. Two at one second cannot be
// ordered: the name stays Status only when both say Status, so a tie never
// stops the calls, whichever arrives first (a field with nothing stored yet
// keeps its name too). One with no updated_at names a field never seen, and
// replaces nothing.
func recordFieldName(ctx context.Context, tx pgx.Tx, f *SMEGitIssueBoardFieldChange, at time.Time) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO sme_git_issue_board_field AS s (field_node_id, field_name, name_updated_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (field_node_id) DO UPDATE SET
			field_name      = CASE
			                    WHEN s.name_updated_at IS NULL OR EXCLUDED.name_updated_at > s.name_updated_at
			                      OR lower(btrim(s.field_name)) = $4 THEN EXCLUDED.field_name
			                    ELSE s.field_name END,
			name_updated_at = EXCLUDED.name_updated_at,
			updated_on      = NOW()
		WHERE EXCLUDED.name_updated_at IS NOT NULL
		  AND (s.name_updated_at IS NULL OR EXCLUDED.name_updated_at >= s.name_updated_at)`,
		f.FieldNodeID, f.FieldName, orderedAt(at), smeGitIssueStatusField)
	return err
}

// recordRenameOnly records an edit to a field not named Status: the field's
// name, and the new value ordered in as applyBoard does, so a value set while
// the field had another name is not read as the old "In Progress" once the
// field is named Status again (by another item's edit). For a recorded issue
// the value is written as applyBoard writes it, so an older Status edit
// delivered after it cannot put "In Progress" back. For an issue or draft not
// recorded yet, only a value the item already has (held) is updated, so the
// organization's other boards hold nothing new. The locks come first, in
// RecordBoard's order (draft key, then issue), before the field-name row:
// taken the other way round, a Status edit and a rename on one field and
// issue could each wait for the other.
func recordRenameOnly(ctx context.Context, tx pgx.Tx, b SMEGitIssueBoardObservation) error {
	f := b.Field
	key := b.IssueNodeID
	if b.Draft {
		key = smeGitIssueDraftKey(b.ItemNodeID)
		if err := lockIssueNode(ctx, tx, key); err != nil {
			return err
		}
		issue, err := convertedIssue(ctx, tx, b.ItemNodeID)
		if err != nil {
			return err
		}
		if issue != "" {
			key = issue
		}
	}
	if key != "" && key != smeGitIssueDraftKey(b.ItemNodeID) {
		if err := lockIssueNode(ctx, tx, key); err != nil {
			return err
		}
		var known bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM sme_git_issue_state WHERE node_id = $1)`, key).Scan(&known); err != nil {
			return err
		}
		if known {
			b.IssueNodeID, b.Draft = key, false
			return applyBoard(ctx, tx, b) // records the field's name too
		}
	}
	if err := recordFieldName(ctx, tx, f, b.UpdatedAt); err != nil {
		return err
	}
	if key == "" {
		return nil
	}
	at := orderedAt(b.UpdatedAt)
	if _, err := tx.Exec(ctx, `
		UPDATE sme_git_issue_board_value AS s SET
			value            = CASE
			                     WHEN s.value_updated_at IS NULL OR $4 > s.value_updated_at THEN $3
			                     WHEN lower(btrim(s.value)) = lower(btrim($3)) THEN s.value
			                     ELSE '' END,
			value_updated_at = $4,
			updated_on       = NOW()
		WHERE s.item_node_id = $1 AND s.field_node_id = $2
		  AND $4::timestamptz IS NOT NULL
		  AND (s.value_updated_at IS NULL OR $4 >= s.value_updated_at)`,
		b.ItemNodeID, f.FieldNodeID, f.Value, at); err != nil {
		return err
	}
	// A value still held for this item and field is applied when its issue
	// arrives: hold this change behind it, so it is ordered in then too.
	var held bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM sme_git_issue_board_pending
		                WHERE issue_node_id = $1 AND item_node_id = $2 AND field_node_id = $3
		                  AND created_on >= NOW() - $4::interval)`,
		key, b.ItemNodeID, f.FieldNodeID, smeGitIssueBoardPendingTTL).Scan(&held); err != nil {
		return err
	}
	if !held {
		return nil
	}
	b.IssueNodeID = key
	return holdBoard(ctx, tx, b)
}

// convertedIssue is the issue a draft item became, or "" when it has not been
// converted (within GitHub's redelivery window).
func convertedIssue(ctx context.Context, tx pgx.Tx, itemNodeID string) (string, error) {
	var issue string
	err := tx.QueryRow(ctx, `
		SELECT issue_node_id FROM sme_git_issue_board_conversion
		 WHERE item_node_id = $1 AND created_on >= NOW() - $2::interval`,
		itemNodeID, smeGitIssueBoardPendingTTL).Scan(&issue)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return issue, err
}

// rememberConversion keeps which issue a draft item became, so the draft's
// edits delivered later go to the issue, and deletes conversions past
// GitHub's redelivery window.
func rememberConversion(ctx context.Context, tx pgx.Tx, itemNodeID, issueNodeID string) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO sme_git_issue_board_conversion (item_node_id, issue_node_id) VALUES ($1, $2)
		ON CONFLICT (item_node_id) DO UPDATE SET issue_node_id = EXCLUDED.issue_node_id, created_on = NOW()`,
		itemNodeID, issueNodeID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`DELETE FROM sme_git_issue_board_conversion WHERE created_on < NOW() - $1::interval`, smeGitIssueBoardPendingTTL)
	return err
}

// holdBoard keeps a board event whose issue is not recorded yet, and deletes
// held events past GitHub's redelivery window (mostly other issues of the
// organization, which never arrive).
func holdBoard(ctx context.Context, tx pgx.Tx, b SMEGitIssueBoardObservation) error {
	var fieldID *string
	var name, value string
	if f := b.Field; f != nil {
		fieldID, name, value = &f.FieldNodeID, f.FieldName, f.Value
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO sme_git_issue_board_pending
			(issue_node_id, item_node_id, project_node_id, removed, field_node_id, field_name, value, observed_updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		b.IssueNodeID, b.ItemNodeID, b.ProjectNodeID, b.Removed, fieldID, name, value, orderedAt(b.UpdatedAt)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`DELETE FROM sme_git_issue_board_pending WHERE created_on < NOW() - $1::interval`, smeGitIssueBoardPendingTTL)
	return err
}

// applyBoard writes a board event for a recorded issue.
func applyBoard(ctx context.Context, tx pgx.Tx, b SMEGitIssueBoardObservation) error {
	at := orderedAt(b.UpdatedAt)
	if b.Removed != nil {
		// Ordered among removals and restores only: an edit never puts
		// back an item a later deletion took off. Two at one second cannot
		// be ordered, so the item stays removed if either says so.
		if _, err := tx.Exec(ctx, `
			INSERT INTO sme_git_issue_board_item AS s (item_node_id, issue_node_id, project_node_id, removed, removed_updated_at)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (item_node_id) DO UPDATE SET
				removed            = CASE
				                       WHEN s.removed_updated_at IS NULL OR EXCLUDED.removed_updated_at > s.removed_updated_at
				                       THEN EXCLUDED.removed
				                       ELSE s.removed OR EXCLUDED.removed END,
				removed_updated_at = EXCLUDED.removed_updated_at,
				updated_on         = NOW()
			WHERE EXCLUDED.removed_updated_at IS NOT NULL
			  AND (s.removed_updated_at IS NULL OR EXCLUDED.removed_updated_at >= s.removed_updated_at)`,
			b.ItemNodeID, b.IssueNodeID, b.ProjectNodeID, *b.Removed, at); err != nil {
			return err
		}
	} else if _, err := tx.Exec(ctx, `
		INSERT INTO sme_git_issue_board_item (item_node_id, issue_node_id, project_node_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (item_node_id) DO NOTHING`,
		b.ItemNodeID, b.IssueNodeID, b.ProjectNodeID); err != nil {
		return err
	}
	f := b.Field
	if f == nil {
		return nil
	}
	if err := recordFieldName(ctx, tx, f, b.UpdatedAt); err != nil {
		return err
	}
	// A newer edit replaces the value; the name that counts is the field's
	// own (recordFieldName), this copy only reads when that has none. Two at one second cannot be ordered:
	// the value stays only when both agree, else it is cleared, and the name
	// stays Status only when both say Status, so a tie never stops the calls.
	_, err := tx.Exec(ctx, `
		INSERT INTO sme_git_issue_board_value AS s (item_node_id, field_node_id, field_name, value, value_updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (item_node_id, field_node_id) DO UPDATE SET
			field_name       = CASE
			                     WHEN s.value_updated_at IS NULL OR EXCLUDED.value_updated_at > s.value_updated_at
			                       OR lower(btrim(s.field_name)) = $6 THEN EXCLUDED.field_name
			                     ELSE s.field_name END,
			value            = CASE
			                     WHEN s.value_updated_at IS NULL OR EXCLUDED.value_updated_at > s.value_updated_at THEN EXCLUDED.value
			                     WHEN lower(btrim(s.value)) = lower(btrim(EXCLUDED.value)) THEN s.value
			                     ELSE '' END,
			value_updated_at = EXCLUDED.value_updated_at,
			updated_on       = NOW()
		WHERE EXCLUDED.value_updated_at IS NOT NULL
		  AND (s.value_updated_at IS NULL OR EXCLUDED.value_updated_at >= s.value_updated_at)`,
		b.ItemNodeID, f.FieldNodeID, f.FieldName, f.Value, at, smeGitIssueStatusField)
	return err
}

// Status implements SMEGitIssueStateRepository. The issue is In Progress when
// an item of it still on its board has its Status field set to "In Progress",
// and taken when it is also assigned; TakenBy is its first assignee. A field
// is Status by its recorded name (sme_git_issue_board_field), else by the name
// stored with the value (rows from before 0324).
func (r *smeGitIssueStateRepository) Status(ctx context.Context, repository string, number int) (domain.SMEGitIssueStatus, error) {
	var (
		st        domain.SMEGitIssueStatus
		state     string
		updatedOn time.Time
	)
	err := r.db.QueryRow(ctx, `
		SELECT s.state, s.assignees, s.updated_on,
		       EXISTS (SELECT 1 FROM sme_git_issue_board_item i
		                 JOIN sme_git_issue_board_value v ON v.item_node_id = i.item_node_id
		                 LEFT JOIN sme_git_issue_board_field f ON f.field_node_id = v.field_node_id
		                WHERE i.issue_node_id = s.node_id AND NOT i.removed
		                  AND lower(btrim(COALESCE(f.field_name, v.field_name))) = $4
		                  AND lower(btrim(v.value)) = $3)
		  FROM sme_git_issue_state s
		 WHERE s.repository = lower($1) AND s.issue_number = $2`,
		repository, number, smeGitIssueInProgress, smeGitIssueStatusField).Scan(&state, &st.Assignees, &updatedOn, &st.InProgress)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SMEGitIssueStatus{Assignees: []string{}}, nil
	}
	if err != nil {
		return domain.SMEGitIssueStatus{}, err
	}
	st.Found = true
	st.Closed = state == "closed"
	if st.Assignees == nil {
		st.Assignees = []string{}
	}
	if st.InProgress && len(st.Assignees) > 0 {
		st.Taken, st.TakenBy = true, st.Assignees[0]
	}
	u := updatedOn.UTC()
	st.UpdatedOn = &u
	return st, nil
}
