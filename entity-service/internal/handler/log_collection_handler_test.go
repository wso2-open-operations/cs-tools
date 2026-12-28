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

type recordingLogCollectionService struct {
	caseID string
	req    domain.StartLogCollectionRequest
	calls  int
	err    error
}

func (s *recordingLogCollectionService) Start(_ context.Context, caseID string, req domain.StartLogCollectionRequest) error {
	s.calls++
	s.caseID, s.req = caseID, req
	return s.err
}

func (s *recordingLogCollectionService) Purge(_ context.Context, caseID string) error {
	s.calls++
	s.caseID = caseID
	return s.err
}

func logCollectionRequest(method, body string) *http.Request {
	r := httptest.NewRequest(method, "/cases/case-1/log-collection", strings.NewReader(body))
	r.SetPathValue("id", "case-1")
	return r
}

func TestLogCollectionHandler_StartAccepts(t *testing.T) {
	svc := &recordingLogCollectionService{}
	w := httptest.NewRecorder()
	NewLogCollectionHandler(svc).Start(w, logCollectionRequest(http.MethodPost, `{"cluster":"dv-us-east","podName":"api-"}`))

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (%s)", w.Code, w.Body.String())
	}
	if svc.caseID != "case-1" || svc.req.Cluster != "dv-us-east" || svc.req.PodName != "api-" {
		t.Fatalf("service got %q %+v", svc.caseID, svc.req)
	}
}

// TestLogCollectionHandler_StartRefusesTheRequester: the requester is the
// signed-in user, so a body naming one is refused before the service runs.
func TestLogCollectionHandler_StartRefusesTheRequester(t *testing.T) {
	svc := &recordingLogCollectionService{}
	w := httptest.NewRecorder()
	NewLogCollectionHandler(svc).Start(w, logCollectionRequest(http.MethodPost, `{"cluster":"dv-us-east","requestedBy":"someone@wso2.com"}`))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if svc.calls != 0 {
		t.Fatal("service called")
	}
}

func TestLogCollectionHandler_PurgeAccepts(t *testing.T) {
	svc := &recordingLogCollectionService{}
	w := httptest.NewRecorder()
	NewLogCollectionHandler(svc).Purge(w, logCollectionRequest(http.MethodDelete, ""))

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (%s)", w.Code, w.Body.String())
	}
	if svc.caseID != "case-1" {
		t.Fatalf("service got %q", svc.caseID)
	}
}

func TestLogCollectionHandler_PurgeReportsAConflict(t *testing.T) {
	svc := &recordingLogCollectionService{err: &apierror.ConflictError{Msg: "this case has no collected logs to delete"}}
	w := httptest.NewRecorder()
	NewLogCollectionHandler(svc).Purge(w, logCollectionRequest(http.MethodDelete, ""))

	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
}
