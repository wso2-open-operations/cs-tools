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
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// stopMidCall runs during once, inside the first call it is asked to place:
// the provider has the request when the chain is stopped.
type stopMidCall struct {
	*fakeCaller
	during func()
}

func (s *stopMidCall) run() {
	if s.during != nil {
		d := s.during
		s.during = nil
		d()
	}
}

func (s *stopMidCall) MakeSSMLCall(ctx context.Context, to string, sp notifications.Speech) (notifications.Call, error) {
	s.run()
	return s.fakeCaller.MakeSSMLCall(ctx, to, sp)
}

func (s *stopMidCall) MakeCall(ctx context.Context, to, msg string) (notifications.Call, error) {
	s.run()
	return s.fakeCaller.MakeCall(ctx, to, msg)
}

// A call the provider accepted while the chain was being stopped is reported
// as called after the end: the end's snapshot froze it as never called, and
// entity-service takes a later definite outcome over that.
func TestChainReport_CallAcceptedDuringAStopIsReportedCalled(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	caller := &stopMidCall{fakeCaller: &fakeCaller{}}
	e := testEngine(store, caller, &fakeNotes{}, enabled())
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	handle(t, e, createdEvent(t, "CRITICAL", testClock))
	caller.during = func() {
		st, found, err := store.Get(ctx, testIncidentID)
		if err != nil || !found {
			t.Fatalf("setup: the chain is not stored: %v", err)
		}
		if err := e.stopLadder(ctx, testIncidentID, st, cancelAssigned); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Tick(ctx, testClock.Add(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(caller.placed) != 1 {
		t.Fatalf("setup: %d calls placed, want the one in flight", len(caller.placed))
	}
	ends := reports.ends()
	if len(ends) != 1 || ends[0].Status != string(chainAcknowledged) {
		t.Fatalf("ended snapshots = %+v; want one acknowledged end", ends)
	}
	end := ends[0]
	if got := end.Levels[0].Calls[0].Outcome; got != "cancelled" {
		t.Fatalf("setup: the end froze the in-flight call as %q; want cancelled", got)
	}
	late := reports.last(t)
	if late.ChainID != end.ChainID || late.Status != string(chainRunning) {
		t.Fatalf("last report = %s %s; want a correction of %s after its end", late.ChainID, late.Status, end.ChainID)
	}
	if late.ReportedAt.After(end.ReportedAt) {
		t.Fatalf("the correction is stamped %v, after the end's %v: it would make the chain look running again", late.ReportedAt, end.ReportedAt)
	}
	first := late.Levels[0].Calls[0]
	if first.Outcome != "called" {
		t.Fatalf("the accepted call is reported %q; want called", first.Outcome)
	}
	for _, l := range late.Levels {
		for _, c := range l.Calls[1:] {
			if c.Outcome == "called" {
				t.Fatalf("a call that never went out is reported called: %+v", c)
			}
		}
	}
}

// reportName applies entity-service's own clean-up first, so a name made only
// of control characters is sent as "Unnamed" rather than rejected there,
// which would drop the whole snapshot.
func TestReportName_ControlCharacters(t *testing.T) {
	for in, want := range map[string]string{
		"\x00":          "Unnamed",
		" \x07\t ":      "Unnamed",
		" Amy\tLee\x07": "Amy Lee",
		"Amy\nLee":      "Amy Lee",
	} {
		if got := reportName(in); got != want {
			t.Errorf("reportName(%q) = %q, want %q", in, got, want)
		}
	}
}

// failLastWake makes RemoveWakes fail for the members it is told to.
type failLastWake struct {
	*memStore
	fail func(members []string) bool
}

func (f *failLastWake) RemoveWakes(ctx context.Context, members ...string) error {
	if f.fail != nil && f.fail(members) {
		return errors.New("redis down")
	}
	return f.memStore.RemoveWakes(ctx, members...)
}

// A chain whose last call is saved but whose wake entry cannot be removed is
// still reported finished: the next tick only drops the wake entry, so a
// report left for after the clean-up would never be sent.
func TestChainReport_FinishedEvenWhenTheLastWakeCannotBeCleared(t *testing.T) {
	ctx := context.Background()
	mem := newMemStore()
	store := &failLastWake{memStore: mem}
	e := testEngine(store, &fakeCaller{}, &fakeNotes{}, enabled())
	reports := &fakeChainReports{}
	e.WithChainReporter(reports)
	handle(t, e, createdEvent(t, "CRITICAL", testClock))
	st, _, _ := mem.Get(ctx, testIncidentID)
	last := len(st.Plan.Calls) - 1
	lastMember := wakeMember(testIncidentID, last)
	store.fail = func(members []string) bool { return slices.Contains(members, lastMember) }

	for m := 1; m <= 240; m++ {
		_ = e.Tick(ctx, testClock.Add(time.Duration(m)*time.Minute))
	}
	got := reports.last(t)
	if got.Status != string(chainFinished) {
		t.Fatalf("last report = %q; want finished although the last wake entry stayed", got.Status)
	}
}
