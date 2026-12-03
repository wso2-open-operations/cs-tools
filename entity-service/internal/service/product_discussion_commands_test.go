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

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// stateEngineering records the issue-state calls and answers with state.
type stateEngineering struct {
	ProductDiscussionCommandEngineering
	closes, reopens int
	state           string
	// live is the issue's state GetIssueDetail reports ("" = unknown); liveErr fails it.
	live    string
	liveErr error
	reads   int
}

func (s *stateEngineering) GetIssueDetail(context.Context, string, string, string, int) (engineeringentity.IssueDetail, error) {
	s.reads++
	return engineeringentity.IssueDetail{State: s.live}, s.liveErr
}

func (s *stateEngineering) CloseIssue(context.Context, string, string, string, int, string) (engineeringentity.IssueState, error) {
	s.closes++
	return engineeringentity.IssueState{State: s.state}, nil
}

func (s *stateEngineering) ReopenIssue(context.Context, string, string, string, int) (engineeringentity.IssueState, error) {
	s.reopens++
	return engineeringentity.IssueState{State: s.state}, nil
}

func TestSetState_DispatchesOnThePayloadState(t *testing.T) {
	for name, tc := range map[string]struct {
		payload         string
		answer          string
		closes, reopens int
		delivered       bool
		retryable       bool
		fail            string
	}{
		"open":                  {payload: `{"state":"open","stateReason":"reopened"}`, answer: "open", reopens: 1, delivered: true},
		"open, empty answer":    {payload: `{"state":"OPEN"}`, answer: "", reopens: 1, delivered: true},
		"open, still closed":    {payload: `{"state":"open"}`, answer: "closed", reopens: 1, retryable: true},
		"closed":                {payload: `{"state":"closed","stateReason":"completed"}`, answer: "closed", closes: 1, delivered: true},
		"empty object is close": {payload: `{}`, answer: "closed", closes: 1, delivered: true},
		"no payload is close":   {payload: ``, answer: "closed", closes: 1, delivered: true},
		"close, still open":     {payload: `{"state":"closed"}`, answer: "open", closes: 1, retryable: true},
		"unknown state":         {payload: `{"state":"merged"}`, fail: reasonUnknownState},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeCommandRepo()
			f.link.GitHubState = "CLOSED"
			eng := &stateEngineering{state: tc.answer}
			w := NewProductDiscussionCommandWorker(f, eng, time.Second)
			cmd := f.add("SET_STATE", "PENDING", "")
			cmd.Payload = []byte(tc.payload)
			out := w.setState(context.Background(), *cmd, &attemptState{})
			if eng.closes != tc.closes || eng.reopens != tc.reopens {
				t.Errorf("calls: closes=%d reopens=%d, want %d/%d", eng.closes, eng.reopens, tc.closes, tc.reopens)
			}
			if out.delivered != tc.delivered || out.fail != tc.fail {
				t.Errorf("outcome = %+v", out)
			}
			_, isRetryable := out.err.(*retryableError)
			if isRetryable != tc.retryable {
				t.Errorf("retryable = %v, outcome %+v", isRetryable, out)
			}
		})
	}
}

// countingEngineering answers the live board read with history and counts the writes.
type countingEngineering struct {
	ProductDiscussionCommandEngineering
	updates, historyReads int
	history               []engineeringentity.ProjectStatusHistory
	historyErr            error
}

func (c *countingEngineering) UpdateProjectItemStatus(context.Context, string, int, int64, int64, string) error {
	c.updates++
	return nil
}

func (c *countingEngineering) GetProjectStatusHistory(context.Context, string, string, string, int) ([]engineeringentity.ProjectStatusHistory, error) {
	c.historyReads++
	return c.history, c.historyErr
}

func (c *countingEngineering) ListProjectFields(context.Context, string, int) ([]engineeringentity.ProjectField, error) {
	return []engineeringentity.ProjectField{{ID: 11, Name: "Status", DataType: "single_select",
		Options: []engineeringentity.ProjectFieldOption{{ID: "o1", Name: "WOC"}, {ID: "o2", Name: "WOW"}}}}, nil
}

// boardAt is the live status history of an issue on board 3 (the fake link's board) in
// column col ("" = the card has no status).
func boardAt(project int, col string) []engineeringentity.ProjectStatusHistory {
	h := engineeringentity.ProjectStatusHistory{ProjectNumber: project, ItemID: "77"}
	if col != "" {
		h.CurrentStatus = &col
	}
	return []engineeringentity.ProjectStatusHistory{h}
}

// The move reads the live column before it writes (the stored copy may be behind): in the
// target column it is delivered without a write, after a newer change on GitHub it is
// cancelled as superseded, otherwise it is performed. A command without an expectation (an
// older row) only gets the "already there" check. The stored board status decides only where
// there is no live comparison (TestSetBoardStatus_StoredGuardWithoutALiveComparison).
func TestSetBoardStatus_LiveColumn(t *testing.T) {
	woc := `{"githubState":"OPEN","boardStatusRaw":"WOC"}`
	for name, tc := range map[string]struct {
		history   []engineeringentity.ProjectStatusHistory
		expected  string
		stored    string // stored board_status of the link
		delivered bool
		cancel    string // substring of the cancel reason
		updates   int
	}{
		"already in the target column":                     {history: boardAt(3, "WOW"), expected: woc, stored: "WAITING_ON_CS", delivered: true},
		"target compared loosely":                          {history: boardAt(3, " wow "), expected: woc, stored: "WAITING_ON_CS", delivered: true},
		"in the expected column":                           {history: boardAt(3, "WOC"), expected: woc, stored: "WAITING_ON_CS", delivered: true, updates: 1},
		"expected compared loosely":                        {history: boardAt(3, " woc"), expected: woc, stored: "WAITING_ON_CS", delivered: true, updates: 1},
		"moved elsewhere on GitHub":                        {history: boardAt(3, "In Review"), expected: woc, stored: "WAITING_ON_CS", cancel: `"In Review"`},
		"moved to no status":                               {history: boardAt(3, ""), expected: woc, stored: "WAITING_ON_CS", cancel: `"no status"`},
		"no expectation: performed":                        {history: boardAt(3, "In Review"), expected: "", stored: "WAITING_ON_CS", delivered: true, updates: 1},
		"no expectation: target is a no-op":                {history: boardAt(3, "WOW"), expected: "", stored: "WAITING_ON_CS", delivered: true},
		"stored copy is not consulted when it can compare": {history: boardAt(3, "WOC"), expected: woc, stored: "IN_PROGRESS", delivered: true, updates: 1},
		"not on the tracking board":                        {history: boardAt(9, "In Review"), expected: woc, stored: "WAITING_ON_CS", delivered: true, updates: 1},
		"no board entry at all":                            {history: nil, expected: woc, stored: "WAITING_ON_CS", delivered: true, updates: 1},
		"expected without a column":                        {history: boardAt(3, "In Review"), expected: `{"githubState":"OPEN","boardStatusRaw":null}`, stored: "WAITING_ON_CS", delivered: true, updates: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeCommandRepo()
			f.link.BoardStatus = &tc.stored
			item := "77"
			f.link.BoardItemID = &item
			eng := &countingEngineering{history: tc.history}
			w := NewProductDiscussionCommandWorker(f, eng, time.Second)
			cmd := f.add("SET_BOARD_STATUS", "PENDING", "")
			if tc.expected != "" {
				cmd.Expected = json.RawMessage(tc.expected)
			}
			out := w.setBoardStatus(context.Background(), *cmd, &attemptState{})
			if out.delivered != tc.delivered || (tc.cancel == "") != (out.cancel == "") || !strings.Contains(out.cancel, tc.cancel) {
				t.Fatalf("outcome = %+v, want delivered=%v cancel~%q", out, tc.delivered, tc.cancel)
			}
			if out.cancel != "" && !strings.HasPrefix(out.cancel, "The card was moved on GitHub to ") {
				t.Errorf("cancel reason = %q", out.cancel)
			}
			if eng.updates != tc.updates {
				t.Errorf("writes = %d, want %d", eng.updates, tc.updates)
			}
			if eng.historyReads != 1 || len(f.beginLeases) != 1 {
				t.Errorf("live reads = %d, attempts begun = %d, want 1 and 1 (the read counts as an attempt)", eng.historyReads, len(f.beginLeases))
			}
		})
	}
}

// A failed live read is handled like a failed write: counted as an attempt, classified
// (retryable here), and nothing is written.
func TestSetBoardStatus_LiveReadFailureIsAnAttempt(t *testing.T) {
	f := newFakeCommandRepo()
	eng := &countingEngineering{historyErr: &engineeringentity.Error{StatusCode: 500}}
	w := NewProductDiscussionCommandWorker(f, eng, time.Second)
	cmd := f.add("SET_BOARD_STATUS", "PENDING", "")
	st := &attemptState{}
	out := w.setBoardStatus(context.Background(), *cmd, st)
	if out.err == nil || out.delivered || out.cancel != "" || eng.updates != 0 || st.attempts != 1 || !st.counted {
		t.Fatalf("outcome = %+v updates=%d attempts=%d", out, eng.updates, st.attempts)
	}
	if cl := classifyCommandError(out.err); cl.permanent {
		t.Errorf("a 500 on the live read is permanent: %+v", cl)
	}
	// GitHub's not found (404 with the GitHub header) and the page cap (422) fail the command for good.
	for _, e := range []*engineeringentity.Error{{StatusCode: 502, GitHubStatus: 404}, {StatusCode: 404, GitHubStatus: 404}, {StatusCode: 422}} {
		eng.historyErr = e
		out = w.setBoardStatus(context.Background(), *cmd, &attemptState{})
		if out.fail != reasonIssueGone || out.err != nil {
			t.Errorf("history error %+v: outcome = %+v, want fail %q", e, out, reasonIssueGone)
		}
	}
	// A 404 without the GitHub header is the engineering entity's or the gateway's: retried.
	eng.historyErr = &engineeringentity.Error{StatusCode: 404}
	out = w.setBoardStatus(context.Background(), *cmd, &attemptState{})
	if out.fail != "" || out.err == nil {
		t.Errorf("an engineering-entity 404: outcome = %+v, want a retryable error", out)
	} else if cl := classifyCommandError(out.err); cl.permanent {
		t.Errorf("an engineering-entity 404 is permanent: %+v", cl)
	}
}

// An inactive link cancels the move before any read; no tracking board fails it.
func TestSetBoardStatus_NoReadWhenTheLinkIsInactiveOrUnmapped(t *testing.T) {
	f := newFakeCommandRepo()
	eng := &countingEngineering{}
	w := NewProductDiscussionCommandWorker(f, eng, time.Second)
	cmd := f.add("SET_BOARD_STATUS", "PENDING", "")
	f.link.LinkState = "DELETED"
	if out := w.setBoardStatus(context.Background(), *cmd, &attemptState{}); out.cancel != reasonLeftWOC {
		t.Errorf("inactive: %+v", out)
	}
	f.link.LinkState, f.link.BoardProjectNumber = "ACTIVE", nil
	if out := w.setBoardStatus(context.Background(), *cmd, &attemptState{}); out.fail != reasonNoBoard {
		t.Errorf("no board: %+v", out)
	}
	if eng.historyReads != 0 || len(f.beginLeases) != 0 {
		t.Errorf("reads = %d begins = %d, want none", eng.historyReads, len(f.beginLeases))
	}
}

// Close and re-open read the live issue state first: already where the command puts it is
// delivered without a write; a failed read is retried.
func TestSetState_LiveState(t *testing.T) {
	for name, tc := range map[string]struct {
		payload         string
		live            string
		closes, reopens int
	}{
		"close, already closed": {payload: `{"state":"closed"}`, live: "closed"},
		"close, closed (case)":  {payload: `{"state":"closed"}`, live: "CLOSED"},
		"close, open":           {payload: `{"state":"closed"}`, live: "open", closes: 1},
		"reopen, already open":  {payload: `{"state":"open"}`, live: "open"},
		"reopen, closed":        {payload: `{"state":"open"}`, live: "closed", reopens: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeCommandRepo()
			// The stored copy says the opposite: only the live state counts.
			f.link.GitHubState = map[string]string{"open": "CLOSED", "closed": "OPEN"}[strings.ToLower(tc.live)]
			eng := &stateEngineering{live: tc.live, state: strings.ToLower(tc.live)}
			if tc.closes == 1 {
				eng.state = "closed"
			}
			if tc.reopens == 1 {
				eng.state = "open"
			}
			w := NewProductDiscussionCommandWorker(f, eng, time.Second)
			cmd := f.add("SET_STATE", "PENDING", "")
			cmd.Payload = []byte(tc.payload)
			out := w.setState(context.Background(), *cmd, &attemptState{})
			if !out.delivered || eng.closes != tc.closes || eng.reopens != tc.reopens || eng.reads != 1 || len(f.beginLeases) != 1 {
				t.Errorf("outcome = %+v closes=%d reopens=%d reads=%d begins=%d", out, eng.closes, eng.reopens, eng.reads, len(f.beginLeases))
			}
		})
	}

	f := newFakeCommandRepo()
	eng := &stateEngineering{liveErr: &engineeringentity.Error{StatusCode: 503}}
	w := NewProductDiscussionCommandWorker(f, eng, time.Second)
	cmd := f.add("SET_STATE", "PENDING", "")
	cmd.Payload = []byte(`{"state":"closed"}`)
	st := &attemptState{}
	out := w.setState(context.Background(), *cmd, st)
	if out.err == nil || eng.closes != 0 || st.attempts != 1 || classifyCommandError(out.err).permanent {
		t.Errorf("failed live read: outcome %+v closes=%d attempts=%d", out, eng.closes, st.attempts)
	}
}

// A posted comment whose id another command already carries fails permanently with a fixed
// reason (no body): visible with Retry, never retried by itself.
func TestRecord_CommentIDAlreadyRecordedFailsTheCommand(t *testing.T) {
	f := newFakeCommandRepo()
	f.commentErr = repository.ErrGitHubCommentRecorded
	w := NewProductDiscussionCommandWorker(f, nil, time.Second)
	cmd := f.add("ADD_COMMENT", "PENDING", "")
	w.record(context.Background(), *cmd, &attemptState{attempts: 1, counted: true}, outcome{delivered: true, commentID: 777})
	if len(f.failedReasons) != 1 || f.failedReasons[0] != "the GitHub comment was already recorded for another portal comment" {
		t.Errorf("failed reasons = %v", f.failedReasons)
	}
	if len(f.cancelReasons) != 0 {
		t.Errorf("cancelled: %v", f.cancelReasons)
	}
	// Any other recording error leaves the row for the next claim (no failure recorded).
	f.failedReasons, f.commentErr = nil, errors.New("boom")
	w.record(context.Background(), *cmd, &attemptState{attempts: 1, counted: true}, outcome{delivered: true, commentID: 777})
	if len(f.failedReasons) != 0 {
		t.Errorf("a database error failed the command: %v", f.failedReasons)
	}
}

// F-009: the claimed lease from ClaimDue is what BeginAttempt is asked to match.
func TestProductDiscussionCommands_BeginPassesTheClaimedLease(t *testing.T) {
	f := newFakeCommandRepo()
	w := NewProductDiscussionCommandWorker(f, &countingEngineering{}, time.Second)
	cmd := f.add("SET_BOARD_STATUS", "PENDING", "")
	cmd.NextAttemptOn = time.Date(2026, 5, 1, 10, 0, 0, 123000, time.UTC)
	if _, proceed := w.begin(context.Background(), *cmd, &attemptState{}); !proceed {
		t.Fatal("begin refused")
	}
	if len(f.beginLeases) != 1 || !f.beginLeases[0].Equal(cmd.NextAttemptOn) {
		t.Errorf("BeginAttempt leases = %v, want [%v]", f.beginLeases, cmd.NextAttemptOn)
	}
}

// Where the live column cannot be compared (no expectation, an expectation read on another
// board, an issue with no entry on the board) the stored board status decides, as before
// live checks: it must still be WAITING_ON_CS, else the move is CANCELLED "left WOC" (or
// DELIVERED when an earlier attempt of this very command evidently moved the card).
func TestSetBoardStatus_StoredGuardWithoutALiveComparison(t *testing.T) {
	woc := `{"githubState":"OPEN","boardStatusRaw":"WOC"}`
	wocOn3 := `{"githubState":"OPEN","boardStatusRaw":"WOC","boardProjectNumber":3}`
	wocOn9 := `{"githubState":"OPEN","boardStatusRaw":"WOC","boardProjectNumber":9}`
	const target = "WAITING_ON_PRODUCT_TEAM"
	for name, tc := range map[string]struct {
		history   []engineeringentity.ProjectStatusHistory
		expected  string
		stored    string
		attempted bool
		delivered bool
		cancel    string
		updates   int
		reads     int // live reads: 0 when the stored guard decided before any call
		begun     int
	}{
		"no expectation, left WOC":                   {history: boardAt(3, "In Review"), expected: "", stored: "IN_PROGRESS", cancel: reasonLeftWOC},
		"no expectation, stored WOC":                 {history: boardAt(3, "In Review"), expected: "", stored: "WAITING_ON_CS", delivered: true, updates: 1, reads: 1, begun: 1},
		"no expectation, left WOC but moved by us":   {history: boardAt(3, "WOC"), expected: "", stored: target, attempted: true, delivered: true},
		"no expectation, left WOC to another column": {history: boardAt(3, "WOC"), expected: "", stored: "IN_PROGRESS", attempted: true, cancel: reasonLeftWOC},
		"expectation on the same board compares":     {history: boardAt(3, "In Review"), expected: wocOn3, stored: "WAITING_ON_CS", cancel: `"In Review"`, reads: 1, begun: 1},
		"expectation on another board: stored rule":  {history: boardAt(3, "In Review"), expected: wocOn9, stored: "IN_PROGRESS", cancel: reasonLeftWOC},
		"expectation on another board, stored WOC":   {history: boardAt(3, "In Review"), expected: wocOn9, stored: "WAITING_ON_CS", delivered: true, updates: 1, reads: 1, begun: 1},
		"no entry on the board, left WOC":            {history: boardAt(9, "In Review"), expected: woc, stored: "IN_PROGRESS", cancel: reasonLeftWOC, reads: 1, begun: 1},
		"no entry on the board, stored WOC":          {history: nil, expected: woc, stored: "WAITING_ON_CS", delivered: true, updates: 1, reads: 1, begun: 1},
		"no entry on the board, moved by us":         {history: nil, expected: woc, stored: target, attempted: true, delivered: true, reads: 1, begun: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeCommandRepo()
			f.link.BoardStatus = &tc.stored
			item := "77"
			f.link.BoardItemID = &item
			eng := &countingEngineering{history: tc.history}
			w := NewProductDiscussionCommandWorker(f, eng, time.Second)
			cmd := f.add("SET_BOARD_STATUS", "PENDING", "")
			cmd.DeliveryAttempted = tc.attempted
			if tc.expected != "" {
				cmd.Expected = json.RawMessage(tc.expected)
			}
			out := w.setBoardStatus(context.Background(), *cmd, &attemptState{})
			if out.delivered != tc.delivered || (tc.cancel == "") != (out.cancel == "") || !strings.Contains(out.cancel, tc.cancel) || out.err != nil {
				t.Fatalf("outcome = %+v, want delivered=%v cancel~%q", out, tc.delivered, tc.cancel)
			}
			if eng.updates != tc.updates || eng.historyReads != tc.reads || len(f.beginLeases) != tc.begun {
				t.Errorf("writes=%d reads=%d begun=%d, want %d %d %d", eng.updates, eng.historyReads, len(f.beginLeases), tc.updates, tc.reads, tc.begun)
			}
		})
	}
}

// expectedBoardProjectNumber and expectedGitHubState read the stored expectation; rows
// written before them (or with null values) read as unknown.
func TestExpectedFieldsOfACommand(t *testing.T) {
	if n := expectedBoardProjectNumber(json.RawMessage(`{"boardProjectNumber":7}`)); n == nil || *n != 7 {
		t.Errorf("board = %v", n)
	}
	for _, raw := range []string{``, `{}`, `{"boardProjectNumber":null}`, `not json`} {
		if n := expectedBoardProjectNumber(json.RawMessage(raw)); n != nil {
			t.Errorf("board of %q = %d, want unknown", raw, *n)
		}
	}
	if g := expectedGitHubState(json.RawMessage(`{"githubState":" OPEN "}`)); g != "OPEN" {
		t.Errorf("state = %q", g)
	}
	if g := expectedGitHubState(json.RawMessage(`{"githubState":null}`)); g != "" {
		t.Errorf("state = %q", g)
	}
}

// A live read that says the issue does not exist is a permanent failure with a fixed reason;
// the status history's 422 (page cap) too, the issue detail's is not. Anything else is retried.
func TestLiveReadFailure(t *testing.T) {
	for _, tc := range []struct {
		err       error
		history   bool
		permanent bool
	}{
		// A 404 without GitHub's status is the engineering entity's or the gateway's: retried.
		{&engineeringentity.Error{StatusCode: 404}, false, false},
		{&engineeringentity.Error{StatusCode: 404}, true, false},
		{&engineeringentity.Error{StatusCode: 404, GitHubStatus: 404}, false, true},
		{&engineeringentity.Error{StatusCode: 404, GitHubStatus: 404}, true, true},
		{&engineeringentity.Error{StatusCode: 502, GitHubStatus: 404}, false, true},
		{&engineeringentity.Error{StatusCode: 422, GitHubStatus: 422}, true, true},
		{&engineeringentity.Error{StatusCode: 422}, true, true},
		{&engineeringentity.Error{StatusCode: 422}, false, false},
		{&engineeringentity.Error{StatusCode: 500}, true, false},
		{&engineeringentity.Error{StatusCode: 0}, false, false},
		{errors.New("boom"), true, false},
	} {
		out, ok := liveReadFailure(tc.err, tc.history)
		if ok != tc.permanent || (ok && (out.fail != reasonIssueGone || out.err != nil)) {
			t.Errorf("%v history=%v: ok=%v out=%+v", tc.err, tc.history, ok, out)
		}
	}
}
