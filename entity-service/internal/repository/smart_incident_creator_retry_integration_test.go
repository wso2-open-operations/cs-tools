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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Runs like smart_incident_repo_integration_test.go: only with ENTITY_TEST_DATABASE_URL, on it-smart-* rows.

// openSmartWindow opens a window of service with the given alerts and returns its id.
func openSmartWindow(t *testing.T, ctx context.Context, repo SmartIncidentCreatorRepository, service string, alerts ...string) string {
	t.Helper()
	var id string
	if _, err := repo.WithAssignLock(ctx, func(tx SmartAssignTx) error {
		var err error
		id, err = tx.CreateWindow(ctx, domain.NewSmartWindow{GroupKey: service + "|prod", Service: service, Environment: "prod",
			OpenedOn: itSmartAt, ClosesOn: itSmartAt.Add(2 * time.Minute), Mode: domain.SmartIncidentModeOn})
		if err != nil {
			return err
		}
		for i, a := range alerts {
			if err := tx.Assign(ctx, a, id, "fp"+string(rune('1'+i))); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("open window: %v", err)
	}
	return id
}

// A stored plan comes back with the claim; an interrupted window is claimable at once without counting the attempt;
// a FAILED window keeps its last error; the last assignment's time is read back.
func TestSmartIncidentRepositoryIntegration_PlanInterruptAndFailure(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	a1 := storeSmartAlert(t, ctx, db, "p1", "it-smart-plan", "prod", itSmartAt)
	windowID := openSmartWindow(t, ctx, repo, "it-smart-plan", a1)

	if _, err := repo.WithAssignLock(ctx, func(tx SmartAssignTx) error {
		last, err := tx.LastAssignedOn(ctx)
		if err == nil && (last.IsZero() || time.Since(last) > time.Minute) {
			t.Errorf("last assigned %v, want about now", last)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	closedBefore := itSmartAt.Add(3 * time.Minute)
	w, ok, err := repo.ClaimDueWindow(ctx, closedBefore, time.Minute)
	if err != nil || !ok || w.ID != windowID || w.Plan != nil || w.Attempts != 1 {
		t.Fatalf("first claim = %+v, %v, %v; want attempt 1, no plan", w, ok, err)
	}
	plan := domain.SmartWindowPlan{AnalysisStatus: domain.SmartAnalysisOK, Incidents: []domain.SmartIncidentRecord{{
		GroupIndex: 0, Title: "Orders DB saturated", Summary: "s", AIGenerated: true,
		Members:    []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1", IncidentID: itSmartIncident}},
		RootCauses: []domain.SmartRootCause{{Rank: 1, Description: "cause", ConfidenceScore: 80, EvidenceAlertIDs: []string{a1}}},
	}}}
	if err := repo.SaveWindowPlan(ctx, windowID, plan); err != nil {
		t.Fatal(err)
	}
	if err := repo.InterruptWindow(ctx, windowID); err != nil {
		t.Fatal(err)
	}
	w, ok, err = repo.ClaimDueWindow(ctx, closedBefore, time.Minute)
	if err != nil || !ok || w.Attempts != 1 || w.Plan == nil {
		t.Fatalf("claim after the interrupt = %+v, %v, %v; want attempt 1 again, with the plan", w, ok, err)
	}
	got := w.Plan.Incidents
	if w.Plan.AnalysisStatus != domain.SmartAnalysisOK || len(got) != 1 || got[0].Title != "Orders DB saturated" ||
		len(got[0].Members) != 1 || got[0].Members[0] != plan.Incidents[0].Members[0] || got[0].RootCauses[0].EvidenceAlertIDs[0] != a1 {
		t.Errorf("plan read back %+v, want %+v", w.Plan, plan)
	}

	if err := repo.CompleteWindow(ctx, domain.SmartWindowResult{WindowID: windowID, Outcome: domain.SmartOutcomeFailed,
		AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn, Incidents: plan.Incidents,
		LastError: "create smart incident: refused"}); err != nil {
		t.Fatalf("complete as FAILED: %v", err)
	}
	var state, outcome, lastError string
	if err := db.QueryRow(ctx, `SELECT state, outcome, coalesce(last_error, '') FROM smart_incident_window WHERE id = $1::uuid`,
		windowID).Scan(&state, &outcome, &lastError); err != nil {
		t.Fatal(err)
	}
	if state != "DONE" || outcome != domain.SmartOutcomeFailed || lastError != "create smart incident: refused" {
		t.Errorf("window %s %s %q; want DONE FAILED with the error", state, outcome, lastError)
	}
}

// A group is recorded while its window is still open: its members and the analysis status can be read, the window can
// still be claimed, and closing it replaces the record instead of adding one.
func TestSmartIncidentRepositoryIntegration_RecordsAGroupOfAnOpenWindow(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	a1 := storeSmartAlert(t, ctx, db, "o1", "it-smart-open", "prod", itSmartAt)
	windowID := openSmartWindow(t, ctx, repo, "it-smart-open", a1)
	res := domain.SmartWindowResult{WindowID: windowID, AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn,
		Incidents: []domain.SmartIncidentRecord{{Title: "Orders DB saturated", AIGenerated: true,
			Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1"}}}}}
	state := func() (state, outcome, analysis string, groups, members int) {
		t.Helper()
		if err := db.QueryRow(ctx, `SELECT w.state, coalesce(w.outcome, ''), coalesce(w.analysis_status, ''),
			(SELECT count(*) FROM smart_incident s WHERE s.window_id = w.id),
			(SELECT count(*) FROM smart_incident_member m JOIN smart_incident s ON s.id = m.smart_incident_id WHERE s.window_id = w.id)
			FROM smart_incident_window w WHERE w.id = $1::uuid`, windowID).Scan(&state, &outcome, &analysis, &groups, &members); err != nil {
			t.Fatal(err)
		}
		return
	}
	for range 2 { // a retry records it again
		if err := repo.RecordSmartIncidents(ctx, res); err != nil {
			t.Fatal(err)
		}
		if s, o, a, g, m := state(); s != "OPEN" || o != "" || a != domain.SmartAnalysisOK || g != 1 || m != 1 {
			t.Fatalf("recorded: %s %q %q, %d groups, %d members; want OPEN, no outcome, OK, 1, 1", s, o, a, g, m)
		}
	}
	if w, ok, err := repo.ClaimDueWindow(ctx, itSmartAt.Add(3*time.Minute), time.Minute); err != nil || !ok || w.ID != windowID {
		t.Fatalf("claim after the record = %+v, %v, %v; want the window", w, ok, err)
	}
	res.Outcome = domain.SmartOutcomeCreated
	if err := repo.CompleteWindow(ctx, res); err != nil {
		t.Fatal(err)
	}
	if s, o, _, g, m := state(); s != "DONE" || o != domain.SmartOutcomeCreated || g != 1 || m != 1 {
		t.Errorf("closed: %s %s, %d groups, %d members; want DONE CREATED, 1, 1", s, o, g, m)
	}
}

// last_error is the last attempt's: a released window keeps the error until it is claimed again, and the new attempt
// starts without it, so a running retry never reads as a failed one.
func TestSmartIncidentRepositoryIntegration_AClaimClearsTheLastError(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	windowID := openSmartWindow(t, ctx, repo, "it-smart-error", storeSmartAlert(t, ctx, db, "e1", "it-smart-error", "prod", itSmartAt))
	claim := func(attempt int) {
		t.Helper()
		w, ok, err := repo.ClaimDueWindow(ctx, itSmartAt.Add(3*time.Minute), time.Minute)
		if err != nil || !ok || w.ID != windowID || w.Attempts != attempt {
			t.Fatalf("claim = %+v, %v, %v; want attempt %d", w, ok, err, attempt)
		}
	}
	lastError := func() string {
		t.Helper()
		var s string
		if err := db.QueryRow(ctx, `SELECT coalesce(last_error, '') FROM smart_incident_window WHERE id = $1::uuid`, windowID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	claim(1)
	if err := repo.ReleaseWindow(ctx, windowID, time.Now().Add(-time.Minute), "ai service: connection refused"); err != nil {
		t.Fatal(err)
	}
	if got := lastError(); got != "ai service: connection refused" {
		t.Errorf("last error of the released window %q", got)
	}
	claim(2)
	if got := lastError(); got != "" {
		t.Errorf("last error while attempt 2 runs %q, want none", got)
	}
}

// The purge refuses a cutoff less than a day ago, before it touches the database.
func TestSmartIncidentRepository_PurgeRefusesARecentCutoff(t *testing.T) {
	repo := NewSmartIncidentCreatorRepository(nil)
	for _, before := range []time.Time{time.Now(), time.Now().Add(time.Hour), time.Now().Add(-23 * time.Hour)} {
		if n, err := repo.PurgeClosedWindows(context.Background(), before, 10); err == nil || n != 0 {
			t.Errorf("cutoff %v: deleted %d, err %v; want refused", before, n, err)
		}
	}
}

// The purge drops old windows' assignments, deletes old windows that raised no incident, and keeps a window that raised
// one (the incident's record) and every window closed recently.
func TestSmartIncidentRepositoryIntegration_PurgeKeepsTheIncidentsRecords(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	window := func(name string, closedDaysAgo int, withIncident bool) string {
		a := storeSmartAlert(t, ctx, db, "g"+name, "it-smart-purge-"+name, "prod", itSmartAt)
		id := openSmartWindow(t, ctx, repo, "it-smart-purge-"+name, a)
		res := domain.SmartWindowResult{WindowID: id, Outcome: domain.SmartOutcomeNoGroup, AnalysisStatus: domain.SmartAnalysisOK,
			Mode: domain.SmartIncidentModeOn}
		if withIncident {
			res.Outcome = domain.SmartOutcomeCreated
			res.Incidents = []domain.SmartIncidentRecord{{Title: "kept", IncidentID: itSmartIncident,
				Members: []domain.SmartMember{{AlertID: a, Fingerprint: "fp1"}}}}
		}
		if err := repo.CompleteWindow(ctx, res); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `UPDATE smart_incident_window SET closed_on = now() - make_interval(days => $2) WHERE id = $1::uuid`,
			id, closedDaysAgo); err != nil {
			t.Fatal(err)
		}
		return id
	}
	oldEmpty := window("old-empty", 40, false)
	oldRaised := window("old-raised", 40, true)
	recent := window("recent", 29, false) // a day inside the 30-day cutoff

	for {
		n, err := repo.PurgeClosedWindows(ctx, time.Now().Add(-30*24*time.Hour), 1)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	count := func(q, id string) int {
		var n int
		if err := db.QueryRow(ctx, q, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const windows = `SELECT count(*) FROM smart_incident_window WHERE id = $1::uuid`
	const assigned = `SELECT count(*) FROM smart_incident_window_alert WHERE window_id = $1::uuid`
	const groups = `SELECT count(*) FROM smart_incident s JOIN smart_incident_member m ON m.smart_incident_id = s.id WHERE s.window_id = $1::uuid`
	if count(windows, oldEmpty) != 0 {
		t.Error("an old window that raised nothing was kept")
	}
	if count(windows, oldRaised) != 1 || count(groups, oldRaised) != 1 || count(assigned, oldRaised) != 0 {
		t.Errorf("old window that raised an incident: %d windows, %d members, %d assignments; want 1, 1, 0",
			count(windows, oldRaised), count(groups, oldRaised), count(assigned, oldRaised))
	}
	if count(windows, recent) != 1 || count(assigned, recent) != 1 {
		t.Errorf("recent window: %d windows, %d assignments; want both kept", count(windows, recent), count(assigned, recent))
	}
}
