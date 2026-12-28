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

package domain

import (
	"encoding/json"
	"testing"
)

func TestDescribeAnnouncementAudience(t *testing.T) {
	for name, tc := range map[string]struct {
		kind    string
		def     string
		count   int
		product string
		want    string
	}{
		"all with no exclusions": {"customer", `{"scope":"all"}`, 40, "", "All customer projects (40 projects)"},
		"all with exclusions": {
			"customer", `{"scope":"all","excludeSubscriptionTypes":["cloud_support","cloud_evaluation_support","internal_app_support"],"excludeClosureStates":["Restricted","Suspended"]}`, 1, "",
			"All customer projects, excluding Cloud Support / Cloud Evaluation Support projects, Internal App Support projects, Restricted / Suspended projects (1 project)",
		},
		"only one cloud type": {"customer", `{"scope":"all","excludeSubscriptionTypes":["cloud_support"]}`, 5, "", "All customer projects, excluding Cloud Support projects (5 projects)"},
		"specific":            {"customer", `{"scope":"specific","projectIds":["a","b","c"]}`, 3, "", "Specific projects (3 selected)"},
		"eol with a name":     {"eol", `{"productId":"p","productVersionId":"v"}`, 12, "WSO2 API Manager 4.0.0", "Customers using WSO2 API Manager 4.0.0 (12 projects)"},
		"eol no name":         {"eol", `{}`, -1, "", "Customers using the selected product version"},
		"count unknown":       {"customer", `{"scope":"all"}`, -1, "", "All customer projects"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := DescribeAnnouncementAudience(tc.kind, json.RawMessage(tc.def), tc.count, tc.product); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
