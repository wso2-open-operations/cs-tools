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

package wso2cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The console agent's AI credits: a usage metric of the private wso2cloud
// billing product (1 credit = USD 0.001 of model cost), with a monthly
// allowance per plan that support can raise with an entitlement override.
const (
	AICreditsMetric  = "console_agent_ai_credits"
	AICreditsProduct = "wso2cloud"
)

// Usage periods of the per-organization list and stats.
const (
	PeriodCurrent  = "current"
	PeriodPrevious = "previous"
)

// MaxAICreditsPage is the most organizations one page of the list asks for.
const MaxAICreditsPage = 100

// AICreditUsage is one organization's AI credit usage in a period.
type AICreditUsage struct {
	OrganizationID string `json:"organizationId"`
	// OrganizationName is set only when billing returns one.
	OrganizationName string `json:"organizationName,omitempty"`
	Used             int64  `json:"used"`
	// Limit is the effective allowance: the plan's, or the active override's.
	Limit    int64  `json:"limit"`
	Exceeded bool   `json:"exceeded"`
	PlanCode string `json:"planCode,omitempty"`
	// Override is set only when billing returns the active override with the list.
	Override *AICreditOverride `json:"override,omitempty"`
}

// AICreditUsagePage is a page of the per-organization list, highest percent used first.
type AICreditUsagePage struct {
	PeriodStart   string          `json:"periodStart,omitempty"`
	Unit          string          `json:"unit,omitempty"`
	Organizations []AICreditUsage `json:"organizations"`
	Total         int             `json:"total"`
}

// AICreditStats are the period's totals across organizations.
type AICreditStats struct {
	TotalUsage           int64 `json:"totalUsage"`
	OrganizationsTracked int64 `json:"organizationsTracked"`
	// AtSoftLimit are the organizations at 80 % of their allowance or more.
	AtSoftLimit int64 `json:"atSoftLimit"`
	// AtHardLimit are the organizations that used it all.
	AtHardLimit int64 `json:"atHardLimit"`
}

// AICreditOverride is an entitlement override of the AI credits metric.
type AICreditOverride struct {
	ID        string `json:"id,omitempty"`
	Operation string `json:"operation,omitempty"`
	Limit     int64  `json:"limit"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	Reason    string `json:"reason,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	CreatedBy string `json:"createdBy,omitempty"`
	Active    bool   `json:"active"`
}

// CreditOverride is the body of a new entitlement override. "replace" makes
// OverrideLimit the whole allowance until ExpiresAt; billing keeps one active
// override per organization and metric, and a new one ends the current one.
type CreditOverride struct {
	Metric        string `json:"metric"`
	Product       string `json:"product"`
	Operation     string `json:"operation"`
	OverrideLimit int64  `json:"override_limit"`
	ExpiresAt     string `json:"expires_at"`
	Reason        string `json:"reason"`
}

// ListMetricOrganizations returns a page of the organizations' usage of a
// metric in a period (GET /metrics/{metric}/organizations, scope
// billing-admin:organizations:read).
func (c *BillingClient) ListMetricOrganizations(ctx context.Context, metric, period string, limit, offset int) (AICreditUsagePage, error) {
	q := url.Values{"period": {period}, "limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
	var raw json.RawMessage
	if err := c.call(ctx, http.MethodGet, "/metrics/"+url.PathEscape(metric)+"/organizations?"+q.Encode(), nil, &raw); err != nil {
		return AICreditUsagePage{}, err
	}
	return parseUsagePage(raw)
}

// MetricStats returns a metric's totals in a period (GET /metrics/{metric}/stats,
// scope billing-admin:organizations:read).
func (c *BillingClient) MetricStats(ctx context.Context, metric, period string) (AICreditStats, error) {
	var raw json.RawMessage
	if err := c.call(ctx, http.MethodGet, "/metrics/"+url.PathEscape(metric)+"/stats?"+url.Values{"period": {period}}.Encode(), nil, &raw); err != nil {
		return AICreditStats{}, err
	}
	return parseStats(raw)
}

// ListEntitlementOverrides returns an organization's overrides of a metric,
// active and ended (GET /organizations/{org_id}/entitlement-overrides, scope
// billing-admin:organizations:read).
func (c *BillingClient) ListEntitlementOverrides(ctx context.Context, orgID, metric string, now time.Time) ([]AICreditOverride, error) {
	var raw json.RawMessage
	if err := c.call(ctx, http.MethodGet, "/organizations/"+url.PathEscape(orgID)+"/entitlement-overrides", nil, &raw); err != nil {
		return nil, err
	}
	return parseOverrides(raw, metric, now)
}

// CreateEntitlementOverride creates an override for an organization
// (POST /organizations/{org_id}/entitlement-overrides, scope
// billing-admin:entitlement-overrides:manage). Billing evaluates the
// organization again at once.
func (c *BillingClient) CreateEntitlementOverride(ctx context.Context, orgID string, override CreditOverride) error {
	return c.call(ctx, http.MethodPost, "/organizations/"+url.PathEscape(orgID)+"/entitlement-overrides", override, nil)
}

// flexInt reads a count that billing sends as a number or as a string of digits.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("not a number: %s", s)
	}
	*f = flexInt(v)
	return nil
}

// overrideWire is one override as billing returns it. The list's schema was not
// available when this was written, so the usual spellings are all accepted.
type overrideWire struct {
	ID            string  `json:"id"`
	Metric        string  `json:"metric"`
	MetricCode    string  `json:"metric_code"`
	Operation     string  `json:"operation"`
	OverrideLimit flexInt `json:"override_limit"`
	Limit         flexInt `json:"limit"`
	ExpiresAt     string  `json:"expires_at"`
	EndedAt       string  `json:"ended_at"`
	Reason        string  `json:"reason"`
	CreatedAt     string  `json:"created_at"`
	CreatedBy     string  `json:"created_by"`
	Status        string  `json:"status"`
	Active        *bool   `json:"is_active"`
}

func (w overrideWire) toOverride(now time.Time) AICreditOverride {
	o := AICreditOverride{
		ID: w.ID, Operation: w.Operation, Limit: int64(w.OverrideLimit), ExpiresAt: w.ExpiresAt,
		Reason: w.Reason, CreatedAt: w.CreatedAt, CreatedBy: w.CreatedBy,
	}
	if o.Limit == 0 {
		o.Limit = int64(w.Limit)
	}
	switch {
	case w.Active != nil:
		o.Active = *w.Active
	case w.Status != "":
		o.Active = strings.EqualFold(w.Status, "active")
	default:
		expires, err := time.Parse(time.RFC3339, w.ExpiresAt)
		o.Active = w.EndedAt == "" && (w.ExpiresAt == "" || (err == nil && expires.After(now)))
	}
	return o
}

func parseUsagePage(raw json.RawMessage) (AICreditUsagePage, error) {
	var page struct {
		PeriodStart string          `json:"period_start"`
		Unit        string          `json:"unit"`
		Items       json.RawMessage `json:"items"`
		Total       flexInt         `json:"total"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return AICreditUsagePage{}, fmt.Errorf("decode usage list: %w", err)
	}
	var rows []struct {
		OrgID      string        `json:"org_id"`
		OrgName    string        `json:"org_name"`
		OrgHandle  string        `json:"org_handle"`
		Used       flexInt       `json:"used"`
		Limit      flexInt       `json:"limit"`
		IsExceeded bool          `json:"is_exceeded"`
		PlanCode   string        `json:"plan_code"`
		Override   *overrideWire `json:"override"`
	}
	if len(bytes.TrimSpace(page.Items)) > 0 {
		if err := json.Unmarshal(page.Items, &rows); err != nil {
			return AICreditUsagePage{}, fmt.Errorf("decode usage list items: %w", err)
		}
	}
	out := AICreditUsagePage{PeriodStart: page.PeriodStart, Unit: page.Unit, Total: int(page.Total), Organizations: make([]AICreditUsage, 0, len(rows))}
	now := time.Now()
	for _, r := range rows {
		if r.OrgID == "" {
			continue
		}
		u := AICreditUsage{
			OrganizationID: r.OrgID, OrganizationName: r.OrgName, Used: int64(r.Used), Limit: int64(r.Limit),
			Exceeded: r.IsExceeded, PlanCode: r.PlanCode,
		}
		if u.OrganizationName == "" {
			u.OrganizationName = r.OrgHandle
		}
		if r.Override != nil {
			o := r.Override.toOverride(now)
			u.Override = &o
		}
		out.Organizations = append(out.Organizations, u)
	}
	return out, nil
}

func parseStats(raw json.RawMessage) (AICreditStats, error) {
	var body struct {
		UsageStats *struct {
			TotalUsage           flexInt `json:"total_usage"`
			OrganizationsTracked flexInt `json:"organizations_tracked"`
			OverSoftLimit        flexInt `json:"over_soft_limit"`
			OverHardLimit        flexInt `json:"over_hard_limit"`
		} `json:"usage_stats"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return AICreditStats{}, fmt.Errorf("decode usage stats: %w", err)
	}
	if body.UsageStats == nil {
		return AICreditStats{}, errors.New("decode usage stats: no usage_stats in the answer")
	}
	s := body.UsageStats
	return AICreditStats{
		TotalUsage: int64(s.TotalUsage), OrganizationsTracked: int64(s.OrganizationsTracked),
		AtSoftLimit: int64(s.OverSoftLimit), AtHardLimit: int64(s.OverHardLimit),
	}, nil
}

func parseOverrides(raw json.RawMessage, metric string, now time.Time) ([]AICreditOverride, error) {
	var rows []overrideWire
	if err := unwrapList(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode entitlement overrides: %w", err)
	}
	out := make([]AICreditOverride, 0, len(rows))
	for _, r := range rows {
		m := r.Metric
		if m == "" {
			m = r.MetricCode
		}
		if m != metric {
			continue
		}
		out = append(out, r.toOverride(now))
	}
	return out, nil
}

// AICreditsReader reads the console agent's AI credit usage in a WSO2 Cloud
// region. An empty region means this deployment's only region.
type AICreditsReader interface {
	ListAICredits(ctx context.Context, region, period string, limit, offset int) (AICreditUsagePage, error)
	AICreditStats(ctx context.Context, region, period string) (AICreditStats, error)
	ListAICreditOverrides(ctx context.Context, region, orgID string) ([]AICreditOverride, error)
}

// ListAICredits reads a page of the per-organization list in a region.
func (b regionalBilling) ListAICredits(ctx context.Context, region, period string, limit, offset int) (AICreditUsagePage, error) {
	r, err := PickRegion(region, b.regions)
	if err != nil {
		return AICreditUsagePage{}, err
	}
	return b.clients[r].ListMetricOrganizations(ctx, AICreditsMetric, period, limit, offset)
}

// AICreditStats reads the totals in a region.
func (b regionalBilling) AICreditStats(ctx context.Context, region, period string) (AICreditStats, error) {
	r, err := PickRegion(region, b.regions)
	if err != nil {
		return AICreditStats{}, err
	}
	return b.clients[r].MetricStats(ctx, AICreditsMetric, period)
}

// ListAICreditOverrides reads an organization's AI credit overrides in a region.
func (b regionalBilling) ListAICreditOverrides(ctx context.Context, region, orgID string) ([]AICreditOverride, error) {
	r, err := PickRegion(region, b.regions)
	if err != nil {
		return nil, err
	}
	return b.clients[r].ListEntitlementOverrides(ctx, orgID, AICreditsMetric, time.Now())
}

// notConnectedAICredits answers every read with ErrNotConnected.
type notConnectedAICredits struct{}

func (notConnectedAICredits) ListAICredits(context.Context, string, string, int, int) (AICreditUsagePage, error) {
	return AICreditUsagePage{}, ErrNotConnected
}

func (notConnectedAICredits) AICreditStats(context.Context, string, string) (AICreditStats, error) {
	return AICreditStats{}, ErrNotConnected
}

func (notConnectedAICredits) ListAICreditOverrides(context.Context, string, string) ([]AICreditOverride, error) {
	return nil, ErrNotConnected
}

// dryRunAICredits gives sample usage, so the page can be tried on a local
// stack. Never in a real deployment: these organizations do not exist.
type dryRunAICredits struct{}

var dryRunAICreditRows = []AICreditUsage{
	{OrganizationID: "0f6c1a52-5b1e-4c39-9a51-2d7e1f3b8a01", Used: 20000, Limit: 20000, Exceeded: true, PlanCode: "free"},
	{OrganizationID: "7b2d0c3e-1a4f-4e8b-9c5d-6e7f8a9b0c1d", Used: 96400, Limit: 100000, PlanCode: "enterprise"},
	{OrganizationID: "3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f", Used: 38200, Limit: 40000, PlanCode: "free"},
	{OrganizationID: "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d", Used: 41100, Limit: 50000, PlanCode: "growth"},
	{OrganizationID: "1e2f3a4b-5c6d-4e7f-8a9b-0c1d2e3f4a5b", Used: 4750, Limit: 20000, PlanCode: "free"},
}

func (dryRunAICredits) ListAICredits(ctx context.Context, region, period string, limit, offset int) (AICreditUsagePage, error) {
	slog.WarnContext(ctx, "wso2 cloud: dry run, sample AI credit usage returned", "region", region, "period", period)
	page := AICreditUsagePage{Unit: "credits", Total: len(dryRunAICreditRows), Organizations: []AICreditUsage{}}
	if offset < len(dryRunAICreditRows) {
		end := min(offset+limit, len(dryRunAICreditRows))
		page.Organizations = append(page.Organizations, dryRunAICreditRows[offset:end]...)
	}
	return page, nil
}

func (dryRunAICredits) AICreditStats(context.Context, string, string) (AICreditStats, error) {
	var s AICreditStats
	for _, r := range dryRunAICreditRows {
		s.TotalUsage += r.Used
		s.OrganizationsTracked++
		if r.Used*100 >= r.Limit*80 {
			s.AtSoftLimit++
		}
		if r.Exceeded {
			s.AtHardLimit++
		}
	}
	return s, nil
}

func (dryRunAICredits) ListAICreditOverrides(context.Context, string, string) ([]AICreditOverride, error) {
	return []AICreditOverride{}, nil
}
