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
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The drill-down behind a dashboard chart segment: the registrations that
// segment counted. It reuses the dashboard's own predicates (the date range,
// entryRegistrationOnly, registrationTaskValue, the same top-N folding) so the
// number of rows equals the number on the chart. Change one with the other.

const (
	// regionExpr and utmExpr are the values the dashboard groups on.
	regionExpr = `LOWER(TRIM(m.region))`
	utmExpr    = `COALESCE(LOWER(m.utm_campaign), 'NOT_RECORDED')`
	notRecUTM  = "NOT_RECORDED"
)

// taskValueJoin is registrationTaskValue bound to its own parameter and alias,
// so one query can read two task values.
func taskValueJoin(param, alias string) string {
	s := strings.ReplaceAll(registrationTaskValue, "$3", param)
	return strings.Replace(s, "x ON TRUE", alias+" ON TRUE", 1)
}

// topLabels selects the n busiest values of expr over the dashboard's cohort,
// the same ordering foldRemainder keeps (busiest first, then label).
func topLabels(expr string, n int, requireValue string) string {
	cond := ""
	if requireValue != "" {
		cond = "AND " + requireValue
	}
	return fmt.Sprintf(`SELECT t.lbl FROM (
			SELECT %s AS lbl FROM plg_org_platform op
			LEFT JOIN plg_registration_metadata m ON m.org_platform_id = op.id
			WHERE op.registered_on BETWEEN $1 AND $2 %s `+entryRegistrationOnly+`
			GROUP BY 1 ORDER BY COUNT(*) DESC, 1 LIMIT %d) t`, expr, cond, n)
}

// foldedPredicate matches one bar of a capped breakdown: a real value, the
// folded OTHER remainder, or a real value that was itself named "other".
func foldedPredicate(b *argBuilder, expr, label, realOther, top, notRecorded string) string {
	switch {
	case label == otherLabel:
		return fmt.Sprintf("%s NOT IN (%s)", expr, top)
	case label == realOther:
		return fmt.Sprintf("%s = 'other'", expr)
	case notRecorded != "" && label == notRecorded:
		return fmt.Sprintf("%s = %s", expr, b.add(notRecorded))
	default:
		return fmt.Sprintf("%s = %s", expr, b.add(strings.ToLower(label)))
	}
}

func regionPredicate(b *argBuilder, label string, topN int) string {
	hasRegion := `NULLIF(TRIM(m.region), '') IS NOT NULL`
	p := foldedPredicate(b, regionExpr, label, realOtherRegionLabel, topLabels(regionExpr, topN, hasRegion), "")
	return hasRegion + " AND " + p
}

func utmPredicate(b *argBuilder, label string) string {
	return foldedPredicate(b, utmExpr, label, realOtherLabel, topLabels(utmExpr, maxUTMCampaigns, ""), notRecUTM)
}

// valuePredicate matches a task answer, the placeholder meaning "no answer".
// The chart counts a stored placeholder literal (a task update may save one)
// under the same segment as a missing value, so the placeholder matches both.
func valuePredicate(b *argBuilder, col, label, placeholder string) string {
	if label == placeholder {
		return "(" + col + " IS NULL OR " + col + " = " + b.add(label) + ")"
	}
	return col + " = " + b.add(label)
}

func (r *analyticsRepository) DashboardDrilldown(ctx context.Context, req domain.DashboardDrilldownRequest, rng domain.AnalyticsRange) ([]domain.DrilldownRegistration, int, error) {
	from, to := rangeBounds(rng)
	b := &argBuilder{}
	b.add(from)
	b.add(to)
	b.add(domain.TaskCodeEmailClassification)
	b.add(domain.TaskCodeEligibilityOutcome)

	var pred string
	switch req.Dimension {
	case domain.DrilldownRegion:
		pred = regionPredicate(b, req.Label, maxRegions)
	case domain.DrilldownEntryProduct:
		pred = "v.product_name = " + b.add(req.Label)
	case domain.DrilldownUTMCampaign:
		pred = utmPredicate(b, req.Label)
	case domain.DrilldownActivatedProduct:
		pred = "v.product_name = " + b.add(req.Label)
	case domain.DrilldownEmailClass:
		pred = valuePredicate(b, "ec.value_text", req.Label, "NOT_CLASSIFIED")
	case domain.DrilldownQualification:
		pred = valuePredicate(b, "oc.value_text", req.Label, "NOT_ASSESSED")
	case domain.DrilldownQualifiedByCampaign:
		pred = utmPredicate(b, req.Label)
		if req.Outcome == "NOT_ASSESSED" {
			pred += " AND (oc.value_text IS NULL OR oc.value_text NOT IN ('ELIGIBLE','MONITOR','EXCLUDED'))"
		} else if req.Outcome != "" {
			pred += " AND oc.value_text = " + b.add(req.Outcome)
		}
	case domain.DrilldownTrend:
		// The trend counts entry registrations that have a region, per UTC day.
		pred = "(op.registered_on AT TIME ZONE 'UTC')::date = " + b.add(req.Label) + "::date"
		if req.Series == "" {
			pred += " AND NULLIF(TRIM(m.region), '') IS NOT NULL"
		} else {
			// The trend names its folded remainder line realOtherRegionLabel, unlike
			// the region bars, which name it OTHER. A real region called "other" is
			// the plain lower-case "other" line there.
			series := req.Series
			if series == realOtherRegionLabel {
				series = otherLabel
			}
			pred += " AND " + regionPredicate(b, series, maxTrendRegions)
		}
	default:
		return nil, 0, fmt.Errorf("unknown drilldown dimension %q", req.Dimension)
	}

	// The count query below takes no page, and Postgres rejects an argument a
	// query never uses, so its arguments are taken before the page is added.
	countArgs := b.list()
	limit := b.add(req.Pagination.Limit)
	offset := b.add(req.Pagination.Offset)
	// The cohort every segment is cut from, shared by the page and its count.
	//
	// An activation is cut from its own cohort: the pairings whose console was first
	// opened in the period, not each organisation's entry registration.
	cohort := `op.registered_on BETWEEN $1 AND $2
		  ` + entryRegistrationOnly
	orderBy := `v.registered_on DESC, v.org_platform_id`
	if req.Dimension == domain.DrilldownActivatedProduct {
		cohort = `op.activated_on BETWEEN $1 AND $2`
		orderBy = `op.activated_on DESC, v.org_platform_id`
	}
	body := `
		FROM   plg_org_platform op
		JOIN   plg_org_platform_v v ON v.org_platform_id = op.id
		LEFT   JOIN plg_registration_metadata m ON m.org_platform_id = op.id
		` + taskValueJoin("$3", "ec") + `
		` + taskValueJoin("$4", "oc") + `
		WHERE  ` + cohort + `
		  AND  ` + pred + `
		`
	q := `
		SELECT v.org_platform_id, v.organization_id,
		       (SELECT o.moesif_company_id FROM plg_organization o WHERE o.id = v.organization_id),
		       v.product_id, v.product_code, v.product_name, v.registered_on,
		       v.lifecycle_stage::TEXT, v.lifecycle_stage_name,
		       NULLIF(TRIM(m.region), ''), m.utm_campaign, ec.value_text, oc.value_text,
		       COUNT(*) OVER()
		` + body + `
		ORDER  BY ` + orderBy + `
		LIMIT  ` + limit + ` OFFSET ` + offset

	rows, err := r.db.Query(ctx, q, b.list()...)
	if err != nil {
		return nil, 0, fmt.Errorf("dashboard drilldown: %w", err)
	}
	defer rows.Close()

	out := []domain.DrilldownRegistration{}
	total := 0
	for rows.Next() {
		var (
			it                         domain.DrilldownRegistration
			prodID, prodCode, prodName string
			registeredOn               time.Time
		)
		if err := rows.Scan(&it.OrgPlatformID, &it.OrganizationID, &it.MoesifCompanyID,
			&prodID, &prodCode, &prodName, &registeredOn,
			&it.LifecycleStage, &it.StageName,
			&it.Region, &it.UTMCampaign, &it.EmailClassification, &it.EligibilityOutcome, &total); err != nil {
			return nil, 0, fmt.Errorf("scan drilldown row: %w", err)
		}
		it.Product = productRef(prodID, prodCode, prodName)
		it.RegisteredOn = registeredOn
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	// The total rides on each row, so a page past the end has none to read it
	// from. Count the segment then, so the caller still learns how many match.
	if len(out) == 0 && req.Pagination.Offset > 0 {
		if err := r.db.QueryRow(ctx, "SELECT COUNT(*) "+body, countArgs...).Scan(&total); err != nil {
			return nil, 0, fmt.Errorf("count drilldown: %w", err)
		}
	}
	return out, total, nil
}

// EligibleCorporateRegistrations lists each organisation's entry registration in the
// period whose owner's email is classified CORPORATE and whose registration outcome is
// ELIGIBLE, newest first, with the total the period holds. It is the dashboard's own
// cohort (entryRegistrationOnly), read the way the drill-down reads it.
func (r *analyticsRepository) EligibleCorporateRegistrations(ctx context.Context, rng domain.AnalyticsRange, limit int) ([]domain.EligibleRegistration, int, error) {
	from, to := rangeBounds(rng)
	b := &argBuilder{}
	b.add(from)
	b.add(to)
	b.add(domain.TaskCodeEmailClassification)
	b.add(domain.TaskCodeEligibilityOutcome)
	corporate := b.add("CORPORATE")
	eligible := b.add("ELIGIBLE")
	lim := b.add(limit)

	q := `
		SELECT o.moesif_company_id, o.owner_user_id::TEXT, ` + organizationRegionSQL + `,
		       v.registered_on, v.product_name, m.utm_campaign, op.subscription_tier::TEXT,
		       COUNT(*) OVER()
		FROM   plg_org_platform op
		JOIN   plg_org_platform_v v ON v.org_platform_id = op.id
		JOIN   plg_organization o ON o.id = op.organization_id
		LEFT   JOIN plg_registration_metadata m ON m.org_platform_id = op.id
		` + taskValueJoin("$3", "ec") + `
		` + taskValueJoin("$4", "oc") + `
		WHERE  op.registered_on BETWEEN $1 AND $2
		  ` + entryRegistrationOnly + `
		  AND  ec.value_text = ` + corporate + `
		  AND  oc.value_text = ` + eligible + `
		ORDER  BY v.registered_on DESC, v.org_platform_id
		LIMIT  ` + lim

	rows, err := r.db.Query(ctx, q, b.list()...)
	if err != nil {
		return nil, 0, fmt.Errorf("eligible corporate registrations: %w", err)
	}
	defer rows.Close()

	out := []domain.EligibleRegistration{}
	total := 0
	for rows.Next() {
		var it domain.EligibleRegistration
		if err := rows.Scan(&it.MoesifCompanyID, &it.OwnerUserID, &it.Region, &it.RegisteredOn,
			&it.EntryProduct, &it.UTMCampaign, &it.SubscriptionTier, &total); err != nil {
			return nil, 0, fmt.Errorf("scan eligible registration: %w", err)
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}
