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

// AlertView is the full detail representation returned by GET /alerts/{id}.
type AlertView struct {
	ID          *string `json:"id"`
	Number      *string `json:"number"`
	Environment *string `json:"environment"`
	MetricName  *string `json:"metricName"`
	Source      *string `json:"source"`
	Category    *string `json:"category"`
	Severity    *string `json:"severity"`
	// Description is an opaque, free-form string and is passed through unparsed.
	Description *string `json:"description"`
	// IncidentID/ServiceID reference the linked incident/service, if any.
	IncidentID *string `json:"incidentId"`
	ServiceID  *string `json:"serviceId"`
	CreatedOn  string  `json:"createdOn"`
}

// SmartAlertView is the full detail representation returned by GET /smart-alerts/{id}.
type SmartAlertView struct {
	ID               *string `json:"id"`
	AlertID          *string `json:"alertId"`
	SourceAlertID    *string `json:"sourceAlertId"`
	AlertStatus      *string `json:"alertStatus"`
	WindowStatus     *string `json:"windowStatus"`
	Severity         *string `json:"severity"`
	Urgency          *string `json:"urgency"`
	Impact           *string `json:"impact"`
	Category         *string `json:"category"`
	Source           *string `json:"source"`
	Environment      *string `json:"environment"`
	ResourceName     *string `json:"resourceName"`
	ShortDescription *string `json:"shortDescription"`
	// Details is an opaque, free-form string and is passed through unparsed.
	Details    *string `json:"details"`
	MonitorURL *string `json:"monitorUrl"`
	FiredAt    *string `json:"firedAt"`
	ReceivedAt *string `json:"receivedAt"`
	FireCount  *int    `json:"fireCount"`
	// IncidentID references the linked incident, if any.
	IncidentID *string `json:"incidentId"`
}
