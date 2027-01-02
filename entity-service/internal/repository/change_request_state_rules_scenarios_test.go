// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package repository

import (
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The rules that hang off a change request's stored state, one row per state
// (upper case, as stored; NULL is a legacy row that has no state yet).
//
//	final     terminalChangeRequestState: nothing moves the change any more
//	customer  the customer stage the change waits on (customerStageSpecForState)
//	appr box  customer_approval_required may still be edited
//	rev box   customer_review_required may still be edited
//	locked    the approved-content lock applies (changeRequestContentApproved)
//	creation  the creation phase (changeRequestCreationPhase)
//	to new    what a request naming "new" gets from checkReturnToNew:
//	          ok, no (cannot return to New), final (the final-state refusal)
var changeRequestStateRules = map[string]string{
	//                    final  customer  appr box  rev box  locked  creation  to new
	"NULL":              "no     -         yes       yes      no      yes       ok",
	"NEW":               "no     -         yes       yes      no      yes       ok",
	"ASSESS":            "no     -         yes       yes      no      no        no",
	"AUTHORIZE":         "no     -         yes       yes      no      no        no",
	"CUSTOMER_APPROVAL": "no     approval  no        yes      yes     no        no",
	"SCHEDULED":         "no     -         no        yes      yes     no        no",
	"IMPLEMENT":         "no     -         no        yes      yes     no        no",
	"REVIEW":            "no     -         no        yes      yes     no        no",
	"CUSTOMER_REVIEW":   "no     review    no        no       yes     no        no",
	"ROLLBACK":          "yes    -         no        no       yes     no        final",
	"CLOSED":            "yes    -         no        no       yes     no        final",
	"CANCELED":          "yes    -         no        no       no      no        final",
}

func TestChangeRequestStateRules_EveryState(t *testing.T) {
	var covered []string
	for label := range changeRequestStateRules {
		if label != "NULL" {
			covered = append(covered, strings.ToLower(label))
		}
	}
	requireScenarioCoverage(t, "change request state rules", "ChangeRequestState", covered)
	if len(knownChangeRequestStates) != len(covered) {
		t.Errorf("knownChangeRequestStates has %d labels, the table has %d states", len(knownChangeRequestStates), len(covered))
	}

	yes := func(label, column, cell string) bool {
		if cell != "yes" && cell != "no" {
			t.Fatalf("%s, %s: unknown cell %q", label, column, cell)
		}
		return cell == "yes"
	}
	toNew := domain.ChangeRequestStateNew
	for label, row := range changeRequestStateRules {
		cells := splitScenarioRow(t, label, row, 7)
		state := label
		if label == "NULL" {
			state = ""
		} else if !knownChangeRequestStates[label] {
			t.Errorf("%s is not in knownChangeRequestStates", label)
		}

		if got := terminalChangeRequestState(state); got != yes(label, "final", cells[0]) {
			t.Errorf("%s: final = %v, the table says %s", label, got, cells[0])
		}
		customer := "-"
		if spec := customerStageSpecForState(state); spec != nil {
			customer = spec.what
		}
		if customer != cells[1] {
			t.Errorf("%s: customer stage = %q, the table says %q", label, customer, cells[1])
		}
		if got := approvalRequirementEditable(state); got != yes(label, "appr box", cells[2]) {
			t.Errorf("%s: approval box editable = %v, the table says %s", label, got, cells[2])
		}
		if got := reviewRequirementEditable(state); got != yes(label, "rev box", cells[3]) {
			t.Errorf("%s: review box editable = %v, the table says %s", label, got, cells[3])
		}
		if got := changeRequestContentApproved(state); got != yes(label, "locked", cells[4]) {
			t.Errorf("%s: content locked = %v, the table says %s", label, got, cells[4])
		}
		if got := changeRequestCreationPhase(state); got != yes(label, "creation", cells[5]) {
			t.Errorf("%s: creation phase = %v, the table says %s", label, got, cells[5])
		}

		got := "ok"
		if err := checkReturnToNew(state, &toNew); err != nil {
			switch {
			case err.Error() == changeRequestCannotReturnToNewMsg:
				got = "no"
			case strings.Contains(err.Error(), "cannot be moved"):
				got = "final"
			default:
				got = err.Error()
			}
		}
		if got != cells[6] {
			t.Errorf("%s: a request naming new = %q, the table says %q", label, got, cells[6])
		}
	}
}

// In which state an approval stage of each kind can still be decided
// (approvalStageOutOfState): D = decidable, x = the change has left the
// stage's state. A stage of no recognised kind, and a change with no state,
// are never guarded.
var changeRequestStageDecidable = map[string]string{
	//                    peer  cab  review  customer approval  customer review  other
	"NULL":              "D     D    D       D                  D                D",
	"NEW":               "x     x    x       x                  x                D",
	"ASSESS":            "D     x    x       x                  x                D",
	"AUTHORIZE":         "x     D    x       x                  x                D",
	"CUSTOMER_APPROVAL": "x     x    x       D                  x                D",
	"SCHEDULED":         "x     x    x       x                  x                D",
	"IMPLEMENT":         "x     x    x       x                  x                D",
	"REVIEW":            "x     x    D       x                  x                D",
	"CUSTOMER_REVIEW":   "x     x    x       x                  D                D",
	"ROLLBACK":          "x     x    x       x                  x                D",
	"CLOSED":            "x     x    x       x                  x                D",
	"CANCELED":          "x     x    x       x                  x                D",
}

func TestChangeRequestStateRules_StageDecidableByState(t *testing.T) {
	kinds := []approvalStageKind{stageKindPeer, stageKindCAB, stageKindReview, stageKindCustomerApproval, stageKindCustomerReview, stageKindOther}
	if len(changeRequestStageDecidable) != len(changeRequestStateRules) {
		t.Fatalf("the stage table has %d rows, the state rules table %d: they must cover the same states", len(changeRequestStageDecidable), len(changeRequestStateRules))
	}
	for label, row := range changeRequestStageDecidable {
		if _, ok := changeRequestStateRules[label]; !ok {
			t.Fatalf("%s is in the stage table and not in the state rules table", label)
		}
		cells := splitScenarioRow(t, label, row, len(kinds))
		state := label
		if label == "NULL" {
			state = ""
		}
		for i, kind := range kinds {
			if cells[i] != "D" && cells[i] != "x" {
				t.Fatalf("%s, kind %d: unknown cell %q", label, kind, cells[i])
			}
			if got := approvalStageOutOfState(kind, state); got != (cells[i] == "x") {
				t.Errorf("%s, %s stage: out of state = %v, the table says %q", label, stageKindName(kind), got, cells[i])
			}
		}
	}
}

// Where Request Approval and the CAB approval send a change, by change model
// and customer approval box.
func TestChangeRequestStateRules_ApprovalDestinations(t *testing.T) {
	for _, tc := range []struct {
		model            string
		approvalRequired bool
		requestApproval  domain.ChangeRequestState // Request Approval, from new
		cabApproval      string                    // CAB approval, from authorize
	}{
		{"NORMAL", false, "assess", "SCHEDULED"},
		{"NORMAL", true, "assess", "CUSTOMER_APPROVAL"},
		{"", false, "assess", "SCHEDULED"},
		{"", true, "assess", "CUSTOMER_APPROVAL"},
		{"EMERGENCY", false, "authorize", "SCHEDULED"},
		{"EMERGENCY", true, "authorize", "SCHEDULED"},
		{"emergency", true, "authorize", "SCHEDULED"},
		{"STANDARD", false, "scheduled", "SCHEDULED"},
		{"STANDARD", true, "customer_approval", "CUSTOMER_APPROVAL"},
	} {
		if got := requestApprovalDestination(changeRequestFlowForModel(tc.model), tc.approvalRequired); got != tc.requestApproval {
			t.Errorf("model %q, approval box %v: Request Approval goes to %q, want %q", tc.model, tc.approvalRequired, got, tc.requestApproval)
		}
		approval, _ := effectiveCustomerGates(tc.model, tc.approvalRequired, false)
		if got := approvalGateTarget(approval); got != tc.cabApproval {
			t.Errorf("model %q, approval box %v: CAB approval goes to %q, want %q", tc.model, tc.approvalRequired, got, tc.cabApproval)
		}
	}
}
