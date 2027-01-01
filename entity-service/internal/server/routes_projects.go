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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// registerProjectRoutes registers the project, project contact and membership,
// deployment, deployed product and instance routes.
func registerProjectRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		db                        = d.db
		accessSvc                 = d.accessSvc
		projectMembershipHandler  = d.projectMembershipHandler
		internalMemberHandler     = d.internalMemberHandler
		projectHandler            = d.projectHandler
		projectConsumptionHandler = d.projectConsumptionHandler
		projectContactHandler     = d.projectContactHandler
		projectUpdateHandler      = d.projectUpdateHandler
		projectMetadataHandler    = d.projectMetadataHandler
		projectCaseStatsHandler   = d.projectCaseStatsHandler
		projectStatsHandler       = d.projectStatsHandler
		deploymentHandler         = d.deploymentHandler
		deployedProductHandler    = d.deployedProductHandler
		instanceHandler           = d.instanceHandler
		deploymentAirGapHandler   = d.deploymentAirGapHandler
		instanceIngestionHandler  = d.instanceIngestionHandler
	)

	mux.HandleFunc("GET /projects/{id}", projectHandler.GetProject)
	mux.HandleFunc("POST /projects/search", projectHandler.SearchProjects)
	// The account closure process's bulk read: open projects with their account,
	// staff contacts, opportunities and unpaid invoices. Only the closure job
	// reads it, so a service credential only, as for the reopen check: a user
	// token, internal or not, is refused.
	acpProjectHandler := handler.NewACPProjectHandler(service.NewACPProjectService(repository.NewACPProjectRepository(db), accessSvc))
	mux.HandleFunc("POST /acp/projects/search", serviceOnly(accessSvc, acpProjectHandler.SearchACPProjects))
	// Counts per onboarding owner / status / region for dashboard widgets.
	if db != nil {
		projectAggregateHandler := handler.NewProjectAggregateHandler(service.NewProjectAggregateService(repository.NewProjectAggregateRepository(repository.NewScoped(db)), accessSvc))
		mux.HandleFunc("POST /projects/aggregate", projectAggregateHandler.AggregateProjects)
	}
	// Product-consumption provisioning state, internal callers only: the status
	// carries the project's client secret and HMAC secret keys, and the update
	// replaces them. The caller is the subscription service (its client id in
	// M2M_CLIENT_IDS); customers reach provisioning only through it.
	mux.HandleFunc("GET /projects/{id}/consumption/status", internalOnly(accessSvc, projectConsumptionHandler.GetProjectConsumptionStatus))
	mux.HandleFunc("POST /projects/{id}/consumption/status", internalOnly(accessSvc, projectConsumptionHandler.GetProjectConsumptionStatus))
	mux.HandleFunc("PATCH /projects/{id}/consumption", internalOnly(accessSvc, projectConsumptionHandler.UpdateProjectConsumption))
	mux.HandleFunc("POST /projects/{id}/consumption", internalOnly(accessSvc, projectConsumptionHandler.UpdateProjectConsumption))
	mux.HandleFunc("POST /projects/{id}/contacts/search", projectMemberOnly(accessSvc, projectContactHandler.SearchProjectContacts))
	mux.HandleFunc("GET /projects/{id}/contacts/{contactId}", projectMemberOnly(accessSvc, projectContactHandler.GetProjectContact))
	if internalMemberHandler != nil {
		// Internal projects only; email in the body, never the URL.
		mux.HandleFunc("POST /projects/{id}/internal-contacts", internalMemberHandler.AddInternalContact)
		mux.HandleFunc("POST /projects/{id}/internal-contacts/remove", internalMemberHandler.RemoveInternalContact)
		mux.HandleFunc("POST /projects/{id}/internal-contacts/roles", internalMemberHandler.UpdateInternalContactRoles)
	}
	if projectMembershipHandler != nil {
		// Beside the search and get above, in the same namespace. {email}
		// keys a membership; {contactId} on the GET above is a user id, and
		// the two never collide because the methods differ.
		mux.HandleFunc("POST /projects/{id}/contacts", projectMembershipHandler.InviteProjectContact)
		// The invitation's dry run. The literal "validate" segment wins over
		// {email} by specificity, and no POST is registered on {email} anyway.
		mux.HandleFunc("POST /projects/{id}/contacts/validate", projectMembershipHandler.ValidateProjectContact)
		//
		// Deprecated: the three {email} routes put the address in the URL and
		// so in access logs. They stay while clients move to the row-id routes
		// below, and behave exactly as before.
		mux.HandleFunc("PATCH /projects/{id}/contacts/{email}", projectMembershipHandler.UpdateProjectContactRoles)
		mux.HandleFunc("DELETE /projects/{id}/contacts/{email}", projectMembershipHandler.DeactivateProjectContact)
		mux.HandleFunc("POST /projects/{id}/contacts/{email}/resend-invitation", projectMembershipHandler.ResendProjectContactInvitation)
		// The same three writes keyed by the membership row id
		// (project_contact.id, returned as projectContactId by the contacts
		// search and by the invite and role-update responses). A separate
		// "memberships" segment, because /contacts/{x} is already taken by the
		// GET above, whose {contactId} is a user id: ServeMux refuses two
		// wildcards in one position that differ in name.
		mux.HandleFunc("PATCH /projects/{id}/memberships/{projectContactId}", projectMembershipHandler.UpdateProjectMembershipRoles)
		mux.HandleFunc("DELETE /projects/{id}/memberships/{projectContactId}", projectMembershipHandler.DeactivateProjectMembership)
		mux.HandleFunc("POST /projects/{id}/memberships/{projectContactId}/resend-invitation", projectMembershipHandler.ResendProjectMembershipInvitation)
		// One action over several memberships (at most 10), each its own write.
		mux.HandleFunc("POST /projects/{id}/memberships/bulk", projectMembershipHandler.BulkProjectMemberships)
	}
	mux.HandleFunc("PATCH /projects/{id}", projectUpdateHandler.UpdateProject)
	mux.HandleFunc("GET /projects/{id}/metadata", projectMetadataHandler.GetProjectMetadata)
	mux.HandleFunc("GET /projects/{id}/cases/stats", projectCaseStatsHandler.GetProjectCaseStats)
	mux.HandleFunc("GET /projects/{id}/stats", projectStatsHandler.GetProjectStats)
	mux.HandleFunc("GET /projects/{id}/conversations/stats", projectStatsHandler.GetProjectConversationStats)
	mux.HandleFunc("GET /projects/{id}/deployments/stats", projectStatsHandler.GetProjectDeploymentStats)
	mux.HandleFunc("GET /projects/{id}/time-cards/stats", projectStatsHandler.GetProjectTimeCardStats)
	mux.HandleFunc("GET /projects/{id}/time-cards/report", projectStatsHandler.GetProjectTimeCardReport)
	mux.HandleFunc("GET /projects/{id}/change-requests/stats", projectStatsHandler.GetProjectChangeRequestStats)
	mux.HandleFunc("POST /deployments", deploymentHandler.CreateDeployment)
	mux.HandleFunc("POST /deployments/search", deploymentHandler.SearchDeployments)
	mux.HandleFunc("PATCH /deployments/{id}", deploymentHandler.PatchDeployment)
	if deploymentAirGapHandler != nil {
		// internalOnly: the flag decides what licence a customer's products get, so
		// only WSO2 staff (or an internal service acting for them) may change it.
		mux.HandleFunc("PUT /deployments/{id}/air-gapped", internalOnly(accessSvc, deploymentAirGapHandler.SetAirGapped))
	}
	mux.HandleFunc("POST /deployed-products", deployedProductHandler.CreateDeployedProduct)
	mux.HandleFunc("POST /deployed-products/search", deployedProductHandler.SearchDeployedProducts)
	mux.HandleFunc("POST /deployed-products/projects/search", deployedProductHandler.SearchProjectsByProductVersion)
	mux.HandleFunc("PATCH /deployed-products/{id}", deployedProductHandler.PatchDeployedProduct)
	mux.HandleFunc("POST /deployed-products/{id}/metrics/search", deployedProductHandler.SearchDeployedProductMetrics)
	mux.HandleFunc("POST /deployed-products/{id}/metrics/usage-counts/search", deployedProductHandler.SearchDeployedProductUsageCounts)

	mux.HandleFunc("POST /instances/search", instanceHandler.SearchInstances)
	mux.HandleFunc("POST /instances/metrics/search", instanceHandler.SearchInstanceMetrics)
	mux.HandleFunc("POST /instances/usages/search", instanceHandler.SearchInstanceUsage)
	mux.HandleFunc("POST /instances/metrics/stats/search", instanceHandler.SearchInstanceMetricsStats)
	mux.HandleFunc("POST /instances/usages/stats/search", instanceHandler.SearchInstanceUsageStats)
	// Telemetry ingestion for product-consumption-tracking, internal callers
	// only: the writes run as the caller with no project scoping of their own,
	// and the secret key is the credential telemetry signatures are verified
	// with. product-consumption-tracking's client id must be in M2M_CLIENT_IDS.
	if instanceIngestionHandler != nil {
		mux.HandleFunc("POST /instances/meta", internalOnly(accessSvc, instanceIngestionHandler.UpsertInstanceMeta))
		mux.HandleFunc("POST /instances/info", internalOnly(accessSvc, instanceIngestionHandler.InsertInstanceInfo))
		mux.HandleFunc("POST /instances/usage-stats", internalOnly(accessSvc, instanceIngestionHandler.InsertUsageStats))
		mux.HandleFunc("POST /instances/daily-usages/batch", internalOnly(accessSvc, instanceIngestionHandler.ImportDailyUsagesBatch))
		mux.HandleFunc("POST /instances/usage-rollups/daily", internalOnly(accessSvc, instanceIngestionHandler.RollupDailyUsage))
		mux.HandleFunc("POST /instances/usage-rollups/monthly", internalOnly(accessSvc, instanceIngestionHandler.RollupMonthlyUsage))
		mux.HandleFunc("GET /instances/unresolved-products", internalOnly(accessSvc, instanceIngestionHandler.ListUnresolvedProducts))
		mux.HandleFunc("GET /instances/daily-usages/imports", internalOnly(accessSvc, instanceIngestionHandler.ListUsageReportImports))
		mux.HandleFunc("GET /projects/{key}/secret-key", internalOnly(accessSvc, instanceIngestionHandler.GetProjectSecretKey))
		mux.HandleFunc("GET /deployments/by-number/{number}/consumption-secret", internalOnly(accessSvc, instanceIngestionHandler.GetDeploymentConsumptionSecret))
	}
}
