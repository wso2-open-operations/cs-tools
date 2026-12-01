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
	"context"
	"sort"
	"strings"
)

// familyInternal is how the catalogue spells the product-internal family:
// the R&D teams that own the GitHub repositories a case's issue is filed in.
const familyInternal = "INTERNAL"

// InternalTeamResolver is implemented by a Resolver that can find the
// product-internal team owning a GitHub repository. A resolver that cannot
// (the roster) pages nobody for a filed issue.
type InternalTeamResolver interface {
	// InternalTeam is the rota team key and display name of the internal
	// team for "owner/repo", and whether the catalogue has one.
	InternalTeam(ctx context.Context, repo string) (key, name string, ok bool, err error)
}

// internalTeamKeyFor is the rota team key an internal team is seeded under:
// the repository's own name, lower-cased, without its owner. The seed
// migration names the teams that way so the event's issueRepo is enough to
// route on, with nothing to configure.
func internalTeamKeyFor(repo string) string {
	repo = strings.ToLower(strings.TrimSpace(repo))
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		repo = repo[i+1:]
	}
	return repo
}

// InternalTeam implements InternalTeamResolver from the catalogue.
func (r TeamScheduleResolver) InternalTeam(ctx context.Context, repo string) (string, string, bool, error) {
	key := internalTeamKeyFor(repo)
	if key == "" {
		return "", "", false, nil
	}
	cat, err := r.entity.ScheduleCatalogue(ctx)
	if err != nil {
		return "", "", false, err
	}
	for _, t := range cat.Teams {
		if strings.EqualFold(t.Family, familyInternal) && strings.EqualFold(t.Key, key) {
			return t.Key, t.Name, true, nil
		}
	}
	return "", "", false, nil
}

// resolveInternal answers one rung of an internal ladder: the ONE person
// holding its tier (L1, L2, L3 for LEVEL_0..LEVEL_2) on an INTERNAL-family
// window of the team at that instant, as resolveSME does for an SME team.
//
// UNTIL THE ROTA IS MARKED, THE TEAM'S MEMBERS ARE THE LADDER. An internal
// team is created with members first and a rota later, and a P0 issue filed
// in between must still reach somebody. So when nobody on the team holds ANY
// tier at that instant, the rungs fall back to the team's members in a fixed
// order (leads last, then by email): L1 is the first, L2 the second, L3 the
// third. A partly marked rota does not mix the two: one holder on duty means
// the rota is in use, and an empty tier is an empty rung.
func (r TeamScheduleResolver) resolveInternal(ctx context.Context, level Level, rc RoutingContext) ([]Recipient, error) {
	tier, ok := sreTier[level]
	if !ok {
		return nil, nil
	}
	team := r.keyOf(rc.InternalTeam)
	if team == "" {
		return nil, nil
	}
	cat, err := r.entity.ScheduleCatalogue(ctx)
	if err != nil {
		return nil, err
	}
	windows := map[string]string{} // INTERNAL window code -> its fixed tier, if any
	for _, s := range cat.Shifts {
		if strings.EqualFold(s.Family, familyInternal) {
			windows[s.Code] = deref(s.Tier)
		}
	}
	onDuty, err := r.entity.OnDutyAt(ctx, rc.At, rc.CallOnLeave)
	if err != nil {
		return nil, err
	}
	var pool, away []Recipient
	anyHolder := false
	seen := map[string]bool{}
	for _, a := range onDuty {
		fixed, isInternal := windows[a.ShiftCode]
		email := strings.ToLower(strings.TrimSpace(a.Engineer.Email))
		if !isInternal || email == "" || r.keyOf(a.TeamKey) != team {
			continue
		}
		anyHolder = true
		held := deref(a.Tier)
		if held == "" {
			held = fixed
		}
		if held == "" {
			held = "L1"
		}
		if !strings.EqualFold(held, tier) || seen[email] {
			continue
		}
		seen[email] = true
		p := Recipient{Email: a.Engineer.Email, Name: a.Engineer.Name, UserID: a.Engineer.UserID, ShiftCode: a.ShiftCode}
		if a.OnLeave {
			away = append(away, p)
			continue
		}
		pool = append(pool, p)
	}
	if !anyHolder {
		return r.internalMemberRung(ctx, level, team, rc)
	}
	if len(pool) == 0 {
		// onLeave: call -- nobody available holds the tier, so ring whoever
		// does although they are away.
		pool = away
	}
	sort.SliceStable(pool, func(i, j int) bool { return pool[i].Email < pool[j].Email })
	return r.takeLongestSinceCalled(ctx, pool, 1), nil
}

// internalMemberRung is the fallback rung of an internal team with no rota
// marked: the level-th member, members ordered leads last and then by email,
// so the engineers are rung before the lead. Nobody beyond the last member.
// Members on leave that day are left out first (unless onLeave: call), as
// the CRE rungs leave them out: with no rota there is no window to read
// leave from, so it is read the way those rungs read it.
func (r TeamScheduleResolver) internalMemberRung(ctx context.Context, level Level, team string, rc RoutingContext) ([]Recipient, error) {
	members, err := r.entity.TeamMembers(ctx, []string{team}, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	isLead := func(role string) bool { return strings.EqualFold(role, roleLead) }
	sort.SliceStable(members, func(i, j int) bool {
		if li, lj := isLead(members[i].Role), isLead(members[j].Role); li != lj {
			return !li
		}
		return strings.ToLower(members[i].Email) < strings.ToLower(members[j].Email)
	})
	var pool []Recipient
	seen := map[string]bool{}
	for _, m := range members {
		email := strings.ToLower(strings.TrimSpace(m.Email))
		if email == "" || seen[email] {
			continue
		}
		seen[email] = true
		pool = append(pool, Recipient{Email: m.Email, Name: m.Name, UserID: m.UserID})
	}
	if !rc.CallOnLeave {
		var err error
		if pool, err = r.withoutAway(ctx, pool, rc.At); err != nil {
			return nil, err
		}
	}
	i := int(level)
	if i < 0 || i >= len(pool) {
		return nil, nil
	}
	return []Recipient{pool[i]}, nil
}
