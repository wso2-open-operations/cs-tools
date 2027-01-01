// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package notifications

import (
	"strings"
	"testing"
)

func TestCaseStateLabel(t *testing.T) {
	for in, want := range map[string]string{
		"Waiting on WSO2":  "Waiting on Choreo Labs",
		"Waiting On WSO2":  "Waiting on Choreo Labs",
		"waiting_on_wso2":  "Waiting on Choreo Labs",
		"Work In Progress": "Work In Progress",
		"In Progress":      "In Progress",
		"awaiting_info":    "awaiting_info",
		"":                 "",
	} {
		if got := CaseStateLabel(in); got != want {
			t.Errorf("CaseStateLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStateEmails_ShowNewStateName(t *testing.T) {
	for name, body := range map[string]string{
		"status changed":  RenderStatusChangedEmail("CS0000001", "Waiting on WSO2", "https://csm.example/cases/CASE-1", "https://csm.example/cases/CASE-1", ""),
		"SLA breach team": RenderSLABreachTeamEmail("", SLABreachEmailData{ClockType: "response", Tier: "75", CaseNumber: "CS0000001", State: "waiting_on_wso2"}),
	} {
		if !strings.Contains(body, "Waiting on Choreo Labs") {
			t.Errorf("%s email does not show the new state name", name)
		}
		if strings.Contains(body, "Waiting on WSO2") || strings.Contains(body, "waiting_on_wso2") {
			t.Errorf("%s email still shows the old state name", name)
		}
	}
}
