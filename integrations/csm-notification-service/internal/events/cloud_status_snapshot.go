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

import (
	"encoding/json"
	"fmt"
	"time"
)

// TypeCloudStatusSnapshot carries one cloud's complete public status: the
// monitors, incidents and availabilities documents entity-service's cloud
// status API serves, in one message, for the status pages that take
// snapshots instead of polling. entity-service publishes one on the
// operations topic (sre-events) whenever an outage on that cloud is
// written and for every cloud on its heartbeat. Kept in sync by hand with
// entity-service's internal/events copy.
//
// Unlike outage.status_page_due there is no claim and no delivery report:
// a snapshot is posted at most once and the next one supersedes it, which
// is what makes the page's heartbeat its recovery.
const TypeCloudStatusSnapshot Type = "cloud_status.snapshot"

// CloudStatusSnapshotPayload is one cloud's state. The three documents are
// posted to the page verbatim under "data".
type CloudStatusSnapshotPayload struct {
	// Cloud is the page's slug: the key of CLOUD_STATUS_SNAPSHOT_WEBHOOK_URLS.
	Cloud string `json:"cloud"`
	// GeneratedAt is ISO-8601 UTC with milliseconds, and the snapshot's
	// sequence: the page keeps the newest it has seen per cloud.
	GeneratedAt string `json:"generatedAt"`
	// Heartbeat is true for the periodic snapshot.
	Heartbeat      bool            `json:"heartbeat"`
	Monitors       json.RawMessage `json:"monitors"`
	Incidents      json.RawMessage `json:"incidents"`
	Availabilities json.RawMessage `json:"availabilities"`
}

// validateCloudStatusSnapshot is Validate's case for TypeCloudStatusSnapshot.
func validateCloudStatusSnapshot(raw json.RawMessage, entityID string) error {
	var p CloudStatusSnapshotPayload
	if err := decodeStrict(raw, &p); err != nil {
		return err
	}
	if p.Cloud == "" || p.GeneratedAt == "" {
		return fmt.Errorf("events: missing required field for %s", TypeCloudStatusSnapshot)
	}
	if !validStatusPageCloud(p.Cloud) {
		return fmt.Errorf("events: %s has a malformed cloud slug %q", TypeCloudStatusSnapshot, p.Cloud)
	}
	if p.Cloud != entityID {
		return fmt.Errorf("events: payload cloud %q does not match entityId %q", p.Cloud, entityID)
	}
	if _, err := time.Parse(statusPageTimestampLayout, p.GeneratedAt); err != nil {
		return fmt.Errorf("events: %s generatedAt %q is not ISO-8601 UTC with milliseconds", TypeCloudStatusSnapshot, p.GeneratedAt)
	}
	for name, doc := range map[string]json.RawMessage{"monitors": p.Monitors, "incidents": p.Incidents, "availabilities": p.Availabilities} {
		if len(doc) == 0 || string(doc) == "null" {
			return fmt.Errorf("events: %s carries no %s document", TypeCloudStatusSnapshot, name)
		}
	}
	return nil
}
