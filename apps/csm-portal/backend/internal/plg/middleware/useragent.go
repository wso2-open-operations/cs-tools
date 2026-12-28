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

	csm "github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg/entityclient"
)

// ForwardUserAgent carries the end user's sanitized User-Agent across the hop
// into entity-service, for the same reason ForwardCorrelationID exists: csm's
// UserAgent middleware stores it under keys of its own, and PLG's entity client
// reads a different one, so nothing would reach entity-service without this.
//
// A request with no User-Agent passes through untouched. The value is the one
// csm.UserAgent already sanitized and capped; it is not cleaned again here.
func ForwardUserAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua := csm.UserAgentFromContext(r.Context())
		if ua == "" {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(entityclient.WithUserAgent(r.Context(), ua)))
	})
}
