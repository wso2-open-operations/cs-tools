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

package service

import (
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The case lifecycle as isValidCaseStateTransition decides it today, written
// out pair by pair for both caller tiers. The same tables serve every
// case-like work item (case, service request and the others): the function
// takes no type. Each cell is the verdict for from (row) to to (column):
//
//	A  allowed
//	-  refused
//
// A pair of a state with itself is refused here; UpdateCase exempts a resend
// before it asks (see case_update_state_scenarios_test.go).

var caseScenarioStates = []string{
	"open", "work_in_progress", "waiting_on_wso2", "awaiting_info", "solution_proposed", "reopened", "closed",
}

// What staff may do.
var caseTransitionGridInternal = scenarioGrid{
	columns: caseScenarioStates,
	rows: map[string]string{
		//                     open  wip  wait  info  prop  reop  closed
		"open":              "-     A    -     -     -     -     -",
		"work_in_progress":  "-     -    A     A     A     -     A",
		"waiting_on_wso2":   "-     A    -     -     -     -     -",
		"awaiting_info":     "-     -    A     -     -     -     -",
		"solution_proposed": "-     -    A     -     -     -     A",
		"reopened":          "-     A    -     -     -     -     -",
		"closed":            "-     -    -     -     -     -     -",
	},
}

// What a customer may do to their own case.
var caseTransitionGridExternal = scenarioGrid{
	columns: caseScenarioStates,
	rows: map[string]string{
		//                     open  wip  wait  info  prop  reop  closed
		"open":              "-     -    -     -     -     -     A",
		"work_in_progress":  "-     -    -     -     -     -     A",
		"waiting_on_wso2":   "-     -    -     -     -     -     A",
		"awaiting_info":     "-     -    A     -     -     -     A",
		"solution_proposed": "-     -    A     -     -     A     A",
		"reopened":          "-     -    -     -     -     -     A",
		"closed":            "-     -    -     -     -     -     -",
	},
}

func TestCaseStateMachine_EveryPairForBothTiers(t *testing.T) {
	requireScenarioCoverage(t, "case lifecycle", "CaseState", caseScenarioStates)

	for _, tier := range []struct {
		name     string
		internal bool
		grid     scenarioGrid
	}{
		{"internal", true, caseTransitionGridInternal},
		{"external", false, caseTransitionGridExternal},
	} {
		cells := tier.grid.cells(t, tier.name)
		pairs := 0
		for _, from := range caseScenarioStates {
			for _, to := range caseScenarioStates {
				pairs++
				cell := cells[[2]string{from, to}]
				if cell != "A" && cell != "-" {
					t.Fatalf("%s %s -> %s: unknown cell %q", tier.name, from, to, cell)
				}
				got := isValidCaseStateTransition(tier.internal, domain.CaseState(from), domain.CaseState(to))
				if got != (cell == "A") {
					t.Errorf("%s caller, %s -> %s: allowed = %v, the matrix says %q", tier.name, from, to, got, cell)
				}
			}
		}
		if pairs != 49 {
			t.Errorf("%s: %d pairs checked, want 49", tier.name, pairs)
		}
	}
}

// A state the tables do not know has no way in and no way out, for either tier.
func TestCaseStateMachine_UnknownStateIsNeverLegal(t *testing.T) {
	for _, unknown := range []domain.CaseState{"", "bogus", "OPEN", "Closed"} {
		for _, known := range caseScenarioStates {
			for _, internal := range []bool{true, false} {
				if isValidCaseStateTransition(internal, unknown, domain.CaseState(known)) {
					t.Errorf("internal=%v: %q -> %s was allowed", internal, unknown, known)
				}
				if isValidCaseStateTransition(internal, domain.CaseState(known), unknown) {
					t.Errorf("internal=%v: %s -> %q was allowed", internal, known, unknown)
				}
			}
		}
	}
}

// The set of values UpdateCase accepts as a state at all is the enum, no more
// and no less.
func TestCaseStateMachine_AcceptedStateValuesAreTheEnum(t *testing.T) {
	covered := map[string]bool{}
	for _, s := range caseScenarioStates {
		covered[s] = true
		if !validCaseState[domain.CaseState(s)] {
			t.Errorf("validCaseState does not accept %q", s)
		}
	}
	for s := range validCaseState {
		if !covered[string(s)] {
			t.Errorf("validCaseState accepts %q, which the scenario table does not cover: add its rows", s)
		}
	}
}
