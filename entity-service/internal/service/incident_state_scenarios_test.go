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

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// The incident lifecycle as IncidentService.UpdateIncident decides it today.
// There is no transition table: the service checks that the requested state
// is a state and passes the move on, whatever state the incident is in, a
// closed or cancelled one included. The one rule on the way (resolved and
// closed need a resolution code and notes) is checked by the repository
// against the stored record and needs a database to exercise.

var incidentScenarioStates = []string{"NEW", "IN_PROGRESS", "ON_HOLD", "RESOLVED", "CLOSED", "CANCELLED"}

// Each cell is the answer for from (row) to to (column): A = passed to the
// repository as a state write (a resend of the current state included).
var incidentUpdateGrid = scenarioGrid{
	columns: incidentScenarioStates,
	rows: map[string]string{
		//              NEW  IN_PROGRESS  ON_HOLD  RESOLVED  CLOSED  CANCELLED
		"NEW":         "A    A            A        A         A       A",
		"IN_PROGRESS": "A    A            A        A         A       A",
		"ON_HOLD":     "A    A            A        A         A       A",
		"RESOLVED":    "A    A            A        A         A       A",
		"CLOSED":      "A    A            A        A         A       A",
		"CANCELLED":   "A    A            A        A         A       A",
	},
}

// The label each requested state is stored under.
var incidentStoredLabel = map[string]string{
	"NEW":         "NEW",
	"IN_PROGRESS": "IN_PROGRESS",
	"ON_HOLD":     "ON_HOLD",
	"RESOLVED":    "RESOLVED",
	"CLOSED":      "CLOSED",
	"CANCELLED":   "CANCELED",
}

func TestIncidentStateMachine_EveryPair(t *testing.T) {
	requireScenarioCoverage(t, "incident lifecycle", "IncidentState", incidentScenarioStates)
	cells := incidentUpdateGrid.cells(t, "incident update")
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	for _, from := range incidentScenarioStates {
		for _, to := range incidentScenarioStates {
			want := cells[[2]string{from, to}]
			t.Run(from+" to "+to, func(t *testing.T) {
				before := newTestIncidentView(testDeploymentUUID)
				before.State = strPtr(from)
				after := before
				after.State = strPtr(to)
				repo := updateRecordingRepo(before, after)
				var written []string
				repo.updateIncidentLifecycle = func(_ context.Context, _ string, u repository.IncidentLifecycleUpdate, _ string) error {
					if u.State != nil {
						written = append(written, *u.State)
					}
					return nil
				}
				svc := NewIncidentServiceWithPublisher(repo, stubUpdateIncidentUserRepo{email: "jane.doe@example.com"}, nil)

				requested := domain.IncidentState(to)
				_, err := svc.UpdateIncident(ctx, domain.UpdateIncidentRequest{ID: testDeploymentUUID, State: &requested})
				if want != "A" {
					t.Fatalf("unknown cell %q: the matrix holds accepted moves only; say what a refusal looks like before adding one", want)
				}
				if err != nil {
					t.Fatalf("refused (%v), the matrix says the move is passed on", err)
				}
				if len(written) != 1 || written[0] != incidentStoredLabel[to] {
					t.Errorf("state written = %v, want [%s]", written, incidentStoredLabel[to])
				}
			})
		}
	}
}

func TestIncidentStateMachine_UnknownStateIsRefused(t *testing.T) {
	for _, bad := range []domain.IncidentState{"", "new", "CANCELED", "REOPENED", "In Progress"} {
		_, _, err := incidentLifecycleUpdateFromRequest(domain.UpdateIncidentRequest{ID: testDeploymentUUID, State: &bad})
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || ve.Msg != "invalid state: "+string(bad) {
			t.Errorf("state %q: err = %v, want the invalid state refusal", bad, err)
		}
	}
}

// Per state: whether it ends the incident (Ends), and so whether a request
// may carry closeOutages with it.
var incidentEndingStates = map[string]bool{
	"NEW":         false,
	"IN_PROGRESS": false,
	"ON_HOLD":     false,
	"RESOLVED":    true,
	"CLOSED":      true,
	"CANCELLED":   true,
}

func TestIncidentStateMachine_CloseOutagesOnlyWithAnEndingState(t *testing.T) {
	if len(incidentEndingStates) != len(incidentScenarioStates) {
		t.Fatalf("the table has %d rows, want one per state (%d)", len(incidentEndingStates), len(incidentScenarioStates))
	}
	outages := []domain.IncidentOutageClose{{OutageID: "00000000-0000-0000-0000-000000000001"}}
	const refusal = "closeOutages applies only when moving an incident to resolved, closed or cancelled"

	for _, state := range incidentScenarioStates {
		ends := incidentEndingStates[state]
		requested := domain.IncidentState(state)
		if got := requested.Ends(); got != ends {
			t.Errorf("%s: Ends() = %v, the table says %v", state, got, ends)
		}
		u, _, err := incidentLifecycleUpdateFromRequest(domain.UpdateIncidentRequest{ID: testDeploymentUUID, State: &requested, CloseOutages: outages})
		switch {
		case ends && (err != nil || len(u.CloseOutages) != 1):
			t.Errorf("%s with closeOutages: err = %v, outages = %d; want accepted with 1", state, err, len(u.CloseOutages))
		case !ends && (err == nil || err.Error() != refusal):
			t.Errorf("%s with closeOutages: err = %v, want %q", state, err, refusal)
		}
	}
	_, _, err := incidentLifecycleUpdateFromRequest(domain.UpdateIncidentRequest{ID: testDeploymentUUID, CloseOutages: outages})
	if err == nil || err.Error() != refusal {
		t.Errorf("closeOutages with no state: err = %v, want %q", err, refusal)
	}
}

// Which moves count as acknowledging the incident (incidentStateTransition):
// S = a genuine move out of NEW, which stops a running notification ladder;
// - = nothing.
var incidentAcknowledgementGrid = scenarioGrid{
	columns: incidentScenarioStates,
	rows: map[string]string{
		//              NEW  IN_PROGRESS  ON_HOLD  RESOLVED  CLOSED  CANCELLED
		"NEW":         "-    S            S        S         S       S",
		"IN_PROGRESS": "-    -            -        -         -       -",
		"ON_HOLD":     "-    -            -        -         -       -",
		"RESOLVED":    "-    -            -        -         -       -",
		"CLOSED":      "-    -            -        -         -       -",
		"CANCELLED":   "-    -            -        -         -       -",
	},
}

func TestIncidentStateMachine_AcknowledgementMoves(t *testing.T) {
	cells := incidentAcknowledgementGrid.cells(t, "incident acknowledgement")
	for _, from := range incidentScenarioStates {
		for _, to := range incidentScenarioStates {
			want := cells[[2]string{from, to}]
			if want != "S" && want != "-" {
				t.Fatalf("%s -> %s: unknown cell %q", from, to, want)
			}
			prev, next, ok := incidentStateTransition(domain.IncidentView{State: strPtr(from)}, domain.IncidentView{State: strPtr(to)})
			if ok != (want == "S") {
				t.Errorf("%s -> %s: acknowledgement = %v, the matrix says %q", from, to, ok, want)
			}
			if ok && (prev != from || next != to) {
				t.Errorf("%s -> %s: reported as %s -> %s", from, to, prev, next)
			}
		}
	}
	if _, _, ok := incidentStateTransition(domain.IncidentView{}, domain.IncidentView{State: strPtr("IN_PROGRESS")}); ok {
		t.Error("a move from an unread state counted as an acknowledgement")
	}
}
