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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-ai-integration-service/internal/smartincidents"
)

type fakeAnalyzer struct {
	res smartincidents.Result
	err error
	got smartincidents.Request
}

func (f *fakeAnalyzer) Analyze(_ context.Context, req smartincidents.Request) (smartincidents.Result, error) {
	f.got = req
	return f.res, f.err
}

const analyseBody = `{"service":"checkout-api","environment":"prod","windowStart":"2026-12-08T10:00:00Z","windowEnd":"2026-12-08T10:02:00Z",
 "alerts":[{"id":"a1","number":"ALT1","source":"azure","metricName":"db","severity":"critical","category":"availability","state":"firing",
  "firstReceivedOn":"2026-12-08T10:00:00Z","lastReceivedOn":"2026-12-08T10:00:00Z","fireCount":1},
  {"id":"a2","number":"ALT2","source":"azure","metricName":"http","severity":"high","category":"availability","state":"firing",
  "firstReceivedOn":"2026-12-08T10:00:30Z","lastReceivedOn":"2026-12-08T10:01:00Z","fireCount":2}]}`

func analyse(t *testing.T, a smartIncidentAnalyzer, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	(&SmartIncidentHandler{analyzer: a}).Analyse(rec, httptest.NewRequest(http.MethodPost, "/ai/smart-incidents/analyse", strings.NewReader(body)))
	return rec
}

func TestAnalyseReturnsTheGroups(t *testing.T) {
	fake := &fakeAnalyzer{res: smartincidents.Result{
		Groups: []smartincidents.Group{{Title: "Database outage", AlertIDs: []string{"a1", "a2"},
			RootCauses: []smartincidents.RootCause{{Rank: 1, Description: "db down", ConfidenceScore: 95, Evidence: []string{"a1"}}}}},
		Usage: smartincidents.Usage{InputTokens: 10, OutputTokens: 5},
	}}
	rec := analyse(t, fake, analyseBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var got struct {
		Groups []struct {
			Title      string   `json:"title"`
			AlertIDs   []string `json:"alertIds"`
			RootCauses []struct {
				Rank            int `json:"rank"`
				ConfidenceScore int `json:"confidenceScore"`
			} `json:"rootCauses"`
		} `json:"groups"`
		Usage struct {
			InputTokens int64 `json:"inputTokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Groups) != 1 || got.Groups[0].Title != "Database outage" || got.Groups[0].RootCauses[0].Rank != 1 || got.Usage.InputTokens != 10 {
		t.Errorf("body %s", rec.Body)
	}
	if fake.got.Alerts[1].FireCount != 2 || fake.got.Service != "checkout-api" {
		t.Errorf("request not passed on: %+v", fake.got)
	}
}

func TestAnalyseRefusesABadBody(t *testing.T) {
	for name, body := range map[string]string{
		"unknown field": `{"service":"s","environment":"e","alerts":[],"rawBody":"x"}`,
		"two objects":   analyseBody + analyseBody,
		"not json":      `nope`,
		"too large":     `{"service":"` + strings.Repeat("x", smartIncidentBodyLimit) + `"}`,
	} {
		rec := analyse(t, &fakeAnalyzer{}, body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeInvalidRequest) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestAnalyseMapsErrors(t *testing.T) {
	for err, want := range map[error]int{
		fmt.Errorf("%w: x", smartincidents.ErrInvalidRequest):                      http.StatusBadRequest,
		smartincidents.ErrNotConfigured:                                            http.StatusServiceUnavailable,
		smartincidents.ErrRefused:                                                  http.StatusUnprocessableEntity,
		smartincidents.ErrTruncated:                                                http.StatusBadGateway,
		fmt.Errorf("%w: x", smartincidents.ErrUnusable):                            http.StatusBadGateway,
		fmt.Errorf("%w: %w", smartincidents.ErrCall, smartincidents.ErrUsageLimit): http.StatusTooManyRequests,
		fmt.Errorf("%w: %w", smartincidents.ErrCall, context.DeadlineExceeded):     http.StatusGatewayTimeout,
		fmt.Errorf("%w: boom", smartincidents.ErrCall):                             http.StatusBadGateway,
	} {
		if rec := analyse(t, &fakeAnalyzer{err: err}, analyseBody); rec.Code != want {
			t.Errorf("%v: %d, want %d", err, rec.Code, want)
		}
	}
}
