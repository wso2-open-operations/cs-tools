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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"
)

// RedeliveryTaskName is the ledger key of the webhook redelivery task. Renaming it
// orphans its history there.
const RedeliveryTaskName = "product_discussion_webhook_redelivery"

// RedeliveryDefaultSchedule is minute 50 of every hour, ten minutes before the reconcile.
const RedeliveryDefaultSchedule = "50 * * * *"

// redeliveryPath is the entity-service route of the redelivery (see entity.Client).
const redeliveryPath = "/product-work-items/webhook-redeliveries"

// redeliveryMaxTimeout is the longest the redelivery run takes: one call, as long as one
// reconcile call.
const redeliveryMaxTimeout = 2 * time.Minute

// RedeliveryTimeout is the run's timeout: the smaller of redeliveryMaxTimeout and the
// ledger's stale-claim window (engine.StaleClaimAfter, passed as staleClaim) less the
// safety margin the reconcile keeps (deadlineMargin), so a later tick cannot re-claim
// the period while the run still goes. A window too short for that margin is halved.
func RedeliveryTimeout(staleClaim time.Duration) time.Duration {
	t := staleClaim - deadlineMargin
	if t <= 0 {
		t = staleClaim / 2
	}
	return min(redeliveryMaxTimeout, t)
}

// Redeliverer is the entity-service call the redelivery task makes. Satisfied by
// *entity.Client.
type Redeliverer interface {
	ProductDiscussionWebhookRedeliveries(ctx context.Context) ([]byte, error)
}

// redeliveryResponse is {"checked","redelivered","skipped","failed","givenUp"} or, when entity-service
// cannot redeliver, {"skipped":"not_configured"}: skipped is a number in the first form and a
// string in the second, so it is kept raw and decoded by what it holds.
type redeliveryResponse struct {
	Checked     int             `json:"checked"`
	Redelivered int             `json:"redelivered"`
	Skipped     json.RawMessage `json:"skipped"`
	Failed      int             `json:"failed"`
	// GivenUp counts events that already had three redelivery attempts and are no longer
	// retried. Absent means 0; it does not fail the run.
	GivenUp int `json:"givenUp"`
}

// RunWebhookRedelivery returns the product_discussion_webhook_redelivery handler: one call of
// POST /product-work-items/webhook-redeliveries, bounded by timeout. A 404 (the feature is off
// in entity-service) and a "not_configured" answer are logged and succeed. A run in which
// deliveries failed returns an error naming the counts, so the engine alerts. It is not
// retried; the next hourly run does the work again.
func RunWebhookRedelivery(client Redeliverer, baseURL string, timeout time.Duration) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		raw, err := client.ProductDiscussionWebhookRedeliveries(ctx)
		if err != nil {
			if isNotFound(err) {
				slog.WarnContext(ctx, "product discussion webhook redelivery: got 404 from entity-service: product discussions are not enabled there; nothing to redeliver",
					notFoundAttrs(baseURL, redeliveryPath)...)
				return nil
			}
			return fmt.Errorf("product discussion webhook redelivery: call: %w", err)
		}
		var r redeliveryResponse
		if err := json.Unmarshal(raw, &r); err != nil {
			return fmt.Errorf("product discussion webhook redelivery: parse the answer: %w", err)
		}
		// skipped may be absent, null, a number or a string. Decide by the first byte, not by
		// a string decode (which accepts null).
		skipped := 0
		if raw := bytes.TrimSpace(r.Skipped); len(raw) > 0 {
			switch {
			case raw[0] == '"':
				var reason string
				if err := json.Unmarshal(raw, &reason); err != nil {
					return fmt.Errorf("product discussion webhook redelivery: unexpected skipped value %s", raw)
				}
				if reason == "not_configured" {
					slog.InfoContext(ctx, "product discussion webhook redelivery: skipped by entity-service; nothing redelivered", "reason", reason)
					return nil
				}
				return fmt.Errorf("product discussion webhook redelivery: entity-service answered skipped=%q (%d of %d checked failed)", reason, r.Failed, r.Checked)
			case string(raw) == "null":
			default:
				if err := json.Unmarshal(raw, &skipped); err != nil {
					return fmt.Errorf("product discussion webhook redelivery: unexpected skipped value %s", raw)
				}
			}
		}
		slog.InfoContext(ctx, "product discussion webhook redelivery: finished",
			"checked", r.Checked, "redelivered", r.Redelivered, "skipped", skipped, "failed", r.Failed, "givenUp", r.GivenUp)
		if r.Failed > 0 {
			return fmt.Errorf("product discussion webhook redelivery: %d of %d checked webhook deliveries could not be redelivered (%d redelivered, %d skipped); see entity-service's log for each error",
				r.Failed, r.Checked, r.Redelivered, skipped)
		}
		if r.GivenUp > 0 {
			slog.WarnContext(ctx, fmt.Sprintf("product discussion webhook redelivery: %d webhook deliveries were given up after three redelivery attempts", r.GivenUp))
		}
		return nil
	}
}
