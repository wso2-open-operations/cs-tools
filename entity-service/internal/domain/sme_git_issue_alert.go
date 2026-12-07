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

package domain

// SMEGitIssueAlerts is the Alert Settings SME tab: the product SME teams a P0
// Git issue from a CRE case calls, their leads, and the settings.
type SMEGitIssueAlerts struct {
	Teams    []SMEGitIssueTeam   `json:"teams"`
	Settings SMEGitIssueSettings `json:"settings"`
	// CanEdit is whether the caller may change the leads and the settings: a
	// portal admin, an SME rota admin or the CS head.
	CanEdit bool `json:"canEdit"`
}

// SMEGitIssueTeam is one product SME team and the repository it owns.
type SMEGitIssueTeam struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Repository string `json:"repository"`
	// Products are the products whose Git issues go to Repository
	// (product_repo_mapping), sorted by name.
	Products []string          `json:"products"`
	Leads    []SMEGitIssueLead `json:"leads"`
	// Members are the team's people; a lead is always one of them. Kept in
	// sme_git_issue_member, apart from team_member, so nothing that reads team
	// members (rotas, timesheets, approvals) sees them.
	Members []SMEGitIssueMember `json:"members"`
}

// SMEGitIssueMember is a person on a product SME team: one who may be made
// its lead.
type SMEGitIssueMember struct {
	UserID   string `json:"userId"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	HasPhone bool   `json:"hasPhone"`
}

// CreateSMEGitIssueTeamRequest is POST .../teams: a new product SME team and
// the repository whose P0 Git issues call it. Its team type is "sme-<key>".
type CreateSMEGitIssueTeamRequest struct {
	Name       string `json:"name"`
	Key        string `json:"key"`
	Repository string `json:"repository"`
}

// UpdateSMEGitIssueTeamRequest is PATCH .../teams/{teamKey}: a new name, a new
// repository, or both. The key never changes.
type UpdateSMEGitIssueTeamRequest struct {
	Name       *string `json:"name,omitempty"`
	Repository *string `json:"repository,omitempty"`
}

// SMEGitIssueLead is a person called for the team's P0 Git issues.
type SMEGitIssueLead struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	// Products empty means all of the team's products.
	Products []string `json:"products"`
	// HasPhone is whether the person has a number a call can go to: one on
	// their profile or a paging-only number.
	HasPhone bool `json:"hasPhone"`
}

// SMEGitIssueSettings is the one row of settings.
type SMEGitIssueSettings struct {
	Enabled bool `json:"enabled"`
	// Channel is call, both (a call and a Chat card) or log (calls nobody).
	Channel            string `json:"channel"`
	InitialWaitMinutes int    `json:"initialWaitMinutes"`
	IntervalMinutes    int    `json:"intervalMinutes"`
	Rounds             int    `json:"rounds"`
	// Priorities are the Git issue priorities that call (migration 0323): P0
	// always, P1-P3 when switched on. Sorted, each once.
	Priorities []string `json:"priorities"`
	UpdatedOn  string   `json:"updatedOn,omitempty"`
	UpdatedBy  string   `json:"updatedBy,omitempty"`
}

// SetSMEGitIssueLeadRequest is PUT .../teams/{teamKey}/leads/{userId}.
type SetSMEGitIssueLeadRequest struct {
	// Products empty or absent means all of the team's products.
	Products []string `json:"products"`
}

// UpdateSMEGitIssueSettingsRequest is PUT .../settings; every field but
// rounds is required, so the stored row is always exactly what was sent.
type UpdateSMEGitIssueSettingsRequest struct {
	Enabled            *bool   `json:"enabled"`
	Channel            *string `json:"channel"`
	InitialWaitMinutes *int    `json:"initialWaitMinutes"`
	IntervalMinutes    *int    `json:"intervalMinutes"`
	// Rounds is accepted and ignored: the calls are the roster's L1, L2 and
	// L3, so 3 is always stored. Optional.
	Rounds *int `json:"rounds,omitempty"`
	// Priorities are the priorities that call, P0 to P3; P0 is always kept.
	// Absent (an older page) keeps the stored ones. Optional.
	Priorities *[]string `json:"priorities,omitempty"`
	// ExpectedUpdatedOn is the updatedOn the edit was based on. When it is set
	// and the stored settings changed since, the save is refused with 409
	// instead of overwriting someone else's change. Empty saves unconditionally.
	ExpectedUpdatedOn *string `json:"expectedUpdatedOn,omitempty"`
}
