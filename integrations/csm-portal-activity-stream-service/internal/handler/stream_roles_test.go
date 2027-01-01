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
	"sync/atomic"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-portal-activity-stream-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-portal-activity-stream-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-portal-activity-stream-service/internal/stream"
)

const testReadRole = "example-case-reader"

// forbiddingClient refuses every case and counts the calls it receives.
func forbiddingClient(calls *atomic.Int32) *mockEntityCaseClient {
	return &mockEntityCaseClient{getCaseFn: func(context.Context, string) ([]byte, error) {
		calls.Add(1)
		return nil, &apierror.Error{StatusCode: http.StatusForbidden}
	}}
}

func withRoles(r *http.Request, roles ...string) *http.Request {
	user := &middleware.UserInfo{Email: "jane.doe@example.com", UserID: "uid-123", Roles: roles}
	return r.WithContext(middleware.WithUserInfo(r.Context(), user))
}

// openStream runs serve until it has either returned or written its stream
// headers, and reports the status.
func openStream(t *testing.T, serve http.HandlerFunc, req *http.Request) int {
	t.Helper()
	ctx, cancel := context.WithCancel(req.Context())
	w := newSyncRecorder()
	w.status = 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		serve(w, req.WithContext(ctx))
	}()
	waitFor(t, "a response status", func() bool { return w.Status() != 0 })
	cancel()
	<-done
	return w.Status()
}

func TestStreamReadRoles(t *testing.T) {
	tests := []struct {
		name       string
		configured []string
		held       []string
		wantStatus int
		wantCalls  bool
	}{
		{"listed role", []string{testReadRole}, []string{testReadRole}, http.StatusOK, false},
		{"one of several", []string{"other", " " + testReadRole + " "}, []string{"unrelated", testReadRole}, http.StatusOK, false},
		{"unlisted role", []string{testReadRole}, []string{"unrelated"}, http.StatusForbidden, true},
		{"case differs", []string{testReadRole}, []string{"Example-Case-Reader"}, http.StatusForbidden, true},
		{"no roles", []string{testReadRole}, nil, http.StatusForbidden, true},
		{"unset config", nil, []string{testReadRole}, http.StatusForbidden, true},
		{"empty entries never match", []string{"", "  "}, []string{""}, http.StatusForbidden, true},
	}
	for _, tt := range tests {
		for _, endpoint := range []string{"single", "multiplexed"} {
			t.Run(tt.name+"/"+endpoint, func(t *testing.T) {
				var calls atomic.Int32
				h := NewStreamHandler(forbiddingClient(&calls), stream.NewBroadcastHub()).WithReadRoles(tt.configured)

				var status int
				if endpoint == "single" {
					req := httptest.NewRequest(http.MethodGet, "/cases/"+streamTestCaseID+"/activities/stream", nil)
					req.SetPathValue("id", streamTestCaseID)
					status = openStream(t, h.StreamCaseActivities, withRoles(req, tt.held...))
				} else {
					req := httptest.NewRequest(http.MethodGet, "/cases/activities/stream?ids="+multiCaseA+","+multiCaseB, nil)
					status = openStream(t, h.StreamMultipleCaseActivities, withRoles(req, tt.held...))
				}

				if status != tt.wantStatus {
					t.Errorf("status = %d, want %d", status, tt.wantStatus)
				}
				if got := calls.Load() > 0; got != tt.wantCalls {
					t.Errorf("entity called = %v, want %v", got, tt.wantCalls)
				}
			})
		}
	}
}

// A role must not get a caller past id validation or the hub check.
func TestStreamReadRoles_KeepsValidationAndHubCheck(t *testing.T) {
	var calls atomic.Int32
	h := NewStreamHandler(forbiddingClient(&calls), stream.NewBroadcastHub()).WithReadRoles([]string{testReadRole})

	req := httptest.NewRequest(http.MethodGet, "/cases/not-a-uuid/activities/stream", nil)
	req.SetPathValue("id", "not-a-uuid")
	w := httptest.NewRecorder()
	h.StreamCaseActivities(w, withRoles(req, testReadRole))
	assertStatus(t, w, http.StatusBadRequest)

	w = httptest.NewRecorder()
	h.StreamMultipleCaseActivities(w, withRoles(httptest.NewRequest(http.MethodGet, "/cases/activities/stream?ids="+multiCaseA+",nope", nil), testReadRole))
	assertStatus(t, w, http.StatusBadRequest)

	noHub := NewStreamHandler(forbiddingClient(&calls), nil).WithReadRoles([]string{testReadRole})
	w = httptest.NewRecorder()
	noHub.StreamMultipleCaseActivities(w, withRoles(httptest.NewRequest(http.MethodGet, "/cases/activities/stream?ids="+multiCaseA, nil), testReadRole))
	assertStatus(t, w, http.StatusServiceUnavailable)

	if n := calls.Load(); n != 0 {
		t.Errorf("entity calls = %d, want 0", n)
	}
}
