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
	"testing"
	"time"
)

// specialCatalogue is the SaaS catalogue with the weekend Day window
// (SRE_WE_TZ1) and the shared Night (SRE_TZ3).
func specialCatalogue() *scheduleCatalogue {
	cat := &scheduleCatalogue{}
	for _, k := range []string{"apollo", "artemis"} {
		cat.Teams = append(cat.Teams, catalogueTeam{Key: k, Name: k, Family: "SRE", RotaCode: optStr(RotaSRESaaS)})
	}
	for _, z := range []string{"TZ1", "TZ2", "TZ3"} {
		cat.Zones = append(cat.Zones, catalogueZone{Code: z, RotaCode: optStr(RotaSRESaaS)})
	}
	for _, sh := range []struct{ code, zone, tier string }{
		{"SRE_TZ1_L1", "TZ1", "L1"}, {"SRE_TZ1", "TZ1", ""}, {"SRE_TZ2_L1", "TZ2", "L1"},
		{"SRE_TZ2", "TZ2", ""}, {"SRE_WE_TZ1", "TZ1", ""}, {"SRE_TZ3", "TZ3", ""},
	} {
		cat.Shifts = append(cat.Shifts, catalogueShift{Code: sh.code, Family: "SRE", ZoneCode: optStr(sh.zone), Tier: optStr(sh.tier)})
	}
	return cat
}

// A special rotation weekday: no TZ1/TZ2 turns, each team's Day crew on
// SRE_WE_TZ1. on-duty returns whoever holds a turn at the instant.
func specialDayReader(night bool) *stubScheduleReader {
	duty := []onDutyAssignment{
		held("a-day-l1", "apollo", "SRE_WE_TZ1", "L1"),
		held("a-day-l2", "apollo", "SRE_WE_TZ1", "L2"),
		held("a-day-l3", "apollo", "SRE_WE_TZ1", "L3"),
		held("r-day-l1", "artemis", "SRE_WE_TZ1", "L1"),
		held("r-day-l2", "artemis", "SRE_WE_TZ1", "L2"),
		held("r-day-l3", "artemis", "SRE_WE_TZ1", "L3"),
	}
	if night {
		duty = []onDutyAssignment{
			held("n-l1", "apollo", "SRE_TZ3", "L1"),
			held("n-l2", "artemis", "SRE_TZ3", "L2"),
			held("n-l3", "apollo", "SRE_TZ3", "L3"),
		}
	}
	return &stubScheduleReader{catalogue: specialCatalogue(), onDuty: duty, members: []teamMember{
		member("apollo", "a-lead@example.com", roleLead, ""),
		member("artemis", "r-lead@example.com", roleLead, ""),
	}}
}

func TestResolveSRE_SpecialRotationDayAndNight(t *testing.T) {
	cases := []struct {
		name, team string
		night      bool
		want       [3]string
	}{
		{"Day, Apollo incident", "Apollo", false, [3]string{"a-day-l1", "a-day-l2", "a-day-l3"}},
		{"Day, Artemis incident", "Artemis", false, [3]string{"r-day-l1", "r-day-l2", "r-day-l3"}},
		{"Night, Artemis incident reaches the shared crew", "Artemis", true, [3]string{"n-l1", "n-l2", "n-l3"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := rotaResolver(specialDayReader(c.night), "")
			for i, level := range []Level{Level0, Level1, Level2} {
				got := strings.Join(resolveSRE(t, r, level, c.team), ",")
				if got != c.want[i]+"@example.com" {
					t.Errorf("L%d: got %q, want %s", i+1, got, c.want[i])
				}
			}
		})
	}
}

// specialResolver names the SRE teams' leads as the lead pool, as a deployment does.
func specialResolver() TeamScheduleResolver {
	teams := rotaTeams
	teams.TeamLeads = []string{"apollo", "artemis"}
	return NewTeamScheduleResolver(specialDayReader(false), teams, nil)
}

// profileNumbers is every person's CSM profile number, as production reads them.
var profileNumbers = map[string]string{
	"a-day-l1@example.com": "+94770000001", "a-day-l2@example.com": "+94770000002", "a-day-l3@example.com": "+94770000003",
	"a-lead@example.com": "+94770000009", "r-lead@example.com": "+94770000008",
}

// End to end on a special day: the call is placed and the Chat card posted
// for the Day L1, then L2 at +5m.
func TestEngine_SpecialRotationDayCallsAndCards(t *testing.T) {
	ctx := context.Background()
	chat, store, caller := &fakeChat{}, newMemStore(), &fakeCaller{}
	cfg := EngineConfig{CallSendingEnabled: true, Channel: ChannelBoth, Kind: LadderSRE}
	e := &Engine{
		policies: withSREPolicy(DefaultPolicy, cfg.Ladder.Timing.Policy()),
		resolver: NewProfilePhoneResolver(specialResolver(), &fakeLookup{numbers: profileNumbers}),
		notifiers: []notifier{
			voiceNotifier{calls: caller},
			chatNotifier{chat: chat, links: fakeLinks{}},
		},
		store: store,
		notes: &fakeNotes{},
		cfg:   cfg,
		clock: func() time.Time { return testClock },
	}
	if err := e.Handle(ctx, created(t, "Apollo", "HIGH")); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"a-day-l1", "a-day-l2"} {
		if err := e.Tick(ctx, testClock.Add(time.Duration(i)*5*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if len(caller.placed) != i+1 || caller.placed[i].to != profileNumbers[want+"@example.com"] {
			t.Fatalf("after tick %d: calls %+v; want %s's number", i, caller.placed, want)
		}
		if len(chat.posted) != i+1 || chat.posted[i].RecipientName != want {
			t.Fatalf("after tick %d: cards %+v; want one for %s", i, chat.posted, want)
		}
	}
}
