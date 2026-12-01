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
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// The reconcile first-response pass end to end against PostgreSQL, over the rcEnv harness: no
// comment is stored, first_response_on is set from the earliest qualifying reply. Skipped
// without ENTITY_TEST_DATABASE_URL.
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/service/ -run ProductDiscussionReconcileComments

// rcComment is a comment as GitHub lists it.
func rcComment(id int64, author, body, created, updated string) engineeringentity.IssueComment {
	return engineeringentity.IssueComment{ID: id, Body: body, AuthorLogin: &author, CreatedAt: created, UpdatedAt: updated}
}

// commentsEng lists, per issue number, what GitHub holds. The issue and board reads are not
// scripted: the missing phase of the run fails harmlessly and leaves the links as they are.
func commentsEng(list func(n, page int) ([]engineeringentity.IssueComment, error)) *fakeSyncEng {
	return &fakeSyncEng{comments: list}
}

func (e *rcEnv) openLink(n int) string {
	e.t.Helper()
	id := e.mkLinked(n, fmt.Sprintf("comments %d", n), "")
	e.exec(`UPDATE github_issue_link SET github_state = 'OPEN' WHERE work_item_id = $1::uuid`, id)
	return id
}

func (e *rcEnv) run(svc *productDiscussionSync) domain.ProductDiscussionReconcileResponse {
	e.t.Helper()
	resp, err := svc.Reconcile(e.ctx, domain.ProductDiscussionReconcileRequest{})
	if err != nil {
		e.t.Fatalf("reconcile: %v", err)
	}
	if resp.More {
		e.t.Fatalf("reconcile did not finish in one call: %+v", resp)
	}
	return resp
}

func TestProductDiscussionReconcileComments_MissedFirstReplyIsSetOnceAndNothingIsStored(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	var reads int
	eng := commentsEng(func(int, int) ([]engineeringentity.IssueComment, error) {
		reads++
		return []engineeringentity.IssueComment{rcComment(9001001, "octo", "hello", "2026-11-18T10:00:00Z", "2026-11-18T10:00:00Z")}, nil
	})
	svc := e.service(eng)
	if resp := e.run(svc); resp.FirstResponsesSet != 1 || resp.CommentsChecked != 1 {
		t.Fatalf("first run = %+v", resp)
	}
	on, by, _ := e.firstResponse(wi)
	if on == nil || !on.Equal(time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)) || by == nil || *by != "octo" {
		t.Errorf("first_response_on=%v by=%v", on, by)
	}
	e.noContent(wi)
	// A later run: the link has a first response and is no longer read.
	if resp := e.run(svc); resp.FirstResponsesSet != 0 || resp.CommentsChecked != 0 || reads != 1 {
		t.Errorf("second run = %+v (reads %d)", resp, reads)
	}
}

// The earliest reply that is not the portal's own is found across pages: the first page holds
// only the portal's comments, so the second is read and its first comment applied.
func TestProductDiscussionReconcileComments_FirstResponseIsFoundOnTheSecondPage(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	pages := 0
	eng := commentsEng(func(_, page int) ([]engineeringentity.IssueComment, error) {
		pages = page
		if page == 1 {
			out := make([]engineeringentity.IssueComment, reconcileCommentPageSize)
			for i := range out {
				out[i] = rcComment(int64(9002100+i), "portal-bot", "bot", "2026-11-18T09:00:00Z", "2026-11-18T09:00:00Z")
			}
			return out, nil
		}
		return []engineeringentity.IssueComment{
			rcComment(9002001, "dana", "first human", "2026-11-18T10:00:00Z", "2026-11-18T10:00:00Z"),
			rcComment(9002002, "eve", "second human", "2026-11-18T11:00:00Z", "2026-11-18T11:00:00Z")}, nil
	})
	svc := e.service(eng)
	svc.bots = botLoginSet([]string{"portal-bot"})
	if resp := e.run(svc); resp.FirstResponsesSet != 1 || resp.CommentsChecked != reconcileCommentPageSize+2 || resp.Failed != 1 { // Failed is the harness's unscripted missing-phase issue read
		t.Fatalf("resp = %+v", resp)
	}
	on, by, _ := e.firstResponse(wi)
	if on == nil || !on.Equal(time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)) || by == nil || *by != "dana" || pages != 2 {
		t.Errorf("first_response_on=%v by=%v pages=%d, want the first human on page 2", on, by, pages)
	}
	e.noContent(wi)
}

func TestProductDiscussionReconcileComments_LinksWithAFirstResponseAreSkipped(t *testing.T) {
	e := rcSeed(t)
	done, open := e.openLink(1), e.openLink(2)
	e.exec(`UPDATE github_issue_link SET first_response_on = '2026-11-01T00:00:00Z', first_response_by = 'someone' WHERE work_item_id = $1::uuid`, done)
	var mu sync.Mutex
	read := map[int]bool{}
	eng := commentsEng(func(n, _ int) ([]engineeringentity.IssueComment, error) {
		mu.Lock()
		read[n] = true
		mu.Unlock()
		return []engineeringentity.IssueComment{rcComment(int64(9003000+n), "octo", "x", "2026-11-18T10:00:00Z", "2026-11-18T10:00:00Z")}, nil
	})
	e.run(e.service(eng))
	if read[1] || !read[2] {
		t.Errorf("issues read = %v, want only issue 2", read)
	}
	if on, by, _ := e.firstResponse(done); on == nil || !on.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) || *by != "someone" {
		t.Errorf("an existing first response was changed: %v %v", on, by)
	}
	if on, _, _ := e.firstResponse(open); on == nil {
		t.Error("the link without one was not set")
	}
}

// With no reply that counts the value stays NULL and the link is read again by the next run.
func TestProductDiscussionReconcileComments_NoQualifyingReplyLeavesNullAndIsRetried(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	reads := 0
	reply := false
	eng := commentsEng(func(int, int) ([]engineeringentity.IssueComment, error) {
		reads++
		out := []engineeringentity.IssueComment{rcComment(9004001, "portal-bot", "bot", "2026-11-18T10:00:00Z", "2026-11-18T10:00:00Z")}
		if reply {
			out = append(out, rcComment(9004002, "octo", "human", "2026-11-18T10:05:00Z", "2026-11-18T10:05:00Z"))
		}
		return out, nil
	})
	svc := e.service(eng)
	svc.bots = botLoginSet([]string{"portal-bot"})
	if resp := e.run(svc); resp.FirstResponsesSet != 0 || resp.CommentsChecked != 1 {
		t.Fatalf("resp = %+v", resp)
	}
	if on, _, _ := e.firstResponse(wi); on != nil {
		t.Fatalf("a bot comment set first_response_on=%v", on)
	}
	reply = true
	// Nothing changed on GitHub's side as far as the link knows: the watermark keeps it unread...
	if resp := e.run(svc); resp.FirstResponsesSet != 0 || reads != 1 {
		t.Fatalf("a run inside the watermark = %+v reads=%d", resp, reads)
	}
	// ...until its content changes (a webhook for the new comment).
	e.exec(`UPDATE github_issue_link SET content_changed_on = NOW() WHERE work_item_id = $1::uuid`, wi)
	if resp := e.run(svc); resp.FirstResponsesSet != 1 || reads != 2 {
		t.Errorf("second run = %+v reads=%d, want the link read again and set", resp, reads)
	}
	if on, by, _ := e.firstResponse(wi); on == nil || *by != "octo" {
		t.Errorf("first_response_on=%v by=%v", on, by)
	}
}

// With no bot logins configured the echo of a pending portal comment is recognised by its body: it
// does not count, its command is delivered, and the next comment is the first response.
func TestProductDiscussionReconcileComments_PortalEchoIsPassedOverAndTheCommandAdopted(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	cmd := pweCommand(t, e.pwhEnv, wi, "**A** (CS) wrote:\n\nfrom the portal", "PENDING", time.Minute)
	eng := commentsEng(func(int, int) ([]engineeringentity.IssueComment, error) {
		return []engineeringentity.IssueComment{
			rcComment(9005001, "portal-bot", "**A** (CS) wrote:\r\n\r\nfrom the portal", "2026-11-18T10:00:00Z", "2026-11-18T10:00:00Z"),
			rcComment(9005002, "octo", "human", "2026-11-18T10:30:00Z", "2026-11-18T10:30:00Z")}, nil
	})
	if resp := e.run(e.service(eng)); resp.FirstResponsesSet != 1 {
		t.Fatalf("resp = %+v", resp)
	}
	if st, gid := e.command(cmd); st != "DELIVERED" || gid == nil || *gid != 9005001 {
		t.Errorf("command = %s %v", st, gid)
	}
	if on, by, _ := e.firstResponse(wi); on == nil || !on.Equal(time.Date(2026, 11, 18, 10, 30, 0, 0, time.UTC)) || *by != "octo" {
		t.Errorf("first_response_on=%v by=%v, want the human's comment", on, by)
	}
	// The echo alone never counts, also by its id once the command carries it.
	wi2 := e.openLink(2)
	cmd2 := pweCommand(t, e.pwhEnv, wi2, "other text", "DELIVERED", time.Minute)
	e.exec(`UPDATE github_command SET github_comment_id = 9005009 WHERE id = $1::uuid`, cmd2)
	eng2 := commentsEng(func(n, _ int) ([]engineeringentity.IssueComment, error) {
		if n != 2 {
			return nil, nil
		}
		return []engineeringentity.IssueComment{rcComment(9005009, "portal-bot", "different now", "2026-11-18T10:00:00Z", "2026-11-18T10:00:00Z")}, nil
	})
	e.run(e.service(eng2))
	if on, _, _ := e.firstResponse(wi2); on != nil {
		t.Errorf("a comment carrying a command's id set first_response_on=%v", on)
	}
}

func TestProductDiscussionReconcileComments_ClosedIssuesAreFollowedForAWeek(t *testing.T) {
	e := rcSeed(t)
	old, recent := e.openLink(1), e.openLink(2)
	e.exec(`UPDATE github_issue_link SET github_state = 'CLOSED', github_closed_on = NOW() - interval '8 days' WHERE work_item_id = $1::uuid`, old)
	e.exec(`UPDATE github_issue_link SET github_state = 'CLOSED', github_closed_on = NOW() - interval '2 days' WHERE work_item_id = $1::uuid`, recent)
	var mu sync.Mutex
	read := map[int]bool{}
	eng := commentsEng(func(n, _ int) ([]engineeringentity.IssueComment, error) {
		mu.Lock()
		read[n] = true
		mu.Unlock()
		return nil, nil
	})
	e.run(e.service(eng))
	if read[1] || !read[2] {
		t.Errorf("issues read = %v, want issue 2 (closed 2 days ago) and not issue 1 (closed 8 days ago)", read)
	}
}

func TestProductDiscussionReconcileComments_InactiveLinksAreNotRead(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	e.exec(`UPDATE github_issue_link SET link_state = 'DELETED' WHERE work_item_id = $1::uuid`, wi)
	reads := 0
	e.run(e.service(commentsEng(func(int, int) ([]engineeringentity.IssueComment, error) { reads++; return nil, nil })))
	if reads != 0 {
		t.Errorf("a DELETED link was read %d times", reads)
	}
}

func TestProductDiscussionReconcileComments_OverlappingCallsAreRefused(t *testing.T) {
	e := rcSeed(t)
	e.openLink(1)
	svc := e.service(commentsEng(nil))
	release, ok, err := e.repo.TryReconcileLock(e.ctx)
	if err != nil || !ok {
		t.Fatalf("lock: ok=%v err=%v", ok, err)
	}
	eng := svc.eng.(*fakeSyncEng)
	_, err = svc.Reconcile(e.ctx, domain.ProductDiscussionReconcileRequest{})
	var ce *apierror.ConflictError
	if !errors.As(err, &ce) || ce.Code != apierror.CodeReconcileInProgress {
		t.Fatalf("err = %v, want 409 reconcile_in_progress", err)
	}
	if len(eng.calls) != 0 {
		t.Errorf("engineering calls while refused: %v", eng.calls)
	}
	release()
	if _, err := svc.Reconcile(e.ctx, domain.ProductDiscussionReconcileRequest{}); err != nil {
		t.Errorf("after the release: %v", err)
	}
}

// Two writers racing on one issue (a webhook and a reconcile read) end with the earlier comment.
func TestProductDiscussionReconcileComments_ConcurrentCandidatesEndWithTheEarliest(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	base := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.repo.RecordFirstResponseCandidate(e.ctx, repository.FirstResponseComment{
				WorkItemID: wi, CommentID: int64(9007000 + i), Body: "r", Author: fmt.Sprintf("u%d", i), CreatedOn: base.Add(time.Duration(6-i) * time.Minute)})
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if on, by, _ := e.firstResponse(wi); on == nil || !on.Equal(base.Add(time.Minute)) || *by != "u5" {
		t.Errorf("first_response_on=%v by=%v, want the earliest (u5)", on, by)
	}
}

// pdSetup makes the linked issue a P2 discussion with its clocks registered, created pieCreated.
func (e *rcEnv) pdSetup(wi string) {
	e.t.Helper()
	e.exec(`UPDATE product_discussion SET priority = 'P2' WHERE id = $1::uuid`, wi)
	e.exec(`UPDATE github_issue_link SET github_state = 'OPEN', github_created_on = $2, labels = '["Origin/CS", "Priority/High(P2)"]'::jsonb WHERE work_item_id = $1::uuid`, wi, pieCreated)
}

// boardEng lists the issue as a board item (so every run visits and converges it) and its comments.
func (e *rcEnv) boardEng(n int, list func(n, page int) ([]engineeringentity.IssueComment, error)) *fakeSyncEng {
	eng := &fakeSyncEng{comments: list}
	eng.items = func(_ string, board int, _ string) (engineeringentity.ProjectItemsPage, error) {
		if board != rcBoard {
			return engineeringentity.ProjectItemsPage{}, nil
		}
		it := boardItem(fmt.Sprintf("I_rc%d", n), n, "Open")
		it.Content.Repository, it.Content.Title = rcOwner+"/"+rcRepo, fmt.Sprintf("comments %d", n)
		it.Content.Labels = []string{"Origin/CS", "Priority/High(P2)"}
		it.Content.UpdatedAt = "2026-11-01T10:00:00Z"
		return engineeringentity.ProjectItemsPage{Items: []engineeringentity.ProjectItem{it}}, nil
	}
	return eng
}

func TestProductDiscussionReconcileComments_ConvergeIsIdempotent(t *testing.T) {
	e := rcSeed(t)
	sla, rule, _ := pieNewEffects(t, e.pool)
	wi := e.mkLinked(1, "comments 1", "Open")
	e.pdSetup(wi)
	t.Cleanup(func() { _, _ = e.pool.Exec(context.Background(), `DELETE FROM sla WHERE work_item_id = $1::uuid`, wi) })
	if err := sla.RegisterWorkItemClocks(e.ctx, wi); err != nil {
		t.Fatal(err)
	}
	eng := e.boardEng(1, func(int, int) ([]engineeringentity.IssueComment, error) {
		return []engineeringentity.IssueComment{rcComment(9008001, "octo", "ack", "2026-11-17T05:22:37Z", "2026-11-17T05:22:37Z")}, nil
	})
	svc := WithWorkItemSLA(e.service(eng), sla, rule)
	e.run(svc.(*productDiscussionSync))

	const finished = `(s.stage::TEXT IN ('ACHIEVED', 'BREACHED') OR NOT COALESCE(s.is_active, FALSE))`
	finishedRows := func() string {
		var s *string
		if err := e.pool.QueryRow(e.ctx, `SELECT string_agg(row_to_json(s)::text, '|' ORDER BY s.id) FROM sla s WHERE s.work_item_id = $1::uuid AND `+finished, wi).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if s == nil {
			return ""
		}
		return *s
	}
	events := func() int {
		return e.count(`SELECT count(*) FROM work_item_status_event WHERE work_item_id = $1::uuid`, wi)
	}
	auditOn := e.count(`SELECT count(*) FROM pg_class WHERE relname = 'csm_audit_log'`) > 0
	audit := func() int {
		return e.count(`SELECT count(*) FROM csm_audit_log a WHERE a.table_name = 'sla' AND a.record_id IN (
			SELECT s.id::TEXT FROM sla s WHERE s.work_item_id = $1::uuid AND `+finished+`)`, wi)
	}
	rows1, events1 := finishedRows(), events()
	if rows1 == "" {
		t.Fatal("no finished clock after the comment: the acknowledgement was not converged")
	}
	audit1 := 0
	if auditOn {
		audit1 = audit()
	}
	e.run(svc.(*productDiscussionSync))
	if rows2 := finishedRows(); rows2 != rows1 {
		t.Errorf("a finished clock changed on the second run:\n%s\n%s", rows1, rows2)
	}
	if events2 := events(); events2 != events1 {
		t.Errorf("status events %d -> %d", events1, events2)
	}
	if auditOn {
		if audit2 := audit(); audit2 != audit1 {
			t.Errorf("audit rows of finished clocks %d -> %d", audit1, audit2)
		}
	} else {
		t.Log("csm_audit_log is absent in the test database: the audit part is skipped")
	}
}

// A first-response comment that reconciliation finds late acknowledges the issue exactly as
// the webhook would have: the RESPONSE clock ends in the same stage at the same time.
func TestProductDiscussionReconcileComments_LateFirstResponseMatchesTheWebhookPath(t *testing.T) {
	e := rcSeed(t)
	sla, rule, _ := pieNewEffects(t, e.pool)
	a, b := e.mkLinked(1, "comments A", "Open"), e.mkLinked(2, "comments B", "Open")
	for _, wi := range []string{a, b} {
		e.pdSetup(wi)
		wi := wi
		t.Cleanup(func() { _, _ = e.pool.Exec(context.Background(), `DELETE FROM sla WHERE work_item_id = $1::uuid`, wi) })
		if err := sla.RegisterWorkItemClocks(e.ctx, wi); err != nil {
			t.Fatal(err)
		}
	}
	created := time.Date(2026, 11, 17, 5, 22, 37, 0, time.UTC)
	// A: the webhook path, then the recalculate its follow-up runs.
	sync := repository.NewProductDiscussionSyncRepository(repository.NewScoped(e.pool))
	if _, err := sync.RecordComment(e.ctx, repository.CommentDelivery{WorkItemID: a, Reply: &repository.FirstResponseComment{
		CommentID: 9009001, Author: "octo", Body: "ack", CreatedOn: created}}); err != nil {
		t.Fatal(err)
	}
	if err := sla.RecalculateWorkItemClocks(e.ctx, a); err != nil {
		t.Fatal(err)
	}
	// B: only the reconcile pass sees it.
	eng := &fakeSyncEng{comments: func(n, _ int) ([]engineeringentity.IssueComment, error) {
		if n == 2 {
			return []engineeringentity.IssueComment{rcComment(9009002, "octo", "ack", "2026-11-17T05:22:37Z", "2026-11-17T05:22:37Z")}, nil
		}
		return nil, nil
	}}
	e.run(WithWorkItemSLA(e.service(eng), sla, rule).(*productDiscussionSync))
	response := func(wi string) (string, *time.Time) {
		var stage string
		var end *time.Time
		if err := e.pool.QueryRow(e.ctx, `SELECT s.stage::TEXT, s.end_on FROM sla s JOIN sla_policy sp ON sp.id = s.sla_policy_id
			WHERE s.work_item_id = $1::uuid AND sp.target = 'RESPONSE'`, wi).Scan(&stage, &end); err != nil {
			t.Fatal(err)
		}
		return stage, end
	}
	sa, ea := response(a)
	sb, eb := response(b)
	if sa != "ACHIEVED" || ea == nil || sb != sa || eb == nil || !eb.Equal(*ea) {
		t.Errorf("RESPONSE clocks: webhook path %s %v, reconcile path %s %v", sa, ea, sb, eb)
	}
}
