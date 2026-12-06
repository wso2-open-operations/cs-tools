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

package abtalerts

import (
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	dracoURL   = "https://chat.googleapis.com/v1/spaces/DRACO/messages?key=k&token=draco"
	americaURL = "https://chat.googleapis.com/v1/spaces/AMERICA/messages?key=k&token=america"
	weekendURL = "https://chat.googleapis.com/v1/spaces/WEEKEND/messages?key=k&token=weekend"
)

var allABTs = []string{"Atlas", "Castor", "Draco", "Phoenix", "Rigel", "Sirius", "Vega"}

// every is each alert, the case ones filtered to sevs, SLA alerts at levels.
func every(sevs []string, levels ...int) []Option {
	return []Option{
		{Kind: "case_new", Severities: sevs}, {Kind: "case_wow", Severities: sevs},
		{Kind: "case_severity_changed", Severities: sevs}, {Kind: "case_sla", Severities: sevs, SLALevels: levels},
		{Kind: "security_report_new"}, {Kind: "security_report_wow"},
		{Kind: "security_report_sla", SLALevels: levels}, {Kind: "escalation"},
	}
}

func exampleRules() []Rule {
	return []Rule{
		{ID: "r-draco", Teams: []string{"Draco"}, WebhookURL: dracoURL, Options: []Option{
			{Kind: "case_new"}, {Kind: "case_wow"}, {Kind: "security_report_new"},
		}},
		{ID: "r-america", Teams: allABTs, Options: every([]string{"S0", "S1", "S2"}, 75, 100), WebhookURL: americaURL},
		{ID: "r-weekend", Teams: allABTs, Options: every(nil, 50, 75, 100), WebhookURL: weekendURL},
	}
}

func TestSetMatch(t *testing.T) {
	set := NewSet(exampleRules())
	var (
		draco   = AudienceFor(dracoURL)
		america = AudienceFor(americaURL)
		weekend = AudienceFor(weekendURL)
	)
	tests := []struct {
		name  string
		alert Alert
		want  []string
	}{
		{"new S1 Draco case reaches all three",
			Alert{Team: "Draco", Kind: KindCaseNew, Severity: "S1"}, []string{america, draco, weekend}},
		{"new S4 Draco case skips America's S0-S2 filter",
			Alert{Team: "Draco", Kind: KindCaseNew, Severity: "LOW"}, []string{draco, weekend}},
		{"team matched case-insensitively",
			Alert{Team: "  draco ", Kind: KindCaseNew, Severity: "S4"}, []string{draco, weekend}},
		{"another ABT reaches only the all-ABT rules",
			Alert{Team: "Vega", Kind: KindCaseWoW, Severity: "S2"}, []string{america, weekend}},
		{"WoW honours the severity filter", Alert{Team: "Vega", Kind: KindCaseWoW, Severity: "S3"}, []string{weekend}},
		{"unknown severity is not filtered out", Alert{Team: "Vega", Kind: KindCaseNew}, []string{america, weekend}},
		{"severity change matches on the new severity",
			Alert{Team: "Rigel", Kind: KindCaseSeverityChanged, OldSeverity: "S4", Severity: "S1"},
			[]string{america, weekend}},
		{"severity change matches on the old severity",
			Alert{Team: "Rigel", Kind: KindCaseSeverityChanged, OldSeverity: "S1", Severity: "S4"},
			[]string{america, weekend}},
		{"severity change with neither in the filter",
			Alert{Team: "Rigel", Kind: KindCaseSeverityChanged, OldSeverity: "S3", Severity: "S4"}, []string{weekend}},
		{"case SLA at a level and severity America takes",
			Alert{Team: "Vega", Kind: KindCaseSLA, Severity: "S1", SLALevel: 75}, []string{america, weekend}},
		{"case SLA at a level America does not take",
			Alert{Team: "Vega", Kind: KindCaseSLA, Severity: "S1", SLALevel: 50}, []string{weekend}},
		{"case SLA outside America's severities",
			Alert{Team: "Vega", Kind: KindCaseSLA, Severity: "S3", SLALevel: 100}, []string{weekend}},
		{"security report SLA ignores severities",
			Alert{Team: "Vega", Kind: KindSecurityReportSLA, Severity: "S4", SLALevel: 100},
			[]string{america, weekend}},
		{"security report SLA at a level America does not take",
			Alert{Team: "Vega", Kind: KindSecurityReportSLA, SLALevel: 50}, []string{weekend}},
		{"new security report", Alert{Team: "Draco", Kind: KindSecurityReportNew}, []string{america, draco, weekend}},
		{"security report WoW is its own option",
			Alert{Team: "Draco", Kind: KindSecurityReportWoW}, []string{america, weekend}},
		{"escalation at any severity",
			Alert{Team: "Draco", Kind: KindEscalation, Severity: "S4"}, []string{america, weekend}},
		{"an option the rule did not pick",
			Alert{Team: "Draco", Kind: KindCaseSLA, Severity: "S1", SLALevel: 100}, []string{america, weekend}},
		{"team no rule covers", Alert{Team: "Americas", Kind: KindCaseNew, Severity: "S1"}, nil},
		{"no team", Alert{Kind: KindCaseNew, Severity: "S1"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if got := set.Match(tt.alert); !slices.Equal(got, want) {
				t.Errorf("Match(%+v) = %v, want %v", tt.alert, got, tt.want)
			}
		})
	}
}

// A space keeps its audience when a rule pointing at it is deleted, so a
// retry in flight finds the claim it made before the refresh; a different
// webhook is a different space.
func TestNewSet_AudienceFollowsTheWebhookNotTheRule(t *testing.T) {
	a := Rule{ID: "a", Teams: []string{"Draco"}, Options: []Option{{Kind: "case_new"}}, WebhookURL: dracoURL}
	b := Rule{ID: "b", Teams: []string{"Vega"}, Options: []Option{{Kind: "case_new"}}, WebhookURL: dracoURL}
	both, onlyB := NewSet([]Rule{a, b}), NewSet([]Rule{b})
	before := both.Match(Alert{Team: "Vega", Kind: KindCaseNew})
	after := onlyB.Match(Alert{Team: "Vega", Kind: KindCaseNew})
	if len(before) != 1 || !slices.Equal(before, after) {
		t.Errorf("audience before = %v, after deleting rule a = %v, want the same one", before, after)
	}
	if AudienceFor(dracoURL) == AudienceFor(americaURL) {
		t.Error("two webhooks share an audience")
	}
	if strings.Contains(AudienceFor(dracoURL), "token") {
		t.Errorf("audience %q carries part of the URL", AudienceFor(dracoURL))
	}
}

// One Chat space is one audience however its webhook is written: another key
// and token, or the query in another order. Another space is another audience.
func TestAudienceFor_IsTheChatSpace(t *testing.T) {
	space := AudienceFor("https://chat.googleapis.com/v1/spaces/AAA/messages?key=k1&token=t1")
	for _, same := range []string{
		"https://chat.googleapis.com/v1/spaces/AAA/messages?token=t1&key=k1",
		"https://chat.googleapis.com/v1/spaces/AAA/messages?key=k2&token=t2",
		" https://CHAT.googleapis.com/v1/spaces/AAA/messages?key=k1&token=t1 ",
	} {
		if got := AudienceFor(same); got != space {
			t.Errorf("AudienceFor(%q) = %s, want the same space %s", same, got, space)
		}
	}
	if AudienceFor("https://chat.googleapis.com/v1/spaces/BBB/messages?key=k1&token=t1") == space {
		t.Error("two spaces share an audience")
	}
}

// A space keeps every webhook it is saved with, in rule id order, so a card
// can fall back when one is revoked.
func TestNewSet_KeepsEveryWebhookOfASpace(t *testing.T) {
	second := "https://chat.googleapis.com/v1/spaces/DRACO/messages?key=k2&token=t2"
	set := NewSet([]Rule{
		{ID: "b", Teams: []string{"Vega"}, Options: []Option{{Kind: "case_new"}}, WebhookURL: second},
		{ID: "a", Teams: []string{"Draco"}, Options: []Option{{Kind: "case_new"}}, WebhookURL: dracoURL},
		{ID: "c", Teams: []string{"Rigel"}, Options: []Option{{Kind: "case_new"}}, WebhookURL: dracoURL},
	})
	if got, want := set.Spaces()[AudienceFor(dracoURL)], []string{dracoURL, second}; !slices.Equal(got, want) {
		t.Errorf("webhooks = %d, want both, each once, in rule id order", len(got))
	}
}

func TestNewSet_SameWebhookSharesOneAudience(t *testing.T) {
	set := NewSet([]Rule{
		{ID: "b", Teams: []string{"Draco"}, Options: []Option{{Kind: "case_new"}}, WebhookURL: dracoURL},
		{ID: "a", Teams: []string{"Draco"}, Options: []Option{{Kind: "case_wow"}, {Kind: "case_new"}},
			WebhookURL: " " + dracoURL + " "},
	})
	if got, want := set.Match(Alert{Team: "Draco", Kind: KindCaseNew, Severity: "S1"}),
		[]string{AudienceFor(dracoURL)}; !slices.Equal(got, want) {
		t.Errorf("Match = %v, want one post to the shared space %v", got, want)
	}
	if spaces := set.Spaces(); len(spaces) != 1 || !slices.Equal(spaces[AudienceFor(dracoURL)], []string{dracoURL}) {
		t.Errorf("Spaces has %d entries, want exactly the shared one under its webhook's audience", len(spaces))
	}
}

func TestNewSet_SkipsRulesThatCanNeverPost(t *testing.T) {
	set := NewSet([]Rule{
		{ID: "", Teams: []string{"Draco"}, Options: []Option{{Kind: "case_new"}}, WebhookURL: dracoURL},
		{ID: "no-url", Teams: []string{"Draco"}, Options: []Option{{Kind: "case_new"}}},
		{ID: "no-team", Teams: []string{" "}, Options: []Option{{Kind: "case_new"}}, WebhookURL: americaURL},
		{ID: "no-kind", Teams: []string{"Draco"}, Options: []Option{{Kind: "not_a_kind"}}, WebhookURL: weekendURL},
		{ID: "sla-no-level", Teams: []string{"Draco"}, Options: []Option{{Kind: "case_sla"}}, WebhookURL: weekendURL},
	})
	if got := set.Match(Alert{Team: "Draco", Kind: KindCaseNew, Severity: "S1"}); got != nil {
		t.Errorf("Match = %v, want nil", got)
	}
	if n := len(set.Spaces()); n != 0 {
		t.Errorf("Spaces has %d entries, want 0", n)
	}
}

func TestNewSet_IgnoresUnknownSeverities(t *testing.T) {
	set := NewSet([]Rule{{ID: "r", Teams: []string{"Draco"},
		Options: []Option{{Kind: "case_new", Severities: []string{"P1", "s2"}}}, WebhookURL: dracoURL}})
	if got := set.Match(Alert{Team: "Draco", Kind: KindCaseNew, Severity: "S2"}); len(got) != 1 {
		t.Errorf("S2 should pass the lower-cased s2 filter, got %v", got)
	}
	if got := set.Match(Alert{Team: "Draco", Kind: KindCaseNew, Severity: "S1"}); got != nil {
		t.Errorf("S1 should not pass (P1 is not a severity code), got %v", got)
	}
}

func TestNotACase(t *testing.T) {
	for caseType, want := range map[string]bool{
		"ENGAGEMENT": true, "SERVICE_REQUEST": true, "ANNOUNCEMENT": true,
		"CASE": false, "SECURITY_REPORT_ANALYSIS": false, "": false,
	} {
		if got := NotACase(caseType); got != want {
			t.Errorf("NotACase(%q) = %v, want %v", caseType, got, want)
		}
	}
}

func TestSeverityCode(t *testing.T) {
	tests := map[string]string{
		"CATASTROPHIC": "S0", "critical": "S1", " High ": "S2", "MEDIUM": "S3", "LOW": "S4",
		"S3": "S3", "s1": "S1", "S5": "", "P1": "", "": "", "Unknown": "",
	}
	for in, want := range tests {
		if got := SeverityCode(in); got != want {
			t.Errorf("SeverityCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStore_NilAndConcurrentUse(t *testing.T) {
	var nilStore *Store
	if got := nilStore.Match(Alert{Team: "Draco", Kind: KindCaseNew}); got != nil {
		t.Errorf("nil store Match = %v, want nil", got)
	}
	var st Store
	if got := st.Match(Alert{Team: "Draco", Kind: KindCaseNew}); got != nil {
		t.Errorf("empty store Match = %v, want nil", got)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(2)
		go func() { defer wg.Done(); st.Replace(NewSet(exampleRules()[i%3 : i%3+1])) }()
		go func() { defer wg.Done(); _ = st.Match(Alert{Team: "Draco", Kind: KindCaseNew}) }()
	}
	wg.Wait()
	st.Replace(nil)
	if got := st.Match(Alert{Team: "Draco", Kind: KindCaseNew}); got != nil {
		t.Errorf("after Replace(nil) Match = %v, want nil", got)
	}
}

// A rule whose webhook is not Google Chat's (another host, plain http, a
// port) is never posted to: the case details stay inside Google Chat even if
// a bad row got past entity-service's check.
func TestNewSet_SkipsAWebhookThatIsNotGoogleChat(t *testing.T) {
	for _, url := range []string{
		"https://chat.example/v1/spaces/X/messages",
		"http://chat.googleapis.com/v1/spaces/X/messages",
		"https://chat.googleapis.com:8443/v1/spaces/X/messages",
		"https://chat.googleapis.com.evil.example/v1/spaces/X/messages",
		"not a url",
	} {
		set := NewSet([]Rule{{ID: "a", Teams: []string{"Draco"}, Options: []Option{{Kind: "case_new"}}, WebhookURL: url}})
		if got := set.Match(Alert{Team: "Draco", Kind: KindCaseNew}); got != nil {
			t.Errorf("%q: matched %v, want nothing", url, got)
		}
		if len(set.Spaces()) != 0 {
			t.Errorf("%q: kept as a space", url)
		}
	}
}

// CustomLevels lists only the levels the SLA engine does not alert at, of the
// rules that take the clock's team, kind and severity.
func TestSet_CustomLevels(t *testing.T) {
	set := NewSet([]Rule{
		{ID: "a", Teams: []string{"Draco"}, WebhookURL: dracoURL, Options: []Option{
			{Kind: "case_sla", Severities: []string{"S1"}, SLALevels: []int{30, 75, 90}},
			{Kind: "security_report_sla", SLALevels: []int{60}},
		}},
		{ID: "b", Teams: []string{"Draco", "Vega"}, WebhookURL: americaURL, Options: []Option{
			{Kind: "case_sla", SLALevels: []int{90, 100, 25}},
		}},
		{ID: "c", Teams: []string{"Vega"}, WebhookURL: weekendURL, Options: []Option{
			{Kind: "case_sla", SLALevels: []int{50, 75, 100}},
		}},
	})
	tests := []struct {
		name  string
		alert Alert
		want  []int
	}{
		{"both rules, severity in a's filter",
			Alert{Team: "draco", Kind: KindCaseSLA, Severity: "CRITICAL"}, []int{25, 30, 90}},
		{"a's severity filter leaves it out", Alert{Team: "Draco", Kind: KindCaseSLA, Severity: "LOW"}, []int{25, 90}},
		{"unknown severity passes", Alert{Team: "Draco", Kind: KindCaseSLA}, []int{25, 30, 90}},
		{"engine levels only", Alert{Team: "Vega", Kind: KindCaseSLA, Severity: "HIGH"}, []int{25, 90}},
		{"security report", Alert{Team: "Draco", Kind: KindSecurityReportSLA}, []int{60}},
		{"no rule for the team", Alert{Team: "Sirius", Kind: KindCaseSLA}, nil},
		{"not an SLA alert", Alert{Team: "Draco", Kind: KindCaseNew}, nil},
	}
	for _, tt := range tests {
		if got := set.CustomLevels(tt.alert); !slices.Equal(got, tt.want) {
			t.Errorf("%s: CustomLevels = %v, want %v", tt.name, got, tt.want)
		}
	}
	// A custom level matches like any other.
	if got := set.Match(Alert{Team: "Draco", Kind: KindCaseSLA, Severity: "CRITICAL", SLALevel: 30}); len(got) != 1 ||
		got[0] != AudienceFor(dracoURL) {
		t.Errorf("Match at 30%% = %v, want only rule a's space", got)
	}
	var st *Store
	if st.CustomLevels(Alert{Team: "Draco", Kind: KindCaseSLA}) != nil || st.HasCustomLevels() {
		t.Error("a nil Store has custom levels")
	}
	if !set.HasCustomLevels() {
		t.Error("HasCustomLevels = false with custom levels saved")
	}
	engineOnly := NewSet([]Rule{{ID: "c", Teams: []string{"Vega"}, WebhookURL: weekendURL,
		Options: []Option{{Kind: "case_sla", SLALevels: []int{50, 75, 100}}}}})
	if engineOnly.HasCustomLevels() {
		t.Error("HasCustomLevels = true with only 50/75/100 saved")
	}
}

// Logs name a space by its rules' ABT and id start, and a load says what it
// kept and what it left out, with why.
func TestSet_SpaceAndLoadSummary(t *testing.T) {
	set := NewSet([]Rule{
		{ID: "7888b025-2da3-4a8c-ad7d-873df7dcc4e8", Name: "All ABT teams", Teams: []string{"Draco"},
			WebhookURL: dracoURL, Options: []Option{{Kind: "case_new"}}},
		{ID: "bc6950a0-84d3-43ea-8915-e0a2e2869a5a", Name: "Draco", Teams: []string{"Draco"}, WebhookURL: dracoURL,
			Options: []Option{{Kind: "case_wow"}}},
		{ID: "bad-host", Name: "Vega", Teams: []string{"Vega"}, WebhookURL: "https://chat.example/x",
			Options: []Option{{Kind: "case_new"}}},
		{ID: "no-alert", Name: "Vega", Teams: []string{"Vega"}, WebhookURL: americaURL,
			Options: []Option{{Kind: "case_sla"}}},
	})
	if got, want := set.Space(AudienceFor(dracoURL)), "All ABT teams (rule 7888b025), Draco (rule bc6950a0)"; got != want {
		t.Errorf("Space = %q, want %q", got, want)
	}
	if set.Space("abt-alert/unknown") != "" {
		t.Error("an unknown audience has a name")
	}
	kept, spaces, custom, skipped := set.LoadSummary()
	if kept != 2 || spaces != 1 || custom || len(skipped) != 2 {
		t.Errorf("LoadSummary = %d kept, %d spaces, custom %v, skipped %v", kept, spaces, custom, skipped)
	}
	for _, s := range skipped {
		if strings.Contains(s, "chat.example") || strings.Contains(s, "token") {
			t.Errorf("a skipped rule's reason quotes its URL: %q", s)
		}
	}
	var st *Store
	if st.Space("x") != "" {
		t.Error("a nil Store names a space")
	}
}

const noABTURL = "https://chat.googleapis.com/v1/spaces/NOABT/messages?key=k&token=noabt"

// A "No ABT assigned" rule takes only cases with no team, with the usual
// filters; a case with a team never reaches it, and the every-ABT rules
// (entity-service lists every ABT's name) never get a case with no team.
func TestSetMatch_NoABTRule(t *testing.T) {
	rules := append(exampleRules(), Rule{ID: "r-noabt", NoABT: true, WebhookURL: noABTURL,
		Options: every([]string{"S0", "S1"}, 90, 100)})
	set := NewSet(rules)
	var (
		noABT   = AudienceFor(noABTURL)
		draco   = AudienceFor(dracoURL)
		america = AudienceFor(americaURL)
		weekend = AudienceFor(weekendURL)
	)
	tests := []struct {
		name  string
		alert Alert
		want  []string
	}{
		{"no team reaches only the no-ABT space", Alert{NoABT: true, Kind: KindCaseNew, Severity: "S1"}, []string{noABT}},
		{"blank team counts as none", Alert{Team: "  ", NoABT: true, Kind: KindCaseWoW, Severity: "CRITICAL"}, []string{noABT}},
		{"no team, severity filtered out", Alert{NoABT: true, Kind: KindCaseNew, Severity: "S3"}, nil},
		{"no team, unknown severity passes", Alert{NoABT: true, Kind: KindCaseSeverityChanged}, []string{noABT}},
		{"no team, security report", Alert{NoABT: true, Kind: KindSecurityReportNew}, []string{noABT}},
		{"no team, escalation", Alert{NoABT: true, Kind: KindEscalation, Severity: "S4"}, []string{noABT}},
		{"no team, SLA level picked", Alert{NoABT: true, Kind: KindCaseSLA, Severity: "S0", SLALevel: 100}, []string{noABT}},
		{"no team, SLA level not picked", Alert{NoABT: true, Kind: KindCaseSLA, Severity: "S0", SLALevel: 75}, nil},
		{"empty team not confirmed as none is unknown: no space", Alert{Kind: KindCaseNew, Severity: "S1"}, nil},
		{"unknown team, SLA", Alert{Kind: KindCaseSLA, Severity: "S0", SLALevel: 100}, nil},
		{"a team with NoABT set still never reaches the no-ABT space",
			Alert{Team: "Draco", NoABT: true, Kind: KindCaseNew, Severity: "S1"}, []string{america, draco, weekend}},
		{"a team never reaches the no-ABT space",
			Alert{Team: "Draco", Kind: KindCaseNew, Severity: "S1"}, []string{america, draco, weekend}},
		{"a team no rule covers", Alert{Team: "Americas", Kind: KindCaseNew, Severity: "S1"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if got := set.Match(tt.alert); !slices.Equal(got, want) {
				t.Errorf("Match(%+v) = %v, want %v", tt.alert, got, want)
			}
		})
	}
	if got := set.CustomLevels(Alert{NoABT: true, Kind: KindCaseSLA, Severity: "S1"}); !slices.Equal(got, []int{90}) {
		t.Errorf("CustomLevels(no team) = %v, want [90]", got)
	}
	if got := set.CustomLevels(Alert{Kind: KindCaseSLA, Severity: "S1"}); got != nil {
		t.Errorf("CustomLevels(unknown team) = %v, want nil", got)
	}
	if got := set.CustomLevels(Alert{NoABT: true, Kind: KindCaseSLA, Severity: "S3"}); got != nil {
		t.Errorf("CustomLevels(no team, S3) = %v, want nil", got)
	}
	if got := set.CustomLevels(Alert{Team: "Draco", Kind: KindCaseSLA, Severity: "S1"}); got != nil {
		t.Errorf("CustomLevels(Draco) = %v, want nil: the no-ABT rule's 90 is not Draco's", got)
	}
	if !set.HasCustomLevels() {
		t.Error("HasCustomLevels = false with a no-ABT rule's custom level")
	}
}

// NewSet keeps a no-ABT rule with no teams, ignores the teams of one that
// lists some, still skips a rule with neither, and names an unnamed no-ABT
// rule's space "No ABT assigned".
func TestNewSet_NoABTRule(t *testing.T) {
	set := NewSet([]Rule{
		{ID: "7888b025-2da3-4a8c-ad7d-873df7dcc4e8", NoABT: true, Teams: []string{}, WebhookURL: noABTURL,
			Options: []Option{{Kind: "case_new"}}},
		{ID: "listed", NoABT: true, Teams: []string{"Draco"}, WebhookURL: dracoURL,
			Options: []Option{{Kind: "case_new"}}},
		{ID: "no-team", Teams: nil, WebhookURL: americaURL, Options: []Option{{Kind: "case_new"}}},
		{ID: "no-alert", NoABT: true, WebhookURL: weekendURL, Options: []Option{{Kind: "case_sla"}}},
	})
	kept, spaces, _, skipped := set.LoadSummary()
	if kept != 2 || spaces != 2 || len(skipped) != 2 {
		t.Errorf("LoadSummary = %d kept, %d spaces, skipped %v; want 2, 2 and no-team, no-alert", kept, spaces, skipped)
	}
	if got := set.Match(Alert{Team: "Draco", Kind: KindCaseNew}); got != nil {
		t.Errorf("Match(Draco) = %v, want nil: a no-ABT rule's listed teams are ignored", got)
	}
	want := []string{AudienceFor(dracoURL), AudienceFor(noABTURL)}
	slices.Sort(want)
	if got := set.Match(Alert{NoABT: true, Kind: KindCaseNew}); !slices.Equal(got, want) {
		t.Errorf("Match(no team) = %v, want both no-ABT spaces %v", got, want)
	}
	if got, want := set.Space(AudienceFor(noABTURL)), "No ABT assigned (rule 7888b025)"; got != want {
		t.Errorf("Space = %q, want %q", got, want)
	}
}

// ResolveTeam prefers abtTeam, falls back to an older publisher's team, and
// keeps noABT only when neither names a team.
func TestResolveTeam(t *testing.T) {
	tests := []struct {
		abtTeam, team string
		noABT         bool
		wantTeam      string
		wantNoABT     bool
	}{
		{"Draco", "", false, "Draco", false},
		{"Draco", "Atlas", false, "Draco", false},
		{"", "Draco", false, "Draco", false},
		{"", "Draco", true, "Draco", false},
		{"Draco", "", true, "Draco", false},
		{"", "", true, "", true},
		{"", "", false, "", false},
		{"  ", " ", true, "", true},
	}
	for _, tt := range tests {
		team, noABT := ResolveTeam(tt.abtTeam, tt.team, tt.noABT)
		if team != tt.wantTeam || noABT != tt.wantNoABT {
			t.Errorf("ResolveTeam(%q, %q, %v) = %q, %v; want %q, %v",
				tt.abtTeam, tt.team, tt.noABT, team, noABT, tt.wantTeam, tt.wantNoABT)
		}
	}
}

// CustomLevelsAnyTeam lists every rule's custom levels for the kind and
// severity, whatever its team.
func TestSetCustomLevelsAnyTeam(t *testing.T) {
	set := NewSet(append(exampleRules(), Rule{ID: "r-noabt", NoABT: true, WebhookURL: noABTURL,
		Options: every([]string{"S0", "S1"}, 90, 100)}))
	want := set.CustomLevels(Alert{Team: "Draco", Kind: KindCaseSLA, Severity: "S1"})
	for _, l := range set.CustomLevels(Alert{NoABT: true, Kind: KindCaseSLA, Severity: "S1"}) {
		if !slices.Contains(want, l) {
			want = append(want, l)
		}
	}
	slices.Sort(want)
	if got := set.CustomLevelsAnyTeam(Alert{Kind: KindCaseSLA, Severity: "S1"}); !slices.Equal(got, want) || len(got) == 0 {
		t.Errorf("CustomLevelsAnyTeam = %v, want %v (non-empty)", got, want)
	}
	if got := set.CustomLevelsAnyTeam(Alert{Kind: KindCaseNew}); got != nil {
		t.Errorf("CustomLevelsAnyTeam(case_new) = %v, want nil", got)
	}
}
