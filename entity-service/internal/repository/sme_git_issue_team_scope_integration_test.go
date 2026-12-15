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

// The product SME teams of the CRE case Git issue calls (sme_git_issue_team,
// typed sme-*) against a live PostgreSQL: they share the SME type prefix with
// the SRE -> SME rota teams but must not be listed among the Alert Settings
// route groups. The paging readiness does list them, since their SME roster
// (migration 0321) is checked like any SME rota. Skipped
// unless ENTITY_TEST_DATABASE_URL is set. It touches only its own fixture
// teams, removed before and after.

package repository

import (
	"context"
	"testing"
)

const (
	smeScopeGitTeamID  = "0f000000-0000-4000-8000-0000000005e1"
	smeScopeGitTeamKey = "smescope-git"
	smeScopeRotaTeamID = "0f000000-0000-4000-8000-0000000005e2"
	smeScopeRotaKey    = "smescope-rota"
)

func TestSMEGitIssueTeams_LeftOutOfSRESMELists(t *testing.T) {
	_, pool := newScheduleIntegrationRepo(t)
	ctx := context.Background()
	cleanup := func() {
		mustExec(t, pool, `DELETE FROM sme_git_issue_team WHERE team_id IN ($1, $2)`, smeScopeGitTeamID, smeScopeRotaTeamID)
		mustExec(t, pool, `DELETE FROM team WHERE id IN ($1, $2)`, smeScopeGitTeamID, smeScopeRotaTeamID)
	}
	cleanup()
	t.Cleanup(cleanup)

	// One product SME team (CRE case flow) and one ordinary SME team, both sme-*.
	mustExec(t, pool, `
		INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
		VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', 'SME Scope Git', $2, 'sme-smescope-git'),
		       ($3, NOW(), NOW(), 'fixture', 'fixture', 'SME Scope Rota', $4, 'sme-smescope-rota')`,
		smeScopeGitTeamID, smeScopeGitTeamKey, smeScopeRotaTeamID, smeScopeRotaKey)
	mustExec(t, pool, `
		INSERT INTO sme_git_issue_team (team_id, repository, created_by, updated_by)
		VALUES ($1, 'fixture-org/smescope-git-repo', 'fixture', 'fixture')`, smeScopeGitTeamID)

	groups, err := NewCaseAlertSettingsRepository(pool).RouteGroups(ctx)
	if err != nil {
		t.Fatalf("RouteGroups: %v", err)
	}
	seen := map[string]string{}
	for _, g := range groups {
		seen[g.Key] = g.Family
	}
	if _, ok := seen[smeScopeGitTeamKey]; ok {
		t.Errorf("route groups list the product SME team %q (CRE case flow)", smeScopeGitTeamKey)
	}
	if seen[smeScopeRotaKey] != "SME" {
		t.Errorf("route groups lost the ordinary SME team %q: %v", smeScopeRotaKey, seen[smeScopeRotaKey])
	}

	facts, err := NewPagingChainRepository(pool).ReadinessFacts(ctx, "2026-01-05", "2026-01-11")
	if err != nil {
		t.Fatalf("ReadinessFacts: %v", err)
	}
	var git, rota bool
	for _, tm := range facts.SMETeams {
		git = git || tm.Key == smeScopeGitTeamKey
		rota = rota || tm.Key == smeScopeRotaKey
	}
	if !git {
		t.Errorf("paging readiness leaves out the product SME team %q, so its roster is never checked", smeScopeGitTeamKey)
	}
	if !rota {
		t.Errorf("paging readiness lost the ordinary SME team %q", smeScopeRotaKey)
	}
}
