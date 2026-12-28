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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The weekly report lists the entry registrations whose owner is CORPORATE and whose
// outcome is ELIGIBLE, and none that is only one of the two.
func TestEligibleCorporateRegistrationsListsOnlyBoth(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	analytics := NewAnalyticsRepository(pool)
	const owner = "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a7d"
	tag := runTag()

	companies := map[string][2]string{ // company -> email class, outcome
		"elig-both-" + tag:      {"CORPORATE", "ELIGIBLE"},
		"elig-monitor-" + tag:   {"CORPORATE", "MONITOR"},
		"elig-personal-" + tag:  {"PERSONAL", "ELIGIBLE"},
		"elig-unclassed-" + tag: {"", ""},
	}
	for company, v := range companies {
		res, err := ingest.Register(ctx, domain.Registration{
			CompanyID: company, UserID: owner, InitiatingProduct: "identity-platform",
			Metadata: &domain.RegistrationMetadata{UTMCampaign: "launch-" + tag, Region: "EU"},
		}, nil)
		if err != nil {
			t.Fatalf("register %s: %v", company, err)
		}
		if v[0] == "" {
			continue
		}
		seedValidationRun(t, *res.OrgPlatformID, "IAM", map[string]string{
			domain.TaskCodeEmailClassification: v[0], domain.TaskCodeEligibilityOutcome: v[1],
		})
	}

	from := time.Now().UTC().AddDate(0, 0, -1)
	rows, total, err := analytics.EligibleCorporateRegistrations(ctx, domain.AnalyticsRange{From: &from}, 1000)
	if err != nil {
		t.Fatalf("eligible corporate registrations: %v", err)
	}
	byCompany := map[string]domain.EligibleRegistration{}
	for _, r := range rows {
		if r.MoesifCompanyID != nil {
			byCompany[*r.MoesifCompanyID] = r
		}
	}
	for company, v := range companies {
		_, listed := byCompany[company]
		if want := v[0] == "CORPORATE" && v[1] == "ELIGIBLE"; listed != want {
			t.Errorf("%s (%v) listed = %v, want %v", company, v, listed, want)
		}
	}
	got := byCompany["elig-both-"+tag]
	if got.OwnerUserID == nil || *got.OwnerUserID != owner || got.Region == nil || *got.Region != "eu" ||
		got.UTMCampaign == nil || *got.UTMCampaign != "launch-"+tag || got.EntryProduct == "" {
		t.Errorf("row = %+v, want the owner id, a lower-cased region, the campaign and entry product", got)
	}
	if total < 1 || total != len(rows) {
		t.Errorf("total %d for %d rows, want them equal (the limit was not reached)", total, len(rows))
	}

	// The limit cuts the rows, not the total.
	capped, cappedTotal, err := analytics.EligibleCorporateRegistrations(ctx, domain.AnalyticsRange{From: &from}, 1)
	if err != nil || len(capped) != 1 || cappedTotal != total {
		t.Errorf("limit 1 = %d rows, total %d (%v), want 1 row and total %d", len(capped), cappedTotal, err, total)
	}
}
