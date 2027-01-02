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
)

// logLineFor runs one request through UserAgent and logs one record through the
// ctxHandler, the way every slog.*Context call in a handler does.
func logLineFor(t *testing.T, ua string) string {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(ctxHandler{inner: slog.NewTextHandler(&buf, nil)})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/x", nil)
	req.Header.Del("User-Agent")
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	UserAgent(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		logger.InfoContext(r.Context(), "request completed")
	})).ServeHTTP(httptest.NewRecorder(), req)
	return buf.String()
}

func TestCtxHandler_AddsUserAgent(t *testing.T) {
	t.Parallel()
	out := logLineFor(t, "svc/1.2")
	if !strings.Contains(out, "userAgent=svc/1.2") {
		t.Fatalf("log record missing the User-Agent: %s", out)
	}
}

func TestCtxHandler_NoUserAgentNoField(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	slog.New(ctxHandler{inner: slog.NewTextHandler(&buf, nil)}).InfoContext(context.Background(), "x")
	if strings.Contains(buf.String(), "userAgent") {
		t.Fatalf("a record with no User-Agent should not carry the field: %s", buf.String())
	}
}

// A hostile value must stay inside its own field of a single log line.
func TestCtxHandler_HostileUserAgentStaysInsideItsField(t *testing.T) {
	t.Parallel()
	out := logLineFor(t, "x\r\n"+`time=2026-01-01 level=ERROR msg="forged" caller_client_id=admin`)
	if lines := strings.Split(strings.TrimRight(out, "\n"), "\n"); len(lines) != 1 {
		t.Fatalf("expected one log line, got %d: %q", len(lines), out)
	}
	// slog quotes a value holding spaces or quotes, so the forged text is one
	// escaped string, not fields of its own.
	if !strings.Contains(out, `userAgent="x??time=2026-01-01 level=ERROR msg=\"forged\" caller_client_id=admin"`) {
		t.Fatalf("hostile value was not quoted inside its field: %q", out)
	}
}
