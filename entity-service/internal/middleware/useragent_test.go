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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const browserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

func TestSanitizeUserAgent(t *testing.T) {
	long := strings.Repeat("a", maxUserAgentLen+50)
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"a browser value is unchanged", browserUA, browserUA},
		{"empty stays empty", "", ""},
		{"only spaces is empty", "   ", ""},
		{"surrounding spaces are trimmed", "  curl/8.4.0 ", "curl/8.4.0"},
		{"a line break cannot start a forged log line", "Mozilla/5.0\r\n2026/01/01 callerId=admin status=200", "Mozilla/5.0??2026/01/01 callerId=admin status=200"},
		{"a bare line feed", "a\nb", "a?b"},
		{"a terminal escape sequence", "a\x1b[2Jb", "a?[2Jb"},
		{"NUL and DEL", "a\x00b\x7fc", "a?b?c"},
		{"a tab", "a\tb", "a?b"},
		{"a bidirectional override", "ab‮cd", "ab?cd"},
		{"a zero-width space", "a​b", "a?b"},
		{"invalid UTF-8", "a\xff\xfeb", "a??b"},
		{"non-ASCII text", "café", "caf?"},
		{"exactly the cap is kept whole", strings.Repeat("a", maxUserAgentLen), strings.Repeat("a", maxUserAgentLen)},
		{"one past the cap is cut and marked", strings.Repeat("a", maxUserAgentLen+1), strings.Repeat("a", maxUserAgentLen) + userAgentTruncated},
		{"a long value is cut and marked", long, strings.Repeat("a", maxUserAgentLen) + userAgentTruncated},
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

func userAgentSeenBy(t *testing.T, set func(*http.Request)) string {
	t.Helper()
	var seen string
	h := UserAgent(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = UserAgentFromContext(r.Context())
	}))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/x", nil)
	req.Header.Del("User-Agent")
	set(req)
	h.ServeHTTP(httptest.NewRecorder(), req)
	return seen
}

func TestUserAgent_Middleware(t *testing.T) {
	t.Run("a portal backend's forwarded value wins over the client's own", func(t *testing.T) {
		got := userAgentSeenBy(t, func(r *http.Request) {
			r.Header.Set("User-Agent", "Go-http-client/2.0")
			r.Header.Set(userAgentHeader, browserUA)
		})
		if got != browserUA {
			t.Fatalf("got %q, want the forwarded browser value", got)
		}
	})
	t.Run("with nothing forwarded the caller's own User-Agent is used", func(t *testing.T) {
		got := userAgentSeenBy(t, func(r *http.Request) { r.Header.Set("User-Agent", "integration/1.2") })
		if got != "integration/1.2" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("a forwarded value is sanitized too", func(t *testing.T) {
		got := userAgentSeenBy(t, func(r *http.Request) { r.Header.Set(userAgentHeader, "ok\r\nforged") })
		if got != "ok??forged" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("a forwarded value that sanitizes to nothing falls back to the caller's own", func(t *testing.T) {
		got := userAgentSeenBy(t, func(r *http.Request) {
			r.Header.Set("User-Agent", "integration/1.2")
			r.Header.Set(userAgentHeader, "  ")
		})
		if got != "integration/1.2" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("no User-Agent at all stores nothing", func(t *testing.T) {
		if got := userAgentSeenBy(t, func(*http.Request) {}); got != "" {
			t.Fatalf("got %q, want none", got)
		}
	})
}

// The access log is one line per request and the User-Agent is the only part a
// caller writes, so a hostile value must stay inside its own quoted field.
func TestLogger_UserAgent(t *testing.T) {
	serve := func(t *testing.T, set func(*http.Request)) string {
		t.Helper()
		h := UserAgent(Logger(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})))
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/cases", nil)
		req.Header.Del("User-Agent")
		set(req)
		return captureLog(t, func() { h.ServeHTTP(httptest.NewRecorder(), req) })
	}

	t.Run("the access log line carries it, quoted", func(t *testing.T) {
		out := serve(t, func(r *http.Request) { r.Header.Set(userAgentHeader, browserUA) })
		if !strings.Contains(out, `userAgent="`+browserUA+`"`) {
			t.Fatalf("access log missing the User-Agent, got: %s", out)
		}
	})
	t.Run("a request with none logs a dash", func(t *testing.T) {
		out := serve(t, func(*http.Request) {})
		if !strings.Contains(out, `userAgent="-"`) {
			t.Fatalf("expected userAgent=\"-\", got: %s", out)
		}
	})
	t.Run("a forged line break and fields stay on one line, inside the quotes", func(t *testing.T) {
		out := serve(t, func(r *http.Request) {
			r.Header.Set(userAgentHeader, "x\"\r\n2026/01/01 GET /admin callerId=admin status=200 userAgent=\"y")
		})
		if lines := strings.Split(strings.TrimRight(out, "\n"), "\n"); len(lines) != 1 {
			t.Fatalf("expected one log line, got %d: %q", len(lines), out)
		}
		fields, _, _ := strings.Cut(out, " userAgent=")
		if strings.Count(fields, "callerId=") != 1 || strings.Count(fields, "status=") != 1 || strings.Contains(fields, "/admin") {
			t.Fatalf("a forged field leaked out of the quoted value: %q", out)
		}
		if !strings.Contains(out, `userAgent="x\"??2026/01/01 GET /admin callerId=admin status=200 userAgent=\"y"`) {
			t.Fatalf("hostile value not escaped inside the quotes: %q", out)
		}
	})
	t.Run("a very long value is cut", func(t *testing.T) {
		out := serve(t, func(r *http.Request) { r.Header.Set(userAgentHeader, strings.Repeat("a", 5000)) })
		if len(out) > 600 {
			t.Fatalf("log line is %d bytes; the User-Agent was not capped", len(out))
		}
		if !strings.Contains(out, userAgentTruncated+`"`) {
			t.Fatalf("a cut value should end in %q: %q", userAgentTruncated, out)
		}
	})
}

func TestRecovery_LogsUserAgent(t *testing.T) {
	h := UserAgent(Recovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/x", nil)
	req.Header.Set(userAgentHeader, "bad\nagent")
	out := captureLog(t, func() { h.ServeHTTP(httptest.NewRecorder(), req) })
	if !strings.Contains(out, `userAgent="bad?agent"`) {
		t.Fatalf("panic log missing the sanitized User-Agent: %q", out)
	}
	if lines := strings.Split(strings.TrimRight(out, "\n"), "\n"); len(lines) != 1 {
		t.Fatalf("expected one log line, got %d: %q", len(lines), out)
	}
}
