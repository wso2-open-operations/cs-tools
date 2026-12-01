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

// The generic comment write routes must not edit, delete or add comments on an
// internal-only work item (a product discussion): its comments mirror GitHub.
// Skipped without ENTITY_TEST_DATABASE_URL:
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/repository/ -run TestCommentWritesRefuseInternalOnlyWorkItems

package repository_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	cioCaseWI    = "5c1a1000-0000-4000-8000-000000000001"
	cioIssueWI   = "5c1a1000-0000-4000-8000-000000000002"
	cioCaseCmt   = "5c1a1000-0000-4000-8000-0000000000a1"
	cioIssueCmt  = "5c1a1000-0000-4000-8000-0000000000a2"
	cioOrigIssue = "original discussion comment"
)

func TestCommentWritesRefuseInternalOnlyWorkItems(t *testing.T) {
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
	clean := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM comment_edit_history WHERE comment_id IN ($1::uuid, $2::uuid)`, cioCaseCmt, cioIssueCmt)
		_, _ = pool.Exec(context.Background(), `DELETE FROM work_item WHERE id IN ($1::uuid, $2::uuid)`, cioCaseWI, cioIssueWI) // cascades to comment
	}
	clean()
	t.Cleanup(clean)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, wso2_id, subject, type)
		  VALUES ($1::uuid, NOW(), NOW(), 'test', 'test', 'CIO-CASE-1', 'CIO-W-1', 'comment guard case', 'CASE')`, []any{cioCaseWI}},
		{`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		  VALUES ($1::uuid, NOW(), NOW(), 'test', 'test', next_work_item_number('PRODUCT_DISCUSSION'), 'comment guard issue', 'PRODUCT_DISCUSSION')`, []any{cioIssueWI}},
		{`INSERT INTO comment (id, created_on, created_by, type, work_item_id, content)
		  VALUES ($1::uuid, NOW(), 'test', 'COMMENT', $2::uuid, 'original case comment')`, []any{cioCaseCmt, cioCaseWI}},
		{`INSERT INTO comment (id, created_on, created_by, type, work_item_id, content)
		  VALUES ($1::uuid, NOW(), 'test', 'COMMENT', $2::uuid, $3)`, []any{cioIssueCmt, cioIssueWI, cioOrigIssue}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("seed (%.60s): %v", q.sql, err)
		}
	}
	repo := repository.NewCommentRepository(repository.NewScoped(pool))
	var nf *apierror.NotFoundError

	if _, err := repo.UpdateComment(ctx, cioIssueCmt, "edited", "editor@wso2.com"); !errors.As(err, &nf) {
		t.Errorf("UpdateComment on a product discussion comment = %v, want not found", err)
	}
	if err := repo.SoftDeleteComment(ctx, cioIssueCmt, "editor@wso2.com"); !errors.As(err, &nf) {
		t.Errorf("SoftDeleteComment on a product discussion comment = %v, want not found", err)
	}
	if _, err := repo.CreateComment(ctx, cioIssueWI, domain.ReferenceTypeCase, "COMMENT", "new", "editor@wso2.com"); err == nil {
		t.Error("CreateComment on a product discussion succeeded, want an error")
	}

	var content string
	var deleted bool
	var history int
	if err := pool.QueryRow(ctx, `SELECT content, deleted_at IS NOT NULL FROM comment WHERE id = $1::uuid`, cioIssueCmt).Scan(&content, &deleted); err != nil {
		t.Fatal(err)
	}
	if content != cioOrigIssue || deleted {
		t.Errorf("discussion comment changed: content=%q deleted=%v", content, deleted)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM comment_edit_history WHERE comment_id = $1::uuid`, cioIssueCmt).Scan(&history); err != nil || history != 0 {
		t.Errorf("discussion comment edit history = %d, %v; want 0", history, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM comment WHERE work_item_id = $1::uuid`, cioIssueWI).Scan(&n); err != nil || n != 1 {
		t.Errorf("comments on the discussion = %d, %v; want 1", n, err)
	}

	// A comment on a normal case is still editable and deletable.
	if _, err := repo.UpdateComment(ctx, cioCaseCmt, "edited", "editor@wso2.com"); err != nil {
		t.Errorf("UpdateComment on a case comment: %v", err)
	}
	if err := repo.SoftDeleteComment(ctx, cioCaseCmt, "editor@wso2.com"); err != nil {
		t.Errorf("SoftDeleteComment on a case comment: %v", err)
	}
}
