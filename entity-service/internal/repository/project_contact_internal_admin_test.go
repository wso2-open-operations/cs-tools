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

// A contact of an internal project must not show the derived account-level admin
// role, which comes from administering some other project.
func TestProjectContactColumns_InternalProjectHidesAdminRole(t *testing.T) {
	for _, want := range []string{
		"r.name IN ('customer_admin', 'partner_admin')",
		"ia.is_internal",
		"ip.id = pc.project_id",
		"NULLIF(BTRIM(ip.sf_id), '') IS NULL",
		"NULLIF(BTRIM(ia.sf_id), '') IS NULL",
	} {
		if !strings.Contains(projectContactColumns, want) {
			t.Errorf("projectContactColumns is missing %q:\n%s", want, projectContactColumns)
		}
	}
}
