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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestCaseTagRepo_WithCaseLockSerializesSameCase: two concurrent runs for one case never
// overlap, and the waiting one completes once the holder is done (and does not hold a pool
// connection while it waits). Skipped without ENTITY_TEST_DATABASE_URL.
func TestCaseTagRepo_WithCaseLockSerializesSameCase(t *testing.T) {
	url := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 2 // enough for the holder alone: a waiter that kept a connection would starve it
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	repo := NewProductDiscussionCaseTagRepository(NewScoped(pool))

	const caseID = "00000000-0000-0000-0000-00000000c0de"
	var inside, maxInside, done atomic.Int32
	run := func() error {
		return repo.WithCaseLock(ctx, caseID, func(context.Context, CaseTagRuleTx) error {
			n := inside.Add(1)
			for {
				m := maxInside.Load()
				if n <= m || maxInside.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(300 * time.Millisecond)
			inside.Add(-1)
			done.Add(1)
			return nil
		})
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- run()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("WithCaseLock: %v", err)
		}
	}
	if done.Load() != 4 || maxInside.Load() != 1 {
		t.Errorf("completed %d of 4, max concurrent holders %d, want 4 and 1", done.Load(), maxInside.Load())
	}
}
