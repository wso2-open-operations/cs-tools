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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	testAlertFingerprint    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testAlertDefaultService = "00000000-0000-4000-8000-000000000001"
	testAlertCaller         = "00000000-0000-4000-8000-000000000002"
	testOpenIncident        = "00000000-0000-4000-8000-0000000000aa"
	testNewIncident         = "00000000-0000-4000-8000-0000000000bb"
	testPortalBaseURL       = "https://csm.example.com/"
)

var testAlertReceivedOn = time.Date(2026, 11, 25, 8, 0, 0, 123_000_000, time.UTC)

var firingAlert = model.Alert{Service: "", MetricName: "High CPU", Severity: "major", Category: "", Environment: "prod", Source: "Azure", UniqueIdentifier: "vm-1", RawPayload: `{"text":"cpu <b>95%</b>"}`}

// firingPrefix is the correlation tag prefix of firingAlert's fingerprint.
var firingPrefix = alertTagPrefix(model.Fingerprint(firingAlert))

// fakeProcessorRepo stands in for the database: every alert is stored (received at testAlertReceivedOn, priority tier)
// unless it is missing, and links holds the incident each alert is linked to. A failed transaction rolls links back.
type fakeProcessorRepo struct {
	mu sync.Mutex
	// openByPrefix is the open incident each tag prefix finds.
	openByPrefix map[string]string
	// byCorrelation is the incident each exact correlation id finds.
	byCorrelation map[string]string
	services      map[string]string
	serviceReads  int
	lockedFP      []string
	lockErr       error
	lastPrefixAge time.Duration
	missing       map[string]bool
	links         map[string]string

	// resolvedByPrefix is the recently resolved incident each tag prefix finds; lastWindow the window it was asked for.
	resolvedByPrefix map[string]string
	lastWindow       time.Duration
	windowAsked      bool
	// resolvedLater makes ResolvedLater find a later resolving alert; resolvedLaterAsked is what it was asked about.
	resolvedLater      bool
	resolvedLaterAsked []model.Alert
	resolvedLaterSince time.Time
}

func newFakeProcessorRepo() *fakeProcessorRepo {
	return &fakeProcessorRepo{
		openByPrefix:     map[string]string{},
		byCorrelation:    map[string]string{},
		resolvedByPrefix: map[string]string{},
		services:         map[string]string{},
		missing:          map[string]bool{},
		links:            map[string]string{},
	}
}

func (r *fakeProcessorRepo) WithFingerprintLock(_ context.Context, fingerprint string, fn func(repository.AlertFingerprintTx) error) error {
	r.lockedFP = append(r.lockedFP, fingerprint)
	if r.lockErr != nil {
		return r.lockErr
	}
	before := maps.Clone(r.links)
	if err := fn(fakeFingerprintTx{r}); err != nil {
		r.links = before
		return err
	}
	return nil
}

func (r *fakeProcessorRepo) ServiceIDByName(_ context.Context, name string) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.serviceReads++
	id, ok := r.services[strings.ToLower(name)]
	return id, ok, nil
}

type fakeFingerprintTx struct{ r *fakeProcessorRepo }

func (t fakeFingerprintTx) AlertToDecide(_ context.Context, number string) (domain.AlertToDecide, bool, error) {
	if t.r.missing[number] {
		return domain.AlertToDecide{}, false, nil
	}
	return domain.AlertToDecide{Tier: domain.AlertTierPriority, ReceivedOn: testAlertReceivedOn, IncidentID: t.r.links[number]}, true, nil
}

func (t fakeFingerprintTx) OpenIncidentByTagPrefix(_ context.Context, prefix string, maxAge time.Duration) (string, bool, error) {
	t.r.lastPrefixAge = maxAge
	id, ok := t.r.openByPrefix[prefix]
	return id, ok, nil
}

func (t fakeFingerprintTx) RecentlyResolvedIncidentByTagPrefix(_ context.Context, prefix string, window time.Duration) (string, bool, error) {
	t.r.windowAsked, t.r.lastWindow = true, window
	id, ok := t.r.resolvedByPrefix[prefix]
	return id, ok, nil
}

func (t fakeFingerprintTx) ResolvedLater(_ context.Context, a model.Alert, receivedOn time.Time) (bool, error) {
	t.r.resolvedLaterAsked = append(t.r.resolvedLaterAsked, a)
	t.r.resolvedLaterSince = receivedOn
	return t.r.resolvedLater, nil
}

func (t fakeFingerprintTx) IncidentByCorrelationID(_ context.Context, correlationID string) (string, bool, error) {
	id, ok := t.r.byCorrelation[correlationID]
	return id, ok, nil
}

func (t fakeFingerprintTx) LinkIncident(_ context.Context, number, incidentID string) error {
	t.r.links[number] = incidentID
	return nil
}

func (t fakeFingerprintTx) IncidentHasAlerts(_ context.Context, incidentID string) (bool, error) {
	for _, id := range t.r.links {
		if id == incidentID {
			return true, nil
		}
	}
	return false, nil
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
	resp.Incident.ID = testNewIncident
	resp.Incident.Number = "INC0000001"
	return resp, nil
}

func newTestProcessor(live bool, repo *fakeProcessorRepo, creator *fakeIncidentCreator) *AlertProcessor {
	p := NewAlertProcessor(repo, creator, AlertProcessorConfig{
		Live: live, CallerID: testAlertCaller, DefaultServiceID: testAlertDefaultService, MaxIncidentAge: 24 * time.Hour,
		RelatedIncidentWindow: 2 * time.Minute, PortalBaseURL: testPortalBaseURL, RelativeAlertLinks: true,
	})
	p.now = func() time.Time { return testAlertReceivedOn.Add(time.Minute) }
	return p
}

// decide hands the processor alert id as the consumer does right after storing it, its fields as a.
func decide(t *testing.T, p *AlertProcessor, id string, a model.Alert) error {
	t.Helper()
	body, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	return p.Decide(context.Background(), domain.StoredAlert{ID: id, Alert: body})
}

// captureLogs sends the default logger to a buffer for the rest of the test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

func TestAlertProcessor_RaisesAnIncidentAsAlertCoreDoes(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000001", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

	if len(creator.requests) != 1 {
		t.Fatalf("creates = %d, want 1", len(creator.requests))
	}
	req := creator.requests[0]
	fingerprint := model.Fingerprint(firingAlert)
	wantTag := "[fp:" + fingerprint[:12] + ":1795593600123]"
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
	if got := repo.links["ALT000000001"]; got != testNewIncident {
		t.Fatalf("alert linked to %q, want the new incident", got)
	}
	if req.ParentIncidentID != nil || !repo.windowAsked {
		t.Fatalf("parent = %v (window asked %v), want no parent after looking for a recently resolved incident", req.ParentIncidentID, repo.windowAsked)
	}
	if !slices.Equal(repo.lockedFP, []string{fingerprint}) {
		t.Fatalf("locked = %v, want the fingerprint of the alert's fields", repo.lockedFP)
	}
	if repo.lastPrefixAge != 24*time.Hour {
		t.Fatalf("max incident age = %s, want 24h passed through", repo.lastPrefixAge)
	}
	if len(creator.notes) != 0 {
		t.Fatalf("notes = %d, want none: the creation note goes with the create", len(creator.notes))
	}
}

func TestAlertProcessor_JoinsTheOpenIncidentWithANoteOfItsOwn(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.openByPrefix[firingPrefix] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000002", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

	if len(creator.requests) != 0 {
		t.Fatal("an alert with an open incident raised another one")
	}
	if got := repo.links["ALT000000002"]; got != testOpenIncident {
		t.Fatalf("alert linked to %q, want the open incident", got)
	}
	want := `Duplicate alert received.<br>Alert: <a href="https://csm.example.com/operations/alerts/ALT000000002">ALT000000002</a><br>Metric: High CPU<br>Source: Azure`
	if len(creator.notes) != 1 || creator.notes[0].ID != testOpenIncident || creator.notes[0].WorkNotes == nil || *creator.notes[0].WorkNotes != want {
		t.Fatalf("notes = %+v, want one note on the open incident: %q", creator.notes, want)
	}
}

func TestAlertProcessor_ResolvingAlertJoinsTheOpenIncidentWithAnOKNote(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	a := firingAlert
	a.Severity = "ok"
	repo.openByPrefix[alertTagPrefix(model.Fingerprint(a))] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000005", a); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

	if repo.links["ALT000000005"] != testOpenIncident || len(creator.notes) != 1 || !strings.HasPrefix(*creator.notes[0].WorkNotes, "OK alert received.<br>Alert: <a href=") {
		t.Fatalf("links %v, notes %+v; want the resolving alert linked with an OK note", repo.links, creator.notes)
	}
}

// The age cap keeps a new outage of a fingerprint from joining an old incident; a resolving alert raises nothing, so
// it must still reach the open incident however old it is, or that incident never gets its recovery note.
func TestAlertProcessor_ResolvingAlertReachesAnOpenIncidentOlderThanTheAgeCap(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	a := firingAlert
	a.Severity = "ok"
	repo.openByPrefix[alertTagPrefix(model.Fingerprint(a))] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000006", a); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}
	if repo.lastPrefixAge != 0 {
		t.Fatalf("a resolving alert looked for an open incident within %s, want no age limit", repo.lastPrefixAge)
	}
	if repo.links["ALT000000006"] != testOpenIncident || len(creator.notes) != 1 {
		t.Fatalf("links %v, notes %+v; want the resolving alert linked with its OK note", repo.links, creator.notes)
	}

	// A firing alert keeps the cap.
	repo.openByPrefix = map[string]string{}
	if err := decide(t, p, "ALT000000007", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}
	if repo.lastPrefixAge != 24*time.Hour {
		t.Fatalf("a firing alert looked for an open incident within %s, want the configured 24h", repo.lastPrefixAge)
	}
}

func TestAlertProcessor_FindsAnIncidentAnEarlierAttemptRaised(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.byCorrelation["[fp:"+model.Fingerprint(firingAlert)[:12]+":1795593600123]"] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000003", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

	if len(creator.requests) != 0 {
		t.Fatal("a retried alert raised its incident a second time")
	}
	if got := repo.links["ALT000000003"]; got != testOpenIncident {
		t.Fatalf("alert linked to %q, want the incident the earlier attempt raised", got)
	}
}

// Two alerts of one fingerprint in one message share its arrival, so its tag: the second finds the incident the first
// raised, which already has an alert, and joins it as a repeat with a note.
func TestAlertProcessor_ASecondAlertOfTheMessageJoinsAsARepeat(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.byCorrelation["[fp:"+model.Fingerprint(firingAlert)[:12]+":1795593600123]"] = testOpenIncident
	repo.openByPrefix[firingPrefix] = testOpenIncident
	repo.links["ALT000000008"] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000009", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

	if repo.links["ALT000000009"] != testOpenIncident || len(creator.notes) != 1 || !strings.HasPrefix(*creator.notes[0].WorkNotes, "Duplicate alert received.") {
		t.Fatalf("links %v, notes %+v; want the second alert attached with a duplicate note", repo.links, creator.notes)
	}
}

// The incident an earlier attempt raised is open, so it is also the fingerprint's open incident: it is found by the
// alert's own tag first and linked as raised, never noted as a repeat of the alert that raised it.
func TestAlertProcessor_RecoversItsOwnCreateBeforeJoiningAsARepeat(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.byCorrelation["[fp:"+model.Fingerprint(firingAlert)[:12]+":1795593600123]"] = testOpenIncident
	repo.openByPrefix[firingPrefix] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000007", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

	if repo.links["ALT000000007"] != testOpenIncident || len(creator.notes) != 0 || len(creator.requests) != 0 {
		t.Fatalf("links %v, notes %d, creates %d; want the alert linked to the incident it raised, with no repeat note",
			repo.links, len(creator.notes), len(creator.requests))
	}
}

func TestAlertProcessor_ResolvingAlertWithNoOpenIncidentRaisesNothing(t *testing.T) {
	for _, severity := range []string{"ok", "Clear"} {
		repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
		p := newTestProcessor(true, repo, creator)
		a := firingAlert
		a.Severity = severity

		if err := decide(t, p, "ALT000000004", a); err != nil {
			t.Fatalf("severity %s: Decide = %v, want nil", severity, err)
		}

		if len(creator.requests) != 0 || len(creator.notes) != 0 || len(repo.links) != 0 {
			t.Fatalf("severity %s: creates %d, notes %d, links %v; want nothing raised, noted or linked", severity, len(creator.requests), len(creator.notes), repo.links)
		}
	}
}

// A redelivered message finds its alert already linked and does nothing again: no second incident, no second note.
func TestAlertProcessor_SkipsAnAlertAlreadyLinked(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.openByPrefix[firingPrefix] = testOpenIncident
	repo.links["ALT000000006"] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000006", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

	if len(creator.requests) != 0 || len(creator.notes) != 0 {
		t.Fatalf("creates %d, notes %d; want nothing for an alert already decided", len(creator.requests), len(creator.notes))
	}
}

func TestAlertProcessor_HybridLogsTheDecisionAndRaisesNothing(t *testing.T) {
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
			logs := captureLogs(t)
			repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
			a := firingAlert
			if tc.severity != "" {
				a.Severity = tc.severity
			}
			if tc.open {
				repo.openByPrefix[alertTagPrefix(model.Fingerprint(a))] = testOpenIncident
			}
			p := newTestProcessor(false, repo, creator)

			if err := decide(t, p, "ALT000000010", a); err != nil {
				t.Fatalf("Decide = %v, want nil", err)
			}

			if len(creator.requests) != 0 || len(creator.notes) != 0 || len(repo.links) != 0 {
				t.Fatalf("creates %d, notes %d, links %v; want hybrid to raise, note and link nothing", len(creator.requests), len(creator.notes), repo.links)
			}
			logged := logs.String()
			if !strings.Contains(logged, "shadowDecision="+tc.want) || !strings.Contains(logged, "incidentId="+tc.incident) {
				t.Fatalf("log %q, want shadow decision %s naming incident %q", logged, tc.want, tc.incident)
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
		if err := decide(t, p, "ALT00000002"+string(rune('0'+i)), a); err != nil {
			t.Fatalf("Decide = %v, want nil", err)
		}
	}

	if got := []string{creator.requests[0].ServiceID, creator.requests[1].ServiceID, creator.requests[2].ServiceID}; got[0] != "00000000-0000-4000-8000-0000000000d1" ||
		got[1] != got[0] || got[2] != testAlertDefaultService {
		t.Fatalf("services = %v, want checkout twice (any case) and the default service for an unknown name", got)
	}
	if repo.serviceReads != 2 {
		t.Fatalf("service reads = %d, want 2: the second checkout comes from the cache", repo.serviceReads)
	}
}

// A create that fails for a reason a retry can fix is returned, so the consumer retries it; nothing is linked.
func TestAlertProcessor_ReturnsAFailedCreateForRetry(t *testing.T) {
	repo := newFakeProcessorRepo()
	p := newTestProcessor(true, repo, &fakeIncidentCreator{err: errors.New("connection reset")})

	if err := decide(t, p, "ALT000000030", firingAlert); err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("Decide = %v, want the create error so the consumer retries", err)
	}
	if len(repo.links) != 0 {
		t.Fatalf("links = %v, want nothing linked after a failed create", repo.links)
	}
}

// What no retry fixes is logged and acknowledged, so it never holds the partition.
func TestAlertProcessor_AcknowledgesWhatNoRetryFixes(t *testing.T) {
	refused := newFakeProcessorRepo()
	p := newTestProcessor(true, refused, &fakeIncidentCreator{err: &apierror.ValidationError{Msg: "invalid serviceId"}})
	if err := decide(t, p, "ALT000000031", firingAlert); err != nil {
		t.Fatalf("refused create: Decide = %v, want nil", err)
	}

	missing := newFakeProcessorRepo()
	missing.missing["ALT000000032"] = true
	creator := &fakeIncidentCreator{}
	if err := decide(t, newTestProcessor(true, missing, creator), "ALT000000032", firingAlert); err != nil || len(creator.requests) != 0 {
		t.Fatalf("alert not stored: Decide = %v, creates %d; want it acknowledged with nothing raised", err, len(creator.requests))
	}

	unreadable := newFakeProcessorRepo()
	p = newTestProcessor(true, unreadable, &fakeIncidentCreator{})
	if err := p.Decide(context.Background(), domain.StoredAlert{ID: "ALT000000033", Alert: json.RawMessage(`["not","an","alert"]`)}); err != nil {
		t.Errorf("an unreadable alert: Decide = %v, want nil", err)
	}
	if len(unreadable.lockedFP) != 0 {
		t.Fatal("an unreadable alert took the fingerprint lock")
	}
}

func TestAlertProcessor_ReturnsADatabaseFailure(t *testing.T) {
	repo := newFakeProcessorRepo()
	repo.lockErr = errors.New("database down")
	if err := decide(t, newTestProcessor(true, repo, &fakeIncidentCreator{}), "ALT000000052", firingAlert); err == nil {
		t.Fatal("Decide = nil, want the database error so the consumer retries")
	}
}

// A note that fails for a reason a retry can fix rolls the attach back, so the retry attaches and notes again.
func TestAlertProcessor_AFailedNoteRollsTheAttachBack(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{noteErr: errors.New("incident service unavailable")}
	repo.openByPrefix[firingPrefix] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000040", firingAlert); err == nil {
		t.Fatal("Decide = nil, want the note error so the consumer retries")
	}
	if len(repo.links) != 0 {
		t.Fatalf("links = %v, want the attach rolled back with its note", repo.links)
	}
}

// A note the incident will never take (it is gone, or refuses it) is dropped; the alert stays attached.
func TestAlertProcessor_ARefusedNoteKeepsTheAttach(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{noteErr: &apierror.NotFoundError{Msg: "incident not found"}}
	repo.openByPrefix[firingPrefix] = testOpenIncident
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000041", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}
	if repo.links["ALT000000041"] != testOpenIncident {
		t.Fatalf("links = %v, want the alert kept on the open incident", repo.links)
	}
}

func TestAlertProcessor_AReFireSoonAfterAResolveOpensALinkedIncident(t *testing.T) {
	const resolved = "00000000-0000-4000-8000-0000000000cc"
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.resolvedByPrefix[firingPrefix] = resolved
	p := newTestProcessor(true, repo, creator)

	if err := decide(t, p, "ALT000000020", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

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
	if got := repo.links["ALT000000020"]; got != testNewIncident {
		t.Fatalf("alert linked to %q, want the new incident, not the resolved one", got)
	}
}

func TestAlertProcessor_AWindowOfZeroLinksNothing(t *testing.T) {
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.resolvedByPrefix[firingPrefix] = "00000000-0000-4000-8000-0000000000cc"
	p := newTestProcessor(true, repo, creator)
	p.cfg.RelatedIncidentWindow = 0

	if err := decide(t, p, "ALT000000021", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

	if repo.windowAsked || len(creator.requests) != 1 || creator.requests[0].ParentIncidentID != nil {
		t.Fatalf("window asked %v, creates %d; want one incident with no link and no lookup", repo.windowAsked, len(creator.requests))
	}
}

func TestAlertProcessor_AFiringAlertALaterAlertResolvedRaisesNothing(t *testing.T) {
	for _, live := range []bool{true, false} {
		logs := captureLogs(t)
		repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
		repo.resolvedLater = true
		p := newTestProcessor(live, repo, creator)

		if err := decide(t, p, "ALT000000022", firingAlert); err != nil {
			t.Fatalf("live %v: Decide = %v, want nil", live, err)
		}

		if len(creator.requests) != 0 || len(repo.links) != 0 {
			t.Fatalf("live %v: an alert already resolved by a later one raised or linked an incident", live)
		}
		// The later resolve is looked up by the alert's own fields, after the alert's stored arrival.
		if len(repo.resolvedLaterAsked) != 1 || repo.resolvedLaterAsked[0].UniqueIdentifier != "vm-1" || !repo.resolvedLaterSince.Equal(testAlertReceivedOn) {
			t.Fatalf("live %v: asked %+v since %s; want the alert's fields since its arrival", live, repo.resolvedLaterAsked, repo.resolvedLaterSince)
		}
		if !live && !strings.Contains(logs.String(), "shadowDecision="+domain.AlertShadowWouldIgnore) {
			t.Fatalf("hybrid log %q, want WOULD_IGNORE", logs.String())
		}
	}
}

func TestAlertProcessor_HybridLogsWouldRelateWithTheResolvedIncident(t *testing.T) {
	const resolved = "00000000-0000-4000-8000-0000000000cc"
	logs := captureLogs(t)
	repo, creator := newFakeProcessorRepo(), &fakeIncidentCreator{}
	repo.resolvedByPrefix[firingPrefix] = resolved
	p := newTestProcessor(false, repo, creator)

	if err := decide(t, p, "ALT000000023", firingAlert); err != nil {
		t.Fatalf("Decide = %v, want nil", err)
	}

	logged := logs.String()
	if len(creator.requests) != 0 || !strings.Contains(logged, "shadowDecision="+domain.AlertShadowWouldRelate) || !strings.Contains(logged, "incidentId="+resolved) {
		t.Fatalf("creates %d, log %q; want WOULD_RELATE naming the resolved incident, nothing raised", len(creator.requests), logged)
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

var testLinks = alertLinks{baseURL: testPortalBaseURL, relative: true}

func TestAlertRepeatNote(t *testing.T) {
	link := `<a href="https://csm.example.com/operations/alerts/ALT000000039">ALT000000039</a>`
	if got, want := alertRepeatNote(testLinks, "ALT000000039", firingAlert, false), "Duplicate alert received.<br>Alert: "+link+"<br>Metric: High CPU<br>Source: Azure"; got != want {
		t.Errorf("duplicate = %q, want alert-core's note with the alert linked: %q", got, want)
	}
	if got, want := alertRepeatNote(testLinks, "ALT000000039", model.Alert{MetricName: "<cpu>"}, true), "OK alert received.<br>Alert: "+link+"<br>Metric: &lt;cpu&gt;<br>Source: N/A"; got != want {
		t.Errorf("OK = %q, want %q", got, want)
	}
}

func TestAlertLink(t *testing.T) {
	if got, want := alertLink(alertLinks{baseURL: "https://csm.example.com/"}, "ALT000000001"), `<a href="https://csm.example.com/operations/alerts/ALT000000001">ALT000000001</a>`; got != want {
		t.Errorf("with a portal URL = %q, want %q", got, want)
	}
	// With no portal URL the link is the portal path, which opens the alert from the portal's own incident page.
	if got, want := alertLink(alertLinks{relative: true}, "ALT000000001"), `<a href="/operations/alerts/ALT000000001">ALT000000001</a>`; got != want {
		t.Errorf("without a portal URL = %q, want %q", got, want)
	}
	// A note mirrored to ServiceNow never carries a portal path: with no portal URL the id stays text.
	if got, want := alertLink(alertLinks{}, "ALT000000001"), "ALT000000001"; got != want {
		t.Errorf("mirrored, without a portal URL = %q, want the id as text %q", got, want)
	}
	if got := alertLink(testLinks, `ALT"1<x>`); strings.Contains(got, `"1<x>`) {
		t.Errorf("link = %q, want the id escaped in both the href and the text", got)
	}
}

func TestAlertCreationNote(t *testing.T) {
	if got, want := alertCreationNote(alertLinks{relative: true}, "ALT000000001", model.Alert{MetricName: "<cpu>"}, ""), `New alert received.<br>Alert: <a href="/operations/alerts/ALT000000001">ALT000000001</a><br>Metric: &lt;cpu&gt;<br>Source: N/A`; got != want {
		t.Errorf("without a portal URL = %q, want the alert linked by its portal path: %q", got, want)
	}
	got := alertCreationNote(testLinks, "ALT000000001", firingAlert, testOpenIncident)
	if !strings.HasPrefix(got, "New alert received.<br>Alert: <a href=") || !strings.Contains(got, "previous incident was resolved") {
		t.Errorf("linked creation note = %q, want the short note saying why the parent is linked", got)
	}
	for _, unwanted := range []string{"<table", "raw_payload", "95%"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("creation note = %q, want no alert table or raw payload (%q)", got, unwanted)
		}
	}
}
