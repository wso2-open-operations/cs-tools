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

package smegitissue

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/flows"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/paging"
)

const savedJSON = `{
 "teams":[{"key":"integration","name":"Integration","repository":"example-org/integration-repo",
   "products":["Product A","Product B"],
   "leads":[{"name":"Lead All","email":"all@example.com","products":[]},
            {"name":"Lead B","email":"b@example.com","products":["Product B"]}]}],
 "settings":{"enabled":true,"channel":"call","initialWaitMinutes":10,"intervalMinutes":10,"rounds":3}}`

type fakeEntity struct {
	mu     sync.Mutex
	saved  string
	notes  []string
	dialed [][]string
	// holders is the team's SME roster by tier; nil is nobody rostered.
	holders    map[string][]paging.TierHolder
	holdersErr error
	// rotaReads records each roster read's team and instant.
	rotaReads []string
	// noNumber are the emails DialNumbers has no number for.
	noNumber map[string]bool
}

func (f *fakeEntity) SMEGitIssueAlerts(context.Context) ([]byte, error) { return []byte(f.saved), nil }
func (f *fakeEntity) SMETierHolders(_ context.Context, at time.Time, teamKey string) (map[string][]paging.TierHolder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rotaReads = append(f.rotaReads, teamKey+"@"+at.UTC().Format("15:04"))
	if f.holdersErr != nil {
		return nil, f.holdersErr
	}
	out := map[string][]paging.TierHolder{}
	for k, v := range f.holders {
		out[k] = append([]paging.TierHolder(nil), v...)
	}
	return out, nil
}

// roster sets who holds each tier, as "L1=a@example.com,b@example.com".
func (f *fakeEntity) roster(tiers ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holders = map[string][]paging.TierHolder{}
	for _, t := range tiers {
		tier, people, _ := strings.Cut(t, "=")
		for _, e := range strings.Split(people, ",") {
			if e != "" {
				f.holders[tier] = append(f.holders[tier], paging.TierHolder{Name: strings.Split(e, "@")[0], Email: e})
			}
		}
	}
}
func (f *fakeEntity) DialNumbers(_ context.Context, emails []string) (map[string]paging.DialNumber, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dialed = append(f.dialed, emails)
	out := map[string]paging.DialNumber{}
	for _, e := range emails {
		if !f.noNumber[e] {
			out[e] = paging.DialNumber{Number: "+15550000001"}
		}
	}
	return out, nil
}
func (f *fakeEntity) AppendCaseWorkNote(_ context.Context, _ string, note string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, note)
	return nil
}

type fakeCaller struct{ calls int }

func (c *fakeCaller) MakeCall(context.Context, string, string) (notifications.Call, error) {
	c.calls++
	return notifications.Call{SID: "CA1"}, nil
}

type fakeChecker struct{ st IssueStatus }

func (c *fakeChecker) Check(context.Context, string, int, time.Time) (IssueStatus, error) {
	return c.st, nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

var opened = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func setup(t *testing.T, checker IssueChecker) (*Pager, *fakeEntity, *fakeCaller, *clock) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	flow, err := flows.LoadCaseGitIssues()
	if err != nil {
		t.Fatal(err)
	}
	ent, call, clk := &fakeEntity{saved: savedJSON}, &fakeCaller{}, &clock{t: opened}
	p := New(rdb, ent, call, checker, flow, true)
	p.now = clk.now
	return p, ent, call, clk
}

func p0(product string) events.CaseGitHubIssueOpenedPayload {
	return events.CaseGitHubIssueOpenedPayload{CaseID: "case-1", CaseNumber: "CS0001",
		Repository: "example-org/integration-repo", IssueNumber: 42,
		IssueURL: "https://github.com/example-org/integration-repo/issues/42", Priority: "P0",
		ProductName: product, OpenedBy: "engineer@example.com", OpenedOn: opened.Format(time.RFC3339)}
}

func advance(t *testing.T, p *Pager, clk *clock, to time.Duration) {
	t.Helper()
	for clk.t.Before(opened.Add(to)) {
		clk.t = clk.t.Add(30 * time.Second)
		if err := p.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPager_CallsTheProductLeadAt10_20_30AndEnds(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	// The cumulative count just before and just after each deadline: each
	// round is placed at its own time, not all at once.
	for _, at := range []struct {
		min   time.Duration
		calls int
	}{{9*time.Minute + 30*time.Second, 0}, {10*time.Minute + 30*time.Second, 1}, {19*time.Minute + 30*time.Second, 1},
		{20*time.Minute + 30*time.Second, 2}, {29*time.Minute + 30*time.Second, 2}, {30*time.Minute + 30*time.Second, 3}} {
		advance(t, p, clk, at.min)
		if call.calls != at.calls {
			t.Fatalf("calls at %v = %d, want %d", at.min, call.calls, at.calls)
		}
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 {
		t.Fatalf("calls = %d, want 3 (one product lead, three rounds)", call.calls)
	}
	for _, d := range ent.dialed {
		if strings.Join(d, ",") != "b@example.com" {
			t.Fatalf("dialed %v, want only the product lead", d)
		}
	}
	if len(ent.notes) != 2 || !strings.Contains(ent.notes[0], "scheduled") || !strings.Contains(ent.notes[1], "all 3 rounds completed") {
		t.Fatalf("notes = %q", ent.notes)
	}
}

func TestPager_FallsBackToTheAllProductsLead(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	if err := p.HandleOpened(context.Background(), p0("Product A")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if len(ent.dialed) != 1 || ent.dialed[0][0] != "all@example.com" {
		t.Fatalf("dialed %v, want the all-products lead", ent.dialed)
	}
}

func TestPager_StopsWhenTheIssueIsTaken(t *testing.T) {
	checker := &fakeChecker{}
	p, ent, call, clk := setup(t, checker)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls after first round = %d", call.calls)
	}
	checker.st = IssueStatus{Taken: true, TakenBy: "sme-person"}
	advance(t, p, clk, 40*time.Minute)
	if call.calls != 1 {
		t.Fatalf("called after the issue was taken: %d", call.calls)
	}
	last := ent.notes[len(ent.notes)-1]
	if !strings.Contains(last, "taken on GitHub") || !strings.Contains(last, "sme-person") {
		t.Fatalf("summary = %q", last)
	}
}

func TestPager_NothingForP1_SwitchedOff_UnknownRepoOrNoLead(t *testing.T) {
	ctx := context.Background()
	p, ent, call, clk := setup(t, nil)
	ev := p0("Product B")
	ev.Priority = "P1"
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 40*time.Minute)
	if call.calls != 0 || len(ent.notes) != 0 {
		t.Fatalf("P1 called %d / noted %v", call.calls, ent.notes)
	}

	p, ent, call, _ = setup(t, nil)
	ent.saved = strings.Replace(savedJSON, `"enabled":true`, `"enabled":false`, 1)
	if err := p.HandleOpened(ctx, p0("Product B")); err != nil || len(ent.notes) != 0 {
		t.Fatalf("switched off: %v %v", err, ent.notes)
	}

	p, ent, _, _ = setup(t, nil)
	ev = p0("Product B")
	ev.Repository = "example-org/other-repo"
	if err := p.HandleOpened(ctx, ev); err != nil || len(ent.notes) != 1 || !strings.Contains(ent.notes[0], "NO_SME_TEAM") {
		t.Fatalf("unknown repo: %v %v", err, ent.notes)
	}

}

// Scenario: a team with no lead for the product is still scheduled, because
// its roster may have someone on; with nobody rostered either, each round
// calls nobody and says so, and the summary records it.
func TestPager_NoLeadAndNobodyRosteredCallsNobody(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ent.saved = strings.Replace(savedJSON, `{"name":"Lead All","email":"all@example.com","products":[]},`, "", 1)
	if err := p.HandleOpened(context.Background(), p0("Product A")); err != nil {
		t.Fatal(err)
	}
	if len(ent.notes) != 1 || !strings.Contains(ent.notes[0], "no SME lead to fall back on") {
		t.Fatalf("start note = %v", ent.notes)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 0 {
		t.Fatalf("calls = %d, want none", call.calls)
	}
	if end := lastNote(t, ent); !strings.Contains(end, "round 1 (L1)") || !strings.Contains(end, "nobody is rostered and the team has no SME lead; nobody called") {
		t.Fatalf("summary = %q", end)
	}
}

func TestPager_ARepeatedEventSchedulesOnce(t *testing.T) {
	p, _, call, clk := setup(t, nil)
	for i := 0; i < 3; i++ {
		if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
			t.Fatal(err)
		}
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 {
		t.Fatalf("calls = %d, want 1", call.calls)
	}
}

func TestPager_LogChannelCallsNobody(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	ent.saved = strings.Replace(savedJSON, `"channel":"call"`, `"channel":"log"`, 1)
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 0 {
		t.Fatalf("log channel placed %d calls", call.calls)
	}
	if !strings.Contains(ent.notes[len(ent.notes)-1], "logged (no call placed)") {
		t.Fatalf("summary = %q", ent.notes[len(ent.notes)-1])
	}
}
