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

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// abtSLAFullReason is the drop warning's reason when too many ABT SLA cards
// are already waiting (abtalerts.PosterWaiting, or PosterSpaceQueue for one
// space).
const abtSLAFullReason = "too many abt sla cards waiting"

// abtSLAJob is one due member's ABT SLA card and the spaces it goes to.
// Engine.Tick handles due members one by one, and a slow ABT space (up to
// abtalerts.PostTimeout per card) must not delay the next member's shared
// card and emails, so the cards are posted off the tick (Engine.abtPosts).
type abtSLAJob struct {
	caseID    string
	clockType string
	tier      int
	audiences []string
	card      notifications.ABTCaseAlert
}

// enqueueABTSLACards hands job's card for each space to the ABT poster
// without waiting; each space's outcome is logged when its post ends, and
// nothing is retried.
func (e *Engine) enqueueABTSLACards(ctx context.Context, job abtSLAJob) {
	e.abtPosts.Enqueue(ctx, job.audiences,
		func(ctx context.Context, audience string) error {
			return e.abtCards.SendABTCaseAlert(ctx, audience, job.card)
		},
		func(ctx context.Context, audience string, err error) { e.abtSLAPosted(ctx, job, audience, err) },
		func(ctx context.Context, audience, reason string) { e.abtSLADropped(ctx, job, audience, reason) })
}

func (e *Engine) abtSLADropped(ctx context.Context, job abtSLAJob, audience, reason string) {
	slog.WarnContext(ctx, "slaengine: abt sla card dropped, not sent",
		"caseId", job.caseID, "clockType", job.clockType, "tier", job.tier,
		"chatSpace", audience, "space", e.abtAlerts.Space(audience), "reason", reason)
}

// abtSLAPosted logs one space's post of job's card; nothing is retried.
func (e *Engine) abtSLAPosted(ctx context.Context, job abtSLAJob, audience string, err error) {
	switch {
	case errors.Is(err, notifications.ErrNoABTSpace):
		slog.InfoContext(ctx, "slaengine: abt sla card skipped, the space was just removed",
			"caseId", job.caseID, "clockType", job.clockType, "tier", job.tier,
			"chatSpace", audience, "space", e.abtAlerts.Space(audience))
	case err != nil:
		slog.ErrorContext(ctx, "slaengine: failed to send sla breach alert to an abt alert rule space, not retrying",
			"caseId", job.caseID, "clockType", job.clockType, "tier", job.tier,
			"chatSpace", audience, "space", e.abtAlerts.Space(audience), "err", apierror.StatusSummary(err))
	default:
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
