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

// Who may mark and who may hold turns on a Product SME team's roster, against
// a live PostgreSQL: its leads lead it, its members' Rota Manager grants
// work, a member who is no longer active is off the roster, a turn written
// while the member is being removed never survives the removal, and a new
// team never shares another team's rota. Skipped unless
// ENTITY_TEST_DATABASE_URL is set.

package repository

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const (
	smeAccessITKey   = "smeaccess-fixture"
	smeAccessITClash = "smeaccess-clash"
	smeAccessITOther = "smeaccess-other"
	smeAccessLead    = "0f000000-0000-4000-8000-0000000005a1"
	smeAccessMember  = "0f000000-0000-4000-8000-0000000005a2"
	smeAccessLeaver  = "0f000000-0000-4000-8000-0000000005a3"
)

func TestSMEGitIssueRosterAccess(t *testing.T) {
	scheduleRepo, pool := newScheduleIntegrationRepo(t)
	ctx := context.Background()
	users := map[string]string{
		smeAccessLead:   "sme-access-lead@example.com",
		smeAccessMember: "sme-access-member@example.com",
		smeAccessLeaver: "sme-access-leaver@example.com",
	}
	cleanup := func() {
		mustExec(t, pool, `DELETE FROM team_schedule_assignment WHERE team_key = $1`, smeAccessITKey)
		mustExec(t, pool, `DELETE FROM team_schedule_assignment_activity WHERE team_key = $1`, smeAccessITKey)
		deleteSMEGitIssueTeamFixture(t, pool, smeAccessITKey)
		deleteSMEGitIssueTeamFixture(t, pool, smeAccessITClash)
		mustExec(t, pool, `DELETE FROM team WHERE key = $1`, smeAccessITOther)
		for id := range users {
			mustExec(t, pool, `DELETE FROM "user" WHERE id = $1::uuid`, id)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	// user_type follows the roles (recompute_user_type): the internal role
	// makes an internal user. A real database has the role already.
	mustExec(t, pool, `
		INSERT INTO role (created_on, updated_on, created_by, updated_by, name)
		SELECT now(), now(), 'fixture', 'fixture', 'internal'
		 WHERE NOT EXISTS (SELECT 1 FROM role WHERE name = 'internal')`)
	for id, email := range users {
		mustExec(t, pool, `
			INSERT INTO "user" (id, created_on, updated_on, user_name, name, email, is_active)
			VALUES ($1::uuid, now(), now(), $2, $2, $2, TRUE)`, id, email)
		mustExec(t, pool, `
			INSERT INTO user_role (created_on, updated_on, created_by, updated_by, user_id, role_id)
			SELECT now(), now(), 'fixture', 'fixture', $1::uuid, id FROM role WHERE name = 'internal'`, id)
	}
	repo := NewSMEGitIssueAlertRepository(pool)
	actor := "fixture@example.com"
	if err := repo.CreateTeam(ctx, actor, domain.CreateSMEGitIssueTeamRequest{
		Name: "SME Access IT", Key: smeAccessITKey, Repository: "example-org/sme-access-it"}); err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	for id := range users {
		if err := repo.UpsertMember(ctx, actor, smeAccessITKey, id); err != nil {
			t.Fatalf("UpsertMember: %v", err)
		}
	}
	if err := repo.UpsertLead(ctx, actor, smeAccessITKey, smeAccessLead, nil); err != nil {
		t.Fatalf("UpsertLead: %v", err)
	}
	// The leaver stops being active; their rows stay for their return.
	mustExec(t, pool, `UPDATE "user" SET is_active = FALSE WHERE id = $1::uuid`, smeAccessLeaver)
	var dayShift string
	if err := pool.QueryRow(ctx, `
		SELECT s.code FROM team_schedule_shift s JOIN team_schedule_zone z ON z.id = s.zone_id
		  JOIN team_schedule_rota ro ON ro.id = z.rota_id
		 WHERE ro.team_type = 'sme-' || $1 AND s.short_code = 'Day'`, smeAccessITKey).Scan(&dayShift); err != nil {
		t.Fatalf("day window: %v", err)
	}
	turn := func(userID, day string) (domain.ScheduleAssignment, error) {
		return scheduleRepo.CreateAssignment(ctx, domain.CreateScheduleAssignmentRequest{
			UserID: userID, TeamKey: smeAccessITKey, ShiftCode: dayShift, RotaDate: day}, actor)
	}
	notMember := func(t *testing.T, err error) {
		t.Helper()
		var c *apierror.ConflictError
		if !errors.As(err, &c) || c.Code != "sme_team_not_member" {
			t.Fatalf("err = %v, want 409 sme_team_not_member", err)
		}
	}

	t.Run("a member who is no longer active is off the roster and gets no turn", func(t *testing.T) {
		cat, err := scheduleRepo.Catalogue(ctx)
		if err != nil {
			t.Fatalf("Catalogue: %v", err)
		}
		var ids []string
		for _, team := range cat.Teams {
			if team.Key == smeAccessITKey {
				for _, m := range team.Members {
					ids = append(ids, m.UserID)
				}
			}
		}
		slices.Sort(ids)
		if !slices.Equal(ids, []string{smeAccessLead, smeAccessMember}) {
			t.Fatalf("roster members = %v, want the lead and the member only", ids)
		}
		if in, err := scheduleRepo.UserInTeam(ctx, smeAccessLeaver, smeAccessITKey); err != nil || in {
			t.Fatalf("UserInTeam(leaver) = %v, %v; want false", in, err)
		}
		_, err = turn(smeAccessLeaver, "2031-02-03")
		notMember(t, err)
	})

	t.Run("the team's lead leads it on the Team Schedule", func(t *testing.T) {
		if ok, err := scheduleRepo.LeadsTeam(ctx, users[smeAccessLead], smeAccessITKey); err != nil || !ok {
			t.Fatalf("LeadsTeam(lead) = %v, %v", ok, err)
		}
		if ok, err := scheduleRepo.LeadsTeam(ctx, users[smeAccessMember], smeAccessITKey); err != nil || ok {
			t.Fatalf("LeadsTeam(member) = %v, %v", ok, err)
		}
		teams, err := scheduleRepo.LeadTeamsFor(ctx, users[smeAccessLead])
		if err != nil || !slices.Contains(teams, smeAccessITKey) {
			t.Fatalf("LeadTeamsFor = %v, %v", teams, err)
		}
		families, err := scheduleRepo.LeadFamiliesFor(ctx, users[smeAccessLead])
		if err != nil || !slices.Contains(families, "SME") {
			t.Fatalf("LeadFamiliesFor = %v, %v", families, err)
		}
	})

	t.Run("a member's Rota Manager grant is active and works", func(t *testing.T) {
		mustExec(t, pool, `
			INSERT INTO team_schedule_rota_marker (created_by, updated_by, user_id, team_key)
			VALUES ('fixture', 'fixture', $1::uuid, $2)`, smeAccessMember, smeAccessITKey)
		teams, err := scheduleRepo.RotaMarkerTeamsFor(ctx, users[smeAccessMember])
		if err != nil || !slices.Contains(teams, smeAccessITKey) {
			t.Fatalf("RotaMarkerTeamsFor = %v, %v", teams, err)
		}
		grants, err := NewRotaAccessRepository(pool).ListRotaMarkers(ctx, nil, []string{smeAccessITKey})
		if err != nil || len(grants) != 1 || !grants[0].Active {
			t.Fatalf("ListRotaMarkers = %+v, %v; want one active grant", grants, err)
		}
	})

	t.Run("a member whose active flag is unset lists as an inactive grant, not an error", func(t *testing.T) {
		mustExec(t, pool, `UPDATE "user" SET is_active = NULL WHERE id = $1::uuid`, smeAccessLeaver)
		t.Cleanup(func() {
			mustExec(t, pool, `DELETE FROM team_schedule_rota_marker WHERE user_id = $1::uuid`, smeAccessLeaver)
			mustExec(t, pool, `UPDATE "user" SET is_active = FALSE WHERE id = $1::uuid`, smeAccessLeaver)
		})
		mustExec(t, pool, `
			INSERT INTO team_schedule_rota_marker (created_by, updated_by, user_id, team_key)
			VALUES ('fixture', 'fixture', $1::uuid, $2)`, smeAccessLeaver, smeAccessITKey)
		grants, err := NewRotaAccessRepository(pool).ListRotaMarkers(ctx, nil, []string{smeAccessITKey})
		if err != nil {
			t.Fatalf("ListRotaMarkers: %v", err)
		}
		for _, g := range grants {
			if g.UserID == smeAccessLeaver && g.Active {
				t.Fatalf("grant of a user with no active flag = %+v, want inactive", g)
			}
		}
	})

	t.Run("a turn written while the member is removed does not survive the removal", func(t *testing.T) {
		if _, err := turn(smeAccessMember, "2031-02-03"); err != nil {
			t.Fatalf("a member's turn: %v", err)
		}
		// Hold the member's row as an assignment write does, then remove them.
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := lockSMEGitIssueMember(ctx, tx, smeAccessMember, smeAccessITKey); err != nil {
			t.Fatalf("lock: %v", err)
		}
		done := make(chan error, 1)
		go func() {
			_, _, err := repo.DeleteMember(ctx, actor, smeAccessITKey, smeAccessMember)
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("the removal did not wait for the assignment write: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO team_schedule_assignment (user_id, team_id, team_key, shift_id, zone_id, rota_date, starts_at, ends_at, created_by, updated_by)
			SELECT $1::uuid, t.id, t.key, s.id, s.zone_id, DATE '2031-02-04', DATE '2031-02-04' + interval '4 hours',
			       DATE '2031-02-04' + interval '13 hours', 'fixture', 'fixture'
			  FROM team t JOIN team_schedule_shift s ON s.code = $3
			 WHERE t.key = $2`, smeAccessMember, smeAccessITKey, dayShift); err != nil {
			t.Fatalf("insert the turn: %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatalf("DeleteMember: %v", err)
		}
		var left int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_schedule_assignment
			WHERE team_key = $1 AND user_id = $2::uuid`, smeAccessITKey, smeAccessMember).Scan(&left); err != nil || left != 0 {
			t.Fatalf("turns left after the removal = %d, %v; want 0", left, err)
		}
		// And a write after the removal is refused.
		_, err = turn(smeAccessMember, "2031-02-05")
		notMember(t, err)
	})

	t.Run("the ordinary team member writes refuse a Product SME team", func(t *testing.T) {
		access := NewRotaAccessRepository(pool)
		_, err := access.AddTeamMember(ctx, smeAccessMember, smeAccessITKey, actor)
		var c *apierror.ConflictError
		if !errors.As(err, &c) || c.Code != "sme_git_issue_team" {
			t.Fatalf("AddTeamMember = %v, want 409 sme_git_issue_team", err)
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM team_member m JOIN team t ON t.id = m.team_id
			WHERE t.key = $1`, smeAccessITKey).Scan(&n); err != nil || n != 0 {
			t.Fatalf("team_member rows = %d, %v", n, err)
		}
	})

	t.Run("a new team never takes another team's type, so never its rota", func(t *testing.T) {
		mustExec(t, pool, `
			INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
			VALUES (gen_random_uuid(), NOW(), NOW(), 'fixture', 'fixture', 'Other', $1, 'sme-' || $2)`,
			smeAccessITOther, smeAccessITClash)
		err := repo.CreateTeam(ctx, actor, domain.CreateSMEGitIssueTeamRequest{
			Name: "Clash", Key: smeAccessITClash, Repository: "example-org/sme-access-clash"})
		var c *apierror.ConflictError
		if !errors.As(err, &c) || c.Code != "sme_team_taken" {
			t.Fatalf("CreateTeam with a taken type = %v, want 409 sme_team_taken", err)
		}
	})
}
