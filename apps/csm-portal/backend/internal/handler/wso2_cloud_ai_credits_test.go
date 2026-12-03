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
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/wso2cloud"
)

// fakeAICredits records what it was asked and answers with err, or a page with one org.
type fakeAICredits struct {
	err                   error
	region, period, orgID string
	limit, offset, calls  int
	actingUser            string
}

func (f *fakeAICredits) record(ctx context.Context, region string) {
	f.calls++
	f.region = region
	f.actingUser, _ = wso2cloud.ActingUser(ctx)
}

func (f *fakeAICredits) ListAICredits(ctx context.Context, region, period string, limit, offset int) (wso2cloud.AICreditUsagePage, error) {
	f.record(ctx, region)
	f.period, f.limit, f.offset = period, limit, offset
	return wso2cloud.AICreditUsagePage{Total: 1, Organizations: []wso2cloud.AICreditUsage{{OrganizationID: "org-1", Used: 10, Limit: 20}}}, f.err
}

func (f *fakeAICredits) AICreditStats(ctx context.Context, region, period string) (wso2cloud.AICreditStats, error) {
	f.record(ctx, region)
	f.period = period
	return wso2cloud.AICreditStats{TotalUsage: 10, OrganizationsTracked: 1}, f.err
}

func (f *fakeAICredits) ListAICreditOverrides(ctx context.Context, region, orgID string) ([]wso2cloud.AICreditOverride, error) {
	f.record(ctx, region)
	f.orgID = orgID
	return nil, f.err
}

func aiCreditsRequest(query string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/x"+query, nil)
	return r.WithContext(middleware.WithUserInfo(r.Context(), testCsEngineerUser))
}

func TestWso2CloudRequestHandler_ListAICredits(t *testing.T) {
	both := []string{"us", "eu"}
	cases := []struct {
		name     string
		regions  []string
		query    string
		err      error
		status   int
		contains string
	}{
		{"defaults", []string{"us"}, "", nil, http.StatusOK, `"organizationId":"org-1"`},
		{"region, period and paging", both, "?region=EU&period=previous&limit=100&offset=25", nil, http.StatusOK, `"total":1`},
		{"no region with two", both, "", nil, http.StatusBadRequest, "Choose the WSO2 Cloud region"},
		{"unknown period", []string{"us"}, "?period=last", nil, http.StatusBadRequest, "period must be current or previous"},
		{"limit too large", []string{"us"}, "?limit=101", nil, http.StatusBadRequest, "limit must be 1 to 100"},
		{"negative offset", []string{"us"}, "?offset=-1", nil, http.StatusBadRequest, "offset 0 or more"},
		{"not connected", nil, "", wso2cloud.ErrNotConnected, http.StatusServiceUnavailable, "not connected"},
		{"not turned on in the region", both, "?region=eu", &wso2cloud.APIError{Status: http.StatusNotFound, Message: "unknown metric"}, http.StatusNotFound, "not available in the EU region yet"},
		{"billing down", []string{"us"}, "", wso2cloud.ErrBillingUnavailable, http.StatusServiceUnavailable, "Try again later"},
		{"other failure", []string{"us"}, "", errors.New("boom"), http.StatusBadGateway, "Failed to load AI credit usage"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reader := &fakeAICredits{err: tc.err}
			w := httptest.NewRecorder()
			NewWso2CloudRequestHandler(&fakeWso2CloudRequestClient{}, nil).WithSubscriptions(nil, tc.regions).
				WithAICredits(reader).ListAICredits(w, aiCreditsRequest(tc.query))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatalf("status %d, body %s; want %d containing %q", w.Code, w.Body, tc.status, tc.contains)
			}
			if tc.status == http.StatusBadRequest && reader.calls != 0 {
				t.Fatal("WSO2 Cloud was called for a refused request")
			}
		})
	}

	reader := &fakeAICredits{}
	w := httptest.NewRecorder()
	NewWso2CloudRequestHandler(&fakeWso2CloudRequestClient{}, nil).WithSubscriptions(nil, both).WithAICredits(reader).
		ListAICredits(w, aiCreditsRequest("?region=EU&period=previous&limit=100&offset=25"))
	if reader.region != "eu" || reader.period != "previous" || reader.limit != 100 || reader.offset != 25 ||
		reader.actingUser != testCsEngineerUser.UserID {
		t.Fatalf("asked %+v", reader)
	}
	reader = &fakeAICredits{}
	NewWso2CloudRequestHandler(&fakeWso2CloudRequestClient{}, nil).WithSubscriptions(nil, both).WithAICredits(reader).
		ListAICredits(httptest.NewRecorder(), aiCreditsRequest("?region=us"))
	if reader.period != "current" || reader.limit != 25 || reader.offset != 0 {
		t.Fatalf("defaults %+v", reader)
	}
}

func TestWso2CloudRequestHandler_AICreditsNotWired(t *testing.T) {
	h := NewWso2CloudRequestHandler(&fakeWso2CloudRequestClient{}, nil)
	for name, call := range map[string]func(http.ResponseWriter, *http.Request){
		"list": h.ListAICredits, "stats": h.GetAICreditStats, "overrides": h.ListAICreditOverrides,
	} {
		r := aiCreditsRequest("")
		r.SetPathValue("orgId", "0f6c1a52-5b1e-4c39-9a51-2d7e1f3b8a01")
		w := httptest.NewRecorder()
		call(w, r)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d, want 503", name, w.Code)
		}
	}
}

func TestWso2CloudRequestHandler_GetAICreditStats(t *testing.T) {
	reader := &fakeAICredits{}
	w := httptest.NewRecorder()
	NewWso2CloudRequestHandler(&fakeWso2CloudRequestClient{}, nil).WithSubscriptions(nil, []string{"us"}).WithAICredits(reader).
		GetAICreditStats(w, aiCreditsRequest("?period=previous"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"totalUsage":10`) || reader.period != "previous" || reader.region != "us" {
		t.Fatalf("status %d, body %s, asked %+v", w.Code, w.Body, reader)
	}
}

func TestWso2CloudRequestHandler_ListAICreditOverrides(t *testing.T) {
	const orgID = "0F6C1A52-5B1E-4C39-9A51-2D7E1F3B8A01"
	reader := &fakeAICredits{}
	r := aiCreditsRequest("")
	r.SetPathValue("orgId", orgID)
	w := httptest.NewRecorder()
	NewWso2CloudRequestHandler(&fakeWso2CloudRequestClient{}, nil).WithSubscriptions(nil, []string{"us"}).WithAICredits(reader).
		ListAICreditOverrides(w, r)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"overrides":[]}` || reader.orgID != strings.ToLower(orgID) {
		t.Fatalf("status %d, body %q, org %q", w.Code, w.Body, reader.orgID)
	}
	r = aiCreditsRequest("")
	r.SetPathValue("orgId", "org-1")
	w = httptest.NewRecorder()
	NewWso2CloudRequestHandler(&fakeWso2CloudRequestClient{}, nil).WithAICredits(&fakeAICredits{}).ListAICreditOverrides(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("a bad id: status %d", w.Code)
	}
}

func TestWso2CloudRequestHandler_RaiseNeedsARegionHere(t *testing.T) {
	fake := &fakeWso2CloudRequestClient{}
	w := httptest.NewRecorder()
	NewWso2CloudRequestHandler(fake, nil).WithSubscriptions(nil, []string{"us"}).CreateRequest(w, wcrRequest(http.MethodPost,
		`{"type":"raise_ai_credit_limit","targetId":"org-1","targetLabel":"org-1","region":"eu","creditLimit":40000}`, testCsEngineerUser))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "EU region is not available") || len(fake.calls) != 0 {
		t.Fatalf("status %d, body %s, calls %+v", w.Code, w.Body, fake.calls)
	}
}
