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

package repository

import (
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The escalation ladder as nextEscalationLevel decides it today: the level a
// case lands on for each action at each current level, or "conflict" when the
// action has nowhere to go. A case never escalated (NULL) counts as level 0.
// Whether the case is open is not looked at; that and the row lock need a
// database to exercise.
var escalationLadder = map[string]string{
	//             0         1  2  3  4  5
	"ESCALATE":   "1         2  3  4  5  conflict",
	"DEESCALATE": "conflict  0  0  0  0  0",
}

var escalationLevelNames = map[string]int{"0": 0, "1": 1, "2": 2, "3": 3, "4": 4, "5": 5}

func TestEscalationLadder_EveryActionAtEveryLevel(t *testing.T) {
	var actions []string
	for action := range escalationLadder {
		actions = append(actions, action)
	}
	requireScenarioCoverage(t, "escalation ladder", "EscalationAction", actions)
	if maxEscalationLevel != 5 {
		t.Fatalf("the ladder now tops out at level %d: add the columns for the new levels to the table", maxEscalationLevel)
	}

	for action, row := range escalationLadder {
		cells := splitScenarioRow(t, action, row, maxEscalationLevel+1)
		for level, want := range cells {
			got, err := nextEscalationLevel(domain.EscalationAction(action), level)
			if want == "conflict" {
				var ce *apierror.ConflictError
				if !errors.As(err, &ce) {
					t.Errorf("%s at level %d: err = %v, the table says conflict", action, level, err)
				}
				continue
			}
			next, ok := escalationLevelNames[want]
			if !ok {
				t.Fatalf("%s at level %d: unknown cell %q", action, level, want)
			}
			if err != nil || got != next {
				t.Errorf("%s at level %d: next = %d, err = %v; the table says %d", action, level, got, err, next)
			}
		}
	}

	// A stored level of NULL is level 0.
	if got := escalationLevelInt(nil); got != 0 {
		t.Errorf("a NULL level reads as %d, want 0", got)
	}
}
