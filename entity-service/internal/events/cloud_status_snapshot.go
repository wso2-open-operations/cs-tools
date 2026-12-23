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

import "encoding/json"

// TypeCloudStatusSnapshot carries one cloud's complete public status: the
// monitors, incidents and availabilities documents the cloud status API
// serves, in one message. Published on the operations topic (sre-events)
// whenever an outage on that cloud is written and on a heartbeat for every
// cloud, and posted by csm-notification-service to the status pages that
// take snapshots. Keyed by the cloud slug, so a cloud's snapshots land on
// one partition in order; the receiver still orders them by GeneratedAt,
// so a redelivered or late one is harmless. Nothing is recorded or claimed
// for a snapshot: the next one supersedes it.
const TypeCloudStatusSnapshot Type = "cloud_status.snapshot"

// CloudStatusSnapshotPayload is one cloud's state. The three documents are
// the exact bodies GET /cloud-status/monitors, /incidents and
// /availabilities answer under result.data for Cloud, so the receiver
// parses a snapshot exactly as it parses a poll.
type CloudStatusSnapshotPayload struct {
	// Cloud is the dashboard's slug, a cloud registry row.
	Cloud string `json:"cloud"`
	// GeneratedAt is when the documents were read, ISO-8601 UTC with
	// milliseconds. It is the snapshot's sequence: a receiver keeps the
	// newest it has seen per cloud.
	GeneratedAt string `json:"generatedAt"`
	// Heartbeat is true for the periodic snapshot, false for one a write
	// caused. Informational: both carry the same state.
	Heartbeat      bool            `json:"heartbeat"`
	Monitors       json.RawMessage `json:"monitors"`
	Incidents      json.RawMessage `json:"incidents"`
	Availabilities json.RawMessage `json:"availabilities"`
}
