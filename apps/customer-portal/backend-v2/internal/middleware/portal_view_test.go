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
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
)

func viewResolver(userType string, viewModes bool, getMeErr error) *CachedRoleResolver {
	client := &mockEntityUserClient{
		getMeFn: func(context.Context) (entity.GetUserMeResponse, error) {
			return entity.GetUserMeResponse{ID: "usr-1", UserType: userType}, getMeErr
		},
	}
	return NewCachedRoleResolver(client, time.Minute).
		WithInternalWriteGroups([]string{"writers"}).
		WithViewModes(viewModes)
}

// serveView runs PortalView for a caller in groups sending the given header and
// reports the status and the view the next handler saw.
func serveView(resolver *CachedRoleResolver, groups []string, header string) (status int, view string) {
	var seen string
	h := PortalView(resolver)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = entity.PortalViewFromContext(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "/projects", nil)
	if header != "" {
		req.Header.Set(PortalViewHeader, header)
	}
	req = req.WithContext(WithUserInfo(req.Context(), &UserInfo{UserID: "usr-1", Groups: groups}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, seen
}

func TestPortalView(t *testing.T) {
	staff, other := []string{"writers"}, []string{"other"}

	cases := []struct {
		name       string
		resolver   *CachedRoleResolver
		groups     []string
		header     string
		wantStatus int
		wantView   string
	}{
		{"view modes off changes nothing", viewResolver(entity.UserTypeInternal, false, nil), staff, "all", 200, ""},
		{"a customer is never given a view", viewResolver("external", true, nil), other, "all", 200, ""},
		{"staff on All", viewResolver(entity.UserTypeInternal, true, nil), staff, "all", 200, entity.PortalViewAll},
		{"the header is case-insensitive", viewResolver(entity.UserTypeInternal, true, nil), staff, " ALL ", 200, entity.PortalViewAll},
		{"staff on My", viewResolver(entity.UserTypeInternal, true, nil), staff, "my", 200, entity.PortalViewMy},
		{"no header means My", viewResolver(entity.UserTypeInternal, true, nil), staff, "", 200, entity.PortalViewMy},
		{"an unknown view means My", viewResolver(entity.UserTypeInternal, true, nil), staff, "owned", 200, entity.PortalViewMy},
		{"a read-only internal user on My", viewResolver(entity.UserTypeInternal, true, nil), other, "my", 200, entity.PortalViewMy},
		{"a read-only internal user asking for All is refused", viewResolver(entity.UserTypeInternal, true, nil), other, "all", 403, ""},
		{"an unresolvable caller is narrowed, never given All", viewResolver(entity.UserTypeInternal, true, errors.New("boom")), staff, "all", 403, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, view := serveView(tc.resolver, tc.groups, tc.header)
			if status != tc.wantStatus || view != tc.wantView {
				t.Errorf("status = %d, view = %q, want %d and %q", status, view, tc.wantStatus, tc.wantView)
			}
		})
	}
}

func TestPortalViews_WriteGate(t *testing.T) {
	ctx := WithUserInfo(context.Background(), &UserInfo{UserID: "usr-1", Groups: []string{"other"}})

	off := viewResolver(entity.UserTypeInternal, false, nil)
	if blocked, _ := off.IsInternalWriteBlocked(ctx); !blocked {
		t.Error("view modes off: a read-only internal user stays blocked")
	}
	on := viewResolver(entity.UserTypeInternal, true, nil)
	if blocked, _ := on.IsInternalWriteBlocked(ctx); blocked {
		t.Error("view modes on: entity-service decides, so the user is not blocked here")
	}
}
