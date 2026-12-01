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

// fakePWEngComments is fakePWEng that also lists an issue's comments (what the manual link's
// first-response read needs).
type fakePWEngComments struct {
	*fakePWEng
	comments map[int][]engineeringentity.IssueComment
	calls    int
}

func (f *fakePWEngComments) ListIssueComments(_ context.Context, _, _, _ string, n int, q engineeringentity.ListCommentsQuery) ([]engineeringentity.IssueComment, error) {
	f.calls++
	if q.Page > 1 {
		return nil, nil
	}
	return f.comments[n], nil
}

// A manual link imports no comment and stores no body; it reads the issue's comments once and
// sets first_response_on/_by from the earliest reply that is not a bot's. An issue with no such
// reply is registered with a NULL first response.
func TestProductDiscussionIntegration_ManualLinkSetsTheFirstResponseAndStoresNoContent(t *testing.T) {
	pool := pwiPool(t)
	pwiSeed(t, pool)
	login := func(v string) *string { return &v }
	body := "Details.\n\nProduct : pwi-1.2.3\nABT Team : PWI CRE Team\nOpened by : " + pwEmail
	detail := func(n int, node string) engineeringentity.IssueDetail {
		return engineeringentity.IssueDetail{
			NodeID: node, Number: n, Title: "Manual link", Body: &body, State: "open",
			Labels:    []string{"Origin/CS", "product/pwi", "Type/Discussion", "Priority/High(P2)"},
			HTMLURL:   "https://github.com/pwi-org/pwi-repo/issues/1",
			CreatedAt: "2026-11-01T10:00:00Z", UpdatedAt: "2026-11-02T10:00:00Z",
		}
	}
	eng := &fakePWEngComments{fakePWEng: &fakePWEng{}, comments: map[int][]engineeringentity.IssueComment{
		371: {
			{ID: 1, Body: "from the portal", AuthorLogin: login("Portal-Bot"), CreatedAt: "2026-11-03T09:00:00Z"},
			{ID: 2, Body: "first human", AuthorLogin: login("dana"), CreatedAt: "2026-11-03T10:00:00Z"},
			{ID: 3, Body: "second human", AuthorLogin: login("eve"), CreatedAt: "2026-11-03T11:00:00Z"},
		},
		372: {{ID: 4, Body: "bot only", AuthorLogin: login("portal-bot"), CreatedAt: "2026-11-03T09:00:00Z"}},
	}}
	repo := repository.NewProductDiscussionRepository(repository.NewScoped(pool))
	if _, ok := repo.(productDiscussionFirstResponseRepo); !ok {
		t.Fatal("the product discussion repository no longer records first-response candidates: the manual link would skip the read")
	}
	svc := WithProductDiscussionBotLogins(NewProductDiscussionService(eng, repo, internalAccess{}), []string{"portal-bot"})
	link := func(n int, node string) string {
		t.Helper()
		eng.detail = detail(n, node)
		sum, created, err := svc.Link(pwCtx(), domain.LinkProductDiscussionRequest{CaseID: pwiCaseID, Owner: "PWI-ORG", Repository: "pwi-Repo", IssueNumber: n})
		if err != nil || !created {
			t.Fatalf("link %d: created=%v err=%v", n, created, err)
		}
		return sum.ID
	}
	check := func(id string, wantOn *time.Time, wantBy string) {
		t.Helper()
		var on *time.Time
		var by *string
		var descNull bool
		var comments int
		if err := pool.QueryRow(context.Background(), `
			SELECT l.first_response_on, l.first_response_by, wi.description IS NULL, (SELECT count(*) FROM comment WHERE work_item_id = wi.id)
			  FROM github_issue_link l JOIN work_item wi ON wi.id = l.work_item_id WHERE l.work_item_id = $1::uuid`, id).Scan(&on, &by, &descNull, &comments); err != nil {
			t.Fatal(err)
		}
		if !descNull || comments != 0 {
			t.Errorf("description IS NULL=%v comments=%d, want NULL and none", descNull, comments)
		}
		switch {
		case wantOn == nil && on != nil:
			t.Errorf("first_response_on=%v, want NULL", on)
		case wantOn != nil && (on == nil || !on.Equal(*wantOn) || by == nil || *by != wantBy):
			t.Errorf("first_response_on=%v by=%v, want %v by %s", on, by, wantOn, wantBy)
		}
	}
	want := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	check(link(371, "I_pfr1"), &want, "dana")
	if eng.calls != 1 {
		t.Errorf("comment reads = %d, want 1", eng.calls)
	}
	check(link(372, "I_pfr2"), nil, "")
}
