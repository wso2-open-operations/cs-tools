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
	"testing"
)

// A case.created that finds a chain already stored repairs it before either
// "already answered" check can return. Saving a chain and seeding its wakes are
// two writes; when the second fails part way, the redelivered record is what
// re-seeds the missing wakes (resumeRunning), and Tick cannot find them on its
// own. The acknowledgement record and the response check must not skip that.

// wantRepaired fails unless every call and email still owed by the stored
// chain has a wake, and the chain is still the one first stored.
func wantRepaired(t *testing.T, store *memStore, before LadderState, why string) {
	t.Helper()
	st, found, _ := store.Get(context.Background(), testIncidentID)
	if !found {
		t.Fatalf("%s: the running chain is gone", why)
	}
	if st.Plan.Trigger.Kind != before.Plan.Trigger.Kind || !st.Plan.Trigger.At.Equal(before.Plan.Trigger.At) {
		t.Fatalf("%s: the running chain was replaced (trigger %s)", why, st.Plan.Trigger.Kind)
	}
	want := len(pendingMembers(testIncidentID, st))
	if len(store.wakes) != want {
		t.Fatalf("%s: %d of %d wakes after the redelivery", why, len(store.wakes), want)
	}
}

// partlySeeded leaves the stored chain with only the first `keep` wakes, as a
// wake store that failed part way through seeding would.
func partlySeeded(t *testing.T, store *memStore, keep int) LadderState {
	t.Helper()
	st, found, _ := store.Get(context.Background(), testIncidentID)
	if !found {
		t.Fatal("no chain stored")
	}
	members := pendingMembers(testIncidentID, st)
	if len(members) <= keep {
		t.Fatalf("chain has %d wakes, need more than %d", len(members), keep)
	}
	if err := store.RemoveWakes(context.Background(), members[keep:]...); err != nil {
		t.Fatal(err)
	}
	return st
}

// The response SLA was met (another engineer replied) while the chain still
// waits for the assignee: the redelivered case.created re-seeds the chain.
func TestCaseCreatedRepair_ResponseMetStillReseedsTheRunningChain(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	responses := &fakeResponses{}
	e.responses = responses
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	before := partlySeeded(t, store, 1)

	responses.met = true
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	wantRepaired(t, store, before, "response met, chain partly seeded")
}

// An earlier chain was acknowledged, a raised severity started a new one, and
// its seeding failed part way: a case.created redelivered now re-seeds it.
func TestCaseCreatedRepair_AcknowledgedCaseStillReseedsASeverityChain(t *testing.T) {
	e, store := acknowledgedCase(t, "HIGH")
	handle(t, e, severityChanged(t, "HIGH", "CRITICAL"))
	before := partlySeeded(t, store, 1)
	if before.Plan.Trigger.Kind != TriggerSeverityChanged {
		t.Fatalf("trigger = %s, want the severity change's", before.Plan.Trigger.Kind)
	}

	handle(t, e, caseCreated(t, "Atlas", "HIGH"))
	wantRepaired(t, store, before, "acknowledged case, severity chain partly seeded")
}

// With no chain stored the checks still apply: nothing is started.
func TestCaseCreatedRepair_NoChainStoredStillStartsNone(t *testing.T) {
	e, store := acknowledgedCase(t, "CRITICAL")
	responses := &fakeResponses{met: true}
	e.responses = responses
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	wantNoChain(t, store, "acknowledged, replayed")
}
