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
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/scim"
)

func TestSubmitAnnouncementRequest_ForwardsApproverEmails(t *testing.T) {
	newClient := func() *mockEntityAnnouncementRequestClient {
		return &mockEntityAnnouncementRequestClient{
			getFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"kind":"customer","audienceDefinition":{"scope":"specific","projectIds":["proj-1"]}}`), nil
			},
		}
	}
	submit := func(h *AnnouncementRequestHandler) {
		r := withUser(httptest.NewRequest(http.MethodPost, "/announcement-requests/"+testAnnouncementRequestID+"/submit", nil))
		r.SetPathValue("id", testAnnouncementRequestID)
		w := httptest.NewRecorder()
		h.SubmitAnnouncementRequest(w, r)
		assertStatus(t, w, http.StatusOK)
	}

	t.Run("sends the approvers, without the submitter", func(t *testing.T) {
		client := newClient()
		roles := fakeApproverRoles{members: map[string][]scim.RoleMember{"r": {{Email: "approver@wso2.com"}, {Email: testUser.Email}}}}
		submit(NewAnnouncementRequestHandler(client, nil).WithApproverEmails(NewApproverEmailResolver(roles, []string{"r"})))
		var got struct {
			NotifyEmails []string `json:"notifyEmails"`
		}
		if err := json.Unmarshal(client.gotSubmitBody, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.NotifyEmails) != 1 || got.NotifyEmails[0] != "approver@wso2.com" {
			t.Errorf("notifyEmails = %v", got.NotifyEmails)
		}
	})

	t.Run("the added people are Cc, the email can be turned off and a note is forwarded", func(t *testing.T) {
		roles := fakeApproverRoles{members: map[string][]scim.RoleMember{"r": {{Email: "approver@wso2.com"}}}}
		send := func(body string) approvalEmailFields {
			client := newClient()
			r := withUser(httptest.NewRequest(http.MethodPost, "/announcement-requests/"+testAnnouncementRequestID+"/submit", strings.NewReader(body)))
			r.SetPathValue("id", testAnnouncementRequestID)
			w := httptest.NewRecorder()
			NewAnnouncementRequestHandler(client, nil).WithApproverEmails(NewApproverEmailResolver(roles, []string{"r"})).SubmitAnnouncementRequest(w, r)
			assertStatus(t, w, http.StatusOK)
			var got approvalEmailFields
			if err := json.Unmarshal(client.gotSubmitBody, &got); err != nil {
				t.Fatal(err)
			}
			return got
		}
		got := send(`{"extraRecipients":["friend@wso2.com"],"message":"<p>hi</p>"}`)
		if !got.SendEmail || len(got.NotifyEmails) != 1 || len(got.CCEmails) != 1 || got.CCEmails[0] != "friend@wso2.com" || got.Message != "<p>hi</p>" {
			t.Errorf("forwarded %+v", got)
		}
		got = send(`{"sendEmail":false,"extraRecipients":["friend@wso2.com"],"message":"<p>hi</p>"}`)
		if got.SendEmail || len(got.NotifyEmails) != 0 || len(got.CCEmails) != 0 || got.Message != "" {
			t.Errorf("forwarded %+v", got)
		}
	})

	t.Run("a failed lookup still submits, with an empty list", func(t *testing.T) {
		client := newClient()
		roles := fakeApproverRoles{errFor: map[string]error{"r": errors.New("scim down")}}
		submit(NewAnnouncementRequestHandler(client, nil).WithApproverEmails(NewApproverEmailResolver(roles, []string{"r"})))
		if !strings.Contains(string(client.gotSubmitBody), `"notifyEmails":[]`) {
			t.Errorf("body = %s, want an empty notifyEmails array", client.gotSubmitBody)
		}
	})

	t.Run("no resolver wired still submits", func(t *testing.T) {
		client := newClient()
		submit(NewAnnouncementRequestHandler(client, nil))
		if !strings.Contains(string(client.gotSubmitBody), `"notifyEmails":[]`) {
			t.Errorf("body = %s", client.gotSubmitBody)
		}
	})
}

func TestApproveAnnouncementRequest_EchoesTheSelfApprovalRefusal(t *testing.T) {
	client := &mockEntityAnnouncementRequestClient{
		approveFn: func(context.Context, string, []byte) ([]byte, error) {
			return nil, &apierror.Error{StatusCode: http.StatusForbidden, Body: `{"message":"You cannot approve your own request.","errorCode":"approval_self_decision"}`}
		},
	}
	r := withUser(httptest.NewRequest(http.MethodPost, "/announcement-requests/"+testAnnouncementRequestID+"/approve", nil))
	r.SetPathValue("id", testAnnouncementRequestID)
	w := httptest.NewRecorder()
	NewAnnouncementRequestHandler(client, nil).ApproveAnnouncementRequest(w, r)
	assertStatus(t, w, http.StatusForbidden)
	if !strings.Contains(w.Body.String(), "approval_self_decision") {
		t.Errorf("body = %s, want the error code", w.Body.String())
	}
}
