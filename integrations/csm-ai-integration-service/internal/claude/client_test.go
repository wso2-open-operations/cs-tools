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

package claude

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
)

const fakeMessage = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-5",
"content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","stop_sequence":null,
"usage":{"input_tokens":1,"output_tokens":1}}`

func sendOne(t *testing.T, client anthropic.Client) (*anthropic.Message, error) {
	t.Helper()
	return client.Messages.New(context.Background(), anthropic.MessageNewParams{
		Model:     "claude-sonnet-5-5",
		MaxTokens: 20,
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock("Say hi"))},
	})
}

func TestNewClient_CallsTheGatewayWithOnlyTheKey(t *testing.T) {
	// Variables the SDK would read by default. None may reach the request.
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("ANTHROPIC_API_KEY", "env-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "env-token")
	t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "X-Injected: yes")

	var got *http.Request
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fakeMessage)
	}))
	defer srv.Close()

	client := NewClient(Config{APIKey: "test-key", BaseURL: srv.URL + "/team/proxy", Timeout: 5 * time.Second})
	msg, err := sendOne(t, client)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got.URL.Path != "/team/proxy/v1/messages" {
		t.Errorf("path = %q, want the base URL's path + /v1/messages", got.URL.Path)
	}
	if k := got.Header.Get("X-Api-Key"); k != "test-key" {
		t.Errorf("x-api-key = %q, want the configured key", k)
	}
	if a := got.Header.Get("Authorization"); a != "" {
		t.Errorf("Authorization = %q, want none (ANTHROPIC_AUTH_TOKEN must be ignored)", a)
	}
	if got.Header.Get("X-Injected") != "" {
		t.Error("ANTHROPIC_CUSTOM_HEADERS reached the request")
	}
	if got.Header.Get("Anthropic-Version") == "" {
		t.Error("no anthropic-version header")
	}
	if !strings.Contains(body, `"model":"claude-sonnet-5-5"`) {
		t.Errorf("body = %s, want the model", body)
	}
	if len(msg.Content) != 1 || msg.Content[0].Text != "hi" {
		t.Errorf("content = %+v, want the fake reply", msg.Content)
	}
}

// TestNewClient_SendsTheKeyInTheGatewaysHeader: with APIKeyHeader set, the key
// goes in that header only, never also as x-api-key, so it reaches no further
// than the gateway that reads it.
func TestNewClient_SendsTheKeyInTheGatewaysHeader(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fakeMessage)
	}))
	defer srv.Close()

	client := NewClient(Config{APIKey: "test-key", APIKeyHeader: "API-Key", BaseURL: srv.URL, Timeout: 5 * time.Second})
	if _, err := sendOne(t, client); err != nil {
		t.Fatalf("call: %v", err)
	}
	if k := got.Header.Get("API-Key"); k != "test-key" {
		t.Errorf("API-Key = %q, want the configured key", k)
	}
	if k := got.Header.Values("X-Api-Key"); len(k) != 0 {
		t.Errorf("x-api-key = %q, want none when another header carries the key", k)
	}
	if a := got.Header.Get("Authorization"); a != "" {
		t.Errorf("Authorization = %q, want none", a)
	}
}

// TestNewClient_XAPIKeyHeaderIsTheDefault: naming the default header, in any
// case, sends the key as x-api-key exactly once.
func TestNewClient_XAPIKeyHeaderIsTheDefault(t *testing.T) {
	for _, header := range []string{"", "x-api-key", "X-API-KEY"} {
		var got *http.Request
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.Clone(context.Background())
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, fakeMessage)
		}))
		if _, err := sendOne(t, NewClient(Config{APIKey: "k", APIKeyHeader: header, BaseURL: srv.URL, Timeout: 5 * time.Second})); err != nil {
			t.Fatalf("%q: call: %v", header, err)
		}
		srv.Close()
		if k := got.Header.Values("X-Api-Key"); len(k) != 1 || k[0] != "k" {
			t.Errorf("%q: x-api-key = %q, want the key once", header, k)
		}
	}
}

func TestNewClient_RetriesOnceThenGivesUp(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After-Ms", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	}))
	defer srv.Close()

	_, err := sendOne(t, NewClient(Config{APIKey: "k", BaseURL: srv.URL, Timeout: 5 * time.Second}))
	if err == nil {
		t.Fatal("want an error from a gateway that is always unavailable")
	}
	if n := calls.Load(); n != 1+maxRetries {
		t.Errorf("calls = %d, want %d (one attempt, %d retry)", n, 1+maxRetries, maxRetries)
	}
}

func TestNewClient_TimeoutBoundsTheCall(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	start := time.Now()
	_, err := sendOne(t, NewClient(Config{APIKey: "k", BaseURL: srv.URL, Timeout: 100 * time.Millisecond}))
	if err == nil {
		t.Fatal("want an error from a gateway that never answers")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v, want about (1+%d) x 100ms", took, maxRetries)
	}
}

// limitGateway answers every call with status and the given header, and counts
// the calls.
func limitGateway(t *testing.T, status int, header, value string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(header, value)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"limit reached"}}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// TestNewClient_ALongRetryAfterIsNotWaitedFor: a failed answer asking for a
// wait longer than maxRetryWait (in seconds, milliseconds or as a date) is
// returned at once, after one call, whatever its status.
func TestNewClient_ALongRetryAfterIsNotWaitedFor(t *testing.T) {
	for _, tc := range []struct {
		name, header, value string
		status              int
	}{
		{"429, seconds", "Retry-After", "120", http.StatusTooManyRequests},
		{"429, over the cap but within the deadline", "Retry-After", "10", http.StatusTooManyRequests},
		{"429, milliseconds", "Retry-After-Ms", "60000", http.StatusTooManyRequests},
		{"429, a date", "Retry-After", time.Now().Add(2 * time.Minute).UTC().Format(http.TimeFormat), http.StatusTooManyRequests},
		{"529, overloaded", "Retry-After", "120", 529},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := limitGateway(t, tc.status, tc.header, tc.value)
			start := time.Now()
			_, err := sendOne(t, NewClient(Config{APIKey: "k", BaseURL: srv.URL, Timeout: 30 * time.Second}))
			var apiErr *anthropic.Error
			if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status {
				t.Fatalf("err = %v, want the gateway's %d", err, tc.status)
			}
			if n := calls.Load(); n != 1 {
				t.Errorf("calls = %d, want 1 (no retry)", n)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("took %v, want the failure at once", took)
			}
		})
	}
}

// TestNewClient_AShortRetryAfterKeepsTheRetry: a wait within maxRetryWait
// keeps the SDK's one retry.
func TestNewClient_AShortRetryAfterKeepsTheRetry(t *testing.T) {
	srv, calls := limitGateway(t, http.StatusTooManyRequests, "Retry-After", "0")
	if _, err := sendOne(t, NewClient(Config{APIKey: "k", BaseURL: srv.URL, Timeout: 5 * time.Second})); err == nil {
		t.Fatal("want the 429")
	}
	if n := calls.Load(); n != 1+maxRetries {
		t.Errorf("calls = %d, want %d", n, 1+maxRetries)
	}
}

// TestNewClient_ARetryAfterPastTheDeadlineIsNotWaitedFor: a wait within
// maxRetryWait that would end after the call's deadline returns the 429 at
// once, not the deadline running out during the wait.
func TestNewClient_ARetryAfterPastTheDeadlineIsNotWaitedFor(t *testing.T) {
	srv, calls := limitGateway(t, http.StatusTooManyRequests, "Retry-After-Ms", "2000")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	client := NewClient(Config{APIKey: "k", BaseURL: srv.URL, Timeout: 5 * time.Second})
	_, err := client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     "claude-sonnet-5-5",
		MaxTokens: 20,
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock("Say hi"))},
	})
	var apiErr *anthropic.Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the 429, not the deadline", err)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("calls = %d, want 1", n)
	}
}
