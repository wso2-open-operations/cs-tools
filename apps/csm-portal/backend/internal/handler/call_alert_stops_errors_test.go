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
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

const callAlertSecret = "internal-stack-trace-do-not-echo"

type callAlertErrCase struct {
	name string
	err  error
	want int
}

func callAlertUpstreamErr(status int) error {
	return &apierror.Error{StatusCode: status, Body: `{"message":"` + callAlertSecret + `"}`}
}

// What a browser sees for each entity failure on the reads (permission and
// chains): 401/403/404 become fixed messages, 502/503/504 become 503, every
// other status and a network error 500.
func callAlertReadErrorCases() []callAlertErrCase {
	return []callAlertErrCase{
		{"entity 401", callAlertUpstreamErr(http.StatusUnauthorized), http.StatusUnauthorized},
		{"entity 403", callAlertUpstreamErr(http.StatusForbidden), http.StatusForbidden},
		{"entity 404", callAlertUpstreamErr(http.StatusNotFound), http.StatusNotFound},
		{"entity 500", callAlertUpstreamErr(http.StatusInternalServerError), http.StatusInternalServerError},
		{"entity 503", callAlertUpstreamErr(http.StatusServiceUnavailable), http.StatusServiceUnavailable},
		{"network error", errors.New("dial tcp 10.0.0.1:443: connection refused"), http.StatusInternalServerError},
	}
}

func TestCallAlertStopPermission_UpstreamErrors(t *testing.T) {
	for _, tc := range callAlertReadErrorCases() {
		t.Run(tc.name, func(t *testing.T) {
			c := &fakeCallAlertStopClient{err: tc.err}
			w := httptest.NewRecorder()
			NewCallAlertStopHandler(c).GetPermission(w, stopRequest(http.MethodGet, "", true))
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d (%s)", w.Code, tc.want, w.Body.String())
			}
			if strings.Contains(w.Body.String(), callAlertSecret) || strings.Contains(w.Body.String(), "connection refused") {
				t.Fatalf("upstream detail echoed: %s", w.Body.String())
			}
		})
	}
}

func TestCallAlertStop_UpstreamErrors(t *testing.T) {
	for _, tc := range []callAlertErrCase{
		{"entity 401", callAlertUpstreamErr(http.StatusUnauthorized), http.StatusUnauthorized},
		{"entity 404", callAlertUpstreamErr(http.StatusNotFound), http.StatusNotFound},
		{"entity 409", callAlertUpstreamErr(http.StatusConflict), http.StatusConflict},
		{"entity 422", callAlertUpstreamErr(http.StatusUnprocessableEntity), http.StatusUnprocessableEntity},
		{"entity 500", callAlertUpstreamErr(http.StatusInternalServerError), http.StatusInternalServerError},
		{"entity 503", callAlertUpstreamErr(http.StatusServiceUnavailable), http.StatusServiceUnavailable},
		{"network error", errors.New("dial tcp 10.0.0.1:443: connection refused"), http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &fakeCallAlertStopClient{err: tc.err}
			w := httptest.NewRecorder()
			NewCallAlertStopHandler(c).Stop(w, stopRequest(http.MethodPost, stopBody, true))
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d (%s)", w.Code, tc.want, w.Body.String())
			}
			// The 409 reason is shown on purpose (it is in the entity's own
			// envelope); every other status must not echo the upstream body.
			if tc.want != http.StatusConflict && strings.Contains(w.Body.String(), callAlertSecret) {
				t.Fatalf("upstream body echoed: %s", w.Body.String())
			}
			if strings.Contains(w.Body.String(), "connection refused") {
				t.Fatalf("network error echoed: %s", w.Body.String())
			}
		})
	}
}

func TestCallAlertStop_BodyLimits(t *testing.T) {
	big := `{"reason":"` + strings.Repeat("a", maxRequestBodyBytes) + `"}`
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"empty body":     {"", http.StatusBadRequest},
		"over the limit": {big, http.StatusRequestEntityTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			c := &fakeCallAlertStopClient{}
			w := httptest.NewRecorder()
			NewCallAlertStopHandler(c).Stop(w, stopRequest(http.MethodPost, tc.body, true))
			if w.Code != tc.want || c.calls != 0 {
				t.Fatalf("status %d (want %d), upstream calls %d", w.Code, tc.want, c.calls)
			}
		})
	}
}

func TestCallAlertChains_UpstreamErrors(t *testing.T) {
	const id = "3f1c2b3a-1111-4c2d-9e8f-000000000001"
	req := func(query string) *http.Request {
		r := stopRequest(http.MethodGet, "", true)
		r.URL.RawQuery = query
		return r
	}
	for _, tc := range callAlertReadErrorCases() {
		t.Run(tc.name, func(t *testing.T) {
			c := &fakeCallAlertStopClient{err: tc.err}
			w := httptest.NewRecorder()
			NewCallAlertStopHandler(c).ListChains(w, req("targetType=case&targetId="+id))
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d (%s)", w.Code, tc.want, w.Body.String())
			}
			if strings.Contains(w.Body.String(), callAlertSecret) || strings.Contains(w.Body.String(), "connection refused") {
				t.Fatalf("upstream detail echoed: %s", w.Body.String())
			}
		})
	}
	for name, query := range map[string]string{
		"mail_alert": "targetType=mail_alert&targetId=" + id,
		"empty type": "targetType=&targetId=" + id,
	} {
		t.Run(name+" refused", func(t *testing.T) {
			c := &fakeCallAlertStopClient{}
			w := httptest.NewRecorder()
			NewCallAlertStopHandler(c).ListChains(w, req(query))
			if w.Code != http.StatusBadRequest || c.calls != 0 {
				t.Fatalf("status %d, upstream calls %d", w.Code, c.calls)
			}
		})
	}
}
