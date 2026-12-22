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
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
)

// syncedTypeStub is unassignedStub with the ABT teams typed the way the
// ServiceNow sync spells them ("CRE-ABT"), and a stub whose type filter, like
// an entity-service from before its lower-cased match, finds no team by
// "cre-abt". The rota catalogue lists every CRE team by key.
func syncedTypeStub() *stubScheduleReader {
	s := unassignedStub()
	for i := range s.members {
		if s.members[i].TeamType == "cre-abt" {
			s.members[i].TeamType = "CRE-ABT"
		}
	}
	cat := scheduleCatalogue{}
	for _, k := range append(slices.Clone(abtNames), "americas", "australia", "cre-leadership") {
		cat.Teams = append(cat.Teams, catalogueTeam{Key: k, Name: k, Family: "CRE"})
	}
	s.catalogue = &cat
	return s
}

// When the by-type read finds no ABT lead, the pool is read by team key and
// holds the seven ABT leads, not the Americas or Australia leads, and the log
// says the long way was taken.
func TestABTLeadPool_FoundByKeyWhenTheTypeReadMisses(t *testing.T) {
	logs := captureLogs(t)
	r := NewTeamScheduleResolver(syncedTypeStub(), shiftLeadsTeams(nil), nil)
	pool, err := r.LeadPool(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := sorted(emails(pool)); !slices.Equal(got, sorted(abtLeadEmails())) {
		t.Errorf("pool = %v, want the seven ABT leads", got)
	}
	out := logs.String()
	if !strings.Contains(out, "found the leads by team key") {
		t.Errorf("log = %q; want the by-key read named", out)
	}
	if strings.Contains(out, "the ABT lead pool is empty") {
		t.Errorf("log = %q; the pool is not empty", out)
	}
}

// The rungs the pool answers are reached: LEVEL_2 of a case on an ABT (R2,
// "Team leads") and LEVEL_1 of a case on no ABT (U1, the shift's leads). Both
// reached nobody while the type read came back empty, and the case went from
// LEVEL_1 (or LEVEL_0) straight to the heads.
func TestABTLeadPool_ByKeyReachesTheLeadRungs(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 11, 17, 8, 49, 0, 0, time.UTC)
	r := NewTeamScheduleResolver(syncedTypeStub(), shiftLeadsTeams(nil), nil)
	leads := abtLeadEmails()

	abtCase := RoutingContext{Shift: ShiftLK, At: at, AssignedCRETeam: "vega"}
	if rule, ok := r.RuleFor(abtCase); !ok || rule.ID != "R2" {
		t.Fatalf("rule = %v, %v; want R2", rule.ID, ok)
	}
	l2, err := r.Resolve(ctx, Level2, abtCase)
	if err != nil {
		t.Fatal(err)
	}
	if len(l2) != 3 {
		t.Errorf("R2 LEVEL_2 = %v, want three of the ABT leads", emails(l2))
	}
	for _, e := range emails(l2) {
		if !slices.Contains(leads, e) {
			t.Errorf("R2 LEVEL_2 called %s, who is not an ABT lead", e)
		}
	}

	noABT := RoutingContext{Shift: ShiftLK, At: at}
	if rule, ok := r.RuleFor(noABT); !ok || rule.ID != RuleUnassignedDay {
		t.Fatalf("rule = %v, %v; want %s", rule.ID, ok, RuleUnassignedDay)
	}
	l1, err := r.Resolve(ctx, Level1, noABT)
	if err != nil {
		t.Fatal(err)
	}
	if got := sorted(emails(l1)); !slices.Equal(got, sorted(leads)) {
		t.Errorf("U1 LEVEL_1 = %v, want the seven ABT leads", got)
	}
}

// With no rota team to read by key either, the pool stays empty and its own
// warning still names it: nothing new is guessed.
func TestABTLeadPool_NothingByKeyKeepsTheEmptyPool(t *testing.T) {
	logs := captureLogs(t)
	s := syncedTypeStub()
	s.catalogue = &scheduleCatalogue{}
	pool, err := NewTeamScheduleResolver(s, shiftLeadsTeams(nil), nil).LeadPool(context.Background())
	if err != nil || len(pool) != 0 {
		t.Fatalf("pool = %v, %v; want empty", emails(pool), err)
	}
	if !strings.Contains(logs.String(), "the ABT lead pool is empty") {
		t.Errorf("log = %q; want the empty pool named", logs.String())
	}
}

// A refused read is logged by its status, never its response body; any other
// error by its type, since a failed token fetch can carry the token
// endpoint's answer in its text.
func TestEntityErrForLog_DropsTheBody(t *testing.T) {
	refused := fmt.Errorf("wrapped: %w", &apierror.Error{StatusCode: 503, Body: "upstream detail"})
	if got := entityErrForLog(refused); got != "upstream returned 503" {
		t.Errorf("refused = %q, want the status alone", got)
	}
	other := errors.New(`oauth2: cannot fetch token: {"error":"invalid_client"}`)
	got := entityErrForLog(other)
	if got != "*errors.errorString" {
		t.Errorf("other = %q, want the error's type", got)
	}
	if strings.Contains(got, "invalid_client") {
		t.Errorf("other = %q; the error's text reached the log", got)
	}
}

// One person can lead two ABT teams, and the members read returns a row per
// membership. Read by key, that lead used to fill two of the three "Team
// leads" slots, and a third lead went uncalled. Each lead takes one slot.
func TestABTLeadPool_OneLeadOfTwoTeamsTakesOneSlot(t *testing.T) {
	s := syncedTypeStub()
	for i := range s.members {
		if s.members[i].TeamKey == "castor" && s.members[i].Role == roleLead {
			s.members[i].Email = "atlas.lead@example.com"
			s.members[i].Name = "atlas.lead@example.com"
			s.members[i].UserID = "atlas.lead@example.com"
		}
	}
	r := NewTeamScheduleResolver(s, shiftLeadsTeams(nil), nil)
	pool, err := r.LeadPool(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"atlas.lead@example.com", "draco.lead@example.com", "phoenix.lead@example.com",
		"rigel.lead@example.com", "sirius.lead@example.com", "vega.lead@example.com"}
	if got := emails(pool); !slices.Equal(got, want) {
		t.Errorf("pool = %v, want each lead once %v", got, want)
	}
	l2, err := r.Resolve(context.Background(), Level2,
		RoutingContext{Shift: ShiftLK, At: time.Date(2026, 11, 17, 8, 49, 0, 0, time.UTC), AssignedCRETeam: "vega"})
	if err != nil {
		t.Fatal(err)
	}
	if got := emails(l2); !slices.Equal(got, want[:3]) {
		t.Errorf("R2 LEVEL_2 = %v, want three different leads %v", got, want[:3])
	}
}

// A team type stored with a trailing space ("cre-abt ") is another way the
// by-type read misses: entity-service lower-cases the type but does not trim
// it, while isABT trims, so the case still routes as on an ABT (R2) and its
// "Team leads" rung reached nobody. The rota catalogue still lists the team
// (its type starts with "cre"), so the by-key read finds the leads.
func TestABTLeadPool_FoundByKeyWhenTheStoredTypeHasSpaces(t *testing.T) {
	s := syncedTypeStub()
	for i := range s.members {
		if s.members[i].TeamType == "CRE-ABT" {
			s.members[i].TeamType = "cre-abt "
		}
	}
	r := NewTeamScheduleResolver(s, shiftLeadsTeams(nil), nil)
	if !r.isABT(context.Background(), abtNames[0]) {
		t.Fatalf("isABT(%q) = false; the case must still route as on an ABT", abtNames[0])
	}
	pool, err := r.LeadPool(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := sorted(emails(pool)); !slices.Equal(got, sorted(abtLeadEmails())) {
		t.Errorf("pool = %v, want the seven ABT leads", got)
	}
}

// The by-key read only reaches the teams the rota catalogue lists. A type with
// a leading space (" cre-abt") does not start with "cre", so entity-service
// leaves that team out of the catalogue (and out of the Team Schedule, which
// reads the same list), and its lead is not in the pool. The other leads are.
func TestABTLeadPool_ByKeyReachesOnlyTheCataloguedTeams(t *testing.T) {
	s := syncedTypeStub()
	for i := range s.members {
		if s.members[i].TeamKey == "atlas" {
			s.members[i].TeamType = " cre-abt"
		}
	}
	var listed []catalogueTeam
	for _, team := range s.catalogue.Teams {
		if team.Key != "atlas" {
			listed = append(listed, team)
		}
	}
	s.catalogue.Teams = listed
	pool, err := NewTeamScheduleResolver(s, shiftLeadsTeams(nil), nil).LeadPool(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := sorted(abtLeadEmails())[1:]
	if got := emails(pool); !slices.Equal(got, want) {
		t.Errorf("pool = %v, want the leads of the catalogued ABT teams %v", got, want)
	}
}

// The same holds when the ABT teams are named in the config (teams.abts):
// that pool is read by those keys, a row per membership too.
func TestABTLeadPool_NamedTeamsTakeEachLeadOnce(t *testing.T) {
	s := unassignedStub()
	for i := range s.members {
		if s.members[i].TeamKey == "castor" && s.members[i].Role == roleLead {
			s.members[i].Email = "atlas.lead@example.com"
			s.members[i].Name = "atlas.lead@example.com"
			s.members[i].UserID = "atlas.lead@example.com"
		}
	}
	pool, err := NewTeamScheduleResolver(s, shiftLeadsTeams(abtNames), nil).LeadPool(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"atlas.lead@example.com", "draco.lead@example.com", "phoenix.lead@example.com",
		"rigel.lead@example.com", "sirius.lead@example.com", "vega.lead@example.com"}
	if got := emails(pool); !slices.Equal(got, want) {
		t.Errorf("pool = %v, want each lead once %v", got, want)
	}
}
