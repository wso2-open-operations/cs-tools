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

package productdiscussions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/apierror"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
)

const (
	testSchedule    = "0 * * * *"
	testCallTimeout = 2 * time.Minute
	testBaseURL     = "https://user:secret@gateway.example:8443/entity?x=1"
)

// testPeriod is the period the engine would have claimed: hourly, so the run's
// deadline is 10:59.
var testPeriod = time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)

// fakeClock is the run's clock; its sleep advances it.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func (c *fakeClock) sleep(_ context.Context, d time.Duration) error {
	c.t = c.t.Add(d)
	return nil
}

func periodCtx() context.Context { return schedule.WithPeriod(context.Background(), testPeriod) }

// handler builds the handler under test with a fake clock at 10:00 and sleep
// replaced by the given one (the clock's own when nil).
func handler(r Reconciler, sleep sleepFunc) func(ctx context.Context) error {
	c := &fakeClock{t: testPeriod}
	if sleep == nil {
		sleep = c.sleep
	}
	return runReconcile(r, testBaseURL, testSchedule, testCallTimeout, 0, sleep, c.now)
}

type fakeReconciler struct {
	pages    []response
	cursors  []string
	limits   []int
	err      error
	requests int
}

func (f *fakeReconciler) ProductDiscussionReconcile(_ context.Context, body []byte) ([]byte, error) {
	var req request
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	f.cursors = append(f.cursors, req.Cursor)
	f.limits = append(f.limits, req.Limit)
	if f.err != nil {
		return nil, f.err
	}
	page := f.pages[f.requests]
	f.requests++
	return json.Marshal(page)
}

func TestRunReconcile_FollowsTheCursorToTheEnd(t *testing.T) {
	f := &fakeReconciler{pages: []response{
		{ItemsChecked: 200, LinksUpdated: 3, NextCursor: "c1", More: true},
		{ItemsChecked: 1, NextCursor: "c2", More: true}, // stopped early, short of time
		{NotOnBoard: 4, NextCursor: "c3", More: true},
		{ItemsChecked: 7},
	}}
	if err := handler(f, nil)(periodCtx()); err != nil {
		t.Fatalf("err = %v", err)
	}
	if strings.Join(f.cursors, ",") != ",c1,c2,c3" {
		t.Errorf("cursors = %q", f.cursors)
	}
	for _, l := range f.limits {
		if l != pageLimit {
			t.Errorf("limit = %d, want %d", l, pageLimit)
		}
	}
}

func TestRunReconcile_FailuresFailTheRun(t *testing.T) {
	f := &fakeReconciler{pages: []response{
		{ItemsChecked: 5, Failed: 1, NextCursor: "c1", More: true},
		{Failed: 2},
	}}
	err := handler(f, nil)(periodCtx())
	if err == nil || !strings.Contains(err.Error(), "3 board(s) or issue(s) failed") {
		t.Fatalf("err = %v", err)
	}
	if f.requests != 2 {
		t.Errorf("a failure stopped the run early: %d calls", f.requests)
	}
}

type sleeps struct{ waited []time.Duration }

func (s *sleeps) sleep(_ context.Context, d time.Duration) error {
	s.waited = append(s.waited, d)
	return nil
}

func TestRunReconcile_ShortRateLimitIsWaitedOutAndTheRunContinues(t *testing.T) {
	f := &fakeReconciler{pages: []response{
		{ItemsChecked: 5, NextCursor: "c1", More: true},
		{ItemsChecked: 2, NextCursor: "c2", More: true, RetryAfterSeconds: 120},
		{ItemsChecked: 9},
	}}
	s := &sleeps{}
	if err := handler(f, s.sleep)(periodCtx()); err != nil {
		t.Fatalf("a short rate limit is not a failure: %v", err)
	}
	if f.requests != 3 || strings.Join(f.cursors, ",") != ",c1,c2" || len(s.waited) != 1 || s.waited[0] != 120*time.Second {
		t.Errorf("calls=%d cursors=%q waited=%v: the run must wait 120 s and go on from c2", f.requests, f.cursors, s.waited)
	}
	// Failures seen before still fail the run.
	f = &fakeReconciler{pages: []response{{Failed: 1, NextCursor: "c1", More: true}, {RetryAfterSeconds: 5, NextCursor: "c2", More: true}, {}}}
	if err := handler(f, (&sleeps{}).sleep)(periodCtx()); err == nil {
		t.Error("a failure before the rate limit must still be reported")
	}
}

func TestRunReconcile_LongOrRepeatedRateLimitFailsTheRunWithItsPosition(t *testing.T) {
	cur := base64.RawURLEncoding.EncodeToString([]byte(`{"o":"example-org","b":7,"p":"items"}`))
	// Longer than 15 minutes: no wait at all.
	f := &fakeReconciler{pages: []response{{ItemsChecked: 40, NextCursor: cur, More: true, RetryAfterSeconds: 901}}}
	s := &sleeps{}
	err := handler(f, s.sleep)(periodCtx())
	if err == nil || !strings.Contains(err.Error(), "example-org/7") || !strings.Contains(err.Error(), "40 items checked") || len(s.waited) != 0 {
		t.Fatalf("err = %v waited = %v", err, s.waited)
	}
	// Exactly 900 s is waited out; the fourth wait of a run fails.
	f = &fakeReconciler{pages: []response{
		{NextCursor: "c1", More: true, RetryAfterSeconds: 900},
		{ItemsChecked: 1, NextCursor: "c2", More: true, RetryAfterSeconds: 10},
		{ItemsChecked: 1, NextCursor: "c3", More: true, RetryAfterSeconds: 10},
		{ItemsChecked: 1, NextCursor: "c4", More: true, RetryAfterSeconds: 10},
	}}
	s = &sleeps{}
	err = handler(f, s.sleep)(periodCtx())
	if err == nil || !strings.Contains(err.Error(), "c4") || len(s.waited) != 3 || s.waited[0] != 900*time.Second || f.requests != 4 {
		t.Fatalf("err = %v waited = %v calls = %d", err, s.waited, f.requests)
	}
}

func TestRunReconcile_WaitEndsWithTheContext(t *testing.T) {
	f := &fakeReconciler{pages: []response{{NextCursor: "c1", More: true, RetryAfterSeconds: 60}}}
	ctx, cancel := context.WithCancel(periodCtx())
	cancel()
	err := runReconcile(f, testBaseURL, testSchedule, testCallTimeout, 0, sleepContext, (&fakeClock{t: testPeriod}).now)(ctx)
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunReconcile_StopsOnAnErrorOrNoProgress(t *testing.T) {
	f := &fakeReconciler{err: errors.New("entity-service down")}
	if err := handler(f, nil)(periodCtx()); err == nil || !strings.Contains(err.Error(), "entity-service down") {
		t.Errorf("err = %v", err)
	}
	f = &fakeReconciler{pages: []response{{}}}
	if err := handler(f, nil)(periodCtx()); err != nil {
		t.Errorf("a first answer with nothing left: err = %v", err)
	}
	for _, next := range []string{"c1", ""} {
		f = &fakeReconciler{pages: []response{{ItemsChecked: 3, NextCursor: "c1", More: true}, {ItemsChecked: 2, NextCursor: next, More: true}}}
		if err := handler(f, nil)(periodCtx()); err == nil || !strings.Contains(err.Error(), "no progress") {
			t.Errorf("cursor %q after a call that moved: err = %v", next, err)
		}
	}
}

// more is the only end signal: a last call with a cursor but more unset ends the run.
func TestRunReconcile_MoreUnsetEndsTheRun(t *testing.T) {
	f := &fakeReconciler{pages: []response{{NextCursor: "c1", More: true}, {NextCursor: "c2"}}}
	if err := handler(f, nil)(periodCtx()); err != nil {
		t.Fatalf("err = %v", err)
	}
	if f.requests != 2 {
		t.Errorf("calls = %d, want 2", f.requests)
	}
}

func TestRunReconcile_StopsAtTheCallCap(t *testing.T) {
	f := &endlessReconciler{}
	err := handler(f, nil)(periodCtx())
	if err == nil || !strings.Contains(err.Error(), "still more") || f.calls != maxPages {
		t.Fatalf("err = %v after %d calls", err, f.calls)
	}
}

type endlessReconciler struct{ calls int }

func (e *endlessReconciler) ProductDiscussionReconcile(context.Context, []byte) ([]byte, error) {
	e.calls++
	return json.Marshal(response{ItemsChecked: 1, NextCursor: string(rune('a' + e.calls%2)), More: true, Boards: e.calls})
}

func TestRunDeadline_FromThePeriod(t *testing.T) {
	got, err := runDeadline(schedule.WithPeriod(context.Background(), testPeriod), "0 * * * *", testPeriod.Add(5*time.Minute), testCallTimeout)
	if want := time.Date(2026, 1, 5, 10, 59, 0, 0, time.UTC); err != nil || !got.Equal(want) {
		t.Errorf("hourly: deadline = %v, %v; want %v", got, err, want)
	}
	period := time.Date(2026, 1, 5, 1, 0, 0, 0, time.UTC)
	got, err = runDeadline(schedule.WithPeriod(context.Background(), period), "0 1 * * *", period, testCallTimeout)
	if want := time.Date(2026, 1, 6, 0, 59, 0, 0, time.UTC); err != nil || !got.Equal(want) {
		t.Errorf("daily: deadline = %v, %v; want %v", got, err, want)
	}
	if _, err := runDeadline(periodCtx(), "not a cron", testPeriod, testCallTimeout); err == nil {
		t.Error("an invalid expression must be an error")
	}
}

func TestRunDeadline_RunNowSkipsATooCloseSlot(t *testing.T) {
	now := time.Date(2026, 1, 5, 10, 58, 30, 0, time.UTC)
	got, err := runDeadline(context.Background(), "0 * * * *", now, 2*time.Minute)
	if want := time.Date(2026, 1, 5, 11, 59, 0, 0, time.UTC); err != nil || !got.Equal(want) {
		t.Errorf("deadline = %v, %v; want %v", got, err, want)
	}
}

// tickingReconciler advances the clock by step on every call, as a slow call would.
type tickingReconciler struct {
	inner *fakeReconciler
	clock *fakeClock
	step  time.Duration
}

func (r *tickingReconciler) ProductDiscussionReconcile(ctx context.Context, body []byte) ([]byte, error) {
	r.clock.t = r.clock.t.Add(r.step)
	return r.inner.ProductDiscussionReconcile(ctx, body)
}

func TestRunReconcile_StopsBeforeTheDeadline(t *testing.T) {
	cur := base64.RawURLEncoding.EncodeToString([]byte(`{"o":"example-org","b":7,"p":"items"}`))
	c := &fakeClock{t: testPeriod} // calls start 10:00 and 10:29; a third would start 10:58
	f := &fakeReconciler{pages: []response{
		{ItemsChecked: 10, NextCursor: "c1", More: true},
		{ItemsChecked: 20, NextCursor: cur, More: true},
		{ItemsChecked: 30},
	}}
	r := &tickingReconciler{inner: f, clock: c, step: 29 * time.Minute}
	err := runReconcile(r, testBaseURL, testSchedule, testCallTimeout, 0, c.sleep, c.now)(periodCtx())
	if err == nil || !strings.Contains(err.Error(), "deadline") || !strings.Contains(err.Error(), "example-org/7") || !strings.Contains(err.Error(), "30 items checked") {
		t.Fatalf("err = %v", err)
	}
	if f.requests != 2 {
		t.Errorf("calls = %d, want 2", f.requests)
	}
}

func TestRunReconcile_RateLimitWaitThatWouldPassTheDeadlineFailsTheRun(t *testing.T) {
	c := &fakeClock{t: testPeriod.Add(52 * time.Minute)} // 10:52, deadline 10:59
	f := &fakeReconciler{pages: []response{{ItemsChecked: 4, NextCursor: "c1", More: true, RetryAfterSeconds: 600}}}
	s := &sleeps{}
	err := runReconcile(f, testBaseURL, testSchedule, testCallTimeout, 0, s.sleep, c.now)(periodCtx())
	if err == nil || !strings.Contains(err.Error(), "rate limiting") || !strings.Contains(err.Error(), "deadline") || len(s.waited) != 0 {
		t.Fatalf("err = %v waited = %v", err, s.waited)
	}
}

func TestRunReconcile_SumsTheRecoveryCounters(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	f := &fakeReconciler{pages: []response{
		{CommentsChecked: 5, FirstResponsesSet: 1, LinksRecovered: 2, StatusHistoriesChecked: 3, StatusEventsRecovered: 4, CreationsRecovered: 1, CreationsAbandoned: 2, NextCursor: "c1", More: true},
		{CommentsChecked: 6, FirstResponsesSet: 10, LinksRecovered: 20, StatusHistoriesChecked: 30, StatusEventsRecovered: 40, CreationsRecovered: 10, CreationsAbandoned: 20},
	}}
	if err := handler(f, nil)(periodCtx()); err != nil {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"commentsChecked=11", "firstResponsesSet=11", "linksRecovered=22", "statusHistoriesChecked=33", "statusEventsRecovered=44", "creationsRecovered=11", "creationsAbandoned=22"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("finished line lacks %s: %s", want, buf.String())
		}
	}
	f = &fakeReconciler{pages: []response{{CommentsChecked: 5, Failed: 1}}}
	if err := handler(f, nil)(periodCtx()); err == nil || !strings.Contains(err.Error(), "1 board(s) or issue(s) failed") {
		t.Errorf("a failure with comment counters must still fail the run: %v", err)
	}
}

func TestRunReconcile_StaleClaimWindowCapsTheDeadline(t *testing.T) {
	c := &fakeClock{t: testPeriod} // calls start 10:00 and would start 10:28:30
	f := &fakeReconciler{pages: []response{
		{ItemsChecked: 10, NextCursor: "c1", More: true},
		{ItemsChecked: 20},
	}}
	r := &tickingReconciler{inner: f, clock: c, step: 28*time.Minute + 30*time.Second}
	// maxRun 30m puts the deadline at 10:29, before the slot's 10:59: 10:28:30 + 2m is past it.
	err := runReconcile(r, testBaseURL, testSchedule, testCallTimeout, 30*time.Minute, c.sleep, c.now)(periodCtx())
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("err = %v", err)
	}
	if f.requests != 1 {
		t.Errorf("calls = %d, want 1", f.requests)
	}
}

func TestRunReconcile_NotFoundOnTheRouteSucceeds(t *testing.T) {
	f := &fakeReconciler{err: &apierror.Error{StatusCode: 404}}
	if err := handler(f, nil)(periodCtx()); err != nil {
		t.Fatalf("a 404 must succeed, got %v", err)
	}
	if f.requests != 0 || len(f.cursors) != 1 {
		t.Errorf("calls = %d", len(f.cursors))
	}
	// Any other status keeps failing the run.
	f = &fakeReconciler{err: &apierror.Error{StatusCode: 403}}
	if err := handler(f, nil)(periodCtx()); err == nil {
		t.Error("a 403 must fail the run")
	}
	f = &fakeReconciler{err: &apierror.Error{StatusCode: 500}}
	if err := handler(f, nil)(periodCtx()); err == nil {
		t.Error("a 500 must fail the run")
	}
}

func TestRunReconcile_WriteBackCountsComeFromTheLastResponse(t *testing.T) {
	f := &fakeReconciler{pages: []response{
		{ItemsChecked: 5, CommandsFailed: 9, CommandsStuck: 9, LinksNeedingAttention: 9, NextCursor: "c1", More: true},
		{CommandsFailed: 3, CommandsStuck: 1, LinksNeedingAttention: 2},
	}}
	err := handler(f, nil)(periodCtx())
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{
		"3 portal actions could not be delivered to GitHub",
		"1 portal action has been waiting for more than 2 hours",
		"2 linked issues need attention (transferred or inaccessible)",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err %q lacks %q", err, want)
		}
	}
	// Totals from an earlier call are not added up: a clean last response is a clean run.
	f = &fakeReconciler{pages: []response{
		{CommandsFailed: 4, NextCursor: "c1", More: true},
		{},
	}}
	if err := handler(f, nil)(periodCtx()); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestRunReconcile_SingleCountsAndAbsentFields(t *testing.T) {
	f := &fakeReconciler{pages: []response{{LinksNeedingAttention: 1}}}
	err := handler(f, nil)(periodCtx())
	if err == nil || !strings.Contains(err.Error(), "1 linked issue needs attention") {
		t.Fatalf("err = %v", err)
	}
	// A body without the fields (older entity-service) and one with unknown fields decode.
	r := rawReconciler{`{"more":false,"itemsChecked":3}`}
	if err := handler(&r, nil)(periodCtx()); err != nil {
		t.Errorf("absent fields: %v", err)
	}
	r = rawReconciler{`{"more":false,"somethingNew":7}`}
	if err := handler(&r, nil)(periodCtx()); err != nil {
		t.Errorf("unknown fields: %v", err)
	}
}

type rawReconciler struct{ body string }

func (r *rawReconciler) ProductDiscussionReconcile(context.Context, []byte) ([]byte, error) {
	return []byte(r.body), nil
}

// A 404 on any call after the first is a failure: only the first call's 404 means the
// feature is off.
func TestRunReconcile_NotFoundOnALaterCallFailsTheRun(t *testing.T) {
	f := &laterNotFound{}
	err := handler(f, nil)(periodCtx())
	if err == nil {
		t.Fatal("a 404 on the second call must fail the run")
	}
	if f.calls != 2 {
		t.Errorf("calls = %d, want 2", f.calls)
	}
}

type laterNotFound struct{ calls int }

func (f *laterNotFound) ProductDiscussionReconcile(_ context.Context, _ []byte) ([]byte, error) {
	f.calls++
	if f.calls == 1 {
		return json.Marshal(response{More: true, NextCursor: "c1"})
	}
	return nil, &apierror.Error{StatusCode: 404}
}

func TestNotFoundAttrs_HostAndPathOnly(t *testing.T) {
	got := strings.Join(func() []string {
		var out []string
		for _, a := range notFoundAttrs(testBaseURL, reconcilePath) {
			out = append(out, a.(string))
		}
		return out
	}(), " ")
	if got != "path /entity/product-work-items/reconcile host gateway.example:8443" {
		t.Errorf("attrs = %q", got)
	}
}

// A schedule whose firings are no further apart than one call plus the margin
// fails every run at its first call, so it is refused; the default is accepted.
func TestCheckSchedule(t *testing.T) {
	now := time.Date(2026, 11, 12, 10, 7, 0, 0, time.UTC)
	for _, ok := range []string{DefaultSchedule, "*/30 * * * *", "*/4 * * * *", "0 3 * * *"} {
		if err := CheckSchedule(ok, 2*time.Minute, now); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"* * * * *", "*/2 * * * *", "*/3 * * * *", "0,2 * * * *", "not a cron"} {
		if err := CheckSchedule(bad, 2*time.Minute, now); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
