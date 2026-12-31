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

// Team is one row of the `team` table as listed by POST /teams/search.
type Team struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// HasAccounts is true when an account names the team as its CRE or SRE team
	// (account.cre_team_id / sre_team_id), which is what tells an account-based
	// team from a rota-only one of the same type.
	HasAccounts bool `json:"hasAccounts"`
}

// SearchTeamsFilters are the optional filters of POST /teams/search.
type SearchTeamsFilters struct {
	SearchQuery string `json:"searchQuery,omitempty"`
}

// SearchTeamsRequest is the input for POST /teams/search.
type SearchTeamsRequest struct {
	Filters    *SearchTeamsFilters `json:"filters,omitempty"`
	Pagination Pagination          `json:"pagination"`
}

// SearchTeamsResponse is the paginated result of a teams search.
type SearchTeamsResponse struct {
	Teams  []Team `json:"teams"`
	Total  int    `json:"total"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// TeamChatWebhook is one team's own Google Chat incoming-webhook URL
// (team.chat_webhook_url, migration 0240) -- the replacement for a team's
// entry in csm-notification-service's own GOOGLE_CHAT_SPACES config. Only
// teams with a configured URL are ever included (see
// GET /teams/chat-webhooks); a team with none has nowhere specific to route
// a Chat alert, same as a team missing from that config today.
type TeamChatWebhook struct {
	Name           string `json:"name"`
	ChatWebhookURL string `json:"chatWebhookUrl"`
	// Key is the team's key (team.key): csm-notification-service keys an
	// incident's SRE team SLA space by it, the key the SRE ladder resolves an
	// assignment group to. Additive; case routing still reads Name.
	Key string `json:"key,omitempty"`
}

// ListTeamChatWebhooksResponse is the response for GET /teams/chat-webhooks
// -- internal-caller-only (see TeamService.ListChatWebhooks), since a
// webhook URL is itself a bearer credential: anyone holding it can post into
// that team's Chat space.
type ListTeamChatWebhooksResponse struct {
	Teams []TeamChatWebhook `json:"teams"`
}

// TeamGroupEmail is one team's own configured notification mailbox
// (team.group_email, migration 0117), keyed by team.key (migration 0152)
// rather than name -- a caller like csm-notification-service looks this up
// by a specific team's stable handle (e.g. "americas_cre_team"), not by its
// possibly-changing display name.
type TeamGroupEmail struct {
	Key        string `json:"key"`
	GroupEmail string `json:"groupEmail"`
}

// ListTeamGroupEmailsResponse is the response for GET /teams/group-emails --
// internal-caller-only (see TeamService.ListGroupEmails), same posture as
// GET /teams/chat-webhooks even though a group email is less sensitive than
// a webhook URL: this is still routing data for an internal notification
// feature, not something meant for general consumption.
type ListTeamGroupEmailsResponse struct {
	Teams []TeamGroupEmail `json:"teams"`
}

// TeamDetail is the response for GET /teams/{id} -- the same id/name/type
// POST /teams/search already returns for a row, plus ChatWebhookURL (nil
// when unset), the one field PATCH /teams/{id} accepts today. A single
// generic team resource (mirroring GET/PATCH /users/{id}) rather than a
// dedicated /teams/{id}/chat-webhook pair, so a second settable team field
// later is a new optional field on UpdateTeamRequest, not a new route.
// Internal-caller-only -- a webhook URL is itself a bearer credential, so
// this is never exposed through POST /teams/search.
type TeamDetail struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Type           string  `json:"type"`
	ChatWebhookURL *string `json:"chatWebhookUrl"`
}

// UpdateTeamRequest is the body of PATCH /teams/{id}. ChatWebhookURL is the
// only settable field today: an empty value clears the team's own webhook, a
// non-empty one must be a well-formed https://chat.googleapis.com/... URL,
// and omitting it entirely leaves the stored value untouched -- "at least
// one field must be present" the same contract PATCH /users/{id}'s own
// UpdateUserRequest has.
type UpdateTeamRequest struct {
	ChatWebhookURL *string `json:"chatWebhookUrl"`
}

// AssignTeamLeadRequest is the body of POST /teams/{id}/lead.
type AssignTeamLeadRequest struct {
	UserID string `json:"userId"`
}

// TeamMember is one member of a team's roster (GET /teams/{id}/members).
// Mirrors team_member joined to "user" (migrations 000028/000029). Role is
// team_member.role -- "member" or "lead" only (a fixed two-value check
// constraint), narrower than ServiceNow's free-form u_role on
// sys_user_grmember, but always populated (NOT NULL with a default).
type TeamMember struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email *string `json:"email"`
	Role  *string `json:"role"`
}

// GetTeamMembersResponse is the response for GET /teams/{id}/members.
type GetTeamMembersResponse struct {
	Members []TeamMember `json:"members"`
}
