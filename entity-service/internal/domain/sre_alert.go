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

import "time"

// SreAlertTier is the tier the portal shows: priority for an alert from a priority queue (the pipeline's high), standard for one from a standard queue (its default).
type SreAlertTier string

const (
	SreAlertTierPriority SreAlertTier = "priority"
	SreAlertTierStandard SreAlertTier = "standard"
)

// SreAlertIncidentFilter narrows a search to alerts with or without an incident.
type SreAlertIncidentFilter string

const (
	SreAlertIncidentAll      SreAlertIncidentFilter = "all"
	SreAlertIncidentLinked   SreAlertIncidentFilter = "linked"
	SreAlertIncidentUnlinked SreAlertIncidentFilter = "unlinked"
)

// SreAlertSearchFilters narrows POST /sre-alerts/search; every list is any-of and an empty one matches all.
type SreAlertSearchFilters struct {
	SearchQuery  string                 `json:"searchQuery,omitempty"`
	Environments []string               `json:"environments,omitempty"`
	Services     []string               `json:"services,omitempty"`
	Severities   []string               `json:"severities,omitempty"`
	Sources      []string               `json:"sources,omitempty"`
	Tiers        []SreAlertTier         `json:"tiers,omitempty"`
	Incident     SreAlertIncidentFilter `json:"incident,omitempty"`
	// IncidentID narrows to the alerts of one incident, for the incident page's Alerts tab.
	IncidentID string `json:"incidentId,omitempty"`
	// ReceivedFrom is inclusive and ReceivedTo exclusive.
	ReceivedFrom *time.Time `json:"receivedFrom,omitempty"`
	ReceivedTo   *time.Time `json:"receivedTo,omitempty"`
}

// SreAlertSortFields are the fields a search can be sorted by.
var SreAlertSortFields = []string{"receivedOn", "number", "severity", "environment", "service"}

// SreAlertSort orders a search; Field is one of SreAlertSortFields, Order asc or desc.
type SreAlertSort struct {
	Field string `json:"field"`
	Order string `json:"order"`
}

// SearchSreAlertsRequest is the body of POST /sre-alerts/search.
type SearchSreAlertsRequest struct {
	Filters    SreAlertSearchFilters `json:"filters"`
	SortBy     *SreAlertSort         `json:"sortBy,omitempty"`
	Pagination *Pagination           `json:"pagination,omitempty"`
}

// SreAlertIncidentRef is the incident an alert belongs to (alert.incident_id), with what a reader needs to recognise it; Priority is null when the incident has none.
type SreAlertIncidentRef struct {
	ID       string     `json:"id"`
	Number   string     `json:"number"`
	Subject  string     `json:"subject"`
	State    string     `json:"state"`
	Priority *string    `json:"priority"`
	Impact   string     `json:"impact"`
	Urgency  string     `json:"urgency"`
	OpenedOn *time.Time `json:"openedOn"`
}

// SreAlertListItem is one alert in a search result: its UUID (id), its ALT number and the fields a list shows; Severity and Category are null when the source sent none.
type SreAlertListItem struct {
	ID          string               `json:"id"`
	Number      string               `json:"number"`
	Source      string               `json:"source"`
	Service     string               `json:"service"`
	Environment string               `json:"environment"`
	MetricName  string               `json:"metricName"`
	Severity    *string              `json:"severity"`
	Category    *string              `json:"category"`
	Tier        SreAlertTier         `json:"tier"`
	ReceivedOn  time.Time            `json:"receivedOn"`
	CreatedOn   time.Time            `json:"createdOn"`
	Incident    *SreAlertIncidentRef `json:"incident"`
}

// SearchSreAlertsResponse is a page of alerts with the total that match.
type SearchSreAlertsResponse struct {
	Alerts []SreAlertListItem `json:"alerts"`
	Total  int                `json:"total"`
	Offset int                `json:"offset"`
	Limit  int                `json:"limit"`
}

// SreAlertDefaultedField is a field the alert's payload did not carry and the default its source's transform used instead.
type SreAlertDefaultedField struct {
	// Field is the canonical field name: service, metric_name, severity, category or environment.
	Field string `json:"field"`
	Value string `json:"value"`
}

// SreAlertDetail is one alert with every stored field.
type SreAlertDetail struct {
	SreAlertListItem
	// AlertIdentifier is the source's own id for the alert (alert.alert_identifier), shared by its repeats; nil when the
	// source sent none.
	AlertIdentifier *string `json:"alertIdentifier"`
	// DeliveryID is the key its message was stored under: the gateway's id for the request, else <queue>/<message id>;
	// nil for an alert stored before the pipeline kept one.
	DeliveryID *string `json:"deliveryId"`
	// DefaultedFields lists the fields filled with a default, in the order the transform filled them; empty when the payload carried them all.
	DefaultedFields []SreAlertDefaultedField `json:"defaultedFields"`
	// RawBody is the source's request body as text, kept on every alert of a message; nil when no body was stored.
	RawBody *string `json:"rawBody"`
}

// SreAlertFacets are the values the alert filters offer, from recent alerts.
type SreAlertFacets struct {
	Environments []string `json:"environments"`
	Services     []string `json:"services"`
	Severities   []string `json:"severities"`
	Sources      []string `json:"sources"`
}

// DeploymentAlertsStatus says why the incident's deployment panel lists alerts or not.
type DeploymentAlertsStatus string

const (
	// DeploymentAlertsListed: the incident's first alert names a deployment; Alerts holds the others in the window (maybe none).
	DeploymentAlertsListed DeploymentAlertsStatus = "listed"
	// DeploymentAlertsNoAlerts: no alert is linked to the incident.
	DeploymentAlertsNoAlerts DeploymentAlertsStatus = "no_alerts"
	// DeploymentAlertsNoDeployment: the incident's first alert has a blank service or environment, so it names no deployment.
	DeploymentAlertsNoDeployment DeploymentAlertsStatus = "no_deployment"
	// DeploymentAlertsDefaultService: the incident is on the default service (CSM did not know the alert's service), so its
	// service name is not one to group by.
	DeploymentAlertsDefaultService DeploymentAlertsStatus = "default_service"
)

// DeploymentAlertsQuery asks for the alerts of an incident's deployment: the service and environment of its first alert
// (case and surrounding spaces ignored), received within Window either side of that alert. The incident's own alerts are
// left out. DefaultServiceID is INCIDENT_DEFAULT_SERVICE_ID ("" when unset).
type DeploymentAlertsQuery struct {
	IncidentID       string
	Window           time.Duration
	DefaultServiceID string
	Limit            int
}

// IncidentDeploymentAlerts is GET /incidents/{id}/deployment-alerts: other alerts from the same deployment around the
// incident's first alert, oldest first. Service and Environment are the deployment key (lower case, trimmed); they and the
// window are empty unless Status is listed. Total counts every match; Alerts holds at most the query's limit.
type IncidentDeploymentAlerts struct {
	Status      DeploymentAlertsStatus `json:"status"`
	Service     string                 `json:"service"`
	Environment string                 `json:"environment"`
	WindowStart *time.Time             `json:"windowStart"`
	WindowEnd   *time.Time             `json:"windowEnd"`
	Alerts      []SreAlertListItem     `json:"alerts"`
	Total       int                    `json:"total"`
}
