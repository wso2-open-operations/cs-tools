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
	"github.com/jackc/pgx/v5/pgconn"
)

// The product-discussion half of the SLA engine's storage: the facts a policy's
// conditions are evaluated on, the issue's status timeline, and the one write
// that restates a clock from that timeline. It adds methods to slaEngineRepo
// and changes no existing one.

// ProductDiscussionSLAFacts is what the SLA engine reads about one product discussion.
type ProductDiscussionSLAFacts struct {
	// Priority and Category are product_discussion.priority/category as stored; nil
	// when NULL (a work item with no recognised label).
	Priority *string
	Category *string
	// GitHubState is github_issue_link.github_state (OPEN or CLOSED); "" when
	// the work item has no github_issue_link row.
	GitHubState string
	// BoardStatus is github_issue_link.board_status (nil when the issue is not on
	// a board).
	BoardStatus *string
	// BoardWaitsOn is waits_on of the newest board event whose to_status equals
	// BoardStatus; "" when there is none.
	BoardWaitsOn string
	// LatestBoardEventOn is the occurred_on of the newest board event (one with a
	// raw_status); nil when there is none.
	LatestBoardEventOn *time.Time
	// LatestReopenEventOn is the occurred_on of the newest GitHub reopen event
	// (to_status REOPENED, no raw_status); nil when there is none.
	LatestReopenEventOn *time.Time
	// GitHubClosedOn and GitHubUpdatedOn are github_issue_link.github_closed_on and
	// github_updated_on (nil when NULL or there is no link row).
	GitHubClosedOn  *time.Time
	GitHubUpdatedOn *time.Time
	// CreatedOn is github_issue_link.github_created_on, falling back to
	// work_item.created_on: the instant a retroactive clock starts at.
	CreatedOn time.Time
	// AcknowledgedOn is github_issue_link.first_response_on: the created time of the
	// issue's first qualifying reply (a comment by a login that is not one of the
	// portal's own accounts and not an echo of a portal comment); nil when there is
	// none. A comment deleted on GitHub still counts: a deletion does not
	// un-acknowledge the issue (decision).
	AcknowledgedOn *time.Time
}

// ProductDiscussionStatusEvent is one work_item_status_event, as the replay needs it.
type ProductDiscussionStatusEvent struct {
	ToStatus   string
	WaitsOn    string
	OccurredAt time.Time
	CreatedOn  time.Time
	// IsBoardMove is true for an event with a raw_status (a project board move);
	// false for a GitHub close/reopen event (to_status CLOSED/REOPENED).
	IsBoardMove bool
}

// ProductDiscussionClockRow identifies the newest sla row of one policy on a work item.
type ProductDiscussionClockRow struct {
	ID    string
	Stage string
}

// ProductDiscussionClockState is every column a clock restated from history carries.
type ProductDiscussionClockState struct {
	StartOn  time.Time
	Stage    string // IN_PROGRESS, PAUSED or ACHIEVED
	EndOn    *time.Time
	PausedOn *time.Time

	PauseDuration         time.Duration
	BusinessPauseDuration time.Duration

	// Snapshot columns: the clock's figures as of end_on, paused_on or now.
	ElapsedPercentage float64
	BusinessDuration  time.Duration
	RemainingDuration time.Duration
	HasBreached       bool
}

// ProductDiscussionSLATx is the storage of one locked, transactional pass over a
// product discussion's clocks (see ProductDiscussionSLARepository.WithProductDiscussionLock).
type ProductDiscussionSLATx interface {
	// Facts reads the issue's current facts.
	Facts(ctx context.Context) (ProductDiscussionSLAFacts, error)
	// Timeline lists the issue's status events ordered by occurred_on, then
	// created_on.
	Timeline(ctx context.Context) ([]ProductDiscussionStatusEvent, error)
	// LatestClockRow returns the current sla row of the issue and policyID: the open
	// one if there is one (created_on is a transaction start time and is not
	// monotonic under the lock, so a reopen row can sort before an older ACHIEVED
	// row), else the newest by created_on, then id. ok is false when there is none
	// (any stage).
	LatestClockRow(ctx context.Context, policyID string) (row ProductDiscussionClockRow, ok bool, err error)
	// RegisterClock inserts an IN_PROGRESS clock for policy starting at startOn
	// unless the policy already has an open clock (RegisterWorkItemClock's rule).
	RegisterClock(ctx context.Context, policy SLAPolicyRef, startOn time.Time) (bool, error)
	// HasAnyProductDiscussionClock reports whether the issue has any sla row (any stage, any
	// target) bound to a policy with applies_to = 'PRODUCT_DISCUSSION', retired policies included.
	HasAnyProductDiscussionClock(ctx context.Context) (bool, error)
	// RewriteClock writes every figure of one sla row in one UPDATE, only when a figure
	// differs: the hourly converge restates every clock, and sla is audited per column, so
	// an unchanged rewrite would still log updated_on/updated_by. A row that exists but
	// was not written (CANCELLED, or already these values) is success; a missing row is an error.
	RewriteClock(ctx context.Context, slaID string, st ProductDiscussionClockState) error
	// RetireFinishedClocksExcept marks CANCELLED the finished (ACHIEVED or COMPLETED) clocks
	// of the issue bound to a product-discussion policy not in keepPolicyIDs, so a result of
	// a priority the discussion no longer has is not served. A policy's priority is the
	// 'priority=Pn' term of its start_condition: a finished clock whose policy has the same
	// priority as a kept policy (merely deactivated or replaced) is left alone, so only a
	// priority change, or no priority (empty keep list), retires it. end_on and the figures stay.
	RetireFinishedClocksExcept(ctx context.Context, keepPolicyIDs []string) (int64, error)
	// ActiveClockPolicies lists the policies backing the issue's open clocks of target
	// (SLAEngineRepository.ActiveClockPolicies, on the locked transaction).
	ActiveClockPolicies(ctx context.Context, target string) ([]SLAPolicyRef, error)
	// CancelClockByPolicyAt cancels the issue's open calendar clock of policyID at the
	// event time (SLAEngineRepository.CancelClockByPolicyAt, on the locked transaction).
	CancelClockByPolicyAt(ctx context.Context, target, policyID string, at time.Time) (bool, error)
}

// ProductDiscussionSLARepository is the storage the product-discussion SLA methods need.
// *slaEngineRepo implements it next to SLAEngineRepository; it is a separate
// interface so existing fakes of SLAEngineRepository need no change.
type ProductDiscussionSLARepository interface {
	// GetProductDiscussionSLAFacts reads the issue's current facts in one query.
	GetProductDiscussionSLAFacts(ctx context.Context, workItemID string) (ProductDiscussionSLAFacts, error)
	// WithProductDiscussionLock runs fn in ONE transaction (fn must use only tx, never
	// the pool: it holds a connection, so a pool read inside can starve the pool) holding a per-work-item
	// advisory lock (pg_advisory_xact_lock on 'sla-product-discussion:'||id), so the
	// rebuilds of one issue never interleave. The lock key differs from
	// RegisterWorkItemClock's own (work item, policy) key, so registering inside
	// fn cannot deadlock with itself.
	WithProductDiscussionLock(ctx context.Context, workItemID string, fn func(ctx context.Context, tx ProductDiscussionSLATx) error) error
}

var _ ProductDiscussionSLARepository = (*slaEngineRepo)(nil)

// ErrProductDiscussionNotFound means the work item has no product_discussion row.
var ErrProductDiscussionNotFound = errors.New("sla engine: product discussion not found")

// pdDB is the part of Scoped and pgx.Tx the product-discussion queries use.
type pdDB interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// pdQueries runs the product-discussion queries of one work item on db (the pool or a
// transaction).
type pdQueries struct {
	db         pdDB
	workItemID string
}

func (q pdQueries) Facts(ctx context.Context) (ProductDiscussionSLAFacts, error) {
	var f ProductDiscussionSLAFacts
	var state *string
	err := q.db.QueryRow(ctx, `
		SELECT pd.priority, pd.category, l.github_state, l.board_status,
		       COALESCE((SELECT e.waits_on FROM work_item_status_event e
		                  WHERE e.work_item_id = pd.id AND e.raw_status IS NOT NULL AND e.to_status = l.board_status
		                  ORDER BY e.occurred_on DESC, e.created_on DESC LIMIT 1), ''),
		       (SELECT MAX(e.occurred_on) FROM work_item_status_event e
		         WHERE e.work_item_id = pd.id AND e.raw_status IS NOT NULL),
		       (SELECT MAX(e.occurred_on) FROM work_item_status_event e
		         WHERE e.work_item_id = pd.id AND e.raw_status IS NULL AND e.to_status = 'REOPENED'),
		       l.github_closed_on, l.github_updated_on,
		       COALESCE(l.github_created_on, wi.created_on),
		       l.first_response_on
		  FROM product_discussion pd
		  JOIN work_item wi ON wi.id = pd.id
		  LEFT JOIN github_issue_link l ON l.work_item_id = pd.id
		 WHERE pd.id = $1::uuid`, q.workItemID).
		Scan(&f.Priority, &f.Category, &state, &f.BoardStatus, &f.BoardWaitsOn, &f.LatestBoardEventOn, &f.LatestReopenEventOn, &f.GitHubClosedOn, &f.GitHubUpdatedOn, &f.CreatedOn, &f.AcknowledgedOn)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProductDiscussionSLAFacts{}, ErrProductDiscussionNotFound
	}
	if err != nil {
		return ProductDiscussionSLAFacts{}, fmt.Errorf("get product discussion sla facts: %w", err)
	}
	if state != nil {
		f.GitHubState = *state
	}
	return f, nil
}

func (q pdQueries) Timeline(ctx context.Context) ([]ProductDiscussionStatusEvent, error) {
	rows, err := q.db.Query(ctx, `
		SELECT to_status, waits_on, occurred_on, created_on, raw_status IS NOT NULL
		  FROM work_item_status_event
		 WHERE work_item_id = $1::uuid
		 ORDER BY occurred_on, created_on, id`, q.workItemID)
	if err != nil {
		return nil, fmt.Errorf("list product discussion status timeline: %w", err)
	}
	defer rows.Close()
	var out []ProductDiscussionStatusEvent
	for rows.Next() {
		var e ProductDiscussionStatusEvent
		if err := rows.Scan(&e.ToStatus, &e.WaitsOn, &e.OccurredAt, &e.CreatedOn, &e.IsBoardMove); err != nil {
			return nil, fmt.Errorf("list product discussion status timeline: scan: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list product discussion status timeline: rows: %w", err)
	}
	return out, nil
}

func (q pdQueries) LatestClockRow(ctx context.Context, policyID string) (ProductDiscussionClockRow, bool, error) {
	var row ProductDiscussionClockRow
	err := q.db.QueryRow(ctx, `
		SELECT id::TEXT, stage::TEXT FROM sla
		 WHERE work_item_id = $1::uuid AND sla_policy_id = $2::uuid
		 ORDER BY (stage::TEXT NOT IN ('ACHIEVED', 'CANCELLED', 'COMPLETED')) DESC, created_on DESC, id DESC LIMIT 1`, q.workItemID, policyID).Scan(&row.ID, &row.Stage)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProductDiscussionClockRow{}, false, nil
	}
	if err != nil {
		return ProductDiscussionClockRow{}, false, fmt.Errorf("latest sla clock row: %w", err)
	}
	return row, true, nil
}

func (q pdQueries) RegisterClock(ctx context.Context, policy SLAPolicyRef, startOn time.Time) (bool, error) {
	return registerWorkItemClockOn(ctx, q.db, q.workItemID, policy, startOn)
}

func (q pdQueries) HasAnyProductDiscussionClock(ctx context.Context) (bool, error) {
	var has bool
	err := q.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM sla s JOIN sla_policy p ON p.id = s.sla_policy_id
		                WHERE s.work_item_id = $1::uuid AND p.applies_to = 'PRODUCT_DISCUSSION')`, q.workItemID).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("any product discussion sla clock: %w", err)
	}
	return has, nil
}

func (q pdQueries) RewriteClock(ctx context.Context, slaID string, st ProductDiscussionClockState) error {
	tag, err := q.db.Exec(ctx, `
		UPDATE sla SET start_on = $2::timestamptz, stage = $3::sla_stage_enum, is_active = $4,
		    end_on = $5::timestamptz, paused_on = $6::timestamptz,
		    pause_duration = $7::interval, business_pause_duration = $8::interval,
		    business_elapsed_percentage = $9, business_duration = $10::interval,
		    remaining_business_duration = $11::interval, has_breached = $12,
		    updated_on = NOW(), updated_by = $13
		WHERE id = $1::uuid AND work_item_id = $14::uuid AND stage::TEXT <> 'CANCELLED'
		  AND (start_on, stage, is_active, end_on, paused_on, pause_duration, business_pause_duration,
		       business_elapsed_percentage, business_duration, remaining_business_duration, has_breached)
		      IS DISTINCT FROM ($2::timestamptz, $3::sla_stage_enum, $4::boolean, $5::timestamptz, $6::timestamptz,
		       $7::interval, $8::interval, $9::numeric(12,2), $10::interval, $11::interval, $12::boolean)`,
		slaID, st.StartOn, st.Stage, st.Stage != "ACHIEVED", st.EndOn, st.PausedOn,
		formatIntervalLiteral(st.PauseDuration), formatIntervalLiteral(st.BusinessPauseDuration),
		st.ElapsedPercentage, formatIntervalLiteral(st.BusinessDuration), formatIntervalLiteral(st.RemainingDuration),
		st.HasBreached, sqlActorLiteral, q.workItemID)
	if err != nil {
		return fmt.Errorf("rewrite sla clock: %w", err)
	}
	if tag.RowsAffected() != 1 {
		// No row changed: the row is CANCELLED (a cancel that committed after the caller
		// read it wins over the rewrite), its values are already these, or it is gone.
		var stage string
		err := q.db.QueryRow(ctx, `SELECT stage::TEXT FROM sla WHERE id = $1::uuid AND work_item_id = $2::uuid`, slaID, q.workItemID).Scan(&stage)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("rewrite sla clock: read row %s: %w", slaID, err)
		}
		return fmt.Errorf("rewrite sla clock: row %s not found", slaID)
	}
	return nil
}

func (q pdQueries) RetireFinishedClocksExcept(ctx context.Context, keepPolicyIDs []string) (int64, error) {
	if keepPolicyIDs == nil {
		keepPolicyIDs = []string{}
	}
	tag, err := q.db.Exec(ctx, `
		UPDATE sla s SET stage = 'CANCELLED'::sla_stage_enum, is_active = FALSE,
		    updated_on = NOW(), updated_by = $3
		FROM sla_policy sp
		WHERE sp.id = s.sla_policy_id AND s.work_item_id = $1::uuid
		  AND sp.applies_to = 'PRODUCT_DISCUSSION'
		  AND s.stage::TEXT IN ('ACHIEVED','COMPLETED')
		  AND NOT (s.sla_policy_id::TEXT = ANY($2::text[]))
		  AND NOT (
		        substring(sp.start_condition FROM 'priority=([A-Za-z0-9]+)') IS NOT NULL
		        AND substring(sp.start_condition FROM 'priority=([A-Za-z0-9]+)') IN (
		            SELECT substring(kp.start_condition FROM 'priority=([A-Za-z0-9]+)')
		              FROM sla_policy kp
		             WHERE kp.id::TEXT = ANY($2::text[]) AND kp.applies_to = 'PRODUCT_DISCUSSION'
		               AND substring(kp.start_condition FROM 'priority=([A-Za-z0-9]+)') IS NOT NULL))`,
		q.workItemID, keepPolicyIDs, sqlActorLiteral)
	if err != nil {
		return 0, fmt.Errorf("retire finished product discussion clocks: %w", err)
	}
	return tag.RowsAffected(), nil
}

func (q pdQueries) ActiveClockPolicies(ctx context.Context, target string) ([]SLAPolicyRef, error) {
	return activeClockPoliciesOn(ctx, q.db, q.workItemID, target)
}

func (q pdQueries) CancelClockByPolicyAt(ctx context.Context, target, policyID string, at time.Time) (bool, error) {
	return cancelClockCalendarOn(ctx, q.db, q.workItemID, target, policyID, at.UTC(), true)
}

// GetProductDiscussionSLAFacts implements ProductDiscussionSLARepository.
func (r *slaEngineRepo) GetProductDiscussionSLAFacts(ctx context.Context, workItemID string) (ProductDiscussionSLAFacts, error) {
	return pdQueries{db: r.db, workItemID: workItemID}.Facts(WithSystemIdentity(ctx))
}

// WithProductDiscussionLock implements ProductDiscussionSLARepository.
func (r *slaEngineRepo) WithProductDiscussionLock(ctx context.Context, workItemID string, fn func(ctx context.Context, tx ProductDiscussionSLATx) error) error {
	ctx = WithSystemIdentity(ctx)
	return r.db.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('sla-product-discussion:' || $1::text, 0))`, workItemID); err != nil {
			return fmt.Errorf("lock product discussion sla: %w", err)
		}
		return fn(ctx, pdQueries{db: tx, workItemID: workItemID})
	})
}
