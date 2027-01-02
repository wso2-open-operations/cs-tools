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

package main

import (
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
)

// registerUserRoutes registers the user routes.
func registerUserRoutes(route routeFunc, usersHandler *handler.UsersHandler) {
	route("GET /users/me", handler.PermAuthenticated, usersHandler.GetMe)
	route("PATCH /users/me", handler.PermAuthenticated, usersHandler.PatchMe)
	route("GET /users/me/saved-filter-views", handler.PermAuthenticated, usersHandler.ListSavedFilterViews)
	route("PATCH /users/me/saved-filter-views", handler.PermAuthenticated, usersHandler.SaveSavedFilterView)
	route("DELETE /users/me/saved-filter-views", handler.PermAuthenticated, usersHandler.DeleteSavedFilterView)
	route("POST /users/me/saved-filter-views/reorder", handler.PermAuthenticated, usersHandler.ReorderSavedFilterView)
	route("POST /users/search", handler.PermView, usersHandler.SearchUsers)
	// Batch id-to-name lookup for the KB article lists (author and
	// reviewer columns). Not /users/search with an id filter: that filter
	// is legacy-system-only and 400s against Postgres.
	route("POST /users/by-ids", handler.PermView, usersHandler.GetUsersByIDs)
	route("GET /users/{id}", handler.PermView, usersHandler.GetUser)
	route("POST /users", handler.PermAdmin, usersHandler.CreateUser)
	// cs_engineer or admin (PermWrite is held by exactly those two roles):
	// lets one of them update someone else's profile (timezone and/or
	// phone) -- needed when reassigning a team lead who has no phone on
	// file yet (see the /teams/{id}/lead comment above).
	route("PATCH /users/{id}", handler.PermWrite, usersHandler.UpdateUser)
	// Admin-only, like POST /users' own grantRoles field (the same
	// grantableRoles resolution and the same GET /roles/grantable vocabulary)
	// -- grants and revokes portal permission roles on a user who already
	// exists (the portal's role checkboxes), instead of only at the moment a
	// new one is created.
	route("PATCH /users/{id}/roles", handler.PermAdmin, usersHandler.PatchUserRoles)
	// Registered unconditionally, even when timecardApproverRoleIDs is empty:
	// GetTimeCardApprovers itself returns 404 when disabled. Registering it
	// only when configured would instead let the request fall through to the
	// wildcard GET /users/{id} above, which rejects the literal path segment
	// "time-card-approvers" as an invalid UUID with 400, not a clean 404.
	route("GET /users/time-card-approvers", handler.PermView, usersHandler.GetTimeCardApprovers)
}

// registerRoleTeamGroupRoutes registers the role, team and group routes.
func registerRoleTeamGroupRoutes(
	route routeFunc,
	referenceHandler *handler.ReferenceHandler,
	grantableRolesHandler *handler.GrantableRolesHandler,
	teamHandler *handler.TeamHandler,
	groupHandler *handler.GroupHandler,
) {
	route("POST /roles/search", handler.PermView, referenceHandler.SearchRoles)
	// Admin-only: the portal roles an admin may grant a new user via POST
	// /users' own grantRoles field -- the Add User dialog's only caller.
	route("GET /roles/grantable", handler.PermAdmin, grantableRolesHandler.GetGrantableRoles)
	route("POST /teams/search", handler.PermView, referenceHandler.SearchTeams)
	route("GET /teams/{id}/members", handler.PermViewSharedEntity, teamHandler.GetTeamMembers)
	// The route-level floor is the same as GetTeamMembers; the handler itself
	// narrows further to an identity-provider admin or this specific team's own lead
	// (TeamHandler.authorizeChatWebhookActor) -- a Chat webhook URL is a
	// bearer credential once set, so "any staff member who can view a team's
	// roster" is deliberately not enough here. A single generic team
	// resource (mirroring GET/PATCH /users/{id}) rather than a dedicated
	// /teams/{id}/chat-webhook route.
	route("GET /teams/{id}", handler.PermViewSharedEntity, teamHandler.GetTeam)
	route("PATCH /teams/{id}", handler.PermViewSharedEntity, teamHandler.UpdateTeam)
	// Admin-only: reassigning a team's lead also reassigns who entity-service's
	// incident call-escalation ladder pages for this team -- see that repo's
	// own CLAUDE.md.
	route("POST /teams/{id}/lead", handler.PermAdmin, teamHandler.AssignLead)
	route("POST /groups/search", handler.PermView, groupHandler.SearchGroups)
	// One group and its members -- what opens from a change request approval
	// stage's assignment group. A "group" id (from the approvals response), not a
	// team id; internal staff only (entity-service refuses anyone else).
	route("GET /groups/{id}", handler.PermView, groupHandler.GetGroup)
}
