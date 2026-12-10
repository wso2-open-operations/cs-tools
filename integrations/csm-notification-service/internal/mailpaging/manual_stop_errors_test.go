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

package mailpaging

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// errStore wraps fakeStore with injectable failures on the stop paths.
type errStore struct {
	*fakeStore
	markErr    error
	pendingErr error
	stoppedErr error
	startErr   error
}

func (s *errStore) StartOf(ctx context.Context, id string) (time.Time, bool, error) {
	if s.startErr != nil {
		return time.Time{}, false, s.startErr
	}
	return s.fakeStore.StartOf(ctx, id)
}

func (s *errStore) MarkRuleStopped(ctx context.Context, rule string, at time.Time) error {
	if s.markErr != nil {
		return s.markErr
	}
	return s.fakeStore.MarkRuleStopped(ctx, rule, at)
}

func (s *errStore) Pending(ctx context.Context) ([]string, error) {
	if s.pendingErr != nil {
		return nil, s.pendingErr
	}
	return s.fakeStore.Pending(ctx)
}

func (s *errStore) RuleStoppedAt(ctx context.Context, rule string) (time.Time, bool, error) {
	if s.stoppedErr != nil {
		return time.Time{}, false, s.stoppedErr
	}
	return s.fakeStore.RuleStoppedAt(ctx, rule)
}

// newErrEngine is newTestEngine with the store wrapped for error injection.
func newErrEngine(t *testing.T) (*Engine, *errStore, *fakeCaller, *time.Time) {
	t.Helper()
	e, st, cl, now := newTestEngine(t, true)
	es := &errStore{fakeStore: st}
	e.store = es
	return e, es, cl, now
}

// stepMember is a stored step of alert id, its ladder's start recorded in st.
func stepMember(t *testing.T, st *fakeStore, id, rule string, level int, started time.Time) string {
	t.Helper()
	if _, err := st.FirstStart(context.Background(), id, started); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(step{AlertID: id, Rule: rule, Subject: "x", Level: level})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Scenario: the stop mark cannot be written. The error is returned (so the
// stop event is retried) and nothing is removed.
func TestManualStop_MarkRuleStoppedErrorIsReturned(t *testing.T) {
	e, st, _, now := newErrEngine(t)
	ctx := context.Background()
	if err := e.HandleAlert(ctx, alert); err != nil {
		t.Fatal(err)
	}
	st.markErr = errors.New("redis down")
	removed, err := e.StopRule(ctx, "sre", *now)
	if err == nil || removed != 0 {
		t.Fatalf("StopRule = %d, %v; want 0 and the error", removed, err)
	}
	if !errors.Is(err, st.markErr) {
		t.Fatalf("error %v does not wrap the store error", err)
	}
	if pending, _ := st.fakeStore.Pending(ctx); len(pending) != 1 {
		t.Fatalf("pending = %v, want the level untouched", pending)
	}
}

// Scenario: the pending list cannot be read. The error is returned.
func TestManualStop_PendingErrorIsReturned(t *testing.T) {
	e, st, _, now := newErrEngine(t)
	st.pendingErr = errors.New("redis down")
	removed, err := e.StopRule(context.Background(), "sre", *now)
	if err == nil || removed != 0 || !errors.Is(err, st.pendingErr) {
		t.Fatalf("StopRule = %d, %v; want 0 and the wrapped error", removed, err)
	}
}

// Scenario: an Ack fails part-way. The error is returned, and a retry of the
// same stop removes the levels that are left.
func TestManualStop_AckErrorMidLoopThenRetryRemovesTheRest(t *testing.T) {
	e, st, _, now := newErrEngine(t)
	ctx := context.Background()
	start := now.Add(-time.Minute)
	for _, id := range []string{"a1", "a2", "a3"} {
		if err := st.Schedule(ctx, stepMember(t, st.fakeStore, id, "sre", 1, start), *now); err != nil {
			t.Fatal(err)
		}
	}
	// The first Ack succeeds and the second fails.
	calls := 0
	wrapped := &ackOnce{errStore: st, failOn: 2, calls: &calls}
	e.store = wrapped

	removed, err := e.StopRule(ctx, "sre", *now)
	if err == nil {
		t.Fatal("want the Ack error returned")
	}
	if removed != 1 {
		t.Fatalf("removed before the failure = %d, want 1", removed)
	}
	left, _ := st.fakeStore.Pending(ctx)
	if len(left) != 2 {
		t.Fatalf("pending after the failed stop = %v, want 2 left", left)
	}

	removed, err = e.StopRule(ctx, "sre", *now)
	if err != nil || removed != 2 {
		t.Fatalf("retry = %d, %v; want the remaining 2 removed", removed, err)
	}
	if left, _ := st.fakeStore.Pending(ctx); len(left) != 0 {
		t.Fatalf("pending after the retry = %v", left)
	}
}

// ackOnce fails exactly the failOn-th Ack call.
type ackOnce struct {
	*errStore
	failOn int
	calls  *int
}

func (a *ackOnce) Ack(ctx context.Context, m string) error {
	*a.calls++
	if *a.calls == a.failOn {
		return errors.New("redis down")
	}
	return a.errStore.fakeStore.Ack(ctx, m)
}

// Scenario: a level due after a stop cannot read the stop mark. Current
// behaviour: it fails open (a call too many beats a call missed), so the
// level calls and the next level is scheduled.
func TestManualStop_StopMarkReadErrorKeepsTheLevelCalling(t *testing.T) {
	e, st, cl, _ := newErrEngine(t)
	ctx := context.Background()
	if err := e.HandleAlert(ctx, alert); err != nil {
		t.Fatal(err)
	}
	pending, _ := st.fakeStore.Pending(ctx)
	st.stoppedErr = errors.New("redis down")
	if !e.run(ctx, pending[0]) {
		t.Fatal("the level must count as finished")
	}
	if len(cl.calls) != 1 || cl.calls[0] != "+15550000001" {
		t.Fatalf("calls = %v, want R1 placed despite the read error", cl.calls)
	}
	if left, _ := st.fakeStore.Pending(ctx); len(left) != 2 {
		t.Fatalf("pending = %v, want the next level scheduled", left)
	}
}

// Scenario: a rule name with leading or trailing spaces still matches: the
// stop mark is stored under the trimmed name and the pending levels go.
func TestManualStop_RuleNameWithSpacesStillMatches(t *testing.T) {
	e, st, _, now := newTestEngine(t, true)
	ctx := context.Background()
	if err := e.HandleAlert(ctx, alert); err != nil {
		t.Fatal(err)
	}
	removed, err := e.StopRule(ctx, "  SRE \t", *now)
	if err != nil || removed != 1 {
		t.Fatalf("StopRule = %d, %v; want the level removed", removed, err)
	}
	if _, ok := st.stopped["sre"]; !ok {
		t.Fatalf("stop marks = %v, want one under the trimmed name", st.stopped)
	}
	for k := range st.stopped {
		if strings.TrimSpace(k) != k {
			t.Fatalf("stop mark key %q keeps its spaces", k)
		}
	}
}

// Scenario: the Redis store returns the Redis error from both stop calls.
func TestRedisStore_StopMarkRedisErrorsAreReturned(t *testing.T) {
	mr := miniredis.RunT(t)
	s := NewRedisStore(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx := context.Background()
	mr.Close()
	if err := s.MarkRuleStopped(ctx, "sre", time.Now()); err == nil {
		t.Fatal("MarkRuleStopped: want the Redis error")
	}
	if _, ok, err := s.RuleStoppedAt(ctx, "sre"); err == nil || ok {
		t.Fatalf("RuleStoppedAt = ok %v, err %v; want the Redis error", ok, err)
	}
}

// Scenario: a ladder's start cannot be read. A stop returns the error (the
// event is retried and nothing is removed); a level due after a stop carries
// on calling (a call too many beats a call missed).
func TestManualStop_StartReadError(t *testing.T) {
	e, st, cl, now := newErrEngine(t)
	ctx := context.Background()
	if err := e.HandleAlert(ctx, alert); err != nil {
		t.Fatal(err)
	}
	pending, _ := st.fakeStore.Pending(ctx)
	st.startErr = errors.New("redis down")
	if removed, err := e.StopRule(ctx, "sre", *now); err == nil || removed != 0 {
		t.Fatalf("StopRule = %d, %v; want the read error and nothing removed", removed, err)
	}
	if left, _ := st.fakeStore.Pending(ctx); len(left) != 1 {
		t.Fatalf("pending = %v, want the level kept for the retry", left)
	}
	if !e.run(ctx, pending[0]) || len(cl.calls) != 1 {
		t.Fatalf("calls = %v, want R1 placed despite the read error", cl.calls)
	}
}
