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
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// onboardingPackagePriceQuery reads what the customer paid for a project's
// onboarding: the total price of the "WSO2 Onboarding Services" product line
// on an opportunity linked to the project. It is the same product line the
// onboarding derivation (deriveOnboardingBody) opens a project's onboarding
// window from, so the price and the dates describe the same purchase.
//
// A project can be linked to more than one such line (a renewed or repeated
// onboarding), and only one price is shown, chosen in this order:
//
//  1. a line whose service window has not ended, over one that has;
//  2. among live lines the earliest start, which is the line the derivation
//     itself follows;
//  3. among ended lines the latest end, so a finished onboarding still shows
//     what was paid for the most recent one;
//  4. the line id (also the tie-break among live lines, as in the derivation),
//     so the answer does not depend on ingest order.
//
// A line with no price is ignored rather than shown as zero: an unpriced line
// is "not recorded", and a zero would claim the onboarding was free.
const onboardingPackagePriceQuery = `
	SELECT op.total_price::float8
	FROM sf_opportunity_link k
	JOIN sf_opportunity_product op ON op.opportunity_id = k.opportunity_id
	WHERE k.project_id = $1::uuid
	  AND op.product_name = '` + onboardingProductName + `'
	  AND op.total_price IS NOT NULL
	ORDER BY (op.service_end_date >= CURRENT_DATE) DESC NULLS LAST,
	         CASE WHEN op.service_end_date >= CURRENT_DATE THEN op.service_start_date END ASC NULLS LAST,
	         CASE WHEN op.service_end_date >= CURRENT_DATE THEN NULL ELSE op.service_end_date END DESC NULLS LAST,
	         op.id
	LIMIT 1`

// readOnboardingPackagePrice returns the onboarding package price of one
// project, nil when no priced onboarding line is linked to it. The price is in
// USD: Sales Entity asks Salesforce to convert each line's total price.
func readOnboardingPackagePrice(ctx context.Context, q querier, projectID string) (*float64, error) {
	var price *float64
	err := q.QueryRow(ctx, onboardingPackagePriceQuery, projectID).Scan(&price)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read onboarding package price: %w", err)
	}
	return price, nil
}

// accountArrTodayByIDQuery reads the current ARR synced onto one account.
const accountArrTodayByIDQuery = `SELECT arr_today::float8 FROM account WHERE id = $1::uuid`

// readAccountArrTodayByID returns the account's ARR today, nil when it has not been synced.
func readAccountArrTodayByID(ctx context.Context, q querier, accountID string) (*float64, error) {
	var arr *float64
	err := q.QueryRow(ctx, accountArrTodayByIDQuery, accountID).Scan(&arr)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read account arr by id: %w", err)
	}
	return arr, nil
}

// projectAccountAIUseEnabledQuery reads the AI tool setting of the account a
// project belongs to.
const projectAccountAIUseEnabledQuery = `
	SELECT a.ai_tool_use_enabled
	FROM project p
	JOIN account a ON a.id = p.account_id
	WHERE p.id = $1::uuid`

// readProjectAccountAIUseEnabled returns the AI tool setting of the project's
// account, nil when the project has no linked account.
func readProjectAccountAIUseEnabled(ctx context.Context, q querier, projectID string) (*bool, error) {
	var enabled *bool
	err := q.QueryRow(ctx, projectAccountAIUseEnabledQuery, projectID).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read project account ai use setting: %w", err)
	}
	return enabled, nil
}
