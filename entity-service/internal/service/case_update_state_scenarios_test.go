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
	"errors"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// What CaseService.UpdateCase answers to a state change today, for every
// (from, to) pair and every kind of caller the guard tells apart, on a case
// and on a service request. Each cell is the answer for from (row) to to
// (column):
//
//	A  accepted: written, and a state activity entry is recorded
//	=  accepted as a resend of the current state: written, no activity entry
//	-  refused with the validation error code case_invalid_state_transition
//	F  refused as forbidden (staff closing through the customer portal)
//	R  refused: adminReopen is only supported for cases
//
// Nothing is written for a refused request. An internal caller's request to
// closed or solution_proposed carries the resolution fields, a customer-side
// caller's request carries none, so every cell shows the transition rule and
// not the resolution rule (that one has its own table at the end).

// Staff, by the staff table.
var caseUpdateGridInternal = scenarioGrid{
	columns: caseScenarioStates,
	rows: map[string]string{
		//                     open  wip  wait  info  prop  reop  closed
		"open":              "=     A    -     -     -     -     -",
		"work_in_progress":  "-     =    A     A     A     -     A",
		"waiting_on_wso2":   "-     A    =     -     -     -     -",
		"awaiting_info":     "-     -    A     =     -     -     -",
		"solution_proposed": "-     -    A     -     =     -     A",
		"reopened":          "-     A    -     -     -     =     -",
		"closed":            "-     -    -     -     -     -     =",
	},
}

// A customer-side caller, by the customer table.
var caseUpdateGridExternal = scenarioGrid{
	columns: caseScenarioStates,
	rows: map[string]string{
		//                     open  wip  wait  info  prop  reop  closed
		"open":              "=     -    -     -     -     -     A",
		"work_in_progress":  "-     =    -     -     -     -     A",
		"waiting_on_wso2":   "-     -    =     -     -     -     A",
		"awaiting_info":     "-     -    A     =     -     -     A",
		"solution_proposed": "-     -    A     -     =     A     A",
		"reopened":          "-     -    -     -     -     =     A",
		"closed":            "-     -    -     -     -     -     =",
	},
}

// Staff through the customer portal on a project they are not a contact of:
// the staff table, except that every request naming closed is forbidden,
// the resend on a closed case included.
var caseUpdateGridStaffViaPortalNotContact = scenarioGrid{
	columns: caseScenarioStates,
	rows: map[string]string{
		//                     open  wip  wait  info  prop  reop  closed
		"open":              "=     A    -     -     -     -     F",
		"work_in_progress":  "-     =    A     A     A     -     F",
		"waiting_on_wso2":   "-     A    =     -     -     -     F",
		"awaiting_info":     "-     -    A     =     -     -     F",
		"solution_proposed": "-     -    A     -     =     -     F",
		"reopened":          "-     A    -     -     -     =     F",
		"closed":            "-     -    -     -     -     -     F",
	},
}

// The auto-closure workflow: the staff table plus awaiting_info to closed.
// (solution_proposed to closed is in the staff table already.)
var caseUpdateGridAutoclosure = scenarioGrid{
	columns: caseScenarioStates,
	rows: map[string]string{
		//                     open  wip  wait  info  prop  reop  closed
		"open":              "=     A    -     -     -     -     -",
		"work_in_progress":  "-     =    A     A     A     -     A",
		"waiting_on_wso2":   "-     A    =     -     -     -     -",
		"awaiting_info":     "-     -    A     =     -     -     A",
		"solution_proposed": "-     -    A     -     =     -     A",
		"reopened":          "-     A    -     -     -     =     -",
		"closed":            "-     -    -     -     -     -     =",
	},
}

// adminReopen sent by the portal backend's own client for an internal caller:
// the staff table plus closed to every other state.
var caseUpdateGridAdminReopen = scenarioGrid{
	columns: caseScenarioStates,
	rows: map[string]string{
		//                     open  wip  wait  info  prop  reop  closed
		"open":              "=     A    -     -     -     -     -",
		"work_in_progress":  "-     =    A     A     A     -     A",
		"waiting_on_wso2":   "-     A    =     -     -     -     -",
		"awaiting_info":     "-     -    A     =     -     -     -",
		"solution_proposed": "-     -    A     -     =     -     A",
		"reopened":          "-     A    -     -     -     =     -",
		"closed":            "A     A    A     A     A     A     =",
	},
}

// adminReopen on a work item that is not a case: refused whatever the pair.
var caseUpdateGridAdminReopenNotACase = scenarioGrid{
	columns: caseScenarioStates,
	rows: map[string]string{
		//                     open  wip  wait  info  prop  reop  closed
		"open":              "R     R    R     R     R     R     R",
		"work_in_progress":  "R     R    R     R     R     R     R",
		"waiting_on_wso2":   "R     R    R     R     R     R     R",
		"awaiting_info":     "R     R    R     R     R     R     R",
		"solution_proposed": "R     R    R     R     R     R     R",
		"reopened":          "R     R    R     R     R     R     R",
		"closed":            "R     R    R     R     R     R     R",
	},
}

const (
	scenarioPortalBackendClient = "portal-backend-client"
	scenarioOtherClient         = "another-internal-client"
	scenarioProjectID           = "proj-1" // the project newCustomerReplyFixture puts the record in
)

type caseUpdateCaller struct {
	name        string
	scope       AccessScope
	ctx         func(t *testing.T) context.Context
	adminReopen bool
	// staffRules says the caller is judged as staff, so a request to closed or
	// solution_proposed carries the resolution fields.
	staffRules bool
	onCase     scenarioGrid
	onRequest  scenarioGrid // the same caller on a service request
}

func caseUpdateCallers() []caseUpdateCaller {
	// A signed-in user: the actor the activity entry is attributed to.
	plain := func(t *testing.T) context.Context {
		return contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	}
	asClient := func(clientID string) func(t *testing.T) context.Context {
		return func(t *testing.T) context.Context {
			return auth.WithIdentity(plain(t), auth.Identity{Validated: true, ClientID: clientID})
		}
	}
	// The workflow carries no user token; it acts as the system user.
	workflow := func(*testing.T) context.Context {
		return withAutoclosureActor(context.Background(), "system@example.com")
	}
	return []caseUpdateCaller{
		{
			name: "staff", scope: AccessScope{Unrestricted: true}, ctx: plain, staffRules: true,
			onCase: caseUpdateGridInternal, onRequest: caseUpdateGridInternal,
		},
		{
			name: "user with an internal and a customer record", scope: AccessScope{HasInternalAccess: true, ProjectIDs: []string{scenarioProjectID}},
			ctx: plain, staffRules: true,
			onCase: caseUpdateGridInternal, onRequest: caseUpdateGridInternal,
		},
		{
			name: "customer contact", scope: AccessScope{ProjectIDs: []string{scenarioProjectID}, ViaCustomerPortal: true}, ctx: plain,
			onCase: caseUpdateGridExternal, onRequest: caseUpdateGridExternal,
		},
		{
			name:   "staff through the customer portal, contact of the project",
			scope:  AccessScope{Unrestricted: true, HasInternalAccess: true, ViaCustomerPortal: true, ContactProjectIDs: []string{scenarioProjectID}},
			ctx:    plain,
			onCase: caseUpdateGridExternal, onRequest: caseUpdateGridExternal,
		},
		{
			name:  "staff through the customer portal, not a contact of the project",
			scope: AccessScope{Unrestricted: true, HasInternalAccess: true, ViaCustomerPortal: true, ContactProjectIDs: []string{"another-project"}},
			ctx:   plain, staffRules: true,
			onCase: caseUpdateGridStaffViaPortalNotContact, onRequest: caseUpdateGridStaffViaPortalNotContact,
		},
		{
			name: "auto-closure workflow", scope: AccessScope{Unrestricted: true}, staffRules: true,
			ctx:    workflow,
			onCase: caseUpdateGridAutoclosure, onRequest: caseUpdateGridAutoclosure,
		},
		{
			name: "adminReopen from the portal backend client", scope: AccessScope{Unrestricted: true}, staffRules: true,
			ctx: asClient(scenarioPortalBackendClient), adminReopen: true,
			onCase: caseUpdateGridAdminReopen, onRequest: caseUpdateGridAdminReopenNotACase,
		},
		{
			name: "adminReopen from another internal client", scope: AccessScope{Unrestricted: true}, staffRules: true,
			ctx: asClient(scenarioOtherClient), adminReopen: true,
			onCase: caseUpdateGridInternal, onRequest: caseUpdateGridAdminReopenNotACase,
		},
		{
			name: "adminReopen from a customer contact through the portal backend client", scope: AccessScope{ProjectIDs: []string{scenarioProjectID}},
			ctx: asClient(scenarioPortalBackendClient), adminReopen: true,
			onCase: caseUpdateGridExternal, onRequest: caseUpdateGridAdminReopenNotACase,
		},
	}
}

func caseUpdateScenarioRequest(caller caseUpdateCaller, to domain.CaseState) domain.UpdateCaseRequest {
	req := domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &to}
	if caller.staffRules && (to == domain.CaseStateClosed || to == domain.CaseStateSolutionProposed) {
		req = closeWithResolution(to)
	}
	if caller.adminReopen {
		yes, reason := true, "closed by mistake"
		req.AdminReopen, req.ReopenReason = &yes, &reason
	}
	return req
}

// How each state reads in the activity trail, written out here so that a
// change of the production labels shows up as a failure.
var caseScenarioStateLabels = map[string]string{
	"open":              "Open",
	"work_in_progress":  "Work In Progress",
	"waiting_on_wso2":   "Waiting on WSO2",
	"awaiting_info":     "Awaiting Info",
	"solution_proposed": "Solution Proposed",
	"reopened":          "Reopened",
	"closed":            "Closed",
}

func TestUpdateCase_StateChange_EveryPairForEveryCaller(t *testing.T) {
	requireScenarioCoverage(t, "case update", "CaseState", caseScenarioStates)

	checked := 0
	for _, caller := range caseUpdateCallers() {
		for _, record := range []struct {
			typ  string
			grid scenarioGrid
		}{
			{"case", caller.onCase},
			{"service_request", caller.onRequest},
		} {
			cells := record.grid.cells(t, caller.name+" on a "+record.typ)
			for _, from := range caseScenarioStates {
				for _, to := range caseScenarioStates {
					checked++
					want := cells[[2]string{from, to}]
					name := caller.name + "/" + record.typ + "/" + from + " to " + to
					t.Run(name, func(t *testing.T) {
						f := newCustomerReplyFixture(record.typ, domain.CaseState(from))
						svc := WithDeletedAttachmentsForCSMPortal(
							NewCaseService(f.repo, f.userRepo, nil, stubAccess{scope: caller.scope}, nil), scenarioPortalBackendClient)

						_, err := svc.UpdateCase(caller.ctx(t), caseUpdateScenarioRequest(caller, domain.CaseState(to)))
						moves, activities := f.movesTo(), f.activities()
						writes, entries := len(moves), len(activities)

						var ve *apierror.ValidationError
						var fe *apierror.ForbiddenError
						switch want {
						case "A", "=":
							if err != nil {
								t.Fatalf("refused (%v), the matrix says %q", err, want)
							}
							wantEntries := 1
							if want == "=" {
								wantEntries = 0
							}
							if writes != 1 || entries != wantEntries {
								t.Fatalf("writes = %d, activity entries = %d; want 1 and %d", writes, entries, wantEntries)
							}
							if moves[0] != domain.CaseState(to) {
								t.Errorf("wrote state %q, want %q", moves[0], to)
							}
							if want == "A" {
								got := activities[0]
								oldLabel, newLabel := caseScenarioStateLabels[from], caseScenarioStateLabels[to]
								if got.field != "state" || got.oldValue != oldLabel || got.newValue != newLabel {
									t.Errorf("activity entry = %q from %q to %q, want \"state\" from %q to %q",
										got.field, got.oldValue, got.newValue, oldLabel, newLabel)
								}
							}
						case "-":
							if !errors.As(err, &ve) || ve.Code != "case_invalid_state_transition" {
								t.Fatalf("err = %v, the matrix says the transition is refused", err)
							}
						case "F":
							if !errors.As(err, &fe) {
								t.Fatalf("err = %v, the matrix says forbidden", err)
							}
						case "R":
							if !errors.As(err, &ve) || ve.Msg != "adminReopen is only supported for cases" {
								t.Fatalf("err = %v, the matrix says adminReopen is refused for this type", err)
							}
						default:
							t.Fatalf("unknown cell %q", want)
						}
						if err != nil && (writes != 0 || entries != 0) {
							t.Errorf("a refused request still wrote: writes = %d, activity entries = %d", writes, entries)
						}
					})
				}
			}
		}
	}
	if want := 9 * 2 * 49; checked != want {
		t.Errorf("%d scenarios ran, want %d", checked, want)
	}
}

// The bypass needs the portal backend's client id to be configured: with none,
// a caller whose own client id is empty too does not match.
func TestUpdateCase_AdminReopen_NeedsAConfiguredPortalClient(t *testing.T) {
	f := newCustomerReplyFixture("case", domain.CaseStateClosed)
	svc := NewCaseService(f.repo, f.userRepo, nil, stubAccess{scope: AccessScope{Unrestricted: true}}, nil)
	caller := caseUpdateCaller{adminReopen: true, staffRules: true}

	_, err := svc.UpdateCase(context.Background(), caseUpdateScenarioRequest(caller, domain.CaseStateWorkInProgress))
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) || ve.Code != "case_invalid_state_transition" {
		t.Fatalf("err = %v, want the transition refusal", err)
	}
}

// When the caller or the current state cannot be established, a state change is
// refused and nothing is written.
func TestUpdateCase_StateChange_FailsClosed(t *testing.T) {
	wip := domain.CaseStateWorkInProgress
	req := domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &wip}
	scopeErr := &apierror.UnauthorizedError{Msg: "the caller cannot be identified"}
	readErr := &apierror.NotFoundError{Msg: "case not found"}

	t.Run("scope cannot be resolved", func(t *testing.T) {
		f := newCustomerReplyFixture("case", domain.CaseStateOpen)
		svc := NewCaseService(f.repo, f.userRepo, nil, stubAccess{err: scopeErr}, nil)
		if _, err := svc.UpdateCase(context.Background(), req); !errors.Is(err, scopeErr) {
			t.Fatalf("err = %v, want the scope error itself", err)
		}
		if n := len(f.movesTo()); n != 0 {
			t.Errorf("writes = %d, want 0", n)
		}
	})

	t.Run("current case cannot be read", func(t *testing.T) {
		f := newCustomerReplyFixture("case", domain.CaseStateOpen)
		f.repo.getCaseByID = func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{}, readErr
		}
		svc := NewCaseService(f.repo, f.userRepo, nil, stubAccess{scope: AccessScope{Unrestricted: true}}, nil)
		if _, err := svc.UpdateCase(context.Background(), req); !errors.Is(err, readErr) {
			t.Fatalf("err = %v, want the read error itself", err)
		}
		if n := len(f.movesTo()); n != 0 {
			t.Errorf("writes = %d, want 0", n)
		}
	})

	t.Run("current case has no state", func(t *testing.T) {
		f := newCustomerReplyFixture("case", domain.CaseStateOpen)
		inner := f.repo.getCaseByID
		f.repo.getCaseByID = func(ctx context.Context, id string, scope repository.SearchScope) (domain.CaseView, error) {
			cv, err := inner(ctx, id, scope)
			cv.State = nil
			return cv, err
		}
		svc := NewCaseService(f.repo, f.userRepo, nil, stubAccess{scope: AccessScope{Unrestricted: true}}, nil)
		_, err := svc.UpdateCase(context.Background(), req)
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) || !strings.Contains(ve.Msg, "unable to verify the case's current state") {
			t.Fatalf("err = %v, want the unable-to-verify refusal", err)
		}
		if n := len(f.movesTo()); n != 0 {
			t.Errorf("writes = %d, want 0", n)
		}
	})
}
