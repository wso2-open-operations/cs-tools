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

// Product SME teams and their members on the Alert Settings SME tab: one test
// per scenario. Fakes (fakeSMERepo, newSMEService, integrationTeam) are
// sme_git_issue_alert_service_test.go's.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const smeOtherUser = "3f1c2b3a-1111-4c2d-9e8f-000000000002"

// Scenario: an SME admin adds a team: name and repository trimmed, key lower
// case; the answer is the new team, with no members, leads or products yet.
func TestSMETeams_Create(t *testing.T) {
	repo := &fakeSMERepo{}
	svc := newSMEService(repo)
	team, err := svc.CreateTeam(pagingCaller("smeadmin@example.com"), domain.CreateSMEGitIssueTeamRequest{
		Name: "  Choreo  ", Key: " Choreo ", Repository: " example-org/choreo-internal "})
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	if repo.created == nil || repo.created.Name != "Choreo" || repo.created.Key != "choreo" || repo.created.Repository != "example-org/choreo-internal" {
		t.Fatalf("stored %+v", repo.created)
	}
	if team.Key != "choreo" || len(team.Members) != 0 || len(team.Leads) != 0 {
		t.Fatalf("answer %+v", team)
	}
}

// Scenario: refused before anything is stored: a caller who may not change
// SME alerts, a machine caller, a blank or too long name, a key that is not
// a team key, a repository that is not owner/repo. A key or repository
// already taken is the repository's 409, passed on.
func TestSMETeams_CreateRefusals(t *testing.T) {
	good := domain.CreateSMEGitIssueTeamRequest{Name: "Choreo", Key: "choreo", Repository: "example-org/choreo-internal"}
	var forbidden *apierror.ForbiddenError
	for name, ctx := range map[string]context.Context{"engineer": pagingCaller("eng@example.com"), "machine": context.Background()} {
		repo := &fakeSMERepo{}
		if _, err := newSMEService(repo).CreateTeam(ctx, good); !errors.As(err, &forbidden) || repo.created != nil {
			t.Fatalf("%s: err = %v, stored %v", name, err, repo.created)
		}
	}
	for name, mutate := range map[string]func(*domain.CreateSMEGitIssueTeamRequest){
		"blank name":          func(r *domain.CreateSMEGitIssueTeamRequest) { r.Name = "  " },
		"name too long":       func(r *domain.CreateSMEGitIssueTeamRequest) { r.Name = strings.Repeat("x", 256) },
		"blank key":           func(r *domain.CreateSMEGitIssueTeamRequest) { r.Key = "" },
		"key with a space":    func(r *domain.CreateSMEGitIssueTeamRequest) { r.Key = "choreo runtime" },
		"key starting with -": func(r *domain.CreateSMEGitIssueTeamRequest) { r.Key = "-choreo" },
		"repository no owner": func(r *domain.CreateSMEGitIssueTeamRequest) { r.Repository = "choreo-internal" },
		"repository url":      func(r *domain.CreateSMEGitIssueTeamRequest) { r.Repository = "https://github.com/example-org/choreo" },
	} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeSMERepo{}
			req := good
			mutate(&req)
			var invalid *apierror.ValidationError
			if _, err := newSMEService(repo).CreateTeam(pagingCaller("smeadmin@example.com"), req); !errors.As(err, &invalid) || repo.created != nil {
				t.Fatalf("err = %v, stored %v", err, repo.created)
			}
		})
	}
	repo := &fakeSMERepo{teamErr: &apierror.ConflictError{Code: "sme_team_taken", Msg: "the key choreo is taken"}}
	var conflict *apierror.ConflictError
	if _, err := newSMEService(repo).CreateTeam(pagingCaller("smeadmin@example.com"), good); !errors.As(err, &conflict) {
		t.Fatalf("taken: err = %v, want ConflictError", err)
	}
}

// Scenario: a team is renamed, re-pointed, or both; an empty change, a blank
// name or a bad repository is a 400, and an unknown team a 404.
func TestSMETeams_Update(t *testing.T) {
	repo := &fakeSMERepo{team: integrationTeam()}
	svc := newSMEService(repo)
	team, err := svc.UpdateTeam(pagingCaller("admin@example.com"), "integration",
		domain.UpdateSMEGitIssueTeamRequest{Name: strp(" Integration SME "), Repository: strp(" example-org/integration-repo-2 ")})
	if err != nil || team.Name != "Integration SME" || team.Repository != "example-org/integration-repo-2" {
		t.Fatalf("update: %+v, %v", team, err)
	}
	var invalid *apierror.ValidationError
	for name, req := range map[string]domain.UpdateSMEGitIssueTeamRequest{
		"nothing to change": {},
		"blank name":        {Name: strp(" ")},
		"bad repository":    {Repository: strp("integration-repo")},
	} {
		if _, err := svc.UpdateTeam(pagingCaller("admin@example.com"), "integration", req); !errors.As(err, &invalid) {
			t.Fatalf("%s: err = %v, want ValidationError", name, err)
		}
	}
	var notFound *apierror.NotFoundError
	if _, err := svc.UpdateTeam(pagingCaller("admin@example.com"), "nope", domain.UpdateSMEGitIssueTeamRequest{Name: strp("X")}); !errors.As(err, &notFound) {
		t.Fatalf("unknown team: err = %v", err)
	}
	var forbidden *apierror.ForbiddenError
	if _, err := svc.UpdateTeam(pagingCaller("eng@example.com"), "integration", domain.UpdateSMEGitIssueTeamRequest{Name: strp("X")}); !errors.As(err, &forbidden) {
		t.Fatalf("engineer: err = %v", err)
	}
}

// Scenario: a person is put on a team and taken off it; a repeat add changes
// nothing; a lead is not taken off (409: remove them as a lead first); taking
// off someone not on the team is a 404; a bad id is a 400; only editors.
func TestSMETeams_Members(t *testing.T) {
	repo := &fakeSMERepo{team: integrationTeam()}
	svc := newSMEService(repo)
	ctx := pagingCaller("cshead@example.com")
	for i := 0; i < 2; i++ {
		team, err := svc.AddMember(ctx, "integration", smeOtherUser)
		if err != nil || len(team.Members) != 2 {
			t.Fatalf("add %d: members %+v, %v", i, team.Members, err)
		}
	}
	if err := svc.RemoveMember(ctx, "integration", smeOtherUser); err != nil || len(repo.team.Members) != 1 {
		t.Fatalf("remove: %v, members %+v", err, repo.team.Members)
	}
	var notFound *apierror.NotFoundError
	if err := svc.RemoveMember(ctx, "integration", smeOtherUser); !errors.As(err, &notFound) {
		t.Fatalf("remove again: err = %v, want NotFoundError", err)
	}
	repo.team.Leads = []domain.SMEGitIssueLead{{UserID: smeLeadUser}}
	var conflict *apierror.ConflictError
	if err := svc.RemoveMember(ctx, "integration", smeLeadUser); !errors.As(err, &conflict) || !strings.Contains(conflict.Msg, "lead") {
		t.Fatalf("remove a lead: err = %v, want ConflictError naming the lead", err)
	}
	var invalid *apierror.ValidationError
	if _, err := svc.AddMember(ctx, "integration", "not-a-uuid"); !errors.As(err, &invalid) {
		t.Fatalf("bad id: err = %v", err)
	}
	if _, err := svc.AddMember(ctx, " ", smeOtherUser); !errors.As(err, &invalid) {
		t.Fatalf("blank team: err = %v", err)
	}
	var forbidden *apierror.ForbiddenError
	if _, err := svc.AddMember(pagingCaller("eng@example.com"), "integration", smeOtherUser); !errors.As(err, &forbidden) {
		t.Fatalf("engineer: err = %v", err)
	}
}

// Scenario: only a member of the team can be made its lead (409 otherwise,
// saying to add them first), and nothing is stored for a non-member.
func TestSMETeams_LeadMustBeAMember(t *testing.T) {
	repo := &fakeSMERepo{team: integrationTeam()}
	svc := newSMEService(repo)
	var conflict *apierror.ConflictError
	if _, err := svc.SetLead(pagingCaller("smeadmin@example.com"), "integration", smeOtherUser, domain.SetSMEGitIssueLeadRequest{}); !errors.As(err, &conflict) || !strings.Contains(conflict.Msg, "member") || repo.upserted != nil {
		t.Fatalf("non-member: err = %v, stored %v", err, repo.upserted)
	}
	if _, err := svc.SetLead(pagingCaller("smeadmin@example.com"), "integration", smeLeadUser, domain.SetSMEGitIssueLeadRequest{}); err != nil {
		t.Fatalf("member: %v", err)
	}
}

// Scenario: a blank product entry is refused, not dropped: dropping it could
// leave the list empty, which means all products, and widen the lead's scope.
func TestSMETeams_BlankProductRefused(t *testing.T) {
	repo := &fakeSMERepo{team: integrationTeam()}
	svc := newSMEService(repo)
	var invalid *apierror.ValidationError
	for _, products := range [][]string{{" "}, {"WSO2 Integrator", ""}} {
		if _, err := svc.SetLead(pagingCaller("smeadmin@example.com"), "integration", smeLeadUser,
			domain.SetSMEGitIssueLeadRequest{Products: products}); !errors.As(err, &invalid) || repo.upserted != nil {
			t.Fatalf("%q: err = %v, stored %v", products, err, repo.upserted)
		}
	}
	if _, err := svc.SetLead(pagingCaller("smeadmin@example.com"), "integration", smeLeadUser, domain.SetSMEGitIssueLeadRequest{}); err != nil {
		t.Fatalf("empty list (all products): %v", err)
	}
}
