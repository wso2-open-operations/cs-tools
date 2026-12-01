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
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-integration-service/internal/apierror"
)

type fakeProductDashboardClient struct {
	body     []byte
	err      error
	gotRoute string
	gotQuery string
}

func (f *fakeProductDashboardClient) GetProductDashboardOverview(_ context.Context, q string) ([]byte, error) {
	f.gotRoute, f.gotQuery = "overview", q
	return f.body, f.err
}

func (f *fakeProductDashboardClient) GetProductDashboardTimeseries(_ context.Context, q string) ([]byte, error) {
	f.gotRoute, f.gotQuery = "timeseries", q
	return f.body, f.err
}

func (f *fakeProductDashboardClient) GetProductDashboardItems(_ context.Context, q string) ([]byte, error) {
	f.gotRoute, f.gotQuery = "items", q
	return f.body, f.err
}

func productDashboardRoutes(h *ProductDashboardHandler) []struct {
	name    string
	path    string
	query   string
	handler http.HandlerFunc
} {
	return []struct {
		name    string
		path    string
		query   string
		handler http.HandlerFunc
	}{
		{"overview", "/product-dashboard/overview", "products=a&products=b%20c&priorities=P1&priorities=none", h.GetOverview},
		{"timeseries", "/product-dashboard/timeseries", "clock=resolution&days=30&products=Unmapped%3Aorg%2Frepo&products=x", h.GetTimeseries},
		{"items", "/product-dashboard/items", "bucket=violated&clock=acknowledgement&statuses=a&statuses=b&priorities=P4&q=a+b&limit=5", h.GetItems},
	}
}

func TestProductDashboard_ForwardsRawQueryAndBody(t *testing.T) {
	body := []byte(`{"items":[],"total":0,"priority":null}`)
	f := &fakeProductDashboardClient{body: body}
	for _, tc := range productDashboardRoutes(NewProductDashboardHandler(f)) {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler(rec, httptest.NewRequest(http.MethodGet, tc.path+"?"+tc.query, nil))

			if f.gotRoute != tc.name {
				t.Errorf("upstream route = %q, want %q", f.gotRoute, tc.name)
			}
			if f.gotQuery != tc.query {
				t.Errorf("query = %q, want byte-for-byte %q", f.gotQuery, tc.query)
			}
			assertStatus(t, rec, http.StatusOK)
			assertContentType(t, rec, "application/json")
			if rec.Body.String() != string(body) {
				t.Errorf("body = %s, want %s", rec.Body.String(), body)
			}
		})
	}
}

func TestProductDashboard_NoQueryForwardsEmpty(t *testing.T) {
	f := &fakeProductDashboardClient{body: []byte(`{}`)}
	rec := httptest.NewRecorder()
	NewProductDashboardHandler(f).GetOverview(rec, httptest.NewRequest(http.MethodGet, "/product-dashboard/overview", nil))
	if f.gotQuery != "" {
		t.Errorf("query = %q, want empty", f.gotQuery)
	}
	assertStatus(t, rec, http.StatusOK)
}

func TestProductDashboard_Upstream400KeepsValidationMessage(t *testing.T) {
	const msg = "clock is required unless metric is open"
	f := &fakeProductDashboardClient{err: &apierror.Error{StatusCode: http.StatusBadRequest, Body: `{"message":"` + msg + `"}`}}
	for _, tc := range productDashboardRoutes(NewProductDashboardHandler(f)) {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler(rec, httptest.NewRequest(http.MethodGet, tc.path+"?"+tc.query, nil))
			assertStatus(t, rec, http.StatusBadRequest)
			assertErrorMessage(t, rec, msg)
		})
	}
}

func TestProductDashboard_UpstreamErrorsAreMapped(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"401", &apierror.Error{StatusCode: http.StatusUnauthorized}, http.StatusUnauthorized},
		{"403", &apierror.Error{StatusCode: http.StatusForbidden}, http.StatusForbidden},
		{"404", &apierror.Error{StatusCode: http.StatusNotFound}, http.StatusNotFound},
		{"500", &apierror.Error{StatusCode: http.StatusInternalServerError, Body: "boom"}, http.StatusInternalServerError},
		{"502", &apierror.Error{StatusCode: http.StatusBadGateway}, http.StatusServiceUnavailable},
		{"503", &apierror.Error{StatusCode: http.StatusServiceUnavailable}, http.StatusServiceUnavailable},
		{"transport", errors.New("dial tcp: connection refused"), http.StatusInternalServerError},
	}
	for _, c := range cases {
		f := &fakeProductDashboardClient{err: c.err}
		for _, tc := range productDashboardRoutes(NewProductDashboardHandler(f)) {
			t.Run(tc.name+"/"+c.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				tc.handler(rec, httptest.NewRequest(http.MethodGet, tc.path+"?"+tc.query, nil))
				assertStatus(t, rec, c.want)
				if rec.Body.String() == "boom" {
					t.Error("raw upstream body leaked")
				}
			})
		}
	}
}
