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

// CreateCallRequest only accepts a case in Work in progress, Awaiting info,
// Waiting on WSO2, Solution proposed or Reopened; any other state is a conflict
// naming the state, and nothing is inserted. Same DSN and skip-when-unset
// pattern as the other call request integration tests:
//
//	CASE_STATS_TEST_DSN=postgres://... go test ./internal/repository/ -run TestCallRequestCaseStateIntegration

package repository_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	crsProjectID = "39c11111-1111-1111-1111-111111111111"
	crsCaseID    = "39c22222-0000-0000-0000-000000000001"
	crsUserID    = "39c33333-0000-0000-0000-000000000001"
	crsMissingID = "39c22222-0000-0000-0000-0000000000ff"
)

func TestCallRequestCaseStateIntegration(t *testing.T) {
	pool := caseStatsPool(t)
	scoped := repository.NewScoped(pool)
	ctx := repository.WithSystemIdentity(context.Background())

	cleanup := func() {
		_, _ = scoped.Exec(ctx, `DELETE FROM customer_call WHERE work_item_id = $1`, crsCaseID)
		_, _ = scoped.Exec(ctx, `DELETE FROM "case" WHERE id = $1`, crsCaseID)
		_, _ = scoped.Exec(ctx, `DELETE FROM work_item WHERE id = $1`, crsCaseID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, crsUserID)
		_, _ = pool.Exec(ctx, `DELETE FROM project WHERE id = $1`, crsProjectID)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := scoped.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	mustExec(`INSERT INTO project (id, created_on, updated_on, created_by, updated_by, key, sf_id, end_date)
	          VALUES ($1, now(), now(), 'crs-test', 'crs-test', 'CRSTEST', 'sf-crstest', (now() + INTERVAL '30 days')::date)`, crsProjectID)
	mustExec(`INSERT INTO "user" (id, created_on, updated_on, user_name) VALUES ($1, now(), now(), 'crs-test-caller')`, crsUserID)
	mustExec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type, project_id)
	          VALUES ($1, now(), now(), 'crs-test', 'crs-test', 'CRSCASE01', 'crs-wso2-id', 'call request state test', 'CASE', $2)`,
		crsCaseID, crsProjectID)
	mustExec(`INSERT INTO "case" (id, state, severity) VALUES ($1, 'OPEN'::case_state_enum, 'S3'::case_severity_enum)`, crsCaseID)

	repo := repository.NewCallRequestRepository(scoped)
	create := func(caseID string) error {
		_, err := repo.CreateCallRequest(ctx, domain.CreateCallRequestRequest{
			CaseID: caseID, Reason: "state test", UTCTimes: []string{"2030-01-01T10:00:00Z"}, DurationMinutes: 30,
		}, crsUserID, "jane.doe@example.com")
		return err
	}
	setState := func(state string) {
		t.Helper()
		mustExec(`UPDATE "case" SET state = $2::case_state_enum WHERE id = $1`, crsCaseID, state)
	}
	count := func() int {
		t.Helper()
		var n int
		if err := scoped.QueryRow(ctx, `SELECT count(*) FROM customer_call WHERE work_item_id = $1`, crsCaseID).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}

	for _, tc := range []struct{ state, label string }{{"OPEN", "Open"}, {"CLOSED", "Closed"}} {
		setState(tc.state)
		err := create(crsCaseID)
		var conflict *apierror.ConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("case in %s: err = %v, want ConflictError", tc.state, err)
		}
		if !strings.Contains(conflict.Msg, "(this one is "+tc.label+")") {
			t.Errorf("case in %s: message %q does not name the state", tc.state, conflict.Msg)
		}
	}
	if n := count(); n != 0 {
		t.Fatalf("refused creates inserted %d call requests, want 0", n)
	}

	allowed := []string{"WORK_IN_PROGRESS", "AWAITING_INFO", "WAITING_ON_WSO2", "SOLUTION_PROPOSED", "REOPENED"}
	for _, state := range allowed {
		setState(state)
		if err := create(crsCaseID); err != nil {
			t.Errorf("case in %s: unexpected error %v", state, err)
		}
	}
	if n := count(); n != len(allowed) {
		t.Errorf("got %d call requests, want %d", n, len(allowed))
	}

	var notFound *apierror.NotFoundError
	if err := create(crsMissingID); !errors.As(err, &notFound) {
		t.Errorf("missing case: err = %v, want NotFoundError", err)
	}

	// A closure committed while the create is running must still refuse it:
	// the create waits on the case row and re-checks it as committed.
	setState("WORK_IN_PROGRESS")
	before := count()
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(context.Background(), `SELECT set_config('app.is_internal', 'true', true)`); err != nil {
		t.Fatalf("set identity: %v", err)
	}
	if _, err := tx.Exec(context.Background(), `UPDATE "case" SET state = 'CLOSED'::case_state_enum WHERE id = $1`, crsCaseID); err != nil {
		t.Fatalf("close case: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- create(crsCaseID) }()
	waitForLockWait(t, pool, "INSERT INTO customer_call")
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("commit closure: %v", err)
	}
	var conflict *apierror.ConflictError
	if err := <-done; !errors.As(err, &conflict) || !strings.Contains(conflict.Msg, "(this one is Closed)") {
		t.Errorf("create racing a closure: err = %v, want ConflictError naming Closed", err)
	}
	if n := count(); n != before {
		t.Errorf("create racing a closure inserted %d call requests, want 0", n-before)
	}
}

// waitForLockWait waits until a session running a statement containing marker
// is blocked on a lock, so the test knows the statement reached the row the
// open transaction holds.
func waitForLockWait(t *testing.T, pool *pgxpool.Pool, marker string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var waiting bool
		if err := pool.QueryRow(context.Background(),
			`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND position($1 in query) > 0)`,
			marker).Scan(&waiting); err != nil {
			t.Fatalf("pg_stat_activity: %v", err)
		}
		if waiting {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no statement containing %q started waiting on a lock", marker)
}
