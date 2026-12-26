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
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestFromEnv(t *testing.T) {
	for _, raw := range []string{"", "  "} {
		c, err := FromEnv(envOf(map[string]string{"WSO2_CLOUD_APPLY_MODE": raw}))
		if err != nil {
			t.Fatalf("FromEnv(%q): %v", raw, err)
		}
		if err := c.Applier.Apply(context.Background(), Request{}, nil); !errors.Is(err, ErrNotConnected) {
			t.Errorf("FromEnv(%q).Apply = %v, want ErrNotConnected", raw, err)
		}
		if _, err := c.Subscriptions.ListSubscriptions(context.Background(), "", "o1"); !errors.Is(err, ErrNotConnected) {
			t.Errorf("FromEnv(%q).ListSubscriptions = %v, want ErrNotConnected", raw, err)
		}
	}
	c, err := FromEnv(envOf(map[string]string{"WSO2_CLOUD_APPLY_MODE": " dry_run "}))
	if err != nil {
		t.Fatalf("FromEnv(dry_run): %v", err)
	}
	if err := c.Applier.Apply(context.Background(), Request{ID: "x"}, nil); err != nil {
		t.Errorf("dry run Apply = %v, want nil", err)
	}
	if subs, err := c.Subscriptions.ListSubscriptions(context.Background(), "", "o1"); err != nil || len(subs) == 0 {
		t.Errorf("dry run subscriptions = %v, %v", subs, err)
	}
	for _, raw := range []string{"dry-run", "DRY_RUN", "live", "true"} {
		if _, err := FromEnv(envOf(map[string]string{"WSO2_CLOUD_APPLY_MODE": raw})); err == nil {
			t.Errorf("FromEnv(%q) accepted, want an error", raw)
		}
	}
	if len(c.Regions) != 2 {
		t.Errorf("dry run regions = %v, want us and eu", c.Regions)
	}
	if _, err := FromEnv(envOf(map[string]string{"WSO2_CLOUD_APPLY_MODE": "billing_api"})); err == nil ||
		!strings.Contains(err.Error(), "WSO2_CLOUD_REGIONS") {
		t.Errorf("billing_api without regions: %v", err)
	}
	if _, err := FromEnv(envOf(map[string]string{"WSO2_CLOUD_APPLY_MODE": "billing_api", "WSO2_CLOUD_REGIONS": "us,apac"})); err == nil ||
		!strings.Contains(err.Error(), `"apac"`) {
		t.Errorf("billing_api with an unknown region: %v", err)
	}
	if _, err := FromEnv(envOf(map[string]string{
		"WSO2_CLOUD_APPLY_MODE": "billing_api", "WSO2_CLOUD_REGIONS": "us,eu",
		"WSO2_CLOUD_US_BILLING_BASE_URL": "https://x/admin/api/v1", "WSO2_CLOUD_US_TOKEN_URL": "https://x/token",
		"WSO2_CLOUD_US_CLIENT_ID": "id", "WSO2_CLOUD_US_CLIENT_SECRET": "secret",
		"WSO2_CLOUD_EU_BILLING_BASE_URL": "https://y/admin/api/v1",
	})); err == nil || !strings.Contains(err.Error(), "WSO2_CLOUD_EU_CLIENT_ID") || strings.Contains(err.Error(), "WSO2_CLOUD_US_") {
		t.Errorf("billing_api with eu settings missing: %v", err)
	}
	c, err = FromEnv(envOf(map[string]string{
		"WSO2_CLOUD_APPLY_MODE": "billing_api", "WSO2_CLOUD_REGIONS": " US ",
		"WSO2_CLOUD_US_BILLING_BASE_URL": "https://x/admin/api/v1", "WSO2_CLOUD_US_TOKEN_URL": "https://x/token",
		"WSO2_CLOUD_US_CLIENT_ID": "id", "WSO2_CLOUD_US_CLIENT_SECRET": "secret",
	}))
	if err != nil {
		t.Fatalf("billing_api: %v", err)
	}
	if _, ok := c.Applier.(regionalBilling); !ok || c.Mode != ModeBillingAPI || len(c.Regions) != 1 || c.Regions[0] != "us" {
		t.Errorf("billing_api applier %T, mode %q, regions %v", c.Applier, c.Mode, c.Regions)
	}
}

// fakeBilling is a billing admin API and token endpoint in one server.
type fakeBilling struct {
	mu           sync.Mutex
	srv          *httptest.Server
	tokenForm    map[string]string
	actingUsers  []string
	created      int
	updates      []SubscriptionUpdate
	patchKeys    [][]string // the keys of each PATCH body, sorted
	updateStatus int
	updateBody   string
	createStatus int
	subsBody     string
	accountsBody string
	// The AI credit routes.
	usageQuery     string
	usageBody      string
	statsBody      string
	overridesBody  string
	overrides      []CreditOverride
	overrideStatus int
	overrideBody   string
	// redirectTo, when set, answers every API call with a redirect there.
	redirectTo string
}

func newFakeBilling(t *testing.T) *fakeBilling {
	f := &fakeBilling{
		updateStatus: http.StatusOK, createStatus: http.StatusCreated, overrideStatus: http.StatusCreated,
		subsBody:     `{"data":[{"id":"sub-1","product":{"code":"identity"},"plan_code":"identity-payg","status":"active"}]}`,
		accountsBody: `{"data":[]}`,
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/token" {
			_ = r.ParseForm()
			f.tokenForm = map[string]string{"grant_type": r.Form.Get("grant_type"), "resource": r.Form.Get("resource"), "audience": r.Form.Get("audience"), "scope": r.Form.Get("scope")}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"tok","token_type":"Bearer","expires_in":3600}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.actingUsers = append(f.actingUsers, r.Header.Get("X-Acting-User"))
		if f.redirectTo != "" {
			http.Redirect(w, r, f.redirectTo+r.URL.Path, http.StatusTemporaryRedirect)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/admin/api/v1/organizations/org-1/subscriptions":
			_, _ = io.WriteString(w, f.subsBody)
		case r.Method == http.MethodGet && r.URL.Path == "/admin/api/v1/organizations/org-1/billing-accounts":
			_, _ = io.WriteString(w, f.accountsBody)
		case r.Method == http.MethodPost && r.URL.Path == "/admin/api/v1/organizations/org-1/billing-accounts":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body) != 1 || body["channel"] != "wire" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.created++
			w.WriteHeader(f.createStatus)
			_, _ = io.WriteString(w, `{"id":"ba-new"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/admin/api/v1/metrics/console_agent_ai_credits/organizations":
			f.usageQuery = r.URL.RawQuery
			_, _ = io.WriteString(w, f.usageBody)
		case r.Method == http.MethodGet && r.URL.Path == "/admin/api/v1/metrics/console_agent_ai_credits/stats":
			_, _ = io.WriteString(w, f.statsBody)
		case r.Method == http.MethodGet && r.URL.Path == "/admin/api/v1/organizations/org-1/entitlement-overrides":
			_, _ = io.WriteString(w, f.overridesBody)
		case r.Method == http.MethodPost && r.URL.Path == "/admin/api/v1/organizations/org-1/entitlement-overrides":
			var o CreditOverride
			_ = json.NewDecoder(r.Body).Decode(&o)
			f.overrides = append(f.overrides, o)
			w.WriteHeader(f.overrideStatus)
			_, _ = io.WriteString(w, f.overrideBody)
		case r.Method == http.MethodPatch && r.URL.Path == "/admin/api/v1/organizations/org-1/subscriptions/sub-1":
			raw, _ := io.ReadAll(r.Body)
			var update SubscriptionUpdate
			_ = json.Unmarshal(raw, &update)
			f.updates = append(f.updates, update)
			var keys map[string]any
			_ = json.Unmarshal(raw, &keys)
			f.patchKeys = append(f.patchKeys, slices.Sorted(maps.Keys(keys)))
			w.WriteHeader(f.updateStatus)
			_, _ = io.WriteString(w, f.updateBody)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeBilling) client(t *testing.T) *BillingClient {
	c, err := NewBillingClient(BillingConfig{
		BaseURL: f.srv.URL + "/admin/api/v1/", TokenURL: f.srv.URL + "/token", ClientID: "id", ClientSecret: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// actx is a context with an acting user, as the handler sets it.
func actx() context.Context { return WithActingUser(context.Background(), "user-1") }

type recordedAccounts struct {
	ids []string
	err error
}

func (r *recordedAccounts) RecordBillingAccount(_ context.Context, id string) error {
	r.ids = append(r.ids, id)
	return r.err
}

func strp(s string) *string { return &s }

func upgrade() Request {
	return Request{ID: "r1", Number: "WCR0000007", Type: "upgrade_organization", TargetID: "org-1",
		Product: strp("identity"), SubscriptionID: strp("sub-1"), PlanCode: strp("identity-enterprise"), Reason: strp("Customer email of 1 Dec"),
		ContractEnd: strp("2027-11-30")}
}

func TestBillingApplier_Upgrade(t *testing.T) {
	f := newFakeBilling(t)
	rec := &recordedAccounts{}
	if err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), rec); err != nil {
		t.Fatal(err)
	}
	if f.created != 1 || len(rec.ids) != 1 || rec.ids[0] != "ba-new" {
		t.Fatalf("created %d, recorded %v", f.created, rec.ids)
	}
	want := SubscriptionUpdate{PlanCode: "identity-enterprise", BillingAccountID: "ba-new", BillingPeriod: "monthly",
		ContractEnd: "2027-11-30", Notes: "CSM portal request WCR0000007: Customer email of 1 Dec"}
	if len(f.updates) != 1 || f.updates[0] != want {
		t.Fatalf("update %+v", f.updates)
	}
	if f.tokenForm["grant_type"] != "client_credentials" || f.tokenForm["resource"] != DefaultBillingResource || f.tokenForm["audience"] != "" ||
		f.tokenForm["scope"] != strings.Join(DefaultBillingScopes, " ") {
		t.Fatalf("token request %v", f.tokenForm)
	}
	for _, u := range f.actingUsers {
		if u != "user-1" {
			t.Fatalf("X-Acting-User %v", f.actingUsers)
		}
	}
}

func TestBillingApplier_NoContractEndLeavesItOut(t *testing.T) {
	f := newFakeBilling(t)
	req := upgrade()
	req.ContractEnd = nil
	if err := (BillingApplier{Client: f.client(t)}).Apply(actx(), req, &recordedAccounts{}); err != nil {
		t.Fatal(err)
	}
	if len(f.updates) != 1 || f.updates[0].ContractEnd != "" {
		t.Fatalf("update %+v", f.updates)
	}
}

func TestBillingApplier_PicksTheWireAccount(t *testing.T) {
	for name, c := range map[string]struct {
		accounts, subs string
		want           string
		err            error
	}{
		"the only active wire account": {
			accounts: `[{"id":"ba-card","channel":"card","status":"active"},{"id":"ba-old","channel":"wire","status":"closed"},{"id":"ba-1","channel":"wire","status":"active"}]`,
			want:     "ba-1",
		},
		"several, the one the subscriptions use": {
			accounts: `[{"id":"ba-1","channel":"wire","status":"active"},{"id":"ba-2","channel":"wire","status":"active"}]`,
			subs:     `[{"id":"sub-1","product":{"code":"identity"},"plan_code":"identity-payg","billing_account_id":"ba-2"},{"id":"sub-2","product":{"code":"integration"},"plan_code":"x","billing_account":{"id":"ba-2"}}]`,
			want:     "ba-2",
		},
		"several, unclear": {
			accounts: `[{"id":"ba-1","channel":"wire","status":"active"},{"id":"ba-2","channel":"wire","status":"active"}]`,
			subs:     `[{"id":"sub-1","product":{"code":"identity"},"plan_code":"identity-payg","billing_account_id":"ba-1"},{"id":"sub-2","product":{"code":"integration"},"plan_code":"x","billing_account_id":"ba-2"}]`,
			err:      ErrBillingAccountUnclear,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeBilling(t)
			f.accountsBody = c.accounts
			if c.subs != "" {
				f.subsBody = c.subs
			}
			rec := &recordedAccounts{}
			err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), rec)
			if c.err != nil {
				if !errors.Is(err, c.err) || f.created != 0 || len(f.updates) != 0 {
					t.Fatalf("got %v, created %d, updates %d", err, f.created, len(f.updates))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if f.created != 0 || len(rec.ids) != 1 || rec.ids[0] != c.want || len(f.updates) != 1 || f.updates[0].BillingAccountID != c.want {
				t.Fatalf("created %d, recorded %v, updates %+v", f.created, rec.ids, f.updates)
			}
		})
	}
}

func TestBillingApplier_SkipsASubscriptionOnThePlan(t *testing.T) {
	f := newFakeBilling(t)
	f.subsBody = `[{"id":"sub-1","product":"identity","plan_code":"identity-enterprise","status":"active"}]`
	req := upgrade()
	req.ContractEnd = nil
	if err := (BillingApplier{Client: f.client(t)}).Apply(actx(), req, &recordedAccounts{}); err != nil {
		t.Fatal(err)
	}
	if f.created != 0 || len(f.updates) != 0 {
		t.Fatalf("created %d, updates %d; want nothing changed", f.created, len(f.updates))
	}
}

// Already on the plan, the approved contract end is still sent, on its own: no plan
// change and no billing account.
func TestBillingApplier_OnThePlanStillSendsTheContractEnd(t *testing.T) {
	f := newFakeBilling(t)
	f.subsBody = `[{"id":"sub-1","product":"identity","plan_code":"identity-enterprise","status":"active"}]`
	rec := &recordedAccounts{}
	if err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), rec); err != nil {
		t.Fatal(err)
	}
	if f.created != 0 || len(rec.ids) != 0 || len(f.updates) != 1 {
		t.Fatalf("created %d, recorded %v, updates %+v", f.created, rec.ids, f.updates)
	}
	if got := f.updates[0]; got.ContractEnd != "2027-11-30" || got.Notes != "CSM portal request WCR0000007: Customer email of 1 Dec" {
		t.Fatalf("update %+v", got)
	}
	if keys := f.patchKeys[0]; !slices.Equal(keys, []string{"contract_end", "notes"}) {
		t.Fatalf("PATCH sent %v, want only contract_end and notes", keys)
	}
}

// An answer with no list in it is an error, so it is never read as "no billing
// accounts" and a second wire account created.
func TestBillingApplier_UnrecognisedAccountListIsAnError(t *testing.T) {
	f := newFakeBilling(t)
	f.accountsBody = `{"result":"ok"}`
	err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), &recordedAccounts{})
	if err == nil || f.created != 0 || len(f.updates) != 0 {
		t.Fatalf("got %v, created %d, updates %d", err, f.created, len(f.updates))
	}
}

func TestBillingApplier_ANullAccountListCreatesNoAccount(t *testing.T) {
	f := newFakeBilling(t)
	f.accountsBody = `{"data":null}`
	if err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), &recordedAccounts{}); err == nil {
		t.Fatal("want an error for an unreadable account list")
	}
	if f.created != 0 || len(f.updates) != 0 {
		t.Fatalf("created %d, updates %d: a malformed answer must stop the approval", f.created, len(f.updates))
	}
}

func TestUnwrapList(t *testing.T) {
	for body, want := range map[string]int{`[]`: 0, `{"data":[]}`: 0, `{"items":[{}]}`: 1, `{"entitlement_overrides":[{},{}]}`: 2} {
		var rows []map[string]any
		if err := unwrapList(json.RawMessage(body), &rows); err != nil || len(rows) != want {
			t.Fatalf("%s: %d rows, %v", body, len(rows), err)
		}
	}
	for _, body := range []string{`{}`, `{"result":[]}`, `null`, `{"data":null}`, `{"billing_accounts": null}`, `{"data":{}}`} {
		var rows []map[string]any
		if err := unwrapList(json.RawMessage(body), &rows); err == nil {
			t.Fatalf("%s: no error", body)
		}
	}
}

func TestBillingApplier_RetryReusesTheRecordedAccount(t *testing.T) {
	f := newFakeBilling(t)
	f.updateStatus, f.updateBody = http.StatusBadGateway, `{}`
	rec := &recordedAccounts{}
	applier := BillingApplier{Client: f.client(t)}
	if err := applier.Apply(actx(), upgrade(), rec); err == nil {
		t.Fatal("first attempt succeeded, want an error")
	}
	// The retry reads the request again, which now carries the account.
	req := upgrade()
	req.BillingAccountID = strp(rec.ids[0])
	f.updateStatus = http.StatusOK
	if err := applier.Apply(actx(), req, rec); err != nil {
		t.Fatal(err)
	}
	if f.created != 1 || len(rec.ids) != 1 {
		t.Fatalf("a second billing account was created: created %d, recorded %v", f.created, rec.ids)
	}
	if last := f.updates[len(f.updates)-1]; last.BillingAccountID != "ba-new" {
		t.Fatalf("retry used %q", last.BillingAccountID)
	}
}

func TestBillingApplier_Refusals(t *testing.T) {
	t.Run("a 409 keeps WSO2 Cloud's reason", func(t *testing.T) {
		f := newFakeBilling(t)
		f.updateStatus, f.updateBody = http.StatusConflict, `{"message":"current usage exceeds the target plan's limits"}`
		err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), &recordedAccounts{})
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict || apiErr.Message != "current usage exceeds the target plan's limits" {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a 503 is billing unavailable", func(t *testing.T) {
		f := newFakeBilling(t)
		f.updateStatus, f.updateBody = http.StatusServiceUnavailable, `{}`
		err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), &recordedAccounts{})
		if !errors.Is(err, ErrBillingUnavailable) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a 403 is not authorized", func(t *testing.T) {
		f := newFakeBilling(t)
		f.createStatus = http.StatusForbidden
		err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), &recordedAccounts{})
		if !errors.Is(err, ErrNotAuthorized) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a subscription that is gone", func(t *testing.T) {
		f := newFakeBilling(t)
		f.subsBody = `[]`
		err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), &recordedAccounts{})
		if !errors.Is(err, ErrSubscriptionGone) || f.created != 0 {
			t.Fatalf("got %v, created %d", err, f.created)
		}
	})
	t.Run("a subscription of another product", func(t *testing.T) {
		// Also when it is already on the plan: its contract end must not be changed either.
		for _, plan := range []string{"integration-payg", "identity-enterprise"} {
			f := newFakeBilling(t)
			f.subsBody = `[{"id":"sub-1","product":"integration","plan_code":"` + plan + `","status":"active"}]`
			err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), &recordedAccounts{})
			if !errors.Is(err, ErrSubscriptionProduct) || f.created != 0 || len(f.updates) != 0 {
				t.Fatalf("on %s: got %v, created %d, updates %d", plan, err, f.created, len(f.updates))
			}
		}
	})
	t.Run("an account that cannot be recorded stops before the update", func(t *testing.T) {
		f := newFakeBilling(t)
		err := (BillingApplier{Client: f.client(t)}).Apply(actx(), upgrade(), &recordedAccounts{err: errors.New("db down")})
		if err == nil || len(f.updates) != 0 {
			t.Fatalf("got %v, updates %d", err, len(f.updates))
		}
	})
	t.Run("no acting user, no call", func(t *testing.T) {
		for _, ctx := range []context.Context{context.Background(), WithActingUser(context.Background(), "someone@example.com")} {
			f := newFakeBilling(t)
			err := (BillingApplier{Client: f.client(t)}).Apply(ctx, upgrade(), &recordedAccounts{})
			if !errors.Is(err, ErrNoActingUser) || len(f.actingUsers) != 0 {
				t.Fatalf("got %v, calls %d", err, len(f.actingUsers))
			}
		}
	})
	t.Run("other request types are not available", func(t *testing.T) {
		err := (BillingApplier{}).Apply(context.Background(), Request{Type: "lock_user"}, nil)
		if !errors.Is(err, ErrNotAvailable) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestBillingClient_ListSubscriptions(t *testing.T) {
	for name, body := range map[string]string{
		"bare array": `[{"id":"sub-1","product":{"code":"identity"},"plan_code":"identity-payg","status":"active","billing_account_id":"ba-1"},{"subscription_id":"sub-2","product_code":"integration","plan":{"code":"int-free"},"status":"trial","trial_end":"2027-01-31"},{"status":"active"}]`,
		"wrapped":    `{"data":[{"id":"sub-1","product":"identity","plan_code":"identity-payg","status":"active","billing_account":{"id":"ba-1"}},{"id":"sub-2","product":{"code":"integration"},"plan":{"code":"int-free"},"status":"trial","trial_end":"2027-01-31"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeBilling(t)
			f.subsBody = body
			subs, err := f.client(t).ListSubscriptions(actx(), "org-1")
			if err != nil {
				t.Fatal(err)
			}
			want := []Subscription{
				{ID: "sub-1", Product: "identity", PlanCode: "identity-payg", Status: "active", BillingAccountID: "ba-1"},
				{ID: "sub-2", Product: "integration", PlanCode: "int-free", Status: "trial", TrialEnd: "2027-01-31"},
			}
			if len(subs) != 2 || subs[0] != want[0] || subs[1] != want[1] {
				t.Fatalf("got %+v", subs)
			}
		})
	}
}

func TestParsePlans(t *testing.T) {
	plans, err := ParsePlans(`{"identity":[{"code":"identity-enterprise","label":"Enterprise"},{"code":"identity-ent-2"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !plans.Has("identity", "identity-enterprise") || plans.Has("identity", "nope") || plans.Has("other", "identity-enterprise") {
		t.Fatalf("Has wrong: %v", plans)
	}
	if plans["identity"][1].Label != "identity-ent-2" {
		t.Fatalf("label default: %v", plans)
	}
	if empty, err := ParsePlans("  "); err != nil || len(empty) != 0 {
		t.Fatalf("empty: %v %v", empty, err)
	}
	for _, bad := range []string{`[]`, `{"":[{"code":"x"}]}`, `{"p":[{"code":" "}]}`, `{"p":[{"code":"x"},{"code":"x"}]}`} {
		if _, err := ParsePlans(bad); err == nil {
			t.Errorf("ParsePlans(%s) accepted", bad)
		}
	}
}

func TestNewBillingClient_RequiresHTTPS(t *testing.T) {
	cfg := func(base, token string) BillingConfig {
		return BillingConfig{BaseURL: base, TokenURL: token, ClientID: "id", ClientSecret: "secret"}
	}
	for _, c := range []struct{ base, token string }{
		{"http://billing.example.com/admin/api/v1", "https://login.example.com/token"},
		{"https://billing.example.com/admin/api/v1", "http://login.example.com/token"},
		{"ftp://billing.example.com", "https://login.example.com/token"},
		{"https:///no-host", "https://login.example.com/token"},
	} {
		if _, err := NewBillingClient(cfg(c.base, c.token)); err == nil {
			t.Errorf("base %q, token %q accepted", c.base, c.token)
		}
	}
	for _, c := range []struct{ base, token string }{
		{"https://billing.example.com/admin/api/v1", "https://login.example.com/token"},
		{"http://localhost:9000/admin/api/v1", "http://127.0.0.1:9000/token"},
		{"http://[::1]:9000/admin/api/v1", "http://localhost/token"},
	} {
		if _, err := NewBillingClient(cfg(c.base, c.token)); err != nil {
			t.Errorf("base %q, token %q: %v", c.base, c.token, err)
		}
	}
}

func TestBillingClient_DoesNotFollowRedirects(t *testing.T) {
	var leaked bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked = true
		}
	}))
	t.Cleanup(elsewhere.Close)
	f := newFakeBilling(t)
	f.redirectTo = elsewhere.URL
	if _, err := f.client(t).ListSubscriptions(actx(), "org-1"); err == nil {
		t.Fatal("a redirect was treated as an answer")
	}
	if leaked {
		t.Fatal("the token was sent to the redirect target")
	}
}

// A region with no client of its own uses the CSM_PORTAL app the backend holds
// for the Directory API; one that sets either half uses only its own.
func TestRegionBillingConfigSharedClient(t *testing.T) {
	base := map[string]string{
		"WSO2_CLOUD_US_BILLING_BASE_URL": "https://x/admin/api/v1", "WSO2_CLOUD_US_TOKEN_URL": "https://x/token",
	}
	with := func(extra map[string]string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return envOf(m)
	}

	cfg, err := regionBillingConfig(with(map[string]string{
		"CLOUD_API_CLIENT_ID": " CSM_PORTAL ", "CLOUD_API_CLIENT_SECRET": "shared",
	}), "us")
	if err != nil || cfg.ClientID != "CSM_PORTAL" || cfg.ClientSecret != "shared" {
		t.Errorf("shared client: %+v, %v", cfg, err)
	}

	cfg, err = regionBillingConfig(with(map[string]string{
		"WSO2_CLOUD_US_CLIENT_ID": "own", "WSO2_CLOUD_US_CLIENT_SECRET": "own-secret",
		"CLOUD_API_CLIENT_ID": "CSM_PORTAL", "CLOUD_API_CLIENT_SECRET": "shared",
	}), "us")
	if err != nil || cfg.ClientID != "own" || cfg.ClientSecret != "own-secret" {
		t.Errorf("region's own client: %+v, %v", cfg, err)
	}

	// Half a client of its own is never completed from the shared app.
	_, err = regionBillingConfig(with(map[string]string{
		"WSO2_CLOUD_US_CLIENT_ID": "own",
		"CLOUD_API_CLIENT_ID":     "CSM_PORTAL", "CLOUD_API_CLIENT_SECRET": "shared",
	}), "us")
	if err == nil || !strings.Contains(err.Error(), "WSO2_CLOUD_US_CLIENT_SECRET") || strings.Contains(err.Error(), "CLOUD_API_") {
		t.Errorf("half a client: %v", err)
	}

	_, err = regionBillingConfig(with(map[string]string{"CLOUD_API_CLIENT_ID": "CSM_PORTAL"}), "us")
	if err == nil || !strings.Contains(err.Error(), "CLOUD_API_CLIENT_SECRET") {
		t.Errorf("shared client without its secret: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "shared") {
		t.Errorf("the error quotes a value: %v", err)
	}
}
