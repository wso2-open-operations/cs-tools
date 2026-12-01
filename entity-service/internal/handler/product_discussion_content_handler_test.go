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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

type contentStubSvc struct {
	resp  domain.ProductDiscussionContent
	err   error
	gotID string
}

func (s *contentStubSvc) Content(_ context.Context, id string) (domain.ProductDiscussionContent, error) {
	s.gotID = id
	return s.resp, s.err
}

func (s *contentStubSvc) ContainsAssetURL(context.Context, string, string) (bool, error) {
	return false, nil
}

func getContent(svc *contentStubSvc) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/product-work-items/pd1/content", nil)
	r.SetPathValue("id", "pd1")
	NewProductDiscussionContentHandler(svc).GetProductWorkItemContent(w, r)
	return w
}

func TestProductDiscussionContentHandler_JSONShape(t *testing.T) {
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	login, email, cmd := "octo", "ann@example.com", "c-1"
	svc := &contentStubSvc{resp: domain.ProductDiscussionContent{
		Conversation: []domain.ProductDiscussionContentComment{
			{GitHubCommentID: 7, Body: "hi", CreatedOn: at, Origin: "GITHUB", AuthorLogin: &login},
			{GitHubCommentID: 8, Body: "yo", CreatedOn: at, LastEditedOn: &at, Origin: "PORTAL", Author: &email, CommandID: &cmd},
		},
		ConversationTotal: 2, FetchedOn: at,
	}}
	w := getContent(svc)
	if w.Code != 200 || svc.gotID != "pd1" {
		t.Fatalf("code=%d id=%q body=%s", w.Code, svc.gotID, w.Body.String())
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"description", "descriptionEditedOn", "issueInfo", "conversation", "conversationTotal", "conversationTruncated", "fetchedOn", "stale"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing key %q in %s", k, w.Body.String())
		}
	}
	if len(m) != 8 {
		t.Errorf("keys = %d, want exactly 8: %s", len(m), w.Body.String())
	}
	for _, k := range []string{"description", "descriptionEditedOn", "issueInfo"} {
		if string(m[k]) != "null" {
			t.Errorf("%s = %s, want null", k, m[k])
		}
	}
	var conv []map[string]json.RawMessage
	if err := json.Unmarshal(m["conversation"], &conv); err != nil || len(conv) != 2 {
		t.Fatalf("conversation %s err=%v", m["conversation"], err)
	}
	for _, c := range conv {
		if len(c) != 8 {
			t.Errorf("comment keys = %d, want 8: %v", len(c), c)
		}
	}
	if string(conv[0]["lastEditedOn"]) != "null" || string(conv[0]["author"]) != "null" || string(conv[0]["commandId"]) != "null" || string(conv[0]["authorLogin"]) != `"octo"` {
		t.Errorf("github comment %v", conv[0])
	}
	if string(conv[1]["authorLogin"]) != "null" || string(conv[1]["author"]) != `"ann@example.com"` || string(conv[1]["commandId"]) != `"c-1"` || string(conv[1]["origin"]) != `"PORTAL"` {
		t.Errorf("portal comment %v", conv[1])
	}
}

func TestProductDiscussionContentHandler_Errors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		status     int
		errorCode  string
		retryAfter string
	}{
		{"github unavailable with retry-after", &service.UpstreamFailureError{Status: 503, Msg: "later", Code: "github_unavailable", RetryAfter: 41500 * time.Millisecond}, 503, "github_unavailable", "42"},
		{"github unavailable", &service.UpstreamFailureError{Status: 503, Msg: "down", Code: "github_unavailable"}, 503, "github_unavailable", ""},
		{"issue gone", &apierror.NotFoundError{Msg: "gone", Code: "github_issue_not_found"}, 404, "github_issue_not_found", ""},
		{"not found", &apierror.NotFoundError{Msg: "nope"}, 404, "", ""},
		{"link not active", &apierror.ConflictError{Msg: "state", Code: "link_not_active"}, 409, "link_not_active", ""},
		{"forbidden", &apierror.ForbiddenError{Msg: "no"}, 403, "", ""},
		{"bad id", &apierror.ValidationError{Msg: "bad"}, 400, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := getContent(&contentStubSvc{err: c.err})
			var body apierror.ErrorResponse
			_ = json.Unmarshal(w.Body.Bytes(), &body)
			if w.Code != c.status || w.Header().Get("Retry-After") != c.retryAfter || body.ErrorCode != c.errorCode {
				t.Fatalf("code=%d retry=%q body=%s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
			}
		})
	}
}
