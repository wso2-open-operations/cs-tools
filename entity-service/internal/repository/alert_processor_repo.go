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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// AlertProcessorRepository is the alert processor's storage: it locks a fingerprint while one alert of it is decided,
// and resolves service names.
type AlertProcessorRepository interface {
	// WithFingerprintLock runs fn in one transaction holding a lock on the fingerprint, so one fingerprint is decided by one worker at a time.
	WithFingerprintLock(ctx context.Context, fingerprint string, fn func(AlertFingerprintTx) error) error
	// ServiceIDByName returns the newest service named name, ignoring case, as alert-core's service lookup picks it.
	ServiceIDByName(ctx context.Context, name string) (string, bool, error)
}

// AlertFingerprintTx is what a worker may do while it holds a fingerprint's lock.
type AlertFingerprintTx interface {
	// AlertToDecide locks alert number and returns its tier, arrival and incident; false when there is no such alert.
	AlertToDecide(ctx context.Context, number string) (domain.AlertToDecide, bool, error)
	// OpenIncidentByTagPrefix returns the newest open incident whose correlation id starts with prefix and, when maxAge
	// is positive, that was created within maxAge.
	OpenIncidentByTagPrefix(ctx context.Context, prefix string, maxAge time.Duration) (string, bool, error)
	// RecentlyResolvedIncidentByTagPrefix returns the incident whose correlation id starts with prefix that was most
	// recently resolved (RESOLVED or CLOSED, resolved_on set) within window.
	RecentlyResolvedIncidentByTagPrefix(ctx context.Context, prefix string, window time.Duration) (string, bool, error)
	// ResolvedLater reports whether a resolving alert (OK, Clear) with a's fingerprint fields was received after receivedOn.
	ResolvedLater(ctx context.Context, a model.Alert, receivedOn time.Time) (bool, error)
	// IncidentByCorrelationID returns an incident with exactly this correlation id, in any state.
	IncidentByCorrelationID(ctx context.Context, correlationID string) (string, bool, error)
	// LinkIncident links alert number to the incident it raised or joined.
	LinkIncident(ctx context.Context, number, incidentID string) error
	// IncidentHasAlerts reports whether any alert is linked to the incident.
	IncidentHasAlerts(ctx context.Context, incidentID string) (bool, error)
}

// alertToDecideQuery locks the alert row, so a second decision of it waits and then sees the incident it was linked to.
const alertToDecideQuery = `SELECT tier, gateway_received_on, incident_id::text FROM alert WHERE number = $1 FOR UPDATE`

// openIncidentByTagPrefixQuery repeats idx_incident_open_alert_correlation's predicate (migration 0309) word for word,
// so the planner reads the small partial index instead of the incident table.
const openIncidentByTagPrefixQuery = `SELECT i.id::text FROM incident i
JOIN work_item w ON w.id = i.id
WHERE i.correlation_id LIKE $1
  AND i.correlation_id LIKE '[fp:%' AND i.state IN ('NEW', 'IN_PROGRESS', 'ON_HOLD')
  AND ($2::double precision <= 0 OR w.created_on > now() - make_interval(secs => $2))
ORDER BY w.created_on DESC, i.id
LIMIT 1`

// recentlyResolvedIncidentByTagPrefixQuery repeats idx_incident_resolved_alert_correlation's predicate (migration 0310)
// word for word. CLOSED counts like RESOLVED: both carry resolved_on, which is set on entering RESOLVED.
const recentlyResolvedIncidentByTagPrefixQuery = `SELECT i.id::text FROM incident i
WHERE i.correlation_id LIKE $1
  AND i.correlation_id LIKE '[fp:%' AND i.state IN ('RESOLVED', 'CLOSED') AND i.resolved_on IS NOT NULL
  AND i.resolved_on > now() - make_interval(secs => $2)
ORDER BY i.resolved_on DESC, i.id
LIMIT 1`

// alertIsResolvingSQL is alertIsResolving over the stored severity: OK and Clear, ignoring case and spaces. A severity
// it does not know counts as firing, as in the processor.
const alertIsResolvingSQL = `lower(btrim(coalesce(severity, ''))) IN ('ok', 'clear')`

// resolvedLaterQuery matches the fingerprint's fields, a NULL column as an empty field, and reads
// alert_identity_received_idx (migration 0316), whose expressions it repeats.
const resolvedLaterQuery = `SELECT EXISTS (SELECT 1 FROM alert
WHERE coalesce(alert_identifier, '') = $1 AND coalesce(metric_name, '') = $2 AND coalesce(source, '') = $3
  AND coalesce(service, '') = $4 AND coalesce(environment, '') = $5
  AND gateway_received_on > $6 AND ` + alertIsResolvingSQL + `)`

const incidentByCorrelationIDQuery = `SELECT id::text FROM incident WHERE correlation_id = $1 ORDER BY id LIMIT 1`

const linkAlertIncidentQuery = `UPDATE alert SET incident_id = $2::uuid WHERE number = $1`

// incidentHasAlertsQuery reads alert_incident_id_idx (migration 0306).
const incidentHasAlertsQuery = `SELECT EXISTS (SELECT 1 FROM alert WHERE incident_id = $1::uuid)`

const serviceIDByNameQuery = `SELECT id::text FROM service WHERE LOWER(name) = LOWER($1) ORDER BY created_on DESC, id LIMIT 1`

type alertProcessorRepository struct {
	db *Scoped
}

// NewAlertProcessorRepository returns an AlertProcessorRepository; callers run it under the system identity because alert is internal only.
func NewAlertProcessorRepository(db *Scoped) AlertProcessorRepository {
	return &alertProcessorRepository{db: db}
}

func (r *alertProcessorRepository) WithFingerprintLock(ctx context.Context, fingerprint string, fn func(AlertFingerprintTx) error) error {
	return r.db.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('alert-fingerprint:' || $1, 0))`, fingerprint); err != nil {
			return fmt.Errorf("lock alert fingerprint: %w", err)
		}
		return fn(alertFingerprintTx{tx: tx})
	})
}

func (r *alertProcessorRepository) ServiceIDByName(ctx context.Context, name string) (string, bool, error) {
	var id string
	err := r.db.QueryRow(ctx, serviceIDByNameQuery, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find service by name: %w", err)
	}
	return id, true, nil
}

type alertFingerprintTx struct {
	tx pgx.Tx
}

func (t alertFingerprintTx) AlertToDecide(ctx context.Context, number string) (domain.AlertToDecide, bool, error) {
	var a domain.AlertToDecide
	var tier string
	var incidentID *string
	err := t.tx.QueryRow(ctx, alertToDecideQuery, number).Scan(&tier, &a.ReceivedOn, &incidentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.AlertToDecide{}, false, nil
	}
	if err != nil {
		return domain.AlertToDecide{}, false, fmt.Errorf("read alert %s: %w", number, err)
	}
	a.Tier = domain.AlertTier(tier)
	if incidentID != nil {
		a.IncidentID = *incidentID
	}
	return a, true, nil
}

func (t alertFingerprintTx) OpenIncidentByTagPrefix(ctx context.Context, prefix string, maxAge time.Duration) (string, bool, error) {
	pattern := escapeLike(prefix) + "%"
	var id string
	err := t.tx.QueryRow(ctx, openIncidentByTagPrefixQuery, pattern, maxAge.Seconds()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find open incident by correlation tag: %w", err)
	}
	return id, true, nil
}

func (t alertFingerprintTx) RecentlyResolvedIncidentByTagPrefix(ctx context.Context, prefix string, window time.Duration) (string, bool, error) {
	var id string
	err := t.tx.QueryRow(ctx, recentlyResolvedIncidentByTagPrefixQuery, escapeLike(prefix)+"%", window.Seconds()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find recently resolved incident by correlation tag: %w", err)
	}
	return id, true, nil
}

func (t alertFingerprintTx) ResolvedLater(ctx context.Context, a model.Alert, receivedOn time.Time) (bool, error) {
	var found bool
	if err := t.tx.QueryRow(ctx, resolvedLaterQuery, a.UniqueIdentifier, a.MetricName, a.Source, a.Service, a.Environment, receivedOn).
		Scan(&found); err != nil {
		return false, fmt.Errorf("find a later resolving alert: %w", err)
	}
	return found, nil
}

func (t alertFingerprintTx) IncidentByCorrelationID(ctx context.Context, correlationID string) (string, bool, error) {
	var id string
	err := t.tx.QueryRow(ctx, incidentByCorrelationIDQuery, correlationID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find incident by correlation id: %w", err)
	}
	return id, true, nil
}

func (t alertFingerprintTx) LinkIncident(ctx context.Context, number, incidentID string) error {
	tag, err := t.tx.Exec(ctx, linkAlertIncidentQuery, number, incidentID)
	if err != nil {
		return fmt.Errorf("link alert %s to its incident: %w", number, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("link alert %s to its incident: no such alert", number)
	}
	return nil
}

func (t alertFingerprintTx) IncidentHasAlerts(ctx context.Context, incidentID string) (bool, error) {
	var found bool
	if err := t.tx.QueryRow(ctx, incidentHasAlertsQuery, incidentID).Scan(&found); err != nil {
		return false, fmt.Errorf("find the alerts of incident %s: %w", incidentID, err)
	}
	return found, nil
}

// escapeLike escapes LIKE's wildcards and its escape character, so prefix matches literally.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
