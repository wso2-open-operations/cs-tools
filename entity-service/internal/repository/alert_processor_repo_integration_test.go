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
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Runs against a database with migrations 0292, 0306, 0308, 0309, 0310, 0315 and 100029 (alert) applied, and only when
// ENTITY_TEST_DATABASE_URL is set. Every row it writes is removed again.

const (
	itProcessorIncidentOpen   = "11111111-0000-4000-8000-0000000000a1"
	itProcessorIncidentOld    = "11111111-0000-4000-8000-0000000000a2"
	itProcessorIncidentClosed = "11111111-0000-4000-8000-0000000000a3"
	itProcessorService        = "11111111-0000-4000-8000-0000000000b1"
)

func newAlertProcessorIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := newAlertIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	clean := func() {
		db := NewScoped(pool)
		for _, q := range []string{
			`DELETE FROM alert WHERE message_id LIKE 'it-alert-processor-%'`,
			`DELETE FROM incident WHERE id IN ('` + itProcessorIncidentOpen + `', '` + itProcessorIncidentOld + `', '` + itProcessorIncidentClosed + `')`,
			`DELETE FROM work_item WHERE id IN ('` + itProcessorIncidentOpen + `', '` + itProcessorIncidentOld + `', '` + itProcessorIncidentClosed + `')`,
			`DELETE FROM service WHERE id = '` + itProcessorService + `'`,
		} {
			if _, err := db.Exec(ctx, q); err != nil {
				t.Fatalf("clean: %v", err)
			}
		}
	}
	clean()
	t.Cleanup(clean)
	return pool
}

func insertProcessorAlerts(t *testing.T, pool *pgxpool.Pool, alerts ...domain.NewAlert) {
	t.Helper()
	if _, err := NewAlertRepository(NewScoped(pool)).InsertAlerts(WithSystemIdentity(context.Background()), alerts); err != nil {
		t.Fatalf("InsertAlerts: %v", err)
	}
}

func processorAlert(id, messageID string, tier domain.AlertTier) domain.NewAlert {
	return domain.NewAlert{
		ID: id, Source: "azure", Alert: json.RawMessage(`{"service":"svc-a","metric_name":"cpu"}`), Fingerprint: "fp-it",
		Tier: tier, MessageID: messageID, ReceivedOn: time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC),
		RawBody: []byte(`{}`), ContentType: "application/json",
	}
}

func insertIncident(t *testing.T, pool *pgxpool.Pool, id, state, correlationID string, createdOn time.Time) {
	t.Helper()
	db := NewScoped(pool)
	ctx := WithSystemIdentity(context.Background())
	if _, err := db.Exec(ctx, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		VALUES ($1::uuid, $2, $2, 'it', 'it', $3, 'it', 'INCIDENT')`, id, createdOn, "INC-IT-"+id[len(id)-4:]); err != nil {
		t.Fatalf("insert work_item: %v", err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO incident (id, state, correlation_id) VALUES ($1, $2::incident_state_enum, $3)`, id, state, correlationID); err != nil {
		t.Fatalf("insert incident: %v", err)
	}
}

func alertIDs(alerts []domain.AlertToPublish) []string {
	ids := make([]string, 0, len(alerts))
	for _, a := range alerts {
		ids = append(ids, a.ID)
	}
	return ids
}

// publishAll marks every waiting alert published, as the consumer or the sweep does before it sends alert.created.
func publishAll(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := NewAlertOutboxRepository(NewScoped(pool)).MarkAlertsToPublish(WithSystemIdentity(context.Background()), 0, 1000); err != nil {
		t.Fatalf("MarkAlertsToPublish: %v", err)
	}
}

func TestAlertOutboxRepositoryIntegration_MarksAMessagesAlertsInOrderOnce(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	outbox := NewAlertOutboxRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())

	second := processorAlert("ALT900000041", "it-alert-processor-40", domain.AlertTierPriority)
	second.MessageIndex, second.RawBody, second.ContentType = 1, nil, ""
	insertProcessorAlerts(t, pool, second, processorAlert("ALT900000040", "it-alert-processor-40", domain.AlertTierPriority),
		processorAlert("ALT900000042", "it-alert-processor-42", domain.AlertTierPriority))

	marked, err := outbox.MarkMessageAlertsPublished(ctx, "it-alert-processor-40")
	if err != nil || !slices.Equal(alertIDs(marked), []string{"ALT900000040", "ALT900000041"}) || marked[0].Fingerprint != "fp-it" {
		t.Fatalf("marked = %v (%v), want the message's two alerts in message order, and not the other message's", alertIDs(marked), err)
	}
	// Each comes with what alert.created carries: its alert JSON and its message's raw body, which only the first row stores.
	for _, m := range marked {
		if len(m.Alert) == 0 || len(m.RawBody) == 0 || string(m.RawBody) != string(marked[0].RawBody) {
			t.Fatalf("marked %s = alert %s, raw body %q; want both, the raw body being the message's", m.ID, m.Alert, m.RawBody)
		}
	}
	// A redelivery of a message whose alerts were already published (a lost ACK) publishes them again.
	if again, err := outbox.MarkMessageAlertsPublished(ctx, "it-alert-processor-40"); err != nil || len(again) != 2 {
		t.Fatalf("marked again = %v (%v), want both again: the processor skips an event for an alert it already decided", alertIDs(again), err)
	}
	if _, err := NewScoped(pool).Exec(ctx, `UPDATE alert SET processed_on = now(), status = 'PROCESSED' WHERE number = 'ALT900000040'`); err != nil {
		t.Fatalf("decide one: %v", err)
	}
	if again, err := outbox.MarkMessageAlertsPublished(ctx, "it-alert-processor-40"); err != nil || !slices.Equal(alertIDs(again), []string{"ALT900000041"}) {
		t.Fatalf("after a decision = %v (%v), want only the undecided alert", alertIDs(again), err)
	}
	if none, err := outbox.MarkMessageAlertsPublished(ctx, "it-alert-processor-unknown"); err != nil || len(none) != 0 {
		t.Fatalf("unknown message = %v (%v), want nothing", alertIDs(none), err)
	}
	// The sweep's batch carries the same: the second row gets its message's raw body too.
	if err := outbox.UnmarkPublished(ctx, []string{"ALT900000041"}); err != nil {
		t.Fatal(err)
	}
	swept, err := outbox.MarkAlertsToPublish(ctx, 0, 1000)
	var found bool
	for _, a := range swept {
		if a.ID == "ALT900000041" {
			found = len(a.Alert) > 0 && string(a.RawBody) == string(marked[0].RawBody)
		}
	}
	if err != nil || !found {
		t.Fatalf("swept = %v (%v), want ALT900000041 with its alert and its message's raw body", alertIDs(swept), err)
	}
}

func TestAlertOutboxRepositoryIntegration_SweepTakesOldUnpublishedAlertsPriorityFirst(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	outbox := NewAlertOutboxRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())

	failed := processorAlert("ALT900000001", "it-alert-processor-1", domain.AlertTierPriority)
	failed.Alert, failed.Fingerprint, failed.ErrorReason, failed.Error, failed.RawBody = nil, "", "TransformFailed", "bad body", []byte("x\x00y")
	insertProcessorAlerts(t, pool,
		processorAlert("ALT900000002", "it-alert-processor-2", domain.AlertTierStandard),
		processorAlert("ALT900000003", "it-alert-processor-3", domain.AlertTierPriority),
		processorAlert("ALT900000004", "it-alert-processor-4", domain.AlertTierPriority),
		failed,
	)

	if young, err := outbox.MarkAlertsToPublish(ctx, time.Hour, 10); err != nil || len(young) != 0 {
		t.Fatalf("within the grace = %v (%v), want nothing: the consumer is publishing those", alertIDs(young), err)
	}
	first, err := outbox.MarkAlertsToPublish(ctx, 0, 2)
	if err != nil || !slices.Equal(alertIDs(first), []string{"ALT900000003", "ALT900000004"}) || first[0].Fingerprint != "fp-it" {
		t.Fatalf("first batch = %v (%v), want the two priority alerts first, within the limit", alertIDs(first), err)
	}
	second, err := outbox.MarkAlertsToPublish(ctx, 0, 10)
	if err != nil || !slices.Equal(alertIDs(second), []string{"ALT900000002"}) {
		t.Fatalf("second batch = %v (%v), want only the standard alert: published and error rows are never taken", alertIDs(second), err)
	}

	if err := outbox.UnmarkPublished(ctx, []string{"ALT900000004"}); err != nil {
		t.Fatalf("UnmarkPublished: %v", err)
	}
	again, err := outbox.MarkAlertsToPublish(ctx, 0, 10)
	if err != nil || !slices.Equal(alertIDs(again), []string{"ALT900000004"}) {
		t.Fatalf("after giving one back = %v (%v), want that alert taken again", alertIDs(again), err)
	}

	var raw []byte
	var status string
	if err := NewScoped(pool).QueryRow(ctx, `SELECT raw_body, status FROM alert WHERE number = 'ALT900000001'`).Scan(&raw, &status); err != nil || string(raw) != "x\x00y" || status != domain.AlertStatusError {
		t.Fatalf("raw body = %q, status %q (%v), want the NUL kept and the row ERROR", raw, status, err)
	}
}

// alert.created's alert is rebuilt from alert's columns: every field the alert table stores, its delivery id from its
// own column, and nothing alert has no column for.
func TestAlertOutboxRepositoryIntegration_PublishesTheAlertItsColumnsHold(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	a := processorAlert("ALT900000045", "it-alert-processor-45", domain.AlertTierStandard)
	a.Alert = json.RawMessage(`{"source":"AWS","service":"svc-a","metric_name":"cpu","severity":"Critical","category":"Infra",` +
		`"environment":"prod","unique_identifier":"u1","assignment_group":"sre"}`)
	a.DeliveryID = "azure-apim:r45"
	insertProcessorAlerts(t, pool, a)

	marked, err := NewAlertOutboxRepository(NewScoped(pool)).MarkMessageAlertsPublished(ctx, "it-alert-processor-45")
	if err != nil || len(marked) != 1 {
		t.Fatalf("marked = %v (%v), want the one alert", alertIDs(marked), err)
	}
	var got map[string]string
	if err := json.Unmarshal(marked[0].Alert, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"source": "AWS", "service": "svc-a", "metric_name": "cpu", "severity": "Critical", "category": "Infra",
		"environment": "prod", "unique_identifier": "u1", "assignment_group": "sre"}
	if !maps.Equal(got, want) || marked[0].DeliveryID != "azure-apim:r45" || marked[0].Tier != domain.AlertTierStandard {
		t.Fatalf("alert %v, delivery id %q, tier %q; want %v, azure-apim:r45, standard", got, marked[0].DeliveryID, marked[0].Tier, want)
	}
}

func TestAlertProcessorRepositoryIntegration_ClaimsOnlyAPublishedWaitingAlertOnce(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	insertProcessorAlerts(t, pool, processorAlert("ALT900000005", "it-alert-processor-5", domain.AlertTierPriority))

	if _, ok, err := repo.ClaimAlert(ctx, "ALT900000005", "worker-a", time.Minute); err != nil || ok {
		t.Fatalf("claim before it is published = %v, %v; want nothing", ok, err)
	}
	publishAll(t, pool)
	claimed, ok, err := repo.ClaimAlert(ctx, "ALT900000005", "worker-a", time.Minute)
	if err != nil || !ok || claimed.ID != "ALT900000005" || claimed.Fingerprint != "fp-it" || claimed.Tier != domain.AlertTierPriority ||
		claimed.ReceivedOn.IsZero() || claimed.Attempts != 0 || claimed.Alert != nil {
		t.Fatalf("claim = %+v, %v, %v; want its fingerprint, tier, receive time and attempts, and no body", claimed, ok, err)
	}
	if _, ok, err := repo.ClaimAlert(ctx, "ALT900000005", "worker-b", time.Minute); err != nil || ok {
		t.Fatalf("second claim while the first holds = %v, %v; want nothing (a redelivered event)", ok, err)
	}
	if _, ok, err := repo.ClaimAlert(ctx, "ALT999999999", "worker-a", time.Minute); err != nil || ok {
		t.Fatalf("claim of an unknown alert = %v, %v; want nothing", ok, err)
	}
}

func TestAlertProcessorRepositoryIntegration_RecordsOutcomesForTheClaimOwnerOnly(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	insertIncident(t, pool, itProcessorIncidentOpen, "NEW", "[fp:fpitfpitfpit:1]", time.Now())
	insertProcessorAlerts(t, pool, processorAlert("ALT900000010", "it-alert-processor-10", domain.AlertTierPriority))
	publishAll(t, pool)
	if _, ok, err := repo.ClaimAlert(ctx, "ALT900000010", "worker-a", time.Minute); err != nil || !ok {
		t.Fatalf("ClaimAlert = %v, %v", ok, err)
	}

	outcome := domain.AlertProcessorOutcome{Status: domain.AlertStatusProcessed, IncidentID: itProcessorIncidentOpen}
	err := repo.WithFingerprintLock(ctx, "fp-it", func(tx AlertFingerprintTx) error {
		return tx.RecordOutcome(ctx, "ALT900000010", "worker-b", outcome)
	})
	if !errors.Is(err, ErrAlertClaimLost) {
		t.Fatalf("outcome from a worker without the claim = %v, want ErrAlertClaimLost", err)
	}
	if err := repo.WithFingerprintLock(ctx, "fp-it", func(tx AlertFingerprintTx) error {
		return tx.RecordOutcome(ctx, "ALT900000010", "worker-a", outcome)
	}); err != nil {
		t.Fatalf("RecordOutcome: %v", err)
	}

	var status, incident string
	var claimedBy *string
	if err := NewScoped(pool).QueryRow(ctx, `SELECT status, incident_id::text, claimed_by FROM alert WHERE number = 'ALT900000010' AND processed_on IS NOT NULL`).
		Scan(&status, &incident, &claimedBy); err != nil {
		t.Fatalf("read: %v", err)
	}
	if status != domain.AlertStatusProcessed || incident != itProcessorIncidentOpen || claimedBy != nil {
		t.Fatalf("row = %s %s %v, want PROCESSED, linked, claim released", status, incident, claimedBy)
	}
}

func TestAlertProcessorRepositoryIntegration_FailedAttemptsGoBackToTheOutboxAndThenFail(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	outbox := NewAlertOutboxRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	insertProcessorAlerts(t, pool, processorAlert("ALT900000020", "it-alert-processor-20", domain.AlertTierPriority))
	publishAll(t, pool)

	if _, ok, err := repo.ClaimAlert(ctx, "ALT900000020", "worker-a", time.Minute); err != nil || !ok {
		t.Fatalf("ClaimAlert = %v, %v", ok, err)
	}
	if err := repo.RecordFailure(ctx, "ALT900000020", "worker-a", "connection reset", time.Now().Add(time.Hour), false); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	if _, ok, err := repo.ClaimAlert(ctx, "ALT900000020", "worker-a", time.Minute); err != nil || ok {
		t.Fatalf("claim from the old event after a failure = %v, %v; want nothing: the alert went back to the outbox", ok, err)
	}
	if early, err := outbox.MarkAlertsToPublish(ctx, 0, 10); err != nil || len(early) != 0 {
		t.Fatalf("publish before the retry is due = %v (%v), want nothing", alertIDs(early), err)
	}
	if _, err := NewScoped(pool).Exec(ctx, `UPDATE alert SET next_attempt_on = now() - interval '1 second' WHERE number = 'ALT900000020'`); err != nil {
		t.Fatalf("make the retry due: %v", err)
	}
	if due, err := outbox.MarkAlertsToPublish(ctx, time.Hour, 10); err != nil || !slices.Equal(alertIDs(due), []string{"ALT900000020"}) {
		t.Fatalf("publish once due = %v (%v), want the alert again, whatever the grace", alertIDs(due), err)
	}
	claimed, ok, err := repo.ClaimAlert(ctx, "ALT900000020", "worker-a", time.Minute)
	if err != nil || !ok || claimed.Attempts != 1 {
		t.Fatalf("claim once republished = %+v, %v, %v; want the alert with one attempt counted", claimed, ok, err)
	}
	if err := repo.RecordFailure(ctx, "ALT900000020", "worker-a", "invalid serviceId", time.Now(), true); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	var status, lastError string
	var attempts int
	if err := NewScoped(pool).QueryRow(ctx, `SELECT status, attempts, last_error FROM alert WHERE number = 'ALT900000020' AND processed_on IS NOT NULL`).
		Scan(&status, &attempts, &lastError); err != nil {
		t.Fatalf("read: %v", err)
	}
	if status != domain.AlertStatusFailed || attempts != 2 || lastError != "invalid serviceId" {
		t.Fatalf("row = %s %d %q, want FAILED after 2 attempts with the last error", status, attempts, lastError)
	}
}

func TestAlertOutboxRepositoryIntegration_RepublishesOnlyStaleUnclaimedAlerts(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	outbox := NewAlertOutboxRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	insertProcessorAlerts(t, pool,
		processorAlert("ALT900000030", "it-alert-processor-30", domain.AlertTierPriority),
		processorAlert("ALT900000031", "it-alert-processor-31", domain.AlertTierPriority),
		processorAlert("ALT900000032", "it-alert-processor-32", domain.AlertTierPriority),
	)
	publishAll(t, pool)
	if _, ok, err := repo.ClaimAlert(ctx, "ALT900000031", "worker-a", time.Hour); err != nil || !ok {
		t.Fatalf("ClaimAlert = %v, %v", ok, err)
	}
	if _, err := NewScoped(pool).Exec(ctx, `UPDATE alert SET published_on = now() - interval '10 minutes' WHERE number IN ('ALT900000030', 'ALT900000031')`); err != nil {
		t.Fatalf("age the events: %v", err)
	}

	n, err := outbox.RepublishStale(ctx, 5*time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("RepublishStale = %d, %v; want 1: the claimed and the recent alert stay", n, err)
	}
	if again, err := outbox.MarkAlertsToPublish(ctx, 0, 10); err != nil || !slices.Equal(alertIDs(again), []string{"ALT900000030"}) {
		t.Fatalf("published again = %v (%v), want the stale unclaimed alert", alertIDs(again), err)
	}
}

func TestAlertProcessorRepositoryIntegration_FindsOnlyARecentOpenIncidentOfTheFingerprint(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	now := time.Now()
	insertIncident(t, pool, itProcessorIncidentClosed, "CLOSED", "[fp:aaaaaaaaaaaa:3]", now)
	insertIncident(t, pool, itProcessorIncidentOld, "IN_PROGRESS", "[fp:aaaaaaaaaaaa:1]", now.Add(-48*time.Hour))
	insertIncident(t, pool, itProcessorIncidentOpen, "NEW", "[fp:bbbbbbbbbbbb:2]", now)

	find := func(prefix string, maxAge time.Duration) (id string, found bool) {
		t.Helper()
		if err := repo.WithFingerprintLock(ctx, prefix, func(tx AlertFingerprintTx) (err error) {
			id, found, err = tx.OpenIncidentByTagPrefix(ctx, prefix, maxAge)
			return err
		}); err != nil {
			t.Fatalf("OpenIncidentByTagPrefix: %v", err)
		}
		return id, found
	}
	if id, ok := find("[fp:aaaaaaaaaaaa:", 0); !ok || id != itProcessorIncidentOld {
		t.Fatalf("no age limit = %q %v, want the old open incident, never the closed one", id, ok)
	}
	if id, ok := find("[fp:aaaaaaaaaaaa:", 24*time.Hour); ok {
		t.Fatalf("24h limit found %q, want nothing: the only open incident is 48h old", id)
	}
	if id, ok := find("[fp:bbbbbbbbbbbb:", 24*time.Hour); !ok || id != itProcessorIncidentOpen {
		t.Fatalf("recent = %q %v, want the new open incident", id, ok)
	}
	if id, ok := find("[fp:bbbbbbbbbbb_:", 0); ok {
		t.Fatalf("a LIKE wildcard in the prefix matched %q, want it taken literally", id)
	}

	var byTag string
	var found bool
	if err := repo.WithFingerprintLock(ctx, "x", func(tx AlertFingerprintTx) (err error) {
		byTag, found, err = tx.IncidentByCorrelationID(ctx, "[fp:aaaaaaaaaaaa:3]")
		return err
	}); err != nil || !found || byTag != itProcessorIncidentClosed {
		t.Fatalf("exact tag = %q %v (%v), want the incident in any state", byTag, found, err)
	}
}

func TestAlertProcessorRepositoryIntegration_ServiceByNameIgnoresCase(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	if _, err := NewScoped(pool).Exec(ctx, `INSERT INTO service (id, created_on, updated_on, created_by, updated_by, name, number)
		VALUES ($1, now(), now(), 'it', 'it', 'IT Alert Checkout Service', 'SVC-IT-1')`, itProcessorService); err != nil {
		t.Fatalf("insert service: %v", err)
	}
	if id, found, err := repo.ServiceIDByName(ctx, "it alert checkout SERVICE"); err != nil || !found || id != itProcessorService {
		t.Fatalf("lookup = %q %v (%v), want the service matched ignoring case", id, found, err)
	}
	if _, found, err := repo.ServiceIDByName(ctx, "IT Alert Checkout"); err != nil || found {
		t.Fatalf("partial name found=%v (%v), want only an exact name to match", found, err)
	}
}

// inFingerprintTx runs fn under fp-it's lock and fails the test on an error.
func inFingerprintTx(t *testing.T, repo AlertProcessorRepository, fn func(ctx context.Context, tx AlertFingerprintTx) error) {
	t.Helper()
	ctx := WithSystemIdentity(context.Background())
	if err := repo.WithFingerprintLock(ctx, "fp-it", func(tx AlertFingerprintTx) error { return fn(ctx, tx) }); err != nil {
		t.Fatalf("in fingerprint tx: %v", err)
	}
}

// decideAlert claims a published alert and records outcome for it.
func decideAlert(t *testing.T, repo AlertProcessorRepository, id string, outcome domain.AlertProcessorOutcome) {
	t.Helper()
	ctx := WithSystemIdentity(context.Background())
	if _, ok, err := repo.ClaimAlert(ctx, id, "worker-a", time.Minute); err != nil || !ok {
		t.Fatalf("ClaimAlert(%s) = %v, %v", id, ok, err)
	}
	inFingerprintTx(t, repo, func(ctx context.Context, tx AlertFingerprintTx) error {
		return tx.RecordOutcome(ctx, id, "worker-a", outcome)
	})
}

func TestAlertProcessorRepositoryIntegration_FindsAnIncidentResolvedWithinTheWindow(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	now := time.Now()
	insertIncident(t, pool, itProcessorIncidentOpen, "RESOLVED", "[fp:cccccccccccc:1]", now.Add(-time.Hour))
	insertIncident(t, pool, itProcessorIncidentClosed, "CLOSED", "[fp:dddddddddddd:1]", now.Add(-time.Hour))
	insertIncident(t, pool, itProcessorIncidentOld, "RESOLVED", "[fp:eeeeeeeeeeee:1]", now.Add(-time.Hour))
	for _, q := range []string{
		`UPDATE incident SET resolved_on = now() - interval '60 seconds' WHERE id = '` + itProcessorIncidentOpen + `'`,
		`UPDATE incident SET resolved_on = now() - interval '30 seconds' WHERE id = '` + itProcessorIncidentClosed + `'`,
	} {
		if _, err := NewScoped(pool).Exec(ctx, q); err != nil {
			t.Fatalf("set resolved_on: %v", err)
		}
	}
	find := func(prefix string, window time.Duration) (id string, found bool) {
		t.Helper()
		inFingerprintTx(t, repo, func(ctx context.Context, tx AlertFingerprintTx) (err error) {
			id, found, err = tx.RecentlyResolvedIncidentByTagPrefix(ctx, prefix, window)
			return err
		})
		return id, found
	}
	if id, ok := find("[fp:cccccccccccc:", 2*time.Minute); !ok || id != itProcessorIncidentOpen {
		t.Fatalf("resolved 60s ago, 2m window = %q %v; want the resolved incident", id, ok)
	}
	if id, ok := find("[fp:cccccccccccc:", 50*time.Second); ok {
		t.Fatalf("resolved 60s ago, 50s window found %q; want nothing", id)
	}
	if id, ok := find("[fp:dddddddddddd:", 2*time.Minute); !ok || id != itProcessorIncidentClosed {
		t.Fatalf("closed 30s ago = %q %v; want it: CLOSED counts like RESOLVED", id, ok)
	}
	if id, ok := find("[fp:eeeeeeeeeeee:", 24*time.Hour); ok {
		t.Fatalf("resolved with no resolved_on found %q; want nothing", id)
	}
}

func TestAlertProcessorRepositoryIntegration_FindsAResolvingAlertReceivedLater(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	firing := processorAlert("ALT900000050", "it-alert-processor-50", domain.AlertTierPriority)
	resolving := processorAlert("ALT900000051", "it-alert-processor-51", domain.AlertTierPriority)
	resolving.Alert, resolving.ReceivedOn = json.RawMessage(`{"service":"svc-a","severity":" OK "}`), firing.ReceivedOn.Add(time.Minute)
	insertProcessorAlerts(t, pool, firing, resolving)

	later := func(after time.Time) (found bool) {
		t.Helper()
		inFingerprintTx(t, repo, func(ctx context.Context, tx AlertFingerprintTx) (err error) {
			found, err = tx.ResolvedLater(ctx, "fp-it", after)
			return err
		})
		return found
	}
	if !later(firing.ReceivedOn) {
		t.Fatal("a resolving alert received a minute after the firing one was not found")
	}
	if later(resolving.ReceivedOn) {
		t.Fatal("found a resolving alert for a firing one received after it")
	}
}

func TestAlertProcessorRepositoryIntegration_RollsUpTheAttachedAlertsOfAnIncident(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	insertIncident(t, pool, itProcessorIncidentOpen, "NEW", "[fp:fpitfpitfpit:1]", time.Now())
	ok := processorAlert("ALT900000062", "it-alert-processor-62", domain.AlertTierPriority)
	ok.Alert, ok.ReceivedOn = json.RawMessage(`{"service":"svc-a","severity":"Clear"}`), ok.ReceivedOn.Add(2*time.Minute)
	created := processorAlert("ALT900000059", "it-alert-processor-59", domain.AlertTierPriority)
	insertProcessorAlerts(t, pool, created, processorAlert("ALT900000060", "it-alert-processor-60", domain.AlertTierPriority),
		processorAlert("ALT900000061", "it-alert-processor-61", domain.AlertTierPriority), ok)
	publishAll(t, pool)

	decideAlert(t, repo, "ALT900000059", domain.AlertProcessorOutcome{Status: domain.AlertStatusProcessed,
		Decision: domain.AlertDecisionCreated, IncidentID: itProcessorIncidentOpen, Noted: true})
	attached := domain.AlertProcessorOutcome{Status: domain.AlertStatusProcessed, Decision: domain.AlertDecisionAttached, IncidentID: itProcessorIncidentOpen}
	for _, id := range []string{"ALT900000060", "ALT900000061", "ALT900000062"} {
		decideAlert(t, repo, id, attached)
	}

	inFingerprintTx(t, repo, func(ctx context.Context, tx AlertFingerprintTx) error {
		if due, err := tx.NoteDue(ctx, itProcessorIncidentOpen, 5*time.Minute); err != nil || due {
			t.Errorf("note due within 5m of the creation note = %v (%v), want false", due, err)
		}
		if due, err := tx.NoteDue(ctx, itProcessorIncidentOpen, 0); err != nil || !due {
			t.Errorf("note due with a 0 interval = %v (%v), want true", due, err)
		}
		s, found, err := tx.PendingNoteSummary(ctx, itProcessorIncidentOpen)
		if err != nil || !found || s.Firing != 2 || s.Resolving != 1 || s.LatestID != "ALT900000062" || len(s.Latest) == 0 ||
			!s.LastSeen.Equal(ok.ReceivedOn) || !s.FirstSeen.Equal(created.ReceivedOn) {
			t.Errorf("summary = %+v, %v, %v; want 2 duplicates and 1 OK up to ALT900000062, the creating alert left out", s, found, err)
		}
		return nil
	})
	if due, err := repo.IncidentsWithDueNotes(ctx, 5*time.Minute, 10); err != nil || len(due) != 0 {
		t.Fatalf("due within 5m of the last note = %v (%v), want none", due, err)
	}
	due, err := repo.IncidentsWithDueNotes(ctx, 0, 10)
	if err != nil || len(due) != 1 || due[0].IncidentID != itProcessorIncidentOpen || due[0].Fingerprint != "fp-it" {
		t.Fatalf("due = %v (%v), want the incident and its fingerprint", due, err)
	}

	inFingerprintTx(t, repo, func(ctx context.Context, tx AlertFingerprintTx) error {
		if n, err := tx.MarkNoted(ctx, itProcessorIncidentOpen, "ALT900000061"); err != nil || n != 2 {
			t.Errorf("MarkNoted up to ALT900000061 = %d, %v; want 2, the newer alert left waiting", n, err)
		}
		s, found, err := tx.PendingNoteSummary(ctx, itProcessorIncidentOpen)
		if err != nil || !found || s.Firing+s.Resolving != 1 {
			t.Errorf("after marking = %+v, %v, %v; want only the OK alert waiting", s, found, err)
		}
		return nil
	})
	if due, err := repo.IncidentsWithDueNotes(ctx, 5*time.Minute, 10); err != nil || len(due) != 0 {
		t.Fatalf("due right after a note = %v (%v), want none until the interval passes", due, err)
	}

	var decision string
	var noted *time.Time
	if err := NewScoped(pool).QueryRow(ctx, `SELECT decision, noted_on FROM alert WHERE number = 'ALT900000059'`).Scan(&decision, &noted); err != nil ||
		decision != domain.AlertDecisionCreated || noted == nil {
		t.Fatalf("creating alert = %q noted %v (%v), want CREATED and noted", decision, noted, err)
	}
}
