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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// SmartIncidentRepository is the smart incident flow's storage (migration 0323). Callers run it under the system
// identity: the tables, like alert, are internal only.
type SmartIncidentRepository interface {
	// WithAssignLock runs fn in one transaction holding the assignment lock; false, without running fn, when another
	// replica holds it.
	WithAssignLock(ctx context.Context, fn func(SmartAssignTx) error) (bool, error)
	// ClaimDueWindow claims the oldest open window that closed before closedBefore and is not claimed, for lease,
	// counting the attempt; false when there is none.
	ClaimDueWindow(ctx context.Context, closedBefore time.Time, lease time.Duration) (domain.SmartWindow, bool, error)
	// WindowAlerts returns a window's alerts with their default incidents, in received order.
	WindowAlerts(ctx context.Context, windowID string) ([]domain.SmartAlert, error)
	// ReleaseWindow gives a claimed window back, to be claimed again from retryAt.
	ReleaseWindow(ctx context.Context, windowID string, retryAt time.Time, lastError string) error
	// CompleteWindow closes a window and records its smart incidents, in one transaction. Recording a group again
	// replaces it.
	CompleteWindow(ctx context.Context, result domain.SmartWindowResult) error
	// IncidentByCorrelationID returns an incident with exactly this correlation id, in any state.
	IncidentByCorrelationID(ctx context.Context, correlationID string) (string, bool, error)
	// ServiceIDByName returns the newest service named name, ignoring case.
	ServiceIDByName(ctx context.Context, name string) (string, bool, error)
	// SmartIncidentNumbersOfWindow returns the numbers of the incidents made for a window's groups.
	SmartIncidentNumbersOfWindow(ctx context.Context, windowID string) ([]string, error)
}

// SmartAssignTx is what the worker may do while it holds the assignment lock.
type SmartAssignTx interface {
	// UnassignedAlerts returns alerts received after since that are in no window, with a service and environment,
	// oldest first, at most limit.
	UnassignedAlerts(ctx context.Context, since time.Time, limit int) ([]domain.SmartAlert, error)
	// RecentWindows returns the windows that closed after since, with their alert types; Closed for one no longer open.
	RecentWindows(ctx context.Context, since time.Time) ([]domain.SmartWindow, error)
	// CreateWindow opens a window and returns its id.
	CreateWindow(ctx context.Context, w domain.NewSmartWindow) (string, error)
	// Assign puts an alert in a window.
	Assign(ctx context.Context, alertID, windowID, fingerprint string) error
}

const smartAlertColumns = `a.id::text, a.number, coalesce(a.source, ''), coalesce(a.service, ''), coalesce(a.environment, ''),
coalesce(a.metric_name, ''), coalesce(a.severity, ''), coalesce(a.category, ''), coalesce(a.alert_identifier, ''),
a.gateway_received_on`

// unassignedSmartAlertsQuery reads alert_gateway_received_on's index for the time bound.
const unassignedSmartAlertsQuery = `SELECT ` + smartAlertColumns + `
FROM alert a
WHERE a.gateway_received_on > $1
  AND btrim(coalesce(a.service, '')) <> '' AND btrim(coalesce(a.environment, '')) <> ''
  AND NOT EXISTS (SELECT 1 FROM smart_incident_window_alert s WHERE s.alert_id = a.id)
ORDER BY a.gateway_received_on, a.number
LIMIT $2`

const recentSmartWindowsQuery = `SELECT w.id::text, w.group_key, w.service, w.environment, w.opened_on, w.closes_on,
coalesce(w.previous_window_id::text, ''), w.state <> 'OPEN' OR w.claimed_until IS NOT NULL OR w.attempts > 0,
coalesce(array_agg(wa.fingerprint) FILTER (WHERE wa.fingerprint IS NOT NULL), '{}')
FROM smart_incident_window w
LEFT JOIN smart_incident_window_alert wa ON wa.window_id = w.id
WHERE w.closes_on > $1
GROUP BY w.id`

const createSmartWindowQuery = `INSERT INTO smart_incident_window (group_key, service, environment, opened_on, closes_on, previous_window_id, mode)
VALUES ($1, left($2, 255), left($3, 255), $4, $5, nullif($6, '')::uuid, $7) RETURNING id::text`

const assignSmartAlertQuery = `INSERT INTO smart_incident_window_alert (alert_id, window_id, fingerprint)
VALUES ($1::uuid, $2::uuid, $3) ON CONFLICT (alert_id) DO NOTHING`

// claimSmartWindowQuery takes one due window; SKIP LOCKED lets several replicas claim different windows at once.
const claimSmartWindowQuery = `UPDATE smart_incident_window w
SET claimed_until = now() + make_interval(secs => $2), attempts = w.attempts + 1
WHERE w.id = (
  SELECT id FROM smart_incident_window
  WHERE state = 'OPEN' AND closes_on <= $1 AND (claimed_until IS NULL OR claimed_until < now())
  ORDER BY closes_on, id
  LIMIT 1
  FOR UPDATE SKIP LOCKED)
RETURNING w.id::text, w.group_key, w.service, w.environment, w.opened_on, w.closes_on, w.attempts,
  coalesce(w.previous_window_id::text, '')`

const smartWindowAlertsQuery = `SELECT ` + smartAlertColumns + `, coalesce(a.incident_id::text, ''), coalesce(wi.number, '')
FROM smart_incident_window_alert wa
JOIN alert a ON a.id = wa.alert_id
LEFT JOIN work_item wi ON wi.id = a.incident_id
WHERE wa.window_id = $1::uuid
ORDER BY a.gateway_received_on, a.number`

const releaseSmartWindowQuery = `UPDATE smart_incident_window SET claimed_until = $2, last_error = left($3, 1000)
WHERE id = $1::uuid AND state = 'OPEN'`

const completeSmartWindowQuery = `UPDATE smart_incident_window
SET state = 'DONE', outcome = $2, analysis_status = $3, closed_on = now(), claimed_until = NULL, last_error = NULL
WHERE id = $1::uuid`

const upsertSmartIncidentQuery = `INSERT INTO smart_incident (window_id, group_index, incident_id, title, summary, reasoning, ai_generated, leftover, mode)
VALUES ($1::uuid, $2, nullif($3, '')::uuid, left($4, 255), $5, $6, $7, $8, $9)
ON CONFLICT (window_id, group_index) DO UPDATE SET incident_id = EXCLUDED.incident_id, title = EXCLUDED.title,
  summary = EXCLUDED.summary, reasoning = EXCLUDED.reasoning, ai_generated = EXCLUDED.ai_generated,
  leftover = EXCLUDED.leftover, mode = EXCLUDED.mode
RETURNING id::text`

const smartIncidentNumbersOfWindowQuery = `SELECT wi.number FROM smart_incident s JOIN work_item wi ON wi.id = s.incident_id
WHERE s.window_id = $1::uuid ORDER BY s.group_index`

type smartIncidentRepository struct {
	db *Scoped
}

// NewSmartIncidentRepository returns a SmartIncidentRepository.
func NewSmartIncidentRepository(db *Scoped) SmartIncidentRepository {
	return &smartIncidentRepository{db: db}
}

func (r *smartIncidentRepository) WithAssignLock(ctx context.Context, fn func(SmartAssignTx) error) (bool, error) {
	locked := false
	err := r.db.InTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('smart-incident-assign', 0))`).Scan(&locked); err != nil {
			return fmt.Errorf("smart incident assignment lock: %w", err)
		}
		if !locked {
			return nil
		}
		return fn(smartAssignTx{tx: tx})
	})
	return locked, err
}

type smartAssignTx struct {
	tx pgx.Tx
}

func (t smartAssignTx) UnassignedAlerts(ctx context.Context, since time.Time, limit int) ([]domain.SmartAlert, error) {
	rows, err := t.tx.Query(ctx, unassignedSmartAlertsQuery, since, limit)
	if err != nil {
		return nil, fmt.Errorf("unassigned smart alerts: %w", err)
	}
	defer rows.Close()
	var out []domain.SmartAlert
	for rows.Next() {
		var a domain.SmartAlert
		if err := rows.Scan(&a.ID, &a.Number, &a.Source, &a.Service, &a.Environment, &a.MetricName, &a.Severity,
			&a.Category, &a.AlertIdentifier, &a.ReceivedOn); err != nil {
			return nil, fmt.Errorf("scan unassigned smart alert: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (t smartAssignTx) RecentWindows(ctx context.Context, since time.Time) ([]domain.SmartWindow, error) {
	rows, err := t.tx.Query(ctx, recentSmartWindowsQuery, since)
	if err != nil {
		return nil, fmt.Errorf("recent smart windows: %w", err)
	}
	defer rows.Close()
	var out []domain.SmartWindow
	for rows.Next() {
		var w domain.SmartWindow
		var fps []string
		if err := rows.Scan(&w.ID, &w.GroupKey, &w.Service, &w.Environment, &w.OpenedOn, &w.ClosesOn,
			&w.PreviousWindowID, &w.Closed, &fps); err != nil {
			return nil, fmt.Errorf("scan smart window: %w", err)
		}
		w.Fingerprints = make(map[string]bool, len(fps))
		for _, fp := range fps {
			w.Fingerprints[fp] = true
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (t smartAssignTx) CreateWindow(ctx context.Context, w domain.NewSmartWindow) (string, error) {
	var id string
	if err := t.tx.QueryRow(ctx, createSmartWindowQuery, w.GroupKey, w.Service, w.Environment, w.OpenedOn, w.ClosesOn,
		w.PreviousWindowID, string(w.Mode)).Scan(&id); err != nil {
		return "", fmt.Errorf("open smart window: %w", err)
	}
	return id, nil
}

func (t smartAssignTx) Assign(ctx context.Context, alertID, windowID, fingerprint string) error {
	if _, err := t.tx.Exec(ctx, assignSmartAlertQuery, alertID, windowID, fingerprint); err != nil {
		return fmt.Errorf("assign alert %s to smart window: %w", alertID, err)
	}
	return nil
}

func (r *smartIncidentRepository) ClaimDueWindow(ctx context.Context, closedBefore time.Time, lease time.Duration) (domain.SmartWindow, bool, error) {
	var w domain.SmartWindow
	err := r.db.QueryRow(ctx, claimSmartWindowQuery, closedBefore, lease.Seconds()).Scan(&w.ID, &w.GroupKey, &w.Service,
		&w.Environment, &w.OpenedOn, &w.ClosesOn, &w.Attempts, &w.PreviousWindowID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SmartWindow{}, false, nil
	}
	if err != nil {
		return domain.SmartWindow{}, false, fmt.Errorf("claim smart window: %w", err)
	}
	return w, true, nil
}

func (r *smartIncidentRepository) WindowAlerts(ctx context.Context, windowID string) ([]domain.SmartAlert, error) {
	rows, err := r.db.Query(ctx, smartWindowAlertsQuery, windowID)
	if err != nil {
		return nil, fmt.Errorf("smart window alerts: %w", err)
	}
	defer rows.Close()
	var out []domain.SmartAlert
	for rows.Next() {
		var a domain.SmartAlert
		if err := rows.Scan(&a.ID, &a.Number, &a.Source, &a.Service, &a.Environment, &a.MetricName, &a.Severity,
			&a.Category, &a.AlertIdentifier, &a.ReceivedOn, &a.IncidentID, &a.IncidentNumber); err != nil {
			return nil, fmt.Errorf("scan smart window alert: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *smartIncidentRepository) ReleaseWindow(ctx context.Context, windowID string, retryAt time.Time, lastError string) error {
	if _, err := r.db.Exec(ctx, releaseSmartWindowQuery, windowID, retryAt, lastError); err != nil {
		return fmt.Errorf("release smart window: %w", err)
	}
	return nil
}

func (r *smartIncidentRepository) CompleteWindow(ctx context.Context, res domain.SmartWindowResult) error {
	return r.db.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, completeSmartWindowQuery, res.WindowID, res.Outcome, res.AnalysisStatus); err != nil {
			return fmt.Errorf("complete smart window: %w", err)
		}
		for _, rec := range res.Incidents {
			var id string
			if err := tx.QueryRow(ctx, upsertSmartIncidentQuery, res.WindowID, rec.GroupIndex, rec.IncidentID, rec.Title,
				rec.Summary, rec.Reasoning, rec.AIGenerated, rec.Leftover, string(res.Mode)).Scan(&id); err != nil {
				return fmt.Errorf("record smart incident: %w", err)
			}
			if _, err := tx.Exec(ctx, `DELETE FROM smart_incident_root_cause WHERE smart_incident_id = $1::uuid`, id); err != nil {
				return fmt.Errorf("replace smart incident root causes: %w", err)
			}
			for _, rc := range rec.RootCauses {
				evidence := rc.EvidenceAlertIDs
				if evidence == nil {
					evidence = []string{}
				}
				if _, err := tx.Exec(ctx, `INSERT INTO smart_incident_root_cause (smart_incident_id, rank, description, confidence_score, evidence_alert_ids)
VALUES ($1::uuid, $2, $3, $4, $5)`, id, rc.Rank, rc.Description, rc.ConfidenceScore, evidence); err != nil {
					return fmt.Errorf("record smart incident root cause: %w", err)
				}
			}
			if _, err := tx.Exec(ctx, `DELETE FROM smart_incident_member WHERE smart_incident_id = $1::uuid`, id); err != nil {
				return fmt.Errorf("replace smart incident members: %w", err)
			}
			for _, m := range rec.Members {
				if _, err := tx.Exec(ctx, `INSERT INTO smart_incident_member (smart_incident_id, alert_id, fingerprint, incident_id)
VALUES ($1::uuid, $2::uuid, $3, nullif($4, '')::uuid)`, id, m.AlertID, m.Fingerprint, m.IncidentID); err != nil {
					return fmt.Errorf("record smart incident member: %w", err)
				}
			}
		}
		return nil
	})
}

func (r *smartIncidentRepository) IncidentByCorrelationID(ctx context.Context, correlationID string) (string, bool, error) {
	var id string
	err := r.db.QueryRow(ctx, incidentByCorrelationIDQuery, correlationID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find incident by correlation id: %w", err)
	}
	return id, true, nil
}

func (r *smartIncidentRepository) ServiceIDByName(ctx context.Context, name string) (string, bool, error) {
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

func (r *smartIncidentRepository) SmartIncidentNumbersOfWindow(ctx context.Context, windowID string) ([]string, error) {
	rows, err := r.db.Query(ctx, smartIncidentNumbersOfWindowQuery, windowID)
	if err != nil {
		return nil, fmt.Errorf("smart incident numbers of window: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
