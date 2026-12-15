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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// listCapturingKBService records the publicOnly value ListKnowledgeBases was
// called with; every other KnowledgeBaseService method is nil-embedded so a
// test that reaches one fails loudly.
type listCapturingKBService struct {
	service.KnowledgeBaseService
	calls      int
	publicOnly bool
}

func (s *listCapturingKBService) ListKnowledgeBases(_ context.Context, publicOnly bool) (domain.ListKnowledgeBasesResponse, error) {
	s.calls++
	s.publicOnly = publicOnly
	return domain.ListKnowledgeBasesResponse{KnowledgeBases: []domain.KnowledgeBase{{ID: "kb-1", Title: "One", Active: true, IsPublic: true}}}, nil
}

// The public Knowledge Portal relies on publicOnly=true being honoured, and on
// a stray value never silently widening the list to every knowledge base.
func TestListKnowledgeBases_PublicOnlyQueryParam(t *testing.T) {
	get := func(t *testing.T, rawQuery string) (*httptest.ResponseRecorder, *listCapturingKBService) {
		t.Helper()
		svc := &listCapturingKBService{}
		h := NewKnowledgeBaseHandler(svc)
		req := httptest.NewRequest(http.MethodGet, "/knowledge-bases"+rawQuery, nil)
		rec := httptest.NewRecorder()
		h.ListKnowledgeBases(rec, req)
		return rec, svc
	}

	t.Run("absent lists everything", func(t *testing.T) {
		rec, svc := get(t, "")
		if rec.Code != http.StatusOK || svc.calls != 1 || svc.publicOnly {
			t.Fatalf("status = %d, calls = %d, publicOnly = %v", rec.Code, svc.calls, svc.publicOnly)
		}
	})
	t.Run("false lists everything", func(t *testing.T) {
		rec, svc := get(t, "?publicOnly=false")
		if rec.Code != http.StatusOK || svc.calls != 1 || svc.publicOnly {
			t.Fatalf("status = %d, calls = %d, publicOnly = %v", rec.Code, svc.calls, svc.publicOnly)
		}
	})
	t.Run("true narrows to public and the flag is on the wire", func(t *testing.T) {
		rec, svc := get(t, "?publicOnly=true")
		if rec.Code != http.StatusOK || svc.calls != 1 || !svc.publicOnly {
			t.Fatalf("status = %d, calls = %d, publicOnly = %v", rec.Code, svc.calls, svc.publicOnly)
		}
		var body struct {
			KnowledgeBases []map[string]any `json:"knowledgeBases"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.KnowledgeBases) != 1 || body.KnowledgeBases[0]["isPublic"] != true {
			t.Fatalf("isPublic missing from the response: %s", rec.Body)
		}
	})
	t.Run("other values are 400 without calling the service", func(t *testing.T) {
		for _, q := range []string{"?publicOnly=yes", "?publicOnly=1", "?publicOnly="} {
			rec, svc := get(t, q)
			if q == "?publicOnly=" {
				// An empty value reads as absent, the same as Go's Query().Get.
				if rec.Code != http.StatusOK || svc.publicOnly {
					t.Fatalf("%s: status = %d, publicOnly = %v", q, rec.Code, svc.publicOnly)
				}
				continue
			}
			if rec.Code != http.StatusBadRequest || svc.calls != 0 {
				t.Fatalf("%s: status = %d, calls = %d", q, rec.Code, svc.calls)
			}
		}
	})
	t.Run("repeated parameter is 400", func(t *testing.T) {
		rec, svc := get(t, "?publicOnly=true&publicOnly=false")
		if rec.Code != http.StatusBadRequest || svc.calls != 0 {
			t.Fatalf("status = %d, calls = %d", rec.Code, svc.calls)
		}
	})
	t.Run("undecodable query is 400, not the unfiltered list", func(t *testing.T) {
		// url.Values would drop the pair and read it as absent.
		rec, svc := get(t, "?publicOnly=%ZZ")
		if rec.Code != http.StatusBadRequest || svc.calls != 0 {
			t.Fatalf("status = %d, calls = %d", rec.Code, svc.calls)
		}
	})
}
