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

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/smartincident"
)

var sw0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func smartAlert(id, service, env, metric, severity string, at time.Duration) domain.SmartAlert {
	return domain.SmartAlert{ID: id, Number: "ALT" + id, Source: "azure", Service: service, Environment: env,
		MetricName: metric, Severity: severity, Category: "availability", ReceivedOn: sw0.Add(at),
		IncidentID: "inc-" + id, IncidentNumber: "INC-" + id}
}

// --- fakes ------------------------------------------------------------------

type fakeSmartRepo struct {
	unassigned []domain.SmartAlert
	open       []domain.SmartWindow
	created    []domain.NewSmartWindow
	assigned   map[string]string // alert id -> window id

	due        *domain.SmartWindow
	windowAll  []domain.SmartAlert
	released   []string
	completed  []domain.SmartWindowResult
	byTag      map[string]string
	services   map[string]string
	previous   []string
	lockHeld   bool
	finalError string
}

func newFakeSmartRepo() *fakeSmartRepo {
	return &fakeSmartRepo{assigned: map[string]string{}, byTag: map[string]string{}, services: map[string]string{}}
}

func (r *fakeSmartRepo) WithAssignLock(ctx context.Context, fn func(repository.SmartAssignTx) error) (bool, error) {
	if r.lockHeld {
		return false, nil
	}
	return true, fn(r)
}
func (r *fakeSmartRepo) UnassignedAlerts(context.Context, time.Time, int) ([]domain.SmartAlert, error) {
	return r.unassigned, nil
}
func (r *fakeSmartRepo) RecentWindows(context.Context, time.Time) ([]domain.SmartWindow, error) {
	return r.open, nil
}
func (r *fakeSmartRepo) CreateWindow(_ context.Context, w domain.NewSmartWindow) (string, error) {
	r.created = append(r.created, w)
	return fmt.Sprintf("w%d", len(r.created)), nil
}
func (r *fakeSmartRepo) Assign(_ context.Context, alertID, windowID, _ string) error {
	r.assigned[alertID] = windowID
	return nil
}
func (r *fakeSmartRepo) ClaimDueWindow(context.Context, time.Time, time.Duration) (domain.SmartWindow, bool, error) {
	if r.due == nil {
		return domain.SmartWindow{}, false, nil
	}
	w := *r.due
	r.due = nil
	return w, true, nil
}
func (r *fakeSmartRepo) WindowAlerts(context.Context, string) ([]domain.SmartAlert, error) {
	return r.windowAll, nil
}
func (r *fakeSmartRepo) ReleaseWindow(_ context.Context, id string, _ time.Time, lastError string) error {
	r.released = append(r.released, id)
	r.finalError = lastError
	return nil
}
func (r *fakeSmartRepo) CompleteWindow(_ context.Context, res domain.SmartWindowResult) error {
	r.completed = append(r.completed, res)
	return nil
}
func (r *fakeSmartRepo) IncidentByCorrelationID(_ context.Context, tag string) (string, bool, error) {
	id, ok := r.byTag[tag]
	return id, ok, nil
}
func (r *fakeSmartRepo) ServiceIDByName(_ context.Context, name string) (string, bool, error) {
	id, ok := r.services[strings.ToLower(name)]
	return id, ok, nil
}
func (r *fakeSmartRepo) SmartIncidentNumbersOfWindow(context.Context, string) ([]string, error) {
	return r.previous, nil
}

type fakeAnalyser struct {
	res   smartincident.Result
	err   error
	calls int
	got   smartincident.Request
}

func (a *fakeAnalyser) Analyse(_ context.Context, req smartincident.Request) (smartincident.Result, error) {
	a.calls++
	a.got = req
	return a.res, a.err
}

type fakeSmartIncidents struct {
	creates []domain.CreateIncidentRequest
	repo    *fakeSmartRepo
}

func (f *fakeSmartIncidents) CreateIncident(_ context.Context, req domain.CreateIncidentRequest) (domain.CreateIncidentResponse, error) {
	f.creates = append(f.creates, req)
	id := fmt.Sprintf("smart-inc-%d", len(f.creates))
	if req.CorrelationID != nil && f.repo != nil {
		f.repo.byTag[*req.CorrelationID] = id
	}
	var resp domain.CreateIncidentResponse
	resp.Incident.ID = id
	resp.Incident.Number = fmt.Sprintf("INC-S%d", len(f.creates))
	return resp, nil
}
func (f *fakeSmartIncidents) UpdateIncident(context.Context, domain.UpdateIncidentRequest) (domain.UpdateIncidentResponse, error) {
	return domain.UpdateIncidentResponse{}, nil
}

func newTestSmartWorker(mode domain.SmartIncidentMode, repo *fakeSmartRepo, ai *fakeAnalyser, incidents *fakeSmartIncidents) *SmartIncidentWorker {
	w := NewSmartIncidentWorker(repo, ai, incidents, SmartIncidentConfig{
		Mode: mode, Window: 2 * time.Minute, CallerID: "caller", DefaultServiceID: "default-svc", MaxAttempts: 3,
	})
	w.now = func() time.Time { return sw0.Add(10 * time.Minute) }
	return w
}

func dueWindow(attempts int) *domain.SmartWindow {
	return &domain.SmartWindow{ID: "win-1", GroupKey: "checkout-api|prod", Service: "checkout-api", Environment: "prod",
		OpenedOn: sw0, ClosesOn: sw0.Add(2 * time.Minute), Attempts: attempts}
}

// --- W1: assigning alerts to windows -----------------------------------------

func TestAssignOpensOneWindowPerServiceAndEnvironmentAndWindow(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.unassigned = []domain.SmartAlert{
		smartAlert("a1", "Checkout-API ", "prod", "db", "critical", 0),
		smartAlert("a2", "checkout-api", " PROD", "http", "major", 90*time.Second), // same key, inside the window
		smartAlert("a3", "checkout-api", "prod", "cpu", "minor", 3*time.Minute),    // after it closed: a new window
		smartAlert("a4", "billing", "prod", "db", "critical", 10*time.Second),      // another key
		smartAlert("a5", "", "prod", "db", "critical", 0),                          // no service: never grouped
		smartAlert("a6", "checkout-api", "", "db", "critical", 0),                  // no environment
		smartAlert("r1", "billing", "prod", "mem", "ok", 20*time.Second),           // a resolve of a type not in a window
		smartAlert("r2", "billing", "prod", "db", "clear", 30*time.Second),         // a resolve of a4's type
	}
	if err := newTestSmartWorker(domain.SmartIncidentModeShadow, repo, &fakeAnalyser{}, &fakeSmartIncidents{}).AssignOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.created) != 3 {
		t.Fatalf("windows %+v, want checkout-api twice and billing once", repo.created)
	}
	if repo.created[0].GroupKey != "checkout-api|prod" || !repo.created[0].ClosesOn.Equal(sw0.Add(2*time.Minute)) {
		t.Errorf("first window %+v", repo.created[0])
	}
	if repo.assigned["a1"] != repo.assigned["a2"] || repo.assigned["a1"] == repo.assigned["a3"] {
		t.Errorf("assignments %v", repo.assigned)
	}
	second := repo.created[2]
	if second.GroupKey != "checkout-api|prod" || second.PreviousWindowID != repo.assigned["a1"] {
		t.Errorf("the later window must name the earlier one: %+v", second)
	}
	for _, id := range []string{"a5", "a6", "r1"} {
		if _, ok := repo.assigned[id]; ok {
			t.Errorf("%s assigned, want left out", id)
		}
	}
	if repo.assigned["r2"] != repo.assigned["a4"] {
		t.Errorf("r2 resolves a4's type and must join its window: %v", repo.assigned)
	}
}

func TestAssignJoinsAnOpenWindowAndSkipsWhenAnotherReplicaHoldsTheLock(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.open = []domain.SmartWindow{{ID: "open-1", GroupKey: "checkout-api|prod", OpenedOn: sw0, ClosesOn: sw0.Add(2 * time.Minute), Fingerprints: map[string]bool{}}}
	repo.unassigned = []domain.SmartAlert{smartAlert("a1", "checkout-api", "prod", "db", "critical", time.Minute)}
	w := newTestSmartWorker(domain.SmartIncidentModeShadow, repo, &fakeAnalyser{}, &fakeSmartIncidents{})
	if err := w.AssignOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if repo.assigned["a1"] != "open-1" || len(repo.created) != 0 {
		t.Errorf("assigned %v created %v", repo.assigned, repo.created)
	}
	repo2 := newFakeSmartRepo()
	repo2.lockHeld = true
	repo2.unassigned = repo.unassigned
	if err := newTestSmartWorker(domain.SmartIncidentModeShadow, repo2, &fakeAnalyser{}, &fakeSmartIncidents{}).AssignOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo2.assigned) != 0 {
		t.Error("assigned while another replica held the lock")
	}
}

// --- W2/W3: windows that need no analysis -------------------------------------

func TestWindowWhoseAlertsAllResolvedIsAutoResolved(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = []domain.SmartAlert{
		smartAlert("a1", "checkout-api", "prod", "db", "critical", 0),
		smartAlert("a2", "checkout-api", "prod", "http", "major", 10*time.Second),
		smartAlert("r1", "checkout-api", "prod", "db", "ok", 30*time.Second),
		smartAlert("r2", "checkout-api", "prod", "http", "clear", 40*time.Second),
	}
	ai := &fakeAnalyser{}
	processed, err := newTestSmartWorker(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background())
	if err != nil || !processed {
		t.Fatalf("processed %v err %v", processed, err)
	}
	if ai.calls != 0 || len(repo.completed) != 1 || repo.completed[0].Outcome != domain.SmartOutcomeAutoResolved {
		t.Errorf("calls %d completed %+v", ai.calls, repo.completed)
	}
}

func TestWindowWithOneFiringTypeMakesNoCall(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = []domain.SmartAlert{
		smartAlert("a1", "checkout-api", "prod", "db", "critical", 0),
		smartAlert("a2", "checkout-api", "prod", "db", "critical", 20*time.Second), // same type, fired again
		smartAlert("a3", "checkout-api", "prod", "http", "major", 30*time.Second),
		smartAlert("r3", "checkout-api", "prod", "http", "ok", 40*time.Second), // the other type recovered
	}
	ai := &fakeAnalyser{}
	if _, err := newTestSmartWorker(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ai.calls != 0 || repo.completed[0].Outcome != domain.SmartOutcomeSingleAlert || repo.completed[0].AnalysisStatus != domain.SmartAnalysisSkipped {
		t.Errorf("calls %d completed %+v", ai.calls, repo.completed)
	}
}

// --- W4/W5: analysis and grouping ---------------------------------------------

func threeTypes() []domain.SmartAlert {
	return []domain.SmartAlert{
		smartAlert("a1", "checkout-api", "prod", "db", "critical", 0),
		smartAlert("a1b", "checkout-api", "prod", "db", "critical", 30*time.Second),
		smartAlert("a2", "checkout-api", "prod", "http", "major", 10*time.Second),
		smartAlert("a3", "checkout-api", "prod", "disk", "warning", 60*time.Second),
	}
}

func TestShadowAnalysesAndRecordsWithoutCreating(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{
		{Title: "Database outage", Summary: "db down", Reasoning: "r", AlertIDs: []string{"a1", "a2"},
			RootCauses: []smartincident.RootCause{{Rank: 1, Description: "db", ConfidenceScore: 95, Evidence: []string{"a1"}}, {Rank: 2, Description: "api", ConfidenceScore: 60, Evidence: []string{"a2"}}}},
		{Title: "Disk", AlertIDs: []string{"a3"}},
	}}}
	incidents := &fakeSmartIncidents{}
	if _, err := newTestSmartWorker(domain.SmartIncidentModeShadow, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// One entry per alert type, by its first alert, with only the cleaned fields.
	if len(ai.got.Alerts) != 3 || ai.got.Service != "checkout-api" || ai.got.Environment != "prod" {
		t.Fatalf("request %+v", ai.got)
	}
	db := ai.got.Alerts[0]
	if db.ID != "a1" || db.FireCount != 2 || db.State != "firing" || !db.LastReceivedOn.Equal(sw0.Add(30*time.Second)) {
		t.Errorf("db type %+v", db)
	}
	if len(incidents.creates) != 0 {
		t.Errorf("shadow created %d incidents", len(incidents.creates))
	}
	res := repo.completed[0]
	if res.Outcome != domain.SmartOutcomeCreated || res.AnalysisStatus != domain.SmartAnalysisOK || res.Mode != domain.SmartIncidentModeShadow {
		t.Errorf("result %+v", res)
	}
	if len(res.Incidents) != 1 {
		t.Fatalf("records %+v: the one-type disk group makes none", res.Incidents)
	}
	rec := res.Incidents[0]
	if rec.IncidentID != "" || rec.Title != "Database outage" || !rec.AIGenerated || rec.RootCauses[0].Rank != 1 {
		t.Errorf("record %+v", rec)
	}
	var members []string
	for _, m := range rec.Members {
		members = append(members, m.AlertID+"="+m.IncidentID)
	}
	if got := strings.Join(members, ","); got != "a1=inc-a1,a1b=inc-a1b,a2=inc-a2" {
		t.Errorf("members %s: every alert of the group's types, with its default incident", got)
	}
}

func TestEveryGroupWithOneTypeIsNoGroup(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{
		{Title: "A", AlertIDs: []string{"a1"}}, {Title: "B", AlertIDs: []string{"a2"}}, {Title: "C", AlertIDs: []string{"a3"}},
	}}}
	if _, err := newTestSmartWorker(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if res := repo.completed[0]; res.Outcome != domain.SmartOutcomeNoGroup || len(res.Incidents) != 0 {
		t.Errorf("result %+v", res)
	}
}

// --- W6-W8: analysis failures --------------------------------------------------

func TestAFailedAnalysisIsRetriedThenFallsBack(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	ai := &fakeAnalyser{err: &smartincident.Error{Status: 502, Code: "model_call_failed"}}
	w := newTestSmartWorker(domain.SmartIncidentModeShadow, repo, ai, &fakeSmartIncidents{})
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.released) != 1 || len(repo.completed) != 0 {
		t.Fatalf("released %v completed %v: a first failure is retried", repo.released, repo.completed)
	}
	repo.due = dueWindow(3) // the last attempt
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.completed) != 1 {
		t.Fatal("the last attempt must fall back, not give up")
	}
	res := repo.completed[0]
	if res.AnalysisStatus != domain.SmartAnalysisFallback || res.Outcome != domain.SmartOutcomeCreated || len(res.Incidents) != 1 {
		t.Fatalf("result %+v", res)
	}
	rec := res.Incidents[0]
	if rec.AIGenerated || rec.Title != "checkout-api prod: 3 alerts (analysis unavailable)" || len(rec.Members) != 4 {
		t.Errorf("fallback record %+v", rec)
	}
}

func TestAPermanentFailureFallsBackAtOnce(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	ai := &fakeAnalyser{err: &smartincident.Error{Status: 503, Code: "not_configured", Permanent: true}}
	if _, err := newTestSmartWorker(domain.SmartIncidentModeShadow, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.released) != 0 || len(repo.completed) != 1 || repo.completed[0].AnalysisStatus != domain.SmartAnalysisFallback {
		t.Errorf("released %v completed %+v", repo.released, repo.completed)
	}
}

// --- W9: creating smart incidents ----------------------------------------------

func TestOnCreatesOneIncidentPerGroupOnceAndQuietly(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.services["checkout-api"] = "svc-checkout"
	repo.previous = []string{"INC-P1"}
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{
		{Title: "Database outage", Summary: "db down", AlertIDs: []string{"a1", "a2", "a3"},
			RootCauses: []smartincident.RootCause{{Rank: 1, Description: "db", ConfidenceScore: 95, Evidence: []string{"a1"}}}},
	}}}
	incidents := &fakeSmartIncidents{repo: repo}
	w := newTestSmartWorker(domain.SmartIncidentModeOn, repo, ai, incidents)
	for range 2 { // a second run of the same window (its completion was lost) finds the incident by its tag
		win := dueWindow(1)
		win.PreviousWindowID = "win-0"
		repo.due = win
		repo.windowAll = threeTypes()
		if _, err := w.FlushOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(incidents.creates) != 1 {
		t.Fatalf("created %d incidents, want 1", len(incidents.creates))
	}
	req := incidents.creates[0]
	if req.CorrelationID == nil || *req.CorrelationID != "[smart:win-1:0]" {
		t.Errorf("correlation id %v", req.CorrelationID)
	}
	if !req.SuppressPaging {
		t.Error("a smart incident must not page while ALERT_SMART_INCIDENT_PAGE is off")
	}
	if req.Subject != "Database outage" || req.ServiceID != "svc-checkout" || req.CallerID != "caller" {
		t.Errorf("request %+v", req)
	}
	if req.Impact != "HIGH" || req.Urgency != "HIGH" {
		t.Errorf("impact/urgency %s/%s, want the worst member's (critical)", req.Impact, req.Urgency)
	}
	note := *req.WorkNotes
	for _, want := range []string{"AI-generated", "ALTa1", "INC-a2", "INC-P1"} {
		if !strings.Contains(note, want) {
			t.Errorf("work note lacks %q: %s", want, note)
		}
	}
	if strings.Contains(note, "db down") {
		t.Error("the work note must not carry the model's text")
	}
	for _, res := range repo.completed {
		if res.Incidents[0].IncidentID != "smart-inc-1" {
			t.Errorf("record %+v", res.Incidents[0])
		}
	}
}

func TestOnPagesWhenConfigured(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(3)
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{repo: repo}
	w := newTestSmartWorker(domain.SmartIncidentModeOn, repo, &fakeAnalyser{err: errors.New("down")}, incidents)
	w.cfg.Page = true
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(incidents.creates) != 1 || incidents.creates[0].SuppressPaging {
		t.Errorf("creates %+v", incidents.creates)
	}
}
