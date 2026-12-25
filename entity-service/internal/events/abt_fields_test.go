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

package events

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Off, the ABT case alert fields are left out of the JSON, so a
// csm-notification-service from before them (strict decode) takes the event;
// the fields sent before ABT case alerts stay. On, they are sent.
func TestABTGated(t *testing.T) {
	SetABTFields(true)
	t.Cleanup(func() { SetABTFields(false) })
	status := StatusChangedPayload{CaseID: "C1", NewStatus: "Waiting on WSO2", Team: "Draco", Severity: "HIGH",
		CaseType: "CASE", Product: "APIM", ProjectName: "P", ABTTeam: "Draco", NoABT: true}
	severity := SeverityChangedPayload{CaseID: "C1", Team: "Draco", Product: "APIM", ProjectName: "P", CaseType: "CASE",
		ABTTeam: "Draco", NoABT: true}
	escalated := CaseEscalatedPayload{CaseID: "C1", Team: "Draco", ProjectName: "P", WSO2CaseID: "W1",
		ProductName: "APIM", CaseType: "CASE", ABTTeam: "Draco", NoABT: true}
	created := CaseCreatedPayload{CaseID: "C1", ProjectName: "P", CaseType: "CASE", Team: "Draco",
		ABTTeam: "Draco", NoABT: true}
	encode := func() map[string]string {
		out := map[string]string{}
		for name, v := range map[string]any{
			"status": status.ABTGated(), "severity": severity.ABTGated(), "escalated": escalated.ABTGated(),
			"created": created.ABTGated(),
		} {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			out[name] = string(b)
		}
		return out
	}

	for name, js := range encode() {
		if !strings.Contains(js, `"projectName":"P"`) || !strings.Contains(js, `"caseType":"CASE"`) ||
			!strings.Contains(js, `"abtTeam":"Draco"`) || !strings.Contains(js, `"noAbt":true`) {
			t.Errorf("on: %s = %s, want the ABT fields", name, js)
		}
	}

	SetABTFields(false)
	got := encode()
	gone := map[string][]string{
		"status":    {"team", "severity", "caseType", "product", "projectName", "abtTeam", "noAbt"},
		"severity":  {"projectName", "caseType", "abtTeam", "noAbt"},
		"escalated": {"team", "projectName", "wso2CaseId", "productName", "caseType", "abtTeam", "noAbt"},
		"created":   {"abtTeam", "noAbt"},
	}
	for name, keys := range gone {
		for _, k := range keys {
			if strings.Contains(got[name], `"`+k+`"`) {
				t.Errorf("off: %s still sends %s: %s", name, k, got[name])
			}
		}
		if !strings.Contains(got[name], `"caseId":"C1"`) {
			t.Errorf("off: %s lost its caseId: %s", name, got[name])
		}
	}
	if !strings.Contains(got["severity"], `"team":"Draco"`) || !strings.Contains(got["severity"], `"product":"APIM"`) {
		t.Errorf("off: severity dropped fields it sent before ABT case alerts: %s", got["severity"])
	}
	// case.created's team, project and type were sent before ABT case alerts.
	for _, kept := range []string{`"team":"Draco"`, `"projectName":"P"`, `"caseType":"CASE"`} {
		if !strings.Contains(got["created"], kept) {
			t.Errorf("off: created dropped %s, sent before ABT case alerts: %s", kept, got["created"])
		}
	}
}

// filledJSONKeys sets every field of v (a payload struct) to a non-empty
// value, gates it and returns the JSON keys it is published with.
func filledJSONKeys[P interface{ ABTGated() P }](t *testing.T) []string {
	t.Helper()
	var p P
	rv := reflect.ValueOf(&p).Elem()
	for i := range rv.NumField() {
		f := rv.Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString("x")
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Int:
			f.SetInt(1)
		case reflect.Slice:
			f.Set(reflect.ValueOf([]string{"x"}))
		case reflect.Map:
			f.Set(reflect.ValueOf(map[string]string{"x": "x"}))
		default:
			t.Fatalf("%T.%s: unhandled kind %s", p, rv.Type().Field(i).Name, f.Kind())
		}
	}
	b, err := json.Marshal(p.ABTGated())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// The switch is off by default, and off, each payload is published with
// exactly the keys it had before ABT case alerts, so a csm-notification-service
// from before them (strict decode) takes it. A field added to one of these
// payloads later fails this until ABTGated drops it too, or it is listed here
// as one the old decoder accepts.
func TestABTGated_OffByDefaultSendsThePrePRFields(t *testing.T) {
	if ABTFieldsEnabled() {
		t.Fatal("the ABT case alert fields are on by default")
	}
	sorted := func(keys ...string) []string { slices.Sort(keys); return keys }
	for name, tc := range map[string]struct{ got, want []string }{
		"case.status_changed": {filledJSONKeys[StatusChangedPayload](t), sorted("projectId", "caseId", "caseNumber",
			"wso2CaseId", "caseTitle", "newStatus", "previousStatus", "recipients", "customerRecipients",
			"recipientUserIds")},
		"case.severity_changed": {filledJSONKeys[SeverityChangedPayload](t), sorted("projectId", "caseId", "caseNumber",
			"wso2CaseId", "caseTitle", "oldSeverity", "newSeverity", "product", "team", "sreTeamId", "sreTeamName",
			"recipients", "customerRecipients", "recipientUserIds")},
		"case.created": {filledJSONKeys[CaseCreatedPayload](t), sorted("reporterName", "projectName", "projectId",
			"caseId", "caseNumber", "wso2CaseId", "caseTitle", "caseType", "engagementType", "priority", "product",
			"team", "sreTeamId", "sreTeamName", "createdAt", "description", "descriptionTruncated", "recipients",
			"customerRecipients", "recipientUserIds")},
		"case.escalated": {filledJSONKeys[CaseEscalatedPayload](t), sorted("caseId", "caseNumber", "caseTitle",
			"severity", "accountName", "product", "environment", "assignedEngineerEmail", "escalationId",
			"previousLevel", "currentLevel", "reason", "actorEmail", "escalatedOn", "recipients")},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s off: keys %v, want the pre-ABT %v", name, tc.got, tc.want)
		}
	}
}
