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

package service

import (
	"context"
	"math"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// The product-discussion SLA engine end to end against PostgreSQL with the three
// policies migration 0312 seeds (the Acknowledgement/Response and Resolution clocks). Work items, events and clocks are inserted
// with fixed instants, "now" is injected, and the stored sla rows are asserted
// exactly. Skipped without ENTITY_TEST_DATABASE_URL.

const pdSLAWorkItemID = "5a1a0000-0000-4000-8000-0000000000a1"

const pdH = 3600.0

// pdBotLogin is the portal's own login: a comment by it never becomes the first response
// (the inbound paths drop it; the comment helper of these tests does the same, ignoring case).
const pdBotLogin = "portal-bot"

type pdSLAEnv struct {
	t    *testing.T
	pool *pgxpool.Pool
	ctx  context.Context
	svc  *slaEngineService
	now  time.Time
	seq  int
}

func newPDSLAEnv(t *testing.T) *pdSLAEnv {
	t.Helper()
	url := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	e := &pdSLAEnv{t: t, pool: pool, ctx: repository.WithSystemIdentity(context.Background())}
	var active int
	if err := pool.QueryRow(e.ctx, `
		SELECT count(*) FILTER (WHERE is_active AND created_by = 'migration-0312')
		  FROM sla_policy WHERE applies_to = 'PRODUCT_DISCUSSION' AND name LIKE 'Product Discussion P%'`).Scan(&active); err != nil || active != 7 {
		t.Fatalf("the migration's product discussion policies are not applied (active %d, err %v)", active, err)
	}
	e.svc = newSLAEngineService(repository.NewSLAEngineRepository(repository.NewScoped(pool), ""), func() time.Time { return e.now })
	e.cleanup()
	t.Cleanup(e.cleanup)
	return e
}

func (e *pdSLAEnv) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
		e.t.Fatalf("exec failed: %v\n%s", err, sql)
	}
}

func (e *pdSLAEnv) cleanup() {
	_, _ = e.pool.Exec(context.Background(), `DELETE FROM sla WHERE work_item_id = $1::uuid`, pdSLAWorkItemID)
	_, _ = e.pool.Exec(context.Background(), `DELETE FROM work_item WHERE id = $1::uuid`, pdSLAWorkItemID) // cascades to the product discussion rows
}

// seed creates the product discussion (work item, product_discussion, github_issue_link)
// created at `created`, with the given priority (nil = none).
func (e *pdSLAEnv) seed(priority *string, created time.Time) {
	e.t.Helper()
	e.cleanup()
	e.exec(`INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
	        VALUES ($1::uuid, $2, $2, 'sla-pi-test', 'sla-pi-test', next_work_item_number('PRODUCT_DISCUSSION'), 'sla product discussion test', 'PRODUCT_DISCUSSION')`,
		pdSLAWorkItemID, created.Add(-time.Hour)) // work_item.created_on differs on purpose: github_created_on wins
	e.exec(`INSERT INTO product_discussion (id, priority) VALUES ($1::uuid, $2)`, pdSLAWorkItemID, priority)
	e.exec(`INSERT INTO github_issue_link (work_item_id, owner, repository, issue_number, github_created_on)
	        VALUES ($1::uuid, 'sla-pi-test-org', 'sla-pi-test-repo', 9001, $2)`, pdSLAWorkItemID, created)
	e.seq = 0
}

func pdP(s string) *string { return &s }

type pdEvent struct {
	to, waits, raw string // raw "" = a GitHub close/reopen event
	at             time.Time
}

func pdBoardEv(to string, at time.Time) pdEvent {
	waits := "PRODUCT_TEAM"
	switch to {
	case "WAITING_ON_CS":
		waits = "CS"
	case "RESOLVED":
		waits = "NOBODY"
	}
	raw := map[string]string{"OPEN": "Open", "IN_PROGRESS": "In Progress", "WAITING_ON_PRODUCT_TEAM": "WOW", "WAITING_ON_CS": "WOC", "RESOLVED": "Resolved", "REOPENED": "Reopened"}[to]
	return pdEvent{to: to, waits: waits, raw: raw, at: at}
}

func pdGHClose(at time.Time) pdEvent  { return pdEvent{to: "CLOSED", waits: "NOBODY", at: at} }
func pdGHReopen(at time.Time) pdEvent { return pdEvent{to: "REOPENED", waits: "PRODUCT_TEAM", at: at} }

// deliver stores the event the way the webhook does (link columns move only for
// the newest event of their kind) and runs the engine with newest = the event
// is not older than any stored event.
func (e *pdSLAEnv) deliver(ev pdEvent) error {
	e.t.Helper()
	e.seq++
	if e.now.Before(ev.at) {
		e.now = ev.at // an event is never processed before it happened
	}
	var newestAll, newestOfKind bool
	if err := e.pool.QueryRow(e.ctx, `
		SELECT NOT EXISTS (SELECT 1 FROM work_item_status_event WHERE work_item_id = $1::uuid AND occurred_on > $2),
		       NOT EXISTS (SELECT 1 FROM work_item_status_event WHERE work_item_id = $1::uuid AND occurred_on > $2
		                     AND (raw_status IS NOT NULL) = $3)`, pdSLAWorkItemID, ev.at, ev.raw != "").Scan(&newestAll, &newestOfKind); err != nil {
		e.t.Fatal(err)
	}
	var rawArg any
	if ev.raw != "" {
		rawArg = ev.raw
	}
	e.exec(`INSERT INTO work_item_status_event (work_item_id, to_status, waits_on, occurred_on, source, dedupe_key, raw_status)
	        VALUES ($1::uuid, $2, $3, $4, 'WEBHOOK', $5, $6)`,
		pdSLAWorkItemID, ev.to, ev.waits, ev.at, "sla-pi-test:"+strconv.Itoa(e.seq), rawArg)
	if newestOfKind {
		if ev.raw != "" {
			e.exec(`UPDATE github_issue_link SET board_status = $2, board_status_raw = $3 WHERE work_item_id = $1::uuid`, pdSLAWorkItemID, ev.to, ev.raw)
		} else {
			state := "OPEN"
			if ev.to == "CLOSED" {
				state = "CLOSED"
			}
			e.exec(`UPDATE github_issue_link SET github_state = $2 WHERE work_item_id = $1::uuid`, pdSLAWorkItemID, state)
		}
	}
	return e.svc.ApplyWorkItemStatusEffects(e.ctx, pdSLAWorkItemID, ev.at, newestAll)
}

func (e *pdSLAEnv) mustDeliver(ev pdEvent) {
	e.t.Helper()
	if err := e.deliver(ev); err != nil {
		e.t.Fatalf("apply %s at %s: %v", ev.to, ev.at, err)
	}
}

func (e *pdSLAEnv) register() {
	e.t.Helper()
	if err := e.svc.RegisterWorkItemClocks(e.ctx, pdSLAWorkItemID); err != nil {
		e.t.Fatalf("register clocks: %v", err)
	}
}

// pdRow is one stored sla row, in seconds.
type pdRow struct {
	policy                 string
	stage                  string
	startOn                time.Time
	pausedOn, endOn        *time.Time
	pause, bpause, elapsed float64
	remaining, pct         float64
	breached               bool
	schedule               string
	isActive               bool
}

// rows returns the RESOLUTION-clock rows of the work item, oldest first (the clocks the
// single-clock tests were written for; the RESPONSE clocks of migration
// 0312 are read with allRows).
func (e *pdSLAEnv) rows() []pdRow {
	return e.queryRows(`AND sp.target = 'RESOLUTION'`, `s.created_on, s.id`)
}

// allRows returns every product-discussion sla row of the work item, ordered by policy name
// then age (a RESPONSE and a RESOLUTION clock registered together share their created_on).
func (e *pdSLAEnv) allRows() []pdRow { return e.queryRows(``, `sp.name, s.created_on, s.id`) }

func (e *pdSLAEnv) queryRows(filter, order string) []pdRow {
	e.t.Helper()
	rs, err := e.pool.Query(e.ctx, `
		SELECT sp.name, s.stage::TEXT, s.start_on, s.paused_on, s.end_on,
		       COALESCE(EXTRACT(EPOCH FROM s.pause_duration), 0)::float8,
		       COALESCE(EXTRACT(EPOCH FROM s.business_pause_duration), 0)::float8,
		       COALESCE(EXTRACT(EPOCH FROM s.business_duration), 0)::float8,
		       COALESCE(EXTRACT(EPOCH FROM s.remaining_business_duration), 0)::float8,
		       COALESCE(s.business_elapsed_percentage, 0)::float8, COALESCE(s.has_breached, FALSE),
		       COALESCE(s.schedule, ''), COALESCE(s.is_active, FALSE)
		  FROM sla s JOIN sla_policy sp ON sp.id = s.sla_policy_id
		 WHERE s.work_item_id = $1::uuid `+filter+` ORDER BY `+order, pdSLAWorkItemID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rs.Close()
	var out []pdRow
	for rs.Next() {
		var r pdRow
		if err := rs.Scan(&r.policy, &r.stage, &r.startOn, &r.pausedOn, &r.endOn, &r.pause, &r.bpause, &r.elapsed, &r.remaining, &r.pct, &r.breached, &r.schedule, &r.isActive); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func (e *pdSLAEnv) onlyRow() pdRow {
	e.t.Helper()
	rs := e.rows()
	if len(rs) != 1 {
		e.t.Fatalf("want exactly one sla row, got %d: %+v", len(rs), rs)
	}
	return rs[0]
}

func pdNear(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func timePtrEq(a *time.Time, b time.Time) bool { return a != nil && a.Equal(b) }

// pdWant is a fully specified expected row; nil times mean "must be NULL".
type pdWant struct {
	policy, stage                     string
	start                             time.Time
	paused, end                       *time.Time
	pause, bpause, elapsed, remaining float64
	pct                               float64
	breached                          bool
}

func pdTP(t time.Time) *time.Time { return &t }

func (r pdRow) check(t *testing.T, label string, w pdWant) {
	t.Helper()
	okTime := func(got, want *time.Time) bool {
		if want == nil {
			return got == nil
		}
		return got != nil && got.Equal(*want)
	}
	if r.policy != w.policy || r.stage != w.stage || !r.startOn.Equal(w.start) || !okTime(r.pausedOn, w.paused) || !okTime(r.endOn, w.end) ||
		!pdNear(r.pause, w.pause) || !pdNear(r.bpause, w.bpause) || !pdNear(r.elapsed, w.elapsed) || !pdNear(r.remaining, w.remaining) ||
		!pdNear(r.pct, w.pct) || r.breached != w.breached {
		t.Errorf("%s:\n got  %+v\n want %+v", label, r, w)
	}
	if r.isActive != (w.stage != "ACHIEVED" && w.stage != "CANCELLED") {
		t.Errorf("%s: is_active = %v for stage %s", label, r.isActive, w.stage)
	}
}

func TestProductDiscussionSLAIntegration_LifecycleP1(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0) // Friday
	e.seed(pdP("P1"), created)
	e.now = created
	e.register()
	if r := e.onlyRow(); r.stage != "IN_PROGRESS" || !r.startOn.Equal(created) || r.schedule != "CS 24x7" {
		t.Fatalf("registered row = %+v", r)
	}

	e.now = pdAt(6, 12, 0)
	e.mustDeliver(pdBoardEv("IN_PROGRESS", pdAt(6, 12, 0)))
	e.now = pdAt(6, 14, 0)
	e.mustDeliver(pdBoardEv("WAITING_ON_CS", pdAt(6, 14, 0)))
	r := e.onlyRow()
	r.check(t, "paused", pdWant{policy: "Product Discussion P1 Resolution", stage: "PAUSED", start: created, paused: pdTP(pdAt(6, 14, 0)), elapsed: 4 * pdH, remaining: 20 * pdH, pct: 100.0 / 6})

	e.mustDeliver(pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdAt(7, 2, 0))) // Saturday: continuous clock
	e.onlyRow().check(t, "resumed", pdWant{policy: "Product Discussion P1 Resolution", stage: "IN_PROGRESS", start: created, pause: 12 * pdH, bpause: 12 * pdH, elapsed: 4 * pdH, remaining: 20 * pdH, pct: 100.0 / 6})

	e.mustDeliver(pdBoardEv("RESOLVED", pdAt(7, 8, 0)))
	e.onlyRow().check(t, "resolved", pdWant{policy: "Product Discussion P1 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdAt(7, 8, 0)),
		pause: 12 * pdH, bpause: 12 * pdH, elapsed: 10 * pdH, remaining: 14 * pdH, pct: 10.0 / 24 * 100})

	// A rebuild from history says the same.
	if err := e.svc.RecalculateWorkItemClocks(e.ctx, pdSLAWorkItemID); err != nil {
		t.Fatal(err)
	}
	e.onlyRow().check(t, "rebuilt", pdWant{policy: "Product Discussion P1 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdAt(7, 8, 0)),
		pause: 12 * pdH, bpause: 12 * pdH, elapsed: 10 * pdH, remaining: 14 * pdH, pct: 10.0 / 24 * 100})
}

func TestProductDiscussionSLAIntegration_LifecycleP2_WeekendAnd21ISTBoundary(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdIST(6, 15, 0) // Friday 15:00 IST
	e.seed(pdP("P2"), created)
	e.now = created
	e.register()
	if r := e.onlyRow(); r.schedule != "CS 12x5 IST" || !r.startOn.Equal(created) {
		t.Fatalf("registered row = %+v", r)
	}
	e.mustDeliver(pdBoardEv("IN_PROGRESS", pdIST(6, 17, 0)))
	e.mustDeliver(pdBoardEv("WAITING_ON_CS", pdIST(6, 19, 0)))
	// Paused Friday 19:00 IST: business 15-19 = 4h consumed.
	e.onlyRow().check(t, "paused", pdWant{policy: "Product Discussion P2 Resolution", stage: "PAUSED", start: created, paused: pdTP(pdIST(6, 19, 0)), elapsed: 4 * pdH, remaining: 20 * pdH, pct: 100.0 / 6})
	e.mustDeliver(pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(9, 11, 0))) // Monday 11:00 IST
	// Wall pause Fri 19:00 -> Mon 11:00 = 64h; business pause Fri 19-21 + Mon 9-11 = 4h.
	e.onlyRow().check(t, "resumed", pdWant{policy: "Product Discussion P2 Resolution", stage: "IN_PROGRESS", start: created, pause: 64 * pdH, bpause: 4 * pdH, elapsed: 4 * pdH, remaining: 20 * pdH, pct: 100.0 / 6})
	e.mustDeliver(pdBoardEv("RESOLVED", pdIST(9, 22, 0))) // Monday 22:00 IST, after the 21:00 close
	// Business Fri 15-21 = 6h + Mon 9-21 = 12h = 18h; minus the 4h pause = 14h.
	e.onlyRow().check(t, "resolved", pdWant{policy: "Product Discussion P2 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdIST(9, 22, 0)),
		pause: 64 * pdH, bpause: 4 * pdH, elapsed: 14 * pdH, remaining: 10 * pdH, pct: 14.0 / 24 * 100})
}

func TestProductDiscussionSLAIntegration_LifecycleP3_Breach(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdIST(2, 10, 0) // Monday 10:00 IST
	e.seed(pdP("P3"), created)
	e.now = created
	e.register()
	e.mustDeliver(pdBoardEv("IN_PROGRESS", pdIST(2, 11, 0)))
	e.mustDeliver(pdBoardEv("WAITING_ON_CS", pdIST(2, 14, 0)))
	e.mustDeliver(pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(3, 10, 0)))
	e.mustDeliver(pdBoardEv("RESOLVED", pdIST(9, 22, 0))) // the following Monday 22:00 IST
	// Business: Mon 11h + Tue-Fri 48h + Mon 12h = 71h; pause Mon 14-21 (7h) + Tue 9-10 (1h) = 8h; consumed 63h of 60h
	// (P3 Resolution is 60h).
	e.onlyRow().check(t, "breached", pdWant{policy: "Product Discussion P3 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdIST(9, 22, 0)),
		pause: 20 * pdH, bpause: 8 * pdH, elapsed: 63 * pdH, remaining: 0, pct: 63.0 / 60 * 100, breached: true})
}

func TestProductDiscussionSLAIntegration_PriorityChange(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdIST(2, 10, 0) // Monday 10:00 IST
	e.seed(pdP("P2"), created)
	e.now = created
	e.register()
	e.mustDeliver(pdBoardEv("WAITING_ON_CS", pdIST(2, 12, 0)))
	e.mustDeliver(pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(3, 10, 0)))

	at := pdIST(3, 14, 0)
	e.now = pdIST(3, 16, 0)
	e.exec(`UPDATE product_discussion SET priority = 'P1' WHERE id = $1::uuid`, pdSLAWorkItemID)
	if err := e.svc.ReviseWorkItemClocks(e.ctx, pdSLAWorkItemID, at); err != nil {
		t.Fatal(err)
	}
	rs := e.rows()
	if len(rs) != 2 {
		t.Fatalf("want 2 rows, got %+v", rs)
	}
	// The P2 clock, cancelled at the change: business Mon 11h + Tue 5h = 16h, pause 10h.
	rs[0].check(t, "old P2", pdWant{policy: "Product Discussion P2 Resolution", stage: "CANCELLED", start: created, end: pdTP(at),
		pause: 22 * pdH, bpause: 10 * pdH, elapsed: 6 * pdH, remaining: 18 * pdH, pct: 25})
	// The new P1 clock: back-dated to creation, pause rebuilt from history (WOC Mon 12:00 -> Tue 10:00 IST = 22h wall).
	rs[1].check(t, "new P1", pdWant{policy: "Product Discussion P1 Resolution", stage: "IN_PROGRESS", start: created,
		pause: 22 * pdH, bpause: 22 * pdH, elapsed: 8 * pdH, remaining: 16 * pdH, pct: 100.0 / 3})
	// Same call again: nothing new.
	if err := e.svc.ReviseWorkItemClocks(e.ctx, pdSLAWorkItemID, at); err != nil {
		t.Fatal(err)
	}
	if got := len(e.rows()); got != 2 {
		t.Errorf("a second revise left %d rows", got)
	}
}

// reopen scenarios: a P1 issue resolved Friday 14:00Z, back in progress Saturday 10:00Z.
func pdCheckReopened(t *testing.T, e *pdSLAEnv, created time.Time) {
	t.Helper()
	rs := e.rows()
	if len(rs) != 2 {
		t.Fatalf("want the earlier ACHIEVED row and a new one, got %+v", rs)
	}
	rs[0].check(t, "earlier clock stays", pdWant{policy: "Product Discussion P1 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdAt(6, 14, 0)),
		elapsed: 4 * pdH, remaining: 20 * pdH, pct: 100.0 / 6})
	// 26h wall from creation to now (Saturday 12:00Z) minus the 20h resolved interval.
	rs[1].check(t, "new clock", pdWant{policy: "Product Discussion P1 Resolution", stage: "IN_PROGRESS", start: created,
		pause: 20 * pdH, bpause: 20 * pdH, elapsed: 6 * pdH, remaining: 18 * pdH, pct: 25})
}

func TestProductDiscussionSLAIntegration_ReopenBoard(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	e.now = created
	e.register()
	e.mustDeliver(pdBoardEv("IN_PROGRESS", pdAt(6, 11, 0)))
	e.mustDeliver(pdBoardEv("RESOLVED", pdAt(6, 14, 0)))
	e.now = pdAt(7, 12, 0)
	e.mustDeliver(pdBoardEv("REOPENED", pdAt(7, 10, 0)))
	pdCheckReopened(t, e, created)
	// Applying the reopening again changes nothing.
	e.mustDeliver(pdBoardEv("REOPENED", pdAt(7, 10, 0)))
	pdCheckReopened(t, e, created)
}

func TestProductDiscussionSLAIntegration_ReopenGitHubCloseThenReopen(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	e.now = created
	e.register()
	e.mustDeliver(pdBoardEv("IN_PROGRESS", pdAt(6, 11, 0)))
	e.mustDeliver(pdGHClose(pdAt(6, 14, 0)))
	if r := e.onlyRow(); r.stage != "ACHIEVED" || !timePtrEq(r.endOn, pdAt(6, 14, 0)) {
		t.Fatalf("a GitHub close must stop the clock at the close: %+v", r)
	}
	e.now = pdAt(7, 12, 0)
	e.mustDeliver(pdGHReopen(pdAt(7, 10, 0)))
	pdCheckReopened(t, e, created)
}

func TestProductDiscussionSLAIntegration_IdempotentEvents(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	e.now = created
	e.register()
	e.mustDeliver(pdBoardEv("WAITING_ON_CS", pdAt(6, 14, 0)))
	before := e.rows()
	// The newest event's inline effect again, at a later processing time.
	e.now = pdAt(9, 0, 0)
	if err := e.svc.ApplyWorkItemStatusEffects(e.ctx, pdSLAWorkItemID, pdAt(6, 14, 0), true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecalculateWorkItemClocks(e.ctx, pdSLAWorkItemID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecalculateWorkItemClocks(e.ctx, pdSLAWorkItemID); err != nil {
		t.Fatal(err)
	}
	after := e.rows()
	if len(after) != 1 || len(before) != 1 {
		t.Fatalf("rows before %d after %d", len(before), len(after))
	}
	a, b := before[0], after[0]
	if a.stage != b.stage || !a.startOn.Equal(b.startOn) || !timePtrEq(b.pausedOn, *a.pausedOn) || a.pause != b.pause || a.bpause != b.bpause ||
		!pdNear(a.elapsed, b.elapsed) || a.breached != b.breached {
		t.Errorf("a repeated event changed the clock:\n before %+v\n after  %+v", a, b)
	}
	// Resolved, then the same resolve again.
	e.mustDeliver(pdBoardEv("RESOLVED", pdAt(7, 8, 0)))
	done := e.onlyRow()
	e.mustDeliver(pdBoardEv("RESOLVED", pdAt(7, 8, 0)))
	again := e.onlyRow()
	if done.stage != "ACHIEVED" || again.stage != "ACHIEVED" || !again.endOn.Equal(*done.endOn) || again.pause != done.pause || !pdNear(again.elapsed, done.elapsed) {
		t.Errorf("repeated resolve changed the clock:\n %+v\n %+v", done, again)
	}
}

func TestProductDiscussionSLAIntegration_NoPriorityNoClock(t *testing.T) {
	for name, priority := range map[string]*string{"none": nil, "unrecognised label": pdP("Priority/High"), "P4": pdP("P4")} {
		t.Run(name, func(t *testing.T) {
			e := newPDSLAEnv(t)
			e.seed(priority, pdAt(6, 10, 0))
			e.now = pdAt(6, 10, 0)
			e.register()
			e.mustDeliver(pdBoardEv("IN_PROGRESS", pdAt(6, 11, 0)))
			e.mustDeliver(pdBoardEv("WAITING_ON_CS", pdAt(6, 12, 0)))
			if err := e.svc.RecalculateWorkItemClocks(e.ctx, pdSLAWorkItemID); err != nil {
				t.Fatal(err)
			}
			if rs := e.allRows(); len(rs) != 0 {
				t.Errorf("want no clock, got %+v", rs)
			}
		})
	}
}

type pdOutOfOrderScenario struct {
	name   string
	events []pdEvent
	// oneRow: the lifecycle has no close/reopen, so every order ends in exactly
	// one clock. With a GitHub close in the middle, in-order delivery leaves an
	// earlier ACHIEVED row plus a new one while a shuffled delivery can leave
	// one rebuilt row, so only the newest row is compared.
	oneRow bool
}

func pdSameClock(a, b pdRow) bool {
	if a.stage != b.stage || !a.startOn.Equal(b.startOn) || a.pause != b.pause || a.bpause != b.bpause || a.breached != b.breached ||
		!pdNear(a.elapsed, b.elapsed) || !pdNear(a.pct, b.pct) {
		return false
	}
	for _, p := range [][2]*time.Time{{a.pausedOn, b.pausedOn}, {a.endOn, b.endOn}} {
		if (p[0] == nil) != (p[1] == nil) || (p[0] != nil && !p[0].Equal(*p[1])) {
			return false
		}
	}
	return true
}

// TestProductDiscussionSLAIntegration_OutOfOrderEqualsInOrder delivers the same events
// in shuffled orders; the stored clock must equal the in-order result.
func TestProductDiscussionSLAIntegration_OutOfOrderEqualsInOrder(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdIST(6, 15, 0) // Friday 15:00 IST, P2
	scenarios := []pdOutOfOrderScenario{
		{"resolved at the end", []pdEvent{
			pdBoardEv("IN_PROGRESS", pdIST(6, 17, 0)), pdBoardEv("WAITING_ON_CS", pdIST(6, 19, 0)),
			pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(9, 11, 0)), pdBoardEv("WAITING_ON_CS", pdIST(9, 13, 0)),
			pdBoardEv("IN_PROGRESS", pdIST(10, 10, 0)), pdBoardEv("RESOLVED", pdIST(10, 22, 0)),
		}, true},
		{"paused at the end", []pdEvent{
			pdBoardEv("IN_PROGRESS", pdIST(6, 17, 0)), pdBoardEv("WAITING_ON_CS", pdIST(6, 19, 0)),
			pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(9, 11, 0)), pdBoardEv("WAITING_ON_CS", pdIST(10, 13, 0)),
			pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(10, 15, 0)), pdBoardEv("WAITING_ON_CS", pdIST(10, 16, 0)),
		}, true},
		{"GitHub close and reopen interleaved with board moves", []pdEvent{
			pdBoardEv("IN_PROGRESS", pdIST(6, 17, 0)), pdGHClose(pdIST(6, 20, 0)), pdBoardEv("WAITING_ON_CS", pdIST(9, 10, 0)),
			pdGHReopen(pdIST(9, 12, 0)), pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(9, 15, 0)), pdBoardEv("RESOLVED", pdIST(10, 12, 0)),
		}, false},
	}
	orders := [][]int{
		{0, 1, 2, 3, 4, 5}, // in order
		{5, 4, 3, 2, 1, 0},
		{2, 0, 4, 1, 5, 3},
		{1, 3, 5, 0, 2, 4},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			var reference pdRow
			for oi, order := range orders {
				e.seed(pdP("P2"), created)
				e.now = created
				e.register()
				e.now = pdIST(12, 12, 0) // processing happens well after every event
				for _, i := range order {
					e.mustDeliver(sc.events[i])
				}
				rows := e.rows()
				if sc.oneRow && len(rows) != 1 {
					t.Fatalf("order %v: want one row, got %+v", order, rows)
				}
				got := rows[len(rows)-1]
				if oi == 0 {
					reference = got
					continue
				}
				if !pdSameClock(got, reference) {
					t.Errorf("order %v differs from in-order:\n got  %+v\n want %+v", order, got, reference)
				}
			}
		})
	}
}

// TestProductDiscussionSLAIntegration_OutOfOrderKnownResult: shuffled deliveries end
// in the exact hand-computed state, with no explicit recalculation.
func TestProductDiscussionSLAIntegration_OutOfOrderKnownResult(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdIST(6, 15, 0)
	events := []pdEvent{
		pdBoardEv("IN_PROGRESS", pdIST(6, 17, 0)), pdBoardEv("WAITING_ON_CS", pdIST(6, 19, 0)),
		pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(9, 11, 0)), pdBoardEv("RESOLVED", pdIST(9, 22, 0)),
	}
	want := pdWant{policy: "Product Discussion P2 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdIST(9, 22, 0)),
		pause: 64 * pdH, bpause: 4 * pdH, elapsed: 14 * pdH, remaining: 10 * pdH, pct: 14.0 / 24 * 100}
	for _, order := range [][]int{{0, 1, 2, 3}, {3, 2, 1, 0}, {1, 3, 0, 2}, {2, 1, 3, 0}} {
		e.seed(pdP("P2"), created)
		e.now = created
		e.register()
		e.now = pdIST(12, 12, 0)
		for _, i := range order {
			e.mustDeliver(events[i])
		}
		e.onlyRow().check(t, "order "+strconv.Itoa(order[0])+strconv.Itoa(order[1])+strconv.Itoa(order[2])+strconv.Itoa(order[3]), want)
	}
}

// TestProductDiscussionSLAIntegration_RegisteredAfterHistory: a clock registered
// after the issue already has history counts that history.
func TestProductDiscussionSLAIntegration_RegisteredAfterHistory(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	for _, ev := range []pdEvent{pdBoardEv("IN_PROGRESS", pdAt(6, 11, 0)), pdBoardEv("WAITING_ON_CS", pdAt(6, 14, 0)), pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdAt(6, 18, 0))} {
		e.seq++
		e.exec(`INSERT INTO work_item_status_event (work_item_id, to_status, waits_on, occurred_on, source, dedupe_key, raw_status)
		        VALUES ($1::uuid, $2, $3, $4, 'BACKFILL', $5, $6)`, pdSLAWorkItemID, ev.to, ev.waits, ev.at, "sla-pi-test:"+strconv.Itoa(e.seq), ev.raw)
	}
	e.exec(`UPDATE github_issue_link SET board_status = 'WAITING_ON_PRODUCT_TEAM' WHERE work_item_id = $1::uuid`, pdSLAWorkItemID)
	e.now = pdAt(6, 20, 0)
	e.register()
	// 10h wall since creation, 4h waiting on CS.
	e.onlyRow().check(t, "registered late", pdWant{policy: "Product Discussion P1 Resolution", stage: "IN_PROGRESS", start: created,
		pause: 4 * pdH, bpause: 4 * pdH, elapsed: 6 * pdH, remaining: 18 * pdH, pct: 25})
	e.register() // and again: still one row
	if n := len(e.rows()); n != 1 {
		t.Errorf("registering twice left %d rows", n)
	}
}

// TestProductDiscussionSLAIntegration_Isolation: the seeded policies are never
// listed for cases or incidents, and a product discussion never lists a case policy.
func TestProductDiscussionSLAIntegration_Isolation(t *testing.T) {
	e := newPDSLAEnv(t)
	repo := repository.NewSLAEngineRepository(repository.NewScoped(e.pool), "")
	for _, target := range []string{"RESPONSE", "WORKAROUND", "RESOLUTION"} {
		legacy, err := repo.ListCandidatePolicies(e.ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range legacy {
			if p.AppliesTo != "" {
				t.Errorf("legacy listing for %s returned %q (applies_to %q)", target, p.Name, p.AppliesTo)
			}
		}
		fam, err := repo.ListFamilyCandidatePolicies(e.ctx, target, "PRODUCT_DISCUSSION")
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range fam {
			if p.AppliesTo != "PRODUCT_DISCUSSION" || p.Source != "CSM" {
				t.Errorf("family listing for %s returned %+v", target, p)
			}
		}
		if want := map[string]int{"RESPONSE": 4, "RESOLUTION": 3}[target]; len(fam) != want {
			t.Errorf("family listing for %s has %d policies, want %d", target, len(fam), want)
		}
	}
	// A product discussion resolves to its own family only, and to its two policies (RESPONSE, then RESOLUTION; slaTargetOrder).
	e.seed(pdP("P2"), pdAt(6, 10, 0))
	subj, err := e.svc.loadProductDiscussionSubject(e.ctx, pdSLAWorkItemID)
	if err != nil {
		t.Fatal(err)
	}
	got, lookupFailed := e.svc.resolveApplicablePolicies(e.ctx, subj)
	if lookupFailed || len(got) != 2 || got[0].Name != "Product Discussion P2 Acknowledgement" || got[1].Name != "Product Discussion P2 Resolution" ||
		got[0].AppliesTo != "PRODUCT_DISCUSSION" || got[1].AppliesTo != "PRODUCT_DISCUSSION" {
		t.Errorf("resolved %+v (lookupFailed %v)", got, lookupFailed)
	}
}

// store inserts an event without running the engine, as a backfill does.
func (e *pdSLAEnv) store(ev pdEvent) {
	e.t.Helper()
	e.seq++
	var rawArg any
	if ev.raw != "" {
		rawArg = ev.raw
	}
	e.exec(`INSERT INTO work_item_status_event (work_item_id, to_status, waits_on, occurred_on, source, dedupe_key, raw_status)
	        VALUES ($1::uuid, $2, $3, $4, 'BACKFILL', $5, $6)`, pdSLAWorkItemID, ev.to, ev.waits, ev.at, "sla-pi-test:"+strconv.Itoa(e.seq), rawArg)
}

// TestProductDiscussionSLAIntegration_BackfilledResolvedIssueGetsAClock: an issue
// imported already resolved (open -> WOC -> resolved) gets exactly one ACHIEVED
// clock with the right consumed time and breach flag, and recalculating again
// adds nothing.
func TestProductDiscussionSLAIntegration_BackfilledResolvedIssueGetsAClock(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdIST(2, 10, 0) // Monday 10:00 IST, P3 (60h resolution)
	e.seed(pdP("P3"), created)
	for _, ev := range []pdEvent{
		pdBoardEv("IN_PROGRESS", pdIST(2, 11, 0)), pdBoardEv("WAITING_ON_CS", pdIST(2, 14, 0)),
		pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(3, 10, 0)), pdBoardEv("RESOLVED", pdIST(9, 22, 0)),
	} {
		e.store(ev)
	}
	e.exec(`UPDATE github_issue_link SET board_status = 'RESOLVED' WHERE work_item_id = $1::uuid`, pdSLAWorkItemID)
	e.now = pdIST(12, 12, 0)
	want := pdWant{policy: "Product Discussion P3 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdIST(9, 22, 0)),
		pause: 20 * pdH, bpause: 8 * pdH, elapsed: 63 * pdH, remaining: 0, pct: 63.0 / 60 * 100, breached: true}
	e.register()
	e.onlyRow().check(t, "backfilled", want)
	for i := 0; i < 2; i++ {
		if err := e.svc.RecalculateWorkItemClocks(e.ctx, pdSLAWorkItemID); err != nil {
			t.Fatal(err)
		}
		e.onlyRow().check(t, "recalculated again", want)
	}
	// A within-target backfill: resolved quickly, met.
	e.seed(pdP("P1"), pdAt(6, 10, 0))
	e.store(pdBoardEv("RESOLVED", pdAt(6, 12, 0)))
	e.exec(`UPDATE github_issue_link SET board_status = 'RESOLVED' WHERE work_item_id = $1::uuid`, pdSLAWorkItemID)
	e.register()
	e.onlyRow().check(t, "met", pdWant{policy: "Product Discussion P1 Resolution", stage: "ACHIEVED", start: pdAt(6, 10, 0), end: pdTP(pdAt(6, 12, 0)),
		elapsed: 2 * pdH, remaining: 22 * pdH, pct: 100.0 / 12})
}

// TestProductDiscussionSLAIntegration_ReopenGitHubWhileCardStaysResolved: the card
// is still on Resolved when GitHub reopens the issue; the reopen restarts the
// clock, and moving the card on keeps it running.
func TestProductDiscussionSLAIntegration_ReopenGitHubWhileCardStaysResolved(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	e.now = created
	e.register()
	e.mustDeliver(pdBoardEv("IN_PROGRESS", pdAt(6, 11, 0)))
	e.mustDeliver(pdBoardEv("RESOLVED", pdAt(6, 14, 0)))
	e.mustDeliver(pdGHClose(pdAt(6, 15, 0)))
	e.now = pdAt(7, 12, 0)
	e.mustDeliver(pdGHReopen(pdAt(7, 10, 0))) // board still RESOLVED
	pdCheckReopened(t, e, created)

	e.mustDeliver(pdBoardEv("IN_PROGRESS", pdAt(7, 11, 0)))
	pdCheckReopened(t, e, created) // still running, same figures
	if err := e.svc.RecalculateWorkItemClocks(e.ctx, pdSLAWorkItemID); err != nil {
		t.Fatal(err)
	}
	pdCheckReopened(t, e, created)
}

// TestProductDiscussionSLAIntegration_ConcurrentOperationsAreSerialised runs
// recalculations and inline applies of one issue in parallel: one consistent
// row set, equal to the known sequential result.
func TestProductDiscussionSLAIntegration_ConcurrentOperationsAreSerialised(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdIST(6, 15, 0)
	events := []pdEvent{
		pdBoardEv("IN_PROGRESS", pdIST(6, 17, 0)), pdBoardEv("WAITING_ON_CS", pdIST(6, 19, 0)),
		pdBoardEv("WAITING_ON_PRODUCT_TEAM", pdIST(9, 11, 0)), pdBoardEv("RESOLVED", pdIST(9, 22, 0)),
	}
	want := pdWant{policy: "Product Discussion P2 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdIST(9, 22, 0)),
		pause: 64 * pdH, bpause: 4 * pdH, elapsed: 14 * pdH, remaining: 10 * pdH, pct: 14.0 / 24 * 100}
	for round := 0; round < 5; round++ {
		e.seed(pdP("P2"), created)
		e.now = created
		e.register()
		e.now = pdIST(12, 12, 0)
		for _, ev := range events {
			e.store(ev)
		}
		e.exec(`UPDATE github_issue_link SET board_status = 'RESOLVED' WHERE work_item_id = $1::uuid`, pdSLAWorkItemID)

		errs := make(chan error, 6)
		start := make(chan struct{})
		run := func(f func() error) {
			go func() { <-start; errs <- f() }()
		}
		for i := 0; i < 3; i++ {
			run(func() error { return e.svc.RecalculateWorkItemClocks(e.ctx, pdSLAWorkItemID) })
		}
		run(func() error { return e.svc.ApplyWorkItemStatusEffects(e.ctx, pdSLAWorkItemID, pdIST(9, 22, 0), true) })
		run(func() error { return e.svc.ApplyWorkItemStatusEffects(e.ctx, pdSLAWorkItemID, pdIST(9, 11, 0), false) })
		run(func() error { return e.svc.RegisterWorkItemClocks(e.ctx, pdSLAWorkItemID) })
		close(start)
		for i := 0; i < 6; i++ {
			if err := <-errs; err != nil {
				t.Errorf("round %d: concurrent operation failed: %v", round, err)
			}
		}
		e.onlyRow().check(t, "concurrent result", want)
	}
}

// pdPolicyByName reads a seeded product-discussion policy.
func (e *pdSLAEnv) policyByName(name string) repository.SLAPolicyRef {
	e.t.Helper()
	ps, err := e.svc.repo.ListFamilyCandidatePolicies(e.ctx, "RESOLUTION", "PRODUCT_DISCUSSION")
	if err != nil {
		e.t.Fatal(err)
	}
	for _, p := range ps {
		if p.Name == name {
			return p
		}
	}
	e.t.Fatalf("policy %s not found", name)
	return repository.SLAPolicyRef{}
}

// TestProductDiscussionSLAIntegration_BackfilledClosedIssueWithoutCloseEvent: the link
// says CLOSED (github_closed_on set) but the timeline ends at In Progress, as a
// Phase 1 backfill leaves it: one ACHIEVED clock ending at github_closed_on.
func TestProductDiscussionSLAIntegration_BackfilledClosedIssueWithoutCloseEvent(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	e.store(pdBoardEv("IN_PROGRESS", pdAt(6, 11, 0)))
	e.exec(`UPDATE github_issue_link SET board_status = 'IN_PROGRESS', github_state = 'CLOSED', github_closed_on = $2 WHERE work_item_id = $1::uuid`, pdSLAWorkItemID, pdAt(6, 16, 0))
	e.now = pdAt(20, 0, 0)
	e.register()
	want := pdWant{policy: "Product Discussion P1 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdAt(6, 16, 0)), elapsed: 6 * pdH, remaining: 18 * pdH, pct: 25}
	e.onlyRow().check(t, "closed backfill", want)
	if err := e.svc.RecalculateWorkItemClocks(e.ctx, pdSLAWorkItemID); err != nil {
		t.Fatal(err)
	}
	e.onlyRow().check(t, "recalculated", want)
}

// TestProductDiscussionSLAIntegration_TerminalLinkWithEmptyTimeline: board RESOLVED on
// the link, GitHub open, no events: ACHIEVED, never running.
func TestProductDiscussionSLAIntegration_TerminalLinkWithEmptyTimeline(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	e.exec(`UPDATE github_issue_link SET board_status = 'RESOLVED', github_updated_on = $2 WHERE work_item_id = $1::uuid`, pdSLAWorkItemID, pdAt(6, 13, 0))
	e.now = pdAt(20, 0, 0)
	e.register()
	e.onlyRow().check(t, "terminal link", pdWant{policy: "Product Discussion P1 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdAt(6, 13, 0)),
		elapsed: 3 * pdH, remaining: 21 * pdH, pct: 12.5})
	// Without any usable instant it ends at creation.
	e.seed(pdP("P1"), created)
	e.exec(`UPDATE github_issue_link SET board_status = 'RESOLVED' WHERE work_item_id = $1::uuid`, pdSLAWorkItemID)
	e.register()
	e.onlyRow().check(t, "no instant", pdWant{policy: "Product Discussion P1 Resolution", stage: "ACHIEVED", start: created, end: pdTP(created), remaining: 24 * pdH})
}

// TestProductDiscussionSLAIntegration_LinkWaitingOnCSButTimelineEndsInProgress: PAUSED
// from the last event time.
func TestProductDiscussionSLAIntegration_LinkWaitingOnCSButTimelineEndsInProgress(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	e.store(pdBoardEv("IN_PROGRESS", pdAt(6, 11, 0)))
	e.exec(`UPDATE github_issue_link SET board_status = 'WAITING_ON_CS' WHERE work_item_id = $1::uuid`, pdSLAWorkItemID)
	e.now = pdAt(6, 20, 0)
	e.register()
	e.onlyRow().check(t, "paused from the last event", pdWant{policy: "Product Discussion P1 Resolution", stage: "PAUSED", start: created, paused: pdTP(pdAt(6, 11, 0)),
		elapsed: 1 * pdH, remaining: 23 * pdH, pct: 100.0 / 24})
}

// TestProductDiscussionSLAIntegration_StaleRebuildDoesNotLoseAnInlineEvent: a rebuild
// that read the timeline before an event committed and wrote after the event's
// inline apply clobbers it; the next apply of that event's final rebuild repairs it.
func TestProductDiscussionSLAIntegration_StaleRebuildDoesNotLoseAnInlineEvent(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	e.now = created
	e.register()
	e.mustDeliver(pdBoardEv("IN_PROGRESS", pdAt(6, 11, 0)))
	e.now = pdAt(6, 20, 0)

	pol := e.policyByName("Product Discussion P1 Resolution")
	var rowID string
	var stale repository.ProductDiscussionClockState
	lock := func(f func(tx repository.ProductDiscussionSLATx) error) {
		t.Helper()
		if err := e.svc.pd.WithProductDiscussionLock(e.ctx, pdSLAWorkItemID, func(_ context.Context, tx repository.ProductDiscussionSLATx) error { return f(tx) }); err != nil {
			t.Fatal(err)
		}
	}
	lock(func(tx repository.ProductDiscussionSLATx) error { // the stale rebuild reads the timeline now
		f, err := tx.Facts(e.ctx)
		if err != nil {
			return err
		}
		events, err := tx.Timeline(e.ctx)
		if err != nil {
			return err
		}
		row, _, err := tx.LatestClockRow(e.ctx, pol.ID)
		if err != nil {
			return err
		}
		rowID = row.ID
		stale = rebuildProductDiscussionClock(pol, f.CreatedOn, e.now, productDiscussionSegments(productDiscussionFactsFrom(f), events, nil))
		return nil
	})
	wocAt := pdAt(6, 14, 0)
	e.mustDeliver(pdBoardEv("WAITING_ON_CS", wocAt))
	paused := pdWant{policy: "Product Discussion P1 Resolution", stage: "PAUSED", start: created, paused: pdTP(wocAt), elapsed: 4 * pdH, remaining: 20 * pdH, pct: 100.0 / 6}
	e.onlyRow().check(t, "after the event", paused)

	lock(func(tx repository.ProductDiscussionSLATx) error { return tx.RewriteClock(e.ctx, rowID, stale) }) // the stale write lands late
	if r := e.onlyRow(); r.stage != "IN_PROGRESS" {
		t.Fatalf("expected the stale write to clobber the event, got %+v", r)
	}
	if err := e.svc.ApplyWorkItemStatusEffects(e.ctx, pdSLAWorkItemID, wocAt, true); err != nil {
		t.Fatal(err)
	}
	e.onlyRow().check(t, "repaired", paused)
}

// TestProductDiscussionSLAIntegration_LatestClockRowPrefersTheOpenRow: created_on is a
// transaction start time, so a reopen row can sort before an older ACHIEVED row.
func TestProductDiscussionSLAIntegration_LatestClockRowPrefersTheOpenRow(t *testing.T) {
	e := newPDSLAEnv(t)
	created := pdAt(6, 10, 0)
	e.seed(pdP("P1"), created)
	e.now = created
	e.register()
	e.mustDeliver(pdBoardEv("RESOLVED", pdAt(6, 12, 0)))
	e.exec(`UPDATE sla SET created_on = NOW() + INTERVAL '1 hour' WHERE work_item_id = $1::uuid`, pdSLAWorkItemID) // the old row now sorts last
	e.now = pdAt(7, 12, 0)
	e.mustDeliver(pdBoardEv("REOPENED", pdAt(7, 10, 0)))

	pol := e.policyByName("Product Discussion P1 Resolution")
	if err := e.svc.pd.WithProductDiscussionLock(e.ctx, pdSLAWorkItemID, func(_ context.Context, tx repository.ProductDiscussionSLATx) error {
		row, ok, err := tx.LatestClockRow(e.ctx, pol.ID)
		if err != nil || !ok || row.Stage != "IN_PROGRESS" {
			t.Errorf("latest row = %+v ok=%v err=%v, want the open IN_PROGRESS row", row, ok, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecalculateWorkItemClocks(e.ctx, pdSLAWorkItemID); err != nil {
		t.Fatal(err)
	}
	for _, r := range e.rows() {
		switch r.stage {
		case "ACHIEVED":
			r.check(t, "old row untouched", pdWant{policy: "Product Discussion P1 Resolution", stage: "ACHIEVED", start: created, end: pdTP(pdAt(6, 12, 0)), elapsed: 2 * pdH, remaining: 22 * pdH, pct: 100.0 / 12})
		default:
			r.check(t, "open row", pdWant{policy: "Product Discussion P1 Resolution", stage: "IN_PROGRESS", start: created, pause: 22 * pdH, bpause: 22 * pdH, elapsed: 4 * pdH, remaining: 20 * pdH, pct: 100.0 / 6})
		}
	}
}
