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
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
)

// "An open outage only ever exists under an open incident", against a real
// database: ending an incident closes or refuses its open outages, and an
// outage cannot be created open under, reopened under, or moved open to an
// incident that is over. Skipped unless ENTITY_TEST_DATABASE_URL is set.

const (
	iogIncidentA = "49999999-0000-0000-0000-00000000000a"
	iogIncidentB = "49999999-0000-0000-0000-00000000000b"
)

type iogFixture struct {
	pool    *pgxpool.Pool
	incs    IncidentRepository
	outages OutageRepository
	ctx     context.Context
}

func newIncidentOutageGuardFixture(t *testing.T) *iogFixture {
	t.Helper()
	dsn := os.Getenv("ENTITY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ENTITY_TEST_DATABASE_URL is not set; skipping the live-database tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	cleanup := func() {
		for _, id := range []string{iogIncidentA, iogIncidentB} {
			mustExec(t, pool, `DELETE FROM outage WHERE work_item_id = $1`, id)
			mustExec(t, pool, `DELETE FROM work_item WHERE id = $1`, id)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	return &iogFixture{
		pool:    pool,
		incs:    NewIncidentRepository(NewScoped(pool)),
		outages: NewOutageRepository(NewScoped(pool)),
		ctx:     WithSystemIdentity(context.Background()),
	}
}

func (f *iogFixture) incident(t *testing.T, id, number, state string) {
	t.Helper()
	mustExec(t, f.pool, `INSERT INTO work_item (id, created_on, updated_on, created_by, updated_by, number, subject, type)
		VALUES ($1, NOW(), NOW(), 't', 't', $2, 'iog', 'INCIDENT')`, id, number)
	mustExec(t, f.pool, `INSERT INTO incident (id, category, impact, urgency, priority, state)
		VALUES ($1, 'NETWORK', 'LOW', 'LOW', 'LOW', $2::incident_state_enum)`, id, state)
}

// outage creates an outage under incidentID, open when end is nil.
func (f *iogFixture) outage(t *testing.T, incidentID string, start time.Time, end *time.Time) string {
	t.Helper()
	o, err := f.outages.Create(f.ctx, OutageWrite{
		Type: "OUTAGE", Begin: start, End: end, ShortDescription: "iog outage",
		IncidentID: &incidentID, Actor: "tester",
	})
	if err != nil {
		t.Fatalf("create outage: %v", err)
	}
	return o.ID
}

func (f *iogFixture) outageNumber(t *testing.T, id string) string {
	t.Helper()
	var n string
	if err := f.pool.QueryRow(context.Background(), `SELECT number FROM outage WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatalf("read outage number: %v", err)
	}
	return n
}

func (f *iogFixture) outageEnd(t *testing.T, id string) (end *time.Time, duration *string) {
	t.Helper()
	if err := f.pool.QueryRow(context.Background(),
		`SELECT end_on, duration::text FROM outage WHERE id = $1`, id).Scan(&end, &duration); err != nil {
		t.Fatalf("read outage end: %v", err)
	}
	return end, duration
}

func (f *iogFixture) incidentState(t *testing.T, id string) string {
	t.Helper()
	var s string
	if err := f.pool.QueryRow(context.Background(), `SELECT state::text FROM incident WHERE id = $1`, id).Scan(&s); err != nil {
		t.Fatalf("read incident state: %v", err)
	}
	return s
}

func resolveUpdate(state string, closing ...IncidentOutageEnd) IncidentLifecycleUpdate {
	return IncidentLifecycleUpdate{
		State:           &state,
		ResolutionCode:  iuStr("SOLVED_PERMANENTLY"),
		ResolutionNotes: iuStr("fixed"),
		CloseOutages:    closing,
	}
}

func wantConflict(t *testing.T, err error, contains ...string) {
	t.Helper()
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("want a conflict, got %v", err)
	}
	for _, c := range contains {
		if !strings.Contains(ce.Msg, c) {
			t.Fatalf("conflict %q does not contain %q", ce.Msg, c)
		}
	}
}

func wantValidation(t *testing.T, err error, contains string) {
	t.Helper()
	var ve *apierror.ValidationError
	if !errors.As(err, &ve) || !strings.Contains(ve.Msg, contains) {
		t.Fatalf("want a validation error containing %q, got %v", contains, err)
	}
}

func TestIncidentOutageGuard_EndingRefusedWhileOutageOpen(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	start := time.Now().Add(-3 * time.Hour).UTC()
	o := f.outage(t, iogIncidentA, start, nil)
	num := f.outageNumber(t, o)

	for _, tc := range []struct{ state, verb string }{
		{"RESOLVED", "resolving"}, {"CLOSED", "closing"}, {"CANCELED", "cancelling"},
	} {
		_, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA, resolveUpdate(tc.state), "tester")
		wantConflict(t, err, "Close outage "+num+" before "+tc.verb+" this incident.")
		if got := f.incidentState(t, iogIncidentA); got != "IN_PROGRESS" {
			t.Fatalf("%s: a refused update must leave the state alone, got %s", tc.state, got)
		}
	}
	if end, _ := f.outageEnd(t, o); end != nil {
		t.Fatalf("a refused update must leave the outage open")
	}
}

func TestIncidentOutageGuard_ClosesChosenOutagesWithTheState(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	start := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	end := start.Add(90 * time.Minute)
	o := f.outage(t, iogIncidentA, start, nil)

	if _, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA,
		resolveUpdate("RESOLVED", IncidentOutageEnd{OutageID: o, End: &end}), "tester"); err != nil {
		t.Fatalf("resolve with the outage listed: %v", err)
	}
	if got := f.incidentState(t, iogIncidentA); got != "RESOLVED" {
		t.Fatalf("state = %s, want RESOLVED", got)
	}
	gotEnd, dur := f.outageEnd(t, o)
	if gotEnd == nil || !gotEnd.Equal(end) {
		t.Fatalf("end = %v, want %v", gotEnd, end)
	}
	if dur == nil || *dur != "01:30:00" {
		t.Fatalf("duration = %v, want 01:30:00", dur)
	}
}

func TestIncidentOutageGuard_DefaultsEndToNow(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	o := f.outage(t, iogIncidentA, time.Now().Add(-time.Hour).UTC(), nil)

	before := time.Now().Add(-time.Minute)
	if _, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA,
		resolveUpdate("CLOSED", IncidentOutageEnd{OutageID: o}), "tester"); err != nil {
		t.Fatalf("close with the outage listed and no end: %v", err)
	}
	if end, _ := f.outageEnd(t, o); end == nil || end.Before(before) {
		t.Fatalf("end = %v, want about now", end)
	}
}

func TestIncidentOutageGuard_EveryOpenOutageMustBeListed(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	start := time.Now().Add(-4 * time.Hour).UTC()
	closedAt := start.Add(time.Hour)
	listed := f.outage(t, iogIncidentA, start, nil)
	other := f.outage(t, iogIncidentA, start, nil)
	f.outage(t, iogIncidentA, start, &closedAt) // already closed: never blocks

	_, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA,
		resolveUpdate("RESOLVED", IncidentOutageEnd{OutageID: listed}), "tester")
	wantConflict(t, err, "Close outage "+f.outageNumber(t, other)+" before resolving this incident.")
	if end, _ := f.outageEnd(t, listed); end != nil {
		t.Fatalf("a refused update must not close the outage it did list")
	}

	if _, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA,
		resolveUpdate("RESOLVED", IncidentOutageEnd{OutageID: listed}, IncidentOutageEnd{OutageID: other}), "tester"); err != nil {
		t.Fatalf("resolve with both open outages listed: %v", err)
	}
}

func TestIncidentOutageGuard_ListedOutageMustBelongToTheIncident(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	f.incident(t, iogIncidentB, "INC-IOG-B", "IN_PROGRESS")
	foreign := f.outage(t, iogIncidentB, time.Now().Add(-time.Hour).UTC(), nil)

	_, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA,
		resolveUpdate("RESOLVED", IncidentOutageEnd{OutageID: foreign}), "tester")
	wantValidation(t, err, "does not belong to this incident")
	if end, _ := f.outageEnd(t, foreign); end != nil {
		t.Fatalf("another incident's outage must stay open")
	}
}

func TestIncidentOutageGuard_EndBeforeBeginRefused(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	start := time.Now().Add(-time.Hour).UTC()
	o := f.outage(t, iogIncidentA, start, nil)

	before := start.Add(-time.Minute)
	_, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA,
		resolveUpdate("RESOLVED", IncidentOutageEnd{OutageID: o, End: &before}), "tester")
	wantValidation(t, err, "end must not be before begin")
}

func TestIncidentOutageGuard_CloseOutagesNeedsAnEndingState(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "NEW")
	o := f.outage(t, iogIncidentA, time.Now().Add(-time.Hour).UTC(), nil)

	state := "IN_PROGRESS"
	_, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA, IncidentLifecycleUpdate{
		State: &state, CloseOutages: []IncidentOutageEnd{{OutageID: o}},
	}, "tester")
	wantValidation(t, err, "closeOutages applies only")
}

func TestIncidentOutageGuard_MovesThatDoNotEndTheIncidentAreUntouched(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "NEW")
	o := f.outage(t, iogIncidentA, time.Now().Add(-time.Hour).UTC(), nil)

	for _, state := range []string{"IN_PROGRESS", "ON_HOLD", "IN_PROGRESS"} {
		s := state
		if _, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA, IncidentLifecycleUpdate{State: &s}, "tester"); err != nil {
			t.Fatalf("move to %s with an open outage: %v", s, err)
		}
	}
	if end, _ := f.outageEnd(t, o); end != nil {
		t.Fatalf("the outage must stay open")
	}
}

func TestIncidentOutageGuard_ResolvedToClosedStillNeedsOutagesClosed(t *testing.T) {
	// An outage left open under a resolved incident (data from before the rule)
	// is caught when the incident is closed next.
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	f.outage(t, iogIncidentA, time.Now().Add(-time.Hour).UTC(), nil)
	mustExec(t, f.pool, `UPDATE incident SET state = 'RESOLVED' WHERE id = $1`, iogIncidentA)

	_, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA, resolveUpdate("CLOSED"), "tester")
	wantConflict(t, err, "before closing this incident.")
}

func TestOutageGuard_CreateUnderEndedIncidentNeedsAnEnd(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	start := time.Now().Add(-5 * time.Hour).UTC()
	end := start.Add(time.Hour)

	for state, word := range map[string]string{"RESOLVED": "resolved", "CLOSED": "closed", "CANCELED": "cancelled"} {
		id := iogIncidentA
		f.incident(t, id, "INC-IOG-A", state)
		_, err := f.outages.Create(f.ctx, OutageWrite{
			Type: "OUTAGE", Begin: start, ShortDescription: "open", IncidentID: &id, Actor: "tester",
		})
		wantValidation(t, err, "incident INC-IOG-A is "+word)
		if _, err := f.outages.Create(f.ctx, OutageWrite{
			Type: "OUTAGE", Begin: start, End: &end, ShortDescription: "backdated", IncidentID: &id, Actor: "tester",
		}); err != nil {
			t.Fatalf("%s: a backdated closed outage must be allowed: %v", state, err)
		}
		mustExec(t, f.pool, `DELETE FROM outage WHERE work_item_id = $1`, id)
		mustExec(t, f.pool, `DELETE FROM work_item WHERE id = $1`, id)
	}
}

func TestOutageGuard_CreateOpenUnderOpenIncidentIsFine(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	f.outage(t, iogIncidentA, time.Now().Add(-time.Hour).UTC(), nil)
}

func reopenPatch(id string) OutagePatch {
	var none *time.Time
	return OutagePatch{ID: id, End: &none, Actor: "tester"}
}

func TestOutageGuard_ReopenRefusedWhileIncidentIsOver(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	start := time.Now().Add(-5 * time.Hour).UTC()
	end := start.Add(time.Hour)

	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	o := f.outage(t, iogIncidentA, start, &end)

	// An open incident: reopening is allowed.
	if _, err := f.outages.Update(f.ctx, reopenPatch(o)); err != nil {
		t.Fatalf("reopen under an in-progress incident: %v", err)
	}
	if e, _ := f.outageEnd(t, o); e != nil {
		t.Fatalf("outage should be open again")
	}
	if _, err := f.outages.Update(f.ctx, func() OutagePatch { e := &end; return OutagePatch{ID: o, End: &e, Actor: "tester"} }()); err != nil {
		t.Fatalf("close again: %v", err)
	}

	for _, tc := range []struct {
		state string
		want  []string
	}{
		{"RESOLVED", []string{"INC-IOG-A is resolved", "Reopen the incident first, then reopen this outage."}},
		{"CLOSED", []string{"INC-IOG-A is closed and can't be reopened", "Raise a new incident"}},
		{"CANCELED", []string{"INC-IOG-A is closed and can't be reopened"}},
	} {
		mustExec(t, f.pool, `UPDATE incident SET state = $2::incident_state_enum WHERE id = $1`, iogIncidentA, tc.state)
		_, err := f.outages.Update(f.ctx, reopenPatch(o))
		wantConflict(t, err, tc.want...)
		if e, _ := f.outageEnd(t, o); e == nil {
			t.Fatalf("%s: a refused reopen must leave the outage closed", tc.state)
		}
	}
}

func TestOutageGuard_CorrectingClosedTimesIsNotAffected(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "CLOSED")
	start := time.Now().Add(-5 * time.Hour).UTC().Truncate(time.Second)
	end := start.Add(time.Hour)
	o := f.outage(t, iogIncidentA, start, &end)

	newStart, newEnd := start.Add(-10*time.Minute), end.Add(20*time.Minute)
	e := &newEnd
	if _, err := f.outages.Update(f.ctx, OutagePatch{ID: o, Begin: &newStart, End: &e, Actor: "tester"}); err != nil {
		t.Fatalf("correcting times of a closed outage under a closed incident: %v", err)
	}
	if got, _ := f.outageEnd(t, o); got == nil || !got.Equal(newEnd) {
		t.Fatalf("end = %v, want %v", got, newEnd)
	}
}

func TestOutageGuard_OpenLegacyOutageStaysEditable(t *testing.T) {
	// An outage already open under an ended incident (data from before the
	// rule) can still be renamed and closed; only reopening and moving are
	// refused.
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	o := f.outage(t, iogIncidentA, time.Now().Add(-time.Hour).UTC(), nil)
	mustExec(t, f.pool, `UPDATE incident SET state = 'CLOSED' WHERE id = $1`, iogIncidentA)

	name := "renamed"
	if _, err := f.outages.Update(f.ctx, OutagePatch{ID: o, ShortDescription: &name, Actor: "tester"}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	// Reopening an outage that is already open is a no-op, not a refusal.
	if _, err := f.outages.Update(f.ctx, reopenPatch(o)); err != nil {
		t.Fatalf("re-sending an open end: %v", err)
	}
	end := time.Now().UTC()
	e := &end
	if _, err := f.outages.Update(f.ctx, OutagePatch{ID: o, End: &e, Actor: "tester"}); err != nil {
		t.Fatalf("close: %v", err)
	}
}

func TestOutageGuard_MovingAnOpenOutageToAnEndedIncidentRefused(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	f.incident(t, iogIncidentB, "INC-IOG-B", "CLOSED")
	start := time.Now().Add(-2 * time.Hour).UTC()
	o := f.outage(t, iogIncidentA, start, nil)

	b := iogIncidentB
	_, err := f.outages.Update(f.ctx, OutagePatch{ID: o, IncidentID: &b, Actor: "tester"})
	wantConflict(t, err, "Incident INC-IOG-B is closed", "must have an end time")

	// Moved together with an end time it is fine.
	end := start.Add(time.Hour)
	e := &end
	if _, err := f.outages.Update(f.ctx, OutagePatch{ID: o, IncidentID: &b, End: &e, Actor: "tester"}); err != nil {
		t.Fatalf("move with an end time: %v", err)
	}
}

// A resolve racing an outage being created under the same incident must see it:
// the outage writer holds the incident row FOR SHARE until it commits, the
// resolve needs it FOR UPDATE, so it waits and then finds the new outage open.
func TestIncidentOutageGuard_ResolveWaitsForAConcurrentOutageCreate(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	listed := f.outage(t, iogIncidentA, time.Now().Add(-2*time.Hour).UTC(), nil)

	tx, err := f.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, _, _, err := lockIncidentState(f.ctx, tx, iogIncidentA); err != nil {
		t.Fatalf("lock incident: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA,
			resolveUpdate("RESOLVED", IncidentOutageEnd{OutageID: listed}), "tester")
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the resolve must wait for the outage writer, but returned: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	late := f.outageIDInTx(t, tx)
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("commit: %v", err)
	}
	wantConflict(t, <-done, "Close outage "+f.outageNumber(t, late)+" before resolving this incident.")
	if got := f.incidentState(t, iogIncidentA); got != "IN_PROGRESS" {
		t.Fatalf("state = %s, want it unchanged", got)
	}
}

// outageIDInTx inserts an open outage under incident A inside tx, as a
// concurrent outage create would.
func (f *iogFixture) outageIDInTx(t *testing.T, tx interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) string {
	t.Helper()
	var id string
	if err := tx.QueryRow(context.Background(), `
		INSERT INTO outage (id, number, type, start_on, name, work_item_id, created_on, created_by, updated_on, updated_by)
		VALUES (gen_random_uuid(), 'OUT' || LPAD(nextval('outage_number_seq')::text, 7, '0'), 'OUTAGE',
		        NOW() - INTERVAL '1 hour', 'late', $1::uuid, NOW(), 't', NOW(), 't')
		RETURNING id::text`, iogIncidentA).Scan(&id); err != nil {
		t.Fatalf("insert concurrent outage: %v", err)
	}
	return id
}

// A list of outages to close sent with the state the incident is already in is
// acted on, not reported as saved and ignored.
func TestIncidentOutageGuard_ClosureListWithTheCurrentStateIsActedOn(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	o := f.outage(t, iogIncidentA, time.Now().Add(-time.Hour).UTC(), nil)
	mustExec(t, f.pool, `UPDATE incident SET state = 'RESOLVED' WHERE id = $1`, iogIncidentA)

	if _, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA,
		resolveUpdate("RESOLVED", IncidentOutageEnd{OutageID: o}), "tester"); err != nil {
		t.Fatalf("re-send with the outage listed: %v", err)
	}
	if end, _ := f.outageEnd(t, o); end == nil {
		t.Fatalf("the listed outage must be closed")
	}
}

// An open outage can start in the future; closing it with the default end
// (now) would store an end before its start and a negative duration.
func TestIncidentOutageGuard_DefaultEndIsCheckedAgainstTheStart(t *testing.T) {
	f := newIncidentOutageGuardFixture(t)
	f.incident(t, iogIncidentA, "INC-IOG-A", "IN_PROGRESS")
	o := f.outage(t, iogIncidentA, time.Now().Add(2*time.Hour).UTC(), nil)

	_, err := f.incs.UpdateIncidentLifecycle(f.ctx, iogIncidentA,
		resolveUpdate("RESOLVED", IncidentOutageEnd{OutageID: o}), "tester")
	wantValidation(t, err, "end must not be before begin")
	if got := f.incidentState(t, iogIncidentA); got != "IN_PROGRESS" {
		t.Fatalf("state = %s, want it unchanged", got)
	}
}
