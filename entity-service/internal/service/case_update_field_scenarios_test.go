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
	"reflect"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Who may set which field of a case update, as internalOnlyCaseUpdateFields
// decides today. Every field of domain.UpdateCaseRequest is listed:
//
//	internal  only an internal caller may send it; a customer-side caller is
//	          refused as forbidden before anything else runs
//	open      this rule lets any caller send it; other rules of UpdateCase
//	          decide what it may hold (the state tables, the resolution rule,
//	          the adminReopen client check, the unsupported-field refusal)
//	none      not a request field (never read from the request body)
var caseUpdateFieldOwnership = map[string]string{
	"ID":            "none",
	"ExpectedState": "none",

	"Severity":           "internal",
	"WorkState":          "internal",
	"AssigneeEmail":      "internal",
	"ParentID":           "internal",
	"Acknowledge":        "internal",
	"MarkFixIssued":      "internal",
	"BestCaseFixEta":     "internal",
	"MostLikelyFixEta":   "internal",
	"WorstCaseFixEta":    "internal",
	"RelatedCaseID":      "internal",
	"WorkaroundProvided": "internal",
	"AutocloseHoldUntil": "internal",

	"State":                 "open",
	"ResolutionCode":        "open",
	"Cause":                 "open",
	"CloseNotes":            "open",
	"AdminReopen":           "open",
	"ReopenReason":          "open",
	"WatchList":             "open",
	"AddWatchers":           "open",
	"RemoveWatchers":        "open",
	"Subject":               "open",
	"Description":           "open",
	"DeploymentID":          "open",
	"DeployedProductID":     "open",
	"ActorEmail":            "open",
	"Type":                  "open",
	"EngagementType":        "open",
	"EngagementPaymentType": "open",
	"IssueType":             "open",
	"CatalogID":             "open",
	"CatalogItemID":         "open",
	"Variables":             "open",
	"AddPublicComment":      "open",
	"Product":               "open",
	"PublicTicket":          "open",
}

func TestCaseUpdateFieldOwnership_EveryRequestField(t *testing.T) {
	typ := reflect.TypeOf(domain.UpdateCaseRequest{})
	seen := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		seen[field.Name] = true
		ownership, ok := caseUpdateFieldOwnership[field.Name]
		if !ok {
			t.Errorf("domain.UpdateCaseRequest now has the field %s, which the ownership table does not list. "+
				"Add a row saying whether only an internal caller may send it.", field.Name)
			continue
		}

		// A request that carries this one field and nothing else.
		req := reflect.New(typ).Elem()
		switch field.Type.Kind() {
		case reflect.Pointer:
			req.Field(i).Set(reflect.New(field.Type.Elem()))
		case reflect.Slice:
			req.Field(i).Set(reflect.MakeSlice(field.Type, 1, 1))
		case reflect.String:
			req.Field(i).SetString("x")
		default:
			t.Fatalf("%s: field kind %s is not handled by this test", field.Name, field.Type.Kind())
		}
		got := internalOnlyCaseUpdateFields(req.Interface().(domain.UpdateCaseRequest))

		jsonName := strings.Split(field.Tag.Get("json"), ",")[0]
		switch ownership {
		case "internal":
			if len(got) != 1 || got[0] != jsonName {
				t.Errorf("%s: internal-only fields = %v, the table says it is internal only (%q)", field.Name, got, jsonName)
			}
		case "open", "none":
			if len(got) != 0 {
				t.Errorf("%s: internal-only fields = %v, the table says %q", field.Name, got, ownership)
			}
			if ownership == "none" && jsonName != "-" {
				t.Errorf("%s: the table says it is not a request field, but it is read from the body as %q", field.Name, jsonName)
			}
		default:
			t.Fatalf("%s: unknown ownership %q", field.Name, ownership)
		}
	}
	for name := range caseUpdateFieldOwnership {
		if !seen[name] {
			t.Errorf("the ownership table lists %s, which is no longer a field of domain.UpdateCaseRequest. Remove the row.", name)
		}
	}
}

// The resolution fields (resolutionCode, cause, closeNotes) ride along with a
// move to closed or solution_proposed. Who must send them and who must not:
func TestUpdateCase_ResolutionFields_ByCallerTypeAndMove(t *testing.T) {
	staff := AccessScope{Unrestricted: true}
	customer := AccessScope{ProjectIDs: []string{scenarioProjectID}, ViaCustomerPortal: true}
	staffAsContact := AccessScope{Unrestricted: true, HasInternalAccess: true, ViaCustomerPortal: true, ContactProjectIDs: []string{scenarioProjectID}}

	const (
		required   = "resolutionCode, cause, and closeNotes are required when state is closed or solution_proposed"
		notAllowed = "resolutionCode, cause, and closeNotes are not allowed for external callers"
		wrongState = "resolutionCode, cause, and closeNotes are only allowed when state is closed or solution_proposed"
	)
	all := func(to domain.CaseState) domain.UpdateCaseRequest { return closeWithResolution(to) }
	none := func(to domain.CaseState) domain.UpdateCaseRequest {
		return domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &to}
	}
	blankNotes := func(to domain.CaseState) domain.UpdateCaseRequest {
		req, blank := closeWithResolution(to), "   "
		req.CloseNotes = &blank
		return req
	}
	noCause := func(to domain.CaseState) domain.UpdateCaseRequest {
		req := closeWithResolution(to)
		req.Cause = nil
		return req
	}

	for _, tc := range []struct {
		name    string
		scope   AccessScope
		typ     string
		from    domain.CaseState
		to      domain.CaseState
		request func(domain.CaseState) domain.UpdateCaseRequest
		refusal string // "" = accepted
	}{
		{"staff closes a case with all three", staff, "case", "work_in_progress", "closed", all, ""},
		{"staff closes a case with none", staff, "case", "work_in_progress", "closed", none, required},
		{"staff closes a case with blank notes", staff, "case", "work_in_progress", "closed", blankNotes, required},
		{"staff closes a case without a cause", staff, "case", "work_in_progress", "closed", noCause, required},
		{"staff proposes a solution with all three", staff, "case", "work_in_progress", "solution_proposed", all, ""},
		{"staff proposes a solution with none", staff, "case", "work_in_progress", "solution_proposed", none, required},
		{"staff resends closed with none", staff, "case", "closed", "closed", none, ""},
		{"staff resends solution_proposed with none", staff, "case", "solution_proposed", "solution_proposed", none, ""},
		{"staff closes a service request with none", staff, "service_request", "work_in_progress", "closed", none, ""},
		{"staff closes a service request with all three", staff, "service_request", "work_in_progress", "closed", all, ""},
		{"staff sends them with another state", staff, "case", "work_in_progress", "waiting_on_wso2", all, wrongState},
		{"customer closes a case with none", customer, "case", "open", "closed", none, ""},
		{"customer closes a case with all three", customer, "case", "open", "closed", all, notAllowed},
		{"customer closes a service request with none", customer, "service_request", "open", "closed", none, ""},
		{"customer closes a service request with all three", customer, "service_request", "open", "closed", all, ""},
		{"staff acting as a contact closes a case with none", staffAsContact, "case", "open", "closed", none, ""},
		{"staff acting as a contact closes a case with all three", staffAsContact, "case", "open", "closed", all, notAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCustomerReplyFixture(tc.typ, tc.from)
			svc := NewCaseService(f.repo, f.userRepo, nil, stubAccess{scope: tc.scope}, nil)
			_, err := svc.UpdateCase(context.Background(), tc.request(tc.to))
			if tc.refusal == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				if n := len(f.movesTo()); n != 1 {
					t.Errorf("writes = %d, want 1", n)
				}
				return
			}
			if err == nil || err.Error() != tc.refusal {
				t.Fatalf("err = %v, want %q", err, tc.refusal)
			}
			if n := len(f.movesTo()); n != 0 {
				t.Errorf("a refused request still wrote %d time(s)", n)
			}
		})
	}
}

// Without a state in the same request the resolution fields are refused,
// whatever else the request carries.
func TestUpdateCase_ResolutionFields_NeedAState(t *testing.T) {
	notes, subject := "closed", "A subject"
	f := newCustomerReplyFixture("case", domain.CaseStateWorkInProgress)
	svc := NewCaseService(f.repo, f.userRepo, nil, stubAccess{scope: AccessScope{Unrestricted: true}}, nil)
	_, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, Subject: &subject, CloseNotes: &notes})
	if want := "resolutionCode, cause, and closeNotes are only allowed when state is also provided"; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}
