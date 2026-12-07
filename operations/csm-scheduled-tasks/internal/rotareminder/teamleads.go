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

package rotareminder

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/teamschedule"
)

// rotationLookbackDays is how far back rotationTeams looks for the teams that
// take a rotation: eight weeks, so a team whose Evening turn is rare has had
// one.
const rotationLookbackDays = 8 * 7

// rotationTeams reads the rotationLookbackDays before first and returns, for
// each code in codes, the teams (lower-cased keys) that had somebody on it.
// The Team Schedule stores only a family-wide headcount per rotation, so who
// takes a rotation is read from who has been taking it: the Evening is one
// person from each ABT team.
func rotationTeams(ctx context.Context, rota RotaReader, cfg Config, first time.Time, codes map[string]bool) (map[string]map[string]bool, error) {
	from := first.AddDate(0, 0, -rotationLookbackDays).Format(dateLayout)
	to := first.AddDate(0, 0, -1).Format(dateLayout)
	past, err := rota.WorkingAssignments(ctx, from, to, cfg.Family)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]bool{}
	for _, a := range past {
		if !codes[a.ShiftCode] || a.TeamKey == "" {
			continue
		}
		if out[a.ShiftCode] == nil {
			out[a.ShiftCode] = map[string]bool{}
		}
		out[a.ShiftCode][strings.ToLower(a.TeamKey)] = true
	}
	return out, nil
}

// teamsNotMarked names, on each Evening gap, the teams that take the Evening
// (rotationTeams, from first back) and have nobody on it that day, in
// catalogue order, and returns those teams' leads' addresses (each once, in
// gap order) for the weekday rota check to copy. Only the Evening: each ABT
// team gives it a person, while the Morning and the weekend are the rota
// admins' to fill, so their gaps name no team and copy nobody. With no
// Evening gap nothing is read. A failed read of the weeks before is logged
// and names no team: the rota admins are still told.
func teamsNotMarked(ctx context.Context, rota RotaReader, cfg Config, cat teamschedule.Catalogue, rostered []teamschedule.Assignment, gaps []gap, first time.Time) []string {
	codes := map[string]bool{}
	for _, g := range gaps {
		if isEvening(g.base) {
			codes[g.base] = true
		}
	}
	if len(codes) == 0 {
		return nil
	}
	taking, err := rotationTeams(ctx, rota, cfg, first, codes)
	if err != nil {
		slog.WarnContext(ctx, "rota reminder: could not read the weeks before to find which teams take each rotation; no team lead is copied",
			"family", cfg.Family, "error", err)
		return nil
	}
	var leads []string
	seen := map[string]bool{}
	for i := range gaps {
		g := &gaps[i]
		if !codes[g.base] {
			continue
		}
		date := g.day.Format(dateLayout)
		on := map[string]bool{}
		for _, a := range rostered {
			if a.RotaDate == date && a.ShiftCode == g.base {
				on[strings.ToLower(a.TeamKey)] = true
			}
		}
		for _, t := range cat.Teams {
			key := strings.ToLower(t.Key)
			if !taking[g.base][key] || on[key] {
				continue
			}
			name := t.Name
			if name == "" {
				name = t.Key
			}
			g.teams = append(g.teams, name)
			for _, addr := range teamLeads(t) {
				if !seen[strings.ToLower(addr)] {
					seen[strings.ToLower(addr)] = true
					leads = append(leads, addr)
				}
			}
		}
	}
	return leads
}

// teamLeads is the addresses of a team's leads: the catalogue's leads, which
// include a lead who holds a management role on another team (members and
// heads leave them out). From an entity-service that does not send leads
// yet, its members whose role is lead, then its heads (the America Team lead
// above the Americas team), as the holiday notices address them.
// A lead or head marked inactive (who has left) is left out. An address that
// is not one plain email address (a name around it, a second
// address, a line break) is left out: it comes from an upstream record and
// goes into a header.
func teamLeads(t teamschedule.Team) []string {
	var out []string
	add := func(m teamschedule.TeamMember) {
		if !active(m) {
			return
		}
		if addr := strings.TrimSpace(m.Email); ValidInviteAddress(addr) {
			out = append(out, addr)
		}
	}
	if t.Leads != nil {
		for _, l := range t.Leads {
			add(l)
		}
		return out
	}
	for _, m := range t.Members {
		if m.Role == "lead" || m.Role == "americas_team_lead" {
			add(m)
		}
	}
	for _, h := range t.Heads {
		add(h)
	}
	return out
}

// isEvening reports whether code is an Evening rotation (CRE_EVENING), found
// by its suffix as "Send now" finds it (windowRotations).
func isEvening(code string) bool {
	return strings.HasSuffix(strings.TrimSuffix(code, "_OC"), "_EVENING")
}

// active reports whether a member may be written to: not marked as having
// left. An entity-service that does not say counts as active.
func active(m teamschedule.TeamMember) bool {
	return m.IsActive == nil || *m.IsActive
}

// teamsCell is a gap's "Teams not marked" cell: "-" when no team is known.
func teamsCell(g gap) string {
	if len(g.teams) == 0 {
		return "-"
	}
	return strings.Join(g.teams, ", ")
}

// adminClosing is the closing line of the rota admins' email, which says when
// team leads are copied too.
func adminClosing(cfg Config, copiedLeads bool) string {
	if copiedLeads {
		return "This email goes to the " + cfg.Family + " rota admins, copied to the leads of the teams not marked."
	}
	return "This email goes to the " + cfg.Family + " rota admins."
}
