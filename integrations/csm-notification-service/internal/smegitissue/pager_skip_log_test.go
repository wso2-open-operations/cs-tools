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
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// A round that calls nobody must leave a log line. For an issue with no case
// the log is the only record: the round's text goes into the schedule, and the
// schedule is deleted when the calls end.

type lockedLog struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) lines(msg string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, line := range strings.Split(l.buf.String(), "\n") {
		if strings.Contains(line, `msg="`+msg+`"`) {
			out = append(out, line)
		}
	}
	return out
}

func captureLog(t *testing.T) *lockedLog {
	t.Helper()
	l := &lockedLog{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return l
}

const (
	nobodyCalledMsg = "sme git issue: nobody called this round"
	roundSkippedMsg = "sme git issue: round skipped"
)

// noLeadSaved is savedJSON without the all-products lead, so Product A has no
// SME lead to fall back on.
var noLeadSaved = strings.Replace(savedJSON, `{"name":"Lead All","email":"all@example.com","products":[]},`, "", 1)

// Scenario: L3 is empty and the team has no lead: the last round calls nobody,
// and a WARN says so, with the round and the reason.
func TestSkipLogScenario_LastRoundCallsNobodyWarns(t *testing.T) {
	logs := captureLog(t)
	p, ent, call, clk := setup(t, nil)
	ent.saved = noLeadSaved
	ent.roster("L1=l1@example.com", "L2=l2@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product A")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 2 {
		t.Fatalf("calls = %d, want L1 and L2 only", call.calls)
	}
	got := logs.lines(nobodyCalledMsg)
	if len(got) != 1 {
		t.Fatalf("%d %q lines, want 1:\n%s", len(got), nobodyCalledMsg, strings.Join(got, "\n"))
	}
	line := got[0]
	for _, want := range []string{"level=WARN", "round=3", "lastRound=true", "the team has no SME lead", "repository=", "issue="} {
		if !strings.Contains(line, want) {
			t.Fatalf("log line %q lacks %q", line, want)
		}
	}
	if strings.Contains(line, "@") {
		t.Fatalf("log line carries an email: %q", line)
	}
}

// Scenario: nobody rostered and no lead: every round calls nobody, and each
// one is logged.
func TestSkipLogScenario_NobodyToCallAtAnyRoundWarnsEachRound(t *testing.T) {
	logs := captureLog(t)
	p, ent, call, clk := setup(t, nil)
	ent.saved = noLeadSaved
	if err := p.HandleOpened(context.Background(), p0("Product A")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if call.calls != 0 {
		t.Fatalf("calls = %d, want none", call.calls)
	}
	got := logs.lines(nobodyCalledMsg)
	if len(got) != 3 {
		t.Fatalf("%d %q lines, want one per round:\n%s", len(got), nobodyCalledMsg, strings.Join(got, "\n"))
	}
	for i, line := range got {
		if !strings.Contains(line, "level=WARN") || !strings.Contains(line, "nobody is rostered and the team has no SME lead") {
			t.Fatalf("round %d line = %q", i+1, line)
		}
	}
}

// Scenario: an empty L2 while L1 and L3 are rostered is skipped on purpose:
// an INFO line, not a warning, since L3 is still called.
func TestSkipLogScenario_AnEmptyMiddleLevelIsLoggedAsSkipped(t *testing.T) {
	logs := captureLog(t)
	p, ent, _, clk := setup(t, nil)
	ent.roster("L1=l1@example.com", "L3=l3@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 31*time.Minute)
	if got := logs.lines(nobodyCalledMsg); len(got) != 0 {
		t.Fatalf("unexpected warning: %q", got)
	}
	got := logs.lines(roundSkippedMsg)
	if len(got) != 1 {
		t.Fatalf("%d %q lines, want 1", len(got), roundSkippedMsg)
	}
	for _, want := range []string{"level=INFO", "round=2", "nobody holds L2"} {
		if !strings.Contains(got[0], want) {
			t.Fatalf("log line %q lacks %q", got[0], want)
		}
	}
}
