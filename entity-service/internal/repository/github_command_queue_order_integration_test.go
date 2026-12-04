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
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// claimIDs claims everything due and returns the ids of this test's commands among them.
func (e gcEnv) claimed(t *testing.T, mine ...string) map[string]bool {
	t.Helper()
	got, err := e.repo.ClaimDue(e.ctx, 10000)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, c := range got {
		for _, id := range mine {
			if c.ID == id {
				out[id] = true
			}
		}
	}
	return out
}

func (e gcEnv) comment(t *testing.T, wi, text string) repository.GitHubCommand {
	t.Helper()
	res, err := e.repo.InsertPortalComment(e.ctx, repository.PortalCommentInput{WorkItemID: wi, Text: text, GitHubBody: "B " + text, RequestedBy: "u@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	return res.Command
}

func (e gcEnv) closeCmd(t *testing.T, wi string) repository.GitHubCommand {
	t.Helper()
	c, _, err := e.repo.InsertCommand(e.ctx, repository.NewGitHubCommand{WorkItemID: wi, Kind: repository.CommandSetState, Payload: gcPayload(repository.CommandSetState), RequestedBy: "a"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A command is claimable only when no older command of its discussion is PENDING: an older
// comment in backoff (or holding a lease) holds the later close back; once it is DELIVERED,
// FAILED or CANCELLED the close goes. Other discussions are unaffected.
func TestGitHubCommandRepo_ClaimDueKeepsADiscussionInOrder(t *testing.T) {
	e := gcSetup(t)
	wi, other := e.productDiscussion(t), e.productDiscussion(t)
	a := e.comment(t, wi, "a")
	b := e.closeCmd(t, wi)
	o := e.closeCmd(t, other)
	// A is in backoff.
	e.exec(t, `UPDATE github_command SET attempts = 1, window_started_on = NOW(), next_attempt_on = NOW() + INTERVAL '10 minutes' WHERE id = $1::uuid`, a.ID)

	got := e.claimed(t, a.ID, b.ID, o.ID)
	if got[a.ID] || got[b.ID] || !got[o.ID] {
		t.Fatalf("claimed a=%v b=%v other=%v, want only the other discussion's", got[a.ID], got[b.ID], got[o.ID])
	}

	for _, status := range []string{"FAILED", "CANCELLED", "DELIVERED"} {
		e.exec(t, `UPDATE github_command SET status = 'PENDING', next_attempt_on = NOW() - INTERVAL '1 second' WHERE id = $1::uuid`, b.ID)
		e.exec(t, `UPDATE github_command SET status = 'PENDING', attempts = 1, window_started_on = NOW(), next_attempt_on = NOW() + INTERVAL '10 minutes' WHERE id = $1::uuid`, a.ID)
		if got := e.claimed(t, b.ID); got[b.ID] {
			t.Fatalf("B claimed while A is PENDING")
		}
		e.exec(t, `UPDATE github_command SET status = $2 WHERE id = $1::uuid`, a.ID, status)
		if got := e.claimed(t, b.ID); !got[b.ID] {
			t.Fatalf("B not claimed with A %s", status)
		}
	}

	// An older command holding a lease blocks the younger as well.
	e.exec(t, `UPDATE github_command SET status = 'PENDING', next_attempt_on = NOW() + INTERVAL '5 minutes', leased_until = NOW() + INTERVAL '5 minutes' WHERE id = $1::uuid`, a.ID)
	e.exec(t, `UPDATE github_command SET status = 'PENDING', next_attempt_on = NOW() - INTERVAL '1 second' WHERE id = $1::uuid`, b.ID)
	if got := e.claimed(t, b.ID); got[b.ID] {
		t.Error("B claimed while A holds a lease")
	}
}

// A never-attempted command blocks the younger ones only while it is due (next in line). One
// parked in the future (a re-open's reason comment waiting for its re-open is rescheduled with
// attempts = 0) lets them go once its window is older than the ordering grace (the second
// condition of claimableSQL is unchanged); once it is due it blocks them again.
func TestGitHubCommandRepo_ParkedNeverAttemptedCommandDoesNotBlockYoungerOnes(t *testing.T) {
	e := gcSetup(t)
	wi := e.productDiscussion(t)
	a := e.comment(t, wi, "parked")
	b := e.closeCmd(t, wi)
	// A: never attempted, parked 2 hours ahead.
	e.exec(t, `UPDATE github_command SET attempts = 0, window_started_on = NOW() - INTERVAL '16 minutes', next_attempt_on = NOW() + INTERVAL '2 hours' WHERE id = $1::uuid`, a.ID)
	if got := e.claimed(t, a.ID, b.ID); got[a.ID] || !got[b.ID] {
		t.Fatalf("parked: claimed a=%v b=%v, want only b", got[a.ID], got[b.ID])
	}
	// A due and never attempted is next in line: B waits.
	e.exec(t, `UPDATE github_command SET status = 'PENDING', leased_until = NULL, attempts = 0, next_attempt_on = NOW() - INTERVAL '1 second' WHERE id = $1::uuid`, b.ID)
	e.exec(t, `UPDATE github_command SET next_attempt_on = NOW() + INTERVAL '10 minutes' WHERE id = $1::uuid`, a.ID)
	e.exec(t, `UPDATE github_command SET next_attempt_on = NOW() - INTERVAL '1 second' WHERE id = $1::uuid`, a.ID)
	got := e.claimed(t, a.ID, b.ID)
	if !got[a.ID] || got[b.ID] {
		t.Fatalf("due: claimed a=%v b=%v, want only a", got[a.ID], got[b.ID])
	}
}

// A re-open delivers its state command before its reason comment: the real claim, begin
// and delivery path, one command at a time. The state command is claimed alone; the comment
// stays out of reach while it is pending, then leased (and later in flight), and only
// after the state command is DELIVERED does the comment get claimed.
func TestGitHubCommandRepo_ReopenDeliversStateBeforeItsComment(t *testing.T) {
	e := gcSetup(t)
	wi := e.productDiscussion(t)
	state, _, err := e.repo.InsertReopen(e.ctx, repository.ReopenInput{
		WorkItemID: wi, Text: "why", GitHubBody: "B why", StatePayload: json.RawMessage(`{"state":"open","stateReason":"reopened"}`),
		StateExpected: json.RawMessage(`{"githubState":"CLOSED","boardStatusRaw":null}`), RequestedBy: "a@example.test",
	})
	if err != nil {
		t.Fatal(err)
	}
	var commentID, after string
	if err := e.db.QueryRow(e.ctx, `SELECT id::text, payload->>'after' FROM github_command WHERE work_item_id = $1::uuid AND kind = 'ADD_COMMENT'`, wi).Scan(&commentID, &after); err != nil {
		t.Fatal(err)
	}
	if after != state.ID {
		t.Fatalf("the comment depends on %q, want the re-open %q", after, state.ID)
	}
	var claimedState *repository.GitHubCommand
	got, err := e.repo.ClaimDue(e.ctx, 10000)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range got {
		if c.ID == commentID {
			t.Fatal("the comment was claimed with the state command")
		}
		if c.ID == state.ID {
			claimedState = &got[i]
		}
	}
	if claimedState == nil {
		t.Fatal("the state command was not claimed first")
	}
	// Until the state command is resolved the comment waits, leased or not.
	if got := e.claimed(t, commentID); got[commentID] {
		t.Fatal("the comment was claimed while the state command is leased")
	}
	// The worker begins its attempt with the lease it was given: that must succeed, and keeps
	// the lease running.
	ok, err := e.repo.BeginAttempt(e.ctx, state.ID, 1, claimedState.NextAttemptOn)
	if err != nil || !ok {
		t.Fatalf("BeginAttempt with the claimed lease: ok=%v err=%v", ok, err)
	}
	if n := e.scalar(t, `SELECT count(*)::text FROM github_command WHERE id = $1::uuid AND leased_until > NOW() + INTERVAL '4 minutes'`, state.ID); n != "1" {
		t.Error("BeginAttempt did not renew the lease")
	}
	if got := e.claimed(t, commentID); got[commentID] {
		t.Fatal("the comment was claimed while the state command is in flight")
	}
	if err := e.repo.MarkDelivered(e.ctx, state.ID, 1, nil); err != nil {
		t.Fatal(err)
	}
	if n := e.scalar(t, `SELECT count(*)::text FROM github_command WHERE id = $1::uuid AND leased_until IS NULL AND status = 'DELIVERED'`, state.ID); n != "1" {
		t.Error("the delivered command kept its lease")
	}
	if got := e.claimed(t, commentID); !got[commentID] {
		t.Fatal("the comment was not claimed after the state command was delivered")
	}
}

// What a move, close or re-open expects is stored as given; none is SQL NULL.
func TestGitHubCommandRepo_ExpectedIsStoredAndNullWhenAbsent(t *testing.T) {
	e := gcSetup(t)
	wi := e.productDiscussion(t)
	with, _, err := e.repo.InsertCommand(e.ctx, repository.NewGitHubCommand{WorkItemID: wi, Kind: repository.CommandSetBoardStatus, Payload: gcPayload(repository.CommandSetBoardStatus),
		RequestedBy: "a", Expected: json.RawMessage(`{"githubState":"OPEN","boardStatusRaw":"WOC"}`)})
	if err != nil {
		t.Fatal(err)
	}
	without := e.comment(t, wi, "x")
	if with.Expected == nil || without.Expected != nil {
		t.Errorf("returned expected: with = %s, without = %s", with.Expected, without.Expected)
	}
	got, err := e.repo.Get(e.ctx, with.ID)
	var exp struct{ GitHubState, BoardStatusRaw string }
	if err != nil || got == nil || json.Unmarshal(got.Expected, &exp) != nil || exp.GitHubState != "OPEN" || exp.BoardStatusRaw != "WOC" {
		t.Fatalf("Get = %+v (%v)", got, err)
	}
	if n := e.scalar(t, `SELECT count(*)::text FROM github_command WHERE id = $1::uuid AND expected IS NULL`, without.ID); n != "1" {
		t.Error("an absent expectation is not SQL NULL")
	}
	if g, _ := e.repo.Get(e.ctx, without.ID); g == nil || g.Expected != nil {
		t.Errorf("Get without = %+v", g)
	}
}

// A comment id already recorded on another command is a unique violation: delivery reports
// ErrGitHubCommentRecorded and writes nothing; the echo adoption treats it as "not an
// adoptable echo", leaves the command alone and keeps the caller's transaction usable.
func TestGitHubCommandRepo_CommentIDRecordedOnAnotherCommand(t *testing.T) {
	e := gcSetup(t)
	wi, wi2 := e.linkedDiscussion(t), e.linkedDiscussion(t)
	const ghID = 5150123
	owner := e.comment(t, wi2, "owner")
	if ok, err := e.repo.MarkCommentDelivered(e.ctx, owner.ID, 1, ghID); err != nil || !ok {
		t.Fatalf("first delivery: %v %v", ok, err)
	}

	// Delivery.
	c := e.comment(t, wi, "dup")
	e.exec(t, `UPDATE github_issue_link SET content_changed_on = NULL WHERE work_item_id = $1::uuid`, wi)
	ok, err := e.repo.MarkCommentDelivered(e.ctx, c.ID, 1, ghID)
	if !errors.Is(err, repository.ErrGitHubCommentRecorded) || ok {
		t.Fatalf("delivery with a taken id: ok=%v err=%v", ok, err)
	}
	if o := e.scalar(t, `SELECT status || '/' || attempts::text || '/' || COALESCE(github_comment_id::text, '-') FROM github_command WHERE id = $1::uuid`, c.ID); o != "PENDING/0/-" {
		t.Errorf("command after the violation = %s", o)
	}
	if n := e.scalar(t, `SELECT count(*)::text FROM github_issue_link WHERE work_item_id = $1::uuid AND content_changed_on IS NOT NULL`, wi); n != "0" {
		t.Error("a refused delivery stamped content_changed_on")
	}
	// The worker then fails it permanently.
	if err := e.repo.MarkFailed(e.ctx, c.ID, 1, "the GitHub comment was already recorded for another portal comment", nil); err != nil {
		t.Fatal(err)
	}

	// Adoption: a pending command whose body matches the echo, but the id is taken.
	d := e.comment(t, wi, "echo")
	var adopted, afterOK bool
	err = e.db.InTx(e.ctx, func(tx pgx.Tx) error {
		var err error
		adopted, err = repository.AdoptPendingPortalCommand(e.ctx, tx, wi, "B echo", ghID)
		if err != nil {
			return err
		}
		// The transaction survived the violation.
		var one int
		if err := tx.QueryRow(e.ctx, `SELECT 1`).Scan(&one); err != nil {
			return err
		}
		afterOK = one == 1
		return nil
	})
	if err != nil || adopted || !afterOK {
		t.Fatalf("adoption with a taken id: adopted=%v afterOK=%v err=%v", adopted, afterOK, err)
	}
	if o := e.scalar(t, `SELECT status FROM github_command WHERE id = $1::uuid`, d.ID); o != "PENDING" {
		t.Errorf("the command changed state: %s", o)
	}
	// ... and the command is still delivered normally (its own post, another id).
	if ok, err := e.repo.MarkCommentDelivered(e.ctx, d.ID, 1, ghID+1); err != nil || !ok {
		t.Errorf("normal delivery after: %v %v", ok, err)
	}
}

// MarkDelivered that changes no row logs a WARN with the command id (an ADD_COMMENT has no
// comment id here, so it is not completed).
func TestGitHubCommandRepo_MarkDeliveredWarnsWhenNothingChanged(t *testing.T) {
	e := gcSetup(t)
	wi := e.linkedDiscussion(t)
	c := e.comment(t, wi, "w")
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{&mu, &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	if err := e.repo.MarkDelivered(e.ctx, c.ID, 1, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, c.ID) {
		t.Errorf("log = %q, want a WARN naming the command", out)
	}
	if strings.Contains(out, "B w") {
		t.Errorf("the log carries the comment text: %q", out)
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}
