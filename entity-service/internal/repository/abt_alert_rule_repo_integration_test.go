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

package repository

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const abtFixtureWebhook = "https://chat.googleapis.com/v1/spaces/FIXTURE/messages?key=fixture-key&token=fixture-token-9z"

// abtFixture is one test's own actor and teams. Each run names them with a
// suffix of its own, so two runs on one database never touch each other's rows.
type abtFixture struct {
	actor                 string
	draco, vega, americas abtFixtureTeam
}

type abtFixtureTeam struct{ id, key, name string }

// newABTAlertIntegrationRepo connects to ENTITY_TEST_DATABASE_URL (migrated
// through 0395) and adds three CRE fixture teams, two of them ABTs. Each row
// is deleted when the test ends, its cleanup registered as soon as it is
// inserted, and only by the id or actor this run created it with, so a run
// leaves every other space and team as it was.
func newABTAlertIntegrationRepo(t *testing.T) (ABTAlertRuleRepository, *pgxpool.Pool, abtFixture) {
	t.Helper()
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	run := abtRunSuffix(t)
	fx := abtFixture{actor: "abt.rules.admin+" + run + "@example.test"}
	for _, team := range []struct {
		into      *abtFixtureTeam
		key, name string
		typ       string
	}{
		{&fx.draco, "abtfixdraco-" + run, "Abtfix Draco " + run, "cre-abt"},
		{&fx.vega, "abtfixvega-" + run, "Abtfix Vega " + run, "cre-abt"},
		// Named as the Americas team is, so AmericasTeamKeys finds it by name.
		{&fx.americas, "abtfixamericas-" + run, "Americas Team", "cre"},
	} {
		var id string
		if err := pool.QueryRow(ctx, `
			INSERT INTO team (created_on, updated_on, created_by, updated_by, name, key, type)
			VALUES (NOW(), NOW(), 'fixture', 'fixture', $2, $1, $3)
			RETURNING id::text`, team.key, team.name, team.typ).Scan(&id); err != nil {
			t.Fatalf("seed team %s: %v", team.key, err)
		}
		*team.into = abtFixtureTeam{id: id, key: team.key, name: team.name}
		t.Cleanup(func() { mustExec(t, pool, `DELETE FROM team WHERE id = $1::uuid`, id) })
	}
	// Registered last, so it runs first: this run's spaces, every-ABT ones
	// included, before its teams.
	t.Cleanup(func() { mustExec(t, pool, `DELETE FROM abt_alert_rule WHERE created_by = $1`, fx.actor) })
	return NewABTAlertRuleRepository(pool), pool, fx
}

// newABTLockWaiter returns a repository on connections of its own, named for
// this run, and waitBlocked, which returns once one of those connections waits
// on a lock. It fails the test when finished closes first (the call never
// waited) or no wait is seen within 10 s.
func newABTLockWaiter(t *testing.T) (ABTAlertRuleRepository, func(finished <-chan struct{})) {
	t.Helper()
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(os.Getenv("ENTITY_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("parse the database url: %v", err)
	}
	name := "abt-lock-waiter-" + abtRunSuffix(t)
	cfg.ConnConfig.RuntimeParams["application_name"] = name
	// One connection waits on the lock while waitBlocked polls on another.
	if cfg.MaxConns < 2 {
		cfg.MaxConns = 2
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect the waiter: %v", err)
	}
	t.Cleanup(pool.Close)
	waitBlocked := func(finished <-chan struct{}) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			select {
			case <-finished:
				t.Fatal("the second call finished without waiting on the lock")
			default:
			}
			var waiting int
			if err := pool.QueryRow(ctx, `
				SELECT count(*) FROM pg_stat_activity
				 WHERE application_name = $1 AND wait_event_type = 'Lock'`, name).Scan(&waiting); err != nil {
				t.Fatalf("read pg_stat_activity: %v", err)
			}
			if waiting > 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the second call did not wait on the lock within 10s")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return NewABTAlertRuleRepository(pool), waitBlocked
}

// abtRunSuffix is a short random name for one test's fixtures.
func abtRunSuffix(t *testing.T) string {
	t.Helper()
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random suffix: %v", err)
	}
	return hex.EncodeToString(b)
}

func TestABTAlertRuleRepo_Integration(t *testing.T) {
	repo, pool, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()

	// Only the ABTs: a CRE team that is not one is never offered.
	teams, err := repo.ABTTeams(ctx)
	if err != nil {
		t.Fatalf("ABTTeams: %v", err)
	}
	var keys []string
	for _, tm := range teams {
		keys = append(keys, tm.Key)
	}
	for _, want := range []string{fx.draco.key, fx.vega.key} {
		if !slices.Contains(keys, want) {
			t.Fatalf("ABTTeams lacks %s: %v", want, keys)
		}
	}
	if slices.Contains(keys, fx.americas.key) {
		t.Errorf("ABTTeams offers a CRE team that is not an ABT: %v", keys)
	}

	// The Americas team, by name when its key differs (as the fixture's does).
	americas, err := repo.AmericasTeamKeys(ctx)
	if err != nil {
		t.Fatalf("AmericasTeamKeys: %v", err)
	}
	if !slices.Contains(americas, fx.americas.key) {
		t.Errorf("AmericasTeamKeys lacks the team named Americas Team: %v", americas)
	}
	if slices.Contains(americas, fx.draco.key) || slices.Contains(americas, fx.vega.key) {
		t.Errorf("AmericasTeamKeys holds an ABT: %v", americas)
	}

	options := []domain.ABTAlertOption{
		{Kind: "case_new", Severities: []string{"S0", "S1"}},
		{Kind: "case_sla", Severities: []string{"S0"}, SLALevels: []int{75, 100}},
		{Kind: "escalation"},
	}
	created, err := repo.CreateRule(ctx, fx.actor, ABTAlertRuleWrite{TeamKey: fx.vega.key, Options: options},
		abtFixtureWebhook, "spaces/FIXTURE · …9z")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	id := created.ID
	// CreateRule returns the space as saved, read in its own transaction.
	if created.TeamName != fx.vega.name || len(created.Options) != 3 || created.WebhookHint == nil {
		t.Errorf("CreateRule returned %+v, want the saved space", created)
	}
	got, err := repo.GetRule(ctx, id)
	if err != nil || got == nil {
		t.Fatalf("GetRule: %v, %v", got, err)
	}
	if got.TeamKey != fx.vega.key || got.TeamName != fx.vega.name {
		t.Errorf("space = %+v, want the Vega fixture", got)
	}
	if len(got.Options) != 3 || got.Options[0].Kind != "case_new" || got.Options[1].Kind != "case_sla" ||
		!slices.Equal(got.Options[1].SLALevels, []int{75, 100}) || got.Options[2].Kind != "escalation" ||
		len(got.Options[2].Severities) != 0 {
		t.Errorf("options = %+v, want case_new, case_sla (75, 100), escalation in that order", got.Options)
	}
	if got.WebhookHint == nil || got.WebhookSetBy == nil || *got.WebhookSetBy != fx.actor || got.LastTestAt != nil {
		t.Errorf("webhook fields = %v %v, last test %v", got.WebhookHint, got.WebhookSetBy, got.LastTestAt)
	}
	if hook, err := repo.Webhook(ctx, id); err != nil || hook.URL != abtFixtureWebhook || hook.SetAt.IsZero() ||
		got.WebhookSetAt == nil || !hook.SetAt.Equal(*got.WebhookSetAt) ||
		hook.Space == nil || hook.Space.ID != id || hook.Space.TeamName != fx.vega.name {
		t.Errorf("Webhook = %q set at %v (space says %v), space %+v, %v", hook.URL, hook.SetAt, got.WebhookSetAt, hook.Space, err)
	}

	// Saving the same options again writes no option row, so the audit log
	// records only real changes.
	optionAudits := func() int {
		var n int
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FROM csm_audit_log WHERE table_name = 'abt_alert_rule_option' AND created_by = $1`,
			fx.actor).Scan(&n); err != nil {
			t.Fatalf("count option audit rows: %v", err)
		}
		return n
	}
	before := optionAudits()
	if saved, err := repo.UpdateRule(ctx, fx.actor, id,
		setABTRule(ABTAlertRuleWrite{TeamKey: fx.vega.key, Options: options}), "", ""); err != nil || saved == nil {
		t.Fatalf("UpdateRule unchanged: %v, %v", saved, err)
	}
	if after := optionAudits(); after != before {
		t.Errorf("an unchanged save wrote %d option audit rows, want 0", after-before)
	}

	// An option records who added it, and a change stamps who changed it
	// (0304's columns); an unchanged option is left unstamped.
	changed := slices.Clone(options)
	changed[0] = domain.ABTAlertOption{Kind: "case_new", Severities: []string{"S0"}}
	if saved, err := repo.UpdateRule(ctx, fx.actor, id,
		setABTRule(ABTAlertRuleWrite{TeamKey: fx.vega.key, Options: changed}), "", ""); err != nil || saved == nil {
		t.Fatalf("UpdateRule one option: %v, %v", saved, err)
	}
	stamps := map[string][2]*string{}
	rows, err := pool.Query(ctx,
		`SELECT kind, created_by, updated_by FROM abt_alert_rule_option WHERE rule_id = $1::uuid`, id)
	if err != nil {
		t.Fatalf("read option stamps: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var createdBy, updatedBy *string
		if err := rows.Scan(&kind, &createdBy, &updatedBy); err != nil {
			t.Fatalf("scan option stamps: %v", err)
		}
		stamps[kind] = [2]*string{createdBy, updatedBy}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read option stamps: %v", err)
	}
	rows.Close()
	for _, kind := range []string{"case_new", "case_sla", "escalation"} {
		if _, ok := stamps[kind]; !ok {
			t.Fatalf("option stamps = %v, want a row for %s", stamps, kind)
		}
	}
	if len(stamps) != 3 {
		t.Fatalf("option stamps = %v, want case_new, case_sla and escalation only", stamps)
	}
	for kind, st := range stamps {
		if st[0] == nil || *st[0] != fx.actor {
			t.Errorf("%s created_by = %v, want %s", kind, st[0], fx.actor)
		}
		wantUpdated := kind == "case_new"
		if got := st[1] != nil && *st[1] == fx.actor; got != wantUpdated {
			t.Errorf("%s updated_by = %v, want stamped only on the changed option", kind, st[1])
		}
	}

	// Update replaces the fields and options; every ABT is stored as NULL.
	saved, err := repo.UpdateRule(ctx, fx.actor, id, setABTRule(ABTAlertRuleWrite{
		TeamKey: "", Options: []domain.ABTAlertOption{{Kind: "security_report_sla", SLALevels: []int{100}}},
	}), "", "")
	if err != nil || saved == nil {
		t.Fatalf("UpdateRule: %v, %v", saved, err)
	}
	if saved.TeamKey != "" || len(saved.Options) != 1 {
		t.Errorf("UpdateRule returned %+v, want the saved space", saved)
	}
	got, _ = repo.GetRule(ctx, id)
	if got.TeamKey != "" || got.TeamName != "" || len(got.Options) != 1 || got.Options[0].Kind != "security_report_sla" {
		t.Errorf("after update = %+v", got)
	}
	var stored *string
	err = pool.QueryRow(ctx, `SELECT team_key FROM abt_alert_rule WHERE id = $1::uuid`, id).Scan(&stored)
	if err != nil || stored != nil {
		t.Errorf("team_key = %v, %v; want NULL for every ABT", stored, err)
	}

	// Two spaces for the same ABT are fine: both are saved.
	var dracoSpaces []string
	for _, kind := range []string{"case_wow", "escalation"} {
		row, err := repo.CreateRule(ctx, fx.actor, ABTAlertRuleWrite{
			TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: kind}},
		}, abtFixtureWebhook, "h")
		if err != nil {
			t.Fatalf("CreateRule for Draco (%s): %v", kind, err)
		}
		dracoSpaces = append(dracoSpaces, row.ID)
	}
	for _, sid := range dracoSpaces {
		if r, err := repo.GetRule(ctx, sid); err != nil || r == nil || r.TeamKey != fx.draco.key {
			t.Errorf("Draco space %s = %+v, %v; want it saved for Draco", sid, r, err)
		}
	}

	// Every-ABT spaces list before an ABT's.
	list, err := repo.ListRules(ctx)
	if err != nil {
		t.Fatalf("ListRules: %v", err)
	}
	var ours []string
	for _, r := range list {
		if r.ID == id || slices.Contains(dracoSpaces, r.ID) {
			ours = append(ours, r.ID)
		}
	}
	if len(ours) != 3 || ours[0] != id {
		t.Errorf("ListRules order = %v; want the every-ABT space %s first, then both Draco spaces", ours, id)
	}

	// Test-card cooldown: one statement decides.
	now := time.Now().UTC().Truncate(time.Second)
	sentTo, err := repo.Webhook(ctx, id)
	if err != nil {
		t.Fatalf("Webhook: %v", err)
	}
	if c, err := repo.ClaimTest(ctx, fx.actor, id, sentTo.SetAt, abtTestURLHash(id), now, now.Add(-2*time.Minute)); err != nil || c != ABTTestClaimed {
		t.Fatalf("first ClaimTest: %v, %v", c, err)
	}
	if c, _ := repo.ClaimTest(ctx, fx.actor, id, sentTo.SetAt, abtTestURLHash(id), now.Add(time.Second), now.Add(-2*time.Minute)); c != ABTTestTooSoon {
		t.Errorf("a second test within the cooldown = %v, want too soon", c)
	}
	if ok, err := repo.RecordTest(ctx, fx.actor, id, sentTo.SetAt, "delivered", now); err != nil || !ok {
		t.Fatalf("RecordTest = %v, %v; want recorded", ok, err)
	}

	// A new URL replaces the old and clears the last test's result but keeps
	// last_test_at, which the test cooldown runs from.
	other := "https://chat.googleapis.com/v1/spaces/OTHER/messages?key=k&token=t"
	cur, _ := repo.GetRule(ctx, id)
	testedAt := cur.LastTestAt
	if saved, err := repo.UpdateRule(ctx, fx.actor, id,
		setABTRule(ABTAlertRuleWrite{TeamKey: cur.TeamKey, Options: cur.Options}), other, "spaces/OTHER · …t"); err != nil || saved == nil {
		t.Fatalf("UpdateRule with a new webhook: %v, %v", saved, err)
	}
	got, _ = repo.GetRule(ctx, id)
	if got.LastTestStatus != nil {
		t.Error("a new webhook kept the old URL's test result")
	}
	// A test of the old URL that finishes after the change is not recorded
	// against the new one.
	if ok, err := repo.RecordTest(ctx, fx.actor, id, sentTo.SetAt, "delivered", now); err != nil || ok {
		t.Errorf("RecordTest for the replaced URL = %v, %v; want not recorded", ok, err)
	}
	if got, _ := repo.GetRule(ctx, id); got.LastTestStatus != nil {
		t.Errorf("the new webhook shows the old URL's test result %q", *got.LastTestStatus)
	}
	if testedAt != nil && (got.LastTestAt == nil || !got.LastTestAt.Equal(*testedAt)) {
		t.Errorf("last test time = %v, want it kept (%v) so the cooldown holds", got.LastTestAt, testedAt)
	}
	// A test claimed later (after the first outlived the cooldown) owns the
	// result: the earlier test's late result is not recorded over it.
	newHook, err := repo.Webhook(ctx, id)
	if err != nil {
		t.Fatalf("Webhook after the change: %v", err)
	}
	later := now.Add(3 * time.Minute)
	// A claim with the replaced URL's version sends nothing and starts no
	// cooldown.
	if c, err := repo.ClaimTest(ctx, fx.actor, id, sentTo.SetAt, abtTestURLHash(id), later, later.Add(-2*time.Minute)); err != nil ||
		c != ABTTestWebhookChanged {
		t.Fatalf("ClaimTest with the replaced URL = %v, %v; want webhook changed", c, err)
	}
	if got, _ := repo.GetRule(ctx, id); got.LastTestAt == nil || !got.LastTestAt.Equal(*testedAt) {
		t.Errorf("last test time = %v after a refused claim, want it kept (%v)", got.LastTestAt, testedAt)
	}
	if c, err := repo.ClaimTest(ctx, fx.actor, id, newHook.SetAt, abtTestURLHash(id), later, later.Add(-2*time.Minute)); err != nil || c != ABTTestClaimed {
		t.Fatalf("later ClaimTest = %v, %v; want claimed", c, err)
	}
	if ok, err := repo.RecordTest(ctx, fx.actor, id, newHook.SetAt, "failed", now); err != nil || ok {
		t.Errorf("RecordTest for the superseded claim = %v, %v; want not recorded", ok, err)
	}
	if ok, err := repo.RecordTest(ctx, fx.actor, id, newHook.SetAt, "delivered", later); err != nil || !ok {
		t.Errorf("RecordTest for the latest claim = %v, %v; want recorded", ok, err)
	}
	// A new claim clears that result: it no longer describes the latest test.
	latest := later.Add(3 * time.Minute)
	if c, err := repo.ClaimTest(ctx, fx.actor, id, newHook.SetAt, abtTestURLHash(id), latest, latest.Add(-2*time.Minute)); err != nil ||
		c != ABTTestClaimed {
		t.Fatalf("latest ClaimTest = %v, %v; want claimed", c, err)
	}
	if got, _ := repo.GetRule(ctx, id); got.LastTestStatus != nil || got.LastTestAt == nil || !got.LastTestAt.Equal(latest) {
		t.Errorf("after a claim: last test %v at %v, want no result at %v", got.LastTestStatus, got.LastTestAt, latest)
	}
	if ok, err := repo.RecordTest(ctx, fx.actor, id, newHook.SetAt, "delivered", latest); err != nil || !ok {
		t.Errorf("RecordTest for the latest claim = %v, %v; want recorded", ok, err)
	}
	if got, _ := repo.GetRule(ctx, id); got.LastTestStatus == nil || *got.LastTestStatus != "delivered" ||
		got.LastTestAt == nil || !got.LastTestAt.Equal(latest) {
		t.Errorf("last test = %v at %v, want delivered at %v", got.LastTestStatus, got.LastTestAt, latest)
	}
	snap, err := repo.RuntimeSnapshot(ctx)
	if err != nil || snap.Webhooks[id] != other {
		t.Errorf("RuntimeSnapshot webhook for %s = %q (%v), want the new URL", id, snap.Webhooks[id], err)
	}
	var snapRule bool
	for _, r := range snap.Rules {
		snapRule = snapRule || r.ID == id
	}
	snapTeams := map[string]bool{}
	for _, tm := range snap.Teams {
		snapTeams[tm.Key] = true
	}
	if !snapRule || !snapTeams[fx.draco.key] || snapTeams[fx.americas.key] {
		t.Errorf("RuntimeSnapshot = %d spaces (ours %v), ABTs %v; want ours and only the ABTs", len(snap.Rules), snapRule, snapTeams)
	}

	// The webhook URL never reaches the audit log; the space is audited and
	// names the person.
	var leaked, audited int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE coalesce(old_value::text, '') LIKE '%fixture-token%'
		                           OR coalesce(new_value::text, '') LIKE '%fixture-token%'
		                           OR coalesce(old_value::text, '') LIKE '%token=t%'
		                           OR coalesce(new_value::text, '') LIKE '%token=t%'),
		       count(*) FILTER (WHERE table_name = 'abt_alert_rule' AND created_by = $1)
		  FROM csm_audit_log WHERE table_name LIKE 'abt_alert_rule%'`, fx.actor).Scan(&leaked, &audited); err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	if leaked != 0 {
		t.Errorf("%d audit rows carry the webhook URL", leaked)
	}
	if audited == 0 {
		t.Error("no audit row for the space names the person")
	}

	// Deleting a space takes its webhook with it.
	if found, err := repo.DeleteRule(ctx, fx.actor, id, nil); err != nil || !found {
		t.Fatalf("DeleteRule: %v, %v", found, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM abt_alert_rule_webhook WHERE rule_id = $1::uuid`, id).Scan(&left); err != nil {
		t.Fatalf("count: %v", err)
	}
	if left != 0 {
		t.Errorf("%d webhook rows left after deleting the space", left)
	}
	if found, _ := repo.DeleteRule(ctx, fx.actor, id, nil); found {
		t.Error("deleting a missing space reported found")
	}
}

// A run's cleanup deletes only its own rows: another run on the same database
// keeps its spaces and teams, and its own are gone when it ends.
func TestABTAlertRuleRepo_Integration_RunsKeepEachOthersRows(t *testing.T) {
	repo, pool, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	mine, err := repo.CreateRule(ctx, fx.actor,
		ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_new"}}}, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	var other abtFixture
	var otherSpace string
	t.Run("another run", func(t *testing.T) {
		otherRepo, _, ofx := newABTAlertIntegrationRepo(t)
		other = ofx
		row, err := otherRepo.CreateRule(ctx, ofx.actor,
			ABTAlertRuleWrite{TeamKey: "", Options: []domain.ABTAlertOption{{Kind: "case_new"}}}, abtFixtureWebhook, "h")
		if err != nil {
			t.Fatalf("CreateRule: %v", err)
		}
		otherSpace = row.ID
	})
	count := func(sql string, args ...any) int {
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	if got, err := repo.GetRule(ctx, mine.ID); err != nil || got == nil {
		t.Errorf("this run's space after another run ended = %v, %v; want it kept", got, err)
	}
	if n := count(`SELECT count(*) FROM team WHERE id = ANY($1::uuid[])`,
		[]string{fx.draco.id, fx.vega.id, fx.americas.id}); n != 3 {
		t.Errorf("%d of this run's 3 teams left after another run ended", n)
	}
	if n := count(`SELECT count(*) FROM team WHERE id = ANY($1::uuid[])`,
		[]string{other.draco.id, other.vega.id, other.americas.id}); n != 0 {
		t.Errorf("%d of the other run's teams left after it ended", n)
	}
	if n := count(`SELECT count(*) FROM abt_alert_rule WHERE id = $1::uuid`, otherSpace); n != 0 {
		t.Errorf("the other run's every-ABT space was left behind")
	}
}

// The database refuses what the service would never send.
func TestABTAlertRuleRepo_Integration_Constraints(t *testing.T) {
	repo, _, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	for name, opt := range map[string]domain.ABTAlertOption{
		"unknown kind":                    {Kind: "incident"},
		"unknown severity":                {Kind: "case_wow", Severities: []string{"P1"}},
		"a severity on a security report": {Kind: "security_report_new", Severities: []string{"S1"}},
		"an SLA alert with no level":      {Kind: "case_sla"},
		"an SLA level off the 5% steps":   {Kind: "case_sla", SLALevels: []int{62}},
		"an SLA level below 10%":          {Kind: "case_sla", SLALevels: []int{5}},
		"four SLA levels":                 {Kind: "case_sla", SLALevels: []int{25, 50, 75, 100}},
		"SLA levels on a new-case alert":  {Kind: "case_new", SLALevels: []int{50}},
	} {
		w := ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{opt}}
		if _, err := repo.CreateRule(ctx, fx.actor, w, abtFixtureWebhook, "h"); err == nil {
			t.Errorf("%s: saved, want the database to refuse it", name)
		}
	}
	// Custom levels (0391) are kept as saved.
	custom := ABTAlertRuleWrite{TeamKey: fx.draco.key,
		Options: []domain.ABTAlertOption{{Kind: "case_sla", SLALevels: []int{10, 60, 100}}}}
	customRow, err := repo.CreateRule(ctx, fx.actor, custom, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("custom SLA levels: %v", err)
	}
	id := customRow.ID
	if got, err := repo.GetRule(ctx, id); err != nil || got == nil ||
		!slices.Equal(got.Options[0].SLALevels, []int{10, 60, 100}) {
		t.Errorf("custom SLA levels read back as %+v (%v)", got, err)
	}
	w := ABTAlertRuleWrite{TeamKey: "no-such-team", Options: []domain.ABTAlertOption{{Kind: "case_wow"}}}
	if _, err := repo.CreateRule(ctx, fx.actor, w, abtFixtureWebhook, "h"); err == nil {
		t.Error("unknown team: saved, want the database to refuse it")
	}
}

// setABTRule is a change that writes w whatever the space holds.
func setABTRule(w ABTAlertRuleWrite) ABTAlertRuleChange {
	return func(ABTAlertRuleRow, []domain.ABTAlertTeam) (ABTAlertRuleWrite, error) { return w, nil }
}

// A change waits for one already writing the space and merges with what it
// saved: an options-only change does not put back the team the other moved.
func TestABTAlertRuleRepo_Integration_ConcurrentChangesMerge(t *testing.T) {
	repo, _, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	created, err := repo.CreateRule(ctx, fx.actor,
		ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_new"}}}, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	id := created.ID

	holding, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	defer letGo() // a failed check must not leave the first change waiting
	moved := make(chan error, 1)
	go func() {
		_, err := repo.UpdateRule(ctx, fx.actor, id, func(cur ABTAlertRuleRow, _ []domain.ABTAlertTeam) (ABTAlertRuleWrite, error) {
			close(holding)
			<-release
			return ABTAlertRuleWrite{TeamKey: fx.vega.key, Options: cur.Options}, nil
		}, "", "")
		moved <- err
	}()
	// The first change may fail before it ever holds the lock; never wait
	// on holding alone.
	select {
	case <-holding:
	case err := <-moved:
		t.Fatalf("the first change ended before holding the space's lock: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the first change did not take the space's lock within 10s")
	}

	type result struct {
		saw string
		row *ABTAlertRuleRow
		err error
	}
	waiter, waitBlocked := newABTLockWaiter(t)
	optionsOnly, finished := make(chan result, 1), make(chan struct{})
	go func() {
		defer close(finished)
		var saw string
		row, err := waiter.UpdateRule(ctx, fx.actor, id, func(cur ABTAlertRuleRow, _ []domain.ABTAlertTeam) (ABTAlertRuleWrite, error) {
			saw = cur.TeamKey
			return ABTAlertRuleWrite{TeamKey: cur.TeamKey, Options: []domain.ABTAlertOption{{Kind: "escalation"}}}, nil
		}, "", "")
		optionsOnly <- result{saw, row, err}
	}()
	// t.Fatal in waitBlocked runs the deferred letGo, so the first change ends.
	waitBlocked(finished)
	letGo()
	if err := <-moved; err != nil {
		t.Fatalf("move: %v", err)
	}
	r := <-optionsOnly
	if r.err != nil || r.row == nil {
		t.Fatalf("options-only change: %+v, %v", r.row, r.err)
	}
	if r.saw != fx.vega.key || r.row.TeamKey != fx.vega.key || len(r.row.Options) != 1 || r.row.Options[0].Kind != "escalation" {
		t.Errorf("saw team %q, saved %+v; want Vega kept with the new options", r.saw, r.row)
	}
}

// A change gets the ABTs as they are after it takes the space's lock: a team
// reclassified by a transaction that held that lock is no longer offered.
func TestABTAlertRuleRepo_Integration_ChangeSeesABTsAfterTheLock(t *testing.T) {
	repo, pool, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	created, err := repo.CreateRule(ctx, fx.actor,
		ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_new"}}}, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	id := created.ID

	// Another transaction holds the space and reclassifies Vega.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM abt_alert_rule WHERE id = $1::uuid FOR UPDATE`, id); err != nil {
		t.Fatalf("lock the space: %v", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE team SET type = 'cre' WHERE id = $1::uuid`, fx.vega.id); err != nil {
		t.Fatalf("reclassify Vega: %v", err)
	}
	type result struct {
		abts map[string]bool
		err  error
	}
	waiter, waitBlocked := newABTLockWaiter(t)
	done, finished := make(chan result, 1), make(chan struct{})
	go func() {
		defer close(finished)
		seen := map[string]bool{}
		_, err := waiter.UpdateRule(ctx, fx.actor, id, func(cur ABTAlertRuleRow, abts []domain.ABTAlertTeam) (ABTAlertRuleWrite, error) {
			for _, a := range abts {
				seen[a.Key] = true
			}
			return ABTAlertRuleWrite{TeamKey: cur.TeamKey, Options: cur.Options}, nil
		}, "", "")
		done <- result{seen, err}
	}()
	waitBlocked(finished)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the change did not finish within 10s of the lock's release")
	}
	if r.err != nil {
		t.Fatalf("UpdateRule: %v", r.err)
	}
	if r.abts[fx.vega.key] || !r.abts[fx.draco.key] {
		t.Errorf("the change saw Vega %v and Draco %v as ABTs; want only Draco, as after the lock",
			r.abts[fx.vega.key], r.abts[fx.draco.key])
	}
}

// A delete with a check passes it the space and deletes nothing when the
// check refuses; a missing space is not found and the check is not called.
func TestABTAlertRuleRepo_Integration_DeleteChecksTheSpace(t *testing.T) {
	repo, pool, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	created, err := repo.CreateRule(ctx, fx.actor,
		ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_new"}}}, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	id := created.ID
	errRefused := errors.New("not this space")
	var saw string
	found, err := repo.DeleteRule(ctx, fx.actor, id, func(cur ABTAlertRuleRow) error {
		saw = cur.TeamKey
		return errRefused
	})
	if !errors.Is(err, errRefused) || found {
		t.Fatalf("refused DeleteRule: %v, %v; want the check's error and not found", found, err)
	}
	if saw != fx.draco.key {
		t.Errorf("the check saw team %q, want %q", saw, fx.draco.key)
	}
	var left int
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM abt_alert_rule WHERE id = $1::uuid)
		     + (SELECT count(*) FROM abt_alert_rule_webhook WHERE rule_id = $1::uuid)`, id).Scan(&left); err != nil {
		t.Fatalf("count: %v", err)
	}
	if left != 2 {
		t.Errorf("%d of the space's 2 rows left after a refused delete", left)
	}
	if found, err := repo.DeleteRule(ctx, fx.actor, id, func(ABTAlertRuleRow) error { return nil }); err != nil || !found {
		t.Fatalf("allowed DeleteRule: %v, %v", found, err)
	}
	if got, err := repo.GetRule(ctx, id); err != nil || got != nil {
		t.Errorf("after the delete: %+v, %v; want no space", got, err)
	}
	called := false
	found, err = repo.DeleteRule(ctx, fx.actor, id, func(ABTAlertRuleRow) error { called = true; return nil })
	if err != nil || found || called {
		t.Errorf("DeleteRule of a missing space: found %v, err %v, check called %v; want not found, uncalled", found, err, called)
	}
}

// A delete's check sees the space as it is after its lock: a move committed
// by a transaction that held the space is what the check is given.
func TestABTAlertRuleRepo_Integration_DeleteChecksAfterTheLock(t *testing.T) {
	repo, pool, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	created, err := repo.CreateRule(ctx, fx.actor,
		ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_new"}}}, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	id := created.ID

	// Another transaction holds the space and moves it to Vega.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM abt_alert_rule WHERE id = $1::uuid FOR UPDATE`, id); err != nil {
		t.Fatalf("lock the space: %v", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE abt_alert_rule SET team_key = $2 WHERE id = $1::uuid`, id, fx.vega.key); err != nil {
		t.Fatalf("move the space: %v", err)
	}
	type result struct {
		saw   string
		found bool
		err   error
	}
	errRefused := errors.New("not this space")
	waiter, waitBlocked := newABTLockWaiter(t)
	done, finished := make(chan result, 1), make(chan struct{})
	go func() {
		defer close(finished)
		var saw string
		found, err := waiter.DeleteRule(ctx, fx.actor, id, func(cur ABTAlertRuleRow) error {
			saw = cur.TeamKey
			if cur.TeamKey != fx.draco.key {
				return errRefused
			}
			return nil
		})
		done <- result{saw, found, err}
	}()
	waitBlocked(finished)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the delete did not finish within 10s of the lock's release")
	}
	if r.saw != fx.vega.key || !errors.Is(r.err, errRefused) || r.found {
		t.Errorf("the check saw %q, delete gave %v, %v; want Vega seen and the delete refused", r.saw, r.found, r.err)
	}
	if got, err := repo.GetRule(ctx, id); err != nil || got == nil {
		t.Errorf("after the refused delete: %+v, %v; want the space kept", got, err)
	}
}

// A create or a change of team checks the team in its own transaction and
// holds it there: a team that is not a CRE ABT, or that a sync reclassifies
// while the write waits, is refused; an unchanged team is not checked.
func TestABTAlertRuleRepo_Integration_TeamCheckedInTheWrite(t *testing.T) {
	repo, pool, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	options := []domain.ABTAlertOption{{Kind: "case_new"}}
	if _, err := repo.CreateRule(ctx, fx.actor, ABTAlertRuleWrite{TeamKey: fx.americas.key, Options: options},
		abtFixtureWebhook, "h"); !errors.Is(err, ErrABTTeamNotABT) {
		t.Errorf("CreateRule for a CRE team that is not an ABT: %v, want ErrABTTeamNotABT", err)
	}
	created, err := repo.CreateRule(ctx, fx.actor, ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: options},
		abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	if _, err := repo.UpdateRule(ctx, fx.actor, created.ID,
		setABTRule(ABTAlertRuleWrite{TeamKey: fx.americas.key, Options: options}), "", ""); !errors.Is(err, ErrABTTeamNotABT) {
		t.Errorf("UpdateRule to a team that is not an ABT: %v, want ErrABTTeamNotABT", err)
	}
	// Draco reclassified: its space keeps it and can still be changed.
	mustExec(t, pool, `UPDATE team SET type = 'cre' WHERE id = $1::uuid`, fx.draco.id)
	if saved, err := repo.UpdateRule(ctx, fx.actor, created.ID, setABTRule(ABTAlertRuleWrite{
		TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "escalation"}}}), "", ""); err != nil || saved == nil {
		t.Errorf("UpdateRule keeping a reclassified team: %+v, %v; want saved", saved, err)
	}

	// A sync reclassifying Vega holds its row; a create for Vega waits, then
	// sees the change and is refused.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE team SET type = 'cre' WHERE id = $1::uuid`, fx.vega.id); err != nil {
		t.Fatalf("reclassify Vega: %v", err)
	}
	waiter, waitBlocked := newABTLockWaiter(t)
	done, finished := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(finished)
		_, err := waiter.CreateRule(ctx, fx.actor, ABTAlertRuleWrite{TeamKey: fx.vega.key, Options: options},
			abtFixtureWebhook, "h")
		done <- err
	}()
	waitBlocked(finished)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrABTTeamNotABT) {
			t.Errorf("CreateRule for a team reclassified while it waited: %v, want ErrABTTeamNotABT", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the create did not finish within 10s of the team's release")
	}
}

// The webhook table is not audited, and turning it on from the audit admin
// screen (which applies the stored settings) still leaves the URL out (0392).
func TestABTAlertRuleRepo_Integration_WebhookAuditSettings(t *testing.T) {
	_, pool, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	var enabled bool
	var excluded []string
	if err := pool.QueryRow(ctx, `
		SELECT enabled, excluded_columns FROM audit_config
		 WHERE schema_name = current_schema() AND table_name = 'abt_alert_rule_webhook'`).Scan(&enabled, &excluded); err != nil {
		t.Fatalf("read audit_config: %v", err)
	}
	if enabled || !slices.Contains(excluded, "webhook_url") {
		t.Fatalf("abt_alert_rule_webhook audit: enabled %v, excluded %v; want off with webhook_url excluded", enabled, excluded)
	}

	// Turn it on as an approved request would, change a URL, and roll back.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// An id of this run's own, so a parallel run's insert never waits on it.
	var id string
	if err := tx.QueryRow(ctx, `SELECT gen_random_uuid()::text`).Scan(&id); err != nil {
		t.Fatalf("new id: %v", err)
	}
	for _, step := range []struct {
		sql  string
		args []any
	}{
		// Two runs turning the trigger on at once deadlock; take turns.
		{`SELECT pg_advisory_xact_lock(hashtext('abt_alert_rule_webhook audit settings test'))`, nil},
		{`SELECT set_config('app.audit_actor', $1, true)`, []any{fx.actor}},
		{`INSERT INTO abt_alert_rule (id, updated_by) VALUES ($1::uuid, $2)`, []any{id, fx.actor}},
		{`INSERT INTO abt_alert_rule_webhook (rule_id, webhook_url, set_by) VALUES ($1::uuid, $2, 'x')`,
			[]any{id, "https://chat.googleapis.com/v1/spaces/A/messages?key=k&token=old-secret"}},
		{`SELECT register_audit(current_schema(), table_name, key_columns, excluded_columns, masked_columns)
		    FROM audit_config WHERE schema_name = current_schema() AND table_name = 'abt_alert_rule_webhook'`, nil},
		{`UPDATE abt_alert_rule_webhook SET webhook_url = $2, set_by = 'y' WHERE rule_id = $1::uuid`,
			[]any{id, "https://chat.googleapis.com/v1/spaces/A/messages?key=k&token=new-secret"}},
	} {
		if _, err := tx.Exec(ctx, step.sql, step.args...); err != nil {
			t.Fatalf("%s: %v", strings.Fields(step.sql)[0], err)
		}
	}
	var rows, leaked int
	if err := tx.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE coalesce(old_value::text, '') || coalesce(new_value::text, '') LIKE '%secret%')
		  FROM csm_audit_log WHERE table_name = 'abt_alert_rule_webhook' AND record_id LIKE '%' || $1 || '%'`, id).
		Scan(&rows, &leaked); err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	if rows == 0 || leaked != 0 {
		t.Errorf("audit rows %d, carrying the URL %d; want the change logged without the URL", rows, leaked)
	}
}

// updatedOn as a client reads it (JSON, RFC 3339) equals the row's
// updated_on under the change's lock, so an expectedUpdatedOn sent back
// unchanged matches, and one from before a later change does not.
func TestABTAlertRuleRepo_Integration_UpdatedOnRoundTrip(t *testing.T) {
	repo, _, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	created, err := repo.CreateRule(ctx, fx.actor, ABTAlertRuleWrite{
		TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_new"}},
	}, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	b, _ := json.Marshal(created.UpdatedOn)
	var seen time.Time
	if err := json.Unmarshal(b, &seen); err != nil {
		t.Fatalf("round trip: %v", err)
	}
	matches := func(want bool) ABTAlertRuleChange {
		return func(cur ABTAlertRuleRow, _ []domain.ABTAlertTeam) (ABTAlertRuleWrite, error) {
			if got := cur.UpdatedOn.Equal(seen); got != want {
				t.Errorf("updated_on %v equals the client's %v: %v, want %v", cur.UpdatedOn, seen, got, want)
			}
			return ABTAlertRuleWrite{TeamKey: cur.TeamKey, Options: cur.Options}, nil
		}
	}
	if _, err := repo.UpdateRule(ctx, fx.actor, created.ID, matches(true), "", ""); err != nil {
		t.Fatalf("first UpdateRule: %v", err)
	}
	if _, err := repo.UpdateRule(ctx, fx.actor, created.ID, matches(false), "", ""); err != nil {
		t.Fatalf("second UpdateRule: %v", err)
	}
}

// A change that waited on the space's lock stamps updated_on after the change
// it waited for committed, not when its own transaction began, so updatedOn
// never goes backwards and an editor's expectedUpdatedOn stays ordered.
func TestABTAlertRuleRepo_Integration_UpdatedOnAfterTheLockWait(t *testing.T) {
	repo, pool, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	created, err := repo.CreateRule(ctx, fx.actor, ABTAlertRuleWrite{
		TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_new"}},
	}, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM abt_alert_rule WHERE id = $1::uuid FOR UPDATE`, created.ID); err != nil {
		t.Fatalf("lock the space: %v", err)
	}
	type result struct {
		row *ABTAlertRuleRow
		err error
	}
	waiter, waitBlocked := newABTLockWaiter(t)
	done, finished := make(chan result, 1), make(chan struct{})
	go func() {
		defer close(finished)
		row, err := waiter.UpdateRule(ctx, fx.actor, created.ID, func(cur ABTAlertRuleRow, _ []domain.ABTAlertTeam) (ABTAlertRuleWrite, error) {
			return ABTAlertRuleWrite{TeamKey: cur.TeamKey, Options: cur.Options}, nil
		}, "", "")
		done <- result{row, err}
	}()
	waitBlocked(finished)
	// The holder saves the space after the waiter's transaction began.
	var held time.Time
	if err := tx.QueryRow(ctx, `
		UPDATE abt_alert_rule SET updated_on = clock_timestamp() WHERE id = $1::uuid
		RETURNING updated_on`, created.ID).Scan(&held); err != nil {
		t.Fatalf("save under the lock: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the change did not finish within 10s of the lock's release")
	}
	if r.err != nil || r.row == nil {
		t.Fatalf("UpdateRule: %+v, %v", r.row, r.err)
	}
	if !r.row.UpdatedOn.After(held) {
		t.Errorf("updated_on %v is not after the change it waited for (%v)", r.row.UpdatedOn, held)
	}
}

// The guard on audit_config (0394) keeps webhook_url excluded whatever writes
// abt_alert_rule_webhook's audit settings, and leaves every other row alone.
// Each step runs in a transaction that is rolled back.
func TestABTAlertRuleRepo_Integration_WebhookAuditGuard(t *testing.T) {
	_, pool, _ := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	const lock = `SELECT pg_advisory_xact_lock(hashtext('abt_alert_rule_webhook audit settings test'))`
	readRow := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}, schema, table string) (enabled bool, excluded []string) {
		t.Helper()
		if err := q.QueryRow(ctx, `
			SELECT enabled, excluded_columns FROM audit_config
			 WHERE schema_name = `+schema+` AND table_name = $1`, table).Scan(&enabled, &excluded); err != nil {
			t.Fatalf("read audit_config for %s: %v", table, err)
		}
		return enabled, excluded
	}
	// inTx runs steps, then reports the last step's error, rolling back.
	inTx := func(check func(tx pgx.Tx), steps ...string) error {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, lock); err != nil {
			t.Fatalf("lock: %v", err)
		}
		for _, sql := range steps {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
		if check != nil {
			check(tx)
		}
		return nil
	}
	refused := func(err error, what string) {
		t.Helper()
		// The constraint name is what the audit admin service maps to a plain 409.
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "abt_alert_rule_webhook_audit_guard" ||
			!IsABTWebhookAuditGuard(err) {
			t.Errorf("%s: got %v, want refused by abt_alert_rule_webhook_audit_guard (check_violation)", what, err)
		}
	}

	// Turning it on without webhook_url excluded is refused; the stored row is unchanged.
	refused(inTx(nil, `SELECT register_audit(current_schema(), 'abt_alert_rule_webhook', NULL, '{}', '{}')`),
		"register_audit with nothing excluded")
	if _, excluded := readRow(pool, "current_schema()", "abt_alert_rule_webhook"); !slices.Contains(excluded, "webhook_url") {
		t.Errorf("excluded = %v after a refused turn-on, want webhook_url", excluded)
	}
	// Turning it on with it excluded works.
	if err := inTx(func(tx pgx.Tx) {
		if enabled, excluded := readRow(tx, "current_schema()", "abt_alert_rule_webhook"); !enabled ||
			!slices.Contains(excluded, "webhook_url") {
			t.Errorf("turned on: enabled %v, excluded %v", enabled, excluded)
		}
	}, `SELECT register_audit(current_schema(), 'abt_alert_rule_webhook', NULL, ARRAY['webhook_url'], '{}')`); err != nil {
		t.Errorf("register_audit with webhook_url excluded: %v", err)
	}
	// An UPDATE of the row while it is off that drops webhook_url keeps it.
	if err := inTx(func(tx pgx.Tx) {
		if _, excluded := readRow(tx, "current_schema()", "abt_alert_rule_webhook"); !slices.Equal(excluded, []string{"webhook_url"}) {
			t.Errorf("excluded after an UPDATE dropping it = %v, want [webhook_url]", excluded)
		}
	}, `UPDATE audit_config SET excluded_columns = '{}'
	     WHERE schema_name = current_schema() AND table_name = 'abt_alert_rule_webhook'`); err != nil {
		t.Errorf("UPDATE of the row while off: %v", err)
	}
	// Neither a key nor a masked webhook_url is accepted.
	refused(inTx(nil, `SELECT register_audit(current_schema(), 'abt_alert_rule_webhook', ARRAY['webhook_url'], '{}', '{}')`),
		"webhook_url as a key")
	refused(inTx(nil, `SELECT register_audit(current_schema(), 'abt_alert_rule_webhook', NULL, ARRAY['webhook_url'], ARRAY['webhook_url'])`),
		"webhook_url masked")
	refused(inTx(nil, `UPDATE audit_config SET masked_columns = ARRAY['webhook_url']
	                    WHERE schema_name = current_schema() AND table_name = 'abt_alert_rule_webhook'`),
		"an UPDATE masking webhook_url")

	// Other rows are untouched: another table, and the same name in another schema.
	if err := inTx(func(tx pgx.Tx) {
		for _, row := range [][2]string{{"current_schema()", "abt_guard_probe"}, {"'abt_guard_other_schema'", "abt_alert_rule_webhook"}} {
			if _, excluded := readRow(tx, row[0], row[1]); len(excluded) != 0 {
				t.Errorf("%s.%s excluded = %v, want it left empty", row[0], row[1], excluded)
			}
		}
	},
		`INSERT INTO audit_config (schema_name, table_name, enabled, reason) VALUES (current_schema(), 'abt_guard_probe', false, 'probe')`,
		`INSERT INTO audit_config (schema_name, table_name, enabled, reason) VALUES ('abt_guard_other_schema', 'abt_alert_rule_webhook', false, 'probe')`,
	); err != nil {
		t.Errorf("rows for other tables: %v", err)
	}
}

// A no-ABT space (0393) has no team, is read back and listed as such, can move
// to a team and back, and the database refuses one that also names a team.
func TestABTAlertRuleRepo_Integration_NoABT(t *testing.T) {
	repo, pool, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	options := []domain.ABTAlertOption{{Kind: "case_new"}}
	created, err := repo.CreateRule(ctx, fx.actor, ABTAlertRuleWrite{NoABT: true, Options: options}, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule no ABT: %v", err)
	}
	if !created.NoABT || created.TeamKey != "" || created.TeamName != "" {
		t.Errorf("created = %+v, want no_abt with no team", created)
	}
	id := created.ID
	every, err := repo.CreateRule(ctx, fx.actor, ABTAlertRuleWrite{Options: options}, abtFixtureWebhook, "h")
	if err != nil {
		t.Fatalf("CreateRule every ABT: %v", err)
	}
	if every.NoABT {
		t.Errorf("every-ABT space = %+v, want no_abt false", every)
	}

	snap, err := repo.RuntimeSnapshot(ctx)
	if err != nil {
		t.Fatalf("RuntimeSnapshot: %v", err)
	}
	found := false
	for _, r := range snap.Rules {
		if r.ID == id {
			found = r.NoABT && r.TeamKey == "" && snap.Webhooks[id] == abtFixtureWebhook
		}
	}
	if !found {
		t.Error("the snapshot lacks the no-ABT space, its flag or its URL")
	}

	// To a team clears the flag; back to no ABT clears the team.
	saved, err := repo.UpdateRule(ctx, fx.actor, id, setABTRule(ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: options}), "", "")
	if err != nil || saved == nil || saved.NoABT || saved.TeamKey != fx.draco.key {
		t.Fatalf("to Draco: %+v, %v", saved, err)
	}
	saved, err = repo.UpdateRule(ctx, fx.actor, id, setABTRule(ABTAlertRuleWrite{NoABT: true, Options: options}), "", "")
	if err != nil || saved == nil || !saved.NoABT || saved.TeamKey != "" {
		t.Fatalf("back to no ABT: %+v, %v", saved, err)
	}
	// The column is audited like the rest of the space (0390's registration).
	var logged int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM csm_audit_log
		 WHERE table_name = 'abt_alert_rule' AND field_name = 'no_abt' AND created_by = $1`, fx.actor).Scan(&logged); err != nil {
		t.Fatalf("count no_abt audit rows: %v", err)
	}
	if logged != 2 {
		t.Errorf("no_abt audit rows = %d, want 2 (off, then on)", logged)
	}

	// The CHECK: no ABT and a team together are refused, on insert and update.
	if _, err := repo.CreateRule(ctx, fx.actor,
		ABTAlertRuleWrite{NoABT: true, TeamKey: fx.draco.key, Options: options}, abtFixtureWebhook, "h"); err == nil {
		t.Error("CreateRule no ABT with a team: saved, want the database to refuse it")
	}
	if _, err := repo.UpdateRule(ctx, fx.actor, every.ID,
		setABTRule(ABTAlertRuleWrite{NoABT: true, TeamKey: fx.vega.key, Options: options}), "", ""); err == nil {
		t.Error("UpdateRule no ABT with a team: saved, want the database to refuse it")
	}
	if got, err := repo.GetRule(ctx, every.ID); err != nil || got == nil || got.NoABT || got.TeamKey != "" {
		t.Errorf("a refused update changed the every-ABT space: %+v, %v", got, err)
	}
}

// abtTestURLHash stands for a webhook URL's SHA-256 in ClaimTest: seeded with
// a space id, so each test's URL wait is its own.
func abtTestURLHash(seed string) []byte {
	h := sha256.Sum256([]byte("abt-test-url:" + seed))
	return h[:]
}

// The test-card wait is per URL too: a second space with the same URL gets no
// claim within two minutes, and its own wait is left as it was (the whole
// claim rolls back).
func TestABTAlertRuleRepo_Integration_TestCardWaitsPerURL(t *testing.T) {
	repo, _, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	create := func() string {
		t.Helper()
		row, err := repo.CreateRule(ctx, fx.actor,
			ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_new"}}}, abtFixtureWebhook, "h")
		if err != nil {
			t.Fatalf("CreateRule: %v", err)
		}
		return row.ID
	}
	first, second := create(), create()
	url := abtTestURLHash(first) // both spaces' URL
	now := time.Now().UTC().Truncate(time.Second)
	hookOf := func(id string) time.Time {
		t.Helper()
		w, err := repo.Webhook(ctx, id)
		if err != nil {
			t.Fatalf("Webhook: %v", err)
		}
		return w.SetAt
	}
	if c, err := repo.ClaimTest(ctx, fx.actor, first, hookOf(first), url, now, now.Add(-2*time.Minute)); err != nil || c != ABTTestClaimed {
		t.Fatalf("first space's test = %v, %v; want claimed", c, err)
	}
	if c, err := repo.ClaimTest(ctx, fx.actor, second, hookOf(second), url, now.Add(time.Second),
		now.Add(time.Second-2*time.Minute)); err != nil || c != ABTTestTooSoon {
		t.Fatalf("second space, same URL = %v, %v; want too soon", c, err)
	}
	if got, _ := repo.GetRule(ctx, second); got.LastTestAt != nil {
		t.Errorf("second space's last test = %v, want none: the refused claim rolls back", got.LastTestAt)
	}
	later := now.Add(2 * time.Minute)
	if c, err := repo.ClaimTest(ctx, fx.actor, second, hookOf(second), url, later, later.Add(-2*time.Minute)); err != nil || c != ABTTestClaimed {
		t.Errorf("second space after two minutes = %v, %v; want claimed", c, err)
	}
}
