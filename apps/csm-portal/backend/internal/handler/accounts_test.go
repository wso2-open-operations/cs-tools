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
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/viewer"
)

func TestGetAccount(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := httptest.NewRequest(http.MethodGet, "/accounts/acc-1", nil)
		r.SetPathValue("id", "acc-1")
		w := httptest.NewRecorder()
		h.GetAccount(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty account ID", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodGet, "/accounts/", nil))
		w := httptest.NewRecorder()
		h.GetAccount(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID account ID", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodGet, "/accounts/acc-42", nil))
		r.SetPathValue("id", "acc-42")
		w := httptest.NewRecorder()
		h.GetAccount(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("passes ID to upstream and returns 200 with response", func(t *testing.T) {
		const accountID = "11111111-1111-1111-1111-111111111111"
		var capturedID string
		client := &mockEntityAccountClient{
			getAccountFn: func(_ context.Context, id string) ([]byte, error) {
				capturedID = id
				return []byte(`{"id":"` + accountID + `","name":"WSO2"}`), nil
			},
		}
		h := NewAccountHandler(client)
		r := withUser(httptest.NewRequest(http.MethodGet, "/accounts/"+accountID, nil))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.GetAccount(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if capturedID != accountID {
			t.Errorf("upstream received id %q, want %q", capturedID, accountID)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["id"] != accountID {
			t.Errorf("response id = %v, want %s", resp["id"], accountID)
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		const accountID = "11111111-1111-1111-1111-111111111111"
		for _, tc := range upstreamErrorsGeneric("Failed to retrieve account.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityAccountClient{
					getAccountFn: func(_ context.Context, _ string) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewAccountHandler(client)
				r := withUser(httptest.NewRequest(http.MethodGet, "/accounts/"+accountID, nil))
				r.SetPathValue("id", accountID)
				w := httptest.NewRecorder()
				h.GetAccount(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestSearchAccounts(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := httptest.NewRequest(http.MethodPost, "/accounts/search", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.SearchAccounts(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/search", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.SearchAccounts(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/search", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.SearchAccounts(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 200 with response", func(t *testing.T) {
		const reqPayload = `{"name":"WSO2","limit":10}`
		var capturedBody []byte
		client := &mockEntityAccountClient{
			searchAccountsFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"accounts":[{"id":"acc-1","name":"WSO2"}],"total":1}`), nil
			},
		}
		h := NewAccountHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/search", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.SearchAccounts(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["total"] != float64(1) {
			t.Errorf("total = %v, want 1", resp["total"])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to search accounts.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityAccountClient{
					searchAccountsFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewAccountHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/search", strings.NewReader(`{}`)))
				w := httptest.NewRecorder()
				h.SearchAccounts(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestSearchAccountContacts(t *testing.T) {
	const accountID = "11111111-1111-1111-1111-111111111111"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := httptest.NewRequest(http.MethodPost, "/accounts/"+accountID+"/contacts/search", strings.NewReader(`{}`))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.SearchAccountContacts(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty account ID", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/accounts//contacts/search", strings.NewReader(`{}`)))
		w := httptest.NewRecorder()
		h.SearchAccountContacts(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID account ID", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/acc-42/contacts/search", strings.NewReader(`{}`)))
		r.SetPathValue("id", "acc-42")
		w := httptest.NewRecorder()
		h.SearchAccountContacts(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/"+accountID+"/contacts/search", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.SearchAccountContacts(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/"+accountID+"/contacts/search", strings.NewReader(`not-json`)))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.SearchAccountContacts(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body verbatim and returns upstream response", func(t *testing.T) {
		var capturedAccountID string
		var capturedBody []byte
		reqBody := `{"filters":{"searchQuery":"jane"},"pagination":{"limit":20,"offset":0}}`
		client := &mockEntityAccountClient{
			searchAccountContactsFn: func(_ context.Context, id string, body []byte) ([]byte, error) {
				capturedAccountID = id
				capturedBody = body
				return []byte(`{"contacts":[{"name":"Jane Doe","isPrimary":true}],"total":1,"limit":20,"offset":0}`), nil
			},
		}
		h := NewAccountHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/"+accountID+"/contacts/search", strings.NewReader(reqBody)))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.SearchAccountContacts(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")

		if capturedAccountID != accountID {
			t.Errorf("accountID = %q, want %q", capturedAccountID, accountID)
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
		for _, tc := range upstreamErrorsGeneric("Failed to search account contacts.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityAccountClient{
					searchAccountContactsFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewAccountHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/accounts/"+accountID+"/contacts/search", strings.NewReader(`{}`)))
				r.SetPathValue("id", accountID)
				w := httptest.NewRecorder()
				h.SearchAccountContacts(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestUpdateAccountTeams(t *testing.T) {
	const accountID = "11111111-1111-1111-1111-111111111111"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := httptest.NewRequest(http.MethodPatch, "/accounts/"+accountID, strings.NewReader(`{"creTeamId":null}`))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.UpdateAccountTeams(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty account ID", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPatch, "/accounts/", strings.NewReader(`{"creTeamId":null}`)))
		w := httptest.NewRecorder()
		h.UpdateAccountTeams(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID account ID", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPatch, "/accounts/acc-42", strings.NewReader(`{"creTeamId":null}`)))
		r.SetPathValue("id", "acc-42")
		w := httptest.NewRecorder()
		h.UpdateAccountTeams(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPatch, "/accounts/"+accountID, strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.UpdateAccountTeams(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPatch, "/accounts/"+accountID, strings.NewReader(`not-json`)))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.UpdateAccountTeams(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body verbatim and returns upstream response", func(t *testing.T) {
		var capturedID string
		var capturedBody []byte
		reqBody := `{"creTeamId":"22222222-2222-2222-2222-222222222222","sreTeamId":null}`
		client := &mockEntityAccountClient{
			updateAccountTeamsFn: func(_ context.Context, id string, body []byte) ([]byte, error) {
				capturedID = id
				capturedBody = body
				return []byte(`{"id":"` + accountID + `","creTeamId":"22222222-2222-2222-2222-222222222222","sreTeamId":null}`), nil
			},
		}
		h := NewAccountHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPatch, "/accounts/"+accountID, strings.NewReader(reqBody)))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.UpdateAccountTeams(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")

		if capturedID != accountID {
			t.Errorf("accountID = %q, want %q", capturedID, accountID)
		}
		if string(capturedBody) != reqBody {
			t.Errorf("upstream body = %q, want verbatim %q", string(capturedBody), reqBody)
		}

		resp := decodeJSON[map[string]any](t, w)
		if resp["id"] != accountID {
			t.Errorf("response id = %v, want %s", resp["id"], accountID)
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to update account teams.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityAccountClient{
					updateAccountTeamsFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewAccountHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPatch, "/accounts/"+accountID, strings.NewReader(`{"creTeamId":null}`)))
				r.SetPathValue("id", accountID)
				w := httptest.NewRecorder()
				h.UpdateAccountTeams(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

type mockViewerAccountClient struct {
	getEscalationsByAccountFn func(ctx context.Context, accountNumber string, offset, limit int) ([]viewer.EscalationDetail, error)
}

func (m *mockViewerAccountClient) GetEscalationsByAccount(ctx context.Context, accountNumber string, offset, limit int) ([]viewer.EscalationDetail, error) {
	return m.getEscalationsByAccountFn(ctx, accountNumber, offset, limit)
}

func TestGetAccountEscalations_Success(t *testing.T) {
	var gotAccountID string
	var gotOffset, gotLimit int
	client := &mockViewerAccountClient{
		getEscalationsByAccountFn: func(_ context.Context, accountID string, offset, limit int) ([]viewer.EscalationDetail, error) {
			gotAccountID, gotOffset, gotLimit = accountID, offset, limit
			return []viewer.EscalationDetail{{ID: "esc-1", Severity: "3", State: "Escalated", EscalatedOn: "2026-01-01"}}, nil
		},
	}
	h := NewViewerAccountHandler(client, viewerAccessGuard)
	r := withUser(httptest.NewRequest(http.MethodGet, "/accounts/ACC1/escalations?offset=5&limit=20", nil))
	r.SetPathValue("accountId", "ACC1")
	w := httptest.NewRecorder()
	h.GetAccountEscalations(w, r)

	assertStatus(t, w, http.StatusOK)
	if gotAccountID != "ACC1" || gotOffset != 5 || gotLimit != 20 {
		t.Errorf("client called with accountID=%q offset=%d limit=%d", gotAccountID, gotOffset, gotLimit)
	}
	got := decodeJSON[[]viewer.EscalationDetail](t, w)
	if len(got) != 1 || got[0].ID != "esc-1" {
		t.Errorf("response = %+v, want the single esc-1 row", got)
	}
}

func TestGetAccountEscalations_UnknownAccountIs404(t *testing.T) {
	client := &mockViewerAccountClient{
		getEscalationsByAccountFn: func(_ context.Context, _ string, _, _ int) ([]viewer.EscalationDetail, error) {
			return nil, viewer.ErrAccountNotFound
		},
	}
	h := NewViewerAccountHandler(client, viewerAccessGuard)
	r := withUser(httptest.NewRequest(http.MethodGet, "/accounts/ACC1/escalations?offset=0&limit=10", nil))
	r.SetPathValue("accountId", "ACC1")
	w := httptest.NewRecorder()
	h.GetAccountEscalations(w, r)
	assertStatus(t, w, http.StatusNotFound)
}

func TestParsePaginationParams(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantOK     bool
		wantOffset int
		wantLimit  int
	}{
		{"valid", "offset=5&limit=20", true, 5, 20},
		{"missing offset", "limit=20", false, 0, 0},
		{"negative offset", "offset=-1&limit=20", false, 0, 0},
		{"non-numeric offset", "offset=abc&limit=20", false, 0, 0},
		{"missing limit", "offset=0", false, 0, 0},
		{"zero limit", "offset=0&limit=0", false, 0, 0},
		{"limit at the maximum", "offset=0&limit=100", true, 0, 100},
		{"limit over the maximum", "offset=0&limit=101", false, 0, 0},
		{"limit far over the maximum", "offset=0&limit=10000000", false, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/x?"+tc.query, nil)
			w := httptest.NewRecorder()
			offset, limit, ok := parsePaginationParams(w, r)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !tc.wantOK {
				assertStatus(t, w, http.StatusBadRequest)
				return
			}
			if offset != tc.wantOffset || limit != tc.wantLimit {
				t.Errorf("offset/limit = %d/%d, want %d/%d", offset, limit, tc.wantOffset, tc.wantLimit)
			}
		})
	}
}

func TestPutAIToolUsage(t *testing.T) {
	const accountID = "11111111-1111-1111-1111-111111111111"
	newReq := func(body string) *http.Request {
		r := withUser(httptest.NewRequest(http.MethodPut, "/accounts/"+accountID+"/ai-tool-usage", strings.NewReader(body)))
		r.SetPathValue("id", accountID)
		return r
	}

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := httptest.NewRequest(http.MethodPut, "/accounts/"+accountID+"/ai-tool-usage", strings.NewReader(`{"enabled":false}`))
		r.SetPathValue("id", accountID)
		w := httptest.NewRecorder()
		h.PutAIToolUsage(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
	})

	t.Run("rejects non-UUID account ID", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{})
		r := withUser(httptest.NewRequest(http.MethodPut, "/accounts/acc-42/ai-tool-usage", strings.NewReader(`{"enabled":false}`)))
		r.SetPathValue("id", "acc-42")
		w := httptest.NewRecorder()
		h.PutAIToolUsage(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
	})

	for name, body := range map[string]string{"invalid JSON": `nope`, "missing enabled": `{}`, "null enabled": `{"enabled":null}`, "string enabled": `{"enabled":"yes"}`} {
		t.Run("rejects "+name, func(t *testing.T) {
			called := false
			h := NewAccountHandler(&mockEntityAccountClient{setAIToolUsageFn: func(context.Context, string, bool) ([]byte, error) {
				called = true
				return nil, nil
			}})
			w := httptest.NewRecorder()
			h.PutAIToolUsage(w, newReq(body))
			assertStatus(t, w, http.StatusBadRequest)
			if called {
				t.Fatal("entity-service was called for a bad body")
			}
		})
	}

	t.Run("forwards only enabled and returns the upstream response", func(t *testing.T) {
		var gotID string
		var gotEnabled bool
		h := NewAccountHandler(&mockEntityAccountClient{setAIToolUsageFn: func(_ context.Context, id string, enabled bool) ([]byte, error) {
			gotID, gotEnabled = id, enabled
			return []byte(`{"aiToolUsageEnabled":false}`), nil
		}})
		w := httptest.NewRecorder()
		h.PutAIToolUsage(w, newReq(`{"enabled":false,"name":"ignored"}`))
		assertStatus(t, w, http.StatusOK)
		if gotID != accountID || gotEnabled {
			t.Fatalf("forwarded id=%q enabled=%v, want %q and false", gotID, gotEnabled, accountID)
		}
		if got := w.Body.String(); !strings.Contains(got, `"aiToolUsageEnabled":false`) {
			t.Fatalf("body = %s", got)
		}
	})

	t.Run("maps an upstream failure", func(t *testing.T) {
		h := NewAccountHandler(&mockEntityAccountClient{setAIToolUsageFn: func(context.Context, string, bool) ([]byte, error) {
			return nil, errors.New("boom")
		}})
		w := httptest.NewRecorder()
		h.PutAIToolUsage(w, newReq(`{"enabled":true}`))
		if w.Code < 400 {
			t.Fatalf("status = %d, want an error", w.Code)
		}
	})
}
