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

// registerChangeRequestRoutes registers the change request routes.
func registerChangeRequestRoutes(route routeFunc, changeRequestHandler *handler.ChangeRequestHandler) {
	route("POST /change-requests", handler.PermWrite, changeRequestHandler.CreateChangeRequest)
	route("GET /change-requests/{id}", handler.PermViewOperations, changeRequestHandler.GetChangeRequest)
	route("GET /change-requests/{id}/approvals", handler.PermViewOperations, changeRequestHandler.GetChangeRequestApprovals)
	route("POST /change-requests/{id}/approvals/decision", handler.PermWrite, changeRequestHandler.DecideChangeRequestApproval)
	route("PATCH /change-requests/{id}", handler.PermWrite, changeRequestHandler.PatchChangeRequest)
	route("POST /change-requests/search", handler.PermViewOperations, changeRequestHandler.SearchChangeRequests)
	route("POST /change-requests/aggregate", handler.PermViewOperations, changeRequestHandler.AggregateChangeRequests)
	route("POST /change-requests/link-options", handler.PermViewOperations, changeRequestHandler.GetChangeRequestLinkOptions)
	route("POST /change-requests/{id}/comments", handler.PermWrite, changeRequestHandler.CreateChangeRequestComment)
	route("POST /change-requests/{id}/comments/search", handler.PermViewOperations, changeRequestHandler.SearchChangeRequestComments)
}

// registerServiceCatalogRoutes registers the service, service offering,
// configuration item and catalog lookups.
func registerServiceCatalogRoutes(
	route routeFunc,
	itServiceHandler *handler.ITServiceHandler,
	serviceOfferingHandler *handler.ServiceOfferingHandler,
	configurationItemHandler *handler.ConfigurationItemHandler,
	catalogHandler *handler.CatalogHandler,
) {
	route("POST /services/search", handler.PermView, itServiceHandler.SearchITServices)
	route("POST /service-offerings/search", handler.PermView, serviceOfferingHandler.SearchServiceOfferings)
	route("POST /configuration-items/search", handler.PermView, configurationItemHandler.SearchConfigurationItems)
	route("POST /catalogs/search", handler.PermView, catalogHandler.SearchCatalogs)
	route("GET /catalogs/{catalogId}/items/{catalogItemId}/variables", handler.PermView, catalogHandler.GetCatalogItemVariables)
}

// registerRunbookRoutes registers the runbook routes.
func registerRunbookRoutes(route routeFunc, runbookHandler *handler.RunbookHandler) {
	// Operations > Runbooks: the alert-name to runbook catalog new incidents are matched against.
	route("GET /runbooks", handler.PermViewOperations, runbookHandler.ListRunbooks)
	route("POST /runbooks", handler.PermWrite, runbookHandler.CreateRunbook)
	route("POST /runbooks/import", handler.PermWrite, runbookHandler.ImportRunbooks)
	route("PUT /runbooks/{id}", handler.PermWrite, runbookHandler.UpdateRunbook)
	route("DELETE /runbooks/{id}", handler.PermWrite, runbookHandler.DeleteRunbook)
}

// registerIncidentRoutes registers the incident and incident task routes.
func registerIncidentRoutes(
	route routeFunc,
	incidentHandler *handler.IncidentHandler,
	incidentTaskHandler *handler.IncidentTaskHandler,
) {
	route("POST /incidents/search", handler.PermViewIncidents, incidentHandler.SearchIncidents)
	route("POST /incidents/aggregate", handler.PermViewIncidents, incidentHandler.AggregateIncidents)
	route("POST /incidents", handler.PermWrite, incidentHandler.CreateIncident)
	route("GET /incidents/create-defaults", handler.PermViewIncidents, incidentHandler.GetIncidentCreateDefaults)
	route("GET /incidents/{id}", handler.PermViewIncidents, incidentHandler.GetIncident)
	route("PATCH /incidents/{id}", handler.PermAssignIncident, incidentHandler.PatchIncident)
	route("POST /incidents/{id}/comments", handler.PermCreateIncidentComment, incidentHandler.CreateIncidentComment)
	route("POST /incidents/{id}/comments/search", handler.PermViewIncidents, incidentHandler.SearchIncidentComments)
	route("POST /incidents/{id}/activities/search", handler.PermViewIncidents, incidentHandler.SearchIncidentActivities)
	route("POST /incidents/{id}/specialist-handoffs", handler.PermWrite, incidentHandler.HandOffIncidentToSpecialist)
	route("GET /specialist-handoff-teams", handler.PermViewOperations, incidentHandler.ListSpecialistHandoffTeams)
	route("GET /incident-tasks/{id}", handler.PermViewOperations, incidentTaskHandler.GetIncidentTask)
	route("PATCH /incident-tasks/{id}", handler.PermWrite, incidentTaskHandler.PatchIncidentTask)
	route("POST /incident-tasks/search", handler.PermViewOperations, incidentTaskHandler.SearchIncidentTasks)
	route("POST /incident-tasks/aggregate", handler.PermViewOperations, incidentTaskHandler.AggregateIncidentTasks)
}

// registerAlertRoutes registers the alert reads and the chat alert route.
func registerAlertRoutes(
	route routeFunc,
	alertHandler *handler.AlertHandler,
	notificationHandler *handler.NotificationHandler,
) {
	route("GET /alerts/{id}", handler.PermViewOperations, alertHandler.GetAlert)
	route("GET /smart-alerts/{id}", handler.PermViewOperations, alertHandler.GetSmartAlert)
	// Called manually today; not yet wired into real incident/case creation.
	route("POST /notifications/google-chat/alerts", handler.PermWrite, notificationHandler.PostGoogleChatAlert)
}

// registerProblemRoutes registers the problem routes.
func registerProblemRoutes(route routeFunc, problemHandler *handler.ProblemHandler) {
	route("POST /problems", handler.PermWrite, problemHandler.CreateProblem)
	route("GET /problems/{id}", handler.PermViewOperations, problemHandler.GetProblem)
	route("PATCH /problems/{id}", handler.PermWrite, problemHandler.PatchProblem)
	route("POST /problems/search", handler.PermViewOperations, problemHandler.SearchProblems)
	route("POST /problems/aggregate", handler.PermViewOperations, problemHandler.AggregateProblems)
}

// registerOutageRoutes registers the outage routes.
func registerOutageRoutes(route routeFunc, outageHandler *handler.OutageHandler) {
	route("POST /outages", handler.PermWrite, outageHandler.CreateOutage)
	route("POST /outages/search", handler.PermViewOperations, outageHandler.SearchOutages)
	// Registered before the {id} wildcard purely for readability — net/http's
	// ServeMux resolves by specificity, not registration order, so this
	// literal path wins over the wildcard regardless.
	route("GET /outages/metadata", handler.PermViewOperations, outageHandler.GetOutageMetadata)
	route("GET /outages/{id}", handler.PermViewOperations, outageHandler.GetOutage)
	route("PATCH /outages/{id}", handler.PermWrite, outageHandler.PatchOutage)
	route("POST /outages/{id}/communications", handler.PermWrite, outageHandler.AddOutageCommunication)
	route("POST /outages/{id}/communications/search", handler.PermViewOperations, outageHandler.SearchOutageCommunications)
}
