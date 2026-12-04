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
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// CaseTagAttachment is one tag row attached to a case.
type CaseTagAttachment struct {
	TagID     string
	CreatedBy string
}

// CaseTagRuleState is what the case tag rule decides from, read under the
// case's lock.
type CaseTagRuleState struct {
	// HasProductLink: the case has at least one AFFECTS link from a product
	// discussion, active or not. Without one the rule never touches the case.
	HasProductLink bool
	// OpenIssues are the numbers of the linked (active) product discussions whose
	// effective status is not RESOLVED or CLOSED, in number order.
	OpenIssues []string
	// Tags are the attachments of the tag, matched by name ignoring case.
	Tags []CaseTagAttachment
}

// CaseTagRuleTx is the rule's access to the database while it holds the case's
// lock; every call runs in the lock's transaction.
type CaseTagRuleTx interface {
	// State reads the case's state for the tag.
	State(ctx context.Context, tagLabel string) (CaseTagRuleState, error)
}

// ProductDiscussionCaseTagRepository backs the case tag rule (migration 0312_product_discussions.sql).
type ProductDiscussionCaseTagRepository interface {
	// WithCaseLock runs fn holding a transaction-scoped advisory lock on the
	// case, so two runs of the rule for one case never interleave. fn's error
	// rolls the transaction back.
	WithCaseLock(ctx context.Context, caseID string, fn func(ctx context.Context, tx CaseTagRuleTx) error) error
	// CaseIDsAffectedBy lists the cases a product discussion has an AFFECTS link to,
	// active or not.
	CaseIDsAffectedBy(ctx context.Context, productDiscussionID string) ([]string, error)
}

type productDiscussionCaseTagRepo struct{ db *Scoped }

// NewProductDiscussionCaseTagRepository constructs a ProductDiscussionCaseTagRepository.
func NewProductDiscussionCaseTagRepository(db *Scoped) ProductDiscussionCaseTagRepository {
	return &productDiscussionCaseTagRepo{db: db}
}

// caseTagRuleTryLockQuery tries the per-case lock of the rule without waiting.
const caseTagRuleTryLockQuery = `SELECT pg_try_advisory_xact_lock(hashtextextended('case-tag-rule:' || $1::text, 0))`

// Backoff between attempts to take a busy case lock: starts at the first value, doubles up to the second.
const (
	caseLockBackoffStart = 50 * time.Millisecond
	caseLockBackoffMax   = time.Second
)

// errCaseLockBusy is fn's stand-in inside WithCaseLock for "another holder has the lock".
var errCaseLockBusy = errors.New("case tag rule lock busy")

// productDiscussionEffectiveOpenSQL is the boolean "effective status is open" of a
// product discussion, wi being the work_item alias and g the (left-joined)
// github_issue_link alias. It is the same rule the SLA engine uses
// (productDiscussionState): CLOSED when GitHub says the issue is closed; open again
// when the board still says RESOLVED/CLOSED but a GitHub reopen is newer than the
// latest board move; else the board status. NULL (not on a board, or no GitHub
// row) counts as open.
func productDiscussionEffectiveOpenSQL(wi, g string) string {
	// COALESCE(..., FALSE): with no reopen event the comparison is NULL, which a
	// WHERE treats as false but a selected (and negated) column must not carry.
	return fmt.Sprintf(`COALESCE((
	        COALESCE(CASE WHEN %[2]s.github_state = 'CLOSED' THEN 'CLOSED' ELSE %[2]s.board_status END, 'OPEN')
	            NOT IN ('RESOLVED', 'CLOSED')
	     OR (%[2]s.github_state = 'OPEN' AND %[2]s.board_status IN ('RESOLVED', 'CLOSED')
	         AND (SELECT MAX(e.occurred_on) FROM work_item_status_event e
	               WHERE e.work_item_id = %[1]s.id AND e.raw_status IS NULL AND e.to_status = 'REOPENED')
	             > COALESCE((SELECT MAX(e.occurred_on) FROM work_item_status_event e
	                          WHERE e.work_item_id = %[1]s.id AND e.raw_status IS NOT NULL), '-infinity'::timestamptz))), FALSE)`, wi, g)
}

// caseTagRuleOpenIssuesQuery lists the linked product discussions that are
// effectively open (productDiscussionEffectiveOpenSQL).
var caseTagRuleOpenIssuesQuery = `
	SELECT pd.number
	  FROM work_item_link l
	  JOIN work_item pd ON pd.id = l.from_id AND pd.type = 'PRODUCT_DISCUSSION'
	  LEFT JOIN github_issue_link g ON g.work_item_id = pd.id
	 WHERE l.to_id = $1::uuid AND l.kind = 'AFFECTS' AND l.is_active
	   AND ` + productDiscussionEffectiveOpenSQL("pd", "g") + `
	 ORDER BY pd.number`

// WithCaseLock runs fn in a transaction holding the case's rule lock
// (pg_advisory_xact_lock key 'case-tag-rule:'||id).
//
// Waiting never holds a connection: the lock is taken with pg_try_advisory_xact_lock in a short
// transaction; when another holder has it the transaction is rolled back (the connection goes
// back to the pool), and the attempt is repeated after a jittered backoff (50ms doubling to 1s)
// until ctx is done, so a burst of follow-ups for one case cannot exhaust the pool by queueing
// on the lock. Waiters are not served in order. The remaining cost: the holder uses two
// connections while fn runs, this transaction's and the one the tag write inside fn takes
// (and that write may make a ServiceNow call under dual-write), so callers must keep ctx
// bounded (applyCaseTagRule does).
func (r *productDiscussionCaseTagRepo) WithCaseLock(ctx context.Context, caseID string, fn func(ctx context.Context, tx CaseTagRuleTx) error) error {
	// The rule's reads of internal-only product discussion rows run as the system,
	// whoever triggered it.
	ctx = WithSystemIdentity(ctx)
	backoff := caseLockBackoffStart
	for {
		err := r.db.InTx(ctx, func(tx pgx.Tx) error {
			var locked bool
			if err := tx.QueryRow(ctx, caseTagRuleTryLockQuery, caseID).Scan(&locked); err != nil {
				return fmt.Errorf("lock case for tag rule: %w", err)
			}
			if !locked {
				return errCaseLockBusy
			}
			return fn(ctx, caseTagRuleTx{tx: tx, caseID: caseID})
		})
		if !errors.Is(err, errCaseLockBusy) {
			return err
		}
		// Up to +50% jitter so waiters do not retry in step.
		wait := backoff + time.Duration(time.Now().UnixNano()%int64(backoff/2+1))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("lock case for tag rule: %w", ctx.Err())
		case <-timer.C:
		}
		if backoff *= 2; backoff > caseLockBackoffMax {
			backoff = caseLockBackoffMax
		}
	}
}

func (r *productDiscussionCaseTagRepo) CaseIDsAffectedBy(ctx context.Context, productDiscussionID string) ([]string, error) {
	if !validate.IsUUID(productDiscussionID) {
		return nil, nil
	}
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT DISTINCT l.to_id::TEXT FROM work_item_link l
		 WHERE l.from_id = $1::uuid AND l.kind = 'AFFECTS' ORDER BY 1`, productDiscussionID)
	if err != nil {
		return nil, fmt.Errorf("cases affected by product discussion: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan case id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type caseTagRuleTx struct {
	tx     pgx.Tx
	caseID string
}

func (c caseTagRuleTx) State(ctx context.Context, tagLabel string) (CaseTagRuleState, error) {
	var st CaseTagRuleState
	err := c.tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM work_item_link l JOIN work_item pd ON pd.id = l.from_id AND pd.type = 'PRODUCT_DISCUSSION'
		                WHERE l.to_id = $1::uuid AND l.kind = 'AFFECTS')`,
		c.caseID).Scan(&st.HasProductLink)
	if err != nil {
		return st, fmt.Errorf("read case tag rule state: %w", err)
	}
	if st.HasProductLink {
		numbers, err := c.tx.Query(ctx, caseTagRuleOpenIssuesQuery, c.caseID)
		if err != nil {
			return st, fmt.Errorf("read open product discussions: %w", err)
		}
		for numbers.Next() {
			var n string
			if err := numbers.Scan(&n); err != nil {
				numbers.Close()
				return st, fmt.Errorf("scan product discussion number: %w", err)
			}
			st.OpenIssues = append(st.OpenIssues, n)
		}
		numbers.Close()
		if err := numbers.Err(); err != nil {
			return st, fmt.Errorf("read open product discussions: %w", err)
		}
	}
	tags, err := c.tx.Query(ctx, `
		SELECT t.id::TEXT, wit.created_by
		  FROM work_item_tag wit JOIN tag t ON t.id = wit.tag_id
		 WHERE wit.work_item_id = $1::uuid AND LOWER(t.name) = LOWER($2)
		 ORDER BY wit.created_on, t.id`, c.caseID, tagLabel)
	if err != nil {
		return st, fmt.Errorf("read case tags: %w", err)
	}
	defer tags.Close()
	for tags.Next() {
		var a CaseTagAttachment
		var by *string
		if err := tags.Scan(&a.TagID, &by); err != nil {
			return st, fmt.Errorf("scan case tag: %w", err)
		}
		if by != nil {
			a.CreatedBy = *by
		}
		st.Tags = append(st.Tags, a)
	}
	return st, tags.Err()
}
