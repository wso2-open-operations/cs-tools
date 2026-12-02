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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// regionWindowYear hands every call of the dashboard test a year of its own (a window far from
// every other test's rows), so a repeat run in one process never counts the earlier one's signups.
var regionWindowYear atomic.Int32

// runTag makes a test's ids, names and window its own, so the test can run again in one process.
func runTag() string { return strconv.FormatInt(time.Now().UnixNano(), 36) }

// A signup's region is stored from the first event that carries one, kept when
// a later event has none or another value, and shown in the organisation detail.
func TestRegistrationRegionIsStoredAndKept(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	const owner = "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a6c"
	company := "region-company-" + runTag()

	// No region on the first event: the row exists for its UTM source only.
	first, err := ingest.Register(ctx, domain.Registration{
		CompanyID: company, UserID: owner, InitiatingProduct: "api-platform",
		Metadata: &domain.RegistrationMetadata{UTMSource: "google"},
	}, nil)
	if err != nil {
		t.Fatalf("first registration: %v", err)
	}
	region := func() string {
		d, err := NewOrganizationRepository(pool).Get(ctx, first.OrganizationID)
		if err != nil {
			t.Fatalf("get organization: %v", err)
		}
		if d.RegistrationMetadata == nil || d.RegistrationMetadata.Region == nil {
			return "<nil>"
		}
		return *d.RegistrationMetadata.Region
	}
	if got := region(); got != "<nil>" {
		t.Fatalf("region before any was sent = %q, want null", got)
	}

	// A later event fills it, with surrounding space and a NUL cleaned like any visit field.
	if _, err := ingest.Register(ctx, domain.Registration{
		CompanyID: company, UserID: owner, InitiatingProduct: "api-platform",
		Metadata: &domain.RegistrationMetadata{Region: "  us-east\x00 "},
	}, nil); err != nil {
		t.Fatalf("second registration: %v", err)
	}
	if got := region(); got != "us-east" {
		t.Errorf("region = %q, want us-east", got)
	}

	// A known region is kept: an event with none, or another one, changes nothing.
	for _, m := range []*domain.RegistrationMetadata{
		{UTMMedium: "cpc"},
		{Region: "eu-west"},
	} {
		if _, err := ingest.Register(ctx, domain.Registration{
			CompanyID: company, UserID: owner, InitiatingProduct: "api-platform", Metadata: m,
		}, nil); err != nil {
			t.Fatalf("later registration: %v", err)
		}
	}
	if got := region(); got != "us-east" {
		t.Errorf("region after later events = %q, want us-east kept", got)
	}
}

// registrationsByRegion counts entry registrations that have a region, lower-cases,
// keeps the 10 busiest and adds the rest together as OTHER, so the rows sum to the
// period's entry registrations with a region.
func TestDashboardRegistrationsByRegion(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	const owner = "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a7d"

	// A window of its own, away from every other test's rows.
	tag := runTag()
	base := time.Date(2100+int(regionWindowYear.Add(1)), 3, 1, 0, 0, 0, 0, time.UTC)
	from, to := base.Add(-time.Hour), base.AddDate(0, 0, 10)
	at := func(h int) *domain.SourceTime {
		return &domain.SourceTime{Time: base.Add(time.Duration(h) * time.Hour)}
	}

	register := func(company, product, region string, h int) {
		t.Helper()
		in := domain.Registration{CompanyID: company, UserID: owner, InitiatingProduct: product, CreatedOn: at(h)}
		if region != "" {
			in.Metadata = &domain.RegistrationMetadata{Region: region}
		}
		if _, err := ingest.Register(ctx, in, nil); err != nil {
			t.Fatalf("register %s: %v", company, err)
		}
	}
	// Two signups in "R01" (upper case in the feed), eleven more regions of one each
	// (twelve distinct in all), and one with no region (left out of the chart and the trend): 14 entry registrations.
	register("region-dash-00-"+tag, "identity-platform", "R01", 0)
	register("region-dash-01-"+tag, "identity-platform", "R01", 1)
	for i := 2; i <= 12; i++ {
		register(fmt.Sprintf("region-dash-%02d-%s", i, tag), "identity-platform", fmt.Sprintf("r%02d", i), i)
	}
	register("region-dash-none-"+tag, "identity-platform", "", 13)
	// A later registration of the first organisation is not an entry registration.
	register("region-dash-00-"+tag, "api-platform", "zz-later", 20)

	got, err := NewAnalyticsRepository(pool).Dashboard(ctx, domain.AnalyticsRange{From: &from, To: &to})
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	rows := got.RegistrationsByRegion
	if len(rows) != maxRegions+1 {
		t.Fatalf("rows = %d (%+v), want %d: the 10 busiest and OTHER", len(rows), rows, maxRegions+1)
	}
	if rows[0].Label != "r01" || rows[0].Count != 2 {
		t.Errorf("first row = %+v, want r01 with 2", rows[0])
	}
	if last := rows[len(rows)-1]; last.Label != otherLabel || last.Count != 2 {
		t.Errorf("last row = %+v, want OTHER with the 2 rows past the 10th", last)
	}
	sum := 0
	for _, r := range rows {
		sum += r.Count
		if r.Label == "zz-later" {
			t.Errorf("a non-entry registration is counted: %+v", r)
		}
	}
	if sum != 13 {
		t.Errorf("rows add up to %d, want the 13 entry registrations that have a region", sum)
	}

	// The trend draws the day's total, then the 5 busiest regions and one OTHER line for the rest.
	tr := got.RegistrationsOverTime
	if len(tr.Series) != 1+maxTrendRegions+1 {
		t.Fatalf("trend series = %d (%+v), want the total, %d regions and OTHER", len(tr.Series), tr.Series, maxTrendRegions)
	}
	if tr.Series[0].Label != "Choreo Cloud Registrations" || tr.Series[1].Label != "r01" || tr.Series[len(tr.Series)-1].Label != realOtherRegionLabel {
		t.Errorf("trend series order = %v", []string{tr.Series[0].Label, tr.Series[1].Label, tr.Series[len(tr.Series)-1].Label})
	}
	for i := range tr.Buckets {
		parts := 0
		for _, s := range tr.Series[1:] {
			parts += s.Counts[i]
		}
		if parts != tr.Series[0].Counts[i] {
			t.Errorf("%s: region lines add up to %d, total is %d", tr.Buckets[i], parts, tr.Series[0].Counts[i])
		}
	}
	// The signup with no region is left out of the trend: 13 of the 14.
	if day := base.Format("2006-01-02"); tr.Series[0].Counts[1] != 13 || tr.Buckets[1] != day {
		t.Errorf("trend on %s = %v, want the 13 entry registrations that have a region", day, tr.Series[0].Counts)
	}
	for _, s := range tr.Series {
		if s.Label == "NOT_RECORDED" {
			t.Errorf("the trend draws a NOT_RECORDED line: %+v", s)
		}
	}

	// A signup with no region is left out of the chart: narrow the window to that one.
	nf, nt := base.Add(13*time.Hour-time.Minute), base.Add(13*time.Hour+time.Minute)
	only, err := NewAnalyticsRepository(pool).Dashboard(ctx, domain.AnalyticsRange{From: &nf, To: &nt})
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(only.RegistrationsByRegion) != 0 {
		t.Errorf("a signup with no region = %+v, want no rows", only.RegistrationsByRegion)
	}
}

// The free-text query matches the Cloud organisation id only, in both lists:
// part of it, in any case; never a name, an email or the owner's user id.
func TestSearchQueryMatchesCloudOrganisationIDOnly(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	const owner = "019a2b3c-4d5e-7f60-8a9b-0c1d2e3f4a8e"
	tag := runTag()
	word := "zebra" + tag
	cloudID := "Qsearch-Cloud-Org-Id-" + tag
	name := "Qsearch " + word + " Holdings"
	email := "qsearch." + word + "@example.com"

	idOnly, err := ingest.Register(ctx, domain.Registration{
		CompanyID: cloudID, UserID: owner, InitiatingProduct: "api-platform",
	}, nil)
	if err != nil {
		t.Fatalf("cloud registration: %v", err)
	}
	// A named, non-Cloud organisation whose name and email hold the words searched for.
	named, err := ingest.Register(ctx, domain.Registration{
		CompanyID: "qsearch-named-co-" + tag, OrganizationName: name, RegisteredEmail: email,
		InitiatedPlatform: "IAM",
	}, nil)
	if err != nil {
		t.Fatalf("named registration: %v", err)
	}

	orgs := NewOrganizationRepository(pool)
	regs := NewOrgPlatformRepository(pool, nil)
	listed := func(query string) (orgIDs, regIDs map[string]bool) {
		t.Helper()
		f := domain.OrganizationSearchFilters{Query: query}
		page := domain.Pagination{Limit: 100}
		os, ot, err := orgs.Search(ctx, domain.SearchOrganizationsRequest{Filters: f, Pagination: page})
		if err != nil {
			t.Fatalf("search organisations %q: %v", query, err)
		}
		rs, rt, err := regs.SearchRegistrations(ctx, domain.SearchRegistrationsRequest{Filters: f, Pagination: page})
		if err != nil {
			t.Fatalf("search registrations %q: %v", query, err)
		}
		orgIDs, regIDs = map[string]bool{}, map[string]bool{}
		for _, o := range os {
			orgIDs[o.ID] = true
		}
		for _, r := range rs {
			regIDs[r.OrganizationID] = true
		}
		if ot != len(orgIDs) || rt != len(regIDs) {
			t.Errorf("query %q: totals %d and %d disagree with the rows %d and %d", query, ot, rt, len(orgIDs), len(regIDs))
		}
		return orgIDs, regIDs
	}

	// A part of the id, in another case, finds the organisation in both lists.
	for _, q := range []string{strings.ToLower(cloudID), "CLOUD-ORG-ID", "Id-" + tag} {
		o, r := listed(q)
		if !o[idOnly.OrganizationID] || !r[idOnly.OrganizationID] {
			t.Errorf("query %q: organisations found = %v, registrations found = %v; want the cloud organisation in both", q, o[idOnly.OrganizationID], r[idOnly.OrganizationID])
		}
	}

	// The name, the email and the owner's user id are not searched; the separate filters still do.
	for _, q := range []string{word, name, email, owner, "0c1d2e3f4a8e"} {
		o, r := listed(q)
		if len(o) != 0 || len(r) != 0 {
			t.Errorf("query %q matched %d organisations and %d registrations, want none", q, len(o), len(r))
		}
	}
	byName, _, err := orgs.Search(ctx, domain.SearchOrganizationsRequest{
		Filters: domain.OrganizationSearchFilters{OrganizationName: word}, Pagination: domain.Pagination{Limit: 100}})
	if err != nil || len(byName) != 1 || byName[0].ID != named.OrganizationID {
		t.Errorf("the organizationName filter found %+v (err %v), want the named organisation", byName, err)
	}
}

// The identities the reveal reads carry the organisation's region (its earliest
// registration that has one, lower-cased), which picks the Cloud endpoint.
func TestOrganizationIdentitiesCarryTheRegion(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	tag := runTag()
	base := time.Now().UTC().Add(-time.Hour)
	at := func(m int) *domain.SourceTime {
		return &domain.SourceTime{Time: base.Add(time.Duration(m) * time.Minute)}
	}

	register := func(company, product, region string, m int) {
		t.Helper()
		in := domain.Registration{CompanyID: company, InitiatingProduct: product, CreatedOn: at(m)}
		if region != "" {
			in.Metadata = &domain.RegistrationMetadata{Region: region}
		}
		if _, err := ingest.Register(ctx, in, nil); err != nil {
			t.Fatalf("register %s: %v", company, err)
		}
	}
	orgID := func(company string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `SELECT id::TEXT FROM plg_organization WHERE moesif_company_id = $1`, company).Scan(&id); err != nil {
			t.Fatalf("find %s: %v", company, err)
		}
		return id
	}
	// The first registration has no region and a later one has: the later one answers.
	later, none, first := "identity-later-"+tag, "identity-none-"+tag, "identity-first-"+tag
	register(later, "identity-platform", "", 0)
	register(later, "api-platform", "EU", 5)
	register(none, "identity-platform", "", 0)
	register(first, "identity-platform", "US", 0)
	register(first, "api-platform", "eu", 5)

	got, err := NewOrganizationRepository(pool).Identities(ctx, []string{orgID(later), orgID(none), orgID(first)})
	if err != nil {
		t.Fatalf("identities: %v", err)
	}
	want := map[string]string{orgID(later): "eu", orgID(first): "us"}
	for _, it := range got {
		switch w, ok := want[it.OrganizationID]; {
		case ok && (it.Region == nil || *it.Region != w):
			t.Errorf("%s region = %v, want %s", it.OrganizationID, it.Region, w)
		case !ok && it.Region != nil:
			t.Errorf("%s region = %q, want none", it.OrganizationID, *it.Region)
		}
	}
	if len(got) != 3 {
		t.Errorf("identities = %d, want 3", len(got))
	}
}
