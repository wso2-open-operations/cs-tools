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
)

func TestSearchOutages(t *testing.T) {
	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewOutageHandler(&mockEntityOutageClient{})
		r := httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1)))
		w := httptest.NewRecorder()
		h.SearchOutages(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewOutageHandler(&mockEntityOutageClient{})
		r := httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(`not-json`))
		w := httptest.NewRecorder()
		h.SearchOutages(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards an empty body as {}", func(t *testing.T) {
		client := &mockEntityOutageClient{
			searchOutagesFn: func(_ context.Context, body []byte) ([]byte, error) {
				if string(body) != "{}" {
					t.Errorf("upstream body = %q, want {}", body)
				}
				return []byte(`{"outages":[],"total":0}`), nil
			},
		}
		h := NewOutageHandler(client)
		r := httptest.NewRequest(http.MethodPost, "/outages/search", nil)
		w := httptest.NewRecorder()
		h.SearchOutages(w, r)
		assertStatus(t, w, http.StatusOK)
	})

	t.Run("forwards body to upstream and returns 200 with response", func(t *testing.T) {
		const reqPayload = `{"filters":{"types":["outage"],"publishedOnly":true},"pagination":{"limit":10}}`
		var capturedBody []byte
		client := &mockEntityOutageClient{
			searchOutagesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"outages":[{"id":"22222222-2222-2222-2222-222222222222","number":"OUT0000001"}],"total":1}`), nil
			},
		}
		h := NewOutageHandler(client)
		r := httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(reqPayload))
		w := httptest.NewRecorder()
		h.SearchOutages(w, r)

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
		for _, tc := range upstreamErrors("Failed to search outages.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityOutageClient{
					searchOutagesFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewOutageHandler(client)
				r := httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(`{}`))
				w := httptest.NewRecorder()
				h.SearchOutages(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestGetOutage(t *testing.T) {
	t.Run("rejects empty outage ID", func(t *testing.T) {
		h := NewOutageHandler(&mockEntityOutageClient{})
		r := httptest.NewRequest(http.MethodGet, "/outages/", nil)
		w := httptest.NewRecorder()
		h.GetOutage(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID outage ID", func(t *testing.T) {
		h := NewOutageHandler(&mockEntityOutageClient{})
		r := httptest.NewRequest(http.MethodGet, "/outages/out-42", nil)
		r.SetPathValue("id", "out-42")
		w := httptest.NewRecorder()
		h.GetOutage(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("passes ID to upstream and returns 200 with response", func(t *testing.T) {
		const outageID = "11111111-1111-1111-1111-111111111111"
		var capturedID string
		client := &mockEntityOutageClient{
			getOutageFn: func(_ context.Context, id string) ([]byte, error) {
				capturedID = id
				return []byte(`{"id":"` + outageID + `","number":"OUT0000001"}`), nil
			},
		}
		h := NewOutageHandler(client)
		r := httptest.NewRequest(http.MethodGet, "/outages/"+outageID, nil)
		r.SetPathValue("id", outageID)
		w := httptest.NewRecorder()
		h.GetOutage(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if capturedID != outageID {
			t.Errorf("upstream received id %q, want %q", capturedID, outageID)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["id"] != outageID {
			t.Errorf("response id = %v, want %s", resp["id"], outageID)
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		const outageID = "11111111-1111-1111-1111-111111111111"
		for _, tc := range upstreamErrors("Failed to retrieve outage.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityOutageClient{
					getOutageFn: func(_ context.Context, _ string) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewOutageHandler(client)
				r := httptest.NewRequest(http.MethodGet, "/outages/"+outageID, nil)
				r.SetPathValue("id", outageID)
				w := httptest.NewRecorder()
				h.GetOutage(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}
