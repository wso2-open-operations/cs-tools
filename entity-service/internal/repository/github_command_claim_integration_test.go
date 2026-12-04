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

package repository_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// stuck makes a PENDING command "attempted, its window began window ago, due now": past the
// ordering grace when window > 15 minutes, so it no longer holds younger commands back.
func (e gcEnv) stuck(t *testing.T, id string, window string) {
	t.Helper()
	e.exec(t, `UPDATE github_command SET attempts = 1, delivery_attempted = TRUE, window_started_on = NOW() - $2::interval,
	           next_attempt_on = NOW() - INTERVAL '1 second' WHERE id = $1::uuid`, id, window)
}

// An older command holds the younger ones of its discussion back only while it is fresh:
// never attempted (whatever its age), or its window began less than 15 minutes ago. A stuck
// command keeps its own schedule but frees the discussion.
func TestGitHubCommandRepo_OrderingGraceBoundsTheHeadOfLineBlock(t *testing.T) {
	e := gcSetup(t)
	wi := e.productDiscussion(t)
	a := e.comment(t, wi, "a")
	b := e.closeCmd(t, wi)
	backoff := func(window string, attempts int) {
		e.exec(t, `UPDATE github_command SET status = 'PENDING', attempts = $2, window_started_on = NOW() - $3::interval,
		           next_attempt_on = NOW() + INTERVAL '10 minutes' WHERE id = $1::uuid`, a.ID, attempts, window)
		e.exec(t, `UPDATE github_command SET status = 'PENDING', leased_until = NULL, next_attempt_on = NOW() - INTERVAL '1 second' WHERE id = $1::uuid`, b.ID)
	}
	backoff("5 minutes", 1)
	if got := e.claimed(t, b.ID); got[b.ID] {
		t.Error("attempted, window 5 minutes old: the younger command was claimed")
	}
	backoff("16 minutes", 1)
	if got := e.claimed(t, b.ID); !got[b.ID] {
		t.Error("attempted, window 16 minutes old: the younger command still waits")
	}
	backoff("30 hours", 0)
	e.exec(t, `UPDATE github_command SET next_attempt_on = NOW() - INTERVAL '1 second' WHERE id = $1::uuid`, a.ID)
	if got := e.claimed(t, b.ID); got[b.ID] {
		t.Error("never attempted and due (however old): it is next in line and must block")
	}
	e.exec(t, `UPDATE github_command SET leased_until = NULL WHERE id = $1::uuid`, a.ID) // the claim above leased it
	backoff("30 hours", 0)                                                               // never attempted but parked in the future: the younger command goes
	if got := e.claimed(t, b.ID); !got[b.ID] {
		t.Error("never attempted and parked: it must not block the younger command")
	}
}

// Claiming a never-attempted command starts its 24 h window; a command already attempted
// keeps its window.
func TestGitHubCommandRepo_ClaimStartsTheWindowOfAFirstAttempt(t *testing.T) {
	e := gcSetup(t)
	fresh := e.comment(t, e.productDiscussion(t), "fresh")
	old := e.comment(t, e.productDiscussion(t), "old")
	e.exec(t, `UPDATE github_command SET window_started_on = NOW() - INTERVAL '30 hours' WHERE id = $1::uuid`, fresh.ID)
	e.exec(t, `UPDATE github_command SET window_started_on = NOW() - INTERVAL '30 hours', attempts = 2 WHERE id = $1::uuid`, old.ID)
	got, err := e.repo.ClaimDue(e.ctx, 10000)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, c := range got {
		switch c.ID {
		case fresh.ID:
			seen++
			if time.Since(c.WindowStartedOn) > time.Minute {
				t.Errorf("first claim: window started %v ago in the claimed row", time.Since(c.WindowStartedOn))
			}
		case old.ID:
			seen++
			if time.Since(c.WindowStartedOn) < 29*time.Hour {
				t.Errorf("a command already attempted had its window reset: %v ago", time.Since(c.WindowStartedOn))
			}
		}
	}
	if seen != 2 {
		t.Fatalf("claimed %d of the 2 commands", seen)
	}
	if n := e.scalar(t, `SELECT count(*)::text FROM github_command WHERE id = $1::uuid AND window_started_on > NOW() - INTERVAL '1 minute' AND leased_until > NOW() + INTERVAL '4 minutes'`, fresh.ID); n != "1" {
		t.Error("the stored row has no fresh window and lease")
	}
}

// Two workers claiming at once never lease two commands of one discussion. Both commands
// are due and the older is past the ordering grace, so ordering alone would let either go.
func TestGitHubCommandRepo_ConcurrentClaimsLeaseOneCommandPerDiscussion(t *testing.T) {
	e := gcSetup(t)
	for i := range 40 {
		wi := e.productDiscussion(t)
		a := e.comment(t, wi, "a")
		b := e.closeCmd(t, wi)
		e.stuck(t, a.ID, "16 minutes")
		start := make(chan struct{})
		var wg sync.WaitGroup
		var mu sync.Mutex
		taken := map[string]int{}
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				got, err := e.repo.ClaimDue(e.ctx, 10000)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				for _, c := range got {
					if c.ID == a.ID || c.ID == b.ID {
						taken[c.ID]++
					}
				}
			}()
		}
		close(start)
		wg.Wait()
		if taken[a.ID]+taken[b.ID] != 1 {
			t.Fatalf("iteration %d: older claimed %d times, younger %d times; want exactly one claim of one of them", i, taken[a.ID], taken[b.ID])
		}
		if n := e.scalar(t, `SELECT count(*)::text FROM github_command WHERE work_item_id = $1::uuid AND leased_until > NOW()`, wi); n != "1" {
			t.Fatalf("iteration %d: %s commands of the discussion are leased", i, n)
		}
	}
}

// Deterministic version of the race: while another claim holds the discussion's advisory
// lock, ClaimDue leaves the discussion alone for the tick; once released it claims.
func TestGitHubCommandRepo_ClaimSkipsADiscussionWhoseLockIsHeld(t *testing.T) {
	e := gcSetup(t)
	wi := e.productDiscussion(t)
	other := e.productDiscussion(t)
	a := e.comment(t, wi, "a")
	o := e.comment(t, other, "o")
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- e.db.InTx(e.ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(e.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('github-command:' || $1::text, 0))`, wi); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	got := e.claimed(t, a.ID, o.ID)
	if got[a.ID] || !got[o.ID] {
		t.Errorf("with the lock held: discussion claimed=%v, the other discussion claimed=%v; want false and true", got[a.ID], got[o.ID])
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := e.claimed(t, a.ID); !got[a.ID] {
		t.Error("the discussion was not claimed after the lock was released")
	}
}

// A manual Retry gives an old command back to PENDING while a younger one of the same
// discussion is mid-delivery: the retried one is not claimed until the younger completes.
func TestGitHubCommandRepo_RetriedOlderCommandWaitsForTheLeasedYounger(t *testing.T) {
	e := gcSetup(t)
	wi := e.productDiscussion(t)
	older, _, err := e.repo.InsertCommand(e.ctx, repository.NewGitHubCommand{WorkItemID: wi, Kind: repository.CommandSetBoardStatus, Payload: gcPayload(repository.CommandSetBoardStatus), RequestedBy: "a"})
	if err != nil {
		t.Fatal(err)
	}
	younger := e.closeCmd(t, wi)
	if err := e.repo.MarkFailed(e.ctx, older.ID, 1, "boom", nil); err != nil {
		t.Fatal(err)
	}
	if got := e.claimed(t, younger.ID); !got[younger.ID] { // the younger is leased now
		t.Fatal("the younger command was not claimed")
	}
	if _, err := e.repo.Retry(e.ctx, wi, older.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.claimed(t, older.ID); got[older.ID] {
		t.Fatal("the retried command was claimed while the younger is mid-delivery")
	}
	if err := e.repo.MarkDelivered(e.ctx, younger.ID, 1, nil); err != nil {
		t.Fatal(err)
	}
	if got := e.claimed(t, older.ID); !got[older.ID] {
		t.Fatal("the retried command was not claimed after the younger completed")
	}
}

// A lease that ran out does not block: the worker that held it is gone.
func TestGitHubCommandRepo_ExpiredLeaseDoesNotBlock(t *testing.T) {
	e := gcSetup(t)
	wi := e.productDiscussion(t)
	a := e.comment(t, wi, "a")
	b := e.closeCmd(t, wi)
	e.stuck(t, a.ID, "16 minutes")
	e.exec(t, `UPDATE github_command SET next_attempt_on = NOW() + INTERVAL '10 minutes', leased_until = NOW() + INTERVAL '5 minutes' WHERE id = $1::uuid`, a.ID)
	if got := e.claimed(t, b.ID); got[b.ID] {
		t.Fatal("a live lease did not block")
	}
	e.exec(t, `UPDATE github_command SET leased_until = NOW() - INTERVAL '1 minute' WHERE id = $1::uuid`, a.ID)
	if got := e.claimed(t, b.ID); !got[b.ID] {
		t.Fatal("an expired lease blocked the discussion")
	}
}

// Every completion or reschedule releases the lease, and one that changes no row logs a WARN
// with the command id.
func TestGitHubCommandRepo_OutcomesReleaseTheLease(t *testing.T) {
	e := gcSetup(t)
	wi := e.linkedDiscussion(t)
	leased := func(c repository.GitHubCommand) {
		t.Helper()
		e.exec(t, `UPDATE github_command SET status = 'PENDING', leased_until = NOW() + INTERVAL '5 minutes' WHERE id = $1::uuid`, c.ID)
	}
	isFree := func(c repository.GitHubCommand, what string) {
		t.Helper()
		if n := e.scalar(t, `SELECT count(*)::text FROM github_command WHERE id = $1::uuid AND leased_until IS NULL`, c.ID); n != "1" {
			t.Errorf("%s left the lease", what)
		}
	}
	c := e.comment(t, wi, "1")
	leased(c)
	if err := e.repo.Reschedule(e.ctx, c.ID, 1, time.Now().Add(time.Minute), "later", nil); err != nil {
		t.Fatal(err)
	}
	isFree(c, "Reschedule")
	leased(c)
	if err := e.repo.MarkFailed(e.ctx, c.ID, 1, "x", nil); err != nil {
		t.Fatal(err)
	}
	isFree(c, "MarkFailed")
	c = e.comment(t, wi, "2")
	leased(c)
	if err := e.repo.MarkCancelled(e.ctx, c.ID, "x"); err != nil {
		t.Fatal(err)
	}
	isFree(c, "MarkCancelled")
	c = e.comment(t, wi, "3")
	leased(c)
	if ok, err := e.repo.MarkCommentDelivered(e.ctx, c.ID, 1, time.Now().UnixNano()%1_000_000_000_000+7); err != nil || !ok {
		t.Fatal(ok, err)
	}
	isFree(c, "MarkCommentDelivered")
	c = e.closeCmd(t, wi)
	leased(c)
	if err := e.repo.MarkDelivered(e.ctx, c.ID, 1, nil); err != nil {
		t.Fatal(err)
	}
	isFree(c, "MarkDelivered")
	c = e.comment(t, wi, "adopt me")
	leased(c)
	err := e.db.InTx(e.ctx, func(tx pgx.Tx) error {
		ok, err := repository.AdoptPendingPortalCommand(e.ctx, tx, wi, "B adopt me", time.Now().UnixNano()%1_000_000_000_000+9)
		if err == nil && !ok {
			t.Error("not adopted")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	isFree(c, "adoption")

	// No row changed: a WARN naming the command, for each of the marks.
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{&mu, &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	for name, call := range map[string]func() error{
		"failed":      func() error { return e.repo.MarkFailed(e.ctx, c.ID, 1, "x", nil) },
		"cancelled":   func() error { return e.repo.MarkCancelled(e.ctx, c.ID, "x") },
		"rescheduled": func() error { return e.repo.Reschedule(e.ctx, c.ID, 1, time.Now(), "x", nil) },
	} {
		buf.Reset()
		if err := call(); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		out := buf.String()
		mu.Unlock()
		if !strings.Contains(out, "level=WARN") || !strings.Contains(out, c.ID) || !strings.Contains(out, name) {
			t.Errorf("%s: log = %q, want a WARN naming the command", name, out)
		}
	}
}

// Echo adoption prefers a PENDING command: C1 (FAILED, never posted) and C2 (PENDING, posted
// Y) carry the same text; the echo of Y adopts C2 and leaves C1 alone, and the worker's late
// delivery of C2 records nothing, without an error. With no PENDING match a FAILED one is
// still adopted.
func TestGitHubCommandRepo_EchoAdoptionPrefersAPendingCommand(t *testing.T) {
	e := gcSetup(t)
	wi := e.linkedDiscussion(t)
	c1 := e.comment(t, wi, "same")
	c2 := e.comment(t, wi, "same")
	if err := e.repo.MarkFailed(e.ctx, c1.ID, 3, "boom", nil); err != nil {
		t.Fatal(err)
	}
	ghID := time.Now().UnixNano()%1_000_000_000_000 + 11
	adopt := func(id int64) bool {
		var ok bool
		err := e.db.InTx(e.ctx, func(tx pgx.Tx) error {
			var err error
			ok, err = repository.AdoptPendingPortalCommand(e.ctx, tx, wi, "B same", id)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !adopt(ghID) {
		t.Fatal("echo not adopted")
	}
	st := func(id string) string {
		return e.scalar(t, `SELECT status || '/' || COALESCE(github_comment_id::text, '-') FROM github_command WHERE id = $1::uuid`, id)
	}
	if got := st(c2.ID); got != "DELIVERED/"+itoa(ghID) {
		t.Errorf("C2 = %s, want DELIVERED with the echo's id", got)
	}
	if got := st(c1.ID); got != "FAILED/-" {
		t.Errorf("C1 = %s, want untouched", got)
	}
	// The worker finishes C2 with the id it got from posting: already recorded, no error.
	if ok, err := e.repo.MarkCommentDelivered(e.ctx, c2.ID, 1, ghID); err != nil || ok {
		t.Errorf("late delivery of the adopted command: ok=%v err=%v, want nothing written and no error", ok, err)
	}
	// No PENDING command left: the FAILED one is adopted by the next echo.
	if !adopt(ghID + 1) {
		t.Fatal("the FAILED command was not adopted when no PENDING one matches")
	}
	if got := st(c1.ID); got != "DELIVERED/"+itoa(ghID+1) {
		t.Errorf("C1 = %s", got)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// A re-open's comment names the re-open in its payload (kept when body and text are removed
// by the delivery); retrying the FAILED re-open queues a CANCELLED comment of it again, in the
// same transaction and with a fresh window, and no other cancelled comment.
func TestGitHubCommandRepo_RetryRevivesTheCancelledCommentOfAReopen(t *testing.T) {
	e := gcSetup(t)
	wi := e.productDiscussion(t)
	state, _, err := e.repo.InsertReopen(e.ctx, repository.ReopenInput{
		WorkItemID: wi, Text: "why", GitHubBody: "B why", StatePayload: json.RawMessage(`{"state":"open","stateReason":"reopened"}`),
		StateExpected: json.RawMessage(`{"githubState":"CLOSED","boardStatusRaw":null}`), RequestedBy: "a@example.test",
	})
	if err != nil {
		t.Fatal(err)
	}
	var commentID string
	if err := e.db.QueryRow(e.ctx, `SELECT id::text FROM github_command WHERE work_item_id = $1::uuid AND kind = 'ADD_COMMENT'`, wi).Scan(&commentID); err != nil {
		t.Fatal(err)
	}
	unrelated := e.comment(t, wi, "unrelated")
	if err := e.repo.MarkFailed(e.ctx, state.ID, 1, "boom", nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{commentID, unrelated.ID} {
		if err := e.repo.MarkCancelled(e.ctx, id, "no re-open"); err != nil {
			t.Fatal(err)
		}
	}
	e.exec(t, `UPDATE github_command SET attempts = 0, window_started_on = NOW() - INTERVAL '3 days' WHERE id = $1::uuid`, commentID)
	if _, err := e.repo.Retry(e.ctx, wi, state.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(t, `SELECT status || '/' || attempts::text || '/' || (window_started_on > NOW() - INTERVAL '1 minute')::text || '/' || COALESCE(last_error, '-') FROM github_command WHERE id = $1::uuid`, commentID); got != "PENDING/0/true/-" {
		t.Errorf("revived comment = %s", got)
	}
	if got := e.scalar(t, `SELECT status FROM github_command WHERE id = $1::uuid`, unrelated.ID); got != "CANCELLED" {
		t.Errorf("an unrelated cancelled comment is %s, want it left alone", got)
	}
	// The dependency record outlives the delivery.
	if ok, err := e.repo.MarkCommentDelivered(e.ctx, commentID, 1, time.Now().UnixNano()%1_000_000_000_000+13); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := e.scalar(t, `SELECT (payload ? 'after')::text || (payload ? 'body')::text FROM github_command WHERE id = $1::uuid`, commentID); got != "truefalse" {
		t.Errorf("payload after the delivery: after+body = %s, want truefalse", got)
	}
}
