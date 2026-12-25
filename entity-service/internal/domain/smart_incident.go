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

// SmartIncidentMode is ALERT_SMART_INCIDENT_MODE: off, shadow (analyse and record, create nothing) or on.
type SmartIncidentMode string

const (
	SmartIncidentModeOff    SmartIncidentMode = "off"
	SmartIncidentModeShadow SmartIncidentMode = "shadow"
	SmartIncidentModeOn     SmartIncidentMode = "on"
)

// Smart window outcomes.
const (
	// SmartOutcomeCreated: at least one group of two or more alert types became a smart incident (or, in shadow, was
	// recorded as one).
	SmartOutcomeCreated = "CREATED"
	// SmartOutcomeNoGroup: every group holds one alert type, which its default incident already covers.
	SmartOutcomeNoGroup = "NO_GROUP"
	// SmartOutcomeAutoResolved: every alert type's last alert in the window was a resolve.
	SmartOutcomeAutoResolved = "AUTO_RESOLVED"
	// SmartOutcomeSingleAlert: one alert type is still firing; its default incident covers it, and no AI call is made.
	SmartOutcomeSingleAlert = "SINGLE_ALERT"
	// SmartOutcomeFailed: creating a smart incident kept failing until the window's last attempt; the groups are
	// recorded, each with the incident made for it, if any, and the window keeps the last error.
	SmartOutcomeFailed = "FAILED"
)

// Smart window analysis statuses. FALLBACK is an analysis that was unavailable (the AI service failed, refused, or
// the window had too many alert types): the window raises no smart incident and is left to the default flow.
const (
	SmartAnalysisOK       = "OK"
	SmartAnalysisFallback = "FALLBACK"
	SmartAnalysisSkipped  = "SKIPPED"
)

// SmartAlert is an alert as the smart incident flow reads it: its cleaned fields, never its raw body.
type SmartAlert struct {
	ID              string
	Number          string
	Source          string
	Service         string
	Environment     string
	MetricName      string
	Severity        string
	Category        string
	AlertIdentifier string
	ReceivedOn      time.Time
	// IncidentID is the default incident the alert processor linked it to; empty when none (yet).
	IncidentID string
	// IncidentNumber is that incident's number.
	IncidentNumber string
}

// SmartWindow is one window of one service and environment.
type SmartWindow struct {
	ID          string
	GroupKey    string
	Service     string
	Environment string
	OpenedOn    time.Time
	ClosesOn    time.Time
	Attempts    int
	// ClaimedUntil is when the claim that returned this window runs out. It also names that claim: every write for the
	// window carries it, and is refused once another claim has replaced it.
	ClaimedUntil time.Time
	// Plan is the window's grouping, stored before any incident is created (on), so a retry creates the same groups;
	// nil until the window has been analysed.
	Plan *SmartWindowPlan
	// PreviousWindowID is the window of the same service and environment that closed before this one opened, within
	// one window; empty when none (RIA's continuation link).
	PreviousWindowID string
	// Fingerprints are the alert types already in the window.
	Fingerprints map[string]bool
	// Closed is a window already claimed or done: it takes no more alerts, but still links the next window.
	Closed bool
}

// NewSmartWindow is a window to open.
type NewSmartWindow struct {
	GroupKey         string
	Service          string
	Environment      string
	OpenedOn         time.Time
	ClosesOn         time.Time
	PreviousWindowID string
	Mode             SmartIncidentMode
}

// SmartRootCause is one ranked root cause of a smart incident; rank 1 is the most likely.
type SmartRootCause struct {
	Rank            int    `json:"rank"`
	Description     string `json:"description"`
	ConfidenceScore int    `json:"confidenceScore"`
	// EvidenceAlertIDs are alert ids of the window's alerts.
	EvidenceAlertIDs []string `json:"evidenceAlertIds"`
}

// SmartMember is one alert of a smart incident and the default incident it was linked to when the smart incident
// was made.
type SmartMember struct {
	AlertID     string `json:"alertId"`
	Fingerprint string `json:"fingerprint"`
	IncidentID  string `json:"incidentId,omitempty"`
}

// SmartIncidentRecord is one group of a window: a smart incident, or in shadow the one that would have been made.
type SmartIncidentRecord struct {
	GroupIndex int `json:"groupIndex"`
	// IncidentID is the incident made for it; empty in shadow, and in a stored plan.
	IncidentID  string           `json:"incidentId,omitempty"`
	Title       string           `json:"title"`
	Summary     string           `json:"summary"`
	Reasoning   string           `json:"reasoning"`
	AIGenerated bool             `json:"aiGenerated"`
	Leftover    bool             `json:"leftover"`
	RootCauses  []SmartRootCause `json:"rootCauses"`
	Members     []SmartMember    `json:"members"`
}

// SmartWindowPlan is a window's grouping as decided once: its analysis status and the groups to raise, in order.
type SmartWindowPlan struct {
	AnalysisStatus string                `json:"analysisStatus"`
	Incidents      []SmartIncidentRecord `json:"incidents"`
}

// SmartWindowResult closes a window.
type SmartWindowResult struct {
	WindowID string
	// ClaimedUntil is the claim's, from SmartWindow.
	ClaimedUntil   time.Time
	Outcome        string
	AnalysisStatus string
	Mode           SmartIncidentMode
	Incidents      []SmartIncidentRecord
	// LastError is kept on a FAILED window.
	LastError string
}

// IncidentSmartIncident is GET /incidents/{id}/smart-incident: the smart incident the incident is, if any, and the
// smart incidents that grouped its alerts.
type IncidentSmartIncident struct {
	IncidentID string `json:"incidentId"`
	// SmartIncident is set when the incident is a smart incident.
	SmartIncident *SmartIncidentDetail `json:"smartIncident"`
	// PartOf lists the smart incidents that grouped this incident's alerts; resolving one resolves this incident.
	PartOf []SmartIncidentRef `json:"partOf"`
}

// SmartIncidentDetail is a smart incident's analysis. Summary, Reasoning and the root cause descriptions are the
// AI's words when AIGenerated; a leftover group, or a fallback group raised before an unavailable analysis stopped
// raising one, has none.
type SmartIncidentDetail struct {
	Title          string                   `json:"title"`
	Summary        string                   `json:"summary"`
	Reasoning      string                   `json:"reasoning"`
	AIGenerated    bool                     `json:"aiGenerated"`
	Leftover       bool                     `json:"leftover"`
	Mode           string                   `json:"mode"`
	AnalysisStatus string                   `json:"analysisStatus"`
	Service        string                   `json:"service"`
	Environment    string                   `json:"environment"`
	WindowStart    time.Time                `json:"windowStart"`
	WindowEnd      time.Time                `json:"windowEnd"`
	RootCauses     []SmartRootCauseView     `json:"rootCauses"`
	Members        []SmartIncidentMemberRow `json:"members"`
}

// SmartRootCauseView is one ranked root cause, its evidence as the alerts' numbers.
type SmartRootCauseView struct {
	Rank            int                  `json:"rank"`
	Description     string               `json:"description"`
	ConfidenceScore int                  `json:"confidenceScore"`
	Evidence        []SmartEvidenceAlert `json:"evidence"`
}

// SmartEvidenceAlert is an alert a root cause cites.
type SmartEvidenceAlert struct {
	AlertID     string `json:"alertId"`
	AlertNumber string `json:"alertNumber"`
}

// SmartIncidentMemberRow is one grouped alert and the incident it was linked to when the smart incident was made.
type SmartIncidentMemberRow struct {
	AlertID        string     `json:"alertId"`
	AlertNumber    string     `json:"alertNumber"`
	Source         string     `json:"source"`
	MetricName     string     `json:"metricName"`
	Severity       string     `json:"severity"`
	ReceivedOn     *time.Time `json:"receivedOn"`
	IncidentID     string     `json:"incidentId,omitempty"`
	IncidentNumber string     `json:"incidentNumber,omitempty"`
	IncidentState  string     `json:"incidentState,omitempty"`
}

// SmartIncidentRef is a smart incident an incident's alerts were grouped into.
type SmartIncidentRef struct {
	IncidentID string `json:"incidentId"`
	Number     string `json:"number"`
	Subject    string `json:"subject"`
	State      string `json:"state"`
}
