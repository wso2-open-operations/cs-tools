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
	"sync/atomic"
	"testing"

	"github.com/wso2-open-operations/cs-tools/operations/csm-integration-service/internal/apierror"
)

const (
	testOutageID   = "11111111-1111-1111-1111-111111111111"
	testOutageID2  = "22222222-2222-2222-2222-222222222222"
	internalOutage = `{
		"id":"` + testOutageID + `","number":"OUT0000001","type":"outage","status":"in_progress",
		"begin":"2026-12-12 14:06:00","end":null,"duration":null,"shortDescription":"Compute degraded",
		"configurationItem":{"id":"33333333-3333-3333-3333-333333333333","name":"Region A","className":"service_offering"},
		"incident":{"id":"44444444-4444-4444-4444-444444444444","number":"INC0000001","shortDescription":"SNAlertName","state":"In Progress"},
		"affectedConfigurationItems":[{"id":"55555555-5555-5555-5555-555555555555","name":"Region B","className":"service_offering"}],
		"publishesToStatusPage":true,"statusPageCloud":"choreo","notifyInternalStakeholders":true,"outageCommunication":true,
		"impact":"Full","state":"Investigating","createdOn":"2026-12-12 14:06:00","createdBy":"someone@example.com",
		"updatedOn":"2026-12-12 15:00:00","updatedBy":"someone.else@example.com",
		"communicationCounts":{"external":1,"internal":2,"additional":0}}`
)

// assertNoInternalFields fails if any field that must never reach a tenant is present.
func assertNoInternalFields(t *testing.T, body string) {
	t.Helper()
	for _, banned := range []string{
		"SNAlertName", "shortDescription",
		"notifyInternalStakeholders", "outageCommunication", "statusPageCloud", "communicationCounts",
		"Investigating", "className", "duration",
	} {
		if strings.Contains(body, banned) {
			t.Errorf("response leaks %q: %s", banned, body)
		}
	}
}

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
		resp := decodeJSON[map[string]any](t, w)
		if outages, ok := resp["outages"].([]any); !ok || len(outages) != 0 {
			t.Errorf("outages = %v, want an empty array", resp["outages"])
		}
	})

	t.Run("forwards the request and returns only the allow-listed view", func(t *testing.T) {
		const reqPayload = `{"filters":{"publishedOnly":true},"pagination":{"limit":10}}`
		var capturedBody []byte
		var commsID string
		var commsBody []byte
		client := &mockEntityOutageClient{
			searchOutagesFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"outages":[` + internalOutage + `],"total":1,"limit":10,"offset":0,
					"appliedBeginFrom":"2026-06-17T00:00:00Z","beginFromDefaulted":true}`), nil
			},
			searchOutageCommunicationsFn: func(_ context.Context, id string, body []byte) ([]byte, error) {
				commsID, commsBody = id, body
				return []byte(`{"communications":[{"id":"x","channel":"external","body":"We are investigating.","isPublic":true,"createdOn":"2026-12-12 14:30:00","createdBy":"someone@example.com"}]}`), nil
			},
		}
		h := NewOutageHandler(client)
		r := httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(reqPayload))
		w := httptest.NewRecorder()
		h.SearchOutages(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream body = %q, want verbatim %q", capturedBody, reqPayload)
		}
		if commsID != testOutageID || !strings.Contains(string(commsBody), `"external"`) {
			t.Errorf("communications lookup = %q %s, want external channel for %s", commsID, commsBody, testOutageID)
		}
		assertNoInternalFields(t, w.Body.String())

		resp := decodeJSON[map[string]any](t, w)
		if resp["total"] != float64(1) || resp["beginFromDefaulted"] != true {
			t.Errorf("envelope = %v", resp)
		}
		o := resp["outages"].([]any)[0].(map[string]any)
		if o["number"] != "OUT0000001" || o["name"] != "Compute degraded" || o["public"] != true || o["impact"] != "Full" || o["status"] != "in_progress" {
			t.Errorf("outage = %v", o)
		}
		if o["createdBy"] != "someone@example.com" || o["updatedBy"] != "someone.else@example.com" ||
			o["createdOn"] != "2026-12-12 14:06:00" || o["updatedOn"] != "2026-12-12 15:00:00" {
			t.Errorf("audit fields = %v", o)
		}
		if so := o["serviceOffering"].(map[string]any); so["name"] != "Region A" {
			t.Errorf("serviceOffering = %v", so)
		}
		if wi := o["workItem"].(map[string]any); wi["number"] != "INC0000001" || len(wi) != 2 {
			t.Errorf("workItem = %v", wi)
		}
		if pm := o["publicMessage"].(map[string]any); pm["body"] != "We are investigating." || len(pm) != 2 {
			t.Errorf("publicMessage = %v", pm)
		}
		if aff := o["affectedServiceOfferings"].([]any); len(aff) != 1 || aff[0].(map[string]any)["name"] != "Region B" {
			t.Errorf("affectedServiceOfferings = %v", aff)
		}
	})

	t.Run("does not look up communications for a non-public outage", func(t *testing.T) {
		var calls atomic.Int32
		client := &mockEntityOutageClient{
			searchOutagesFn: func(_ context.Context, _ []byte) ([]byte, error) {
				return []byte(`{"outages":[{"id":"` + testOutageID + `","number":"OUT0000002","publishesToStatusPage":false,"configurationItem":null,"incident":null}],"total":1}`), nil
			},
			searchOutageCommunicationsFn: func(context.Context, string, []byte) ([]byte, error) {
				calls.Add(1)
				return []byte(`{"communications":[]}`), nil
			},
		}
		h := NewOutageHandler(client)
		w := httptest.NewRecorder()
		h.SearchOutages(w, httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(`{}`)))
		assertStatus(t, w, http.StatusOK)
		if calls.Load() != 0 {
			t.Errorf("communications looked up %d times, want 0", calls.Load())
		}
		o := decodeJSON[map[string]any](t, w)["outages"].([]any)[0].(map[string]any)
		if o["publicMessage"] != nil || o["serviceOffering"] != nil || o["workItem"] != nil {
			t.Errorf("want null publicMessage, serviceOffering and workItem, got %v", o)
		}
	})

	t.Run("a public outage with no external update has a null publicMessage", func(t *testing.T) {
		client := &mockEntityOutageClient{
			searchOutagesFn: func(_ context.Context, _ []byte) ([]byte, error) {
				return []byte(`{"outages":[` + internalOutage + `],"total":1}`), nil
			},
		}
		h := NewOutageHandler(client)
		w := httptest.NewRecorder()
		h.SearchOutages(w, httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(`{}`)))
		assertStatus(t, w, http.StatusOK)
		o := decodeJSON[map[string]any](t, w)["outages"].([]any)[0].(map[string]any)
		if o["publicMessage"] != nil {
			t.Errorf("publicMessage = %v, want null", o["publicMessage"])
		}
	})

	t.Run("an unreadable upstream body is a 500", func(t *testing.T) {
		client := &mockEntityOutageClient{
			searchOutagesFn: func(_ context.Context, _ []byte) ([]byte, error) { return []byte(`not-json`), nil },
		}
		h := NewOutageHandler(client)
		w := httptest.NewRecorder()
		h.SearchOutages(w, httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(`{}`)))
		assertStatus(t, w, http.StatusInternalServerError)
		assertErrorMessage(t, w, "Failed to search outages.")
	})

	t.Run("a failed communications lookup fails the read", func(t *testing.T) {
		client := &mockEntityOutageClient{
			searchOutagesFn: func(_ context.Context, _ []byte) ([]byte, error) {
				return []byte(`{"outages":[` + internalOutage + `],"total":1}`), nil
			},
			searchOutageCommunicationsFn: func(context.Context, string, []byte) ([]byte, error) {
				return nil, &apierror.Error{StatusCode: http.StatusServiceUnavailable}
			},
		}
		h := NewOutageHandler(client)
		w := httptest.NewRecorder()
		h.SearchOutages(w, httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(`{}`)))
		assertStatus(t, w, http.StatusServiceUnavailable)
		assertErrorMessage(t, w, "Failed to search outages.")
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrors("Failed to search outages.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityOutageClient{
					searchOutagesFn: func(_ context.Context, _ []byte) ([]byte, error) { return nil, tc.err },
				}
				h := NewOutageHandler(client)
				w := httptest.NewRecorder()
				h.SearchOutages(w, httptest.NewRequest(http.MethodPost, "/outages/search", strings.NewReader(`{}`)))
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
		w := httptest.NewRecorder()
		h.GetOutage(w, httptest.NewRequest(http.MethodGet, "/outages/", nil))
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
	})

	t.Run("passes the ID upstream and returns the allow-listed view", func(t *testing.T) {
		var capturedID string
		client := &mockEntityOutageClient{
			getOutageFn: func(_ context.Context, id string) ([]byte, error) {
				capturedID = id
				return []byte(internalOutage), nil
			},
			searchOutageCommunicationsFn: func(context.Context, string, []byte) ([]byte, error) {
				return []byte(`{"communications":[{"body":"Resolved.","createdOn":"2026-12-12 16:00:00"}]}`), nil
			},
		}
		h := NewOutageHandler(client)
		r := httptest.NewRequest(http.MethodGet, "/outages/"+testOutageID, nil)
		r.SetPathValue("id", testOutageID)
		w := httptest.NewRecorder()
		h.GetOutage(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if capturedID != testOutageID {
			t.Errorf("upstream received id %q, want %q", capturedID, testOutageID)
		}
		assertNoInternalFields(t, w.Body.String())
		resp := decodeJSON[map[string]any](t, w)
		if resp["id"] != testOutageID || resp["number"] != "OUT0000001" {
			t.Errorf("response = %v", resp)
		}
		if pm := resp["publicMessage"].(map[string]any); pm["body"] != "Resolved." {
			t.Errorf("publicMessage = %v", pm)
		}
	})

	t.Run("an unreadable upstream body is a 500", func(t *testing.T) {
		client := &mockEntityOutageClient{
			getOutageFn: func(context.Context, string) ([]byte, error) { return []byte(`[]`), nil },
		}
		h := NewOutageHandler(client)
		r := httptest.NewRequest(http.MethodGet, "/outages/"+testOutageID2, nil)
		r.SetPathValue("id", testOutageID2)
		w := httptest.NewRecorder()
		h.GetOutage(w, r)
		assertStatus(t, w, http.StatusInternalServerError)
		assertErrorMessage(t, w, "Failed to retrieve outage.")
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrors("Failed to retrieve outage.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityOutageClient{
					getOutageFn: func(context.Context, string) ([]byte, error) { return nil, tc.err },
				}
				h := NewOutageHandler(client)
				r := httptest.NewRequest(http.MethodGet, "/outages/"+testOutageID, nil)
				r.SetPathValue("id", testOutageID)
				w := httptest.NewRecorder()
				h.GetOutage(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}
