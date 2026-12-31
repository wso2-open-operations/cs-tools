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

package middleware

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// serveThroughLogger runs h behind Logger on a real server, calls it once and
// returns what was logged. abort makes the client give up while h is running.
func serveThroughLogger(t *testing.T, abort bool, h http.HandlerFunc) string {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(ctxHandler{inner: slog.NewTextHandler(&logs, nil)}))
	t.Cleanup(func() { slog.SetDefault(previous) })

	entered := make(chan struct{})
	logged := Logger(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		if abort {
			<-r.Context().Done()
		}
		h(w, r)
	}))
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		logged.ServeHTTP(w, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if abort {
		go func() { <-entered; cancel() }()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := http.DefaultClient.Do(req); err == nil {
		_ = res.Body.Close()
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not finish")
	}
	return logs.String()
}

func failWith(status int, ctxFor func(*http.Request) context.Context) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slog.ErrorContext(ctxFor(r), "upstream call failed")
		w.WriteHeader(status)
	}
}

func requestContext(r *http.Request) context.Context { return r.Context() }

func TestLogger_ClientAbortIsNotAServerError(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable} {
		out := serveThroughLogger(t, true, failWith(status, requestContext))
		if !strings.Contains(out, "status=499") {
			t.Errorf("status %d: access log should record 499, got %s", status, out)
		}
		if strings.Contains(out, "level=ERROR") || !strings.Contains(out, "level=WARN") {
			t.Errorf("status %d: failure should be logged at WARN, got %s", status, out)
		}
	}
}

func TestLogger_FailuresWithTheClientPresentStayServerErrors(t *testing.T) {
	cases := map[string]func(*http.Request) context.Context{
		"upstream failure": requestContext,
		"server side timeout": func(r *http.Request) context.Context {
			ctx, cancel := context.WithTimeout(r.Context(), -time.Second)
			cancel()
			return ctx
		},
		"context this service cancelled": func(r *http.Request) context.Context {
			ctx, cancel := context.WithCancel(r.Context())
			cancel()
			return ctx
		},
	}
	for name, ctxFor := range cases {
		out := serveThroughLogger(t, false, failWith(http.StatusInternalServerError, ctxFor))
		if !strings.Contains(out, "status=500") || !strings.Contains(out, "level=ERROR") {
			t.Errorf("%s: want 500 logged at ERROR, got %s", name, out)
		}
	}
}

func TestLogger_DetachedWorkFailureStaysAnError(t *testing.T) {
	out := serveThroughLogger(t, true, failWith(http.StatusOK, func(r *http.Request) context.Context {
		return context.WithoutCancel(r.Context())
	}))
	if !strings.Contains(out, "level=ERROR") {
		t.Errorf("work detached from the request should still log ERROR, got %s", out)
	}
}
