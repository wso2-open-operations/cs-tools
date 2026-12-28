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
package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/wso2cloud"
)

// One person can hold an account on more than one company email domain.
func TestWso2CloudRequestHandler_SamePersonOnAnotherDomain(t *testing.T) {
	other := &middleware.UserInfo{Email: "Engineer@example.org", UserID: "u-other", Roles: []string{"test-wso2-cloud-approver"}}

	t.Run("cannot approve their own request", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{stored: pendingWcr("engineer@example.com")}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, &fakeApplier{}).ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, other))
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), errMsgWso2CloudOwnApproval) || fake.called(http.MethodPost) {
			t.Fatalf("status %d, body %s, calls %v", w.Code, w.Body, fake.calls)
		}
	})
	t.Run("can cancel their own request", func(t *testing.T) {
		fake := &fakeWso2CloudRequestClient{stored: pendingWcr("engineer@example.com")}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(fake, nil).CancelRequest(w, wcrRequest(http.MethodDelete, "", other))
		if w.Code != http.StatusNoContent {
			t.Fatalf("status %d, body %s", w.Code, w.Body)
		}
	})
	for _, pair := range [][2]string{{"", ""}, {"@example.com", "@example.org"}, {"ann@example.com", "ann.b@example.com"}} {
		if sameWso2CloudPerson(pair[0], pair[1]) {
			t.Errorf("%q and %q count as one person", pair[0], pair[1])
		}
	}
}

// The first /resolve is recorded but its answer is lost, so the retry is refused with a 409.
func TestWso2CloudRequestHandler_LostRecordingAnswer(t *testing.T) {
	saved := wso2CloudRecordBackoff
	wso2CloudRecordBackoff = time.Millisecond
	t.Cleanup(func() { wso2CloudRecordBackoff = saved })
	path := "/wso2-cloud-requests/" + wcrID
	run := func(rereadStatus string) (*httptest.ResponseRecorder, *fakeWso2CloudRequestClient) {
		stored := customerUpgradeWcr("requester@example.com")
		fake := &fakeWso2CloudRequestClient{
			stored:    stored,
			failTimes: map[string]int{path + "/resolve": 1},
			pathErrs:  map[string]error{path + "/resolve": &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"this request has already been decided"}`}},
			byPath:    map[string]string{path + "/salesforce-account": `{"hasActiveSubscription":true}`},
		}
		// The request reads as it was until the decision is sent.
		client := &rereadClient{fakeWso2CloudRequestClient: fake, after: strings.Replace(stored, `"status":"pending"`, `"status":"`+rereadStatus+`"`, 1)}
		w := httptest.NewRecorder()
		NewWso2CloudRequestHandler(client, &fakeApplier{}).WithDirectory(&fakeDirectory{handle: "acme"}).
			ResolveRequest(w, wcrRequest(http.MethodPost, `{"status":"approved"}`, wcrApprover))
		return w, fake
	}

	t.Run("approved when read again: a success, and the organization is linked", func(t *testing.T) {
		w, fake := run("approved")
		if w.Code != http.StatusOK || !fake.calledPath(http.MethodPut, path+"/salesforce-link") {
			t.Fatalf("status %d, body %s, calls %v", w.Code, w.Body, fake.calls)
		}
	})
	t.Run("not approved: the refusal stands, nothing is linked", func(t *testing.T) {
		w, fake := run("rejected")
		if w.Code != http.StatusConflict || fake.calledPath(http.MethodPut, path+"/salesforce-link") {
			t.Fatalf("status %d, body %s, calls %v", w.Code, w.Body, fake.calls)
		}
	})
}

// The cap counts region calls, not requests.
func TestWso2CloudRequestHandler_DirectoryBudgetCountsRegions(t *testing.T) {
	get := func(h *Wso2CloudRequestHandler, query string) int {
		r := wcrRequest(http.MethodGet, "", testCsEngineerUser)
		r.SetPathValue("orgId", wcrOrgID)
		r.URL.RawQuery = query
		w := httptest.NewRecorder()
		h.GetOrganization(w, r)
		return w.Code
	}
	newHandler := func(perMinute int) *Wso2CloudRequestHandler {
		return NewWso2CloudRequestHandler(&fakeWso2CloudRequestClient{}, nil).WithSubscriptions(nil, []string{"us", "eu"}).
			WithDirectory(&fakeDirectory{handle: "acme"}).WithDirectoryRateLimit(NewGenerateRateLimiter(perMinute, 100))
	}
	h := newHandler(3)
	if a, b, c := get(h, ""), get(h, ""), get(h, "region=eu"); a != http.StatusOK || b != http.StatusTooManyRequests || c != http.StatusOK {
		t.Fatalf("no region, no region, eu = %d %d %d; want 200 429 200 (2 calls, 2 more over the 3, 1 more)", a, b, c)
	}
	// Never more upstream calls than the limit: startup refuses such a setting, and the handler does too.
	low := newHandler(1)
	if a, b := get(low, ""), get(low, "region=us"); a != http.StatusTooManyRequests || b != http.StatusOK {
		t.Fatalf("a limit below the region count: no region = %d, us = %d; want 429 and 200", a, b)
	}
}

func TestWso2CloudRequestHandler_BillingReadLimit(t *testing.T) {
	reader, subs := &fakeAICredits{}, &fakeSubscriptions{subs: []wso2cloud.Subscription{{ID: "sub-1"}}}
	newHandler := func(perMinute int) *Wso2CloudRequestHandler {
		return NewWso2CloudRequestHandler(&fakeWso2CloudRequestClient{}, nil).WithSubscriptions(subs, []string{"us"}).
			WithAICredits(reader).WithBillingReadLimit(NewGenerateRateLimiter(perMinute, 100))
	}
	h := newHandler(4)
	calls := []func(http.ResponseWriter, *http.Request){h.ListAICredits, h.GetAICreditStats, h.ListAICreditOverrides, h.ListSubscriptions}
	do := func(call func(http.ResponseWriter, *http.Request), query string) *httptest.ResponseRecorder {
		r := aiCreditsRequest(query)
		r.SetPathValue("orgId", wcrOrgID)
		w := httptest.NewRecorder()
		call(w, r)
		return w
	}
	if w := do(h.ListAICredits, "?period=last"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad period: %d", w.Code)
	}
	for i, call := range calls {
		if w := do(call, ""); w.Code != http.StatusOK {
			t.Fatalf("read %d: %d %s (a request refused for bad input must not count)", i, w.Code, w.Body)
		}
	}
	for i, call := range calls {
		w := do(call, "")
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), errCodeWso2CloudBillingRateLimited) {
			t.Fatalf("read %d over the limit: %d %s", i, w.Code, w.Body)
		}
	}
	if reader.calls != 3 || subs.calls != 1 {
		t.Fatalf("WSO2 Cloud was read %d + %d times, want 3 + 1", reader.calls, subs.calls)
	}
}

// A billing account just created in WSO2 Cloud is saved on the request despite a brief outage.
func TestBillingAccountRecorder_Retries(t *testing.T) {
	saved := wso2CloudRecordBackoff
	wso2CloudRecordBackoff = time.Millisecond
	t.Cleanup(func() { wso2CloudRecordBackoff = saved })
	const path = "/wso2-cloud-requests/x/billing-account"
	for name, c := range map[string]struct {
		fake      *fakeWso2CloudRequestClient
		wantErr   bool
		wantCalls int
	}{
		"saved on the third try": {&fakeWso2CloudRequestClient{failTimes: map[string]int{path: 2}}, false, 3},
		"still down":             {&fakeWso2CloudRequestClient{failTimes: map[string]int{path: 9}}, true, 3},
		"refused: not repeated":  {&fakeWso2CloudRequestClient{pathErrs: map[string]error{path: &apierror.Error{StatusCode: http.StatusConflict}}}, true, 1},
	} {
		err := billingAccountRecorder{entity: c.fake, path: path}.RecordBillingAccount(context.Background(), "acct-1")
		if (err != nil) != c.wantErr || len(c.fake.calls) != c.wantCalls {
			t.Errorf("%s: err %v after %d calls, want error %v after %d", name, err, len(c.fake.calls), c.wantErr, c.wantCalls)
		}
	}
}

// rereadClient answers GET with after once the decision has been sent.
type rereadClient struct {
	*fakeWso2CloudRequestClient
	after string
}

func (c *rereadClient) Wso2CloudRequestCall(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	if method == http.MethodGet && c.resolved() && !strings.HasSuffix(path, "/salesforce-account") {
		return []byte(c.after), nil
	}
	return c.fakeWso2CloudRequestClient.Wso2CloudRequestCall(ctx, method, path, body)
}
