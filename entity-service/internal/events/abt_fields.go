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

package events

import "sync/atomic"

// abtFieldsOn sends the ABT case alert fields on case.created,
// case.status_changed, case.severity_changed and case.escalated. Off (the zero
// value) unless cmd/api/main.go turns it on from CASE_EVENTS_ABT_FIELDS_ENABLED
// ("true"), so anything that publishes without that wiring sends the payloads
// as they were before ABT case alerts.
//
// csm-notification-service decodes these events strictly: a build from before
// ABT case alerts dead-letters them, emails included. With the fields off,
// entity-service may deploy before it, or it may be rolled back alone; ABT
// cards wait until the fields are on.
var abtFieldsOn atomic.Bool

// SetABTFields turns the ABT case alert fields on or off (see abtFieldsOn).
func SetABTFields(enabled bool) { abtFieldsOn.Store(enabled) }

// ABTFieldsEnabled reports whether the ABT case alert fields are sent.
func ABTFieldsEnabled() bool { return abtFieldsOn.Load() }

// ABTGated is p as published: without the ABT case alert fields when they
// are off.
func (p StatusChangedPayload) ABTGated() StatusChangedPayload {
	if !ABTFieldsEnabled() {
		p.Team, p.Severity, p.CaseType, p.Product, p.ProjectName = "", "", "", "", ""
		p.ABTTeam, p.NoABT = "", false
	}
	return p
}

// ABTGated is p as published: without the ABT case alert fields when they
// are off. Team and Product were sent before ABT case alerts and stay.
func (p SeverityChangedPayload) ABTGated() SeverityChangedPayload {
	if !ABTFieldsEnabled() {
		p.ProjectName, p.CaseType = "", ""
		p.ABTTeam, p.NoABT = "", false
	}
	return p
}

// ABTGated is p as published: without the ABT case alert fields when they
// are off.
func (p CaseEscalatedPayload) ABTGated() CaseEscalatedPayload {
	if !ABTFieldsEnabled() {
		p.Team, p.ProjectName, p.WSO2CaseID, p.ProductName, p.CaseType = "", "", "", "", ""
		p.ABTTeam, p.NoABT = "", false
	}
	return p
}

// ABTGated is p as published: without ABTTeam and NoABT when the ABT case
// alert fields are off. Every other field was sent before ABT case alerts.
func (p CaseCreatedPayload) ABTGated() CaseCreatedPayload {
	if !ABTFieldsEnabled() {
		p.ABTTeam, p.NoABT = "", false
	}
	return p
}
