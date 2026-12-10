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
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// The "both" channel posts a Chat card to the SME team's own room (saved on
// the Alert Settings SME tab) for each round, and one when the calls end. A
// closed case, or one with a solution proposed, stops the calls like a closed
// issue.

type fakeChat struct {
	mu        sync.Mutex
	rounds    []notifications.SMEGitIssueRoundAlert
	ended     []notifications.SMEGitIssueEndedAlert
	audiences []string
	err       error
}

func (c *fakeChat) SendSMEGitIssueRoundAlert(_ context.Context, audience string, a notifications.SMEGitIssueRoundAlert) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.audiences = append(c.audiences, audience)
	c.rounds = append(c.rounds, a)
	return c.err
}

func (c *fakeChat) SendSMEGitIssueEndedAlert(_ context.Context, audience string, a notifications.SMEGitIssueEndedAlert) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.audiences = append(c.audiences, audience)
	c.ended = append(c.ended, a)
	return c.err
}

func caseLinkFor(id string) string { return "https://csm.example/cases/" + id }

// withRoom gives the test team (key "integration") chat as its saved room.
func withRoom(p *Pager, chat *fakeChat) {
	rooms := NewRooms()
	rooms.Set(map[string]Room{"integration": {Chat: chat, Audience: "SME Integration room"}})
	p.WithCaseLink(caseLinkFor).WithRooms(rooms)
}

func withChannel(saved, channel string) string {
	return strings.Replace(saved, `"channel":"call"`, `"channel":"`+channel+`"`, 1)
}

// Scenario: channel "both" calls each level and posts one card per round to
// the team's room, then one when the calls end, all naming the issue.
func TestChatScenario_BothPostsACardEachRoundAndAtTheEnd(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	chat := &fakeChat{}
	withRoom(p, chat)
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com", "L2=l2@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 {
		t.Fatalf("calls = %d, want L1, L2 and the lead at L3", call.calls)
	}
	if len(chat.rounds) != 3 || len(chat.ended) != 1 {
		t.Fatalf("cards: %d rounds, %d ended; want 3 and 1", len(chat.rounds), len(chat.ended))
	}
	for _, a := range chat.audiences {
		if a != "SME Integration room" {
			t.Fatalf("audience %q, want the team's own room", a)
		}
	}
	first := chat.rounds[0]
	if first.Round != 1 || first.Rounds != 3 || first.Level != "L1" || strings.Join(first.Called, ",") != "l1" ||
		first.Repository != "example-org/integration-repo" || first.IssueNumber != 42 || first.Priority != "P0" ||
		first.Team != "Integration" || first.CaseNumber != "CS0001" || first.CaseLink != "https://csm.example/cases/case-1" {
		t.Fatalf("round 1 card = %+v", first)
	}
	if last := chat.rounds[2]; last.Level != "L3, nobody holds L3: the leads" || strings.Join(last.Called, ",") != "Lead B" {
		t.Fatalf("round 3 card = %+v", last)
	}
	if !strings.Contains(chat.ended[0].Reason, "all 3 rounds completed") {
		t.Fatalf("ended card = %+v", chat.ended[0])
	}
}

// Scenario: a round that calls nobody still posts its card, saying why.
func TestChatScenario_ASkippedRoundSaysWhy(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	chat := &fakeChat{}
	withRoom(p, chat)
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com", "L3=l3@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 21*time.Minute)
	if len(chat.rounds) != 2 {
		t.Fatalf("round cards = %d, want 2", len(chat.rounds))
	}
	if r := chat.rounds[1]; r.Skipped != "nobody holds L2; skipped" || len(r.Called) != 0 {
		t.Fatalf("round 2 card = %+v", r)
	}
}

type failingCaller struct{ calls int }

func (c *failingCaller) MakeCall(context.Context, string, string) (notifications.Call, error) {
	c.calls++
	return notifications.Call{}, errors.New("twilio down")
}

// Scenario: the card names only the people actually called, never one with
// no phone number.
func TestChatScenario_TheCardNamesOnlyThoseCalled(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	chat := &fakeChat{}
	withRoom(p, chat)
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com,l1b@example.com")
	ent.noNumber = map[string]bool{"l1b@example.com": true}
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 || len(chat.rounds) != 1 {
		t.Fatalf("calls %d, cards %d; want 1 and 1", call.calls, len(chat.rounds))
	}
	if r := chat.rounds[0]; strings.Join(r.Called, ",") != "l1" || r.Skipped != "" {
		t.Fatalf("round 1 card = %+v, want only l1 called", r)
	}
}

// Scenario: a level whose people all have no phone number calls nobody: the
// card says why, and a WARN with the reason is logged.
func TestChatScenario_NobodyWithANumberSaysWhyAndWarns(t *testing.T) {
	logs := captureLog(t)
	p, ent, call, clk := setup(t, nil)
	chat := &fakeChat{}
	withRoom(p, chat)
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com", "L2=l2@example.com")
	ent.noNumber = map[string]bool{"l1@example.com": true}
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 0 || len(chat.rounds) != 1 {
		t.Fatalf("calls %d, cards %d; want 0 and 1", call.calls, len(chat.rounds))
	}
	if r := chat.rounds[0]; len(r.Called) != 0 || !strings.Contains(r.Skipped, "no phone number") {
		t.Fatalf("round 1 card = %+v, want nobody called for want of a number", r)
	}
	got := logs.lines(nobodyCalledMsg)
	if len(got) != 1 {
		t.Fatalf("%d %q lines, want 1", len(got), nobodyCalledMsg)
	}
	for _, want := range []string{"level=WARN", "round=1", "lastRound=false", "no phone number"} {
		if !strings.Contains(got[0], want) {
			t.Fatalf("log line %q lacks %q", got[0], want)
		}
	}
	if strings.Contains(got[0], "@") {
		t.Fatalf("log line carries an email: %q", got[0])
	}
}

// Scenario: a level whose every call fails says so on the card and in a WARN.
func TestChatScenario_EveryCallFailedSaysWhyAndWarns(t *testing.T) {
	logs := captureLog(t)
	p, ent, _, clk := setup(t, nil)
	failing := &failingCaller{}
	p.caller = failing
	chat := &fakeChat{}
	withRoom(p, chat)
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if failing.calls != 1 || len(chat.rounds) != 1 {
		t.Fatalf("call attempts %d, cards %d; want 1 and 1", failing.calls, len(chat.rounds))
	}
	if r := chat.rounds[0]; len(r.Called) != 0 || !strings.Contains(r.Skipped, "failed") {
		t.Fatalf("round 1 card = %+v, want nobody called because the call failed", r)
	}
	if got := logs.lines(nobodyCalledMsg); len(got) != 1 || !strings.Contains(got[0], "failed") {
		t.Fatalf("%q lines = %q", nobodyCalledMsg, got)
	}
}

// Scenario: "call" and "log" post no card.
func TestChatScenario_CallAndLogPostNoCard(t *testing.T) {
	for _, channel := range []string{"call", "log"} {
		p, ent, _, clk := setup(t, nil)
		chat := &fakeChat{}
		withRoom(p, chat)
		ent.saved = withChannel(savedJSON, channel)
		if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
			t.Fatal(err)
		}
		advance(t, p, clk, 31*time.Minute)
		if len(chat.rounds)+len(chat.ended) != 0 {
			t.Fatalf("%s: %d cards posted, want none", channel, len(chat.rounds)+len(chat.ended))
		}
	}
}

// Scenario: a card that cannot be posted never stops or repeats a call.
func TestChatScenario_AFailedCardDoesNotStopTheCalls(t *testing.T) {
	p, ent, call, clk := setup(t, nil)
	chat := &fakeChat{err: errors.New("chat down")}
	withRoom(p, chat)
	ent.saved = withChannel(savedJSON, "both")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 || len(chat.rounds) != 3 {
		t.Fatalf("calls %d, card attempts %d; want 3 and 3", call.calls, len(chat.rounds))
	}
}

// Scenario: the ended card says the issue was taken.
func TestChatScenario_EndedCardSaysTheIssueWasTaken(t *testing.T) {
	checker := &countingChecker{}
	p, ent, _, clk := setup(t, checker)
	chat := &fakeChat{}
	withRoom(p, chat)
	ent.saved = withChannel(savedJSON, "both")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	checker.st = IssueStatus{Taken: true, TakenBy: "sme-1"}
	advance(t, p, clk, 40*time.Minute)
	if len(chat.rounds) != 1 || len(chat.ended) != 1 || !strings.Contains(chat.ended[0].Reason, "taken") {
		t.Fatalf("cards: rounds %d, ended %+v", len(chat.rounds), chat.ended)
	}
}

type fakeCaseState struct {
	mu    sync.Mutex
	state string
	err   error
	reads []string
}

func (f *fakeCaseState) CaseState(_ context.Context, caseID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, caseID)
	return f.state, f.err
}

// Scenario: a closed case stops the calls, with the reason in the summary.
// Both spellings entity-service may answer with count.
func TestCaseScenario_AClosedOrSolvedCaseStopsTheCalls(t *testing.T) {
	for _, tc := range []struct{ state, why string }{
		{"closed", "the case was closed"},
		{"Closed", "the case was closed"},
		{"solution_proposed", "a solution was proposed on the case"},
		{"Solution Proposed", "a solution was proposed on the case"},
	} {
		p, ent, call, clk := setup(t, &countingChecker{})
		cases := &fakeCaseState{state: "work_in_progress"}
		p.WithCaseState(cases)
		if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
			t.Fatal(err)
		}
		advance(t, p, clk, 11*time.Minute)
		cases.mu.Lock()
		cases.state = tc.state
		cases.mu.Unlock()
		advance(t, p, clk, 40*time.Minute)
		if call.calls != 1 {
			t.Fatalf("%s: calls = %d, want 1 (only before the case changed)", tc.state, call.calls)
		}
		if !strings.Contains(lastNote(t, ent), tc.why) {
			t.Fatalf("%s: summary = %q", tc.state, lastNote(t, ent))
		}
	}
}

// Scenario: a case that cannot be read never stops the calls.
func TestCaseScenario_AFailedCaseReadCarriesOn(t *testing.T) {
	p, _, call, clk := setup(t, &countingChecker{})
	p.WithCaseState(&fakeCaseState{err: errors.New("entity-service down")})
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 3 {
		t.Fatalf("calls = %d, want all 3", call.calls)
	}
}

// Scenario: an issue with no case reads no case until one is adopted; then
// that case's state counts.
func TestCaseScenario_OnlyALinkedCaseIsRead(t *testing.T) {
	p, _, call, clk := setup(t, &countingChecker{})
	cases := &fakeCaseState{state: "closed"}
	p.WithCaseState(cases)
	ev := p0("Product B")
	ev.CaseID, ev.CaseNumber = "", ""
	if err := p.HandleOpened(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if call.calls != 1 || len(cases.reads) != 0 {
		t.Fatalf("calls %d, case reads %v; want 1 call and no read with no case", call.calls, cases.reads)
	}
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil { // the case's own event
		t.Fatal(err)
	}
	advance(t, p, clk, 40*time.Minute)
	if call.calls != 1 || len(cases.reads) == 0 || cases.reads[0] != "case-1" {
		t.Fatalf("calls %d, case reads %v; want the adopted case read and no further call", call.calls, cases.reads)
	}
}
