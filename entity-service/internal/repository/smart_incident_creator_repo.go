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
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// ErrSmartWindowClaimLost is a write for a window whose claim ran out and was taken over, or that is already closed:
// the window is another worker's, and nothing was written.
var ErrSmartWindowClaimLost = errors.New("smart window: the claim was taken over")

// SmartIncidentCreatorRepository is the smart incident flow's storage (migration 0323). Callers run it under the system
// identity: the tables, like alert, are internal only. The writes for a claimed window (its plan, groups, release,
// interruption and close) are made under its claim, and are ErrSmartWindowClaimLost once another claim took it over.
type SmartIncidentCreatorRepository interface {
	// WithAssignLock runs fn in one transaction holding the assignment lock; false, without running fn, when another
	// replica holds it.
	WithAssignLock(ctx context.Context, fn func(SmartAssignTx) error) (bool, error)
	// ClaimDueWindow claims the oldest open window that closed before closedBefore and is not claimed, for lease,
	// counting the attempt; false when there is none. The window carries its stored plan, if any.
	ClaimDueWindow(ctx context.Context, closedBefore time.Time, lease time.Duration) (domain.SmartWindow, bool, error)
	// SaveWindowPlan stores an open window's grouping, before any of its incidents is created.
	SaveWindowPlan(ctx context.Context, win domain.SmartWindow, plan domain.SmartWindowPlan) error
	// InterruptWindow gives back a window whose work was cut short by a shutdown: claimable at once, and the attempt
	// its claim counted is not counted.
	InterruptWindow(ctx context.Context, win domain.SmartWindow) error
	// PurgeClosedWindows deletes, at most batch of each, the alert assignments of windows closed before closedBefore
	// and those windows that raised no incident (their groups go with them); a window that raised an incident is kept
	// as that incident's record. It returns how many rows it deleted, and refuses a cutoff less than a day ago.
	PurgeClosedWindows(ctx context.Context, closedBefore time.Time, batch int) (int64, error)
	// WindowAlerts returns a window's alerts with their default incidents, in received order.
	WindowAlerts(ctx context.Context, windowID string) ([]domain.SmartAlert, error)
	// ReleaseWindow gives a claimed window back, to be claimed again from retryAt.
	ReleaseWindow(ctx context.Context, win domain.SmartWindow, retryAt time.Time, lastError string) error
	// RecordSmartIncidents records groups of a window that is still open, with the window's analysis status, in one
	// transaction: from then on resolving a group's incident resolves its members' incidents. CompleteWindow records
	// them again when the window closes. resolves is false when resolving a group's incident, as given, will not reach
	// its members: the group keeps another incident, recorded before, or the one it keeps had already ended (resolved,
	// closed or canceled), so its resolve ran before the members were recorded. A group whose incident has ended keeps the
	// member incidents it had and takes no new one.
	RecordSmartIncidents(ctx context.Context, result domain.SmartWindowResult) (resolves bool, err error)
	// CompleteWindow closes a window and records its smart incidents, in one transaction. Recording a group again
	// replaces it. The window keeps result.LastError (a FAILED window's), else none.
	CompleteWindow(ctx context.Context, result domain.SmartWindowResult) error
	// IncidentByCorrelationID returns an incident with exactly this correlation id, in any state.
	IncidentByCorrelationID(ctx context.Context, correlationID string) (string, bool, error)
	// ServiceIDByName returns the newest service named name, ignoring case.
	ServiceIDByName(ctx context.Context, name string) (string, bool, error)
	// SmartIncidentNumbersOfWindow returns the numbers of the incidents made for a window's groups.
	SmartIncidentNumbersOfWindow(ctx context.Context, windowID string) ([]string, error)
}

// SmartAlertExclusions are the services whose alerts are never grouped: the catch-all names, compared as
// model.IsCatchAllService normalises a name (lower case, spaces, underscores and hyphens as one space), and the
// service DefaultServiceID names, matched as ServiceIDByName finds a service (the newest of that name, ignoring case).
type SmartAlertExclusions struct {
	CatchAllServices []string
	DefaultServiceID string
}

// SmartAssignTx is what the worker may do while it holds the assignment lock.
type SmartAssignTx interface {
	// UnassignedAlerts returns alerts received after since that are in no window, with a service and environment,
	// and not of a service skip names, oldest first, at most limit. Skipping happens before the limit: such alerts
	// are never assigned, so left in they would come back every pass and fill the batch.
	UnassignedAlerts(ctx context.Context, since time.Time, limit int, skip SmartAlertExclusions) ([]domain.SmartAlert, error)
	// RecentWindows returns the windows that closed after since, with their alert types; Closed for one no longer open.
	RecentWindows(ctx context.Context, since time.Time) ([]domain.SmartWindow, error)
	// CreateWindow opens a window and returns its id.
	CreateWindow(ctx context.Context, w domain.NewSmartWindow) (string, error)
	// Assign puts an alert in a window.
	Assign(ctx context.Context, alertID, windowID, fingerprint string) error
	// LastAssignedOn returns when an alert was last put in a window; zero when none ever was.
	LastAssignedOn(ctx context.Context) (time.Time, error)
}

const smartAlertColumns = `a.id::text, a.number, coalesce(a.source, ''), coalesce(a.service, ''), coalesce(a.environment, ''),
coalesce(a.metric_name, ''), coalesce(a.severity, ''), coalesce(a.category, ''), coalesce(a.alert_identifier, ''),
a.gateway_received_on`

// smartSpaceRanges are the characters unicode.IsSpace counts as white space, which strings.TrimSpace and
// strings.Fields (the creator's own checks, model.IsCatchAllService) trim and split on. Postgres' btrim and
// [[:space:]] cover fewer (btrim only ' ', [[:space:]] depends on the locale), so the query spells them out.
var smartSpaceRanges = [][2]rune{
	{'\t', '\r'}, {' ', ' '}, {0x85, 0x85}, {0xa0, 0xa0}, {0x1680, 0x1680}, {0x2000, 0x200a},
	{0x2028, 0x2029}, {0x202f, 0x202f}, {0x205f, 0x205f}, {0x3000, 0x3000},
}

// smartSpaceClassBody is smartSpaceRanges as the inside of a Postgres regular-expression bracket expression.
func smartSpaceClassBody() string {
	var b strings.Builder
	for _, r := range smartSpaceRanges {
		fmt.Fprintf(&b, `\u%04x`, r[0])
		if r[1] != r[0] {
			fmt.Fprintf(&b, `-\u%04x`, r[1])
		}
	}
	return b.String()
}

// smartTrimSQL is expr (NULL as empty) with the white space strings.TrimSpace removes taken off both ends.
func smartTrimSQL(expr string) string {
	c := smartSpaceClassBody()
	return `regexp_replace(coalesce(` + expr + `, ''), '^[` + c + `]+|[` + c + `]+$', '', 'g')`
}

// unassignedSmartAlertsQuery reads alert_gateway_received_on's index for the time bound. It leaves out, before the
// limit, every alert the creator would skip without assigning it (no service or environment once trimmed, a
// catch-all name, the Default service), trimming as the creator does.
var unassignedSmartAlertsQuery = `SELECT ` + smartAlertColumns + `
FROM alert a
WHERE a.gateway_received_on > $1
  AND ` + smartTrimSQL("a.service") + ` <> '' AND ` + smartTrimSQL("a.environment") + ` <> ''
  AND NOT EXISTS (SELECT 1 FROM smart_incident_window_alert s WHERE s.alert_id = a.id)
  AND btrim(regexp_replace(lower(a.service), '[` + smartSpaceClassBody() + `_-]+', ' ', 'g')) <> ALL($3::text[])
  AND NOT EXISTS (
    SELECT 1 FROM (SELECT sv.id FROM service sv WHERE lower(sv.name) = lower(` + smartTrimSQL("a.service") + `)
                   ORDER BY sv.created_on DESC, sv.id LIMIT 1) named
    WHERE named.id = nullif($4, '')::uuid)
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

// claimSmartWindowQuery takes one due window; SKIP LOCKED lets several replicas claim different windows at once. It
// clears the error of the attempt before, so last_error is always the latest attempt's.
const claimSmartWindowQuery = `UPDATE smart_incident_window w
SET claimed_until = now() + make_interval(secs => $2), attempts = w.attempts + 1, last_error = NULL
WHERE w.id = (
  SELECT id FROM smart_incident_window
  WHERE state = 'OPEN' AND closes_on <= $1 AND (claimed_until IS NULL OR claimed_until < now())
  ORDER BY closes_on, id
  LIMIT 1
  FOR UPDATE SKIP LOCKED)
RETURNING w.id::text, w.group_key, w.service, w.environment, w.opened_on, w.closes_on, w.attempts,
  w.claimed_until, coalesce(w.previous_window_id::text, ''), w.plan`

// smartWindowClaimed is the condition of every write for a claimed window ($1 its id, $2 the claim's claimed_until): the
// window is still open and under that very claim. A claim that ran out still holds until another one, a release or an
// interruption replaces its claimed_until. The attempt number would not do: an interruption gives it back.
const smartWindowClaimed = `id = $1::uuid AND state = 'OPEN' AND claimed_until = $2`

const saveSmartWindowPlanQuery = `UPDATE smart_incident_window SET plan = $3 WHERE ` + smartWindowClaimed

// interruptSmartWindowQuery takes back the attempt the claim counted.
const interruptSmartWindowQuery = `UPDATE smart_incident_window SET claimed_until = NULL, attempts = greatest(attempts - 1, 0)
WHERE ` + smartWindowClaimed

// purgeSmartAssignmentsQuery: an assignment is read only while its window is open and while it closes.
const purgeSmartAssignmentsQuery = `DELETE FROM smart_incident_window_alert
WHERE alert_id IN (
  SELECT wa.alert_id FROM smart_incident_window_alert wa
  JOIN smart_incident_window w ON w.id = wa.window_id
  WHERE w.state = 'DONE' AND w.closed_on < $1
  LIMIT $2)`

// purgeSmartWindowsQuery deletes closed windows that raised no incident; the cascades take their groups, root causes
// and members, and a window pointing to one loses the link.
const purgeSmartWindowsQuery = `DELETE FROM smart_incident_window
WHERE id IN (
  SELECT w.id FROM smart_incident_window w
  WHERE w.state = 'DONE' AND w.closed_on < $1
    AND NOT EXISTS (SELECT 1 FROM smart_incident s WHERE s.window_id = w.id AND s.incident_id IS NOT NULL)
  LIMIT $2)`

const smartWindowAlertsQuery = `SELECT ` + smartAlertColumns + `, coalesce(a.incident_id::text, ''), coalesce(wi.number, '')
FROM smart_incident_window_alert wa
JOIN alert a ON a.id = wa.alert_id
LEFT JOIN work_item wi ON wi.id = a.incident_id
WHERE wa.window_id = $1::uuid
ORDER BY a.gateway_received_on, a.number`

const releaseSmartWindowQuery = `UPDATE smart_incident_window SET claimed_until = $3, last_error = left($4, 1000)
WHERE ` + smartWindowClaimed

const setSmartWindowAnalysisQuery = `UPDATE smart_incident_window SET analysis_status = $3 WHERE ` + smartWindowClaimed

const completeSmartWindowQuery = `UPDATE smart_incident_window
SET state = 'DONE', outcome = $3, analysis_status = $4, closed_on = now(), claimed_until = NULL,
  last_error = nullif(left($5, 1000), '')
WHERE ` + smartWindowClaimed

// recordedSmartIncidentQuery reads the incident a group already has, empty for none.
const recordedSmartIncidentQuery = `SELECT coalesce(incident_id::text, '') FROM smart_incident
WHERE window_id = $1::uuid AND group_index = $2`

// upsertSmartIncidentQuery keeps the incident a group already has: a retry can bring none (its lookup failed on the
// window's last attempt) or another one (the correlation id is not unique), and the portal and the resolve cascade go by it.
const upsertSmartIncidentQuery = `INSERT INTO smart_incident (window_id, group_index, incident_id, title, summary, reasoning, ai_generated, leftover, mode)
VALUES ($1::uuid, $2, nullif($3, '')::uuid, left($4, 255), $5, $6, $7, $8, $9)
ON CONFLICT (window_id, group_index) DO UPDATE SET
  incident_id = coalesce(smart_incident.incident_id, EXCLUDED.incident_id), title = EXCLUDED.title,
  summary = EXCLUDED.summary, reasoning = EXCLUDED.reasoning, ai_generated = EXCLUDED.ai_generated,
  leftover = EXCLUDED.leftover, mode = EXCLUDED.mode
RETURNING id::text`

const smartIncidentNumbersOfWindowQuery = `SELECT wi.number FROM smart_incident s JOIN work_item wi ON wi.id = s.incident_id
WHERE s.window_id = $1::uuid ORDER BY s.group_index`

type smartIncidentRepository struct {
	db *Scoped
}

// NewSmartIncidentCreatorRepository returns a SmartIncidentCreatorRepository.
func NewSmartIncidentCreatorRepository(db *Scoped) SmartIncidentCreatorRepository {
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

func (t smartAssignTx) UnassignedAlerts(ctx context.Context, since time.Time, limit int, skip SmartAlertExclusions) ([]domain.SmartAlert, error) {
	catchAll := skip.CatchAllServices
	if catchAll == nil {
		catchAll = []string{}
	}
	rows, err := t.tx.Query(ctx, unassignedSmartAlertsQuery, since, limit, catchAll, skip.DefaultServiceID)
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

func (t smartAssignTx) LastAssignedOn(ctx context.Context) (time.Time, error) {
	var last *time.Time
	if err := t.tx.QueryRow(ctx, `SELECT max(created_on) FROM smart_incident_window_alert`).Scan(&last); err != nil {
		return time.Time{}, fmt.Errorf("last smart assignment: %w", err)
	}
	if last == nil {
		return time.Time{}, nil
	}
	return *last, nil
}

func (t smartAssignTx) Assign(ctx context.Context, alertID, windowID, fingerprint string) error {
	if _, err := t.tx.Exec(ctx, assignSmartAlertQuery, alertID, windowID, fingerprint); err != nil {
		return fmt.Errorf("assign alert %s to smart window: %w", alertID, err)
	}
	return nil
}

func (r *smartIncidentRepository) ClaimDueWindow(ctx context.Context, closedBefore time.Time, lease time.Duration) (domain.SmartWindow, bool, error) {
	var w domain.SmartWindow
	var plan []byte
	err := r.db.QueryRow(ctx, claimSmartWindowQuery, closedBefore, lease.Seconds()).Scan(&w.ID, &w.GroupKey, &w.Service,
		&w.Environment, &w.OpenedOn, &w.ClosesOn, &w.Attempts, &w.ClaimedUntil, &w.PreviousWindowID, &plan)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SmartWindow{}, false, nil
	}
	if err != nil {
		return domain.SmartWindow{}, false, fmt.Errorf("claim smart window: %w", err)
	}
	if len(plan) > 0 {
		var p domain.SmartWindowPlan
		if err := json.Unmarshal(plan, &p); err != nil {
			return domain.SmartWindow{}, false, fmt.Errorf("read smart window %s plan: %w", w.ID, err)
		}
		w.Plan = &p
	}
	return w, true, nil
}

func (r *smartIncidentRepository) SaveWindowPlan(ctx context.Context, win domain.SmartWindow, plan domain.SmartWindowPlan) error {
	body, err := json.Marshal(plan)
	if err != nil {
		return fmt.Errorf("encode smart window plan: %w", err)
	}
	return writeClaimedWindow(ctx, r.db, "save smart window plan", saveSmartWindowPlanQuery, win.ID, win.ClaimedUntil, body)
}

// writeClaimedWindow runs a write whose condition is smartWindowClaimed; ErrSmartWindowClaimLost when it matched no row.
func writeClaimedWindow(ctx context.Context, db sqlExecutor, what, query string, args ...any) error {
	tag, err := db.Exec(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%s: %w", what, ErrSmartWindowClaimLost)
	}
	return nil
}

func (r *smartIncidentRepository) InterruptWindow(ctx context.Context, win domain.SmartWindow) error {
	return writeClaimedWindow(ctx, r.db, "interrupt smart window", interruptSmartWindowQuery, win.ID, win.ClaimedUntil)
}

// minSmartWindowRetention is the least age PurgeClosedWindows deletes at: a cutoff closer to now (a bad clock, a
// retention of 0) would delete windows still being written.
const minSmartWindowRetention = 24 * time.Hour

func (r *smartIncidentRepository) PurgeClosedWindows(ctx context.Context, closedBefore time.Time, batch int) (int64, error) {
	if time.Since(closedBefore) < minSmartWindowRetention {
		return 0, fmt.Errorf("purge closed smart windows: refusing a cutoff less than %s ago", minSmartWindowRetention)
	}
	var deleted int64
	for _, q := range []string{purgeSmartAssignmentsQuery, purgeSmartWindowsQuery} {
		tag, err := r.db.Exec(ctx, q, closedBefore, max(batch, 1))
		if err != nil {
			return deleted, fmt.Errorf("purge closed smart windows: %w", err)
		}
		deleted += tag.RowsAffected()
	}
	return deleted, nil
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

func (r *smartIncidentRepository) ReleaseWindow(ctx context.Context, win domain.SmartWindow, retryAt time.Time, lastError string) error {
	return writeClaimedWindow(ctx, r.db, "release smart window", releaseSmartWindowQuery, win.ID, win.ClaimedUntil, retryAt, lastError)
}

func (r *smartIncidentRepository) RecordSmartIncidents(ctx context.Context, res domain.SmartWindowResult) (bool, error) {
	var resolves bool
	err := r.inRecordTx(ctx, func(tx pgx.Tx) error {
		if err := writeClaimedWindow(ctx, tx, "set smart window analysis", setSmartWindowAnalysisQuery, res.WindowID,
			res.ClaimedUntil, res.AnalysisStatus); err != nil {
			return err
		}
		var err error
		resolves, err = recordSmartIncidents(ctx, tx, res)
		return err
	})
	return resolves && err == nil, err
}

func (r *smartIncidentRepository) CompleteWindow(ctx context.Context, res domain.SmartWindowResult) error {
	return r.inRecordTx(ctx, func(tx pgx.Tx) error {
		if err := writeClaimedWindow(ctx, tx, "complete smart window", completeSmartWindowQuery, res.WindowID, res.ClaimedUntil,
			res.Outcome, res.AnalysisStatus, res.LastError); err != nil {
			return err
		}
		_, err := recordSmartIncidents(ctx, tx, res)
		return err
	})
}

// smartRecordLockTimeout is how long one attempt to record a window waits for a row another transaction is updating.
// Well under deadlock_timeout (1s by default), so when a resolve and the record wait for each other the record lets go
// first and PostgreSQL never aborts the resolve. No attempt starts once smartRecordLockWait has passed.
const (
	smartRecordLockTimeout = "300ms"
	smartRecordLockWait    = 10 * time.Second
	smartRecordLockPause   = 50 * time.Millisecond
)

// inRecordTx runs fn, which records smart incidents, in a transaction, and runs it again in a new one when a row it needs
// (the window's or an incident's) stays busy for smartRecordLockTimeout: it then holds none while the other goes on.
func (r *smartIncidentRepository) inRecordTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return retryBusyRows(ctx, func() error {
		return r.db.InTx(ctx, func(tx pgx.Tx) error {
			// Before anything else, so that every wait of fn is bounded.
			if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', $1, true)`, smartRecordLockTimeout); err != nil {
				return fmt.Errorf("record smart incidents: set lock timeout: %w", err)
			}
			return fn(tx)
		})
	})
}

// retryBusyRows runs attempt until it ends in something else than a lock timeout, pausing in between.
func retryBusyRows(ctx context.Context, attempt func() error) error {
	for deadline := time.Now().Add(smartRecordLockWait); ; {
		err := attempt()
		var pgErr interface{ SQLState() string }
		if !errors.As(err, &pgErr) || pgErr.SQLState() != "55P03" {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(smartRecordLockPause):
		}
		// After the pause, which may itself pass the deadline.
		if !time.Now().Before(deadline) {
			return err
		}
	}
}

// lockKeptSmartIncidents locks the incident each group keeps: the one recorded before, which a retry's may not be, else
// the given one. Locked before the members are written, as a resolve locks it before it reads them: either that resolve
// sees the members, or this sees that the incident has ended. No other worker changes it meanwhile: the window's claim is
// held. They are locked in id order, as the resolve cascade locks the incidents under one. That order cannot match a
// resolve of an incident that is the parent of another one here (it locks the parent first), so a lock that stays busy
// fails the transaction, and inRecordTx starts over. ended says, per group, whether its incident was resolved, closed or
// canceled; resolves is RecordSmartIncidents'.
func lockKeptSmartIncidents(ctx context.Context, tx pgx.Tx, res domain.SmartWindowResult) (ended []bool, resolves bool, err error) {
	kept := make([]string, len(res.Incidents))
	order := make([]int, len(res.Incidents))
	resolves = true
	for i, rec := range res.Incidents {
		order[i] = i
		if err := tx.QueryRow(ctx, recordedSmartIncidentQuery, res.WindowID, rec.GroupIndex).Scan(&kept[i]); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, false, fmt.Errorf("read recorded smart incident: %w", err)
		}
		if kept[i] == "" {
			kept[i] = rec.IncidentID
		}
		if rec.IncidentID != "" && rec.IncidentID != kept[i] {
			resolves = false
		}
	}
	slices.SortFunc(order, func(a, b int) int { return strings.Compare(kept[a], kept[b]) })
	ended = make([]bool, len(res.Incidents))
	for _, i := range order {
		if kept[i] == "" {
			continue
		}
		_, state, found, err := lockIncidentState(ctx, tx, kept[i])
		if err != nil {
			return nil, false, fmt.Errorf("record smart incident: %w", err)
		}
		if found && (state == "RESOLVED" || state == "CLOSED" || state == "CANCELED") {
			ended[i], resolves = true, false
		}
	}
	return ended, resolves, nil
}

// recordSmartIncidents writes a window's groups with their root causes and members, replacing what a group had but its
// incident, which stays once recorded. A group whose incident has ended takes no member incident it did not have: that
// one was not resolved with it, so it stays an incident of its own instead of an open member of an incident that is over.
// resolves is RecordSmartIncidents'.
func recordSmartIncidents(ctx context.Context, tx pgx.Tx, res domain.SmartWindowResult) (resolves bool, err error) {
	ended, resolves, err := lockKeptSmartIncidents(ctx, tx, res)
	if err != nil {
		return false, err
	}
	for i, rec := range res.Incidents {
		var id string
		if err := tx.QueryRow(ctx, upsertSmartIncidentQuery, res.WindowID, rec.GroupIndex, rec.IncidentID, rec.Title,
			rec.Summary, rec.Reasoning, rec.AIGenerated, rec.Leftover, string(res.Mode)).Scan(&id); err != nil {
			return false, fmt.Errorf("record smart incident: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM smart_incident_root_cause WHERE smart_incident_id = $1::uuid`, id); err != nil {
			return false, fmt.Errorf("replace smart incident root causes: %w", err)
		}
		for _, rc := range rec.RootCauses {
			evidence := rc.EvidenceAlertIDs
			if evidence == nil {
				evidence = []string{}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO smart_incident_root_cause (smart_incident_id, rank, description, confidence_score, evidence_alert_ids)
VALUES ($1::uuid, $2, $3, $4, $5)`, id, rc.Rank, rc.Description, rc.ConfidenceScore, evidence); err != nil {
				return false, fmt.Errorf("record smart incident root cause: %w", err)
			}
		}
		members := rec.Members
		if ended[i] {
			if members, err = withRecordedIncidents(ctx, tx, id, members); err != nil {
				return false, err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM smart_incident_member WHERE smart_incident_id = $1::uuid`, id); err != nil {
			return false, fmt.Errorf("replace smart incident members: %w", err)
		}
		for _, m := range members {
			if _, err := tx.Exec(ctx, `INSERT INTO smart_incident_member (smart_incident_id, alert_id, fingerprint, incident_id)
VALUES ($1::uuid, $2::uuid, $3, nullif($4, '')::uuid)`, id, m.AlertID, m.Fingerprint, m.IncidentID); err != nil {
				return false, fmt.Errorf("record smart incident member: %w", err)
			}
		}
	}
	return resolves, nil
}

// withRecordedIncidents returns members, each with the incident it is already recorded with in the smart incident, or none.
func withRecordedIncidents(ctx context.Context, tx pgx.Tx, smartIncidentID string, members []domain.SmartMember) ([]domain.SmartMember, error) {
	rows, err := tx.Query(ctx, `SELECT alert_id::text, coalesce(incident_id::text, '') FROM smart_incident_member
WHERE smart_incident_id = $1::uuid`, smartIncidentID)
	if err != nil {
		return nil, fmt.Errorf("read smart incident members: %w", err)
	}
	defer rows.Close()
	recorded := map[string]string{}
	for rows.Next() {
		var alertID, incidentID string
		if err := rows.Scan(&alertID, &incidentID); err != nil {
			return nil, fmt.Errorf("scan smart incident member: %w", err)
		}
		recorded[alertID] = incidentID
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read smart incident members: %w", err)
	}
	out := slices.Clone(members)
	for i := range out {
		out[i].IncidentID = recorded[out[i].AlertID]
	}
	return out, nil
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
