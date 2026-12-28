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
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/csmai"
)

type fakePinger struct {
	err error
}

func (f fakePinger) Health(ctx context.Context) error {
	return f.err
}

// countingPinger records how many times Health was actually called, so tests
// can assert on whether GetHealthDependencies's TTL cache/collapsing
// suppressed a would-be upstream call.
type countingPinger struct {
	calls *int32
}

func (p countingPinger) Health(ctx context.Context) error {
	atomic.AddInt32(p.calls, 1)
	return nil
}

func TestHealthHandler_GetHealthDependencies_AllHealthy(t *testing.T) {
	h := NewHealthHandler(fakePinger{}, fakePinger{}, fakePinger{}, fakePinger{}, fakePinger{}).WithAIIntegration(fakePinger{}).WithEntityService(fakePinger{})

	w := httptest.NewRecorder()
	h.GetHealthDependencies(w, httptest.NewRequest(http.MethodGet, "/health/dependencies", nil))

	assertStatus(t, w, http.StatusOK)
	resp := decodeJSON[HealthDependenciesResponse](t, w)
	if resp.Status != "ok" {
		t.Errorf("Status = %q, want ok", resp.Status)
	}
	if len(resp.Dependencies) != 7 {
		t.Fatalf("len(Dependencies) = %d, want 7", len(resp.Dependencies))
	}
	for _, d := range resp.Dependencies {
		if d.Status != "ok" {
			t.Errorf("%s status = %q, want ok", d.Name, d.Status)
		}
	}
}

func TestHealthHandler_GetHealthDependencies_OneDown(t *testing.T) {
	h := NewHealthHandler(fakePinger{}, fakePinger{err: errors.New("boom")}, fakePinger{}, fakePinger{}, fakePinger{})

	w := httptest.NewRecorder()
	h.GetHealthDependencies(w, httptest.NewRequest(http.MethodGet, "/health/dependencies", nil))

	assertStatus(t, w, http.StatusServiceUnavailable)
	resp := decodeJSON[HealthDependenciesResponse](t, w)
	if resp.Status != "degraded" {
		t.Errorf("Status = %q, want degraded", resp.Status)
	}
	var sawUpdatesDown bool
	for _, d := range resp.Dependencies {
		if d.Name == "Updates Service" && d.Status == "down" {
			sawUpdatesDown = true
		}
	}
	if !sawUpdatesDown {
		t.Error("expected Updates Service to be reported down")
	}
}

// A failed check logs why (server side only) while the public response stays
// exactly as detail-free as before.
func TestHealthHandler_GetHealthDependencies_LogsWhyADependencyFailed(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		wantInLog []string
		wantNotIn []string
	}{
		{
			name:      "non-2xx logs the status, not the body",
			err:       fmt.Errorf("wrapped: %w", &apierror.Error{StatusCode: http.StatusServiceUnavailable, Body: "upstream-body-excerpt"}),
			wantInLog: []string{"dependency health check failed", `dependency="Updates Service"`, "upstreamStatus=503", "timeout=false", "elapsedMs="},
			wantNotIn: []string{"upstream-body-excerpt"},
		},
		{
			name: "failed token fetch logs the status, not the token response body",
			err: &url.Error{Op: "Get", URL: "https://updates.example.test/updates/health-check", Err: &oauth2.RetrieveError{
				Response: &http.Response{StatusCode: http.StatusServiceUnavailable},
				Body:     []byte("token-endpoint-body"),
			}},
			wantInLog: []string{`dependency="Updates Service"`, "source=token", "upstreamStatus=503"},
			wantNotIn: []string{"token-endpoint-body"},
		},
		{
			name:      "AI integration non-200 logs the status",
			err:       &csmai.Error{StatusCode: http.StatusBadGateway},
			wantInLog: []string{`dependency="Updates Service"`, "upstreamStatus=502"},
		},
		{
			name:      "deadline is flagged as a timeout",
			err:       fmt.Errorf("updates: health check: %w", context.DeadlineExceeded),
			wantInLog: []string{`dependency="Updates Service"`, "timeout=true", "context deadline exceeded"},
		},
		{
			name:      "transport error is logged as is",
			err:       errors.New("dial tcp: connection refused"),
			wantInLog: []string{`dependency="Updates Service"`, "timeout=false", "connection refused"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logged bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
			defer slog.SetDefault(prev)

			h := NewHealthHandler(fakePinger{}, fakePinger{err: tc.err}, nil, nil, nil)
			w := httptest.NewRecorder()
			h.GetHealthDependencies(w, httptest.NewRequest(http.MethodGet, "/health/dependencies", nil))

			assertStatus(t, w, http.StatusServiceUnavailable)
			body := w.Body.String()
			for _, leak := range []string{"503", "upstream-body-excerpt", "deadline", "refused", "wrapped"} {
				if strings.Contains(body, leak) {
					t.Errorf("response body carries failure detail %q: %s", leak, body)
				}
			}
			resp := decodeJSON[HealthDependenciesResponse](t, w)
			if resp.Status != "degraded" {
				t.Errorf("Status = %q, want degraded", resp.Status)
			}
			for _, d := range resp.Dependencies {
				if d.Name == "Updates Service" && d != (DependencyHealth{Name: "Updates Service", Status: "down"}) {
					t.Errorf("Updates Service entry = %+v, want only name and status down", d)
				}
			}

			out := logged.String()
			for _, want := range tc.wantInLog {
				if !strings.Contains(out, want) {
					t.Errorf("log missing %q: %s", want, out)
				}
			}
			for _, not := range tc.wantNotIn {
				if strings.Contains(out, not) {
					t.Errorf("log carries %q: %s", not, out)
				}
			}
			if strings.Count(out, "dependency health check failed") != 1 {
				t.Errorf("want exactly one failure line (healthy dependencies stay silent): %s", out)
			}
		})
	}
}

func TestHealthHandler_GetHealthDependencies_NotConfiguredIsNotDown(t *testing.T) {
	// notification/integration/engineering nil (unconfigured) must never drag
	// the overall status into "degraded" — that's a deployment choice, not a
	// dependency failure.
	h := NewHealthHandler(fakePinger{}, fakePinger{}, nil, nil, nil)

	w := httptest.NewRecorder()
	h.GetHealthDependencies(w, httptest.NewRequest(http.MethodGet, "/health/dependencies", nil))

	assertStatus(t, w, http.StatusOK)
	resp := decodeJSON[HealthDependenciesResponse](t, w)
	if resp.Status != "ok" {
		t.Errorf("Status = %q, want ok", resp.Status)
	}
	for _, d := range resp.Dependencies {
		switch d.Name {
		case "CSM Notification Service", "CSM Integration Service", "Engineering Entity Service", "CSM AI Integration Service", "Customer Entity Service":
			if d.Status != "not_configured" {
				t.Errorf("%s status = %q, want not_configured", d.Name, d.Status)
			}
		}
	}
}

func TestHealthHandler_GetHealthDependencies_EntityService(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pinger HealthPinger
		want   string
		code   int
	}{
		{"up", fakePinger{}, "ok", http.StatusOK},
		{"down", fakePinger{err: errors.New("down")}, "down", http.StatusServiceUnavailable},
	} {
		h := NewHealthHandler(fakePinger{}, fakePinger{}, nil, nil, nil).WithEntityService(tc.pinger)
		w := httptest.NewRecorder()
		h.GetHealthDependencies(w, httptest.NewRequest(http.MethodGet, "/health/dependencies", nil))
		assertStatus(t, w, tc.code)
		resp := decodeJSON[HealthDependenciesResponse](t, w)
		found := false
		for _, d := range resp.Dependencies {
			if d.Name == "Customer Entity Service" {
				found = true
				if d.Status != tc.want {
					t.Errorf("%s: status = %q, want %q", tc.name, d.Status, tc.want)
				}
			}
		}
		if !found {
			t.Errorf("%s: no Customer Entity Service entry", tc.name)
		}
	}
}

func TestHealthHandler_GetHealthDependencies_CachesWithinTTL(t *testing.T) {
	var calls int32
	pinger := countingPinger{calls: &calls}
	h := NewHealthHandler(pinger, pinger, pinger, pinger, pinger)

	fakeNow := time.Now()
	restore := healthNow
	healthNow = func() time.Time { return fakeNow }
	defer func() { healthNow = restore }()

	for i := 0; i < 5; i++ {
		w := httptest.NewRecorder()
		h.GetHealthDependencies(w, httptest.NewRequest(http.MethodGet, "/health/dependencies", nil))
		assertStatus(t, w, http.StatusOK)
	}
	if got := atomic.LoadInt32(&calls); got != 5 {
		t.Errorf("Health calls after 5 requests within the TTL = %d, want 5 (one fan-out of 5 dependencies, cached for the rest)", got)
	}

	// Once the TTL has elapsed, the next request must recompute.
	fakeNow = fakeNow.Add(dependencyHealthCacheTTL)
	w := httptest.NewRecorder()
	h.GetHealthDependencies(w, httptest.NewRequest(http.MethodGet, "/health/dependencies", nil))
	assertStatus(t, w, http.StatusOK)
	if got := atomic.LoadInt32(&calls); got != 10 {
		t.Errorf("Health calls after the TTL elapsed = %d, want 10 (a second fan-out of 5)", got)
	}
}

func TestHealthHandler_GetHealthDependencies_ChecksTheAIIntegrationService(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pinger HealthPinger
		want   string
	}{
		{"up", fakePinger{}, "ok"},
		{"down", fakePinger{err: errors.New("down")}, "down"},
	} {
		h := NewHealthHandler(fakePinger{}, fakePinger{}, nil, nil, nil).WithAIIntegration(tc.pinger)
		w := httptest.NewRecorder()
		h.GetHealthDependencies(w, httptest.NewRequest(http.MethodGet, "/health/dependencies", nil))
		resp := decodeJSON[HealthDependenciesResponse](t, w)
		found := false
		for _, d := range resp.Dependencies {
			if d.Name == "CSM AI Integration Service" {
				found = true
				if d.Status != tc.want {
					t.Errorf("%s: status = %q, want %q", tc.name, d.Status, tc.want)
				}
			}
		}
		if !found {
			t.Errorf("%s: no CSM AI Integration Service entry", tc.name)
		}
	}
}
