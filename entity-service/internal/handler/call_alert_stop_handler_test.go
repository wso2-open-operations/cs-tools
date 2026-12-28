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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// fakeCallAlertStopService answers with fixed values and records its input.
type fakeCallAlertStopService struct {
	perm    domain.CallAlertStopPermission
	stop    domain.CallAlertStop
	err     error
	gotType string
	gotReq  domain.CallAlertStopRequest
	called  bool
}

func (f *fakeCallAlertStopService) Permission(_ context.Context, targetType string) (domain.CallAlertStopPermission, error) {
	f.gotType = targetType
	return f.perm, f.err
}

func (f *fakeCallAlertStopService) Stop(_ context.Context, req domain.CallAlertStopRequest) (domain.CallAlertStop, error) {
	f.called = true
	f.gotReq = req
	return f.stop, f.err
}

// errorsToStatus is the mapping both stop routes share (writeServiceError).
var errorsToStatus = []struct {
	name string
	err  error
	want int
}{
	{"validation", &apierror.ValidationError{Msg: "targetType must be case, incident, git_issue or mail_alert"}, http.StatusBadRequest},
	{"forbidden", &apierror.ForbiddenError{Msg: "not allowed"}, http.StatusForbidden},
	{"unavailable", &apierror.ServiceUnavailableError{Msg: "no event bus"}, http.StatusServiceUnavailable},
}

// 10. GET /call-alert-stops/permission.
func TestCallAlertStopHandler_GetPermission(t *testing.T) {
	t.Run("passes the target type and answers canStop", func(t *testing.T) {
		for _, can := range []bool{true, false} {
			f := &fakeCallAlertStopService{perm: domain.CallAlertStopPermission{CanStop: can}}
			rec := httptest.NewRecorder()
			NewCallAlertStopHandler(f).GetPermission(rec, httptest.NewRequest(http.MethodGet, "/call-alert-stops/permission?targetType=incident", nil))
			if rec.Code != http.StatusOK || f.gotType != "incident" {
				t.Fatalf("status %d, targetType %q", rec.Code, f.gotType)
			}
			var body map[string]bool
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body) != 1 || body["canStop"] != can {
				t.Errorf("body %s, want {\"canStop\":%v}", rec.Body.String(), can)
			}
		}
	})
	t.Run("no target type is passed as empty", func(t *testing.T) {
		f := &fakeCallAlertStopService{}
		rec := httptest.NewRecorder()
		NewCallAlertStopHandler(f).GetPermission(rec, httptest.NewRequest(http.MethodGet, "/call-alert-stops/permission", nil))
		if rec.Code != http.StatusOK || f.gotType != "" || !strings.Contains(rec.Body.String(), `"canStop":false`) {
			t.Errorf("status %d, targetType %q, body %s", rec.Code, f.gotType, rec.Body.String())
		}
	})
	for _, tc := range errorsToStatus[:2] {
		t.Run("service "+tc.name, func(t *testing.T) {
			f := &fakeCallAlertStopService{err: tc.err}
			rec := httptest.NewRecorder()
			NewCallAlertStopHandler(f).GetPermission(rec, httptest.NewRequest(http.MethodGet, "/call-alert-stops/permission?targetType=x", nil))
			if rec.Code != tc.want {
				t.Errorf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

// 11. POST /call-alert-stops.
func TestCallAlertStopHandler_Stop(t *testing.T) {
	post := func(f *fakeCallAlertStopService, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/call-alert-stops", strings.NewReader(body))
		NewCallAlertStopHandler(f).Stop(rec, req)
		return rec
	}
	const good = `{"targetType":"case","targetId":"7a0c3a52-3a8e-4b0e-9b52-2d4f5f1c6a10","reason":"paged by mistake"}`

	t.Run("202 with the saved stop", func(t *testing.T) {
		f := &fakeCallAlertStopService{stop: domain.CallAlertStop{ID: "stop-1", TargetType: "case", Reason: "paged by mistake", Status: domain.CallAlertStopSent}}
		rec := post(f, good)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var got domain.CallAlertStop
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.ID != "stop-1" || got.Status != "sent" {
			t.Errorf("body %s (%v)", rec.Body.String(), err)
		}
		if f.gotReq.TargetType != "case" || f.gotReq.TargetID != "7a0c3a52-3a8e-4b0e-9b52-2d4f5f1c6a10" || f.gotReq.Reason != "paged by mistake" {
			t.Errorf("service got %+v", f.gotReq)
		}
	})
	for name, body := range map[string]string{
		"malformed JSON": `{"targetType":`,
		"unknown field":  `{"targetType":"case","targetId":"x","reason":"abc","extra":1}`,
		"empty body":     ``,
		"two objects":    good + good,
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeCallAlertStopService{}
			if rec := post(f, body); rec.Code != http.StatusBadRequest || f.called {
				t.Errorf("status %d, service called %v; want 400 and not called", rec.Code, f.called)
			}
		})
	}
	for _, tc := range errorsToStatus {
		t.Run("service "+tc.name, func(t *testing.T) {
			if rec := post(&fakeCallAlertStopService{err: tc.err}, good); rec.Code != tc.want {
				t.Errorf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}
