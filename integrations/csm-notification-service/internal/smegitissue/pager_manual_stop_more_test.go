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
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// Scenario: Redis fails while the stop is being marked. The error is
// returned, so the stop event is retried.
func TestScenario_StopReturnsTheRedisError(t *testing.T) {
	p, _, _, _ := setup(t, &countingChecker{})
	dead := miniredis.RunT(t)
	p.rdb = redis.NewClient(&redis.Options{Addr: dead.Addr()})
	dead.Close()
	if err := p.Stop(context.Background(), "example-org/integration-repo#42", "by Ana Perera: wrong repository", time.Now()); err == nil {
		t.Fatal("Stop returned nil with Redis down; want the error so the event is retried")
	}
}

// Scenario: a second stop before the next step replaces the first one's
// reason: the stop mark is overwritten, so the later reason is the one the
// summary carries. The full wording is not asserted.
func TestScenario_SecondStopReplacesTheReason(t *testing.T) {
	ctx := context.Background()
	p, ent, call, clk := setup(t, &countingChecker{})
	ev := p0("Product B")
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	id := ladderID(ev.Repository, ev.IssueNumber)
	if err := p.Stop(ctx, id, "by Lead One: first-reason-text", p.now()); err != nil {
		t.Fatal(err)
	}
	if err := p.Stop(ctx, id, "by Lead Two: second-reason-text", p.now()); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 40*time.Minute)
	if call.calls != 0 {
		t.Fatalf("calls = %d, want none after the stops", call.calls)
	}
	got := lastNote(t, ent)
	if !strings.Contains(got, "second-reason-text") || strings.Contains(got, "first-reason-text") {
		t.Fatalf("summary = %q, want the later reason only", got)
	}
}

// Scenario: the logs carry that the calls were stopped by hand, never the
// typed reason (free text that may hold anything).
func TestScenario_StopLogsNeverCarryTheTypedReason(t *testing.T) {
	ctx := context.Background()
	logs := captureLog(t)
	p, _, _, clk := setup(t, &countingChecker{})
	ev := p0("Product B")
	if err := p.HandleOpened(ctx, ev); err != nil {
		t.Fatal(err)
	}
	const typed = "typed-reason-marker-7f3a"
	if err := p.Stop(ctx, ladderID(ev.Repository, ev.IssueNumber), "by Jane Lead: "+typed, p.now()); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 40*time.Minute)

	logs.mu.Lock()
	all := logs.buf.String()
	logs.mu.Unlock()
	if strings.Contains(all, typed) {
		t.Fatalf("a log line carries the typed reason:\n%s", all)
	}
	ended := logs.lines("sme git issue: calls ended")
	if len(ended) != 1 || !strings.Contains(ended[0], `reason="stopped manually"`) {
		t.Fatalf("calls-ended lines = %v, want one carrying only the stopped-manually reason", ended)
	}
}

// Scenario: with no stop link wired, a round card has none.
func TestChatScenario_RoundCardWithoutAStopLink(t *testing.T) {
	p, ent, _, clk := setup(t, nil)
	chat := &fakeChat{}
	p.WithChat(chat, caseLinkFor)
	ent.saved = withChannel(savedJSON, "both")
	ent.roster("L1=l1@example.com")
	if err := p.HandleOpened(context.Background(), p0("Product B")); err != nil {
		t.Fatal(err)
	}
	advance(t, p, clk, 11*time.Minute)
	if len(chat.rounds) == 0 {
		t.Fatal("no round card posted")
	}
	for _, r := range chat.rounds {
		if r.StopLink != "" {
			t.Errorf("round card stop link = %q, want none", r.StopLink)
		}
	}
}
