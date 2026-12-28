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
	"strconv"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// Every segment a chart draws must open as many registrations as the chart
// counted, including the folded OTHER bars. More distinct UTM campaigns and
// regions than the charts keep force the fold.
func TestDrilldownRowsEqualTheChartCountForEverySegment(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	analytics := NewAnalyticsRepository(pool)
	const owner = "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a5b"

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	for i := 0; i < maxUTMCampaigns+3; i++ {
		n := strconv.Itoa(i)
		meta := &domain.RegistrationMetadata{UTMCampaign: "dd-utm-" + n + "-" + suffix, Region: "dd-region-" + n + "-" + suffix}
		if _, err := ingest.Register(ctx, domain.Registration{CompanyID: "dd-company-" + n + "-" + suffix, UserID: owner, InitiatingProduct: "identity-platform", Metadata: meta}, nil); err != nil {
			t.Fatalf("register %d: %v", i, err)
		}
	}

	// Some organisations open consoles: one product it did not register on, one it did.
	for i, product := range []string{"api-platform", "api-platform", "identity-platform"} {
		if _, err := ingest.Register(ctx, domain.Registration{
			CompanyID: "dd-company-" + strconv.Itoa(i) + "-" + suffix, InitiatingProduct: product, ExistingOrganizationOnly: true,
		}, nil); err != nil {
			t.Fatalf("activate %d: %v", i, err)
		}
	}

	from := time.Now().UTC().AddDate(0, 0, -1)
	rng := domain.AnalyticsRange{From: &from}
	dash, err := analytics.Dashboard(ctx, rng)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}

	count := func(dimension, label, outcome string) int {
		t.Helper()
		_, total, err := analytics.DashboardDrilldown(ctx, domain.DashboardDrilldownRequest{
			Dimension: dimension, Label: label, Outcome: outcome, Pagination: domain.Pagination{Limit: 1},
		}, rng)
		if err != nil {
			t.Fatalf("drilldown %s %q: %v", dimension, label, err)
		}
		return total
	}
	check := func(dimension string, rows []domain.CountByLabel) {
		t.Helper()
		if len(rows) == 0 {
			t.Errorf("%s: the dashboard returned no rows to compare", dimension)
		}
		for _, r := range rows {
			if got := count(dimension, r.Label, ""); got != r.Count {
				t.Errorf("%s %q: table has %d, chart says %d", dimension, r.Label, got, r.Count)
			}
		}
	}
	check(domain.DrilldownRegion, dash.RegistrationsByRegion)
	check(domain.DrilldownEntryProduct, dash.RegistrationsByEntryProduct)
	check(domain.DrilldownUTMCampaign, dash.UTMCampaigns)
	check(domain.DrilldownEmailClass, dash.EmailClassification)
	check(domain.DrilldownQualification, dash.QualificationOverview)
	check(domain.DrilldownActivatedProduct, dash.ActivationsByProduct)
	activated := 0
	for _, r := range dash.ActivationsByProduct {
		activated += r.Count
	}
	if activated < 3 {
		t.Errorf("activations by product = %v, want at least the three the fixture opened", dash.ActivationsByProduct)
	}

	hasOther := func(rows []domain.CountByLabel) bool {
		for _, r := range rows {
			if r.Label == otherLabel {
				return true
			}
		}
		return false
	}
	if !hasOther(dash.UTMCampaigns) || !hasOther(dash.RegistrationsByRegion) {
		t.Fatalf("the fixture did not force the OTHER fold (utm %v, region %v)", dash.UTMCampaigns, dash.RegistrationsByRegion)
	}

	for _, q := range dash.QualifiedByCampaign {
		for outcome, want := range map[string]int{
			"ELIGIBLE": q.Eligible, "MONITOR": q.Monitor, "EXCLUDED": q.Excluded, "NOT_ASSESSED": q.NotAssessed,
		} {
			if got := count(domain.DrilldownQualifiedByCampaign, q.Label, outcome); got != want {
				t.Errorf("qualifiedByCampaign %q %s: table has %d, chart says %d", q.Label, outcome, got, want)
			}
		}
	}

	// The trend: the total line and each region line count what the table lists.
	ts := dash.RegistrationsOverTime
	for si, s := range ts.Series {
		series := s.Label
		if si == 0 {
			series = ""
		}
		for bi, bucket := range ts.Buckets {
			_, total, err := analytics.DashboardDrilldown(ctx, domain.DashboardDrilldownRequest{
				Dimension: domain.DrilldownTrend, Label: bucket, Series: series, Pagination: domain.Pagination{Limit: 1},
			}, rng)
			if err != nil {
				t.Fatalf("trend %s %q: %v", bucket, series, err)
			}
			if total != s.Counts[bi] {
				t.Errorf("trend %s %q: table has %d, chart says %d", bucket, s.Label, total, s.Counts[bi])
			}
		}
	}

	// A page past the end has no rows to carry the total, but still reports it.
	for _, r := range dash.UTMCampaigns {
		rows, total, err := analytics.DashboardDrilldown(ctx, domain.DashboardDrilldownRequest{
			Dimension: domain.DrilldownUTMCampaign, Label: r.Label, Pagination: domain.Pagination{Limit: 25, Offset: 1000},
		}, rng)
		if err != nil {
			t.Fatalf("past-end page %q: %v", r.Label, err)
		}
		if len(rows) != 0 || total != r.Count {
			t.Errorf("past-end page %q: %d rows, total %d, chart says %d", r.Label, len(rows), total, r.Count)
		}
		break
	}
}
