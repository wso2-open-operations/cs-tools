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

// viewerHandlerSet holds every viewer-audience handler -- always constructed
// and always registered. All of them read entity-service through the shared
// customerEntityClient; files (Google Drive) and userScan's Scan User
// lookups are the only ones with an upstream of their own, and an
// unconfigured one fails its own calls at request time instead of the route
// not existing at all (see loadViewerConfig).
type viewerHandlerSet struct {
	reports        *handler.ReportsHandler
	lookups        *handler.LookupsHandler
	usageMetrics   *handler.UsageMetricsHandler
	files          *handler.FilesHandler
	customerHealth *handler.CustomerHealthHandler
	userInfo       *handler.UserInfoHandler
	userScan       *handler.SplUserScanHandler
	accountEsc     *handler.ViewerAccountHandler
}

// registerViewerRoutes registers the viewer-audience routes: account escalations,
// lookups, project reports, user lookups, files, usage metrics and customer
// health.
func registerViewerRoutes(route routeFunc, viewerHandlers *viewerHandlerSet) {
	// Viewer-audience routes -- see viewerHandlers above. Always registered,
	// and every one of them is entity-service-backed, except that GET /files
	// and GET /files/search read Google Drive and POST /scan-user's
	// Scan User lookups read the Scan User entity service; those two
	// upstreams are independently optional and fail at call time when
	// unconfigured. None of the routes below carry a /spl/ prefix: the viewer
	// audience and csm-portal share one backend, so the prefix only ever
	// existed to avoid colliding with csm-portal's own, differently-shaped
	// case-management domain, and none of these routes do. Accounts,
	// projects, and cases (read/search/comment) go through the shared routes
	// above (/accounts, /projects, /cases) instead, gated by
	// PermViewSharedEntity like every other caller of those routes (see
	// PermViewSharedEntity's own doc comment) -- unlike GET /teams/{id}/members
	// above, which is a genuinely unconditional CS Portal route (see
	// teamHandler's own construction) and so is registered outside this
	// block. The account-scoped escalation list stays here only because CS
	// Portal's own /cases/{id}/escalations is per-case, not per-account.
	//
	// Every route below is registered with PermViewerAccess (Viewer only),
	// EXCEPT the /usage-metrics/* routes further down, which are registered
	// directly on the broader PermUsageMetricsViewer instead -- see that
	// permission's own doc comment for why this one domain's audience is
	// wider than its siblings' -- the Customer Health routes (/customer-
	// health/* plus the GET /products and GET /abt-teams lists its filters
	// read), which use PermViewCustomerHealth so a cs_engineer or admin
	// reaches them without also holding Viewer, and the project reports
	// (GET /report-details and GET /generate-timelogs-breakdown-report),
	// which use PermView.
	route("GET /accounts/{accountId}/escalations", handler.PermViewerAccess, viewerHandlers.accountEsc.GetAccountEscalations)
	route("GET /products", handler.PermViewCustomerHealth, viewerHandlers.lookups.GetProducts)
	route("GET /abt-teams", handler.PermViewCustomerHealth, viewerHandlers.lookups.GetABTTeams)
	route("GET /report-details", handler.PermView, viewerHandlers.reports.GetReportDetails)
	route("GET /generate-timelogs-breakdown-report", handler.PermView, viewerHandlers.reports.GenerateTimelogsBreakdownReport)
	route("GET /user-info", handler.PermViewerAccess, viewerHandlers.userInfo.GetUserInfo)
	route("POST /scan-user", handler.PermViewerAccess, viewerHandlers.userScan.ScanUser)
	route("GET /files", handler.PermViewerAccess, viewerHandlers.files.ListFiles)
	route("GET /files/search", handler.PermViewerAccess, viewerHandlers.files.SearchFolder)
	route("GET /usage-metrics/projects", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetProjects)
	route("POST /usage-metrics/instances/metrics/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchInstanceMetrics)
	route("POST /usage-metrics/instances/metrics/stats", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetInstanceMetricsStats)
	route("POST /usage-metrics/instances/usages/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchInstanceUsages)
	route("POST /usage-metrics/instances/usages/stats", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetInstanceUsagesStats)
	route("POST /usage-metrics/deployments/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchDeployments)
	route("POST /usage-metrics/projects/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchProjects)
	route("POST /usage-metrics/license-downloads/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchLicenseDownloads)
	route("POST /usage-metrics/deployed-products/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchDeployedProducts)
	route("POST /usage-metrics/instances/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.SearchInstances)
	route("POST /usage-metrics/deployed-products/{id}/metrics/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetDeployedProductMetrics)
	route("POST /usage-metrics/deployed-products/{id}/metrics/usage-counts/search", handler.PermUsageMetricsViewer, viewerHandlers.usageMetrics.GetDeployedProductUsageCounts)
	route("POST /customer-health/summary", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetSummary)
	route("POST /customer-health/accounts/{accountSysId}/init-health-tracking", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.InitHealthTracking)
	route("GET /customer-health/accounts/{accountId}", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetAccountDetail)
	route("POST /customer-health/projects/{projectSysId}/risk", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.OpenRisk)
	route("PUT /customer-health/risks/{riskId}/close", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.CloseRisk)
	route("POST /customer-health/projects/{projectSysId}/mark-healthy", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.MarkHealthy)
	route("POST /customer-health/projects/{projectSysId}/revert-review", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.RevertReview)
	route("GET /customer-health/accounts/{accountSysId}/health-status", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetAccountHealthStatus)
	route("GET /customer-health/accounts/{accountSysId}/health-summary", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetAccountHealthSummary)
	route("GET /customer-health/projects/{projectSysId}/risk-history", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetProjectRiskHistory)
	route("POST /customer-health/risks/{riskId}/action-items", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.CreateActionItem)
	route("PUT /customer-health/action-items/{actionItemId}/status", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.UpdateActionItemStatus)
	route("PUT /customer-health/action-items/{actionItemId}", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.UpdateActionItem)
	route("GET /customer-health/risks/{riskId}/action-items", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetActionItemsByRisk)
	route("GET /customer-health/accounts/{accountSysId}/action-items", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetActionItemsByAccount)
	route("POST /customer-health/action-items/{actionItemId}/comments", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.CreateActionItemComment)
	route("GET /customer-health/action-items/{actionItemId}/comments", handler.PermViewCustomerHealth, viewerHandlers.customerHealth.GetActionItemComments)
}
