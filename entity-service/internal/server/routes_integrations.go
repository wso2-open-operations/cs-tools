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
)

// registerIntegrationRoutes registers the health check and the endpoints other
// systems and internal jobs call: the sales-system event ingest, customer
// engagement allocations, onboarding steps, event publish failures, the GitHub
// webhook, scheduled task runs and alert-incident mappings.
func registerIntegrationRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		accessSvc                           = d.accessSvc
		eventPublishFailureHandler          = d.eventPublishFailureHandler
		githubDeliveryHandler               = d.githubDeliveryHandler
		githubServiceRequestHandler         = d.githubServiceRequestHandler
		scheduledTaskRunHandler             = d.scheduledTaskRunHandler
		alertIncidentMappingHandler         = d.alertIncidentMappingHandler
		engagementAllocationViewHandler     = d.engagementAllocationViewHandler
		salesforceEventHandler              = d.salesforceEventHandler
		salesforcePartnerHandler            = d.salesforcePartnerHandler
		salesforceResyncHandler             = d.salesforceResyncHandler
		salesforceAccountRefreshHandler     = d.salesforceAccountRefreshHandler
		acpReopenCheckHandler               = d.acpReopenCheckHandler
		onboardingStepHandler               = d.onboardingStepHandler
		customerEngagementAllocationHandler = d.customerEngagementAllocationHandler
	)

	mux.HandleFunc("GET /health", handler.HealthCheck)

	if salesforceEventHandler != nil {
		mux.HandleFunc("POST /salesforce/events", salesforceEventHandler.HandleEvent)
	}
	if acpReopenCheckHandler != nil {
		// The daily ACP reopen check, called by csm-scheduled-tasks: any
		// internal service credential (a client in M2M_CLIENT_IDS), as for
		// the team schedule reminders. A user token, internal or not, is
		// refused: the check writes to every ACP-suspended project and
		// queues emails.
		mux.HandleFunc("POST /acp/reopen-check", serviceOnly(accessSvc, acpReopenCheckHandler.Check))
	}
	if salesforcePartnerHandler != nil {
		mux.HandleFunc("POST /salesforce/accounts/{sfId}/refresh-partners", salesforcePartnerHandler.RefreshPartners)
	}
	if salesforceResyncHandler != nil {
		mux.HandleFunc("POST /salesforce/resync/preview", salesforceResyncHandler.Preview)
		mux.HandleFunc("POST /salesforce/resync/apply", salesforceResyncHandler.Apply)
	}
	if salesforceAccountRefreshHandler != nil {
		mux.HandleFunc("POST /salesforce/accounts/{sfId}/refresh", salesforceAccountRefreshHandler.Refresh)
	}
	if customerEngagementAllocationHandler != nil {
		mux.HandleFunc("POST /customer-engagements/allocation-events", customerEngagementAllocationHandler.ProcessAllocationEvent)
	}
	if engagementAllocationViewHandler != nil {
		mux.HandleFunc("POST /customer-engagements/allocations/search", engagementAllocationViewHandler.SearchAllocations)
		mux.HandleFunc("GET /customer-engagements/allocations/{id}", engagementAllocationViewHandler.GetAllocation)
		mux.HandleFunc("GET /customer-engagements/allocations/{id}/updates", engagementAllocationViewHandler.ListAllocationUpdates)
		mux.HandleFunc("POST /customer-engagements/allocations/{id}/updates", engagementAllocationViewHandler.CreateAllocationUpdate)
	}
	if onboardingStepHandler != nil {
		mux.HandleFunc("PUT /onboarding-steps/{membershipSfId}/{step}", onboardingStepHandler.UpsertOnboardingStep)
		mux.HandleFunc("GET /onboarding-steps/{membershipSfId}", onboardingStepHandler.GetOnboardingSteps)
		mux.HandleFunc("POST /onboarding-steps/search", onboardingStepHandler.SearchOnboardingSteps)
	}

	// event_publish_failures, sla_clocks, scheduled_task_run and
	// alert_incident_mapping are Postgres-backed and registered only when a pool
	// exists (production always has one; tests may pass nil). With no database
	// they 404 rather than panicking on a nil pool.
	if eventPublishFailureHandler != nil {
		mux.HandleFunc("POST /event-publish-failures", eventPublishFailureHandler.CreateEventPublishFailure)
		mux.HandleFunc("POST /event-publish-failures/search", eventPublishFailureHandler.SearchEventPublishFailures)
		mux.HandleFunc("POST /event-publish-failures/{id}/resolve", eventPublishFailureHandler.ResolveEventPublishFailure)
	}

	if githubDeliveryHandler != nil {
		mux.HandleFunc("POST /github/deliveries", githubDeliveryHandler.Handle)
	}
	if githubServiceRequestHandler != nil {
		mux.HandleFunc("POST /github/service-requests", githubServiceRequestHandler.Create)
		mux.HandleFunc("PUT /github/service-requests/{owner}/{repository}/{issueNumber}/severity", githubServiceRequestHandler.SetSeverity)
	}

	if scheduledTaskRunHandler != nil {
		mux.HandleFunc("POST /scheduled-tasks/attempts", scheduledTaskRunHandler.AttemptScheduledTaskRun)
		mux.HandleFunc("PATCH /scheduled-tasks/attempts/{id}", scheduledTaskRunHandler.UpdateScheduledTaskRunAttempt)
		mux.HandleFunc("GET /scheduled-tasks/attempts", scheduledTaskRunHandler.ListScheduledTaskRuns)
		mux.HandleFunc("DELETE /scheduled-tasks/attempts", scheduledTaskRunHandler.DeleteScheduledTaskRuns)
	}
	if alertIncidentMappingHandler != nil {
		mux.HandleFunc("POST /alert-incident-mappings", alertIncidentMappingHandler.CreateAlertIncidentMapping)
		mux.HandleFunc("POST /alert-incident-mappings/lookup", alertIncidentMappingHandler.LookupAlertIncidentMappings)
	}
}
