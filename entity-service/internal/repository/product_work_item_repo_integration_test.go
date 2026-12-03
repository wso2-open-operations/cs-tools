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

// Skipped without ENTITY_TEST_DATABASE_URL:
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/repository/ -run TestRegisterManualProductDiscussion_LongFooterValues

package repository_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const pwiLongCaseWI = "5d1a1000-0000-4000-8000-000000000001"

// The footer values of a linked issue come from its user-editable body; a long
// one is capped to the column width instead of failing the insert (SQLSTATE 22001).
func TestRegisterManualProductDiscussion_LongFooterValues(t *testing.T) {
	url := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	ctx := repository.WithSystemIdentity(context.Background())
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close) // registered first, so it runs after the row cleanup below
	const repoName = "long-footer-test"
	clean := func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM work_item WHERE id IN (SELECT work_item_id FROM github_issue_link WHERE repository = $1)`, repoName)
		_, _ = pool.Exec(c, `DELETE FROM work_item WHERE id = $1::uuid`, pwiLongCaseWI)
	}
	clean()
	t.Cleanup(clean)
	if _, err := pool.Exec(ctx, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type)
		VALUES ($1::uuid, NOW(), NOW(), 'test', 'test', 'PWI-LONGFOOTER-1', 'PWI-LONGFOOTER-W-1', 'long footer case', 'CASE')`, pwiLongCaseWI); err != nil {
		t.Fatal(err)
	}

	repo := repository.NewProductDiscussionRepository(repository.NewScoped(pool))
	id, err := repo.RegisterManualProductDiscussion(ctx, repository.ManualRegisterParams{
		CaseID: pwiLongCaseWI, Actor: "tester@wso2.com", Title: "long footer",
		Priority: strings.Repeat("p", 80), Category: strings.Repeat("c", 200),
		OpenedByEmail: strings.Repeat("e", 300), ABTTeam: strings.Repeat("t", 300),
		Issue: repository.GitHubIssueRef{Owner: "wso2-test", Repository: repoName, Number: 1},
	})
	if err != nil {
		t.Fatalf("RegisterManualProductDiscussion: %v", err)
	}
	var email, team, category, priority string
	if err := pool.QueryRow(ctx, `SELECT opened_by_email, abt_team, category, priority FROM product_discussion WHERE id = $1::uuid`, id).
		Scan(&email, &team, &category, &priority); err != nil {
		t.Fatal(err)
	}
	if len(email) != 255 || len(team) != 255 || len(category) != 100 || len(priority) != 50 {
		t.Errorf("stored lengths email=%d team=%d category=%d priority=%d, want 255/255/100/50", len(email), len(team), len(category), len(priority))
	}
}

const pwiAbandonCaseWI = "5d1a1000-0000-4000-8000-000000000002"

// A GITHUB_CREATED request whose registration can never succeed is abandoned like a
// PENDING one: FAILED with the note, snapshot dropped, the issue's columns kept so the
// issue stays claimed. It used to be left GITHUB_CREATED (0 rows), so the reconcile
// picked it up again on every run.
func TestAbandonCreation_GitHubCreated(t *testing.T) {
	url := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	ctx := repository.WithSystemIdentity(context.Background())
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	clean := func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM work_item_creation_request WHERE case_id = $1::uuid`, pwiAbandonCaseWI)
		_, _ = pool.Exec(c, `DELETE FROM work_item WHERE id = $1::uuid`, pwiAbandonCaseWI)
	}
	clean()
	t.Cleanup(clean)
	if _, err := pool.Exec(ctx, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type)
		VALUES ($1::uuid, NOW(), NOW(), 'test', 'test', 'PWI-ABANDON-1', 'PWI-ABANDON-W-1', 'abandon case', 'CASE')`, pwiAbandonCaseWI); err != nil {
		t.Fatal(err)
	}
	var reqID string
	if err := pool.QueryRow(ctx, `INSERT INTO work_item_creation_request
		(idempotency_key, case_id, request_hash, kind, status, github_owner, github_repository, github_issue_number, response, created_by, updated_by)
		VALUES ('abandon-key', $1::uuid, 'h', 'PRODUCT_DISCUSSION', 'GITHUB_CREATED', 'wso2-test', 'abandon-test', 7, '{"title":"t"}'::jsonb, 'test', 'test')
		RETURNING id::text`, pwiAbandonCaseWI).Scan(&reqID); err != nil {
		t.Fatal(err)
	}

	repo := repository.NewProductWorkItemRepository(repository.NewScoped(pool))
	if err := repo.AbandonCreation(ctx, reqID, "tester@wso2.com", "case gone"); err != nil {
		t.Fatalf("AbandonCreation: %v", err)
	}
	var status, note, owner string
	var number int
	var hasResponse bool
	if err := pool.QueryRow(ctx, `SELECT status, error, github_owner, github_issue_number, response IS NOT NULL
		FROM work_item_creation_request WHERE id = $1::uuid`, reqID).Scan(&status, &note, &owner, &number, &hasResponse); err != nil {
		t.Fatal(err)
	}
	if status != repository.CreationStatusFailed || note != "case gone" || hasResponse {
		t.Errorf("status=%q error=%q response kept=%v, want FAILED / %q / false", status, note, hasResponse, "case gone")
	}
	if owner != "wso2-test" || number != 7 {
		t.Errorf("issue columns = %s#%d, want wso2-test#7 kept", owner, number)
	}
}
