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
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// WSO2CloudMAURepository stores WSO2 Cloud orgs' monthly active users (migration 0323).
type WSO2CloudMAURepository interface {
	// Record upserts the counts for month (the first day of the month, UTC) and claims the month for computedAt's
	// computation, in one transaction, and returns how many counts it wrote. A batch computed before the month's latest
	// computation writes nothing and returns 0. final (the computation's last batch) marks the month complete and drops
	// the month's counts from older computations (orgs this one left out read 0); a month is read only once complete,
	// and stays complete while a later computation's batches arrive. Org ids must already be lower-cased.
	Record(ctx context.Context, month time.Time, computedAt time.Time, items []domain.WSO2CloudOrgMAUCount, final bool) (int, error)
	// OrgMonths returns the org's count for each of the latest `months` complete months, newest first; 0 for a
	// complete month with no row for the org.
	OrgMonths(ctx context.Context, orgID string, months int) ([]domain.WSO2CloudOrgMAUMonth, error)
}

type wso2CloudMAURepository struct {
	db *pgxpool.Pool
}

// NewWSO2CloudMAURepository constructs a WSO2CloudMAURepository.
func NewWSO2CloudMAURepository(db *pgxpool.Pool) WSO2CloudMAURepository {
	return &wso2CloudMAURepository{db: db}
}

func (r *wso2CloudMAURepository) Record(ctx context.Context, month time.Time, computedAt time.Time, items []domain.WSO2CloudOrgMAUCount, final bool) (int, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("record wso2 cloud mau: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Claim the month first. A batch older than the month's latest computation changes nothing: a newer computation
	// may have left an org out (it had no activity), and an older batch that still lists it must not bring its count
	// back. Batches of one computation share their computedAt, so they all pass. The conflicting row is locked until
	// the commit, so concurrent batches of one month are serialized.
	var claimed time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO wso2_cloud_mau_month (month, computed_at) VALUES ($1::date, $2::timestamptz)
		ON CONFLICT (month) DO UPDATE SET computed_at = EXCLUDED.computed_at
		 WHERE wso2_cloud_mau_month.computed_at <= EXCLUDED.computed_at
		RETURNING computed_at`, month, computedAt).Scan(&claimed)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("record wso2 cloud mau: record month: %w", err)
	}

	written := 0
	if len(items) > 0 {
		ids := make([]string, len(items))
		counts := make([]int32, len(items))
		for i, it := range items {
			ids[i] = it.OrgID
			counts[i] = int32(it.ActiveUsers) // #nosec G115 -- the service caps a count well below MaxInt32
		}
		// The same rule per org: a later computation of the month replaces the count, an older one never does.
		tag, err := tx.Exec(ctx, `
			INSERT INTO wso2_cloud_org_mau (org_id, month, active_users, computed_at)
			SELECT u.org_id, $1::date, u.active_users, $2::timestamptz
			FROM UNNEST($3::text[], $4::int[]) AS u(org_id, active_users)
			ON CONFLICT (org_id, month) DO UPDATE
			   SET active_users = EXCLUDED.active_users, computed_at = EXCLUDED.computed_at
			 WHERE wso2_cloud_org_mau.computed_at <= EXCLUDED.computed_at`,
			month, computedAt, ids, counts)
		if err != nil {
			return 0, fmt.Errorf("record wso2 cloud mau: upsert counts: %w", err)
		}
		written = int(tag.RowsAffected())
	}
	if final {
		// The computation is whole now, so a count it did not write is from an older one: the org had no activity in
		// this computation and reads 0, not the older count. This transaction still holds the month (claimed above),
		// so no newer computation's rows can be among them.
		if _, err := tx.Exec(ctx, `DELETE FROM wso2_cloud_org_mau WHERE month = $1::date AND computed_at < $2::timestamptz`,
			month, computedAt); err != nil {
			return 0, fmt.Errorf("record wso2 cloud mau: drop superseded counts: %w", err)
		}
		// Only this computation's last batch completes the month: complete is never set back to false, so a month
		// read before keeps being read while a later computation is part way through.
		if _, err := tx.Exec(ctx, `UPDATE wso2_cloud_mau_month SET complete = true WHERE month = $1::date AND computed_at = $2::timestamptz`,
			month, computedAt); err != nil {
			return 0, fmt.Errorf("record wso2 cloud mau: complete month: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("record wso2 cloud mau: commit: %w", err)
	}
	return written, nil
}

func (r *wso2CloudMAURepository) OrgMonths(ctx context.Context, orgID string, months int) ([]domain.WSO2CloudOrgMAUMonth, error) {
	rows, err := r.db.Query(ctx, `
		SELECT m.month, COALESCE(o.active_users, 0), COALESCE(o.computed_at, m.computed_at)
		FROM (SELECT month, computed_at FROM wso2_cloud_mau_month WHERE complete ORDER BY month DESC LIMIT $2) m
		LEFT JOIN wso2_cloud_org_mau o ON o.month = m.month AND o.org_id = $1
		ORDER BY m.month DESC`, orgID, months)
	if err != nil {
		return nil, fmt.Errorf("wso2 cloud org mau: query: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.WSO2CloudOrgMAUMonth, error) {
		var (
			month      time.Time
			users      int32
			computedAt time.Time
		)
		if err := row.Scan(&month, &users, &computedAt); err != nil {
			return domain.WSO2CloudOrgMAUMonth{}, err
		}
		return domain.WSO2CloudOrgMAUMonth{Month: month.Format("2006-01"), ActiveUsers: int(users), ComputedAt: computedAt.UTC()}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("wso2 cloud org mau: scan: %w", err)
	}
	return out, nil
}
