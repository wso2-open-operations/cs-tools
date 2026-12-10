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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The Git issue record against a real database (migration 0312), under the
// caller-scoped connection the RLS lint requires. Skipped unless
// ENTITY_TEST_DATABASE_URL is set; it seeds the one case it hangs the rows on.
func TestCaseGitIssueRecordIntegration(t *testing.T) {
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
	// The test seeds its own case (a work item with its "case" row) so it does
	// not depend on what other tests left in a reused database; the rows are
	// removed when it ends, after the Git issue rows that reference them.
	var caseID string
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	system := WithSystemIdentity(ctx)
	scopedSeed := NewScoped(pool)
	if err := scopedSeed.QueryRow(system,
		`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type)
		 VALUES (gen_random_uuid(), now(), now(), 'git-issue-record-it', 'git-issue-record-it', $1, $1, 'git issue record fixture', 'CASE')
		 RETURNING id::text`, "GIR-TEST-"+suffix).Scan(&caseID); err != nil {
		t.Fatalf("seed work_item: %v", err)
	}
	t.Cleanup(func() {
		_, _ = scopedSeed.Exec(system, `DELETE FROM work_item WHERE id = $1`, caseID)
	})
	if _, err := scopedSeed.Exec(system, `INSERT INTO "case" (id, state) VALUES ($1, 'OPEN')`, caseID); err != nil {
		t.Fatalf("seed case: %v", err)
	}
	const repoName = "example-org/git-issue-record-it"
	clean := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM event_outbox WHERE entity_type = $1 AND lower(snapshot->>'repository') = $2`,
			CaseGitIssueOpenedOutboxEntityType, repoName); err != nil {
			t.Fatalf("clean events: %v", err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM case_github_issue WHERE lower(repository) = $1`, repoName); err != nil {
			t.Fatalf("clean: %v", err)
		}
	}
	clean()
	t.Cleanup(clean)

	repo := NewCaseGitIssueRecordRepository(NewScoped(pool))
	staff := WithCallerIdentity(ctx, SearchScope{Unrestricted: true, ViewerEmail: "engineer@example.com"})
	req := domain.RecordCaseGitIssueRequest{Repository: repoName, IssueNumber: 7,
		IssueURL: "https://github.com/" + repoName + "/issues/7", Priority: "P0", ProductName: "Product B"}

	// Scenario: the case's facts are read under the caller's identity.
	facts, err := repo.GitIssueCaseFacts(staff, caseID)
	if err != nil || facts.Number == "" {
		t.Fatalf("facts = %+v, %v", facts, err)
	}
	// Scenario: a work item that is not case-like (no "case" row) is a 404,
	// as an unknown id is: only cases record Git issues.
	var nonCase string
	if err := pool.QueryRow(ctx, `SELECT wi.id::text FROM work_item wi
		WHERE NOT EXISTS (SELECT 1 FROM "case" c WHERE c.id = wi.id) LIMIT 1`).Scan(&nonCase); err == nil {
		if _, err := repo.GitIssueCaseFacts(staff, nonCase); !errors.As(err, new(*apierror.NotFoundError)) {
			t.Fatalf("non-case work item: err = %v, want NotFoundError", err)
		}
	}
	// Scenario: an unknown case is a 404, not an empty record.
	var notFound *apierror.NotFoundError
	if _, err := repo.GitIssueCaseFacts(staff, "00000000-0000-4000-8000-00000000dead"); !errors.As(err, &notFound) {
		t.Fatalf("unknown case: err = %v, want NotFoundError", err)
	}
	// Scenario: the first record is created, with who filed it.
	event := func(g domain.CaseGitIssueRecord) (json.RawMessage, error) {
		return json.Marshal(map[string]any{"caseId": g.CaseID, "repository": g.Repository, "issueNumber": g.IssueNumber})
	}
	g, outboxID, err := repo.Record(staff, "engineer@example.com", caseID, req, event)
	if err != nil || !g.Created || outboxID == 0 || g.OpenedBy != "engineer@example.com" || g.Priority != "P0" || g.ProductName != "Product B" {
		t.Fatalf("first record = %+v, %v", g, err)
	}
	// Scenario: the same issue again, even with the repository in other case,
	// is the stored row (Created false), so the event is published once.
	again := req
	again.Repository = "Example-Org/Git-Issue-Record-IT"
	g2, outbox2, err := repo.Record(staff, "someone-else@example.com", caseID, again, event)
	if err != nil || g2.Created || g2.ID != g.ID || g2.OpenedBy != "engineer@example.com" {
		t.Fatalf("repeat = %+v, %v (first %s)", g2, err, g.ID)
	}
	// Scenario: the event the first call queued is still unpublished, so the
	// repeat names it to be tried again; once published, a repeat names none.
	if outbox2 != outboxID {
		t.Fatalf("repeat's queued event = %d, want the first call's %d", outbox2, outboxID)
	}
	queue := NewCaseGitIssueOpenedOutbox(NewScoped(pool))
	var key string
	if ok, err := queue.Process(staff, outboxID, func(_ context.Context, caseID string, _ json.RawMessage) error {
		key = caseID
		return nil
	}); err != nil || !ok || key != caseID {
		t.Fatalf("process queued event: ok %v, key %q, %v", ok, key, err)
	}
	if _, outbox3, err := repo.Record(staff, "engineer@example.com", caseID, req, event); err != nil || outbox3 != 0 {
		t.Fatalf("after publishing: queued event %d, %v; want none", outbox3, err)
	}
	// Scenario: no caller identity on the context is refused, not run unscoped.
	if _, _, err := repo.Record(ctx, "engineer@example.com", caseID, req, event); !errors.Is(err, ErrNoCallerIdentity) {
		t.Fatalf("no identity: err = %v, want ErrNoCallerIdentity", err)
	}
}
