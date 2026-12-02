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

package paging

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

const (
	testIssueCaseID = "e0048c8e-1bd5-4a10-8d4e-64a2604bcb6e"
	// internalRepo is the repository of the seeded internal team "wso2-apim-internal".
	internalRepo = "wso2-enterprise/wso2-apim-internal"
)

// internalCatalogue is the SRE catalogue plus two internal teams on their
// own Day windows, keyed by their repositories' names.
func internalCatalogue() *scheduleCatalogue {
	cat := rotaCatalogue(true)
	cat.Teams = append(cat.Teams,
		catalogueTeam{Key: "wso2-apim-internal", Name: "API Manager (internal)", Family: familyInternal, RotaCode: optStr("INTERNAL_APIM")},
		catalogueTeam{Key: "wso2-iam-internal", Name: "Identity (internal)", Family: familyInternal, RotaCode: optStr("INTERNAL_IAM")})
	cat.Zones = append(cat.Zones,
		catalogueZone{Code: "APIM_D", RotaCode: optStr("INTERNAL_APIM")},
		catalogueZone{Code: "IAM_D", RotaCode: optStr("INTERNAL_IAM")})
	cat.Shifts = append(cat.Shifts,
		catalogueShift{Code: "INTERNAL_APIM_DAY", Family: familyInternal, ZoneCode: optStr("APIM_D")},
		catalogueShift{Code: "INTERNAL_IAM_DAY", Family: familyInternal, ZoneCode: optStr("IAM_D")})
	return cat
}

// internalReader is the internal team with L1, L2 and L3 rostered on its Day
// window, plus its members (an engineer not on the rota and the lead).
func internalReader(rostered bool) *stubScheduleReader {
	r := &stubScheduleReader{catalogue: internalCatalogue(), members: []teamMember{
		member("wso2-apim-internal", "zed@example.com", "engineer", ""),
		member("wso2-apim-internal", "amy@example.com", "engineer", ""),
		member("wso2-apim-internal", "lead@example.com", roleLead, ""),
	}}
	if rostered {
		r.onDuty = []onDutyAssignment{
			held("apim-l1", "wso2-apim-internal", "INTERNAL_APIM_DAY", "L1"),
			held("apim-l2", "wso2-apim-internal", "INTERNAL_APIM_DAY", "L2"),
			held("apim-l3", "wso2-apim-internal", "INTERNAL_APIM_DAY", "L3"),
			// The other internal team, never this one's rung.
			held("iam-l1", "wso2-iam-internal", "INTERNAL_IAM_DAY", "L1"),
			// An SRE holder, never an internal rung.
			held("a-l1", "apollo", "SRE_TZ1_L1", ""),
		}
	}
	return r
}

var internalPhones = PhoneBook{ByEmail: map[string]string{
	"apim-l1@example.com": "+94770000011", "apim-l2@example.com": "+94770000012", "apim-l3@example.com": "+94770000013",
	"zed@example.com": "+94770000021", "amy@example.com": "+94770000022", "lead@example.com": "+94770000023",
	"iam-l1@example.com": "+94770000031",
}}

// internalEngine is a call-only SRE engine over reader with the internal page on.
func internalEngine(reader *stubScheduleReader, store *memStore, caller *fakeCaller, notes *fakeNotes, internal InternalConfig) *Engine {
	cfg := EngineConfig{CallSendingEnabled: true, Channel: ChannelCall, Kind: LadderSRE, Internal: internal}
	return &Engine{
		policies:  withPolicy(withSREPolicy(DefaultPolicy, cfg.Ladder.Timing.Policy()), InternalPolicyKey, internal.Policy()),
		resolver:  rotaResolver(reader, "").WithPhoneBook(internalPhones),
		notifiers: []notifier{voiceNotifier{calls: caller}},
		store:     store,
		notes:     notes,
		cfg:       cfg,
		clock:     func() time.Time { return testClock },
	}
}

func filedIssue(repo string, number int) events.CaseGithubIssueCreatedPayload {
	return events.CaseGithubIssueCreatedPayload{
		CaseID: testIssueCaseID, CaseNumber: "CS0001001", WSO2CaseID: "WSO2-1000", CaseTitle: "Gateway 502",
		Severity: "CRITICAL", Product: "WSO2 API Manager", Team: "Phoenix",
		IssueURL: "https://github.com/" + repo + "/issues/" + "42", IssueNumber: number, IssueRepo: repo,
		Reason: "default", PriorityLevel: "Priority/Immediate(P0)", FiledByEmail: "engineer@example.com",
	}
}

// file delivers the event the way the dispatcher does, then ticks at now,
// which places L1.
func file(t *testing.T, e *Engine, p events.CaseGithubIssueCreatedPayload) {
	t.Helper()
	if err := e.HandleCaseGithubIssue(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), testClock); err != nil {
		t.Fatal(err)
	}
}

func placedTo(c *fakeCaller) []string {
	var out []string
	for _, p := range c.placed {
		out = append(out, p.to)
	}
	return out
}

// THE PAGE. A P0 issue filed in the team's repository calls its L1 at once,
// L2 one interval later, L3 after another, then ends; nothing stops it, the
// SRE chain is untouched, and the summary lands on the case.
func TestInternal_CallsL1ThenL2ThenL3OfTheRepositoryTeam(t *testing.T) {
	caller, notes, store := &fakeCaller{}, &fakeNotes{}, newMemStore()
	e := internalEngine(internalReader(true), store, caller, notes, InternalConfig{Enabled: true})

	file(t, e, filedIssue(internalRepo, 42))
	if got := placedTo(caller); len(got) != 1 || got[0] != "+94770000011" {
		t.Fatalf("after L1: calls = %v, want the L1 holder", got)
	}
	if err := e.Tick(context.Background(), testClock.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), testClock.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	want := []string{"+94770000011", "+94770000012", "+94770000013"}
	if got := placedTo(caller); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want L1, L2, L3 in order", got)
	}
	if _, found, _ := store.Get(context.Background(), internalLadderKey(testIssueCaseID, internalRepo, 42)); found {
		t.Errorf("the ladder is still stored after its last rung; want it ended")
	}
	if _, found, _ := store.Get(context.Background(), testIssueCaseID); found {
		t.Errorf("a ladder was stored under the case id, where the SRE chain lives")
	}
	if len(notes.caseNotes) == 0 || !strings.Contains(notes.caseNotes[0], "wso2-enterprise/wso2-apim-internal #42") {
		t.Errorf("case notes = %v; want the page summary on the case", notes.caseNotes)
	}
	if len(notes.notes) != 0 {
		t.Errorf("incident notes = %v; want none, this is a case", notes.notes)
	}
}

// UNTIL THE ROTA IS MARKED, THE MEMBERS ARE THE LADDER: engineers by email,
// the lead last.
func TestInternal_MembersAnswerWhileNoRotaIsMarked(t *testing.T) {
	caller, notes := &fakeCaller{}, &fakeNotes{}
	e := internalEngine(internalReader(false), newMemStore(), caller, notes, InternalConfig{Enabled: true})

	file(t, e, filedIssue(internalRepo, 42))
	for _, at := range []time.Duration{5 * time.Minute, 10 * time.Minute} {
		if err := e.Tick(context.Background(), testClock.Add(at)); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"+94770000022", "+94770000021", "+94770000023"}
	if got := placedTo(caller); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want amy, zed, then the lead", got)
	}
}

// A repository no internal team owns pages nobody and says so on the case.
func TestInternal_UnknownRepositoryPagesNobody(t *testing.T) {
	caller, notes := &fakeCaller{}, &fakeNotes{}
	e := internalEngine(internalReader(true), newMemStore(), caller, notes, InternalConfig{Enabled: true})

	file(t, e, filedIssue("wso2-enterprise/some-other-repo", 7))
	if len(caller.placed) != 0 {
		t.Fatalf("calls = %v, want none", caller.placed)
	}
	if n := notes.caseNotes; len(n) != 1 || !strings.Contains(n[0], "NO_INTERNAL_TEAM") {
		t.Errorf("case notes = %v; want NO_INTERNAL_TEAM", n)
	}
}

// Off unless the file turns it on, and only the SRE engine pages.
func TestInternal_OffByDefaultAndSREEngineOnly(t *testing.T) {
	for name, cfg := range map[string]EngineConfig{
		"disabled":   {CallSendingEnabled: true, Channel: ChannelCall, Kind: LadderSRE},
		"cre engine": {CallSendingEnabled: true, Channel: ChannelCall, Kind: LadderCRE, Internal: InternalConfig{Enabled: true}},
	} {
		t.Run(name, func(t *testing.T) {
			caller, notes := &fakeCaller{}, &fakeNotes{}
			e := internalEngine(internalReader(true), newMemStore(), caller, notes, cfg.Internal)
			e.cfg = cfg
			file(t, e, filedIssue(internalRepo, 42))
			if len(caller.placed) != 0 || len(notes.caseNotes) != 0 {
				t.Fatalf("calls = %v notes = %v; want nothing", caller.placed, notes.caseNotes)
			}
		})
	}
}

// A redelivered event is one page, not two -- while the ladder is running,
// and after it has run and its state is gone.
func TestInternal_RedeliveryIsOnePage(t *testing.T) {
	caller, notes := &fakeCaller{}, &fakeNotes{}
	e := internalEngine(internalReader(true), newMemStore(), caller, notes, InternalConfig{Enabled: true})

	file(t, e, filedIssue(internalRepo, 42))
	file(t, e, filedIssue(internalRepo, 42))
	if got := placedTo(caller); len(got) != 1 {
		t.Fatalf("calls = %v, want one", got)
	}
	if len(notes.caseNotes) != 1 {
		t.Errorf("case notes = %d, want one", len(notes.caseNotes))
	}
	for _, at := range []time.Duration{5 * time.Minute, 10 * time.Minute} {
		if err := e.Tick(context.Background(), testClock.Add(at)); err != nil {
			t.Fatal(err)
		}
	}
	if got := placedTo(caller); len(got) != 3 {
		t.Fatalf("calls = %v, want the three rungs", got)
	}
	// The ladder has run and been deleted; the same event again pages nobody.
	file(t, e, filedIssue(internalRepo, 42))
	if got := placedTo(caller); len(got) != 3 {
		t.Fatalf("calls = %v after a late redelivery, want still three", got)
	}
	// A different issue, or the same number in another repository, is its own page.
	file(t, e, filedIssue("wso2-enterprise/choreo", 42))
	if got := placedTo(caller); len(got) != 3 {
		t.Fatalf("calls = %v; a repository with no team must page nobody", got)
	}
	file(t, e, filedIssue(internalRepo, 43))
	if got := placedTo(caller); len(got) != 4 {
		t.Fatalf("calls = %v, want a fourth for the next issue", got)
	}
	// The same issue number in a repository another team owns pages that team.
	file(t, e, filedIssue("wso2-enterprise/wso2-iam-internal", 42))
	if got := placedTo(caller); len(got) != 5 || got[4] != "+94770000031" {
		t.Fatalf("calls = %v, want a fifth, to the Identity team's L1", got)
	}
}

// A crash between the two store writes must not lose the page: with the
// state written first, a redelivery finds it and resumes, taking the marker
// then. Simulated by running the handler, dropping the marker, and handling
// the record again: one ladder, one page.
func TestInternal_RedeliveryAfterCrashBeforeTheMarkerResumes(t *testing.T) {
	caller, notes, store := &fakeCaller{}, &fakeNotes{}, newMemStore()
	e := internalEngine(internalReader(true), store, caller, notes, InternalConfig{Enabled: true})
	if err := e.HandleCaseGithubIssue(context.Background(), filedIssue(internalRepo, 42)); err != nil {
		t.Fatal(err)
	}
	key := internalLadderKey(testIssueCaseID, internalRepo, 42)
	if err := store.ReleaseCall(context.Background(), internalPageMarker(key)); err != nil {
		t.Fatal(err)
	}
	file(t, e, filedIssue(internalRepo, 42))
	if got := placedTo(caller); len(got) != 1 {
		t.Fatalf("calls = %v, want the one L1 call", got)
	}
	if ok, _ := store.ClaimCall(context.Background(), internalPageMarker(key), internalPageTTL); ok {
		t.Errorf("the marker was not taken on resume")
	}
}

// failingNthOnDuty is the rota reader with its n-th on-duty read failing:
// L2 opens at the second read, so L1 and L3 resolve and L2 does not.
type failingNthOnDuty struct {
	*stubScheduleReader
	n, reads int
}

func (f *failingNthOnDuty) OnDutyAt(ctx context.Context, at time.Time, includeOnLeave bool) ([]onDutyAssignment, error) {
	f.reads++
	if f.reads == f.n {
		return nil, context.DeadlineExceeded
	}
	return f.stubScheduleReader.OnDutyAt(ctx, at, includeOnLeave)
}

// One rung the rota could not be asked for, between two it could, is still
// an error to retry: no ladder with a gap is ever stored.
func TestInternal_OneUnresolvedRungIsRetried(t *testing.T) {
	caller, notes, store := &fakeCaller{}, &fakeNotes{}, newMemStore()
	reader := &failingNthOnDuty{stubScheduleReader: internalReader(true), n: 2}
	e := internalEngine(internalReader(true), store, caller, notes, InternalConfig{Enabled: true})
	e.resolver = NewTeamScheduleResolver(reader, rotaTeams, nil).WithPhoneBook(internalPhones)
	if err := e.HandleCaseGithubIssue(context.Background(), filedIssue(internalRepo, 42)); err == nil {
		t.Fatal("want an error when one rung's rota read fails")
	}
	if _, found, _ := store.Get(context.Background(), internalLadderKey(testIssueCaseID, internalRepo, 42)); found {
		t.Errorf("a ladder with a missing rung was stored")
	}
	if len(caller.placed) != 0 {
		t.Errorf("calls = %v, want none", caller.placed)
	}
}

// The ladder key tells issues of different repositories apart.
func TestInternalLadderKey_IncludesTheRepository(t *testing.T) {
	a := internalLadderKey("c", "WSO2-Enterprise/Repo-A", 1)
	if a != internalLadderKey("c", "wso2-enterprise/repo-a", 1) {
		t.Errorf("key differs by case: %q", a)
	}
	if a == internalLadderKey("c", "wso2-enterprise/repo-b", 1) {
		t.Errorf("key ignores the repository: %q", a)
	}
}

// With no rota marked, a member on leave that day is left out of the order
// (onLeave: skip), so the rungs are the available members.
func TestInternal_MemberFallbackSkipsLeave(t *testing.T) {
	caller, notes := &fakeCaller{}, &fakeNotes{}
	reader := internalReader(false)
	reader.away = map[string]bool{"amy@example.com": true}
	e := internalEngine(reader, newMemStore(), caller, notes, InternalConfig{Enabled: true})

	file(t, e, filedIssue(internalRepo, 42))
	for _, at := range []time.Duration{5 * time.Minute, 10 * time.Minute} {
		if err := e.Tick(context.Background(), testClock.Add(at)); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"+94770000021", "+94770000023"}
	if got := placedTo(caller); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want zed then the lead, amy being on leave", got)
	}
}

// A rota that cannot be asked is an error to retry, never a ladder missing a rung.
func TestInternal_ResolveFailureIsRetried(t *testing.T) {
	caller, notes := &fakeCaller{}, &fakeNotes{}
	reader := internalReader(true)
	reader.onDutyErr = context.DeadlineExceeded
	e := internalEngine(reader, newMemStore(), caller, notes, InternalConfig{Enabled: true})
	if err := e.HandleCaseGithubIssue(context.Background(), filedIssue(internalRepo, 42)); err == nil {
		t.Fatal("want an error when the rota cannot be read")
	}
	if len(caller.placed) != 0 {
		t.Errorf("calls = %v, want none", caller.placed)
	}
}

// internal.safety.allowedNumbers is honoured.
func TestInternal_SafetyAllowedNumbers(t *testing.T) {
	caller, notes := &fakeCaller{}, &fakeNotes{}
	e := internalEngine(internalReader(true), newMemStore(), caller, notes,
		InternalConfig{Enabled: true, Safety: SMESafety{AllowedNumbers: []string{"+94770000012"}}})

	file(t, e, filedIssue(internalRepo, 42))
	if err := e.Tick(context.Background(), testClock.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := placedTo(caller); len(got) != 1 || got[0] != "+94770000012" {
		t.Fatalf("calls = %v, want only the allowed number", got)
	}
}

func TestInternalTeamKeyFor(t *testing.T) {
	for in, want := range map[string]string{
		"wso2-enterprise/wso2-apim-internal": "wso2-apim-internal",
		"WSO2-Enterprise/Choreo":             "choreo",
		"digiops-cs":                         "digiops-cs",
		"":                                   "",
	} {
		if got := internalTeamKeyFor(in); got != want {
			t.Errorf("internalTeamKeyFor(%q) = %q, want %q", in, got, want)
		}
	}
}

// The internal section: off when absent, and refused without the SRE ladder
// that places it.
func TestConfig_InternalSection(t *testing.T) {
	cfg, err := loadYAML(t, "enabled: true\nsre:\n  enabled: true\n")
	if err != nil || cfg.Internal.Enabled {
		t.Fatalf("absent internal: %+v, %v; want disabled", cfg.Internal, err)
	}
	cfg, err = loadYAML(t, "enabled: true\nsre:\n  enabled: true\ninternal:\n  enabled: true\n  safety: {allowedNumbers: [\"+94770000001\"]}\n")
	if err != nil || !cfg.Internal.Enabled || cfg.Internal.Dialable("+94770000002") {
		t.Fatalf("internal = %+v, %v", cfg.Internal, err)
	}
	if p := cfg.Internal.Policy(); p.InitialWait != 0 || p.Levels[Level1].NotificationInterval != 5*time.Minute || p.Levels[Level3].NotificationCount != 0 {
		t.Errorf("default internal policy = %+v", p)
	}
	if _, err := loadYAML(t, "enabled: true\ninternal:\n  enabled: true\n"); err == nil {
		t.Fatal("internal.enabled without sre.enabled was accepted; the SRE engine places the page")
	}
}

// AN ANSWERED CALL STOPS THE LADDER. Twilio reports L1's call completed, so
// L2 and L3 are never rung and the case note says why; an unanswered call
// lets the ladder climb as before.
func TestInternal_AnsweredCallStopsTheRemainingRungs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status string
		calls  int
	}{
		{"answered", "completed", 1},
		{"no answer", "no-answer", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller, notes, store := &fakeCaller{}, &fakeNotes{}, newMemStore()
			e := internalEngine(internalReader(true), store, caller, notes, InternalConfig{Enabled: true})
			w := quickWatcher(context.Background(), &scriptedStatuses{script: []scriptedStatus{{status: "ringing"}, {status: tc.status}}})
			e.WithCallOutcomeWatcher(w)

			file(t, e, filedIssue(internalRepo, 42))
			w.Wait()
			for _, at := range []time.Duration{5 * time.Minute, 10 * time.Minute} {
				if err := e.Tick(context.Background(), testClock.Add(at)); err != nil {
					t.Fatal(err)
				}
			}
			if got := placedTo(caller); len(got) != tc.calls {
				t.Fatalf("calls = %v, want %d", got, tc.calls)
			}
			if _, found, _ := store.Get(context.Background(), internalLadderKey(testIssueCaseID, internalRepo, 42)); found {
				t.Errorf("the ladder is still stored; want it ended")
			}
			if tc.status == "completed" && len(notesWith(notes, "Call answered")) == 0 {
				// writeNote puts the summary on the case; the cancel reason must be in it.
				var caseNotes []string
				for _, n := range notes.caseNotes {
					if strings.Contains(n, "Call answered") {
						caseNotes = append(caseNotes, n)
					}
				}
				if len(caseNotes) == 0 {
					t.Errorf("case notes = %v; want the cancel reason", notes.caseNotes)
				}
			}
		})
	}
}
