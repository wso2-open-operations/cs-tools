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

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestWso2CloudRoutePermissions pins the permission of each WSO2 Cloud route.
// Approving changes a customer's plan and cannot be undone here, and this is
// the only check of the approver role (entity-service checks the client, not
// the role), so /resolve and the Salesforce link must stay on the approver's
// permission. The three live Directory reads (names, handles, emails) are for
// whoever may reveal the same in PLG, not every Operations reader.
func TestWso2CloudRoutePermissions(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	reg := regexp.MustCompile(`(?m)^\s*route\("([A-Z]+ /wso2-cloud[^"]*)", (handler\.Perm\w+),`)
	got := map[string]string{}
	for _, m := range reg.FindAllStringSubmatch(string(src), -1) {
		got[m[1]] = strings.TrimPrefix(m[2], "handler.")
	}
	want := map[string]string{
		"POST /wso2-cloud-requests":                                  "PermWrite",
		"POST /wso2-cloud-requests/search":                           "PermViewOperations",
		"GET /wso2-cloud-requests/{id}":                              "PermViewOperations",
		"POST /wso2-cloud-requests/{id}/resolve":                     "PermApproveWso2CloudRequest",
		"DELETE /wso2-cloud-requests/{id}":                           "PermWrite",
		"PUT /wso2-cloud-requests/{id}/salesforce-link":              "PermApproveWso2CloudRequest",
		"GET /wso2-cloud/organizations/{orgId}":                      "PermUsePlg",
		"GET /wso2-cloud/organizations/{orgId}/subscriptions":        "PermViewOperations",
		"GET /wso2-cloud/organizations/{orgId}/ai-credit-overrides":  "PermViewOperations",
		"GET /wso2-cloud/organizations/{orgId}/salesforce":           "PermViewOperations",
		"GET /wso2-cloud/organizations/{orgId}/monthly-active-users": "PermViewOperations",
		"POST /wso2-cloud/organizations/lookup":                      "PermUsePlg",
		"GET /wso2-cloud/users/{userId}":                             "PermUsePlg",
		"GET /wso2-cloud/regions":                                    "PermViewOperations",
		"GET /wso2-cloud/plans":                                      "PermViewOperations",
		"GET /wso2-cloud/ai-credits":                                 "PermViewOperations",
		"GET /wso2-cloud/ai-credits/stats":                           "PermViewOperations",
		"GET /wso2-cloud/salesforce-accounts/{accountId}":            "PermViewOperations",
	}
	for route, perm := range want {
		if got[route] != perm {
			t.Errorf("%s is registered with %q, want %q", route, got[route], perm)
		}
	}
	if len(got) != len(want) {
		t.Errorf("found %d WSO2 Cloud routes in main.go, want %d: %v", len(got), len(want), got)
	}
}
