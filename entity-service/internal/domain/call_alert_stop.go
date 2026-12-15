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

// CallAlertStopSent is a stop that reached the event bus.
const CallAlertStopSent = "sent"

// CallAlertStopRequest is POST /call-alert-stops' body.
type CallAlertStopRequest struct {
	// TargetType is case, incident, git_issue or mail_alert.
	TargetType string `json:"targetType"`
	// TargetID is the case or incident id, the Git issue as
	// owner/repository#number, or the alert-email rule name.
	TargetID string `json:"targetId"`
	// Reason is why the calls are stopped; required.
	Reason string `json:"reason"`
}

// CallAlertStop is one recorded stop.
type CallAlertStop struct {
	ID          string    `json:"id"`
	TargetType  string    `json:"targetType"`
	TargetID    string    `json:"targetId"`
	Reason      string    `json:"reason"`
	RequestedOn time.Time `json:"requestedOn"`
	// Status is "sent" once csm-notification-service has been told.
	Status string `json:"status"`
}

// CallAlertStopPermission is GET /call-alert-stops/permission's answer.
type CallAlertStopPermission struct {
	CanStop bool `json:"canStop"`
}
