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
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func raise() Request {
	limit := int64(40000)
	return Request{ID: "r2", Number: "WCR0000009", Type: TypeRaiseAICreditLimit, TargetID: "org-1",
		Reason: strp("https://example.com/T-1 PoC this month"), CreditLimit: &limit, CreditLimitExpiresOn: strp("2030-11-30")}
}

func TestBillingApplier_RaiseAICreditLimit(t *testing.T) {
	f := newFakeBilling(t)
	if err := (BillingApplier{Client: f.client(t)}).Apply(actx(), raise(), nil); err != nil {
		t.Fatal(err)
	}
	want := CreditOverride{Metric: "console_agent_ai_credits", Product: "wso2cloud", Operation: "replace", OverrideLimit: 40000,
		ExpiresAt: "2030-11-30T23:59:59Z", Reason: "CSM portal request WCR0000009: https://example.com/T-1 PoC this month"}
	if len(f.overrides) != 1 || f.overrides[0] != want {
		t.Fatalf("override %+v", f.overrides)
	}
	if len(f.actingUsers) != 1 || f.actingUsers[0] != "user-1" {
		t.Fatalf("acting users %v", f.actingUsers)
	}
	// Nothing about subscriptions or billing accounts is touched.
	if f.created != 0 || len(f.updates) != 0 {
		t.Fatalf("created %d, updates %d", f.created, len(f.updates))
	}
}

func TestBillingApplier_RaiseRefusals(t *testing.T) {
	t.Run("a 409 keeps WSO2 Cloud's reason", func(t *testing.T) {
		f := newFakeBilling(t)
		f.overrideStatus, f.overrideBody = http.StatusConflict, `{"message":"override exceeds the allowed maximum"}`
		var apiErr *APIError
		err := (BillingApplier{Client: f.client(t)}).Apply(actx(), raise(), nil)
		if !errors.As(err, &apiErr) || apiErr.Message != "override exceeds the allowed maximum" {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("no allowance or end date, no call", func(t *testing.T) {
		for _, change := range []func(*Request){
			func(r *Request) { r.CreditLimit = nil },
			func(r *Request) { r.CreditLimitExpiresOn = strp("30/11/2030") },
		} {
			f := newFakeBilling(t)
			req := raise()
			change(&req)
			if err := (BillingApplier{Client: f.client(t)}).Apply(actx(), req, nil); err == nil || len(f.overrides) != 0 {
				t.Fatalf("got %v, overrides %d", err, len(f.overrides))
			}
		}
	})
}

func TestRegionalBilling_RaisesInTheRequestsRegion(t *testing.T) {
	b, fakes := twoRegions(t)
	req := raise()
	req.Region = strp("eu")
	if err := b.Apply(actx(), req, nil); err != nil {
		t.Fatal(err)
	}
	if len(fakes["eu"].overrides) != 1 || len(fakes["us"].overrides) != 0 {
		t.Fatalf("eu %d, us %d", len(fakes["eu"].overrides), len(fakes["us"].overrides))
	}
}

func TestBillingClient_ListMetricOrganizations(t *testing.T) {
	f := newFakeBilling(t)
	f.usageBody = `{"period_start":"2026-12-01T00:00:00Z","unit":"credits","total":"212","items":[
		{"org_id":"org-1","used":20000,"limit":20000,"is_exceeded":true,"plan_code":"free"},
		{"org_id":"org-2","org_name":"Acme","used":"38200","limit":40000,"plan_code":"free",
		 "override":{"id":"ov-1","operation":"replace","override_limit":40000,"expires_at":"2099-11-30T23:59:59Z"}},
		{"used":1}]}`
	page, err := f.client(t).ListMetricOrganizations(actx(), AICreditsMetric, PeriodPrevious, 25, 50)
	if err != nil {
		t.Fatal(err)
	}
	if f.usageQuery != "limit=25&offset=50&period=previous" {
		t.Fatalf("query %q", f.usageQuery)
	}
	if page.Total != 212 || page.Unit != "credits" || page.PeriodStart != "2026-12-01T00:00:00Z" || len(page.Organizations) != 2 {
		t.Fatalf("page %+v", page)
	}
	first, second := page.Organizations[0], page.Organizations[1]
	if first.OrganizationID != "org-1" || first.Used != 20000 || !first.Exceeded || first.PlanCode != "free" || first.Override != nil {
		t.Fatalf("first %+v", first)
	}
	if second.OrganizationName != "Acme" || second.Used != 38200 || second.Override == nil ||
		second.Override.Limit != 40000 || !second.Override.Active {
		t.Fatalf("second %+v (override %+v)", second, second.Override)
	}
}

func TestBillingClient_MetricStats(t *testing.T) {
	f := newFakeBilling(t)
	f.statsBody = `{"usage_stats":{"total_usage":"1284600","organizations_tracked":212,"over_soft_limit":9,"over_hard_limit":1}}`
	stats, err := f.client(t).MetricStats(actx(), AICreditsMetric, PeriodCurrent)
	if err != nil {
		t.Fatal(err)
	}
	if stats != (AICreditStats{TotalUsage: 1284600, OrganizationsTracked: 212, AtSoftLimit: 9, AtHardLimit: 1}) {
		t.Fatalf("stats %+v", stats)
	}
	f.statsBody = `{}`
	if _, err := f.client(t).MetricStats(actx(), AICreditsMetric, PeriodCurrent); err == nil {
		t.Fatal("an answer with no usage_stats was accepted")
	}
}

func TestBillingClient_ListEntitlementOverrides(t *testing.T) {
	f := newFakeBilling(t)
	f.overridesBody = `{"data":[
		{"id":"ov-1","metric":"console_agent_ai_credits","operation":"replace","override_limit":40000,"expires_at":"2026-11-30T23:59:59Z","reason":"PoC"},
		{"id":"ov-2","metric_code":"console_agent_ai_credits","override_limit":"60000","expires_at":"2026-12-31T23:59:59Z"},
		{"id":"ov-3","metric":"alert_rules","override_limit":500},
		{"id":"ov-4","metric":"console_agent_ai_credits","override_limit":1,"status":"deleted"}]}`
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	c := f.client(t)
	got, err := c.ListEntitlementOverrides(actx(), "org-1", AICreditsMetric, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Active || !got[1].Active || got[1].Limit != 60000 || got[2].Active {
		t.Fatalf("overrides %+v", got)
	}
}

func TestDryRunAICredits(t *testing.T) {
	page, err := dryRunAICredits{}.ListAICredits(context.Background(), "us", PeriodCurrent, 2, 4)
	if err != nil || page.Total != 5 || len(page.Organizations) != 1 {
		t.Fatalf("page %+v, %v", page, err)
	}
	stats, _ := dryRunAICredits{}.AICreditStats(context.Background(), "us", PeriodCurrent)
	if stats.OrganizationsTracked != 5 || stats.AtHardLimit != 1 || stats.AtSoftLimit != 4 {
		t.Fatalf("stats %+v", stats)
	}
}
