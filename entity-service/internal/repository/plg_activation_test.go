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

// A product activation (a console event) adds its product to an organisation that has
// already registered and never creates one: its entry product would be wrong.
func TestActivationAddsAProductButNeverCreatesTheOrganisation(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	tag := runTag()
	known, unknown := "activation-known-"+tag, "activation-unknown-"+tag
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond) // what timestamptz keeps
	at := func(m int) *domain.SourceTime {
		return &domain.SourceTime{Time: base.Add(time.Duration(m) * time.Minute)}
	}

	if _, err := ingest.Register(ctx, domain.Registration{CompanyID: known, InitiatingProduct: "identity-platform", CreatedOn: at(0)}, nil); err != nil {
		t.Fatalf("register: %v", err)
	}
	activate := func(company, product string, m int) *domain.IngestResult {
		t.Helper()
		res, err := ingest.Register(ctx, domain.Registration{
			CompanyID: company, InitiatingProduct: product, CreatedOn: at(m), ExistingOrganizationOnly: true,
		}, nil)
		if err != nil {
			t.Fatalf("activate %s %s: %v", company, product, err)
		}
		return res
	}
	pairings := func(company string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM plg_org_platform op JOIN plg_organization o ON o.id = op.organization_id
			WHERE o.moesif_company_id = $1`, company).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if res := activate(known, "api-platform", 30); res.Status != "updated" || res.OrgPlatformID == nil {
		t.Errorf("a new product on a known organisation = %+v, want updated with a pairing", res)
	}
	if n := pairings(known); n != 2 {
		t.Errorf("pairings = %d, want the entry product and the activated one", n)
	}
	// Already marked: answered unchanged and not rewritten, not even its timestamps.
	var stamp time.Time
	readStamp := func() time.Time {
		t.Helper()
		var u time.Time
		if err := pool.QueryRow(ctx, `
			SELECT GREATEST(o.updated_at, op.updated_at) FROM plg_org_platform op
			JOIN plg_organization o ON o.id = op.organization_id JOIN plg_product p ON p.id = op.product_id
			WHERE o.moesif_company_id = $1 AND p.code = 'API_PLATFORM'`, known).Scan(&u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	stamp = readStamp()
	time.Sleep(20 * time.Millisecond)
	if res := activate(known, "api-platform", 45); res.Status != "unchanged" || res.OrgPlatformID == nil {
		t.Errorf("the same activation again = %+v, want unchanged", res)
	}
	if again := readStamp(); !again.Equal(stamp) {
		t.Errorf("an already marked activation rewrote the rows: %s -> %s", stamp, again)
	}
	// The entry product has its pairing already: no pairing is added, but its console's first
	// opening is recorded, and a later event leaves that time as it is.
	activatedOn := func(product string) *time.Time {
		t.Helper()
		var at *time.Time
		if err := pool.QueryRow(ctx, `
			SELECT op.activated_on FROM plg_org_platform op
			JOIN plg_organization o ON o.id = op.organization_id JOIN plg_product p ON p.id = op.product_id
			WHERE o.moesif_company_id = $1 AND p.code = $2`, known, product).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if activatedOn("IAM") != nil {
		t.Errorf("the entry product is activated before any console event")
	}
	if res := activate(known, "identity-platform", 60); res.Status != "updated" || pairings(known) != 2 {
		t.Errorf("an activation of the entry product = %+v, pairings %d; want updated and still 2", res, pairings(known))
	}
	if got := activatedOn("IAM"); got == nil || !got.Equal(at(60).Time) {
		t.Errorf("entry product activated_on = %v, want %v", got, at(60).Time)
	}
	if res := activate(known, "identity-platform", 90); res.Status != "unchanged" || !activatedOn("IAM").Equal(at(60).Time) {
		t.Errorf("a later event = %+v, activated_on %v; want unchanged, kept at the first", res, activatedOn("IAM"))
	}
	if res := activate(known, "identity-platform", 45); res.Status != "updated" || !activatedOn("IAM").Equal(at(45).Time) {
		t.Errorf("an earlier event = %+v, activated_on %v; want updated, moved earlier", res, activatedOn("IAM"))
	}
	// A product an activation added is activated from that event.
	if got := activatedOn("API_PLATFORM"); got == nil || !got.Equal(at(30).Time) {
		t.Errorf("an added product's activated_on = %v, want %v", got, at(30).Time)
	}
	// An event before the pairing registered (clock skew) is held at the pairing's registration.
	if res := activate(known, "identity-platform", -30); res.Status != "updated" || !activatedOn("IAM").Equal(at(0).Time) {
		t.Errorf("an event before the registration = %+v, activated_on %v; want held at %v", res, activatedOn("IAM"), at(0).Time)
	}

	// A company this service has not seen register is left alone: nothing is created.
	if res := activate(unknown, "api-platform", 30); res.Status != "skipped" || res.OrgPlatformID != nil {
		t.Errorf("an unknown organisation = %+v, want skipped", res)
	}
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM plg_organization WHERE moesif_company_id = $1)`, unknown).Scan(&exists); err != nil || exists {
		t.Errorf("the organisation was created (%v, %v)", exists, err)
	}

	// The entry product stays the earliest registration's: the activation did not take its place.
	var entry string
	if err := pool.QueryRow(ctx, `
		SELECT p.code FROM plg_org_platform op JOIN plg_organization o ON o.id = op.organization_id
		JOIN plg_product p ON p.id = op.product_id
		WHERE o.moesif_company_id = $1 ORDER BY op.registered_on, op.id LIMIT 1`, known).Scan(&entry); err != nil || entry != "IAM" {
		t.Errorf("entry product = %q, %v; want IAM", entry, err)
	}
}

// The trial gives access to every product for a while and then turns read-only, so a
// console event later than the trial is not an activation.
func TestActivationAfterTheTrialIsExpired(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	company := "activation-trial-" + runTag()
	registered := time.Now().UTC().AddDate(0, 0, -40)
	if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatingProduct: "identity-platform",
		CreatedOn: &domain.SourceTime{Time: registered}}, nil); err != nil {
		t.Fatalf("register: %v", err)
	}
	activate := func(product string, daysAfter, trialDays int) *domain.IngestResult {
		t.Helper()
		res, err := ingest.Register(ctx, domain.Registration{
			CompanyID: company, InitiatingProduct: product, ExistingOrganizationOnly: true, ActivationTrialDays: trialDays,
			CreatedOn: &domain.SourceTime{Time: registered.AddDate(0, 0, daysAfter)},
		}, nil)
		if err != nil {
			t.Fatalf("activate %s: %v", product, err)
		}
		return res
	}
	pairings := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM plg_org_platform op JOIN plg_organization o ON o.id = op.organization_id WHERE o.moesif_company_id = $1`, company).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if res := activate("api-platform", 35, 30); res.Status != "expired" || res.OrgPlatformID != nil || pairings() != 1 {
		t.Errorf("an activation on day 35 of a 30-day trial = %+v, pairings %d; want expired and nothing stored", res, pairings())
	}
	if res := activate("api-platform", 10, 30); res.Status != "updated" || pairings() != 2 {
		t.Errorf("an activation on day 10 = %+v, pairings %d; want the product added", res, pairings())
	}
	// A product that is already there is not activated after the trial either; and no limit (0)
	// accepts a late one.
	if res := activate("api-platform", 35, 30); res.Status != "expired" {
		t.Errorf("a marked product on day 35 = %+v, want expired", res)
	}
	if res := activate("agent-manager", 35, 0); res.Status != "updated" {
		t.Errorf("with no trial limit = %+v, want the product added", res)
	}
	// The last day of the trial still counts.
	if res := activate("integration-platform", 29, 30); res.Status != "updated" {
		t.Errorf("an activation on day 29 of a 30-day trial = %+v, want added", res)
	}
}

// A clamp must not carry an activation past the trial: a product whose own registration is
// already after the trial ended cannot be activated by an event inside it.
func TestActivationOfAProductRegisteredAfterTheTrialIsExpired(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	company := "activation-late-pairing-" + runTag()
	registered := time.Now().UTC().AddDate(0, 0, -60)
	if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatingProduct: "identity-platform",
		CreatedOn: &domain.SourceTime{Time: registered}}, nil); err != nil {
		t.Fatalf("register: %v", err)
	}
	// The second product registers on day 40, after a 30-day trial.
	if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatingProduct: "api-platform",
		CreatedOn: &domain.SourceTime{Time: registered.AddDate(0, 0, 40)}}, nil); err != nil {
		t.Fatalf("register second product: %v", err)
	}
	res, err := ingest.Register(ctx, domain.Registration{
		CompanyID: company, InitiatingProduct: "api-platform", ExistingOrganizationOnly: true, ActivationTrialDays: 30,
		CreatedOn: &domain.SourceTime{Time: registered.AddDate(0, 0, 15)},
	}, nil)
	if err != nil {
		t.Fatalf("activate: %v", err)
	}
	if res.Status != "expired" {
		t.Errorf("an event on day 15 for a product registered on day 40 of a 30-day trial = %+v, want expired", res)
	}
}

// A console event that appears to come before the organisation registered must not make the
// console product its entry product: the activation is placed just after the entry registration.
func TestActivationBeforeRegistrationDoesNotChangeTheEntryProduct(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	company := "activation-early-" + runTag()
	registered := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Millisecond)
	if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatingProduct: "identity-platform",
		CreatedOn: &domain.SourceTime{Time: registered}}, nil); err != nil {
		t.Fatalf("register: %v", err)
	}
	var createdOn time.Time
	if err := pool.QueryRow(ctx, `SELECT created_on FROM plg_organization WHERE moesif_company_id = $1`, company).Scan(&createdOn); err != nil {
		t.Fatal(err)
	}

	for _, ago := range []time.Duration{time.Minute, 0} { // before, and exactly at, the registration
		product := map[time.Duration]string{time.Minute: "api-platform", 0: "agent-manager"}[ago]
		res, err := ingest.Register(ctx, domain.Registration{
			CompanyID: company, InitiatingProduct: product, ExistingOrganizationOnly: true,
			CreatedOn: &domain.SourceTime{Time: registered.Add(-ago)},
		}, nil)
		if err != nil || res.Status != "updated" {
			t.Fatalf("activation %s: %+v, %v; want the product added", product, res, err)
		}
	}

	var entry string
	var after time.Time
	var early int
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT p.code FROM plg_org_platform op JOIN plg_product p ON p.id = op.product_id
		        WHERE op.organization_id = o.id ORDER BY op.registered_on, op.id LIMIT 1),
		       o.created_on,
		       (SELECT COUNT(*) FROM plg_org_platform op JOIN plg_product p ON p.id = op.product_id
		        WHERE op.organization_id = o.id AND p.code <> 'IAM' AND op.registered_on <= $2)
		FROM plg_organization o WHERE o.moesif_company_id = $1`, company, createdOn).Scan(&entry, &after, &early); err != nil {
		t.Fatal(err)
	}
	if entry != "IAM" {
		t.Errorf("entry product = %s, want IAM (the registration's), not a console product", entry)
	}
	if !after.Equal(createdOn) {
		t.Errorf("the organisation's created_on moved from %s to %s", createdOn, after)
	}
	if early != 0 {
		t.Errorf("%d activated pairings are registered at or before the entry registration", early)
	}
}

// An organisation registered with no platform has no entry pairing to clamp against. An early activation
// must still not move the organisation's own registration time backwards.
func TestActivationBeforeRegistrationOfAnOrganisationWithNoPairing(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	company := "activation-nopair-" + runTag()
	registered := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Millisecond)
	res, err := ingest.Register(ctx, domain.Registration{CompanyID: company, CreatedOn: &domain.SourceTime{Time: registered}}, nil)
	if err != nil || res.OrgPlatformID != nil {
		t.Fatalf("register with no platform: %+v, %v; want an organisation and no pairing", res, err)
	}
	var createdOn time.Time
	if err := pool.QueryRow(ctx, `SELECT created_on FROM plg_organization WHERE moesif_company_id = $1`, company).Scan(&createdOn); err != nil {
		t.Fatal(err)
	}

	res, err = ingest.Register(ctx, domain.Registration{
		CompanyID: company, InitiatingProduct: "api-platform", ExistingOrganizationOnly: true,
		CreatedOn: &domain.SourceTime{Time: registered.Add(-time.Hour)},
	}, nil)
	if err != nil || res.Status != "updated" || res.OrgPlatformID == nil {
		t.Fatalf("activation before the registration = %+v, %v; want the product added", res, err)
	}
	var after, pairedOn time.Time
	if err := pool.QueryRow(ctx, `
		SELECT o.created_on, op.registered_on FROM plg_organization o JOIN plg_org_platform op ON op.organization_id = o.id
		WHERE o.moesif_company_id = $1`, company).Scan(&after, &pairedOn); err != nil {
		t.Fatal(err)
	}
	if !after.Equal(createdOn) {
		t.Errorf("the organisation's created_on moved from %s to %s", createdOn, after)
	}
	if pairedOn.Before(createdOn) {
		t.Errorf("the activated pairing is registered at %s, before the organisation (%s)", pairedOn, createdOn)
	}
}

// The country is the signup's: a later event for the same company (a subscription event read
// with a different IP) does not replace it, but fills it in when the first had none.
func TestTheSignupCountryIsKept(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	company := "country-kept-" + runTag()
	register := func(country string, product string) {
		t.Helper()
		if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatingProduct: product, CountryName: country,
			CreatedOn: &domain.SourceTime{Time: time.Now().UTC().Add(-time.Hour)}}, nil); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	country := func() *string {
		t.Helper()
		var c *string
		if err := pool.QueryRow(ctx, `SELECT country_name FROM plg_organization WHERE moesif_company_id = $1`, company).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	register("", "identity-platform")
	if c := country(); c != nil {
		t.Fatalf("country = %q before any event carried one", *c)
	}
	register("India", "identity-platform")
	register("Germany", "api-platform")
	if c := country(); c == nil || *c != "India" {
		t.Errorf("country = %v, want the first one kept (India)", c)
	}
}

// A named event (the adoption of a Cloud signup, and a repeat of the named upsert) keeps the
// signup country too.
func TestTheSignupCountryIsKeptByNamedEvents(t *testing.T) {
	pool := requireDB(t)
	ctx := context.Background()
	ingest := NewIngestRepository(pool)
	tag := runTag()
	company, name := "country-named-"+tag, "Country Named "+tag
	if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatingProduct: "api-platform", CountryName: "India"}, nil); err != nil {
		t.Fatalf("cloud signup: %v", err)
	}
	named := func(country string) {
		t.Helper()
		if _, err := ingest.Register(ctx, domain.Registration{CompanyID: company, InitiatedPlatform: "IAM",
			OrganizationName: name, RegisteredEmail: "named-" + tag + "@example.com", CountryName: country}, nil); err != nil {
			t.Fatalf("named event: %v", err)
		}
	}
	country := func() string {
		t.Helper()
		var c *string
		if err := pool.QueryRow(ctx, `SELECT country_name FROM plg_organization WHERE moesif_company_id = $1`, company).Scan(&c); err != nil || c == nil {
			t.Fatalf("country: %v %v", c, err)
		}
		return *c
	}
	named("Germany") // adopts the Cloud signup's row
	if got := country(); got != "India" {
		t.Errorf("after the adoption country = %q, want India", got)
	}
	named("France") // the named upsert on the now-named row
	if got := country(); got != "India" {
		t.Errorf("after a repeat named event country = %q, want India", got)
	}
}
