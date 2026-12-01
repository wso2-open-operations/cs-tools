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
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// The Git issue record against a real database (migration 0312), under the
// caller-scoped connection the RLS lint requires. Skipped unless
// ENTITY_TEST_DATABASE_URL is set; it needs one case to hang the rows on.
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
	var caseID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM work_item WHERE type = 'CASE' LIMIT 1`).Scan(&caseID); err != nil {
		t.Skipf("no case to record against: %v", err)
	}
	const repoName = "example-org/git-issue-record-it"
	clean := func() {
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
	// Scenario: an unknown case is a 404, not an empty record.
	var notFound *apierror.NotFoundError
	if _, err := repo.GitIssueCaseFacts(staff, "00000000-0000-4000-8000-00000000dead"); !errors.As(err, &notFound) {
		t.Fatalf("unknown case: err = %v, want NotFoundError", err)
	}
	// Scenario: the first record is created, with who filed it.
	g, err := repo.Record(staff, "engineer@example.com", caseID, req)
	if err != nil || !g.Created || g.OpenedBy != "engineer@example.com" || g.Priority != "P0" || g.ProductName != "Product B" {
		t.Fatalf("first record = %+v, %v", g, err)
	}
	// Scenario: the same issue again, even with the repository in other case,
	// is the stored row (Created false), so the event is published once.
	again := req
	again.Repository = "Example-Org/Git-Issue-Record-IT"
	g2, err := repo.Record(staff, "someone-else@example.com", caseID, again)
	if err != nil || g2.Created || g2.ID != g.ID || g2.OpenedBy != "engineer@example.com" {
		t.Fatalf("repeat = %+v, %v (first %s)", g2, err, g.ID)
	}
	// Scenario: no caller identity on the context is refused, not run unscoped.
	if _, err := repo.Record(ctx, "engineer@example.com", caseID, req); !errors.Is(err, ErrNoCallerIdentity) {
		t.Fatalf("no identity: err = %v, want ErrNoCallerIdentity", err)
	}
}
