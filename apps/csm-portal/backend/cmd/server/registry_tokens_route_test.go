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
	"testing"
)

// TestRegistryTokensRoutePermission pins GET /projects/{id}/registry-tokens to
// PermView, the floor of the project metadata and onboarding-status reads. The
// route lists who holds a project's registry tokens, so it must not be moved
// onto a broader permission (such as PermViewSharedEntity) or onto a write one
// without a decision.
func TestRegistryTokensRoutePermission(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^\s*route\("GET /projects/\{id\}/registry-tokens",\s*(handler\.Perm\w+),`)
	m := re.FindAllStringSubmatch(string(src), -1)
	if len(m) != 1 {
		t.Fatalf("want exactly one route(...) registration for GET /projects/{id}/registry-tokens, found %d", len(m))
	}
	if m[0][1] != "handler.PermView" {
		t.Errorf("GET /projects/{id}/registry-tokens is registered with %s, want handler.PermView", m[0][1])
	}
}
