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

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

// internalNonStaffResolver is the optional extension of RoleResolver that says
// whether the caller is an internal user outside the staff groups (see
// CachedRoleResolver.IsInternalNonStaff).
type internalNonStaffResolver interface {
	IsInternalNonStaff(ctx context.Context) (bool, error)
}

// ownsAccountsResolver is the optional extension of RoleResolver that says
// whether the caller is an account owner (see CachedRoleResolver.OwnsAccounts).
type ownsAccountsResolver interface {
	OwnsAccounts(ctx context.Context) (bool, error)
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
			nonStaffResolver, ok := resolver.(internalNonStaffResolver)
			if !ok || UserInfoFromContext(r.Context()) == nil {
				next.ServeHTTP(w, r)
				return
			}
			nonStaff, err := nonStaffResolver.IsInternalNonStaff(r.Context())
			if err != nil {
				slog.WarnContext(r.Context(), "rbac: could not tell whether the caller is internal non-staff; scoping to memberships", "err", summarizeRoleErr(err))
			}
			switch {
			case nonStaff && err == nil && ownsAccounts(r.Context(), resolver):
				// An account owner sees their owned projects, read only. entity-service
				// checks the ownership itself, and the My projects filter still
				// narrows because the memberships header wins over this one.
				r = r.WithContext(entity.WithViewAllReadOnly(r.Context()))
			case nonStaff || err != nil:
				r = r.WithContext(entity.WithScopeToMemberships(r.Context()))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ownsAccounts is false whenever the resolver cannot say, so a failed lookup
// can only leave the user scoped to their own projects.
func ownsAccounts(ctx context.Context, resolver RoleResolver) bool {
	r, ok := resolver.(ownsAccountsResolver)
	if !ok {
		return false
	}
	owns, err := r.OwnsAccounts(ctx)
	return err == nil && owns
}
