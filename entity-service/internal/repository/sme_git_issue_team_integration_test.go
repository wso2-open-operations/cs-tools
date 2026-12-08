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

// The product SME teams and their members against a live PostgreSQL: a team
// is added with its repository, renamed and re-pointed; a key or repository
// another team holds is a 409; members are put on and taken off, a lead only
// after being a member, and never taken off while a lead. Skipped unless
// ENTITY_TEST_DATABASE_URL is set. It touches only its own fixture team.

package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const (
	smeTeamITKey  = "smeit-fixture"
	smeTeamITRepo = "example-org/sme-team-it"
)

func TestSMEGitIssueTeamsAndMembers(t *testing.T) {
	_, pool := newScheduleIntegrationRepo(t)
	ctx := context.Background()
	var userID string
	err := pool.QueryRow(ctx, `SELECT id::text FROM "user" WHERE user_type = 'INTERNAL'::user_type_enum AND is_active LIMIT 1`).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		t.Skip("no active internal user to put on a team")
	}
	if err != nil {
		t.Fatalf("find a user: %v", err)
	}
	cleanup := func() {
		deleteSMEGitIssueTeamFixture(t, pool, smeTeamITKey)
		deleteSMEGitIssueTeamFixture(t, pool, "smeit-other")
	}
	cleanup()
	t.Cleanup(cleanup)
	repo := NewSMEGitIssueAlertRepository(pool)
	actor := "fixture@example.com"

	// Scenario: a team is added with its repository, typed sme-<key>.
	if err := repo.CreateTeam(ctx, actor, domain.CreateSMEGitIssueTeamRequest{Name: "SME IT", Key: smeTeamITKey, Repository: smeTeamITRepo}); err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	var typ string
	if err := pool.QueryRow(ctx, `SELECT type FROM team WHERE key = $1`, smeTeamITKey).Scan(&typ); err != nil || typ != "sme-"+smeTeamITKey {
		t.Fatalf("type %q, %v", typ, err)
	}
	team, err := repo.GetTeam(ctx, smeTeamITKey)
	if err != nil || team.Repository != smeTeamITRepo || len(team.Members) != 0 || len(team.Leads) != 0 {
		t.Fatalf("GetTeam %+v, %v", team, err)
	}

	// Scenario: the key (any case) or the repository (any case) again is a 409.
	var conflict *apierror.ConflictError
	if err := repo.CreateTeam(ctx, actor, domain.CreateSMEGitIssueTeamRequest{Name: "X", Key: "SMEIT-FIXTURE", Repository: "example-org/other"}); !errors.As(err, &conflict) {
		t.Fatalf("key taken: %v", err)
	}
	if err := repo.CreateTeam(ctx, actor, domain.CreateSMEGitIssueTeamRequest{Name: "X", Key: "smeit-other", Repository: "Example-Org/SME-Team-IT"}); !errors.As(err, &conflict) {
		t.Fatalf("repository taken: %v", err)
	}

	// Scenario: renamed and re-pointed; an unknown team is a 404.
	name, newRepo := "SME IT renamed", smeTeamITRepo+"-2"
	if err := repo.UpdateTeam(ctx, actor, smeTeamITKey, &name, &newRepo); err != nil {
		t.Fatalf("UpdateTeam: %v", err)
	}
	if team, _ = repo.GetTeam(ctx, smeTeamITKey); team.Name != name || team.Repository != newRepo {
		t.Fatalf("after update %+v", team)
	}
	var notFound *apierror.NotFoundError
	if err := repo.UpdateTeam(ctx, actor, "smeit-nobody", &name, nil); !errors.As(err, &notFound) {
		t.Fatalf("unknown team: %v", err)
	}

	// Scenario: a lead must be a member first; then a member can be a lead.
	if err := repo.UpsertLead(ctx, actor, smeTeamITKey, userID, nil); !errors.As(err, &notFound) {
		t.Fatalf("lead before member: %v", err)
	}
	for i := 0; i < 2; i++ { // a repeat changes nothing
		if err := repo.UpsertMember(ctx, actor, smeTeamITKey, userID); err != nil {
			t.Fatalf("UpsertMember %d: %v", i, err)
		}
	}
	if err := repo.UpsertMember(ctx, actor, smeTeamITKey, "00000000-0000-4000-8000-00000000dead"); !errors.As(err, &notFound) {
		t.Fatalf("unknown user: %v", err)
	}
	if err := repo.UpsertLead(ctx, actor, smeTeamITKey, userID, nil); err != nil {
		t.Fatalf("lead after member: %v", err)
	}
	if team, _ = repo.GetTeam(ctx, smeTeamITKey); len(team.Members) != 1 || len(team.Leads) != 1 || team.Members[0].UserID != userID {
		t.Fatalf("members %+v leads %+v", team.Members, team.Leads)
	}

	// Scenario: a lead is not taken off the team; once not a lead, they are.
	if removed, isLead, err := repo.DeleteMember(ctx, actor, smeTeamITKey, userID); err != nil || removed || !isLead {
		t.Fatalf("delete a lead: removed %v isLead %v, %v", removed, isLead, err)
	}
	if _, err := repo.DeleteLead(ctx, smeTeamITKey, userID); err != nil {
		t.Fatal(err)
	}
	if removed, isLead, err := repo.DeleteMember(ctx, actor, smeTeamITKey, userID); err != nil || !removed || isLead {
		t.Fatalf("delete a member: removed %v isLead %v, %v", removed, isLead, err)
	}
	if removed, _, err := repo.DeleteMember(ctx, actor, smeTeamITKey, userID); err != nil || removed {
		t.Fatalf("delete again: removed %v, %v", removed, err)
	}

	// Scenario: the database holds "a lead is a member": a lead row with no
	// member row can't be written, and a member who is a lead can't be
	// deleted, whatever the service checks.
	if err := repo.UpsertMember(ctx, actor, smeTeamITKey, userID); err != nil {
		t.Fatalf("member again: %v", err)
	}
	if err := repo.UpsertLead(ctx, actor, smeTeamITKey, userID, []string{}); err != nil {
		t.Fatalf("lead again: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM sme_git_issue_member m USING team t
		WHERE t.id = m.team_id AND t.key = $1 AND m.user_id = $2::uuid`, smeTeamITKey, userID); !isForeignKeyViolation(err) {
		t.Fatalf("deleting a lead's member row: err = %v, want a foreign-key violation", err)
	}

	// Scenario: re-pointing the repository is refused while a lead is called
	// for a product the new repository has not got, naming the lead; with the
	// lead on all products it goes through.
	if _, err := pool.Exec(ctx, `UPDATE sme_git_issue_lead l SET products = ARRAY['Product Only Elsewhere'] FROM team t
		WHERE t.id = l.team_id AND t.key = $1`, smeTeamITKey); err != nil {
		t.Fatal(err)
	}
	other := smeTeamITRepo + "-3"
	if err := repo.UpdateTeam(ctx, actor, smeTeamITKey, nil, &other); !errors.As(err, &conflict) || conflict.Code != "sme_team_scoped_leads" {
		t.Fatalf("stranded product lead: err = %v, want sme_team_scoped_leads", err)
	}
	if err := repo.UpsertLead(ctx, actor, smeTeamITKey, userID, []string{}); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateTeam(ctx, actor, smeTeamITKey, nil, &other); err != nil {
		t.Fatalf("all-products lead: %v", err)
	}

	// Scenario: a lead write checked against the team's old repository (the
	// repository changed after the service read it) is refused under the team
	// lock when the current repository lacks a product; nothing is written.
	if err := repo.UpsertLead(ctx, actor, smeTeamITKey, userID, []string{"Product Only Elsewhere"}); !errors.As(err, &conflict) || conflict.Code != "sme_team_repository_changed" {
		t.Fatalf("lead for a product the repository lacks: err = %v, want sme_team_repository_changed", err)
	}
	if team, _ = repo.GetTeam(ctx, smeTeamITKey); len(team.Leads) != 1 || len(team.Leads[0].Products) != 0 {
		t.Fatalf("after the refused write the lead changed: %+v", team.Leads)
	}
}
