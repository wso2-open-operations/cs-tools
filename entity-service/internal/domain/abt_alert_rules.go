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

// ABTAlertTeam is a CRE ABT, as an ABT case alert space refers to it.
type ABTAlertTeam struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// ABTAlertKinds are the alerts a space may take, in the order they are shown.
// Case alerts (case_*) take severities; SLA alerts (*_sla) take SLA levels.
var ABTAlertKinds = []string{
	"case_new", "case_wow", "case_severity_changed", "case_sla",
	"security_report_new", "security_report_wow", "security_report_sla", "escalation",
}

// An SLA alert posts at up to ABTAlertMaxSLALevels checkpoints, in percent
// of a clock: multiples of ABTAlertSLALevelStep from ABTAlertSLALevelMin to
// ABTAlertSLALevelMax (migration 0344).
const (
	ABTAlertSLALevelMin  = 10
	ABTAlertSLALevelMax  = 100
	ABTAlertSLALevelStep = 5
	ABTAlertMaxSLALevels = 3
)

// ABTAlertOption is one alert a space takes. Severities (empty is every
// severity) apply to case alerts only; SLALevels (one to three checkpoints)
// to SLA alerts.
type ABTAlertOption struct {
	Kind       string   `json:"kind"`
	Severities []string `json:"severities"`
	SLALevels  []int    `json:"slaLevels"`
}

// ABTAlertRule is an ABT case alert space as people see it. Team is nil for
// every ABT and for a no-ABT space (NoABT, cases whose account has no ABT).
// The webhook URL is write-only, so only its hint is returned.
type ABTAlertRule struct {
	ID             string           `json:"id"`
	Team           *ABTAlertTeam    `json:"team"`
	NoABT          bool             `json:"noAbt"`
	Options        []ABTAlertOption `json:"options"`
	HasWebhook     bool             `json:"hasWebhook"`
	WebhookHint    string           `json:"webhookHint,omitempty"`
	WebhookSetAt   *time.Time       `json:"webhookSetAt,omitempty"`
	WebhookSetBy   string           `json:"webhookSetBy,omitempty"`
	LastTestAt     *time.Time       `json:"lastTestAt,omitempty"`
	LastTestStatus string           `json:"lastTestStatus,omitempty"`
	UpdatedBy      string           `json:"updatedBy"`
	UpdatedOn      time.Time        `json:"updatedOn"`
	// CanEdit is whether the caller may change, remove or test the space.
	// Always true today; kept so a narrower rule needs no new field.
	CanEdit bool `json:"canEdit"`
}

// ABTAlertRulesResponse is GET /team-schedule/abt-alerts/rules.
type ABTAlertRulesResponse struct {
	// CanView is false, with an empty list, for a caller who may not manage
	// the spaces: 200, not 403, so a screen that shows the section to anyone
	// with CRE alerts logs no refusal.
	CanView bool           `json:"canView"`
	Rules   []ABTAlertRule `json:"rules"`
	// ABTTeams are the CRE ABTs a space may be added for.
	ABTTeams []ABTAlertTeam `json:"abtTeams"`
	// CanManageEveryABT is whether the caller may add or change a space for
	// every ABT. Always true, as CanEdit.
	CanManageEveryABT bool `json:"canManageEveryAbt"`
}

// SaveABTAlertRuleRequest is the body of POST (create) and PATCH (change) on
// /team-schedule/abt-alerts/rules. On PATCH an absent field is left as it is,
// and an absent or empty WebhookURL keeps the saved URL. A create names its
// scope: TeamKey ("" is every ABT) or NoABT true (cases with no ABT). NoABT
// true with a non-empty TeamKey is refused; on PATCH, NoABT true moves the
// space to no ABT, any TeamKey moves it to that scope, and NoABT false alone
// is refused.
//
// ExpectedUpdatedOn (PATCH only; ignored on create) is the space's updatedOn
// as the editor read it: when it no longer matches the saved space, the change
// is refused (409) and nothing is written. Absent, the change is merged as is.
type SaveABTAlertRuleRequest struct {
	TeamKey           *string           `json:"teamKey,omitempty"`
	NoABT             *bool             `json:"noAbt,omitempty"`
	Options           *[]ABTAlertOption `json:"options,omitempty"`
	WebhookURL        *string           `json:"webhookUrl,omitempty"`
	ExpectedUpdatedOn *time.Time        `json:"expectedUpdatedOn,omitempty"`
}

// ABTAlertTestCardResponse is the result of sending a space's test card.
type ABTAlertTestCardResponse struct {
	LastTestStatus string    `json:"lastTestStatus"`
	LastTestAt     time.Time `json:"lastTestAt"`
}

// ABTAlertRuntimeRule is a space as csm-notification-service reads it. Teams
// are names because case events carry names; Name is for its logs. A NoABT
// space has no teams and gets the cases whose account has no ABT.
type ABTAlertRuntimeRule struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Teams      []string         `json:"teams"`
	NoABT      bool             `json:"noAbt"`
	Options    []ABTAlertOption `json:"options"`
	WebhookURL string           `json:"webhookUrl"`
}

// ABTAlertRuntime is GET /team-schedule/abt-alerts/runtime.
type ABTAlertRuntime struct {
	Rules []ABTAlertRuntimeRule `json:"rules"`
}
