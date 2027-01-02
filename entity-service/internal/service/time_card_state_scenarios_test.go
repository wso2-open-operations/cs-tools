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
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The time card approval flow as TimeCardService.UpdateTimeCard decides it
// today. The service judges the requested state and the lead comment only;
// it never reads the card's current state or the caller's standing. Those two
// rules (only a submitted card moves; only an approver or an admin who is not
// the submitter may move it) are enforced by the repository inside its
// transaction and need a database to exercise.
//
// Each cell is the answer for a requested state (row) and a lead comment
// (column):
//
//	T  passed to the repository as a transition
//	S  refused: state must be "approved" or "rejected"
//	C  refused: leadComment is required when rejecting
var timeCardScenarioStates = []string{"pending", "submitted", "approved", "rejected", "processed", "recalled"}

var timeCardRequestMatrix = map[string]string{
	//           absent  empty  blanks  text
	"pending":   "S      S      S       S",
	"submitted": "S      S      S       S",
	"approved":  "T      T      T       T",
	"rejected":  "C      C      T       T",
	"processed": "S      S      S       S",
	"recalled":  "S      S      S       S",
}

func TestTimeCardStateMachine_EveryRequestedStateAndComment(t *testing.T) {
	requireScenarioCoverage(t, "time card approval", "TimeCardState", timeCardScenarioStates)
	if len(timeCardRequestMatrix) != len(timeCardScenarioStates) {
		t.Fatalf("the matrix has %d rows, want one per state (%d)", len(timeCardRequestMatrix), len(timeCardScenarioStates))
	}

	comments := []struct {
		name  string
		value *string
	}{
		{"absent", nil},
		{"empty", strPtrTC("")},
		{"blanks", strPtrTC("   ")},
		{"text", strPtrTC("not billable")},
	}
	refusals := map[string]string{
		"S": `state must be "approved" or "rejected"`,
		"C": "leadComment is required when rejecting",
	}
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	for _, state := range timeCardScenarioStates {
		cells := splitScenarioRow(t, state, timeCardRequestMatrix[state], len(comments))
		for i, comment := range comments {
			want := cells[i]
			t.Run(state+"/comment "+comment.name, func(t *testing.T) {
				svc, repo := projectHoursTestService(t, &recordingProjectHours{})
				var asked []domain.TimeCardState
				repo.transitionTimeCardState = func(_ context.Context, id string, to domain.TimeCardState, _ *string, _ string) (domain.TimeCardView, error) {
					asked = append(asked, to)
					return domain.TimeCardView{ID: id}, nil
				}
				repo.updateTimeCardFields = nil // a state request must never reach the field edit

				requested := domain.TimeCardState(state)
				_, err := svc.UpdateTimeCard(ctx, domain.UpdateTimeCardRequest{ID: testUUID, State: &requested, LeadComment: comment.value})
				if want == "T" {
					if err != nil {
						t.Fatalf("refused (%v), the matrix says it is passed on", err)
					}
					if len(asked) != 1 || asked[0] != requested {
						t.Errorf("repository asked for %v, want one transition to %s", asked, state)
					}
					return
				}
				msg, ok := refusals[want]
				if !ok {
					t.Fatalf("unknown cell %q", want)
				}
				if err == nil || err.Error() != msg {
					t.Fatalf("err = %v, want %q", err, msg)
				}
				if len(asked) != 0 {
					t.Errorf("a refused request still reached the repository: %v", asked)
				}
			})
		}
	}
}

// A request that carries a state and other fields is a transition only: the
// other fields are not written and not refused.
func TestTimeCardStateMachine_StateRequestIgnoresOtherFields(t *testing.T) {
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	svc, repo := projectHoursTestService(t, &recordingProjectHours{})
	transitions := 0
	repo.transitionTimeCardState = func(_ context.Context, id string, _ domain.TimeCardState, _ *string, _ string) (domain.TimeCardView, error) {
		transitions++
		return domain.TimeCardView{ID: id}, nil
	}
	repo.updateTimeCardFields = nil

	approved, minutes := domain.TimeCardStateApproved, 45
	req := domain.UpdateTimeCardRequest{ID: testUUID, State: &approved, WorkLogComment: strPtrTC("updated"), TimeAnalyzing: &minutes}
	if _, err := svc.UpdateTimeCard(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if transitions != 1 {
		t.Errorf("transitions = %d, want 1", transitions)
	}
}

// The states a search may filter on are the enum, no more and no less.
func TestTimeCardStateMachine_FilterableStatesAreTheEnum(t *testing.T) {
	covered := map[string]bool{}
	for _, s := range timeCardScenarioStates {
		covered[s] = true
		if !validTimeCardState[domain.TimeCardState(s)] {
			t.Errorf("validTimeCardState does not accept %q", s)
		}
	}
	for s := range validTimeCardState {
		if !covered[string(s)] {
			t.Errorf("validTimeCardState accepts %q, which the scenario table does not cover: add its row", s)
		}
	}
}
