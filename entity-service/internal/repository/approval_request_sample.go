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

import "context"

// sampleCaseProjectID is the project a sample (dry-run) case is in, read as the
// system because a case is behind row-level security. It only completes an
// email's link, so a case that is not found or a failed read gives "" and the
// link falls back to the CSM portal's. Kept in its own file: it names work_item,
// so it must go through Scoped rather than the raw pool the rest of the
// approval repository uses.
func (r *approvalRequestRepo) sampleCaseProjectID(ctx context.Context, caseID string) string {
	if caseID == "" {
		return ""
	}
	var projectID *string
	err := NewScoped(r.db).QueryRow(WithSystemIdentity(ctx), `SELECT project_id::TEXT FROM work_item WHERE id = $1::uuid`, caseID).Scan(&projectID)
	if err != nil || projectID == nil {
		return ""
	}
	return *projectID
}
