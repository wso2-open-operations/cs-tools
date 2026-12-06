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

package slaengine

import (
	"context"
	"errors"
	"log/slog"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// abtSLAFullReason is the drop warning's reason when abtalerts.PosterQueueSize
// members' ABT cards are already waiting.
const abtSLAFullReason = "too many abt sla cards waiting"

// abtSLAJob is one due member's ABT SLA card and the spaces it goes to.
// Engine.Tick handles due members one by one, and a slow ABT space (up to
// abtalerts.PostTimeout per member) must not delay the next member's shared
// card and emails, so the cards are posted off the tick (Engine.abtPosts).
type abtSLAJob struct {
	caseID    string
	clockType string
	tier      int
	audiences []string
	card      notifications.ABTCaseAlert
}

// enqueueABTSLACards hands job to the ABT poster without waiting.
func (e *Engine) enqueueABTSLACards(ctx context.Context, job abtSLAJob) {
	e.abtPosts.Enqueue(ctx,
		func(ctx context.Context) { e.postABTSLACards(ctx, job) },
		func(ctx context.Context, reason string) { e.abtSLADropped(ctx, job, reason) })
}

func (e *Engine) abtSLADropped(ctx context.Context, job abtSLAJob, reason string) {
	for _, audience := range job.audiences {
		slog.WarnContext(ctx, "slaengine: abt sla card dropped, not sent",
			"caseId", job.caseID, "clockType", job.clockType, "tier", job.tier,
			"chatSpace", audience, "space", e.abtAlerts.Space(audience), "reason", reason)
	}
}

// postABTSLACards posts job's card to its spaces at once and logs each
// outcome; nothing is retried.
func (e *Engine) postABTSLACards(ctx context.Context, job abtSLAJob) {
	results := abtalerts.PostAll(ctx, job.audiences, func(ctx context.Context, audience string) error {
		// One post per space at a time; a later card waits its turn within
		// this job's deadline (Poster.PostOne).
		return e.abtPosts.PostOne(ctx, audience, func(ctx context.Context) error {
			return e.abtCards.SendABTCaseAlert(ctx, audience, job.card)
		})
	})
	for _, audience := range job.audiences {
		if errors.Is(results[audience], notifications.ErrNoABTSpace) {
			slog.InfoContext(ctx, "slaengine: abt sla card skipped, the space was just removed",
				"caseId", job.caseID, "clockType", job.clockType, "tier", job.tier,
				"chatSpace", audience, "space", e.abtAlerts.Space(audience))
			continue
		}
		if err := results[audience]; err != nil {
			slog.ErrorContext(ctx, "slaengine: failed to send sla breach alert to an abt alert rule space, not retrying",
				"caseId", job.caseID, "clockType", job.clockType, "tier", job.tier,
				"chatSpace", audience, "space", e.abtAlerts.Space(audience), "err", apierror.StatusSummary(err))
			continue
		}
		slog.InfoContext(ctx, "slaengine: abt sla card sent",
			"caseId", job.caseID, "clockType", job.clockType, "tier", job.tier,
			"chatSpace", audience, "space", e.abtAlerts.Space(audience))
	}
}

// StopABTPosts stops posting ABT SLA cards: ABT cards still waiting or being
// posted get until ctx is done, then are cancelled. cmd/server calls it on
// shutdown. A card for a tier reached later is dropped with a warning.
func (e *Engine) StopABTPosts(ctx context.Context) {
	e.abtPosts.Stop(ctx)
}
