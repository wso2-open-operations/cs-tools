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
	"strings"
	"testing"
)

func TestSearchITServices(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewITServiceHandler(&mockEntityITServiceClient{})
		r := httptest.NewRequest(http.MethodPost, "/services/search", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.SearchITServices(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewITServiceHandler(&mockEntityITServiceClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/services/search", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.SearchITServices(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewITServiceHandler(&mockEntityITServiceClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/services/search", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.SearchITServices(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 200 with response", func(t *testing.T) {
		const reqPayload = `{"pagination":{"limit":10,"offset":0}}`
		var capturedBody []byte
		client := &mockEntityITServiceClient{
			searchITServicesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"services":[{"id":"11111111-1111-1111-1111-111111111111","name":"Email"}],"total":1,"limit":10,"offset":0}`), nil
			},
		}
		h := NewITServiceHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/services/search", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.SearchITServices(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
	})

	t.Run("forwards the ids filter to upstream intact", func(t *testing.T) {
		const reqPayload = `{"filters":{"ids":["00000000-0000-0000-0000-00000000000a"],"searchQuery":"Acme Service"},"pagination":{"limit":20,"offset":0}}`
		var capturedBody []byte
		client := &mockEntityITServiceClient{
			searchITServicesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"services":[],"total":0,"limit":20,"offset":0}`), nil
			},
		}
		h := NewITServiceHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/services/search", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.SearchITServices(w, r)

		assertStatus(t, w, http.StatusOK)
		var got struct {
			Filters struct {
				IDs         []string `json:"ids"`
				SearchQuery string   `json:"searchQuery"`
			} `json:"filters"`
		}
		if err := json.Unmarshal(capturedBody, &got); err != nil {
			t.Fatalf("upstream body is not valid JSON: %v", err)
		}
		if len(got.Filters.IDs) != 1 || got.Filters.IDs[0] != "00000000-0000-0000-0000-00000000000a" {
			t.Errorf("upstream filters.ids = %v, want the single forwarded id", got.Filters.IDs)
		}
		if got.Filters.SearchQuery != "Acme Service" {
			t.Errorf("upstream filters.searchQuery = %q, want %q", got.Filters.SearchQuery, "Acme Service")
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to search IT services.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityITServiceClient{
					searchITServicesFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewITServiceHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/services/search", strings.NewReader(`{}`)))
				w := httptest.NewRecorder()
				h.SearchITServices(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}
