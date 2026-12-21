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

const (
	testApproverA = "00000000-0000-0000-0000-00000000000a"
	testApproverB = "00000000-0000-0000-0000-00000000000b"
	testApproverC = "00000000-0000-0000-0000-00000000000c"
)

// Several approvers must reach the entity client byte-for-byte (none dropped,
// reordered or rejected here) and every approver in the entity response must
// come back to the caller. Validation of the list is the entity service's.
func TestTimeCardMultipleApprovers(t *testing.T) {
	const respBody = `{"timeCard":{"id":"` + testTCID + `","approvers":[` +
		`{"id":"` + testApproverA + `","name":"Jane Doe"},` +
		`{"id":"` + testApproverB + `","name":"John Roe"},` +
		`{"id":"` + testApproverC + `","name":"Alex Poe"}]}}`

	assertThreeApprovers := func(t *testing.T, forwarded []byte, w *httptest.ResponseRecorder) {
		t.Helper()
		var fwd struct {
			ApproverIDs []string `json:"approverIds"`
		}
		if err := json.Unmarshal(forwarded, &fwd); err != nil {
			t.Fatalf("forwarded body not JSON: %v", err)
		}
		want := []string{testApproverA, testApproverB, testApproverC}
		if strings.Join(fwd.ApproverIDs, ",") != strings.Join(want, ",") {
			t.Errorf("forwarded approverIds = %v, want %v", fwd.ApproverIDs, want)
		}
		var got struct {
			TimeCard struct {
				Approvers []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"approvers"`
			} `json:"timeCard"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("response not JSON: %v", err)
		}
		if len(got.TimeCard.Approvers) != 3 {
			t.Fatalf("response approvers = %d, want 3: %s", len(got.TimeCard.Approvers), w.Body.String())
		}
		for i, a := range got.TimeCard.Approvers {
			if a.ID != want[i] {
				t.Errorf("approver[%d].id = %q, want %q", i, a.ID, want[i])
			}
		}
	}

	reqBody := `{"caseId":"` + testTCID + `","projectId":"` + testTCID + `","date":"2026-01-02","approverIds":["` +
		testApproverA + `","` + testApproverB + `","` + testApproverC + `"]}`

	t.Run("create forwards all approvers and returns all", func(t *testing.T) {
		var captured []byte
		h := NewTimeCardHandler(&mockEntityTimeCardClient{
			createTimeCardFn: func(_ context.Context, body []byte) ([]byte, error) {
				captured = body
				return []byte(respBody), nil
			},
		})
		r := withUser(httptest.NewRequest(http.MethodPost, "/time-cards", strings.NewReader(reqBody)))
		w := httptest.NewRecorder()
		h.CreateTimeCard(w, r)
		assertStatus(t, w, http.StatusCreated)
		assertThreeApprovers(t, captured, w)
	})

	t.Run("edit forwards the full replacement list and returns all", func(t *testing.T) {
		var captured []byte
		h := NewTimeCardHandler(&mockEntityTimeCardClient{
			updateTimeCardFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
				captured = body
				return []byte(respBody), nil
			},
		})
		body := `{"approverIds":["` + testApproverA + `","` + testApproverB + `","` + testApproverC + `"]}`
		r := withUser(httptest.NewRequest(http.MethodPatch, "/time-cards/"+testTCID, strings.NewReader(body)))
		r.SetPathValue("id", testTCID)
		w := httptest.NewRecorder()
		h.UpdateTimeCard(w, r)
		assertStatus(t, w, http.StatusOK)
		assertThreeApprovers(t, captured, w)
	})

	t.Run("search passes every approver of every card through", func(t *testing.T) {
		h := NewTimeCardHandler(&mockEntityTimeCardClient{
			searchTimeCardsFn: func(context.Context, []byte) ([]byte, error) {
				return []byte(`{"timeCards":[` + strings.TrimSuffix(strings.TrimPrefix(respBody, `{"timeCard":`), `}`) + `],"total":1}`), nil
			},
		})
		r := withUser(httptest.NewRequest(http.MethodPost, "/time-cards/search", strings.NewReader(`{}`)))
		w := httptest.NewRecorder()
		h.SearchTimeCards(w, r)
		assertStatus(t, w, http.StatusOK)
		if n := strings.Count(w.Body.String(), `"approvers"`) + strings.Count(w.Body.String(), `"id":"`+testApproverC+`"`); n != 2 {
			t.Errorf("search response lost approvers: %s", w.Body.String())
		}
	})
}
