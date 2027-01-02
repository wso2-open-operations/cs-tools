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

// TestApprovalRequestRoutePermissions pins the permission of each
// /approval-requests route: reading is PermViewApprovals (so an approver who
// holds nothing else can open the requests waiting for them), deciding is
// PermApproveRequest, asking for a banner is PermAdmin like every banner write,
// and cancelling is PermWrite (entity-service holds it to the requester). A
// decision route left on PermWrite would let any CS engineer approve.
func TestApprovalRequestRoutePermissions(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	reg := regexp.MustCompile(`(?m)^\s*route\("([A-Z]+ /approval-requests[^"]*)", (handler\.Perm\w+),`)
	got := map[string]string{}
	for _, m := range reg.FindAllStringSubmatch(string(src), -1) {
		got[m[1]] = strings.TrimPrefix(m[2], "handler.")
	}
	want := map[string]string{
		"GET /approval-requests":               "PermViewApprovals",
		"POST /approval-requests":              "PermAdmin",
		"GET /approval-requests/{id}":          "PermViewApprovals",
		"POST /approval-requests/{id}/approve": "PermApproveRequest",
		"POST /approval-requests/{id}/reject":  "PermApproveRequest",
		"POST /approval-requests/{id}/cancel":  "PermWrite",
	}
	for route, perm := range want {
		if got[route] != perm {
			t.Errorf("%s is registered with %q, want %q", route, got[route], perm)
		}
	}
	if len(got) != len(want) {
		t.Errorf("found %d /approval-requests routes in main.go, want %d: %v", len(got), len(want), got)
	}
}
