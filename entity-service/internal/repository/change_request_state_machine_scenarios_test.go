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
	"errors"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The change request lifecycle as the pure transition functions decide it
// today, for every (from, to) pair. Rows are the state the change is in,
// columns the state a request names.

var changeRequestScenarioStates = []string{
	"new", "assess", "authorize", "customer_approval", "scheduled", "implement",
	"review", "customer_review", "rollback", "closed", "canceled",
}

// A staff request, as checkStaffStateRequest and changeRequestStaffTargets
// answer it:
//
//	=  accepted: a resend of the state the change is in
//	E  accepted: an edge of the staff graph
//	D  let through here; the target has a refusal of its own in the write
//	   path (new, assess, authorize, customer_approval, scheduled, rollback)
//	C  let through here; out of a customer state the write path decides
//	-  refused as a jump
//	X  refused: the change is final
//
// D and C are not verdicts: what the write path then answers needs a database
// to exercise.
var changeRequestStaffGrid = scenarioGrid{
	columns: changeRequestScenarioStates,
	rows: map[string]string{
		//                     new  assess  auth  c_appr  sched  impl  review  c_rev  rollb  closed  canc
		"new":               "=    E       D     D       D      -     -       -      D      -       E",
		"assess":            "D    =       D     D       D      -     -       -      D      -       E",
		"authorize":         "D    D       =     D       D      -     -       -      D      -       E",
		"customer_approval": "C    C       E     =       C      C     C       C      C      C       E",
		"scheduled":         "D    D       D     D       =      E     -       -      D      -       E",
		"implement":         "D    D       D     D       D      =     E       -      D      -       E",
		"review":            "D    D       D     D       D      -     =       E      E      E       E",
		"customer_review":   "C    C       C     C       C      C     C       =      E      C       E",
		"rollback":          "X    X       X     X       X      X     X       X      =      X       X",
		"closed":            "X    X       X     X       X      X     X       X      X      =       X",
		"canceled":          "X    X       X     X       X      X     X       X      X      X       =",
	},
}

func TestChangeRequestStateMachine_StaffRequest_EveryPair(t *testing.T) {
	requireScenarioCoverage(t, "change request lifecycle", "ChangeRequestState", changeRequestScenarioStates)
	cells := changeRequestStaffGrid.cells(t, "staff request")

	for _, from := range changeRequestScenarioStates {
		edges := map[string]bool{}
		for _, next := range changeRequestStaffTargets(domain.ChangeRequestState(from)) {
			edges[string(next)] = true
		}
		for _, to := range changeRequestScenarioStates {
			want := cells[[2]string{from, to}]
			// The customer review box does not change what is let through.
			for _, review := range []bool{false, true} {
				err := checkStaffStateRequest(strings.ToUpper(from), domain.ChangeRequestState(to), review)
				var ve *apierror.ValidationError
				if err != nil && !errors.As(err, &ve) {
					t.Fatalf("%s -> %s: %T is not a validation error", from, to, err)
				}
				at := from + " -> " + to
				switch want {
				case "=":
					if err != nil || from != to {
						t.Errorf("%s (review=%v): err = %v, the matrix says a resend", at, review, err)
					}
				case "E":
					if err != nil || !edges[to] {
						t.Errorf("%s (review=%v): err = %v, edge = %v; the matrix says an edge of the graph", at, review, err, edges[to])
					}
				case "D", "C":
					if err != nil || edges[to] {
						t.Errorf("%s (review=%v): err = %v, edge = %v; the matrix says let through without being an edge", at, review, err, edges[to])
					}
					if isCustomerState := customerStageSpecForState(strings.ToUpper(from)) != nil; isCustomerState != (want == "C") {
						t.Errorf("%s: from a customer state = %v, the matrix says %q", at, isCustomerState, want)
					}
				case "-":
					if err == nil || !strings.Contains(ve.Msg, "cannot be set manually") || strings.Contains(ve.Msg, "cannot be moved") {
						t.Errorf("%s (review=%v): err = %v, the matrix says refused as a jump", at, review, err)
					}
				case "X":
					if err == nil || !strings.Contains(ve.Msg, "cannot be moved") {
						t.Errorf("%s (review=%v): err = %v, the matrix says refused as final", at, review, err)
					}
				default:
					t.Fatalf("%s: unknown cell %q", at, want)
				}
			}
		}
	}

	// A stored state of NULL is judged as new.
	newRow := splitScenarioRow(t, "new", changeRequestStaffGrid.rows["new"], len(changeRequestScenarioStates))
	for i, to := range changeRequestScenarioStates {
		err := checkStaffStateRequest("", domain.ChangeRequestState(to), false)
		if refused := newRow[i] == "-"; (err != nil) != refused {
			t.Errorf("NULL -> %s: err = %v, the new row says %q", to, err, newRow[i])
		}
	}
}

// A state written by the issue sync, as checkGithubStateMove answers it:
//
//	=  accepted: the state the change is in
//	A  accepted
//	P  refused: the target belongs to the approval flow
//	-  refused as a jump
//	X  refused: the change is final
//
// The customer review box changes one cell: review to closed is accepted
// without the box and refused as a jump with it.
var changeRequestSyncGrid = scenarioGrid{
	columns: changeRequestScenarioStates,
	rows: map[string]string{
		//                     new  assess  auth  c_appr  sched  impl  review  c_rev  rollb  closed  canc
		"new":               "=    P       P     P       P      -     -       -      -      -       A",
		"assess":            "P    =       P     P       P      -     -       -      -      -       A",
		"authorize":         "P    P       =     P       P      -     -       -      -      -       A",
		"customer_approval": "P    P       P     =       P      -     P       P      -      -       A",
		"scheduled":         "P    P       P     P       =      A     -       -      -      -       A",
		"implement":         "P    P       P     P       P      =     P       -      -      -       A",
		"review":            "P    P       P     P       P      -     =       P      A      A       A",
		"customer_review":   "P    P       P     P       P      -     P       =      A      -       A",
		"rollback":          "X    X       X     X       X      X     X       X      =      X       X",
		"closed":            "X    X       X     X       X      X     X       X      X      =       X",
		"canceled":          "X    X       X     X       X      X     X       X      X      X       =",
	},
}

func TestChangeRequestStateMachine_SyncWrite_EveryPair(t *testing.T) {
	cells := changeRequestSyncGrid.cells(t, "sync write")
	for _, review := range []bool{false, true} {
		for _, from := range changeRequestScenarioStates {
			for _, to := range changeRequestScenarioStates {
				want := cells[[2]string{from, to}]
				if review && from == "review" && to == "closed" {
					want = "-"
				}
				err := checkGithubStateMove(strings.ToUpper(from), domain.ChangeRequestState(to), review)
				msg := ""
				if err != nil {
					msg = err.Error()
				}
				ok := false
				switch want {
				case "=":
					ok = err == nil && from == to
				case "A":
					ok = err == nil
				case "P":
					ok = strings.Contains(msg, "it is reached through the approval flow")
				case "-":
					ok = strings.Contains(msg, "cannot be set manually") && !strings.Contains(msg, "cannot be moved")
				case "X":
					ok = strings.Contains(msg, "cannot be moved")
				default:
					t.Fatalf("%s -> %s: unknown cell %q", from, to, want)
				}
				if !ok {
					t.Errorf("%s -> %s (review=%v): err = %v, the matrix says %q", from, to, review, err, want)
				}
			}
		}
	}
}

// The next states a change offers, in the order they are returned, by state,
// change model and customer review box (legalChangeRequestNextStatesForModel).
func TestChangeRequestStateMachine_OfferedNextStates(t *testing.T) {
	type offer struct {
		model  string
		review bool
	}
	anyOffer := []offer{{"NORMAL", false}, {"NORMAL", true}, {"STANDARD", false}, {"STANDARD", true}, {"EMERGENCY", false}, {"EMERGENCY", true}, {"", false}, {"", true}}
	rows := []struct {
		state string
		when  []offer
		want  string
	}{
		{"new", anyOffer, "assess canceled"},
		{"assess", anyOffer, "canceled"},
		{"authorize", anyOffer, "canceled"},
		{"customer_approval", anyOffer, "authorize canceled"},
		{"scheduled", anyOffer, "implement canceled"},
		{"implement", anyOffer, "review canceled"},
		{"review", []offer{{"NORMAL", false}, {"STANDARD", false}, {"", false}}, "closed rollback canceled"},
		{"review", []offer{{"NORMAL", true}, {"STANDARD", true}, {"", true}}, "customer_review rollback canceled"},
		// An emergency change never asks the customer, whatever its box says.
		{"review", []offer{{"EMERGENCY", false}, {"EMERGENCY", true}}, "closed rollback canceled"},
		{"customer_review", anyOffer, "rollback canceled"},
		{"rollback", anyOffer, ""},
		{"closed", anyOffer, ""},
		{"canceled", anyOffer, ""},
	}
	seen := map[string]int{}
	for _, row := range rows {
		for _, o := range row.when {
			seen[row.state]++
			state := row.state
			got := strings.Join(legalChangeRequestNextStatesForModel(&state, o.model, o.review), " ")
			if got != row.want {
				t.Errorf("%s (model %q, review box %v): offers %q, want %q", row.state, o.model, o.review, got, row.want)
			}
		}
	}
	for _, state := range changeRequestScenarioStates {
		if seen[state] != len(anyOffer) {
			t.Errorf("%s: %d of the %d model and review box combinations are written out; add the missing rows", state, seen[state], len(anyOffer))
		}
	}
	if got := legalChangeRequestNextStatesForModel(nil, "NORMAL", false); got != nil {
		t.Errorf("a change with no state offers %v, want nothing", got)
	}

	// While the customer's review request is pending, rollback is theirs to
	// give: it leaves the offer of customer_review and of no other state.
	for _, state := range changeRequestScenarioStates {
		s := state
		offered := legalChangeRequestNextStates(&s, true)
		got := strings.Join(withoutStaffRollbackWhileCustomerReviewPending(&s, offered, true), " ")
		want := strings.Join(offered, " ")
		if state == "customer_review" {
			want = "canceled"
		}
		if got != want {
			t.Errorf("%s with a pending customer stage: offers %q, want %q", state, got, want)
		}
	}
}
