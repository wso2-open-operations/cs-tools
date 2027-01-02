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

package events

import "testing"

const approvalTestID = "7b1c2f3e-4d5a-4b6c-8d9e-0f1a2b3c4d5e"

const approvalRequestedOK = `{"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"c0ffee00-0000-4000-8000-000000000001",` +
	`"title":"T","requestedBy":"req@example.com","requestedOn":"2026-12-10T09:30:00Z","recipients":["a@example.com"]}`

const approvalDecidedOK = `{"approvalId":"` + approvalTestID + `","entityType":"announcement","entityId":"c0ffee00-0000-4000-8000-000000000002",` +
	`"title":"T","decision":"approved","decidedBy":"appr@example.com","decidedOn":"2026-12-10T10:00:00Z","recipients":["req@example.com"]}`

func TestValidate_Approval(t *testing.T) {
	for _, ty := range []Type{TypeApprovalRequested, TypeApprovalDecided} {
		if !ty.IsKnown() {
			t.Fatalf("%s is not a known type", ty)
		}
	}
	if err := Validate(approvalTestID, TypeApprovalRequested, rawJSON(t, approvalRequestedOK)); err != nil {
		t.Errorf("approval.requested: %v", err)
	}
	if err := Validate(approvalTestID, TypeApprovalDecided, rawJSON(t, approvalDecidedOK)); err != nil {
		t.Errorf("approval.decided: %v", err)
	}
	// An empty recipient list is valid: dispatch logs and drops it.
	noRecipients := `{"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"x","title":"T","requestedBy":"r@example.com","requestedOn":"2026-12-10T09:30:00Z","recipients":[]}`
	if err := Validate(approvalTestID, TypeApprovalRequested, rawJSON(t, noRecipients)); err != nil {
		t.Errorf("no recipients: %v", err)
	}
}

func TestValidate_ApprovalRefusals(t *testing.T) {
	cases := []struct {
		name  string
		id    string
		ty    Type
		input string
	}{
		{"requested for another entity id", "11111111-1111-1111-1111-111111111111", TypeApprovalRequested, approvalRequestedOK},
		{"requested with a blank title", approvalTestID, TypeApprovalRequested,
			`{"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"x","title":"  ","requestedBy":"r@example.com","requestedOn":"2026-12-10T09:30:00Z","recipients":[]}`},
		{"requested with a bad time", approvalTestID, TypeApprovalRequested,
			`{"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"x","title":"T","requestedBy":"r@example.com","requestedOn":"soon","recipients":[]}`},
		{"requested with an unknown field", approvalTestID, TypeApprovalRequested,
			`{"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"x","title":"T","requestedBy":"r@example.com","requestedOn":"2026-12-10T09:30:00Z","recipients":[],"surprise":1}`},
		{"decided with an unknown decision", approvalTestID, TypeApprovalDecided,
			`{"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"x","title":"T","decision":"maybe","decidedBy":"a@example.com","decidedOn":"2026-12-10T10:00:00Z","recipients":[]}`},
		{"decided for another entity id", "11111111-1111-1111-1111-111111111111", TypeApprovalDecided, approvalDecidedOK},
		{"decided with a bad time", approvalTestID, TypeApprovalDecided,
			`{"approvalId":"` + approvalTestID + `","entityType":"banner","entityId":"x","title":"T","decision":"rejected","decidedBy":"a@example.com","decidedOn":"","recipients":[]}`},
	}
	for _, c := range cases {
		if err := Validate(c.id, c.ty, rawJSON(t, c.input)); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}
