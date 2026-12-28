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

package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/statuspage"
)

// snapshotPoster is the subset of *statuspage.Webhook the snapshot path
// depends on.
type snapshotPoster interface {
	PostSnapshot(ctx context.Context, s statuspage.Snapshot) error
}

// WithSnapshotStatusPage configures where cloud_status.snapshot is posted:
// the pages that take snapshots, configured apart from the pages that take
// outage.status_page_due so that neither can affect the other. Nil leaves
// snapshots unposted. Returns d for chaining.
func (d *Dispatcher) WithSnapshotStatusPage(poster snapshotPoster) *Dispatcher {
	d.snapshotPage = poster
	return d
}

// handleCloudStatusSnapshot posts one snapshot AT MOST ONCE and never
// returns an error: there is nothing to claim and nothing to report, the
// next snapshot (a change's or the heartbeat's) supersedes this one, and a
// consumer retry would only post an older state after a newer one. The
// page itself discards a snapshot not newer than the one it holds, so a
// redelivered record is harmless either way.
func (d *Dispatcher) handleCloudStatusSnapshot(ctx context.Context, raw json.RawMessage) error {
	var p events.CloudStatusSnapshotPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode %s payload: %w", events.TypeCloudStatusSnapshot, err)
	}
	if d.snapshotPage == nil {
		// Debug, not warn: a heartbeat arrives for every cloud every few
		// minutes, and a deployment without snapshot pages is a valid one.
		slog.DebugContext(ctx, "dispatch: no snapshot status page configured; snapshot not posted", "cloud", p.Cloud)
		return nil
	}
	err := d.snapshotPage.PostSnapshot(ctx, statuspage.Snapshot{
		Cloud: p.Cloud, GeneratedAt: p.GeneratedAt, Heartbeat: p.Heartbeat,
		Monitors: p.Monitors, Incidents: p.Incidents, Availabilities: p.Availabilities,
	})
	size := len(p.Monitors) + len(p.Incidents) + len(p.Availabilities)
	if err != nil {
		slog.WarnContext(ctx, "dispatch: cloud status snapshot not posted; the next snapshot supersedes it",
			"cloud", p.Cloud, "generatedAt", p.GeneratedAt, "heartbeat", p.Heartbeat, "err", err)
		return nil
	}
	if p.Heartbeat {
		// One line per heartbeat per cloud would be the flood this path
		// exists to end; changes are logged, heartbeats counted in metrics.
		slog.DebugContext(ctx, "dispatch: cloud status heartbeat posted", "cloud", p.Cloud, "generatedAt", p.GeneratedAt, "bytes", size)
		return nil
	}
	slog.InfoContext(ctx, "dispatch: cloud status snapshot posted",
		"cloud", p.Cloud, "generatedAt", p.GeneratedAt, "bytes", size)
	return nil
}
