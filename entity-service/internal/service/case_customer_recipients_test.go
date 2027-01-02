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
	"encoding/json"
	"reflect"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
)

func TestCaseCustomerRecipients(t *testing.T) {
	cv := domain.CaseView{WatchList: []domain.WatchListUser{
		{ID: "1", Email: "customer@example.com", IsProjectContact: true},
		{ID: "2", Email: "Staff.Contact@wso2.com", IsProjectContact: true},
		{ID: "3", Email: "staff@wso2.com"},
		{ID: "4", Email: "stakeholder@wso2.com", IsProjectContact: true, Locked: true},
		{ID: "5", Email: "owner@wso2.com", IsProjectContact: true},
	}}
	defaults := []string{"stakeholder@wso2.com", "OWNER@wso2.com"}
	recipients := []string{"customer@example.com", "staff.contact@wso2.com", "staff@wso2.com", "stakeholder@wso2.com", "owner@wso2.com"}

	got := caseCustomerRecipients(cv, defaults, recipients)

	// A contact of any user type, in the recipient list's own spelling; never
	// a default watcher or a locked stakeholder, and never a non-contact.
	want := []string{"customer@example.com", "staff.contact@wso2.com"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("caseCustomerRecipients = %v, want %v", got, want)
	}
}

// The engineer working a case is sent the CSM link even when also a contact of
// its project, since work notes exist only in the CSM portal; another contact
// keeps the customer link, and a case with no engineer is unchanged.
func TestCaseCustomerRecipients_AssignedEngineerGetsCSMLink(t *testing.T) {
	watch := []domain.WatchListUser{
		{ID: "1", Email: "engineer@wso2.com", IsProjectContact: true},
		{ID: "2", Email: "contact@wso2.com", IsProjectContact: true},
	}
	recipients := []string{"engineer@wso2.com", "contact@wso2.com"}

	cv := domain.CaseView{WatchList: watch, AssignedEngineer: &domain.UserReference{Email: "Engineer@wso2.com"}}
	if got, want := caseCustomerRecipients(cv, nil, recipients), []string{"contact@wso2.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("assigned: caseCustomerRecipients = %v, want %v", got, want)
	}

	cv.AssignedEngineer = nil
	if got, want := caseCustomerRecipients(cv, nil, recipients), recipients; !reflect.DeepEqual(got, want) {
		t.Errorf("unassigned: caseCustomerRecipients = %v, want %v", got, want)
	}

	// The defaults slice the caller passed is not changed.
	defaults := make([]string, 0, 4)
	cv.AssignedEngineer = &domain.UserReference{Email: "engineer@wso2.com"}
	_ = caseCustomerRecipients(cv, defaults, recipients)
	if len(defaults) != 0 || len(defaults[:1]) != 1 || defaults[:1][0] != "" {
		t.Errorf("defaults modified: %v", defaults[:1])
	}
}

// An internal case is hidden from the customer portal, staff sessions
// included, so even a registered contact gets the CSM link.
func TestCaseCustomerRecipients_InternalCaseHasNoCustomers(t *testing.T) {
	cv := domain.CaseView{IsInternal: true, WatchList: []domain.WatchListUser{
		{ID: "1", Email: "contact@wso2.com", IsProjectContact: true},
	}}

	got := caseCustomerRecipients(cv, nil, []string{"contact@wso2.com"})

	if got == nil || len(got) != 0 {
		t.Errorf("caseCustomerRecipients = %v, want an empty, non-nil list", got)
	}
}

func TestCaseCustomerRecipients_NobodyIsNotNil(t *testing.T) {
	got := caseCustomerRecipients(domain.CaseView{}, nil, []string{"staff@wso2.com"})
	if got == nil {
		t.Fatal("caseCustomerRecipients = nil, want an empty list so the wire says \"nobody is a contact\"")
	}
	b, _ := json.Marshal(events.StatusChangedPayload{CustomerRecipients: got})
	if !json.Valid(b) || !containsJSONKey(b, "customerRecipients", "[]") {
		t.Errorf("payload = %s, want customerRecipients: []", b)
	}
}

func containsJSONKey(b []byte, key, value string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return false
	}
	return string(m[key]) == value
}

func TestPublishStatusChangedEvent_MarksProjectContactsAsCustomers(t *testing.T) {
	pub := &mockEventPublisher{}
	cv := domain.CaseView{
		ID:             "5e000000-0000-0000-0000-0000000d0044",
		ProjectDetails: &domain.EntityRef{ID: "p1"},
		WatchList: []domain.WatchListUser{
			{ID: "1", Email: "customer@example.com", IsProjectContact: true},
			{ID: "2", Email: "staff@wso2.com"},
		},
	}

	publishStatusChangedEvent(context.Background(), pub, nil, cv.ID, "Work In Progress", cv, "", false)

	if len(pub.calls) != 1 {
		t.Fatalf("published %d events, want 1", len(pub.calls))
	}
	var p events.StatusChangedPayload
	if err := json.Unmarshal(pub.calls[0].payload, &p); err != nil {
		t.Fatal(err)
	}
	if want := []string{"customer@example.com"}; !reflect.DeepEqual(p.CustomerRecipients, want) {
		t.Errorf("CustomerRecipients = %v, want %v", p.CustomerRecipients, want)
	}
	if len(p.Recipients) != 2 {
		t.Errorf("Recipients = %v, want both watchers", p.Recipients)
	}
	// The ids the consumer logs instead of addresses, keyed by lowercased email.
	if want := map[string]string{"customer@example.com": "1", "staff@wso2.com": "2"}; !reflect.DeepEqual(p.RecipientUserIDs, want) {
		t.Errorf("RecipientUserIDs = %v, want %v", p.RecipientUserIDs, want)
	}
}

func TestRecipientUserIDs(t *testing.T) {
	cv := domain.CaseView{WatchList: []domain.WatchListUser{
		{ID: "1", Email: "Customer@Example.com"},
		{ID: "2", Email: "stakeholder@wso2.com", Locked: true},
		{ID: "", Email: "noid@wso2.com"},
		{ID: "4", Email: "left@wso2.com"},
	}}

	got := recipientUserIDs(cv, []string{"customer@example.com", "stakeholder@wso2.com", "noid@wso2.com", "owner@wso2.com"})

	// Recipients with no watch-list entry (the onboarding owner) or no id are left out;
	// a watcher who is not a recipient is not included.
	want := map[string]string{"customer@example.com": "1", "stakeholder@wso2.com": "2"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("recipientUserIDs = %v, want %v", got, want)
	}
}
