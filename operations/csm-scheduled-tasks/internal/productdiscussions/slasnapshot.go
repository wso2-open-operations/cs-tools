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

package productdiscussions

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
)

// SLASnapshotTaskName is the ledger key of the daily SLA snapshot task. Renaming it
// orphans its history there.
const SLASnapshotTaskName = "product_discussion_sla_snapshot"

// SLASnapshotDefaultSchedule is 23:55 Asia/Kolkata (18:25 UTC) every day. The scheduler reads
// a cron expression in the process's own time zone, which is UTC in the deployment (see
// schedule.PeriodKey), so the expression is written in UTC. The driver ticks every
// DRIVER_INTERVAL (default 1 hour), so the run happens at the first tick after the firing
// (19:00 UTC, 00:30 IST, by default): the call therefore names the snapshot's day itself
// (see slaSnapshotDate) instead of leaving entity-service to use the day it runs on.
const SLASnapshotDefaultSchedule = "25 18 * * *"

// SLASnapshotCallTimeout bounds the one call the run makes.
const SLASnapshotCallTimeout = 2 * time.Minute

// slaSnapshotPath is the entity-service route of the snapshot (see entity.Client).
const slaSnapshotPath = "/product-work-items/sla-snapshots"

// SLASnapshotter is the entity-service call the task makes. Satisfied by *entity.Client.
type SLASnapshotter interface {
	ProductDiscussionSLASnapshots(ctx context.Context, date string) ([]byte, error)
}

// slaSnapshotResponse is {"snapshotDate","written","deleted"}.
type slaSnapshotResponse struct {
	SnapshotDate string `json:"snapshotDate"`
	Written      int    `json:"written"`
	Deleted      int    `json:"deleted"`
}

// slaSnapshotZone is the calendar whose day a snapshot belongs to.
const slaSnapshotZone = "Asia/Kolkata"

// slaSnapshotDate is the Asia/Kolkata calendar date (YYYY-MM-DD) of the period the run
// belongs to (the scheduled firing instant, schedule.PeriodFromContext), or of now when the
// context carries none (a run-now). A run executed after IST midnight for the 23:55 firing
// so gets the earlier day.
func slaSnapshotDate(ctx context.Context, now func() time.Time) (string, error) {
	loc, err := time.LoadLocation(slaSnapshotZone)
	if err != nil {
		return "", fmt.Errorf("load time zone %s: %w", slaSnapshotZone, err)
	}
	at, ok := schedule.PeriodFromContext(ctx)
	if !ok {
		at = now()
	}
	return at.In(loc).Format("2006-01-02"), nil
}

// RunSLASnapshot returns the product_discussion_sla_snapshot handler: one call of
// POST /product-work-items/sla-snapshots?date=YYYY-MM-DD (no body), bounded by timeout, which
// stores that day's SLA snapshot of open product discussions (date: see slaSnapshotDate).
// entity-service answers 400 for a date older than yesterday (a run delayed by more than
// a day), which fails the run like any other error. A 404 (the feature is off in
// entity-service) is logged and succeeds. Any other error, or an answer that cannot be
// read, fails the run so the engine alerts. It is not retried; tomorrow's run takes the
// next snapshot.
func RunSLASnapshot(client SLASnapshotter, baseURL string, timeout time.Duration) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		date, err := slaSnapshotDate(ctx, time.Now)
		if err != nil {
			return fmt.Errorf("product discussion SLA snapshot: %w", err)
		}
		raw, err := client.ProductDiscussionSLASnapshots(ctx, date)
		if err != nil {
			if isNotFound(err) {
				slog.WarnContext(ctx, "product discussion SLA snapshot: got 404 from entity-service: product discussions are not enabled there; nothing to snapshot",
					notFoundAttrs(baseURL, slaSnapshotPath)...)
				return nil
			}
			return fmt.Errorf("product discussion SLA snapshot: call: %w", err)
		}
		var r slaSnapshotResponse
		if err := json.Unmarshal(raw, &r); err != nil {
			return fmt.Errorf("product discussion SLA snapshot: parse the answer: %w", err)
		}
		slog.InfoContext(ctx, "product discussion SLA snapshot: finished",
			"snapshotDate", r.SnapshotDate, "written", r.Written, "deleted", r.Deleted)
		return nil
	}
}
