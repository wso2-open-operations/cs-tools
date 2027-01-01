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
	"context"
	"net/http"
	"strings"
)

// userAgentHeader carries the end user's browser User-Agent from the portal
// backends. Their own outgoing requests carry a Go HTTP client User-Agent, which
// says nothing about the person, so they forward the original under this name.
const userAgentHeader = "X-CSM-User-Agent"

// maxUserAgentLen caps what is kept of a User-Agent. Real browsers send well
// under this; the cap stops a caller from filling the log with one header.
const maxUserAgentLen = 256

// userAgentTruncated ends a User-Agent that was cut at maxUserAgentLen.
const userAgentTruncated = "..."

type userAgentKey struct{}

// SanitizeUserAgent makes a User-Agent safe to write to a log. The value is
// whatever the caller chose to send, so nothing in it is trusted:
//   - Only printable ASCII (0x20-0x7E) is kept. Every other byte, rune or
//     invalid UTF-8 sequence becomes "?". That removes CR and LF (a forged log
//     line), ESC (terminal escape sequences), NUL, and non-ASCII look-alike or
//     bidirectional-override characters that make a line read differently from
//     what it holds.
//   - Everything past maxUserAgentLen is dropped and the value ends in "...".
//   - Leading and trailing spaces are trimmed; a value with nothing left is "".
//
// It does not remove quotes or "key=value" text: the log line must quote the
// value (%q, or slog's own text quoting) so that text stays inside it.
func SanitizeUserAgent(raw string) string {
	var b strings.Builder
	b.Grow(min(len(raw), maxUserAgentLen+len(userAgentTruncated)))
	kept, truncated := 0, false
	for _, r := range raw {
		if kept == maxUserAgentLen {
			truncated = true
			break
		}
		if r < 0x20 || r > 0x7e {
			r = '?'
		}
		b.WriteRune(r)
		kept++
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return ""
	}
	if truncated {
		out += userAgentTruncated
	}
	return out
}

// UserAgent is an HTTP middleware that records the caller's User-Agent for the
// access and panic logs, sanitized. A portal backend forwards the end user's own
// value as X-CSM-User-Agent, which wins; a caller that sends none is a service
// or integration, and its own User-Agent is the useful one.
func UserAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua := SanitizeUserAgent(r.Header.Get(userAgentHeader))
		if ua == "" {
			ua = SanitizeUserAgent(r.UserAgent())
		}
		if ua == "" {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userAgentKey{}, ua)))
	})
}

// UserAgentFromContext returns the sanitized User-Agent stored in ctx by the
// UserAgent middleware, or "" when there is none.
func UserAgentFromContext(ctx context.Context) string {
	v, _ := ctx.Value(userAgentKey{}).(string)
	return v
}

// logUserAgent is the value an access or panic log line prints: the sanitized
// User-Agent, or "-" when the request had none.
func logUserAgent(ctx context.Context) string {
	if ua := UserAgentFromContext(ctx); ua != "" {
		return ua
	}
	return "-"
}
