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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

// CallAlertStopRepository against a real Postgres with every migration applied
// (0325 call_alert_stop). Skipped without ENTITY_TEST_DATABASE_URL:
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/repository/ -run CallAlertStop

package repository_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const callAlertStopTestTag = "call-alert-stop-test"

func callAlertStopPool(t *testing.T) *pgxpool.Pool {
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
	return pool
}

// cleanCallAlertStopFixtures removes every row this file writes, now and when
// the test ends. Stops are matched by requester email, users by user_name.
func cleanCallAlertStopFixtures(t *testing.T, pool *pgxpool.Pool, emails ...string) {
	t.Helper()
	ctx := context.Background()
	clean := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM call_alert_stop WHERE lower(requested_by) = ANY($1)`, lowerAll(emails)); err != nil {
			t.Fatalf("clean call_alert_stop: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM "user" WHERE created_by = $1`, callAlertStopTestTag); err != nil {
			t.Fatalf("clean user: %v", err)
		}
	}
	clean()
	t.Cleanup(clean)
}

func lowerAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToLower(s)
	}
	return out
}

func seedCallAlertStopUser(t *testing.T, pool *pgxpool.Pool, userName, name, email string, active bool) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
		INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, name, email, is_active)
		VALUES (gen_random_uuid(), now(), now(), $1, $1, $2, $3, $4, $5)`,
		callAlertStopTestTag, userName, name, email, active)
	if err != nil {
		t.Fatalf("seed user %s: %v", userName, err)
	}
}

func TestCallAlertStopRepository_Create_StoresRowAsGiven(t *testing.T) {
	pool := callAlertStopPool(t)
	const email = "rota.admin@example.com"
	cleanCallAlertStopFixtures(t, pool, email)
	repo := repository.NewCallAlertStopRepository(pool)

	requestedOn := time.Now().UTC().Truncate(time.Microsecond)
	got, _, err := repo.Create(context.Background(), repository.CallAlertStopRow{
		TargetType: "git_issue", TargetID: "example-org/example-repo#42",
		Reason: "calls going out by mistake", RequestedBy: email, RequestedOn: requestedOn,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.ID == "" {
		t.Fatal("Create returned an empty id")
	}
	if !got.RequestedOn.Equal(requestedOn) {
		t.Errorf("RequestedOn = %v, want %v", got.RequestedOn, requestedOn)
	}
	if got.TargetType != "git_issue" || got.TargetID != "example-org/example-repo#42" || got.Reason != "calls going out by mistake" {
		t.Errorf("returned stop = %+v", got)
	}

	var typ, id, reason, by string
	var on time.Time
	var published *time.Time
	err = pool.QueryRow(context.Background(), `
		SELECT target_type, target_id, reason, requested_by, requested_on, published_on
		  FROM call_alert_stop WHERE id = $1::uuid`, got.ID).Scan(&typ, &id, &reason, &by, &on, &published)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if typ != "git_issue" || id != "example-org/example-repo#42" || reason != "calls going out by mistake" || by != email {
		t.Errorf("stored row = %q %q %q %q", typ, id, reason, by)
	}
	if !on.Equal(requestedOn) {
		t.Errorf("stored requested_on = %v, want %v", on, requestedOn)
	}
	if published != nil {
		t.Errorf("published_on = %v, want NULL on a new row", published)
	}
}

func TestCallAlertStopRepository_Create_RequesterName(t *testing.T) {
	pool := callAlertStopPool(t)
	repo := repository.NewCallAlertStopRepository(pool)
	row := func(email string) repository.CallAlertStopRow {
		return repository.CallAlertStopRow{TargetType: "case", TargetID: "00000000-0000-4000-8000-0000000000c1",
			Reason: "test", RequestedBy: email, RequestedOn: time.Now().UTC()}
	}

	t.Run("name from the active user, email matched ignoring case", func(t *testing.T) {
		const email = "Rota.Admin@Example.com"
		cleanCallAlertStopFixtures(t, pool, email)
		seedCallAlertStopUser(t, pool, "call-alert-stop-test-active", "Rota Admin", "rota.admin@example.com", true)
		_, name, err := repo.Create(context.Background(), row(email))
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if name != "Rota Admin" {
			t.Errorf("name = %q, want %q", name, "Rota Admin")
		}
	})

	t.Run("an inactive user with the same email is not preferred", func(t *testing.T) {
		const email = "rota.admin@example.com"
		cleanCallAlertStopFixtures(t, pool, email)
		// The inactive row is inserted first and sorts first by user_name, so
		// only the is_active ordering can pick the active one.
		seedCallAlertStopUser(t, pool, "call-alert-stop-test-a-inactive", "Former Rota Admin", email, false)
		seedCallAlertStopUser(t, pool, "call-alert-stop-test-b-active", "Current Rota Admin", email, true)
		_, name, err := repo.Create(context.Background(), row(email))
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if name != "Current Rota Admin" {
			t.Errorf("name = %q, want the active user's %q", name, "Current Rota Admin")
		}
	})

	t.Run("no user row gives an empty name", func(t *testing.T) {
		const email = "nobody.here@example.com"
		cleanCallAlertStopFixtures(t, pool, email)
		got, name, err := repo.Create(context.Background(), row(email))
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if name != "" {
			t.Errorf("name = %q, want empty", name)
		}
		if got.ID == "" {
			t.Error("the stop is still recorded without a user row")
		}
	})
}

func TestCallAlertStopRepository_MarkPublished_OnlyThatRow(t *testing.T) {
	pool := callAlertStopPool(t)
	const email = "rota.admin@example.com"
	cleanCallAlertStopFixtures(t, pool, email)
	repo := repository.NewCallAlertStopRepository(pool)
	ctx := context.Background()

	mk := func(target string) string {
		got, _, err := repo.Create(ctx, repository.CallAlertStopRow{TargetType: "mail_alert", TargetID: target,
			Reason: "test", RequestedBy: email, RequestedOn: time.Now().UTC()})
		if err != nil {
			t.Fatalf("Create %s: %v", target, err)
		}
		return got.ID
	}
	first, second := mk("example-rule-one"), mk("example-rule-two")

	at := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	if err := repo.MarkPublished(ctx, first, at); err != nil {
		t.Fatalf("MarkPublished: %v", err)
	}
	published := func(id string) *time.Time {
		var p *time.Time
		if err := pool.QueryRow(ctx, `SELECT published_on FROM call_alert_stop WHERE id = $1::uuid`, id).Scan(&p); err != nil {
			t.Fatalf("read published_on: %v", err)
		}
		return p
	}
	if p := published(first); p == nil || !p.Equal(at) {
		t.Errorf("first published_on = %v, want %v", p, at)
	}
	if p := published(second); p != nil {
		t.Errorf("second published_on = %v, want NULL", p)
	}
}

func TestCallAlertStopRepository_TargetTypeCheck(t *testing.T) {
	pool := callAlertStopPool(t)
	const email = "rota.admin@example.com"
	cleanCallAlertStopFixtures(t, pool, email)

	_, err := pool.Exec(context.Background(), `
		INSERT INTO call_alert_stop (target_type, target_id, reason, requested_by)
		VALUES ('ticket', 'x', 'test', $1)`, email)
	if err == nil {
		t.Fatal("insert with an unknown target_type succeeded, want the 0325 CHECK to refuse it")
	}
	if !strings.Contains(err.Error(), "call_alert_stop_target_type_check") {
		t.Errorf("error = %v, want call_alert_stop_target_type_check", err)
	}
}

func TestCallAlertStopRepository_Create_CancelledContext(t *testing.T) {
	pool := callAlertStopPool(t)
	const email = "rota.admin@example.com"
	cleanCallAlertStopFixtures(t, pool, email)
	repo := repository.NewCallAlertStopRepository(pool)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := repo.Create(ctx, repository.CallAlertStopRow{TargetType: "case", TargetID: "x",
		Reason: "test", RequestedBy: email, RequestedOn: time.Now().UTC()})
	if err == nil {
		t.Fatal("Create on a cancelled context returned nil")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want it to wrap context.Canceled", err)
	}
	if !strings.Contains(err.Error(), "record call alert stop") {
		t.Errorf("error = %v, want the repository's wrapping message", err)
	}
}
