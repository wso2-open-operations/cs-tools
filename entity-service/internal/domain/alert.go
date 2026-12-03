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

import (
	"encoding/json"
	"time"
)

// AlertTier is the kind of queue an SRE alert arrived on: a priority queue (high-tier services) or a standard one.
type AlertTier string

// Alert tiers (alert.tier), named after the queue an alert arrived on. The consumer takes priority before standard, and
// so does the sweep, so a priority alert is decided first.
const (
	AlertTierPriority AlertTier = "priority"
	AlertTierStandard AlertTier = "standard"
)

// NewAlert is one row the alert consumer stores: a canonical alert, or an error row for a message it could not read.
type NewAlert struct {
	ID string
	// Source is the route the gateway named. An alert row stores its alert's own source in alert.source instead; an
	// error row stores this route, and nothing when the message named none.
	Source string
	// Alert is the canonical alert, stored field by field in alert's columns; Alert and Fingerprint are empty on an error row.
	Alert       json.RawMessage
	Fingerprint string
	Tier        AlertTier
	// MessageID and MessageIndex identify the queue message and the alert's place in it, so a redelivery stores nothing.
	MessageID    string
	MessageIndex int
	// DeliveryID is the gateway's id for the request the message carried (its delivery_id property), on every row of
	// the message; empty when the gateway set none.
	DeliveryID string
	// RawBody and ContentType are the message as the source sent it, kept on its first row (MessageIndex 0) only.
	RawBody     []byte
	ContentType string
	// ErrorReason and Error say why the message could not be read; both are empty on an alert row.
	ErrorReason string
	Error       string
	ReceivedOn  time.Time
}

// Alert statuses (alert.status, migration 0315). NEW waits for the alert processor; ERROR is a message that could not
// be read, which the processor never takes; the rest are the processor's final outcomes.
const (
	AlertStatusNew       = "NEW"
	AlertStatusError     = "ERROR"
	AlertStatusProcessed = "PROCESSED"
	AlertStatusShadowed  = "SHADOWED"
	AlertStatusFailed    = "FAILED"
)

// Why the consumer stored an error row instead of an alert (alert.error_reason).
const (
	AlertErrorNoSource        = "NoSource"
	AlertErrorUnknownSource   = "UnknownSource"
	AlertErrorTransformFailed = "TransformFailed"
	AlertErrorNoAlerts        = "NoAlerts"
	// AlertErrorStoreRefused: the database refused the alerts themselves, so the message is kept as this error row.
	AlertErrorStoreRefused = "StoreRefused"
)

// ClaimedAlert is one alert the alert processor claimed: a NEW alert row it must decide on.
type ClaimedAlert struct {
	ID          string
	Source      string
	Alert       json.RawMessage
	Fingerprint string
	Tier        AlertTier
	ReceivedOn  time.Time
	Attempts    int
}

// AlertProcessorOutcome is what the alert processor recorded for one alert.
type AlertProcessorOutcome struct {
	Status string
	// Decision is what was done in v2 (Status PROCESSED): one of the AlertDecision* values.
	Decision string
	// IncidentID is the incident the alert was linked to (PROCESSED), empty when none.
	IncidentID string
	// Noted records the alert as already in a work note: the creation note of the incident it raised.
	Noted bool
	// ShadowDecision and ShadowIncidentID are set in hybrid mode only (Status SHADOWED).
	ShadowDecision   string
	ShadowIncidentID string
}

// Decisions (alert.decision): what the alert processor did with an alert in v2.
const (
	// AlertDecisionCreated raised a new incident.
	AlertDecisionCreated = "CREATED"
	// AlertDecisionAttached joined the open incident of the fingerprint; it waits for the next rolled-up work note.
	AlertDecisionAttached = "ATTACHED"
	// AlertDecisionRelated raised a new incident linked (parent_incident_id) to one of the fingerprint that was
	// resolved within the related incident window.
	AlertDecisionRelated = "RELATED"
	// AlertDecisionIgnored raised nothing: a resolving alert with no open incident, or a firing alert a later alert
	// already resolved.
	AlertDecisionIgnored = "IGNORED"
)

// Shadow decisions: what the alert processor would have done in v2.
const (
	AlertShadowWouldCreate = "WOULD_CREATE"
	AlertShadowWouldAttach = "WOULD_ATTACH"
	AlertShadowWouldRelate = "WOULD_RELATE"
	AlertShadowWouldIgnore = "WOULD_IGNORE"
)

// AlertNoteSummary sums up the attached alerts of one incident that no work note covers yet.
type AlertNoteSummary struct {
	// Firing and Resolving count the alerts by kind: a firing one is a "Duplicate", a resolving one an "OK".
	Firing, Resolving int
	// FirstSeen and LastSeen are the earliest and latest received_on among them.
	FirstSeen, LastSeen time.Time
	// LatestID is the newest of them (alert ids grow); the note names it and covers every alert up to it.
	LatestID string
	// Latest is LatestID's canonical alert.
	Latest json.RawMessage
}

// AlertNoteDue is an incident with alerts waiting for a rolled-up work note whose last note is older than the work
// note roll-up interval, and the fingerprint whose lock guards its notes.
type AlertNoteDue struct {
	IncidentID  string
	Fingerprint string
}

// AlertToPublish is one waiting alert the consumer or the sweep took to publish as alert.created, with what the event
// carries: the transformed alert as stored and its message's raw body.
type AlertToPublish struct {
	ID      string
	Alert   json.RawMessage
	RawBody []byte
	// DeliveryID is the stored delivery_id, put on the event as the payload's delivery_id; empty when there is none.
	DeliveryID  string
	Fingerprint string
	Tier        AlertTier
	ReceivedOn  time.Time
}
