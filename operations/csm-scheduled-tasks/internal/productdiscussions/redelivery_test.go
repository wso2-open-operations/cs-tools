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

package productdiscussions

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/entity"
)

// redeliveryServer answers the redelivery route with status and body, and a token endpoint
// for the client; it records the requests the route got.
func redeliveryClient(t *testing.T, status int, body string, got *[]string) *entity.Client {
	t.Helper()
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	t.Cleanup(token.Close)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = append(*got, r.Method+" "+r.URL.Path)
		if r.ContentLength > 0 {
			t.Errorf("redelivery call sent a body of %d bytes", r.ContentLength)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(api.Close)
	c, err := entity.NewClient(entity.Config{BaseURL: api.URL, TokenURL: token.URL, ClientID: "id", ClientSecret: "s", Scopes: []string{"scope"}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func runRedelivery(t *testing.T, status int, body string) (error, []string) {
	var got []string
	c := redeliveryClient(t, status, body, &got)
	return RunWebhookRedelivery(c, "https://gateway.example", time.Minute)(context.Background()), got
}

func TestRunWebhookRedelivery_HappyPath(t *testing.T) {
	err, got := runRedelivery(t, 200, `{"checked":10,"redelivered":2,"skipped":8,"failed":0}`)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(got) != 1 || got[0] != "POST /product-work-items/webhook-redeliveries" {
		t.Errorf("requests = %v", got)
	}
}

func TestRunWebhookRedelivery_GivenUpWarnsAndDoesNotFailTheRun(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	err, _ := runRedelivery(t, 200, `{"checked":10,"redelivered":2,"skipped":6,"failed":0,"givenUp":2}`)
	if err != nil {
		t.Fatalf("givenUp alone must not fail the run, got %v", err)
	}
	for _, want := range []string{"givenUp=2", "2 webhook deliveries were given up after three redelivery attempts", "level=WARN"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("log lacks %q: %s", want, buf.String())
		}
	}
	buf.Reset()
	if err, _ := runRedelivery(t, 200, `{"checked":1,"failed":0}`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "given up") {
		t.Errorf("no warning expected without givenUp: %s", buf.String())
	}
	buf.Reset()
	if err, _ := runRedelivery(t, 200, `{"checked":5,"failed":1,"givenUp":3}`); err == nil {
		t.Error("failed > 0 must still fail the run")
	}
}

func TestRunWebhookRedelivery_NotConfiguredSucceeds(t *testing.T) {
	if err, _ := runRedelivery(t, 200, `{"skipped":"not_configured"}`); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestRunWebhookRedelivery_NotFoundSucceeds(t *testing.T) {
	if err, _ := runRedelivery(t, 404, `{"message":"not found"}`); err != nil {
		t.Fatalf("a 404 must succeed, got %v", err)
	}
}

func TestRunWebhookRedelivery_FailedFailsTheRun(t *testing.T) {
	err, _ := runRedelivery(t, 200, `{"checked":10,"redelivered":2,"skipped":5,"failed":3}`)
	if err == nil || !strings.Contains(err.Error(), "3 of 10 checked") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunWebhookRedelivery_NonSuccessStatusFails(t *testing.T) {
	for _, status := range []int{400, 403, 409, 500} {
		if err, _ := runRedelivery(t, status, `{}`); err == nil {
			t.Errorf("status %d must fail the run", status)
		}
	}
}

func TestRunWebhookRedelivery_BadBodyFails(t *testing.T) {
	if err, _ := runRedelivery(t, 200, `not json`); err == nil {
		t.Error("an unparseable answer must fail the run")
	}
}

func TestRunWebhookRedelivery_SkippedDecoding(t *testing.T) {
	cases := []struct {
		name, body string
		wantErr    bool
	}{
		{"null with failures", `{"checked":5,"redelivered":0,"failed":2,"skipped":null}`, true},
		{"unknown string", `{"skipped":"error","failed":3}`, true},
		{"unknown string, no failures", `{"skipped":"error"}`, true},
		{"not_configured", `{"skipped":"not_configured"}`, false},
		{"numeric, no failures", `{"checked":5,"redelivered":1,"skipped":4,"failed":0}`, false},
		{"numeric with failures", `{"checked":5,"skipped":2,"failed":1}`, true},
		{"absent, no failures", `{"checked":0,"failed":0}`, false},
		{"null, no failures", `{"skipped":null}`, false},
		{"bad type", `{"skipped":{"a":1}}`, true},
	}
	for _, c := range cases {
		err, _ := runRedelivery(t, 200, c.body)
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", c.name, err, c.wantErr)
		}
	}
	if err, _ := runRedelivery(t, 200, `{"skipped":"error","failed":3}`); err == nil || !strings.Contains(err.Error(), `"error"`) {
		t.Errorf("the error must quote the value, got %v", err)
	}
}

func TestRedeliveryTimeout(t *testing.T) {
	cases := []struct{ stale, want time.Duration }{
		{2 * time.Hour, 2 * time.Minute},     // hourly driver: capped at 2 minutes
		{3 * time.Minute, 2 * time.Minute},   // 3m - 1m margin = 2m
		{2 * time.Minute, time.Minute},       // 2m - 1m margin
		{30 * time.Second, 15 * time.Second}, // too short for the margin: halved
	}
	for _, c := range cases {
		if got := RedeliveryTimeout(c.stale); got != c.want {
			t.Errorf("RedeliveryTimeout(%s) = %s, want %s", c.stale, got, c.want)
		}
	}
}
