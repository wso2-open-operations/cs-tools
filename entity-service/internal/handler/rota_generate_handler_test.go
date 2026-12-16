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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

type fakeRotaGenerateService struct {
	service.RotaGenerateService
	got *domain.SetRotaSpecialRotationRequest
}

func (f *fakeRotaGenerateService) SetSpecialRotation(_ context.Context, req domain.SetRotaSpecialRotationRequest) (domain.ScheduleRota, error) {
	f.got = &req
	return domain.ScheduleRota{Code: req.RotaCode}, nil
}

// A body that is not an object would decode into no dates and switch the span
// off, so it is refused before the service; {} still switches it off.
func TestSetRotaSpecialRotation_RefusesABodyThatIsNotAnObject(t *testing.T) {
	put := func(body string) (*httptest.ResponseRecorder, *fakeRotaGenerateService) {
		svc := &fakeRotaGenerateService{}
		r := httptest.NewRequest(http.MethodPut, "/team-schedule/rotas/SRE_SAAS/special-rotation", strings.NewReader(body))
		r.SetPathValue("code", "SRE_SAAS")
		w := httptest.NewRecorder()
		NewRotaGenerateHandler(svc).SetRotaSpecialRotation(w, r)
		return w, svc
	}
	for _, body := range []string{`null`, `[]`, `"2026-12-20"`, ``} {
		if w, svc := put(body); w.Code != http.StatusBadRequest || svc.got != nil {
			t.Fatalf("%q: status %d, reached the service %v", body, w.Code, svc.got != nil)
		}
	}
	for _, body := range []string{`{}`, `{"startsOn":null}`} {
		w, svc := put(body)
		if w.Code != http.StatusOK || svc.got == nil || svc.got.StartsOn != nil {
			t.Fatalf("%s: status %d, request %+v", body, w.Code, svc.got)
		}
	}
}
