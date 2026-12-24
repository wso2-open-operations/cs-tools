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
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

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

// maxApprovalProjects is how many projects an announcement's preview names; the
// rest are counted.
const maxApprovalProjects = 50

var approvalUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// selectedProjects names the projects an announcement was sent to specific
// projects, by key and id, so the approver can open each. It returns up to
// maxApprovalProjects and how many more there are. Only an audience of
// specific projects has them; any other audience, and a failed read, give
// none. Read as the system because a project is behind row-level security, in
// this file for the same reason as sampleCaseProjectID.
func (r *approvalRequestRepo) selectedProjects(ctx context.Context, definition []byte) ([]domain.ApprovalProjectRef, int) {
	var def struct {
		Scope      string   `json:"scope"`
		ProjectIDs []string `json:"projectIds"`
	}
	if json.Unmarshal(definition, &def) != nil || def.Scope != "specific" {
		return nil, 0
	}
	// Each project once, by UUID: the same id repeated must not count as more.
	ids := make([]string, 0, len(def.ProjectIDs))
	seen := make(map[string]bool, len(def.ProjectIDs))
	for _, id := range def.ProjectIDs {
		key := strings.ToLower(id)
		if approvalUUIDPattern.MatchString(id) && !seen[key] {
			seen[key] = true
			ids = append(ids, id)
		}
	}
	more := 0
	if len(ids) > maxApprovalProjects {
		more = len(ids) - maxApprovalProjects
		ids = ids[:maxApprovalProjects]
	}
	if len(ids) == 0 {
		return nil, more
	}
	rows, err := NewScoped(r.db).Query(WithSystemIdentity(ctx), `SELECT id::TEXT, key FROM project WHERE id = ANY($1::uuid[]) ORDER BY key`, ids)
	if err != nil {
		return nil, 0
	}
	defer rows.Close()
	var out []domain.ApprovalProjectRef
	for rows.Next() {
		var p domain.ApprovalProjectRef
		if rows.Scan(&p.ID, &p.Key) != nil {
			return nil, 0
		}
		out = append(out, p)
	}
	if rows.Err() != nil {
		return nil, 0
	}
	return out, more
}
