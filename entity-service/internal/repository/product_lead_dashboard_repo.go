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
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// ProductLeadDashboardRepository reads and writes what the product-lead dashboard adds to
// the phase 4 loader (ProductDiscussionDashboardRepository): the tier policies, the board
// status map and the daily SLA snapshot. Every method runs under the system identity: the
// routes are internal or service only.
type ProductLeadDashboardRepository interface {
	// ListPolicies returns the active sla_policy rows of product discussions.
	ListPolicies(ctx context.Context) ([]domain.ProductLeadPolicy, error)
	// ListStatuses returns the board status map (repository.boardStatusMap); it reads no table.
	ListStatuses(ctx context.Context) ([]domain.ProductLeadStatus, error)
	// ReplaceSnapshot makes rows the whole snapshot of date (YYYY-MM-DD) in one
	// transaction: it upserts them on (snapshot_date, work_item_id) and removes that day's
	// other rows, so a second run the same day replaces the first. Empty rows is
	// destructive by design: it removes every row of that day, so a caller passes only a
	// complete snapshot (a failed load must be returned as an error, never as no rows).
	ReplaceSnapshot(ctx context.Context, date string, rows []domain.ProductLeadSnapshotRow) error
	// DeleteSnapshotsBefore deletes the snapshot rows older than date (YYYY-MM-DD) and
	// returns how many it deleted.
	DeleteSnapshotsBefore(ctx context.Context, date string) (int, error)
	// ListSnapshots returns the snapshot rows of the days from..to, both inclusive
	// (YYYY-MM-DD).
	ListSnapshots(ctx context.Context, from, to string) ([]domain.ProductLeadSnapshotRow, error)
}

type productLeadDashboardRepo struct {
	db *Scoped
}

// NewProductLeadDashboardRepository returns the Postgres implementation.
func NewProductLeadDashboardRepository(db *Scoped) ProductLeadDashboardRepository {
	return &productLeadDashboardRepo{db: db}
}

func (r *productLeadDashboardRepo) ListPolicies(ctx context.Context) ([]domain.ProductLeadPolicy, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT name, target::TEXT, COALESCE(EXTRACT(EPOCH FROM duration), 0)::float8,
		       COALESCE(schedule, ''), COALESCE(start_condition, '')
		  FROM sla_policy
		 WHERE applies_to = 'PRODUCT_DISCUSSION' AND is_active IS TRUE AND target IS NOT NULL
		 ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("list product discussion sla policies: %w", err)
	}
	defer rows.Close()
	out := []domain.ProductLeadPolicy{}
	for rows.Next() {
		var p domain.ProductLeadPolicy
		if err := rows.Scan(&p.Name, &p.Target, &p.DurationSeconds, &p.Schedule, &p.StartCondition); err != nil {
			return nil, fmt.Errorf("scan product discussion sla policy: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *productLeadDashboardRepo) ListStatuses(_ context.Context) ([]domain.ProductLeadStatus, error) {
	out := make([]domain.ProductLeadStatus, 0, len(boardStatusMap))
	for _, e := range boardStatusMap {
		out = append(out, domain.ProductLeadStatus{
			RawStatus: e.Raw, NormalizedStatus: e.Status, WaitsOn: e.WaitsOn, IsTerminal: e.IsTerminal,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].NormalizedStatus != out[j].NormalizedStatus {
			return out[i].NormalizedStatus < out[j].NormalizedStatus
		}
		return strings.ToLower(strings.TrimSpace(out[i].RawStatus)) < strings.ToLower(strings.TrimSpace(out[j].RawStatus))
	})
	return out, nil
}

func (r *productLeadDashboardRepo) ReplaceSnapshot(ctx context.Context, date string, rows []domain.ProductLeadSnapshotRow) error {
	ctx = WithSystemIdentity(ctx)
	ids := make([]string, len(rows))
	priorities := make([]*string, len(rows))
	boards := make([]*string, len(rows))
	waits := make([]string, len(rows))
	acks := make([]string, len(rows))
	ress := make([]string, len(rows))
	sides := make([]bool, len(rows))
	for i, row := range rows {
		ids[i], priorities[i], boards[i], waits[i] = row.WorkItemID, row.Priority, row.Status, row.WaitsOn
		acks[i], ress[i], sides[i] = row.AcknowledgementBucket, row.ResolutionBucket, row.OnProductSide
	}
	return r.db.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO product_discussion_sla_snapshot
			       (snapshot_date, work_item_id, priority, status, waits_on,
			        acknowledgement_bucket, resolution_bucket, on_product_side)
			SELECT $1::date, u.id::uuid, u.priority, u.status, u.waits_on, u.ack, u.res, u.side
			  FROM unnest($2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::boolean[])
			       AS u(id, priority, status, waits_on, ack, res, side)
			ON CONFLICT (snapshot_date, work_item_id) DO UPDATE SET
			       priority = EXCLUDED.priority, status = EXCLUDED.status, waits_on = EXCLUDED.waits_on,
			       acknowledgement_bucket = EXCLUDED.acknowledgement_bucket,
			       resolution_bucket = EXCLUDED.resolution_bucket, on_product_side = EXCLUDED.on_product_side,
			       created_on = now()`,
			date, ids, priorities, boards, waits, acks, ress, sides); err != nil {
			return fmt.Errorf("upsert product discussion sla snapshot: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM product_discussion_sla_snapshot
			 WHERE snapshot_date = $1::date AND work_item_id <> ALL($2::text[]::uuid[])`, date, ids); err != nil {
			return fmt.Errorf("remove stale product discussion sla snapshot rows: %w", err)
		}
		return nil
	})
}

func (r *productLeadDashboardRepo) DeleteSnapshotsBefore(ctx context.Context, date string) (int, error) {
	ctx = WithSystemIdentity(ctx)
	tag, err := r.db.Exec(ctx, `DELETE FROM product_discussion_sla_snapshot WHERE snapshot_date < $1::date`, date)
	if err != nil {
		return 0, fmt.Errorf("delete old product discussion sla snapshots: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

func (r *productLeadDashboardRepo) ListSnapshots(ctx context.Context, from, to string) ([]domain.ProductLeadSnapshotRow, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT snapshot_date::TEXT, work_item_id::TEXT, priority, status, waits_on,
		       acknowledgement_bucket, resolution_bucket, on_product_side
		  FROM product_discussion_sla_snapshot
		 WHERE snapshot_date BETWEEN $1::date AND $2::date
		 ORDER BY snapshot_date, work_item_id`, from, to)
	if err != nil {
		return nil, fmt.Errorf("list product discussion sla snapshots: %w", err)
	}
	defer rows.Close()
	out := []domain.ProductLeadSnapshotRow{}
	for rows.Next() {
		var s domain.ProductLeadSnapshotRow
		if err := rows.Scan(&s.SnapshotDate, &s.WorkItemID, &s.Priority, &s.Status, &s.WaitsOn,
			&s.AcknowledgementBucket, &s.ResolutionBucket, &s.OnProductSide); err != nil {
			return nil, fmt.Errorf("scan product discussion sla snapshot: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
