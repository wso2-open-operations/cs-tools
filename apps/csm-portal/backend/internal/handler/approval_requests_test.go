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

const testApprovalID = "5b0f3d62-8a64-4f55-9d7e-3a1d7b2f9c10"

type fakeApprovalClient struct {
	createBody, searchBody, approveBody, rejectBody []byte
	gotID                                           string
	cancelled                                       bool
	err                                             error
	resp                                            []byte
}

func (f *fakeApprovalClient) reply() ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.resp != nil {
		return f.resp, nil
	}
	return []byte(`{"id":"` + testApprovalID + `"}`), nil
}

func (f *fakeApprovalClient) CreateApprovalRequest(_ context.Context, b []byte) ([]byte, error) {
	f.createBody = b
	return f.reply()
}
func (f *fakeApprovalClient) GetApprovalRequest(_ context.Context, id string) ([]byte, error) {
	f.gotID = id
	return f.reply()
}
func (f *fakeApprovalClient) SearchApprovalRequests(_ context.Context, b []byte) ([]byte, error) {
	f.searchBody = b
	return f.reply()
}
func (f *fakeApprovalClient) ApproveApprovalRequest(_ context.Context, id string, b []byte) ([]byte, error) {
	f.gotID, f.approveBody = id, b
	return f.reply()
}
func (f *fakeApprovalClient) RejectApprovalRequest(_ context.Context, id string, b []byte) ([]byte, error) {
	f.gotID, f.rejectBody = id, b
	return f.reply()
}
func (f *fakeApprovalClient) CancelApprovalRequest(_ context.Context, id string) ([]byte, error) {
	f.gotID, f.cancelled = id, true
	return f.reply()
}

type fakeApproverRoles struct {
	members map[string][]scim.RoleMember
	errFor  map[string]error
}

func (f fakeApproverRoles) GetRole(_ context.Context, id string) ([]scim.RoleMember, error) {
	if err := f.errFor[id]; err != nil {
		return nil, err
	}
	return f.members[id], nil
}

func approvalRequest(method, target, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	r.SetPathValue("id", testApprovalID)
	return withUser(r)
}

func TestApproverEmailResolver(t *testing.T) {
	roles := fakeApproverRoles{
		members: map[string][]scim.RoleMember{
			"role-a": {{Email: "one@wso2.com"}, {Email: "Agent@Wso2.com"}, {Email: "not an address"}, {Email: ""}},
			"role-b": {{Email: "ONE@wso2.com"}, {Email: "two@wso2.com"}},
		},
	}
	t.Run("merges roles, de-duplicates and leaves out the requester", func(t *testing.T) {
		got := NewApproverEmailResolver(roles, []string{"role-a", "role-b"}).Resolve(context.Background(), "agent@wso2.com")
		if len(got) != 2 || got[0] != "one@wso2.com" || got[1] != "two@wso2.com" {
			t.Fatalf("Resolve = %v, want [one two]", got)
		}
	})
	t.Run("no role configured resolves to nobody", func(t *testing.T) {
		if got := NewApproverEmailResolver(roles, nil).Resolve(context.Background(), ""); got != nil {
			t.Fatalf("Resolve = %v, want nil", got)
		}
		var nilResolver *ApproverEmailResolver
		if got := nilResolver.Resolve(context.Background(), ""); got != nil {
			t.Fatalf("nil resolver = %v, want nil", got)
		}
	})
	t.Run("a failing role does not hide the members of another", func(t *testing.T) {
		failing := fakeApproverRoles{members: roles.members, errFor: map[string]error{"role-a": errors.New("boom")}}
		got := NewApproverEmailResolver(failing, []string{"role-a", "role-b"}).Resolve(context.Background(), "")
		if len(got) != 2 {
			t.Fatalf("Resolve = %v, want the two members of role-b", got)
		}
	})
	t.Run("a cap of the entity-service limit", func(t *testing.T) {
		var many []scim.RoleMember
		for i := 0; i < maxApproverEmails+10; i++ {
			many = append(many, scim.RoleMember{Email: "user" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "@wso2.com"})
		}
		got := NewApproverEmailResolver(fakeApproverRoles{members: map[string][]scim.RoleMember{"r": many}}, []string{"r"}).Resolve(context.Background(), "")
		if len(got) != maxApproverEmails {
			t.Fatalf("len = %d, want %d", len(got), maxApproverEmails)
		}
	})
}

func TestCreateApprovalRequest(t *testing.T) {
	roles := fakeApproverRoles{members: map[string][]scim.RoleMember{"r": {{Email: "approver@wso2.com"}, {Email: testUser.Email}}}}
	newHandler := func(c *fakeApprovalClient) *ApprovalRequestHandler {
		return NewApprovalRequestHandler(c, NewApproverEmailResolver(roles, []string{"r"}))
	}
	valid := `{"entityType":"banner","entityId":"` + testApprovalID + `","title":" Planned maintenance "}`

	t.Run("forwards the banner request with the approvers, not the requester", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		newHandler(c).CreateApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests", valid))
		assertStatus(t, w, http.StatusCreated)
		var got struct {
			EntityType   string   `json:"entityType"`
			EntityID     string   `json:"entityId"`
			Title        string   `json:"title"`
			NotifyEmails []string `json:"notifyEmails"`
		}
		if err := json.Unmarshal(c.createBody, &got); err != nil {
			t.Fatal(err)
		}
		if got.EntityType != "banner" || got.EntityID != testApprovalID || got.Title != "Planned maintenance" {
			t.Errorf("forwarded %+v", got)
		}
		if len(got.NotifyEmails) != 1 || got.NotifyEmails[0] != "approver@wso2.com" {
			t.Errorf("notifyEmails = %v, want only the approver", got.NotifyEmails)
		}
	})

	t.Run("no approvers configured still creates the request with an empty list", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		NewApprovalRequestHandler(c, nil).CreateApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests", valid))
		assertStatus(t, w, http.StatusCreated)
		if !strings.Contains(string(c.createBody), `"notifyEmails":[]`) {
			t.Errorf("body = %s, want an empty notifyEmails array", c.createBody)
		}
	})

	t.Run("the added people are Cc, the approvers To, and the note is forwarded", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		body := `{"entityType":"banner","entityId":"` + testApprovalID + `","extraRecipients":["Friend@wso2.com","approver@wso2.com"],"message":" <p>Look at the dates</p> "}`
		newHandler(c).CreateApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests", body))
		assertStatus(t, w, http.StatusCreated)
		var got approvalEmailFields
		if err := json.Unmarshal(c.createBody, &got); err != nil {
			t.Fatal(err)
		}
		if !got.SendEmail || len(got.NotifyEmails) != 1 || got.NotifyEmails[0] != "approver@wso2.com" {
			t.Errorf("sendEmail %v, to %v", got.SendEmail, got.NotifyEmails)
		}
		if len(got.CCEmails) != 1 || got.CCEmails[0] != "Friend@wso2.com" {
			t.Errorf("cc = %v, want only the added person (not an approver)", got.CCEmails)
		}
		if got.Message != "<p>Look at the dates</p>" {
			t.Errorf("message = %q", got.Message)
		}
	})

	t.Run("with the email off nobody is named and the note is dropped", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		body := `{"entityType":"banner","entityId":"` + testApprovalID + `","sendEmail":false,"extraRecipients":["friend@wso2.com"],"message":"<p>x</p>"}`
		newHandler(c).CreateApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests", body))
		assertStatus(t, w, http.StatusCreated)
		var got approvalEmailFields
		if err := json.Unmarshal(c.createBody, &got); err != nil {
			t.Fatal(err)
		}
		if got.SendEmail || len(got.NotifyEmails) != 0 || len(got.CCEmails) != 0 || got.Message != "" {
			t.Errorf("forwarded %+v", got)
		}
		if !strings.Contains(string(c.createBody), `"sendEmail":false`) {
			t.Errorf("body = %s, want sendEmail false spelled out", c.createBody)
		}
	})

	t.Run("a message that is too long is refused", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		body := `{"entityType":"banner","entityId":"` + testApprovalID + `","message":"` + strings.Repeat("x", maxApprovalMessageRunes+1) + `"}`
		newHandler(c).CreateApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests", body))
		assertStatus(t, w, http.StatusBadRequest)
		if c.createBody != nil {
			t.Error("entity-service was called")
		}
	})

	t.Run("an announcement is not created here", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		newHandler(c).CreateApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests", `{"entityType":"announcement","entityId":"`+testApprovalID+`"}`))
		assertStatus(t, w, http.StatusBadRequest)
		if c.createBody != nil {
			t.Error("entity-service was called")
		}
	})

	for name, body := range map[string]string{
		"unknown field":   `{"entityType":"banner","entityId":"` + testApprovalID + `","status":"approved"}`,
		"bad entity id":   `{"entityType":"banner","entityId":"nope"}`,
		"trailing data":   valid + valid,
		"title too long":  `{"entityType":"banner","entityId":"` + testApprovalID + `","title":"` + strings.Repeat("x", 201) + `"}`,
		"not an object":   `[]`,
		"requester field": `{"entityType":"banner","entityId":"` + testApprovalID + `","requestedBy":"someone@wso2.com"}`,
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			c := &fakeApprovalClient{}
			w := httptest.NewRecorder()
			newHandler(c).CreateApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests", body))
			assertStatus(t, w, http.StatusBadRequest)
			if c.createBody != nil {
				t.Error("entity-service was called")
			}
		})
	}

	t.Run("echoes a refusal the admin can act on", func(t *testing.T) {
		c := &fakeApprovalClient{err: &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"An approval request is already pending for this banner.","errorCode":"approval_already_pending"}`}}
		w := httptest.NewRecorder()
		newHandler(c).CreateApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests", valid))
		assertStatus(t, w, http.StatusConflict)
		if !strings.Contains(w.Body.String(), "already pending") || !strings.Contains(w.Body.String(), "approval_already_pending") {
			t.Errorf("body = %s", w.Body.String())
		}
	})

	t.Run("requires a signed-in caller", func(t *testing.T) {
		w := httptest.NewRecorder()
		newHandler(&fakeApprovalClient{}).CreateApprovalRequest(w, httptest.NewRequest(http.MethodPost, "/approval-requests", strings.NewReader(valid)))
		assertStatus(t, w, http.StatusUnauthorized)
	})
}

func TestListApprovalRequests(t *testing.T) {
	t.Run("turns the query into the search body", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		r := withUser(httptest.NewRequest(http.MethodGet,
			"/approval-requests?status=pending,approved&status=rejected&entityType=banner&entityId="+testApprovalID+"&limit=10&offset=20", nil))
		NewApprovalRequestHandler(c, nil).ListApprovalRequests(w, r)
		assertStatus(t, w, http.StatusOK)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Error("a list must not be cached")
		}
		var got struct {
			Statuses   []string `json:"statuses"`
			EntityType string   `json:"entityType"`
			EntityID   string   `json:"entityId"`
			Limit      int      `json:"limit"`
			Offset     int      `json:"offset"`
		}
		if err := json.Unmarshal(c.searchBody, &got); err != nil {
			t.Fatal(err)
		}
		if strings.Join(got.Statuses, ",") != "pending,approved,rejected" || got.EntityType != "banner" || got.EntityID != testApprovalID || got.Limit != 10 || got.Offset != 20 {
			t.Errorf("search body = %s", c.searchBody)
		}
	})
	for _, q := range []string{"status=done", "entityType=case", "entityId=x", "limit=0", "limit=51", "limit=a", "offset=-1"} {
		t.Run("refuses "+q, func(t *testing.T) {
			c := &fakeApprovalClient{}
			w := httptest.NewRecorder()
			NewApprovalRequestHandler(c, nil).ListApprovalRequests(w, withUser(httptest.NewRequest(http.MethodGet, "/approval-requests?"+q, nil)))
			assertStatus(t, w, http.StatusBadRequest)
			if c.searchBody != nil {
				t.Error("entity-service was called")
			}
		})
	}
	t.Run("an upstream failure is generic", func(t *testing.T) {
		c := &fakeApprovalClient{err: &apierror.Error{StatusCode: http.StatusInternalServerError, Body: `{"message":"pq: secret detail"}`}}
		w := httptest.NewRecorder()
		NewApprovalRequestHandler(c, nil).ListApprovalRequests(w, withUser(httptest.NewRequest(http.MethodGet, "/approval-requests", nil)))
		assertStatus(t, w, http.StatusInternalServerError)
		if strings.Contains(w.Body.String(), "secret") {
			t.Errorf("upstream detail leaked: %s", w.Body.String())
		}
	})
}

func TestGetApprovalRequest(t *testing.T) {
	c := &fakeApprovalClient{}
	h := NewApprovalRequestHandler(c, nil)
	w := httptest.NewRecorder()
	h.GetApprovalRequest(w, approvalRequest(http.MethodGet, "/approval-requests/x", ""))
	assertStatus(t, w, http.StatusOK)
	if c.gotID != testApprovalID {
		t.Errorf("id = %q", c.gotID)
	}
	r := withUser(httptest.NewRequest(http.MethodGet, "/approval-requests/x", nil))
	r.SetPathValue("id", "not-a-uuid")
	w = httptest.NewRecorder()
	h.GetApprovalRequest(w, r)
	assertStatus(t, w, http.StatusBadRequest)

	c.err = &apierror.Error{StatusCode: http.StatusNotFound}
	w = httptest.NewRecorder()
	h.GetApprovalRequest(w, approvalRequest(http.MethodGet, "/approval-requests/x", ""))
	assertStatus(t, w, http.StatusNotFound)
}

func TestDecideApprovalRequest(t *testing.T) {
	t.Run("approve with no body", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		NewApprovalRequestHandler(c, nil).ApproveApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests/x/approve", ""))
		assertStatus(t, w, http.StatusOK)
		if c.gotID != testApprovalID || string(c.approveBody) != `{}` {
			t.Errorf("id %q body %s", c.gotID, c.approveBody)
		}
	})
	t.Run("approve with a note", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		NewApprovalRequestHandler(c, nil).ApproveApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests/x/approve", `{"note":" ok "}`))
		assertStatus(t, w, http.StatusOK)
		if string(c.approveBody) != `{"note":"ok"}` {
			t.Errorf("body %s", c.approveBody)
		}
	})
	t.Run("reject needs a reason", func(t *testing.T) {
		for _, body := range []string{"", `{}`, `{"note":"   "}`} {
			c := &fakeApprovalClient{}
			w := httptest.NewRecorder()
			NewApprovalRequestHandler(c, nil).RejectApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests/x/reject", body))
			assertStatus(t, w, http.StatusBadRequest)
			if c.rejectBody != nil {
				t.Errorf("body %q reached entity-service", body)
			}
		}
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		NewApprovalRequestHandler(c, nil).RejectApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests/x/reject", `{"note":"wrong date"}`))
		assertStatus(t, w, http.StatusOK)
		if string(c.rejectBody) != `{"note":"wrong date"}` {
			t.Errorf("body %s", c.rejectBody)
		}
	})
	t.Run("a note over the limit is refused", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		NewApprovalRequestHandler(c, nil).ApproveApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests/x/approve", `{"note":"`+strings.Repeat("n", 2001)+`"}`))
		assertStatus(t, w, http.StatusBadRequest)
	})
	t.Run("the self decision refusal reaches the approver with its code", func(t *testing.T) {
		c := &fakeApprovalClient{err: &apierror.Error{StatusCode: http.StatusForbidden, Body: `{"message":"You cannot decide your own request.","errorCode":"approval_self_decision"}`}}
		w := httptest.NewRecorder()
		NewApprovalRequestHandler(c, nil).ApproveApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests/x/approve", ""))
		assertStatus(t, w, http.StatusForbidden)
		if !strings.Contains(w.Body.String(), "approval_self_decision") {
			t.Errorf("body = %s, want the error code", w.Body.String())
		}
	})
	t.Run("an already decided request is a 409 with its reason", func(t *testing.T) {
		c := &fakeApprovalClient{err: &apierror.Error{StatusCode: http.StatusConflict, Body: `{"message":"Only a pending request can be decided."}`}}
		w := httptest.NewRecorder()
		NewApprovalRequestHandler(c, nil).RejectApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests/x/reject", `{"note":"no"}`))
		assertStatus(t, w, http.StatusConflict)
		if !strings.Contains(w.Body.String(), "Only a pending request") {
			t.Errorf("body = %s", w.Body.String())
		}
	})
	t.Run("cancel", func(t *testing.T) {
		c := &fakeApprovalClient{}
		w := httptest.NewRecorder()
		NewApprovalRequestHandler(c, nil).CancelApprovalRequest(w, approvalRequest(http.MethodPost, "/approval-requests/x/cancel", ""))
		assertStatus(t, w, http.StatusOK)
		if !c.cancelled || c.gotID != testApprovalID {
			t.Errorf("cancelled=%v id=%q", c.cancelled, c.gotID)
		}
	})
}
