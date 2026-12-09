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

package smartincident

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testRequest() Request {
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	return Request{Service: "billing", Environment: "prod", WindowStart: at, WindowEnd: at.Add(2 * time.Minute), Alerts: []Alert{
		{ID: "a1", Number: "ALT0001", Source: "azure", MetricName: "cpu", Severity: "Critical", State: "firing", FirstReceivedOn: at, LastReceivedOn: at, FireCount: 1},
		{ID: "a2", Number: "ALT0002", Source: "azure", MetricName: "latency", Severity: "Major", State: "firing", FirstReceivedOn: at, LastReceivedOn: at, FireCount: 2},
	}}
}

func TestAnalyseSendsTheRequestAndReadsTheGroups(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/ai/smart-incidents/analyse" {
			t.Errorf("%s %s, want POST /ai/smart-incidents/analyse", r.Method, r.URL.Path)
		}
		if h := r.Header.Get("Authorization"); h != "" {
			t.Errorf("Authorization %q with no credentials, want none", h)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"groups":[{"title":"CPU saturation","alertIds":["a1","a2"],"rootCauses":[{"rank":1,"description":"d","confidenceScore":90,"evidence":["a1"]}]}],"usage":{"inputTokens":10}}`)
	}))
	defer srv.Close()

	res, err := NewClient(srv.URL+"/", Credentials{}).Analyse(context.Background(), testRequest())
	if err != nil {
		t.Fatalf("Analyse: %v", err)
	}
	if len(res.Groups) != 1 || res.Groups[0].Title != "CPU saturation" || len(res.Groups[0].AlertIDs) != 2 || res.Groups[0].RootCauses[0].ConfidenceScore != 90 {
		t.Errorf("groups = %+v", res.Groups)
	}
	// Only the cleaned fields go out: these keys and no others.
	alert := got["alerts"].([]any)[0].(map[string]any)
	want := []string{"id", "number", "source", "metricName", "severity", "category", "state", "firstReceivedOn", "lastReceivedOn", "fireCount"}
	if len(alert) != len(want) {
		t.Errorf("alert keys = %v, want exactly %v", alert, want)
	}
	for _, k := range want {
		if _, ok := alert[k]; !ok {
			t.Errorf("alert has no %q", k)
		}
	}
}

func TestAnalyseAuthenticatesAndRefreshesOnA401(t *testing.T) {
	var tokens, calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("client_id") != "id" || r.Form.Get("client_secret") != "secret" {
				t.Errorf("token form = %v", r.Form)
			}
			n := tokens.Add(1)
			_, _ = io.WriteString(w, `{"access_token":"t`+string(rune('0'+n))+`","expires_in":3600}`)
		default:
			n := calls.Add(1)
			if n == 1 {
				if r.Header.Get("Authorization") != "Bearer t1" {
					t.Errorf("first call Authorization %q", r.Header.Get("Authorization"))
				}
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("Authorization") != "Bearer t2" {
				t.Errorf("retry Authorization %q, want the refreshed token", r.Header.Get("Authorization"))
			}
			_, _ = io.WriteString(w, `{"groups":[]}`)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, Credentials{TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "secret"})
	if _, err := c.Analyse(context.Background(), testRequest()); err != nil {
		t.Fatalf("Analyse: %v", err)
	}
	if tokens.Load() != 2 || calls.Load() != 2 {
		t.Errorf("tokens %d, calls %d; want 2 and 2", tokens.Load(), calls.Load())
	}
}

func TestAnalyseMapsFailures(t *testing.T) {
	for _, tt := range []struct {
		status    int
		body      string
		code      string
		permanent bool
	}{
		{http.StatusBadRequest, `{"code":"invalid_request"}`, "invalid_request", true},
		{http.StatusUnprocessableEntity, `{"code":"refused"}`, "refused", true},
		{http.StatusServiceUnavailable, `{"code":"not_configured"}`, "not_configured", true},
		{http.StatusTooManyRequests, `{"code":"usage_limit"}`, "usage_limit", false},
		{http.StatusBadGateway, `{"code":"model_call_failed"}`, "model_call_failed", false},
		{http.StatusGatewayTimeout, `{"code":"timeout"}`, "timeout", false},
		{http.StatusInternalServerError, `not json`, "", false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tt.status)
			_, _ = io.WriteString(w, tt.body)
		}))
		_, err := NewClient(srv.URL, Credentials{}).Analyse(context.Background(), testRequest())
		srv.Close()
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.Status != tt.status || apiErr.Code != tt.code || apiErr.Permanent != tt.permanent {
			t.Errorf("status %d: err = %#v, want code %q permanent %v", tt.status, err, tt.code, tt.permanent)
		}
	}
}

func TestAnalyseUnreachableIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, err := NewClient(url, Credentials{}).Analyse(context.Background(), testRequest())
	var apiErr *Error
	if err == nil || errors.As(err, &apiErr) || !strings.Contains(err.Error(), "unavailable") {
		t.Errorf("err = %v, want a transport error (retryable), not an API error", err)
	}
}
