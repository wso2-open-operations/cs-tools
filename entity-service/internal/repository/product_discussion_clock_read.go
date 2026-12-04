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

package repository

import (
	"context"
	"fmt"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// productDiscussionClockRank orders the sla rows of one work item: open stages first,
// then newest created_on, then id (the rule of pdQueries.LatestClockRow).
const productDiscussionClockRank = `(s.stage::TEXT NOT IN ('ACHIEVED', 'CANCELLED', 'COMPLETED')) DESC, s.created_on DESC, s.id DESC`

// Clock targets read from sla_policy.target.
const (
	productDiscussionTargetResolution = "RESOLUTION"
	productDiscussionTargetResponse   = "RESPONSE"
)

// productDiscussionClockWhereFor picks the rows a clock read and the search sort consider:
// a started, not cancelled clock of a product discussion policy with the given target. Both
// reads use it with productDiscussionClockRank so they choose the same row. The target is
// written into the SQL as a literal, which is safe only because it comes from the closed set
// of the two constants above, never from input; any other value yields the RESOLUTION form.
func productDiscussionClockWhereFor(target string) string {
	if target != productDiscussionTargetResponse {
		target = productDiscussionTargetResolution
	}
	return `sp.applies_to = 'PRODUCT_DISCUSSION' AND sp.target = '` + target + `'
		   AND s.start_on IS NOT NULL AND s.stage::TEXT <> 'CANCELLED'`
}

// attachProductDiscussionClocks loads the newest RESOLUTION and RESPONSE clock rows of every
// summary (one query per target) and sets Clock and ResponseClock. Summaries with no such
// clock keep it nil.
func attachProductDiscussionClocks(ctx context.Context, db pdDB, items []domain.ProductDiscussionSummary) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	resolution, err := loadProductDiscussionClocks(ctx, db, ids, productDiscussionTargetResolution)
	if err != nil {
		return err
	}
	response, err := loadProductDiscussionClocks(ctx, db, ids, productDiscussionTargetResponse)
	if err != nil {
		return err
	}
	for i := range items {
		items[i].Clock = resolution[items[i].ID]
		items[i].ResponseClock = response[items[i].ID]
	}
	return nil
}

// loadProductDiscussionClocks returns the newest clock row of the given target of each work item in
// ids (by work item id); an item with no clock has no entry.
func loadProductDiscussionClocks(ctx context.Context, db pdDB, ids []string, target string) (map[string]*domain.ProductDiscussionClock, error) {
	byID := map[string]*domain.ProductDiscussionClock{}
	if len(ids) == 0 {
		return byID, nil
	}
	rows, err := db.Query(ctx, `
		SELECT DISTINCT ON (s.work_item_id) s.work_item_id::TEXT, sp.name, COALESCE(s.schedule, sp.schedule, ''), s.stage::TEXT,
		       s.start_on, s.paused_on, s.end_on,
		       COALESCE(EXTRACT(EPOCH FROM COALESCE(sp.duration, s.duration)), 0)::float8,
		       COALESCE(EXTRACT(EPOCH FROM s.business_pause_duration), 0)::float8,
		       COALESCE(s.has_breached, FALSE), COALESCE(s.business_elapsed_percentage, 0)::float8
		  FROM sla s
		  JOIN sla_policy sp ON sp.id = s.sla_policy_id
		 WHERE s.work_item_id = ANY($1::text[]::uuid[]) AND `+productDiscussionClockWhereFor(target)+`
		 ORDER BY s.work_item_id, `+productDiscussionClockRank, ids)
	if err != nil {
		return nil, fmt.Errorf("load product discussion clocks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var c domain.ProductDiscussionClock
		var stage *string
		if err := rows.Scan(&id, &c.PolicyName, &c.Schedule, &stage, &c.StartOn, &c.PausedOn, &c.EndOn,
			&c.BudgetSeconds, &c.BusinessPauseSeconds, &c.HasBreached, &c.StoredPercentage); err != nil {
			return nil, fmt.Errorf("scan product discussion clock: %w", err)
		}
		if stage != nil {
			c.Stage = *stage
		}
		byID[id] = &c
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return byID, nil
}
