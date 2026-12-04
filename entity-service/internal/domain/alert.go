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

// Alert tiers (alert.tier), named after the queue an alert arrived on. The consumer takes priority before standard and
// decides its alerts as it stores them, so a priority alert is decided first.
const (
	AlertTierPriority AlertTier = "priority"
	AlertTierStandard AlertTier = "standard"
)

// NewAlert is one alert the alert consumer stores.
type NewAlert struct {
	ID string
	// Alert is the canonical alert as stored, cleaned and cut to its columns, which hold it field by field.
	Alert json.RawMessage
	Tier  AlertTier
	// DeliveryID is the gateway's id for the request the message carried (its delivery_id property), on every alert of
	// the message; empty when the gateway set none. A redelivered message is recognised by it.
	DeliveryID string
	// RawBody is the message as the source sent it, kept on every alert of the message.
	RawBody    []byte
	ReceivedOn time.Time
}

// Why the consumer dead-lettered a message instead of storing its alerts.
const (
	AlertErrorNoSource        = "NoSource"
	AlertErrorUnknownSource   = "UnknownSource"
	AlertErrorTransformFailed = "TransformFailed"
	AlertErrorNoAlerts        = "NoAlerts"
	// AlertErrorStoreRefused: the database refused the alerts themselves.
	AlertErrorStoreRefused = "StoreRefused"
)

// AlertToDecide is the stored state of the alert being decided, read and locked by the processor.
type AlertToDecide struct {
	Tier       AlertTier
	ReceivedOn time.Time
	// IncidentID is the incident the alert is already linked to; empty while it has none.
	IncidentID string
}

// Decisions: what the alert processor did with an alert in v2, as it logs them.
const (
	// AlertDecisionCreated raised a new incident.
	AlertDecisionCreated = "CREATED"
	// AlertDecisionAttached joined the open incident of the fingerprint, with a work note of its own.
	AlertDecisionAttached = "ATTACHED"
	// AlertDecisionRelated raised a new incident linked (parent_incident_id) to one of the fingerprint that was
	// resolved within the related incident window.
	AlertDecisionRelated = "RELATED"
	// AlertDecisionIgnored raised nothing: a resolving alert with no open incident, or a firing alert a later alert
	// already resolved.
	AlertDecisionIgnored = "IGNORED"
)

// Shadow decisions: what the alert processor would have done in v2, as hybrid mode logs them.
const (
	AlertShadowWouldCreate = "WOULD_CREATE"
	AlertShadowWouldAttach = "WOULD_ATTACH"
	AlertShadowWouldRelate = "WOULD_RELATE"
	AlertShadowWouldIgnore = "WOULD_IGNORE"
)

// StoredAlert is one alert as the alert table holds it, which the consumer hands to the alert processor to decide.
type StoredAlert struct {
	ID string
	// Alert is the canonical alert its columns hold.
	Alert   json.RawMessage
	RawBody []byte
	// DeliveryID is the key its message was stored under: the gateway's delivery id, else <queue>/<message id>.
	DeliveryID string
}
