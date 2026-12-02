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
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// AlertOutboxRepository is the alert table seen as the outbox of alert.created: the consumer marks a message's alerts
// published right after storing them, and the sweep picks up whatever was never published or is due for a retry.
// published_on is always set before the event is sent and cleared again if the send fails, so the processor never
// receives an event for an alert that is not marked published.
type AlertOutboxRepository interface {
	// MarkMessageAlertsPublished stamps published_on on the message's alerts that are still undecided, due and not
	// claimed, and returns them in the message's order. Error rows are never returned.
	MarkMessageAlertsPublished(ctx context.Context, messageID string) ([]domain.AlertToPublish, error)
	// MarkAlertsToPublish takes up to limit undecided alerts that were never published and are older than grace, or whose
	// retry is due, priority tier first and oldest first, and stamps published_on, committing at once, so no lock is
	// held while they are published.
	MarkAlertsToPublish(ctx context.Context, grace time.Duration, limit int) ([]domain.AlertToPublish, error)
	// UnmarkPublished clears published_on on alerts that were marked but could not be published, so they are taken again.
	UnmarkPublished(ctx context.Context, ids []string) error
	// RepublishStale clears published_on on alerts published longer than olderThan ago that are still undecided and
	// not claimed (a lost event, or a processor that died), so the sweep publishes them again; it returns how many.
	RepublishStale(ctx context.Context, olderThan time.Duration) (int64, error)
}

// markMessageAlertsPublishedQuery reads the message through its unique key (alert_message_key). A row whose retry is
// not due yet, or that a processor holds, is left alone: the sweep or the processor finishes it.
var markMessageAlertsPublishedQuery = `WITH marked AS (
    UPDATE alert SET published_on = now()
    WHERE message_id = $1 AND processed_on IS NULL AND error_reason IS NULL
      AND (next_attempt_on IS NULL OR next_attempt_on <= now())
      AND (claim_expires_on IS NULL OR claim_expires_on < now())
    RETURNING number, ` + alertFieldColumns("") + `, fingerprint, tier, received_on, message_id, message_index, delivery_id
)
SELECT m.number, ` + alertFieldColumns("m.") + `, ` + alertMessageRawBody + `, m.fingerprint, m.tier, m.received_on, m.delivery_id, m.message_index FROM marked m`

// alertMessageRawBody is the raw body of marked alert m's message, kept on the message's first row only.
const alertMessageRawBody = `(SELECT f.raw_body FROM alert f WHERE f.message_id = m.message_id AND f.message_index = 0)`

// markAlertsToPublishQuery reads alert_unpublished_idx (migration 0315). The grace keeps the sweep off rows the consumer
// is publishing right now. SKIP LOCKED lets every replica's sweep run at once.
var markAlertsToPublishQuery = `WITH picked AS (
    SELECT number FROM alert
    WHERE processed_on IS NULL AND error_reason IS NULL AND published_on IS NULL
      AND ((next_attempt_on IS NULL AND created_on < now() - make_interval(secs => $1::double precision))
           OR next_attempt_on <= now())
    ORDER BY (tier = 'priority') DESC, number
    LIMIT $2
    FOR UPDATE SKIP LOCKED
), marked AS (
    UPDATE alert a SET published_on = now()
    FROM picked WHERE a.number = picked.number
    RETURNING a.number, ` + alertFieldColumns("a.") + `, a.fingerprint, a.tier, a.received_on, a.message_id, a.delivery_id
)
SELECT m.number, ` + alertFieldColumns("m.") + `, ` + alertMessageRawBody + `, m.fingerprint, m.tier, m.received_on, m.delivery_id FROM marked m`

const unmarkPublishedQuery = `UPDATE alert SET published_on = NULL
WHERE number = ANY($1::text[]) AND processed_on IS NULL`

const republishStaleQuery = `UPDATE alert SET published_on = NULL
WHERE processed_on IS NULL AND error_reason IS NULL AND published_on IS NOT NULL
  AND published_on < now() - make_interval(secs => $1::double precision)
  AND (claim_expires_on IS NULL OR claim_expires_on < now())`

// scanAlertToPublish reads a marked row's number, fields, raw body, fingerprint, tier, receive time and delivery id,
// then extra, the columns that follow them.
func scanAlertToPublish(row pgx.CollectableRow, extra ...any) (domain.AlertToPublish, error) {
	var a domain.AlertToPublish
	var fields alertFields
	var fingerprint, deliveryID *string
	var tier string
	dests := append([]any{&a.ID}, fields.dests()...)
	dests = append(dests, &a.RawBody, &fingerprint, &tier, &a.ReceivedOn, &deliveryID)
	if err := row.Scan(append(dests, extra...)...); err != nil {
		return a, err
	}
	body, err := fields.json()
	if err != nil {
		return a, err
	}
	a.Alert = body
	if fingerprint != nil {
		a.Fingerprint = *fingerprint
	}
	if deliveryID != nil {
		a.DeliveryID = *deliveryID
	}
	a.Tier = domain.AlertTier(tier)
	return a, nil
}

type alertOutboxRepository struct {
	db *Scoped
}

// NewAlertOutboxRepository returns an AlertOutboxRepository; callers run it under the system identity because alert is
// internal only.
func NewAlertOutboxRepository(db *Scoped) AlertOutboxRepository {
	return &alertOutboxRepository{db: db}
}

func (r *alertOutboxRepository) MarkMessageAlertsPublished(ctx context.Context, messageID string) ([]domain.AlertToPublish, error) {
	rows, err := r.db.Query(ctx, markMessageAlertsPublishedQuery, messageID)
	if err != nil {
		return nil, fmt.Errorf("mark message alerts published: %w", err)
	}
	type indexed struct {
		alert domain.AlertToPublish
		index int
	}
	marked, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (indexed, error) {
		var m indexed
		var err error
		m.alert, err = scanAlertToPublish(row, &m.index)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("mark message alerts published: %w", err)
	}
	// RETURNING has no order; publish in the message's order, so one fingerprint's alerts keep it.
	slices.SortFunc(marked, func(a, b indexed) int { return a.index - b.index })
	out := make([]domain.AlertToPublish, len(marked))
	for i, m := range marked {
		out[i] = m.alert
	}
	return out, nil
}

func (r *alertOutboxRepository) MarkAlertsToPublish(ctx context.Context, grace time.Duration, limit int) ([]domain.AlertToPublish, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.db.Query(ctx, markAlertsToPublishQuery, grace.Seconds(), limit)
	if err != nil {
		return nil, fmt.Errorf("mark alerts to publish: %w", err)
	}
	marked, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.AlertToPublish, error) {
		return scanAlertToPublish(row)
	})
	if err != nil {
		return nil, fmt.Errorf("mark alerts to publish: %w", err)
	}
	// RETURNING has no order; publish the priority tier first, then oldest first, as the query chose them.
	slices.SortFunc(marked, func(a, b domain.AlertToPublish) int {
		if (a.Tier == domain.AlertTierPriority) != (b.Tier == domain.AlertTierPriority) {
			if a.Tier == domain.AlertTierPriority {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return marked, nil
}

func (r *alertOutboxRepository) UnmarkPublished(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := r.db.Exec(ctx, unmarkPublishedQuery, ids); err != nil {
		return fmt.Errorf("unmark published alerts: %w", err)
	}
	return nil
}

func (r *alertOutboxRepository) RepublishStale(ctx context.Context, olderThan time.Duration) (int64, error) {
	tag, err := r.db.Exec(ctx, republishStaleQuery, olderThan.Seconds())
	if err != nil {
		return 0, fmt.Errorf("republish stale alerts: %w", err)
	}
	return tag.RowsAffected(), nil
}
