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
	"log/slog"
	"net/http"
	"time"
)

// responseWriter wraps http.ResponseWriter to capture the status code written
// by the downstream handler so it can be included in the access log.
type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

// unknownCaller is logged as caller_client_id when the gateway-forwarded
// assertion is absent or undecodable.
const unknownCaller = "unknown"

// Logger is an HTTP middleware that logs each completed request via slog. The
// correlation ID is included automatically in every record when ConfigureLogger
// has been called (it is attached by the ctxHandler from the context).
//
// Each record also carries caller_client_id, the calling application's client
// id decoded (not validated) from the gateway-forwarded x-jwt-assertion header,
// for audit; "unknown" when absent or undecodable. Only the client id is
// logged, never the token or any other claim, and the request is never altered.
func Logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		callerClientID := ClientIDFromJWTAssertion(r.Header.Get(JWTAssertionHeader))
		if callerClientID == "" {
			callerClientID = unknownCaller
		}
		slog.InfoContext(r.Context(), "request completed",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"elapsed", time.Since(start).String(),
			"caller_client_id", callerClientID,
		)
	})
}
