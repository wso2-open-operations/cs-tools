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
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// fakeCallAlertChainService answers with fixed values and records its input.
type fakeCallAlertChainService struct {
	list       domain.CallAlertChainList
	err        error
	putCalled  bool
	gotChainID string
	gotReport  domain.CallAlertChainReport
	gotType    string
	gotTarget  string
}

func (f *fakeCallAlertChainService) Put(_ context.Context, chainID string, r domain.CallAlertChainReport) error {
	f.putCalled = true
	f.gotChainID, f.gotReport = chainID, r
	return f.err
}

func (f *fakeCallAlertChainService) List(_ context.Context, targetType, targetID string) (domain.CallAlertChainList, error) {
	f.gotType, f.gotTarget = targetType, targetID
	return f.list, f.err
}

// chainMux registers the two routes as routes.go does, so the path value is set.
func chainMux(f *fakeCallAlertChainService) *http.ServeMux {
	h := NewCallAlertChainHandler(f)
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /call-alert-chains/{chainId}", h.Put)
	mux.HandleFunc("GET /call-alert-chains", h.List)
	return mux
}

const handlerChainID = "SRE:incident:6f1c2a9e-1b2c-4d5e-8f90-1234567890ab:1796803200000"

// 16. PUT /call-alert-chains/{chainId}.
func TestCallAlertChainHandler_Put(t *testing.T) {
	start := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	report := domain.CallAlertChainReport{TargetType: "incident", TargetID: "6f1c2a9e-1b2c-4d5e-8f90-1234567890ab", Ladder: "SRE",
		Status: "running", StartedAt: start, ReportedAt: start, Levels: []domain.CallAlertChainLevel{}}
	good, _ := json.Marshal(report)
	put := func(f *fakeCallAlertChainService, body []byte) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		chainMux(f).ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/call-alert-chains/"+handlerChainID, bytes.NewReader(body)))
		return rec
	}

	t.Run("204 and the path id passed through", func(t *testing.T) {
		f := &fakeCallAlertChainService{}
		rec := put(f, good)
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
		}
		if f.gotChainID != handlerChainID || f.gotReport.Ladder != "SRE" || f.gotReport.Status != "running" || !f.gotReport.StartedAt.Equal(start) {
			t.Errorf("service got %q %+v", f.gotChainID, f.gotReport)
		}
	})
	for name, body := range map[string][]byte{
		"bad JSON":      []byte(`{"targetType":`),
		"unknown field": []byte(`{"targetType":"case","bogus":true}`),
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeCallAlertChainService{}
			if rec := put(f, body); rec.Code != http.StatusBadRequest || f.putCalled {
				t.Errorf("status %d, service called %v; want 400 and not called", rec.Code, f.putCalled)
			}
		})
	}
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"validation", &apierror.ValidationError{Msg: "the chain id must match"}, http.StatusBadRequest},
		{"forbidden", &apierror.ForbiddenError{Msg: "reported by a service credential"}, http.StatusForbidden},
	} {
		t.Run("service "+tc.name, func(t *testing.T) {
			if rec := put(&fakeCallAlertChainService{err: tc.err}, good); rec.Code != tc.want {
				t.Errorf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

// 17. GET /call-alert-chains.
func TestCallAlertChainHandler_List(t *testing.T) {
	get := func(f *fakeCallAlertChainService, url string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		chainMux(f).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		return rec
	}
	t.Run("200 with the chains", func(t *testing.T) {
		f := &fakeCallAlertChainService{list: domain.CallAlertChainList{Chains: []domain.CallAlertChain{
			{ChainID: handlerChainID, CallAlertChainReport: domain.CallAlertChainReport{Status: "running", Levels: []domain.CallAlertChainLevel{}}},
		}}}
		rec := get(f, "/call-alert-chains?targetType=incident&targetId=6f1c2a9e-1b2c-4d5e-8f90-1234567890ab")
		if rec.Code != http.StatusOK || f.gotType != "incident" || f.gotTarget != "6f1c2a9e-1b2c-4d5e-8f90-1234567890ab" {
			t.Fatalf("status %d, got %q %q", rec.Code, f.gotType, f.gotTarget)
		}
		var body domain.CallAlertChainList
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Chains) != 1 || body.Chains[0].ChainID != handlerChainID || body.Chains[0].Status != "running" {
			t.Errorf("body %s (%v)", rec.Body.String(), err)
		}
	})
	t.Run("an empty list is a list", func(t *testing.T) {
		rec := get(&fakeCallAlertChainService{list: domain.CallAlertChainList{Chains: []domain.CallAlertChain{}}}, "/call-alert-chains?targetType=case&targetId=x")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"chains":[]`) {
			t.Errorf("status %d, body %s", rec.Code, rec.Body.String())
		}
	})
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"validation", &apierror.ValidationError{Msg: "targetType must be case or incident"}, http.StatusBadRequest},
		{"forbidden", &apierror.ForbiddenError{Msg: "not allowed"}, http.StatusForbidden},
	} {
		t.Run("service "+tc.name, func(t *testing.T) {
			if rec := get(&fakeCallAlertChainService{err: tc.err}, "/call-alert-chains?targetType=case&targetId=x"); rec.Code != tc.want {
				t.Errorf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}
