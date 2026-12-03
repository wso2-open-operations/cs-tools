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
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Runs against a database with migrations 0292, 0306, 0308, 0309, 0310, 0315, 0316 and 100029 (alert) applied, and only
// when ENTITY_TEST_DATABASE_URL is set. Every row it writes is removed again.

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
			`DELETE FROM alert WHERE delivery_id LIKE 'it-alert-processor-%'`,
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

var itProcessorAlert = model.Alert{Source: "Azure", Service: "svc-a", MetricName: "cpu", Environment: "prod", UniqueIdentifier: "vm-1", Severity: "critical"}

// storeProcessorAlert stores a under its own delivery id and returns its ALT number.
func storeProcessorAlert(t *testing.T, pool *pgxpool.Pool, deliveryID string, a model.Alert, receivedOn time.Time) string {
	t.Helper()
	body, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	published, _, err := NewAlertRepository(NewScoped(pool)).StoreAlerts(WithSystemIdentity(context.Background()), deliveryID,
		[]domain.NewAlert{{Alert: body, Tier: domain.AlertTierPriority, DeliveryID: deliveryID, RawBody: []byte(`{}`), ReceivedOn: receivedOn}})
	if err != nil || len(published) != 1 {
		t.Fatalf("StoreAlerts: %v", err)
	}
	return published[0].ID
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

// inFingerprintTx runs fn under fp-it's lock and fails the test on an error.
func inFingerprintTx(t *testing.T, repo AlertProcessorRepository, fn func(ctx context.Context, tx AlertFingerprintTx) error) {
	t.Helper()
	ctx := WithSystemIdentity(context.Background())
	if err := repo.WithFingerprintLock(ctx, "fp-it", func(tx AlertFingerprintTx) error { return fn(ctx, tx) }); err != nil {
		t.Fatalf("in fingerprint tx: %v", err)
	}
}

func TestAlertProcessorRepositoryIntegration_ReadsAndLinksTheAlertToDecide(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	receivedOn := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	number := storeProcessorAlert(t, pool, "it-alert-processor-1", itProcessorAlert, receivedOn)
	insertIncident(t, pool, itProcessorIncidentOpen, "NEW", "[fp:fpitfpitfpit:1]", time.Now())

	inFingerprintTx(t, repo, func(ctx context.Context, tx AlertFingerprintTx) error {
		got, found, err := tx.AlertToDecide(ctx, number)
		if err != nil || !found || got.Tier != domain.AlertTierPriority || !got.ReceivedOn.Equal(receivedOn) || got.IncidentID != "" {
			t.Fatalf("AlertToDecide = %+v, %v, %v; want the stored, unlinked alert", got, found, err)
		}
		if _, found, err := tx.AlertToDecide(ctx, "ALT999999999"); err != nil || found {
			t.Fatalf("an unknown alert: found %v (%v), want not found", found, err)
		}
		return tx.LinkIncident(ctx, number, itProcessorIncidentOpen)
	})
	inFingerprintTx(t, repo, func(ctx context.Context, tx AlertFingerprintTx) error {
		got, _, err := tx.AlertToDecide(ctx, number)
		if err != nil || got.IncidentID != itProcessorIncidentOpen {
			t.Fatalf("after linking: %+v (%v), want the incident", got, err)
		}
		if err := tx.LinkIncident(ctx, "ALT999999999", itProcessorIncidentOpen); err == nil {
			t.Fatal("linking an unknown alert succeeded")
		}
		return nil
	})
}

// A decision that fails rolls its link back, so the retried event decides the alert afresh.
func TestAlertProcessorRepositoryIntegration_AFailedDecisionLinksNothing(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	ctx := WithSystemIdentity(context.Background())
	number := storeProcessorAlert(t, pool, "it-alert-processor-2", itProcessorAlert, time.Now())
	insertIncident(t, pool, itProcessorIncidentOpen, "NEW", "[fp:fpitfpitfpit:1]", time.Now())

	noteFailed := errors.New("the work note failed")
	err := repo.WithFingerprintLock(ctx, "fp-it", func(tx AlertFingerprintTx) error {
		if err := tx.LinkIncident(ctx, number, itProcessorIncidentOpen); err != nil {
			return err
		}
		return noteFailed
	})
	if !errors.Is(err, noteFailed) {
		t.Fatalf("WithFingerprintLock = %v, want the decision's error", err)
	}
	var incidentID *string
	if err := NewScoped(pool).QueryRow(ctx, `SELECT incident_id::text FROM alert WHERE number = $1`, number).Scan(&incidentID); err != nil || incidentID != nil {
		t.Fatalf("incident_id = %v (%v), want it rolled back", incidentID, err)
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

// The later resolve is matched on the fingerprint's fields: an OK of another unique identifier does not count.
func TestAlertProcessorRepositoryIntegration_FindsAResolvingAlertReceivedLater(t *testing.T) {
	pool := newAlertProcessorIntegrationPool(t)
	repo := NewAlertProcessorRepository(NewScoped(pool))
	firedOn := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
	storeProcessorAlert(t, pool, "it-alert-processor-50", itProcessorAlert, firedOn)
	resolving := itProcessorAlert
	resolving.Severity = " OK "
	storeProcessorAlert(t, pool, "it-alert-processor-51", resolving, firedOn.Add(time.Minute))
	otherResource := resolving
	otherResource.UniqueIdentifier = "vm-2"
	storeProcessorAlert(t, pool, "it-alert-processor-52", otherResource, firedOn.Add(2*time.Minute))

	later := func(a model.Alert, after time.Time) (found bool) {
		t.Helper()
		inFingerprintTx(t, repo, func(ctx context.Context, tx AlertFingerprintTx) (err error) {
			found, err = tx.ResolvedLater(ctx, a, after)
			return err
		})
		return found
	}
	if !later(itProcessorAlert, firedOn) {
		t.Fatal("a resolving alert received a minute after the firing one was not found")
	}
	if later(itProcessorAlert, firedOn.Add(time.Minute)) {
		t.Fatal("found a resolving alert for a firing one received after it")
	}
	vm3 := itProcessorAlert
	vm3.UniqueIdentifier = "vm-3"
	if later(vm3, firedOn) {
		t.Fatal("found another resource's resolving alert")
	}

	// A field the source sent none of is stored NULL and still matches the empty field of the alert's fingerprint.
	noService := itProcessorAlert
	noService.Service, noService.UniqueIdentifier = "", "vm-4"
	storeProcessorAlert(t, pool, "it-alert-processor-53", noService, firedOn)
	resolvedNoService := noService
	resolvedNoService.Severity = "clear"
	storeProcessorAlert(t, pool, "it-alert-processor-54", resolvedNoService, firedOn.Add(time.Minute))
	if !later(noService, firedOn) {
		t.Fatal("a resolving alert with no service was not found for a firing one with no service")
	}
}
