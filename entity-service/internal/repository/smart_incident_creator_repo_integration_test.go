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
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Runs against a database with every migration applied (0323 and 100031 included), only when ENTITY_TEST_DATABASE_URL
// is set. Run it as a role without BYPASSRLS so the row-level security test runs too. It writes its own alerts,
// windows and incident, all named it-smart-*, and removes them again.

const (
	itSmartIncident       = "22222222-0000-4000-8000-0000000000c1"
	itSmartMemberIncident = "22222222-0000-4000-8000-0000000000c2"
	itSmartDefaultService = "22222222-0000-4000-8000-0000000000c3"
	itSmartLateIncident   = "22222222-0000-4000-8000-0000000000c4"
)

var itSmartAt = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

func newSmartIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := newAlertIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	clean := func() {
		for _, q := range []string{
			`DELETE FROM smart_incident_window WHERE service LIKE 'it-smart%'`,
			`DELETE FROM alert WHERE delivery_id LIKE 'it-alert-smart-%'`,
			`DELETE FROM incident WHERE id IN ('` + itSmartIncident + `', '` + itSmartMemberIncident + `', '` + itSmartLateIncident + `')`,
			`DELETE FROM work_item WHERE id IN ('` + itSmartIncident + `', '` + itSmartMemberIncident + `', '` + itSmartLateIncident + `')`,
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

// storeSmartAlert stores one alert of a service and environment received at at, and returns its id.
func storeSmartAlert(t *testing.T, ctx context.Context, db *Scoped, name, service, environment string, at time.Time) string {
	t.Helper()
	row := integrationAlert("it-alert-smart-"+name, "cpu-"+name)
	row.ReceivedOn = at
	body, err := json.Marshal(map[string]string{"source": "Prometheus", "service": service, "environment": environment,
		"metric_name": "cpu-" + name, "severity": "critical", "unique_identifier": "u-" + name})
	if err != nil {
		t.Fatal(err)
	}
	row.Alert = body
	if _, _, err := NewAlertRepository(db).StoreAlerts(ctx, "it-alert-smart-"+name, []domain.NewAlert{row}); err != nil {
		t.Fatalf("store %s: %v", name, err)
	}
	var id string
	if err := db.QueryRow(ctx, `SELECT id::text FROM alert WHERE delivery_id = $1`, "it-alert-smart-"+name).Scan(&id); err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return id
}

// ours keeps the alerts of the test's own services: other tests' alerts may share the table.
func ours(alerts []domain.SmartAlert) []domain.SmartAlert {
	var out []domain.SmartAlert
	for _, a := range alerts {
		if len(a.Service) >= 8 && a.Service[:8] == "it-smart" {
			out = append(out, a)
		}
	}
	return out
}

func TestSmartIncidentRepositoryIntegration_AssignsAlertsToAWindow(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	a1 := storeSmartAlert(t, ctx, db, "a1", "it-smart-billing", "prod", itSmartAt)
	a2 := storeSmartAlert(t, ctx, db, "a2", "it-smart-billing", "prod", itSmartAt.Add(30*time.Second))
	storeSmartAlert(t, ctx, db, "blank", "it-smart-billing", " ", itSmartAt) // no environment: never grouped

	var windowID string
	locked, err := repo.WithAssignLock(ctx, func(tx SmartAssignTx) error {
		got, err := tx.UnassignedAlerts(ctx, itSmartAt.Add(-time.Minute), 500, SmartAlertExclusions{})
		if err != nil {
			return err
		}
		got = ours(got)
		if len(got) != 2 || got[0].ID != a1 || got[1].ID != a2 || got[0].Environment != "prod" || got[0].MetricName != "cpu-a1" {
			return fmt.Errorf("unassigned = %+v, want a1 then a2 (the blank environment left out)", got)
		}
		windowID, err = tx.CreateWindow(ctx, domain.NewSmartWindow{GroupKey: "it-smart-billing|prod", Service: "it-smart-billing",
			Environment: "prod", OpenedOn: itSmartAt, ClosesOn: itSmartAt.Add(2 * time.Minute), Mode: domain.SmartIncidentModeShadow})
		if err != nil {
			return err
		}
		for _, a := range got {
			if err := tx.Assign(ctx, a.ID, windowID, "fp-"+a.MetricName); err != nil {
				return err
			}
		}
		// Assigning again is a no-op: an alert is in one window only.
		return tx.Assign(ctx, a1, windowID, "fp-other")
	})
	if err != nil || !locked {
		t.Fatalf("WithAssignLock = %v, %v", locked, err)
	}

	locked, err = repo.WithAssignLock(ctx, func(tx SmartAssignTx) error {
		if got, err := tx.UnassignedAlerts(ctx, itSmartAt.Add(-time.Minute), 500, SmartAlertExclusions{}); err != nil || len(ours(got)) != 0 {
			return fmt.Errorf("unassigned after assigning = %+v, %v; want none", ours(got), err)
		}
		windows, err := tx.RecentWindows(ctx, itSmartAt)
		if err != nil {
			return err
		}
		for _, w := range windows {
			if w.ID != windowID {
				continue
			}
			if w.Closed || w.Service != "it-smart-billing" || !w.Fingerprints["fp-cpu-a1"] || !w.Fingerprints["fp-cpu-a2"] || w.Fingerprints["fp-other"] {
				return fmt.Errorf("window = %+v", w)
			}
			return nil
		}
		return fmt.Errorf("window %s not among the recent windows", windowID)
	})
	if err != nil || !locked {
		t.Fatalf("second pass = %v, %v", locked, err)
	}
}

// The Default service's alerts are never assigned, so they must not come back on every pass: left in the batch, they
// would fill it and keep later alerts out of their windows.
func TestSmartIncidentRepositoryIntegration_DefaultServiceAlertsTakeNoBatchSlot(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	if _, err := db.Exec(ctx, `INSERT INTO service (id, created_on, updated_on, created_by, updated_by, name, number)
		VALUES ($1, now(), now(), 'it', 'it', 'It-Smart-Default', 'SVC-IT-SMART-1')`, itSmartDefaultService); err != nil {
		t.Fatalf("insert service: %v", err)
	}
	t.Cleanup(func() { _, _ = db.Exec(ctx, `DELETE FROM service WHERE id = $1`, itSmartDefaultService) })
	storeSmartAlert(t, ctx, db, "catchall1", "managed_services", "prod", itSmartAt)
	storeSmartAlert(t, ctx, db, "catchall2", " Managed  Services ", "prod", itSmartAt)
	storeSmartAlert(t, ctx, db, "default", "it-smart-default ", "prod", itSmartAt)
	// Spaces Go trims (strings.TrimSpace, strings.Fields) but btrim and an ASCII class would not: tab, no-break
	// space, ideographic space, and an environment of spaces alone.
	storeSmartAlert(t, ctx, db, "default-tab", "\tIt-Smart-Default\u00a0", "prod", itSmartAt)
	storeSmartAlert(t, ctx, db, "catchall3", "managed\u3000services\n", "prod", itSmartAt)
	storeSmartAlert(t, ctx, db, "no-env", "it-smart-orders", "\u00a0\t", itSmartAt)
	ok := storeSmartAlert(t, ctx, db, "ok", "it-smart-orders", "prod", itSmartAt.Add(time.Second))

	skip := SmartAlertExclusions{CatchAllServices: []string{"managed services"}, DefaultServiceID: itSmartDefaultService}
	locked, err := NewSmartIncidentCreatorRepository(db).WithAssignLock(ctx, func(tx SmartAssignTx) error {
		got, err := tx.UnassignedAlerts(ctx, itSmartAt.Add(-time.Minute), 1, skip)
		if err != nil {
			return err
		}
		if len(got) != 1 || got[0].ID != ok {
			return fmt.Errorf("unassigned = %+v, want only the it-smart-orders alert", got)
		}
		// With nothing to skip, the oldest alert takes the slot again.
		got, err = tx.UnassignedAlerts(ctx, itSmartAt.Add(-time.Minute), 1, SmartAlertExclusions{})
		if err != nil {
			return err
		}
		if len(got) != 1 || got[0].ID == ok {
			return fmt.Errorf("unassigned without exclusions = %+v, want an excluded alert first", got)
		}
		return nil
	})
	if err != nil || !locked {
		t.Fatalf("WithAssignLock = %v, %v", locked, err)
	}
}

func TestSmartIncidentRepositoryIntegration_OneReplicaAssignsAtATime(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	repo := NewSmartIncidentCreatorRepository(NewScoped(pool))
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := repo.WithAssignLock(ctx, func(SmartAssignTx) error {
			close(held)
			<-release
			return nil
		})
		done <- err
	}()
	<-held
	ran := false
	locked, err := repo.WithAssignLock(ctx, func(SmartAssignTx) error { ran = true; return nil })
	close(release)
	if err != nil || locked || ran {
		t.Errorf("while another holds the lock: locked %v, ran %v, %v; want false, false, nil", locked, ran, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if locked, err := repo.WithAssignLock(ctx, func(SmartAssignTx) error { return nil }); err != nil || !locked {
		t.Errorf("after it is released: %v, %v; want true", locked, err)
	}
}

func TestSmartIncidentRepositoryIntegration_ClaimReleaseAndComplete(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	a1 := storeSmartAlert(t, ctx, db, "c1", "it-smart-orders", "prod", itSmartAt)
	a2 := storeSmartAlert(t, ctx, db, "c2", "it-smart-orders", "prod", itSmartAt.Add(10*time.Second))
	if _, err := db.Exec(ctx, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		VALUES ($1::uuid, now(), now(), 'it', 'it', 'INC-IT-SMART-1', 'it smart', 'INCIDENT')`, itSmartIncident); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO incident (id, state, correlation_id) VALUES ($1, 'NEW'::incident_state_enum, '[smart:it]')`, itSmartIncident); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE alert SET incident_id = $2::uuid WHERE id = $1::uuid`, a1, itSmartIncident); err != nil {
		t.Fatal(err)
	}

	var windowID string
	if _, err := repo.WithAssignLock(ctx, func(tx SmartAssignTx) error {
		var err error
		windowID, err = tx.CreateWindow(ctx, domain.NewSmartWindow{GroupKey: "it-smart-orders|prod", Service: "it-smart-orders",
			Environment: "prod", OpenedOn: itSmartAt, ClosesOn: itSmartAt.Add(2 * time.Minute), Mode: domain.SmartIncidentModeOn})
		if err != nil {
			return err
		}
		if err := tx.Assign(ctx, a1, windowID, "fp1"); err != nil {
			return err
		}
		return tx.Assign(ctx, a2, windowID, "fp2")
	}); err != nil {
		t.Fatal(err)
	}

	closedBefore := itSmartAt.Add(3 * time.Minute)
	if _, ok, err := repo.ClaimDueWindow(ctx, itSmartAt.Add(time.Minute), time.Minute); err != nil || ok {
		t.Fatalf("claim before the window closed = %v, %v; want none", ok, err)
	}
	w, ok, err := repo.ClaimDueWindow(ctx, closedBefore, time.Minute)
	if err != nil || !ok || w.ID != windowID || w.Attempts != 1 || w.Service != "it-smart-orders" {
		t.Fatalf("claim = %+v, %v, %v; want the window, attempt 1", w, ok, err)
	}
	if _, ok, err := repo.ClaimDueWindow(ctx, closedBefore, time.Minute); err != nil || ok {
		t.Fatalf("second claim while leased = %v, %v; want none", ok, err)
	}
	if _, err := repo.WithAssignLock(ctx, func(tx SmartAssignTx) error {
		windows, err := tx.RecentWindows(ctx, itSmartAt)
		for _, rw := range windows {
			if rw.ID == windowID && !rw.Closed {
				return fmt.Errorf("a claimed window reads open: a late alert would join a window being analysed")
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Released with a retry time already past, it is claimed again, as attempt 2.
	if err := repo.ReleaseWindow(ctx, w, time.Now().Add(-time.Second), "model_call_failed"); err != nil {
		t.Fatal(err)
	}
	w, ok, err = repo.ClaimDueWindow(ctx, closedBefore, time.Minute)
	if err != nil || !ok || w.Attempts != 2 {
		t.Fatalf("claim after release = %+v, %v, %v; want attempt 2", w, ok, err)
	}

	alerts, err := repo.WindowAlerts(ctx, windowID)
	if err != nil || len(alerts) != 2 || alerts[0].ID != a1 || alerts[0].IncidentNumber != "INC-IT-SMART-1" || alerts[1].IncidentID != "" {
		t.Fatalf("window alerts = %+v, %v", alerts, err)
	}

	record := func(causes int) domain.SmartWindowResult {
		rec := domain.SmartIncidentRecord{GroupIndex: 0, IncidentID: itSmartIncident, Title: "Orders DB saturated", Summary: "s",
			Reasoning: "r", AIGenerated: true, Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1", IncidentID: itSmartIncident}, {AlertID: a2, Fingerprint: "fp2"}}}
		for i := range causes {
			rec.RootCauses = append(rec.RootCauses, domain.SmartRootCause{Rank: i + 1, Description: fmt.Sprintf("cause %d", i+1), ConfidenceScore: 90 - 10*i, EvidenceAlertIDs: []string{a1}})
		}
		return domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: w.ClaimedUntil, Outcome: domain.SmartOutcomeCreated, AnalysisStatus: domain.SmartAnalysisOK,
			Mode: domain.SmartIncidentModeOn, Incidents: []domain.SmartIncidentRecord{rec}}
	}
	if _, err := repo.RecordSmartIncidents(ctx, record(3)); err != nil {
		t.Fatalf("RecordSmartIncidents: %v", err)
	}
	// Recording the group again, as the close does, replaces it.
	if err := repo.CompleteWindow(ctx, record(2)); err != nil {
		t.Fatalf("CompleteWindow: %v", err)
	}
	var state, outcome string
	var incidents, causes, members int
	var ranks []int32
	if err := db.QueryRow(ctx, `SELECT w.state, w.outcome,
		(SELECT count(*) FROM smart_incident s WHERE s.window_id = w.id),
		(SELECT count(*) FROM smart_incident_root_cause rc JOIN smart_incident s ON s.id = rc.smart_incident_id WHERE s.window_id = w.id),
		(SELECT count(*) FROM smart_incident_member m JOIN smart_incident s ON s.id = m.smart_incident_id WHERE s.window_id = w.id),
		(SELECT array_agg(rc.rank ORDER BY rc.rank) FROM smart_incident_root_cause rc JOIN smart_incident s ON s.id = rc.smart_incident_id WHERE s.window_id = w.id)
		FROM smart_incident_window w WHERE w.id = $1::uuid`, windowID).Scan(&state, &outcome, &incidents, &causes, &members, &ranks); err != nil {
		t.Fatal(err)
	}
	if state != "DONE" || outcome != domain.SmartOutcomeCreated || incidents != 1 || causes != 2 || members != 2 || !slices.Equal(ranks, []int32{1, 2}) {
		t.Errorf("after complete: state %s, outcome %s, %d incidents, %d causes %v, %d members; want DONE, CREATED, 1, 2 [1 2], 2",
			state, outcome, incidents, causes, ranks, members)
	}
	if _, ok, err := repo.ClaimDueWindow(ctx, closedBefore, time.Minute); err != nil || ok {
		t.Errorf("claim after complete = %v, %v; want none", ok, err)
	}
	if got, err := repo.SmartIncidentNumbersOfWindow(ctx, windowID); err != nil || !slices.Equal(got, []string{"INC-IT-SMART-1"}) {
		t.Errorf("numbers = %v, %v", got, err)
	}
	if id, ok, err := repo.IncidentByCorrelationID(ctx, "[smart:it]"); err != nil || !ok || id != itSmartIncident {
		t.Errorf("by correlation id = %s, %v, %v", id, ok, err)
	}
}

// G14 (NFR 2, "never leave alerts waiting"): a replica that claimed a window and died never completes or releases it;
// once its lease runs out another replica claims the window again, as the next attempt.
func TestSmartIncidentRepositoryIntegration_ExpiredLeaseIsClaimedAgain(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	a1 := storeSmartAlert(t, ctx, db, "l1", "it-smart-lease", "prod", itSmartAt)
	var windowID string
	if _, err := repo.WithAssignLock(ctx, func(tx SmartAssignTx) error {
		var err error
		windowID, err = tx.CreateWindow(ctx, domain.NewSmartWindow{GroupKey: "it-smart-lease|prod", Service: "it-smart-lease",
			Environment: "prod", OpenedOn: itSmartAt, ClosesOn: itSmartAt.Add(2 * time.Minute), Mode: domain.SmartIncidentModeShadow})
		if err != nil {
			return err
		}
		return tx.Assign(ctx, a1, windowID, "fp1")
	}); err != nil {
		t.Fatal(err)
	}
	closedBefore := itSmartAt.Add(3 * time.Minute)
	// claimOurs claims due windows until it gets this test's own, so another test's due window cannot get in the way.
	claimOurs := func(lease time.Duration) (domain.SmartWindow, bool) {
		t.Helper()
		for range 50 {
			w, ok, err := repo.ClaimDueWindow(ctx, closedBefore, lease)
			if err != nil {
				t.Fatal(err)
			}
			if !ok || w.ID == windowID {
				return w, ok
			}
		}
		t.Fatal("too many other due windows")
		return domain.SmartWindow{}, false
	}
	// The first replica claims it with a short lease and dies.
	if w, ok := claimOurs(200 * time.Millisecond); !ok || w.Attempts != 1 {
		t.Fatalf("first claim = %+v, %v; want attempt 1", w, ok)
	}
	if _, ok := claimOurs(time.Minute); ok {
		t.Fatal("claimed again while the lease still held")
	}
	time.Sleep(400 * time.Millisecond)
	w, ok := claimOurs(time.Minute)
	if !ok || w.Attempts != 2 {
		t.Fatalf("claim after the lease ran out = %+v, %v; want the window again, attempt 2", w, ok)
	}
	var state string
	if err := db.QueryRow(ctx, `SELECT state FROM smart_incident_window WHERE id = $1::uuid`, windowID).Scan(&state); err != nil || state != "OPEN" {
		t.Errorf("state %q, %v: an expired lease must leave the window open to finish", state, err)
	}
}

func TestSmartIncidentRepositoryIntegration_HiddenFromCallersThatAreNotInternal(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := context.Background()
	var bypass bool
	if err := pool.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&bypass); err != nil {
		t.Fatal(err)
	}
	if bypass {
		t.Skip("ENTITY_TEST_DATABASE_URL connects as a role that bypasses row-level security; use an ordinary role to run this test")
	}
	db := NewScoped(pool)
	system := WithSystemIdentity(ctx)
	if _, err := NewSmartIncidentCreatorRepository(db).WithAssignLock(system, func(tx SmartAssignTx) error {
		_, err := tx.CreateWindow(system, domain.NewSmartWindow{GroupKey: "it-smart-rls|prod", Service: "it-smart-rls", Environment: "prod",
			OpenedOn: itSmartAt, ClosesOn: itSmartAt.Add(2 * time.Minute), Mode: domain.SmartIncidentModeShadow})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	customer := WithCallerIdentity(ctx, SearchScope{})
	for _, table := range []string{"smart_incident_window", "smart_incident_window_alert", "smart_incident", "smart_incident_root_cause", "smart_incident_member"} {
		var n int
		if err := db.QueryRow(customer, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatalf("%s as a customer: %v", table, err)
		}
		if n != 0 {
			t.Errorf("a caller that is not internal sees %d rows of %s, want none", n, table)
		}
	}
	var n int
	if err := db.QueryRow(system, `SELECT count(*) FROM smart_incident_window WHERE service = 'it-smart-rls'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("the system sees %d windows, %v; want 1", n, err)
	}
}

// insertSmartTestIncident adds an incident (NEW) with the given number.
func insertSmartTestIncident(t *testing.T, ctx context.Context, db *Scoped, id, number, subject string) {
	t.Helper()
	if _, err := db.Exec(ctx, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		VALUES ($1::uuid, now(), now(), 'it', 'it', $2, $3, 'INCIDENT')`, id, number, subject); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO incident (id, state, correlation_id) VALUES ($1, 'NEW'::incident_state_enum, $2)`, id, "it-smart-"+id); err != nil {
		t.Fatal(err)
	}
}

func TestSmartIncidentReaderIntegration_ReadsBothSides(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	insertSmartTestIncident(t, ctx, db, itSmartIncident, "INC-IT-SMART-S", "Payments DB saturated")
	insertSmartTestIncident(t, ctx, db, itSmartMemberIncident, "INC-IT-SMART-M", "cpu high")
	r1 := storeSmartAlert(t, ctx, db, "r1", "it-smart-pay", "prod", itSmartAt)
	r2 := storeSmartAlert(t, ctx, db, "r2", "it-smart-pay", "prod", itSmartAt.Add(20*time.Second))
	var windowID string
	if _, err := repo.WithAssignLock(ctx, func(tx SmartAssignTx) error {
		var err error
		windowID, err = tx.CreateWindow(ctx, domain.NewSmartWindow{GroupKey: "it-smart-pay|prod", Service: "it-smart-pay",
			Environment: "prod", OpenedOn: itSmartAt, ClosesOn: itSmartAt.Add(2 * time.Minute), Mode: domain.SmartIncidentModeOn})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.CompleteWindow(ctx, domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: holdSmartWindow(t, ctx, db, windowID), Outcome: domain.SmartOutcomeCreated,
		AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn, Incidents: []domain.SmartIncidentRecord{{
			GroupIndex: 0, IncidentID: itSmartIncident, Title: "Payments DB saturated", Summary: "sum", Reasoning: "why", AIGenerated: true,
			RootCauses: []domain.SmartRootCause{{Rank: 1, Description: "pool exhausted", ConfidenceScore: 85, EvidenceAlertIDs: []string{r1}}},
			Members:    []domain.SmartMember{{AlertID: r1, Fingerprint: "f1", IncidentID: itSmartMemberIncident}, {AlertID: r2, Fingerprint: "f2"}},
		}}}); err != nil {
		t.Fatal(err)
	}
	reader := NewSmartIncidentReader(db)

	got, err := reader.IncidentSmartIncident(ctx, itSmartIncident)
	if err != nil || got == nil || got.SmartIncident == nil {
		t.Fatalf("smart side = %+v, %v", got, err)
	}
	d := got.SmartIncident
	if d.Title != "Payments DB saturated" || !d.AIGenerated || d.AnalysisStatus != domain.SmartAnalysisOK || d.Service != "it-smart-pay" || len(got.PartOf) != 0 {
		t.Errorf("detail = %+v", d)
	}
	if len(d.Members) != 2 || d.Members[0].AlertID != r1 || d.Members[0].IncidentNumber != "INC-IT-SMART-M" || d.Members[0].IncidentState != "NEW" ||
		d.Members[0].MetricName != "cpu-r1" || d.Members[1].IncidentID != "" {
		t.Errorf("members = %+v", d.Members)
	}
	if len(d.RootCauses) != 1 || d.RootCauses[0].ConfidenceScore != 85 || len(d.RootCauses[0].Evidence) != 1 ||
		d.RootCauses[0].Evidence[0].AlertNumber != d.Members[0].AlertNumber || d.RootCauses[0].Evidence[0].AlertNumber == "" {
		t.Errorf("root causes = %+v", d.RootCauses)
	}

	member, err := reader.IncidentSmartIncident(ctx, itSmartMemberIncident)
	if err != nil || member == nil || member.SmartIncident != nil || len(member.PartOf) != 1 ||
		member.PartOf[0].Number != "INC-IT-SMART-S" || member.PartOf[0].State != "NEW" || member.PartOf[0].Subject != "Payments DB saturated" {
		t.Errorf("member side = %+v, %v", member, err)
	}

	if none, err := reader.IncidentSmartIncident(ctx, "22222222-0000-4000-8000-0000000000ff"); err != nil || none != nil {
		t.Errorf("unknown incident = %+v, %v; want nil", none, err)
	}

	var bypass bool
	if err := pool.QueryRow(context.Background(), `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&bypass); err != nil {
		t.Fatal(err)
	}
	if !bypass {
		customer := WithCallerIdentity(context.Background(), SearchScope{})
		if c, err := reader.IncidentSmartIncident(customer, itSmartIncident); err != nil || (c != nil && (c.SmartIncident != nil || len(c.PartOf) != 0)) {
			t.Errorf("a caller that is not internal read %+v, %v; want nothing", c, err)
		}
	}
}
