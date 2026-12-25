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

package slaengine

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/chataudience"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// fakeABTCards records the ABT cards sendBreachAlert posts, which arrive at
// once (abtalerts.PostAll).
type fakeABTCards struct {
	mu    sync.Mutex
	calls []fakeABTCard
}

type fakeABTCard struct {
	audience string
	alert    notifications.ABTCaseAlert
}

func (f *fakeABTCards) SendABTCaseAlert(_ context.Context, audience string, a notifications.ABTCaseAlert) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fakeABTCard{audience, a})
	return nil
}

// weekdayNoonIST is a Wednesday, 11:30 IST: outside the Americas and weekend
// windows, so today's audiences are the team's space or the fallback.
var weekdayNoonIST = time.Date(2026, 11, 18, 6, 0, 0, 0, time.UTC)

// slaABTRules: a rule over Draco and Vega that wants case SLA alerts at S0-S2
// at 50% and 100%, one that wants them at 100% only, one that wants security
// report SLA alerts at 50%, and a Draco rule that asks for no SLA alerts.
func slaABTRules() *abtalerts.Store {
	var st abtalerts.Store
	st.Replace(abtalerts.NewSet([]abtalerts.Rule{
		{ID: "america", Teams: []string{"Draco", "Vega"}, WebhookURL: "https://chat.googleapis.com/v1/spaces/america",
			Options: []abtalerts.Option{{Kind: "case_sla", Severities: []string{"S0", "S1", "S2"}, SLALevels: []int{50, 100}}}},
		{ID: "late", Teams: []string{"Draco"}, WebhookURL: "https://chat.googleapis.com/v1/spaces/late",
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{100}}}},
		{ID: "reports", Teams: []string{"Draco"}, WebhookURL: "https://chat.googleapis.com/v1/spaces/reports",
			Options: []abtalerts.Option{{Kind: "security_report_sla", SLALevels: []int{50}}}},
		{ID: "draco", Teams: []string{"Draco"}, WebhookURL: "https://chat.googleapis.com/v1/spaces/draco",
			Options: []abtalerts.Option{{Kind: "case_new"}, {Kind: "case_wow"}}},
	}))
	return &st
}

// runOneBreach ticks one due 50% response tier for meta and returns the
// audiences the SLA card went to, sorted. Only Draco has a space of its own.
func runOneBreach(t *testing.T, meta ClockMeta, rules abtAlertMatcher) []string {
	t.Helper()
	got, _ := runOneBreachCards(t, meta, rules)
	return got
}

// runOneBreachCards is runOneBreach that also returns the ABT cards.
func runOneBreachCards(t *testing.T, meta ClockMeta, rules abtAlertMatcher) ([]string, []fakeABTCard) {
	t.Helper()
	return runOneBreachCardsWith(t, meta, rules, nil)
}

// runOneBreachCardsWith is runOneBreachCards with entity-service's clock-state
// answer changed by setState; a nil setState leaves it as is. setState may
// return an error to make the lookup fail.
func runOneBreachCardsWith(
	t *testing.T, meta ClockMeta, rules abtAlertMatcher, setState func(*clockState) error,
) ([]string, []fakeABTCard) {
	t.Helper()
	st := newFakeStore()
	chat := &fakeChat{spaces: map[string]bool{"Draco": true}}
	cards := &fakeABTCards{}
	e := newTestEngine(st, chat, &fakePublisher{})
	e.now = func() time.Time { return weekdayNoonIST }
	if rules != nil {
		withABTAlerts(t, e, rules, cards)
	}
	past := time.Now().Add(-time.Minute)
	state := clockState{Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past, BusinessElapsedPercent: 50}
	var lookupErr error
	if setState != nil {
		lookupErr = setState(&state)
	}
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{"case-1|response": state}, err: lookupErr}
	meta.CaseNumber, meta.StartedAt = "CS0001", past
	st.clocks["case-1|response"] = meta
	st.wake[wakeMember("case-1", "response", 50)] = past
	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	e.waitABTPosts()
	var got []string
	for _, c := range chat.calls {
		got = append(got, c.audience)
	}
	for _, c := range cards.calls {
		got = append(got, c.audience)
	}
	slices.Sort(got)
	return got, cards.calls
}

// An ABT rule gets the ABT card, not the shared SLA card: "Response SLA at
// Risk · 50%" in orange, with the team, severity and product, and a security
// report's heading names it.
func TestTick_SLABreach_ABTRuleGetsTheABTCard(t *testing.T) {
	meta := ClockMeta{
		Team: "Draco", Priority: "CRITICAL", CaseType: "CASE",
		Product: "API Manager 4.3.0", WSO2CaseID: "WSO2-1", CaseTitle: "Down",
	}
	_, cards := runOneBreachCards(t, meta, slaABTRules())
	if len(cards) != 1 {
		t.Fatalf("ABT cards = %d, want 1", len(cards))
	}
	a := cards[0].alert
	if a.Heading != "Response SLA at Risk" || a.HeadingColor != "#EA580C" || a.Detail != "50%" || a.Team != "Draco" ||
		a.SeverityLabel != "Critical (P1)" || a.ProductName != "API Manager 4.3.0" || a.CaseNumber != "CS0001" ||
		a.WSO2CaseID != "WSO2-1" || a.CaseTitle != "Down" || a.CaseLink == "" {
		t.Errorf("card = %+v", a)
	}
	_, cards = runOneBreachCards(t, ClockMeta{Team: "Draco", CaseType: "SECURITY_REPORT_ANALYSIS"}, slaABTRules())
	if len(cards) != 1 || cards[0].alert.Heading != "Security Report · Response SLA at Risk" ||
		cards[0].alert.SeverityLabel != "" {
		t.Errorf("security report cards = %+v, want one named heading and no severity", cards)
	}
}

func TestTick_SLABreach_ABTRules(t *testing.T) {
	america := abtalerts.AudienceFor("https://chat.googleapis.com/v1/spaces/america")
	reports := abtalerts.AudienceFor("https://chat.googleapis.com/v1/spaces/reports")
	tests := []struct {
		name string
		meta ClockMeta
		want []string
	}{
		// The team's own space as today, plus the rule that takes 50%; the
		// 100%-only rule and the rule with no SLA alerts get nothing.
		{"S1 Draco breach at 50%",
			ClockMeta{Team: "Draco", Priority: "CRITICAL", CaseType: "CASE"}, []string{"Draco", america}},
		{"security report breach at 50%",
			ClockMeta{Team: "Draco", CaseType: "SECURITY_REPORT_ANALYSIS"}, []string{"Draco", reports}},
		{"outside the rule's severity filter",
			ClockMeta{Team: "Draco", Priority: "MEDIUM", CaseType: "CASE"}, []string{"Draco"}},
		// Vega has no space of its own: today's SLA default fallback stays.
		{"team without a space keeps its fallback",
			ClockMeta{Team: "Vega", Priority: "HIGH", CaseType: "CASE"}, []string{america, chataudience.SLADefault}},
		{"team no rule covers",
			ClockMeta{Team: "Atlas", Priority: "CRITICAL", CaseType: "CASE"}, []string{chataudience.SLADefault}},
		{"service request stays UI-only", ClockMeta{Team: "Draco", Priority: "CRITICAL", CaseType: "SERVICE_REQUEST"}, nil},
		// An engagement keeps today's card but is not a case for the rules.
		{"engagement is not a case",
			ClockMeta{Team: "Draco", Priority: "CRITICAL", CaseType: "ENGAGEMENT"}, []string{"Draco"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if got := runOneBreach(t, tt.meta, slaABTRules()); !slices.Equal(got, want) {
				t.Errorf("audiences = %v, want %v", got, want)
			}
		})
	}
}

func TestTick_SLABreach_NoABTRulesUnchanged(t *testing.T) {
	if got, want := runOneBreach(t, ClockMeta{Team: "Draco", Priority: "CRITICAL", CaseType: "CASE"}, nil),
		[]string{"Draco"}; !slices.Equal(got, want) {
		t.Errorf("audiences = %v, want only today's %v", got, want)
	}
}

// emailsSeenABTCards records how many breach emails had gone out when each
// ABT card was posted.
type emailsSeenABTCards struct {
	email *fakeEmail
	seen  []int
}

func (f *emailsSeenABTCards) SendABTCaseAlert(context.Context, string, notifications.ABTCaseAlert) error {
	f.seen = append(f.seen, len(f.email.calls))
	return nil
}

// The breach emails go out before the ABT cards, so a slow ABT space never
// holds them up.
func TestTick_SLABreach_EmailsBeforeABTCards(t *testing.T) {
	st := newFakeStore()
	email := &fakeEmail{}
	cards := &emailsSeenABTCards{email: email}
	e := newTestEngine(st, &fakeChat{spaces: map[string]bool{"Draco": true}}, &fakePublisher{})
	e.now = func() time.Time { return weekdayNoonIST }
	e.email = email
	withABTAlerts(t, e, slaABTRules(), cards)
	past := time.Now().Add(-time.Minute)
	e.entity = &fakeEntityClockStatus{states: map[string]clockState{
		"case-1|response": {
			Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past,
			BusinessElapsedPercent: 50, AssigneeEmail: "assignee@example.com",
		},
	}}
	st.clocks["case-1|response"] = ClockMeta{
		CaseNumber: "CS0001", Team: "Draco", Priority: "CRITICAL", CaseType: "CASE", StartedAt: past,
	}
	st.wake[wakeMember("case-1", "response", 50)] = past
	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	e.waitABTPosts()
	if len(email.calls) == 0 || len(cards.seen) == 0 {
		t.Fatalf("emails = %d, ABT cards = %d; want both", len(email.calls), len(cards.seen))
	}
	for _, n := range cards.seen {
		if n != len(email.calls) {
			t.Errorf("an ABT card went out with %d of %d emails sent, want after all of them", n, len(email.calls))
		}
	}
}

// The ABT SLA card's team is the clock-state lookup's abtTeam when set, else
// the registered team, else the "No ABT assigned" space only when the lookup
// says noAbt; a lookup's noAbt never overrides a registered team.
func TestTick_SLABreach_NoABTSpace(t *testing.T) {
	noABTURL := "https://chat.googleapis.com/v1/spaces/noabt"
	americaURL := "https://chat.googleapis.com/v1/spaces/america"
	var rules abtalerts.Store
	rules.Replace(abtalerts.NewSet([]abtalerts.Rule{
		{ID: "america", Teams: []string{"Draco"}, WebhookURL: americaURL,
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{50}}}},
		{ID: "noabt", NoABT: true, WebhookURL: noABTURL,
			Options: []abtalerts.Option{{Kind: "case_sla", SLALevels: []int{50}}}},
	}))
	noABT := func(s *clockState) error { s.NoABT = true; return nil }
	draco := func(s *clockState) error { s.ABTTeam = "Draco"; return nil }
	notFound := func(s *clockState) error { *s = clockState{NoABT: true}; return nil }
	failed := func(*clockState) error { return errors.New("entity-service down") }
	tests := []struct {
		name     string
		team     string
		setState func(*clockState) error
		want     string // audience URL, "" for no card
		wantTeam string
	}{
		{"no team, lookup says no ABT", "", noABT, noABTURL, ""},
		{"no team, lookup names Draco", "", draco, americaURL, "Draco"},
		{"no team, lookup answers unknown", "", nil, "", ""},
		{"no team, lookup not found", "", notFound, "", ""},
		{"no team, lookup failed", "", failed, "", ""},
		{"Draco (older entity-service)", "Draco", nil, americaURL, "Draco"},
		{"Draco, lookup failed", "Draco", failed, americaURL, "Draco"},
		{"Draco, lookup not found", "Draco", notFound, americaURL, "Draco"},
		{"Draco, lookup names Draco", "Draco", draco, americaURL, "Draco"},
		{"Draco, lookup says no ABT: registered team wins", "Draco", noABT, americaURL, "Draco"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, cards := runOneBreachCardsWith(t,
				ClockMeta{Team: tt.team, Priority: "CRITICAL", CaseType: "CASE"}, &rules, tt.setState)
			if tt.want == "" {
				if len(cards) != 0 {
					t.Errorf("cards = %+v, want none", cards)
				}
				return
			}
			if len(cards) != 1 || cards[0].audience != abtalerts.AudienceFor(tt.want) || cards[0].alert.Team != tt.wantTeam {
				t.Errorf("cards = %+v, want one to %s naming team %q", cards, tt.want, tt.wantTeam)
			}
		})
	}
}
