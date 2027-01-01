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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type acpBulkFakeService struct {
	got domain.SearchACPProjectsRequest
	err error
}

func (f *acpBulkFakeService) SearchACPProjects(_ context.Context, req domain.SearchACPProjectsRequest) (domain.SearchACPProjectsResponse, error) {
	f.got = req
	return domain.SearchACPProjectsResponse{Projects: []domain.ACPProject{}}, f.err
}

func TestSearchACPProjectsHandler(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		err        error
		status     int
		want       string
	}{
		{"no body", "", nil, http.StatusOK, `{"projects":[],"nextAfterId":null}`},
		{"body", `{"limit":10,"afterId":"x"}`, nil, http.StatusOK, `"projects":[]`},
		{"unknown field", `{"offset":1}`, nil, http.StatusBadRequest, "offset"},
		{"forbidden", `{}`, &apierror.ForbiddenError{Msg: "internal only"}, http.StatusForbidden, "internal only"},
	} {
		svc := &acpBulkFakeService{err: tc.err}
		rec := httptest.NewRecorder()
		NewACPProjectHandler(svc).SearchACPProjects(rec, httptest.NewRequest(http.MethodPost, "/acp/projects/search", strings.NewReader(tc.body)))
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
		if tc.name == "body" && svc.got != (domain.SearchACPProjectsRequest{Limit: 10, AfterID: "x"}) {
			t.Errorf("request = %+v", svc.got)
		}
	}
}
