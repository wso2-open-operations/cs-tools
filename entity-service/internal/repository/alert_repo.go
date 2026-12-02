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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// AlertRepository is the alert consumer's storage. Callers run it under the system identity: alert is internal only.
type AlertRepository interface {
	// StoredMessageKey returns the first of keys (a message's possible stored ids, in order of preference) whose rows are
	// already stored, or "" when none is, so a redelivery reserves no new numbers.
	StoredMessageKey(ctx context.Context, keys []string) (string, error)
	// ReserveAlertIDs returns n new alert numbers (ALT followed by nine digits, from alert_seq), in ascending order.
	ReserveAlertIDs(ctx context.Context, n int) ([]string, error)
	// InsertAlerts stores alert and error rows in one statement and returns how many were new. A row whose message was
	// already stored is skipped, so a redelivered message stores nothing.
	InsertAlerts(ctx context.Context, alerts []domain.NewAlert) (int64, error)
}

// alertIDFormat turns a sequence value into an alert number.
const alertIDFormat = "ALT%09d"

// storedMessageKeyQuery reads the unique key alert_message_key (message_id, message_index), added by migration 0315.
const storedMessageKeyQuery = `SELECT message_id FROM alert WHERE message_id = ANY($1::text[])
ORDER BY array_position($1::text[], message_id) LIMIT 1`

const reserveAlertIDsQuery = `SELECT nextval('alert_seq') FROM generate_series(1, $1)`

// insertAlertsQuery stores the rows in one statement: each alert's fields in their own columns, keyed by the ALT number
// (alert.id is a UUID the table generates). An error row is stored as ERROR, so NEW counts only alerts the processor will take.
const insertAlertsQuery = `INSERT INTO alert (number, source, service, environment, metric_name, severity, category, unique_identifier,
                   assignment_group, fingerprint, tier, message_id, message_index, raw_body, content_type, error_reason, error,
                   received_on, delivery_id, status)
SELECT a.*, CASE WHEN a.error_reason IS NULL THEN 'NEW' ELSE 'ERROR' END
FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[], $9::text[],
            $10::text[], $11::text[], $12::text[], $13::int[], $14::bytea[], $15::text[], $16::text[], $17::text[],
            $18::timestamptz[], $19::text[])
    AS a(number, source, service, environment, metric_name, severity, category, unique_identifier, assignment_group,
         fingerprint, tier, message_id, message_index, raw_body, content_type, error_reason, error, received_on, delivery_id)
ON CONFLICT (message_id, message_index) DO NOTHING`

type alertRepository struct {
	db *Scoped
}

// NewAlertRepository returns an AlertRepository.
func NewAlertRepository(db *Scoped) AlertRepository {
	return &alertRepository{db: db}
}

func (r *alertRepository) StoredMessageKey(ctx context.Context, keys []string) (string, error) {
	if len(keys) == 0 {
		return "", nil
	}
	var key string
	err := r.db.QueryRow(ctx, storedMessageKeyQuery, keys).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("find stored message: %w", err)
	}
	return key, nil
}

func (r *alertRepository) ReserveAlertIDs(ctx context.Context, n int) ([]string, error) {
	if n <= 0 {
		return nil, nil
	}
	rows, err := r.db.Query(ctx, reserveAlertIDsQuery, n)
	if err != nil {
		return nil, fmt.Errorf("reserve alert ids: %w", err)
	}
	seqs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("reserve alert ids: %w", err)
	}
	ids := make([]string, len(seqs))
	for i, v := range seqs {
		ids[i] = fmt.Sprintf(alertIDFormat, v)
	}
	return ids, nil
}

func (r *alertRepository) InsertAlerts(ctx context.Context, alerts []domain.NewAlert) (int64, error) {
	if len(alerts) == 0 {
		return 0, nil
	}
	n := len(alerts)
	var (
		numbers, tiers, messageIDs                           = make([]string, n), make([]string, n), make([]string, n)
		sources, services, environments, metricNames         = make([]*string, n), make([]*string, n), make([]*string, n), make([]*string, n)
		severities, categories, uniqueIDs, assignmentGroups  = make([]*string, n), make([]*string, n), make([]*string, n), make([]*string, n)
		fingerprints, contentTypes, errorReasons, errorTexts = make([]*string, n), make([]*string, n), make([]*string, n), make([]*string, n)
		deliveryIDs                                          = make([]*string, n)
		indexes                                              = make([]int32, n)
		rawBodies                                            = make([][]byte, n)
		receivedOn                                           = make([]time.Time, n)
	)
	for i, a := range alerts {
		numbers[i] = a.ID
		if len(a.Alert) > 0 {
			var f model.Alert
			if err := json.Unmarshal(a.Alert, &f); err != nil {
				return 0, fmt.Errorf("insert alerts: read alert %d: %w", i, err)
			}
			// The fingerprint's fields are stored even when empty, so the row always has them; the rest only when set.
			sources[i], services[i], environments[i], metricNames[i], uniqueIDs[i] =
				&f.Source, &f.Service, &f.Environment, &f.MetricName, &f.UniqueIdentifier
			severities[i], categories[i], assignmentGroups[i] = nullIfEmpty(f.Severity), nullIfEmpty(f.Category), nullIfEmpty(f.AssignmentGroup)
		} else {
			sources[i] = nullIfEmpty(a.Source)
		}
		fingerprints[i] = nullIfEmpty(a.Fingerprint)
		tiers[i] = string(a.Tier)
		messageIDs[i] = a.MessageID
		indexes[i] = int32(a.MessageIndex) // #nosec G115 -- a message carries a handful of alerts
		rawBodies[i] = a.RawBody
		contentTypes[i] = nullIfEmpty(a.ContentType)
		errorReasons[i] = nullIfEmpty(a.ErrorReason)
		errorTexts[i] = nullIfEmpty(a.Error)
		receivedOn[i] = a.ReceivedOn
		deliveryIDs[i] = nullIfEmpty(a.DeliveryID)
	}
	tag, err := r.db.Exec(ctx, insertAlertsQuery, numbers, sources, services, environments, metricNames, severities, categories,
		uniqueIDs, assignmentGroups, fingerprints, tiers, messageIDs, indexes, rawBodies, contentTypes, errorReasons, errorTexts,
		receivedOn, deliveryIDs)
	if err != nil {
		return 0, fmt.Errorf("insert alerts: %w", err)
	}
	return tag.RowsAffected(), nil
}

// alertFieldColumns are an alert's fields as alert stores them, in the order alertFields scans them; prefix names the
// table's alias, with its dot.
func alertFieldColumns(prefix string) string {
	cols := []string{"source", "service", "environment", "metric_name", "severity", "category", "unique_identifier", "assignment_group"}
	for i, c := range cols {
		cols[i] = prefix + c
	}
	return strings.Join(cols, ", ")
}

// alertFields receives alertFieldColumns; a NULL column is an empty field.
type alertFields struct {
	source, service, environment, metricName, severity, category, uniqueIdentifier, assignmentGroup *string
}

func (f *alertFields) dests() []any {
	return []any{&f.source, &f.service, &f.environment, &f.metricName, &f.severity, &f.category, &f.uniqueIdentifier, &f.assignmentGroup}
}

// json is the canonical alert the columns hold, as alert.created and the work notes read it.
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
		AssignmentGroup: str(f.assignmentGroup),
	})
}
