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

package acpexcludedreport

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func sp(s string) *string { return &s }

func TestReason(t *testing.T) {
	for _, tc := range []struct {
		name    string
		columns [3]*string
		state   string
		want    string
	}{
		{"subscription end date suspended", [3]*string{}, `{"based_on_subscription_end_date":{"event_type":"suspend"}}`, "Suspended: subscription end date"},
		{"invoice suspended", [3]*string{}, `{"based_on_due_invoices":{"event_type":"suspend"}}`, "Suspended: unpaid invoice"},
		{"compliance suspended by action result", [3]*string{}, `{"based_on_compliance":{"event_type":"open","actionSuspendProject":"SUCCESSFUL"}}`, "Suspended: compliance"},
		{"two undated tracks keep the fixed order", [3]*string{}, `{"based_on_due_invoices":{"event_type":"suspend"},"based_on_subscription_end_date":{"event_type":"suspend"}}`, "Suspended: subscription end date, unpaid invoice"},
		{"latest dated suspension wins", [3]*string{}, `{"based_on_subscription_end_date":{"event_type":"suspend","suspended_on":"2026-01-10"},"based_on_due_invoices":{"event_type":"suspend","suspended_on":"2026-03-05"}}`, "Suspended: unpaid invoice"},
		{"same date lists both", [3]*string{}, `{"based_on_subscription_end_date":{"event_type":"suspend","suspended_on":"2026-03-05"},"based_on_due_invoices":{"event_type":"suspend","suspended_on":"2026-03-05"}}`, "Suspended: subscription end date, unpaid invoice"},
		{"undated track is kept beside a dated one", [3]*string{nil, nil, sp("Suspended")}, `{"based_on_subscription_end_date":{"event_type":"suspend","suspended_on":"2026-01-10"}}`, "Suspended: subscription end date, compliance"},
		{"bad date is treated as undated", [3]*string{}, `{"based_on_subscription_end_date":{"event_type":"suspend","suspended_on":"soon"},"based_on_due_invoices":{"event_type":"suspend","suspended_on":"2026-03-05"}}`, "Suspended: subscription end date, unpaid invoice"},
		{"reopened project keeps the recorded suspension", [3]*string{sp("Open"), nil, nil}, `{"based_on_subscription_end_date":{"event_type":"suspend","actionSuspendProject":"SUCCESSFUL"}}`, "Suspended: subscription end date"},
		{"suspend with a failed action, open column, is not a suspension", [3]*string{sp("Open"), nil, nil}, `{"based_on_subscription_end_date":{"event_type":"suspend","actionSuspendProject":"FAILED"}}`, "Never suspended"},
		{"suspend with a failed action is not listed beside a real one", [3]*string{}, `{"based_on_subscription_end_date":{"event_type":"suspend","actionSuspendProject":"FAILED"},"based_on_due_invoices":{"event_type":"suspend"}}`, "Suspended: unpaid invoice"},
		{"suspend with a failed action but a Suspended column still counts", [3]*string{sp("Suspended"), nil, nil}, `{"based_on_subscription_end_date":{"event_type":"suspend","actionSuspendProject":"FAILED"}}`, "Suspended: subscription end date"},
		{"notice is not a suspension", [3]*string{}, `{"based_on_subscription_end_date":{"event_type":"suspend_notice"}}`, "Never suspended"},
		{"failed suspend action is not a suspension", [3]*string{}, `{"based_on_compliance":{"event_type":"open","actionSuspendProject":"FAILED"}}`, "Never suspended"},
		{"all open", [3]*string{}, `{"based_on_subscription_end_date":{"event_type":"open"},"based_on_due_invoices":{"event_type":"open"}}`, "Never suspended"},
		{"per-track column backs a track", [3]*string{sp("Closed"), nil, nil}, ``, "Suspended: subscription end date"},
		{"column and blob agree", [3]*string{nil, sp("suspended"), nil}, `{"based_on_due_invoices":{"event_type":"suspend"}}`, "Suspended: unpaid invoice"},
		{"open columns, no state", [3]*string{sp("Open"), sp("Open"), nil}, ``, "Reason not recorded"},
		{"empty state", [3]*string{}, ``, "Reason not recorded"},
		{"empty object", [3]*string{}, `{}`, "Reason not recorded"},
		{"null", [3]*string{}, `null`, "Reason not recorded"},
		{"unparseable state", [3]*string{}, `"text"`, "Reason not recorded"},
		{"unrecognised keys only", [3]*string{}, `{"something_else":{"event_type":"suspend"}}`, "Never suspended"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Reason(tc.columns[0], tc.columns[1], tc.columns[2], json.RawMessage(tc.state))
			if got != tc.want {
				t.Errorf("Reason = %q, want %q", got, tc.want)
			}
		})
	}
}

// fakeSearcher serves total projects, 1 flagged unless flagged says otherwise,
// in pages as the request asks, and records every request.
type fakeSearcher struct {
	projects []map[string]any
	requests []searchRequest
	// hasMoreAlways makes every page claim more.
	hasMoreAlways bool
	err           error
}

func (f *fakeSearcher) SearchProjects(_ context.Context, body []byte) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	var req searchRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	f.requests = append(f.requests, req)
	lo := req.Pagination.Offset
	hi := lo + req.Pagination.Limit
	if lo > len(f.projects) {
		lo = len(f.projects)
	}
	if hi > len(f.projects) {
		hi = len(f.projects)
	}
	return json.Marshal(map[string]any{
		"projects": f.projects[lo:hi], "total": len(f.projects),
		"limit": req.Pagination.Limit, "offset": req.Pagination.Offset,
		"hasMore": f.hasMoreAlways || hi < len(f.projects),
	})
}

func proj(i int, flagged any) map[string]any {
	m := map[string]any{
		"id": fmt.Sprintf("00000000-0000-0000-0000-%012d", i), "key": fmt.Sprintf("PRJ-EXAMPLE-%03d", i),
		"name": fmt.Sprintf("Example Project %d", i), "closureState": "Open",
	}
	if flagged != nil {
		m["suspensionProcessOverridden"] = flagged
	}
	return m
}

func TestFetchPagesUntilHasMoreIsFalse(t *testing.T) {
	f := &fakeSearcher{}
	for i := 0; i < 120; i++ {
		f.projects = append(f.projects, proj(i, true))
	}
	got, err := Fetch(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 120 {
		t.Fatalf("got %d projects, want 120", len(got))
	}
	if len(f.requests) != 3 {
		t.Fatalf("requests = %d, want 3 pages", len(f.requests))
	}
	for i, r := range f.requests {
		if r.Pagination.Limit != 50 || r.Pagination.Offset != i*50 || !r.SuspensionProcessOverridden {
			t.Errorf("request %d = %+v", i, r)
		}
	}
	if got[0].Key != "PRJ-EXAMPLE-000" || got[119].Key != "PRJ-EXAMPLE-119" {
		t.Errorf("not sorted by key: %s .. %s", got[0].Key, got[119].Key)
	}
}

func TestFetchSendsTheFlagFilterAsTrue(t *testing.T) {
	f := &fakeSearcher{}
	if _, err := Fetch(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 1 || !f.requests[0].SuspensionProcessOverridden {
		t.Fatalf("requests = %+v", f.requests)
	}
}

// An entity-service that predates the filter returns every project.
func TestFetchGuardDropsUnflaggedProjects(t *testing.T) {
	f := &fakeSearcher{projects: []map[string]any{
		proj(1, true), proj(2, false), proj(3, nil), proj(4, true),
	}}
	got, err := Fetch(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Key != "PRJ-EXAMPLE-001" || got[1].Key != "PRJ-EXAMPLE-004" {
		t.Fatalf("got %+v, want only the two flagged projects", got)
	}
}

func TestFetchRowFields(t *testing.T) {
	p := proj(7, true)
	p["closureState"] = "Suspended"
	p["suspensionProcessState"] = map[string]any{"based_on_due_invoices": map[string]any{"event_type": "suspend"}}
	got, err := Fetch(context.Background(), &fakeSearcher{projects: []map[string]any{p}})
	if err != nil {
		t.Fatal(err)
	}
	want := Project{ID: "00000000-0000-0000-0000-000000000007", Key: "PRJ-EXAMPLE-007", Name: "Example Project 7", Reason: "Suspended: unpaid invoice"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestFetchStopsAMisbehavingUpstream(t *testing.T) {
	f := &fakeSearcher{hasMoreAlways: true, projects: []map[string]any{proj(1, true)}}
	// Page 2 is empty, so the loop stops by itself.
	if _, err := Fetch(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	// An upstream that always returns a full page and always says more is capped.
	var many []map[string]any
	for i := 0; i < 50*(maxPages+1); i++ {
		many = append(many, proj(i, true))
	}
	if _, err := Fetch(context.Background(), &fakeSearcher{projects: many}); err == nil {
		t.Fatal("want an error once the page cap is reached")
	}
}

func TestFetchPropagatesSearchErrors(t *testing.T) {
	if _, err := Fetch(context.Background(), &fakeSearcher{err: fmt.Errorf("boom")}); err == nil {
		t.Fatal("want an error")
	}
}
