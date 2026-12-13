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
	"context"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

// scopedByFilter applies a search request's scope filter. "mine" makes every
// entity-service call of the request carry the scope-to-memberships marker, so
// staff see only the projects (and their cases) they are a registered contact
// of. "all" and empty change nothing. The marker only narrows, so asking for it
// can never widen access, whoever sends it. Any other value is a 400.
func scopedByFilter(w http.ResponseWriter, ctx context.Context, scope string) (context.Context, bool) {
	switch scope {
	case "", "all":
		return ctx, true
	case "mine":
		return entity.WithScopeToMemberships(ctx), true
	default:
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return ctx, false
	}
}
