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
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
)

// A case.created for a case whose response SLA is already met starts no
// chain. The acknowledgement record (case_acknowledged_test.go) is written
// only when an acknowledgement stops a running chain, so it misses a case
// answered while no chain ran: one whose calls were stopped by hand, or whose
// chain had already run out. entity-service's response clock does not: it is
// ACHIEVED once an engineer replied, and a conversion into a security report
// cancels only a clock still running, so it stays ACHIEVED.

// fakeResponses answers CaseResponseMet from a fixed value and counts the
// reads.
type fakeResponses struct {
	met   bool
	err   error
	reads int
}

func (f *fakeResponses) CaseResponseMet(context.Context, string) (bool, error) {
	f.reads++
	return f.met, f.err
}

// stoppedByHandThenAnswered is a case whose S1 chain was stopped by hand,
// then assigned and answered while no chain ran: no acknowledgement record.
func stoppedByHandThenAnswered(t *testing.T, responses *fakeResponses) (*Engine, *memStore) {
	t.Helper()
	e, store, _ := startedCaseChain(t)
	e.responses = responses
	handle(t, e, stopRecord(t, events.StopTargetCase, "calls stopped while we look"))
	wantNoChain(t, store, "stopped by hand")
	handle(t, e, caseAssigned(t, "eng@example.com"))
	handle(t, e, caseComment(t, "eng@example.com", false, false))
	if _, ok := store.acknowledged[testIncidentID]; ok {
		t.Fatal("an answer with no chain running was recorded; this test needs the gap it covers")
	}
	return e, store
}

// The reported gap: stopped by hand, answered, then converted.
func TestResponseMet_StoppedByHandAnsweredThenConvertedStartsNoChain(t *testing.T) {
	responses := &fakeResponses{met: true}
	e, store := stoppedByHandThenAnswered(t, responses)
	handle(t, e, securityReportCreated(t, "Atlas"))
	wantNoChain(t, store, "security report after the response SLA was met")
	if responses.reads != 1 {
		t.Fatalf("response clock read %d times, want 1", responses.reads)
	}
}

// The same case, before this change: without the response check the
// conversion pages again. Pins that the test above covers a real gap.
func TestResponseMet_WithoutTheCheckTheConversionPages(t *testing.T) {
	e, store := stoppedByHandThenAnswered(t, &fakeResponses{met: true})
	e.responses = nil
	handle(t, e, securityReportCreated(t, "Atlas"))
	wantChain(t, store, "no response reader: paged as before")
}

// A redelivered or replayed original case.created is held back the same way.
func TestResponseMet_ReplayedCaseCreatedStartsNoChain(t *testing.T) {
	e, store := stoppedByHandThenAnswered(t, &fakeResponses{met: true})
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	wantNoChain(t, store, "replayed case.created after the response SLA was met")
}

// A chain that ran out ("Nobody answered"), answered afterwards, then
// converted.
func TestResponseMet_ChainRanOutAnsweredThenConvertedStartsNoChain(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	responses := &fakeResponses{}
	e.responses = responses
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	if err := e.Tick(ctx, testClock.Add(6*time.Hour)); err != nil {
		t.Fatal(err)
	}
	wantNoChain(t, store, "the ladder ran out")
	handle(t, e, caseAssigned(t, "eng@example.com"))
	handle(t, e, caseComment(t, "eng@example.com", false, false))
	responses.met = true
	handle(t, e, securityReportCreated(t, "Atlas"))
	wantNoChain(t, store, "security report after the ran-out case was answered")
}

// A case nobody answered is paged as a security report: its response clock
// was cancelled by the conversion, not met.
func TestResponseNotMet_UnansweredConversionIsPaged(t *testing.T) {
	e, store, _ := startedCaseChain(t)
	e.responses = &fakeResponses{met: false}
	handle(t, e, stopRecord(t, events.StopTargetCase, "paged by mistake"))
	handle(t, e, securityReportCreated(t, "Atlas"))
	st := wantChain(t, store, "converted with the response SLA not met")
	if !st.Plan.Trigger.isSecurityReport() {
		t.Fatalf("trigger is not the security report's: %+v", st.Plan.Trigger)
	}
}

// A brand-new case is paged: its response clock is running. The reader is
// asked once and the answer does not change the ladder.
func TestResponseNotMet_NewCaseIsPaged(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	responses := &fakeResponses{met: false}
	e.responses = responses
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	wantChain(t, store, "new S1 case")
	if responses.reads != 1 {
		t.Fatalf("response clock read %d times, want 1", responses.reads)
	}
}

// A clock that cannot be read never silences a case: the chain starts.
func TestResponseMet_UnreadableClockStillPages(t *testing.T) {
	e, store := stoppedByHandThenAnswered(t, &fakeResponses{met: true, err: errors.New("entity-service down")})
	handle(t, e, securityReportCreated(t, "Atlas"))
	wantChain(t, store, "response clock unreadable")
}

// With no reader (no entity-service client) nothing changes: the chain
// starts, as before.
func TestResponseMet_NoReaderPagesAsBefore(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	handle(t, e, securityReportCreated(t, "Atlas"))
	wantChain(t, store, "no response reader")
}

// A chain still running (half acknowledged) is left exactly as it is: the
// check never stops or replaces it, it only keeps a second one from starting.
func TestResponseMet_RunningChainIsLeftAsIs(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	responses := &fakeResponses{}
	e.responses = responses
	handle(t, e, caseCreated(t, "Atlas", "CRITICAL"))
	handle(t, e, caseAssigned(t, "eng@example.com"))
	before := wantChain(t, store, "half acknowledged")
	// Another engineer answered: the response is met, but the CRE ladder
	// still waits for the assignee's own comment.
	responses.met = true
	handle(t, e, securityReportCreated(t, "Atlas"))
	after := wantChain(t, store, "half acknowledged, then converted")
	if after.Plan.Trigger.isSecurityReport() || !after.Plan.Trigger.At.Equal(before.Plan.Trigger.At) {
		t.Fatal("the running chain was replaced")
	}
	if after.Cancelled != nil {
		t.Fatal("the running chain was stopped")
	}
}

// A raised severity is a new, more urgent case and still pages, whatever the
// response clock says: the check is on case.created only.
func TestResponseMet_RaisedSeverityStillPages(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderCRE, &fakeChat{}, store)
	responses := &fakeResponses{met: true}
	e.responses = responses
	handle(t, e, caseCreated(t, "Atlas", "HIGH"))
	wantNoChain(t, store, "response already met on the S2 case.created")
	handle(t, e, severityChanged(t, "HIGH", "CRITICAL"))
	st := wantChain(t, store, "severity raised")
	if st.Plan.Trigger.Kind != TriggerSeverityChanged {
		t.Fatalf("trigger = %s, want the severity change's", st.Plan.Trigger.Kind)
	}
}

// The acknowledgement record is checked first: a case it already covers
// makes no call to entity-service.
func TestResponseMet_AcknowledgedRecordAsksNothing(t *testing.T) {
	e, store := acknowledgedCase(t, "CRITICAL")
	responses := &fakeResponses{met: true}
	e.responses = responses
	handle(t, e, securityReportCreated(t, "Atlas"))
	wantNoChain(t, store, "acknowledged, then converted")
	if responses.reads != 0 {
		t.Fatalf("response clock read %d times for an acknowledged case, want 0", responses.reads)
	}
}

// Each ladder checks the clock on its own: an S0 case's SRE ladder starts no
// chain for a replayed case.created once the response is met.
func TestResponseMet_SRELadderToo(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderSRE, &fakeChat{}, store)
	e.responses = &fakeResponses{met: true}
	handle(t, e, caseCreated(t, "Atlas", "CATASTROPHIC"))
	wantNoChain(t, store, "SRE ladder, response met")
}

// Incidents are never checked: the response clock is a case's.
func TestResponseMet_IncidentsAreNotChecked(t *testing.T) {
	store := newMemStore()
	e := ladderEngine(LadderSRE, &fakeChat{}, store)
	responses := &fakeResponses{met: true}
	e.responses = responses
	handle(t, e, created(t, "Apollo", "1 - Critical"))
	if responses.reads != 0 {
		t.Fatalf("response clock read %d times for an incident, want 0", responses.reads)
	}
}
