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

package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// TestMembershipWriteByID_LocksTheNamedRowAgainstConcurrentChanges covers a
// write by row id against changes committed by other sessions. Skipped unless
// ENTITY_TEST_DATABASE_URL is set. Both cases stop the write at a known point
// by condition (a held advisory lock, a polled lock wait), never by sleeping.
func TestMembershipWriteByID_LocksTheNamedRowAgainstConcurrentChanges(t *testing.T) {
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	ctx := WithSystemIdentity(context.Background())
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	const (
		accountID   = "5fe00000-0000-4000-8000-00000000000a"
		projectID   = "5fe00000-0000-4000-8000-000000000002"
		userID      = "5fe00000-0000-4000-8000-0000000000e1"
		contactID   = "5fe00000-0000-4000-8000-0000000000d1"
		rowID       = "5fe00000-0000-4000-8000-0000000000a1"
		projectKey  = "TGTLOCK1"
		email       = "jane.doe@example.com"
		movedEmail  = "jane.roe@example.com"
		userSfID    = "003000000000077AAA"
		membershipS = "a0e000000000077AAA"
	)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%.70s: %v", sql, err)
		}
	}
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM onboarding_step WHERE membership_sf_id = $1`, membershipS)
		_, _ = pool.Exec(ctx, `DELETE FROM project_contact_group WHERE project_contact_id = $1`, rowID)
		_, _ = pool.Exec(ctx, `DELETE FROM project_contact WHERE project_id = $1`, projectID)
		_, _ = pool.Exec(ctx, `DELETE FROM account_contact WHERE account_id = $1`, accountID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE id = $1`, projectID)
		_, _ = pool.Exec(ctx, `DELETE FROM account WHERE id = $1`, accountID)
	}
	seed := func() {
		clean()
		exec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number)
			VALUES ($1, now(), now(), 't', 't', 'TGTLOCK-A', 'TGTLOCK-A')`, accountID)
		exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, account_id)
			VALUES ($1, now(), now(), 't', 't', $2, $2, $3)`, projectID, projectKey, accountID)
		exec(`INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, email, sf_id)
			VALUES ($1, now(), now(), 't', 't', $2, $2, $3)`, userID, email, userSfID)
		exec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, account_id, user_id, sf_id)
			VALUES ($1, now(), now(), 't', 't', $2, $3, $4, $5)`, contactID, email, accountID, userID, userSfID)
		exec(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state, sf_id)
			VALUES ($1, now(), now(), 't', 't', $2, $3, $4, 'REGISTERED'::project_contact_state_enum, $5)`,
			rowID, email, contactID, projectID, membershipS)
	}
	t.Cleanup(clean)

	upsert := domain.SalesforceMembershipUpsert{
		MembershipSfID: membershipS, State: domain.MembershipStateRegistered, Type: domain.MembershipTypeOwnContact,
		Email: email, Actor: domain.PortalMembershipWriteActor, ContactSfID: userSfID, ContactEmail: email,
		ContactName: "Jane Doe", ProjectKey: projectKey,
	}
	step := domain.UpsertOnboardingStepRequest{
		MembershipSfID: membershipS, Step: domain.OnboardingStepDatabase, Status: domain.OnboardingStepSucceeded,
		EventType: domain.SalesforceEventUpdated, EventModifiedOn: time.Now().UTC(), Email: email,
	}
	state := func() string {
		var st string
		if err := pool.QueryRow(ctx, `SELECT state::text FROM project_contact WHERE id = $1`, rowID).Scan(&st); err != nil {
			t.Fatalf("read state: %v", err)
		}
		return st
	}
	const deactivate = `UPDATE project_contact SET state = 'DEACTIVATED'::project_contact_state_enum WHERE id = $1`

	// The address changes after the write resolved it and before it took its
	// locks: the write is refused before its plan runs, and the later
	// deactivation is not overwritten.
	t.Run("address changed between resolution and locking", func(t *testing.T) {
		seed()
		app := fmt.Sprintf("tgtlock-write-%d", time.Now().UnixNano())
		cfg, err := pgxpool.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConnConfig.RuntimeParams["application_name"] = app
		writePool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(writePool.Close)

		// Hold the write's (project, address) key so the write stops right
		// after it has resolved the address.
		holder, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held := true
		t.Cleanup(func() {
			if held {
				_ = holder.Rollback(ctx)
			}
		})
		if err := lockMembershipWriteKey(ctx, holder, projectID, email); err != nil {
			t.Fatal(err)
		}

		planRan := false
		var writeErr error
		done := make(chan struct{})
		runCtx, cancel := context.WithCancel(ctx)
		t.Cleanup(func() { cancel(); <-done })
		go func() {
			defer close(done)
			_, writeErr = NewProjectMembershipRepository(NewScoped(writePool)).UpsertWithinRow(runCtx, projectID, rowID,
				func(context.Context, MembershipWriteContext) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error) {
					planRan = true
					// A deactivation committed while the plan runs.
					dctx, dcancel := context.WithTimeout(ctx, 3*time.Second)
					defer dcancel()
					_, _ = pool.Exec(dctx, deactivate, rowID)
					return upsert, step, nil
				})
		}()

		waitForLockWait(t, pool, app)
		// The write is parked on its key, having read the old address.
		exec(`UPDATE project_contact SET email = $2 WHERE id = $1`, rowID, movedEmail)
		if err := holder.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		held = false
		<-done

		var ce *apierror.ConflictError
		if !errors.As(writeErr, &ce) {
			t.Errorf("err = %v, want a ConflictError", writeErr)
		}
		if planRan {
			t.Error("the plan ran against a row that moved to another address")
		}
		if got := state(); got != "REGISTERED" {
			t.Errorf("state = %s, want the untouched REGISTERED", got)
		}
	})

	// A deactivation committed while the plan runs waits for the write, so the
	// write cannot overwrite it with the state it read.
	t.Run("deactivation during the plan", func(t *testing.T) {
		seed()
		app := fmt.Sprintf("tgtlock-deact-%d", time.Now().UnixNano())
		cfg, err := pgxpool.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConnConfig.RuntimeParams["application_name"] = app
		deactPool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(deactPool.Close)

		// Everything below runs under one bounded context, and the deactivation
		// goroutine has ended before its pool is closed.
		bctx, bcancel := context.WithTimeout(ctx, 30*time.Second)
		defer bcancel()
		deactDone := make(chan struct{})
		deactStarted := false
		t.Cleanup(func() {
			bcancel()
			if deactStarted {
				<-deactDone
			}
		})
		_, err = NewProjectMembershipRepository(NewScoped(pool)).UpsertWithinRow(bctx, projectID, rowID,
			func(context.Context, MembershipWriteContext) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error) {
				deactStarted = true
				go func() {
					defer close(deactDone)
					_, _ = deactPool.Exec(bctx, deactivate, rowID)
				}()
				// Until the deactivation is either blocked on the row or done.
				for {
					select {
					case <-deactDone:
						return upsert, step, nil
					case <-bctx.Done():
						return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, bctx.Err()
					default:
					}
					var waiting int
					if err := pool.QueryRow(bctx, `SELECT count(*) FROM pg_stat_activity
						WHERE datname = current_database() AND application_name = $1 AND wait_event_type = 'Lock'`, app).Scan(&waiting); err != nil {
						return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, fmt.Errorf("poll the deactivation backend: %w", err)
					}
					if waiting > 0 {
						return upsert, step, nil
					}
					time.Sleep(20 * time.Millisecond)
				}
			})
		if err != nil {
			t.Fatalf("write: %v", err)
		}
		// The deactivation is applied once the write has committed.
		deadline := time.Now().Add(10 * time.Second)
		for state() != "DEACTIVATED" {
			if time.Now().After(deadline) {
				t.Fatalf("state = %s, want DEACTIVATED: the write overwrote the deactivation", state())
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

// waitForLockWait blocks until a backend with this application name is waiting
// on a lock.
func waitForLockWait(t *testing.T, pool *pgxpool.Pool, app string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var waiting int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND application_name = $1 AND wait_event_type = 'Lock'`, app).Scan(&waiting); err != nil {
			t.Fatalf("poll lock waiters: %v", err)
		}
		if waiting > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no backend named %s ever waited on a lock", app)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
