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
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const abtMissingRuleID = "abc00000-0000-4000-8000-0000000000ff"

// A space that does not exist reads as nil, an empty URL and not found, never
// as an error.
func TestABTAlertRuleRepo_Integration_MissingSpace(t *testing.T) {
	repo, _, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	if got, err := repo.GetRule(ctx, abtMissingRuleID); err != nil || got != nil {
		t.Errorf("GetRule = %+v, %v; want nil, nil", got, err)
	}
	if hook, err := repo.Webhook(ctx, abtMissingRuleID); err != nil || hook != (ABTAlertWebhook{}) || hook.Space != nil {
		t.Errorf("Webhook = %+v, %v; want empty", hook, err)
	}
	now := time.Now()
	if c, err := repo.ClaimTest(ctx, fx.actor, abtMissingRuleID, now, abtTestURLHash(abtMissingRuleID), now, now); err != nil || c != ABTTestNoSpace {
		t.Errorf("ClaimTest = %v, %v; want no space", c, err)
	}
	w := ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_wow"}}}
	if got, err := repo.UpdateRule(ctx, fx.actor, abtMissingRuleID, setABTRule(w), abtFixtureWebhook, "h"); err != nil || got != nil {
		t.Errorf("UpdateRule = %+v, %v; want not found", got, err)
	}
}

// A change whose second write fails leaves the space as it was: the team, the
// options and the URL are saved together or not at all.
func TestABTAlertRuleRepo_Integration_FailedChangeRollsBack(t *testing.T) {
	repo, _, fx := newABTAlertIntegrationRepo(t)
	ctx := context.Background()
	saved := ABTAlertRuleWrite{TeamKey: fx.draco.key, Options: []domain.ABTAlertOption{{Kind: "case_new"}}}
	created, err := repo.CreateRule(ctx, fx.actor, saved, abtFixtureWebhook, "spaces/FIXTURE · …9z")
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	id := created.ID
	otherURL := "https://chat.googleapis.com/v1/spaces/OTHER/messages?key=other-key&token=other-token"
	moved := ABTAlertRuleWrite{TeamKey: fx.vega.key, Options: []domain.ABTAlertOption{{Kind: "escalation"}}}
	cases := map[string]struct {
		w          ABTAlertRuleWrite
		url, hint  string
		wantErrHas string
	}{
		"an unknown team":             {ABTAlertRuleWrite{TeamKey: "no-such-team", Options: moved.Options}, "", "", "update abt alert rule"},
		"an option the CHECK refuses": {ABTAlertRuleWrite{TeamKey: fx.vega.key, Options: []domain.ABTAlertOption{{Kind: "case_sla"}}}, "", "", "save abt alert rule option"},
		"a hint too long to store":    {moved, otherURL, strings.Repeat("h", 65), "mark abt alert rule webhook set"},
		"a URL too long to store":     {moved, "https://chat.googleapis.com/" + strings.Repeat("x", 2048), "h", "store abt alert rule webhook"},
	}
	for name, tc := range cases {
		saved, err := repo.UpdateRule(ctx, fx.actor, id, setABTRule(tc.w), tc.url, tc.hint)
		if err == nil || !strings.Contains(err.Error(), tc.wantErrHas) {
			t.Errorf("%s: UpdateRule = %+v, %v; want an error from %q", name, saved, err, tc.wantErrHas)
		}
		got, err := repo.GetRule(ctx, id)
		if err != nil || got == nil {
			t.Fatalf("%s: GetRule: %v, %v", name, got, err)
		}
		if got.TeamKey != fx.draco.key || len(got.Options) != 1 || got.Options[0].Kind != "case_new" {
			t.Errorf("%s: space after a failed change = %+v, want it unchanged", name, got)
		}
		if hook, _ := repo.Webhook(ctx, id); hook.URL != abtFixtureWebhook {
			t.Errorf("%s: webhook changed by a failed change", name)
		}
	}
	// A test result the CHECK refuses is not recorded.
	hook, err := repo.Webhook(ctx, id)
	if err != nil {
		t.Fatalf("Webhook: %v", err)
	}
	// Claimed first, so the row matches and only the CHECK can refuse it.
	at := time.Now().UTC().Truncate(time.Second)
	if c, err := repo.ClaimTest(ctx, fx.actor, id, hook.SetAt, abtTestURLHash(id), at, at.Add(-2*time.Minute)); err != nil || c != ABTTestClaimed {
		t.Fatalf("ClaimTest = %v, %v; want claimed", c, err)
	}
	if _, err := repo.RecordTest(ctx, fx.actor, id, hook.SetAt, "maybe", at); err == nil {
		t.Error("RecordTest saved a status outside delivered/failed")
	}
}

// Every call reports a database it cannot reach as an error, wrapped with
// what it was doing, and never as "no rows".
func TestABTAlertRuleRepo_Integration_DatabaseUnreachable(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := context.Background()
	const unreachableActor = "abt.rules.admin@example.test"
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	pool.Close()
	repo := NewABTAlertRuleRepository(pool)
	w := ABTAlertRuleWrite{TeamKey: "abtfixdraco", Options: []domain.ABTAlertOption{{Kind: "case_new"}}}
	now := time.Now()
	calls := map[string]func() error{
		"ABTTeams":         func() error { _, err := repo.ABTTeams(ctx); return err },
		"AmericasTeamKeys": func() error { _, err := repo.AmericasTeamKeys(ctx); return err },
		"ListRules":        func() error { _, err := repo.ListRules(ctx); return err },
		"GetRule":          func() error { _, err := repo.GetRule(ctx, abtMissingRuleID); return err },
		"CreateRule":       func() error { _, err := repo.CreateRule(ctx, unreachableActor, w, abtFixtureWebhook, "h"); return err },
		"UpdateRule": func() error {
			_, err := repo.UpdateRule(ctx, unreachableActor, abtMissingRuleID, setABTRule(w), "", "")
			return err
		},
		"DeleteRule":      func() error { _, err := repo.DeleteRule(ctx, unreachableActor, abtMissingRuleID, nil); return err },
		"Webhook":         func() error { _, err := repo.Webhook(ctx, abtMissingRuleID); return err },
		"RuntimeSnapshot": func() error { _, err := repo.RuntimeSnapshot(ctx); return err },
		"ClaimTest": func() error {
			_, err := repo.ClaimTest(ctx, unreachableActor, abtMissingRuleID, now, abtTestURLHash(abtMissingRuleID), now, now)
			return err
		},
		"RecordTest": func() error {
			_, err := repo.RecordTest(ctx, unreachableActor, abtMissingRuleID, now, "delivered", now)
			return err
		},
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s on a closed pool: no error", name)
		}
	}
}
