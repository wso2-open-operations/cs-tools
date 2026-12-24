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

package repository

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// A clock's ABT is resolved as on case events: noAbt only when the account was
// found and has no CRE team, or one that is not a CRE ABT; no account, or a
// team without a name, is unknown.
func TestClockStateABT(t *testing.T) {
	cases := []struct {
		name                          string
		accountFound, hasTeam, notABT bool
		teamName                      string
		wantTeam                      string
		wantNoABT                     bool
	}{
		{"account has a CRE ABT", true, true, false, "Draco", "Draco", false},
		{"account's CRE team is not an ABT", true, true, true, "Americas", "", true},
		{"account has no CRE team", true, false, false, "", "", true},
		{"no account", false, false, false, "", "", false},
		{"team row has no name", true, true, false, "", "", false},
	}
	for _, tc := range cases {
		team, noABT := clockStateABT(tc.accountFound, tc.hasTeam, tc.notABT, tc.teamName)
		if team != tc.wantTeam || noABT != tc.wantNoABT {
			t.Errorf("%s: got %q, %v; want %q, %v", tc.name, team, noABT, tc.wantTeam, tc.wantNoABT)
		}
	}
}

// The clock-state response adds abtTeam and noAbt, each left out when empty.
func TestSLAClockStateABTFieldsJSON(t *testing.T) {
	b, _ := json.Marshal(domain.SLAClockState{Found: true, ABTTeam: "Draco"})
	if !strings.Contains(string(b), `"abtTeam":"Draco"`) || strings.Contains(string(b), `"noAbt"`) {
		t.Errorf("got %s, want abtTeam and no noAbt", b)
	}
	b, _ = json.Marshal(domain.SLAClockState{Found: true, NoABT: true})
	if strings.Contains(string(b), `"abtTeam"`) || !strings.Contains(string(b), `"noAbt":true`) {
		t.Errorf("got %s, want noAbt and no abtTeam", b)
	}
}
