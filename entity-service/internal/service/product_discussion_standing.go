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

package service

import (
	"math"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/slacalendar"
)

// productDiscussionAtRiskPercentage is the share of the budget at or above which a running,
// unbreached product discussion clock is AT_RISK (owner decision P13).
const productDiscussionAtRiskPercentage = 75.0

// computeProductDiscussionSLA is a product discussion's SLA standing at now, computed from its
// newest resolution clock row (nil: no clock). It never reads the sla_live view.
//
// consumed = calendar.Elapsed(start_on, X) - business_pause_duration, where X is end_on
// for a finished clock, paused_on for a paused one and now for a running one (a paused
// row's business_pause_duration excludes its open segment). A CANCELLED clock counts as
// no clock; COMPLETED is a finished one. A running or paused clock whose consumed time
// reached the budget is BREACHED even when the stored has_breached flag is stale.
func computeProductDiscussionSLA(c *domain.ProductDiscussionClock, priority *string, now time.Time) domain.ProductDiscussionSLA {
	if c == nil || c.Stage == "CANCELLED" {
		return domain.ProductDiscussionSLA{State: domain.ProductDiscussionSLANone, Priority: priority}
	}
	finished := c.Stage == "ACHIEVED" || c.Stage == "COMPLETED"
	paused := c.Stage == "PAUSED"
	x := now
	switch {
	case finished && c.EndOn != nil:
		x = *c.EndOn
	case finished:
		x = c.StartOn
	case paused && c.PausedOn != nil:
		x = *c.PausedOn
	}
	cal, _ := slacalendar.For(c.Schedule)
	consumed := cal.Elapsed(c.StartOn, x).Seconds() - c.BusinessPauseSeconds
	if consumed < 0 || x.Before(c.StartOn) {
		consumed = 0
	}
	budget := c.BudgetSeconds
	pct := 0.0
	if budget > 0 {
		pct = consumed / budget * 100
	} else if consumed > 0 {
		pct = 100
	}
	breached := c.HasBreached || (!finished && budget > 0 && consumed >= budget)

	out := domain.ProductDiscussionSLA{
		BudgetSeconds:    int64(budget),
		ConsumedSeconds:  int64(consumed),
		RemainingSeconds: int64(math.Max(0, budget-consumed)),
		Percentage:       math.Round(pct*100) / 100,
		Running:          !finished && !paused,
		Priority:         priority,
		PolicyName:       &c.PolicyName,
	}
	if c.Schedule != "" {
		out.Schedule = &c.Schedule
	}
	start := c.StartOn
	out.StartOn = &start
	if finished && c.EndOn != nil {
		end := *c.EndOn
		out.EndOn = &end
	}
	if paused && c.PausedOn != nil {
		t := *c.PausedOn
		out.PausedSince = &t
	}
	switch {
	case breached:
		out.State = domain.ProductDiscussionSLABreached
	case finished:
		out.State = domain.ProductDiscussionSLAMet
	case paused:
		out.State = domain.ProductDiscussionSLAPaused
	case pct >= productDiscussionAtRiskPercentage:
		out.State = domain.ProductDiscussionSLAAtRisk
	default:
		out.State = domain.ProductDiscussionSLAOK
	}
	return out
}

// applyStanding sets SLA (resolution) and ResponseSLA on every summary from its loaded clocks and drops them.
func applyStanding(items []domain.ProductDiscussionSummary, now time.Time) {
	for i := range items {
		items[i].SLA = computeProductDiscussionSLA(items[i].Clock, items[i].Priority, now)
		items[i].Clock = nil
		items[i].ResponseSLA = computeProductDiscussionSLA(items[i].ResponseClock, items[i].Priority, now)
		items[i].ResponseClock = nil
	}
}
