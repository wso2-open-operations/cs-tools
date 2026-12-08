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

// The SME roster of the P0 Git issue teams against a live PostgreSQL (with
// migration 0321): a new team gets its rota with a Day and a Night window,
// shows on the roster with its members from sme_git_issue_member (its leads
// marked), counts as one of the team's people for the rota checks, and is
// checked for readiness. Skipped unless ENTITY_TEST_DATABASE_URL is set. It
// touches only its own fixture team.

package repository

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const (
	smeRosterITKey  = "smeroster-fixture"
	smeRosterITRepo = "example-org/sme-roster-it"
)

// deleteSMEGitIssueTeamFixture removes a fixture SME team with the rota,
// zones and windows its creation added (team_schedule_* has no foreign key
// to team, so deleting the team alone leaves them).
func deleteSMEGitIssueTeamFixture(t *testing.T, pool *pgxpool.Pool, key string) {
	t.Helper()
	ctx := context.Background()
	var teamID string
	err := pool.QueryRow(ctx, `SELECT id::text FROM team WHERE lower(key) = $1`, key).Scan(&teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		t.Fatalf("find fixture team: %v", err)
	}
	mustExec(t, pool, `DELETE FROM team_schedule_shift WHERE zone_id IN (
		SELECT z.id FROM team_schedule_zone z JOIN team_schedule_rota ro ON ro.id = z.rota_id
		 WHERE ro.team_type = 'sme-' || $1)`, key)
	mustExec(t, pool, `DELETE FROM team_schedule_zone WHERE rota_id IN (
		SELECT id FROM team_schedule_rota WHERE team_type = 'sme-' || $1)`, key)
	mustExec(t, pool, `DELETE FROM team_schedule_rota WHERE team_type = 'sme-' || $1`, key)
	mustExec(t, pool, `DELETE FROM team WHERE id = $1::uuid`, teamID)
}

func TestSMEGitIssueRoster(t *testing.T) {
	scheduleRepo, pool := newScheduleIntegrationRepo(t)
	ctx := context.Background()
	var userID string
	err := pool.QueryRow(ctx, `
		SELECT u.id::text FROM "user" u
		 WHERE u.user_type = 'INTERNAL'::user_type_enum AND u.is_active
		   AND NOT EXISTS (SELECT 1 FROM team_member tm WHERE tm.user_id = u.id
		                    AND tm.role IN ('americas_team_lead', 'cre_head', 'cs_head'))
		 LIMIT 1`).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		t.Skip("no active internal user to put on a team")
	}
	if err != nil {
		t.Fatalf("find a user: %v", err)
	}
	deleteSMEGitIssueTeamFixture(t, pool, smeRosterITKey)
	t.Cleanup(func() { deleteSMEGitIssueTeamFixture(t, pool, smeRosterITKey) })
	repo := NewSMEGitIssueAlertRepository(pool)
	actor := "fixture@example.com"

	// Scenario: a new SME team gets its rota, a Day (09:30-18:30) and a Night
	// (18:30-09:30) window, both SME escalation windows worked every day.
	if err := repo.CreateTeam(ctx, actor, domain.CreateSMEGitIssueTeamRequest{Name: "SME Roster IT", Key: smeRosterITKey, Repository: smeRosterITRepo}); err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	rows, err := pool.Query(ctx, `
		SELECT s.short_code, s.start_minute, s.end_minute, s.family, s.is_escalation, s.is_rotation, ro.family
		  FROM team_schedule_rota ro
		  JOIN team_schedule_zone z ON z.rota_id = ro.id
		  JOIN team_schedule_shift s ON s.zone_id = z.id
		 WHERE ro.team_type = 'sme-' || $1 AND ro.is_active AND z.is_active AND s.is_active
		 ORDER BY s.start_minute`, smeRosterITKey)
	if err != nil {
		t.Fatalf("read the rota: %v", err)
	}
	type window struct {
		short                string
		start, end           int
		family, rotaFamily   string
		escalation, rotation bool
	}
	var got []window
	for rows.Next() {
		var w window
		if err := rows.Scan(&w.short, &w.start, &w.end, &w.family, &w.escalation, &w.rotation, &w.rotaFamily); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, w)
	}
	rows.Close()
	want := []window{
		{"Day", 570, 1110, "SME", "SME", true, true},
		{"Night", 1110, 2010, "SME", "SME", true, true},
	}
	if len(got) != len(want) {
		t.Fatalf("windows = %+v, want Day and Night", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("window %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// Scenario: the zones are coded <code>_D / <code>_N, at most 8 characters,
	// so the roster shows them in its shared Day and Night columns (the webapp's
	// zoneDisplayName reads the suffix), not one column per team named by code.
	zrows, err := pool.Query(ctx, `
		SELECT z.code FROM team_schedule_zone z JOIN team_schedule_rota ro ON ro.id = z.rota_id
		 WHERE ro.team_type = 'sme-' || $1 ORDER BY z.code`, smeRosterITKey)
	if err != nil {
		t.Fatalf("read the zones: %v", err)
	}
	var zoneCodes []string
	for zrows.Next() {
		var c string
		if err := zrows.Scan(&c); err != nil {
			t.Fatalf("scan zone: %v", err)
		}
		zoneCodes = append(zoneCodes, c)
	}
	zrows.Close()
	if len(zoneCodes) != 2 || !strings.HasSuffix(zoneCodes[0], "_D") || !strings.HasSuffix(zoneCodes[1], "_N") ||
		len(zoneCodes[0]) > 8 || len(zoneCodes[1]) > 8 {
		t.Fatalf("zone codes = %v, want one ending _D and one ending _N, each at most 8 characters", zoneCodes)
	}

	// Scenario: running the rota step again adds nothing.
	var teamID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM team WHERE key = $1`, smeRosterITKey).Scan(&teamID); err != nil {
		t.Fatalf("team id: %v", err)
	}
	mustExec(t, pool, `SELECT team_schedule_ensure_sme_git_issue_rota($1::uuid, 'fixture')`, teamID)
	var shifts int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM team_schedule_shift s JOIN team_schedule_zone z ON z.id = s.zone_id
		  JOIN team_schedule_rota ro ON ro.id = z.rota_id WHERE ro.team_type = 'sme-' || $1`, smeRosterITKey).Scan(&shifts); err != nil || shifts != 2 {
		t.Fatalf("windows after a second run = %d, %v", shifts, err)
	}

	// Scenario: the team is on the roster, with its Git issue members, the
	// lead marked as one; before anyone is a member it is listed empty.
	if err := repo.UpsertMember(ctx, actor, smeRosterITKey, userID); err != nil {
		t.Fatalf("UpsertMember: %v", err)
	}
	if err := repo.UpsertLead(ctx, actor, smeRosterITKey, userID, nil); err != nil {
		t.Fatalf("UpsertLead: %v", err)
	}
	cat, err := scheduleRepo.Catalogue(ctx)
	if err != nil {
		t.Fatalf("Catalogue: %v", err)
	}
	var team *domain.ScheduleTeam
	for i := range cat.Teams {
		if cat.Teams[i].Key == smeRosterITKey {
			team = &cat.Teams[i]
		}
	}
	if team == nil {
		t.Fatal("the SME team is not on the roster")
	}
	if team.Family != "SME" || team.RotaCode == nil || *team.RotaCode == "" {
		t.Fatalf("team = %+v, want the SME family with its rota", team)
	}
	if len(team.Members) != 1 || team.Members[0].UserID != userID || !team.Members[0].IsLead {
		t.Fatalf("members = %+v, want the one member, marked lead", team.Members)
	}

	// Scenario: a Git issue member counts as on the team for the rota checks,
	// and stops counting once taken off.
	in, err := scheduleRepo.UserInTeam(ctx, userID, smeRosterITKey)
	if err != nil || !in {
		t.Fatalf("UserInTeam = %v, %v; want true", in, err)
	}

	// Scenario: a member taken off the team loses their upcoming turns on its
	// roster (else the calls would still ring them), recorded in the roster's
	// history; a past turn stays as history.
	t.Cleanup(func() {
		mustExec(t, pool, `DELETE FROM team_schedule_assignment WHERE team_key = $1`, smeRosterITKey)
		mustExec(t, pool, `DELETE FROM team_schedule_assignment_activity WHERE team_key = $1`, smeRosterITKey)
	})
	addTurn := func(day time.Time) {
		mustExec(t, pool, `
			INSERT INTO team_schedule_assignment (user_id, team_id, team_key, shift_id, zone_id, rota_date, starts_at, ends_at, created_by, updated_by)
			SELECT $1::uuid, t.id, t.key, s.id, s.zone_id, $3::date, $3::date + interval '4 hours', $3::date + interval '13 hours', 'fixture', 'fixture'
			  FROM team t
			  JOIN team_schedule_rota ro ON ro.team_type = t.type
			  JOIN team_schedule_zone z ON z.rota_id = ro.id
			  JOIN team_schedule_shift s ON s.zone_id = z.id AND s.short_code = 'Day'
			 WHERE t.key = $2`, userID, smeRosterITKey, day)
	}
	addTurn(time.Date(2031, 1, 6, 0, 0, 0, 0, time.UTC))
	addTurn(time.Date(2020, 1, 6, 0, 0, 0, 0, time.UTC))
	if _, err := repo.DeleteLead(ctx, smeRosterITKey, userID); err != nil {
		t.Fatalf("DeleteLead: %v", err)
	}
	if removed, _, err := repo.DeleteMember(ctx, actor, smeRosterITKey, userID); err != nil || !removed {
		t.Fatalf("DeleteMember = %v, %v", removed, err)
	}
	if in, err := scheduleRepo.UserInTeam(ctx, userID, smeRosterITKey); err != nil || in {
		t.Fatalf("UserInTeam after removal = %v, %v; want false", in, err)
	}
	var upcoming, past, logged int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE ends_at > now()), count(*) FILTER (WHERE ends_at <= now())
		  FROM team_schedule_assignment WHERE team_key = $1 AND user_id = $2::uuid`,
		smeRosterITKey, userID).Scan(&upcoming, &past); err != nil {
		t.Fatalf("read turns: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM team_schedule_assignment_activity
		 WHERE team_key = $1 AND user_id = $2::uuid AND action = 'DELETED' AND actor_email = $3`,
		smeRosterITKey, userID, actor).Scan(&logged); err != nil {
		t.Fatalf("read history: %v", err)
	}
	if upcoming != 0 || past != 1 || logged != 1 {
		t.Fatalf("after removal: upcoming %d, past %d, logged %d; want 0, 1, 1", upcoming, past, logged)
	}
	mustExec(t, pool, `DELETE FROM team_schedule_assignment WHERE team_key = $1`, smeRosterITKey)

	// Scenario: an SME Git issue turn is not worklog time: a weekend turn
	// on the team does not make its holder weekend crew, nor a rotation turn
	// that keeps them in a daily. Compared with before the turn, since the
	// user may hold an ordinary team's turn that day, which counts.
	sat := time.Date(2031, 1, 4, 0, 0, 0, 0, time.UTC)
	worklog := NewWorklogReportRepository(NewScoped(pool))
	sys := WithSystemIdentity(ctx)
	counted := func() (crew, turns bool) {
		t.Helper()
		c, err := worklog.WeekendCrewUserIDs(sys, sat, sat)
		if err != nil {
			t.Fatalf("WeekendCrewUserIDs: %v", err)
		}
		r, err := worklog.RotationTurnUserIDs(sys, sat, sat)
		if err != nil {
			t.Fatalf("RotationTurnUserIDs: %v", err)
		}
		return slices.Contains(c, userID), slices.Contains(r, userID)
	}
	crewBefore, turnsBefore := counted()
	mustExec(t, pool, `
		INSERT INTO team_schedule_assignment (user_id, team_id, team_key, shift_id, zone_id, rota_date, starts_at, ends_at, created_by, updated_by)
		SELECT $1::uuid, t.id, t.key, s.id, s.zone_id, $3::date, $3::date + interval '4 hours', $3::date + interval '13 hours', 'fixture', 'fixture'
		  FROM team t
		  JOIN team_schedule_rota ro ON ro.team_type = t.type
		  JOIN team_schedule_zone z ON z.rota_id = ro.id
		  JOIN team_schedule_shift s ON s.zone_id = z.id AND s.short_code = 'Day'
		 WHERE t.key = $2`, userID, smeRosterITKey, sat)
	t.Cleanup(func() {
		mustExec(t, pool, `DELETE FROM team_schedule_assignment WHERE team_key = $1`, smeRosterITKey)
	})
	if crew, turns := counted(); crew != crewBefore || turns != turnsBefore {
		t.Fatalf("the SME Git issue turn counted in the worklog: crew %v -> %v, turns %v -> %v",
			crewBefore, crew, turnsBefore, turns)
	}

	// Scenario: the readiness check reads the team as an SME team with its
	// rota, so empty levels in its windows are reported.
	day := time.Now().UTC().Format("2006-01-02")
	facts, err := NewPagingChainRepository(pool).ReadinessFacts(ctx, day, day)
	if err != nil {
		t.Fatalf("ReadinessFacts: %v", err)
	}
	found := false
	for _, s := range facts.SMETeams {
		if s.Key == smeRosterITKey {
			found = s.RotaCode != ""
		}
	}
	if !found {
		t.Fatal("the SME Git issue team is missing from the readiness SME teams, or has no rota")
	}
}
