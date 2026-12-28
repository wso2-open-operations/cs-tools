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
	"testing"
)

// A case answered by an engineer is not paged again by a later case.created
// for the same case: entity-service sends one when the case is converted into
// a security report analysis (so the new type gets its Chat card), and a
// redelivery or replay sends the original again. Prod, 8 Dec: a case
// acknowledged at 12:05 was converted at 12:30, a new chain started from the
// case's 11:59 creation time, rang every level already due and reached the
// heads before the next comment stopped it at 12:41.

// acknowledgedCase runs an S1 case's CRE chain to its acknowledgement
// (assigned, then the assignee's public comment).
func acknowledgedCase(t *testing.T, severity string) (*Engine, *memStore) {
	t.Helper()
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	handle(t, e, caseCreated(t, "Atlas", severity))
	if _, found, _ := store.Get(context.Background(), testIncidentID); !found {
		t.Fatal("no chain started for the case")
	}
	handle(t, e, caseAssigned(t, "eng@example.com"))
	handle(t, e, caseComment(t, "eng@example.com", false, false))
	if _, found, _ := store.Get(context.Background(), testIncidentID); found {
		t.Fatal("the acknowledged chain is still running")
	}
	return e, store
}

func wantNoChain(t *testing.T, store *memStore, why string) {
	t.Helper()
	if st, found, _ := store.Get(context.Background(), testIncidentID); found {
		t.Fatalf("%s: a chain is running (trigger %s, priority %s)", why, st.Plan.Trigger.Kind, st.Plan.Trigger.Priority)
	}
	if len(store.wakes) != 0 {
		t.Fatalf("%s: %d call(s) scheduled", why, len(store.wakes))
	}
}

func wantChain(t *testing.T, store *memStore, why string) LadderState {
	t.Helper()
	st, found, _ := store.Get(context.Background(), testIncidentID)
	if !found {
		t.Fatalf("%s: no chain started", why)
	}
	return st
}

// The reported case: acknowledged, then converted into a security report.
func TestCaseAcknowledged_ConvertedToSecurityReportStartsNoChain(t *testing.T) {
	e, store := acknowledgedCase(t, "CRITICAL")
	handle(t, e, securityReportCreated(t, "Atlas"))
	wantNoChain(t, store, "security report after the case was acknowledged")
}

// The same holds for the original case.created delivered again.
func TestCaseAcknowledged_ReplayedCaseCreatedStartsNoChain(t *testing.T) {
	e, store := acknowledgedCase(t, "CRITICAL")
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	wantNoChain(t, store, "replayed case.created after the case was acknowledged")
}

// A raised severity is a new, more urgent case and still pages, acknowledged
// or not (the agreed rule: "even on a case already acknowledged").
func TestCaseAcknowledged_RaisedSeverityStillPages(t *testing.T) {
	e, store := acknowledgedCase(t, "HIGH")
	handle(t, e, severityChanged(t, "HIGH", "CRITICAL"))
	st := wantChain(t, store, "severity raised after the acknowledgement")
	if st.Plan.Trigger.Kind != TriggerSeverityChanged {
		t.Fatalf("trigger = %s, want the severity change's", st.Plan.Trigger.Kind)
	}
}

// A severity-change chain stopped by an engineer's comment was answered too:
// a conversion after it starts nothing.
func TestCaseAcknowledged_EngineerCommentOnASeverityChainCounts(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	handle(t, e, caseCreated(t, "Atlas", "HIGH"))
	handle(t, e, severityChanged(t, "HIGH", "CRITICAL"))
	wantChain(t, store, "severity raised")
	handle(t, e, caseComment(t, "other.eng@example.com", false, true))
	wantNoChain(t, store, "engineer's comment on the severity chain")
	handle(t, e, securityReportCreated(t, "Atlas"))
	wantNoChain(t, store, "security report after the engineer answered")
}

// Only an acknowledgement counts. A case only half acknowledged keeps its
// running chain through the conversion (the create-if-absent start leaves it
// as it is), and a case that was never paged or answered is paged as a
// security report.
func TestCaseAcknowledged_OnlyAnAcknowledgementCounts(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	handle(t, e, caseAssigned(t, "eng@example.com"))
	handle(t, e, securityReportCreated(t, "Atlas"))
	st := wantChain(t, store, "half acknowledged, then converted")
	if st.Plan.Trigger.isSecurityReport() {
		t.Fatal("the running support case chain was replaced")
	}

	fresh := newMemStore()
	handle(t, ladderEngine(LadderCRE, &fakeChat{}, fresh), securityReportCreated(t, "Atlas"))
	wantChain(t, fresh, "a security report nobody has answered")
}

// A closed case was not answered: closing is not an acknowledgement.
func TestCaseAcknowledged_ClosedIsNotAnAcknowledgement(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	handle(t, e, caseStatus(t, "Closed"))
	wantNoChain(t, store, "closed")
	if _, ok := store.acknowledged[testIncidentID]; ok {
		t.Fatal("a closed case was recorded as acknowledged")
	}
}

// The record is per ladder: the SRE chain's assignment does not stand for the
// CRE chain's acknowledgement.
func TestCaseAcknowledged_EachLadderKeepsItsOwn(t *testing.T) {
	creStore, sreStore := newMemStore(), newMemStore()
	cre, sre := ladderEngine(LadderCRE, &fakeChat{}, creStore), ladderEngine(LadderSRE, &fakeChat{}, sreStore)
	for _, e := range []*Engine{cre, sre} {
		handle(t, e, caseCreated(t, "Atlas", "CATASTROPHIC"))
		handle(t, e, caseAssigned(t, "eng@example.com"))
	}
	wantNoChain(t, sreStore, "SRE stops on the assignment")
	wantChain(t, creStore, "CRE needs the assignee's comment too")
	if _, ok := sreStore.acknowledged[testIncidentID]; !ok {
		t.Fatal("the SRE ladder did not record its acknowledgement")
	}
	if _, ok := creStore.acknowledged[testIncidentID]; ok {
		t.Fatal("the CRE ladder recorded an acknowledgement it has not had")
	}
}

// A record that cannot be read never silences a case: the chain starts.
func TestCaseAcknowledged_UnreadableRecordStillPages(t *testing.T) {
	store := newMemStore()
	store.acknowledgedErr = errors.New("redis down")
	handle(t, ladderEngine(LadderCRE, &fakeChat{}, store), securityReportCreated(t, "Atlas"))
	wantChain(t, store, "acknowledgement record unreadable")
}

// A record that cannot be written fails the event with the chain still
// running, so the retry stops it and records it: never a stopped chain with
// no record.
func TestCaseAcknowledged_UnwritableRecordKeepsTheChainForTheRetry(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	handle(t, e, caseAssigned(t, "eng@example.com"))
	store.setAcknowledgedErr = errors.New("redis down")
	if err := e.Handle(context.Background(), caseComment(t, "eng@example.com", false, false)); err == nil {
		t.Fatal("the acknowledgement was accepted with no record")
	}
	wantChain(t, store, "record not written")
	store.setAcknowledgedErr = nil
	handle(t, e, caseComment(t, "eng@example.com", false, false))
	wantNoChain(t, store, "the retry")
	if _, ok := store.acknowledged[testIncidentID]; !ok {
		t.Fatal("the retry did not record the acknowledgement")
	}
}
