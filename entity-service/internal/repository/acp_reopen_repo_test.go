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

// Every ACP project read skips a soft-deleted project.
func TestACPProjectSelectionsSkipInactiveProjects(t *testing.T) {
	for name, q := range map[string]string{
		"daily check listing":     listACPNotedProjectsQuery,
		"invoice track pre-check": acpInvoiceTrackSuspended,
	} {
		if !strings.Contains(q, acpProjectActive) {
			t.Errorf("%s does not filter on %q:\n%s", name, acpProjectActive, q)
		}
	}
	if acpProjectActive != "p.is_active IS DISTINCT FROM FALSE" {
		t.Errorf("acpProjectActive = %q: a NULL is_active must count as active", acpProjectActive)
	}
}
