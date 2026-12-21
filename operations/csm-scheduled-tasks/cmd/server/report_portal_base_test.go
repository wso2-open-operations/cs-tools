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

package main

import "testing"

// A monthly usage report links to the CSM portal through its own setting
// when set, otherwise through the shared CSM_PORTAL_WEB_BASE_URL; with
// neither, names stay plain text.
func TestReportPortalBaseFallsBackToTheSharedPortalURL(t *testing.T) {
	for _, tc := range []struct{ name, own, shared, want string }{
		{"own setting wins", "https://reports.example.com", "https://csm.example.com", "https://reports.example.com"},
		{"falls back to the shared URL", "", "https://csm.example.com", "https://csm.example.com"},
		{"own setting without a shared URL", "https://reports.example.com", "", "https://reports.example.com"},
		{"neither set", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reportPortalBase(tc.own, tc.shared); got != tc.want {
				t.Errorf("reportPortalBase(%q, %q) = %q, want %q", tc.own, tc.shared, got, tc.want)
			}
		})
	}
}

// The excluded-projects report goes to the standing list, kept to @wso2.com
// unless non-WSO2 recipients are allowed, as every ACP mail is.
func TestAcpExcludedRecipients(t *testing.T) {
	standing := []string{"team-a@wso2.com", "Team-B@WSO2.com", "jane.doe@example.com"}
	if got := acpExcludedRecipients(standing, false); len(got) != 2 || got[0] != "team-a@wso2.com" || got[1] != "Team-B@WSO2.com" {
		t.Errorf("filtered = %v", got)
	}
	if got := acpExcludedRecipients(standing, true); len(got) != 3 {
		t.Errorf("unfiltered = %v", got)
	}
	if got := acpExcludedRecipients(nil, false); len(got) != 0 {
		t.Errorf("empty = %v", got)
	}
}
