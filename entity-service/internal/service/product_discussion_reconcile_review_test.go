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
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// convergeSLA counts the clock rebuilds a converge follow-up asks for.
type convergeSLA struct {
	fakeCreateSLA
	recalculated []string
}

func (c *convergeSLA) RecalculateWorkItemClocks(_ context.Context, id string) error {
	c.recalculated = append(c.recalculated, id)
	return nil
}

func recoverFixture(ids ...string) (*fakeSyncRepo, *fakeSyncClock) {
	clock := &fakeSyncClock{t: time.Now()}
	repo := newFakeSyncRepo()
	for i, id := range ids {
		repo.inaccessible = append(repo.inaccessible, linkFor(id, i+1))
	}
	return repo, clock
}

// Only GitHub's 404 and 410 stamp a dead link; a 403 (a token problem), a 401, a 5xx and a plain
// error leave it untouched and count in failed.
func TestReconcile_RecoverStampsOnlyGoneAnswers(t *testing.T) {
	answers := map[int]error{
		1: &engineeringentity.Error{StatusCode: 500, GitHubStatus: http.StatusNotFound},
		2: &engineeringentity.Error{StatusCode: 500, GitHubStatus: http.StatusGone},
		3: &engineeringentity.Error{StatusCode: 500, GitHubStatus: http.StatusForbidden},
		4: &engineeringentity.Error{StatusCode: http.StatusUnauthorized},
		5: &engineeringentity.Error{StatusCode: http.StatusBadGateway},
		6: errors.New("timeout"),
		7: &engineeringentity.Error{StatusCode: http.StatusNotFound}, // a bare 404 of the engineering entity
	}
	repo, clock := recoverFixture("wi-1", "wi-2", "wi-3", "wi-4", "wi-5", "wi-6", "wi-7")
	eng := &fakeSyncEng{clock: clock}
	eng.detail = func(_, _ string, n int) (engineeringentity.IssueDetail, error) {
		return engineeringentity.IssueDetail{}, answers[n]
	}
	resp, err := newTestSync(eng, repo, clock).Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	if err != nil || resp.LinksRecovered != 0 || resp.Failed != 5 {
		t.Fatalf("resp = %+v err=%v, want 5 failed and none recovered", resp, err)
	}
	if len(repo.setStates) != 2 || repo.setStates["wi-1"] != repository.LinkStateInaccessible || repo.setStates["wi-2"] != repository.LinkStateInaccessible {
		t.Errorf("stamped = %v, want only the 404 and the 410", repo.setStates)
	}
}

// A different issue never reactivates the link; a missing stored node id is matched by number.
func TestReconcile_RecoverChecksTheIssueIsTheSame(t *testing.T) {
	node := "I_1"
	for _, tc := range []struct {
		name      string
		stored    *string
		read      engineeringentity.IssueDetail
		wantState string
		recovered int
	}{
		{"number moved", &node, engineeringentity.IssueDetail{Number: 9, NodeID: "I_1"}, repository.LinkStateTransferred, 0},
		{"node id moved", &node, engineeringentity.IssueDetail{Number: 1, NodeID: "I_2"}, repository.LinkStateTransferred, 0},
		{"same issue", &node, engineeringentity.IssueDetail{Number: 1, NodeID: "I_1"}, repository.LinkStateActive, 1},
		{"no stored node id", nil, engineeringentity.IssueDetail{Number: 1, NodeID: "I_9"}, repository.LinkStateActive, 1},
	} {
		repo, clock := recoverFixture("wi-1")
		repo.inaccessible[0].NodeID = tc.stored
		eng := &fakeSyncEng{clock: clock}
		eng.detail = func(_, _ string, _ int) (engineeringentity.IssueDetail, error) { return tc.read, nil }
		resp, err := newTestSync(eng, repo, clock).Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
		if err != nil || resp.LinksRecovered != tc.recovered || repo.setStates["wi-1"] != tc.wantState {
			t.Errorf("%s: resp = %+v err=%v state=%q, want %q recovered %d", tc.name, resp, err, repo.setStates["wi-1"], tc.wantState, tc.recovered)
		}
		if applied := len(repo.reconciled); applied != tc.recovered {
			t.Errorf("%s: %d snapshots applied, want %d", tc.name, applied, tc.recovered)
		}
	}
}

// A link another writer changed meanwhile is skipped: not recovered, nothing applied, not failed.
func TestReconcile_RecoverSkipsALinkChangedMeanwhile(t *testing.T) {
	repo, clock := recoverFixture("wi-1")
	repo.casLost["wi-1"] = true
	eng := &fakeSyncEng{clock: clock}
	eng.detail = func(_, _ string, n int) (engineeringentity.IssueDetail, error) {
		return engineeringentity.IssueDetail{Number: n}, nil
	}
	resp, err := newTestSync(eng, repo, clock).Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	if err != nil || resp.LinksRecovered != 0 || resp.Failed != 0 || len(repo.reconciled) != 0 || len(repo.setStates) != 0 {
		t.Errorf("resp = %+v err=%v reconciled=%d states=%v", resp, err, len(repo.reconciled), repo.setStates)
	}
}

// A failing marker transaction reports zeros and does not fail the run.
func TestReconcile_AlertMarkerFailureReportsZerosWithoutAnError(t *testing.T) {
	clock := &fakeSyncClock{t: time.Now()}
	repo := newFakeSyncRepo()
	repo.cmdFailed, repo.cmdStuck, repo.needAttention = 2, 3, 4
	repo.markerErr = errors.New("marker transaction failed")
	resp, err := newTestSync(&fakeSyncEng{clock: clock}, repo, clock).Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	if err != nil || resp.More || resp.CommandsFailed != 0 || resp.CommandsStuck != 0 || resp.LinksNeedingAttention != 0 {
		t.Errorf("resp = %+v err=%v", resp, err)
	}
	repo.markerErr = nil
	resp, err = newTestSync(&fakeSyncEng{clock: clock}, repo, clock).Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	if err != nil || resp.CommandsFailed != 2 || resp.CommandsStuck != 3 || resp.LinksNeedingAttention != 4 {
		t.Errorf("the next run = %+v err=%v, want the counts", resp, err)
	}
}

// The history phase reads only the link's own board; with none it keeps today's choice. It
// converges the link when the current column moved even though no event was inserted.
func TestReconcile_HistoryPhaseBoardChoiceAndConverge(t *testing.T) {
	two := 2
	history := []engineeringentity.ProjectStatusHistory{
		{ProjectNumber: 1, CurrentStatus: strp("Low")},
		{ProjectNumber: 2, CurrentStatus: strp("High")},
	}
	for _, tc := range []struct {
		name    string
		board   *int
		want    int
		changed bool
	}{
		{"link on the higher board", &two, 2, false},
		{"link with no board", nil, 1, true},
	} {
		clock := &fakeSyncClock{t: time.Now()}
		repo := newFakeSyncRepo()
		repo.historyChanged = tc.changed
		repo.historyLinks = []repository.StatusHistoryLink{{WorkItemID: "wi-h", Owner: "example-org", Repository: "example-repo", IssueNumber: 7, Boards: []int{1, 2}, BoardProjectNumber: tc.board}}
		eng := &fakeSyncEng{clock: clock}
		eng.history = func(int) ([]engineeringentity.ProjectStatusHistory, error) { return history, nil }
		svc := newTestSync(eng, repo, clock)
		sla := &convergeSLA{}
		svc.fx = productDiscussionEffects{sla: sla}
		if _, err := svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{}); err != nil {
			t.Fatal(err)
		}
		if len(repo.historyApplied) != 1 || repo.historyApplied[0] == nil || repo.historyApplied[0].ProjectNumber != tc.want {
			t.Errorf("%s: applied = %+v, want board %d", tc.name, repo.historyApplied, tc.want)
		}
		if converged := len(sla.recalculated) == 1; converged != tc.changed {
			t.Errorf("%s: converged = %v with no event inserted, want %v", tc.name, converged, tc.changed)
		}
	}
}

// The portal's own comment is posted by the bot account: it is adopted, never a reply.
func TestReconcile_BotAuthoredEchoIsAdoptedAndNotAReply(t *testing.T) {
	clock := &fakeSyncClock{t: time.Now()}
	repo := firstResponseRepo("wi1")
	repo.openCommands = []repository.OpenCommentCommand{{ID: "c1", Body: "from the portal"}}
	eng := &fakeSyncEng{clock: clock}
	eng.comments = func(int, int) ([]engineeringentity.IssueComment, error) {
		echo := ghComment(20, "portal-app")
		echo.Body = "from the portal"
		return []engineeringentity.IssueComment{echo, ghComment(21, "other-bot[bot]")}, nil
	}
	svc := newTestSync(eng, repo, clock)
	svc.bots = botLoginSet([]string{"portal-app"})
	resp, err := svc.Reconcile(context.Background(), domain.ProductDiscussionReconcileRequest{})
	if err != nil || resp.FirstResponsesSet != 0 || resp.CommentsChecked != 2 {
		t.Fatalf("resp = %+v err=%v", resp, err)
	}
	if len(repo.adopted) != 1 || repo.adopted[0].CommentID != 20 || len(repo.recorded) != 0 {
		t.Errorf("adopted = %+v recorded = %+v, want the bot's echo adopted and no reply", repo.adopted, repo.recorded)
	}
}
