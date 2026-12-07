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
	"strings"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
)

// SMETeamRoom is one SME team's own Chat room: the client holding its space
// and the audience that names it there.
type SMETeamRoom struct {
	Chat     *notifications.GoogleChatClient
	Audience string
}

// SMETeamRooms is every SME team's own room in cfg (sme.teamChats, the rooms
// saved on the Alert Settings SME tab included), by team key. The SME calls
// for a case's Git issue post their cards there, and a team left out gets no
// card. Left out: a room whose space cannot be found (its variable unset, or
// an audience no space is configured for), and an entry naming neither a
// space variable nor a room, which would otherwise fall to the shared
// Incident Monitor space and mix the team's cards with other alerts.
func SMETeamRooms(cfg Config, shared *notifications.GoogleChatClient, getenv func(string) string) map[string]SMETeamRoom {
	out := map[string]SMETeamRoom{}
	for team, c := range cfg.SME.TeamChats {
		key := teamKeyFor(team)
		if key == "" {
			continue
		}
		if strings.TrimSpace(c.WebhookURLEnv) == "" && strings.TrimSpace(c.Audience) == "" {
			continue
		}
		client, room := ladderChat(c, shared, "", getenv)
		if client == nil || !client.HasAudienceSpace(room) {
			continue
		}
		out[key] = SMETeamRoom{Chat: client, Audience: room}
	}
	return out
}
