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

// registerIncidentRoutes registers the incident, alert, outage, cloud status,
// problem and incident task routes.
func registerIncidentRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		db                          = d.db
		cfg                         = d.cfg
		accessSvc                   = d.accessSvc
		incidentHandler             = d.incidentHandler
		problemHandler              = d.problemHandler
		incidentAutocloseHandler    = d.incidentAutocloseHandler
		incidentTaskHandler         = d.incidentTaskHandler
		outageNotificationHandler   = d.outageNotificationHandler
		outageCommunicationHandler  = d.outageCommunicationHandler
		outageHandler               = d.outageHandler
		cloudStatusDashboardHandler = d.cloudStatusDashboardHandler
		cloudStatusHandler          = d.cloudStatusHandler
		availabilityHandler         = d.availabilityHandler
	)

	mux.HandleFunc("GET /incidents/{id}", internalOnly(accessSvc, incidentHandler.GetIncident))
	mux.HandleFunc("PATCH /incidents/{id}", internalOnly(accessSvc, incidentHandler.PatchIncident))
	mux.HandleFunc("POST /incidents", internalOnly(accessSvc, incidentHandler.CreateIncident))
	mux.HandleFunc("GET /incidents/create-defaults", internalOnly(accessSvc, incidentHandler.GetIncidentCreateDefaults))
	mux.HandleFunc("POST /incidents/search", internalOnly(accessSvc, incidentHandler.SearchIncidents))
	mux.HandleFunc("POST /incidents/aggregate", internalOnly(accessSvc, incidentHandler.AggregateIncidents))
	mux.HandleFunc("POST /incidents/{id}/activities/search", internalOnly(accessSvc, incidentHandler.SearchIncidentActivities))
	mux.HandleFunc("POST /incidents/{id}/specialist-handoffs", internalOnly(accessSvc, incidentHandler.HandOffIncidentToSpecialist))
	mux.HandleFunc("POST /incidents/autoclose", internalOnly(accessSvc, incidentAutocloseHandler.Autoclose))
	mux.HandleFunc("GET /specialist-handoff-teams", internalOnly(accessSvc, incidentHandler.ListSpecialistHandoffTeams))

	// SRE alerts the alert consumer stored (Operations > Alerts, migrations 0306 and 0308): Postgres
	// only, read-only, and internal only twice over: internalOnly on the route and alert's own RLS.
	// /sre-alerts, because /alerts/{id} is ServiceNow's incident alert.
	if db != nil {
		sreAlertHandler := handler.NewSreAlertHandler(service.NewSreAlertService(repository.NewSreAlertRepository(repository.NewScoped(db)),
			service.WithDeploymentPanel(cfg.AlertSmartGroupWindow, cfg.IncidentDefaultServiceID)))
		mux.HandleFunc("POST /sre-alerts/search", internalOnly(accessSvc, sreAlertHandler.SearchSreAlerts))
		mux.HandleFunc("GET /sre-alerts/facets", internalOnly(accessSvc, sreAlertHandler.GetSreAlertFacets))
		mux.HandleFunc("GET /sre-alerts/{id}", internalOnly(accessSvc, sreAlertHandler.GetSreAlert))
		mux.HandleFunc("GET /incidents/{id}/deployment-alerts", internalOnly(accessSvc, sreAlertHandler.GetIncidentDeploymentAlerts))
		// Smart incidents (migration 0323): read only, under the caller's identity, so their RLS applies too.
		smartIncidentHandler := handler.NewSmartIncidentHandler(service.NewSmartIncidentReadService(
			repository.NewSmartIncidentReader(repository.NewScoped(db))))
		mux.HandleFunc("GET /incidents/{id}/smart-incident", internalOnly(accessSvc, smartIncidentHandler.GetIncidentSmartIncident))
	}

	// Postgres-backed, and deliberately separate from outageHandler above:
	// that one is the outage entity API, this is only the internal-stakeholder
	// notification sweep.
	if outageNotificationHandler != nil {
		mux.HandleFunc("POST /outage-notifications/sweep", outageNotificationHandler.SweepOutageNotifications)
		mux.HandleFunc("GET /outages/{id}/notification-state", outageNotificationHandler.GetOutageNotificationState)
	}

	// The SECOND outage notifier, and a different flow from the one above.
	// That is the internal-STAKEHOLDER notice; this is the SRE-facing
	// declaration/resolution pair (ServiceNow's `Outage Communication`).
	// They share the outage table and nothing else -- different audience,
	// different content, different idempotency mechanism.
	//
	// Keyed on the outage NUMBER rather than its id, because the
	// communication log has never carried anything else: ServiceNow's own
	// table has a reference column that is empty on all 336 rows.
	if outageCommunicationHandler != nil {
		mux.HandleFunc("POST /outage-communications/sweep", outageCommunicationHandler.SweepOutageCommunications)
		mux.HandleFunc("GET /outages/{number}/communication-log", outageCommunicationHandler.GetOutageCommunicationLog)
	}

	if outageHandler != nil {
		mux.HandleFunc("POST /outages", outageHandler.CreateOutage)
		mux.HandleFunc("POST /outages/search", outageHandler.SearchOutages)
		mux.HandleFunc("GET /outages/metadata", outageHandler.GetOutageMetadata)
		mux.HandleFunc("GET /outages/{id}", outageHandler.GetOutage)
		mux.HandleFunc("PATCH /outages/{id}", outageHandler.PatchOutage)
		mux.HandleFunc("POST /outages/{id}/communications", outageHandler.AddOutageCommunication)
		mux.HandleFunc("POST /outages/{id}/communications/search", outageHandler.SearchOutageCommunications)
	}

	// Cloud status webhooks: service-to-service, called by csm-scheduled-tasks.
	if cloudStatusDashboardHandler != nil {
		mux.HandleFunc("GET /cloud-status/monitors", cloudStatusDashboardHandler.Monitors)
		mux.HandleFunc("GET /cloud-status/incidents", cloudStatusDashboardHandler.Incidents)
		mux.HandleFunc("GET /cloud-status/availabilities", cloudStatusDashboardHandler.Availabilities)
		mux.HandleFunc("GET /cloud-status/availability-history", cloudStatusDashboardHandler.AvailabilityHistory)
		mux.HandleFunc("GET /cloud-status/incidents/{id}", cloudStatusDashboardHandler.IncidentDetail)
	}
	if availabilityHandler != nil {
		// Internal, and it WRITES: every other /cloud-status route is a read
		// the dashboard makes, this one recomputes and replaces rows.
		// internalOnly: auth.Middleware only validates a token, so without
		// this a customer's user token could trigger the recompute.
		mux.HandleFunc("POST /internal/availability/sweep", internalOnly(accessSvc, availabilityHandler.Sweep))
	}
	if cloudStatusHandler != nil {
		mux.HandleFunc("POST /internal/cloud-status/sweep", cloudStatusHandler.Sweep)
		mux.HandleFunc("GET /internal/cloud-status/pending", cloudStatusHandler.Pending)
		mux.HandleFunc("POST /internal/cloud-status/{id}/delivery", cloudStatusHandler.RecordDelivery)
		mux.HandleFunc("POST /internal/cloud-status/{id}/claim", cloudStatusHandler.Claim)
	}

	mux.HandleFunc("POST /problems", internalOnly(accessSvc, problemHandler.CreateProblem))
	mux.HandleFunc("POST /problems/search", internalOnly(accessSvc, problemHandler.SearchProblems))
	mux.HandleFunc("POST /problems/aggregate", internalOnly(accessSvc, problemHandler.AggregateProblems))
	mux.HandleFunc("GET /problems/{id}", internalOnly(accessSvc, problemHandler.GetProblem))
	mux.HandleFunc("PATCH /problems/{id}", internalOnly(accessSvc, problemHandler.PatchProblem))

	mux.HandleFunc("POST /incident-tasks/search", internalOnly(accessSvc, incidentTaskHandler.SearchIncidentTasks))
	mux.HandleFunc("POST /incident-tasks/aggregate", internalOnly(accessSvc, incidentTaskHandler.AggregateIncidentTasks))
	mux.HandleFunc("GET /incident-tasks/{id}", internalOnly(accessSvc, incidentTaskHandler.GetIncidentTask))
	mux.HandleFunc("PATCH /incident-tasks/{id}", internalOnly(accessSvc, incidentTaskHandler.PatchIncidentTask))
}
