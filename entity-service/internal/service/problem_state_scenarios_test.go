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
)

// The problem lifecycle as problemTransitions declares it today: five named
// forward moves and nothing else. Each cell names the transition that takes a
// problem from the row's state to the column's state, or - when no request
// can make that move. The from-state itself is enforced by the repository
// against the stored record and needs a database to exercise.

var problemScenarioStates = []string{"NEW", "ASSESS", "ROOT_CAUSE_ANALYSIS", "FIX_IN_PROGRESS", "RESOLVED", "CLOSED"}

var problemTransitionGrid = scenarioGrid{
	columns: problemScenarioStates,
	rows: map[string]string{
		//                      NEW  ASSESS  RCA      FIX  RESOLVED  CLOSED
		"NEW":                 "-    assess  -        -    -         -",
		"ASSESS":              "-    -       confirm  -    -         -",
		"ROOT_CAUSE_ANALYSIS": "-    -       -        fix  -         -",
		"FIX_IN_PROGRESS":     "-    -       -        -    resolve   -",
		"RESOLVED":            "-    -       -        -    -         close",
		"CLOSED":              "-    -       -        -    -         -",
	},
}

func TestProblemStateMachine_EveryPair(t *testing.T) {
	requireScenarioCoverage(t, "problem lifecycle", "ProblemState", problemScenarioStates)
	cells := problemTransitionGrid.cells(t, "problem transitions")

	named := 0
	for _, from := range problemScenarioStates {
		for _, to := range problemScenarioStates {
			want := cells[[2]string{from, to}]
			got := "-"
			for name, tr := range problemTransitions {
				if tr.From == from && tr.To == to {
					if got != "-" {
						t.Errorf("%s -> %s: two transitions make this move (%s and %s)", from, to, got, name)
					}
					if tr.Name != name {
						t.Errorf("transition %q is registered under the name %q", tr.Name, name)
					}
					got = name
				}
			}
			if got != want {
				t.Errorf("%s -> %s: transition = %q, the matrix says %q", from, to, got, want)
			}
			if want != "-" {
				named++
			}
		}
	}
	// Every declared transition sits on a pair of known states, so none hides
	// outside the matrix.
	if len(problemTransitions) != named {
		t.Errorf("problemTransitions has %d entries, the matrix names %d: one starts or ends in a state the matrix does not cover", len(problemTransitions), named)
	}
}
