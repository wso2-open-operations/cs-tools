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
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

type fakeBannerClient struct {
	err error
}

func (f fakeBannerClient) ListCSMBanners(context.Context) ([]byte, error)     { return nil, f.err }
func (f fakeBannerClient) ListManagedBanners(context.Context) ([]byte, error) { return nil, f.err }
func (f fakeBannerClient) CreatePortalBanner(context.Context, []byte) ([]byte, error) {
	return nil, f.err
}
func (f fakeBannerClient) UpdatePortalBanner(context.Context, string, []byte) ([]byte, error) {
	return nil, f.err
}

// A banner that still needs an approver is refused by entity-service with a
// reason the admin can act on; a save must show it, while a read of the same
// upstream failure must not echo anything.
func TestBannerSaveEchoesTheApprovalRefusal(t *testing.T) {
	refusal := &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"This banner needs an approved request before it can be published.","errorCode":"approval_required"}`}
	h := NewBannerHandler(fakeBannerClient{err: refusal})
	body := `{"status":"published","sortOrder":0,"visibleInCustomerPortal":true,"visibleInCsmPortal":false,"html":"<p>Hi</p>"}`

	for name, call := range map[string]func(w http.ResponseWriter, r *http.Request){
		"create": h.CreateBanner,
		"update": h.UpdateBanner,
	} {
		t.Run(name, func(t *testing.T) {
			r := withUser(httptest.NewRequest(http.MethodPut, "/portal-banners/"+testApprovalID, strings.NewReader(body)))
			r.SetPathValue("id", testApprovalID)
			w := httptest.NewRecorder()
			call(w, r)
			assertStatus(t, w, http.StatusConflict)
			if !strings.Contains(w.Body.String(), "approved request") || !strings.Contains(w.Body.String(), "approval_required") {
				t.Errorf("body = %s, want the reason and its code", w.Body.String())
			}
		})
	}

	t.Run("a read keeps the generic message", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ListManagedBanners(w, withUser(httptest.NewRequest(http.MethodGet, "/portal-banners/manage", nil)))
		assertStatus(t, w, http.StatusConflict)
		if strings.Contains(w.Body.String(), "approved request") {
			t.Errorf("a read echoed the upstream reason: %s", w.Body.String())
		}
	})
}
