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
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// upstreamErrorCases is the table used by every PATCH/update handler — the
// ones that call mapUpstreamError (see upstreamErrorsGeneric for every other
// handler, which calls mapUpstreamErrorGeneric instead). It covers all four
// explicit apierror mappings plus an unmapped code and a plain error.
type upstreamErrorCase struct {
	name     string
	err      error
	wantCode int
	wantMsg  string
}

func upstreamErrors(fallback string) []upstreamErrorCase {
	return []upstreamErrorCase{
		{"apierror 401", &apierror.Error{StatusCode: http.StatusUnauthorized}, http.StatusUnauthorized, ErrMsgUnauthorized},
		{"apierror 403", &apierror.Error{StatusCode: http.StatusForbidden}, http.StatusForbidden, ErrMsgForbidden},
		{"apierror 404", &apierror.Error{StatusCode: http.StatusNotFound}, http.StatusNotFound, ErrMsgNotFound},
		{"apierror 400 empty body falls back", &apierror.Error{StatusCode: http.StatusBadRequest, Body: ""}, http.StatusBadRequest, ErrMsgBadRequest},
		{"apierror 400 JSON envelope body surfaces upstream message", &apierror.Error{StatusCode: http.StatusBadRequest, Body: `{"code":400,"message":"invalid type \"bogus\""}`}, http.StatusBadRequest, `invalid type "bogus"`},
		{"apierror 400 malformed JSON body falls back", &apierror.Error{StatusCode: http.StatusBadRequest, Body: `{not valid json`}, http.StatusBadRequest, ErrMsgBadRequest},
		{"apierror 400 JSON body without message field falls back", &apierror.Error{StatusCode: http.StatusBadRequest, Body: `{"code":400}`}, http.StatusBadRequest, ErrMsgBadRequest},
		{"apierror 409 plain text body", &apierror.Error{StatusCode: http.StatusConflict, Body: "conflict upstream message"}, http.StatusConflict, "conflict upstream message"},
		{"apierror 422 plain text body", &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "invalid state transition"}, http.StatusUnprocessableEntity, "invalid state transition"},
		{"apierror 409 JSON envelope body", &apierror.Error{StatusCode: http.StatusConflict, Body: `{"code":409,"message":"State transition rejected"}`}, http.StatusConflict, "State transition rejected"},
		{"apierror 422 JSON envelope body", &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: `{"code":422,"message":"invalid state transition"}`}, http.StatusUnprocessableEntity, "invalid state transition"},
		{"apierror 409 empty body falls back", &apierror.Error{StatusCode: http.StatusConflict, Body: ""}, http.StatusConflict, fallback},
		{"apierror 502", &apierror.Error{StatusCode: http.StatusBadGateway}, http.StatusServiceUnavailable, fallback},
		{"apierror 503", &apierror.Error{StatusCode: http.StatusServiceUnavailable}, http.StatusServiceUnavailable, fallback},
		{"apierror 504", &apierror.Error{StatusCode: http.StatusGatewayTimeout}, http.StatusServiceUnavailable, fallback},
		{"apierror unmapped (418)", &apierror.Error{StatusCode: http.StatusTeapot}, http.StatusInternalServerError, fallback},
		// The default branch never surfaces the upstream body, whatever its shape: a
		// 5xx or unmapped upstream failure is not caller-actionable, and this branch
		// is the error path for several clients (the identity provider's among them),
		// so a well-formed envelope proves shape, not that the content is safe to
		// show a portal client. Caller-actionable reasons come through the 4xx
		// branches above.
		{"apierror 500 JSON envelope body is not echoed", &apierror.Error{StatusCode: http.StatusInternalServerError, Body: `{"code":500,"message":"Invalid state transition: the change request is not in a state that allows this action."}`}, http.StatusInternalServerError, fallback},
		{"apierror 500 empty body falls back", &apierror.Error{StatusCode: http.StatusInternalServerError, Body: ""}, http.StatusInternalServerError, fallback},
		{"apierror 500 foreign body is not echoed", &apierror.Error{StatusCode: http.StatusInternalServerError, Body: `{"schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"detail":"internal identity provider detail","status":"500"}`}, http.StatusInternalServerError, fallback},
		{"apierror 500 malformed JSON body is not echoed", &apierror.Error{StatusCode: http.StatusInternalServerError, Body: `{not valid json`}, http.StatusInternalServerError, fallback},
		{"apierror 500 plain text body is not echoed", &apierror.Error{StatusCode: http.StatusInternalServerError, Body: `goroutine 1 [running]: internal stack detail`}, http.StatusInternalServerError, fallback},
		{"apierror unmapped (418) with envelope body is not echoed", &apierror.Error{StatusCode: http.StatusTeapot, Body: `{"code":418,"message":"upstream reason"}`}, http.StatusInternalServerError, fallback},
		{"non-apierror error", errors.New("upstream connection refused"), http.StatusInternalServerError, fallback},
	}
}

// upstreamErrorsGeneric is upstreamErrors' counterpart for every non-PATCH
// handler (the vast majority), which calls mapUpstreamErrorGeneric: every
// 4xx case falls back to fallback instead of surfacing the upstream body,
// since those endpoints forward a request that's only partially validated at
// this layer, so a 4xx from upstream isn't necessarily something the caller
// could have avoided.
func upstreamErrorsGeneric(fallback string) []upstreamErrorCase {
	return []upstreamErrorCase{
		{"apierror 401", &apierror.Error{StatusCode: http.StatusUnauthorized}, http.StatusUnauthorized, ErrMsgUnauthorized},
		{"apierror 403", &apierror.Error{StatusCode: http.StatusForbidden}, http.StatusForbidden, ErrMsgForbidden},
		{"apierror 404", &apierror.Error{StatusCode: http.StatusNotFound}, http.StatusNotFound, ErrMsgNotFound},
		{"apierror 400 JSON envelope body is not echoed", &apierror.Error{StatusCode: http.StatusBadRequest, Body: `{"code":400,"message":"invalid type \"bogus\""}`}, http.StatusBadRequest, fallback},
		{"apierror 400 empty body falls back", &apierror.Error{StatusCode: http.StatusBadRequest, Body: ""}, http.StatusBadRequest, fallback},
		{"apierror 409 plain text body is not echoed", &apierror.Error{StatusCode: http.StatusConflict, Body: "conflict upstream message"}, http.StatusConflict, fallback},
		{"apierror 422 plain text body is not echoed", &apierror.Error{StatusCode: http.StatusUnprocessableEntity, Body: "invalid state transition"}, http.StatusUnprocessableEntity, fallback},
		{"apierror 502", &apierror.Error{StatusCode: http.StatusBadGateway}, http.StatusServiceUnavailable, fallback},
		{"apierror 503", &apierror.Error{StatusCode: http.StatusServiceUnavailable}, http.StatusServiceUnavailable, fallback},
		{"apierror 504", &apierror.Error{StatusCode: http.StatusGatewayTimeout}, http.StatusServiceUnavailable, fallback},
		{"apierror unmapped (418)", &apierror.Error{StatusCode: http.StatusTeapot}, http.StatusInternalServerError, fallback},
		{"apierror 500 JSON envelope body is not echoed", &apierror.Error{StatusCode: http.StatusInternalServerError, Body: `{"code":500,"message":"internal detail"}`}, http.StatusInternalServerError, fallback},
		{"non-apierror error", errors.New("upstream connection refused"), http.StatusInternalServerError, fallback},
	}
}

// ----- CreateCase -----

func TestCreateCase(t *testing.T) {
	const validPayload = `{"type":"case","projectId":"proj-1","deploymentId":"dep-1","deployedProductId":"dp-1","subject":"Login failure","description":"Users cannot log in","severity":"high","issueType":"error"}`

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(validPayload))
		w := httptest.NewRecorder()
		h.CreateCase(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 10 MiB case limit", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(strings.Repeat("x", maxCaseBodyBytes+1))))
		w := httptest.NewRecorder()
		h.CreateCase(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.CreateCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns created case", func(t *testing.T) {
		var capturedBody []byte
		client := &mockEntityCaseClient{
			createCaseFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"id":"case-1","subject":"Login failure","state":"open"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(validPayload)))
		w := httptest.NewRecorder()
		h.CreateCase(w, r)

		assertStatus(t, w, http.StatusCreated)
		assertContentType(t, w, "application/json")

		var sent map[string]json.RawMessage
		if err := json.Unmarshal(capturedBody, &sent); err != nil {
			t.Fatalf("upstream received invalid JSON: %v", err)
		}
		var gotProjectID string
		if err := json.Unmarshal(sent["projectId"], &gotProjectID); err != nil || gotProjectID != "proj-1" {
			t.Errorf("upstream projectId = %q, want \"proj-1\"", gotProjectID)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["id"] != "case-1" {
			t.Errorf("response id = %v, want case-1", resp["id"])
		}
	})

	t.Run("strips client-supplied createdBy before forwarding", func(t *testing.T) {
		var capturedBody []byte
		client := &mockEntityCaseClient{
			createCaseFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"id":"case-1","state":"open"}`), nil
			},
		}
		h := NewCaseHandler(client)
		payload := `{"projectId":"proj-1","createdBy":"attacker-uuid","subject":"Login failure"}`
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(payload)))
		w := httptest.NewRecorder()
		h.CreateCase(w, r)

		assertStatus(t, w, http.StatusCreated)

		var sent map[string]json.RawMessage
		if err := json.Unmarshal(capturedBody, &sent); err != nil {
			t.Fatalf("upstream received invalid JSON: %v", err)
		}
		if _, present := sent["createdBy"]; present {
			t.Error("upstream received createdBy but it should have been stripped")
		}
	})

	t.Run("upstream errors on create are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to create case.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					createCaseFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(validPayload)))
				w := httptest.NewRecorder()
				h.CreateCase(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestCreateCase_WatchList(t *testing.T) {
	const base = `"type":"case","projectId":"proj-1","deploymentId":"dep-1","deployedProductId":"dp-1","subject":"Login failure","description":"d","severity":"high","issueType":"error"`

	create := func(t *testing.T, body string) (status int, sent map[string]json.RawMessage) {
		t.Helper()
		client := &mockEntityCaseClient{
			createCaseFn: func(_ context.Context, b []byte) ([]byte, error) {
				if err := json.Unmarshal(b, &sent); err != nil {
					t.Fatalf("upstream received invalid JSON: %v", err)
				}
				return []byte(`{"id":"case-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(body)))
		w := httptest.NewRecorder()
		h.CreateCase(w, r)
		return w.Code, sent
	}

	t.Run("forwards an email watch list and trims entries", func(t *testing.T) {
		status, sent := create(t, `{`+base+`,"watchList":["  jane.doe@example.com ","john.doe@example.com"]}`)
		if status != http.StatusCreated {
			t.Fatalf("status = %d, want 201", status)
		}
		var got []string
		if err := json.Unmarshal(sent["watchList"], &got); err != nil {
			t.Fatalf("watchList not forwarded: %v", err)
		}
		if len(got) != 2 || got[0] != "jane.doe@example.com" || got[1] != "john.doe@example.com" {
			t.Errorf("watchList = %v", got)
		}
		if _, ok := sent["projectId"]; !ok {
			t.Error("other fields must survive the rewrite")
		}
	})

	t.Run("forwards a user id watch list", func(t *testing.T) {
		status, sent := create(t, `{`+base+`,"watchList":["00000000-0000-0000-0000-000000000000"]}`)
		if status != http.StatusCreated || string(sent["watchList"]) != `["00000000-0000-0000-0000-000000000000"]` {
			t.Errorf("status = %d watchList = %s", status, sent["watchList"])
		}
	})

	t.Run("omitted stays omitted", func(t *testing.T) {
		status, sent := create(t, `{`+base+`}`)
		if status != http.StatusCreated {
			t.Fatalf("status = %d", status)
		}
		if _, ok := sent["watchList"]; ok {
			t.Error("watchList must not be added")
		}
	})

	t.Run("empty and null pass through unchanged", func(t *testing.T) {
		for _, v := range []string{`[]`, `null`} {
			status, sent := create(t, `{`+base+`,"watchList":`+v+`}`)
			if status != http.StatusCreated || string(sent["watchList"]) != v {
				t.Errorf("watchList %s: status = %d forwarded = %s", v, status, sent["watchList"])
			}
		}
	})

	t.Run("rejects invalid watch lists without calling upstream", func(t *testing.T) {
		tooMany := `"` + strings.Repeat(`a@example.com","`, maxCaseCreateWatchList) + `a@example.com"`
		for name, wl := range map[string]string{
			"empty entry":      `["jane.doe@example.com",""]`,
			"blank entry":      `["   "]`,
			"non-string entry": `[1]`,
			"not an array":     `"jane.doe@example.com"`,
			"too many":         `[` + tooMany + `]`,
		} {
			called := false
			client := &mockEntityCaseClient{
				createCaseFn: func(context.Context, []byte) ([]byte, error) { called = true; return []byte(`{}`), nil },
			}
			h := NewCaseHandler(client)
			r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(`{`+base+`,"watchList":`+wl+`}`)))
			w := httptest.NewRecorder()
			h.CreateCase(w, r)
			if w.Code != http.StatusBadRequest || called {
				t.Errorf("%s: status = %d upstreamCalled = %v, want 400 and no call", name, w.Code, called)
			}
		}
	})

	t.Run("other create types are forwarded untouched", func(t *testing.T) {
		body := `{"type":"service_request","watchList":[""]}`
		var got []byte
		client := &mockEntityCaseClient{
			createCaseFn: func(_ context.Context, b []byte) ([]byte, error) { got = b; return []byte(`{"id":"x"}`), nil },
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(body)))
		w := httptest.NewRecorder()
		h.CreateCase(w, r)
		if w.Code != http.StatusCreated || string(got) != `{"type":"service_request","watchList":[""]}` {
			t.Errorf("status = %d forwarded = %s", w.Code, got)
		}
	})
}

// ----- CreateCaseComment -----

func TestCreateCaseComment(t *testing.T) {
	const validPayload = `{"type":"comment","content":"Looking into this now."}`

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty case ID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases//comments", strings.NewReader(validPayload)))
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 10 MiB comment limit", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(strings.Repeat("x", maxCommentBodyBytes+1))))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(`not-json`)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	// ----- PermCreateWorkNote boundary: worknote_creator-only caller -----
	// (see the permission's own doc comment in access.go)

	t.Run("worknote_creator-only caller is forbidden from posting a customer-visible comment", func(t *testing.T) {
		called := false
		client := &mockEntityCaseClient{
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				called = true
				return []byte(`{}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withWorknoteCreatorUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusForbidden)
		assertErrorMessage(t, w, ErrMsgForbidden)
		if called {
			t.Error("entity CreateCaseComment must not be called when the permission gate denies the request")
		}
	})

	t.Run("worknote_creator-only caller can post a work_note", func(t *testing.T) {
		var forwardedBody []byte
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"state":"work_in_progress"}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				forwardedBody = body
				return []byte(`{}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		// A duplicate "type" key: if the forwarded body were the raw client
		// bytes rather than rebuilt server-side (see CreateCaseComment's own
		// comment on this), a downstream decoder disagreeing with Go's
		// "last key wins" about which "type" governs could store this as a
		// customer-visible comment despite passing this caller's work_note-only
		// gate.
		const trickPayload = `{"type":"comment","type":"work_note","content":"on it"}`
		r := withWorknoteCreatorUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(trickPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusCreated)
		if want := `{"type":"work_note","content":"on it"}`; string(forwardedBody) != want {
			t.Errorf("forwarded body = %s, want %s (rebuilt server-side, not the caller-supplied bytes)", forwardedBody, want)
		}
	})

	t.Run("worknote_creator-only caller can only ever post type=work_note", func(t *testing.T) {
		for _, payload := range []string{
			`{"content":"no type"}`,
			`{"type":"activity","content":"x"}`,
			`{"type":"Work_Note","content":"x"}`,
			`{"type":" work_note","content":"x"}`,
			`{"type":["work_note"],"content":"x"}`,
			`{"type":"work_note","type":"comment","content":"x"}`,
		} {
			called := false
			client := &mockEntityCaseClient{
				createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					called = true
					return []byte(`{}`), nil
				},
			}
			h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withWorknoteCreatorUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(payload)))
			r.SetPathValue("id", "case-1")
			w := httptest.NewRecorder()
			h.CreateCaseComment(w, r)
			assertStatus(t, w, http.StatusForbidden)
			if called {
				t.Errorf("payload %s: entity CreateCaseComment must not be called for a worknote_creator-only caller", payload)
			}
		}
	})

	t.Run("worknote_creator-only caller with no user row yet is provisioned before the comment is posted", func(t *testing.T) {
		var createUserCalled, createCommentCalled bool
		client := &mockEntityCaseClient{
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return nil, &apierror.Error{StatusCode: http.StatusNotFound, Body: "not found"}
			},
			createUserFn: func(_ context.Context, body []byte) ([]byte, error) {
				createUserCalled = true
				var req struct {
					FirstName string   `json:"firstName"`
					LastName  string   `json:"lastName"`
					Email     string   `json:"email"`
					Roles     []string `json:"roles"`
				}
				if err := json.Unmarshal(body, &req); err != nil {
					t.Fatalf("decode CreateUser body: %v", err)
				}
				if req.Email != testWorknoteCreatorUser.Email || len(req.Roles) != 1 || req.Roles[0] != "internal" {
					t.Errorf("CreateUser body = %+v, want the caller's own email and [\"internal\"]", req)
				}
				return []byte(`{"id":"new-id"}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				createCommentCalled = true
				return []byte(`{}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		// work_note: a worknote_creator-only caller may only ever post this
		// type (see the permission boundary tests above) -- validPayload's
		// "comment" type would be forbidden before ever reaching provisioning.
		r := withWorknoteCreatorUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(`{"type":"work_note","content":"noted"}`)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !createUserCalled {
			t.Error("entity CreateUser was not called for a worknote_creator-only caller with no user row")
		}
		if !createCommentCalled {
			t.Error("entity CreateCaseComment was not called")
		}
	})

	t.Run("cs_engineer caller is never provisioned, even with no user row upstream", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				t.Fatal("GetUserMe should not be called for a cs_engineer posting a work_note")
				return nil, nil
			},
			createUserFn: func(_ context.Context, _ []byte) ([]byte, error) {
				t.Fatal("CreateUser should not be called for a cs_engineer")
				return nil, nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		// work_note, not validPayload ("comment"): a cs_engineer posting a
		// customer-visible comment also runs the state-gate (GetCase), an
		// unrelated code path this test isn't exercising -- work_note skips it.
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(`{"type":"work_note","content":"noted"}`)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusCreated)
	})

	// testPlatformUserID is the id GET /users/me resolves for the requesting
	// user (see helpers_test.go), so this fixture represents that user being
	// the case's assigned engineer. Note it is NOT testUser.UserID: assignee
	// ids live in the platform's id space, the token claim in the identity
	// provider's, and the guard must compare within the former.
	const ongoingCase = `{"state":"work_in_progress","workState":"ongoing","assignedEngineer":{"id":"` + testPlatformUserID + `"}}`

	t.Run("rejects comment when state is not work_in_progress", func(t *testing.T) {
		for _, state := range []string{"open", "waiting_on_wso2", "closed"} {
			state := state
			t.Run(state, func(t *testing.T) {
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return []byte(`{"state":"` + state + `","workState":null}`), nil
					},
				}
				h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
				r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
				r.SetPathValue("id", "case-1")
				w := httptest.NewRecorder()
				h.CreateCaseComment(w, r)
				assertStatus(t, w, http.StatusConflict)
				assertErrorMessage(t, w, ErrMsgCommentNotAllowed)
			})
		}
	})

	t.Run("rejects comment when work_state is not ongoing", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"state":"work_in_progress","workState":"paused"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusConflict)
		assertErrorMessage(t, w, ErrMsgCommentNotAllowed)
	})

	t.Run("rejects comment when workState is absent", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"state":"work_in_progress"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusConflict)
		assertErrorMessage(t, w, ErrMsgCommentNotAllowed)
	})

	t.Run("rejects public comment when requester is not the assigned engineer", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"state":"work_in_progress","workState":"ongoing","assignedEngineer":{"id":"someone-else"}}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusForbidden)
		assertErrorMessage(t, w, ErrMsgCommentNotOwnCase)
	})

	t.Run("rejects public comment when case has no assigned engineer", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"state":"work_in_progress","workState":"ongoing"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusForbidden)
		assertErrorMessage(t, w, ErrMsgCommentNotOwnCase)
	})

	// Regression guard for the ownership check comparing two unrelated id
	// spaces. The assignee id on a case is a platform user record id; the
	// caller's identity on the request is the identity provider's user id.
	// Comparing them denied everyone, the assignee included. The fixtures below
	// deliberately keep the two values distinct so that bug cannot come back.
	t.Run("allows public comment when requester is the assigned engineer", func(t *testing.T) {
		var getUserMeCalls int
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(ongoingCase), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				getUserMeCalls++
				return []byte(`{"id":"` + testPlatformUserID + `","email":"agent@example.com"}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"comment-1"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusCreated)
		if getUserMeCalls != 1 {
			t.Errorf("GetUserMe calls = %d, want 1: the caller's own id must be resolved, once", getUserMeCalls)
		}
	})

	t.Run("rejects public comment when the assignee id equals the token user id", func(t *testing.T) {
		// The identity provider's user id must never satisfy the ownership
		// check: a case whose assignee id happens to hold that value is not
		// assigned to the caller.
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"state":"work_in_progress","workState":"ongoing","assignedEngineer":{"id":"` + testUser.UserID + `"}}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusForbidden)
		assertErrorMessage(t, w, ErrMsgCommentNotOwnCase)
	})

	t.Run("fails closed when the caller's own id cannot be resolved", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			fn   func(context.Context) ([]byte, error)
		}{
			{"lookup error", func(context.Context) ([]byte, error) { return nil, errors.New("entity unavailable") }},
			{"unparseable response", func(context.Context) ([]byte, error) { return []byte(`{not json`), nil }},
			{"empty id", func(context.Context) ([]byte, error) { return []byte(`{"id":""}`), nil }},
		} {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				var commentCreated bool
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return []byte(ongoingCase), nil
					},
					getUserMeFn: tc.fn,
					createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						commentCreated = true
						return []byte(`{"id":"comment-1"}`), nil
					},
				}
				h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
				r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
				r.SetPathValue("id", "case-1")
				w := httptest.NewRecorder()
				h.CreateCaseComment(w, r)
				assertStatus(t, w, http.StatusInternalServerError)
				assertErrorMessage(t, w, ErrMsgInternal)
				if commentCreated {
					t.Error("comment was created despite the caller's identity being unresolvable")
				}
			})
		}
	})

	t.Run("does not resolve the caller's id for a work_note", func(t *testing.T) {
		// Work notes are internal-only and exempt from the ownership guard, so
		// they must not pay the extra lookup either.
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"state":"work_in_progress"}`), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				t.Error("GetUserMe must not be called for a work note")
				return nil, errors.New("unexpected call")
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(`{"type":"work_note","content":"internal note"}`)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusCreated)
	})

	t.Run("does not resolve the caller's id when the state gate already rejects", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"state":"work_in_progress","workState":"paused","assignedEngineer":{"id":"` + testPlatformUserID + `"}}`), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				t.Error("GetUserMe must not be called once the state gate has rejected the request")
				return nil, errors.New("unexpected call")
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusConflict)
		assertErrorMessage(t, w, ErrMsgCommentNotAllowed)
	})

	t.Run("allows work_note when case is not closed", func(t *testing.T) {
		for _, state := range []string{"open", "work_in_progress", "waiting_on_wso2", "awaiting_info", "solution_proposed"} {
			state := state
			t.Run(state, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return []byte(`{"state":"` + state + `"}`), nil
					},
					createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return []byte(`{"id":"wn-1"}`), nil
					},
				}
				h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
				r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(`{"type":"work_note","content":"internal note"}`)))
				r.SetPathValue("id", "case-1")
				w := httptest.NewRecorder()
				h.CreateCaseComment(w, r)
				assertStatus(t, w, http.StatusCreated)
			})
		}
	})

	t.Run("blocks work_note on closed case", func(t *testing.T) {
		t.Parallel()
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"state":"closed"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(`{"type":"work_note","content":"internal note"}`)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusConflict)
		assertErrorMessage(t, w, ErrMsgWorkNoteOnClosedCase)
	})

	t.Run("allows public comment on an announcement case with no work-in-progress state and no assigned engineer", func(t *testing.T) {
		for _, state := range []string{"open", "published"} {
			state := state
			t.Run(state, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return []byte(`{"type":"announcement","state":"` + state + `"}`), nil
					},
					createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return []byte(`{"id":"comment-1"}`), nil
					},
				}
				h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
				r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
				r.SetPathValue("id", "case-1")
				w := httptest.NewRecorder()
				h.CreateCaseComment(w, r)
				assertStatus(t, w, http.StatusCreated)
			})
		}
	})

	t.Run("blocks public comment on a closed announcement case", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"type":"announcement","state":"closed"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusConflict)
		assertErrorMessage(t, w, ErrMsgCommentOnClosedCase)
	})

	t.Run("allows work_note on an announcement case with no assigned engineer", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"type":"announcement","state":"open"}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(`{"type":"work_note","content":"internal note"}`)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)
		assertStatus(t, w, http.StatusCreated)
	})

	t.Run("forwards body to entity and returns response", func(t *testing.T) {
		var capturedCaseID string
		var capturedBody []byte
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(ongoingCase), nil
			},
			createCaseCommentFn: func(_ context.Context, caseID string, body []byte) ([]byte, error) {
				capturedCaseID = caseID
				capturedBody = body
				return []byte(`{"message":"Comment created successfully","comment":{"id":"comment-1","createdOn":"2026-06-03T00:00:00Z","createdBy":"agent@example.com"}}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.CreateCaseComment(w, r)

		assertStatus(t, w, http.StatusCreated)
		assertContentType(t, w, "application/json")

		if capturedCaseID != "case-1" {
			t.Errorf("upstream received caseID %q, want %q", capturedCaseID, "case-1")
		}
		if string(capturedBody) != validPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, validPayload)
		}

		resp := decodeJSON[map[string]any](t, w)
		comment, _ := resp["comment"].(map[string]any)
		if comment["id"] != "comment-1" {
			t.Errorf("response comment.id = %v, want comment-1", comment["id"])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to create case comment.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return []byte(ongoingCase), nil
					},
					createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
				r := withCsEngineerUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments", strings.NewReader(validPayload)))
				r.SetPathValue("id", "case-1")
				w := httptest.NewRecorder()
				h.CreateCaseComment(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// ----- SearchCaseComments -----

func TestSearchCaseComments(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/case-1/comments/search", strings.NewReader(`{}`))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.SearchCaseComments(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty case ID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases//comments/search", strings.NewReader(`{}`)))
		w := httptest.NewRecorder()
		h.SearchCaseComments(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments/search", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.SearchCaseComments(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments/search", strings.NewReader(`not-json`)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.SearchCaseComments(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("injects referenceId and referenceType into SearchComments payload", func(t *testing.T) {
		var capturedBody []byte
		client := &mockEntityCaseClient{
			searchCommentsFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"comments":[{"id":"c-1","referenceId":"case-42","type":"comment","content":"First comment","createdBy":"user-1","createdOn":"2026-06-03T00:00:00Z"}],"total":1,"limit":20,"offset":0,"hasMore":false}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/case-42/comments/search",
			strings.NewReader(`{"pagination":{"limit":20,"offset":0}}`)))
		r.SetPathValue("id", "case-42")
		w := httptest.NewRecorder()
		h.SearchCaseComments(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")

		var payload map[string]any
		if err := json.Unmarshal(capturedBody, &payload); err != nil {
			t.Fatalf("upstream received invalid JSON: %v", err)
		}
		if payload["referenceId"] != "case-42" {
			t.Errorf("referenceId = %v, want %q", payload["referenceId"], "case-42")
		}
		if payload["referenceType"] != "case" {
			t.Errorf("referenceType = %v, want %q", payload["referenceType"], "case")
		}

		resp := decodeJSON[map[string]any](t, w)
		if resp["total"] != float64(1) {
			t.Errorf("total = %v, want 1", resp["total"])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to search case comments.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					searchCommentsFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/comments/search", strings.NewReader(`{}`)))
				r.SetPathValue("id", "case-1")
				w := httptest.NewRecorder()
				h.SearchCaseComments(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// ----- SearchCaseActivities -----

func TestSearchCaseActivities(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/case-1/activities/search", strings.NewReader(`{}`))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.SearchCaseActivities(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty case ID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases//activities/search", strings.NewReader(`{}`)))
		w := httptest.NewRecorder()
		h.SearchCaseActivities(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/activities/search", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.SearchCaseActivities(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/activities/search", strings.NewReader(`not-json`)))
		r.SetPathValue("id", "case-1")
		w := httptest.NewRecorder()
		h.SearchCaseActivities(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body verbatim and returns upstream response", func(t *testing.T) {
		var capturedCaseID string
		var capturedBody []byte
		reqBody := `{"pagination":{"limit":20,"offset":0},"includeFieldChanges":true}`
		client := &mockEntityCaseClient{
			searchCaseActivitiesFn: func(_ context.Context, caseID string, body []byte) ([]byte, error) {
				capturedCaseID = caseID
				capturedBody = body
				return []byte(`{"activities":[{"id":"a-1"}],"total":1,"limit":20,"offset":0,"hasMore":false}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/case-42/activities/search", strings.NewReader(reqBody)))
		r.SetPathValue("id", "case-42")
		w := httptest.NewRecorder()
		h.SearchCaseActivities(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")

		if capturedCaseID != "case-42" {
			t.Errorf("caseID = %q, want %q", capturedCaseID, "case-42")
		}
		if string(capturedBody) != reqBody {
			t.Errorf("upstream body = %q, want verbatim %q", string(capturedBody), reqBody)
		}

		resp := decodeJSON[map[string]any](t, w)
		if resp["total"] != float64(1) {
			t.Errorf("total = %v, want 1", resp["total"])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to search case activities.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					searchCaseActivitiesFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/case-1/activities/search", strings.NewReader(`{}`)))
				r.SetPathValue("id", "case-1")
				w := httptest.NewRecorder()
				h.SearchCaseActivities(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// ----- SearchCases -----

func TestSearchCases(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 200", func(t *testing.T) {
		var capturedBody []byte
		client := &mockEntityCaseClient{
			searchCasesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"cases":[{"id":"case-1"}],"total":1}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search",
			strings.NewReader(`{"filters":{"projectIds":["proj-1"],"states":["open"]},"pagination":{"limit":10,"offset":0}}`)))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")

		var sent map[string]json.RawMessage
		if err := json.Unmarshal(capturedBody, &sent); err != nil {
			t.Fatalf("upstream received invalid JSON: %v", err)
		}
		var filters map[string]json.RawMessage
		if err := json.Unmarshal(sent["filters"], &filters); err != nil {
			t.Fatalf("upstream filters field invalid JSON: %v", err)
		}
		var ids []string
		if err := json.Unmarshal(filters["projectIds"], &ids); err != nil || len(ids) != 1 || ids[0] != "proj-1" {
			t.Errorf("upstream filters.projectIds = %v, want [\"proj-1\"]", ids)
		}

		resp := decodeJSON[map[string]any](t, w)
		if resp["total"] != float64(1) {
			t.Errorf("total = %v, want 1", resp["total"])
		}
	})

	t.Run("security report search: denied without PermViewSecurityReportCases (no guard wired)", func(t *testing.T) {
		called := false
		client := &mockEntityCaseClient{
			searchCasesFn: func(context.Context, []byte) ([]byte, error) {
				called = true
				return []byte(`{}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search",
			strings.NewReader(`{"filters":{"filters":[{"field":"type","op":"in","values":["security_report_analysis"]}]}}`)))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusForbidden)
		if called {
			t.Fatal("entity service must not be called for a denied security-report search")
		}
	})

	t.Run("security report search: denied for a role that isn't cs_engineer/admin/comment_updater/viewer", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{
			searchCasesFn: func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil },
		}).WithAccessGuard(NewAccessGuard(testAccessConfig()))
		r := httptest.NewRequest(http.MethodPost, "/cases/search",
			strings.NewReader(`{"filters":{"filters":[{"field":"type","op":"in","values":["security_report_analysis"]}]}}`))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "escalator@example.com", UserID: "u1", Roles: []string{"test-escalator"}}))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusForbidden)
	})

	t.Run("security report search: allowed for viewer", func(t *testing.T) {
		var capturedBody []byte
		h := NewCaseHandler(&mockEntityCaseClient{
			searchCasesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"cases":[],"total":0}`), nil
			},
		}).WithAccessGuard(NewAccessGuard(testAccessConfig()))
		const reqBody = `{"filters":{"filters":[{"field":"type","op":"in","values":["security_report_analysis"]}]}}`
		r := httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(reqBody))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "viewer@example.com", UserID: "u1", Roles: []string{"test-viewer"}}))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusOK)
		if string(capturedBody) != reqBody {
			t.Errorf("upstream received %q, want %q", capturedBody, reqBody)
		}
	})

	t.Run("security report search: allowed for cs_engineer", func(t *testing.T) {
		var capturedBody []byte
		h := NewCaseHandler(&mockEntityCaseClient{
			searchCasesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"cases":[],"total":0}`), nil
			},
		}).WithAccessGuard(NewAccessGuard(testAccessConfig()))
		const reqBody = `{"filters":{"filters":[{"field":"type","op":"in","values":["security_report_analysis"]}]}}`
		r := httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(reqBody))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "cs@example.com", UserID: "u2", Roles: []string{"test-cs-engineer"}}))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusOK)
		if string(capturedBody) != reqBody {
			t.Errorf("upstream received %q, want %q", capturedBody, reqBody)
		}
	})

	t.Run("security report search: allowed for admin, mixed with another type in the same filter", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{
			searchCasesFn: func(context.Context, []byte) ([]byte, error) { return []byte(`{"cases":[],"total":0}`), nil },
		}).WithAccessGuard(NewAccessGuard(testAccessConfig()))
		r := httptest.NewRequest(http.MethodPost, "/cases/search",
			strings.NewReader(`{"filters":{"filters":[{"field":"type","op":"in","values":["case","security_report_analysis"]}]}}`))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "admin@example.com", UserID: "u3", Roles: []string{"test-admin"}}))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusOK)
	})

	t.Run("security report search: denied when named only inside an anyOf branch", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{
			searchCasesFn: func(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil },
		}).WithAccessGuard(NewAccessGuard(testAccessConfig()))
		r := httptest.NewRequest(http.MethodPost, "/cases/search",
			strings.NewReader(`{"filters":{"anyOf":[{"filters":[{"field":"type","op":"in","values":["security_report_analysis"]}]}]}}`))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "escalator@example.com", UserID: "u1", Roles: []string{"test-escalator"}}))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusForbidden)
	})

	t.Run("a search naming an unrelated type is unaffected by the security-report check", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{
			searchCasesFn: func(context.Context, []byte) ([]byte, error) { return []byte(`{"cases":[],"total":0}`), nil },
		}).WithAccessGuard(NewAccessGuard(testAccessConfig()))
		r := httptest.NewRequest(http.MethodPost, "/cases/search",
			strings.NewReader(`{"filters":{"filters":[{"field":"type","op":"in","values":["case"]}]}}`))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "viewer@example.com", UserID: "u1", Roles: []string{"test-viewer"}}))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)
		assertStatus(t, w, http.StatusOK)
	})

	t.Run("forwards body without projectIds unchanged", func(t *testing.T) {
		var capturedBody []byte
		client := &mockEntityCaseClient{
			searchCasesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"cases":[],"total":0}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search",
			strings.NewReader(`{"filters":{"states":["open"]},"pagination":{"limit":10,"offset":0}}`)))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)

		assertStatus(t, w, http.StatusOK)
		var sent map[string]json.RawMessage
		if err := json.Unmarshal(capturedBody, &sent); err != nil {
			t.Fatalf("upstream received invalid JSON: %v", err)
		}
		var filters map[string]json.RawMessage
		if err := json.Unmarshal(sent["filters"], &filters); err != nil {
			t.Fatalf("upstream filters field invalid JSON: %v", err)
		}
		if _, exists := filters["projectIds"]; exists {
			t.Errorf("upstream filters unexpectedly contains projectIds: %s", filters["projectIds"])
		}
	})

	t.Run("forwards parentId filter unchanged", func(t *testing.T) {
		// Item 9: the child-case list reuses this existing search endpoint with a
		// parentId filter — no new endpoint, no BFF-side modeling of the filter.
		var capturedBody []byte
		client := &mockEntityCaseClient{
			searchCasesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"cases":[],"total":0}`), nil
			},
		}
		h := NewCaseHandler(client)
		const reqBody = `{"filters":{"parentId":"44444444-4444-4444-4444-444444444444"}}`
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(reqBody)))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)

		assertStatus(t, w, http.StatusOK)
		if string(capturedBody) != reqBody {
			t.Errorf("upstream received body %s, want %s (must forward verbatim)", capturedBody, reqBody)
		}
	})

	t.Run("passes through account.creTeam/sreTeam unchanged", func(t *testing.T) {
		// Item 10: additive nested read field on search results, zero BFF handling.
		const upstreamBody = `{"cases":[{"id":"11111111-1111-1111-1111-111111111111","account":{"id":"77777777-7777-7777-7777-777777777777","name":"Example Account","creTeam":{"id":"88888888-8888-8888-8888-888888888888","name":"CRE Team A"},"sreTeam":{"id":"99999999-9999-9999-9999-999999999999","name":"SRE Team B"}}}],"total":1}`
		client := &mockEntityCaseClient{
			searchCasesFn: func(_ context.Context, _ []byte) ([]byte, error) {
				return []byte(upstreamBody), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(`{}`)))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)

		assertStatus(t, w, http.StatusOK)
		type teamRef struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		type respCase struct {
			Account struct {
				CreTeam teamRef `json:"creTeam"`
				SreTeam teamRef `json:"sreTeam"`
			} `json:"account"`
		}
		type resp struct {
			Cases []respCase `json:"cases"`
		}
		got := decodeJSON[resp](t, w)
		if len(got.Cases) != 1 {
			t.Fatalf("cases = %+v, want 1 entry", got.Cases)
		}
		if got.Cases[0].Account.CreTeam.Name != "CRE Team A" || got.Cases[0].Account.SreTeam.Name != "SRE Team B" {
			t.Errorf("account team refs = %+v, want CRE Team A / SRE Team B", got.Cases[0].Account)
		}
	})

	t.Run("passes through autoclosureStep/autoclosureStateTime unchanged", func(t *testing.T) {
		// Item 6 (revised): additive read fields on search results, zero BFF handling.
		const upstreamBody = `{"cases":[{"id":"11111111-1111-1111-1111-111111111111","autoclosureStep":"FIRST_COMMENT","autoclosureStateTime":"2026-07-30T00:00:00Z"}],"total":1}`
		client := &mockEntityCaseClient{
			searchCasesFn: func(_ context.Context, _ []byte) ([]byte, error) {
				return []byte(upstreamBody), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(`{}`)))
		w := httptest.NewRecorder()
		h.SearchCases(w, r)

		assertStatus(t, w, http.StatusOK)
		type respCase struct {
			AutoclosureStep      string `json:"autoclosureStep"`
			AutoclosureStateTime string `json:"autoclosureStateTime"`
		}
		type resp struct {
			Cases []respCase `json:"cases"`
		}
		got := decodeJSON[resp](t, w)
		if len(got.Cases) != 1 {
			t.Fatalf("cases = %+v, want 1 entry", got.Cases)
		}
		if got.Cases[0].AutoclosureStep != "FIRST_COMMENT" || got.Cases[0].AutoclosureStateTime != "2026-07-30T00:00:00Z" {
			t.Errorf("autoclosure fields = %+v, want FIRST_COMMENT / 2026-07-30T00:00:00Z", got.Cases[0])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to search cases.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					searchCasesFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(`{}`)))
				w := httptest.NewRecorder()
				h.SearchCases(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// ----- PatchCase -----

func TestPatchCase(t *testing.T) {
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	const validPayload = `{"state":"work_in_progress"}`

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(validPayload))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty case ID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/", strings.NewReader(validPayload)))
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, "Case ID cannot be empty!")
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects malformed UUID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/not-a-uuid", strings.NewReader(validPayload)))
		r.SetPathValue("id", "not-a-uuid")
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("a request header does not stand in for the caller token", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/sn-123", strings.NewReader(validPayload)))
		r.SetPathValue("id", "sn-123")
		r.Header.Set("x-user-id-token", "token-value")
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
	})

	t.Run("allows non-UUID case ID when the caller token is in context", func(t *testing.T) {
		var capturedID string
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, caseID string) ([]byte, error) {
				capturedID = caseID
				return []byte(`{"id":"sn-123","state":"open"}`), nil
			},
			patchCaseFn: func(_ context.Context, caseID string, _ []byte) ([]byte, error) {
				capturedID = caseID
				return []byte(`{"id":"sn-123","state":"work_in_progress"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/sn-123", strings.NewReader(validPayload)))
		r.SetPathValue("id", "sn-123")
		r = r.WithContext(entity.WithUserIDToken(r.Context(), "token-value"))
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusOK)
		if capturedID != "sn-123" {
			t.Errorf("upstream received caseID %q, want %q", capturedID, "sn-123")
		}
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`not-json`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects a body that is valid JSON but doesn't decode into the state-validation shape, without forwarding it", func(t *testing.T) {
		// json.Valid alone can't catch this: {"state": 123} is syntactically
		// valid JSON but fails to unmarshal into the handler's own `patch`
		// struct (state is *string). This must fail closed rather than
		// silently forward the original, unsanitized body to entity-service --
		// see sanitizeAdminReopenAttrs's own call site.
		called := false
		client := &mockEntityCaseClient{
			patchCaseFn: func(context.Context, string, []byte) ([]byte, error) {
				called = true
				return []byte(`{}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"state":123}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		if called {
			t.Error("entity service must not be called when the body fails to decode")
		}
	})

	t.Run("forwards case ID and body, returns 200 with upstream response", func(t *testing.T) {
		var capturedID string
		var capturedBody []byte
		const upstreamResp = `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-06-18T10:00:00Z","state":"work_in_progress"}}`
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"open"}`), nil
			},
			patchCaseFn: func(_ context.Context, caseID string, body []byte) ([]byte, error) {
				capturedID = caseID
				capturedBody = body
				return []byte(upstreamResp), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(validPayload)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")

		if capturedID != testCaseID {
			t.Errorf("upstream received caseID %q, want %q", capturedID, testCaseID)
		}
		if !json.Valid(capturedBody) {
			t.Errorf("upstream received invalid JSON body: %s", capturedBody)
		}

		var raw map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode raw response body: %v; raw: %s", err, w.Body.String())
		}
		if _, ok := raw["nextStates"]; ok {
			t.Errorf("response must not include legacy top-level nextStates")
		}

		type patchCaseResp struct {
			Message string `json:"message"`
			Case    struct {
				ID    string `json:"id"`
				State string `json:"state"`
			} `json:"case"`
		}
		resp := decodeJSON[patchCaseResp](t, w)
		if resp.Message != "Case updated successfully" {
			t.Errorf("response message = %q, want %q", resp.Message, "Case updated successfully")
		}
		if resp.Case.ID != testCaseID {
			t.Errorf("response case.id = %q, want %q", resp.Case.ID, testCaseID)
		}
		if resp.Case.State != caseStateWorkInProgress {
			t.Errorf("response case.state = %q, want %q", resp.Case.State, caseStateWorkInProgress)
		}
	})

	t.Run("rejects invalid state transition", func(t *testing.T) {
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				// awaiting_info's only valid next state is waiting_on_wso2 --
				// see nextStates in state.go. (A closed case's own terminal
				// rule is covered separately below, since it now has one
				// admin-only exception -- see the "reopening a closed case"
				// subtests.)
				return []byte(`{"id":"` + testCaseID + `","state":"awaiting_info"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"state":"closed"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidTransition)
		assertContentType(t, w, "application/json")
	})

	t.Run("reopening a closed case", func(t *testing.T) {
		t.Run("rejected for a non-admin caller (no guard wired)", func(t *testing.T) {
			client := &mockEntityCaseClient{
				getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
				},
			}
			h := NewCaseHandler(client)
			r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"state":"work_in_progress"}`)))
			r.SetPathValue("id", testCaseID)
			w := httptest.NewRecorder()
			h.PatchCase(w, r)
			assertStatus(t, w, http.StatusForbidden)
			assertErrorMessage(t, w, ErrMsgForbidden)
			assertContentType(t, w, "application/json")
		})

		t.Run("rejected for a caller who isn't admin", func(t *testing.T) {
			client := &mockEntityCaseClient{
				getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
				},
			}
			h := NewCaseHandler(client).WithAccessGuard(NewAccessGuard(testAccessConfig()))
			r := httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"state":"work_in_progress"}`))
			r.SetPathValue("id", testCaseID)
			r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "cs@example.com", UserID: "u2", Roles: []string{"test-cs-engineer"}}))
			w := httptest.NewRecorder()
			h.PatchCase(w, r)
			assertStatus(t, w, http.StatusForbidden)
			assertErrorMessage(t, w, ErrMsgForbidden)
			assertContentType(t, w, "application/json")
		})

		t.Run("allowed for admin, and adminReopen/reopenReason reach entity-service", func(t *testing.T) {
			var capturedBody []byte
			client := &mockEntityCaseClient{
				getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
				},
				patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
					capturedBody = body
					return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress"}`), nil
				},
			}
			h := NewCaseHandler(client).WithAccessGuard(NewAccessGuard(testAccessConfig()))
			r := httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"state":"work_in_progress","reopenReason":"customer reported the same issue recurring"}`))
			r.SetPathValue("id", testCaseID)
			r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "admin@example.com", UserID: "u3", Roles: []string{"test-admin"}}))
			w := httptest.NewRecorder()
			h.PatchCase(w, r)
			assertStatus(t, w, http.StatusOK)

			var forwarded struct {
				State        string `json:"state"`
				AdminReopen  bool   `json:"adminReopen"`
				ReopenReason string `json:"reopenReason"`
			}
			if err := json.Unmarshal(capturedBody, &forwarded); err != nil {
				t.Fatalf("decode forwarded body: %v; body: %s", err, capturedBody)
			}
			if !forwarded.AdminReopen {
				t.Error("expected adminReopen:true in the body forwarded to entity-service")
			}
			if forwarded.ReopenReason != "customer reported the same issue recurring" {
				t.Errorf("reopenReason = %q, want it forwarded verbatim", forwarded.ReopenReason)
			}
		})

		t.Run("a client-supplied adminReopen is never trusted verbatim", func(t *testing.T) {
			var capturedBody []byte
			client := &mockEntityCaseClient{
				getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
					// Not a reopen: the case is already open, so this is a
					// plain, ordinary state change the client has no
					// business tagging adminReopen on.
					return []byte(`{"id":"` + testCaseID + `","state":"open"}`), nil
				},
				patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
					capturedBody = body
					return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress"}`), nil
				},
			}
			// No access guard wired at all -- if the client's own adminReopen
			// were trusted, this request would still have to pass through
			// entity-service's own isInternalCaller gate, but it must never
			// even get the chance: this handler strips it unconditionally
			// whenever the transition isn't a genuine reopen-from-closed.
			h := NewCaseHandler(client)
			r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"state":"work_in_progress","adminReopen":true,"reopenReason":"spoofed"}`)))
			r.SetPathValue("id", testCaseID)
			w := httptest.NewRecorder()
			h.PatchCase(w, r)
			assertStatus(t, w, http.StatusOK)

			var forwarded map[string]json.RawMessage
			if err := json.Unmarshal(capturedBody, &forwarded); err != nil {
				t.Fatalf("decode forwarded body: %v; body: %s", err, capturedBody)
			}
			if _, ok := forwarded["adminReopen"]; ok {
				t.Errorf("adminReopen must be stripped for a non-reopen transition, got body: %s", capturedBody)
			}
			if _, ok := forwarded["reopenReason"]; ok {
				t.Errorf("reopenReason must be stripped for a non-reopen transition, got body: %s", capturedBody)
			}
		})

		t.Run("a differently-cased adminReopen spelling is stripped too", func(t *testing.T) {
			// encoding/json matches struct field tags case-insensitively, so
			// entity-service's own decoder would still bind "ADMINREOPEN" to
			// AdminReopen if this handler only stripped the exact lowercase
			// spelling -- sanitizeAdminReopenAttrs must match case-insensitively.
			var capturedBody []byte
			client := &mockEntityCaseClient{
				getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"open"}`), nil
				},
				patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
					capturedBody = body
					return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress"}`), nil
				},
			}
			h := NewCaseHandler(client)
			r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"state":"work_in_progress","ADMINREOPEN":true,"REOPENREASON":"spoofed"}`)))
			r.SetPathValue("id", testCaseID)
			w := httptest.NewRecorder()
			h.PatchCase(w, r)
			assertStatus(t, w, http.StatusOK)

			var forwarded map[string]json.RawMessage
			if err := json.Unmarshal(capturedBody, &forwarded); err != nil {
				t.Fatalf("decode forwarded body: %v; body: %s", err, capturedBody)
			}
			for key := range forwarded {
				if strings.EqualFold(key, "adminReopen") || strings.EqualFold(key, "reopenReason") {
					t.Errorf("key %q must be stripped regardless of casing, got body: %s", key, capturedBody)
				}
			}
		})
	})

	t.Run("rejects workState update when case is not work_in_progress", func(t *testing.T) {
		t.Parallel()
		for _, state := range []string{"open", "waiting_on_wso2", "awaiting_info", "solution_proposed", "closed"} {
			state := state
			t.Run("current_state="+state, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return []byte(`{"id":"` + testCaseID + `","state":"` + state + `"}`), nil
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"workState":"ongoing"}`)))
				r.SetPathValue("id", testCaseID)
				w := httptest.NewRecorder()
				h.PatchCase(w, r)
				assertStatus(t, w, http.StatusBadRequest)
				assertErrorMessage(t, w, ErrMsgWorkStateNotAllowed)
				assertContentType(t, w, "application/json")
			})
		}
	})

	t.Run("allows workState update when case is work_in_progress", func(t *testing.T) {
		t.Parallel()
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress"}`), nil
			},
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress","workState":"paused"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"workState":"paused"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
	})

	t.Run("allows severity-only update without state validation", func(t *testing.T) {
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"open","severity":"high"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"severity":"high"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards new single-field PATCH variants verbatim", func(t *testing.T) {
		t.Parallel()
		// Items 7, 9: subject/description/deploymentId/deployedProductId/parentId/relatedCaseId
		// are pure pass-through single-field PATCH variants. None trip the state/workState peek,
		// so patchCaseFn is invoked directly with the raw body and the upstream response passes
		// through unchanged.
		cases := []struct {
			name       string
			reqBody    string
			upstream   string
			wantField  string
			wantString string
		}{
			{
				name:       "subject",
				reqBody:    `{"subject":"New subject text"}`,
				upstream:   `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","subject":"New subject text"}}`,
				wantField:  "subject",
				wantString: "New subject text",
			},
			{
				name:       "description",
				reqBody:    `{"description":"New description text"}`,
				upstream:   `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","description":"New description text"}}`,
				wantField:  "description",
				wantString: "New description text",
			},
			{
				name:       "deploymentId",
				reqBody:    `{"deploymentId":"22222222-2222-2222-2222-222222222222"}`,
				upstream:   `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","deploymentId":"22222222-2222-2222-2222-222222222222"}}`,
				wantField:  "deploymentId",
				wantString: "22222222-2222-2222-2222-222222222222",
			},
			{
				name:       "deployedProductId",
				reqBody:    `{"deployedProductId":"33333333-3333-3333-3333-333333333333"}`,
				upstream:   `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","deployedProductId":"33333333-3333-3333-3333-333333333333"}}`,
				wantField:  "deployedProductId",
				wantString: "33333333-3333-3333-3333-333333333333",
			},
			{
				name:       "parentId",
				reqBody:    `{"parentId":"44444444-4444-4444-4444-444444444444"}`,
				upstream:   `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","parentCase":{"id":"44444444-4444-4444-4444-444444444444","number":"CS0001"}}}`,
				wantField:  "",
				wantString: "",
			},
			{
				name:       "relatedCaseId",
				reqBody:    `{"relatedCaseId":"55555555-5555-5555-5555-555555555555"}`,
				upstream:   `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","relatedCase":{"id":"55555555-5555-5555-5555-555555555555","number":"CS0002"}}}`,
				wantField:  "",
				wantString: "",
			},
			{
				// Item 6 (revised): autocloseHoldUntil is the only supported write against
				// ServiceNow's staged auto-closure sequence; it internally sets
				// autoclosureStep=ON_HOLD + autoclosureStateTime, but the BFF forwards the
				// request/response verbatim with no knowledge of that mechanism.
				name:       "autocloseHoldUntil",
				reqBody:    `{"autocloseHoldUntil":"2026-08-01T00:00:00Z"}`,
				upstream:   `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","autoclosureStep":"ON_HOLD","autoclosureStateTime":"2026-08-01T00:00:00Z"}}`,
				wantField:  "autoclosureStep",
				wantString: "ON_HOLD",
			},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var capturedBody []byte
				client := &mockEntityCaseClient{
					patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
						capturedBody = body
						return []byte(tc.upstream), nil
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(tc.reqBody)))
				r.SetPathValue("id", testCaseID)
				w := httptest.NewRecorder()
				h.PatchCase(w, r)

				assertStatus(t, w, http.StatusOK)
				assertContentType(t, w, "application/json")

				if string(capturedBody) != tc.reqBody {
					t.Errorf("upstream received body %s, want %s (must forward verbatim)", capturedBody, tc.reqBody)
				}

				var raw map[string]json.RawMessage
				if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
					t.Fatalf("decode response: %v; raw: %s", err, w.Body.String())
				}
				var wrapper struct {
					Case map[string]json.RawMessage `json:"case"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &wrapper); err != nil {
					t.Fatalf("decode wrapper: %v", err)
				}
				if tc.wantField != "" {
					var got string
					if err := json.Unmarshal(wrapper.Case[tc.wantField], &got); err != nil {
						t.Fatalf("decode case.%s: %v", tc.wantField, err)
					}
					if got != tc.wantString {
						t.Errorf("case.%s = %q, want %q", tc.wantField, got, tc.wantString)
					}
				}
			})
		}
	})

	t.Run("autocloseHoldUntil PATCH also records a work note documenting the hold", func(t *testing.T) {
		var (
			commentCaseID string
			commentBody   []byte
		)
		commentCalled := make(chan struct{})
		client := &mockEntityCaseClient{
			// No prior autoclosureStateTime (getCaseFn unset -> default "{}"), so the
			// new hold date always counts as a change here.
			patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","autoclosureStep":"ON_HOLD","autoclosureStateTime":"2026-08-01T00:00:00Z"}}`), nil
			},
			createCaseCommentFn: func(_ context.Context, caseID string, body []byte) ([]byte, error) {
				commentCaseID = caseID
				commentBody = body
				close(commentCalled)
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"autocloseHoldUntil":"2026-08-01T00:00:00Z"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)

		// The work note is recorded fire-and-forget in a goroutine so it never delays
		// the PATCH response; wait for it (bounded) rather than asserting immediately.
		select {
		case <-commentCalled:
		case <-time.After(2 * time.Second):
			t.Fatal("expected CreateCaseComment to be called after a successful autocloseHoldUntil PATCH")
		}
		if commentCaseID != testCaseID {
			t.Errorf("comment posted against caseID %q, want %q", commentCaseID, testCaseID)
		}

		var note struct {
			Type    string `json:"type"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(commentBody, &note); err != nil {
			t.Fatalf("decode comment body: %v; raw: %s", err, commentBody)
		}
		if note.Type != "work_note" {
			t.Errorf("comment type = %q, want %q", note.Type, "work_note")
		}
		wantContent := "Please note that this case is on-hold until 2026-08-01, hence it will not go through the auto closure process. It will be eligible for auto-closure again after this date passes, or if the case state is changed to 'Waiting on WSO2'."
		if note.Content != wantContent {
			t.Errorf("comment content = %q, want %q", note.Content, wantContent)
		}
	})

	t.Run("autocloseHoldUntil PATCH work note survives the request context being canceled after the handler returns", func(t *testing.T) {
		// The work note is recorded from a goroutine detached (via
		// context.WithoutCancel) from the request context, which is canceled as soon
		// as the handler returns. A regression back to a plain child context (or to
		// context.Background(), which would silently drop the caller's identity
		// instead) should be caught here: this asserts the context the async call
		// actually receives is not Done at the moment it's used, even after the
		// request's own context has since been canceled. The error is captured
		// synchronously inside the mock, not read back afterwards from the test
		// goroutine — reading it later would race against the WithTimeout context's
		// own deferred cleanup cancel(), which is unrelated to request detachment.
		ctxDone := make(chan struct{})
		var gotErr error
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","autoclosureStep":"ON_HOLD","autoclosureStateTime":"2026-08-01T00:00:00Z"}}`), nil
			},
			createCaseCommentFn: func(ctx context.Context, _ string, _ []byte) ([]byte, error) {
				gotErr = ctx.Err()
				close(ctxDone)
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		reqCtx, cancel := context.WithCancel(context.Background())
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"autocloseHoldUntil":"2026-08-01T00:00:00Z"}`)).WithContext(reqCtx))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusOK)

		// Simulate the request finishing (connection torn down) right after the
		// handler returns, before the async work note has necessarily run.
		cancel()

		select {
		case <-ctxDone:
		case <-time.After(2 * time.Second):
			t.Fatal("expected CreateCaseComment to be called")
		}
		if gotErr != nil {
			t.Errorf("work-note context was already canceled (%v) once the request context was — it must be detached", gotErr)
		}
	})

	t.Run("autocloseHoldUntil PATCH records a work note even when resent with the same hold date", func(t *testing.T) {
		// Deliberately no dedup: ServiceNow's own case-read doesn't reliably surface
		// autoclosureStep/autoclosureStateTime, so a dedup keyed on it can't be trusted,
		// and the legacy ticketing UI's equivalent action has this exact same behavior
		// (a resend posts another identical note too) — this matches established
		// behavior rather than a regression.
		commentCalled := make(chan struct{})
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","autoclosureStep":"ON_HOLD","autoclosureStateTime":"2026-08-01T00:00:00Z"}}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				close(commentCalled)
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"autocloseHoldUntil":"2026-08-01T00:00:00Z"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)
		select {
		case <-commentCalled:
		case <-time.After(2 * time.Second):
			t.Fatal("expected CreateCaseComment to be called even for a resent hold date")
		}
	})

	t.Run("autocloseHoldUntil PATCH still succeeds when the work-note comment call fails", func(t *testing.T) {
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","autoclosureStep":"ON_HOLD","autoclosureStateTime":"2026-08-01T00:00:00Z"}}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return nil, errors.New("entity service unavailable")
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"autocloseHoldUntil":"2026-08-01T00:00:00Z"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
	})

	t.Run("PATCH without autocloseHoldUntil does not record a work note", func(t *testing.T) {
		var commentCalled atomic.Bool
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","subject":"New subject text"}}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				commentCalled.Store(true)
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"subject":"New subject text"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)
		if commentCalled.Load() {
			t.Error("expected CreateCaseComment not to be called when autocloseHoldUntil is absent from the PATCH")
		}
	})

	t.Run("GetCase failure during state validation is mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to retrieve current case state.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(validPayload)))
				r.SetPathValue("id", testCaseID)
				w := httptest.NewRecorder()
				h.PatchCase(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrors("Failed to update case.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return []byte(`{"id":"` + testCaseID + `","state":"open"}`), nil
					},
					patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(validPayload)))
				r.SetPathValue("id", testCaseID)
				w := httptest.NewRecorder()
				h.PatchCase(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})

	// Closing a case is open to every caller holding PermWrite (cs_engineer
	// and admin), whether or not they are the assigned engineer. The route
	// itself is registered under PermWrite, so there is no in-handler
	// ownership check left to test for denial.
	t.Run("closing a case", func(t *testing.T) {
		const closePayload = `{"state":"closed"}`

		t.Run("succeeds when caller is the assignee", func(t *testing.T) {
			client := &mockEntityCaseClient{
				getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress","assignedEngineer":{"id":"` + testPlatformUserID + `"}}`), nil
				},
				patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
				},
			}
			h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(closePayload)))
			r.SetPathValue("id", testCaseID)
			w := httptest.NewRecorder()
			h.PatchCase(w, r)
			assertStatus(t, w, http.StatusOK)
		})

		t.Run("succeeds when caller is a different cs_engineer", func(t *testing.T) {
			client := &mockEntityCaseClient{
				getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress","assignedEngineer":{"id":"someone-else"}}`), nil
				},
				patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
				},
			}
			h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(closePayload)))
			r.SetPathValue("id", testCaseID)
			w := httptest.NewRecorder()
			h.PatchCase(w, r)
			assertStatus(t, w, http.StatusOK)
		})

		t.Run("succeeds closing an unassigned case as cs_engineer", func(t *testing.T) {
			client := &mockEntityCaseClient{
				getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress"}`), nil
				},
				patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
				},
			}
			h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(closePayload)))
			r.SetPathValue("id", testCaseID)
			w := httptest.NewRecorder()
			h.PatchCase(w, r)
			assertStatus(t, w, http.StatusOK)
		})

		t.Run("admin may close regardless of assignee", func(t *testing.T) {
			client := &mockEntityCaseClient{
				getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress","assignedEngineer":{"id":"someone-else"}}`), nil
				},
				patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
				},
			}
			h := NewCaseHandler(client).WithAccessGuard(NewAccessGuard(testAccessConfig()))
			r := httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(closePayload))
			r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "admin@example.com", UserID: "admin-1", Roles: []string{"test-admin"}}))
			r.SetPathValue("id", testCaseID)
			w := httptest.NewRecorder()
			h.PatchCase(w, r)
			assertStatus(t, w, http.StatusOK)
		})
	})
}

// ----- PatchCase: closing a case sends it to Pending Verification -----

func TestPatchCase_PendingVerification(t *testing.T) {
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	const closePayload = `{"state":"closed"}`

	t.Run("closing from work_in_progress adds it as auto-closed with that previous status", func(t *testing.T) {
		var body []byte
		called := make(chan struct{})
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress"}`), nil
			},
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
			},
			createPendingVerificationFn: func(_ context.Context, b []byte) ([]byte, error) {
				body = b
				close(called)
				return []byte(`{"id":"pv-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(closePayload)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusOK)

		select {
		case <-called:
		case <-time.After(2 * time.Second):
			t.Fatal("expected CreatePendingVerification to be called after closing the case")
		}

		var req struct {
			WorkItemID     string `json:"workItemId"`
			AddedReason    string `json:"addedReason"`
			PreviousStatus string `json:"previousStatus"`
			Note           string `json:"note"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("decode pending verification body: %v; raw: %s", err, body)
		}
		if req.WorkItemID != testCaseID {
			t.Errorf("workItemId = %q, want %q", req.WorkItemID, testCaseID)
		}
		if req.AddedReason != "AUTO_CLOSED" {
			t.Errorf("addedReason = %q, want %q", req.AddedReason, "AUTO_CLOSED")
		}
		if req.PreviousStatus != "WORK_IN_PROGRESS" {
			t.Errorf("previousStatus = %q, want %q", req.PreviousStatus, "WORK_IN_PROGRESS")
		}
		wantNote := "Automatically added for verification — case closed by Choreo Labs Support."
		if req.Note != wantNote {
			t.Errorf("note = %q, want %q", req.Note, wantNote)
		}
	})

	t.Run("closing from solution_proposed adds it as auto-closed with that previous status", func(t *testing.T) {
		var body []byte
		called := make(chan struct{})
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"solution_proposed"}`), nil
			},
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
			},
			createPendingVerificationFn: func(_ context.Context, b []byte) ([]byte, error) {
				body = b
				close(called)
				return []byte(`{"id":"pv-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(closePayload)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusOK)

		select {
		case <-called:
		case <-time.After(2 * time.Second):
			t.Fatal("expected CreatePendingVerification to be called after closing the case")
		}

		var req struct {
			AddedReason    string `json:"addedReason"`
			PreviousStatus string `json:"previousStatus"`
			Note           string `json:"note"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("decode pending verification body: %v; raw: %s", err, body)
		}
		if req.AddedReason != "AUTO_CLOSED" {
			t.Errorf("addedReason = %q, want %q", req.AddedReason, "AUTO_CLOSED")
		}
		if req.PreviousStatus != "SOLUTION_PROPOSED" {
			t.Errorf("previousStatus = %q, want %q", req.PreviousStatus, "SOLUTION_PROPOSED")
		}
		wantNote := "Automatically added for verification — case closed by Choreo Labs Support."
		if req.Note != wantNote {
			t.Errorf("note = %q, want %q", req.Note, wantNote)
		}
	})

	t.Run("falls back to manual with the previous state folded into the note for a state the auto-closed mapping doesn't cover", func(t *testing.T) {
		// Exercises recordPendingVerificationEntry directly rather than through
		// PatchCase: state.go's own isValidStateTransition would reject any
		// close whose previous state isn't work_in_progress or
		// solution_proposed before this hook ever ran, so there is no way to
		// reach this fallback branch through the full HTTP handler. It should
		// never happen in practice; this only guards the fallback itself.
		var body []byte
		client := &mockEntityCaseClient{
			createPendingVerificationFn: func(_ context.Context, b []byte) ([]byte, error) {
				body = b
				return []byte(`{"id":"pv-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		h.recordPendingVerificationEntry(context.Background(), &middleware.UserInfo{UserID: "u-1"}, testCaseID, caseStateOpen)

		var req struct {
			AddedReason    string `json:"addedReason"`
			PreviousStatus string `json:"previousStatus"`
			Note           string `json:"note"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("decode pending verification body: %v; raw: %s", err, body)
		}
		if req.AddedReason != "MANUAL" {
			t.Errorf("addedReason = %q, want %q", req.AddedReason, "MANUAL")
		}
		if req.PreviousStatus != "" {
			t.Errorf("previousStatus = %q, want empty (MANUAL forbids it)", req.PreviousStatus)
		}
		wantNote := "Automatically added for verification — case closed by Choreo Labs Support. Previous status: Open."
		if req.Note != wantNote {
			t.Errorf("note = %q, want %q", req.Note, wantNote)
		}
	})

	t.Run("still succeeds when the pending verification call fails", func(t *testing.T) {
		// Covers the common, expected failures too: Pending Verification disabled
		// for the project (entity-service 403s) and an already-unverified entry
		// from an earlier round (409) — both must never fail the close response.
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress"}`), nil
			},
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
			},
			createPendingVerificationFn: func(_ context.Context, _ []byte) ([]byte, error) {
				return nil, errors.New("pending verification is not enabled for this project")
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(closePayload)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
	})

	t.Run("PATCH that does not close the case does not call CreatePendingVerification", func(t *testing.T) {
		var pvCalled atomic.Bool
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"open"}`), nil
			},
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress"}`), nil
			},
			createPendingVerificationFn: func(_ context.Context, _ []byte) ([]byte, error) {
				pvCalled.Store(true)
				return []byte(`{}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"state":"work_in_progress"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusOK)

		// No signal to wait on here (nothing should fire); a short grace period
		// gives an incorrect async call a chance to land before asserting absence.
		time.Sleep(100 * time.Millisecond)
		if pvCalled.Load() {
			t.Error("CreatePendingVerification was called for a PATCH that did not close the case")
		}
	})

	t.Run("pending verification call survives the request context being canceled after the handler returns", func(t *testing.T) {
		ctxDone := make(chan struct{})
		var gotErr error
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"work_in_progress"}`), nil
			},
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"id":"` + testCaseID + `","state":"closed"}`), nil
			},
			createPendingVerificationFn: func(ctx context.Context, _ []byte) ([]byte, error) {
				gotErr = ctx.Err()
				close(ctxDone)
				return []byte(`{}`), nil
			},
		}
		h := NewCaseHandler(client)
		reqCtx, cancel := context.WithCancel(context.Background())
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(closePayload)).WithContext(reqCtx))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)
		assertStatus(t, w, http.StatusOK)

		cancel()

		select {
		case <-ctxDone:
		case <-time.After(2 * time.Second):
			t.Fatal("expected CreatePendingVerification to be called")
		}
		if gotErr != nil {
			t.Errorf("pending-verification context was already canceled (%v) once the request context was — it must be detached", gotErr)
		}
	})
}

// ----- GetCase -----

func TestGetCase(t *testing.T) {
	const (
		testCaseID   = "11111111-1111-1111-1111-111111111111"
		testCaseID42 = "42424242-4242-4242-4242-424242424242"
	)

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID, nil)
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.GetCase(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty case ID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		// PathValue("id") returns "" when not set — exercises the explicit guard.
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases/", nil))
		w := httptest.NewRecorder()
		h.GetCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, "Case ID cannot be empty!")
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects malformed UUID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases/not-a-uuid", nil))
		r.SetPathValue("id", "not-a-uuid")
		w := httptest.NewRecorder()
		h.GetCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("a request header does not stand in for the caller token", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases/sn-123", nil))
		r.SetPathValue("id", "sn-123")
		r.Header.Set("x-user-id-token", "token-value")
		w := httptest.NewRecorder()
		h.GetCase(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
	})

	t.Run("allows non-UUID case ID when the caller token is in context", func(t *testing.T) {
		var capturedID string
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, caseID string) ([]byte, error) {
				capturedID = caseID
				return []byte(`{"id":"sn-123","state":"open"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases/sn-123", nil))
		r.SetPathValue("id", "sn-123")
		r = r.WithContext(entity.WithUserIDToken(r.Context(), "token-value"))
		w := httptest.NewRecorder()
		h.GetCase(w, r)
		assertStatus(t, w, http.StatusOK)
		if capturedID != "sn-123" {
			t.Errorf("upstream received caseID %q, want %q", capturedID, "sn-123")
		}
	})

	type getCaseResp struct {
		ID         string   `json:"id"`
		NextStates []string `json:"nextStates"`
	}

	t.Run("passes case ID to upstream and returns 200 with nextStates injected", func(t *testing.T) {
		var capturedID string
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, caseID string) ([]byte, error) {
				capturedID = caseID
				return []byte(`{"id":"` + testCaseID42 + `","state":"open"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID42, nil))
		r.SetPathValue("id", testCaseID42)
		w := httptest.NewRecorder()
		h.GetCase(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if capturedID != testCaseID42 {
			t.Errorf("upstream received caseID %q, want %q", capturedID, testCaseID42)
		}
		resp := decodeJSON[getCaseResp](t, w)
		if resp.ID != testCaseID42 {
			t.Errorf("response id = %v, want %s", resp.ID, testCaseID42)
		}
		if len(resp.NextStates) != 1 || resp.NextStates[0] != caseStateWorkInProgress {
			t.Errorf("nextStates = %v, want [%s]", resp.NextStates, caseStateWorkInProgress)
		}
	})

	t.Run("nextStates reflects current state", func(t *testing.T) {
		cases := []struct {
			state    string
			wantNext []string
		}{
			{caseStateOpen, []string{caseStateWorkInProgress}},
			{caseStateWorkInProgress, []string{caseStateWaitingOnWSO2, caseStateAwaitingInfo, caseStateSolutionProposed, caseStateClosed}},
			{caseStateWaitingOnWSO2, []string{caseStateWorkInProgress}},
			{caseStateAwaitingInfo, []string{caseStateWaitingOnWSO2}},
			{caseStateSolutionProposed, []string{caseStateClosed, caseStateWaitingOnWSO2}},
			{caseStateClosed, []string{}},
			{caseStateReopened, []string{caseStateWorkInProgress}},
		}
		for _, tc := range cases {
			t.Run(tc.state, func(t *testing.T) {
				t.Parallel()
				body, _ := json.Marshal(map[string]string{"id": testCaseID, "state": tc.state})
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) { return body, nil },
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID, nil))
				r.SetPathValue("id", testCaseID)
				w := httptest.NewRecorder()
				h.GetCase(w, r)

				assertStatus(t, w, http.StatusOK)
				resp := decodeJSON[getCaseResp](t, w)
				if len(resp.NextStates) != len(tc.wantNext) {
					t.Fatalf("nextStates = %v, want %v", resp.NextStates, tc.wantNext)
				}
				for i, got := range resp.NextStates {
					if got != tc.wantNext[i] {
						t.Errorf("nextStates[%d] = %v, want %v", i, got, tc.wantNext[i])
					}
				}
			})
		}
	})

	t.Run("nextStates surfaces reopened as the create-related-case signal", func(t *testing.T) {
		type getCaseNextStatesResp struct {
			NextStates []string `json:"nextStates"`
		}
		recentClosed := time.Now().Add(-10 * 24 * time.Hour).Format(time.RFC3339)
		oldClosed := time.Now().Add(-90 * 24 * time.Hour).Format(time.RFC3339)
		recentClosedNoZone := time.Now().Add(-10 * 24 * time.Hour).UTC().Format("2006-01-02 15:04:05")
		cases := []struct {
			name     string
			body     string
			wantNext []string
		}{
			{"closed case within the 60-day window", `{"id":"` + testCaseID + `","type":"case","state":"closed","closedOn":"` + recentClosed + `"}`, []string{caseStateReopened}},
			{"closed case outside the 60-day window", `{"id":"` + testCaseID + `","type":"case","state":"closed","closedOn":"` + oldClosed + `"}`, []string{}},
			{"closed case with a zoneless space-separated closedOn", `{"id":"` + testCaseID + `","type":"case","state":"closed","closedOn":"` + recentClosedNoZone + `"}`, []string{caseStateReopened}},
			{"closed case with no closedOn or updatedOn", `{"id":"` + testCaseID + `","type":"case","state":"closed"}`, []string{}},
			{"open case with a closedOn value", `{"id":"` + testCaseID + `","type":"case","state":"open","closedOn":"` + recentClosed + `"}`, []string{caseStateWorkInProgress}},
			{"closed service_request within the window", `{"id":"` + testCaseID + `","type":"service_request","state":"closed","closedOn":"` + recentClosed + `"}`, []string{}},
			{"closed case with no type set", `{"id":"` + testCaseID + `","state":"closed","closedOn":"` + recentClosed + `"}`, []string{}},
			// ServiceNow-backed cases never populate closedOn today, so
			// updatedOn stands in for it.
			{"closed case with no closedOn, falls back to a recent updatedOn", `{"id":"` + testCaseID + `","type":"case","state":"closed","updatedOn":"` + recentClosed + `"}`, []string{caseStateReopened}},
			{"closed case with no closedOn, falls back to an old updatedOn", `{"id":"` + testCaseID + `","type":"case","state":"closed","updatedOn":"` + oldClosed + `"}`, []string{}},
			{"closed case prefers closedOn over updatedOn when both present", `{"id":"` + testCaseID + `","type":"case","state":"closed","closedOn":"` + oldClosed + `","updatedOn":"` + recentClosed + `"}`, []string{}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return []byte(tc.body), nil
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID, nil))
				r.SetPathValue("id", testCaseID)
				w := httptest.NewRecorder()
				h.GetCase(w, r)
				assertStatus(t, w, http.StatusOK)
				resp := decodeJSON[getCaseNextStatesResp](t, w)
				if len(resp.NextStates) != len(tc.wantNext) {
					t.Fatalf("nextStates = %v, want %v", resp.NextStates, tc.wantNext)
				}
				for i, got := range resp.NextStates {
					if got != tc.wantNext[i] {
						t.Errorf("nextStates[%d] = %v, want %v", i, got, tc.wantNext[i])
					}
				}
			})
		}
	})

	t.Run("passes through watchList and account.creTeam/sreTeam unchanged", func(t *testing.T) {
		// Items 2, 10: watchList and account.creTeam/sreTeam are additive entity-response
		// fields with zero BFF handling — GetCase's injectNextStates merge must not drop or
		// alter them.
		const upstreamBody = `{
			"id":"` + testCaseID + `",
			"state":"open",
			"watchList":[{"id":"66666666-6666-6666-6666-666666666666","userName":"jdoe","name":"Jane Doe","email":"jane.doe@example.com"}],
			"account":{"id":"77777777-7777-7777-7777-777777777777","name":"Example Account","type":"customer","creTeam":{"id":"88888888-8888-8888-8888-888888888888","name":"CRE Team A"},"sreTeam":{"id":"99999999-9999-9999-9999-999999999999","name":"SRE Team B"}}
		}`
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(upstreamBody), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID, nil))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.GetCase(w, r)

		assertStatus(t, w, http.StatusOK)

		type watchListUser struct {
			ID       string `json:"id"`
			UserName string `json:"userName"`
			Name     string `json:"name"`
			Email    string `json:"email"`
		}
		type teamRef struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		type account struct {
			ID      string  `json:"id"`
			Name    string  `json:"name"`
			CreTeam teamRef `json:"creTeam"`
			SreTeam teamRef `json:"sreTeam"`
		}
		type resp struct {
			WatchList []watchListUser `json:"watchList"`
			Account   account         `json:"account"`
		}
		got := decodeJSON[resp](t, w)

		if len(got.WatchList) != 1 || got.WatchList[0].Email != "jane.doe@example.com" || got.WatchList[0].UserName != "jdoe" {
			t.Errorf("watchList = %+v, want a single entry for jdoe/jane.doe@example.com", got.WatchList)
		}
		if got.Account.CreTeam.ID != "88888888-8888-8888-8888-888888888888" || got.Account.CreTeam.Name != "CRE Team A" {
			t.Errorf("account.creTeam = %+v, want id 88888888-8888-8888-8888-888888888888 / CRE Team A", got.Account.CreTeam)
		}
		if got.Account.SreTeam.ID != "99999999-9999-9999-9999-999999999999" || got.Account.SreTeam.Name != "SRE Team B" {
			t.Errorf("account.sreTeam = %+v, want id 99999999-9999-9999-9999-999999999999 / SRE Team B", got.Account.SreTeam)
		}
	})

	t.Run("passes through autoclosureStep and autoclosureStateTime unchanged", func(t *testing.T) {
		// Item 6 (revised): autoclosureStep/autoclosureStateTime are read-only informational
		// fields on the entity response — GetCase's injectNextStates merge must not drop or
		// alter them.
		const upstreamBody = `{
			"id":"` + testCaseID + `",
			"state":"open",
			"autoclosureStep":"ON_HOLD",
			"autoclosureStateTime":"2026-08-01T00:00:00Z"
		}`
		client := &mockEntityCaseClient{
			getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(upstreamBody), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID, nil))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.GetCase(w, r)

		assertStatus(t, w, http.StatusOK)

		type resp struct {
			AutoclosureStep      string `json:"autoclosureStep"`
			AutoclosureStateTime string `json:"autoclosureStateTime"`
		}
		got := decodeJSON[resp](t, w)

		if got.AutoclosureStep != "ON_HOLD" {
			t.Errorf("autoclosureStep = %q, want ON_HOLD", got.AutoclosureStep)
		}
		if got.AutoclosureStateTime != "2026-08-01T00:00:00Z" {
			t.Errorf("autoclosureStateTime = %q, want 2026-08-01T00:00:00Z", got.AutoclosureStateTime)
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to retrieve case details.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID, nil))
				r.SetPathValue("id", testCaseID)
				w := httptest.NewRecorder()
				h.GetCase(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// ----- GetCaseEscalations -----

func TestGetCaseEscalations(t *testing.T) {
	const testCaseID = "11111111-1111-1111-1111-111111111111"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID+"/escalations", nil)
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.GetCaseEscalations(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty case ID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases//escalations", nil))
		w := httptest.NewRecorder()
		h.GetCaseEscalations(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects malformed case UUID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases/not-a-uuid/escalations", nil))
		r.SetPathValue("id", "not-a-uuid")
		w := httptest.NewRecorder()
		h.GetCaseEscalations(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("returns upstream escalation history", func(t *testing.T) {
		var capturedCaseID string
		want := `{"escalations":[{"id":"e-1","level":"2","action":"ESCALATE"}]}`
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, caseID string) ([]byte, error) {
				capturedCaseID = caseID
				return []byte(want), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID+"/escalations", nil))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.GetCaseEscalations(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if capturedCaseID != testCaseID {
			t.Errorf("caseID = %q, want %q", capturedCaseID, testCaseID)
		}

		resp := decodeJSON[map[string]any](t, w)
		escalations, ok := resp["escalations"].([]any)
		if !ok || len(escalations) != 1 {
			t.Errorf("escalations = %v, want a single entry", resp["escalations"])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to retrieve case escalation history.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID+"/escalations", nil))
				r.SetPathValue("id", testCaseID)
				w := httptest.NewRecorder()
				h.GetCaseEscalations(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// ----- CreateCaseEscalation -----

func TestCreateCaseEscalation(t *testing.T) {
	const testCaseID = "11111111-1111-1111-1111-111111111111"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"ESCALATE"}`))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty case ID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases//escalations", strings.NewReader(`{"action":"ESCALATE"}`)))
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects malformed case UUID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/not-a-uuid/escalations", strings.NewReader(`{"action":"ESCALATE"}`)))
		r.SetPathValue("id", "not-a-uuid")
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`not-json`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body verbatim and returns 201 with upstream response", func(t *testing.T) {
		var capturedCaseID string
		var capturedBody []byte
		reqBody := `{"reason":"Customer escalated via call","action":"ESCALATE"}`
		want := `{"id":"e-1","level":"1","action":"ESCALATE"}`
		client := &mockEntityCaseClient{
			createCaseEscalationFn: func(_ context.Context, caseID string, body []byte) ([]byte, error) {
				capturedCaseID = caseID
				capturedBody = body
				return []byte(want), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(reqBody)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)

		assertStatus(t, w, http.StatusCreated)
		assertContentType(t, w, "application/json")

		if capturedCaseID != testCaseID {
			t.Errorf("caseID = %q, want %q", capturedCaseID, testCaseID)
		}
		if string(capturedBody) != reqBody {
			t.Errorf("upstream body = %q, want verbatim %q", string(capturedBody), reqBody)
		}
	})

	t.Run("de-escalation is rejected when the case's team has no lead", func(t *testing.T) {
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"escalations":[],"total":0}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				t.Fatal("upstream CreateCaseEscalation should not be called when there's nothing to de-escalate")
				return nil, nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusForbidden)
		assertErrorMessage(t, w, ErrMsgForbidden)
		assertContentType(t, w, "application/json")
	})

	t.Run("de-escalation is rejected for a caller who is not one of the case's team leads", func(t *testing.T) {
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"u-2","email":"lead@example.com"}]}`), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				t.Fatal("upstream CreateCaseEscalation should not be called when the caller isn't a team lead")
				return nil, nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusForbidden)
		assertErrorMessage(t, w, ErrMsgForbidden)
		assertContentType(t, w, "application/json")
	})

	t.Run("de-escalation is allowed for one of the case's team leads, matched by id", func(t *testing.T) {
		var upstreamCalled bool
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"u-1","email":"someone-else@example.com"}]}`), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				upstreamCalled = true
				return []byte(`{"id":"e-1","level":"1","action":"DEESCALATE"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !upstreamCalled {
			t.Error("upstream CreateCaseEscalation was not called for an authorized de-escalation")
		}
	})

	// A caller with a viewing role only: no escalator, CS engineer or admin role.
	viewerOnly := func(r *http.Request) *http.Request {
		u := &middleware.UserInfo{Email: "agent@example.com", UserID: testUser.UserID, Roles: []string{"test-viewer"}}
		return r.WithContext(middleware.WithUserInfo(r.Context(), u))
	}
	history := func(leadID, namedID string) func(context.Context, string) ([]byte, error) {
		return func(context.Context, string) ([]byte, error) {
			return []byte(`{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"` + leadID + `","email":"lead@example.com"}],"deescalators":[{"id":"` + namedID + `","email":"named@example.com"}]}`), nil
		}
	}
	deescalate := func(h *CaseHandler, r *http.Request) *httptest.ResponseRecorder {
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		return w
	}

	t.Run("a named de-escalator needs no escalation role", func(t *testing.T) {
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: history("u-2", "u-1"),
			getUserMeFn:             func(context.Context) ([]byte, error) { return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil },
			createCaseEscalationFn: func(context.Context, string, []byte) ([]byte, error) {
				return []byte(`{"id":"e-1"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		w := deescalate(h, viewerOnly(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`))))
		assertStatus(t, w, http.StatusCreated)
	})

	t.Run("a team lead without an escalation role is refused", func(t *testing.T) {
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: history("u-1", "u-9"),
			getUserMeFn:             func(context.Context) ([]byte, error) { return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil },
			createCaseEscalationFn: func(context.Context, string, []byte) ([]byte, error) {
				t.Fatal("upstream CreateCaseEscalation must not be called")
				return nil, nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		w := deescalate(h, viewerOnly(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`))))
		assertStatus(t, w, http.StatusForbidden)
	})

	t.Run("escalating without an escalation role is refused, even for a named de-escalator", func(t *testing.T) {
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: history("u-2", "u-1"),
			getUserMeFn:             func(context.Context) ([]byte, error) { return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil },
			createCaseEscalationFn: func(context.Context, string, []byte) ([]byte, error) {
				t.Fatal("upstream CreateCaseEscalation must not be called")
				return nil, nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		w := deescalate(h, viewerOnly(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"customer called"}`))))
		assertStatus(t, w, http.StatusForbidden)
	})

	t.Run("escalating with no access guard wired is refused (fails closed)", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		w := deescalate(h, withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"customer called"}`))))
		assertStatus(t, w, http.StatusForbidden)
	})

	t.Run("de-escalation is allowed for somebody an admin named, though not the case's team lead", func(t *testing.T) {
		var upstreamCalled bool
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"u-2","email":"lead@example.com"}],"deescalators":[{"id":"u-1","email":"agent@example.com"}]}`), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				upstreamCalled = true
				return []byte(`{"id":"e-1","level":"1","action":"DEESCALATE"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !upstreamCalled {
			t.Error("upstream CreateCaseEscalation was not called for a named de-escalator")
		}
	})

	t.Run("de-escalation is allowed for one of the case's team leads, matched by email when id is empty", func(t *testing.T) {
		var upstreamCalled bool
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"","email":"Agent@Example.com"}]}`), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				upstreamCalled = true
				return []byte(`{"id":"e-1","level":"1","action":"DEESCALATE"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !upstreamCalled {
			t.Error("upstream CreateCaseEscalation was not called for an authorized de-escalation")
		}
	})

	t.Run("de-escalation is rejected when ids differ, even if emails happen to match", func(t *testing.T) {
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"u-2","email":"agent@example.com"}]}`), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				t.Fatal("upstream CreateCaseEscalation should not be called when the ids differ, regardless of matching emails")
				return nil, nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusForbidden)
		assertErrorMessage(t, w, ErrMsgForbidden)
		assertContentType(t, w, "application/json")
	})

	t.Run("escalation is never gated by the notified-users check", func(t *testing.T) {
		var upstreamCalled bool
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				t.Fatal("SearchCaseEscalations should not be called for an ESCALATE action")
				return nil, nil
			},
			// GetUserMe IS called for every escalation now, regardless of
			// action -- see ensureUserProvisioned. It's the notified-users
			// gate (SearchCaseEscalations, asserted above) that must stay
			// ESCALATE-exempt, not GetUserMe itself.
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				upstreamCalled = true
				return []byte(`{"id":"e-1","level":"1","action":"ESCALATE"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"needed","action":"ESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !upstreamCalled {
			t.Error("upstream CreateCaseEscalation was not called for an ESCALATE action")
		}
	})

	t.Run("escalator caller with no user row yet is provisioned before the escalation is created", func(t *testing.T) {
		var createUserCalled, createEscalationCalled bool
		client := &mockEntityCaseClient{
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return nil, &apierror.Error{StatusCode: http.StatusNotFound, Body: "not found"}
			},
			createUserFn: func(_ context.Context, body []byte) ([]byte, error) {
				createUserCalled = true
				var req struct {
					Email string   `json:"email"`
					Roles []string `json:"roles"`
				}
				if err := json.Unmarshal(body, &req); err != nil {
					t.Fatalf("decode CreateUser body: %v", err)
				}
				if req.Email != testUser.Email || len(req.Roles) != 1 || req.Roles[0] != "internal" {
					t.Errorf("CreateUser body = %+v, want the caller's own email and [\"internal\"]", req)
				}
				return []byte(`{"id":"new-id"}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				createEscalationCalled = true
				return []byte(`{"id":"e-1","level":"1","action":"ESCALATE"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"needed","action":"ESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !createUserCalled {
			t.Error("entity CreateUser was not called for an escalator caller with no user row")
		}
		if !createEscalationCalled {
			t.Error("entity CreateCaseEscalation was not called")
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to create case escalation.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"needed","action":"ESCALATE"}`)))
				r.SetPathValue("id", testCaseID)
				w := httptest.NewRecorder()
				h.CreateCaseEscalation(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})

	t.Run("rejects an empty object", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects an unknown field", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"needed","action":"ESCALATE","foo":"bar"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects an invalid action value", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"needed","action":"CLOSE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects a missing reason when action is ESCALATE", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"ESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects a missing reason when action is omitted", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"foo":"bar"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects a blank/whitespace-only reason", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"   ","action":"ESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("accepts a lower-case deescalate action", func(t *testing.T) {
		var upstreamCalled bool
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"u-1","email":"agent@example.com"}]}`), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				upstreamCalled = true
				return []byte(`{"id":"e-1","level":"1","action":"DEESCALATE"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"deescalate"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !upstreamCalled {
			t.Error("upstream CreateCaseEscalation was not called for a lower-case deescalate action")
		}
	})

	t.Run("rejects an explicit null action", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"needed","action":null}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects trailing data after the JSON object", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"needed"}{"action":"DEESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects an action value that is not one of the four enumerated forms", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{}).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"reason":"needed","action":"DeEsCaLaTe"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("accepts a valid DEESCALATE request with no reason", func(t *testing.T) {
		var upstreamCalled bool
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"u-1","email":"agent@example.com"}]}`), nil
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				upstreamCalled = true
				return []byte(`{"id":"e-1","level":"1","action":"DEESCALATE"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !upstreamCalled {
			t.Error("upstream CreateCaseEscalation was not called for a valid DEESCALATE request with no reason")
		}
	})
}

// escalationCaller builds a caller with exactly the given roles, to prove the
// escalation rule is enforced per action rather than by the route permission.
func escalationCaller(roles ...string) *middleware.UserInfo {
	return &middleware.UserInfo{Email: "agent@example.com", UserID: "f2d9bf5b-7067-43dc-8578-802c8623af5d", Roles: roles}
}

func TestCreateCaseEscalation_ActionDependentAuthorization(t *testing.T) {
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	const leadHistory = `{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"u-1","email":"agent@example.com"}]}`
	const namedHistory = `{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"u-2","email":"lead@example.com"}],"deescalators":[{"id":"u-1","email":"agent@example.com"}]}`
	const otherLeadHistory = `{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[],"teamLeads":[{"id":"u-2","email":"lead@example.com"}]}`

	run := func(caller *middleware.UserInfo, body, history string, searchErr error) (int, bool) {
		var created bool
		client := &mockEntityCaseClient{
			searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(history), searchErr
			},
			getUserMeFn: func(_ context.Context) ([]byte, error) {
				return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil
			},
			createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				created = true
				return []byte(`{"id":"e-1"}`), nil
			},
		}
		h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
		r := httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(body))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), caller))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		return w.Code, created
	}
	const deesc = `{"action":"DEESCALATE"}`
	const esc = `{"action":"ESCALATE","reason":"needed"}`

	t.Run("view-only team lead cannot de-escalate", func(t *testing.T) {
		code, created := run(escalationCaller("test-viewer"), deesc, leadHistory, nil)
		if code != http.StatusForbidden || created {
			t.Errorf("code=%d created=%v, want 403 and no entity call", code, created)
		}
	})
	t.Run("view-only named de-escalator can de-escalate", func(t *testing.T) {
		code, created := run(escalationCaller("test-viewer"), deesc, namedHistory, nil)
		if code != http.StatusCreated || !created {
			t.Errorf("code=%d created=%v, want 201 and the entity call made", code, created)
		}
	})
	t.Run("view-only non-lead cannot de-escalate", func(t *testing.T) {
		code, created := run(escalationCaller("test-viewer"), deesc, otherLeadHistory, nil)
		if code != http.StatusForbidden || created {
			t.Errorf("code=%d created=%v, want 403 and no entity call", code, created)
		}
	})
	t.Run("view-only team lead cannot escalate", func(t *testing.T) {
		code, created := run(escalationCaller("test-viewer"), esc, leadHistory, nil)
		if code != http.StatusForbidden || created {
			t.Errorf("code=%d created=%v, want 403 and no entity call", code, created)
		}
	})
	t.Run("caller with no roles cannot escalate", func(t *testing.T) {
		code, created := run(escalationCaller(), esc, leadHistory, nil)
		if code != http.StatusForbidden || created {
			t.Errorf("code=%d created=%v, want 403 and no entity call", code, created)
		}
	})
	for _, role := range []string{"test-escalator", "test-cs-engineer", "test-admin"} {
		t.Run(role+" non-lead cannot de-escalate (holding PermEscalate does not substitute)", func(t *testing.T) {
			code, created := run(escalationCaller(role), deesc, otherLeadHistory, nil)
			if code != http.StatusForbidden || created {
				t.Errorf("code=%d created=%v, want 403 and no entity call", code, created)
			}
		})
		t.Run(role+" can escalate", func(t *testing.T) {
			code, created := run(escalationCaller(role), esc, otherLeadHistory, nil)
			if code != http.StatusCreated || !created {
				t.Errorf("code=%d created=%v, want 201 and the entity call made", code, created)
			}
		})
	}
	t.Run("team-lead lookup failure fails closed for de-escalation", func(t *testing.T) {
		code, created := run(escalationCaller("test-viewer"), deesc, "", errors.New("boom"))
		if code != http.StatusForbidden || created {
			t.Errorf("code=%d created=%v, want 403 and no entity call", code, created)
		}
	})
	t.Run("nil access guard denies escalation", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(esc))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), escalationCaller("test-escalator")))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.CreateCaseEscalation(w, r)
		assertStatus(t, w, http.StatusForbidden)
	})
}

// ----- SearchCaseAttachments -----

func TestSearchCaseAttachments(t *testing.T) {
	const (
		testCaseID   = "11111111-1111-1111-1111-111111111111"
		validPayload = `{"pagination":{"limit":20,"offset":0}}`
	)

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/attachments/search", strings.NewReader(validPayload))
		w := httptest.NewRecorder()
		h.SearchCaseAttachments(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
	})

	t.Run("returns 200 on success", func(t *testing.T) {
		t.Parallel()
		client := &mockEntityCaseClient{}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/attachments/search", strings.NewReader(validPayload)))
		w := httptest.NewRecorder()
		h.SearchCaseAttachments(w, r)
		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
	})

	t.Run("maps upstream errors", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to search case attachments.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					searchCaseAttachmentsFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/attachments/search", strings.NewReader(validPayload)))
				w := httptest.NewRecorder()
				h.SearchCaseAttachments(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestCreateCaseGithubIssue(t *testing.T) {
	const caseID = "11111111-1111-1111-1111-111111111111"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader(`{"title":"crash"}`))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty case ID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases//github-issues", strings.NewReader(`{"title":"crash"}`)))
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID case ID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/not-a-uuid/github-issues", strings.NewReader(`{"title":"crash"}`)))
		r.SetPathValue("id", "not-a-uuid")
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader(`not-json`)))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards case ID and body to upstream and returns 201", func(t *testing.T) {
		const reqPayload = `{"reason":"default","title":"crash on startup","description":"details"}`
		var capturedCaseID string
		var capturedBody []byte
		client := &mockEntityCaseClient{
			createCaseGithubIssueFn: func(_ context.Context, id string, body []byte) ([]byte, error) {
				capturedCaseID = id
				capturedBody = body
				return []byte(`{"issueUrl":"https://github.com/org/repo/issues/1","issueNumber":1,"repository":"org/repo"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader(reqPayload)))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)

		assertStatus(t, w, http.StatusCreated)
		assertContentType(t, w, "application/json")
		if capturedCaseID != caseID {
			t.Errorf("upstream received caseID %q, want %q", capturedCaseID, caseID)
		}
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to create GitHub issue.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					createCaseGithubIssueFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader(`{"title":"crash"}`)))
				r.SetPathValue("id", caseID)
				w := httptest.NewRecorder()
				h.CreateCaseGithubIssue(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestAddCaseTag(t *testing.T) {
	const caseID = "11111111-1111-1111-1111-111111111111"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/tags", strings.NewReader(`{"label":"micro-gw"}`))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.AddCaseTag(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects malformed case UUID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/not-a-uuid/tags", strings.NewReader(`{"label":"micro-gw"}`)))
		r.SetPathValue("id", "not-a-uuid")
		w := httptest.NewRecorder()
		h.AddCaseTag(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/tags", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.AddCaseTag(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/tags", strings.NewReader(`not-json`)))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.AddCaseTag(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards case id and body verbatim, returns 201", func(t *testing.T) {
		const reqBody = `{"label":"micro-gw"}`
		var capturedCaseID string
		var capturedBody []byte
		client := &mockEntityCaseClient{
			addCaseTagFn: func(_ context.Context, id string, body []byte) ([]byte, error) {
				capturedCaseID = id
				capturedBody = body
				return []byte(`{"id":"22222222-2222-2222-2222-222222222222","label":"micro-gw","color":null}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/tags", strings.NewReader(reqBody)))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.AddCaseTag(w, r)

		assertStatus(t, w, http.StatusCreated)
		assertContentType(t, w, "application/json")
		if capturedCaseID != caseID {
			t.Errorf("upstream received caseID %q, want %q", capturedCaseID, caseID)
		}
		if string(capturedBody) != reqBody {
			t.Errorf("upstream body = %q, want verbatim %q", string(capturedBody), reqBody)
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to add case tag.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					addCaseTagFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/tags", strings.NewReader(`{"label":"micro-gw"}`)))
				r.SetPathValue("id", caseID)
				w := httptest.NewRecorder()
				h.AddCaseTag(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestRemoveCaseTag(t *testing.T) {
	const caseID = "11111111-1111-1111-1111-111111111111"
	const tagID = "22222222-2222-2222-2222-222222222222"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodDelete, "/cases/"+caseID+"/tags/"+tagID, nil)
		r.SetPathValue("id", caseID)
		r.SetPathValue("tagId", tagID)
		w := httptest.NewRecorder()
		h.RemoveCaseTag(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects malformed case UUID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodDelete, "/cases/not-a-uuid/tags/"+tagID, nil))
		r.SetPathValue("id", "not-a-uuid")
		r.SetPathValue("tagId", tagID)
		w := httptest.NewRecorder()
		h.RemoveCaseTag(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects malformed tag UUID", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodDelete, "/cases/"+caseID+"/tags/not-a-uuid", nil))
		r.SetPathValue("id", caseID)
		r.SetPathValue("tagId", "not-a-uuid")
		w := httptest.NewRecorder()
		h.RemoveCaseTag(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards case id and tag id to upstream, returns 204 with no body", func(t *testing.T) {
		var capturedCaseID, capturedTagID string
		client := &mockEntityCaseClient{
			removeCaseTagFn: func(_ context.Context, cID, tID string) ([]byte, error) {
				capturedCaseID = cID
				capturedTagID = tID
				return nil, nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodDelete, "/cases/"+caseID+"/tags/"+tagID, nil))
		r.SetPathValue("id", caseID)
		r.SetPathValue("tagId", tagID)
		w := httptest.NewRecorder()
		h.RemoveCaseTag(w, r)

		assertStatus(t, w, http.StatusNoContent)
		if capturedCaseID != caseID {
			t.Errorf("upstream received caseID %q, want %q", capturedCaseID, caseID)
		}
		if capturedTagID != tagID {
			t.Errorf("upstream received tagID %q, want %q", capturedTagID, tagID)
		}
		if w.Body.Len() != 0 {
			t.Errorf("body = %q, want empty for 204", w.Body.String())
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to remove case tag.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					removeCaseTagFn: func(_ context.Context, _, _ string) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodDelete, "/cases/"+caseID+"/tags/"+tagID, nil))
				r.SetPathValue("id", caseID)
				r.SetPathValue("tagId", tagID)
				w := httptest.NewRecorder()
				h.RemoveCaseTag(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestGetCasePassesThroughTags(t *testing.T) {
	// Item 8 (read): tags are an additive entity-response field with zero BFF
	// handling — GetCase's injectNextStates merge must not drop or alter them.
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	const upstreamBody = `{
		"id":"` + testCaseID + `",
		"state":"open",
		"tags":[{"id":"33333333-3333-3333-3333-333333333333","label":"micro-gw","color":"#FF6600"}]
	}`
	client := &mockEntityCaseClient{
		getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
			return []byte(upstreamBody), nil
		},
	}
	h := NewCaseHandler(client)
	r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID, nil))
	r.SetPathValue("id", testCaseID)
	w := httptest.NewRecorder()
	h.GetCase(w, r)

	assertStatus(t, w, http.StatusOK)

	type tag struct {
		ID    string  `json:"id"`
		Label string  `json:"label"`
		Color *string `json:"color"`
	}
	type resp struct {
		Tags []tag `json:"tags"`
	}
	got := decodeJSON[resp](t, w)

	if len(got.Tags) != 1 || got.Tags[0].Label != "micro-gw" || got.Tags[0].Color == nil || *got.Tags[0].Color != "#FF6600" {
		t.Errorf("tags = %+v, want a single micro-gw/#FF6600 entry", got.Tags)
	}
}

func TestSearchCasesForwardsTagsFilter(t *testing.T) {
	// Item 8: the tags search filter is forwarded through SearchCases verbatim —
	// zero BFF handling.
	var capturedBody []byte
	client := &mockEntityCaseClient{
		searchCasesFn: func(_ context.Context, body []byte) ([]byte, error) {
			capturedBody = body
			return []byte(`{"cases":[],"total":0}`), nil
		},
	}
	h := NewCaseHandler(client)
	const reqBody = `{"filters":{"tags":["micro-gw","ws-policy"]}}`
	r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(reqBody)))
	w := httptest.NewRecorder()
	h.SearchCases(w, r)

	assertStatus(t, w, http.StatusOK)
	if string(capturedBody) != reqBody {
		t.Errorf("upstream received body %s, want %s (must forward verbatim)", capturedBody, reqBody)
	}
}

func TestSearchCasesForwardsSalesRegionFilter(t *testing.T) {
	// The salesRegion field filter is forwarded through SearchCases verbatim,
	// at the top level and inside an anyOf branch: no BFF-side whitelist.
	bodies := map[string]string{
		"top level": `{"filters":{"filters":[{"field":"type","op":"in","values":["engagement"]},{"field":"salesRegion","op":"in","values":["EMEA","APAC"]}]}}`,
		"anyOf":     `{"filters":{"anyOf":[{"filters":[{"field":"salesRegion","op":"in","values":["EMEA"]}]},{"filters":[{"field":"salesRegion","op":"in","values":["APAC"]}]}]}}`,
	}
	for name, reqBody := range bodies {
		t.Run(name, func(t *testing.T) {
			var capturedBody []byte
			client := &mockEntityCaseClient{
				searchCasesFn: func(_ context.Context, body []byte) ([]byte, error) {
					capturedBody = body
					return []byte(`{"cases":[],"total":0}`), nil
				},
			}
			h := NewCaseHandler(client)
			r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(reqBody)))
			w := httptest.NewRecorder()
			h.SearchCases(w, r)

			assertStatus(t, w, http.StatusOK)
			if string(capturedBody) != reqBody {
				t.Errorf("upstream received body %s, want %s (must forward verbatim)", capturedBody, reqBody)
			}
		})
	}
}

func TestPatchCaseBestCaseFixEta(t *testing.T) {
	// bestCaseFixEta is a pure pass-through single-field PATCH variant, same shape as
	// the existing fixEta test. It does not trip the state/workState peek, so
	// patchCaseFn is invoked directly with the raw body and the upstream response
	// passes through unchanged.
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	const reqBody = `{"bestCaseFixEta":"2026-08-01"}`
	const upstream = `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","bestCaseFixEta":"2026-08-01"}}`

	var capturedBody []byte
	client := &mockEntityCaseClient{
		patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
			capturedBody = body
			return []byte(upstream), nil
		},
	}
	h := NewCaseHandler(client)
	r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(reqBody)))
	r.SetPathValue("id", testCaseID)
	w := httptest.NewRecorder()
	h.PatchCase(w, r)

	assertStatus(t, w, http.StatusOK)
	assertContentType(t, w, "application/json")

	if string(capturedBody) != reqBody {
		t.Errorf("upstream received body %s, want %s (must forward verbatim)", capturedBody, reqBody)
	}

	var wrapper struct {
		Case struct {
			BestCaseFixEta string `json:"bestCaseFixEta"`
		} `json:"case"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wrapper); err != nil {
		t.Fatalf("decode response: %v; raw: %s", err, w.Body.String())
	}
	if wrapper.Case.BestCaseFixEta != "2026-08-01" {
		t.Errorf("case.bestCaseFixEta = %q, want %q", wrapper.Case.BestCaseFixEta, "2026-08-01")
	}
}

// addWatchers / removeWatchers are single-field pass-through PATCH variants: the
// entity service applies them against the watch list stored at that moment, so
// this backend must forward them untouched (and never turn them into a whole
// watchList, which would replace the list and drop a concurrent watcher).
func TestPatchCaseWatchDelta_ForwardsVerbatim(t *testing.T) {
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	for name, reqBody := range map[string]string{
		"add":    `{"addWatchers":["22222222-2222-2222-2222-222222222222"]}`,
		"remove": `{"removeWatchers":["22222222-2222-2222-2222-222222222222"]}`,
		"both":   `{"addWatchers":["22222222-2222-2222-2222-222222222222"],"removeWatchers":["33333333-3333-3333-3333-333333333333"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			var capturedBody []byte
			client := &mockEntityCaseClient{
				patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
					capturedBody = body
					return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `"}}`), nil
				},
			}
			h := NewCaseHandler(client)
			r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(reqBody)))
			r.SetPathValue("id", testCaseID)
			w := httptest.NewRecorder()
			h.PatchCase(w, r)

			assertStatus(t, w, http.StatusOK)
			if string(capturedBody) != reqBody {
				t.Errorf("upstream received body %s, want %s (must forward verbatim)", capturedBody, reqBody)
			}
		})
	}
}

func TestPatchCaseMostLikelyFixEta(t *testing.T) {
	// mostLikelyFixEta is a pure pass-through single-field PATCH variant, same
	// shape as the existing fixEta test.
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	const reqBody = `{"mostLikelyFixEta":"2026-08-01"}`
	const upstream = `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","mostLikelyFixEta":"2026-08-01"}}`

	var capturedBody []byte
	client := &mockEntityCaseClient{
		patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
			capturedBody = body
			return []byte(upstream), nil
		},
	}
	h := NewCaseHandler(client)
	r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(reqBody)))
	r.SetPathValue("id", testCaseID)
	w := httptest.NewRecorder()
	h.PatchCase(w, r)

	assertStatus(t, w, http.StatusOK)
	assertContentType(t, w, "application/json")

	if string(capturedBody) != reqBody {
		t.Errorf("upstream received body %s, want %s (must forward verbatim)", capturedBody, reqBody)
	}

	var wrapper struct {
		Case struct {
			MostLikelyFixEta string `json:"mostLikelyFixEta"`
		} `json:"case"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wrapper); err != nil {
		t.Fatalf("decode response: %v; raw: %s", err, w.Body.String())
	}
	if wrapper.Case.MostLikelyFixEta != "2026-08-01" {
		t.Errorf("case.mostLikelyFixEta = %q, want %q", wrapper.Case.MostLikelyFixEta, "2026-08-01")
	}
}

func TestPatchCaseWorstCaseFixEta(t *testing.T) {
	// worstCaseFixEta is a pure pass-through single-field PATCH variant, same
	// shape as the existing fixEta test.
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	const reqBody = `{"worstCaseFixEta":"2026-08-01"}`
	const upstream = `{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","worstCaseFixEta":"2026-08-01"}}`

	var capturedBody []byte
	client := &mockEntityCaseClient{
		patchCaseFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
			capturedBody = body
			return []byte(upstream), nil
		},
	}
	h := NewCaseHandler(client)
	r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(reqBody)))
	r.SetPathValue("id", testCaseID)
	w := httptest.NewRecorder()
	h.PatchCase(w, r)

	assertStatus(t, w, http.StatusOK)
	assertContentType(t, w, "application/json")

	if string(capturedBody) != reqBody {
		t.Errorf("upstream received body %s, want %s (must forward verbatim)", capturedBody, reqBody)
	}

	var wrapper struct {
		Case struct {
			WorstCaseFixEta string `json:"worstCaseFixEta"`
		} `json:"case"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wrapper); err != nil {
		t.Fatalf("decode response: %v; raw: %s", err, w.Body.String())
	}
	if wrapper.Case.WorstCaseFixEta != "2026-08-01" {
		t.Errorf("case.worstCaseFixEta = %q, want %q", wrapper.Case.WorstCaseFixEta, "2026-08-01")
	}
}

func TestPatchCaseFixEtaWorkNote(t *testing.T) {
	const testCaseID = "11111111-1111-1111-1111-111111111111"

	t.Run("single fix-ETA field PATCH records a work note with only that field", func(t *testing.T) {
		var (
			commentCaseID string
			commentBody   []byte
		)
		commentCalled := make(chan struct{})
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				// The response echoes an unrelated, already-set mostLikelyFixEta
				// alongside the field this PATCH actually touched, to prove the
				// note is gated on what was in the request, not on what's
				// merely non-empty in the response.
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","bestCaseFixEta":"2026-10-01","mostLikelyFixEta":"2026-09-15"}}`), nil
			},
			createCaseCommentFn: func(_ context.Context, caseID string, body []byte) ([]byte, error) {
				commentCaseID = caseID
				commentBody = body
				close(commentCalled)
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"bestCaseFixEta":"2026-10-01"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)

		select {
		case <-commentCalled:
		case <-time.After(2 * time.Second):
			t.Fatal("expected CreateCaseComment to be called after a successful fix-ETA PATCH")
		}
		if commentCaseID != testCaseID {
			t.Errorf("comment posted against caseID %q, want %q", commentCaseID, testCaseID)
		}

		var note struct {
			Type    string `json:"type"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(commentBody, &note); err != nil {
			t.Fatalf("decode comment body: %v; raw: %s", err, commentBody)
		}
		if note.Type != "work_note" {
			t.Errorf("comment type = %q, want %q", note.Type, "work_note")
		}
		wantContent := "Fix ETA updated — Best case: 2026-10-01"
		if note.Content != wantContent {
			t.Errorf("comment content = %q, want %q", note.Content, wantContent)
		}
	})

	t.Run("all three fix-ETA fields PATCH mentions all three in order", func(t *testing.T) {
		commentCalled := make(chan struct{})
		var commentBody []byte
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","bestCaseFixEta":"2026-10-01","mostLikelyFixEta":"2026-10-03","worstCaseFixEta":"2026-10-07"}}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				commentBody = body
				close(commentCalled)
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		reqBody := `{"bestCaseFixEta":"2026-10-01","mostLikelyFixEta":"2026-10-03","worstCaseFixEta":"2026-10-07"}`
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(reqBody)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)
		select {
		case <-commentCalled:
		case <-time.After(2 * time.Second):
			t.Fatal("expected CreateCaseComment to be called after a successful fix-ETA PATCH")
		}

		var note struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(commentBody, &note); err != nil {
			t.Fatalf("decode comment body: %v; raw: %s", err, commentBody)
		}
		wantContent := "Fix ETA updated — Best case: 2026-10-01, Most likely: 2026-10-03, Worst case: 2026-10-07"
		if note.Content != wantContent {
			t.Errorf("comment content = %q, want %q", note.Content, wantContent)
		}
	})

	t.Run("fires regardless of addPublicComment on the same request", func(t *testing.T) {
		commentCalled := make(chan struct{})
		var callCount atomic.Int32
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","bestCaseFixEta":"2026-10-01"}}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				if callCount.Add(1) == 1 {
					close(commentCalled)
				}
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		reqBody := `{"bestCaseFixEta":"2026-10-01","addPublicComment":true}`
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(reqBody)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)
		select {
		case <-commentCalled:
		case <-time.After(2 * time.Second):
			t.Fatal("expected the internal fix-ETA work note to be recorded even when addPublicComment is set")
		}
	})

	t.Run("PATCH without any fix-ETA field does not record a work note", func(t *testing.T) {
		var commentCalled atomic.Bool
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","subject":"New subject text"}}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				commentCalled.Store(true)
				return []byte(`{"id":"wn-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"subject":"New subject text"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)
		// Give any (incorrectly-fired) goroutine a moment to run before asserting
		// its absence, mirroring the bounded-wait style used elsewhere in this
		// file for negative fire-and-forget assertions.
		time.Sleep(50 * time.Millisecond)
		if commentCalled.Load() {
			t.Error("expected CreateCaseComment not to be called when no fix-ETA field is present")
		}
	})

	t.Run("fix-ETA PATCH still succeeds when the work-note comment call fails", func(t *testing.T) {
		client := &mockEntityCaseClient{
			patchCaseFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"message":"Case updated successfully","case":{"id":"` + testCaseID + `","updatedOn":"2026-07-23T10:00:00Z","bestCaseFixEta":"2026-10-01"}}`), nil
			},
			createCaseCommentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return nil, errors.New("entity service unavailable")
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/cases/"+testCaseID, strings.NewReader(`{"bestCaseFixEta":"2026-10-01"}`)))
		r.SetPathValue("id", testCaseID)
		w := httptest.NewRecorder()
		h.PatchCase(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
	})
}

func TestGetCasePassesThroughNewFixEtaFields(t *testing.T) {
	// bestCaseFixEta, mostLikelyFixEta, and worstCaseFixEta are additive
	// entity-response fields with zero BFF handling — GetCase's injectNextStates
	// merge must not drop or alter them, matching the existing fixEta coverage.
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	const upstreamBody = `{
		"id":"` + testCaseID + `",
		"state":"open",
		"bestCaseFixEta":"2026-07-28",
		"mostLikelyFixEta":"2026-08-01",
		"worstCaseFixEta":"2026-08-15"
	}`
	client := &mockEntityCaseClient{
		getCaseFn: func(_ context.Context, _ string) ([]byte, error) {
			return []byte(upstreamBody), nil
		},
	}
	h := NewCaseHandler(client)
	r := withUser(httptest.NewRequest(http.MethodGet, "/cases/"+testCaseID, nil))
	r.SetPathValue("id", testCaseID)
	w := httptest.NewRecorder()
	h.GetCase(w, r)

	assertStatus(t, w, http.StatusOK)

	type resp struct {
		BestCaseFixEta   string `json:"bestCaseFixEta"`
		MostLikelyFixEta string `json:"mostLikelyFixEta"`
		WorstCaseFixEta  string `json:"worstCaseFixEta"`
	}
	got := decodeJSON[resp](t, w)

	if got.BestCaseFixEta != "2026-07-28" {
		t.Errorf("bestCaseFixEta = %q, want 2026-07-28", got.BestCaseFixEta)
	}
	if got.MostLikelyFixEta != "2026-08-01" {
		t.Errorf("mostLikelyFixEta = %q, want 2026-08-01", got.MostLikelyFixEta)
	}
	if got.WorstCaseFixEta != "2026-08-15" {
		t.Errorf("worstCaseFixEta = %q, want 2026-08-15", got.WorstCaseFixEta)
	}
}

func TestSearchCasesPassesThroughNewFixEtaFields(t *testing.T) {
	// Item: the 3 new fix-ETA fields flow through SearchCases's response verbatim,
	// same zero-BFF-handling pattern as fixEta/tags on GetCase.
	const upstream = `{"cases":[{"id":"11111111-1111-1111-1111-111111111111","bestCaseFixEta":"2026-07-28","mostLikelyFixEta":"2026-08-01","worstCaseFixEta":"2026-08-15"}],"total":1}`
	client := &mockEntityCaseClient{
		searchCasesFn: func(_ context.Context, _ []byte) ([]byte, error) {
			return []byte(upstream), nil
		},
	}
	h := NewCaseHandler(client)
	r := withUser(httptest.NewRequest(http.MethodPost, "/cases/search", strings.NewReader(`{}`)))
	w := httptest.NewRecorder()
	h.SearchCases(w, r)

	assertStatus(t, w, http.StatusOK)

	type resp struct {
		Cases []struct {
			BestCaseFixEta   string `json:"bestCaseFixEta"`
			MostLikelyFixEta string `json:"mostLikelyFixEta"`
			WorstCaseFixEta  string `json:"worstCaseFixEta"`
		} `json:"cases"`
	}
	got := decodeJSON[resp](t, w)
	if len(got.Cases) != 1 {
		t.Fatalf("cases = %+v, want 1 entry", got.Cases)
	}
	if got.Cases[0].BestCaseFixEta != "2026-07-28" {
		t.Errorf("bestCaseFixEta = %q, want 2026-07-28", got.Cases[0].BestCaseFixEta)
	}
	if got.Cases[0].MostLikelyFixEta != "2026-08-01" {
		t.Errorf("mostLikelyFixEta = %q, want 2026-08-01", got.Cases[0].MostLikelyFixEta)
	}
	if got.Cases[0].WorstCaseFixEta != "2026-08-15" {
		t.Errorf("worstCaseFixEta = %q, want 2026-08-15", got.Cases[0].WorstCaseFixEta)
	}
}

func TestSearchTags(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/tags/search", strings.NewReader(`{"filters":{"searchQuery":"micro"}}`))
		w := httptest.NewRecorder()
		h.SearchTags(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects a malformed JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/tags/search", strings.NewReader(`{"filters":`)))
		w := httptest.NewRecorder()
		h.SearchTags(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	// The BFF is a pass-through here: it must hand the entity service the exact
	// bytes it received. Asserting on the raw body (not a struct decoded through
	// the same json tags) is what actually pins the wire format -- a decode-based
	// check agrees with whichever key the payload happens to carry.
	t.Run("forwards the request body byte-for-byte", func(t *testing.T) {
		const reqBody = `{"filters":{"searchQuery":"micro"},"limit":20}`
		var capturedBody []byte
		client := &mockEntityCaseClient{
			searchTagsFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"tags":[{"id":"22222222-2222-2222-2222-222222222222","label":"micro-gw","color":null}]}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/tags/search", strings.NewReader(reqBody)))
		w := httptest.NewRecorder()
		h.SearchTags(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqBody {
			t.Errorf("upstream received body %s, want %s", capturedBody, reqBody)
		}

		var body struct {
			Tags []struct {
				ID    string  `json:"id"`
				Label string  `json:"label"`
				Color *string `json:"color"`
			} `json:"tags"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v; raw: %s", err, w.Body.String())
		}
		if len(body.Tags) != 1 || body.Tags[0].Label != "micro-gw" {
			t.Errorf("tags = %+v, want a single micro-gw entry", body.Tags)
		}
	})

	t.Run("works with an empty filter object", func(t *testing.T) {
		var capturedBody []byte
		var called bool
		client := &mockEntityCaseClient{
			searchTagsFn: func(_ context.Context, body []byte) ([]byte, error) {
				called = true
				capturedBody = body
				return []byte(`{"tags":[]}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/tags/search", strings.NewReader(`{}`)))
		w := httptest.NewRecorder()
		h.SearchTags(w, r)

		assertStatus(t, w, http.StatusOK)
		if !called {
			t.Fatal("expected entity SearchTags to be called")
		}
		if string(capturedBody) != `{}` {
			t.Errorf("upstream received body %s, want {}", capturedBody)
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to search tags.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					searchTagsFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/tags/search", strings.NewReader(`{"filters":{"searchQuery":"micro"}}`)))
				w := httptest.NewRecorder()
				h.SearchTags(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// TestSearchTagsQuery covers the deprecated GET /tags/search alias. It is kept
// for one release so this service and its callers can be deployed independently
// rather than in lockstep; delete these tests with the handler.
func TestSearchTagsQuery(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodGet, "/tags/search?q=micro&limit=5", nil)
		w := httptest.NewRecorder()
		h.SearchTagsQuery(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	// The whole point of the alias: whichever form a caller uses, exactly one
	// request shape leaves this service. Asserting on the raw outbound bytes
	// (not a struct decoded through the same json tags) is what pins that -- a
	// decode-based check would agree with whichever key the payload carries.
	t.Run("sends the same body as the equivalent POST", func(t *testing.T) {
		const postBody = `{"filters":{"searchQuery":"micro"},"limit":5}`

		var postCaptured []byte
		postClient := &mockEntityCaseClient{
			searchTagsFn: func(_ context.Context, body []byte) ([]byte, error) {
				postCaptured = body
				return []byte(`{"tags":[]}`), nil
			},
		}
		pr := withUser(httptest.NewRequest(http.MethodPost, "/tags/search", strings.NewReader(postBody)))
		pw := httptest.NewRecorder()
		NewCaseHandler(postClient).SearchTags(pw, pr)
		assertStatus(t, pw, http.StatusOK)

		var getCaptured []byte
		getClient := &mockEntityCaseClient{
			searchTagsFn: func(_ context.Context, body []byte) ([]byte, error) {
				getCaptured = body
				return []byte(`{"tags":[]}`), nil
			},
		}
		gr := withUser(httptest.NewRequest(http.MethodGet, "/tags/search?q=micro&limit=5", nil))
		gw := httptest.NewRecorder()
		NewCaseHandler(getClient).SearchTagsQuery(gw, gr)
		assertStatus(t, gw, http.StatusOK)
		assertContentType(t, gw, "application/json")

		if string(postCaptured) != postBody {
			t.Fatalf("POST forwarded %s, want %s", postCaptured, postBody)
		}
		if string(getCaptured) != string(postCaptured) {
			t.Errorf("GET alias forwarded %s, want the POST's %s", getCaptured, postCaptured)
		}
		if gw.Body.String() != pw.Body.String() {
			t.Errorf("GET alias returned %s, want the POST's %s", gw.Body.String(), pw.Body.String())
		}
	})

	t.Run("omitted parameters send the zero body", func(t *testing.T) {
		var captured []byte
		client := &mockEntityCaseClient{
			searchTagsFn: func(_ context.Context, body []byte) ([]byte, error) {
				captured = body
				return []byte(`{"tags":[]}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodGet, "/tags/search", nil))
		w := httptest.NewRecorder()
		h.SearchTagsQuery(w, r)

		assertStatus(t, w, http.StatusOK)
		const want = `{"filters":{"searchQuery":""},"limit":0}`
		if string(captured) != want {
			t.Errorf("upstream received body %s, want %s", captured, want)
		}
	})

	t.Run("rejects a non-numeric limit", func(t *testing.T) {
		var called bool
		client := &mockEntityCaseClient{
			searchTagsFn: func(_ context.Context, _ []byte) ([]byte, error) {
				called = true
				return []byte(`{"tags":[]}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodGet, "/tags/search?q=micro&limit=abc", nil))
		w := httptest.NewRecorder()
		h.SearchTagsQuery(w, r)

		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
		if called {
			t.Error("expected the request to be rejected before the upstream call")
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to search tags.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					searchTagsFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodGet, "/tags/search?q=micro", nil))
				w := httptest.NewRecorder()
				h.SearchTagsQuery(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestAggregateCases(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/aggregate", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.AggregateCases(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/aggregate", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.AggregateCases(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/aggregate", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.AggregateCases(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 200 with response", func(t *testing.T) {
		const reqPayload = `{"filters":{},"groupBy":"state","maxGroups":12}`
		var capturedBody []byte
		client := &mockEntityCaseClient{
			aggregateCasesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"groups":[{"key":"open","label":"Open","count":3}],"othersCount":1,"totalRecords":4}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/aggregate", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.AggregateCases(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["totalRecords"] != float64(4) {
			t.Errorf("totalRecords = %v, want 4", resp["totalRecords"])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to aggregate cases.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					aggregateCasesFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/aggregate", strings.NewReader(`{}`)))
				w := httptest.NewRecorder()
				h.AggregateCases(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestVolumeTrend(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/volume-trend", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.VolumeTrend(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/volume-trend", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.VolumeTrend(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/volume-trend", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.VolumeTrend(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 200 with response", func(t *testing.T) {
		const reqPayload = `{"filters":{},"days":30}`
		var capturedBody []byte
		client := &mockEntityCaseClient{
			volumeTrendFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"days":30,"series":[{"label":"Opened","points":[{"date":"2026-10-13","count":3}]},{"label":"Closed","points":[{"date":"2026-10-13","count":1}]}]}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/volume-trend", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.VolumeTrend(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["days"] != float64(30) {
			t.Errorf("days = %v, want 30", resp["days"])
		}
	})

	// An entity service older than the fixed window ignores startDate /
	// endDate / bucket and answers its trailing 30 days: refused, so a line
	// widget does not show those as its window.
	t.Run("a fixed window answered without its echo is a 502", func(t *testing.T) {
		client := &mockEntityCaseClient{
			volumeTrendFn: func(_ context.Context, _ []byte) ([]byte, error) {
				return []byte(`{"days":30,"series":[]}`), nil
			},
		}
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/volume-trend",
			strings.NewReader(`{"filters":{},"startDate":"2025-12-01","endDate":"2025-12-31","bucket":"week"}`)))
		w := httptest.NewRecorder()
		NewCaseHandler(client).VolumeTrend(w, r)
		assertStatus(t, w, http.StatusBadGateway)
		assertErrorMessage(t, w, "Failed to load case volume trend.")
	})

	t.Run("a fixed window answered with its echo is passed through", func(t *testing.T) {
		const answer = `{"days":31,"startDate":"2025-12-01","endDate":"2025-12-31","bucket":"week","series":[]}`
		client := &mockEntityCaseClient{
			volumeTrendFn: func(_ context.Context, _ []byte) ([]byte, error) { return []byte(answer), nil },
		}
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/volume-trend",
			strings.NewReader(`{"filters":{},"startDate":"2025-12-01","endDate":"2025-12-31","bucket":"week"}`)))
		w := httptest.NewRecorder()
		NewCaseHandler(client).VolumeTrend(w, r)
		assertStatus(t, w, http.StatusOK)
		if w.Body.String() != answer {
			t.Errorf("body = %s, want the answer as it is", w.Body.String())
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to load case volume trend.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					volumeTrendFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/volume-trend", strings.NewReader(`{}`)))
				w := httptest.NewRecorder()
				h.VolumeTrend(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestSearchFeedback(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/feedback/search", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.SearchFeedback(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/feedback/search", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.SearchFeedback(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/feedback/search", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.SearchFeedback(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 200", func(t *testing.T) {
		reqPayload := `{"filters":{"accountIds":["acc-1"],"dateFrom":"2026-01-01","dateTo":"2026-02-01"},"page":1,"pageSize":20}`
		var capturedBody []byte
		client := &mockEntityCaseClient{
			searchFeedbackFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"results":[{"instanceId":"fb-1","caseId":"case-1","rating":5,"ratingLabel":"Satisfied","comment":null,"submittedAt":"2026-01-15T00:00:00Z"}],"totalRecords":1}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/feedback/search", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.SearchFeedback(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["totalRecords"] != float64(1) {
			t.Errorf("totalRecords = %v, want 1", resp["totalRecords"])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to search case feedback.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					searchFeedbackFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/feedback/search", strings.NewReader(`{}`)))
				w := httptest.NewRecorder()
				h.SearchFeedback(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestAggregateFeedback(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := httptest.NewRequest(http.MethodPost, "/cases/feedback/aggregate", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.AggregateFeedback(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/feedback/aggregate", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.AggregateFeedback(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewCaseHandler(&mockEntityCaseClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/feedback/aggregate", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.AggregateFeedback(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 200", func(t *testing.T) {
		reqPayload := `{"filters":{"accountIds":["acc-1"]},"bucket":"week"}`
		var capturedBody []byte
		client := &mockEntityCaseClient{
			aggregateFeedbackFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"buckets":[{"bucketStart":"2026-01-05","avgRating":4.2,"count":3}],"totalRecords":3}`), nil
			},
		}
		h := NewCaseHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/feedback/aggregate", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.AggregateFeedback(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["totalRecords"] != float64(3) {
			t.Errorf("totalRecords = %v, want 3", resp["totalRecords"])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to aggregate case feedback.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityCaseClient{
					aggregateFeedbackFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewCaseHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/cases/feedback/aggregate", strings.NewReader(`{}`)))
				w := httptest.NewRecorder()
				h.AggregateFeedback(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// TestCaseHandler_CreateCaseEscalation_NotifiedButNotTeamLeadCannotDeescalate:
// being on the escalation's notification list (Americas TL, account owner,
// CSM, ...) is no longer enough -- only the case's ABT team leads may
// de-escalate.
func TestCaseHandler_CreateCaseEscalation_NotifiedButNotTeamLeadCannotDeescalate(t *testing.T) {
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	client := &mockEntityCaseClient{
		searchCaseEscalationsFn: func(_ context.Context, _ string) ([]byte, error) {
			return []byte(`{"escalations":[{"id":"e-0"}],"total":1,"currentNotifiedUsers":[{"id":"u-1","email":"agent@example.com"}],"teamLeads":[{"id":"u-2","email":"lead@example.com"}]}`), nil
		},
		getUserMeFn: func(_ context.Context) ([]byte, error) {
			return []byte(`{"id":"u-1","email":"agent@example.com"}`), nil
		},
		createCaseEscalationFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
			t.Fatal("upstream CreateCaseEscalation should not be called for a notified non-lead")
			return nil, nil
		},
	}
	h := NewCaseHandler(client).WithAccessGuard(viewerAccessGuard)
	r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+testCaseID+"/escalations", strings.NewReader(`{"action":"DEESCALATE"}`)))
	r.SetPathValue("id", testCaseID)
	w := httptest.NewRecorder()
	h.CreateCaseEscalation(w, r)
	assertStatus(t, w, http.StatusForbidden)
}

// TestCreateCase_AnnouncementNeedsAnnouncementCreator pins the body-level half of
// the announcement-creator gate. POST /cases is the one generic create route and
// it creates an announcement (the dry-run case and every per-project case of a
// publish) as readily as a support case, so a route permission alone could not
// stop a CS engineer without the role from sending customers an announcement.
func TestCreateCase_AnnouncementNeedsAnnouncementCreator(t *testing.T) {
	const announcement = `{"type":"announcement","projectId":"proj-1","subject":"Planned maintenance","description":"d"}`
	const supportCase = `{"type":"case","projectId":"proj-1","subject":"Login failure","description":"d","severity":"high","issueType":"error"}`

	create := func(t *testing.T, guarded bool, roles []string, body string) (status int, upstreamCalled bool) {
		t.Helper()
		client := &mockEntityCaseClient{
			createCaseFn: func(context.Context, []byte) ([]byte, error) {
				upstreamCalled = true
				return []byte(`{"id":"case-1"}`), nil
			},
		}
		h := NewCaseHandler(client)
		if guarded {
			h = h.WithAccessGuard(NewAccessGuard(testAccessConfig()))
		}
		r := httptest.NewRequest(http.MethodPost, "/cases", strings.NewReader(body))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "staff@example.com", UserID: "u1", Roles: roles}))
		w := httptest.NewRecorder()
		h.CreateCase(w, r)
		return w.Code, upstreamCalled
	}

	t.Run("an announcement is refused for a CS engineer without the role, and never reaches the upstream", func(t *testing.T) {
		status, called := create(t, true, []string{"test-cs-engineer"}, announcement)
		if status != http.StatusForbidden || called {
			t.Errorf("status = %d upstreamCalled = %v, want 403 and no upstream call", status, called)
		}
	})

	t.Run("an announcement is allowed for a CS engineer who also holds the role", func(t *testing.T) {
		status, called := create(t, true, []string{"test-cs-engineer", "test-announcement-creator"}, announcement)
		if status != http.StatusCreated || !called {
			t.Errorf("status = %d upstreamCalled = %v, want 201 and an upstream call", status, called)
		}
	})

	t.Run("an announcement is allowed for admin", func(t *testing.T) {
		if status, _ := create(t, true, []string{"test-admin"}, announcement); status != http.StatusCreated {
			t.Errorf("status = %d, want 201", status)
		}
	})

	t.Run("an announcement is refused when no guard is wired: it fails closed", func(t *testing.T) {
		status, called := create(t, false, []string{"test-cs-engineer", "test-announcement-creator"}, announcement)
		if status != http.StatusForbidden || called {
			t.Errorf("status = %d upstreamCalled = %v, want 403 and no upstream call", status, called)
		}
	})

	t.Run("every other case type is unaffected for a CS engineer without the role", func(t *testing.T) {
		for _, typ := range []string{"case", "engagement", "service_request", "security_report_analysis", "default_case"} {
			body := strings.Replace(supportCase, `"type":"case"`, `"type":"`+typ+`"`, 1)
			if status, _ := create(t, true, []string{"test-cs-engineer"}, body); status != http.StatusCreated {
				t.Errorf("type %q: status = %d, want 201", typ, status)
			}
		}
	})

	t.Run("a body with no type, or a non-string type, is left to the upstream", func(t *testing.T) {
		for _, body := range []string{`{"subject":"x"}`, `{"type":null,"subject":"x"}`, `{"type":7,"subject":"x"}`, `{"type":["announcement"],"subject":"x"}`} {
			if status, called := create(t, true, []string{"test-cs-engineer"}, body); status != http.StatusCreated || !called {
				t.Errorf("body %s: status = %d upstreamCalled = %v, want 201 and an upstream call", body, status, called)
			}
		}
	})

	// entity-service decodes with encoding/json, which matches a key to a field
	// without regard to case and reads a repeated field as the last spelling
	// reached, so a guard that looked up one exact "type" would be walked around.
	t.Run("every spelling of the key and value is judged", func(t *testing.T) {
		bodies := map[string]string{
			"upper-case key":               `{"TYPE":"announcement","subject":"x"}`,
			"mixed-case key":               `{"Type":"announcement","subject":"x"}`,
			"capitalised value":            `{"type":"Announcement","subject":"x"}`,
			"padded value":                 `{"type":" announcement ","subject":"x"}`,
			"escaped key":                  `{"type":"announcement","subject":"x"}`,
			"escaped value":                `{"type":"announcement","subject":"x"}`,
			"repeated, announcement last":  `{"type":"case","type":"announcement","subject":"x"}`,
			"repeated, announcement first": `{"type":"announcement","type":"case","subject":"x"}`,
			"repeated across spellings":    `{"type":"announcement","TYPE":"case","subject":"x"}`,
		}
		for name, body := range bodies {
			t.Run(name, func(t *testing.T) {
				status, called := create(t, true, []string{"test-cs-engineer"}, body)
				if status != http.StatusForbidden || called {
					t.Errorf("status = %d upstreamCalled = %v, want 403 and no upstream call", status, called)
				}
			})
		}
	})
}

func TestCaseCreateTargetsAnnouncement(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"type":"announcement"}`, true},
		{`{"type":"ANNOUNCEMENT"}`, true},
		{`{"type":"case"}`, false},
		{`{"type":"announcements"}`, false},
		{`{"subject":"announcement"}`, false},
		{`{"type":{"x":"announcement"}}`, false},
		{`[{"type":"announcement"}]`, false},
		{`not json`, false},
		{``, false},
	} {
		if got := caseCreateTargetsAnnouncement([]byte(tc.body)); got != tc.want {
			t.Errorf("caseCreateTargetsAnnouncement(%q) = %v, want %v", tc.body, got, tc.want)
		}
	}
}

func TestCreateCallRequest_StartsPendingOnCustomer(t *testing.T) {
	const caseID = "11111111-1111-1111-1111-111111111111"

	var captured []byte
	client := &mockEntityCaseClient{
		createCallRequestFn: func(_ context.Context, body []byte) ([]byte, error) {
			captured = body
			return []byte(`{"message":"created","callRequest":{"id":"cr-1","state":{"id":"pending_on_customer","label":"Pending on Customer"}}}`), nil
		},
	}
	h := NewCaseHandler(client)
	r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/call-requests", strings.NewReader(
		`{"reason":"walkthrough","utcTimes":["2026-12-31T10:00:00Z"],"durationInMinutes":30,"state":"pending_on_wso2"}`,
	)))
	r.SetPathValue("id", caseID)
	w := httptest.NewRecorder()
	h.CreateCallRequest(w, r)

	assertStatus(t, w, http.StatusCreated)
	var sent map[string]any
	if err := json.Unmarshal(captured, &sent); err != nil {
		t.Fatalf("upstream body: %v", err)
	}
	if sent["caseId"] != caseID {
		t.Errorf("caseId = %v, want %s", sent["caseId"], caseID)
	}
	if sent["state"] != "pending_on_customer" {
		t.Errorf("state = %v, want pending_on_customer (client-supplied state must not win)", sent["state"])
	}
}

// The deleted-only list is passed on only when an admin asks for it; for anyone
// else the flag is dropped, and the browser's own spelling never reaches
// entity-service as sent.
func TestSearchCaseAttachments_DeletedOnlyHonouredOnlyForAdmin(t *testing.T) {
	const testCaseID = "11111111-1111-1111-1111-111111111111"
	cases := []struct {
		name    string
		roles   []string
		payload string
		want    bool
	}{
		{"admin asks and gets it", []string{"test-admin"}, `{"referenceId":"` + testCaseID + `","deletedOnly":true}`, true},
		{"admin's other spelling is normalised", []string{"test-admin"}, `{"referenceId":"` + testCaseID + `","DELETEDONLY":true}`, true},
		{"admin who does not ask gets the ordinary list", []string{"test-admin"}, `{"referenceId":"` + testCaseID + `"}`, false},
		{"admin who asks for false gets the ordinary list", []string{"test-admin"}, `{"referenceId":"` + testCaseID + `","deletedOnly":false}`, false},
		{"cs engineer's request is dropped", []string{"test-cs-engineer"}, `{"referenceId":"` + testCaseID + `","deletedOnly":true}`, false},
		{"a forged spelling is dropped", []string{"test-cs-engineer"}, `{"referenceId":"` + testCaseID + `","DeletedOnly":true}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sent map[string]any
			client := &mockEntityCaseClient{
				searchCaseAttachmentsFn: func(_ context.Context, body []byte) ([]byte, error) {
					if err := json.Unmarshal(body, &sent); err != nil {
						t.Fatalf("body is not JSON: %v", err)
					}
					return []byte(`{}`), nil
				},
			}
			h := NewCaseHandler(client).WithAccessGuard(NewAccessGuard(testAccessConfig()))
			user := *testUser
			user.Roles = tc.roles
			r := httptest.NewRequest(http.MethodPost, "/attachments/search", strings.NewReader(tc.payload))
			r = r.WithContext(middleware.WithUserInfo(r.Context(), &user))
			w := httptest.NewRecorder()
			h.SearchCaseAttachments(w, r)
			assertStatus(t, w, http.StatusOK)
			got, present := sent["deletedOnly"]
			if tc.want && got != true {
				t.Fatalf("deletedOnly = %v, want true", got)
			}
			if !tc.want && present {
				t.Fatalf("deletedOnly = %v, want it absent", got)
			}
			if len(sent) != map[bool]int{true: 2, false: 1}[tc.want] {
				t.Fatalf("unexpected keys sent: %v", sent)
			}
		})
	}
}
