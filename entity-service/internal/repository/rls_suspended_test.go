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
	"strings"
	"testing"
)

// The viewer project list row level security reads must leave suspended projects
// out exactly when the scope says it already did, and not otherwise.
func TestViewerProjectIDsStatement_SuspendedExclusion(t *testing.T) {
	customer := SearchScope{ViewerEmail: "jane@example.com", ProjectIDs: []string{"p1"}}

	plain, args := viewerProjectIDsStatement(customer)
	if strings.Contains(plain, "SUSPENDED") || len(args) != 1 {
		t.Fatalf("a plain customer scope must not exclude anything: %q %v", plain, args)
	}

	customer.ExcludeSuspendedProjects = true
	excl, args := viewerProjectIDsStatement(customer)
	if !strings.Contains(excl, "wso2_closure_state::TEXT IS DISTINCT FROM 'SUSPENDED'") || len(args) != 1 || args[0] != "jane@example.com" {
		t.Fatalf("the excluding statement is wrong: %q %v", excl, args)
	}
	if !strings.HasPrefix(excl, "SELECT set_config('app.viewer_project_ids'") {
		t.Fatalf("it must still set the same setting: %q", excl)
	}
	// The one difference between the two is the exclusion.
	if strings.Replace(excl, suspendedProjectExclusion, "", 1) != plain {
		t.Fatalf("the two statements differ by more than the exclusion:\n%q\n%q", plain, excl)
	}

	// An unrestricted scope has no list to narrow, whatever the flag says.
	for _, sc := range []SearchScope{{Unrestricted: true, ExcludeSuspendedProjects: true}, {Unrestricted: true, ReadOnly: true, ExcludeSuspendedProjects: true}} {
		sql, _ := viewerProjectIDsStatement(sc)
		if strings.Contains(sql, "SUSPENDED") {
			t.Fatalf("an unrestricted scope must not be narrowed: %q", sql)
		}
	}
}
