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
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Status events for an open/closed flip that no closed/reopened delivery carried
// (F-011, F-018) and a board move already recorded from the timeline (F-034),
// against a real Postgres. Skipped without ENTITY_TEST_DATABASE_URL.

type pdsEnv struct {
	t    *testing.T
	pool *pgxpool.Pool
	ctx  context.Context
	wi   string
	sync ProductDiscussionSyncRepository
	rec  ProductDiscussionReconcileRepository
}

// pdsSeed commits one linked, ACTIVE product discussion in the given GitHub state
// and board status, and removes it when the test ends.
func pdsSeed(t *testing.T, githubState string, boardStatus *string) *pdsEnv {
	t.Helper()
	url := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	ctx := WithSystemIdentity(context.Background())
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	e := &pdsEnv{t: t, pool: pool, ctx: ctx}
	if err := pool.QueryRow(ctx, `
		INSERT INTO work_item (created_on, updated_on, created_by, updated_by, number, subject, type)
		VALUES (NOW(), NOW(), 'test', 'test', next_work_item_number('PRODUCT_DISCUSSION'), 'pds seed', 'PRODUCT_DISCUSSION')
		RETURNING id::text`).Scan(&e.wi); err != nil {
		t.Fatalf("seed work item: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM work_item_status_event WHERE work_item_id = $1::uuid`, e.wi)
		_, _ = pool.Exec(bg, `DELETE FROM github_issue_link WHERE work_item_id = $1::uuid`, e.wi)
		_, _ = pool.Exec(bg, `DELETE FROM product_discussion WHERE id = $1::uuid`, e.wi)
		_, _ = pool.Exec(bg, `DELETE FROM work_item WHERE id = $1::uuid`, e.wi)
	})
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO product_discussion (id) VALUES ($1::uuid)`, []any{e.wi}},
		{`INSERT INTO github_issue_link (work_item_id, owner, repository, issue_number, node_id, github_state, board_status, board_status_raw, board_project_number)
		  VALUES ($1::uuid, 'pds-org', 'pds-repo', 1, 'pds-node-' || $1, $2, $3, $4, 1)`, []any{e.wi, githubState, boardStatus, boardStatus}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	sc := NewScoped(pool)
	e.sync = NewProductDiscussionSyncRepository(sc)
	e.rec = NewProductDiscussionReconcileRepository(sc)
	return e
}

func (e *pdsEnv) event(to, raw, source, key string, at time.Time) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, `
		INSERT INTO work_item_status_event (work_item_id, to_status, waits_on, occurred_on, source, dedupe_key, raw_status)
		VALUES ($1::uuid, $2, 'PRODUCT_TEAM', $3, $4, $5, NULLIF($6, ''))`, e.wi, to, at, source, key, raw); err != nil {
		e.t.Fatalf("seed event: %v", err)
	}
}

type pdsEvent struct {
	To, Source string
	Raw        *string
	At         time.Time
}

func (e *pdsEnv) events(to string) []pdsEvent {
	e.t.Helper()
	rows, err := e.pool.Query(e.ctx, `SELECT to_status, source, raw_status, occurred_on FROM work_item_status_event
		WHERE work_item_id = $1::uuid AND ($2 = '' OR to_status = $2) ORDER BY occurred_on, created_on`, e.wi, to)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []pdsEvent
	for rows.Next() {
		var ev pdsEvent
		if err := rows.Scan(&ev.To, &ev.Source, &ev.Raw, &ev.At); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, ev)
	}
	return out
}

func (e *pdsEnv) effectiveOpen() bool {
	e.t.Helper()
	var open bool
	if err := e.pool.QueryRow(e.ctx, `SELECT `+productDiscussionEffectiveOpenSQL("wi", "g")+`
		FROM work_item wi JOIN github_issue_link g ON g.work_item_id = wi.id WHERE wi.id = $1::uuid`, e.wi).Scan(&open); err != nil {
		e.t.Fatal(err)
	}
	return open
}

func pdsStr(s string) *string { return &s }

// pdsWantFlip asserts the one RECONCILE/WEBHOOK-sourced state event of kind to, at
// at, with a NULL raw status (the open rule counts only those).
func pdsWantFlip(t *testing.T, e *pdsEnv, to, source string, at time.Time) {
	t.Helper()
	evs := e.events(to)
	if len(evs) != 1 {
		t.Fatalf("%s events = %+v, want exactly one", to, evs)
	}
	if evs[0].Raw != nil || evs[0].Source != source || !evs[0].At.Equal(at) {
		t.Errorf("%s event = %+v, want raw_status NULL, source %s, at %s", to, evs[0], source, at)
	}
}

func TestReconcileLink_StateChangeWritesStatusEvent(t *testing.T) {
	t0 := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)

	t.Run("reopen", func(t *testing.T) {
		e := pdsSeed(t, "CLOSED", pdsStr("RESOLVED"))
		e.event("RESOLVED", "Resolved", StatusSourceWebhook, "pds-board-"+e.wi, t0)
		snap := IssueSnapshot{WorkItemID: e.wi, State: "OPEN", UpdatedOn: ptrTime(t0.Add(time.Hour))}
		res, err := e.rec.ReconcileLink(e.ctx, ReconcileParams{WorkItemID: e.wi, Issue: &snap})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed || res.EventsWritten != 1 {
			t.Errorf("result = %+v, want Changed and one event written", res)
		}
		pdsWantFlip(t, e, StatusReopened, StatusSourceReconcile, t0.Add(time.Hour))
		if !e.effectiveOpen() {
			t.Error("the reopened issue is not effectively open")
		}
		res, err = e.rec.ReconcileLink(e.ctx, ReconcileParams{WorkItemID: e.wi, Issue: &snap})
		if err != nil {
			t.Fatal(err)
		}
		if res.EventsWritten != 0 || len(e.events(StatusReopened)) != 1 {
			t.Errorf("second pass = %+v with %d reopen events, want none written", res, len(e.events(StatusReopened)))
		}
	})

	t.Run("close", func(t *testing.T) {
		e := pdsSeed(t, "OPEN", pdsStr("OPEN"))
		t1 := t0.Add(2 * time.Hour)
		snap := IssueSnapshot{WorkItemID: e.wi, State: "CLOSED", ClosedOn: ptrTime(t1), UpdatedOn: ptrTime(t1.Add(time.Minute))}
		if _, err := e.rec.ReconcileLink(e.ctx, ReconcileParams{WorkItemID: e.wi, Issue: &snap}); err != nil {
			t.Fatal(err)
		}
		pdsWantFlip(t, e, StatusClosed, StatusSourceReconcile, t1)
	})
}

func TestApplyIssueSnapshot_NonStateDeliveryWritesStateEvent(t *testing.T) {
	t0 := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	e := pdsSeed(t, "CLOSED", pdsStr("RESOLVED"))
	e.event("RESOLVED", "Resolved", StatusSourceWebhook, "pds-board-"+e.wi, t0)
	e.event(StatusClosed, "", StatusSourceWebhook, "pds-closed-"+e.wi, t0.Add(time.Minute))
	t5 := t0.Add(5 * time.Hour)

	// A labeled/edited delivery (RecordStateEvent=false) that shows the reopen.
	out, err := e.sync.ApplyIssueSnapshot(e.ctx, IssueSnapshot{WorkItemID: e.wi, State: "OPEN", UpdatedOn: ptrTime(t5), DedupeKey: "pds-delivery-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !out.StateChanged || !out.EventWritten || !out.EventNewest {
		t.Errorf("outcome = %+v, want StateChanged, EventWritten and EventNewest", out)
	}
	pdsWantFlip(t, e, StatusReopened, StatusSourceWebhook, t5)
	if !e.effectiveOpen() {
		t.Error("the reopened issue is not effectively open")
	}

	// A later delivery of the same state writes no second event and leaves the first at T5.
	out, err = e.sync.ApplyIssueSnapshot(e.ctx, IssueSnapshot{WorkItemID: e.wi, State: "OPEN", UpdatedOn: ptrTime(t5.Add(2 * time.Hour)), DedupeKey: "pds-delivery-2"})
	if err != nil {
		t.Fatal(err)
	}
	if out.EventWritten {
		t.Errorf("outcome = %+v, want no event for an unchanged state", out)
	}
	pdsWantFlip(t, e, StatusReopened, StatusSourceWebhook, t5)
}

// A flip is never dated before the work item's latest status event, and a
// reconcile and a webhook snapshot that see the same flip record it once.
func TestStateFlipEvent_ClampedAndSharedBetweenPaths(t *testing.T) {
	t0 := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	e := pdsSeed(t, "OPEN", pdsStr("IN_PROGRESS"))
	e.event("IN_PROGRESS", "In Progress", StatusSourceWebhook, "pds-board-"+e.wi, t0.Add(3*time.Hour))
	closedOn := t0 // older than the board event
	out, err := e.sync.ApplyIssueSnapshot(e.ctx, IssueSnapshot{WorkItemID: e.wi, State: "CLOSED", ClosedOn: &closedOn, UpdatedOn: ptrTime(t0.Add(time.Hour)), DedupeKey: "pds-delivery-3"})
	if err != nil {
		t.Fatal(err)
	}
	if !out.EventWritten {
		t.Fatalf("outcome = %+v, want the close recorded", out)
	}
	pdsWantFlip(t, e, StatusClosed, StatusSourceWebhook, t0.Add(3*time.Hour))
	// Reopened and closed again, now seen by a reconcile at the same clamped instant.
	if _, err := e.pool.Exec(e.ctx, `UPDATE github_issue_link SET github_state = 'OPEN' WHERE work_item_id = $1::uuid`, e.wi); err != nil {
		t.Fatal(err)
	}
	snap := IssueSnapshot{WorkItemID: e.wi, State: "CLOSED", ClosedOn: &closedOn, UpdatedOn: ptrTime(t0.Add(time.Hour))}
	if _, err := e.rec.ReconcileLink(e.ctx, ReconcileParams{WorkItemID: e.wi, Issue: &snap}); err != nil {
		t.Fatal(err)
	}
	if n := len(e.events(StatusClosed)); n != 1 {
		t.Errorf("close events = %d, want 1 (same key from both paths)", n)
	}
}

// A reconcile snapshot at the stored updated_on cannot be ordered against the delivery that
// wrote it (GitHub stamps to the second): it must not flip the state or write a state event.
func TestReconcileLink_EqualTimestampDoesNotChangeState(t *testing.T) {
	t0 := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	e := pdsSeed(t, "CLOSED", pdsStr("RESOLVED"))
	closedOn := t0.Add(time.Minute)
	if _, err := e.pool.Exec(e.ctx, `UPDATE github_issue_link SET github_updated_on = $2, github_closed_on = $3, state_reason = 'COMPLETED'
		WHERE work_item_id = $1::uuid`, e.wi, t0, closedOn); err != nil {
		t.Fatal(err)
	}
	snap := IssueSnapshot{WorkItemID: e.wi, State: "OPEN", UpdatedOn: ptrTime(t0), Labels: []string{"p1"}}
	if _, err := e.rec.ReconcileLink(e.ctx, ReconcileParams{WorkItemID: e.wi, Issue: &snap}); err != nil {
		t.Fatal(err)
	}
	var state string
	var reason *string
	var closed *time.Time
	if err := e.pool.QueryRow(e.ctx, `SELECT github_state, state_reason, github_closed_on FROM github_issue_link WHERE work_item_id = $1::uuid`, e.wi).Scan(&state, &reason, &closed); err != nil {
		t.Fatal(err)
	}
	if state != "CLOSED" || reason == nil || *reason != "COMPLETED" || closed == nil || !closed.Equal(closedOn) {
		t.Errorf("state=%s reason=%v closed=%v, want CLOSED / COMPLETED / %v untouched", state, reason, closed, closedOn)
	}
	if n := len(e.events("")); n != 0 {
		t.Errorf("status events = %d, want none", n)
	}
	var labels string
	if err := e.pool.QueryRow(e.ctx, `SELECT labels::text FROM github_issue_link WHERE work_item_id = $1::uuid`, e.wi).Scan(&labels); err != nil || labels != `["p1"]` {
		t.Errorf("labels = %s (%v), want other fields still updated", labels, err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
