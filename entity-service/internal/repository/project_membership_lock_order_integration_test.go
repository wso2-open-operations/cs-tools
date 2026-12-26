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
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// TestMembershipWrite_LockOrderAgainstIngestWithUserContactFallback runs a
// membership write by row id and an ingest upsert of the same membership
// against one database, for a row whose account_contact has no sf_id and whose
// contact key therefore comes from the linked user. The two are interleaved by
// condition, not by sleeping: the write stays inside its plan (holding whatever
// locks it took before the plan) until the ingest, started during that window,
// is blocked on a lock. If the write took the row lock without the contact
// lock, the ingest holds the contact lock and waits for the row while the
// write, once released, waits for the contact lock: a deadlock. With the
// contact lock taken first, the ingest waits at the contact lock and both
// complete. Skipped unless ENTITY_TEST_DATABASE_URL is set.
func TestMembershipWrite_LockOrderAgainstIngestWithUserContactFallback(t *testing.T) {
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
		accountID   = "5fd00000-0000-4000-8000-00000000000a"
		projectID   = "5fd00000-0000-4000-8000-000000000002"
		userID      = "5fd00000-0000-4000-8000-0000000000e1"
		contactID   = "5fd00000-0000-4000-8000-0000000000d1"
		rowID       = "5fd00000-0000-4000-8000-0000000000a1"
		projectKey  = "LOCKORD1"
		email       = "jane.doe@example.com"
		userSfID    = "003000000000099AAA"
		membershipS = "a0e000000000099AAA"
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
	clean()
	t.Cleanup(clean)

	exec(`INSERT INTO account (id, created_on, updated_on, created_by, updated_by, name, number)
		VALUES ($1, now(), now(), 't', 't', 'LOCKORD-A', 'LOCKORD-A')`, accountID)
	exec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, name, account_id)
		VALUES ($1, now(), now(), 't', 't', $2, $2, $3)`, projectID, projectKey, accountID)
	exec(`INSERT INTO "user" (id, created_on, updated_on, created_by, updated_by, user_name, email, sf_id)
		VALUES ($1, now(), now(), 't', 't', $2, $2, $3)`, userID, email, userSfID)
	// The account_contact has NO sf_id; only the user carries the Contact id.
	exec(`INSERT INTO account_contact (id, created_on, updated_on, created_by, updated_by, user_name, account_id, user_id)
		VALUES ($1, now(), now(), 't', 't', $2, $3, $4)`, contactID, email, accountID, userID)
	exec(`INSERT INTO project_contact (id, created_on, updated_on, created_by, updated_by, email, account_contact_id, project_id, state, sf_id)
		VALUES ($1, now(), now(), 't', 't', $2, $3, $4, 'REGISTERED'::project_contact_state_enum, $5)`,
		rowID, email, contactID, projectID, membershipS)

	upsert := func(actor string) domain.SalesforceMembershipUpsert {
		return domain.SalesforceMembershipUpsert{
			MembershipSfID: membershipS,
			State:          domain.MembershipStateRegistered,
			Type:           domain.MembershipTypeOwnContact,
			Email:          email,
			Actor:          actor,
			ContactSfID:    userSfID,
			ContactEmail:   email,
			ContactName:    "Jane Doe",
			ProjectKey:     projectKey,
		}
	}
	step := domain.UpsertOnboardingStepRequest{
		MembershipSfID: membershipS, Step: domain.OnboardingStepDatabase, Status: domain.OnboardingStepSucceeded,
		EventType: domain.SalesforceEventUpdated, EventModifiedOn: time.Now().UTC(), Email: email,
	}

	// The ingest runs on its own pool whose connections carry a name unique to
	// this run, so the wait below watches that backend and no other session.
	ingestApp := fmt.Sprintf("lockorder-ingest-%d", time.Now().UnixNano())
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = ingestApp
	ingestPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect (ingest): %v", err)
	}
	t.Cleanup(ingestPool.Close)

	repo := NewProjectMembershipRepository(NewScoped(pool))
	ingestRepo := NewProjectMembershipRepository(NewScoped(ingestPool))
	inPlan, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releasePlan := func() { releaseOnce.Do(func() { close(release) }) }
	var writeErr, ingestErr error
	var wg sync.WaitGroup
	// Registered after the fixture cleanup, so it runs first: on any failure
	// path the plan is released, outstanding database work is cancelled and
	// both goroutines have ended before the fixture rows are deleted.
	runCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(func() {
		releasePlan()
		cancel()
		wg.Wait()
	})

	wg.Add(1)
	go func() {
		defer wg.Done()
		_, writeErr = repo.UpsertWithinRow(runCtx, projectID, rowID, func(context.Context, MembershipWriteContext) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error) {
			close(inPlan)
			<-release
			return upsert(domain.PortalMembershipWriteActor), step, nil
		})
	}()

	select {
	case <-inPlan:
	case <-time.After(20 * time.Second):
		t.Fatal("the write never reached its plan")
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		_, ingestErr = ingestRepo.Upsert(runCtx, upsert(""), step)
	}()

	// Wait, by condition, for the ingest backend (and only it) to be blocked on
	// a lock.
	deadline := time.Now().Add(20 * time.Second)
	for {
		var waiting int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND application_name = $1 AND wait_event_type = 'Lock'`, ingestApp).Scan(&waiting); err != nil {
			t.Fatalf("poll the ingest backend: %v", err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the ingest never blocked on a lock while the write held its locks")
		}
		time.Sleep(20 * time.Millisecond)
	}
	releasePlan()
	wg.Wait()

	for name, err := range map[string]error{"write": writeErr, "ingest": ingestErr} {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "40P01" {
			t.Errorf("%s transaction was aborted by a deadlock: %v", name, err)
		} else if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
