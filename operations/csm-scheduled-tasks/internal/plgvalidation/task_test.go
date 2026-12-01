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

package plgvalidation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/moesif"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/plgactivity"
)

var now = time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)

type fakeMoesif struct {
	hits    []moesif.Hit
	queries []moesif.Query
	err     error
}

func (f *fakeMoesif) SearchEvents(_ context.Context, q moesif.Query) ([]moesif.Hit, bool, error) {
	f.queries = append(f.queries, q)
	return f.hits, false, f.err
}

type fakeEntity struct {
	items   []QueueItem
	applied map[string]ApplyRequest
	fail    map[string]error
}

func (f *fakeEntity) Queue(context.Context, string, time.Time, int) ([]QueueItem, error) {
	return f.items, nil
}

func (f *fakeEntity) Apply(_ context.Context, id string, req ApplyRequest) (ApplyResult, error) {
	if err := f.fail[id]; err != nil {
		return ApplyResult{}, err
	}
	f.applied[id] = req
	return ApplyResult{Written: []string{codeInitiate}, Abandoned: req.Abandon}, nil
}

func hit(company string, at time.Time, action string) moesif.Hit {
	return moesif.Hit{Source: map[string]any{
		"company_id": company, "request.time": at.Format("2006-01-02T15:04:05.000"),
		"action_name": action,
	}}
}

func TestRunWritesEachPairing(t *testing.T) {
	reg := now.Add(-24 * time.Hour)
	disposable := "DISPOSABLE"
	ent := &fakeEntity{
		items: []QueueItem{
			{OrgPlatformID: "p-active", CompanyID: "c1", RegisteredOn: reg},
			{OrgPlatformID: "p-quiet", CompanyID: "c2", RegisteredOn: reg},
			{OrgPlatformID: "p-disposable", CompanyID: "c3", RegisteredOn: reg, EmailClassification: &disposable},
		},
		applied: map[string]ApplyRequest{},
	}
	var hits []moesif.Hit
	for i := range 20 {
		hits = append(hits, hit("c1", reg.Add(time.Duration(i)*time.Minute), "created-agent"))
	}
	hits = append(hits,
		hit("c1", reg.Add(-time.Hour), "created-agent"),       // before signup
		hit("c1", reg.Add(13*time.Hour), "created-agent"),     // after the window
		hit("c2", reg.Add(time.Minute), "registered-gateway"), // platform setup
	)
	src := &fakeMoesif{hits: hits}
	opts := Options{Products: []string{"AGENT_PLATFORM"}, Window: 12 * time.Hour, Grace: 24 * time.Hour}
	if err := Run(src, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}

	if len(src.queries) != 1 || !src.queries[0].To.Equal(reg.Add(12*time.Hour)) {
		t.Fatalf("queries = %+v, want one ending with the window", src.queries)
	}
	active := ent.applied["p-active"]
	if got := value(active, codeOutcome); got != OutcomeEligible || active.Abandon || !active.Promote {
		t.Errorf("active: outcome %q abandon %v promote %v; want eligible and promoted", got, active.Abandon, active.Promote)
	}
	if got := value(active, codeLevel); got != LevelHigh || active.Summary.EventCount != 20 {
		t.Errorf("active: level %q events %d", got, active.Summary.EventCount)
	}
	quiet := ent.applied["p-quiet"]
	if got := value(quiet, codeOutcome); got != OutcomeMonitor || value(quiet, codeLevel) != LevelNone || quiet.Summary.EventCount != 1 {
		t.Errorf("quiet: outcome %q level %q events %d", got, value(quiet, codeLevel), quiet.Summary.EventCount)
	}
	if quiet.Promote {
		t.Error("quiet: a MONITOR pairing must not be promoted")
	}
	if v := find(quiet, codeSession); v.NumberValue != nil {
		t.Errorf("quiet: session %v, want cleared", *v.NumberValue)
	}
	if d := ent.applied["p-disposable"]; value(d, codeOutcome) != OutcomeExcluded || !d.Abandon || d.Promote {
		t.Errorf("disposable: outcome %q abandon %v promote %v", value(d, codeOutcome), d.Abandon, d.Promote)
	}
}

func TestRunDryRunWritesNothing(t *testing.T) {
	ent := &fakeEntity{items: []QueueItem{{OrgPlatformID: "p", CompanyID: "c", RegisteredOn: now}}, applied: map[string]ApplyRequest{}}
	opts := Options{Products: []string{"AGENT_PLATFORM"}, Window: 72 * time.Hour, DryRun: true}
	if err := Run(&fakeMoesif{}, ent, opts, func() time.Time { return now })(context.Background()); err != nil || len(ent.applied) != 0 {
		t.Fatalf("err = %v, applied = %d", err, len(ent.applied))
	}
}

func TestRunFailures(t *testing.T) {
	items := []QueueItem{{OrgPlatformID: "p1", CompanyID: "c", RegisteredOn: now}, {OrgPlatformID: "p2", CompanyID: "c", RegisteredOn: now}}
	opts := Options{Products: []string{"AGENT_PLATFORM"}, Window: 72 * time.Hour}
	clock := func() time.Time { return now }

	ent := &fakeEntity{items: items, applied: map[string]ApplyRequest{}, fail: map[string]error{"p1": &apierror.Error{StatusCode: 500}}}
	if err := Run(&fakeMoesif{}, ent, opts, clock)(context.Background()); err == nil || len(ent.applied) != 1 {
		t.Errorf("one failed write: err = %v, applied = %d; want an error and the other written", err, len(ent.applied))
	}

	noPlaybook := &apierror.Error{StatusCode: 404, Body: `{"message":"no active registration playbook for this product"}`}
	ent = &fakeEntity{items: items, applied: map[string]ApplyRequest{}, fail: map[string]error{"p1": noPlaybook}}
	if err := Run(&fakeMoesif{}, ent, opts, clock)(context.Background()); err != nil || len(ent.applied) != 0 {
		t.Errorf("no playbook: err = %v, applied = %d; want the product skipped quietly", err, len(ent.applied))
	}

	ent = &fakeEntity{items: items, applied: map[string]ApplyRequest{}}
	if err := Run(&fakeMoesif{err: errors.New("down")}, ent, opts, clock)(context.Background()); err == nil || len(ent.applied) != 0 {
		t.Errorf("Moesif down: err = %v, applied = %d", err, len(ent.applied))
	}
}

func TestDecideLevels(t *testing.T) {
	th := Thresholds{Eligible: 10, Moderate: 5}
	corporate := "CORPORATE"
	for _, c := range []struct {
		actions        int
		class          *string
		level, outcome string
	}{
		{0, nil, LevelNone, OutcomeMonitor},
		{4, nil, LevelLow, OutcomeMonitor},
		{5, nil, LevelModerate, OutcomeMonitor},
		{9, nil, LevelModerate, OutcomeMonitor},
		{10, nil, LevelHigh, OutcomeEligible},
		{0, &corporate, LevelNone, OutcomeEligible},
	} {
		values, outcome, _ := Decide(plgactivity.Activity{Actions: c.actions}, c.class, th)
		req := ApplyRequest{Values: values}
		if value(req, codeLevel) != c.level || outcome != c.outcome {
			t.Errorf("%d actions: level %q outcome %q, want %q %q", c.actions, value(req, codeLevel), outcome, c.level, c.outcome)
		}
	}
}

func find(req ApplyRequest, code string) Value {
	for _, v := range req.Values {
		if v.Code == code {
			return v
		}
	}
	return Value{}
}

func value(req ApplyRequest, code string) string {
	if v := find(req, code); v.TextValue != nil {
		return *v.TextValue
	}
	return ""
}

type fakeDirectory map[string]string

func (f fakeDirectory) UserEmail(_ context.Context, _, userID string) (string, error) {
	if email, ok := f[userID]; ok {
		return email, nil
	}
	return "", errors.New("status 404")
}

type fakeClassifier struct {
	answers map[string]string
	asked   []string
}

func (f *fakeClassifier) Classify(_ context.Context, domain string) (string, error) {
	f.asked = append(f.asked, domain)
	if c, ok := f.answers[domain]; ok {
		return c, nil
	}
	return "", errors.New("status 502")
}

func TestRunClassifiesTheOwnersDomain(t *testing.T) {
	user := func(id string) *string { return &id }
	personal, unknown := "PERSONAL", "UNKNOWN"
	ent := &fakeEntity{
		items: []QueueItem{
			{OrgPlatformID: "p-corp", CompanyID: "c1", OwnerUserID: user("u-corp"), RegisteredOn: now},
			{OrgPlatformID: "p-role", CompanyID: "c2", OwnerUserID: user("u-role"), RegisteredOn: now},
			{OrgPlatformID: "p-known", CompanyID: "c3", OwnerUserID: user("u-corp"), RegisteredOn: now, EmailClassification: &personal},
			{OrgPlatformID: "p-unknown", CompanyID: "c4", OwnerUserID: user("u-corp"), RegisteredOn: now, EmailClassification: &unknown},
			{OrgPlatformID: "p-lost", CompanyID: "c5", OwnerUserID: user("u-missing"), RegisteredOn: now},
		},
		applied: map[string]ApplyRequest{},
	}
	cls := &fakeClassifier{answers: map[string]string{"acme.example": "CORPORATE", "gmail.com": "PERSONAL"}}
	opts := Options{
		Products: []string{"AGENT_PLATFORM"}, Window: 12 * time.Hour,
		Directory:  fakeDirectory{"u-corp": "Jane@Acme.example", "u-role": "test+1@gmail.com"},
		Classifier: cls,
	}
	if err := Run(&fakeMoesif{}, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}

	for id, want := range map[string]struct{ class, outcome string }{
		"p-corp":    {"CORPORATE", OutcomeEligible},
		"p-role":    {"DISPOSABLE", OutcomeExcluded},
		"p-known":   {"", OutcomeMonitor}, // already classified: not asked, not rewritten
		"p-unknown": {"", OutcomeMonitor}, // UNKNOWN is final: not asked again, not rewritten
		"p-lost":    {"", OutcomeMonitor}, // lookup failed: left for the next run
	} {
		req := ent.applied[id]
		if got := value(req, codeClass); got != want.class || value(req, codeOutcome) != want.outcome {
			t.Errorf("%s: class %q outcome %q, want %q %q", id, got, value(req, codeOutcome), want.class, want.outcome)
		}
	}
	if !ent.applied["p-role"].Abandon {
		t.Error("p-role: a role mailbox on a free provider should be excluded and abandoned")
	}
	for _, d := range cls.asked {
		if d != "acme.example" && d != "gmail.com" {
			t.Errorf("classifier asked %q: only the lower-cased domain may be sent", d)
		}
	}
	if len(cls.asked) != 2 {
		t.Errorf("classifier asked %d times, want 2 (corporate and role mailbox; UNKNOWN is not asked again)", len(cls.asked))
	}
}

func TestSplitEmail(t *testing.T) {
	for email, want := range map[string]struct {
		domain   string
		role, ok bool
	}{
		"Jane@Acme.example":  {"acme.example", false, true},
		"admin@acme.example": {"acme.example", true, true},
		"test+42@gmail.com":  {"gmail.com", true, true},
		"qa2@gmail.com":      {"gmail.com", true, true},
		"testa@gmail.com":    {"gmail.com", false, true},
		"no-at-sign":         {"", false, false},
		"jane@@wso2.com":     {"", false, false},
		"a@b@wso2.com":       {"", false, false},
		"trailing@":          {"", false, false},
	} {
		d, role, ok := splitEmail(email)
		if d != want.domain || role != want.role || ok != want.ok {
			t.Errorf("%s: %q %v %v, want %+v", email, d, role, ok, want)
		}
	}
}

func TestRunRefusesAZeroWindow(t *testing.T) {
	ent := &fakeEntity{items: []QueueItem{{OrgPlatformID: "p", CompanyID: "c", RegisteredOn: now}}, applied: map[string]ApplyRequest{}}
	err := Run(&fakeMoesif{}, ent, Options{Products: []string{"AGENT_PLATFORM"}}, func() time.Time { return now })(context.Background())
	if err == nil || len(ent.applied) != 0 {
		t.Fatalf("err = %v, applied = %d; want a refusal before any write", err, len(ent.applied))
	}
}

// staleEntity answers every write as a withdrawn exclusion.
type staleEntity struct{ fakeEntity }

func (f *staleEntity) Apply(_ context.Context, id string, req ApplyRequest) (ApplyResult, error) {
	f.applied[id] = req
	return ApplyResult{Stale: true}, nil
}

func TestAStaleExclusionIsNotAFailure(t *testing.T) {
	disposable := "DISPOSABLE"
	ent := &staleEntity{fakeEntity{
		items:   []QueueItem{{OrgPlatformID: "p", CompanyID: "c", RegisteredOn: now, EmailClassification: &disposable}},
		applied: map[string]ApplyRequest{},
	}}
	opts := Options{Products: []string{"AGENT_PLATFORM"}, Window: 12 * time.Hour}
	if err := Run(&fakeMoesif{}, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatalf("a stale answer failed the run: %v", err)
	}
}

func TestEveryPlatformReadsItsActionFromActionName(t *testing.T) {
	reg := now.Add(-24 * time.Hour)
	for product, want := range map[string]struct{ platform, action string }{
		"AGENT_PLATFORM":       {"Agent Manager", "amp.console.onboarding.wizard-step-viewed"},
		"IAM":                  {"Identity Platform", "identity-platform.organization.overview-view"},
		"API_PLATFORM":         {"API Platform", "apip.admin.landing-page-open"},
		"INTEGRATION_PLATFORM": {"Integration Platform", "integration-platform.console.navigation.page-view"},
	} {
		ent := &fakeEntity{items: []QueueItem{{OrgPlatformID: "p", CompanyID: "c1", RegisteredOn: reg}}, applied: map[string]ApplyRequest{}}
		var hits []moesif.Hit
		for i := range 6 {
			hits = append(hits, moesif.Hit{Source: map[string]any{
				"company_id": "c1", "request.time": reg.Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:05.000"),
				"action_name": want.action,
			}})
		}
		// An account event on the same company is counted as an event, not as work.
		hits = append(hits, moesif.Hit{Source: map[string]any{
			"company_id": "c1", "request.time": reg.Add(time.Minute).Format("2006-01-02T15:04:05.000"),
			"action_name": "cloud-core.billing.select-subscription-plan",
		}})
		src := &fakeMoesif{hits: hits}
		opts := Options{Products: []string{product}, Window: 12 * time.Hour, Grace: 24 * time.Hour,
			Thresholds: Thresholds{Eligible: 10, Moderate: 5}}
		if err := Run(src, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
			t.Fatalf("%s: %v", product, err)
		}
		raw := fmt.Sprint(src.queries[0].Filter)
		if !strings.Contains(raw, want.platform) || !strings.Contains(raw, "action_name") {
			t.Errorf("%s: filter %s does not select platform %q on action_name", product, raw, want.platform)
		}
		if got := strings.Join(src.queries[0].Fields, ","); !strings.Contains(got, "action_name") || strings.Contains(got, "metadata.action") {
			t.Errorf("%s: fields = %s", product, got)
		}
		applied := ent.applied["p"]
		if applied.Summary.EventCount != 7 || value(applied, codeLevel) != LevelModerate {
			t.Errorf("%s: events %d level %q; want 7 events, 6 actions = MODERATE", product, applied.Summary.EventCount, value(applied, codeLevel))
		}
	}
}

func TestCanClassifyNeedsBothClientsAndAnOwner(t *testing.T) {
	owner := "u-corp"
	on := Options{Directory: fakeDirectory{}, Classifier: &fakeClassifier{}}
	cases := []struct {
		name string
		opts Options
		item QueueItem
		want bool
	}{
		{"on, with an owner", on, QueueItem{OwnerUserID: &owner}, true},
		{"no owner", on, QueueItem{}, false},
		{"no directory", Options{Classifier: &fakeClassifier{}}, QueueItem{OwnerUserID: &owner}, false},
		{"no classifier", Options{Directory: fakeDirectory{}}, QueueItem{OwnerUserID: &owner}, false},
	}
	for _, tc := range cases {
		if got := canClassify(tc.opts, tc.item); got != tc.want {
			t.Errorf("%s: canClassify = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A registration is checked against every platform, whatever it entered through, so
// a Cloud signup (no platform of its own) is validated by its work on any of them.
func TestCloudRegistrationIsReadAgainstEveryPlatform(t *testing.T) {
	reg := now.Add(-24 * time.Hour)
	ent := &fakeEntity{items: []QueueItem{{OrgPlatformID: "p", CompanyID: "c1", RegisteredOn: reg}}, applied: map[string]ApplyRequest{}}
	var hits []moesif.Hit
	for i := range 10 {
		hits = append(hits, moesif.Hit{Source: map[string]any{
			"company_id": "c1", "request.time": reg.Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:05.000"),
			"action_name": "apip.admin.landing-page-open",
		}})
	}
	src := &fakeMoesif{hits: hits}
	opts := Options{Products: []string{CloudProduct}, Window: 12 * time.Hour, Grace: 24 * time.Hour,
		Thresholds: Thresholds{Eligible: 10, Moderate: 5}}
	if err := Run(src, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprint(src.queries[0].Filter)
	for _, platform := range Platforms {
		if !strings.Contains(raw, platform) {
			t.Errorf("filter %s does not select platform %q", raw, platform)
		}
	}
	if got := value(ent.applied["p"], codeOutcome); got != OutcomeEligible {
		t.Errorf("outcome = %q, want ELIGIBLE from 10 actions on another platform", got)
	}
	if !KnownProduct(CloudProduct) || KnownProduct("ENG_PLATFORM") {
		t.Error("only the four platform products and the Cloud product can be validated")
	}
}

// overflowMoesif reports "more" for any query naming more than maxIDs companies,
// or any query naming a company in always.
type overflowMoesif struct {
	maxIDs  int
	always  map[string]bool
	hits    []moesif.Hit
	queries [][]string
}

func queryIDs(q moesif.Query) []string {
	must := q.Filter["bool"].(map[string]any)["must"].([]map[string]any)
	return must[1]["terms"].(map[string]any)["company_id.raw"].([]string)
}

func (f *overflowMoesif) SearchEvents(_ context.Context, q moesif.Query) ([]moesif.Hit, bool, error) {
	ids := queryIDs(q)
	f.queries = append(f.queries, ids)
	if len(ids) > f.maxIDs {
		return nil, true, nil
	}
	var out []moesif.Hit
	more := false
	for _, id := range ids {
		if f.always[id] {
			if len(ids) > 1 {
				return nil, true, nil
			}
			more = true // a single company: the partial hits come with more
		}
		for _, h := range f.hits {
			if moesif.Text(h.Source, "company_id") == id {
				out = append(out, h)
			}
		}
	}
	return out, more, nil
}

func TestAnOverflowingBatchIsSplitAndRead(t *testing.T) {
	var items []QueueItem
	var hits []moesif.Hit
	for i := range 5 {
		c := fmt.Sprintf("c%d", i)
		items = append(items, QueueItem{OrgPlatformID: "p" + c, CompanyID: c, RegisteredOn: now.Add(-6 * time.Hour)})
		hits = append(hits, hit(c, now.Add(-5*time.Hour), "created-agent"))
	}
	src := &overflowMoesif{maxIDs: 2, hits: hits}
	ent := &fakeEntity{items: items, applied: map[string]ApplyRequest{}}
	opts := Options{Products: []string{"AGENT_PLATFORM"}, Window: 12 * time.Hour}
	if err := Run(src, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(ent.applied) != 5 {
		t.Fatalf("applied %d pairings, want all 5", len(ent.applied))
	}
	for id, req := range ent.applied {
		if req.Summary.EventCount != 1 {
			t.Errorf("%s: %d events, want 1 (no loss, no double counting)", id, req.Summary.EventCount)
		}
	}
	if len(src.queries[0]) != 5 || len(src.queries) < 3 {
		t.Errorf("queries = %v, want the full batch first and then smaller ones", src.queries)
	}
}

func TestASingleOverflowingCompanyIsWrittenFromThePartialRead(t *testing.T) {
	items := []QueueItem{
		{OrgPlatformID: "p-big", CompanyID: "big", RegisteredOn: now.Add(-6 * time.Hour)},
		{OrgPlatformID: "p-ok", CompanyID: "ok", RegisteredOn: now.Add(-6 * time.Hour)},
	}
	src := &overflowMoesif{maxIDs: 10, always: map[string]bool{"big": true}, hits: []moesif.Hit{
		hit("ok", now.Add(-5*time.Hour), "created-agent"),
		hit("big", now.Add(-5*time.Hour), "created-agent"),
		hit("big", now.Add(-4*time.Hour), "created-agent"),
	}}
	ent := &fakeEntity{items: items, applied: map[string]ApplyRequest{}}
	opts := Options{Products: []string{"AGENT_PLATFORM"}, Window: 12 * time.Hour}
	if err := Run(src, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatalf("run: %v, want no failure for an overflowing company", err)
	}
	if got := ent.applied["p-big"].Summary.EventCount; got != 2 {
		t.Errorf("p-big: %d events, want the 2 of the partial read written", got)
	}
	if ent.applied["p-ok"].Summary.EventCount != 1 {
		t.Errorf("p-ok: %d events, want 1", ent.applied["p-ok"].Summary.EventCount)
	}
}

// Dry run reads no Directory, makes no AI call and spends none of the cap.
func TestRunDryRunDoesNotClassify(t *testing.T) {
	user := "u"
	ent := &fakeEntity{items: []QueueItem{{OrgPlatformID: "p", CompanyID: "c", OwnerUserID: &user, RegisteredOn: now}}, applied: map[string]ApplyRequest{}}
	dir := &countingDirectory{}
	cls := &fakeClassifier{answers: map[string]string{"acme.example": "CORPORATE"}}
	opts := Options{Products: []string{"AGENT_PLATFORM"}, Window: 12 * time.Hour, DryRun: true, Directory: dir, Classifier: cls}
	if err := Run(&fakeMoesif{}, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatal(err)
	}
	if dir.calls != 0 || len(cls.asked) != 0 || len(ent.applied) != 0 {
		t.Errorf("directory %d, classifier %d, applied %d; want none in dry run", dir.calls, len(cls.asked), len(ent.applied))
	}
}

type countingDirectory struct{ calls int }

func (d *countingDirectory) UserEmail(context.Context, string, string) (string, error) {
	d.calls++
	return "a@acme.example", nil
}

// throttleClassifier answers 429 from its nth call on.
type throttleClassifier struct{ calls, from int }

func (c *throttleClassifier) Classify(context.Context, string) (string, error) {
	c.calls++
	if c.calls >= c.from {
		return "", fmt.Errorf("csm ai service: status 429: %w", ErrThrottled)
	}
	return "CORPORATE", nil
}

func TestThrottledClassificationStopsForTheRun(t *testing.T) {
	user := "u"
	var items []QueueItem
	for i := range 5 {
		items = append(items, QueueItem{OrgPlatformID: fmt.Sprintf("p%d", i), CompanyID: fmt.Sprintf("c%d", i), OwnerUserID: &user, RegisteredOn: now})
	}
	ent := &fakeEntity{items: items, applied: map[string]ApplyRequest{}}
	cls := &throttleClassifier{from: 2}
	dir := &countingDirectory{}
	opts := Options{Products: []string{"AGENT_PLATFORM", "IAM"}, Window: 12 * time.Hour, Directory: dir, Classifier: cls}
	if err := Run(&fakeMoesif{}, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatalf("run: %v, want a throttled classification not to fail the run", err)
	}
	if cls.calls != 2 || dir.calls != 2 {
		t.Errorf("classifier %d, directory %d calls, want 2 each (none after the 429, across products)", cls.calls, dir.calls)
	}
	if len(ent.applied) != 5 {
		t.Errorf("applied %d, want every validation still written", len(ent.applied))
	}
}

func TestClassificationIsCappedPerRunAcrossProducts(t *testing.T) {
	user := "u"
	var items []QueueItem
	for i := range 3 {
		items = append(items, QueueItem{OrgPlatformID: fmt.Sprintf("p%d", i), CompanyID: fmt.Sprintf("c%d", i), OwnerUserID: &user, RegisteredOn: now})
	}
	ent := &fakeEntity{items: items, applied: map[string]ApplyRequest{}}
	cls := &fakeClassifier{answers: map[string]string{"acme.example": "CORPORATE"}}
	opts := Options{
		Products: []string{"AGENT_PLATFORM", "IAM"}, Window: 12 * time.Hour, ClassifyMaxPerRun: 4,
		Directory: fakeDirectory{"u": "a@acme.example"}, Classifier: cls,
	}
	if err := Run(&fakeMoesif{}, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	// 6 pairings across the two products, 4 attempts allowed; the rest are still written.
	if len(cls.asked) != 4 {
		t.Errorf("classifier asked %d times, want the cap of 4", len(cls.asked))
	}
	if len(ent.applied) != 3 {
		t.Errorf("applied %d, want all pairings written", len(ent.applied))
	}
}

func TestClassificationCapDefaults(t *testing.T) {
	user := "u"
	var items []QueueItem
	for i := range DefaultClassifyMaxPerRun + 5 {
		items = append(items, QueueItem{OrgPlatformID: fmt.Sprintf("p%d", i), CompanyID: "c", OwnerUserID: &user, RegisteredOn: now})
	}
	ent := &fakeEntity{items: items, applied: map[string]ApplyRequest{}}
	cls := &fakeClassifier{answers: map[string]string{"acme.example": "CORPORATE"}}
	opts := Options{Products: []string{"AGENT_PLATFORM"}, Window: 12 * time.Hour, Directory: fakeDirectory{"u": "a@acme.example"}, Classifier: cls}
	if err := Run(&fakeMoesif{}, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(cls.asked) != DefaultClassifyMaxPerRun {
		t.Errorf("asked %d, want default cap %d", len(cls.asked), DefaultClassifyMaxPerRun)
	}
}

// regionDirectory records the region each lookup was sent for.
type regionDirectory struct{ regions []string }

func (d *regionDirectory) UserEmail(_ context.Context, region, _ string) (string, error) {
	d.regions = append(d.regions, region)
	return "a@acme.example", nil
}

func TestRunSendsTheOrganisationsRegionToTheDirectory(t *testing.T) {
	user, eu := "u-1", "eu"
	ent := &fakeEntity{
		items: []QueueItem{
			{OrgPlatformID: "p-eu", CompanyID: "c1", OwnerUserID: &user, RegisteredOn: now, Region: &eu},
			{OrgPlatformID: "p-none", CompanyID: "c2", OwnerUserID: &user, RegisteredOn: now},
		},
		applied: map[string]ApplyRequest{},
	}
	dir := &regionDirectory{}
	opts := Options{
		Products: []string{"AGENT_PLATFORM"}, Window: 12 * time.Hour, Directory: dir,
		Classifier: &fakeClassifier{answers: map[string]string{"acme.example": "CORPORATE"}},
	}
	if err := Run(&fakeMoesif{}, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(dir.regions) != 2 || dir.regions[0] != "eu" || dir.regions[1] != "" {
		t.Errorf("regions sent = %q, want [eu and none]", dir.regions)
	}
}

// An eligible pairing whose owner's email is still to be classified is not promoted:
// a promoted pairing leaves the queue, so an internal or disposable one would never be excluded.
func TestEligibleIsPromotedOnlyOnceTheClassificationIsKnown(t *testing.T) {
	user := func(id string) *string { return &id }
	reg := now.Add(-24 * time.Hour)
	ent := &fakeEntity{
		items: []QueueItem{
			{OrgPlatformID: "p-corp", CompanyID: "c1", OwnerUserID: user("u-corp"), RegisteredOn: reg},
			{OrgPlatformID: "p-lost", CompanyID: "c2", OwnerUserID: user("u-missing"), RegisteredOn: reg},
			{OrgPlatformID: "p-internal", CompanyID: "c3", OwnerUserID: user("u-staff"), RegisteredOn: reg},
		},
		applied: map[string]ApplyRequest{},
	}
	// Every company is busy, so each is eligible by activity alone.
	var hits []moesif.Hit
	for _, c := range []string{"c1", "c2", "c3"} {
		for i := range 20 {
			hits = append(hits, hit(c, reg.Add(time.Duration(i)*time.Minute), "created-agent"))
		}
	}
	opts := Options{
		Products: []string{"AGENT_PLATFORM"}, Window: 12 * time.Hour,
		Directory:  fakeDirectory{"u-corp": "jane@acme.example", "u-staff": "dev@choreolabs.com"},
		Classifier: &fakeClassifier{answers: map[string]string{"acme.example": "CORPORATE", "choreolabs.com": "INTERNAL"}},
	}
	if err := Run(&fakeMoesif{hits: hits}, ent, opts, func() time.Time { return now })(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if r := ent.applied["p-corp"]; value(r, codeOutcome) != OutcomeEligible || !r.Promote {
		t.Errorf("p-corp: outcome %q promote %v; want eligible and promoted", value(r, codeOutcome), r.Promote)
	}
	if r := ent.applied["p-lost"]; value(r, codeOutcome) != OutcomeEligible || r.Promote {
		t.Errorf("p-lost: outcome %q promote %v; want eligible but waiting for its classification", value(r, codeOutcome), r.Promote)
	}
	if r := ent.applied["p-internal"]; value(r, codeOutcome) != OutcomeExcluded || !r.Abandon || r.Promote {
		t.Errorf("p-internal: outcome %q abandon %v promote %v; want excluded and abandoned", value(r, codeOutcome), r.Abandon, r.Promote)
	}
}
