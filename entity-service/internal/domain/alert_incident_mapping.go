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

// AlertIncidentMappingView is the durable record of one monitoring alert
// that was grouped onto a CSM incident — e.g. a firing event and a later
// resolved event for the same underlying condition both map onto the same
// incident rather than each creating its own. Like SLAClock and
// ScheduledTaskRun, this is CSM-native data with no ServiceNow equivalent
// and is always backed by Postgres.
//
// Source/UniqueIdentifier together identify the correlation key a caller
// uses to find prior alerts for the same underlying condition (see
// LookupAlertIncidentMappingsRequest); which sources exist and how they
// derive UniqueIdentifier is a policy decision made entirely by whatever
// ingests the alert, not something this service tracks.
type AlertIncidentMappingView struct {
	ID          string `json:"id"`
	AlertNumber string `json:"alertNumber"`
	Source      string `json:"source"`
	// UniqueIdentifier is the correlation key within Source used to group
	// related alerts (e.g. the monitoring system's own alert group/fingerprint
	// id) — optional, since not every source can supply one.
	UniqueIdentifier *string `json:"uniqueIdentifier,omitempty"`
	Service          *string `json:"service,omitempty"`
	MetricName       *string `json:"metricName,omitempty"`
	AlertStatus      string  `json:"alertStatus"`
	IncidentID       string  `json:"incidentId"`
	IncidentNumber   *string `json:"incidentNumber,omitempty"`
	CreatedOn        string  `json:"createdOn"`
}

// CreateAlertIncidentMappingRequest is the request body for
// POST /alert-incident-mappings.
type CreateAlertIncidentMappingRequest struct {
	AlertNumber      string  `json:"alertNumber"`
	Source           string  `json:"source"`
	UniqueIdentifier *string `json:"uniqueIdentifier,omitempty"`
	Service          *string `json:"service,omitempty"`
	MetricName       *string `json:"metricName,omitempty"`
	AlertStatus      string  `json:"alertStatus"`
	IncidentID       string  `json:"incidentId"`
	IncidentNumber   *string `json:"incidentNumber,omitempty"`
}

// LookupAlertIncidentMappingsRequest is the request body for
// POST /alert-incident-mappings/lookup — finds every alert already grouped
// onto an incident for the same (Source, UniqueIdentifier) correlation key.
type LookupAlertIncidentMappingsRequest struct {
	Source           string `json:"source"`
	UniqueIdentifier string `json:"uniqueIdentifier"`
}

// LookupAlertIncidentMappingsResponse is the response body for
// POST /alert-incident-mappings/lookup. Mappings is most-recent-first
// (ORDER BY created_on DESC) and empty (never null) when nothing matches —
// absence is a valid result for a lookup, not a 404.
type LookupAlertIncidentMappingsResponse struct {
	Mappings []AlertIncidentMappingView `json:"mappings"`
}
