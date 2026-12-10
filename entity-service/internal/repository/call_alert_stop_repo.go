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
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// CallAlertStopRow is one stop to record (migration 0325).
type CallAlertStopRow struct {
	TargetType  string
	TargetID    string
	Reason      string
	RequestedBy string // the caller's email
	RequestedOn time.Time
}

// CallAlertStopRepository is the call_alert_stop audit table.
type CallAlertStopRepository interface {
	// Create records a stop and returns it with the requester's name.
	Create(ctx context.Context, row CallAlertStopRow) (domain.CallAlertStop, string, error)
	// MarkPublished stamps a stop as sent to the event bus.
	MarkPublished(ctx context.Context, id string, at time.Time) error
}

type callAlertStopRepository struct{ db *pgxpool.Pool }

// NewCallAlertStopRepository constructs a CallAlertStopRepository.
func NewCallAlertStopRepository(db *pgxpool.Pool) CallAlertStopRepository {
	return &callAlertStopRepository{db: db}
}

func (r *callAlertStopRepository) Create(ctx context.Context, row CallAlertStopRow) (domain.CallAlertStop, string, error) {
	out := domain.CallAlertStop{TargetType: row.TargetType, TargetID: row.TargetID, Reason: row.Reason}
	var name string
	err := r.db.QueryRow(ctx, `
		INSERT INTO call_alert_stop (target_type, target_id, reason, requested_by, requested_on)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id::text, requested_on,
		          COALESCE((SELECT `+engineerName+` FROM "user" u
		                     WHERE lower(u.email) = lower($4) ORDER BY u.is_active DESC LIMIT 1), '')`,
		row.TargetType, row.TargetID, row.Reason, row.RequestedBy, row.RequestedOn).Scan(&out.ID, &out.RequestedOn, &name)
	if err != nil {
		return domain.CallAlertStop{}, "", fmt.Errorf("record call alert stop: %w", err)
	}
	return out, name, nil
}

func (r *callAlertStopRepository) MarkPublished(ctx context.Context, id string, at time.Time) error {
	if _, err := r.db.Exec(ctx, `UPDATE call_alert_stop SET published_on = $2 WHERE id = $1::uuid`, id, at); err != nil {
		return fmt.Errorf("mark call alert stop published: %w", err)
	}
	return nil
}
