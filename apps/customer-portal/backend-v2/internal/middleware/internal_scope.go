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
	"log/slog"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

// internalNonStaffResolver is the optional extension of RoleResolver that says
// whether the caller is an internal user outside the staff groups (see
// CachedRoleResolver.IsInternalNonStaff).
type internalNonStaffResolver interface {
	IsInternalNonStaff(ctx context.Context) (bool, error)
}

// ScopeInternalNonStaff marks the request so every entity-service call made for
// an internal user outside the staff groups carries the scope-to-memberships
// header: such a user is then a customer on the projects they are a registered
// contact of and sees no others, instead of the unrestricted view an INTERNAL
// user otherwise gets.
//
// It changes nothing for anyone else. A resolver that cannot answer the
// question, the gate being unconfigured, a customer or partner, and an internal
// user in a write group all pass through untouched. When the caller cannot be
// resolved the request is marked too, so a failure can only narrow what a read
// returns, never widen it (the scope is ignored for anyone it does not apply
// to, and the caller's own profile is never scoped).
func ScopeInternalNonStaff(resolver RoleResolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ro, ok := resolver.(internalNonStaffResolver)
			if !ok || UserInfoFromContext(r.Context()) == nil {
				next.ServeHTTP(w, r)
				return
			}
			readOnly, err := ro.IsInternalNonStaff(r.Context())
			if err != nil {
				slog.WarnContext(r.Context(), "rbac: could not tell whether the caller is read-only; scoping to memberships", "err", summarizeRoleErr(err))
			}
			if readOnly || err != nil {
				r = r.WithContext(entity.WithScopeToMemberships(r.Context()))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ScopeMine narrows a request to the caller's own projects when it carries
// ?scope=mine, the "My projects" view of staff. It only narrows: entity-service
// honours the scope header solely to restrict what a request can see, so asking
// for it can never widen access, whoever sends it.
func ScopeMine(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("scope") == "mine" && UserInfoFromContext(r.Context()) != nil {
			r = r.WithContext(entity.WithScopeToMemberships(r.Context()))
		}
		next.ServeHTTP(w, r)
	})
}
