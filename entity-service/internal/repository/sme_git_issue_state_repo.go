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
}

// SMEGitIssueBoardFieldChange is a single-select field's new value: the
// option's name, empty when the field was cleared.
type SMEGitIssueBoardFieldChange struct {
	FieldNodeID string
	FieldName   string
	Value       string
}

// smeGitIssueInProgress is the board option that, with an assignee, takes
// the issue; compared ignoring case and surrounding spaces.
const smeGitIssueInProgress = "in progress"

// SMEGitIssueStateRepository keeps what GitHub's webhooks told us about the
// issues in SME teams' repositories and their project board items (migration
// 0315).
type SMEGitIssueStateRepository interface {
	// Record stores the observation when an SME team owns the repository;
	// owned is false, and nothing is written, when none does. The issue's
	// state, author and assignees are replaced only when UpdatedAt is not
	// older than the stored one.
	Record(ctx context.Context, o SMEGitIssueObservation) (owned bool, err error)
	// RecordBoard stores the observation when its issue is one Record
	// stored; known is false, and nothing is written, otherwise (the
	// organization webhook sends every board's events). Removal and each
	// field's value are replaced only when UpdatedAt is not older than the
	// stored one.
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

// Record implements SMEGitIssueStateRepository.
func (r *smeGitIssueStateRepository) Record(ctx context.Context, o SMEGitIssueObservation) (bool, error) {
	owned := false
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM sme_git_issue_team WHERE lower(repository) = lower($1))`,
			o.Repository).Scan(&owned); err != nil || !owned {
			return err
		}
		assignees := o.Assignees
		if assignees == nil {
			assignees = []string{}
		}
		// A delivery with no updated_at still creates the row, but never
		// replaces one: it cannot be ordered against what is stored.
		if _, err := tx.Exec(ctx, `
			INSERT INTO sme_git_issue_state (repository, issue_number, node_id, author_login, state, assignees, issue_updated_at)
			VALUES (lower($1), $2, NULLIF($3, ''), $4, $5, $6, $7)
			ON CONFLICT (repository, issue_number) DO UPDATE SET
				author_login     = EXCLUDED.author_login,
				state            = EXCLUDED.state,
				assignees        = EXCLUDED.assignees,
				issue_updated_at = EXCLUDED.issue_updated_at,
				updated_on       = NOW()
			WHERE EXCLUDED.issue_updated_at IS NOT NULL
			  AND (sme_git_issue_state.issue_updated_at IS NULL
			       OR EXCLUDED.issue_updated_at >= sme_git_issue_state.issue_updated_at)`,
			o.Repository, o.Number, o.NodeID, o.AuthorLogin, o.State, assignees, orderedAt(o.UpdatedAt)); err != nil {
			return err
		}
		// The node id never changes for an issue, so any delivery that has
		// it may fill it in, ordered or not.
		if o.NodeID == "" {
			return nil
		}
		_, err := tx.Exec(ctx, `
			UPDATE sme_git_issue_state SET node_id = $3, updated_on = NOW()
			 WHERE repository = lower($1) AND issue_number = $2 AND node_id IS DISTINCT FROM $3`,
			o.Repository, o.Number, o.NodeID)
		return err
	})
	return owned, err
}

// RecordBoard implements SMEGitIssueStateRepository.
func (r *smeGitIssueStateRepository) RecordBoard(ctx context.Context, b SMEGitIssueBoardObservation) (bool, error) {
	known := false
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM sme_git_issue_state WHERE node_id = $1)`,
			b.IssueNodeID).Scan(&known); err != nil || !known {
			return err
		}
		at := orderedAt(b.UpdatedAt)
		if b.Removed != nil {
			// Ordered among removals and restores only: an edit never puts
			// back an item a later deletion took off.
			if _, err := tx.Exec(ctx, `
				INSERT INTO sme_git_issue_board_item (item_node_id, issue_node_id, project_node_id, removed, removed_updated_at)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (item_node_id) DO UPDATE SET
					removed            = EXCLUDED.removed,
					removed_updated_at = EXCLUDED.removed_updated_at,
					updated_on         = NOW()
				WHERE EXCLUDED.removed_updated_at IS NOT NULL
				  AND (sme_git_issue_board_item.removed_updated_at IS NULL
				       OR EXCLUDED.removed_updated_at >= sme_git_issue_board_item.removed_updated_at)`,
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
		_, err := tx.Exec(ctx, `
			INSERT INTO sme_git_issue_board_value (item_node_id, field_node_id, field_name, value, value_updated_at)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (item_node_id, field_node_id) DO UPDATE SET
				field_name       = EXCLUDED.field_name,
				value            = EXCLUDED.value,
				value_updated_at = EXCLUDED.value_updated_at,
				updated_on       = NOW()
			WHERE EXCLUDED.value_updated_at IS NOT NULL
			  AND (sme_git_issue_board_value.value_updated_at IS NULL
			       OR EXCLUDED.value_updated_at >= sme_git_issue_board_value.value_updated_at)`,
			b.ItemNodeID, f.FieldNodeID, f.FieldName, f.Value, at)
		return err
	})
	return known, err
}

// Status implements SMEGitIssueStateRepository. The issue is In Progress when
// an item of it still on its board has a field set to "In Progress", and
// taken when it is also assigned; TakenBy is its first assignee.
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
		                WHERE i.issue_node_id = s.node_id AND NOT i.removed
		                  AND lower(btrim(v.value)) = $3)
		  FROM sme_git_issue_state s
		 WHERE s.repository = lower($1) AND s.issue_number = $2`,
		repository, number, smeGitIssueInProgress).Scan(&state, &st.Assignees, &updatedOn, &st.InProgress)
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
