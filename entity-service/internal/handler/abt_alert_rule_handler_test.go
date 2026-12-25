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
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const abtTestRuleID = "aaaaaaaa-0000-0000-0000-000000000001"

// stubABTAlertRuleService records what the handler passed and answers with err
// when it is set.
type stubABTAlertRuleService struct {
	err    error
	ruleID string
	req    domain.SaveABTAlertRuleRequest
	// creates and updates count the calls, so a refused body can be shown to
	// reach neither.
	creates, updates int
}

func (s *stubABTAlertRuleService) List(context.Context) (domain.ABTAlertRulesResponse, error) {
	return domain.ABTAlertRulesResponse{CanView: true, Rules: []domain.ABTAlertRule{{ID: abtTestRuleID}}}, s.err
}

func (s *stubABTAlertRuleService) Create(_ context.Context, req domain.SaveABTAlertRuleRequest) (domain.ABTAlertRule, error) {
	s.creates++
	s.req = req
	return domain.ABTAlertRule{ID: abtTestRuleID}, s.err
}

func (s *stubABTAlertRuleService) Update(
	_ context.Context, ruleID string, req domain.SaveABTAlertRuleRequest,
) (domain.ABTAlertRule, error) {
	s.updates++
	s.ruleID, s.req = ruleID, req
	return domain.ABTAlertRule{ID: ruleID}, s.err
}

func (s *stubABTAlertRuleService) Delete(_ context.Context, ruleID string) error {
	s.ruleID = ruleID
	return s.err
}

func (s *stubABTAlertRuleService) SendTestCard(_ context.Context, ruleID string) (domain.ABTAlertTestCardResponse, error) {
	s.ruleID = ruleID
	return domain.ABTAlertTestCardResponse{LastTestStatus: "delivered", LastTestAt: time.Unix(0, 0).UTC()}, s.err
}

func (s *stubABTAlertRuleService) Runtime(context.Context) (domain.ABTAlertRuntime, error) {
	return domain.ABTAlertRuntime{Rules: []domain.ABTAlertRuntimeRule{{ID: abtTestRuleID}}}, s.err
}

// abtRequest builds a request with the route's {ruleId} set, as the mux does.
func abtRequest(method, body string) *http.Request {
	req := httptest.NewRequest(method, "/team-schedule/abt-alerts/rules", strings.NewReader(body))
	req.SetPathValue("ruleId", abtTestRuleID)
	return req
}

func TestABTAlertRuleHandler_Routes(t *testing.T) {
	cases := []struct {
		name, method, body string
		call               func(*ABTAlertRuleHandler) http.HandlerFunc
		want               int
		wantBody           string
	}{
		{"list", http.MethodGet, "", func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.ListRules },
			http.StatusOK, `"canView":true`},
		{"create", http.MethodPost, `{"teamKey":"draco","options":[{"kind":"case_new"}],"webhookUrl":"u"}`,
			func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.CreateRule }, http.StatusCreated, abtTestRuleID},
		{"update", http.MethodPatch, `{"teamKey":""}`,
			func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.UpdateRule }, http.StatusOK, abtTestRuleID},
		{"delete", http.MethodDelete, "", func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.DeleteRule },
			http.StatusNoContent, ""},
		{"test card", http.MethodPost, "", func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.SendTestCard },
			http.StatusOK, `"lastTestStatus":"delivered"`},
		{"runtime", http.MethodGet, "", func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.GetRuntime },
			http.StatusOK, abtTestRuleID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubABTAlertRuleService{}
			rec := httptest.NewRecorder()
			tc.call(NewABTAlertRuleHandler(svc))(rec, abtRequest(tc.method, tc.body))
			if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("got %d %s, want %d with %q", rec.Code, rec.Body.String(), tc.want, tc.wantBody)
			}
			if tc.method != http.MethodGet && tc.name != "create" && svc.ruleID != abtTestRuleID {
				t.Errorf("service got ruleId %q, want the path's", svc.ruleID)
			}
		})
	}
}

// The body reaches the service as sent: a PATCH's absent field stays nil and
// an empty teamKey (every ABT) stays a set, empty string.
func TestABTAlertRuleHandler_UpdatePassesPresence(t *testing.T) {
	svc := &stubABTAlertRuleService{}
	rec := httptest.NewRecorder()
	NewABTAlertRuleHandler(svc).UpdateRule(rec, abtRequest(http.MethodPatch, `{"teamKey":""}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if svc.req.TeamKey == nil || *svc.req.TeamKey != "" || svc.req.Options != nil || svc.req.WebhookURL != nil ||
		svc.req.NoABT != nil {
		t.Errorf("service got %+v, want only an empty teamKey", svc.req)
	}
}

// noAbt reaches the service as sent, true or false, and stays nil when absent.
func TestABTAlertRuleHandler_PassesNoABT(t *testing.T) {
	for body, want := range map[string]bool{`{"noAbt":true}`: true, `{"noAbt":false,"teamKey":"draco"}`: false} {
		svc := &stubABTAlertRuleService{}
		rec := httptest.NewRecorder()
		NewABTAlertRuleHandler(svc).UpdateRule(rec, abtRequest(http.MethodPatch, body))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d %s", body, rec.Code, rec.Body.String())
		}
		if svc.req.NoABT == nil || *svc.req.NoABT != want {
			t.Errorf("%s: service got noAbt %v, want %v", body, svc.req.NoABT, want)
		}
	}
}

// A body with a field the request does not have, or that is not JSON, is
// refused before the service sees it.
func TestABTAlertRuleHandler_RefusesBadBodies(t *testing.T) {
	for name, body := range map[string]string{
		"unknown field":                `{"teamKey":"draco","webhook":"u"}`,
		"not JSON":                     `{`,
		"expectedUpdatedOn not a time": `{"teamKey":"draco","expectedUpdatedOn":"yesterday"}`,
	} {
		for _, route := range []struct {
			method string
			call   func(*ABTAlertRuleHandler) http.HandlerFunc
		}{
			{http.MethodPost, func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.CreateRule }},
			{http.MethodPatch, func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.UpdateRule }},
		} {
			svc := &stubABTAlertRuleService{}
			rec := httptest.NewRecorder()
			route.call(NewABTAlertRuleHandler(svc))(rec, abtRequest(route.method, body))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s %s: got %d, want 400", route.method, name, rec.Code)
			}
			if svc.creates != 0 || svc.updates != 0 {
				t.Errorf("%s %s: the service was called (%d creates, %d updates)", route.method, name, svc.creates, svc.updates)
			}
		}
	}
}

// Service errors map to their status, and an unexpected one is a generic 500
// that does not echo its text.
func TestABTAlertRuleHandler_ServiceErrors(t *testing.T) {
	routes := map[string]struct {
		method, body string
		call         func(*ABTAlertRuleHandler) http.HandlerFunc
	}{
		"list":      {http.MethodGet, "", func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.ListRules }},
		"create":    {http.MethodPost, `{"teamKey":"draco"}`, func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.CreateRule }},
		"update":    {http.MethodPatch, `{"teamKey":"draco"}`, func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.UpdateRule }},
		"delete":    {http.MethodDelete, "", func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.DeleteRule }},
		"test card": {http.MethodPost, "", func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.SendTestCard }},
		"runtime":   {http.MethodGet, "", func(h *ABTAlertRuleHandler) http.HandlerFunc { return h.GetRuntime }},
	}
	errs := []struct {
		err  error
		want int
	}{
		{&apierror.ValidationError{Msg: "pick at least one alert"}, http.StatusBadRequest},
		{&apierror.ForbiddenError{Msg: "no"}, http.StatusForbidden},
		{&apierror.NotFoundError{Msg: "no such ABT case alert space"}, http.StatusNotFound},
		{&apierror.ConflictError{Msg: "no webhook"}, http.StatusConflict},
		{&apierror.TooManyRequestsError{Msg: "wait"}, http.StatusTooManyRequests},
		{errors.New("select abt_alert_rule: connection refused"), http.StatusInternalServerError},
	}
	for name, route := range routes {
		for _, e := range errs {
			rec := httptest.NewRecorder()
			route.call(NewABTAlertRuleHandler(&stubABTAlertRuleService{err: e.err}))(rec, abtRequest(route.method, route.body))
			if rec.Code != e.want {
				t.Errorf("%s, %v: got %d, want %d", name, e.err, rec.Code, e.want)
			}
			if e.want == http.StatusInternalServerError && strings.Contains(rec.Body.String(), "abt_alert_rule") {
				t.Errorf("%s: a 500 echoed the internal error: %s", name, rec.Body.String())
			}
		}
	}
}

// expectedUpdatedOn reaches the service as the instant sent, and stays nil when
// absent.
func TestABTAlertRuleHandler_PassesExpectedUpdatedOn(t *testing.T) {
	svc := &stubABTAlertRuleService{}
	rec := httptest.NewRecorder()
	NewABTAlertRuleHandler(svc).UpdateRule(rec, abtRequest(http.MethodPatch,
		`{"teamKey":"draco","expectedUpdatedOn":"2026-11-18T10:00:00.123456Z"}`))
	if rec.Code != http.StatusOK || svc.updates != 1 {
		t.Fatalf("got %d %s after %d updates", rec.Code, rec.Body.String(), svc.updates)
	}
	want := time.Date(2026, 11, 18, 10, 0, 0, 123456000, time.UTC)
	if svc.req.ExpectedUpdatedOn == nil || !svc.req.ExpectedUpdatedOn.Equal(want) {
		t.Errorf("service got expectedUpdatedOn %v, want %v", svc.req.ExpectedUpdatedOn, want)
	}
	svc = &stubABTAlertRuleService{}
	NewABTAlertRuleHandler(svc).UpdateRule(httptest.NewRecorder(), abtRequest(http.MethodPatch, `{"teamKey":"draco"}`))
	if svc.req.ExpectedUpdatedOn != nil {
		t.Errorf("service got expectedUpdatedOn %v for a body without it", svc.req.ExpectedUpdatedOn)
	}
}
