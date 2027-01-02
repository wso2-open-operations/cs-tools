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

// registerIncidentRoutes registers the incident, outage, cloud status, problem
// and incident task routes.
func registerIncidentRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		accessSvc                   = d.accessSvc
		incidentHandler             = d.incidentHandler
		problemHandler              = d.problemHandler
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
	mux.HandleFunc("GET /specialist-handoff-teams", internalOnly(accessSvc, incidentHandler.ListSpecialistHandoffTeams))

	// Postgres-backed, and deliberately separate from outageHandler above:
	// that one is the outage entity API, this is only the internal-stakeholder
	// notification sweep.
	if outageNotificationHandler != nil {
		mux.HandleFunc("POST /outage-notifications/sweep", outageNotificationHandler.SweepOutageNotifications)
		mux.HandleFunc("GET /outages/{id}/notification-state", outageNotificationHandler.GetOutageNotificationState)
	}

	// The SECOND outage notifier, and a different flow from the one above.
	// That is the internal-STAKEHOLDER notice; this is the SRE-facing
	// declaration/resolution pair.
	// They share the outage table and nothing else -- different audience,
	// different content, different idempotency mechanism.
	//
	// Keyed on the outage NUMBER rather than its id, because the
	// communication log has never carried anything else: its source
	// table has a reference column that is empty on all 336 rows.
	if outageCommunicationHandler != nil {
		mux.HandleFunc("POST /outage-communications/sweep", outageCommunicationHandler.SweepOutageCommunications)
		mux.HandleFunc("GET /outages/{number}/communication-log", outageCommunicationHandler.GetOutageCommunicationLog)
	}

	// Same guard as the incident and problem routes. Called by the internal
	// portal backend and the integration service.
	if outageHandler != nil {
		mux.HandleFunc("POST /outages", internalOnly(accessSvc, outageHandler.CreateOutage))
		mux.HandleFunc("POST /outages/search", internalOnly(accessSvc, outageHandler.SearchOutages))
		mux.HandleFunc("GET /outages/metadata", internalOnly(accessSvc, outageHandler.GetOutageMetadata))
		mux.HandleFunc("GET /outages/{id}", internalOnly(accessSvc, outageHandler.GetOutage))
		mux.HandleFunc("PATCH /outages/{id}", internalOnly(accessSvc, outageHandler.PatchOutage))
		mux.HandleFunc("POST /outages/{id}/communications", internalOnly(accessSvc, outageHandler.AddOutageCommunication))
		mux.HandleFunc("POST /outages/{id}/communications/search", internalOnly(accessSvc, outageHandler.SearchOutageCommunications))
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
		// Called by the scheduled tasks and the notification service, each with
		// a service credential.
		mux.HandleFunc("POST /internal/cloud-status/sweep", serviceOnly(accessSvc, cloudStatusHandler.Sweep))
		mux.HandleFunc("GET /internal/cloud-status/pending", serviceOnly(accessSvc, cloudStatusHandler.Pending))
		mux.HandleFunc("POST /internal/cloud-status/{id}/delivery", serviceOnly(accessSvc, cloudStatusHandler.RecordDelivery))
		mux.HandleFunc("POST /internal/cloud-status/{id}/claim", serviceOnly(accessSvc, cloudStatusHandler.Claim))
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
