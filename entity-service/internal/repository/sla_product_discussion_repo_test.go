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
	"testing"
	"time"
)

// pdsRegisterClock registers a clock inside a transaction (registerWorkItemClockOn accepts
// only a transaction or a scoped pool, never a bare pool) and commits it.
func pdsRegisterClock(e *pdsEnv, policy SLAPolicyRef, start time.Time) (bool, error) {
	tx, err := e.pool.Begin(e.ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(e.ctx) }()
	ok, err := pdQueries{db: tx, workItemID: e.wi}.RegisterClock(e.ctx, policy, start)
	if err != nil {
		return false, err
	}
	return ok, tx.Commit(e.ctx)
}

// TestRewriteClockSkipsCancelledRow: a rebuild that read a clock as IN_PROGRESS just before a
// concurrent cancel committed must not resurrect it. Skipped without ENTITY_TEST_DATABASE_URL.
func TestRewriteClockSkipsCancelledRow(t *testing.T) {
	e := pdsSeed(t, "OPEN", pdsStr("OPEN"))
	q := pdQueries{db: e.pool, workItemID: e.wi}
	var policy SLAPolicyRef
	var secs float64
	if err := e.pool.QueryRow(e.ctx, `SELECT id::TEXT, name, EXTRACT(EPOCH FROM duration)::float8, COALESCE(schedule, '')
		FROM sla_policy WHERE applies_to = 'PRODUCT_DISCUSSION' AND is_active ORDER BY name LIMIT 1`).Scan(&policy.ID, &policy.Name, &secs, &policy.Schedule); err != nil {
		t.Fatal(err)
	}
	policy.Duration = time.Duration(secs) * time.Second
	// Registered after pdsSeed's cleanup, so it runs first: the sla row references the work item.
	t.Cleanup(func() {
		_, _ = e.pool.Exec(context.Background(), `DELETE FROM sla WHERE work_item_id = $1::uuid`, e.wi)
	})
	start := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	if ok, err := pdsRegisterClock(e, policy, start); err != nil || !ok {
		t.Fatalf("register: %v %v", ok, err)
	}
	var id string
	cancelledAt := start.Add(time.Hour)
	if err := e.pool.QueryRow(e.ctx, `UPDATE sla SET stage = 'CANCELLED'::sla_stage_enum, is_active = FALSE, end_on = $2
		WHERE work_item_id = $1::uuid RETURNING id::TEXT`, e.wi, cancelledAt).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := q.RewriteClock(e.ctx, id, ProductDiscussionClockState{StartOn: start, Stage: "IN_PROGRESS"}); err != nil {
		t.Fatalf("rewrite of a cancelled row: %v", err)
	}
	var stage string
	var active bool
	var end *time.Time
	if err := e.pool.QueryRow(e.ctx, `SELECT stage::TEXT, is_active, end_on FROM sla WHERE id = $1::uuid`, id).Scan(&stage, &active, &end); err != nil {
		t.Fatal(err)
	}
	if stage != "CANCELLED" || active || end == nil || !end.Equal(cancelledAt) {
		t.Errorf("row = %s active=%v end=%v, want CANCELLED, inactive, end %v", stage, active, end, cancelledAt)
	}
	if err := q.RewriteClock(e.ctx, "00000000-0000-0000-0000-000000000000", ProductDiscussionClockState{StartOn: start, Stage: "IN_PROGRESS"}); err == nil {
		t.Error("rewrite of a missing row returned no error")
	}
}

// TestRewriteClockUnchangedWritesNothing: the hourly converge restates every clock, and sla is
// audited per column, so a rewrite with the stored values must not touch the row (updated_on
// stays) and still succeeds. Skipped without ENTITY_TEST_DATABASE_URL.
func TestRewriteClockUnchangedWritesNothing(t *testing.T) {
	e := pdsSeed(t, "OPEN", pdsStr("OPEN"))
	q := pdQueries{db: e.pool, workItemID: e.wi}
	var policy SLAPolicyRef
	var secs float64
	if err := e.pool.QueryRow(e.ctx, `SELECT id::TEXT, name, EXTRACT(EPOCH FROM duration)::float8, COALESCE(schedule, '')
		FROM sla_policy WHERE applies_to = 'PRODUCT_DISCUSSION' AND is_active ORDER BY name LIMIT 1`).Scan(&policy.ID, &policy.Name, &secs, &policy.Schedule); err != nil {
		t.Fatal(err)
	}
	policy.Duration = time.Duration(secs) * time.Second
	t.Cleanup(func() {
		_, _ = e.pool.Exec(context.Background(), `DELETE FROM sla WHERE work_item_id = $1::uuid`, e.wi)
	})
	start := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	if ok, err := pdsRegisterClock(e, policy, start); err != nil || !ok {
		t.Fatalf("register: %v %v", ok, err)
	}
	var id string
	if err := e.pool.QueryRow(e.ctx, `SELECT id::TEXT FROM sla WHERE work_item_id = $1::uuid`, e.wi).Scan(&id); err != nil {
		t.Fatal(err)
	}
	state := ProductDiscussionClockState{StartOn: start, Stage: "IN_PROGRESS", ElapsedPercentage: 12.345,
		BusinessDuration: 90 * time.Minute, RemainingDuration: 6 * time.Hour}
	if err := q.RewriteClock(e.ctx, id, state); err != nil {
		t.Fatalf("first rewrite: %v", err)
	}
	// Pin updated_on to a value NOW() can never produce, so a second write shows.
	if _, err := e.pool.Exec(e.ctx, `UPDATE sla SET updated_on = '2020-01-01T00:00:00Z' WHERE id = $1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if err := q.RewriteClock(e.ctx, id, state); err != nil {
		t.Fatalf("identical rewrite: %v", err)
	}
	var updated time.Time
	if err := e.pool.QueryRow(e.ctx, `SELECT updated_on FROM sla WHERE id = $1::uuid`, id).Scan(&updated); err != nil {
		t.Fatal(err)
	}
	if !updated.Equal(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("updated_on = %v: an unchanged rewrite touched the row", updated)
	}
	state.ElapsedPercentage = 20
	if err := q.RewriteClock(e.ctx, id, state); err != nil {
		t.Fatalf("changed rewrite: %v", err)
	}
	if err := e.pool.QueryRow(e.ctx, `SELECT updated_on FROM sla WHERE id = $1::uuid`, id).Scan(&updated); err != nil {
		t.Fatal(err)
	}
	if updated.Year() == 2020 {
		t.Error("a changed rewrite did not write the row")
	}
}
