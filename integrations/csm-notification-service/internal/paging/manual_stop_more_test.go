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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// stopFailStore wraps memStore with injectable failures on the calls a manual
// stop makes. A nil error means the call passes through.
type stopFailStore struct {
	*memStore
	getErr, removeWakesErr, deleteErr, smeThroughErr, closeSMEErr error
}

func (s *stopFailStore) Get(ctx context.Context, id string) (LadderState, bool, error) {
	if s.getErr != nil {
		return LadderState{}, false, s.getErr
	}
	return s.memStore.Get(ctx, id)
}

func (s *stopFailStore) RemoveWakes(ctx context.Context, members ...string) error {
	if s.removeWakesErr != nil {
		return s.removeWakesErr
	}
	return s.memStore.RemoveWakes(ctx, members...)
}

func (s *stopFailStore) Delete(ctx context.Context, id string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	return s.memStore.Delete(ctx, id)
}

func (s *stopFailStore) SMEPagesThrough(ctx context.Context, id string, at time.Time) ([]string, error) {
	if s.smeThroughErr != nil {
		return nil, s.smeThroughErr
	}
	return s.memStore.SMEPagesThrough(ctx, id, at)
}

func (s *stopFailStore) CloseSMEPages(ctx context.Context, id string, at time.Time) ([]string, error) {
	if s.closeSMEErr != nil {
		return nil, s.closeSMEErr
	}
	return s.memStore.CloseSMEPages(ctx, id, at)
}

// placedCaseChain is a CRE engine with a case chain whose first rung has gone
// out, so the room has seen the chain and a stop is answered in its thread.
func placedCaseChain(t *testing.T, prepare func(e *Engine)) (*Engine, *memStore, *fakeChat) {
	t.Helper()
	ctx := context.Background()
	chat, store := &fakeChat{}, newMemStore()
	e := ladderEngine(LadderCRE, chat, store)
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	st, found, _ := store.Get(ctx, testIncidentID)
	if !found {
		t.Fatal("no chain for a new S1 case")
	}
	if err := e.Tick(ctx, st.Plan.Calls[0].At); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := store.Get(ctx, testIncidentID); got.PlacedCount() == 0 {
		t.Fatal("setup: no rung went out")
	}
	if prepare != nil {
		prepare(e)
	}
	return e, store, chat
}

// Scenario: the ladder cannot be loaded. The error is returned (the stop is
// retried), the chain keeps running, and an incident stop closes no SME page.
func TestManualStop_StoreGetErrorIsReturned(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("redis down")

	t.Run("case", func(t *testing.T) {
		e, store, _ := startedCaseChain(t)
		e.store = &stopFailStore{memStore: store, getErr: boom}
		err := e.Handle(ctx, stopRecord(t, events.StopTargetCase, "wrong case"))
		if !errors.Is(err, boom) {
			t.Fatalf("Handle error = %v, want the store error", err)
		}
		if _, found := store.states[testIncidentID]; !found {
			t.Fatal("the chain was removed although the stop failed")
		}
	})

	t.Run("incident with SME pages", func(t *testing.T) {
		smeChat, store, notes := &fakeChat{}, newMemStore(), &fakeNotes{}
		e := smeEngine(smeTieredReader(), store, notes, &fakeChat{}, smeChat, smeOn)
		raise(t, e, handoff("Apollo", "asgardeo", "asgardeo", testClock))
		if len(store.smePages) != 1 {
			t.Fatalf("SME pages before the stop = %d, want 1", len(store.smePages))
		}
		e.store = &stopFailStore{memStore: store, getErr: boom}
		err := e.Handle(ctx, stopRecord(t, events.StopTargetIncident, "SME not needed"))
		if !errors.Is(err, boom) {
			t.Fatalf("Handle error = %v, want the store error", err)
		}
		if len(store.smePages) != 1 {
			t.Fatalf("SME pages after the failed stop = %d, want the page left open", len(store.smePages))
		}
		if len(notesWith(notes, "Stopped manually")) != 0 {
			t.Fatal("a stop that failed wrote a stop note")
		}
	})
}

// Scenario: the same stop delivered twice. The second finds nothing running:
// it returns nil, posts no second stopped reply and writes no second note.
func TestManualStop_DeliveredTwiceActsOnce(t *testing.T) {
	ctx := context.Background()

	t.Run("case", func(t *testing.T) {
		e, _, chat := placedCaseChain(t, nil)
		rec := stopRecord(t, events.StopTargetCase, "paged by mistake")
		handle(t, e, rec)
		replies := len(chat.stopped)
		notes := len(e.notes.(*fakeNotes).caseNotes)
		if replies != 1 || notes == 0 {
			t.Fatalf("after the first stop: %d replies, %d notes", replies, notes)
		}
		if err := e.Handle(ctx, rec); err != nil {
			t.Fatalf("second delivery = %v, want nil", err)
		}
		if len(chat.stopped) != replies {
			t.Errorf("stopped replies = %d, want %d (none for the repeat)", len(chat.stopped), replies)
		}
		if got := len(e.notes.(*fakeNotes).caseNotes); got != notes {
			t.Errorf("case notes = %d, want %d (none for the repeat)", got, notes)
		}
	})

	t.Run("incident", func(t *testing.T) {
		store, notes := newMemStore(), &fakeNotes{}
		e := testEngine(store, &fakeCaller{}, notes, EngineConfig{CallSendingEnabled: true, Kind: LadderCRE})
		handle(t, e, createdEvent(t, "CRITICAL", testClock))
		rec := stopRecord(t, events.StopTargetIncident, "test incident")
		handle(t, e, rec)
		first := len(notes.notes)
		if first == 0 {
			t.Fatal("the first stop wrote no note")
		}
		if err := e.Handle(ctx, rec); err != nil {
			t.Fatalf("second delivery = %v, want nil", err)
		}
		if len(notes.notes) != first {
			t.Errorf("incident notes = %d, want %d (none for the repeat)", len(notes.notes), first)
		}
	})
}

// Scenario: a stop for a chain that already ran to its end (every rung
// called, nobody answered) does nothing: no error, no reply, no note.
func TestManualStop_ChainAlreadyFinishedDoesNothing(t *testing.T) {
	ctx := context.Background()
	chat, store := &fakeChat{}, newMemStore()
	e := ladderEngine(LadderCRE, chat, store)
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	for i := 0; i < 50; i++ {
		if _, found, _ := store.Get(ctx, testIncidentID); !found {
			break
		}
		if err := e.Tick(ctx, testClock.Add(time.Duration(i+1)*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if _, found, _ := store.Get(ctx, testIncidentID); found {
		t.Fatal("setup: the ladder did not run to its end")
	}
	notes, replies := len(e.notes.(*fakeNotes).caseNotes), len(chat.stopped)

	if err := e.Handle(ctx, stopRecord(t, events.StopTargetCase, "too late")); err != nil {
		t.Fatalf("Handle = %v, want nil", err)
	}
	if got := len(e.notes.(*fakeNotes).caseNotes); got != notes {
		t.Errorf("case notes = %d, want %d: a finished chain gets no stop note", got, notes)
	}
	if len(chat.stopped) != replies {
		t.Errorf("stopped replies = %d, want %d", len(chat.stopped), replies)
	}
	if len(store.wakes) != 0 {
		t.Errorf("wake entries = %v, want none", store.wakes)
	}
}

// Scenario: an incident stop on an engine that does not run SME pages (the
// CRE ladder, or the SRE ladder with SME off) closes no SME page.
func TestManualStop_IncidentStopClosesNoSMEPageWithoutSME(t *testing.T) {
	ctx := context.Background()
	page := func(store *memStore) {
		store.smePages = map[string]time.Time{smeKey(testIncidentID, "asgardeo"): testClock}
	}

	t.Run("CRE engine", func(t *testing.T) {
		store, notes := newMemStore(), &fakeNotes{}
		e := testEngine(store, &fakeCaller{}, notes, EngineConfig{CallSendingEnabled: true, Kind: LadderCRE})
		handle(t, e, createdEvent(t, "CRITICAL", testClock))
		page(store)
		handle(t, e, stopRecord(t, events.StopTargetIncident, "test incident"))
		if _, found, _ := store.Get(ctx, testIncidentID); found {
			t.Fatal("the incident chain is still stored after the stop")
		}
		if len(store.smePages) != 1 || !store.smeClosed[testIncidentID].IsZero() {
			t.Fatalf("SME pages = %v, closed through %v; want the page left alone", store.smePages, store.smeClosed)
		}
	})

	t.Run("SRE engine with SME disabled", func(t *testing.T) {
		smeChat, store, notes := &fakeChat{}, newMemStore(), &fakeNotes{}
		e := smeEngine(smeTieredReader(), store, notes, &fakeChat{}, smeChat, SMEConfig{})
		page(store)
		handle(t, e, stopRecord(t, events.StopTargetIncident, "SME not needed"))
		if len(store.smePages) != 1 || !store.smeClosed[testIncidentID].IsZero() {
			t.Fatalf("SME pages = %v, closed through %v; want the page left alone", store.smePages, store.smeClosed)
		}
	})
}

// Scenario: the SME page store fails during an incident stop. Each failure is
// returned so the stop is retried; the retry then finishes the job.
func TestManualStop_SMEPageStoreErrorsAreReturned(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("redis down")

	t.Run("SMEPagesThrough", func(t *testing.T) {
		smeChat, store, notes := &fakeChat{}, newMemStore(), &fakeNotes{}
		e := smeEngine(smeTieredReader(), store, notes, &fakeChat{}, smeChat, smeOn)
		raise(t, e, handoff("Apollo", "asgardeo", "asgardeo", testClock))
		failing := &stopFailStore{memStore: store, smeThroughErr: boom}
		e.store = failing
		rec := stopRecord(t, events.StopTargetIncident, "SME not needed")
		if err := e.Handle(ctx, rec); !errors.Is(err, boom) {
			t.Fatalf("Handle error = %v, want the store error", err)
		}
		if _, found, _ := store.Get(ctx, smeLadderKey(testIncidentID, "asgardeo")); !found {
			t.Fatal("the SME ladder was stopped although the page list could not be read")
		}
		failing.smeThroughErr = nil
		if err := e.Handle(ctx, rec); err != nil {
			t.Fatalf("retry = %v", err)
		}
		if _, found, _ := store.Get(ctx, smeLadderKey(testIncidentID, "asgardeo")); found {
			t.Fatal("the retry left the SME ladder running")
		}
	})

	t.Run("CloseSMEPages", func(t *testing.T) {
		smeChat, store, notes := &fakeChat{}, newMemStore(), &fakeNotes{}
		e := smeEngine(smeTieredReader(), store, notes, &fakeChat{}, smeChat, smeOn)
		raise(t, e, handoff("Apollo", "asgardeo", "asgardeo", testClock))
		failing := &stopFailStore{memStore: store, closeSMEErr: boom}
		e.store = failing
		rec := stopRecord(t, events.StopTargetIncident, "SME not needed")
		if err := e.Handle(ctx, rec); !errors.Is(err, boom) {
			t.Fatalf("Handle error = %v, want the store error", err)
		}
		if len(store.smePages) != 1 {
			t.Fatalf("SME pages = %d, want the page still open for the retry", len(store.smePages))
		}
		failing.closeSMEErr = nil
		if err := e.Handle(ctx, rec); err != nil {
			t.Fatalf("retry = %v", err)
		}
		if len(store.smePages) != 0 {
			t.Fatalf("SME pages after the retry = %v, want none", store.smePages)
		}
	})
}

// Scenario: dropping the pending calls, or deleting the state, fails after the
// chain was marked cancelled. The error is returned; the retry finishes the
// stop and the stopped reply is posted only once.
func TestManualStop_RemoveWakesAndDeleteErrorsAreReturned(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("redis down")
	for name, fail := range map[string]func(*stopFailStore, error){
		"RemoveWakes": func(s *stopFailStore, err error) { s.removeWakesErr = err },
		"Delete":      func(s *stopFailStore, err error) { s.deleteErr = err },
	} {
		t.Run(name, func(t *testing.T) {
			e, store, chat := placedCaseChain(t, nil)
			failing := &stopFailStore{memStore: store}
			e.store = failing
			fail(failing, boom)
			rec := stopRecord(t, events.StopTargetCase, "paged by mistake")
			if err := e.Handle(ctx, rec); !errors.Is(err, boom) {
				t.Fatalf("Handle error = %v, want the store error", err)
			}
			if st, found := store.states[testIncidentID]; !found || st.Cancelled == nil {
				t.Fatalf("chain found %v cancelled %v; want it kept, marked cancelled, for the retry", found, found && st.Cancelled != nil)
			}
			fail(failing, nil)
			if err := e.Handle(ctx, rec); err != nil {
				t.Fatalf("retry = %v", err)
			}
			if _, found := store.states[testIncidentID]; found {
				t.Fatal("the retry left the chain stored")
			}
			if err := e.Tick(ctx, testClock.Add(2*time.Hour)); err != nil {
				t.Fatal(err)
			}
			// Only the Delete failure is pinned: the reply is posted after
			// RemoveWakes, so a RemoveWakes failure followed by a retry (which
			// finds Cancelled set) posts no reply at all; that is not asserted.
			if name == "Delete" && len(chat.stopped) != 1 {
				t.Errorf("stopped replies = %d, want exactly one across the failed stop and its retry", len(chat.stopped))
			}
		})
	}
}

// Scenario: a manual stop posts the stopped reply in the rung cards' thread,
// carrying the typed reason; it stays quiet when AckChat is off, calls are
// disabled, or no rung had gone out.
func TestManualStop_StoppedChatReply(t *testing.T) {
	const typed = "converted to a request"

	t.Run("posts the typed reason", func(t *testing.T) {
		e, store, chat := placedCaseChain(t, nil)
		handle(t, e, stopRecord(t, events.StopTargetCase, typed))
		if _, found := store.states[testIncidentID]; found {
			t.Fatal("the chain is still stored")
		}
		if len(chat.stopped) != 1 {
			t.Fatalf("stopped replies = %d, want 1", len(chat.stopped))
		}
		s := chat.stopped[0]
		if !strings.HasPrefix(s.Outcome, "Stopped manually") || !strings.Contains(s.Detail, typed) {
			t.Errorf("reply = %+v; want a manual-stop outcome carrying the typed reason", s)
		}
		if s.Answered || s.Restarted {
			t.Errorf("reply = %+v; a manual stop is neither an acknowledgement nor a restart", s)
		}
		if s.ThreadKey != "incident-escalation-"+testIncidentID {
			t.Errorf("thread = %q; want the rung cards' thread", s.ThreadKey)
		}
	})

	off := false
	for name, tc := range map[string]struct {
		prepare func(e *Engine)
		tick    bool
	}{
		"ackChat off":        {func(e *Engine) { e.cfg.Ladder.AckChat = &off }, true},
		"calls disabled":     {func(e *Engine) { e.cfg.CallSendingEnabled = false }, true},
		"no call was placed": {nil, false},
	} {
		t.Run("quiet when "+name, func(t *testing.T) {
			var e *Engine
			var store *memStore
			var chat *fakeChat
			if tc.tick {
				e, store, chat = placedCaseChain(t, tc.prepare)
			} else {
				chat, store = &fakeChat{}, newMemStore()
				e = ladderEngine(LadderCRE, chat, store)
				handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
			}
			posted := len(chat.posted)
			handle(t, e, stopRecord(t, events.StopTargetCase, typed))
			if _, found := store.states[testIncidentID]; found {
				t.Fatal("the stop did not end the chain")
			}
			if len(chat.stopped) != 0 {
				t.Errorf("posted %+v; want no stopped reply", chat.stopped)
			}
			if len(chat.posted) != posted {
				t.Errorf("%d rung cards after the stop; want none", len(chat.posted)-posted)
			}
		})
	}
}
