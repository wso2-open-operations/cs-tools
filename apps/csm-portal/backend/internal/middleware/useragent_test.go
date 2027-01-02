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
	"sync"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
)

const browserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

func TestSanitizeUserAgent(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"a browser value is unchanged", browserUA, browserUA},
		{"empty stays empty", "", ""},
		{"only spaces is empty", "   ", ""},
		{"surrounding spaces are trimmed", "  curl/8.4.0 ", "curl/8.4.0"},
		{"a line break cannot start a forged log line", "Mozilla/5.0\r\n2026/01/01 level=ERROR msg=forged", "Mozilla/5.0??2026/01/01 level=ERROR msg=forged"},
		{"a bare line feed", "a\nb", "a?b"},
		{"a terminal escape sequence", "a\x1b[2Jb", "a?[2Jb"},
		{"NUL and DEL", "a\x00b\x7fc", "a?b?c"},
		{"a tab", "a\tb", "a?b"},
		{"a bidirectional override", "ab\u202ecd", "ab?cd"},
		{"a zero-width space", "a\u200bb", "a?b"},
		{"invalid UTF-8", "a\xff\xfeb", "a??b"},
		{"non-ASCII text", "caf\u00e9", "caf?"},
		{"exactly the cap is kept whole", strings.Repeat("a", maxUserAgentLen), strings.Repeat("a", maxUserAgentLen)},
		{"one past the cap is cut and marked", strings.Repeat("a", maxUserAgentLen+1), strings.Repeat("a", maxUserAgentLen) + userAgentTruncated},
		{"a long value is cut and marked", strings.Repeat("a", maxUserAgentLen+50), strings.Repeat("a", maxUserAgentLen) + userAgentTruncated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SanitizeUserAgent(tt.in); got != tt.want {
				t.Errorf("SanitizeUserAgent(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// A hostile value must never be able to leave anything but printable ASCII.
func TestSanitizeUserAgent_OutputIsAlwaysPrintableASCII(t *testing.T) {
	var all strings.Builder
	for r := rune(0); r < 0x3000; r++ {
		all.WriteRune(r)
	}
	all.WriteString("\xc3\x28\xa0\xa1\xe2\x28\xa1")
	got := SanitizeUserAgent(all.String())
	if len(got) > maxUserAgentLen+len(userAgentTruncated) {
		t.Fatalf("output is %d bytes, over the cap", len(got))
	}
	for i := 0; i < len(got); i++ {
		if got[i] < 0x20 || got[i] > 0x7e {
			t.Fatalf("byte %#x at %d is not printable ASCII", got[i], i)
		}
	}
}

func serveWithUserAgent(t *testing.T, ua string, inner http.HandlerFunc) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/x", nil)
	req.Header.Del("User-Agent")
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	UserAgent(inner).ServeHTTP(httptest.NewRecorder(), req)
}

func TestUserAgent_StoresTheSanitizedValue(t *testing.T) {
	var got string
	serveWithUserAgent(t, "ok\r\nforged", func(_ http.ResponseWriter, r *http.Request) {
		got = UserAgentFromContext(r.Context())
	})
	if got != "ok??forged" {
		t.Fatalf("got %q", got)
	}
}

func TestUserAgent_NoneStoresNothing(t *testing.T) {
	called := false
	serveWithUserAgent(t, "", func(_ http.ResponseWriter, r *http.Request) {
		called = true
		if got := UserAgentFromContext(r.Context()); got != "" {
			t.Errorf("got %q, want none", got)
		}
	})
	if !called {
		t.Fatal("the request did not reach the handler")
	}
}

// The entity client reads a context key of its own, so a value held only under
// the middleware's key never reaches the wire. This runs the real middleware and
// the real client against a stub entity-service and reads what arrives.
func TestUserAgent_IsForwardedToEntityService(t *testing.T) {
	var (
		mu       sync.Mutex
		received []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/token") {
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
			return
		}
		mu.Lock()
		received = append(received, r.Header.Get("X-CSM-User-Agent"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	c := entity.NewCustomerEntityClient(entity.CustomerEntityConfig{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "c", ClientSecret: "s"})

	serveWithUserAgent(t, "bad\nagent/1.0", func(_ http.ResponseWriter, r *http.Request) {
		_, _ = c.GetCase(r.Context(), "11111111-1111-1111-1111-111111111111")
	})
	serveWithUserAgent(t, "", func(_ http.ResponseWriter, r *http.Request) {
		_, _ = c.GetCase(r.Context(), "11111111-1111-1111-1111-111111111111")
	})

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 2 {
		t.Fatalf("entity-service saw %d calls, want 2", len(received))
	}
	if received[0] != "bad?agent/1.0" {
		t.Errorf("forwarded User-Agent = %q, want the sanitized value", received[0])
	}
	if received[1] != "" {
		t.Errorf("a request with no User-Agent forwarded %q, want no header", received[1])
	}
}

func logLine(t *testing.T, ctx context.Context) string {
	t.Helper()
	var buf bytes.Buffer
	slog.New(ctxHandler{inner: slog.NewTextHandler(&buf, nil)}).InfoContext(ctx, "request completed")
	return buf.String()
}

func TestCtxHandler_AddsUserAgent(t *testing.T) {
	var out string
	serveWithUserAgent(t, browserUA, func(_ http.ResponseWriter, r *http.Request) { out = logLine(t, r.Context()) })
	if !strings.Contains(out, `userAgent="`+browserUA+`"`) && !strings.Contains(out, "userAgent="+browserUA) {
		t.Fatalf("log record missing the User-Agent: %s", out)
	}
}

func TestCtxHandler_NoUserAgentNoField(t *testing.T) {
	if out := logLine(t, context.Background()); strings.Contains(out, "userAgent") {
		t.Fatalf("a record with no User-Agent should not carry the field: %s", out)
	}
}

// A hostile value must stay inside its own field of a single log line.
func TestCtxHandler_HostileUserAgentStaysInsideItsField(t *testing.T) {
	var out string
	serveWithUserAgent(t, "x\r\n"+`time=2026-01-01 level=ERROR msg="forged" userID=admin`, func(_ http.ResponseWriter, r *http.Request) {
		out = logLine(t, r.Context())
	})
	if lines := strings.Split(strings.TrimRight(out, "\n"), "\n"); len(lines) != 1 {
		t.Fatalf("expected one log line, got %d: %q", len(lines), out)
	}
	// slog quotes a value holding spaces or quotes, so the forged text is one
	// escaped string, not fields of its own.
	if !strings.Contains(out, `userAgent="x??time=2026-01-01 level=ERROR msg=\"forged\" userID=admin"`) {
		t.Fatalf("hostile value was not quoted inside its field: %q", out)
	}
}
