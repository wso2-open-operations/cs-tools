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

package paging

import (
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// A room saved on the Alert Settings SME tab for an SME team becomes that
// team's room for the Git issue cards; one whose space cannot be found is
// left out, so the team gets no card.
func TestSMETeamRooms_SavedRoomsByTeamKey(t *testing.T) {
	cfg := Config{}
	merged, env, _, err := MergeCaseAlertSettings(cfg, CaseAlertSettings{Rooms: []CaseAlertRoom{
		{Ladder: "SME", TeamKey: "Integration", Label: "SME Integration room", WebhookURL: "https://chat.googleapis.com/v1/spaces/A/messages?key=k"},
		{Ladder: "SME", TeamKey: "iam", Label: "SME IAM room", WebhookURL: "https://chat.googleapis.com/v1/spaces/B/messages?key=k"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// iam's variable is missing at start: no room for it.
	getenv := func(name string) string {
		if name == caseAlertRoomEnv("SME", "iam") {
			return ""
		}
		return env[name]
	}
	rooms := SMETeamRooms(merged, notifications.NewGoogleChatClient(notifications.GoogleChatConfig{}), getenv)
	if len(rooms) != 1 {
		t.Fatalf("rooms = %v, want integration only", rooms)
	}
	r, ok := rooms["integration"]
	if !ok || r.Audience != "SME Integration room" || r.Chat == nil || !r.Chat.HasAudienceSpace("SME Integration room") {
		t.Fatalf("integration room = %+v", r)
	}
}

// A file room with no variable uses the shared client, and counts only when
// that client has a space for its audience.
func TestSMETeamRooms_FileRoomNeedsASharedSpace(t *testing.T) {
	cfg := Config{SME: SMEConfig{TeamChats: map[string]Chat{
		"integration": {Audience: "Known"},
		"iam":         {Audience: "Unknown"},
	}}}
	shared := notifications.NewGoogleChatClient(notifications.GoogleChatConfig{
		AudienceSpaces: []notifications.GoogleChatAudienceSpace{{Audience: "Known", WebhookURL: "https://chat.googleapis.com/x"}},
	})
	rooms := SMETeamRooms(cfg, shared, func(string) string { return "" })
	if len(rooms) != 1 || rooms["integration"].Audience != "Known" {
		t.Fatalf("rooms = %v, want integration only", rooms)
	}
}

// A file entry that names neither a space variable nor a room would fall to
// the shared Incident Monitor space, which other teams' alerts use: it is
// left out, so that team's cards never mix with anyone else's.
func TestSMETeamRooms_AnEntryWithNoSpaceOfItsOwnIsLeftOut(t *testing.T) {
	cfg := Config{SME: SMEConfig{TeamChats: map[string]Chat{
		"integration": {},
		"iam":         {Audience: "  "},
	}}}
	shared := notifications.NewGoogleChatClient(notifications.GoogleChatConfig{
		AudienceSpaces: []notifications.GoogleChatAudienceSpace{{Audience: "Incident Monitor", WebhookURL: "https://chat.googleapis.com/x"}},
	})
	if rooms := SMETeamRooms(cfg, shared, func(string) string { return "" }); len(rooms) != 0 {
		t.Fatalf("rooms = %v, want none", rooms)
	}
}
