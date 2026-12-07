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
package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestSreAlertRoutesAreInternalOnly pins the access guard on the routes that read the alert table: the alert list and
// page, and an incident's deployment panel. Alerts are internal only; row-level security (migration 100029) is the
// second layer, pinned by TestSreAlertRepositoryIntegration_DeploymentAlertsHiddenWithoutInternalIdentity.
func TestSreAlertRoutesAreInternalOnly(t *testing.T) {
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatalf("read routes.go: %v", err)
	}
	re := regexp.MustCompile(`HandleFunc\("([A-Z]+ (?:/sre-alerts[^"]*|/incidents/\{id\}/deployment-alerts))",\s*([^\n]+)`)
	matches := re.FindAllStringSubmatch(string(src), -1)
	found := map[string]bool{}
	for _, m := range matches {
		found[m[1]] = true
		if !strings.HasPrefix(strings.TrimSpace(m[2]), "internalOnly(") {
			t.Errorf("%s must be wrapped in internalOnly, got %q", m[1], strings.TrimSpace(m[2]))
		}
	}
	for _, route := range []string{"POST /sre-alerts/search", "GET /sre-alerts/facets", "GET /sre-alerts/{id}", "GET /incidents/{id}/deployment-alerts"} {
		if !found[route] {
			t.Errorf("route %s is not registered in routes.go", route)
		}
	}
}
