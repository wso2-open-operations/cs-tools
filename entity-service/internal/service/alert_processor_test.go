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
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	testAlertFingerprint    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testAlertDefaultService = "00000000-0000-4000-8000-000000000001"
	testAlertCaller         = "00000000-0000-4000-8000-000000000002"
	testOpenIncident        = "00000000-0000-4000-8000-0000000000aa"
)

var testAlertReceivedOn = time.Date(2026, 11, 25, 8, 0, 0, 123_000_000, time.UTC)

// fakeProcessorRepo records what the processor asks of the database.
type fakeProcessorRepo struct {
	mu sync.Mutex
	// openByPrefix is the open incident each tag prefix finds.
	openByPrefix map[string]string
	// byCorrelation is the incident each exact correlation id finds.
	byCorrelation map[string]string
	services      map[string]string
	serviceReads  int
	lockedFP      []string
	lastPrefixAge time.Duration
	outcomes      map[string]domain.AlertProcessorOutcome
	failures      []recordedFailure
	claimLost     bool
	// claimable is what ClaimAlert hands out, by alert id, once each; claims lists every id asked for.
	claimable map[string]domain.ClaimedAlert
	claims    []string
	claimErr  error

	// resolvedByPrefix is the recently resolved incident each tag prefix finds; lastWindow the window it was asked for.
	resolvedByPrefix map[string]string
	lastWindow       time.Duration
	windowAsked      bool
	// resolvedLater makes ResolvedLater find a later resolving alert.
	resolvedLater bool
	// noteDue answers NoteDue; pending is what PendingNoteSummary sums up; marked records MarkNoted's calls.
	noteDue      bool
	lastInterval time.Duration
	pending      *domain.AlertNoteSummary
	marked       []string
	// due is what IncidentsWithDueNotes hands out.
	due []domain.AlertNoteDue
}

type recordedFailure struct {
	alertID, lastError string
	next               time.Time
	failed             bool
}

func newFakeProcessorRepo() *fakeProcessorRepo {
	return &fakeProcessorRepo{
		openByPrefix:     map[string]string{},
		byCorrelation:    map[string]string{},
		resolvedByPrefix: map[string]string{},
		services:         map[string]string{},
		outcomes:         map[string]domain.AlertProcessorOutcome{},
	}
}

func (r *fakeProcessorRepo) ClaimAlert(_ context.Context, id, _ string, _ time.Duration) (domain.ClaimedAlert, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.claims = append(r.claims, id)
	if r.claimErr != nil {
		return domain.ClaimedAlert{}, false, r.claimErr
	}
	a, ok := r.claimable[id]
	delete(r.claimable, id)
	// The claim reads back everything but the alert body, which comes with the event.
	a.Alert = nil
	return a, ok, nil
}

func (r *fakeProcessorRepo) WithFingerprintLock(_ context.Context, fingerprint string, fn func(repository.AlertFingerprintTx) error) error {
	r.mu.Lock()
	r.lockedFP = append(r.lockedFP, fingerprint)
	r.mu.Unlock()
	return fn(fakeFingerprintTx{r})
}

func (r *fakeProcessorRepo) RecordFailure(_ context.Context, alertID, _, lastError string, next time.Time, failed bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures = append(r.failures, recordedFailure{alertID, lastError, next, failed})
	return nil
}

func (r *fakeProcessorRepo) ServiceIDByName(_ context.Context, name string) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.serviceReads++
	id, ok := r.services[strings.ToLower(name)]
	return id, ok, nil
}

func (r *fakeProcessorRepo) IncidentsWithDueNotes(_ context.Context, interval time.Duration, _ int) ([]domain.AlertNoteDue, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastInterval = interval
	return slices.Clone(r.due), nil
}

type fakeFingerprintTx struct{ r *fakeProcessorRepo }

func (t fakeFingerprintTx) RecentlyResolvedIncidentByTagPrefix(_ context.Context, prefix string, window time.Duration) (string, bool, error) {
	t.r.lastWindow, t.r.windowAsked = window, true
	id, ok := t.r.resolvedByPrefix[prefix]
	return id, ok, nil
}

func (t fakeFingerprintTx) ResolvedLater(context.Context, string, time.Time) (bool, error) {
	return t.r.resolvedLater, nil
}

func (t fakeFingerprintTx) NoteDue(_ context.Context, _ string, interval time.Duration) (bool, error) {
	t.r.lastInterval = interval
	return t.r.noteDue, nil
}

func (t fakeFingerprintTx) PendingNoteSummary(context.Context, string) (domain.AlertNoteSummary, bool, error) {
	if t.r.pending == nil {
		return domain.AlertNoteSummary{}, false, nil
	}
	return *t.r.pending, true, nil
}

func (t fakeFingerprintTx) MarkNoted(_ context.Context, incidentID, upToID string) (int64, error) {
	t.r.marked = append(t.r.marked, incidentID+"<="+upToID)
	return 1, nil
}

func (t fakeFingerprintTx) OpenIncidentByTagPrefix(_ context.Context, prefix string, maxAge time.Duration) (string, bool, error) {
	t.r.lastPrefixAge = maxAge
	id, ok := t.r.openByPrefix[prefix]
	return id, ok, nil
}

func (t fakeFingerprintTx) IncidentByCorrelationID(_ context.Context, correlationID string) (string, bool, error) {
	id, ok := t.r.byCorrelation[correlationID]
	return id, ok, nil
}

func (t fakeFingerprintTx) RecordOutcome(_ context.Context, alertID, _ string, o domain.AlertProcessorOutcome) error {
	if t.r.claimLost {
		return repository.ErrAlertClaimLost
	}
	t.r.outcomes[alertID] = o
	return nil
}

// fakeIncidentCreator records every create and work note and answers with a fixed id, or err (noteErr for notes).
type fakeIncidentCreator struct {
	requests []domain.CreateIncidentRequest
	err      error
	notes    []domain.UpdateIncidentRequest
	noteErr  error
}

func (f *fakeIncidentCreator) UpdateIncident(_ context.Context, req domain.UpdateIncidentRequest) (domain.UpdateIncidentResponse, error) {
	f.notes = append(f.notes, req)
	return domain.UpdateIncidentResponse{}, f.noteErr
}

func (f *fakeIncidentCreator) CreateIncident(_ context.Context, req domain.CreateIncidentRequest) (domain.CreateIncidentResponse, error) {
	f.requests = append(f.requests, req)
	if f.err != nil {
		return domain.CreateIncidentResponse{}, f.err
	}
	var resp domain.CreateIncidentResponse
	resp.Incident.ID = "00000000-0000-4000-8000-0000000000bb"
	resp.Incident.Number = "INC0000001"
	return resp, nil
}

func newTestProcessor(live bool, repo *fakeProcessorRepo, creator *fakeIncidentCreator) *AlertProcessor {
	p := NewAlertProcessor(repo, creator, AlertProcessorConfig{
		Live: live, CallerID: testAlertCaller, DefaultServiceID: testAlertDefaultService, MaxIncidentAge: 24 * time.Hour,
		RelatedIncidentWindow: 2 * time.Minute, WorkNoteRollupInterval: 5 * time.Minute, PortalBaseURL: testPortalBaseURL,
	})
	p.now = func() time.Time { return testAlertReceivedOn.Add(time.Minute) }
	return p
}

const testPortalBaseURL = "https://csm.example.com/"

func claimedAlert(t *testing.T, id string, a model.Alert) domain.ClaimedAlert {
	t.Helper()
	body, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	return domain.ClaimedAlert{ID: id, Source: "azure", Alert: body, Fingerprint: testAlertFingerprint, Tier: domain.AlertTierPriority, ReceivedOn: testAlertReceivedOn}
}

var firingAlert = model.Alert{Service: "", MetricName: "High CPU", Severity: "major", Category: "", Environment: "prod", Source: "Azure", UniqueIdentifier: "vm-1", RawPayload: `{"text":"cpu <b>95%</b>"}`}

func TestAlertProcessor_RaisesAnIncidentAsAlertCoreDoes(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	p := newTestProcessor(true, repo, creator)

	p.handle(context.Background(), claimedAlert(t, "ALT000000001", firingAlert))

	if len(creator.requests) != 1 {
		t.Fatalf("creates = %d, want 1", len(creator.requests))
	}
	req := creator.requests[0]
	wantTag := "[fp:0123456789ab:" + "1795593600123" + "]"
	if req.CallerID != testAlertCaller || req.ServiceID != testAlertDefaultService || req.Category != "SERVICE_INTERRUPTION" ||
		req.Impact != "MEDIUM" || req.Urgency != "HIGH" || req.Subject != "High CPU" || req.AssignmentGroupID != nil {
		t.Fatalf("request = %+v, want alert-core's mapping with the default service and no assignment group", req)
	}
	if req.CorrelationID == nil || *req.CorrelationID != wantTag {
		t.Fatalf("correlation id = %v, want %s", req.CorrelationID, wantTag)
	}
	if req.ContactType == nil || *req.ContactType != "AZURE" {
		t.Fatalf("contact type = %v, want AZURE", req.ContactType)
	}
	wantNote := "New alert received.<br>Alert: <a href=\"https://csm.example.com/operations/alerts/ALT000000001\">ALT000000001</a><br>Metric: High CPU<br>Source: Azure"
	if req.WorkNotes == nil || *req.WorkNotes != wantNote {
		t.Fatalf("work note = %v, want the short creation note %q linking the alert", req.WorkNotes, wantNote)
	}
	if o := repo.outcomes["ALT000000001"]; o.Status != domain.AlertStatusProcessed || o.IncidentID != "00000000-0000-4000-8000-0000000000bb" ||
		o.Decision != domain.AlertDecisionCreated || !o.Noted {
		t.Fatalf("outcome = %+v, want PROCESSED, CREATED and noted, linked to the new incident", o)
	}
	if req.ParentIncidentID != nil || !repo.windowAsked {
		t.Fatalf("parent = %v (window asked %v), want no parent after looking for a recently resolved incident", req.ParentIncidentID, repo.windowAsked)
	}
	if len(repo.lockedFP) != 1 || repo.lockedFP[0] != testAlertFingerprint {
		t.Fatalf("locked = %v, want the alert's fingerprint", repo.lockedFP)
	}
	if repo.lastPrefixAge != 24*time.Hour {
		t.Fatalf("max incident age = %s, want 24h passed through", repo.lastPrefixAge)
	}
}

func TestAlertProcessor_JoinsTheOpenIncidentOfItsFingerprint(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.openByPrefix["[fp:0123456789ab:"] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	p.handle(context.Background(), claimedAlert(t, "ALT000000002", firingAlert))

	if len(creator.requests) != 0 {
		t.Fatal("an alert with an open incident raised another one")
	}
	if o := repo.outcomes["ALT000000002"]; o.Status != domain.AlertStatusProcessed || o.IncidentID != testOpenIncident ||
		o.Decision != domain.AlertDecisionAttached || o.Noted {
		t.Fatalf("outcome = %+v, want PROCESSED and ATTACHED to the open incident, not yet noted", o)
	}
	if len(creator.notes) != 0 || repo.lastInterval != 5*time.Minute {
		t.Fatalf("notes %d, interval asked %s; want no note while the last one is recent, checked against 5m", len(creator.notes), repo.lastInterval)
	}
}

func TestAlertProcessor_FindsAnIncidentAnEarlierAttemptRaised(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.byCorrelation["[fp:0123456789ab:1795593600123]"] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	p.handle(context.Background(), claimedAlert(t, "ALT000000003", firingAlert))

	if len(creator.requests) != 0 {
		t.Fatal("a retried alert raised its incident a second time")
	}
	if o := repo.outcomes["ALT000000003"]; o.IncidentID != testOpenIncident {
		t.Fatalf("outcome = %+v, want the incident the earlier attempt raised", o)
	}
}

func TestAlertProcessor_ResolvingAlertWithNoOpenIncidentRaisesNothing(t *testing.T) {
	for _, severity := range []string{"ok", "Clear"} {
		repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
		p := newTestProcessor(true, repo, creator)
		a := firingAlert
		a.Severity = severity

		p.handle(context.Background(), claimedAlert(t, "ALT000000004", a))

		if len(creator.requests) != 0 {
			t.Fatalf("severity %s raised an incident", severity)
		}
		if o := repo.outcomes["ALT000000004"]; o.Status != domain.AlertStatusProcessed || o.IncidentID != "" || o.Decision != domain.AlertDecisionIgnored {
			t.Fatalf("severity %s: outcome = %+v, want PROCESSED and IGNORED with no incident", severity, o)
		}
	}
}

func TestAlertProcessor_ResolvingAlertJoinsTheOpenIncident(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.openByPrefix["[fp:0123456789ab:"] = testOpenIncident
	p := newTestProcessor(true, repo, creator)
	a := firingAlert
	a.Severity = "ok"

	p.handle(context.Background(), claimedAlert(t, "ALT000000005", a))

	if o := repo.outcomes["ALT000000005"]; o.IncidentID != testOpenIncident {
		t.Fatalf("outcome = %+v, want the resolving alert linked to its open incident", o)
	}
}

func TestAlertProcessor_HybridRecordsTheDecisionAndRaisesNothing(t *testing.T) {
	cases := map[string]struct {
		open     bool
		severity string
		want     string
		incident string
	}{
		"would create":  {want: domain.AlertShadowWouldCreate},
		"would attach":  {open: true, want: domain.AlertShadowWouldAttach, incident: testOpenIncident},
		"would ignore":  {severity: "ok", want: domain.AlertShadowWouldIgnore},
		"ok and attach": {open: true, severity: "ok", want: domain.AlertShadowWouldAttach, incident: testOpenIncident},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
			if tc.open {
				repo.openByPrefix["[fp:0123456789ab:"] = testOpenIncident
			}
			p := newTestProcessor(false, repo, creator)
			a := firingAlert
			if tc.severity != "" {
				a.Severity = tc.severity
			}

			p.handle(context.Background(), claimedAlert(t, "ALT000000010", a))

			if len(creator.requests) != 0 {
				t.Fatal("hybrid raised an incident")
			}
			o := repo.outcomes["ALT000000010"]
			if o.Status != domain.AlertStatusShadowed || o.ShadowDecision != tc.want || o.ShadowIncidentID != tc.incident || o.IncidentID != "" {
				t.Fatalf("outcome = %+v, want SHADOWED %s (incident %q) and no link", o, tc.want, tc.incident)
			}
		})
	}
}

func TestAlertProcessor_ResolvesTheServiceByName(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.services["checkout"] = "00000000-0000-4000-8000-0000000000d1"
	p := newTestProcessor(true, repo, creator)

	for i, service := range []string{"Checkout", "checkout", "unknown-svc"} {
		a := firingAlert
		a.Service = service
		a.UniqueIdentifier = service
		p.handle(context.Background(), claimedAlert(t, "ALT00000002"+string(rune('0'+i)), a))
	}

	if got := []string{creator.requests[0].ServiceID, creator.requests[1].ServiceID, creator.requests[2].ServiceID}; got[0] != "00000000-0000-4000-8000-0000000000d1" ||
		got[1] != got[0] || got[2] != testAlertDefaultService {
		t.Fatalf("services = %v, want checkout twice (any case) and the default service for an unknown name", got)
	}
	if repo.serviceReads != 2 {
		t.Fatalf("service reads = %d, want 2: the second checkout comes from the cache", repo.serviceReads)
	}
}

func TestAlertProcessor_RetriesAFailedCreateThenGivesUp(t *testing.T) {
	repo := newFakeProcessorRepo()
	creator := &fakeIncidentCreator{err: errors.New("connection reset")}
	p := newTestProcessor(true, repo, creator)

	a := claimedAlert(t, "ALT000000030", firingAlert)
	p.handle(context.Background(), a)
	a.Attempts = alertMaxAttempts - 1
	p.handle(context.Background(), a)

	if len(repo.failures) != 2 {
		t.Fatalf("failures = %d, want 2", len(repo.failures))
	}
	if f := repo.failures[0]; f.failed || !f.next.Equal(p.now().Add(alertRetryBase)) || !strings.Contains(f.lastError, "connection reset") {
		t.Fatalf("first failure = %+v, want a retry after %s", f, alertRetryBase)
	}
	if f := repo.failures[1]; !f.failed {
		t.Fatalf("failure on attempt %d = %+v, want FAILED", alertMaxAttempts, f)
	}
	if _, ok := repo.outcomes["ALT000000030"]; ok {
		t.Fatal("a failed create recorded an outcome")
	}
}

func TestAlertProcessor_RefusedCreateFailsAtOnce(t *testing.T) {
	repo := newFakeProcessorRepo()
	creator := &fakeIncidentCreator{err: &apierror.ValidationError{Msg: "invalid serviceId"}}
	p := newTestProcessor(true, repo, creator)

	p.handle(context.Background(), claimedAlert(t, "ALT000000031", firingAlert))

	if len(repo.failures) != 1 || !repo.failures[0].failed {
		t.Fatalf("failures = %+v, want one final failure: a refused create never succeeds on retry", repo.failures)
	}
}

func TestAlertProcessor_UnreadableAlertFailsAtOnce(t *testing.T) {
	repo := newFakeProcessorRepo()
	p := newTestProcessor(true, repo, &fakeIncidentCreator{})

	p.handle(context.Background(), domain.ClaimedAlert{ID: "ALT000000032", Alert: json.RawMessage(`not json`), Fingerprint: testAlertFingerprint})

	if len(repo.failures) != 1 || !repo.failures[0].failed {
		t.Fatalf("failures = %+v, want one final failure", repo.failures)
	}
	if len(repo.lockedFP) != 0 {
		t.Fatal("an unreadable alert took the fingerprint lock")
	}
}

func TestAlertProcessor_LostClaimRecordsNothing(t *testing.T) {
	repo := newFakeProcessorRepo()
	repo.claimLost = true
	p := newTestProcessor(true, repo, &fakeIncidentCreator{})

	p.handle(context.Background(), claimedAlert(t, "ALT000000033", firingAlert))

	if len(repo.failures) != 0 {
		t.Fatalf("failures = %+v, want none: the worker that holds the claim now decides", repo.failures)
	}
}

func TestAlertRetryDelay(t *testing.T) {
	for attempts, want := range map[int]time.Duration{1: 5 * time.Second, 2: 10 * time.Second, 4: 40 * time.Second, 7: 5 * time.Minute, 20: 5 * time.Minute} {
		if got := alertRetryDelay(attempts); got != want {
			t.Errorf("alertRetryDelay(%d) = %s, want %s", attempts, got, want)
		}
	}
}

func TestAlertIncidentRules(t *testing.T) {
	if got := alertCorrelationTag(testAlertFingerprint, time.UnixMilli(1700000000000)); got != "[fp:0123456789ab:1700000000000]" {
		t.Errorf("tag = %s, want alert-core's [fp:<12>:<ms>] format", got)
	}
	for label, want := range map[string]int{"Critical": 1, " major ": 2, "minor": 3, "warning": 4, "OK": 5, "clear": 0, "1": 1, "": 1} {
		if got, _ := alertSeverity(label); got != want {
			t.Errorf("alertSeverity(%q) = %d, want %d", label, got, want)
		}
	}
	for level, want := range map[int][2]string{1: {"HIGH", "HIGH"}, 2: {"MEDIUM", "HIGH"}, 3: {"MEDIUM", "MEDIUM"}, 4: {"MEDIUM", "LOW"}, 5: {"LOW", "LOW"}} {
		if i, u := alertImpactUrgency(level); string(i) != want[0] || string(u) != want[1] {
			t.Errorf("alertImpactUrgency(%d) = %s/%s, want %s/%s", level, i, u, want[0], want[1])
		}
	}
	for category, want := range map[string]string{"Security": "SECURITY", "inquiry": "INQUIRY", "availability": "SERVICE_INTERRUPTION", "": "SERVICE_INTERRUPTION"} {
		if got := alertIncidentCategory(category); string(got) != want {
			t.Errorf("alertIncidentCategory(%q) = %s, want %s", category, got, want)
		}
	}
	for source, want := range map[string]string{"Azure Monitor": "AZURE", "Site 24x7": "SITE_247", "Microsoft Sentinel": "SENTINEL", "AWS": ""} {
		got := alertContactType(source)
		if (got == nil && want != "") || (got != nil && string(*got) != want) {
			t.Errorf("alertContactType(%q) = %v, want %q", source, got, want)
		}
	}
	if got := alertIncidentSubject(model.Alert{Service: "checkout"}); got != "checkout" {
		t.Errorf("subject with no metric name = %q, want the service", got)
	}
}

// alertCreatedEvent is the record the consumer publishes for alert id: its payload is firingAlert.
func alertCreatedEvent(t *testing.T, id string) []byte {
	t.Helper()
	return alertCreatedEventFor(t, id, firingAlert)
}

// alertCreatedEventFor wraps payload as the alert.created record for alert id.
func alertCreatedEventFor(t *testing.T, id string, p any) []byte {
	t.Helper()
	payload, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	value, err := json.Marshal(events.Envelope{Type: events.TypeAlertCreated, EntityID: id, Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestAlertProcessor_HandleEventDecidesTheAlertItNames(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.claimable = map[string]domain.ClaimedAlert{"ALT000000050": claimedAlert(t, "ALT000000050", firingAlert)}
	p := newTestProcessor(true, repo, creator)
	if err := p.HandleEvent(context.Background(), alertCreatedEvent(t, "ALT000000050")); err != nil {
		t.Fatalf("HandleEvent = %v, want nil", err)
	}
	if !slices.Equal(repo.claims, []string{"ALT000000050"}) {
		t.Errorf("claims = %v, want the alert the event names", repo.claims)
	}
	if o, ok := repo.outcomes["ALT000000050"]; !ok || o.Status != domain.AlertStatusProcessed || len(creator.requests) != 1 {
		t.Errorf("outcome = %+v (recorded %v), creates %d; want PROCESSED with one incident", o, ok, len(creator.requests))
	}
}

// The event carries the alert, so the processor decides from it; the claim only locks the alert and counts attempts.
func TestAlertProcessor_HandleEventDecidesFromTheEventsAlert(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.claimable = map[string]domain.ClaimedAlert{"ALT000000053": claimedAlert(t, "ALT000000053", model.Alert{MetricName: "not this one"})}
	p := newTestProcessor(true, repo, creator)
	if err := p.HandleEvent(context.Background(), alertCreatedEvent(t, "ALT000000053")); err != nil {
		t.Fatalf("HandleEvent = %v, want nil", err)
	}
	if len(creator.requests) != 1 || creator.requests[0].WorkNotes == nil || !strings.Contains(*creator.requests[0].WorkNotes, "Metric: High CPU") {
		t.Fatalf("creates = %+v, want one incident raised from the event's alert", creator.requests)
	}
}

// An event from an older build names the alert without carrying it: nothing is claimed, so the sweep sends it again.
func TestAlertProcessor_HandleEventSkipsAnEventWithoutTheAlert(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.claimable = map[string]domain.ClaimedAlert{"ALT000000054": claimedAlert(t, "ALT000000054", firingAlert)}
	p := newTestProcessor(true, repo, creator)
	old := alertCreatedEventFor(t, "ALT000000054", map[string]string{"alertId": "ALT000000054", "fingerprint": testAlertFingerprint, "tier": "high"})
	if err := p.HandleEvent(context.Background(), old); err != nil {
		t.Fatalf("HandleEvent = %v, want nil", err)
	}
	if len(repo.claims) != 0 || len(creator.requests) != 0 {
		t.Fatalf("claims %v, creates %d; want neither", repo.claims, len(creator.requests))
	}
}

func TestAlertProcessor_HandleEventSkipsWhatHasNothingToDecide(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	p := newTestProcessor(true, repo, creator)

	other, err := json.Marshal(events.Envelope{Type: events.TypeIncidentCreated, EntityID: "ALT000000051"})
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string][]byte{
		"already decided or not published": alertCreatedEvent(t, "ALT000000051"),
		"another event type":               other,
		"not JSON":                         []byte("not json"),
		"no alert id":                      alertCreatedEvent(t, ""),
	} {
		if err := p.HandleEvent(context.Background(), value); err != nil {
			t.Errorf("%s: HandleEvent = %v, want nil (acknowledged)", name, err)
		}
	}
	if !slices.Equal(repo.claims, []string{"ALT000000051"}) {
		t.Errorf("claims = %v, want only the alert.created event with an id", repo.claims)
	}
	if len(repo.outcomes) != 0 || len(creator.requests) != 0 {
		t.Errorf("outcomes %d, creates %d; want nothing", len(repo.outcomes), len(creator.requests))
	}
}

func TestAlertProcessor_HandleEventReturnsAFailedClaim(t *testing.T) {
	repo := newFakeProcessorRepo()
	repo.claimErr = errors.New("database down")
	p := newTestProcessor(true, repo, &fakeIncidentCreator{})
	if err := p.HandleEvent(context.Background(), alertCreatedEvent(t, "ALT000000052")); err == nil {
		t.Fatal("HandleEvent = nil, want the claim error so the consumer retries")
	}
}

func TestAlertProcessor_AReFireSoonAfterAResolveOpensALinkedIncident(t *testing.T) {
	const resolved = "00000000-0000-4000-8000-0000000000cc"
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.resolvedByPrefix["[fp:0123456789ab:"] = resolved
	p := newTestProcessor(true, repo, creator)

	p.handle(context.Background(), claimedAlert(t, "ALT000000020", firingAlert))

	if len(creator.requests) != 1 {
		t.Fatalf("creates = %d, want a new incident: a resolved incident is never reopened", len(creator.requests))
	}
	req := creator.requests[0]
	if req.ParentIncidentID == nil || *req.ParentIncidentID != resolved || repo.lastWindow != 2*time.Minute {
		t.Fatalf("parent = %v (window %s), want the incident resolved within the 2m window", req.ParentIncidentID, repo.lastWindow)
	}
	if req.WorkNotes == nil || !strings.Contains(*req.WorkNotes, "previous incident was resolved") {
		t.Fatalf("creation note = %v, want it to say why it is linked", req.WorkNotes)
	}
	if o := repo.outcomes["ALT000000020"]; o.Decision != domain.AlertDecisionRelated || o.IncidentID == resolved || !o.Noted {
		t.Fatalf("outcome = %+v, want RELATED, linked to the new incident, noted", o)
	}
}

func TestAlertProcessor_AWindowOfZeroLinksNothing(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.resolvedByPrefix["[fp:0123456789ab:"] = "00000000-0000-4000-8000-0000000000cc"
	p := newTestProcessor(true, repo, creator)
	p.cfg.RelatedIncidentWindow = 0

	p.handle(context.Background(), claimedAlert(t, "ALT000000021", firingAlert))

	if repo.windowAsked || len(creator.requests) != 1 || creator.requests[0].ParentIncidentID != nil {
		t.Fatalf("window asked %v, creates %d; want one incident with no link and no lookup", repo.windowAsked, len(creator.requests))
	}
	if o := repo.outcomes["ALT000000021"]; o.Decision != domain.AlertDecisionCreated {
		t.Fatalf("outcome = %+v, want CREATED", o)
	}
}

func TestAlertProcessor_AFiringAlertALaterAlertResolvedRaisesNothing(t *testing.T) {
	for _, live := range []bool{true, false} {
		repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
		repo.resolvedLater = true
		p := newTestProcessor(live, repo, creator)

		p.handle(context.Background(), claimedAlert(t, "ALT000000022", firingAlert))

		o := repo.outcomes["ALT000000022"]
		if len(creator.requests) != 0 {
			t.Fatalf("live %v: an alert already resolved by a later one raised an incident", live)
		}
		if live && (o.Status != domain.AlertStatusProcessed || o.Decision != domain.AlertDecisionIgnored) {
			t.Fatalf("outcome = %+v, want PROCESSED and IGNORED", o)
		}
		if !live && o.ShadowDecision != domain.AlertShadowWouldIgnore {
			t.Fatalf("hybrid outcome = %+v, want WOULD_IGNORE", o)
		}
	}
}

func TestAlertProcessor_HybridRecordsWouldRelateWithTheResolvedIncident(t *testing.T) {
	const resolved = "00000000-0000-4000-8000-0000000000cc"
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.resolvedByPrefix["[fp:0123456789ab:"] = resolved
	p := newTestProcessor(false, repo, creator)

	p.handle(context.Background(), claimedAlert(t, "ALT000000023", firingAlert))

	o := repo.outcomes["ALT000000023"]
	if len(creator.requests) != 0 || o.ShadowDecision != domain.AlertShadowWouldRelate || o.ShadowIncidentID != resolved || o.Decision != "" {
		t.Fatalf("outcome = %+v, creates %d; want SHADOWED WOULD_RELATE naming the resolved incident, nothing raised", o, len(creator.requests))
	}
}

func pendingSummary(firing, resolving int) *domain.AlertNoteSummary {
	latest, _ := json.Marshal(firingAlert)
	return &domain.AlertNoteSummary{Firing: firing, Resolving: resolving, FirstSeen: testAlertReceivedOn,
		LastSeen: testAlertReceivedOn.Add(90 * time.Second), LatestID: "ALT000000039", Latest: latest}
}

func TestAlertProcessor_AnAttachWritesTheRolledUpNoteWhenItIsDue(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.openByPrefix["[fp:0123456789ab:"] = testOpenIncident
	repo.noteDue, repo.pending = true, pendingSummary(3, 1)
	p := newTestProcessor(true, repo, creator)

	p.handle(context.Background(), claimedAlert(t, "ALT000000039", firingAlert))

	if len(creator.notes) != 1 || creator.notes[0].ID != testOpenIncident || creator.notes[0].WorkNotes == nil {
		t.Fatalf("notes = %+v, want one work note on the open incident", creator.notes)
	}
	if note := *creator.notes[0].WorkNotes; !strings.Contains(note, "3 duplicate alerts received.") || !strings.Contains(note, "OK alert received.") {
		t.Fatalf("note = %q, want the counts of both kinds", note)
	}
	if !slices.Equal(repo.marked, []string{testOpenIncident + "<=ALT000000039"}) {
		t.Fatalf("marked %v, want every pending alert up to the newest", repo.marked)
	}
	if o := repo.outcomes["ALT000000039"]; o.Decision != domain.AlertDecisionAttached {
		t.Fatalf("outcome = %+v, want ATTACHED", o)
	}
}

func TestAlertProcessor_AFailedNoteLeavesTheAlertsForTheSweep(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{noteErr: errors.New("connection reset")}
	repo.openByPrefix["[fp:0123456789ab:"] = testOpenIncident
	repo.noteDue, repo.pending = true, pendingSummary(2, 0)
	p := newTestProcessor(true, repo, creator)

	p.handle(context.Background(), claimedAlert(t, "ALT000000040", firingAlert))

	if len(repo.marked) != 0 || len(repo.failures) != 0 {
		t.Fatalf("marked %v, failures %v; want nothing marked noted and the decision kept", repo.marked, repo.failures)
	}
	if o := repo.outcomes["ALT000000040"]; o.Decision != domain.AlertDecisionAttached {
		t.Fatalf("outcome = %+v, want ATTACHED despite the failed note", o)
	}
}

func TestAlertProcessor_ARefusedNoteIsDropped(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{noteErr: &apierror.NotFoundError{Msg: "incident not found"}}
	repo.openByPrefix["[fp:0123456789ab:"] = testOpenIncident
	repo.noteDue, repo.pending = true, pendingSummary(2, 0)
	p := newTestProcessor(true, repo, creator)

	p.handle(context.Background(), claimedAlert(t, "ALT000000041", firingAlert))

	if len(repo.marked) != 1 {
		t.Fatalf("marked %v, want the alerts marked so a note the incident never takes is not retried for ever", repo.marked)
	}
}

func TestAlertProcessor_FlushWorkNotesWritesEachDueNoteUnderItsFingerprintLock(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.due = []domain.AlertNoteDue{{IncidentID: testOpenIncident, Fingerprint: testAlertFingerprint}}
	repo.noteDue, repo.pending = true, pendingSummary(5, 0)
	p := newTestProcessor(true, repo, creator)

	p.FlushWorkNotes(context.Background())

	if len(creator.notes) != 1 || !slices.Equal(repo.lockedFP, []string{testAlertFingerprint}) || len(repo.marked) != 1 {
		t.Fatalf("notes %d, locked %v, marked %v; want one note written under the fingerprint's lock", len(creator.notes), repo.lockedFP, repo.marked)
	}

	hybrid := newTestProcessor(false, repo, creator)
	hybrid.FlushWorkNotes(context.Background())
	if len(creator.notes) != 1 {
		t.Fatal("hybrid wrote a work note")
	}
}

func TestAlertRollupNote(t *testing.T) {
	single := *pendingSummary(1, 0)
	if got, want := alertRollupNote("", single, firingAlert), "Duplicate alert received.<br>Alert: ALT000000039<br>Metric: High CPU<br>Source: Azure"; got != want {
		t.Errorf("one duplicate = %q, want alert-core's note %q", got, want)
	}
	ok := *pendingSummary(0, 1)
	if got, want := alertRollupNote("", ok, model.Alert{}), "OK alert received.<br>Alert: ALT000000039<br>Metric: N/A<br>Source: N/A"; got != want {
		t.Errorf("one OK with no fields = %q, want %q", got, want)
	}
	many := *pendingSummary(10, 2)
	got := alertRollupNote("", many, model.Alert{MetricName: "<cpu>", Source: "Azure"})
	for _, want := range []string{"<b>10 duplicate alerts received.</b>", "<b>2 OK alerts received.</b>", "First: 2026-11-25 08:00:00 UTC",
		"Last: 2026-11-25 08:01:30 UTC", "Latest alert: ALT000000039", "Metric: &lt;cpu&gt;"} {
		if !strings.Contains(got, want) {
			t.Errorf("rolled-up note = %q, want it to contain %q", got, want)
		}
	}
}

func TestAlertRollupNote_LinksTheAlertToItsPortalPage(t *testing.T) {
	link := `<a href="https://csm.example.com/operations/alerts/ALT000000039">ALT000000039</a>`
	if got, want := alertRollupNote(testPortalBaseURL, *pendingSummary(1, 0), firingAlert), "Duplicate alert received.<br>Alert: "+link+"<br>Metric: High CPU<br>Source: Azure"; got != want {
		t.Errorf("one duplicate = %q, want %q", got, want)
	}
	if got := alertRollupNote(testPortalBaseURL, *pendingSummary(10, 2), firingAlert); !strings.Contains(got, "Latest alert: "+link) {
		t.Errorf("rolled-up note = %q, want the latest alert linked", got)
	}
}

func TestAlertCreationNote(t *testing.T) {
	if got, want := alertCreationNote("", "ALT000000001", model.Alert{MetricName: "<cpu>"}, ""), "New alert received.<br>Alert: ALT000000001<br>Metric: &lt;cpu&gt;<br>Source: N/A"; got != want {
		t.Errorf("without a portal URL = %q, want the id as plain text: %q", got, want)
	}
	got := alertCreationNote(testPortalBaseURL, "ALT000000001", firingAlert, "00000000-0000-4000-8000-0000000000aa")
	if !strings.HasPrefix(got, "New alert received.<br>Alert: <a href=") || !strings.Contains(got, "previous incident was resolved") {
		t.Errorf("linked creation note = %q, want the short note saying why the parent is linked", got)
	}
	for _, unwanted := range []string{"<table", "raw_payload", "95%"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("creation note = %q, want no alert table or raw payload (%q)", got, unwanted)
		}
	}
}
