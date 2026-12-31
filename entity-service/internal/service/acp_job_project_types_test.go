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

package service

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// TestACPJobProjectTypes compares this service's subscription types with the
// copy the account closure job validates ACP_EXCLUDED_PROJECT_TYPES against.
// The two lists must hold the same types: the job refuses to start when asked
// to exclude a type it does not know.
func TestACPJobProjectTypes(t *testing.T) {
	b, err := os.ReadFile("../../../operations/csm-scheduled-tasks/internal/acp/testdata/contract/project_types.json")
	if err != nil {
		t.Fatal(err)
	}
	var job []string
	if err := json.Unmarshal(b, &job); err != nil {
		t.Fatal(err)
	}
	var missing []string
	for st := range validSubscriptionTypes {
		if !slices.Contains(job, string(st)) {
			missing = append(missing, string(st))
		}
	}
	if len(missing) != 0 {
		slices.Sort(missing)
		t.Errorf("types the job does not know = %v, want none", missing)
	}
	for _, name := range job {
		found := false
		for st := range validSubscriptionTypes {
			found = found || string(st) == name
		}
		if !found {
			t.Errorf("the job knows %q, which this service never returns", name)
		}
	}
}
