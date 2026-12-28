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

// A responder slot held for another team (migration 0391), against a live
// PostgreSQL built from every migration. Skipped unless ENTITY_TEST_DATABASE_URL
// is set:
//
//	ENTITY_TEST_DATABASE_URL="postgres:///entity_test" go test -v -run TestPagingLendIntegration ./internal/repository/

package repository

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The rotation's target team stands in for Americas (any CRE team on the chain
// that a kind moves people onto is treated alike); the home team is the
// person's ABT.
const (
	plTargetID   = "9a6e1000-0000-4000-8000-000000000001"
	plTargetKey  = "pclendtarget"
	plHomeID     = "9a6e1000-0000-4000-8000-000000000002"
	plHomeKey    = "pclendhome"
	plUserBR     = "9a6e1000-0000-4000-8000-000000000003" // on the rotation, member of home
	plUserTarget = "9a6e1000-0000-4000-8000-000000000004" // member of the target team
	plUserHome   = "9a6e1000-0000-4000-8000-000000000005" // another member of home
	plMemberBR   = "9a6e1000-0000-4000-8000-000000000006"
	plMemberTgt  = "9a6e1000-0000-4000-8000-000000000007"
	plMemberHome = "9a6e1000-0000-4000-8000-000000000008"
	plOtherID    = "9a6e1000-0000-4000-8000-000000000009" // another CRE team
	plOtherKey   = "pclendother"
	plMemberOth  = "9a6e1000-0000-4000-8000-00000000000a" // plUserBR's second membership, on it
	plMemberOthH = "9a6e1000-0000-4000-8000-00000000000b" // plUserHome's second membership, on plOtherID
	plMemberTgBR = "9a6e1000-0000-4000-8000-00000000000c" // plUserBR made a member of the target team
	plKindCode   = "PCLEND_TEST"
)

type plFixture struct {
	repo    PagingChainRepository
	members TeamMemberRepository
	pool    *pgxpool.Pool
}

func newPagingLendFixture(t *testing.T) plFixture {
	t.Helper()
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	users := []string{plUserBR, plUserTarget, plUserHome}
	clean := func() {
		mustExec(t, pool, `DELETE FROM team_schedule_absence WHERE user_id = ANY($1::uuid[])`, users)
		mustExec(t, pool, `DELETE FROM team_schedule_absence_kind WHERE code = $1`, plKindCode)
		mustExec(t, pool, `DELETE FROM team_member WHERE user_id = ANY($1::uuid[])`, users)
		mustExec(t, pool, `DELETE FROM team WHERE id IN ($1, $2, $3)`, plTargetID, plHomeID, plOtherID)
		mustExec(t, pool, `DELETE FROM "user" WHERE id = ANY($1::uuid[])`, users)
	}
	clean()
	t.Cleanup(clean)
	for _, tm := range [][2]string{{plTargetID, plTargetKey}, {plHomeID, plHomeKey}, {plOtherID, plOtherKey}} {
		mustExec(t, pool, `
			INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
			VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', $2, $2, 'cre-abt')`, tm[0], tm[1])
	}
	for _, u := range [][2]string{{plUserBR, "lend.br@example.test"}, {plUserTarget, "lend.target@example.test"}, {plUserHome, "lend.home@example.test"}} {
		mustExec(t, pool, `
			INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, first_name, last_name, email)
			VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', $2, 'Lend', 'Fixture', $2)`, u[0], u[1])
	}
	for _, m := range [][3]string{{plMemberBR, plHomeID, plUserBR}, {plMemberTgt, plTargetID, plUserTarget}, {plMemberHome, plHomeID, plUserHome}} {
		mustExec(t, pool, `
			INSERT INTO team_member (id, created_on, updated_on, created_by, updated_by, team_id, user_id, role)
			VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', $2, $3, 'engineer')`, m[0], m[1], m[2])
	}
	// A kind that moves people onto the target team: a copy of a moving kind
	// (the Brazil rotation's ALLO_BR in a real database), pointed at it.
	mustExec(t, pool, `
		INSERT INTO team_schedule_absence_kind
		SELECT (jsonb_populate_record(NULL::team_schedule_absence_kind,
		        to_jsonb(k) || jsonb_build_object('id', gen_random_uuid(), 'code', $1::text, 'moves_to_team_key', $2::text))).*
		  FROM team_schedule_absence_kind k
		 WHERE k.id = (SELECT id FROM team_schedule_absence_kind WHERE moves_to_team_key IS NOT NULL ORDER BY code LIMIT 1)`,
		plKindCode, plTargetKey)
	return plFixture{repo: NewPagingChainRepository(pool), members: NewTeamMemberRepository(pool), pool: pool}
}

func (f plFixture) startRotation(t *testing.T) {
	t.Helper()
	mustExec(t, f.pool, `
		INSERT INTO team_schedule_absence (user_id, team_key, kind_id, starts_on, ends_on)
		SELECT $1::uuid, $2, id, CURRENT_DATE, CURRENT_DATE + 7 FROM team_schedule_absence_kind WHERE code = $3`,
		plUserBR, plTargetKey, plKindCode)
}

func (f plFixture) endRotation(t *testing.T) {
	t.Helper()
	mustExec(t, f.pool, `DELETE FROM team_schedule_absence WHERE user_id = $1`, plUserBR)
}

func (f plFixture) rotationRow(t *testing.T) (domain.PagingChainMember, bool) {
	t.Helper()
	all, err := f.repo.ListMembers(context.Background(), "CRE")
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	var found []domain.PagingChainMember
	for _, m := range all {
		if m.UserID == plUserBR && m.TeamKey == plTargetKey && m.HomeTeamKey != "" { // a rotation row, not an own one
			found = append(found, m)
		}
	}
	if len(found) > 1 {
		t.Fatalf("the rotation person is listed %d times under the target team", len(found))
	}
	if len(found) == 0 {
		return domain.PagingChainMember{}, false
	}
	return found[0], true
}

func (f plFixture) slot(t *testing.T, membershipID string) (tier, teamID string) {
	t.Helper()
	if err := f.pool.QueryRow(context.Background(), `
		SELECT COALESCE(alert_tier, ''), COALESCE(alert_tier_team_id::text, '') FROM team_member WHERE id = $1`,
		membershipID).Scan(&tier, &teamID); err != nil {
		t.Fatalf("read slot: %v", err)
	}
	return tier, teamID
}

func (f plFixture) pagerEmails(t *testing.T, teamKey string, tiers []string) []string {
	t.Helper()
	rows, err := f.members.MembersByTeamKeys(context.Background(), []string{teamKey}, nil, tiers, nil)
	if err != nil {
		t.Fatalf("MembersByTeamKeys: %v", err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.TeamKey+"/"+r.AlertTier+"/"+r.Email)
	}
	return out
}

// A person on the rotation is offered under the team it moves them onto, on
// their home membership; nobody else from the home team is.
func TestPagingLendIntegration_RotationPersonIsListedUnderTheTargetTeam(t *testing.T) {
	f := newPagingLendFixture(t)
	if _, ok := f.rotationRow(t); ok {
		t.Fatalf("listed before any rotation")
	}
	f.startRotation(t)
	got, ok := f.rotationRow(t)
	if !ok {
		t.Fatalf("not listed under %s while on the rotation", plTargetKey)
	}
	if got.MembershipID != plMemberBR || got.HomeTeamKey != plHomeKey || got.ResponderRank != 0 || got.Family != "CRE" {
		t.Fatalf("rotation row = %+v, want home membership %s, home %s, rank 0", got, plMemberBR, plHomeKey)
	}

	lt, err := f.repo.LendTarget(context.Background(), plMemberBR, plTargetKey)
	if err != nil {
		t.Fatalf("LendTarget: %v", err)
	}
	if lt.TeamID != plTargetID || !lt.OnChain || !lt.OnRotation || lt.IsMember || lt.Family != "CRE" {
		t.Fatalf("LendTarget = %+v", lt)
	}
	other, err := f.repo.LendTarget(context.Background(), plMemberHome, plTargetKey)
	if err != nil {
		t.Fatalf("LendTarget for someone not on the rotation: %v", err)
	}
	if other.OnRotation {
		t.Fatalf("a home member with no span reads as on the rotation")
	}
}

// Picking them takes the slot off the target team's own holder, holds it on
// their home row, and the pager's read reports it under the target team only.
func TestPagingLendIntegration_LentSlotIsTheTargetTeamsResponder(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	f.startRotation(t)

	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberTgt, 1, ""); err != nil {
		t.Fatalf("own T1 for the target member: %v", err)
	}
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 1, plTargetID); err != nil {
		t.Fatalf("lend T1: %v", err)
	}
	if tier, team := f.slot(t, plMemberBR); tier != "T1" || team != plTargetID {
		t.Fatalf("rotation person's slot = %q for %q, want T1 for the target team", tier, team)
	}
	if tier, _ := f.slot(t, plMemberTgt); tier != "" {
		t.Fatalf("the target team's previous T1 kept %q", tier)
	}

	m, err := f.repo.GetMember(ctx, plMemberBR)
	if err != nil {
		t.Fatalf("GetMember: %v", err)
	}
	if m.ResponderRank != 0 || m.LentTeamKey != plTargetKey || m.LentRank != 1 {
		t.Fatalf("GetMember = rank %d, lent %q/%d; want 0 and %s/1", m.ResponderRank, m.LentTeamKey, m.LentRank, plTargetKey)
	}
	if row, ok := f.rotationRow(t); !ok || row.ResponderRank != 1 {
		t.Fatalf("listed rotation row = %+v (found %v), want rank 1", row, ok)
	}

	tiers := []string{"T1", "T2", "T3"}
	if got := f.pagerEmails(t, plTargetKey, tiers); !slices.Equal(got, []string{plTargetKey + "/T1/lend.br@example.test"}) {
		t.Fatalf("pager read of the target team = %v", got)
	}
	if got := f.pagerEmails(t, plHomeKey, tiers); len(got) != 0 {
		t.Fatalf("pager read of the home team = %v, want nobody", got)
	}
	// A plain member list (Rota Settings) is unchanged: own members only, the
	// rotation person with no tier on their home team.
	if got := f.pagerEmails(t, plTargetKey, nil); !slices.Equal(got, []string{plTargetKey + "//lend.target@example.test"}) {
		t.Fatalf("member list of the target team = %v", got)
	}
	if got := f.pagerEmails(t, plHomeKey, nil); !slices.Contains(got, plHomeKey+"//lend.br@example.test") {
		t.Fatalf("member list of the home team = %v, want the rotation person with no tier", got)
	}

	// The home team's own T1 is a different slot: another home member takes it.
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberHome, 1, ""); err != nil {
		t.Fatalf("home T1 while the target's T1 is held from home: %v", err)
	}
	if tier, team := f.slot(t, plMemberBR); tier != "T1" || team != plTargetID {
		t.Fatalf("the home team's T1 took the lent slot: %q for %q", tier, team)
	}

	// The target team's own member taking T1 back frees the lent slot.
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberTgt, 1, ""); err != nil {
		t.Fatalf("own T1 back: %v", err)
	}
	if tier, team := f.slot(t, plMemberBR); tier != "" || team != "" {
		t.Fatalf("lent slot kept %q for %q after the own member took T1", tier, team)
	}
}

// Clearing, the one slot a person holds, the ended rotation and a role change.
func TestPagingLendIntegration_ClearAndLimits(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	f.startRotation(t)

	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 2, plTargetID); err != nil {
		t.Fatalf("lend T2: %v", err)
	}
	// Clearing their own team's slot leaves the lent one.
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 0, ""); err != nil {
		t.Fatalf("clear own: %v", err)
	}
	if tier, _ := f.slot(t, plMemberBR); tier != "T2" {
		t.Fatalf("clearing the own slot took the lent one: %q", tier)
	}
	// Their own team's slot while the lent one is held: refused, not overwritten.
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 1, ""); err == nil {
		t.Fatalf("an own slot over a lent one was accepted")
	}
	// After the span ends a holder is still listed, so the slot can be seen and cleared.
	f.endRotation(t)
	if row, ok := f.rotationRow(t); !ok || row.ResponderRank != 2 {
		t.Fatalf("holder after the rotation ended = %+v (found %v), want listed with rank 2", row, ok)
	}
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 0, plTargetID); err != nil {
		t.Fatalf("clear lent: %v", err)
	}
	if tier, team := f.slot(t, plMemberBR); tier != "" || team != "" {
		t.Fatalf("cleared slot = %q for %q", tier, team)
	}
	if _, ok := f.rotationRow(t); ok {
		t.Fatalf("listed after the rotation ended and the slot was cleared")
	}

	// A promotion clears a lent slot like an own one.
	f.startRotation(t)
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 3, plTargetID); err != nil {
		t.Fatalf("lend T3: %v", err)
	}
	if err := f.repo.SetRole(ctx, pcActor, plMemberBR, "lead"); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if tier, team := f.slot(t, plMemberBR); tier != "" || team != "" {
		t.Fatalf("promotion kept the lent slot: %q for %q", tier, team)
	}

	// The database refuses a slot "for" the row's own team.
	if _, err := f.pool.Exec(ctx, `UPDATE team_member SET role = 'engineer', alert_tier = 'T1', alert_tier_team_id = team_id WHERE id = $1`, plMemberBR); err == nil {
		t.Fatalf("a slot lent to the row's own team was stored")
	}
}

// The readiness check counts a lent slot as the target team's responder.
func TestPagingLendIntegration_ReadinessCountsTheLentSlot(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	f.startRotation(t)
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 1, plTargetID); err != nil {
		t.Fatalf("lend T1: %v", err)
	}
	facts, err := f.repo.ReadinessFacts(ctx, "2026-01-01", "2026-01-07")
	if err != nil {
		t.Fatalf("ReadinessFacts: %v", err)
	}
	var target, home []string
	for _, m := range facts.CREMembers {
		if m.UserID != plUserBR {
			continue
		}
		switch m.TeamKey {
		case plTargetKey:
			target = append(target, m.AlertTier)
		case plHomeKey:
			home = append(home, m.AlertTier)
		}
	}
	if !slices.Equal(target, []string{"T1"}) || !slices.Equal(home, []string{""}) {
		t.Fatalf("readiness rows: target %v home %v; want [T1] and [\"\"]", target, home)
	}
}

// A person holds one responder slot whichever membership it sits on: with a
// slot on one membership, a lent slot on their other membership is refused,
// and so is an own slot while a lent one is held. A refusal changes nothing.
func TestPagingLendIntegration_OneSlotPerPersonAcrossMemberships(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	f.startRotation(t)
	mustExec(t, f.pool, `
		INSERT INTO team_member (id, created_on, updated_on, created_by, updated_by, team_id, user_id, role)
		VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', $2, $3, 'engineer')`, plMemberOth, plOtherID, plUserBR)

	// An own slot on the other team, then a lent slot from the home row.
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberOth, 1, ""); err != nil {
		t.Fatalf("own T1 on the other team: %v", err)
	}
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 2, plTargetID); err == nil {
		t.Fatalf("a lent slot was stored while the person holds a slot on another membership")
	}
	if tier, team := f.slot(t, plMemberBR); tier != "" || team != "" {
		t.Fatalf("refused lend changed the home row: %q for %q", tier, team)
	}
	if tier, _ := f.slot(t, plMemberOth); tier != "T1" {
		t.Fatalf("refused lend changed the other slot: %q", tier)
	}

	// The other way: a lent slot held, then an own slot on the other membership.
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberOth, 0, ""); err != nil {
		t.Fatalf("clear own: %v", err)
	}
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 2, plTargetID); err != nil {
		t.Fatalf("lend T2: %v", err)
	}
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberOth, 1, ""); err == nil {
		t.Fatalf("an own slot was stored on another membership while a lent one is held")
	}
	if tier, _ := f.slot(t, plMemberOth); tier != "" {
		t.Fatalf("refused own pick stored %q", tier)
	}
	if tier, team := f.slot(t, plMemberBR); tier != "T2" || team != plTargetID {
		t.Fatalf("refused own pick changed the lent slot: %q for %q", tier, team)
	}
	// Rota Settings refuses that own tier too.
	t1 := "T1"
	if _, err := NewRotaAccessRepository(f.pool).UpdateTeamMember(ctx, plUserBR, plOtherKey, pcActor,
		domain.TeamMemberPatch{AlertTierSet: true, AlertTier: &t1}); err == nil {
		t.Fatalf("Rota Settings stored an own tier on another membership while a lent one is held")
	}
	if tier, _ := f.slot(t, plMemberOth); tier != "" {
		t.Fatalf("refused Rota Settings tier stored %q", tier)
	}
}

// Someone who holds a lent slot and is then made a member of that team stays
// listed with the slot, so Case Paging can still show and clear it.
func TestPagingLendIntegration_HolderStaysListedAfterJoiningTheTeam(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	f.startRotation(t)
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 1, plTargetID); err != nil {
		t.Fatalf("lend T1: %v", err)
	}
	mustExec(t, f.pool, `
		INSERT INTO team_member (id, created_on, updated_on, created_by, updated_by, team_id, user_id, role)
		VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', $2, $3, 'engineer')`, plMemberOth, plTargetID, plUserBR)
	row, ok := f.rotationRow(t)
	if !ok || row.ResponderRank != 1 || row.MembershipID != plMemberBR || row.HomeTeamKey != plHomeKey {
		t.Fatalf("slot holder after joining the team = %+v (found %v), want the home row with rank 1", row, ok)
	}
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 0, plTargetID); err != nil {
		t.Fatalf("clear lent: %v", err)
	}
	if _, ok := f.rotationRow(t); ok {
		t.Fatalf("a member with no lent slot is still listed as a rotation row")
	}
}

// Two people on the same two teams swapping slots at once each lock their own
// memberships and then wait on the other's: Postgres aborts one with a
// deadlock, and the write is retried instead of failing. tx2 stands in for the
// other write, holding B's rows and then reaching for A's, with a long
// deadlock_timeout so the write under test is the one Postgres aborts.
func TestPagingLendIntegration_DeadlockIsRetried(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	// A = plUserBR on home (X) and other (Y), holding Y/T1; B = plUserHome on
	// both, holding X/T1.
	for _, m := range [][3]string{{plMemberOth, plOtherID, plUserBR}, {plMemberOthH, plOtherID, plUserHome}} {
		mustExec(t, f.pool, `
			INSERT INTO team_member (id, created_on, updated_on, created_by, updated_by, team_id, user_id, role)
			VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', $2, $3, 'engineer')`, m[0], m[1], m[2])
	}
	mustExec(t, f.pool, `UPDATE team_member SET alert_tier = 'T1' WHERE id IN ($1, $2)`, plMemberOth, plMemberHome)

	tx2, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx2.Rollback(ctx) }()
	if _, err := tx2.Exec(ctx, `SET LOCAL deadlock_timeout = '10s'`); err != nil {
		t.Fatalf("deadlock_timeout: %v", err)
	}
	if _, err := tx2.Exec(ctx, `SELECT id FROM team_member WHERE user_id = $1 ORDER BY id FOR UPDATE`, plUserHome); err != nil {
		t.Fatalf("lock B: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 1, "") }() // A takes X/T1 from B
	time.Sleep(300 * time.Millisecond)                                               // A's rows locked, waiting on B's X row
	// tx2 reaches for A's Y row: a lock cycle, and the write under test is aborted.
	if _, err := tx2.Exec(ctx, `UPDATE team_member SET alert_tier = NULL WHERE id = $1`, plMemberOth); err != nil {
		t.Fatalf("tx2 update: %v", err)
	}
	if err := tx2.Commit(ctx); err != nil {
		t.Fatalf("tx2 commit: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the write was not retried after the deadlock: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("the write did not finish")
	}
	if tier, team := f.slot(t, plMemberBR); tier != "T1" || team != "" {
		t.Fatalf("A's X slot = %q for %q, want own T1", tier, team)
	}
	if tier, _ := f.slot(t, plMemberHome); tier != "" {
		t.Fatalf("B still holds X's T1: %q", tier)
	}
}

// Someone holding a team's lent slot who is made that team's lead loses the
// slot, whichever path makes them lead: a team's lead is never also its responder.
func TestPagingLendIntegration_PromotionToLeadClearsTheLentSlot(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	f.startRotation(t)

	// Case Paging's role change on their new membership of the team.
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 1, plTargetID); err != nil {
		t.Fatalf("lend T1: %v", err)
	}
	mustExec(t, f.pool, `
		INSERT INTO team_member (id, created_on, updated_on, created_by, updated_by, team_id, user_id, role)
		VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', $2, $3, 'engineer')`, plMemberTgBR, plTargetID, plUserBR)
	if err := f.repo.SetRole(ctx, pcActor, plMemberTgBR, "lead"); err != nil {
		t.Fatalf("promote on the team: %v", err)
	}
	if tier, team := f.slot(t, plMemberBR); tier != "" || team != "" {
		t.Fatalf("a lead of the team kept its lent slot: %q for %q", tier, team)
	}

	// The team's assign-lead write, which may also add them as a new member.
	mustExec(t, f.pool, `DELETE FROM team_member WHERE id = $1`, plMemberTgBR)
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 2, plTargetID); err != nil {
		t.Fatalf("lend T2: %v", err)
	}
	if err := NewTeamRepository(f.pool).AssignTeamLead(ctx, plTargetID, plUserBR); err != nil {
		t.Fatalf("assign team lead: %v", err)
	}
	if tier, team := f.slot(t, plMemberBR); tier != "" || team != "" {
		t.Fatalf("an assigned lead of the team kept its lent slot: %q for %q", tier, team)
	}
	// A lent slot for another team is not touched by a promotion here.
}

// The lend write checks the person is not a member of the team under its own
// lock: one made a member (a lead) after the service's check is refused there,
// and nothing is written.
func TestPagingLendIntegration_LendRefusedOnceAMember(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	f.startRotation(t)
	mustExec(t, f.pool, `
		INSERT INTO team_member (id, created_on, updated_on, created_by, updated_by, team_id, user_id, role)
		VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', $2, $3, 'lead')`, plMemberTgBR, plTargetID, plUserBR)
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 1, plTargetID); err == nil {
		t.Fatalf("a lent slot was stored for a team the person is a member of")
	}
	if tier, team := f.slot(t, plMemberBR); tier != "" || team != "" {
		t.Fatalf("refused lend stored %q for %q", tier, team)
	}
}

// The team's assign-lead write takes every responder slot off the row it makes
// lead, own or lent (a lead holds none), instead of failing on the database's
// rule, and is retried when Postgres aborts it as a deadlock victim.
func TestPagingLendIntegration_AssignTeamLeadClearsTheRowsSlots(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	teams := NewTeamRepository(f.pool)

	// An own tier on the row made lead.
	mustExec(t, f.pool, `UPDATE team_member SET alert_tier = 'T1' WHERE id = $1`, plMemberHome)
	if err := teams.AssignTeamLead(ctx, plHomeID, plUserHome); err != nil {
		t.Fatalf("assign a lead holding an own tier: %v", err)
	}
	if tier, team := f.slot(t, plMemberHome); tier != "" || team != "" {
		t.Fatalf("the new lead kept its own tier: %q for %q", tier, team)
	}

	// A slot lent to another team on the row made lead.
	f.startRotation(t)
	if err := f.repo.SetResponderRank(ctx, pcActor, plMemberBR, 2, plTargetID); err != nil {
		t.Fatalf("lend T2: %v", err)
	}
	if err := teams.AssignTeamLead(ctx, plHomeID, plUserBR); err != nil {
		t.Fatalf("assign a lead holding a lent slot: %v", err)
	}
	if tier, team := f.slot(t, plMemberBR); tier != "" || team != "" {
		t.Fatalf("the new lead kept its lent slot: %q for %q", tier, team)
	}
	var role string
	if err := f.pool.QueryRow(ctx, `SELECT role FROM team_member WHERE id = $1`, plMemberHome).Scan(&role); err != nil || role != "engineer" {
		t.Fatalf("the previous lead = %q, %v; want stepped back to engineer", role, err)
	}
}

func TestPagingLendIntegration_AssignTeamLeadDeadlockIsRetried(t *testing.T) {
	f := newPagingLendFixture(t)
	ctx := context.Background()
	// B (plUserHome) leads home; A (plUserBR) is made its lead, which steps B down.
	mustExec(t, f.pool, `UPDATE team_member SET role = 'lead' WHERE id = $1`, plMemberHome)

	tx2, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx2.Rollback(ctx) }()
	if _, err := tx2.Exec(ctx, `SET LOCAL deadlock_timeout = '10s'`); err != nil {
		t.Fatalf("deadlock_timeout: %v", err)
	}
	if _, err := tx2.Exec(ctx, `SELECT id FROM team_member WHERE user_id = $1 ORDER BY id FOR UPDATE`, plUserHome); err != nil {
		t.Fatalf("lock B: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- NewTeamRepository(f.pool).AssignTeamLead(ctx, plHomeID, plUserBR) }()
	time.Sleep(300 * time.Millisecond) // A's rows locked, waiting to step B down
	if _, err := tx2.Exec(ctx, `UPDATE team_member SET updated_on = NOW() WHERE id = $1`, plMemberBR); err != nil {
		t.Fatalf("tx2 update: %v", err)
	}
	if err := tx2.Commit(ctx); err != nil {
		t.Fatalf("tx2 commit: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("assign team lead was not retried after the deadlock: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("assign team lead did not finish")
	}
	var a, b string
	if err := f.pool.QueryRow(ctx, `SELECT (SELECT role FROM team_member WHERE id = $1), (SELECT role FROM team_member WHERE id = $2)`,
		plMemberBR, plMemberHome).Scan(&a, &b); err != nil || a != "lead" || b != "engineer" {
		t.Fatalf("roles after = A %q, B %q, %v; want lead and engineer", a, b, err)
	}
}
