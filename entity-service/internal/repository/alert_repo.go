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
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// AlertRepository is the alert consumer's storage. Callers run it under the system identity: alert is internal only.
type AlertRepository interface {
	// StoreAlerts stores one queue message's alerts, numbering them (ALT followed by nine digits, from alert_seq) in
	// order, and returns them as alert.created publishes them, with stored true. A message whose delivery id already has
	// alerts (a redelivery) stores nothing: those alerts are returned instead, oldest first, with stored false. Alerts
	// with no delivery id are always stored.
	StoreAlerts(ctx context.Context, deliveryID string, alerts []domain.NewAlert) (published []domain.AlertToPublish, stored bool, err error)
}

// alertIDFormat turns a sequence value into an alert number.
const alertIDFormat = "ALT%09d"

const reserveAlertIDsQuery = `SELECT nextval('alert_seq') FROM generate_series(1, $1)`

// lockAlertDeliveryQuery serialises the stores of one delivery id, so two deliveries of one message never both store it.
const lockAlertDeliveryQuery = `SELECT pg_advisory_xact_lock(hashtextextended('alert-delivery:' || $1, 0))`

// storedAlertsByDeliveryQuery reads alert_delivery_id_idx (migration 0316).
var storedAlertsByDeliveryQuery = `SELECT number, ` + alertFieldColumns("") + `, raw_body FROM alert WHERE delivery_id = $1 ORDER BY number`

// insertAlertsQuery stores the alerts in one statement, each field in its own column, keyed by the ALT number
// (alert.id is a UUID the table generates).
const insertAlertsQuery = `INSERT INTO alert (number, source, service, environment, metric_name, severity, category, unique_identifier,
                   tier, raw_body, received_on, delivery_id)
SELECT * FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[],
                     $9::text[], $10::bytea[], $11::timestamptz[], $12::text[])`

type alertRepository struct {
	db *Scoped
}

// NewAlertRepository returns an AlertRepository.
func NewAlertRepository(db *Scoped) AlertRepository {
	return &alertRepository{db: db}
}

func (r *alertRepository) StoreAlerts(ctx context.Context, deliveryID string, alerts []domain.NewAlert) ([]domain.AlertToPublish, bool, error) {
	if len(alerts) == 0 {
		return nil, false, nil
	}
	var published []domain.AlertToPublish
	stored := false
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		if deliveryID != "" {
			if _, err := tx.Exec(ctx, lockAlertDeliveryQuery, deliveryID); err != nil {
				return fmt.Errorf("lock alert delivery: %w", err)
			}
			existing, err := storedAlertsByDelivery(ctx, tx, deliveryID)
			if err != nil {
				return err
			}
			if len(existing) > 0 {
				published = existing
				return nil
			}
		}
		ids, err := reserveAlertIDs(ctx, tx, len(alerts))
		if err != nil {
			return err
		}
		if err := insertAlerts(ctx, tx, ids, alerts); err != nil {
			return err
		}
		published = make([]domain.AlertToPublish, len(alerts))
		for i, a := range alerts {
			published[i] = domain.AlertToPublish{ID: ids[i], Alert: a.Alert, RawBody: a.RawBody, DeliveryID: a.DeliveryID}
		}
		stored = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return published, stored, nil
}

func reserveAlertIDs(ctx context.Context, tx pgx.Tx, n int) ([]string, error) {
	rows, err := tx.Query(ctx, reserveAlertIDsQuery, n)
	if err != nil {
		return nil, fmt.Errorf("reserve alert ids: %w", err)
	}
	seqs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("reserve alert ids: %w", err)
	}
	if len(seqs) != n {
		return nil, fmt.Errorf("reserve alert ids: got %d for %d alerts", len(seqs), n)
	}
	ids := make([]string, n)
	for i, v := range seqs {
		ids[i] = fmt.Sprintf(alertIDFormat, v)
	}
	return ids, nil
}

func insertAlerts(ctx context.Context, tx pgx.Tx, ids []string, alerts []domain.NewAlert) error {
	n := len(alerts)
	var (
		tiers                                        = make([]string, n)
		sources, services, environments, metricNames = make([]*string, n), make([]*string, n), make([]*string, n), make([]*string, n)
		uniqueIDs                                    = make([]*string, n)
		severities, categories, deliveryIDs          = make([]*string, n), make([]*string, n), make([]*string, n)
		rawBodies                                    = make([][]byte, n)
		receivedOn                                   = make([]time.Time, n)
	)
	for i, a := range alerts {
		var f model.Alert
		if err := json.Unmarshal(a.Alert, &f); err != nil {
			return fmt.Errorf("insert alerts: read alert %d: %w", i, err)
		}
		// A field the source sent none of is NULL; reading it back gives "" again, so the fingerprint is unchanged.
		sources[i], services[i], environments[i], metricNames[i], uniqueIDs[i] =
			nullIfEmpty(f.Source), nullIfEmpty(f.Service), nullIfEmpty(f.Environment), nullIfEmpty(f.MetricName), nullIfEmpty(f.UniqueIdentifier)
		severities[i], categories[i] = nullIfEmpty(f.Severity), nullIfEmpty(f.Category)
		tiers[i] = string(a.Tier)
		rawBodies[i] = a.RawBody
		receivedOn[i] = a.ReceivedOn
		deliveryIDs[i] = nullIfEmpty(a.DeliveryID)
	}
	if _, err := tx.Exec(ctx, insertAlertsQuery, ids, sources, services, environments, metricNames, severities, categories,
		uniqueIDs, tiers, rawBodies, receivedOn, deliveryIDs); err != nil {
		return fmt.Errorf("insert alerts: %w", err)
	}
	return nil
}

func storedAlertsByDelivery(ctx context.Context, tx pgx.Tx, deliveryID string) ([]domain.AlertToPublish, error) {
	rows, err := tx.Query(ctx, storedAlertsByDeliveryQuery, deliveryID)
	if err != nil {
		return nil, fmt.Errorf("find the alerts of delivery %s: %w", deliveryID, err)
	}
	defer rows.Close()
	var out []domain.AlertToPublish
	for rows.Next() {
		a := domain.AlertToPublish{DeliveryID: deliveryID}
		var fields alertFields
		if err := rows.Scan(append(append([]any{&a.ID}, fields.dests()...), &a.RawBody)...); err != nil {
			return nil, fmt.Errorf("read an alert of delivery %s: %w", deliveryID, err)
		}
		if a.Alert, err = fields.json(); err != nil {
			return nil, fmt.Errorf("read an alert of delivery %s: %w", deliveryID, err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find the alerts of delivery %s: %w", deliveryID, err)
	}
	return out, nil
}

// alertFieldColumns are an alert's fields as alert stores them, in the order alertFields scans them; prefix names the
// table's alias, with its dot.
func alertFieldColumns(prefix string) string {
	cols := []string{"source", "service", "environment", "metric_name", "severity", "category", "unique_identifier"}
	for i, c := range cols {
		cols[i] = prefix + c
	}
	return strings.Join(cols, ", ")
}

// alertFields receives alertFieldColumns; a NULL column is an empty field.
type alertFields struct {
	source, service, environment, metricName, severity, category, uniqueIdentifier *string
}

func (f *alertFields) dests() []any {
	return []any{&f.source, &f.service, &f.environment, &f.metricName, &f.severity, &f.category, &f.uniqueIdentifier}
}

// json is the canonical alert the columns hold, as alert.created carries it.
func (f *alertFields) json() (json.RawMessage, error) {
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	return json.Marshal(model.Alert{
		Source: str(f.source), Service: str(f.service), Environment: str(f.environment), MetricName: str(f.metricName),
		Severity: str(f.severity), Category: str(f.category), UniqueIdentifier: str(f.uniqueIdentifier),
	})
}
