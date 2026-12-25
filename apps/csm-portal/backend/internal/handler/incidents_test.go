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
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

func TestSearchIncidents(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects unknown priority enum value", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(`{"filters":{"priorities":["URGENT"]}}`)))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID parentIds entry", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(`{"filters":{"parentIds":["not-a-uuid"]}}`)))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID parentIncidentIds entry", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(`{"filters":{"parentIncidentIds":["11111111-1111-1111-1111-111111111111","not-a-uuid"]}}`)))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards valid parentIncidentIds filter unchanged", func(t *testing.T) {
		const reqPayload = `{"filters":{"parentIncidentIds":["11111111-1111-1111-1111-111111111111"]},"pagination":{"limit":50,"offset":0}}`
		var capturedBody []byte
		client := &mockEntityIncidentClient{
			searchIncidentsFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"incidents":[{"id":"22222222-2222-2222-2222-222222222222","number":"INC0002","parentIncident":{"id":"11111111-1111-1111-1111-111111111111","name":"INC0001"}}],"total":1}`), nil
			},
		}
		h := NewIncidentHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
	})

	t.Run("rejects invalid sortBy field", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(`{"sortBy":{"field":"subject","order":"asc"}}`)))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid sortBy order", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(`{"sortBy":{"field":"createdOn","order":"sideways"}}`)))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 200 with response", func(t *testing.T) {
		const reqPayload = `{"filters":{"searchQuery":"outage","priorities":["CRITICAL"]},"pagination":{"limit":10,"offset":0}}`
		var capturedBody []byte
		client := &mockEntityIncidentClient{
			searchIncidentsFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"incidents":[{"id":"11111111-1111-1111-1111-111111111111","number":"INC0001"}],"total":1}`), nil
			},
		}
		h := NewIncidentHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.SearchIncidents(w, r)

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
		for _, tc := range upstreamErrorsGeneric("Failed to search incidents.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityIncidentClient{
					searchIncidentsFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewIncidentHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/search", strings.NewReader(`{}`)))
				w := httptest.NewRecorder()
				h.SearchIncidents(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestCreateIncident(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.CreateIncident(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.CreateIncident(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.CreateIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects missing required fields", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(`{"category":"SECURITY","impact":"HIGH","urgency":"HIGH","subject":"Something broke"}`)))
		w := httptest.NewRecorder()
		h.CreateIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects unknown category enum value", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(`{"callerId":"11111111-1111-1111-1111-111111111111","category":"NOT_A_CATEGORY","serviceId":"22222222-2222-2222-2222-222222222222","impact":"HIGH","urgency":"HIGH","subject":"Something broke"}`)))
		w := httptest.NewRecorder()
		h.CreateIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID callerId", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(`{"callerId":"not-a-uuid","category":"SECURITY","serviceId":"22222222-2222-2222-2222-222222222222","impact":"HIGH","urgency":"HIGH","subject":"Something broke"}`)))
		w := httptest.NewRecorder()
		h.CreateIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID parentIncidentId", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(`{"callerId":"11111111-1111-1111-1111-111111111111","category":"SECURITY","serviceId":"22222222-2222-2222-2222-222222222222","impact":"HIGH","urgency":"HIGH","subject":"Something broke","parentIncidentId":"not-a-uuid"}`)))
		w := httptest.NewRecorder()
		h.CreateIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 201 with response", func(t *testing.T) {
		const reqPayload = `{"callerId":"11111111-1111-1111-1111-111111111111","category":"SECURITY","serviceId":"22222222-2222-2222-2222-222222222222","impact":"HIGH","urgency":"HIGH","subject":"Something broke"}`
		var capturedBody []byte
		client := &mockEntityIncidentClient{
			createIncidentFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"message":"incident created","incident":{"id":"33333333-3333-3333-3333-333333333333","number":"INC0002"}}`), nil
			},
		}
		h := NewIncidentHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.CreateIncident(w, r)

		assertStatus(t, w, http.StatusCreated)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["message"] != "incident created" {
			t.Errorf("message = %v, want %q", resp["message"], "incident created")
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		const validPayload = `{"callerId":"11111111-1111-1111-1111-111111111111","category":"SECURITY","serviceId":"22222222-2222-2222-2222-222222222222","impact":"HIGH","urgency":"HIGH","subject":"Something broke"}`
		for _, tc := range upstreamErrorsGeneric("Failed to create incident.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityIncidentClient{
					createIncidentFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewIncidentHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(validPayload)))
				w := httptest.NewRecorder()
				h.CreateIncident(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestGetIncident(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := httptest.NewRequest(http.MethodGet, "/incidents/11111111-1111-1111-1111-111111111111", nil)
		r.SetPathValue("id", "11111111-1111-1111-1111-111111111111")
		w := httptest.NewRecorder()
		h.GetIncident(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty incident ID", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodGet, "/incidents/", nil))
		w := httptest.NewRecorder()
		h.GetIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID incident ID", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodGet, "/incidents/inc-42", nil))
		r.SetPathValue("id", "inc-42")
		w := httptest.NewRecorder()
		h.GetIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("passes ID to upstream and returns 200 with response", func(t *testing.T) {
		const incidentID = "11111111-1111-1111-1111-111111111111"
		var capturedID string
		client := &mockEntityIncidentClient{
			getIncidentFn: func(_ context.Context, id string) ([]byte, error) {
				capturedID = id
				return []byte(`{"id":"` + incidentID + `","number":"INC0001"}`), nil
			},
		}
		h := NewIncidentHandler(client)
		r := withUser(httptest.NewRequest(http.MethodGet, "/incidents/"+incidentID, nil))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.GetIncident(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if capturedID != incidentID {
			t.Errorf("upstream received id %q, want %q", capturedID, incidentID)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["number"] != "INC0001" {
			t.Errorf("number = %v, want %q", resp["number"], "INC0001")
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		const incidentID = "11111111-1111-1111-1111-111111111111"
		for _, tc := range upstreamErrorsGeneric("Failed to retrieve incident.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityIncidentClient{
					getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewIncidentHandler(client)
				r := withUser(httptest.NewRequest(http.MethodGet, "/incidents/"+incidentID, nil))
				r.SetPathValue("id", incidentID)
				w := httptest.NewRecorder()
				h.GetIncident(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// addWatchers / removeWatchers are checked for UUIDs like watchList, and a valid
// body reaches entity-service verbatim (never turned into a whole watchList).
func TestPatchIncidentWatchDelta(t *testing.T) {
	const incidentID = "11111111-1111-1111-1111-111111111111"
	const watcher = "22222222-2222-2222-2222-222222222222"

	t.Run("forwards a valid delta verbatim", func(t *testing.T) {
		const reqBody = `{"addWatchers":["` + watcher + `"],"removeWatchers":["33333333-3333-3333-3333-333333333333"]}`
		var captured []byte
		client := &mockEntityIncidentClient{
			patchIncidentFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				captured = body
				return []byte(`{"message":"Incident updated successfully"}`), nil
			},
		}
		h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(reqBody)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusOK)
		if string(captured) != reqBody {
			t.Errorf("upstream received %s, want %s", captured, reqBody)
		}
	})

	for name, body := range map[string]string{
		"rejects a non-UUID in addWatchers":    `{"addWatchers":["not-a-uuid"]}`,
		"rejects a non-UUID in removeWatchers": `{"removeWatchers":["jane@example.com"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			h := NewIncidentHandler(&mockEntityIncidentClient{})
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(body)))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusBadRequest)
		})
	}
}

func TestPatchIncidentCloseOutages(t *testing.T) {
	const incidentID = "11111111-1111-1111-1111-111111111111"
	const outageID = "55555555-5555-5555-5555-555555555555"
	inProgress := func(_ context.Context, _ string) ([]byte, error) {
		return []byte(`{"id":"` + incidentID + `","state":"IN_PROGRESS"}`), nil
	}
	patch := func(body string, client *mockEntityIncidentClient) *httptest.ResponseRecorder {
		h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(body)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		return w
	}

	t.Run("forwards closeOutages verbatim", func(t *testing.T) {
		const reqBody = `{"state":"RESOLVED","resolutionCode":"Solved (Permanently)","resolutionNotes":"done","closeOutages":[{"outageId":"` + outageID + `","end":"2026-12-01 10:30:00"}]}`
		var captured []byte
		w := patch(reqBody, &mockEntityIncidentClient{
			getIncidentFn: inProgress,
			patchIncidentFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				captured = body
				return []byte(`{"message":"Incident updated successfully"}`), nil
			},
		})
		assertStatus(t, w, http.StatusOK)
		if string(captured) != reqBody {
			t.Errorf("upstream received %s, want %s", captured, reqBody)
		}
	})

	t.Run("rejects an end that is not a string", func(t *testing.T) {
		w := patch(`{"state":"RESOLVED","closeOutages":[{"outageId":"`+outageID+`","end":17}]}`, &mockEntityIncidentClient{getIncidentFn: inProgress})
		assertStatus(t, w, http.StatusBadRequest)
	})

	t.Run("rejects a non-UUID outage id", func(t *testing.T) {
		w := patch(`{"state":"RESOLVED","closeOutages":[{"outageId":"OUT0010001"}]}`, &mockEntityIncidentClient{getIncidentFn: inProgress})
		assertStatus(t, w, http.StatusBadRequest)
	})

	t.Run("relays the 409 that names the open outage", func(t *testing.T) {
		const msg = "Close outage OUT0010001 before resolving this incident."
		w := patch(`{"state":"RESOLVED","resolutionCode":"Solved (Permanently)","resolutionNotes":"done"}`, &mockEntityIncidentClient{
			getIncidentFn: inProgress,
			patchIncidentFn: func(context.Context, string, []byte) ([]byte, error) {
				return nil, &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"` + msg + `"}`}
			},
		})
		assertStatus(t, w, http.StatusConflict)
		assertErrorMessage(t, w, msg)
	})
}

func TestPatchIncident(t *testing.T) {
	const incidentID = "11111111-1111-1111-1111-111111111111"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"subject":"Updated"}`))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty incident ID", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/", strings.NewReader(`{"subject":"Updated"}`)))
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID incident ID", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/inc-42", strings.NewReader(`{"subject":"Updated"}`)))
		r.SetPathValue("id", "inc-42")
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`not-json`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty JSON object", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects unknown state enum value", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"state":"DONE"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID assignedEngineerId", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"assignedEngineerId":"not-a-uuid"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("accepts explicit null to clear an optional reference field", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{
			patchIncidentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"message":"incident updated","incident":{"id":"` + incidentID + `"}}`), nil
			},
		}).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"parentIncidentId":null}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards ID and body to upstream and returns 200 with response", func(t *testing.T) {
		const reqPayload = `{"state":"RESOLVED","resolutionCode":"Solved (Work Around)"}`
		var capturedID string
		var capturedBody []byte
		client := &mockEntityIncidentClient{
			getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
				// IN_PROGRESS -> RESOLVED is a legal transition (see incident_state.go).
				return []byte(`{"id":"` + incidentID + `","state":"IN_PROGRESS"}`), nil
			},
			patchIncidentFn: func(_ context.Context, id string, body []byte) ([]byte, error) {
				capturedID = id
				capturedBody = body
				return []byte(`{"message":"incident updated","incident":{"id":"` + incidentID + `","state":"RESOLVED"}}`), nil
			},
		}
		h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(reqPayload)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if capturedID != incidentID {
			t.Errorf("upstream received id %q, want %q", capturedID, incidentID)
		}
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["message"] != "incident updated" {
			t.Errorf("message = %v, want %q", resp["message"], "incident updated")
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrors("Failed to update incident.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityIncidentClient{
					patchIncidentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
				r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"subject":"Updated"}`)))
				r.SetPathValue("id", incidentID)
				w := httptest.NewRecorder()
				h.PatchIncident(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})

	// Transition guard (digiops-cs#3321, Scenario 3): previously nothing
	// server-side checked that a state PATCH's target was actually reachable
	// from the incident's current state — only that the target value was a
	// legal enum member. See incident_state.go.
	t.Run("transition guard", func(t *testing.T) {
		t.Run("rejects an illegal transition (NEW straight to CLOSED)", func(t *testing.T) {
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + incidentID + `","state":"NEW"}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"state":"CLOSED"}`)))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusBadRequest)
			assertErrorMessage(t, w, ErrMsgInvalidTransition)
		})

		t.Run("allows a legal forward transition (NEW to IN_PROGRESS)", func(t *testing.T) {
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + incidentID + `","state":"NEW"}`), nil
				},
				patchIncidentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					return []byte(`{"message":"incident updated","incident":{"id":"` + incidentID + `"}}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"state":"IN_PROGRESS"}`)))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusOK)
		})

		t.Run("allows a same-state resend with no 400", func(t *testing.T) {
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + incidentID + `","state":"IN_PROGRESS"}`), nil
				},
				patchIncidentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					return []byte(`{"message":"incident updated","incident":{"id":"` + incidentID + `"}}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"state":"IN_PROGRESS"}`)))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusOK)
		})

		t.Run("rejects a transition out of a terminal state", func(t *testing.T) {
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + incidentID + `","state":"CANCELLED"}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"state":"IN_PROGRESS"}`)))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusBadRequest)
			assertErrorMessage(t, w, ErrMsgInvalidTransition)
		})

		t.Run("a non-state PATCH is unaffected (no fetch)", func(t *testing.T) {
			var getIncidentCalls int
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					getIncidentCalls++
					return []byte(`{}`), nil
				},
				patchIncidentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					return []byte(`{"message":"incident updated","incident":{"id":"` + incidentID + `"}}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"subject":"Updated"}`)))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusOK)
			if getIncidentCalls != 0 {
				t.Errorf("GetIncident calls = %d, want 0: a non-state PATCH must never trigger the transition/ownership fetch", getIncidentCalls)
			}
		})
	})

	// Close-ownership guard (digiops-cs#3321, Scenarios 1-2): closing an
	// incident is restricted to its own assignee, unless the caller is
	// admin. Mirrors PatchCase's own close-ownership guard tests.
	t.Run("close-ownership guard", func(t *testing.T) {
		t.Run("succeeds when caller is the assignee", func(t *testing.T) {
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + incidentID + `","state":"RESOLVED","assignedTo":{"id":"` + testPlatformUserID + `"}}`), nil
				},
				patchIncidentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					return []byte(`{"message":"incident updated","incident":{"id":"` + incidentID + `"}}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"state":"CLOSED"}`)))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusOK)
		})

		t.Run("rejects when caller is not the assignee", func(t *testing.T) {
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + incidentID + `","state":"RESOLVED","assignedTo":{"id":"someone-else"}}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"state":"CLOSED"}`)))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusForbidden)
			assertErrorMessage(t, w, ErrMsgIncidentCloseNotOwnCase)
		})

		t.Run("rejects closing an unassigned incident", func(t *testing.T) {
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + incidentID + `","state":"RESOLVED"}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)
			r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"state":"CLOSED"}`)))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusForbidden)
			assertErrorMessage(t, w, ErrMsgIncidentCloseNotOwnCase)
		})

		t.Run("admin may close regardless of assignee", func(t *testing.T) {
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + incidentID + `","state":"RESOLVED","assignedTo":{"id":"someone-else"}}`), nil
				},
				patchIncidentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
					return []byte(`{"message":"incident updated","incident":{"id":"` + incidentID + `"}}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard).WithAccessGuard(NewAccessGuard(testAccessConfig()))
			r := httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(`{"state":"CLOSED"}`))
			r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{Email: "admin@example.com", UserID: "admin-1", Roles: []string{"test-admin"}}))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.PatchIncident(w, r)
			assertStatus(t, w, http.StatusOK)
		})
	})
}

func TestCreateIncidentComment(t *testing.T) {
	const incidentID = "11111111-1111-1111-1111-111111111111"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments", strings.NewReader(`{"type":"comment","content":"hi"}`))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.CreateIncidentComment(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
	})

	t.Run("rejects malformed UUID", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/not-a-uuid/comments", strings.NewReader(`{"type":"comment","content":"hi"}`)))
		r.SetPathValue("id", "not-a-uuid")
		w := httptest.NewRecorder()
		h.CreateIncidentComment(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments", strings.NewReader(`not-json`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.CreateIncidentComment(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
	})

	t.Run("injects referenceId and referenceType and forwards to the generic comment endpoint", func(t *testing.T) {
		var capturedBody []byte
		client := &mockEntityIncidentClient{
			getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + incidentID + `"}`), nil
			},
			createCommentFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"message":"Comment created.","comment":{"id":"22222222-2222-2222-2222-222222222222","createdOn":"2026-01-01T00:00:00Z","createdBy":"user@example.com"}}`), nil
			},
		}
		h := NewIncidentHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments", strings.NewReader(`{"type":"comment","content":"hi"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.CreateIncidentComment(w, r)

		assertStatus(t, w, http.StatusCreated)
		if !strings.Contains(string(capturedBody), `"referenceId":"`+incidentID+`"`) {
			t.Errorf("expected referenceId to be injected, got %q", capturedBody)
		}
		if !strings.Contains(string(capturedBody), `"referenceType":"incident"`) {
			t.Errorf("expected referenceType incident to be injected, got %q", capturedBody)
		}
	})

	t.Run("upstream GetIncident error is mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to create incident comment.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityIncidentClient{
					getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewIncidentHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments", strings.NewReader(`{"type":"comment","content":"hi"}`)))
				r.SetPathValue("id", incidentID)
				w := httptest.NewRecorder()
				h.CreateIncidentComment(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
			})
		}
	})

	// ----- product_team's restricted-project boundary -----
	// (see IncidentHandler.restrictedProjectTypes' own doc comment)

	t.Run("product_team-only caller is forbidden from commenting on a restricted project", func(t *testing.T) {
		called := false
		client := &mockEntityIncidentClient{
			getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + incidentID + `","project":{"id":"p-1","name":"Restricted","subscriptionType":"managed_cloud_subscription"}}`), nil
			},
			createCommentFn: func(_ context.Context, _ []byte) ([]byte, error) {
				called = true
				return []byte(`{}`), nil
			},
		}
		h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard).
			WithRestrictedProductTeamProjectTypes([]string{"managed_cloud_subscription"})
		r := withProductTeamUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments", strings.NewReader(`{"type":"comment","content":"hi"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.CreateIncidentComment(w, r)
		assertStatus(t, w, http.StatusForbidden)
		if called {
			t.Error("entity CreateComment must not be called for a restricted project")
		}
	})

	t.Run("product_team-only caller can comment on a non-restricted project", func(t *testing.T) {
		called := false
		client := &mockEntityIncidentClient{
			getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + incidentID + `","project":{"id":"p-2","name":"Open","subscriptionType":"cloud_support"}}`), nil
			},
			createCommentFn: func(_ context.Context, _ []byte) ([]byte, error) {
				called = true
				return []byte(`{}`), nil
			},
		}
		h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard).
			WithRestrictedProductTeamProjectTypes([]string{"managed_cloud_subscription"})
		r := withProductTeamUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments", strings.NewReader(`{"type":"comment","content":"hi"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.CreateIncidentComment(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !called {
			t.Error("entity CreateComment was not called for a non-restricted project")
		}
	})

	t.Run("cs_engineer/admin caller is never restricted, even on a restricted project", func(t *testing.T) {
		for _, user := range []*middleware.UserInfo{testCsEngineerUser} {
			called := false
			client := &mockEntityIncidentClient{
				getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
					return []byte(`{"id":"` + incidentID + `","project":{"id":"p-1","name":"Restricted","subscriptionType":"managed_cloud_subscription"}}`), nil
				},
				createCommentFn: func(_ context.Context, _ []byte) ([]byte, error) {
					called = true
					return []byte(`{}`), nil
				},
			}
			h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard).
				WithRestrictedProductTeamProjectTypes([]string{"managed_cloud_subscription"})
			r := httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments", strings.NewReader(`{"type":"comment","content":"hi"}`))
			r = r.WithContext(middleware.WithUserInfo(r.Context(), user))
			r.SetPathValue("id", incidentID)
			w := httptest.NewRecorder()
			h.CreateIncidentComment(w, r)
			assertStatus(t, w, http.StatusCreated)
			if !called {
				t.Errorf("%s: entity CreateComment was not called for a full-write caller", user.Email)
			}
		}
	})

	t.Run("product_team-only caller with no user row yet is provisioned before the comment is posted", func(t *testing.T) {
		var createUserCalled, createCommentCalled bool
		client := &mockEntityIncidentClient{
			getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
				return []byte(`{"id":"` + incidentID + `","project":{"id":"p-2","name":"Open","subscriptionType":"cloud_support"}}`), nil
			},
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
				if req.Email != testProductTeamUser.Email || len(req.Roles) != 1 || req.Roles[0] != "internal" {
					t.Errorf("CreateUser body = %+v, want the caller's own email and [\"internal\"]", req)
				}
				return []byte(`{"id":"new-id"}`), nil
			},
			createCommentFn: func(_ context.Context, _ []byte) ([]byte, error) {
				createCommentCalled = true
				return []byte(`{}`), nil
			},
		}
		h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard).
			WithRestrictedProductTeamProjectTypes([]string{"managed_cloud_subscription"})
		r := withProductTeamUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments", strings.NewReader(`{"type":"comment","content":"hi"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.CreateIncidentComment(w, r)
		assertStatus(t, w, http.StatusCreated)
		if !createUserCalled {
			t.Error("entity CreateUser was not called for a product_team-only caller with no user row")
		}
		if !createCommentCalled {
			t.Error("entity CreateComment was not called")
		}
	})
}

func TestSearchIncidentComments(t *testing.T) {
	const incidentID = "11111111-1111-1111-1111-111111111111"

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments/search", strings.NewReader(`{}`))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.SearchIncidentComments(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
	})

	t.Run("injects referenceId and referenceType and forwards to the generic search endpoint", func(t *testing.T) {
		var capturedBody []byte
		client := &mockEntityIncidentClient{
			searchCommentsFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"comments":[],"total":0,"limit":20,"offset":0}`), nil
			},
		}
		h := NewIncidentHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/comments/search", strings.NewReader(`{"pagination":{"offset":0,"limit":20}}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.SearchIncidentComments(w, r)

		assertStatus(t, w, http.StatusOK)
		if !strings.Contains(string(capturedBody), `"referenceId":"`+incidentID+`"`) {
			t.Errorf("expected referenceId to be injected, got %q", capturedBody)
		}
		if !strings.Contains(string(capturedBody), `"referenceType":"incident"`) {
			t.Errorf("expected referenceType incident to be injected, got %q", capturedBody)
		}
	})
}

func TestAggregateIncidents(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := httptest.NewRequest(http.MethodPost, "/incidents/aggregate", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		h.AggregateIncidents(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/aggregate", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		w := httptest.NewRecorder()
		h.AggregateIncidents(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/aggregate", strings.NewReader(`not-json`)))
		w := httptest.NewRecorder()
		h.AggregateIncidents(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards body to upstream and returns 200 with response", func(t *testing.T) {
		const reqPayload = `{"filters":{},"groupBy":"state","maxGroups":12}`
		var capturedBody []byte
		client := &mockEntityIncidentClient{
			aggregateIncidentsFn: func(_ context.Context, body []byte) ([]byte, error) {
				capturedBody = body
				return []byte(`{"groups":[{"key":"NEW","label":"New","count":2}],"othersCount":0,"totalRecords":2}`), nil
			},
		}
		h := NewIncidentHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/aggregate", strings.NewReader(reqPayload)))
		w := httptest.NewRecorder()
		h.AggregateIncidents(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if string(capturedBody) != reqPayload {
			t.Errorf("upstream received body %q, want %q", capturedBody, reqPayload)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["totalRecords"] != float64(2) {
			t.Errorf("totalRecords = %v, want 2", resp["totalRecords"])
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to aggregate incidents.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityIncidentClient{
					aggregateIncidentsFn: func(_ context.Context, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewIncidentHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/aggregate", strings.NewReader(`{}`)))
				w := httptest.NewRecorder()
				h.AggregateIncidents(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

func TestHandOffIncidentToSpecialist(t *testing.T) {
	const incidentID = "11111111-1111-1111-1111-111111111111"
	const validBody = `{"reasonCode":"no-runbook","escalationTeam":"choreo-apim-team","createGithubIssue":true}`

	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(validBody))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusUnauthorized)
		assertErrorMessage(t, w, ErrMsgUnauthorized)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects empty incident ID", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents//specialist-handoffs", strings.NewReader(validBody)))
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects non-UUID incident ID", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/inc-42/specialist-handoffs", strings.NewReader(validBody)))
		r.SetPathValue("id", "inc-42")
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgInvalidUUID)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects body exceeding 1 MiB", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1))))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects invalid JSON body", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(`not-json`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects missing reasonCode", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(`{}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("rejects unknown reasonCode", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(`{"reasonCode":"give-up"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards any team key: the entity service's config decides", func(t *testing.T) {
		var forwarded string
		h := NewIncidentHandler(&mockEntityIncidentClient{
			handOffIncidentFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				forwarded = string(body)
				return []byte(`{"message":"ok","handoff":{}}`), nil
			},
		})
		const body = `{"reasonCode":"no-runbook","escalationTeam":"choreo-special-ops"}`
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(body)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusOK)
		if forwarded != body {
			t.Errorf("forwarded %s, want %s", forwarded, body)
		}
	})

	t.Run("rejects an escalationTeam longer than a team key", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(`{"reasonCode":"no-runbook","escalationTeam":"`+strings.Repeat("x", 65)+`"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, ErrMsgBadRequest)
	})

	t.Run("relays the entity service's 400 for a team the product does not have", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{
			handOffIncidentFn: func(context.Context, string, []byte) ([]byte, error) {
				return nil, &apierror.Error{StatusCode: http.StatusBadRequest, Body: `{"message":"invalid escalationTeam for a Choreo incident: x (one of choreo-special-ops, choreo-runtime-team, choreo-apim-team)"}`}
			},
		})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(`{"reasonCode":"no-runbook","escalationTeam":"x"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusBadRequest)
	})

	t.Run("accepts a body with reasonCode only", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(`{"reasonCode":"runbook-not-working"}`)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)
		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
	})

	t.Run("forwards ID and body to upstream and returns 200 with response", func(t *testing.T) {
		var capturedID string
		var capturedBody []byte
		client := &mockEntityIncidentClient{
			handOffIncidentFn: func(_ context.Context, id string, body []byte) ([]byte, error) {
				capturedID = id
				capturedBody = body
				return []byte(`{"message":"Incident handed off to specialist group","handoff":{"assignmentGroup":{"id":"33333333-3333-3333-3333-333333333333","name":"Choreo APIM Special Ops"},"previousAssignmentGroup":null,"reasonCode":"no-runbook","reasonDescription":"Runbook is not available","escalationTeam":"choreo-apim-team","task":{"id":"44444444-4444-4444-4444-444444444444","number":"TASK0000123","subject":"[Runbook Task] test"},"githubIssue":{"url":"https://github.com/example/repo/issues/1","number":1,"repo":"repo"},"githubIssueError":null,"incident":{"id":"` + incidentID + `"}}}`), nil
			},
		}
		h := NewIncidentHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(validBody)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)

		assertStatus(t, w, http.StatusOK)
		assertContentType(t, w, "application/json")
		if capturedID != incidentID {
			t.Errorf("upstream received id %q, want %q", capturedID, incidentID)
		}
		if string(capturedBody) != validBody {
			t.Errorf("upstream received body %q, want %q", capturedBody, validBody)
		}
		resp := decodeJSON[map[string]any](t, w)
		if resp["message"] != "Incident handed off to specialist group" {
			t.Errorf("message = %v, want %q", resp["message"], "Incident handed off to specialist group")
		}
	})

	// A handoff can succeed (ServiceNow state committed) with the internal GitHub
	// issue missing -- the upstream response is still 200 with a non-nil
	// handoff.githubIssueError. This must reach the caller unchanged rather than
	// being swallowed or reported as a clean success with the field stripped.
	t.Run("passes through a non-nil githubIssueError on an otherwise-successful handoff", func(t *testing.T) {
		client := &mockEntityIncidentClient{
			handOffIncidentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
				return []byte(`{"message":"Incident handed off to specialist group","handoff":{"assignmentGroup":{"id":"33333333-3333-3333-3333-333333333333","name":"Choreo APIM Special Ops"},"previousAssignmentGroup":null,"reasonCode":"no-runbook","reasonDescription":"Runbook is not available","escalationTeam":null,"task":{"id":"44444444-4444-4444-4444-444444444444","number":"TASK0000123","subject":"[Runbook Task] test"},"githubIssue":null,"githubIssueError":"GitHub issue creation failed (401)","incident":{"id":"` + incidentID + `"}}}`), nil
			},
		}
		h := NewIncidentHandler(client)
		r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(validBody)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.HandOffIncidentToSpecialist(w, r)

		assertStatus(t, w, http.StatusOK)
		resp := decodeJSON[map[string]any](t, w)
		handoff, ok := resp["handoff"].(map[string]any)
		if !ok {
			t.Fatalf("response has no handoff object: %v", resp)
		}
		if handoff["githubIssueError"] != "GitHub issue creation failed (401)" {
			t.Errorf("githubIssueError = %v, want %q", handoff["githubIssueError"], "GitHub issue creation failed (401)")
		}
	})

	t.Run("upstream errors are mapped correctly", func(t *testing.T) {
		for _, tc := range upstreamErrors("Failed to hand off incident to specialist group.") {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &mockEntityIncidentClient{
					handOffIncidentFn: func(_ context.Context, _ string, _ []byte) ([]byte, error) {
						return nil, tc.err
					},
				}
				h := NewIncidentHandler(client)
				r := withUser(httptest.NewRequest(http.MethodPost, "/incidents/"+incidentID+"/specialist-handoffs", strings.NewReader(validBody)))
				r.SetPathValue("id", incidentID)
				w := httptest.NewRecorder()
				h.HandOffIncidentToSpecialist(w, r)
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
				assertContentType(t, w, "application/json")
			})
		}
	})
}

// TestIncidentLifecycle_WithoutSubcategory drives the portal's own
// incident endpoints the way the webapp does for a full lifecycle: create
// with no subcategory (CreateIncidentPage no longer requires one), then the
// EditIncidentDialog PATCH bodies for New -> In Progress -> Resolved ->
// Closed. Every request must pass this layer's validation and reach the
// entity service byte-for-byte, and no transition may carry a subcategory.
func TestIncidentLifecycle_WithoutSubcategory(t *testing.T) {
	const incidentID = "33333333-3333-3333-3333-333333333333"
	const createPayload = `{"subject":"Gateway returning 502s","category":"SERVICE_INTERRUPTION","serviceId":"22222222-2222-2222-2222-222222222222","contactType":"EMAIL","impact":"HIGH","urgency":"LOW","callerId":"11111111-1111-1111-1111-111111111111"}`

	var forwarded []string
	currentState := incidentStateNew // mirrors the real entity service's starting state
	client := &mockEntityIncidentClient{
		createIncidentFn: func(_ context.Context, body []byte) ([]byte, error) {
			forwarded = append(forwarded, string(body))
			return []byte(`{"message":"Incident created successfully.","incident":{"id":"` + incidentID + `","number":"INC0090001"}}`), nil
		},
		// getIncidentFn/patchIncidentFn together simulate a real backing
		// store's state progression across the lifecycle below, since the
		// close-ownership/transition guard now fetches the incident's
		// current state before every state-changing PATCH. assignedTo is
		// the test caller's own platform id, so the final close step's
		// ownership check passes the same way a real assignee's PATCH would.
		getIncidentFn: func(_ context.Context, _ string) ([]byte, error) {
			return []byte(`{"id":"` + incidentID + `","state":"` + currentState + `","assignedTo":{"id":"` + testPlatformUserID + `"}}`), nil
		},
		patchIncidentFn: func(_ context.Context, id string, body []byte) ([]byte, error) {
			if id != incidentID {
				t.Errorf("PATCH forwarded for id %q, want %q", id, incidentID)
			}
			forwarded = append(forwarded, string(body))
			var patch struct {
				State string `json:"state"`
			}
			if err := json.Unmarshal(body, &patch); err == nil && patch.State != "" {
				currentState = patch.State
			}
			return []byte(`{"message":"Incident updated successfully.","incident":{"id":"` + incidentID + `"}}`), nil
		},
	}
	h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard)

	w := httptest.NewRecorder()
	h.CreateIncident(w, withUser(httptest.NewRequest(http.MethodPost, "/incidents", strings.NewReader(createPayload))))
	assertStatus(t, w, http.StatusCreated)

	transitions := []struct{ name, body string }{
		{"start work", `{"state":"IN_PROGRESS"}`},
		{"resolve", `{"state":"RESOLVED","resolutionCode":"SOLVED_PERMANENTLY","resolutionNotes":"Rolled back the bad gateway config."}`},
		{"close", `{"state":"CLOSED","resolutionCode":"SOLVED_PERMANENTLY","resolutionNotes":"Rolled back the bad gateway config."}`},
	}
	for _, tr := range transitions {
		r := withCsEngineerUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(tr.body)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: PATCH %s: status %d, body %s", tr.name, tr.body, w.Code, w.Body.String())
		}
	}

	want := []string{createPayload}
	for _, tr := range transitions {
		want = append(want, tr.body)
	}
	if len(forwarded) != len(want) {
		t.Fatalf("forwarded %d requests to the entity service, want %d: %v", len(forwarded), len(want), forwarded)
	}
	for i := range want {
		if forwarded[i] != want[i] {
			t.Errorf("request %d forwarded as %s, want %s", i, forwarded[i], want[i])
		}
		if strings.Contains(forwarded[i], "subcategory") {
			t.Errorf("request %d carries a subcategory: %s", i, forwarded[i])
		}
	}
}

func TestListSpecialistHandoffTeams(t *testing.T) {
	t.Run("requires authenticated user", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		w := httptest.NewRecorder()
		h.ListSpecialistHandoffTeams(w, httptest.NewRequest(http.MethodGet, "/specialist-handoff-teams", nil))
		assertStatus(t, w, http.StatusUnauthorized)
	})

	t.Run("passes the service and the entity service's teams through", func(t *testing.T) {
		const body = `{"teams":[{"key":"choreo-apim-team","label":"Choreo APIM Team"}]}`
		const service = "b9c999f8-1b86-a010-00ae-86acdd4bcb61"
		var gotService string
		h := NewIncidentHandler(&mockEntityIncidentClient{
			listSpecialistHandoffTeamsFn: func(_ context.Context, serviceID string) ([]byte, error) {
				gotService = serviceID
				return []byte(body), nil
			},
		})
		w := httptest.NewRecorder()
		h.ListSpecialistHandoffTeams(w, withUser(httptest.NewRequest(http.MethodGet, "/specialist-handoff-teams?serviceId="+service, nil)))
		assertStatus(t, w, http.StatusOK)
		if got := strings.TrimSpace(w.Body.String()); got != body || gotService != service {
			t.Errorf("body %s service %q, want %s for %s", got, gotService, body, service)
		}
	})

	t.Run("rejects a malformed serviceId", func(t *testing.T) {
		h := NewIncidentHandler(&mockEntityIncidentClient{})
		w := httptest.NewRecorder()
		h.ListSpecialistHandoffTeams(w, withUser(httptest.NewRequest(http.MethodGet, "/specialist-handoff-teams?serviceId=choreo", nil)))
		assertStatus(t, w, http.StatusBadRequest)
	})
}

func TestPatchIncidentProductTeamAssignToSelfOnly(t *testing.T) {
	const incidentID = "11111111-1111-1111-1111-111111111111"
	patch := func(client *mockEntityIncidentClient, body string, types []string) *httptest.ResponseRecorder {
		h := NewIncidentHandler(client).WithAccessGuard(viewerAccessGuard).WithRestrictedProductTeamProjectTypes(types)
		r := withProductTeamUser(httptest.NewRequest(http.MethodPatch, "/incidents/"+incidentID, strings.NewReader(body)))
		r.SetPathValue("id", incidentID)
		w := httptest.NewRecorder()
		h.PatchIncident(w, r)
		return w
	}
	newClient := func(patched *bool, incident string) *mockEntityIncidentClient {
		return &mockEntityIncidentClient{
			getUserMeFn: func(context.Context) ([]byte, error) {
				return []byte(`{"id":"` + testPlatformUserID + `"}`), nil
			},
			getIncidentFn: func(context.Context, string) ([]byte, error) { return []byte(incident), nil },
			patchIncidentFn: func(context.Context, string, []byte) ([]byte, error) {
				*patched = true
				return []byte(`{"message":"ok"}`), nil
			},
		}
	}
	self := `{"assignedEngineerId":"` + testPlatformUserID + `"}`

	t.Run("assigning to self is forwarded", func(t *testing.T) {
		var patched bool
		w := patch(newClient(&patched, `{"id":"i"}`), self, nil)
		assertStatus(t, w, http.StatusOK)
		if !patched {
			t.Error("expected the patch to be forwarded")
		}
	})
	for name, body := range map[string]string{
		"another user":        `{"assignedEngineerId":"22222222-2222-2222-2222-222222222222"}`,
		"extra field":         `{"assignedEngineerId":"` + testPlatformUserID + `","subject":"x"}`,
		"state change":        `{"state":"IN_PROGRESS"}`,
		"second key spelling": `{"assignedEngineerId":"` + testPlatformUserID + `","assignedengineerid":"22222222-2222-2222-2222-222222222222"}`,
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			var patched bool
			w := patch(newClient(&patched, `{"id":"i"}`), body, nil)
			assertStatus(t, w, http.StatusForbidden)
			if patched {
				t.Error("must not be forwarded")
			}
		})
	}
	t.Run("an identity lookup failure is not a 403", func(t *testing.T) {
		var patched bool
		c := newClient(&patched, `{"id":"i"}`)
		c.getUserMeFn = func(context.Context) ([]byte, error) {
			return nil, &apierror.Error{StatusCode: http.StatusServiceUnavailable, Body: "down"}
		}
		w := patch(c, self, nil)
		if w.Code == http.StatusForbidden || w.Code < 500 || patched {
			t.Errorf("status %d patched=%v, want a 5xx and no forward", w.Code, patched)
		}
	})
	t.Run("redacts an embedded base64 image in the response", func(t *testing.T) {
		var patched bool
		c := newClient(&patched, `{"id":"i"}`)
		c.patchIncidentFn = func(context.Context, string, []byte) ([]byte, error) {
			return []byte(`{"description":"<img src=\"data:image/png;base64,AAAABBBBCCCC\">"}`), nil
		}
		w := patch(c, self, nil)
		assertStatus(t, w, http.StatusOK)
		if strings.Contains(w.Body.String(), "AAAABBBBCCCC") {
			t.Errorf("base64 payload leaked: %s", w.Body.String())
		}
	})
	t.Run("start work claims a new, unassigned incident", func(t *testing.T) {
		var patched bool
		w := patch(newClient(&patched, `{"id":"i","state":"NEW","assignedTo":null}`),
			`{"state":"IN_PROGRESS","assignedEngineerId":"`+testPlatformUserID+`"}`, nil)
		assertStatus(t, w, http.StatusOK)
		if !patched {
			t.Error("expected the patch to be forwarded")
		}
	})
	for name, incident := range map[string]string{
		"an assigned incident": `{"id":"i","state":"NEW","assignedTo":{"id":"x"}}`,
	} {
		t.Run("start work refuses "+name, func(t *testing.T) {
			var patched bool
			w := patch(newClient(&patched, incident),
				`{"state":"IN_PROGRESS","assignedEngineerId":"`+testPlatformUserID+`"}`, nil)
			assertStatus(t, w, http.StatusForbidden)
			if patched {
				t.Error("must not be forwarded")
			}
		})
	}
	t.Run("a state change without claiming is refused", func(t *testing.T) {
		var patched bool
		w := patch(newClient(&patched, `{"id":"i","state":"NEW","assignedTo":null}`), `{"state":"IN_PROGRESS"}`, nil)
		assertStatus(t, w, http.StatusForbidden)
		if patched {
			t.Error("must not be forwarded")
		}
	})
	t.Run("an illegal transition is still refused by the state table", func(t *testing.T) {
		var patched bool
		w := patch(newClient(&patched, `{"id":"i","state":"NEW","assignedTo":null}`),
			`{"state":"RESOLVED","assignedEngineerId":"`+testPlatformUserID+`"}`, nil)
		assertStatus(t, w, http.StatusBadRequest)
		if patched {
			t.Error("must not be forwarded")
		}
	})
	t.Run("changes the state of an incident assigned to the caller", func(t *testing.T) {
		var patched bool
		w := patch(newClient(&patched, `{"id":"i","state":"IN_PROGRESS","assignedTo":{"id":"`+testPlatformUserID+`"}}`),
			`{"state":"ON_HOLD"}`, nil)
		assertStatus(t, w, http.StatusOK)
		if !patched {
			t.Error("expected the patch to be forwarded")
		}
	})
	t.Run("resolving carries the resolution fields", func(t *testing.T) {
		var patched bool
		w := patch(newClient(&patched, `{"id":"i","state":"IN_PROGRESS","assignedTo":{"id":"`+testPlatformUserID+`"}}`),
			`{"state":"RESOLVED","resolutionCode":"SOLVED","resolutionNotes":"done"}`, nil)
		assertStatus(t, w, http.StatusOK)
		if !patched {
			t.Error("expected the patch to be forwarded")
		}
	})
	for name, body := range map[string]string{
		"resolution fields without a state":  `{"resolutionNotes":"done"}`,
		"another field next to the state":    `{"state":"ON_HOLD","subject":"x"}`,
		"another user's id":                  `{"state":"ON_HOLD","assignedEngineerId":"22222222-2222-2222-2222-222222222222"}`,
		"a second spelling of the state key": `{"state":"ON_HOLD","STATE":"RESOLVED"}`,
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			var patched bool
			w := patch(newClient(&patched, `{"id":"i","state":"IN_PROGRESS","assignedTo":{"id":"`+testPlatformUserID+`"}}`), body, nil)
			assertStatus(t, w, http.StatusForbidden)
			if patched {
				t.Error("must not be forwarded")
			}
		})
	}
	t.Run("refuses a state change on an incident assigned to someone else", func(t *testing.T) {
		var patched bool
		w := patch(newClient(&patched, `{"id":"i","state":"IN_PROGRESS","assignedTo":{"id":"someone-else"}}`), `{"state":"ON_HOLD"}`, nil)
		assertStatus(t, w, http.StatusForbidden)
		if patched {
			t.Error("must not be forwarded")
		}
	})
	t.Run("refuses a restricted project type", func(t *testing.T) {
		var patched bool
		w := patch(newClient(&patched, `{"id":"i","project":{"subscriptionType":"managed_cloud_subscription"}}`), self, []string{"managed_cloud_subscription"})
		assertStatus(t, w, http.StatusForbidden)
		if patched {
			t.Error("must not be forwarded")
		}
	})
}
