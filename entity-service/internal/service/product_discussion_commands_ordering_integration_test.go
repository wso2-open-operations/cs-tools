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
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// Worker behaviour over the real repository: the give-up window, the re-open's reason
// comment, the live-read failures. Skipped without ENTITY_TEST_DATABASE_URL.

const pwcCommentOK = `{"id":901,"nodeId":"IC","body":"x","createdAt":"2026-11-19T10:00:00Z","updatedAt":"2026-11-19T10:00:00Z"}`

// A command that waited hours behind another is not old: its 24 h window starts when it is
// first claimed, so its first transient error is a reschedule, not a give-up.
func TestProductDiscussionCommands_WindowStartsAtTheFirstClaim(t *testing.T) {
	e := pwcSetup(t)
	res := e.comment("waited")
	e.exec(`UPDATE github_command SET window_started_on = NOW() - interval '30 hours' WHERE id = $1::uuid`, res.Command.ID)
	e.eng.on("POST", pwcComments, answer(503, ""))
	e.run()
	if r := e.row(res.Command.ID); r.status != "PENDING" || r.attempts != 1 || r.lastError == "" || r.lastError == "gave up after 24 h" {
		t.Fatalf("first transient error after 30 h in the queue: %+v", r)
	}
	if n := e.count(`SELECT count(*) FROM github_command WHERE id = $1::uuid AND window_started_on > NOW() - interval '1 minute' AND leased_until IS NULL`, res.Command.ID); n != 1 {
		t.Error("the window did not start at the claim, or the reschedule kept the lease")
	}
}

func (e *pwcEnv) reopen(key string) (state repository.GitHubCommand, commentID string) {
	e.t.Helper()
	st, _, err := e.repo.InsertReopen(e.ctx, repository.ReopenInput{
		WorkItemID: e.wi1, Text: "why", GitHubBody: "**A** (CS) wrote:\n\nwhy", StatePayload: json.RawMessage(`{"state":"open","stateReason":"reopened"}`),
		StateExpected: json.RawMessage(`{"githubState":"CLOSED","boardStatusRaw":null}`), IdempotencyKey: key, RequestedBy: "a@wso2.com",
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.pool.QueryRow(e.ctx, `SELECT id::text FROM github_command WHERE work_item_id = $1::uuid AND kind = 'ADD_COMMENT' AND payload->>'after' = $2`, e.wi1, st.ID).Scan(&commentID); err != nil {
		e.t.Fatal(err)
	}
	return st, commentID
}

// callIndex is the position of the first call of method and path (-1 when none).
func (e *pwcEnv) callIndex(method, path string) int {
	e.eng.mu.Lock()
	defer e.eng.mu.Unlock()
	for i, c := range e.eng.calls {
		if c.method == method && c.path == path {
			return i
		}
	}
	return -1
}

// The reason comment of a re-open waits for the re-open. Re-open FAILED: the comment is
// CANCELLED with a fixed reason and nothing is posted. Retry of the re-open revives the
// comment, and the order re-open then comment holds. Re-open DELIVERED: the comment is posted.
func TestProductDiscussionCommands_ReopenCommentFollowsTheReopen(t *testing.T) {
	e := pwcSetup(t)
	e.live("closed", "")
	e.eng.on("PATCH", pwcIssue, answer(502, "", "X-GitHub-Status", "404"))
	e.eng.on("POST", pwcComments, answer(201, pwcCommentOK))
	st, commentID := e.reopen("ro-1")

	e.run() // the re-open: fails for good
	if r := e.row(st.ID); r.status != "FAILED" {
		t.Fatalf("re-open: %+v", r)
	}
	e.run() // the comment: the re-open did not happen
	if r := e.row(commentID); r.status != "CANCELLED" || r.lastError != reasonReopenFailed || r.attempts != 0 {
		t.Fatalf("comment of a failed re-open: %+v", r)
	}
	if e.eng.count("POST", pwcComments) != 0 {
		t.Fatal("the note was posted although the discussion was not re-opened")
	}
	if body, _, hash := e.payloadHas(commentID); !body || !hash {
		t.Error("a cancelled comment lost its text")
	}

	// Retry the re-open: the note is queued again and follows it.
	e.eng.on("PATCH", pwcIssue, answer(200, `{"id":1,"nodeId":"I","number":1,"state":"open","stateReason":"reopened"}`))
	if _, err := e.repo.Retry(e.ctx, e.wi1, st.ID); err != nil {
		t.Fatal(err)
	}
	if r := e.row(commentID); r.status != "PENDING" || r.attempts != 0 {
		t.Fatalf("comment after the retry of its re-open: %+v", r)
	}
	e.run()
	if r := e.row(st.ID); r.status != "DELIVERED" || e.eng.count("POST", pwcComments) != 0 {
		t.Fatalf("retried re-open: %+v posts=%d", r, e.eng.count("POST", pwcComments))
	}
	e.run()
	if r := e.row(commentID); r.status != "DELIVERED" || e.eng.count("POST", pwcComments) != 1 {
		t.Fatalf("comment after the re-open: %+v posts=%d", r, e.eng.count("POST", pwcComments))
	}
	// The re-open reached GitHub (its successful PATCH) before the note was posted. The
	// failed first PATCH was earlier still, so compare the last PATCH with the POST.
	if e.callIndex("POST", pwcComments) < 0 || e.lastCallIndex("PATCH", pwcIssue) > e.callIndex("POST", pwcComments) {
		t.Error("the note was posted before the re-open")
	}
	if got := e.count(`SELECT count(*) FROM github_command WHERE id = $1::uuid AND payload ? 'after'`, commentID); got != 1 {
		t.Error("the delivered comment lost its dependency record")
	}
}

func (e *pwcEnv) lastCallIndex(method, path string) int {
	e.eng.mu.Lock()
	defer e.eng.mu.Unlock()
	idx := -1
	for i, c := range e.eng.calls {
		if c.method == method && c.path == path {
			idx = i
		}
	}
	return idx
}

// A re-open that is still PENDING but no longer holds the discussion (past the grace) makes the
// comment wait: rescheduled 30 s ahead, no attempt counted, nothing posted.
func TestProductDiscussionCommands_ReopenCommentWaitsWhileTheReopenIsPending(t *testing.T) {
	e := pwcSetup(t)
	e.eng.on("POST", pwcComments, answer(201, pwcCommentOK))
	st, commentID := e.reopen("ro-2")
	e.exec(`UPDATE github_command SET attempts = 1, delivery_attempted = TRUE, window_started_on = NOW() - interval '20 minutes',
	        next_attempt_on = NOW() + interval '1 hour' WHERE id = $1::uuid`, st.ID)
	e.run()
	r := e.row(commentID)
	if r.status != "PENDING" || r.attempts != 0 || e.eng.count("POST", pwcComments) != 0 {
		t.Fatalf("comment while its re-open is pending: %+v posts=%d", r, e.eng.count("POST", pwcComments))
	}
	if d := time.Until(r.next); d < 10*time.Second || d > time.Minute {
		t.Errorf("the comment is due in %v, want about 30 s", d)
	}
	if n := e.count(`SELECT count(*) FROM github_command WHERE id = $1::uuid AND leased_until IS NULL`, commentID); n != 1 {
		t.Error("the waiting comment kept its lease")
	}
}

// F7: a live read that says the issue is gone fails the command for good; a failing write with
// the same status (no GitHub header) is still retried.
func TestProductDiscussionCommands_LiveReadIssueNotFoundIsPermanent(t *testing.T) {
	const reason = "The issue no longer exists on GitHub or cannot be read."
	e := pwcSetup(t)
	e.eng.on("GET", pwcDetail, answer(404, "", "X-GitHub-Status", "404"))
	c := e.enqueue(repository.CommandSetState)
	e.run()
	if r := e.row(c.ID); r.status != "FAILED" || r.lastError != reason || r.attempts != 1 || e.eng.count("PATCH", pwcIssue) != 0 {
		t.Fatalf("detail 404: %+v", r)
	}

	for name, status := range map[string]string{"history 404": "404", "history 422": "422"} {
		e := pwcSetup(t)
		e.waitingOnCS()
		e.eng.on("GET", pwcHistory, answer(atoi(status), "", "X-GitHub-Status", status))
		c := e.enqueueExpecting(repository.CommandSetBoardStatus, `{"githubState":"OPEN","boardStatusRaw":"WOC"}`)
		e.run()
		if r := e.row(c.ID); r.status != "FAILED" || r.lastError != reason || r.attempts != 1 || e.eng.total() != 1 {
			t.Fatalf("%s: %+v calls=%d", name, r, e.eng.total())
		}
	}

	// A write's 404 without the GitHub header says nothing about the action: retried.
	e2 := pwcSetup(t)
	e2.live("open", "")
	e2.eng.on("PATCH", pwcIssue, answer(404, ""))
	c2 := e2.enqueue(repository.CommandSetState)
	e2.run()
	if r := e2.row(c2.ID); r.status != "PENDING" || r.attempts != 1 {
		t.Fatalf("write 404 without the header: %+v", r)
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// F6 over the real stack: the live comparison applies only to the board the expectation was
// read on; elsewhere the stored board status decides.
func TestProductDiscussionCommands_BoardMoveStoredGuardWhereThereIsNoLiveComparison(t *testing.T) {
	patch := "/orgs/example-org/projects/1/items/77"
	setup := func(stored string) *pwcEnv {
		e := pwcSetup(t)
		e.exec(`UPDATE github_issue_link SET board_status = $2, board_item_id = '77' WHERE work_item_id = $1::uuid`, e.wi1, stored)
		e.eng.on("GET", pwcFields, answer(200, pwcFieldsAnswer))
		e.eng.on("PATCH", patch, answer(200, `{}`))
		return e
	}
	// No expectation, left WOC: cancelled before any call.
	e := setup("WAITING_ON_PRODUCT_TEAM")
	e.live("open", "In Review")
	c := e.enqueue(repository.CommandSetBoardStatus)
	e.run()
	if r := e.row(c.ID); r.status != "CANCELLED" || r.lastError != reasonLeftWOC || r.attempts != 0 || e.eng.total() != 0 {
		t.Fatalf("no expectation, left WOC: %+v calls=%d", r, e.eng.total())
	}
	// ... unless an earlier attempt moved it (stored status is the move's target).
	e = setup("WAITING_ON_PRODUCT_TEAM")
	e.live("open", "WOW")
	c = e.enqueue(repository.CommandSetBoardStatus)
	e.exec(`UPDATE github_command SET delivery_attempted = TRUE WHERE id = $1::uuid`, c.ID)
	e.run()
	if r := e.row(c.ID); r.status != "DELIVERED" || e.eng.count("PATCH", patch) != 0 {
		t.Fatalf("moved by an earlier attempt: %+v", r)
	}
	// An expectation read on another board: no live comparison, the stored rule moves it.
	e = setup("WAITING_ON_CS")
	e.live("open", "In Review")
	c = e.enqueueExpecting(repository.CommandSetBoardStatus, `{"githubState":"OPEN","boardStatusRaw":"WOC","boardProjectNumber":9}`)
	e.run()
	if r := e.row(c.ID); r.status != "DELIVERED" || e.eng.count("PATCH", patch) != 1 {
		t.Fatalf("expectation on another board: %+v", r)
	}
	// The same board: the live comparison cancels it as superseded.
	e = setup("WAITING_ON_CS")
	e.live("open", "In Review")
	c = e.enqueueExpecting(repository.CommandSetBoardStatus, `{"githubState":"OPEN","boardStatusRaw":"WOC","boardProjectNumber":1}`)
	e.run()
	if r := e.row(c.ID); r.status != "CANCELLED" || !strings.Contains(r.lastError, `"In Review"`) || e.eng.count("PATCH", patch) != 0 {
		t.Fatalf("expectation on the same board: %+v", r)
	}
	// No entry for the board in the live history: the stored rule decides (left WOC).
	e = setup("WAITING_ON_PRODUCT_TEAM")
	e.live("open", "")
	c = e.enqueueExpecting(repository.CommandSetBoardStatus, `{"githubState":"OPEN","boardStatusRaw":"WOC","boardProjectNumber":1}`)
	e.run()
	if r := e.row(c.ID); r.status != "CANCELLED" || r.lastError != reasonLeftWOC || e.eng.count("PATCH", patch) != 0 {
		t.Fatalf("no board entry, left WOC: %+v", r)
	}
	// ... and with the issue still in WOC it goes ahead.
	e = setup("WAITING_ON_CS")
	e.live("open", "")
	c = e.enqueueExpecting(repository.CommandSetBoardStatus, `{"githubState":"OPEN","boardStatusRaw":"WOC","boardProjectNumber":1}`)
	e.run()
	if r := e.row(c.ID); r.status != "DELIVERED" || e.eng.count("PATCH", patch) != 1 {
		t.Fatalf("no board entry, stored WOC: %+v", r)
	}
}

// F8: a close whose issue was open when queued and is closed on GitHub already is DELIVERED
// without a write, and the INFO line says so (ids only).
func TestProductDiscussionCommands_AlreadyClosedOnGitHubIsLogged(t *testing.T) {
	e := pwcSetup(t)
	e.live("closed", "")
	c := e.enqueueExpecting(repository.CommandSetState, `{"githubState":"OPEN","boardStatusRaw":null}`)
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&syncWriter{&mu, &buf}, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	e.run()
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if r := e.row(c.ID); r.status != "DELIVERED" || e.eng.count("PATCH", pwcIssue) != 0 {
		t.Fatalf("already closed: %+v", r)
	}
	if !strings.Contains(out, "level=INFO") || !strings.Contains(out, "already closed on GitHub") || !strings.Contains(out, c.ID) {
		t.Errorf("log = %q, want an INFO line naming the command", out)
	}
}

type syncWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}
