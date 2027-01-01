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

// Runs the whole router against a real Postgres with every migration applied,
// and checks POST /acp/projects/search field by field against the per-item
// endpoints it replaces. Skipped without ENTITY_TEST_DATABASE_URL.
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/server/ -run ACPBulk

package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	acpM2MClient    = "acp-test-job"
	acpPortalClient = "acp-test-customer-portal"
	acpIssuer       = "https://test-issuer.invalid/oauth2/token"
	acpAudience     = "test-spa"

	acpCustomer = "customer.acp@example.com"
	acpStaff    = "staff.acp@example.com"
)

func acpID(kind string, n int) string {
	return "ac9000" + kind + "-0000-4000-8000-" + strings.Repeat("0", 11) + string("0123456789abcdef"[n])
}

func acpSeed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	cleanup := func() {
		for _, table := range []string{"sf_opportunity_link", "sf_invoice", "sf_opportunity", "project", "account", "project_type", `"user"`} {
			if _, err := pool.Exec(ctx, "DELETE FROM "+table+" WHERE id::text LIKE 'ac9000%'"); err != nil {
				t.Errorf("cleanup %s: %v", table, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v\n%s", err, sql)
		}
	}

	user := func(n int, name, first, last, email any, userType string) string {
		id := acpID("01", n)
		exec(`INSERT INTO "user" (id, created_on, updated_on, user_name, name, first_name, last_name, email, is_active)
			VALUES ($1, now(), now(), $2, $3, $4, $5, $6, TRUE)`, id, "acp-user-"+id, name, first, last, email)
		// The insert trigger derives user_type from roles; set it afterwards.
		exec(`UPDATE "user" SET user_type = $2::user_type_enum WHERE id = $1`, id, userType)
		return id
	}
	manager := user(1, "Alex Manager", nil, nil, "alex.manager@example.com", "INTERNAL")
	renewal := user(2, nil, "Riley", "Renewal", "riley.renewal@example.com", "INTERNAL")
	technical := user(3, "Taylor Owner", nil, nil, nil, "INTERNAL")
	user(4, "Sam Staff", nil, nil, acpStaff, "INTERNAL")
	user(5, "Casey Customer", nil, nil, acpCustomer, "EXTERNAL")

	// The name is unique and another package's tests may have left it behind.
	exec(`INSERT INTO project_type (id, created_on, updated_on, created_by, updated_by, name)
		VALUES ($1, now(), now(), 'seed', 'seed', 'Managed Cloud Subscription') ON CONFLICT (name) DO NOTHING`, acpID("02", 1))
	var projectTypeID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM project_type WHERE name = 'Managed Cloud Subscription'`).Scan(&projectTypeID); err != nil {
		t.Fatalf("project type: %v", err)
	}

	account := func(n int, classification, lifeCycle, partnerSfID, mgr, ram, tow any) string {
		id := acpID("03", n)
		exec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number, sf_id, classification, life_cycle,
				primary_partner_sf_id, account_manager_id, renewal_account_manager_id, technical_owner_id)
			VALUES ($1, now(), now(), 'seed', 'seed', $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			id, "Example Account "+id[len(id)-1:], "ACPACC"+id[len(id)-1:], "acp-acc-"+id[len(id)-1:], classification, lifeCycle, partnerSfID, mgr, ram, tow)
		return id
	}
	full := account(1, " Partner ", "Customer", "acp-partner", manager, renewal, technical)
	bare := account(2, nil, nil, nil, nil, nil, nil)

	project := func(n int, accountID, state any) string {
		id := acpID("04", n)
		exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, account_id, wso2_closure_state)
			VALUES ($1, now(), now(), 'seed', 'seed', $2, $3, $4, $5::wso2_closure_state_enum)`,
			id, "ACPKEY"+id[len(id)-1:], "Example Project "+id[len(id)-1:], accountID, state)
		return id
	}
	p1 := project(1, full, "OPEN")
	project(2, nil, "OPEN") // no account, no links, every optional field empty
	p3 := project(3, bare, "OPEN")
	p4 := project(4, full, "CLOSED")
	project(5, full, nil)
	p6 := project(6, full, "OPEN") // only an opportunity with nothing unpaid
	project(7, bare, "OPEN")
	exec(`UPDATE project SET sf_id = 'acp-prj-1', project_type_id = $2, start_date = '2026-01-15', end_date = '2027-01-14',
			end_date_closure_state = 'PENDING_NOTIFIED', invoice_due_date_closure_state = 'OPEN',
			compliance_violation_closure_state = NULL, compliance_violation_date = '2026-03-04',
			suspension_process_state = '{"based_on_due_invoices":{"event_type":"open"}}', suspension_process_overridden = TRUE
		WHERE id = $1`, p1, projectTypeID)
	exec(`UPDATE project SET sf_id = '', name = NULL WHERE id = $1`, p3)

	opp := func(n int, accountID, name, eula, decimal, stage, sfID any) string {
		id := acpID("05", n)
		exec(`INSERT INTO sf_opportunity (id, created_on, updated_on, created_by, updated_by, account_id, name, eula_version, eula_version_decimal, stage, sf_id)
			VALUES ($1, now(), now(), 'seed', 'seed', $2, $3, $4, $5::numeric, $6, $7)`, id, accountID, name, eula, decimal, stage, sfID)
		return id
	}
	mixed := opp(1, full, "Example renewal", "EULA 3.3", "3.3", "50 - Closed Won", "acp-opp-1")
	paid := opp(2, full, "Paid up", "EULA 3.4", "3.4", "50 - Closed Won", "acp-opp-2")
	empty := opp(3, full, "No invoices", nil, nil, nil, nil)
	sparse := opp(4, nil, nil, nil, nil, nil, nil)

	invoices := 0
	invoice := func(oppID, name, amount, invoiceDate, dueDate, paidDate, classification any, age int) {
		invoices++
		exec(`INSERT INTO sf_invoice (id, created_on, updated_on, created_by, updated_by, opportunity_id, name, invoiced_amount,
				invoice_date, invoiced_due_date, invoiced_paid_date, classification, sf_id)
			VALUES ($1, now() - make_interval(days => $2), now(), 'seed', 'seed', $3, $4, $5::numeric, $6::date, $7::date, $8::date, $9, $4)`,
			acpID("06", invoices), age, oppID, name, amount, invoiceDate, dueDate, paidDate, classification)
	}
	invoice(mixed, "US00000001", "1200.50", "2026-01-01", "2026-02-01", nil, "CL", 3)
	invoice(mixed, "US00000002", "99.00", "2026-01-02", "2026-02-01", "2026-01-20", "CL", 2)
	invoice(mixed, "Auto Created PS", "0", "2025-01-01", "2025-02-01", nil, "PP", 1) // data only: no rule drops it
	invoice(paid, "US00000003", "10", "2026-01-01", "2026-02-01", "2026-01-05", nil, 1)
	invoice(sparse, nil, nil, nil, nil, nil, nil, 1)
	invoice(nil, "US00000004", "5", "2026-01-01", "2026-02-01", nil, nil, 1)

	links := 0
	link := func(projectID string, oppID any, age int) {
		links++
		exec(`INSERT INTO sf_opportunity_link (id, created_on, updated_on, created_by, updated_by, project_id, opportunity_id)
			VALUES ($1, now() - make_interval(days => $2), now(), 'seed', 'seed', $3, $4)`, acpID("07", links), age, projectID, oppID)
	}
	link(p1, mixed, 10)
	link(p1, sparse, 5)
	link(p1, mixed, 1) // duplicate link: mixed comes first, by its newest link
	link(p1, paid, 2)
	link(p1, empty, 3)
	link(p1, nil, 4)
	link(p3, mixed, 1) // one opportunity on two projects
	link(p4, mixed, 1)
	link(p6, paid, 1)
}

// acpRouter is the real router over pool, with a key this test can sign user
// tokens with.
func acpRouter(t *testing.T, pool *pgxpool.Pool) func(method, path, body, client, email string) (int, map[string]any) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{
			"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes()),
		}}})
	}))
	t.Cleanup(jwks.Close)
	router, closeRouter := NewRouter(pool, &config.Config{
		AuthIssuer: acpIssuer, AuthJWKSURL: jwks.URL, AuthUserTokenAudiences: []string{acpAudience},
		M2MClientIDs:                  map[string]bool{acpM2MClient: true},
		CustomerPortalBackendClientID: acpPortalClient,
		RequestTimeout:                30 * time.Second,
	})
	t.Cleanup(closeRouter)

	sign := func(claims jwt.MapClaims) string {
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = "k1"
		signed, err := token.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}
	return func(method, path, body, client, email string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if client != "" {
			req.Header.Set("x-jwt-assertion", sign(jwt.MapClaims{"client_id": client}))
		}
		if email != "" {
			req.Header.Set("x-user-id-token", sign(jwt.MapClaims{
				"iss": acpIssuer, "aud": acpAudience, "email": email, "exp": time.Now().Add(time.Hour).Unix(),
			}))
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: %d %q", method, path, rec.Code, rec.Body.String())
		}
		return rec.Code, out
	}
}

type acpQueryCounter struct{ n atomic.Int32 }

func (c *acpQueryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}
func (c *acpQueryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestACPBulkRead(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	acpSeed(t, pool)
	call := acpRouter(t, pool)

	get := func(method, path, body string) map[string]any {
		t.Helper()
		status, out := call(method, path, body, acpM2MClient, "")
		if status != http.StatusOK {
			t.Fatalf("%s %s: %d %v", method, path, status, out)
		}
		return out
	}
	list := func(v any) []map[string]any {
		out := []map[string]any{}
		items, _ := v.([]any)
		for _, item := range items {
			out = append(out, item.(map[string]any))
		}
		return out
	}

	t.Run("access", func(t *testing.T) {
		// Control: the customer is a resolvable customer, so the refusals below
		// are the route's rules and not an unknown user.
		for _, client := range []string{"", acpPortalClient} {
			if status, body := call(http.MethodPost, "/projects/search", `{}`, client, acpCustomer); status != http.StatusOK {
				t.Fatalf("customer project search: %d %v", status, body)
			}
		}
		for _, tc := range []struct {
			name, client, email string
			want                int
		}{
			{"internal service", acpM2MClient, "", http.StatusOK},
			{"internal user", "", acpStaff, http.StatusForbidden},
			{"internal user through the customer portal", acpPortalClient, acpStaff, http.StatusForbidden},
			{"internal service forwarding a user", acpM2MClient, acpStaff, http.StatusForbidden},
			{"customer user", "", acpCustomer, http.StatusForbidden},
			{"customer through the customer portal", acpPortalClient, acpCustomer, http.StatusForbidden},
			{"unknown user", "", "nobody.acp@example.com", http.StatusForbidden},
			{"customer portal without a user", acpPortalClient, "", http.StatusUnauthorized},
			{"no credentials", "", "", http.StatusUnauthorized},
		} {
			status, body := call(http.MethodPost, "/acp/projects/search", `{}`, tc.client, tc.email)
			if tc.email == acpCustomer && body["message"] != "this resource is only available to internal callers" {
				t.Errorf("%s: refused for another reason: %v", tc.name, body)
			}
			if tc.email == acpStaff && body["message"] != "this resource is only available to a service credential, not a user" {
				t.Errorf("%s: refused for another reason: %v", tc.name, body)
			}
			if status != tc.want {
				t.Errorf("%s: %d, want %d (%v)", tc.name, status, tc.want, body)
			}
			if _, leaked := body["projects"]; leaked && tc.want != http.StatusOK {
				t.Errorf("%s: refused response carries projects", tc.name)
			}
		}
	})

	// Every page, two projects at a time.
	var bulk []map[string]any
	pages, cursor := 0, ""
	for {
		page := get(http.MethodPost, "/acp/projects/search", `{"limit":2,"afterId":"`+cursor+`"}`)
		rows := list(page["projects"])
		if len(rows) > 2 {
			t.Fatalf("page of %d", len(rows))
		}
		bulk = append(bulk, rows...)
		pages++
		next, _ := page["nextAfterId"].(string)
		if next == "" {
			break
		}
		if next != rows[len(rows)-1]["id"] || pages > 100 {
			t.Fatalf("bad cursor %q", next)
		}
		cursor = next
	}

	// The same set as the project search's Open filter, ordered by id.
	searched := map[string]map[string]any{}
	for offset := 0; ; offset += 50 {
		body, _ := json.Marshal(map[string]any{"closureStatus": "Open", "pagination": map[string]int{"limit": 50, "offset": offset}})
		page := get(http.MethodPost, "/projects/search", string(body))
		for _, p := range list(page["projects"]) {
			searched[p["id"].(string)] = p
		}
		if page["hasMore"] != true {
			break
		}
	}
	var gotIDs, wantIDs []string
	for _, p := range bulk {
		gotIDs = append(gotIDs, p["id"].(string))
	}
	for id := range searched {
		wantIDs = append(wantIDs, id)
	}
	slices.Sort(wantIDs)
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("ids = %v\nwant  %v", gotIDs, wantIDs)
	}
	seeded := 0
	for _, id := range gotIDs {
		if strings.HasPrefix(id, "ac9000") {
			seeded++
		}
	}
	if seeded != 5 || pages < 3 {
		t.Fatalf("seeded open projects = %d over %d pages", seeded, pages)
	}

	same := func(t *testing.T, what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			g, _ := json.Marshal(got)
			w, _ := json.Marshal(want)
			t.Errorf("%s:\n bulk %s\n want %s", what, g, w)
		}
	}

	opportunityCounts := map[string]int{}
	for _, p := range bulk {
		id := p["id"].(string)
		detail := get(http.MethodGet, "/projects/"+id, "")
		item := searched[id]
		for field, value := range p {
			if field == "account" || field == "opportunities" {
				continue
			}
			// The search item carries no compliance or other field less than
			// the detail; a missing key would compare as nil, so require it.
			if _, ok := item[field]; !ok {
				t.Fatalf("%s: %s is not on the search item", id, field)
			}
			same(t, id+" "+field+" (search)", value, item[field])
			want := detail[field]
			// GET /projects/{id} writes a missing sfId as "", search as null.
			if field == "sfId" && want == "" {
				want = nil
			}
			same(t, id+" "+field+" (get)", value, want)
		}

		detailAccount := detail["account"].(map[string]any)
		if p["account"] == nil {
			same(t, id+" account id", detailAccount["id"], "")
			same(t, id+" search account", item["account"], nil)
		} else {
			account := p["account"].(map[string]any)
			want := get(http.MethodGet, "/accounts/"+account["id"].(string), "")
			for field, value := range account {
				if _, ok := want[field]; !ok {
					t.Fatalf("%s: account.%s is not on GET /accounts/{id}", id, field)
				}
				same(t, id+" account."+field, value, want[field])
			}
			for _, field := range []string{"id", "name", "isPartner"} {
				same(t, id+" account."+field+" (project get)", account[field], detailAccount[field])
				same(t, id+" account."+field+" (project search)", account[field], item["account"].(map[string]any)[field])
			}
		}

		// Expected opportunities, from the per-item endpoints.
		want := []map[string]any{}
		seen := map[string]bool{}
		links := get(http.MethodPost, "/project-opportunity-links/search", `{"projectId":"`+id+`","pagination":{"limit":50}}`)
		for _, l := range list(links["links"]) {
			ref, ok := l["opportunity"].(map[string]any)
			if !ok || seen[ref["id"].(string)] {
				continue
			}
			oppID := ref["id"].(string)
			seen[oppID] = true
			unpaid := []any{}
			found := get(http.MethodPost, "/invoices/search", `{"opportunityId":"`+oppID+`","pagination":{"limit":50}}`)
			for _, inv := range list(found["invoices"]) {
				if inv["invoicedPaidDate"] == nil {
					unpaid = append(unpaid, inv)
				}
			}
			if len(unpaid) == 0 {
				continue
			}
			opp := get(http.MethodGet, "/opportunities/"+oppID, "")
			opp["invoices"] = unpaid
			want = append(want, opp)
		}
		same(t, id+" opportunities", list(p["opportunities"]), want)
		opportunityCounts[id] = len(want)
	}

	// The fixture really exercised what the comparison is for.
	for n, want := range map[int]int{1: 2, 2: 0, 3: 1, 6: 0, 7: 0} {
		if got := opportunityCounts[acpID("04", n)]; got != want {
			t.Errorf("project %d has %d opportunities, want %d", n, got, want)
		}
	}
	for _, p := range bulk {
		if p["id"] == acpID("04", 1) {
			opps := list(p["opportunities"])
			if len(opps) != 2 || opps[0]["id"] != acpID("05", 1) || len(list(opps[0]["invoices"])) != 2 {
				t.Errorf("project 1 opportunities = %v", opps)
			}
			out, _ := json.MarshalIndent(p, "", "  ")
			t.Logf("sample project:\n%s", out)
		}
	}
}

// The number of statements per page does not grow with the page.
func TestACPBulkReadQueryCount(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	counter := &acpQueryCounter{}
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	acpSeed(t, pool)
	repo := repository.NewACPProjectRepository(pool)

	for _, tc := range []struct {
		name, after string
		limit, want int
	}{
		{"one project", "", 1, 3},
		{"every project", "", 101, 3},
		{"past the end", "ffffffff-ffff-ffff-ffff-ffffffffffff", 101, 1},
	} {
		counter.n.Store(0)
		if _, err := repo.ListOpenProjects(context.Background(), tc.after, tc.limit); err != nil {
			t.Fatal(err)
		}
		if got := int(counter.n.Load()); got != tc.want {
			t.Errorf("%s: %d statements, want %d", tc.name, got, tc.want)
		}
	}
}
