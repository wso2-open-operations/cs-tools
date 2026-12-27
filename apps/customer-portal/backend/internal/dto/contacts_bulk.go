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

package dto

import "strings"

// The actions of POST /projects/{id}/memberships/bulk and the outcome of each
// membership in its answer.
const (
	BulkActionUpdateRoles      = "update_roles"
	BulkActionDeactivate       = "deactivate"
	BulkActionResendInvitation = "resend_invitation"

	BulkStatusOK      = "ok"
	BulkStatusFailed  = "failed"
	BulkStatusSkipped = "skipped"
)

// BulkMembershipRequest is the portal's body for the bulk route. The role
// booleans are the same four as a single role change and only apply to
// update_roles.
type BulkMembershipRequest struct {
	Action        string   `json:"action"`
	MembershipIDs []string `json:"membershipIds"`
	MembershipRoleUpdateRequest
}

// BulkMembershipItem is one contact's outcome. Code and Message are set for a
// failed item and say what the single write would have said.
type BulkMembershipItem struct {
	MembershipID string `json:"membershipId"`
	Status       string `json:"status"`
	Code         int    `json:"code,omitempty"`
	Message      string `json:"message,omitempty"`
}

// BulkMembershipResponse lists every requested contact once, in request order,
// with the counts the webapp's summary reads.
type BulkMembershipResponse struct {
	Results   []BulkMembershipItem `json:"results"`
	Succeeded int                  `json:"succeeded"`
	Failed    int                  `json:"failed"`
	Skipped   int                  `json:"skipped"`
}

// Add appends items and counts them.
func (r *BulkMembershipResponse) Add(items ...BulkMembershipItem) {
	for _, it := range items {
		switch it.Status {
		case BulkStatusOK:
			r.Succeeded++
		case BulkStatusSkipped:
			r.Skipped++
		default:
			r.Failed++
		}
		r.Results = append(r.Results, it)
	}
}

// ValidateBulkMembershipRequest checks the body and returns the membership ids
// to act on (trimmed, each once, in order) and, for update_roles, the raw
// Salesforce roles. A non-empty message is a 400 reason for the caller.
// update_roles needs at least one role: replacing several contacts' roles with
// none at once is never what a bulk edit means. isUUID is the handler's check.
func ValidateBulkMembershipRequest(req *BulkMembershipRequest, max int, isUUID func(string) bool) (ids, roles []string, msg string) {
	switch req.Action {
	case BulkActionUpdateRoles:
		roles = RolesFromRoleUpdateRequest(req.MembershipRoleUpdateRequest)
		if len(roles) == 0 {
			return nil, nil, "Choose at least one role."
		}
	case BulkActionDeactivate, BulkActionResendInvitation:
		if req.IsCsAdmin || req.IsLead || req.IsPortalUser || req.IsSecurityContact {
			return nil, nil, "Roles only apply when changing roles."
		}
	default:
		return nil, nil, "Unknown action."
	}
	seen := make(map[string]bool, len(req.MembershipIDs))
	for _, id := range req.MembershipIDs {
		id = strings.TrimSpace(id)
		if !isUUID(id) {
			return nil, nil, "A membership id is not valid."
		}
		if key := strings.ToLower(id); !seen[key] {
			seen[key] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil, "Select at least one contact."
	}
	if len(ids) > max {
		return nil, nil, "At most 10 contacts can be changed at once."
	}
	return ids, roles, ""
}
