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
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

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

// holdSmartWindow claims a window for a minute, whatever its close, and returns when the claim runs out.
func holdSmartWindow(t *testing.T, ctx context.Context, db *Scoped, windowID string) time.Time {
	t.Helper()
	var until time.Time
	if err := db.QueryRow(ctx, `UPDATE smart_incident_window SET claimed_until = clock_timestamp() + interval '1 minute'
		WHERE id = $1::uuid RETURNING claimed_until`, windowID).Scan(&until); err != nil {
		t.Fatalf("hold window: %v", err)
	}
	return until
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
	if err := repo.SaveWindowPlan(ctx, w, plan); err != nil {
		t.Fatal(err)
	}
	if err := repo.InterruptWindow(ctx, w); err != nil {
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

	if err := repo.CompleteWindow(ctx, domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: w.ClaimedUntil, Outcome: domain.SmartOutcomeFailed,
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
		res.ClaimedUntil = holdSmartWindow(t, ctx, db, windowID)
		if open, err := repo.RecordSmartIncidents(ctx, res); err != nil || !open {
			t.Fatalf("record = %v, %v; want open", open, err)
		}
		if s, o, a, g, m := state(); s != "OPEN" || o != "" || a != domain.SmartAnalysisOK || g != 1 || m != 1 {
			t.Fatalf("recorded: %s %q %q, %d groups, %d members; want OPEN, no outcome, OK, 1, 1", s, o, a, g, m)
		}
	}
	if err := repo.ReleaseWindow(ctx, domain.SmartWindow{ID: windowID, ClaimedUntil: res.ClaimedUntil}, time.Now().Add(-time.Second), "e"); err != nil {
		t.Fatal(err)
	}
	w, ok, err := repo.ClaimDueWindow(ctx, itSmartAt.Add(3*time.Minute), time.Minute)
	if err != nil || !ok || w.ID != windowID {
		t.Fatalf("claim after the record = %+v, %v, %v; want the window", w, ok, err)
	}
	res.Outcome, res.ClaimedUntil = domain.SmartOutcomeCreated, w.ClaimedUntil
	if err := repo.CompleteWindow(ctx, res); err != nil {
		t.Fatal(err)
	}
	if s, o, _, g, m := state(); s != "DONE" || o != domain.SmartOutcomeCreated || g != 1 || m != 1 {
		t.Errorf("closed: %s %s, %d groups, %d members; want DONE CREATED, 1, 1", s, o, g, m)
	}
}

// A recorded smart incident keeps its incident whatever a later write of its group brings: none (a retry that could not
// look it up on the window's last attempt) or another one (the correlation id is not unique). Losing it would hide the
// smart incident from the portal and stop its resolve reaching its alerts' incidents. A group recorded with none still
// takes the first one it gets.
func TestSmartIncidentRepositoryIntegration_ARecordedIncidentIsKept(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	a1 := storeSmartAlert(t, ctx, db, "k1", "it-smart-keep", "prod", itSmartAt)
	windowID := openSmartWindow(t, ctx, repo, "it-smart-keep", a1)
	result := func(incidentID string) domain.SmartWindowResult {
		return domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: holdSmartWindow(t, ctx, db, windowID),
			AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn, Incidents: []domain.SmartIncidentRecord{{
				Title: "Orders DB saturated", AIGenerated: true, IncidentID: incidentID,
				Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1"}}}}}
	}
	for _, step := range []struct{ name, incidentID, want string }{
		{"recorded with none", "", ""},
		{"its first incident", itSmartIncident, itSmartIncident},
		{"none on a retry", "", itSmartIncident},
		{"another one on a retry", itSmartMemberIncident, itSmartIncident},
	} {
		if _, err := repo.RecordSmartIncidents(ctx, result(step.incidentID)); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		var got string
		if err := db.QueryRow(ctx, `SELECT coalesce(incident_id::text, '') FROM smart_incident WHERE window_id = $1::uuid`, windowID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != step.want {
			t.Errorf("%s: incident %q, want %q", step.name, got, step.want)
		}
	}
	failed := result("")
	failed.Outcome, failed.LastError = domain.SmartOutcomeFailed, "find incident by correlation id: timeout"
	if err := repo.CompleteWindow(ctx, failed); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(ctx, `SELECT coalesce(incident_id::text, '') FROM smart_incident WHERE window_id = $1::uuid`, windowID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != itSmartIncident {
		t.Errorf("closed FAILED without it: incident %q, want %q", got, itSmartIncident)
	}
}

// A worker whose claim ran out and was taken over writes nothing more for the window: not its plan, a group, a release,
// an interruption or the close, neither while the next worker holds it nor after that one closed it. The next worker's
// record stands.
func TestSmartIncidentRepositoryIntegration_ATakenOverClaimWritesNothing(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	a1 := storeSmartAlert(t, ctx, db, "t1", "it-smart-taken", "prod", itSmartAt)
	windowID := openSmartWindow(t, ctx, repo, "it-smart-taken", a1)
	claim := func(lease time.Duration) domain.SmartWindow {
		t.Helper()
		w, ok, err := repo.ClaimDueWindow(ctx, itSmartAt.Add(3*time.Minute), lease)
		if err != nil || !ok || w.ID != windowID || w.ClaimedUntil.IsZero() {
			t.Fatalf("claim = %+v, %v, %v; want the window, with its claim", w, ok, err)
		}
		return w
	}
	result := func(w domain.SmartWindow, title string) domain.SmartWindowResult {
		return domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: w.ClaimedUntil, Outcome: domain.SmartOutcomeCreated,
			AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn, Incidents: []domain.SmartIncidentRecord{{
				Title: title, AIGenerated: true, Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1"}}}}}
	}
	plan := domain.SmartWindowPlan{AnalysisStatus: domain.SmartAnalysisOK}

	stale := claim(10 * time.Millisecond)
	// Its claim has run out, but nobody took the window over yet: it is still its own.
	time.Sleep(50 * time.Millisecond)
	if err := repo.SaveWindowPlan(ctx, stale, plan); err != nil {
		t.Fatalf("plan under an expired claim nobody took over: %v", err)
	}
	current := claim(time.Minute)

	refused := func(when string) {
		t.Helper()
		_, recordErr := repo.RecordSmartIncidents(ctx, result(stale, "stale"))
		for what, err := range map[string]error{
			"plan":      repo.SaveWindowPlan(ctx, stale, plan),
			"record":    recordErr,
			"release":   repo.ReleaseWindow(ctx, stale, time.Now(), "stale"),
			"interrupt": repo.InterruptWindow(ctx, stale),
			"complete":  repo.CompleteWindow(ctx, result(stale, "stale")),
		} {
			if !errors.Is(err, ErrSmartWindowClaimLost) {
				t.Errorf("%s: the stale worker's %s = %v, want the claim lost", when, what, err)
			}
		}
	}
	refused("while the window is claimed again")
	if _, err := repo.RecordSmartIncidents(ctx, result(current, "current")); err != nil {
		t.Fatalf("the current worker's record: %v", err)
	}
	refused("after the current worker's record")
	if err := repo.CompleteWindow(ctx, result(current, "current")); err != nil {
		t.Fatalf("the current worker's close: %v", err)
	}
	refused("after the close")

	var state, title, lastError string
	var attempts, members int
	if err := db.QueryRow(ctx, `SELECT w.state, w.attempts, coalesce(w.last_error, ''), s.title,
		(SELECT count(*) FROM smart_incident_member m WHERE m.smart_incident_id = s.id)
		FROM smart_incident_window w JOIN smart_incident s ON s.window_id = w.id WHERE w.id = $1::uuid`, windowID).
		Scan(&state, &attempts, &lastError, &title, &members); err != nil {
		t.Fatal(err)
	}
	if state != "DONE" || attempts != 2 || lastError != "" || title != "current" || members != 1 {
		t.Errorf("window %s, %d attempts, error %q, group %q with %d members; want DONE, 2, none, current, 1",
			state, attempts, lastError, title, members)
	}
}

// Recording a group waits for a resolve of its incident that is under way and reports that the incident has ended:
// that resolve found no members, so it resolved none.
func TestSmartIncidentRepositoryIntegration_RecordSaysWhenTheIncidentEndedFirst(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	insertSmartTestIncident(t, ctx, db, itSmartIncident, "INC-IT-SMART-E", "Orders DB saturated")
	a1 := storeSmartAlert(t, ctx, db, "n1", "it-smart-ended", "prod", itSmartAt)
	windowID := openSmartWindow(t, ctx, repo, "it-smart-ended", a1)
	res := domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: holdSmartWindow(t, ctx, db, windowID),
		AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn, Incidents: []domain.SmartIncidentRecord{{
			IncidentID: itSmartIncident, Title: "Orders DB saturated", Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1"}}}}}
	if open, err := repo.RecordSmartIncidents(ctx, res); err != nil || !open {
		t.Fatalf("record on a new incident = %v, %v; want open", open, err)
	}

	type answer struct {
		open bool
		err  error
	}
	recorded := make(chan answer, 1)
	if err := db.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE incident SET state = 'RESOLVED' WHERE id = $1::uuid`, itSmartIncident); err != nil {
			return err
		}
		go func() {
			open, err := repo.RecordSmartIncidents(ctx, res)
			recorded <- answer{open, err}
		}()
		select {
		case a := <-recorded:
			t.Errorf("record = %+v while the resolve was still open; want it to wait", a)
			recorded <- a
		case <-time.After(300 * time.Millisecond):
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case a := <-recorded:
		if a.err != nil || a.open {
			t.Errorf("record after the resolve = %+v, want not open", a)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the record never finished")
	}
}

// Recording a group answers for the incident the group keeps, which the resolve cascade goes by, not for the one a retry
// brings: the member notes promise that resolving the brought one resolves theirs, so any other answer is no.
func TestSmartIncidentRepositoryIntegration_RecordAnswersForTheIncidentItKeeps(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	insertSmartTestIncident(t, ctx, db, itSmartIncident, "INC-IT-SMART-K", "Orders DB saturated")
	insertSmartTestIncident(t, ctx, db, itSmartMemberIncident, "INC-IT-SMART-B", "Orders DB saturated")
	a1 := storeSmartAlert(t, ctx, db, "b1", "it-smart-kept", "prod", itSmartAt)
	windowID := openSmartWindow(t, ctx, repo, "it-smart-kept", a1)
	for _, step := range []struct {
		name, brought, keptState, broughtState string
		want                                   bool
	}{
		{"its first incident, open", itSmartIncident, "NEW", "NEW", true},
		{"the same one on a retry", itSmartIncident, "NEW", "NEW", true},
		{"none on a retry, the kept one open", "", "NEW", "NEW", true},
		{"none on a retry, the kept one ended", "", "RESOLVED", "NEW", false},
		{"another one, the kept one ended", itSmartMemberIncident, "RESOLVED", "NEW", false},
		{"another one, both open", itSmartMemberIncident, "NEW", "NEW", false},
		{"another one that ended, the kept one open", itSmartMemberIncident, "NEW", "RESOLVED", false},
	} {
		for id, state := range map[string]string{itSmartIncident: step.keptState, itSmartMemberIncident: step.broughtState} {
			if _, err := db.Exec(ctx, `UPDATE incident SET state = $2::incident_state_enum WHERE id = $1::uuid`, id, state); err != nil {
				t.Fatal(err)
			}
		}
		got, err := repo.RecordSmartIncidents(ctx, domain.SmartWindowResult{WindowID: windowID,
			ClaimedUntil: holdSmartWindow(t, ctx, db, windowID), AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn,
			Incidents: []domain.SmartIncidentRecord{{IncidentID: step.brought, Title: "Orders DB saturated",
				Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1"}}}}})
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got != step.want {
			t.Errorf("%s: %v, want %v", step.name, got, step.want)
		}
	}
}

// A smart incident can end while its window waits for a retry of a later group. An incident the processor links to one of
// its alerts meanwhile was not resolved with it, so no later write of the group, the window's close included, takes it as a
// member's: an open incident is never listed under a smart incident that is over. The members recorded before stay as they
// were, and a smart incident that is still open takes the late one.
func TestSmartIncidentRepositoryIntegration_AnEndedSmartIncidentTakesNoNewMemberIncident(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		// recorded: the group was recorded before its incident ended.
		recorded              bool
		wantFirst, wantSecond string
	}{
		{"still open", "NEW", true, itSmartMemberIncident, itSmartLateIncident},
		{"resolved", "RESOLVED", true, itSmartMemberIncident, ""},
		{"closed", "CLOSED", true, itSmartMemberIncident, ""},
		{"canceled", "CANCELED", true, itSmartMemberIncident, ""},
		{"resolved before the group was recorded", "RESOLVED", false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := newSmartIntegrationPool(t)
			ctx := WithSystemIdentity(context.Background())
			db := NewScoped(pool)
			repo := NewSmartIncidentCreatorRepository(db)
			insertSmartTestIncident(t, ctx, db, itSmartIncident, "INC-IT-SMART-S", "Orders DB saturated")
			insertSmartTestIncident(t, ctx, db, itSmartMemberIncident, "INC-IT-SMART-M", "cpu high")
			insertSmartTestIncident(t, ctx, db, itSmartLateIncident, "INC-IT-SMART-L", "disk full")
			a1 := storeSmartAlert(t, ctx, db, "l1", "it-smart-late", "prod", itSmartAt)
			a2 := storeSmartAlert(t, ctx, db, "l2", "it-smart-late", "prod", itSmartAt.Add(time.Second))
			windowID := openSmartWindow(t, ctx, repo, "it-smart-late", a1, a2)
			result := func(second string) domain.SmartWindowResult {
				return domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: holdSmartWindow(t, ctx, db, windowID),
					Outcome: domain.SmartOutcomeCreated, AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn,
					Incidents: []domain.SmartIncidentRecord{{IncidentID: itSmartIncident, Title: "Orders DB saturated",
						Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1", IncidentID: itSmartMemberIncident},
							{AlertID: a2, Fingerprint: "fp2", IncidentID: second}}}}}
			}
			check := func(when string) {
				t.Helper()
				got := map[string]string{}
				rows, err := db.Query(ctx, `SELECT m.alert_id::text, coalesce(m.incident_id::text, '') FROM smart_incident_member m
					JOIN smart_incident s ON s.id = m.smart_incident_id WHERE s.window_id = $1::uuid`, windowID)
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				for rows.Next() {
					var alert, incident string
					if err := rows.Scan(&alert, &incident); err != nil {
						t.Fatal(err)
					}
					got[alert] = incident
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				if len(got) != 2 || got[a1] != tc.wantFirst || got[a2] != tc.wantSecond {
					t.Errorf("%s: member incidents %v, want %s: %q, %s: %q", when, got, a1, tc.wantFirst, a2, tc.wantSecond)
				}
			}

			if tc.recorded {
				if resolves, err := repo.RecordSmartIncidents(ctx, result("")); err != nil || !resolves {
					t.Fatalf("first record = %v, %v; want that resolving it resolves its members", resolves, err)
				}
			}
			if err := db.InTx(ctx, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, `UPDATE incident SET state = $2::incident_state_enum WHERE id = $1::uuid`, itSmartIncident, tc.state); err != nil {
					return err
				}
				if tc.state != "RESOLVED" {
					return nil // only a resolve cascades
				}
				_, err := cascadeChildIncidentResolution(ctx, tx, itSmartIncident, "it", map[string]bool{itSmartIncident: true}, 1)
				return err
			}); err != nil {
				t.Fatal(err)
			}

			if resolves, err := repo.RecordSmartIncidents(ctx, result(itSmartLateIncident)); err != nil || resolves != (tc.state == "NEW") {
				t.Fatalf("the retry's record = %v, %v; want %v", resolves, err, tc.state == "NEW")
			}
			check("recorded by the retry")
			if err := repo.CompleteWindow(ctx, result(itSmartLateIncident)); err != nil {
				t.Fatal(err)
			}
			check("closed")
			var late string
			if err := db.QueryRow(ctx, `SELECT state::text FROM incident WHERE id = $1::uuid`, itSmartLateIncident).Scan(&late); err != nil {
				t.Fatal(err)
			}
			if late != "NEW" {
				t.Errorf("the late incident is %s, want it left NEW", late)
			}
		})
	}
}

// The window's close applies the same rule on its own, when the group's record before it had failed.
func TestSmartIncidentRepositoryIntegration_TheCloseTakesNoMemberIncidentOfAnEndedSmartIncident(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	insertSmartTestIncident(t, ctx, db, itSmartIncident, "INC-IT-SMART-S", "Orders DB saturated")
	insertSmartTestIncident(t, ctx, db, itSmartMemberIncident, "INC-IT-SMART-M", "cpu high")
	a1 := storeSmartAlert(t, ctx, db, "c1", "it-smart-close", "prod", itSmartAt)
	windowID := openSmartWindow(t, ctx, repo, "it-smart-close", a1)
	if _, err := db.Exec(ctx, `UPDATE incident SET state = 'RESOLVED' WHERE id = $1::uuid`, itSmartIncident); err != nil {
		t.Fatal(err)
	}
	if err := repo.CompleteWindow(ctx, domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: holdSmartWindow(t, ctx, db, windowID),
		Outcome: domain.SmartOutcomeCreated, AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn,
		Incidents: []domain.SmartIncidentRecord{{IncidentID: itSmartIncident, Title: "Orders DB saturated",
			Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1", IncidentID: itSmartMemberIncident}}}}}); err != nil {
		t.Fatal(err)
	}
	var members, linked int
	if err := db.QueryRow(ctx, `SELECT count(*), count(m.incident_id) FROM smart_incident_member m
		JOIN smart_incident s ON s.id = m.smart_incident_id WHERE s.window_id = $1::uuid`, windowID).Scan(&members, &linked); err != nil {
		t.Fatal(err)
	}
	if members != 1 || linked != 0 {
		t.Errorf("%d members, %d with an incident; want the alert kept without its open incident", members, linked)
	}
}

// Closing a window locks its smart incidents in the order the resolve cascade locks incidents (by id), whatever the order
// of its groups, so closing it while an incident both hang under is resolved waits instead of deadlocking.
func TestSmartIncidentRepositoryIntegration_TheCloseLocksItsIncidentsInIDOrder(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	insertSmartTestIncident(t, ctx, db, itSmartIncident, "INC-IT-SMART-1", "Orders DB saturated")
	insertSmartTestIncident(t, ctx, db, itSmartLateIncident, "INC-IT-SMART-4", "Orders disk full")
	a1 := storeSmartAlert(t, ctx, db, "x1", "it-smart-order", "prod", itSmartAt)
	a2 := storeSmartAlert(t, ctx, db, "x2", "it-smart-order", "prod", itSmartAt.Add(time.Second))
	windowID := openSmartWindow(t, ctx, repo, "it-smart-order", a1, a2)
	res := domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: holdSmartWindow(t, ctx, db, windowID),
		Outcome: domain.SmartOutcomeCreated, AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn,
		Incidents: []domain.SmartIncidentRecord{ // the first group's incident has the higher id
			{GroupIndex: 0, IncidentID: itSmartLateIncident, Title: "Orders disk full", Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1"}}},
			{GroupIndex: 1, IncidentID: itSmartIncident, Title: "Orders DB saturated", Members: []domain.SmartMember{{AlertID: a2, Fingerprint: "fp2"}}}}}
	closed := make(chan error, 1)
	if err := db.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM incident WHERE id = $1::uuid FOR UPDATE`, itSmartIncident); err != nil {
			return err
		}
		go func() { closed <- repo.CompleteWindow(ctx, res) }()
		// The close lets go and starts over while it waits, so a probe counts only if one attempt waited throughout it.
		for {
			attempt := waitSmartCloseBlocked(t, ctx, tx, db, closed)
			probe, err := tx.Begin(ctx) // a savepoint: undone, it keeps no lock the next attempt would wait for
			if err != nil {
				return err
			}
			_, held := probe.Exec(ctx, `SELECT 1 FROM incident WHERE id = $1::uuid FOR UPDATE NOWAIT`, itSmartLateIncident)
			if err := probe.Rollback(ctx); err != nil {
				return err
			}
			if held != nil {
				t.Errorf("the close holds the incident with the higher id while it waits for the lower one: %v", held)
				return nil
			}
			if smartBlockedAttempt(t, ctx, tx, db) == attempt {
				return nil
			}
		}
	}); err != nil && !t.Failed() {
		t.Fatal(err)
	}
	waitSmartClosed(t, closed)
}

// A smart incident can be the parent of another one of its window. Resolving it locks it before the incidents under it,
// whatever their ids, so the close, holding one while it waits for the other, lets go and starts over: the resolve goes
// through, and the close then sees both ended.
func TestSmartIncidentRepositoryIntegration_TheCloseGivesWayToAResolveOfAParentSmartIncident(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	insertSmartTestIncident(t, ctx, db, itSmartIncident, "INC-IT-SMART-1", "Orders DB saturated")
	insertSmartTestIncident(t, ctx, db, itSmartLateIncident, "INC-IT-SMART-4", "Orders disk full")
	insertSmartTestIncident(t, ctx, db, itSmartMemberIncident, "INC-IT-SMART-M", "cpu high")
	// The child has the lower id, so the close locks it first and the resolve last.
	if _, err := db.Exec(ctx, `UPDATE incident SET parent_incident_id = $2::uuid WHERE id = $1::uuid`, itSmartIncident, itSmartLateIncident); err != nil {
		t.Fatal(err)
	}
	a1 := storeSmartAlert(t, ctx, db, "p1", "it-smart-parent", "prod", itSmartAt)
	a2 := storeSmartAlert(t, ctx, db, "p2", "it-smart-parent", "prod", itSmartAt.Add(time.Second))
	windowID := openSmartWindow(t, ctx, repo, "it-smart-parent", a1, a2)
	res := domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: holdSmartWindow(t, ctx, db, windowID),
		Outcome: domain.SmartOutcomeCreated, AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn,
		Incidents: []domain.SmartIncidentRecord{
			{GroupIndex: 0, IncidentID: itSmartIncident, Title: "Orders DB saturated", Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1", IncidentID: itSmartMemberIncident}}},
			{GroupIndex: 1, IncidentID: itSmartLateIncident, Title: "Orders disk full", Members: []domain.SmartMember{{AlertID: a2, Fingerprint: "fp2"}}}}}
	closed := make(chan error, 1)
	if err := db.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE incident SET state = 'RESOLVED' WHERE id = $1::uuid`, itSmartLateIncident); err != nil {
			return err
		}
		go func() { closed <- repo.CompleteWindow(ctx, res) }()
		waitSmartCloseBlocked(t, ctx, tx, db, closed)
		resolved, err := cascadeChildIncidentResolution(ctx, tx, itSmartLateIncident, "it", map[string]bool{itSmartLateIncident: true}, 1)
		if err == nil && (len(resolved) != 1 || resolved[0].ID != itSmartIncident) {
			t.Errorf("the resolve took %+v with it, want the smart incident under it", resolved)
		}
		return err
	}); err != nil {
		t.Errorf("the resolve failed: %v", err)
	}
	waitSmartClosed(t, closed)
	var state string
	var groups, linked int
	if err := db.QueryRow(ctx, `SELECT w.state::text, count(DISTINCT s.id), count(m.incident_id) FROM smart_incident_window w
		LEFT JOIN smart_incident s ON s.window_id = w.id LEFT JOIN smart_incident_member m ON m.smart_incident_id = s.id
		WHERE w.id = $1::uuid GROUP BY w.state`, windowID).Scan(&state, &groups, &linked); err != nil {
		t.Fatal(err)
	}
	if state != "DONE" || groups != 2 || linked != 0 {
		t.Errorf("window %s with %d groups and %d member incidents, want DONE with 2 and none (both had ended)", state, groups, linked)
	}
}

// Every wait of a record is bounded, the one for the window's own row included: it gives up and starts over until the row
// is free.
func TestSmartIncidentRepositoryIntegration_ARecordWaitsForItsWindowInShortAttempts(t *testing.T) {
	pool := newSmartIntegrationPool(t)
	ctx := WithSystemIdentity(context.Background())
	db := NewScoped(pool)
	repo := NewSmartIncidentCreatorRepository(db)
	insertSmartTestIncident(t, ctx, db, itSmartIncident, "INC-IT-SMART-S", "Orders DB saturated")
	a1 := storeSmartAlert(t, ctx, db, "w1", "it-smart-busy", "prod", itSmartAt)
	windowID := openSmartWindow(t, ctx, repo, "it-smart-busy", a1)
	res := domain.SmartWindowResult{WindowID: windowID, ClaimedUntil: holdSmartWindow(t, ctx, db, windowID),
		Outcome: domain.SmartOutcomeCreated, AnalysisStatus: domain.SmartAnalysisOK, Mode: domain.SmartIncidentModeOn,
		Incidents: []domain.SmartIncidentRecord{{IncidentID: itSmartIncident, Title: "Orders DB saturated",
			Members: []domain.SmartMember{{AlertID: a1, Fingerprint: "fp1"}}}}}
	closed := make(chan error, 1)
	if err := db.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM smart_incident_window WHERE id = $1::uuid FOR UPDATE`, windowID); err != nil {
			return err
		}
		go func() { closed <- repo.CompleteWindow(ctx, res) }()
		first := waitSmartCloseBlocked(t, ctx, tx, db, closed)
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if smartBlockedAttempt(t, ctx, tx, db) != first {
				return nil
			}
		}
		t.Error("the close waited for its window's row without a limit")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waitSmartClosed(t, closed)
}

// smartBlockedAttempt names the transaction that is waiting for a lock tx holds, or is empty when none is.
func smartBlockedAttempt(t *testing.T, ctx context.Context, tx pgx.Tx, db *Scoped) string {
	t.Helper()
	var pid int
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	var attempt string
	if err := db.QueryRow(ctx, `SELECT coalesce((SELECT pid || ' ' || xact_start FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock' AND $1::int = ANY (pg_blocking_pids(pid)) LIMIT 1), '')`,
		pid).Scan(&attempt); err != nil {
		t.Fatal(err)
	}
	return attempt
}

// waitSmartCloseBlocked waits until the window's close is waiting for a lock tx holds, and names its attempt.
func waitSmartCloseBlocked(t *testing.T, ctx context.Context, tx pgx.Tx, db *Scoped, closed <-chan error) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if attempt := smartBlockedAttempt(t, ctx, tx, db); attempt != "" {
			return attempt
		}
		select {
		case err := <-closed:
			t.Fatalf("closed (%v) while a row it needs was locked; want it to wait", err)
		default:
		}
	}
	t.Fatal("the close never waited for the locked row")
	return ""
}

// waitSmartClosed waits for the window's close to end without an error.
func waitSmartClosed(t *testing.T, closed <-chan error) {
	t.Helper()
	select {
	case err := <-closed:
		if err != nil {
			t.Errorf("the close failed: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the close never finished")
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
	claim := func(attempt int) domain.SmartWindow {
		t.Helper()
		w, ok, err := repo.ClaimDueWindow(ctx, itSmartAt.Add(3*time.Minute), time.Minute)
		if err != nil || !ok || w.ID != windowID || w.Attempts != attempt {
			t.Fatalf("claim = %+v, %v, %v; want attempt %d", w, ok, err, attempt)
		}
		return w
	}
	lastError := func() string {
		t.Helper()
		var s string
		if err := db.QueryRow(ctx, `SELECT coalesce(last_error, '') FROM smart_incident_window WHERE id = $1::uuid`, windowID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if err := repo.ReleaseWindow(ctx, claim(1), time.Now().Add(-time.Minute), "ai service: connection refused"); err != nil {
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
		res := domain.SmartWindowResult{WindowID: id, ClaimedUntil: holdSmartWindow(t, ctx, db, id), Outcome: domain.SmartOutcomeNoGroup, AnalysisStatus: domain.SmartAnalysisOK,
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
