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

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

type patchEntityClient struct {
	fakeFirstAccessUserClient
	reqs []entity.PatchUserMeRequest
	err  error
}

func (f *patchEntityClient) PatchMe(_ context.Context, req entity.PatchUserMeRequest) (entity.PatchUserMeResponse, error) {
	f.reqs = append(f.reqs, req)
	return entity.PatchUserMeResponse{}, f.err
}

func doPatchMe(client *patchEntityClient, body string) *httptest.ResponseRecorder {
	h := NewUserHandler(client, noopSCIMUserClient{}, false)
	r := httptest.NewRequest(http.MethodPatch, "/users/me", strings.NewReader(body)).WithContext(getMeRequest().Context())
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.PatchMe(w, r)
	return w
}

func TestPatchMe_UpdatesTimeZone(t *testing.T) {
	for name, body := range map[string]string{
		"time zone only":         `{"timeZone":"Asia/Colombo"}`,
		"phoneNumber is ignored": `{"phoneNumber":"+15550100000","timeZone":"Asia/Colombo"}`,
		"null phoneNumber":       `{"phoneNumber":null,"timeZone":"Asia/Colombo"}`,
		"non-string phoneNumber": `{"phoneNumber":15550100000,"timeZone":"Asia/Colombo"}`,
	} {
		t.Run(name, func(t *testing.T) {
			client := &patchEntityClient{}

			w := doPatchMe(client, body)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", w.Code, w.Body)
			}
			if got := strings.TrimSpace(w.Body.String()); got != `{"timeZone":"Asia/Colombo"}` {
				t.Fatalf("body = %s", got)
			}
			if len(client.reqs) != 1 || client.reqs[0].TimeZone == nil || *client.reqs[0].TimeZone != "Asia/Colombo" {
				t.Fatalf("entity reqs = %+v", client.reqs)
			}
		})
	}
}

func TestPatchMe_RejectedBeforeAnyUpstreamCall(t *testing.T) {
	for name, tc := range map[string]struct{ body, message string }{
		"empty payload":               {`{}`, "timeZone is required."},
		"phoneNumber alone":           {`{"phoneNumber":"+15550100000"}`, "timeZone is required."},
		"empty time zone":             {`{"timeZone":""}`, "timeZone must not be empty."},
		"whitespace time zone":        {`{"timeZone":"   "}`, "timeZone must not be empty."},
		"empty time zone, with phone": {`{"phoneNumber":"+15550100000","timeZone":""}`, "timeZone must not be empty."},
	} {
		t.Run(name, func(t *testing.T) {
			client := &patchEntityClient{}

			w := doPatchMe(client, tc.body)

			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.message) {
				t.Fatalf("status %d body %s", w.Code, w.Body)
			}
			if len(client.reqs) != 0 {
				t.Fatalf("entity calls = %+v, want none", client.reqs)
			}
		})
	}
}

func TestPatchMe_EntityFailureReturnsError(t *testing.T) {
	client := &patchEntityClient{err: &apierror.Error{StatusCode: http.StatusServiceUnavailable}}

	w := doPatchMe(client, `{"timeZone":"Asia/Colombo"}`)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "Failed to update profile") {
		t.Fatalf("body = %s", w.Body)
	}
}
