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
)

// Smart window analysis statuses.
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
	Rank            int
	Description     string
	ConfidenceScore int
	// EvidenceAlertIDs are alert ids of the smart incident's own alerts.
	EvidenceAlertIDs []string
}

// SmartMember is one alert of a smart incident and the default incident it was linked to when the smart incident
// was made.
type SmartMember struct {
	AlertID     string
	Fingerprint string
	IncidentID  string
}

// SmartIncidentRecord is one group of a window: a smart incident, or in shadow the one that would have been made.
type SmartIncidentRecord struct {
	GroupIndex int
	// IncidentID is the incident made for it; empty in shadow.
	IncidentID  string
	Title       string
	Summary     string
	Reasoning   string
	AIGenerated bool
	Leftover    bool
	RootCauses  []SmartRootCause
	Members     []SmartMember
}

// SmartWindowResult closes a window.
type SmartWindowResult struct {
	WindowID       string
	Outcome        string
	AnalysisStatus string
	Mode           SmartIncidentMode
	Incidents      []SmartIncidentRecord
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
// AI's words when AIGenerated; a fallback group (analysis unavailable) has none.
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
