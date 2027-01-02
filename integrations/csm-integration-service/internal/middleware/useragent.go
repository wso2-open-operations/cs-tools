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

	"github.com/wso2-open-operations/cs-tools/operations/csm-integration-service/internal/entity"
)

// maxUserAgentLen caps what is kept of a User-Agent. Real clients send well
// under this; the cap stops a caller from filling the log with one header.
const maxUserAgentLen = 256

// userAgentTruncated ends a User-Agent that was cut at maxUserAgentLen.
const userAgentTruncated = "..."

type userAgentKey struct{}

// SanitizeUserAgent makes a User-Agent safe to log and to forward. The value is
// whatever the caller chose to send, so nothing in it is trusted:
//   - Only printable ASCII (0x20-0x7E) is kept. Every other byte, rune or
//     invalid UTF-8 sequence becomes "?". That removes CR and LF (a forged log
//     line), ESC (terminal escape sequences), NUL, and non-ASCII look-alike or
//     bidirectional-override characters that make a line read differently from
//     what it holds.
//   - Everything past maxUserAgentLen is dropped and the value ends in "...".
//   - Leading and trailing spaces are trimmed; a value with nothing left is "".
//
// Quotes and "key=value" text are kept: slog's text handler quotes a value that
// holds them, so they stay inside the field.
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

// UserAgent is an HTTP middleware that reads the request's User-Agent, sanitizes
// it and stores it in the context. The value is:
//   - added to every slog record by the ctxHandler, like the correlation ID
//   - stored in the entity client context so it is forwarded on every outgoing
//     entity-service request as X-CSM-User-Agent, whose own log would otherwise
//     show only this service's HTTP client instead of the calling application
//
// It is never forwarded to any other service. A request with none stores nothing.
func UserAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua := SanitizeUserAgent(r.UserAgent())
		if ua == "" {
			next.ServeHTTP(w, r)
			return
		}
		ctx := context.WithValue(r.Context(), userAgentKey{}, ua)
		ctx = entity.WithUserAgent(ctx, ua)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// UserAgentFromContext returns the sanitized User-Agent stored in ctx, or "" if
// the UserAgent middleware was not applied or the request had none.
func UserAgentFromContext(ctx context.Context) string {
	v, _ := ctx.Value(userAgentKey{}).(string)
	return v
}
