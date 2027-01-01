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
	"encoding/json"
	"fmt"
	"log"
	"net/http"
)

// recoveryWriter wraps http.ResponseWriter to track whether WriteHeader has been called,
// so the panic handler can skip writing a body if the response has already started.
type recoveryWriter struct {
	http.ResponseWriter
	headerWritten bool
}

func (rw *recoveryWriter) WriteHeader(code int) {
	rw.headerWritten = true
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *recoveryWriter) Write(b []byte) (int, error) {
	rw.headerWritten = true
	return rw.ResponseWriter.Write(b)
}

// Unwrap lets http.NewResponseController see through this wrapper to the
// underlying ResponseWriter -- see responseWriter.Unwrap (logger.go) for why
// this is needed on every layer between a handler's http.ResponseWriter and
// the real, deadline-capable one from net/http.
func (rw *recoveryWriter) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}

// Recovery is an HTTP middleware that catches any panic in a downstream handler,
// logs it, and writes a JSON 500 response so the server goroutine keeps running.
// If the handler already started writing a response before panicking, the error
// body is skipped to avoid corrupting a partially-written response.
func Recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := &recoveryWriter{ResponseWriter: w}
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler { //nolint:errorlint // sentinel compared as net/http does
					// A deliberate abort (a stream cut short after its headers went out):
					// net/http closes the connection so the client sees a failed transfer.
					panic(rec)
				}
				log.Printf("panic recovered correlationID=%s userAgent=%q value=%s (type: %T)", CorrelationIDFromContext(r.Context()), logUserAgent(r.Context()), sanitizePath(fmt.Sprintf("%v", rec)), rec) // #nosec G706 -- panic value sanitized, User-Agent sanitized and quoted
				if !rw.headerWritten {
					rw.ResponseWriter.Header().Set("Content-Type", "application/json")
					rw.ResponseWriter.WriteHeader(http.StatusInternalServerError)
					_ = json.NewEncoder(rw.ResponseWriter).Encode(struct {
						Code    int    `json:"code"`
						Message string `json:"message"`
					}{Code: http.StatusInternalServerError, Message: "internal server error"})
				}
			}
		}()
		next.ServeHTTP(rw, r)
	})
}
