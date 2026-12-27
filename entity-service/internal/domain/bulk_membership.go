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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package domain

// Bulk membership actions: what POST /projects/{id}/memberships/bulk does to
// each named membership.
const (
	BulkMembershipUpdateRoles      = "update_roles"
	BulkMembershipDeactivate       = "deactivate"
	BulkMembershipResendInvitation = "resend_invitation"
)

// BulkMembershipRequest is the body of POST /projects/{id}/memberships/bulk:
// one action applied to several memberships of the project, each named by its
// row id (project_contact.id). Roles is required for update_roles (at least
// one: replacing many memberships' roles with none at once is never what a
// bulk edit means) and must be absent for the other actions.
type BulkMembershipRequest struct {
	Action            string   `json:"action"`
	ProjectContactIDs []string `json:"projectContactIds"`
	Roles             []string `json:"roles,omitempty"`
}

// BulkMembershipItem is the outcome for one membership. Status is "ok",
// "failed" (Code is the HTTP status the single write would have answered, and
// Message its reason) or "skipped" (never attempted because the request ran
// out of time; safe to send again).
type BulkMembershipItem struct {
	ProjectContactID string `json:"projectContactId"`
	Status           string `json:"status"`
	Code             int    `json:"code,omitempty"`
	Message          string `json:"message,omitempty"`
}

// BulkMembershipResponse lists every requested membership once, in request
// order. The HTTP status is 200 whatever the mix: each item carries its own.
type BulkMembershipResponse struct {
	Results   []BulkMembershipItem `json:"results"`
	Succeeded int                  `json:"succeeded"`
	Failed    int                  `json:"failed"`
	Skipped   int                  `json:"skipped"`
}
