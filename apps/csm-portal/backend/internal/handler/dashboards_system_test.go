// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/dashboard"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
)

type failingDashboardStore struct{ err error }

func (s failingDashboardStore) ListSystemDashboards(context.Context) ([]entity.SystemDashboard, error) {
	return nil, s.err
}

func TestDashboards_FailedReadIsAnError(t *testing.T) {
	cases := map[string]struct {
		err    error
		status int
	}{
		"upstream 401":    {&apierror.Error{StatusCode: http.StatusUnauthorized}, http.StatusServiceUnavailable},
		"upstream 403":    {&apierror.Error{StatusCode: http.StatusForbidden}, http.StatusServiceUnavailable},
		"upstream 404":    {&apierror.Error{StatusCode: http.StatusNotFound}, http.StatusServiceUnavailable},
		"upstream 503":    {&apierror.Error{StatusCode: http.StatusServiceUnavailable}, http.StatusServiceUnavailable},
		"upstream 500":    {&apierror.Error{StatusCode: http.StatusInternalServerError}, http.StatusInternalServerError},
		"transport error": {errors.New("connection refused"), http.StatusInternalServerError},
	}
	h := NewDashboardHandler(NewAccessGuard(testAccessConfig()))
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			previous := dashboard.Active()
			dashboard.SetActive(dashboard.NewSystemRegistry(failingDashboardStore{tc.err}, nil, nil))
			t.Cleanup(func() { dashboard.SetActive(previous) })

			w := httptest.NewRecorder()
			h.GetDashboards(w, withUser(httptest.NewRequest(http.MethodGet, "/dashboards", nil)))
			assertStatus(t, w, tc.status)

			w = httptest.NewRecorder()
			h.GetDashboardDetail(w, withUser(withDashboardID(
				httptest.NewRequest(http.MethodGet, "/dashboards/x", nil), "x")))
			assertStatus(t, w, tc.status)

			if _, err := NewSampleDashboardGenerator().Generate(context.Background(), "x", nil); !errors.Is(err, ErrGenerateUnavailable) {
				t.Errorf("Generate err = %v, want ErrGenerateUnavailable", err)
			}
		})
	}
}
