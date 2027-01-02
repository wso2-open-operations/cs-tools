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

package handler

import (
	"net/http"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// HideSecurityComplianceCases marks the request of a signed-in caller who lacks
// PermViewSecurityComplianceCases, so every entity-service call made for it leaves
// out the cases whose issue type is security or compliance. It runs once for the
// whole router, after authentication, so no route has to remember it. A request
// with no signed-in user (the health checks) is left alone: it reads no cases.
func (g *AccessGuard) HideSecurityComplianceCases(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user := middleware.UserInfoFromContext(r.Context()); user != nil && !g.Permits(PermViewSecurityComplianceCases, user.Roles) {
			r = r.WithContext(entity.WithHideSecurityComplianceCases(r.Context()))
		}
		next.ServeHTTP(w, r)
	})
}
