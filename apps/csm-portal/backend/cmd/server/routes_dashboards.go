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

package main

import (
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
)

// registerDashboardRoutes registers the dashboard routes: the configured dashboards,
// the generate page, and saved and shared custom dashboards.
func registerDashboardRoutes(
	route routeFunc,
	dashboardHandler *handler.DashboardHandler,
	dashboardGenerateHandler *handler.DashboardGenerateHandler,
	customDashboardHandler *handler.CustomDashboardHandler,
) {
	route("GET /dashboards", handler.PermView, dashboardHandler.GetDashboards)
	// Registered before the {dashboardId} wildcard purely for readability —
	// net/http's ServeMux resolves by specificity, not registration order,
	// so these literal paths win over the wildcard regardless.
	route("GET /dashboards/filter-presets", handler.PermView, dashboardHandler.GetFilterPresets)
	route("GET /dashboards/sections", handler.PermView, dashboardHandler.GetSharedSections)
	route("GET /dashboards/{dashboardId}", handler.PermView, dashboardHandler.GetDashboardDetail)
	// Custom Dashboards' generate page. PermWrite (cs_engineer, admin) matches
	// the webapp's `canWrite` on that menu section. A literal path, so it never
	// collides with the {dashboardId} wildcard, which is GET only anyway.
	// A generated dashboard may hold PLG widgets; every PermWrite role also
	// holds PermUsePlg (TestAccessGuard_DashboardWritersCanReadPlg).
	route("POST /dashboards/generate", handler.PermWrite, dashboardGenerateHandler.GenerateDashboard)
	// My Dashboards: the caller's own saved dashboards, stored in entity-service.
	// Same permission as generating one. "custom" is a literal segment, so it
	// never collides with the {dashboardId} wildcard.
	route("GET /dashboards/custom", handler.PermWrite, customDashboardHandler.ListCustomDashboards)
	route("GET /dashboards/custom/{id}", handler.PermWrite, customDashboardHandler.GetCustomDashboard)
	route("PUT /dashboards/custom/{id}", handler.PermWrite, customDashboardHandler.SaveCustomDashboard)
	route("DELETE /dashboards/custom/{id}", handler.PermWrite, customDashboardHandler.DeleteCustomDashboard)
	// Sharing one of the caller's dashboards, view only (owner only).
	route("GET /dashboards/custom/{id}/shares", handler.PermWrite, customDashboardHandler.ListCustomDashboardShares)
	route("PUT /dashboards/custom/{id}/shares/{userId}", handler.PermWrite, customDashboardHandler.AddCustomDashboardShare)
	route("DELETE /dashboards/custom/{id}/shares/{userId}", handler.PermWrite, customDashboardHandler.RemoveCustomDashboardShare)
	// Sharing a saved dashboard with a registry team (by team key); whoever
	// is in the team sees it under Shared Dashboards.
	route("GET /dashboards/custom/{id}/team-shares", handler.PermWrite, customDashboardHandler.ListCustomDashboardTeamShares)
	route("PUT /dashboards/custom/{id}/team-shares/{teamKey}", handler.PermWrite, customDashboardHandler.AddCustomDashboardTeamShare)
	route("DELETE /dashboards/custom/{id}/team-shares/{teamKey}", handler.PermWrite, customDashboardHandler.RemoveCustomDashboardTeamShare)
	// Sharing a saved dashboard by link (owner only): anyone internal who
	// opens the link sees it under Shared Dashboards while it stays on.
	route("GET /dashboards/custom/{id}/link", handler.PermWrite, customDashboardHandler.GetCustomDashboardLink)
	route("PUT /dashboards/custom/{id}/link", handler.PermWrite, customDashboardHandler.EnableCustomDashboardLink)
	route("DELETE /dashboards/custom/{id}/link", handler.PermWrite, customDashboardHandler.DisableCustomDashboardLink)
	// Dashboards other users shared with the caller, view only. "shared" is a
	// literal segment, like "custom", so it never collides with {dashboardId}.
	// PermView, like the system dashboards: anyone a dashboard can be shared
	// with (any internal user, any member of a team) can open it, and its
	// widgets query with the viewer's own permissions.
	route("GET /dashboards/shared", handler.PermView, customDashboardHandler.ListSharedDashboards)
	route("GET /dashboards/shared/{id}", handler.PermView, customDashboardHandler.GetSharedDashboard)
	// Opening a link is PermView like reading a share: anyone a link can
	// reach (any internal user) can open it. The link id is in the body.
	route("POST /dashboards/shared/link", handler.PermView, customDashboardHandler.OpenDashboardLink)
}

// registerReportRoutes registers the report routes.
func registerReportRoutes(route routeFunc, mttrReportHandler *handler.MTTRReportHandler) {
	// MTTR report: the dashboard builder's "mttr" resourceType, same read
	// audience as the other aggregate widgets (e.g. /cases/feedback/aggregate).
	route("GET /reports/mttr", handler.PermView, mttrReportHandler.GetMTTRReport)
}
