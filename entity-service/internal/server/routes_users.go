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

package server

import (
	"net/http"
)

// registerUserRoutes registers the user routes, the caller's saved filter views
// and dashboards, membership registration, and the team and group routes.
func registerUserRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		userHandler                     = d.userHandler
		savedFilterViewHandler          = d.savedFilterViewHandler
		customDashboardHandler          = d.customDashboardHandler
		customDashboardShareHandler     = d.customDashboardShareHandler
		customDashboardTeamShareHandler = d.customDashboardTeamShareHandler
		customDashboardLinkHandler      = d.customDashboardLinkHandler
		systemDashboardHandler          = d.systemDashboardHandler
		teamHandler                     = d.teamHandler
		groupDetailHandler              = d.groupDetailHandler
		membershipRegistrationHandler   = d.membershipRegistrationHandler
		groupHandler                    = d.groupHandler
	)

	if savedFilterViewHandler != nil {
		mux.HandleFunc("GET /users/me/saved-filter-views", savedFilterViewHandler.List)
		mux.HandleFunc("PATCH /users/me/saved-filter-views", savedFilterViewHandler.Save)
		mux.HandleFunc("DELETE /users/me/saved-filter-views", savedFilterViewHandler.Delete)
		mux.HandleFunc("POST /users/me/saved-filter-views/reorder", savedFilterViewHandler.Reorder)
	}
	if customDashboardHandler != nil {
		// The caller's own saved dashboards (CSM portal My Dashboards).
		mux.HandleFunc("GET /users/me/dashboards", customDashboardHandler.List)
		mux.HandleFunc("GET /users/me/dashboards/{id}", customDashboardHandler.Get)
		mux.HandleFunc("PUT /users/me/dashboards/{id}", customDashboardHandler.Save)
		mux.HandleFunc("DELETE /users/me/dashboards/{id}", customDashboardHandler.Delete)
	}
	if customDashboardShareHandler != nil {
		// Sharing the caller's saved dashboards (owner) and the ones shared
		// with the caller (recipient, view only).
		mux.HandleFunc("GET /users/me/dashboards/{id}/shares", customDashboardShareHandler.ListShares)
		mux.HandleFunc("PUT /users/me/dashboards/{id}/shares/{userId}", customDashboardShareHandler.AddShare)
		mux.HandleFunc("DELETE /users/me/dashboards/{id}/shares/{userId}", customDashboardShareHandler.RemoveShare)
		mux.HandleFunc("GET /users/me/shared-dashboards", customDashboardShareHandler.ListSharedWithMe)
		mux.HandleFunc("GET /users/me/shared-dashboards/{id}", customDashboardShareHandler.GetSharedWithMe)
	}
	if customDashboardTeamShareHandler != nil {
		// Sharing the caller's saved dashboards with teams (owner); the
		// members read them through the shared-dashboards routes above.
		mux.HandleFunc("GET /users/me/dashboards/{id}/team-shares", customDashboardTeamShareHandler.ListTeamShares)
		mux.HandleFunc("PUT /users/me/dashboards/{id}/team-shares/{teamId}", customDashboardTeamShareHandler.AddTeamShare)
		mux.HandleFunc("DELETE /users/me/dashboards/{id}/team-shares/{teamId}", customDashboardTeamShareHandler.RemoveTeamShare)
	}
	if customDashboardLinkHandler != nil {
		// Sharing the caller's saved dashboards by link (owner), and opening
		// a link (anyone internal); an opened dashboard is read through the
		// shared-dashboards routes above.
		mux.HandleFunc("GET /users/me/dashboards/{id}/link", customDashboardLinkHandler.GetLink)
		mux.HandleFunc("PUT /users/me/dashboards/{id}/link", customDashboardLinkHandler.EnableLink)
		mux.HandleFunc("DELETE /users/me/dashboards/{id}/link", customDashboardLinkHandler.DisableLink)
		mux.HandleFunc("POST /users/me/shared-dashboards/link", customDashboardLinkHandler.OpenLink)
	}

	if systemDashboardHandler != nil {
		// System dashboards (no owner), read by the CSM portal backend; no
		// other caller is admitted. Read-only: rows are written with SQL.
		mux.HandleFunc("GET /system-dashboards", systemDashboardHandler.List)
		mux.HandleFunc("GET /system-dashboards/{key}", systemDashboardHandler.Get)
	}

	if membershipRegistrationHandler != nil {
		mux.HandleFunc("POST /users/me/memberships/register", membershipRegistrationHandler.RegisterInvitedMemberships)
	}

	mux.HandleFunc("GET /users/{id}", userHandler.GetUser)
	mux.HandleFunc("GET /users/me", userHandler.GetMe)
	mux.HandleFunc("PATCH /users/me", userHandler.PatchMe)
	mux.HandleFunc("POST /users/search", userHandler.SearchUsers)
	mux.HandleFunc("POST /users/by-ids", userHandler.GetUsersByIDs)
	mux.HandleFunc("POST /users", userHandler.CreateUser)
	mux.HandleFunc("PATCH /users/{id}", userHandler.UpdateUser)
	if teamHandler != nil {
		mux.HandleFunc("GET /teams/{id}/members", teamHandler.GetTeamMembers)
		mux.HandleFunc("POST /teams/search", teamHandler.SearchTeams)
		mux.HandleFunc("GET /teams/chat-webhooks", teamHandler.ListChatWebhooks)
		mux.HandleFunc("GET /teams/group-emails", teamHandler.ListGroupEmails)
		mux.HandleFunc("GET /teams/{id}", teamHandler.GetTeam)
		mux.HandleFunc("PATCH /teams/{id}", teamHandler.UpdateTeam)
		mux.HandleFunc("POST /teams/{id}/lead", teamHandler.AssignLead)
	}

	mux.HandleFunc("POST /groups/search", groupHandler.SearchGroups)
	if groupDetailHandler != nil {
		mux.HandleFunc("GET /groups/{id}", groupDetailHandler.GetGroup)
	}
}
