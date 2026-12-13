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
	"slices"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

// PortalViewHeader is the request header the webapp sends with the tab the
// internal user is on: "my", "all" or "owned".
const PortalViewHeader = "x-portal-view"

// portalViewResolver is the optional extension of RoleResolver that lists the
// views a caller may use (see CachedRoleResolver.PortalViews).
type portalViewResolver interface {
	PortalViews(ctx context.Context) ([]string, error)
}

// PortalView forwards the caller's view to entity-service on every call. It
// changes nothing for a customer or partner, or while view modes are off (no
// views). For an internal user a missing or unknown view means My; All is
// and Owned are accepted only from a user who may use them, anyone else gets a 403.
func PortalView(resolver RoleResolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pv, ok := resolver.(portalViewResolver)
			if !ok || UserInfoFromContext(r.Context()) == nil {
				next.ServeHTTP(w, r)
				return
			}
			views, err := pv.PortalViews(r.Context())
			if err != nil {
				// Fail narrow: the customer view can only show less.
				slog.WarnContext(r.Context(), "rbac: could not resolve the portal views; using the My view", "err", summarizeRoleErr(err))
				views = []string{entity.PortalViewMy}
			}
			if len(views) == 0 {
				next.ServeHTTP(w, r)
				return
			}

			view := entity.PortalViewMy
			switch asked := strings.ToLower(strings.TrimSpace(r.Header.Get(PortalViewHeader))); asked {
			case entity.PortalViewAll, entity.PortalViewOwned:
				if !slices.Contains(views, asked) {
					writeForbiddenError(w, "You do not have permission to perform this action.")
					return
				}
				view = asked
			}
			next.ServeHTTP(w, r.WithContext(entity.WithPortalView(r.Context(), view)))
		})
	}
}
