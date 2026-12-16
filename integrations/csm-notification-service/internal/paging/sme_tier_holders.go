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
	"strings"
	"time"
)

// TierHolder is one person rostered on a tier.
type TierHolder struct {
	Name  string
	Email string // lower-cased
}

// SMETierHolders returns, keyed by tier (L1, L2, L3), who is rostered on an
// SME-family window of the team at that instant. A turn with no tier of its
// own takes its window's tier, else counts as L1 (as resolveSME reads it).
// People on leave are left out, and so is anyone the catalogue no longer lists
// as one of the team's members (a turn kept past a removal, or a member who
// left or became external): the calls then go to the leads instead. A
// catalogue that sends no members for the team filters nobody. The SME Git
// issue calls read it at each level's call time, so a turn changed after the
// issue opened is used.
func (c *EntityClient) SMETierHolders(ctx context.Context, at time.Time, teamKey string) (map[string][]TierHolder, error) {
	team := teamKeyFor(teamKey)
	out := map[string][]TierHolder{}
	if team == "" {
		return out, nil
	}
	cat, err := c.ScheduleCatalogue(ctx)
	if err != nil {
		return nil, err
	}
	var members map[string]bool // nil: the catalogue sent none, so nobody is filtered
	for _, t := range cat.Teams {
		if teamKeyFor(t.Key) != team || t.Members == nil {
			continue
		}
		members = map[string]bool{}
		for _, m := range *t.Members {
			members[strings.ToLower(strings.TrimSpace(m.Email))] = true
		}
	}
	windowTier := map[string]string{} // SME window code -> its fixed tier, if any
	for _, s := range cat.Shifts {
		if strings.EqualFold(s.Family, familySME) {
			windowTier[s.Code] = deref(s.Tier)
		}
	}
	onDuty, err := c.OnDutyAt(ctx, at, false)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, a := range onDuty {
		fixed, isSME := windowTier[a.ShiftCode]
		email := strings.ToLower(strings.TrimSpace(a.Engineer.Email))
		if !isSME || email == "" || seen[email] || teamKeyFor(a.TeamKey) != team ||
			(members != nil && !members[email]) {
			continue
		}
		tier := strings.ToUpper(strings.TrimSpace(deref(a.Tier)))
		if tier == "" {
			tier = strings.ToUpper(strings.TrimSpace(fixed))
		}
		if tier == "" {
			tier = "L1"
		}
		if tier != "L1" && tier != "L2" && tier != "L3" {
			continue
		}
		seen[email] = true
		out[tier] = append(out[tier], TierHolder{Name: a.Engineer.Name, Email: email})
	}
	return out, nil
}
