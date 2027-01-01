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

package server

import (
	"bytes"
	"context"
	"crypto/rsa"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
)

const (
	guardInternalPortalClient = "internal-portal-backend-test-client"
	guardCustomerPortalClient = "customer-portal-backend-test-client"
	guardServiceClient        = "service-test-client"
	guardInternalDomain       = "staff.example.com"
	guardCustomerEmail        = "route.guard.customer@example.com"
)

// guardCaller is who a guard test sends a request as.
type guardCaller struct {
	name     string
	clientID string
	email    string
}

var (
	// No tokens at all: the auth middleware lets it through.
	callerAnonymous = guardCaller{name: "no identity"}
	// A validated user token that is not an internal user's.
	callerOutsider = guardCaller{name: "user outside the internal domain", clientID: guardInternalPortalClient, email: guardCustomerEmail}
	callerStaff    = guardCaller{name: "internal user", clientID: guardInternalPortalClient, email: "route.guard.staff@" + guardInternalDomain}
	callerService  = guardCaller{name: "service credential", clientID: guardServiceClient}
	// A customer through the customer portal backend. Resolving it reads the
	// user table, so only the database-backed tests use it.
	callerCustomer = guardCaller{name: "customer", clientID: guardCustomerPortalClient, email: guardCustomerEmail}
)

// guardHarness is the production router with a signing key the test holds, so
// a request can carry real tokens and is classified by the real access service.
type guardHarness struct {
	router http.Handler
	key    *rsa.PrivateKey
	issuer string
}

// newGuardHarness builds the router over a pool that never connects: enough
// for every caller the access service classifies without the database.
func newGuardHarness(t *testing.T) *guardHarness {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://unused:unused@127.0.0.1:1/unused?sslmode=disable")
	if err != nil {
		t.Fatalf("construct pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return newGuardHarnessOn(t, pool)
}

// newGuardHarnessWithDatabase builds the router over a migrated database, for
// the callers whose scope is read from it. Skipped unless
// ENTITY_TEST_DATABASE_URL is set.
func newGuardHarnessWithDatabase(t *testing.T) (*guardHarness, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	return newGuardHarnessOn(t, pool), pool
}

// newGuardHarnessOn builds the router over pool. configure, if given, changes
// the settings before the router is built.
func newGuardHarnessOn(t *testing.T, pool *pgxpool.Pool, configure ...func(*config.Config)) *guardHarness {
	t.Helper()
	cfg := &config.Config{
		DBUser:                        "unused",
		DBPassword:                    "unused",
		DBName:                        "unused",
		SalesEntityBaseURL:            "https://example.invalid",
		SalesEntityTokenURL:           "https://example.invalid/oauth2/token",
		SalesEntityClientID:           "test-client",
		SalesEntityClientSecret:       "test-secret",
		CSMPortalBackendClientID:      guardInternalPortalClient,
		CSMPortalUserDomain:           guardInternalDomain,
		CustomerPortalBackendClientID: guardCustomerPortalClient,
		M2MClientIDs:                  map[string]bool{guardServiceClient: true},
		RequestTimeout:                config.DefaultRequestTimeout,
	}
	h := &guardHarness{}
	cfg.AuthIssuer, cfg.AuthJWKSURL, h.key = testAuthConfigWithKey(t)
	cfg.AuthUserTokenAudiences = []string{"test-spa"}
	h.issuer = cfg.AuthIssuer
	for _, change := range configure {
		change(cfg)
	}
	router, cleanup := NewRouter(pool, cfg)
	t.Cleanup(cleanup)
	h.router = router
	return h
}

func (h *guardHarness) sign(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	claims["iss"] = h.issuer
	claims["exp"] = time.Now().Add(time.Hour).Unix()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	s, err := tok.SignedString(h.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// do sends one request through the whole router as c. It fails the test when
// the guard could not decide: that answer is neither a refusal nor the handler.
func (h *guardHarness) do(t *testing.T, c guardCaller, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec, undecided := h.send(t, c, method, path, body)
	if undecided {
		t.Errorf("%s %s as %s: the guard could not resolve the caller: %d %s", method, path, c.name, rec.Code, excerpt(rec))
	}
	return rec
}

// send is do without the check: undecided reports that the guard answered 500
// or 503 itself. Its 500 has the same body as a handler's, so the line it logs
// tells the two apart.
func (h *guardHarness) send(t *testing.T, c guardCaller, method, path, body string) (rec *httptest.ResponseRecorder, undecided bool) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.clientID != "" {
		req.Header.Set("x-jwt-assertion", h.sign(t, jwt.MapClaims{"client_id": c.clientID}))
	}
	if c.email != "" {
		req.Header.Set("x-user-id-token", h.sign(t, jwt.MapClaims{
			"aud": []string{"test-spa"}, "sub": "test-subject", "userid": "00000000-0000-0000-0000-000000000000", "email": c.email,
		}))
	}
	var logged bytes.Buffer
	original := log.Writer()
	log.SetOutput(io.MultiWriter(original, &logged))
	rec = httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	log.SetOutput(original)
	undecided = strings.Contains(logged.String(), "internalOnly: resolve scope") ||
		(rec.Code == http.StatusServiceUnavailable && strings.Contains(rec.Body.String(), "results cannot be scoped to the caller"))
	return rec, undecided
}

// guardRefusals are the answers only internalOnly and serviceOnly give. A
// response without one of them came from the handler behind the guard.
var guardRefusals = []string{
	"an authorized internal client credential is required",
	"is not in an authorized domain",
	"only available to internal callers",
	"only available to a service credential",
	"no access for this user",
}

// refusedByGuard reports whether rec is a route guard turning the caller away,
// as opposed to the handler answering (with anything, including an error).
func refusedByGuard(rec *httptest.ResponseRecorder) bool {
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		return false
	}
	for _, msg := range guardRefusals {
		if strings.Contains(rec.Body.String(), msg) {
			return true
		}
	}
	return false
}

// guardedRoute is one route and the narrowest caller it admits.
type guardedRoute struct {
	method, path, body string
	serviceOnly        bool
}

func (r guardedRoute) String() string { return r.method + " " + r.path }

// excerpt is a response body short enough for a failure message.
func excerpt(rec *httptest.ResponseRecorder) string {
	s := strings.TrimSpace(rec.Body.String())
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

// assertRoutesGuarded sends every route as each caller the access service can
// classify without a database: no identity and a non-internal user must be
// refused by the guard, an internal user and a service credential must get
// past it (unless the route is service only, which refuses the user too).
func assertRoutesGuarded(t *testing.T, routes []guardedRoute) {
	t.Helper()
	h := newGuardHarness(t)
	for _, rt := range routes {
		for _, c := range []guardCaller{callerAnonymous, callerOutsider} {
			if rec := h.do(t, c, rt.method, rt.path, rt.body); !refusedByGuard(rec) {
				t.Errorf("%s as %s: reached the handler: %d %s", rt, c.name, rec.Code, excerpt(rec))
			}
		}
		if rec := h.do(t, callerService, rt.method, rt.path, rt.body); refusedByGuard(rec) {
			t.Errorf("%s as %s: refused: %d %s", rt, callerService.name, rec.Code, excerpt(rec))
		}
		rec := h.do(t, callerStaff, rt.method, rt.path, rt.body)
		if refused := refusedByGuard(rec); refused != rt.serviceOnly {
			t.Errorf("%s as %s: refused by the guard = %v, want %v: %d %s", rt, callerStaff.name, refused, rt.serviceOnly, rec.Code, excerpt(rec))
		}
	}
}

// seedGuardCustomer makes callerCustomer an active external user and returns
// that user's id.
func seedGuardCustomer(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	ctx := context.Background()
	remove := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM "user" WHERE email = $1`, guardCustomerEmail); err != nil {
			t.Errorf("remove the customer fixture: %v", err)
		}
	}
	remove()
	t.Cleanup(remove)
	var id string
	err := pool.QueryRow(ctx, `INSERT INTO "user" (created_on, updated_on, user_name, name, email, is_active)
		VALUES (NOW(), NOW(), $1, 'Jane Doe', $1, TRUE) RETURNING id::text`, guardCustomerEmail).Scan(&id)
	if err != nil {
		t.Fatalf("seed the customer fixture: %v", err)
	}
	// The insert trigger derives the type from the user's roles, and a database
	// built from migrations alone has no external role, so set it afterwards.
	if _, err := pool.Exec(ctx, `UPDATE "user" SET user_type = 'EXTERNAL'::user_type_enum WHERE id = $1::uuid`, id); err != nil {
		t.Fatalf("mark the customer fixture external: %v", err)
	}
	return id
}

// assertRoutesRefuseCustomer sends every route as a customer signed in to the
// customer portal, against a real database.
func assertRoutesRefuseCustomer(t *testing.T, h *guardHarness, routes []guardedRoute) {
	t.Helper()
	for _, rt := range routes {
		if rec := h.do(t, callerCustomer, rt.method, rt.path, rt.body); !refusedByGuard(rec) {
			t.Errorf("%s as %s: reached the handler: %d %s", rt, callerCustomer.name, rec.Code, excerpt(rec))
		}
	}
}
