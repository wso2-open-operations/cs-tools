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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// ErrAlertClaimLost means another processor took the alert over after this one's claim expired; nothing was written.
var ErrAlertClaimLost = errors.New("alert claim lost")

// AlertProcessorRepository is the alert processor's storage: it claims the alert an alert.created event names and
// records what was decided.
type AlertProcessorRepository interface {
	// ClaimAlert claims alert id for owner, for lease, when it is still waiting, published, due and not claimed by
	// anyone else; false (and no error) when the event has nothing left to decide. The claimed alert has its
	// fingerprint, tier, receive time and attempts, read back by the claim itself; its alert body comes with the event.
	ClaimAlert(ctx context.Context, id, owner string, lease time.Duration) (domain.ClaimedAlert, bool, error)
	// WithFingerprintLock runs fn in one transaction holding a lock on the fingerprint, so one fingerprint is decided by one worker at a time.
	WithFingerprintLock(ctx context.Context, fingerprint string, fn func(AlertFingerprintTx) error) error
	// RecordFailure counts a failed attempt; failed makes it final (FAILED), else the alert goes back to the outbox and
	// the sweep publishes it again once nextAttempt has passed.
	RecordFailure(ctx context.Context, alertID, owner, lastError string, nextAttempt time.Time, failed bool) error
	// ServiceIDByName returns the newest service named name, ignoring case, as alert-core's service lookup picks it.
	ServiceIDByName(ctx context.Context, name string) (string, bool, error)
	// IncidentsWithDueNotes returns up to limit incidents with attached alerts no work note covers yet whose last note
	// is older than interval, oldest waiting alert first, for the sweep to write their rolled-up note.
	IncidentsWithDueNotes(ctx context.Context, interval time.Duration, limit int) ([]domain.AlertNoteDue, error)
}

// AlertFingerprintTx is what a worker may do while it holds a fingerprint's lock.
type AlertFingerprintTx interface {
	// OpenIncidentByTagPrefix returns the newest open incident whose correlation id starts with prefix and, when maxAge
	// is positive, that was created within maxAge.
	OpenIncidentByTagPrefix(ctx context.Context, prefix string, maxAge time.Duration) (string, bool, error)
	// RecentlyResolvedIncidentByTagPrefix returns the incident whose correlation id starts with prefix that was most
	// recently resolved (RESOLVED or CLOSED, resolved_on set) within window.
	RecentlyResolvedIncidentByTagPrefix(ctx context.Context, prefix string, window time.Duration) (string, bool, error)
	// ResolvedLater reports whether a resolving alert (OK, Clear) of the fingerprint was received after receivedOn.
	ResolvedLater(ctx context.Context, fingerprint string, receivedOn time.Time) (bool, error)
	// IncidentByCorrelationID returns an incident with exactly this correlation id, in any state.
	IncidentByCorrelationID(ctx context.Context, correlationID string) (string, bool, error)
	// RecordOutcome makes the alert's decision final; ErrAlertClaimLost when owner no longer holds the claim.
	RecordOutcome(ctx context.Context, alertID, owner string, outcome domain.AlertProcessorOutcome) error
	// NoteDue reports whether the incident's last work note from its alerts is older than interval (or there is none).
	NoteDue(ctx context.Context, incidentID string, interval time.Duration) (bool, error)
	// PendingNoteSummary sums up the incident's attached alerts that no work note covers yet; false when there are none.
	PendingNoteSummary(ctx context.Context, incidentID string) (domain.AlertNoteSummary, bool, error)
	// MarkNoted records the incident's attached alerts up to and including upToID as covered by a work note.
	MarkNoted(ctx context.Context, incidentID, upToID string) (int64, error)
}

// claimAlertQuery takes the alert an event names while it is waiting, published (so not sent back to the outbox by a
// failed attempt since), due, and its claim is free or expired. An error row (a message that could not be normalised)
// is never taken. A redelivered or stale event therefore claims nothing.
const claimAlertQuery = `UPDATE alert SET claimed_by = $2, claim_expires_on = now() + make_interval(secs => $3)
WHERE number = $1 AND processed_on IS NULL AND error_reason IS NULL AND published_on IS NOT NULL
  AND (next_attempt_on IS NULL OR next_attempt_on <= now())
  AND (claim_expires_on IS NULL OR claim_expires_on < now())
RETURNING number, fingerprint, tier, received_on, attempts`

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

// resolvedLaterQuery reads alert_fingerprint_received_idx (migration 0315).
const resolvedLaterQuery = `SELECT EXISTS (SELECT 1 FROM alert
WHERE fingerprint = $1 AND received_on > $2 AND error_reason IS NULL AND ` + alertIsResolvingSQL + `)`

const incidentByCorrelationIDQuery = `SELECT id::text FROM incident WHERE correlation_id = $1 ORDER BY id LIMIT 1`

// noteDueQuery reads alert_incident_noted_idx (migration 0315). A creation note counts: the alert that raised the
// incident is recorded noted.
const noteDueQuery = `SELECT NOT EXISTS (SELECT 1 FROM alert
WHERE incident_id = $1::uuid AND noted_on IS NOT NULL AND noted_on > now() - make_interval(secs => $2))`

// pendingNoteSummaryQuery reads alert_pending_note_idx (migration 0315).
const pendingNoteSummaryQuery = `SELECT
    count(*) FILTER (WHERE NOT (` + alertIsResolvingSQL + `)),
    count(*) FILTER (WHERE ` + alertIsResolvingSQL + `),
    min(received_on), max(received_on), max(number)
FROM alert WHERE incident_id = $1::uuid AND noted_on IS NULL AND decision = 'ATTACHED'`

// Alert numbers are fixed-width ("ALT" and nine digits) and grow, so "up to the newest number summed up" is the summary's set.
const markNotedQuery = `UPDATE alert SET noted_on = clock_timestamp()
WHERE incident_id = $1::uuid AND noted_on IS NULL AND decision = 'ATTACHED' AND number <= $2`

const incidentsWithDueNotesQuery = `SELECT p.incident_id::text, min(p.fingerprint) FROM alert p
WHERE p.noted_on IS NULL AND p.decision = 'ATTACHED' AND p.incident_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM alert n
      WHERE n.incident_id = p.incident_id AND n.noted_on IS NOT NULL AND n.noted_on > now() - make_interval(secs => $1))
GROUP BY p.incident_id
ORDER BY min(p.received_on)
LIMIT $2`

const recordAlertOutcomeQuery = `UPDATE alert SET
    status = $3,
    incident_id = $4::uuid,
    shadow_decision = $5,
    shadow_incident_id = $6::uuid,
    decision = $7,
    noted_on = CASE WHEN $8::boolean THEN clock_timestamp() END,
    processed_on = clock_timestamp(),
    claimed_by = NULL,
    claim_expires_on = NULL,
    next_attempt_on = NULL,
    last_error = NULL
WHERE number = $1 AND claimed_by = $2 AND processed_on IS NULL`

const recordAlertFailureQuery = `UPDATE alert SET
    attempts = attempts + 1,
    last_error = $3,
    next_attempt_on = CASE WHEN $5::boolean THEN NULL ELSE $4::timestamptz END,
    status = CASE WHEN $5::boolean THEN 'FAILED' ELSE status END,
    processed_on = CASE WHEN $5::boolean THEN clock_timestamp() ELSE NULL END,
    claimed_by = NULL,
    claim_expires_on = NULL,
    published_on = NULL
WHERE number = $1 AND claimed_by = $2 AND processed_on IS NULL`

const serviceIDByNameQuery = `SELECT id::text FROM service WHERE LOWER(name) = LOWER($1) ORDER BY created_on DESC, id LIMIT 1`

// maxAlertErrorLength keeps a stored error short; the full one is in the log.
const maxAlertErrorLength = 1000

// truncateAlertError keeps at most maxAlertErrorLength runes of an error, never splitting a multi-byte character.
func truncateAlertError(s string) string {
	if r := []rune(s); len(r) > maxAlertErrorLength {
		return string(r[:maxAlertErrorLength])
	}
	return s
}

type alertProcessorRepository struct {
	db *Scoped
}

// NewAlertProcessorRepository returns an AlertProcessorRepository; callers run it under the system identity because alert is internal only.
func NewAlertProcessorRepository(db *Scoped) AlertProcessorRepository {
	return &alertProcessorRepository{db: db}
}

func (r *alertProcessorRepository) ClaimAlert(ctx context.Context, id, owner string, lease time.Duration) (domain.ClaimedAlert, bool, error) {
	var a domain.ClaimedAlert
	var fingerprint *string
	var tier string
	err := r.db.QueryRow(ctx, claimAlertQuery, id, owner, lease.Seconds()).
		Scan(&a.ID, &fingerprint, &tier, &a.ReceivedOn, &a.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ClaimedAlert{}, false, nil
	}
	if err != nil {
		return domain.ClaimedAlert{}, false, fmt.Errorf("claim alert: %w", err)
	}
	if fingerprint != nil {
		a.Fingerprint = *fingerprint
	}
	a.Tier = domain.AlertTier(tier)
	return a, true, nil
}

func (r *alertProcessorRepository) WithFingerprintLock(ctx context.Context, fingerprint string, fn func(AlertFingerprintTx) error) error {
	return r.db.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('alert-fingerprint:' || $1, 0))`, fingerprint); err != nil {
			return fmt.Errorf("lock alert fingerprint: %w", err)
		}
		return fn(alertFingerprintTx{tx: tx})
	})
}

func (r *alertProcessorRepository) RecordFailure(ctx context.Context, alertID, owner, lastError string, nextAttempt time.Time, failed bool) error {
	tag, err := r.db.Exec(ctx, recordAlertFailureQuery, alertID, owner, truncateAlertError(lastError), nextAttempt, failed)
	if err != nil {
		return fmt.Errorf("record alert failure: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAlertClaimLost
	}
	return nil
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

func (r *alertProcessorRepository) IncidentsWithDueNotes(ctx context.Context, interval time.Duration, limit int) ([]domain.AlertNoteDue, error) {
	rows, err := r.db.Query(ctx, incidentsWithDueNotesQuery, interval.Seconds(), limit)
	if err != nil {
		return nil, fmt.Errorf("find incidents with work notes due: %w", err)
	}
	defer rows.Close()
	var due []domain.AlertNoteDue
	for rows.Next() {
		var d domain.AlertNoteDue
		if err := rows.Scan(&d.IncidentID, &d.Fingerprint); err != nil {
			return nil, fmt.Errorf("read incident with work notes due: %w", err)
		}
		due = append(due, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find incidents with work notes due: %w", err)
	}
	return due, nil
}

type alertFingerprintTx struct {
	tx pgx.Tx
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

func (t alertFingerprintTx) ResolvedLater(ctx context.Context, fingerprint string, receivedOn time.Time) (bool, error) {
	var found bool
	if err := t.tx.QueryRow(ctx, resolvedLaterQuery, fingerprint, receivedOn).Scan(&found); err != nil {
		return false, fmt.Errorf("find a later resolving alert: %w", err)
	}
	return found, nil
}

func (t alertFingerprintTx) NoteDue(ctx context.Context, incidentID string, interval time.Duration) (bool, error) {
	var due bool
	if err := t.tx.QueryRow(ctx, noteDueQuery, incidentID, interval.Seconds()).Scan(&due); err != nil {
		return false, fmt.Errorf("check the incident's last work note: %w", err)
	}
	return due, nil
}

func (t alertFingerprintTx) PendingNoteSummary(ctx context.Context, incidentID string) (domain.AlertNoteSummary, bool, error) {
	var s domain.AlertNoteSummary
	var first, last *time.Time
	var latest *string
	if err := t.tx.QueryRow(ctx, pendingNoteSummaryQuery, incidentID).Scan(&s.Firing, &s.Resolving, &first, &last, &latest); err != nil {
		return domain.AlertNoteSummary{}, false, fmt.Errorf("sum up alerts waiting for a work note: %w", err)
	}
	if latest == nil || first == nil || last == nil {
		return domain.AlertNoteSummary{}, false, nil
	}
	s.FirstSeen, s.LastSeen, s.LatestID = *first, *last, *latest
	var fields alertFields
	if err := t.tx.QueryRow(ctx, `SELECT `+alertFieldColumns("")+` FROM alert WHERE number = $1`, s.LatestID).Scan(fields.dests()...); err != nil {
		return domain.AlertNoteSummary{}, false, fmt.Errorf("read the latest alert waiting for a work note: %w", err)
	}
	body, err := fields.json()
	if err != nil {
		return domain.AlertNoteSummary{}, false, fmt.Errorf("read the latest alert waiting for a work note: %w", err)
	}
	s.Latest = body
	return s, true, nil
}

func (t alertFingerprintTx) MarkNoted(ctx context.Context, incidentID, upToID string) (int64, error) {
	tag, err := t.tx.Exec(ctx, markNotedQuery, incidentID, upToID)
	if err != nil {
		return 0, fmt.Errorf("record alerts as noted: %w", err)
	}
	return tag.RowsAffected(), nil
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

func (t alertFingerprintTx) RecordOutcome(ctx context.Context, alertID, owner string, o domain.AlertProcessorOutcome) error {
	tag, err := t.tx.Exec(ctx, recordAlertOutcomeQuery, alertID, owner, o.Status,
		nullIfEmpty(o.IncidentID), nullIfEmpty(o.ShadowDecision), nullIfEmpty(o.ShadowIncidentID), nullIfEmpty(o.Decision), o.Noted)
	if err != nil {
		return fmt.Errorf("record alert outcome: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAlertClaimLost
	}
	return nil
}

// escapeLike escapes LIKE's wildcards and its escape character, so prefix matches literally.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
