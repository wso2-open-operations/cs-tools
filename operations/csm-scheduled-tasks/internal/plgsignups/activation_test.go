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

package plgsignups

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/moesif"
)

// firstSeen answers the activation read with fixed first-seen rows.
type firstSeen struct {
	rows      []moesif.FirstSeen
	truncated bool
	err       error
	q         moesif.FirstSeenQuery
	calls     int
}

func (f *firstSeen) FirstSeen(_ context.Context, q moesif.FirstSeenQuery) ([]moesif.FirstSeen, bool, error) {
	f.calls++
	f.q = q
	return f.rows, f.truncated, f.err
}

func seen(platform, company, at string) moesif.FirstSeen {
	t, _ := time.Parse(time.RFC3339, at)
	return moesif.FirstSeen{Group: platform, Company: company, At: t}
}

func activationOpts() ActivationOptions {
	return ActivationOptions{Events: DefaultActivationEvents, PlatformProducts: DefaultPlatformProducts, BatchSize: 2}
}

func syncWith(t *testing.T, fs FirstSeenSearcher, o ActivationOptions, ent *fakeEntity) error {
	t.Helper()
	return Activate(fs, ent, o, func() time.Time { return now })(context.Background())
}

func sent(ent *fakeEntity) map[string]Registration {
	got := map[string]Registration{}
	for _, b := range ent.batches {
		for _, r := range b {
			got[r.CompanyID+"/"+r.InitiatingProduct] = r
		}
	}
	return got
}

func TestActivationsSendOneRowPerOrganisationAndProduct(t *testing.T) {
	fs := &firstSeen{rows: []moesif.FirstSeen{
		seen("Agent Manager", "A", "2026-11-09T10:10:00Z"),
		seen("Integration Platform", "A", "2026-11-09T11:00:00Z"),
		seen("identity platform", "B", "2026-11-09T10:20:00Z"), // case-insensitive
		// Not usable: an unmapped platform and a row with no company.
		seen("Some Other Platform", "C", "2026-11-09T10:00:00Z"),
		seen("Agent Manager", "", "2026-11-09T10:00:00Z"),
	}}
	ent := &fakeEntity{}
	if err := syncWith(t, fs, activationOpts(), ent); err != nil {
		t.Fatalf("sync: %v", err)
	}
	q := fs.q
	if q.ActionField != "action_name.raw" || q.GroupField != "metadata.platform.raw" || q.CompanyField != "company_id.raw" || len(q.Actions) != 5 {
		t.Errorf("query = %+v, want the configured events grouped by metadata.platform and company", q)
	}
	// An activation can happen any time during the trial, so the read looks back that far, not over the sync window.
	if !q.To.Equal(now) || !q.From.Equal(now.AddDate(0, 0, -DefaultActivationTrialDays)) {
		t.Errorf("window = %s..%s, want the last %d days", q.From, q.To, DefaultActivationTrialDays)
	}
	got := sent(ent)
	if len(got) != 3 {
		t.Fatalf("activations = %+v, want A/agent-manager, A/integration-platform and B/identity-platform", got)
	}
	if am := got["A/agent-manager"]; !strings.HasPrefix(am.CreatedOn, "2026-11-09T10:10:00") {
		t.Errorf("A/agent-manager registered %s, want its first event (10:10)", am.CreatedOn)
	}
	for k, r := range got {
		if !r.ExistingOrganizationOnly || r.UserID != "" || r.Metadata != nil || r.ActivationTrialDays != DefaultActivationTrialDays {
			t.Errorf("%s = %+v; want existing-organisation-only, no user, no metadata, the trial length", k, r)
		}
	}
}

// The API Platform's admin console landing page is one of the console events, and its
// platform is mapped to the product.
func TestTheAPIPlatformConsoleEventActivatesItsProduct(t *testing.T) {
	found := false
	for _, e := range DefaultActivationEvents {
		found = found || e == "apip.admin.landing-page-open"
	}
	if !found {
		t.Fatalf("DefaultActivationEvents = %v, want apip.admin.landing-page-open", DefaultActivationEvents)
	}
	fs := &firstSeen{rows: []moesif.FirstSeen{seen("API Platform", "A", "2026-11-09T10:10:00Z")}}
	ent := &fakeEntity{}
	if err := syncWith(t, fs, activationOpts(), ent); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if got := sent(ent); len(got) != 1 || got["A/api-platform"].CompanyID != "A" {
		t.Errorf("sent = %+v, want A/api-platform", got)
	}
}

// A backfill reads further back than the trial, once; it never reads less than the trial.
func TestActivationBackfillWidensTheReadOnly(t *testing.T) {
	read := func(from time.Time) time.Time {
		fs := &firstSeen{}
		o := activationOpts()
		o.BackfillFrom = from
		if err := syncWith(t, fs, o, &fakeEntity{}); err != nil {
			t.Fatalf("sync: %v", err)
		}
		return fs.q.From
	}
	early := now.AddDate(0, 0, -200)
	if got := read(early); !got.Equal(early) {
		t.Errorf("a backfill from %s read from %s", early, got)
	}
	if got, want := read(time.Time{}), now.AddDate(0, 0, -DefaultActivationTrialDays); !got.Equal(want) {
		t.Errorf("no backfill read from %s, want %s", got, want)
	}
	if got, want := read(now.AddDate(0, 0, -3)), now.AddDate(0, 0, -DefaultActivationTrialDays); !got.Equal(want) {
		t.Errorf("a backfill date inside the trial read from %s, want the trial's %s", got, want)
	}
}

func TestTwoSpellingsOfOnePlatformKeepTheEarlierEvent(t *testing.T) {
	fs := &firstSeen{rows: []moesif.FirstSeen{
		seen("Identity Platform", "A", "2026-11-09T11:00:00Z"),
		seen("IAM", "A", "2026-11-09T10:15:00Z"),
	}}
	o := activationOpts()
	o.PlatformProducts = map[string]string{"Identity Platform": "identity-platform", "IAM": "identity-platform"}
	ent := &fakeEntity{}
	if err := syncWith(t, fs, o, ent); err != nil {
		t.Fatalf("sync: %v", err)
	}
	got := sent(ent)
	if len(got) != 1 || !strings.HasPrefix(got["A/identity-platform"].CreatedOn, "2026-11-09T10:15:00") {
		t.Errorf("sent = %+v, want one activation at the earlier time", got)
	}
}

func TestActivationResultsAreHandledByStatus(t *testing.T) {
	fs := &firstSeen{rows: []moesif.FirstSeen{
		seen("Agent Manager", "added", "2026-11-09T10:00:00Z"),
		seen("Agent Manager", "marked", "2026-11-09T10:01:00Z"),
		seen("Agent Manager", "unknown", "2026-11-09T10:05:00Z"),
		seen("Agent Manager", "bad", "2026-11-09T10:10:00Z"),
		seen("Agent Manager", "late", "2026-11-09T10:15:00Z"),
	}}
	ent := &fakeEntity{status: map[string]string{"added": "updated", "marked": "unchanged", "unknown": "skipped", "bad": "FAILED", "late": "expired"}}
	if err := syncWith(t, fs, activationOpts(), ent); err != nil {
		t.Fatalf("sync: %v", err)
	}
	// An unregistered company, an already marked product or one after the trial is not a failure; a refused one is recorded once.
	if len(ent.failures) != 1 || ent.failures[0].EventID != "activation:bad:agent-manager" || !strings.Contains(ent.failures[0].Failure, "FAILED") {
		t.Errorf("failures = %+v, want only the refused activation", ent.failures)
	}
}

func TestActivationEventsAndPlatformsAreConfigurable(t *testing.T) {
	fs := &firstSeen{rows: []moesif.FirstSeen{
		seen("API Platform", "A", "2026-11-09T10:00:00Z"),
		seen("Identity Platform", "A", "2026-11-09T10:00:00Z"), // not in this mapping
	}}
	o := activationOpts()
	o.Events = []string{"apip.console.session.start"}
	m, err := ParsePlatformProducts("API Platform=API-Platform, Agent Manager = agent-manager")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	o.PlatformProducts = m
	ent := &fakeEntity{}
	if err := syncWith(t, fs, o, ent); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(fs.q.Actions) != 1 || fs.q.Actions[0] != "apip.console.session.start" {
		t.Errorf("the read ignores the configured event: %+v", fs.q.Actions)
	}
	if got := sent(ent); len(got) != 1 || got["A/api-platform"].InitiatingProduct != "api-platform" {
		t.Errorf("sent = %+v, want one api-platform activation (key lower-cased)", got)
	}
}

func TestParsePlatformProductsRefusesWhatItCannotRead(t *testing.T) {
	for _, bad := range []string{"", "   ", "API Platform", "=api-platform", "API Platform="} {
		if _, err := ParsePlatformProducts(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestATruncatedActivationReadFailsAfterSendingWhatItRead(t *testing.T) {
	fs := &firstSeen{truncated: true, rows: []moesif.FirstSeen{seen("Agent Manager", "A", "2026-11-09T10:00:00Z")}}
	ent := &fakeEntity{}
	if err := syncWith(t, fs, activationOpts(), ent); err == nil || !strings.Contains(err.Error(), "PLG_MOESIF_SYNC_ACTIVATION_MAX_ORGANISATIONS") {
		t.Errorf("err = %v, want a refusal naming the setting", err)
	}
	if len(sent(ent)) != 1 {
		t.Errorf("sent = %+v, want what was read; the next run covers the rest", sent(ent))
	}
}

func TestAMoesifFailureFailsTheRun(t *testing.T) {
	fs := &firstSeen{err: moesif.ErrUnavailable}
	if err := syncWith(t, fs, activationOpts(), &fakeEntity{}); err == nil {
		t.Error("an unreachable Moesif did not fail the run")
	}
	if err := syncWith(t, nil, activationOpts(), &fakeEntity{}); err == nil {
		t.Error("a missing first-seen reader did not fail the run")
	}
}

func TestTheTrialLengthIsConfigurable(t *testing.T) {
	fs := &firstSeen{rows: []moesif.FirstSeen{seen("Agent Manager", "A", "2026-11-09T10:00:00Z")}}
	o := activationOpts()
	o.TrialDays = 14
	ent := &fakeEntity{}
	if err := syncWith(t, fs, o, ent); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if !fs.q.From.Equal(now.AddDate(0, 0, -14)) {
		t.Errorf("the read starts %s, want 14 days back", fs.q.From)
	}
	if got := sent(ent)["A/agent-manager"]; got.ActivationTrialDays != 14 {
		t.Errorf("sent trial days = %d, want 14", got.ActivationTrialDays)
	}
}
