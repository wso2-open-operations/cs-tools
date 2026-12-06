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

// readOnlyInternalResolver is the optional extension of RoleResolver that says
// whether the caller is a read-only internal user (see
// CachedRoleResolver.IsReadOnlyInternal).
type readOnlyInternalResolver interface {
	IsReadOnlyInternal(ctx context.Context) (bool, error)
}

// ScopeInternalReadOnly marks the request so every entity-service call made for
// a read-only internal user carries the scope-to-memberships header: such a
// user then sees only the projects they are a registered contact of, instead of
// the unrestricted view an INTERNAL user otherwise gets.
//
// It changes nothing for anyone else. A resolver that cannot answer the
// question, the gate being unconfigured, a customer or partner, and an internal
// user in a write group all pass through untouched. A failure to resolve the
// caller is logged and the request goes on unmarked: the write gate stays the
// authority for writes (it fails the request on the same error), and a read
// that follows is no wider than it was before this middleware existed.
func ScopeInternalReadOnly(resolver RoleResolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ro, ok := resolver.(readOnlyInternalResolver)
			if !ok || UserInfoFromContext(r.Context()) == nil {
				next.ServeHTTP(w, r)
				return
			}
			readOnly, err := ro.IsReadOnlyInternal(r.Context())
			if err != nil {
				slog.WarnContext(r.Context(), "rbac: could not tell whether the caller is read-only; not scoping to memberships", "err", err)
				next.ServeHTTP(w, r)
				return
			}
			if readOnly {
				r = r.WithContext(entity.WithScopeToMemberships(r.Context()))
			}
			next.ServeHTTP(w, r)
		})
	}
}
