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
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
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
	dueQueue   []domain.SmartWindow // claimed after due, in order (the run loop's test)
	windowAll  []domain.SmartAlert
	alertsErr  error // WindowAlerts' error, when set
	released   []string
	releasedAt []time.Time
	completed  []domain.SmartWindowResult
	recorded   []domain.SmartWindowResult // RecordSmartIncidents' calls
	recordErr  error                      // RecordSmartIncidents' error, when set
	ended      bool                       // the smart incident had ended when it was recorded
	lostAt     string                     // the write that finds the claim taken over: plan, record, complete, release, interrupt
	byTag      map[string]string
	services   map[string]string
	serviceErr error // ServiceIDByName's error, when set
	previous   []string
	lockHeld   bool
	finalError string

	plans        map[string]domain.SmartWindowPlan // stored plans, by window id
	interrupted  []string
	lastAssigned time.Time                       // LastAssignedOn's answer
	since        time.Time                       // the bound UnassignedAlerts was last asked for
	skip         repository.SmartAlertExclusions // the exclusions UnassignedAlerts was last asked for
	assignPasses atomic.Int32                    // WithAssignLock calls (the run loop's test reads it while the loops run)
	purges       []time.Time                     // PurgeClosedWindows' closedBefore, per call
	purged       []int64                         // PurgeClosedWindows' answers, in order; 0 once used up
}

func newFakeSmartRepo() *fakeSmartRepo {
	return &fakeSmartRepo{assigned: map[string]string{}, byTag: map[string]string{}, services: map[string]string{},
		plans: map[string]domain.SmartWindowPlan{}}
}

func (r *fakeSmartRepo) WithAssignLock(ctx context.Context, fn func(repository.SmartAssignTx) error) (bool, error) {
	r.assignPasses.Add(1)
	if r.lockHeld {
		return false, nil
	}
	return true, fn(r)
}
func (r *fakeSmartRepo) UnassignedAlerts(_ context.Context, since time.Time, _ int, skip repository.SmartAlertExclusions) ([]domain.SmartAlert, error) {
	r.since, r.skip = since, skip
	return r.unassigned, nil
}
func (r *fakeSmartRepo) LastAssignedOn(context.Context) (time.Time, error) {
	return r.lastAssigned, nil
}
func (r *fakeSmartRepo) SaveWindowPlan(_ context.Context, win domain.SmartWindow, plan domain.SmartWindowPlan) error {
	if r.lostAt == "plan" {
		return repository.ErrSmartWindowClaimLost
	}
	r.plans[win.ID] = plan
	return nil
}
func (r *fakeSmartRepo) InterruptWindow(_ context.Context, win domain.SmartWindow) error {
	if r.lostAt == "interrupt" {
		return repository.ErrSmartWindowClaimLost
	}
	r.interrupted = append(r.interrupted, win.ID)
	return nil
}
func (r *fakeSmartRepo) PurgeClosedWindows(_ context.Context, before time.Time, _ int) (int64, error) {
	r.purges = append(r.purges, before)
	if len(r.purged) == 0 {
		return 0, nil
	}
	n := r.purged[0]
	r.purged = r.purged[1:]
	return n, nil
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
		if len(r.dueQueue) == 0 {
			return domain.SmartWindow{}, false, nil
		}
		w := r.dueQueue[0]
		r.dueQueue = r.dueQueue[1:]
		return r.withPlan(w), true, nil
	}
	w := *r.due
	r.due = nil
	return r.withPlan(w), true, nil
}

// withPlan gives a claimed window its stored plan, as the claim query does.
func (r *fakeSmartRepo) withPlan(w domain.SmartWindow) domain.SmartWindow {
	if p, ok := r.plans[w.ID]; ok && w.Plan == nil {
		w.Plan = &p
	}
	return w
}
func (r *fakeSmartRepo) WindowAlerts(context.Context, string) ([]domain.SmartAlert, error) {
	if r.alertsErr != nil {
		return nil, r.alertsErr
	}
	return r.windowAll, nil
}
func (r *fakeSmartRepo) ReleaseWindow(_ context.Context, win domain.SmartWindow, retryAt time.Time, lastError string) error {
	if r.lostAt == "release" {
		return repository.ErrSmartWindowClaimLost
	}
	r.released = append(r.released, win.ID)
	r.releasedAt = append(r.releasedAt, retryAt)
	r.finalError = lastError
	return nil
}
func (r *fakeSmartRepo) RecordSmartIncidents(_ context.Context, res domain.SmartWindowResult) (bool, error) {
	if r.lostAt == "record" {
		return false, repository.ErrSmartWindowClaimLost
	}
	if r.recordErr != nil {
		return false, r.recordErr
	}
	r.recorded = append(r.recorded, res)
	return !r.ended, nil
}
func (r *fakeSmartRepo) CompleteWindow(_ context.Context, res domain.SmartWindowResult) error {
	if r.lostAt == "complete" {
		return repository.ErrSmartWindowClaimLost
	}
	r.completed = append(r.completed, res)
	return nil
}
func (r *fakeSmartRepo) IncidentByCorrelationID(_ context.Context, tag string) (string, bool, error) {
	id, ok := r.byTag[tag]
	return id, ok, nil
}
func (r *fakeSmartRepo) ServiceIDByName(_ context.Context, name string) (string, bool, error) {
	if r.serviceErr != nil {
		return "", false, r.serviceErr
	}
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
	// during runs while the analysis does, when set.
	during func()
}

func (a *fakeAnalyser) Analyse(_ context.Context, req smartincident.Request) (smartincident.Result, error) {
	a.calls++
	a.got = req
	if a.during != nil {
		a.during()
	}
	return a.res, a.err
}

type fakeSmartIncidents struct {
	creates []domain.CreateIncidentRequest
	// plansAtCreate is how many plans the repo held at each create.
	plansAtCreate []int
	repo          *fakeSmartRepo
	// failOn makes the create of the subject named fail, once per entry.
	failOn map[string]bool
	// updates are the UpdateIncident calls: the creator only adds internal notes, and only once it raised a smart
	// incident; failUpdates makes each of them fail.
	updates     []domain.UpdateIncidentRequest
	failUpdates bool
	// recordedAtUpdate is how many groups the repo had recorded at each update.
	recordedAtUpdate []int
}

// notesOn returns the work notes added to incident id.
func (f *fakeSmartIncidents) notesOn(id string) []string {
	var notes []string
	for _, u := range f.updates {
		if u.ID == id && u.WorkNotes != nil {
			notes = append(notes, *u.WorkNotes)
		}
	}
	return notes
}

func (f *fakeSmartIncidents) CreateIncident(_ context.Context, req domain.CreateIncidentRequest) (domain.CreateIncidentResponse, error) {
	if f.failOn[req.Subject] {
		delete(f.failOn, req.Subject)
		return domain.CreateIncidentResponse{}, errors.New("entity store unavailable")
	}
	f.creates = append(f.creates, req)
	if f.repo != nil {
		f.plansAtCreate = append(f.plansAtCreate, len(f.repo.plans))
	}
	id := fmt.Sprintf("smart-inc-%d", len(f.creates))
	if req.CorrelationID != nil && f.repo != nil {
		f.repo.byTag[*req.CorrelationID] = id
	}
	var resp domain.CreateIncidentResponse
	resp.Incident.ID = id
	resp.Incident.Number = fmt.Sprintf("INC-S%d", len(f.creates))
	return resp, nil
}
func (f *fakeSmartIncidents) UpdateIncident(_ context.Context, req domain.UpdateIncidentRequest) (domain.UpdateIncidentResponse, error) {
	if f.failUpdates {
		return domain.UpdateIncidentResponse{}, errors.New("entity store unavailable")
	}
	f.updates = append(f.updates, req)
	if f.repo != nil {
		f.recordedAtUpdate = append(f.recordedAtUpdate, len(f.repo.recorded))
	}
	return domain.UpdateIncidentResponse{}, nil
}

func newTestSmartCreator(mode domain.SmartIncidentMode, repo *fakeSmartRepo, ai *fakeAnalyser, incidents *fakeSmartIncidents) *SmartIncidentCreator {
	w := NewSmartIncidentCreator(repo, ai, incidents, SmartIncidentCreatorConfig{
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
	if err := newTestSmartCreator(domain.SmartIncidentModeShadow, repo, &fakeAnalyser{}, &fakeSmartIncidents{}).AssignOnce(context.Background()); err != nil {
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

// The Default service collects alerts that name no service of their own, so its alerts are never one deployment:
// alerts the sources gave their fill-in service, and alerts whose service is the default incident service, are never
// grouped. Each keeps its own incident from the processor.
func TestAssignLeavesTheDefaultServiceOut(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.services["catch-all"] = "default-svc" // the service INCIDENT_DEFAULT_SERVICE_ID names
	repo.services["checkout-api"] = "svc-checkout"
	repo.unassigned = []domain.SmartAlert{
		smartAlert("m1", "managed_services", "production", "db", "critical", 0),     // OpenSearch, Datadog, ... fill-in
		smartAlert("m2", "managed_services", "production", "http", "major", 0),      // a second type of another system
		smartAlert("m3", "Managed Services", "Production", "cpu", "major", 0),       // Prometheus, GCP fill-in
		smartAlert("d1", "Catch-All", "prod", "db", "critical", 0),                  // named as the default service
		smartAlert("d2", "catch-all", "prod", "http", "major", 0),                   // ... a second type
		smartAlert("a1", "checkout-api", "prod", "db", "critical", 0),               // a known service: grouped
		smartAlert("a2", "unknown-api", "prod", "db", "critical", 10*time.Second),   // not in CMDB, still its own key
		smartAlert("a3", "unknown-api", "prod", "http", "major", 20*time.Second),    // ... grouped with a2
		smartAlert("m4", "managed_services", "production", "db", "ok", time.Minute), // a resolve of m1's type
	}
	if err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{}, &fakeSmartIncidents{}).AssignOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The query leaves them out before its batch limit, so they never take a batch slot; the check above stays as a
	// second guard.
	if want := (repository.SmartAlertExclusions{CatchAllServices: []string{"managed services"}, DefaultServiceID: "default-svc"}); !reflect.DeepEqual(repo.skip, want) {
		t.Errorf("UnassignedAlerts asked to skip %+v, want %+v", repo.skip, want)
	}
	for _, id := range []string{"m1", "m2", "m3", "m4", "d1", "d2"} {
		if w, ok := repo.assigned[id]; ok {
			t.Errorf("%s joined window %s, want it left out: its service is the Default service", id, w)
		}
	}
	for _, nw := range repo.created {
		if nw.GroupKey != "checkout-api|prod" && nw.GroupKey != "unknown-api|prod" {
			t.Errorf("window %q opened, want only checkout-api and unknown-api", nw.GroupKey)
		}
	}
	if len(repo.created) != 2 || repo.assigned["a1"] == "" || repo.assigned["a2"] == "" || repo.assigned["a2"] != repo.assigned["a3"] {
		t.Errorf("windows %+v, assignments %v: want checkout-api and unknown-api each in a window of their own", repo.created, repo.assigned)
	}
}

// A failed service lookup fails the pass, so it is tried again whole on the next poll rather than grouping a
// Default service alert it could not recognise.
func TestAssignStopsWhenTheServiceLookupFails(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.serviceErr = errors.New("database unreachable")
	repo.unassigned = []domain.SmartAlert{smartAlert("a1", "checkout-api", "prod", "db", "critical", 0)}
	if err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{}, &fakeSmartIncidents{}).AssignOnce(context.Background()); err == nil {
		t.Fatal("AssignOnce succeeded, want the lookup's error")
	}
	if len(repo.assigned) != 0 || len(repo.created) != 0 {
		t.Errorf("windows %+v, assignments %v: want nothing assigned", repo.created, repo.assigned)
	}
}

func TestAssignJoinsAnOpenWindowAndSkipsWhenAnotherReplicaHoldsTheLock(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.open = []domain.SmartWindow{{ID: "open-1", GroupKey: "checkout-api|prod", OpenedOn: sw0, ClosesOn: sw0.Add(2 * time.Minute), Fingerprints: map[string]bool{}}}
	repo.unassigned = []domain.SmartAlert{smartAlert("a1", "checkout-api", "prod", "db", "critical", time.Minute)}
	w := newTestSmartCreator(domain.SmartIncidentModeShadow, repo, &fakeAnalyser{}, &fakeSmartIncidents{})
	if err := w.AssignOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if repo.assigned["a1"] != "open-1" || len(repo.created) != 0 {
		t.Errorf("assigned %v created %v", repo.assigned, repo.created)
	}
	repo2 := newFakeSmartRepo()
	repo2.lockHeld = true
	repo2.unassigned = repo.unassigned
	if err := newTestSmartCreator(domain.SmartIncidentModeShadow, repo2, &fakeAnalyser{}, &fakeSmartIncidents{}).AssignOnce(context.Background()); err != nil {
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
	processed, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background())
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
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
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
	if _, err := newTestSmartCreator(domain.SmartIncidentModeShadow, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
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
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if res := repo.completed[0]; res.Outcome != domain.SmartOutcomeNoGroup || len(res.Incidents) != 0 {
		t.Errorf("result %+v", res)
	}
}

// --- W6-W8: analysis failures --------------------------------------------------

// assertLeftToTheDefaultFlow checks a window whose analysis is unavailable: it is closed NO_GROUP with analysis
// FALLBACK, no smart incident is raised, recorded or planned, and the incidents the processor raised are not touched.
func assertLeftToTheDefaultFlow(t *testing.T, repo *fakeSmartRepo, incidents *fakeSmartIncidents) {
	t.Helper()
	if len(repo.completed) != 1 {
		t.Fatalf("completed %+v, want the window closed once", repo.completed)
	}
	res := repo.completed[0]
	if res.Outcome != domain.SmartOutcomeNoGroup || res.AnalysisStatus != domain.SmartAnalysisFallback {
		t.Errorf("outcome %q analysis %q, want NO_GROUP and FALLBACK", res.Outcome, res.AnalysisStatus)
	}
	if len(res.Incidents) != 0 {
		t.Errorf("recorded %+v, want no smart incident", res.Incidents)
	}
	if len(repo.plans) != 0 {
		t.Errorf("plans %+v, want none stored, so no later claim raises one", repo.plans)
	}
	if len(incidents.creates) != 0 || len(incidents.updates) != 0 {
		t.Errorf("creates %+v updates %+v, want the default flow's incidents left alone", incidents.creates, incidents.updates)
	}
}

// A retryable failure (5xx, 429, timeout) is retried on every attempt but the last, raising nothing meanwhile; on
// the last the window is left to the default flow.
func TestAFailedAnalysisIsRetriedThenLeftToTheDefaultFlow(t *testing.T) {
	for _, mode := range []domain.SmartIncidentMode{domain.SmartIncidentModeOn, domain.SmartIncidentModeShadow} {
		t.Run(string(mode), func(t *testing.T) {
			repo := newFakeSmartRepo()
			repo.windowAll = threeTypes()
			incidents := &fakeSmartIncidents{repo: repo}
			ai := &fakeAnalyser{err: &smartincident.Error{Status: 502, Code: "model_call_failed"}}
			w := newTestSmartCreator(mode, repo, ai, incidents)
			for attempt := 1; attempt < 3; attempt++ {
				repo.due = dueWindow(attempt)
				if _, err := w.FlushOnce(context.Background()); err != nil {
					t.Fatal(err)
				}
				if len(repo.released) != attempt || len(repo.completed) != 0 || len(incidents.creates) != 0 {
					t.Fatalf("attempt %d: released %v completed %v creates %d, want retried and nothing raised",
						attempt, repo.released, repo.completed, len(incidents.creates))
				}
			}
			repo.due = dueWindow(3) // the last attempt
			if _, err := w.FlushOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			if ai.calls != 3 {
				t.Errorf("AI calls %d, want one per attempt", ai.calls)
			}
			assertLeftToTheDefaultFlow(t, repo, incidents)
		})
	}
}

// Every kind of failure the AI service can give, on the window's last attempt or at once for a refusal, leaves the
// window to the default flow; only a retryable failure before the last attempt is retried.
func TestEveryAnalysisFailureLeavesTheWindowToTheDefaultFlow(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		attempts int
	}{
		{"refused as invalid (400)", &smartincident.Error{Status: 400, Code: "invalid_request", Permanent: true}, 1},
		{"refused as unprocessable (422)", &smartincident.Error{Status: 422, Code: "invalid_output", Permanent: true}, 1},
		{"not configured", &smartincident.Error{Status: 503, Code: "not_configured", Permanent: true}, 1},
		{"rate limited (429) on the last attempt", &smartincident.Error{Status: 429, Code: "rate_limited"}, 3},
		{"model call failed (502) on the last attempt", &smartincident.Error{Status: 502, Code: "model_call_failed"}, 3},
		{"unreachable on the last attempt", errors.New("dial tcp: connection refused"), 3},
		{"timed out on the last attempt", context.DeadlineExceeded, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := newFakeSmartRepo()
			repo.due = dueWindow(c.attempts)
			repo.windowAll = threeTypes()
			incidents := &fakeSmartIncidents{repo: repo}
			ai := &fakeAnalyser{err: c.err}
			if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			if ai.calls != 1 {
				t.Errorf("AI calls %d, want 1", ai.calls)
			}
			if len(repo.released) != 0 {
				t.Errorf("released %v, want closed at once", repo.released)
			}
			assertLeftToTheDefaultFlow(t, repo, incidents)
		})
	}
}

// A refusal is never retried, even on the window's first attempt.
func TestARefusalIsNotRetried(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{repo: repo}
	ai := &fakeAnalyser{err: &smartincident.Error{Status: 422, Code: "invalid_output", Permanent: true}}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.released) != 0 {
		t.Errorf("released %v, want no retry of a refusal", repo.released)
	}
	assertLeftToTheDefaultFlow(t, repo, incidents)
}

// An analysis that succeeds after earlier failed attempts groups the window as usual: a failure leaves nothing
// behind that changes the next attempt.
func TestAnAnalysisThatSucceedsOnALaterAttemptGroupsAsUsual(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{repo: repo}
	ai := &fakeAnalyser{err: &smartincident.Error{Status: 503, Code: "model_call_failed"}}
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents)
	repo.due = dueWindow(1)
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.released) != 1 || len(repo.completed) != 0 || len(incidents.creates) != 0 {
		t.Fatalf("released %v completed %v creates %d, want retried and nothing raised", repo.released, repo.completed, len(incidents.creates))
	}
	ai.err = nil
	ai.res = smartincident.Result{Groups: []smartincident.Group{{Title: "Database outage", AlertIDs: []string{"a1", "a2"}}}}
	repo.due = dueWindow(2)
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.completed) != 1 {
		t.Fatalf("completed %+v", repo.completed)
	}
	res := repo.completed[0]
	if res.Outcome != domain.SmartOutcomeCreated || res.AnalysisStatus != domain.SmartAnalysisOK || len(res.Incidents) != 1 || !res.Incidents[0].AIGenerated {
		t.Errorf("result %+v, want one AI-generated smart incident", res)
	}
	if len(incidents.creates) != 1 {
		t.Errorf("creates %d, want 1", len(incidents.creates))
	}
}

// An analysis that answers with no group is a real answer (OK), not a failure: NO_GROUP with analysis OK, which a
// reader can tell apart from an unavailable analysis (FALLBACK).
func TestAnAnalysisWithNoGroupIsNotAFailure(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{repo: repo}
	ai := &fakeAnalyser{res: smartincident.Result{}}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	res := repo.completed[0]
	if res.Outcome != domain.SmartOutcomeNoGroup || res.AnalysisStatus != domain.SmartAnalysisOK || len(res.Incidents) != 0 || len(incidents.creates) != 0 {
		t.Errorf("result %+v creates %d, want NO_GROUP with analysis OK", res, len(incidents.creates))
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
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents)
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
		t.Error("a smart incident must not place calls while ALERT_SMART_INCIDENT_BY_CALL is off")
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

func TestOnCallsWhenConfigured(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{repo: repo}
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{{Title: "Database outage", AlertIDs: []string{"a1", "a2"}}}}}
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents)
	w.cfg.ByCall = true
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(incidents.creates) != 1 || incidents.creates[0].SuppressPaging {
		t.Errorf("creates %+v", incidents.creates)
	}
}

// --- W10: the analysis and the links on the incidents' Activities ---------------------------------------------------

func analysedGroup() smartincident.Result {
	return smartincident.Result{Groups: []smartincident.Group{{
		Title: "Database outage", Summary: "The database is down.\nStart with the pool.", Reasoning: "All three fired <together>.",
		AlertIDs: []string{"a1", "a2", "a3"},
		RootCauses: []smartincident.RootCause{
			{Rank: 1, Description: "Connection pool exhausted", ConfidenceScore: 85, Evidence: []string{"a1"}},
			{Rank: 2, Description: "5xx from the pool", ConfidenceScore: 60, Evidence: []string{"a2", "a1"}},
		},
	}}}
}

// The analysis goes on the smart incident as a second internal note, after the creation note: summary, reasoning and
// the ranked root causes with their confidence and evidence alerts, marked AI-generated, the model's text escaped.
func TestOnAddsTheAnalysisAsASecondInternalNote(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{repo: repo}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{res: analysedGroup()}, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	notes := incidents.notesOn("smart-inc-1")
	if len(notes) != 1 {
		t.Fatalf("notes on the smart incident %q, want the analysis once (the creation note is on the create)", notes)
	}
	note := notes[0]
	for _, want := range []string{
		"AI-generated", "verify before acting",
		"The database is down.<br>Start with the pool.",
		"All three fired &lt;together&gt;.",
		"1. Connection pool exhausted (confidence 85%)", "Evidence: ALTa1",
		"2. 5xx from the pool (confidence 60%)", "Evidence: ALTa2, ALTa1",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("analysis note lacks %q: %s", want, note)
		}
	}
	if strings.Contains(note, "<together>") {
		t.Errorf("the model's text must be escaped: %s", note)
	}
	if strings.Contains(*incidents.creates[0].WorkNotes, "The database is down") {
		t.Error("the creation note still carries only the alerts, not the model's text")
	}
}

// withoutIncident is alerts with the one named not linked to an incident yet.
func withoutIncident(alerts []domain.SmartAlert, id string) []domain.SmartAlert {
	for i := range alerts {
		if alerts[i].ID == id {
			alerts[i].IncidentID, alerts[i].IncidentNumber = "", ""
		}
	}
	return alerts
}

// recordedIncident is the incident the window's record keeps for an alert: resolving the smart incident resolves the
// incidents recorded there.
func recordedIncident(t *testing.T, repo *fakeSmartRepo, alertID string) string {
	t.Helper()
	if len(repo.completed) != 1 || len(repo.completed[0].Incidents) != 1 {
		t.Fatalf("completed %+v, want one window with one smart incident", repo.completed)
	}
	for _, m := range repo.completed[0].Incidents[0].Members {
		if m.AlertID == alertID {
			return m.IncidentID
		}
	}
	t.Fatalf("alert %s is not in the record", alertID)
	return ""
}

// An alert the processor linked to its incident only while the analysis ran is not missed: the creation note lists that
// incident, it gets its member note, and it is recorded, so the note's promise that it resolves with this one holds.
func TestOnNotesAnIncidentLinkedDuringTheAnalysis(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = withoutIncident(threeTypes(), "a2")
	incidents := &fakeSmartIncidents{repo: repo}
	ai := &fakeAnalyser{res: analysedGroup(), during: func() { repo.windowAll = threeTypes() }}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(incidents.creates) != 1 {
		t.Fatalf("creates %d, want 1", len(incidents.creates))
	}
	if notes := incidents.notesOn("inc-a2"); len(notes) != 1 {
		t.Errorf("notes on the incident linked during the analysis %q, want one", notes)
	}
	if note := *incidents.creates[0].WorkNotes; !strings.Contains(note, "INC-a2") {
		t.Errorf("the creation note lacks the incident linked during the analysis: %s", note)
	}
	if got := recordedIncident(t, repo, "a2"); got != "inc-a2" {
		t.Errorf("recorded incident of a2 %q, want inc-a2: resolving the smart incident would leave it open", got)
	}
}

// A retry raises the stored grouping, with the incidents its alerts have by then: one linked between the attempts is
// recorded and noted too.
func TestARetryRecordsAnIncidentLinkedSinceThePlanWasStored(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = withoutIncident(threeTypes(), "a2")
	incidents := &fakeSmartIncidents{repo: repo, failOn: map[string]bool{"Database outage": true}}
	ai := &fakeAnalyser{res: analysedGroup()}
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents)
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.released) != 1 || len(repo.completed) != 0 {
		t.Fatalf("released %v, completed %+v; want the failed create retried", repo.released, repo.completed)
	}
	repo.windowAll = threeTypes()
	repo.due = dueWindow(2)
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ai.calls != 1 {
		t.Errorf("analysis calls %d, want 1: the retry uses the stored grouping", ai.calls)
	}
	if got := recordedIncident(t, repo, "a2"); got != "inc-a2" {
		t.Errorf("recorded incident of a2 %q, want inc-a2", got)
	}
	if notes := incidents.notesOn("inc-a2"); len(notes) != 1 {
		t.Errorf("notes on inc-a2 %q, want one", notes)
	}
}

func dbAndDiskGroups() smartincident.Result {
	return smartincident.Result{Groups: []smartincident.Group{
		{Title: "Database outage", Summary: "The database is down.", AlertIDs: []string{"a1", "a2"}},
		{Title: "Disk full", Summary: "The disk is full.", AlertIDs: []string{"a3", "a4"}},
	}}
}

// A member note says that resolving the smart incident resolves its incident, and the recorded members are what makes
// that so: each group is recorded before its notes, not when the window closes, which a later group's failed create
// puts off to a retry.
func TestOnRecordsEachGroupBeforeItsNotes(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = fourTypes()
	incidents := &fakeSmartIncidents{repo: repo, failOn: map[string]bool{"Disk full": true}}
	ai := &fakeAnalyser{res: dbAndDiskGroups()}
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents)
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.released) != 1 || len(repo.completed) != 0 {
		t.Fatalf("released %v, completed %+v; want the window kept for a retry", repo.released, repo.completed)
	}
	if len(incidents.notesOn("inc-a1")) != 1 || len(incidents.notesOn("inc-a2")) != 1 {
		t.Fatalf("updates %+v, want the first group's member notes", incidents.updates)
	}
	for i, n := range incidents.recordedAtUpdate {
		if n != 1 {
			t.Errorf("note %d on %s: %d groups recorded, want its own already", i, incidents.updates[i].ID, n)
		}
	}
	if len(repo.recorded) != 1 {
		t.Fatalf("recorded %+v, want the first group", repo.recorded)
	}
	res := repo.recorded[0]
	if res.WindowID != "win-1" || res.Mode != domain.SmartIncidentModeOn || res.AnalysisStatus != domain.SmartAnalysisOK || len(res.Incidents) != 1 {
		t.Fatalf("recorded %+v", res)
	}
	rec := res.Incidents[0]
	if rec.IncidentID != "smart-inc-1" || len(rec.Members) != 2 || rec.Members[0].IncidentID != "inc-a1" || rec.Members[1].IncidentID != "inc-a2" {
		t.Errorf("recorded group %+v, want smart-inc-1 with inc-a1 and inc-a2", rec)
	}

	// The retry finds the first by its tag, records it again (a crash may have come before the first record) and adds
	// no second note; the second group is raised, recorded and noted.
	repo.due = dueWindow(2)
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.recorded) != 3 || repo.recorded[1].Incidents[0].IncidentID != "smart-inc-1" || repo.recorded[2].Incidents[0].IncidentID != "smart-inc-2" {
		t.Errorf("recorded %+v, want both groups on the retry", repo.recorded)
	}
	if len(incidents.notesOn("inc-a1")) != 1 || len(incidents.notesOn("inc-a3")) != 1 {
		t.Errorf("updates %+v, want one note per member incident", incidents.updates)
	}
	if len(repo.completed) != 1 || len(repo.completed[0].Incidents) != 2 {
		t.Errorf("completed %+v, want the window with both groups", repo.completed)
	}
}

// A group that could not be recorded gets no member notes, since their promise would not hold yet; its analysis note is
// still added and the window still closes, which records it.
func TestOnAddsNoMemberNotesForAGroupItCouldNotRecord(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	repo.recordErr = errors.New("connection reset")
	incidents := &fakeSmartIncidents{repo: repo}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{res: analysedGroup()}, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(incidents.updates) != 1 || len(incidents.notesOn("smart-inc-1")) != 1 {
		t.Errorf("updates %+v, want the analysis note alone", incidents.updates)
	}
	if len(repo.completed) != 1 || repo.completed[0].Outcome != domain.SmartOutcomeCreated {
		t.Errorf("completed %+v, want CREATED", repo.completed)
	}
}

// A window whose claim another worker took over is that worker's: whichever write finds out, the work stops there with
// no error, and nothing is released or closed.
func TestOnStopsWhenItsClaimWasTakenOver(t *testing.T) {
	for _, tc := range []struct {
		lostAt  string
		creates int
		notes   []string // the incidents noted
	}{
		{lostAt: "plan"},
		{lostAt: "record", creates: 1, notes: []string{"smart-inc-1"}}, // the analysis note: no other run writes it
		{lostAt: "complete", creates: 2, notes: []string{"smart-inc-1", "inc-a1", "inc-a2", "smart-inc-2", "inc-a3", "inc-a4"}},
	} {
		t.Run(tc.lostAt, func(t *testing.T) {
			repo := newFakeSmartRepo()
			repo.due, repo.windowAll, repo.lostAt = dueWindow(1), fourTypes(), tc.lostAt
			incidents := &fakeSmartIncidents{repo: repo}
			claimed, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{res: dbAndDiskGroups()}, incidents).FlushOnce(context.Background())
			if err != nil || !claimed {
				t.Fatalf("flush = %v, %v; want a quiet stop", claimed, err)
			}
			var noted []string
			for _, u := range incidents.updates {
				noted = append(noted, u.ID)
			}
			if len(incidents.creates) != tc.creates || !slices.Equal(noted, tc.notes) {
				t.Errorf("%d creates, notes on %v; want %d, %v", len(incidents.creates), noted, tc.creates, tc.notes)
			}
			if len(repo.released) != 0 || len(repo.completed) != 0 {
				t.Errorf("released %v, completed %+v; want neither", repo.released, repo.completed)
			}
		})
	}
	t.Run("release", func(t *testing.T) {
		repo := newFakeSmartRepo()
		repo.due, repo.windowAll, repo.lostAt = dueWindow(1), fourTypes(), "release"
		ai := &fakeAnalyser{err: errors.New("connection refused")}
		if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{repo: repo}).FlushOnce(context.Background()); err != nil {
			t.Errorf("flush: %v, want a quiet stop", err)
		}
	})
	t.Run("interrupt", func(t *testing.T) {
		repo := newFakeSmartRepo()
		repo.due, repo.windowAll, repo.lostAt = dueWindow(1), fourTypes(), "interrupt"
		ctx, cancel := context.WithCancel(context.Background())
		ai := &fakeAnalyser{err: context.Canceled, during: cancel}
		_, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{repo: repo}).FlushOnce(ctx)
		if !errors.Is(err, errSmartInterrupted) || errors.Is(err, repository.ErrSmartWindowClaimLost) {
			t.Errorf("flush: %v, want the interruption alone", err)
		}
	})
}

// Every write names the claim it was made under, so the repository can refuse one that was taken over.
func TestOnWritesUnderItsClaim(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due, repo.windowAll = dueWindow(1), threeTypes()
	repo.due.ClaimedUntil = sw0.Add(15 * time.Minute)
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{res: analysedGroup()}, &fakeSmartIncidents{repo: repo}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.recorded) != 1 || len(repo.completed) != 1 {
		t.Fatalf("recorded %d, completed %d; want 1, 1", len(repo.recorded), len(repo.completed))
	}
	for _, res := range []domain.SmartWindowResult{repo.recorded[0], repo.completed[0]} {
		if !res.ClaimedUntil.Equal(sw0.Add(15 * time.Minute)) {
			t.Errorf("written under claim %v, want the window's", res.ClaimedUntil)
		}
	}
}

// A smart incident someone resolved before its members were recorded resolved none of them, so their incidents get no
// note saying that it does.
func TestOnAddsNoMemberNotesWhenTheSmartIncidentAlreadyEnded(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due, repo.windowAll, repo.ended = dueWindow(1), threeTypes(), true
	incidents := &fakeSmartIncidents{repo: repo}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{res: analysedGroup()}, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(incidents.updates) != 1 || len(incidents.notesOn("smart-inc-1")) != 1 {
		t.Errorf("updates %+v, want the analysis note alone", incidents.updates)
	}
	if len(repo.completed) != 1 || repo.completed[0].Outcome != domain.SmartOutcomeCreated {
		t.Errorf("completed %+v, want CREATED", repo.completed)
	}
}

// An alert of a grouped type that joined the window after the plan was stored is not one of the group's members, so a
// retry neither names it nor notes its incident: resolving the smart incident would not resolve it.
func TestARetryLeavesOutAnAlertItsPlanDoesNotHave(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due, repo.windowAll = dueWindow(1), fourTypes()
	incidents := &fakeSmartIncidents{repo: repo, failOn: map[string]bool{"Database outage": true}}
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{res: dbAndDiskGroups()}, incidents)
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.released) != 1 || len(incidents.creates) != 0 {
		t.Fatalf("released %v, %d creates; want a retry before anything was raised", repo.released, len(incidents.creates))
	}
	late := repo.windowAll[0]
	late.ID, late.Number, late.IncidentID, late.IncidentNumber = "late", "ALT-late", "inc-late", "INC-late"
	late.ReceivedOn = late.ReceivedOn.Add(time.Minute)
	repo.windowAll = append(repo.windowAll, late)
	repo.due = dueWindow(2)
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(incidents.creates) != 2 || len(incidents.notesOn("inc-a1")) != 1 {
		t.Fatalf("%d creates, updates %+v; want both groups raised and noted", len(incidents.creates), incidents.updates)
	}
	if n := incidents.notesOn("inc-late"); len(n) != 0 {
		t.Errorf("the late alert's incident was noted: %q", n)
	}
	if n := incidents.creates[0].WorkNotes; n == nil || strings.Contains(*n, "late") {
		t.Errorf("creation note %v, want one that leaves the late alert out", n)
	}
}

// Reading the incidents again is best effort: when it fails, the smart incident is still raised, with the notes for the
// incidents known before the analysis.
func TestOnRaisesWhenTheIncidentsCannotBeReadAgain(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{repo: repo}
	ai := &fakeAnalyser{res: analysedGroup(), during: func() { repo.alertsErr = errors.New("connection reset") }}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(incidents.creates) != 1 || len(repo.completed) != 1 || repo.completed[0].Outcome != domain.SmartOutcomeCreated {
		t.Fatalf("creates %d, completed %+v; want the smart incident raised", len(incidents.creates), repo.completed)
	}
	if notes := incidents.notesOn("inc-a2"); len(notes) != 1 {
		t.Errorf("notes on a member incident %q, want one", notes)
	}
}

// Each alert's own incident gets one internal note naming the smart incident, so its Activities tab shows the link.
// An incident two alerts share is noted once.
func TestOnNotesEachAlertsIncidentWithItsSmartIncident(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	alerts := threeTypes()
	alerts[1].IncidentID, alerts[1].IncidentNumber = "inc-a1", "INC-a1" // a1b was attached to a1's incident
	repo.windowAll = alerts
	incidents := &fakeSmartIncidents{repo: repo}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{res: analysedGroup()}, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"inc-a1", "inc-a2", "inc-a3"} {
		notes := incidents.notesOn(id)
		if len(notes) != 1 {
			t.Fatalf("notes on %s %q, want one", id, notes)
		}
		for _, want := range []string{"smart incident INC-S1", "Database outage", "AI-generated", "Resolving INC-S1 resolves this incident"} {
			if !strings.Contains(notes[0], want) {
				t.Errorf("note on %s lacks %q: %s", id, want, notes[0])
			}
		}
	}
	if len(incidents.updates) != 4 {
		t.Errorf("updates %d, want the analysis note and three alert incident notes", len(incidents.updates))
	}
	if res := repo.completed[0]; res.Outcome != domain.SmartOutcomeCreated {
		t.Errorf("result %+v", res)
	}
}

// A run that finds the smart incident by its tag (an earlier run raised it and its completion was lost) adds no note
// again: the notes are written only by the run that raised it.
func TestARetryThatFindsTheSmartIncidentAddsNoNotesAgain(t *testing.T) {
	repo := newFakeSmartRepo()
	incidents := &fakeSmartIncidents{repo: repo}
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{res: analysedGroup()}, incidents)
	for range 2 {
		repo.due = dueWindow(1)
		repo.windowAll = threeTypes()
		if _, err := w.FlushOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(incidents.creates) != 1 || len(incidents.updates) != 5 {
		t.Errorf("creates %d updates %d, want one create and its five notes (analysis + four alert incidents) once",
			len(incidents.creates), len(incidents.updates))
	}
}

// A note that cannot be added is logged and skipped: the smart incident exists, so the window still closes CREATED and
// is not tried again (which would find it by its tag and never raise it twice).
func TestANoteThatFailsNeitherFailsNorRetriesTheWindow(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{repo: repo, failUpdates: true}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{res: analysedGroup()}, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.released) != 0 || len(repo.completed) != 1 || repo.completed[0].Outcome != domain.SmartOutcomeCreated {
		t.Errorf("released %v completed %+v, want CREATED and no retry", repo.released, repo.completed)
	}
}

// A group the analysis did not group (leftover) has no analysis to note, and its alert incidents' notes do not claim an
// AI grouping.
func TestALeftoverGroupGetsNoAnalysisNoteAndNoAIClaim(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = fourTypes()
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{
		{Title: "Alerts the analysis did not group", AlertIDs: []string{"a3", "a4"}, Leftover: true},
	}}}
	incidents := &fakeSmartIncidents{repo: repo}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if notes := incidents.notesOn("smart-inc-1"); len(notes) != 0 {
		t.Errorf("notes on the smart incident %q, want none: there is no analysis", notes)
	}
	notes := incidents.notesOn("inc-a3")
	if len(notes) != 1 || strings.Contains(notes[0], "AI-generated") || !strings.Contains(notes[0], "without an AI analysis") {
		t.Errorf("alert incident notes %q", notes)
	}
}

// Shadow raises nothing, so it notes nothing.
func TestShadowAddsNoNotes(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{repo: repo}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeShadow, repo, &fakeAnalyser{res: analysedGroup()}, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(incidents.updates) != 0 {
		t.Errorf("updates %+v, want none in shadow", incidents.updates)
	}
}

// --- Scenarios from the RIA requirements (Smart Incident Requirements: RIA to CSM) ---------------------------------

func fourTypes() []domain.SmartAlert {
	return []domain.SmartAlert{
		smartAlert("a1", "checkout-api", "prod", "db", "critical", 0),
		smartAlert("a2", "checkout-api", "prod", "http", "major", 10*time.Second),
		smartAlert("a3", "checkout-api", "prod", "disk", "warning", 20*time.Second),
		smartAlert("a4", "checkout-api", "prod", "mem", "minor", 30*time.Second),
	}
}

// G1 (NFR 2): a window with more alert types than the AI service takes is left to the default flow without calling
// it, never retried.
func TestTooManyAlertTypesAreLeftToTheDefaultFlowWithoutAnAnalysis(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	for i := range smartIncidentMaxTypes + 1 {
		repo.windowAll = append(repo.windowAll, smartAlert(fmt.Sprintf("m%02d", i), "checkout-api", "prod", fmt.Sprintf("metric-%02d", i), "major", time.Duration(i)*time.Second))
	}
	ai := &fakeAnalyser{}
	incidents := &fakeSmartIncidents{repo: repo}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ai.calls != 0 {
		t.Errorf("called the AI service %d times for %d types, want none", ai.calls, smartIncidentMaxTypes+1)
	}
	if len(repo.released) != 0 {
		t.Errorf("released %v: a window too large is closed at once, never retried", repo.released)
	}
	assertLeftToTheDefaultFlow(t, repo, incidents)
}

// Exactly smartIncidentMaxTypes alert types is still analysed: the limit is "more than".
func TestTheLargestWindowTheAIServiceTakesIsStillAnalysed(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	for i := range smartIncidentMaxTypes {
		repo.windowAll = append(repo.windowAll, smartAlert(fmt.Sprintf("m%02d", i), "checkout-api", "prod", fmt.Sprintf("metric-%02d", i), "major", time.Duration(i)*time.Second))
	}
	ai := &fakeAnalyser{}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{repo: repo}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ai.calls != 1 || repo.completed[0].AnalysisStatus != domain.SmartAnalysisOK {
		t.Errorf("calls %d completed %+v, want one analysis", ai.calls, repo.completed)
	}
}

// G2 (BR 3): the group of alerts the model placed nowhere gets its own title and is not marked AI-generated.
func TestLeftoverGroupIsNamedAndNotMarkedAI(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = fourTypes()
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{
		{Title: "Database outage", AlertIDs: []string{"a1", "a2"}},
		{Title: "Alerts the analysis did not group", AlertIDs: []string{"a3", "a4"}, Leftover: true},
	}}}
	incidents := &fakeSmartIncidents{}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	recs := repo.completed[0].Incidents
	if len(recs) != 2 {
		t.Fatalf("records %+v", recs)
	}
	if !recs[0].AIGenerated || recs[0].Leftover {
		t.Errorf("the analysed group %+v must be AI-generated", recs[0])
	}
	left := recs[1]
	if left.AIGenerated || !left.Leftover || left.Title != "checkout-api prod: 2 alerts not grouped by the analysis" {
		t.Errorf("leftover record %+v", left)
	}
	if len(incidents.creates) != 2 || incidents.creates[1].Subject != left.Title {
		t.Fatalf("creates %+v", incidents.creates)
	}
	if note := *incidents.creates[1].WorkNotes; strings.Contains(note, "AI-generated") || !strings.Contains(note, "without an AI analysis") {
		t.Errorf("leftover work note must not claim an AI grouping: %s", note)
	}
}

// G3 (BR 1): ids the model made up are dropped; a group left with fewer than two alert types raises nothing.
func TestGroupsAreBuiltOnlyFromTheWindowsOwnAlertTypes(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = threeTypes()
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{
		{Title: "Made up", AlertIDs: []string{"a3", "not-an-alert"}},
		{Title: "Real", AlertIDs: []string{"a1", "ghost", "a2"}},
	}}}
	incidents := &fakeSmartIncidents{}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	recs := repo.completed[0].Incidents
	if len(recs) != 1 || recs[0].Title != "Real" || recs[0].GroupIndex != 0 {
		t.Fatalf("records %+v, want only the group with two real types", recs)
	}
	var ids []string
	for _, m := range recs[0].Members {
		ids = append(ids, m.AlertID)
	}
	if got := strings.Join(ids, ","); got != "a1,a1b,a2" {
		t.Errorf("members %s", got)
	}
	if len(incidents.creates) != 1 {
		t.Errorf("created %d incidents, want 1", len(incidents.creates))
	}
}

// G4 (NFR 2): a failed create releases the window for a retry a minute later and records nothing; the next run finds
// the incident already made by its tag and creates only the missing one.
func TestAFailedCreateIsRetriedWithoutADuplicate(t *testing.T) {
	repo := newFakeSmartRepo()
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{
		{Title: "First", AlertIDs: []string{"a1", "a2"}},
		{Title: "Second", AlertIDs: []string{"a3", "a4"}},
	}}}
	incidents := &fakeSmartIncidents{repo: repo, failOn: map[string]bool{"Second": true}}
	w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents)

	repo.due = dueWindow(1)
	repo.windowAll = fourTypes()
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.completed) != 0 || len(repo.released) != 1 {
		t.Fatalf("completed %v released %v: a failed create must leave the window open", repo.completed, repo.released)
	}
	if want := sw0.Add(11 * time.Minute); !repo.releasedAt[0].Equal(want) {
		t.Errorf("retry at %v, want %v (a minute later)", repo.releasedAt[0], want)
	}
	if !strings.Contains(repo.finalError, "create smart incident") {
		t.Errorf("last error %q", repo.finalError)
	}

	// The model would now group differently; the retry raises the stored groups and does not ask it.
	ai.res = smartincident.Result{Groups: []smartincident.Group{{Title: "Other", AlertIDs: []string{"a1", "a3"}}}}
	repo.due = dueWindow(2)
	repo.windowAll = fourTypes()
	if _, err := w.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ai.calls != 1 {
		t.Errorf("the model was asked %d times, want once: a retry raises the stored groups", ai.calls)
	}
	if len(incidents.plansAtCreate) == 0 || incidents.plansAtCreate[0] != 1 {
		t.Errorf("plans held at the first create %v, want the plan stored before it", incidents.plansAtCreate)
	}
	if len(incidents.creates) != 2 || incidents.creates[0].Subject != "First" || incidents.creates[1].Subject != "Second" {
		t.Fatalf("creates %+v, want First once and Second once", incidents.creates)
	}
	if *incidents.creates[1].CorrelationID != "[smart:win-1:1]" {
		t.Errorf("second tag %s", *incidents.creates[1].CorrelationID)
	}
	recs := repo.completed[0].Incidents
	if len(recs) != 2 || recs[0].IncidentID != "smart-inc-1" || recs[1].IncidentID != "smart-inc-2" {
		t.Errorf("records %+v", recs)
	}
}

// G5 (NFR 2): a failure a retry can fix waits one minute per attempt made.
func TestRetryWaitGrowsWithTheAttempt(t *testing.T) {
	for _, attempts := range []int{1, 2} {
		repo := newFakeSmartRepo()
		repo.due = dueWindow(attempts)
		repo.windowAll = threeTypes()
		ai := &fakeAnalyser{err: &smartincident.Error{Status: 502, Code: "model_call_failed"}}
		if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		want := sw0.Add(10*time.Minute + time.Duration(attempts)*time.Minute)
		if len(repo.releasedAt) != 1 || !repo.releasedAt[0].Equal(want) {
			t.Errorf("attempt %d: retry at %v, want %v", attempts, repo.releasedAt, want)
		}
	}
}

// G6 (BR 2): the incident's impact and urgency are its worst firing alert's, and a security alert makes it SECURITY.
func TestSeverityAndCategoryComeFromTheMembersNotTheModel(t *testing.T) {
	cases := []struct {
		name            string
		alerts          []domain.SmartAlert
		impact, urgency string
		category        string
	}{
		{"minor and warning", []domain.SmartAlert{
			smartAlert("a1", "checkout-api", "prod", "db", "warning", 0),
			smartAlert("a2", "checkout-api", "prod", "http", "minor", time.Second),
		}, "MEDIUM", "MEDIUM", "SERVICE_INTERRUPTION"},
		{"a security alert", func() []domain.SmartAlert {
			sec := smartAlert("a2", "checkout-api", "prod", "login", "major", time.Second)
			sec.Category = "Security"
			return []domain.SmartAlert{smartAlert("a1", "checkout-api", "prod", "db", "warning", 0), sec}
		}(), "MEDIUM", "HIGH", "SECURITY"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeSmartRepo()
			repo.due = dueWindow(1)
			repo.windowAll = tc.alerts
			ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{{Title: "Group", AlertIDs: []string{"a1", "a2"}}}}}
			incidents := &fakeSmartIncidents{}
			if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			req := incidents.creates[0]
			if string(req.Impact) != tc.impact || string(req.Urgency) != tc.urgency || string(req.Category) != tc.category {
				t.Errorf("impact %s urgency %s category %s, want %s %s %s", req.Impact, req.Urgency, req.Category, tc.impact, tc.urgency, tc.category)
			}
		})
	}
}

// G7 (Task 1): a service the catalogue does not know falls back to the default service, and the environment is cut to
// the incident column's 40 characters.
func TestUnknownServiceUsesTheDefaultAndLongEnvironmentIsCut(t *testing.T) {
	repo := newFakeSmartRepo()
	win := dueWindow(1)
	win.Service = "unknown-svc"
	win.Environment = strings.Repeat("é", 45)
	repo.due = win
	repo.windowAll = threeTypes()
	incidents := &fakeSmartIncidents{}
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{{Title: "Group", AlertIDs: []string{"a1", "a2"}}}}}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	req := incidents.creates[0]
	if req.ServiceID != "default-svc" {
		t.Errorf("service %s, want the default service", req.ServiceID)
	}
	if req.Environment == nil || len([]rune(*req.Environment)) != smartIncidentEnvironmentRunes {
		t.Errorf("environment %v, want %d characters", req.Environment, smartIncidentEnvironmentRunes)
	}
}

// G8 (BR 3) and G12 (kill switch): with the analysis unavailable no smart incident is raised in either mode; every
// alert keeps the incident the processor gave it.
func TestAnUnavailableAnalysisRaisesNothingInOnOrShadow(t *testing.T) {
	for _, mode := range []domain.SmartIncidentMode{domain.SmartIncidentModeOn, domain.SmartIncidentModeShadow} {
		t.Run(string(mode), func(t *testing.T) {
			repo := newFakeSmartRepo()
			repo.due = dueWindow(1)
			repo.windowAll = fourTypes()
			incidents := &fakeSmartIncidents{repo: repo}
			ai := &fakeAnalyser{err: &smartincident.Error{Status: 503, Code: "not_configured", Permanent: true}}
			if _, err := newTestSmartCreator(mode, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			assertLeftToTheDefaultFlow(t, repo, incidents)
		})
	}
}

// A window the AI grouped only partly still records the leftover group as not AI-generated, with the note that says
// so: that note is for leftovers now, no longer for a whole window.
func TestALeftoverGroupsNoteSaysNoAIGroupedIt(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = fourTypes()
	incidents := &fakeSmartIncidents{repo: repo}
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{
		{Title: "Alerts the analysis did not group", AlertIDs: []string{"a3", "a4"}, Leftover: true},
	}}}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(incidents.creates) != 1 {
		t.Fatalf("creates %d, want the leftover group", len(incidents.creates))
	}
	note := *incidents.creates[0].WorkNotes
	if strings.Contains(note, "AI-generated") || !strings.Contains(note, "without an AI analysis") {
		t.Errorf("leftover note %s", note)
	}
}

// G9 (NFR 1): alert text in the work note is escaped, so an alert cannot inject markup into the incident.
func TestWorkNoteEscapesAlertText(t *testing.T) {
	repo := newFakeSmartRepo()
	win := dueWindow(1)
	win.Service = `<img src=x onerror=alert(1)>`
	repo.due = win
	evil := smartAlert("a1", "checkout-api", "prod", "<script>steal()</script>", "critical", 0)
	evil.Number = `ALT<b>1</b>`
	evil.IncidentNumber = `INC<i>9</i>`
	repo.windowAll = []domain.SmartAlert{evil, smartAlert("a2", "checkout-api", "prod", "http", "major", time.Second)}
	incidents := &fakeSmartIncidents{}
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{{Title: "Group", AlertIDs: []string{"a1", "a2"}}}}}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, ai, incidents).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	note := *incidents.creates[0].WorkNotes
	for _, raw := range []string{"<script>", "<img", "<b>", "<i>"} {
		if strings.Contains(note, raw) {
			t.Errorf("work note carries unescaped %q: %s", raw, note)
		}
	}
	for _, escaped := range []string{"&lt;script&gt;", "&lt;img", "ALT&lt;b&gt;1", "INC&lt;i&gt;9"} {
		if !strings.Contains(note, escaped) {
			t.Errorf("work note lacks %q: %s", escaped, note)
		}
	}
}

// G10 (BR 4, partly): a new window names the deployment's previous window only when that one ended within one window
// length; an older one is a new problem.
func TestNewWindowLinksOnlyARecentPreviousWindow(t *testing.T) {
	cases := []struct {
		name     string
		ended    time.Duration // before the alert
		wantLink bool
	}{
		{"ended a minute before", time.Minute, true},
		{"ended exactly one window before", 2 * time.Minute, true},
		{"ended ten minutes before", 10 * time.Minute, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeSmartRepo()
			at := 5 * time.Minute
			closes := sw0.Add(at - tc.ended)
			repo.open = []domain.SmartWindow{{ID: "old", GroupKey: "checkout-api|prod", OpenedOn: closes.Add(-2 * time.Minute), ClosesOn: closes, Closed: true}}
			repo.unassigned = []domain.SmartAlert{smartAlert("a1", "checkout-api", "prod", "db", "critical", at)}
			if err := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{}, &fakeSmartIncidents{}).AssignOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(repo.created) != 1 {
				t.Fatalf("windows %+v", repo.created)
			}
			if got := repo.created[0].PreviousWindowID == "old"; got != tc.wantLink {
				t.Errorf("previous window %q, want linked %v", repo.created[0].PreviousWindowID, tc.wantLink)
			}
		})
	}
}

// G11 (BR 5): an alert type's last alert decides its state: fired, recovered and fired again is still firing.
func TestAFlappingAlertTypeIsFiring(t *testing.T) {
	repo := newFakeSmartRepo()
	repo.due = dueWindow(1)
	repo.windowAll = []domain.SmartAlert{
		smartAlert("a1", "checkout-api", "prod", "db", "critical", 0),
		smartAlert("r1", "checkout-api", "prod", "db", "ok", 20*time.Second),
		smartAlert("a1c", "checkout-api", "prod", "db", "critical", 40*time.Second),
		smartAlert("a2", "checkout-api", "prod", "http", "major", 50*time.Second),
	}
	ai := &fakeAnalyser{res: smartincident.Result{Groups: []smartincident.Group{{Title: "G", AlertIDs: []string{"a1", "a2"}}}}}
	if _, err := newTestSmartCreator(domain.SmartIncidentModeShadow, repo, ai, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ai.calls != 1 {
		t.Fatalf("calls %d: two firing types need an analysis", ai.calls)
	}
	db := ai.got.Alerts[0]
	if db.ID != "a1" || db.State != "firing" || db.FireCount != 2 || !db.LastReceivedOn.Equal(sw0.Add(40*time.Second)) {
		t.Errorf("db type %+v", db)
	}
	// And recovered last: the type is resolving and, with no other firing type, the window auto-resolves.
	repo2 := newFakeSmartRepo()
	repo2.due = dueWindow(1)
	repo2.windowAll = repo.windowAll[:2]
	if _, err := newTestSmartCreator(domain.SmartIncidentModeOn, repo2, &fakeAnalyser{}, &fakeSmartIncidents{}).FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if repo2.completed[0].Outcome != domain.SmartOutcomeAutoResolved {
		t.Errorf("outcome %s, want AUTO_RESOLVED", repo2.completed[0].Outcome)
	}
}

// G13 (NFR 2): one tick closes at most 10 windows (a backlog cannot starve the alert assignment), and stops when none
// is due.
func TestRunClosesABoundedNumberOfWindowsPerTick(t *testing.T) {
	for _, tc := range []struct{ queued, want int }{{12, 10}, {3, 3}} {
		repo := newFakeSmartRepo()
		for i := range tc.queued {
			win := *dueWindow(1)
			win.ID = fmt.Sprintf("win-%d", i)
			repo.dueQueue = append(repo.dueQueue, win)
		}
		w := newTestSmartCreator(domain.SmartIncidentModeOn, repo, &fakeAnalyser{}, &fakeSmartIncidents{})
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // one tick, then Run returns
		w.Run(ctx)
		if len(repo.completed) != tc.want || len(repo.dueQueue) != tc.queued-tc.want {
			t.Errorf("queued %d: closed %d, left %d; want %d closed", tc.queued, len(repo.completed), len(repo.dueQueue), tc.want)
		}
	}
}
