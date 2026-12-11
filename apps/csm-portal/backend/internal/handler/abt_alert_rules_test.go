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
	"reflect"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

type fakeABTAlertRuleClient struct{ fakeCaseAlertClient }

func (f *fakeABTAlertRuleClient) ListABTAlertRules(context.Context) ([]byte, error) {
	return f.record("list", "", nil)
}
func (f *fakeABTAlertRuleClient) CreateABTAlertRule(_ context.Context, b []byte) ([]byte, error) {
	return f.record("create", "", b)
}
func (f *fakeABTAlertRuleClient) UpdateABTAlertRule(_ context.Context, id string, b []byte) ([]byte, error) {
	return f.record("update", id, b)
}
func (f *fakeABTAlertRuleClient) DeleteABTAlertRule(_ context.Context, id string) ([]byte, error) {
	return f.record("delete", id, nil)
}
func (f *fakeABTAlertRuleClient) TestABTAlertRule(_ context.Context, id string) ([]byte, error) {
	return f.record("test", id, nil)
}

const (
	abtRuleID      = "33333333-3333-3333-3333-333333333333"
	abtTestWebhook = "https://chat.googleapis.com/v1/spaces/AAAA/messages?key=k&token=t"
)

func TestABTAlertRules_ForwardsKnownFieldsOnly(t *testing.T) {
	cases := []struct {
		name   string
		call   func(*ABTAlertRulesHandler) http.HandlerFunc
		req    *http.Request
		status int
		op, id string
		body   map[string]any
	}{
		{"list", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.ListABTAlertRules },
			caseAlertRequest(http.MethodGet, "/x", ""), http.StatusOK, "list", "", nil},
		{"create drops unknown fields", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x", `{"teamKey":"draco","options":[`+
				`{"kind":"case_new","severities":["S0"],"slaLevels":[],"extra":1},`+
				`{"kind":"case_sla","severities":[],"slaLevels":[75,100]}],`+
				`"webhookUrl":"`+abtTestWebhook+`","createdBy":"someone else"}`),
			http.StatusCreated, "create", "", map[string]any{
				"teamKey": "draco", "webhookUrl": abtTestWebhook, "options": []any{
					map[string]any{"kind": "case_new", "severities": []any{"S0"}, "slaLevels": []any{}},
					map[string]any{"kind": "case_sla", "severities": []any{}, "slaLevels": []any{float64(75), float64(100)}},
				},
			}},
		{"create for every ABT", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x",
				`{"teamKey":"","options":[{"kind":"escalation"}],"webhookUrl":"`+abtTestWebhook+`"}`),
			http.StatusCreated, "create", "", map[string]any{
				"teamKey":    "",
				"options":    []any{map[string]any{"kind": "escalation", "severities": nil, "slaLevels": nil}},
				"webhookUrl": abtTestWebhook,
			}},
		{"create for no ABT", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x",
				`{"noAbt":true,"options":[{"kind":"case_new"}],"webhookUrl":"`+abtTestWebhook+`"}`),
			http.StatusCreated, "create", "", map[string]any{
				"noAbt":      true,
				"options":    []any{map[string]any{"kind": "case_new", "severities": nil, "slaLevels": nil}},
				"webhookUrl": abtTestWebhook,
			}},
		{"create for no ABT with an empty team key", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x",
				`{"noAbt":true,"teamKey":"","options":[{"kind":"case_new"}],"webhookUrl":"`+abtTestWebhook+`"}`),
			http.StatusCreated, "create", "", map[string]any{
				"noAbt": true, "teamKey": "",
				"options":    []any{map[string]any{"kind": "case_new", "severities": nil, "slaLevels": nil}},
				"webhookUrl": abtTestWebhook,
			}},
		{"change to no ABT", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"noAbt":true}`, "ruleId", abtRuleID),
			http.StatusOK, "update", abtRuleID, map[string]any{"noAbt": true}},
		{"change from no ABT to a team keeps noAbt false", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"noAbt":false,"teamKey":"draco"}`, "ruleId", abtRuleID),
			http.StatusOK, "update", abtRuleID, map[string]any{"noAbt": false, "teamKey": "draco"}},
		{"change with three SLA levels of the person's choice",
			func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x",
				`{"options":[{"kind":"case_sla","slaLevels":[25,90,100]}]}`, "ruleId", abtRuleID),
			http.StatusOK, "update", abtRuleID, map[string]any{"options": []any{map[string]any{
				"kind": "case_sla", "severities": nil,
				"slaLevels": []any{float64(25), float64(90), float64(100)}}}}},
		// 0152 makes a key from the lower-cased name, spaces kept.
		{"a team key with a space", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"teamKey":"team draco"}`, "ruleId", abtRuleID),
			http.StatusOK, "update", abtRuleID, map[string]any{"teamKey": "team draco"}},
		{"change passes expectedUpdatedOn as sent", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x",
				`{"options":[{"kind":"case_new"}],"expectedUpdatedOn":"2026-11-18T10:00:00.123456+05:30"}`, "ruleId", abtRuleID),
			http.StatusOK, "update", abtRuleID, map[string]any{
				"options":           []any{map[string]any{"kind": "case_new", "severities": nil, "slaLevels": nil}},
				"expectedUpdatedOn": "2026-11-18T10:00:00.123456+05:30"}},
		{"create drops expectedUpdatedOn", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x", `{"teamKey":"draco","options":[{"kind":"case_new"}],`+
				`"webhookUrl":"`+abtTestWebhook+`","expectedUpdatedOn":"2026-11-18T10:00:00Z"}`),
			http.StatusCreated, "create", "", map[string]any{
				"teamKey":    "draco",
				"options":    []any{map[string]any{"kind": "case_new", "severities": nil, "slaLevels": nil}},
				"webhookUrl": abtTestWebhook,
			}},
		{"create drops a garbled expectedUpdatedOn", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x", `{"teamKey":"draco","options":[{"kind":"case_new"}],`+
				`"webhookUrl":"`+abtTestWebhook+`","expectedUpdatedOn":"2026-11-18 10:00"}`),
			http.StatusCreated, "create", "", map[string]any{
				"teamKey":    "draco",
				"options":    []any{map[string]any{"kind": "case_new", "severities": nil, "slaLevels": nil}},
				"webhookUrl": abtTestWebhook,
			}},
		{"create drops an expectedUpdatedOn that is not a string", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x", `{"teamKey":"draco","options":[{"kind":"case_new"}],`+
				`"webhookUrl":"`+abtTestWebhook+`","expectedUpdatedOn":{"at":1763460000}}`),
			http.StatusCreated, "create", "", map[string]any{
				"teamKey":    "draco",
				"options":    []any{map[string]any{"kind": "case_new", "severities": nil, "slaLevels": nil}},
				"webhookUrl": abtTestWebhook,
			}},
		{"change sends only what was sent", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"teamKey":""}`, "ruleId", abtRuleID),
			http.StatusOK, "update", abtRuleID, map[string]any{"teamKey": ""}},
		{"delete", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.DeleteABTAlertRule },
			caseAlertRequest(http.MethodDelete, "/x", "", "ruleId", abtRuleID), http.StatusNoContent, "delete", abtRuleID, nil},
		{"test", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.TestABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x", "", "ruleId", abtRuleID), http.StatusOK, "test", abtRuleID, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeABTAlertRuleClient{}
			rec := httptest.NewRecorder()
			tc.call(NewABTAlertRulesHandler(fake))(rec, tc.req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.status, rec.Body.String())
			}
			if fake.op != tc.op || fake.id != tc.id {
				t.Errorf("called %q(%q), want %q(%q)", fake.op, fake.id, tc.op, tc.id)
			}
			if tc.body != nil && !reflect.DeepEqual(fake.body, tc.body) {
				t.Errorf("forwarded %v, want %v", fake.body, tc.body)
			}
		})
	}
}

func TestABTAlertRules_RefusesBadRequestsBeforeEntityService(t *testing.T) {
	cases := []struct {
		name string
		call func(*ABTAlertRulesHandler) http.HandlerFunc
		req  *http.Request
	}{
		{"create without a team, not even every ABT",
			func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x", `{"options":[{"kind":"case_wow"}],"webhookUrl":"`+abtTestWebhook+`"}`)},
		{"create with noAbt false and no team", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x",
				`{"noAbt":false,"options":[{"kind":"case_wow"}],"webhookUrl":"`+abtTestWebhook+`"}`)},
		{"create for no ABT and a team", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x",
				`{"noAbt":true,"teamKey":"draco","options":[{"kind":"case_wow"}],"webhookUrl":"`+abtTestWebhook+`"}`)},
		{"change to no ABT and a team", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"noAbt":true,"teamKey":"draco"}`, "ruleId", abtRuleID)},
		{"change with noAbt false alone", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"noAbt":false}`, "ruleId", abtRuleID)},
		{"noAbt that is not a boolean", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"noAbt":"true"}`, "ruleId", abtRuleID)},
		{"create without a webhook", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x", `{"teamKey":"draco","options":[{"kind":"case_wow"}]}`)},
		{"create without an alert", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x", `{"teamKey":"draco","options":[],"webhookUrl":"`+abtTestWebhook+`"}`)},
		{"a team key longer than a key column", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"teamKey":"`+strings.Repeat("a", 65)+`"}`, "ruleId", abtRuleID)},
		{"a team key with a control character", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"teamKey":"draco\n"}`, "ruleId", abtRuleID)},
		{"a team key that is a list", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"teamKey":["draco"]}`, "ruleId", abtRuleID)},
		{"too many options", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"options":[{"kind":"a"},{"kind":"b"},{"kind":"c"},`+
				`{"kind":"d"},{"kind":"e"},{"kind":"f"},{"kind":"g"},{"kind":"h"},{"kind":"i"}]}`, "ruleId", abtRuleID)},
		{"an option without a kind", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"options":[{"severities":["S0"]}]}`, "ruleId", abtRuleID)},
		{"too many SLA levels", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x",
				`{"options":[{"kind":"case_sla","slaLevels":[25,50,90,100]}]}`, "ruleId", abtRuleID)},
		{"a blank severity", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"options":[{"kind":"case_new","severities":[""]}]}`, "ruleId", abtRuleID)},
		{"a severity too long to be one", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x",
				`{"options":[{"kind":"case_new","severities":["CATASTROPHIC"]}]}`, "ruleId", abtRuleID)},
		{"a webhook over 2048 characters", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x",
				`{"webhookUrl":"https://`+strings.Repeat("a", 2050)+`"}`, "ruleId", abtRuleID)},
		{"not JSON", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.CreateABTAlertRule },
			caseAlertRequest(http.MethodPost, "/x", `{`)},
		{"expectedUpdatedOn that is not RFC 3339", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"teamKey":"draco","expectedUpdatedOn":"2026-11-18 10:00"}`, "ruleId", abtRuleID)},
		{"expectedUpdatedOn that is not a string", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{"teamKey":"draco","expectedUpdatedOn":1763460000}`, "ruleId", abtRuleID)},
		{"a space id that is not a UUID", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.UpdateABTAlertRule },
			caseAlertRequest(http.MethodPatch, "/x", `{}`, "ruleId", "x")},
		{"delete with a bad id", func(h *ABTAlertRulesHandler) http.HandlerFunc { return h.DeleteABTAlertRule },
			caseAlertRequest(http.MethodDelete, "/x", "", "ruleId", "../rooms")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeABTAlertRuleClient{}
			rec := httptest.NewRecorder()
			tc.call(NewABTAlertRulesHandler(fake))(rec, tc.req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
			if fake.op != "" {
				t.Errorf("entity-service was called (%s) for a bad request", fake.op)
			}
		})
	}
}

// entity-service's reasons reach the person for the statuses a person can act
// on: who may (403), a missing rule (404), no webhook to test (409), the test
// cooldown (429) and a refused value (400).
func TestABTAlertRules_ForwardsEntityServiceReasons(t *testing.T) {
	statuses := []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound,
		http.StatusConflict, http.StatusTooManyRequests}
	for _, status := range statuses {
		fake := &fakeABTAlertRuleClient{fakeCaseAlertClient{err: &apierror.Error{StatusCode: status,
			Body: `{"message":"only the people who manage CRE's alert settings can change this"}`}}}
		rec := httptest.NewRecorder()
		NewABTAlertRulesHandler(fake).TestABTAlertRule(rec, caseAlertRequest(http.MethodPost, "/x", "", "ruleId", abtRuleID))
		if rec.Code != status {
			t.Errorf("status %d came back as %d", status, rec.Code)
			continue
		}
		if !strings.Contains(rec.Body.String(), "manage CRE's alert settings") {
			t.Errorf("status %d: reason not passed through: %s", status, rec.Body.String())
		}
	}
	// A 500 never passes entity-service's text through.
	fake := &fakeABTAlertRuleClient{fakeCaseAlertClient{err: &apierror.Error{StatusCode: 500,
		Body: `{"message":"pq: relation abt_alert_rule"}`}}}
	rec := httptest.NewRecorder()
	NewABTAlertRulesHandler(fake).ListABTAlertRules(rec, caseAlertRequest(http.MethodGet, "/x", ""))
	if strings.Contains(rec.Body.String(), "relation") {
		t.Errorf("a 500 leaked entity-service's text: %s", rec.Body.String())
	}
}

func TestABTAlertRules_NeedsAUser(t *testing.T) {
	fake := &fakeABTAlertRuleClient{}
	rec := httptest.NewRecorder()
	NewABTAlertRulesHandler(fake).ListABTAlertRules(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusUnauthorized || fake.op != "" {
		t.Errorf("status = %d, entity called %q; want 401 and no call", rec.Code, fake.op)
	}
}

// A body that is both no ABT and one ABT's is refused here, with this
// backend's own reason, before entity-service is asked.
func TestABTAlertRules_NoABTWithATeamNamesTheReason(t *testing.T) {
	fake := &fakeABTAlertRuleClient{}
	rec := httptest.NewRecorder()
	NewABTAlertRulesHandler(fake).UpdateABTAlertRule(rec,
		caseAlertRequest(http.MethodPatch, "/x", `{"noAbt":true,"teamKey":"draco"}`, "ruleId", abtRuleID))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "noAbt true without a teamKey") {
		t.Errorf("got %d %s, want 400 naming the conflict", rec.Code, rec.Body.String())
	}
	if fake.op != "" {
		t.Errorf("entity-service was called (%s)", fake.op)
	}
}

// A change refused because the space was saved since the editor opened it
// (409) reaches the person with entity-service's reason.
func TestABTAlertRules_ForwardsStaleEditConflict(t *testing.T) {
	msg := "This space was changed by someone else after you opened it; reopen it to see the latest and make your change again."
	fake := &fakeABTAlertRuleClient{fakeCaseAlertClient{err: &apierror.Error{StatusCode: http.StatusConflict,
		Body: `{"message":"` + msg + `"}`}}}
	rec := httptest.NewRecorder()
	NewABTAlertRulesHandler(fake).UpdateABTAlertRule(rec, caseAlertRequest(http.MethodPatch, "/x",
		`{"teamKey":"draco","expectedUpdatedOn":"2026-11-18T10:00:00Z"}`, "ruleId", abtRuleID))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "changed by someone else") {
		t.Errorf("got %d %s, want 409 with entity-service's reason", rec.Code, rec.Body.String())
	}
}
