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
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// withABTAlerts is WithABTAlerts for a test, stopping its workers at the end.
func withABTAlerts(t *testing.T, e *Engine, rules abtAlertMatcher, cards abtCardSender) {
	t.Helper()
	e.WithABTAlerts(rules, cards)
	t.Cleanup(func() { e.StopABTPosts(context.Background()) })
}

// waitABTPosts waits for the ABT SLA cards queued so far.
func (e *Engine) waitABTPosts() {
	if e.abtPosts != nil {
		e.abtPosts.Wait()
	}
}

// blockingABTCards holds every post until release is closed or the post's
// context ends, standing for a slow ABT space.
type blockingABTCards struct {
	release chan struct{}
	started chan string
	mu      sync.Mutex
	calls   []string
	errs    []error
}

func newBlockingABTCards() *blockingABTCards {
	return &blockingABTCards{release: make(chan struct{}), started: make(chan string, 16)}
}

func (b *blockingABTCards) SendABTCaseAlert(ctx context.Context, audience string, _ notifications.ABTCaseAlert) error {
	b.started <- audience
	var err error
	select {
	case <-b.release:
	case <-ctx.Done():
		err = ctx.Err()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, audience)
	b.errs = append(b.errs, err)
	return err
}

func (b *blockingABTCards) results() ([]string, []error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.calls...), append([]error(nil), b.errs...)
}

// dueDracoMembers sets up n due 50% response tiers for Draco S1 cases, which
// both Draco's own space and slaABTRules' "america" rule take.
func dueDracoMembers(st *fakeStore, n int) map[string]clockState {
	past := time.Now().Add(-time.Minute)
	states := map[string]clockState{}
	for i := range n {
		caseID := "case-" + string(rune('a'+i))
		states[caseID+"|response"] = clockState{Found: true, IsActive: true, Stage: "IN_PROGRESS", StartedOn: &past, BusinessElapsedPercent: 50}
		st.clocks[caseID+"|response"] = ClockMeta{CaseNumber: "CS-" + caseID, Team: "Draco", Priority: "CRITICAL", CaseType: "CASE", StartedAt: past}
		st.wake[wakeMember(caseID, "response", 50)] = past
	}
	return states
}

// A slow ABT space does not hold the tick: every due member's shared SLA
// card goes out while the first member's ABT card is still being posted, and
// the ABT cards follow once the space answers.
func TestTick_SLABreach_SlowABTSpaceDoesNotDelayLaterMembers(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{spaces: map[string]bool{"Draco": true}}
	cards := newBlockingABTCards()
	e := newTestEngine(st, chat, &fakePublisher{})
	e.now = func() time.Time { return weekdayNoonIST }
	e.entity = &fakeEntityClockStatus{states: dueDracoMembers(st, 3)}
	withABTAlerts(t, e, slaABTRules(), cards)

	done := make(chan error, 1)
	go func() { done <- e.Tick(context.Background(), time.Now()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Tick: %v", err)
		}
	case <-time.After(5 * time.Second):
		close(cards.release)
		t.Fatal("Tick waited on a slow ABT space")
	}
	if n := len(chat.calls); n != 3 {
		t.Errorf("shared SLA cards = %d, want one per due member (3)", n)
	}
	close(cards.release)
	e.waitABTPosts()
	if calls, _ := cards.results(); len(calls) != 3 {
		t.Errorf("ABT cards = %d, want 3 once the space answers", len(calls))
	}
}

// Stopping gives an ABT post in flight until its context ends, then cancels
// it, and a tier reached after that sends no ABT card.
func TestEngine_StopABTPosts_BoundsTheWait(t *testing.T) {
	st := newFakeStore()
	chat := &fakeChat{spaces: map[string]bool{"Draco": true}}
	cards := newBlockingABTCards()
	defer close(cards.release)
	e := newTestEngine(st, chat, &fakePublisher{})
	e.now = func() time.Time { return weekdayNoonIST }
	e.entity = &fakeEntityClockStatus{states: dueDracoMembers(st, 1)}
	withABTAlerts(t, e, slaABTRules(), cards)
	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	<-cards.started

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	e.StopABTPosts(ctx)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("StopABTPosts took %v, want about its 50ms grace", took)
	}
	if _, errs := cards.results(); len(errs) != 1 || !errors.Is(errs[0], context.Canceled) {
		t.Errorf("post errors = %v, want the one post cancelled", errs)
	}

	// A tier reached after the stop: the shared card still goes, the ABT
	// card is dropped.
	e.entity = &fakeEntityClockStatus{states: dueDracoMembers(st, 2)}
	delete(st.wake, wakeMember("case-a", "response", 50)) // only case-b is new
	if err := e.Tick(context.Background(), time.Now()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	e.waitABTPosts()
	if calls, _ := cards.results(); len(calls) != 1 {
		t.Errorf("ABT posts = %d after the stop, want still 1", len(calls))
	}
	if n := len(chat.calls); n != 2 {
		t.Errorf("shared SLA cards = %d, want 2", n)
	}
}
