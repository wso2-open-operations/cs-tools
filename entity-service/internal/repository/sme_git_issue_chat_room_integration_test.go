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

// A product SME team's Google Chat space for the Git issue calls is saved as
// an SME room on Alert Settings (paging_chat_room, ladder SME, the team's key),
// so whoever may change the SME alert settings (the SME rota admin) sets it,
// as for a Cloud SME team. Skipped unless ENTITY_TEST_DATABASE_URL is set. It
// touches only its own fixture team and room.

package repository

import (
	"context"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const smeChatRoomITKey = "smechatroom-fixture"

func TestSMEGitIssueTeam_ChatRoomOnAlertSettings(t *testing.T) {
	_, pool := newScheduleIntegrationRepo(t)
	ctx := context.Background()
	deleteSMEGitIssueTeamFixture(t, pool, smeChatRoomITKey)
	cleanRoom := func() {
		mustExec(t, pool, `DELETE FROM paging_chat_room WHERE ladder = 'SME' AND lower(team_key) = $1`, smeChatRoomITKey)
	}
	cleanRoom()
	t.Cleanup(func() {
		cleanRoom()
		deleteSMEGitIssueTeamFixture(t, pool, smeChatRoomITKey)
	})
	if err := NewSMEGitIssueAlertRepository(pool).CreateTeam(ctx, "fixture@example.com",
		domain.CreateSMEGitIssueTeamRequest{Name: "SME Chat Room IT", Key: smeChatRoomITKey, Repository: "example-org/sme-chat-room-it"}); err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	repo := NewCaseAlertSettingsRepository(pool)

	// Scenario: the team's SME roster makes it a rostered SME team, so an SME
	// room may be saved for it (the service checks this family first).
	fam, ok, err := repo.RosteredTeamFamily(ctx, smeChatRoomITKey)
	if err != nil || !ok || fam != "SME" {
		t.Fatalf("RosteredTeamFamily = %q, %v, %v; want SME", fam, ok, err)
	}

	// Scenario: its room saves and lists like any SME team's room.
	saved, err := repo.SaveRoom(ctx, "fixture@example.com", CaseAlertRoomWrite{Ladder: "SME", TeamKey: smeChatRoomITKey, Label: "SME Chat Room IT", Enabled: true})
	if err != nil {
		t.Fatalf("SaveRoom: %v", err)
	}
	rooms, err := repo.ListRooms(ctx)
	if err != nil {
		t.Fatalf("ListRooms: %v", err)
	}
	found := false
	for _, r := range rooms {
		if r.ID == saved.ID {
			found = r.Ladder == "SME" && r.TeamKey == smeChatRoomITKey
		}
	}
	if !found {
		t.Fatalf("the saved room is not listed as the team's SME room: %+v", saved)
	}

	// Scenario: it still never becomes a route option (the incident flow).
	groups, err := repo.RouteGroups(ctx)
	if err != nil {
		t.Fatalf("RouteGroups: %v", err)
	}
	for _, g := range groups {
		if g.Key == smeChatRoomITKey {
			t.Fatalf("a product SME team is offered as a route group: %+v", g)
		}
	}
}
