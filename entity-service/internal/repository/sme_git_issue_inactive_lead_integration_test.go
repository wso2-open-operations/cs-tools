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

// An SME lead who stops being an active internal user drops off the list the
// pager reads, so they are never called; their row is kept, so they are a
// lead again if they come back. Skipped unless ENTITY_TEST_DATABASE_URL is
// set. It uses its own fixture team and puts the borrowed user back as it was.

package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

const inactiveLeadTeamID = "0f000000-0000-4000-8000-0000000005e4"

func TestSMEGitIssueLeads_OnlyActiveInternalUsersCount(t *testing.T) {
	_, pool := newScheduleIntegrationRepo(t)
	ctx := context.Background()
	var userID string
	err := pool.QueryRow(ctx, `SELECT id::text FROM "user" WHERE user_type = 'INTERNAL'::user_type_enum AND is_active LIMIT 1`).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		t.Skip("no active internal user to borrow")
	}
	if err != nil {
		t.Fatalf("find a user: %v", err)
	}
	cleanup := func() {
		mustExec(t, pool, `UPDATE "user" SET is_active = TRUE WHERE id = $1::uuid`, userID)
		mustExec(t, pool, `DELETE FROM team WHERE id = $1`, inactiveLeadTeamID)
	}
	cleanup()
	t.Cleanup(cleanup)
	mustExec(t, pool, `
		INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
		VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', 'Inactive Lead IT', 'inactive-lead-it', 'sme-inactive-lead-it')`, inactiveLeadTeamID)
	mustExec(t, pool, `
		INSERT INTO sme_git_issue_team (team_id, repository, created_by, updated_by)
		VALUES ($1, 'example-org/inactive-lead-it', 'fixture', 'fixture')`, inactiveLeadTeamID)
	repo := NewSMEGitIssueAlertRepository(pool)
	if err := repo.UpsertMember(ctx, "fixture@example.com", "inactive-lead-it", userID); err != nil {
		t.Fatalf("UpsertMember: %v", err)
	}
	if err := repo.UpsertLead(ctx, "fixture@example.com", "inactive-lead-it", userID, nil); err != nil {
		t.Fatalf("UpsertLead: %v", err)
	}
	// leads counts the listed leads; a listed member is required alongside.
	leads := func() int {
		team, err := repo.GetTeam(ctx, "inactive-lead-it")
		if err != nil {
			t.Fatalf("GetTeam: %v", err)
		}
		if len(team.Members) != len(team.Leads) {
			t.Fatalf("members %d, leads %d: an inactive person must drop off both", len(team.Members), len(team.Leads))
		}
		return len(team.Leads)
	}
	if n := leads(); n != 1 {
		t.Fatalf("active lead: %d leads, want 1", n)
	}
	mustExec(t, pool, `UPDATE "user" SET is_active = FALSE WHERE id = $1::uuid`, userID)
	if n := leads(); n != 0 {
		t.Fatalf("inactive lead still listed (and so called): %d leads", n)
	}
	mustExec(t, pool, `UPDATE "user" SET is_active = TRUE WHERE id = $1::uuid`, userID)
	if n := leads(); n != 1 {
		t.Fatalf("returning lead not restored: %d leads", n)
	}
}
