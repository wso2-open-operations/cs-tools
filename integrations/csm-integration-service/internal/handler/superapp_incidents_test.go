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

	"github.com/wso2-open-operations/cs-tools/operations/csm-integration-service/internal/apierror"
)

const (
	saIncidentID = "3f2b8c1e-9a4d-4c7b-8e2f-1a2b3c4d5e6f"
	saUserID     = "11111111-1111-4111-8111-111111111111"
	saOtherID    = "22222222-2222-4222-8222-222222222222"
)

// fakeSuperAppEntity is an in-memory entity-service: one incident and a user directory.
type fakeSuperAppEntity struct {
	incident     map[string]any    // entity-service IncidentView; nil means 404
	users        map[string]string // user id → email
	inactive     map[string]bool   // user ids that are not active
	getErr       error
	updateErr    error
	updateCalls  int
	updateBody   map[string]any
	searchBodies []map[string]any
}

func (f *fakeSuperAppEntity) GetIncident(_ context.Context, id string) ([]byte, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.incident == nil || f.incident["id"] != id {
		return nil, &apierror.Error{StatusCode: http.StatusNotFound}
	}
	return json.Marshal(f.incident)
}

func (f *fakeSuperAppEntity) SearchIncidents(_ context.Context, body []byte) ([]byte, error) {
	var req struct {
		Filters struct {
			Number string `json:"number"`
		} `json:"filters"`
	}
	_ = json.Unmarshal(body, &req)
	var parsed map[string]any
	_ = json.Unmarshal(body, &parsed)
	f.searchBodies = append(f.searchBodies, parsed)
	if f.incident != nil && f.incident["number"] == req.Filters.Number {
		return json.Marshal(map[string]any{"incidents": []any{map[string]any{"id": f.incident["id"]}}})
	}
	return []byte(`{"incidents":[]}`), nil
}

func (f *fakeSuperAppEntity) UpdateIncident(_ context.Context, _ string, body []byte) ([]byte, error) {
	f.updateCalls++
	if err := json.Unmarshal(body, &f.updateBody); err != nil {
		return nil, err
	}
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	return []byte(`{}`), nil
}

func (f *fakeSuperAppEntity) SearchUsers(_ context.Context, body []byte) ([]byte, error) {
	var req struct {
		Filters struct {
			Emails  []string `json:"emails"`
			UserIDs []string `json:"userIds"`
			Active  *bool    `json:"active"`
		} `json:"filters"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	var found []map[string]string
	for id, email := range f.users {
		if req.Filters.Active != nil && *req.Filters.Active == f.inactive[id] {
			continue
		}
		for _, want := range req.Filters.UserIDs {
			if want == id {
				found = append(found, map[string]string{"id": id, "email": email})
			}
		}
		for _, want := range req.Filters.Emails {
			if want == email {
				found = append(found, map[string]string{"id": id, "email": email})
			}
		}
	}
	return json.Marshal(map[string]any{"users": found})
}

func newSAIncident(state string, assigneeID string) map[string]any {
	incident := map[string]any{"id": saIncidentID, "number": "INC0012345", "state": state}
	if assigneeID != "" {
		incident["assignedTo"] = map[string]string{"id": assigneeID, "name": "Someone"}
	}
	return incident
}

func newSAEntity(incident map[string]any) *fakeSuperAppEntity {
	return &fakeSuperAppEntity{
		incident: incident,
		users:    map[string]string{saUserID: "me@wso2.com", saOtherID: "other@wso2.com"},
	}
}

func getSuperAppIncident(h *SuperAppIncidentHandler, id string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/superapp/incidents/"+id, nil)
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	h.GetIncident(w, r)
	return w
}

func acknowledgeSuperAppIncident(h *SuperAppIncidentHandler, id, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/superapp/incidents/"+id+"/acknowledge", strings.NewReader(body))
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	h.AcknowledgeIncident(w, r)
	return w
}

func TestSuperAppGetIncident(t *testing.T) {
	tests := []struct {
		name     string
		incident map[string]any
		want     superAppIncident
	}{
		{"unassigned is open", newSAIncident("NEW", ""), superAppIncident{State: superAppStateOpen}},
		{"assigned is acknowledged by the assignee", newSAIncident("IN_PROGRESS", saOtherID),
			superAppIncident{State: superAppStateAcknowledged, AcknowledgedBy: ptr("other@wso2.com")}},
		{"resolved", newSAIncident("RESOLVED", saOtherID),
			superAppIncident{State: superAppStateResolved, AcknowledgedBy: ptr("other@wso2.com")}},
		{"closed without assignee", newSAIncident("CLOSED", ""), superAppIncident{State: superAppStateResolved}},
		{"cancelled", newSAIncident("CANCELLED", ""), superAppIncident{State: superAppStateResolved}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := getSuperAppIncident(NewSuperAppIncidentHandler(newSAEntity(tt.incident)), saIncidentID)
			assertStatus(t, w, http.StatusOK)
			assertContentType(t, w, "application/json")
			got := decodeJSON[superAppIncident](t, w)
			if got.ID != saIncidentID || got.Number != "INC0012345" || got.State != tt.want.State {
				t.Errorf("got %+v, want id %s, number INC0012345, state %s", got, saIncidentID, tt.want.State)
			}
			if !equalPtr(got.AcknowledgedBy, tt.want.AcknowledgedBy) {
				t.Errorf("acknowledgedBy = %v, want %v", deref(got.AcknowledgedBy), deref(tt.want.AcknowledgedBy))
			}
		})
	}

	t.Run("resolves an incident number", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("NEW", ""))
		w := getSuperAppIncident(NewSuperAppIncidentHandler(entity), "inc0012345")
		assertStatus(t, w, http.StatusOK)
		if got := decodeJSON[superAppIncident](t, w); got.ID != saIncidentID {
			t.Errorf("id = %q, want %q", got.ID, saIncidentID)
		}
		if len(entity.searchBodies) != 1 {
			t.Fatalf("searches = %d, want 1", len(entity.searchBodies))
		}
	})

	t.Run("unknown incident number is 404", func(t *testing.T) {
		w := getSuperAppIncident(NewSuperAppIncidentHandler(newSAEntity(newSAIncident("NEW", ""))), "INC0099999")
		assertStatus(t, w, http.StatusNotFound)
		assertErrorMessage(t, w, ErrMsgNotFound)
	})

	t.Run("rejects an id that is neither a UUID nor an incident number", func(t *testing.T) {
		for _, id := range []string{"", "abc", "../cases/1", "INC", "CS0001234"} {
			w := getSuperAppIncident(NewSuperAppIncidentHandler(newSAEntity(nil)), id)
			assertStatus(t, w, http.StatusBadRequest)
			assertErrorMessage(t, w, errMsgInvalidIncidentID)
		}
	})

	t.Run("a failed assignee lookup leaves acknowledgedBy empty", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("IN_PROGRESS", "33333333-3333-4333-8333-333333333333"))
		w := getSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID)
		assertStatus(t, w, http.StatusOK)
		got := decodeJSON[superAppIncident](t, w)
		if got.State != superAppStateAcknowledged || got.AcknowledgedBy != nil {
			t.Errorf("got %+v, want acknowledged with nil acknowledgedBy", got)
		}
	})

	for _, tc := range upstreamErrors(errMsgGetSuperAppIncidentErr) {
		t.Run("upstream "+tc.name, func(t *testing.T) {
			entity := newSAEntity(newSAIncident("NEW", ""))
			entity.getErr = tc.err
			w := getSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID)
			assertStatus(t, w, tc.wantCode)
			assertErrorMessage(t, w, tc.wantMsg)
		})
	}
}

func TestSuperAppAcknowledgeIncident(t *testing.T) {
	t.Run("claims a NEW incident and moves it to IN_PROGRESS", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("NEW", ""))
		w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID, `{"acknowledgedBy":" Me@WSO2.com "}`)
		assertStatus(t, w, http.StatusOK)
		got := decodeJSON[superAppIncident](t, w)
		if got.State != superAppStateAcknowledged || deref(got.AcknowledgedBy) != "me@wso2.com" {
			t.Errorf("got %+v, want acknowledged by me@wso2.com", got)
		}
		if entity.updateCalls != 1 {
			t.Fatalf("updates = %d, want 1", entity.updateCalls)
		}
		if entity.updateBody["assignedEngineerId"] != saUserID || entity.updateBody["state"] != "IN_PROGRESS" {
			t.Errorf("patch = %v, want assignedEngineerId %s and state IN_PROGRESS", entity.updateBody, saUserID)
		}
		if note, _ := entity.updateBody["workNotes"].(string); !strings.Contains(note, "me@wso2.com") {
			t.Errorf("workNotes = %q, want it to name the acknowledger", note)
		}
	})

	t.Run("claims an unassigned ON_HOLD incident without changing its state", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("ON_HOLD", ""))
		w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID, `{"acknowledgedBy":"me@wso2.com"}`)
		assertStatus(t, w, http.StatusOK)
		if _, ok := entity.updateBody["state"]; ok {
			t.Errorf("patch = %v, want no state change", entity.updateBody)
		}
	})

	t.Run("does not take over an incident someone already has", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("IN_PROGRESS", saOtherID))
		w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID, `{"acknowledgedBy":"me@wso2.com"}`)
		assertStatus(t, w, http.StatusOK)
		got := decodeJSON[superAppIncident](t, w)
		if got.State != superAppStateAcknowledged || deref(got.AcknowledgedBy) != "other@wso2.com" {
			t.Errorf("got %+v, want acknowledged by other@wso2.com", got)
		}
		if entity.updateCalls != 0 {
			t.Errorf("updates = %d, want 0", entity.updateCalls)
		}
	})

	t.Run("leaves a resolved incident alone", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("RESOLVED", ""))
		w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID, `{"acknowledgedBy":"me@wso2.com"}`)
		assertStatus(t, w, http.StatusOK)
		if got := decodeJSON[superAppIncident](t, w); got.State != superAppStateResolved {
			t.Errorf("state = %q, want resolved", got.State)
		}
		if entity.updateCalls != 0 {
			t.Errorf("updates = %d, want 0", entity.updateCalls)
		}
	})

	t.Run("acknowledges by incident number", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("NEW", ""))
		w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), "INC0012345", `{"acknowledgedBy":"me@wso2.com"}`)
		assertStatus(t, w, http.StatusOK)
		if entity.updateCalls != 1 {
			t.Errorf("updates = %d, want 1", entity.updateCalls)
		}
	})

	t.Run("an email two active users share is 422, not a guess", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("NEW", ""))
		entity.users[saOtherID] = "me@wso2.com"
		w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID, `{"acknowledgedBy":"me@wso2.com"}`)
		assertStatus(t, w, http.StatusUnprocessableEntity)
		assertErrorMessage(t, w, errMsgAcknowledgerAmbiguous)
		if entity.updateCalls != 0 {
			t.Errorf("updates = %d, want none", entity.updateCalls)
		}
	})

	t.Run("an inactive user with the same email is not assigned", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("NEW", ""))
		entity.users[saOtherID] = "me@wso2.com"
		entity.inactive = map[string]bool{saOtherID: true}
		w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID, `{"acknowledgedBy":"me@wso2.com"}`)
		assertStatus(t, w, http.StatusOK)
		if entity.updateBody["assignedEngineerId"] != saUserID {
			t.Errorf("assignedEngineerId = %v, want the active user %s", entity.updateBody["assignedEngineerId"], saUserID)
		}
	})

	t.Run("unknown acknowledger email is 422", func(t *testing.T) {
		entity := newSAEntity(newSAIncident("NEW", ""))
		w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID, `{"acknowledgedBy":"nobody@wso2.com"}`)
		assertStatus(t, w, http.StatusUnprocessableEntity)
		assertErrorMessage(t, w, errMsgAcknowledgerNotFound)
		if entity.updateCalls != 0 {
			t.Errorf("updates = %d, want 0", entity.updateCalls)
		}
	})

	for _, body := range []string{`{}`, `{"acknowledgedBy":""}`, `{"acknowledgedBy":"not-an-email"}`,
		`{"acknowledgedBy":"Me <me@wso2.com>"}`, `{"acknowledgedBy":42}`, `not-json`} {
		t.Run("rejects body "+body, func(t *testing.T) {
			entity := newSAEntity(newSAIncident("NEW", ""))
			w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID, body)
			assertStatus(t, w, http.StatusBadRequest)
			if entity.updateCalls != 0 {
				t.Errorf("updates = %d, want 0", entity.updateCalls)
			}
		})
	}

	t.Run("rejects a body exceeding 1 MiB", func(t *testing.T) {
		w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(newSAEntity(nil)), saIncidentID,
			strings.Repeat("x", maxRequestBodyBytes+1))
		assertStatus(t, w, http.StatusRequestEntityTooLarge)
		assertErrorMessage(t, w, ErrMsgTooLarge)
	})

	for _, tc := range upstreamErrors(errMsgAcknowledgeFailed) {
		t.Run("update "+tc.name, func(t *testing.T) {
			entity := newSAEntity(newSAIncident("NEW", ""))
			entity.updateErr = tc.err
			w := acknowledgeSuperAppIncident(NewSuperAppIncidentHandler(entity), saIncidentID, `{"acknowledgedBy":"me@wso2.com"}`)
			assertStatus(t, w, tc.wantCode)
			assertErrorMessage(t, w, tc.wantMsg)
		})
	}
}

func ptr(s string) *string { return &s }

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func equalPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
