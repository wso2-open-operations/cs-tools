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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// One transaction per link: a link with many qualifying comments and an echo to adopt ends
// its read with one FinishFirstResponseRead call (one transaction), and the earliest comment
// (also when the listing is newest first) is the one applied.
func TestReconcile_FirstResponseIsOneTransactionPerLink(t *testing.T) {
	clock := &fakeSyncClock{t: time.Now()}
	repo := firstResponseRepo("wi1", "wi2")
	repo.openCommands = []repository.OpenCommentCommand{{ID: "c1", Body: "from the portal"}}
	eng := &fakeSyncEng{clock: clock}
	eng.comments = func(int, int) ([]engineeringentity.IssueComment, error) {
		out := []engineeringentity.IssueComment{}
		for i := int64(9); i >= 1; i-- { // newest first
			c := ghComment(i, "dana")
			c.CreatedAt = time.Date(2026, 11, 18, 10, int(i), 0, 0, time.UTC).Format(time.RFC3339)
			out = append(out, c)
		}
		echo := ghComment(20, "portal-app")
		echo.Body = "from the portal"
		return append(out, echo), nil
	}
	svc := newTestSync(eng, repo, clock)
	resp, err := svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	if err != nil || resp.FirstResponsesSet != 2 || resp.CommentsChecked != 20 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
	if repo.finishes != 2 {
		t.Errorf("%d first-response transactions for 2 links, want 2", repo.finishes)
	}
	if len(repo.recorded) != 2 || repo.recorded[0].CommentID != 1 || repo.recorded[1].CommentID != 1 {
		t.Errorf("recorded = %+v, want the earliest comment (id 1) of each link", repo.recorded)
	}
	if len(repo.adopted) != 2 || repo.adopted[0].CommentID != 20 {
		t.Errorf("adopted = %+v, want the echo of the waiting command, once per link, in the same transaction as the reply", repo.adopted)
	}
	for _, c := range repo.checkedOn {
		if c.IsZero() {
			t.Error("a read finished without its watermark")
		}
	}
}

// 429 in the recover and history phases stops the call with the cursor of that phase, and a
// resumed call continues there without redoing the boards.
func TestReconcile_RecoverAndHistoryPhasesResumeAfterARateLimit(t *testing.T) {
	clock := &fakeSyncClock{t: time.Now()}
	repo := newFakeSyncRepo()
	repo.boards = []repository.ReconcileBoard{{Owner: "example-org", ProjectNumber: 1}}
	repo.inaccessible = []repository.LinkedIssue{linkFor("wi-a", 1), linkFor("wi-b", 2)}
	repo.historyLinks = []repository.StatusHistoryLink{{WorkItemID: "wi-h", Owner: "example-org", Repository: "example-repo", IssueNumber: 7, Boards: []int{1}}}
	repo.cmdFailed, repo.cmdStuck, repo.needAttention = 2, 3, 4
	eng := &fakeSyncEng{clock: clock}
	limited := true
	eng.detail = func(_, _ string, n int) (engineeringentity.IssueDetail, error) {
		if n == 2 && limited {
			return engineeringentity.IssueDetail{}, rateLimit(20)
		}
		return engineeringentity.IssueDetail{Number: n, Title: "t", State: "open"}, nil
	}
	historyLimited := true
	eng.history = func(int) ([]engineeringentity.ProjectStatusHistory, error) {
		if historyLimited {
			return nil, rateLimit(40)
		}
		return []engineeringentity.ProjectStatusHistory{{ProjectNumber: 1, CurrentStatus: strp("WOC"), Changes: []engineeringentity.ProjectStatusChange{
			{EventNodeID: "e1", NewStatus: strp("WOC"), OccurredAt: "2026-11-01T10:00:00Z"}}}}, nil
	}
	svc := newTestSync(eng, repo, clock)

	resp, err := svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	var cur reconcileCursor
	if err != nil || !resp.More || resp.RetryAfterSeconds != 20 || resp.LinksRecovered != 1 || resp.CommandsFailed != 0 || resp.CommandsStuck != 0 || resp.LinksNeedingAttention != 0 ||
		decodeSyncCursor(resp.NextCursor, &cur) != nil || cur.Phase != phaseRecover || cur.LastID != "wi-a" {
		t.Fatalf("recover 429: resp=%+v err=%v cursor=%+v", resp, err, cur)
	}
	limited = false
	cur = reconcileCursor{}
	boardCalls := countCalls(eng.calls, "items")
	resp, err = svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{Cursor: resp.NextCursor})
	if err != nil || !resp.More || resp.RetryAfterSeconds != 40 || resp.LinksRecovered != 1 ||
		decodeSyncCursor(resp.NextCursor, &cur) != nil || cur.Phase != phaseHistory || cur.LastID != "" {
		t.Fatalf("history 429: resp=%+v err=%v cursor=%+v", resp, err, cur)
	}
	if countCalls(eng.calls, "items") != boardCalls {
		t.Error("a resumed call in a later phase listed the board again")
	}
	historyLimited = false
	resp, err = svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{Cursor: resp.NextCursor})
	if err != nil || resp.More || resp.StatusHistoriesChecked != 1 || resp.StatusEventsRecovered != 1 {
		t.Fatalf("history: resp=%+v err=%v", resp, err)
	}
	// The call that completes the run carries the alert counts (the markers are the repository's).
	if resp.CommandsFailed != 2 || resp.CommandsStuck != 3 || resp.LinksNeedingAttention != 4 {
		t.Errorf("final call = %+v, want the alert counts 2, 3 and 4", resp)
	}
	if len(repo.historyApplied) != 1 || repo.historyApplied[0] == nil || repo.historyApplied[0].Synthetic || len(repo.historyApplied[0].Changes) != 1 {
		t.Errorf("history applied = %+v, want one sync that creates no synthetic event", repo.historyApplied)
	}
}
