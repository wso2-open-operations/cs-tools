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

// TestTeamScheduleSmeRoutes pins the Team Schedule routes a product_team caller
// can reach: exactly the six reads below, on PermViewSmeSchedule, and the
// handler wired with WithSmeScope -- without which that caller would pass the
// route floor and see every team. Everything else under /team-schedule stays off
// product_team: a route moved onto PermViewSmeSchedule without narrowing in its
// handler would show it every team's data. Changing the set is a decision, not
// a refactor: change this test with it.
func TestTeamScheduleSmeRoutes(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}

	reg := regexp.MustCompile(`(?m)^\s*route\("([A-Z]+) (/team-schedule[^"]*)",\s*(handler\.Perm\w+),`)
	matches := reg.FindAllStringSubmatch(string(src), -1)
	if len(matches) == 0 {
		t.Fatal("found no team-schedule routes in main.go; the pattern in this test is stale")
	}

	narrowed := map[string]bool{
		"GET /team-schedule/catalogue":                      true,
		"POST /team-schedule/assignments/search":            true,
		"POST /team-schedule/absences/search":               true,
		"POST /team-schedule/engagement-allocations/search": true,
		"POST /team-schedule/public-holidays/search":        true,
		"GET /team-schedule/edit-markers":                   true,
	}
	seen := map[string]bool{}
	for _, m := range matches {
		name, perm := m[1]+" "+m[2], m[3]
		onSme := perm == "handler.PermViewSmeSchedule"
		if onSme != narrowed[name] {
			t.Errorf("%s is registered with %s; PermViewSmeSchedule belongs to exactly the narrowed reads", name, perm)
		}
		seen[name] = true
	}
	for name := range narrowed {
		if !seen[name] {
			t.Errorf("route %q is no longer registered with route(...) in main.go; update this test if it moved", name)
		}
	}

	if !strings.Contains(string(src), "NewScheduleHandler(customerEntityClient)") ||
		!strings.Contains(string(src), ".WithSmeScope(accessGuard, customerEntityClient)") {
		t.Error("the schedule handler is not wired with WithSmeScope(accessGuard, ...): product_team would read every team")
	}
}
