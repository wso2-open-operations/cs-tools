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

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

type fakeCallAlertStopClient struct {
	calls      int
	body       string
	targetType string
	err        error
}

func (f *fakeCallAlertStopClient) GetCallAlertStopPermission(_ context.Context, targetType string) ([]byte, error) {
	f.calls++
	f.targetType = targetType
	return []byte(`{"canStop":true}`), f.err
}

func (f *fakeCallAlertStopClient) StopCallAlerts(_ context.Context, body []byte) ([]byte, error) {
	f.calls++
	f.body = string(body)
	return []byte(`{"id":"s1","status":"sent"}`), f.err
}

func (f *fakeCallAlertStopClient) ListCallAlertChains(_ context.Context, targetType, targetID string) ([]byte, error) {
	f.calls++
	f.body = targetType + ":" + targetID
	return []byte(`{"chains":[]}`), f.err
}

func stopRequest(method, body string, signedIn bool) *http.Request {
	r := httptest.NewRequest(method, "/call-alert-stops", strings.NewReader(body))
	if signedIn {
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{UserID: "u1", Email: "lead@example.com"}))
	}
	return r
}

const stopBody = `{"targetType":"case","targetId":"3f1c2b3a-1111-4c2d-9e8f-000000000001","reason":"opened by mistake"}`

func TestCallAlertStops_PassThrough(t *testing.T) {
	c := &fakeCallAlertStopClient{}
	h := NewCallAlertStopHandler(c)

	w := httptest.NewRecorder()
	h.GetPermission(w, stopRequest(http.MethodGet, "", true))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"canStop":true`) {
		t.Fatalf("permission: %d %s", w.Code, w.Body.String())
	}

	// The target type reaches entity-service, which answers for that kind:
	// a case's calls are CRE's, an incident's SRE's.
	for _, typ := range []string{"case", "incident", "git_issue", "mail_alert"} {
		w = httptest.NewRecorder()
		r := stopRequest(http.MethodGet, "", true)
		r.URL.RawQuery = "targetType=" + typ
		h.GetPermission(w, r)
		if w.Code != http.StatusOK || c.targetType != typ {
			t.Fatalf("permission for %s: %d, forwarded %q", typ, w.Code, c.targetType)
		}
	}

	w = httptest.NewRecorder()
	h.Stop(w, stopRequest(http.MethodPost, stopBody, true))
	if w.Code != http.StatusAccepted || c.body != stopBody || !strings.Contains(w.Body.String(), `"status":"sent"`) {
		t.Fatalf("stop: %d %s (forwarded %q)", w.Code, w.Body.String(), c.body)
	}
}

func TestCallAlertStops_RefusesWithoutCallingUpstream(t *testing.T) {
	for name, tc := range map[string]struct {
		body     string
		signedIn bool
		want     int
	}{
		"anonymous":   {stopBody, false, http.StatusUnauthorized},
		"not JSON":    {"stop", true, http.StatusBadRequest},
		"not object":  {`["case"]`, true, http.StatusBadRequest},
		"null object": {`null`, true, http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			c := &fakeCallAlertStopClient{}
			w := httptest.NewRecorder()
			NewCallAlertStopHandler(c).Stop(w, stopRequest(http.MethodPost, tc.body, tc.signedIn))
			if w.Code != tc.want || c.calls != 0 {
				t.Fatalf("status %d (want %d), upstream calls %d", w.Code, tc.want, c.calls)
			}
		})
	}
	w := httptest.NewRecorder()
	c := &fakeCallAlertStopClient{}
	NewCallAlertStopHandler(c).GetPermission(w, stopRequest(http.MethodGet, "", false))
	if w.Code != http.StatusUnauthorized || c.calls != 0 {
		t.Fatalf("anonymous permission: %d, calls %d", w.Code, c.calls)
	}
	w = httptest.NewRecorder()
	r := stopRequest(http.MethodGet, "", true)
	r.URL.RawQuery = "targetType=problem%26x%3D1"
	NewCallAlertStopHandler(c).GetPermission(w, r)
	if w.Code != http.StatusBadRequest || c.calls != 0 {
		t.Fatalf("unknown target type: %d, calls %d", w.Code, c.calls)
	}
}

// The entity service's refusal reasons reach the dialog: a 400 (the reason is
// too short) and a 403 (not allowed to stop calls).
func TestCallAlertStops_ShowsTheRefusalReason(t *testing.T) {
	for _, tc := range []struct {
		status int
		msg    string
	}{
		{http.StatusBadRequest, "reason must be 3 to 500 characters"},
		{http.StatusForbidden, "only a portal admin, a CRE, SRE or SME rota admin, or the CRE or CS head can stop call alerts"},
	} {
		c := &fakeCallAlertStopClient{err: &apierror.Error{StatusCode: tc.status, Body: `{"message":"` + tc.msg + `"}`}}
		w := httptest.NewRecorder()
		NewCallAlertStopHandler(c).Stop(w, stopRequest(http.MethodPost, stopBody, true))
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.msg) {
			t.Fatalf("%d: got %d %s", tc.status, w.Code, w.Body.String())
		}
	}
}

// The Call alerts tab: the chains are read through, after the target is
// checked here.
func TestCallAlertChains_List(t *testing.T) {
	const id = "3f1c2b3a-1111-4c2d-9e8f-000000000001"
	chainsReq := func(query string, signedIn bool) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/call-alert-chains?"+query, nil)
		if signedIn {
			r = r.WithContext(middleware.WithUserInfo(r.Context(), &middleware.UserInfo{UserID: "u1", Email: "admin@example.com"}))
		}
		return r
	}
	c := &fakeCallAlertStopClient{}
	w := httptest.NewRecorder()
	NewCallAlertStopHandler(c).ListChains(w, chainsReq("targetType=incident&targetId="+id, true))
	if w.Code != http.StatusOK || c.body != "incident:"+id || !strings.Contains(w.Body.String(), `"chains"`) {
		t.Fatalf("list: %d %s (forwarded %q)", w.Code, w.Body.String(), c.body)
	}
	for name, tc := range map[string]struct {
		query    string
		signedIn bool
		want     int
	}{
		"anonymous":     {"targetType=case&targetId=" + id, false, http.StatusUnauthorized},
		"no type":       {"targetId=" + id, true, http.StatusBadRequest},
		"git issue":     {"targetType=git_issue&targetId=" + id, true, http.StatusBadRequest},
		"not a UUID":    {"targetType=case&targetId=CS0001", true, http.StatusBadRequest},
		"injected path": {"targetType=case&targetId=" + id + "%26x%3D1", true, http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			c := &fakeCallAlertStopClient{}
			w := httptest.NewRecorder()
			NewCallAlertStopHandler(c).ListChains(w, chainsReq(tc.query, tc.signedIn))
			if w.Code != tc.want || c.calls != 0 {
				t.Fatalf("status %d (want %d), upstream calls %d", w.Code, tc.want, c.calls)
			}
		})
	}
	// Not allowed: the entity service's 403 is passed on.
	c = &fakeCallAlertStopClient{err: &apierror.Error{StatusCode: http.StatusForbidden, Body: `{"message":"no"}`}}
	w = httptest.NewRecorder()
	NewCallAlertStopHandler(c).ListChains(w, chainsReq("targetType=case&targetId="+id, true))
	if w.Code != http.StatusForbidden {
		t.Fatalf("refused list: %d", w.Code)
	}
}
