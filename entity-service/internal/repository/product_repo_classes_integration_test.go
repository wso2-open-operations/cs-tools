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
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// These run SearchProducts against a live PostgreSQL instance, because the
// class filter must apply in SQL before LIMIT/OFFSET. Skipped unless
// ENTITY_TEST_DATABASE_URL is set.

const classesITPrefix = "pfit-"

// seedClassesITProducts inserts 24 products named pfit-00..pfit-23, newest
// first by index. Every third row is an internal application, the rest
// alternate software/service, so internal rows fall on every page boundary
// size used below. 16 rows are software or service, 8 are internal.
func seedClassesITProducts(t *testing.T) *productRepo {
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
	clean := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM product WHERE name LIKE $1`, classesITPrefix+"%"); err != nil {
			t.Fatalf("clean products: %v", err)
		}
	}
	clean()
	t.Cleanup(clean)
	for i := 0; i < 24; i++ {
		cat := "SOFTWARE"
		switch {
		case i%3 == 0:
			cat = "INTERNAL_APP"
		case i%2 == 0:
			cat = "SERVICE"
		}
		if _, err := pool.Exec(ctx, `INSERT INTO product (id, name, category, created_on, created_by, updated_on, updated_by)
			VALUES (gen_random_uuid(), $1, $2::product_category_enum, NOW() - ($3 * interval '1 minute'), 'it', NOW(), 'it')`,
			fmt.Sprintf("%s%02d", classesITPrefix, i), cat, i); err != nil {
			t.Fatalf("seed product %d: %v", i, err)
		}
	}
	return &productRepo{db: pool}
}

func TestSearchProducts_Classes_FilterBeforePagination(t *testing.T) {
	repo := seedClassesITProducts(t)
	ctx := context.Background()
	visible := []string{"software", "service"}

	var names []string
	offset := 0
	for page := 0; page < 3; page++ {
		got, total, err := repo.SearchProducts(ctx, domain.SearchProductsRequest{
			SearchQuery: classesITPrefix,
			Classes:     visible,
			Pagination:  domain.Pagination{Limit: 6, Offset: offset},
		})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if total != 16 {
			t.Fatalf("page %d: total = %d, want 16 (filtered set)", page, total)
		}
		want := 6
		if page == 2 {
			want = 4
		}
		if len(got) != want {
			t.Fatalf("page %d: %d rows, want %d (full page of visible rows)", page, len(got), want)
		}
		for _, p := range got {
			if p.Class == domain.ProductClassInternalApp {
				t.Fatalf("page %d: internal_app row %q leaked", page, p.Name)
			}
			names = append(names, p.Name)
		}
		offset += len(got)
	}
	if len(names) != 16 {
		t.Fatalf("collected %d rows, want 16", len(names))
	}
}

func TestSearchProducts_Classes_NarrowAndEmpty(t *testing.T) {
	repo := seedClassesITProducts(t)
	ctx := context.Background()

	got, total, err := repo.SearchProducts(ctx, domain.SearchProductsRequest{
		SearchQuery: classesITPrefix,
		Classes:     []string{"internal_app"},
		Pagination:  domain.Pagination{Limit: 100},
	})
	if err != nil || total != 8 || len(got) != 8 {
		t.Fatalf("internal_app only: err=%v total=%d rows=%d, want 8/8", err, total, len(got))
	}

	got, total, err = repo.SearchProducts(ctx, domain.SearchProductsRequest{
		SearchQuery: classesITPrefix + "no-such-name",
		Classes:     []string{"software", "service"},
		Pagination:  domain.Pagination{Limit: 10},
	})
	if err != nil || total != 0 || len(got) != 0 {
		t.Fatalf("empty result: err=%v total=%d rows=%d, want 0/0", err, total, len(got))
	}

	// Past the end of the filtered set: no rows, total unchanged.
	got, total, err = repo.SearchProducts(ctx, domain.SearchProductsRequest{
		SearchQuery: classesITPrefix,
		Classes:     []string{"software", "service"},
		Pagination:  domain.Pagination{Limit: 10, Offset: 40},
	})
	if err != nil || total != 16 || len(got) != 0 {
		t.Fatalf("past end: err=%v total=%d rows=%d, want 16/0", err, total, len(got))
	}
}

// TestSearchProducts_ClassesOmittedKeepsExistingBehaviour pins the paths
// every existing caller uses: no classes means no restriction, and the single
// class filter still works on its own.
func TestSearchProducts_ClassesOmittedKeepsExistingBehaviour(t *testing.T) {
	repo := seedClassesITProducts(t)
	ctx := context.Background()

	for name, classes := range map[string][]string{"nil": nil, "empty": {}} {
		_, total, err := repo.SearchProducts(ctx, domain.SearchProductsRequest{
			SearchQuery: classesITPrefix,
			Classes:     classes,
			Pagination:  domain.Pagination{Limit: 10},
		})
		if err != nil || total != 24 {
			t.Fatalf("%s classes: err=%v total=%d, want 24 (unfiltered)", name, err, total)
		}
	}

	got, total, err := repo.SearchProducts(ctx, domain.SearchProductsRequest{
		SearchQuery: classesITPrefix,
		Class:       "internal_app",
		Pagination:  domain.Pagination{Limit: 100},
	})
	if err != nil || total != 8 || len(got) != 8 {
		t.Fatalf("single class: err=%v total=%d rows=%d, want 8/8", err, total, len(got))
	}
}
