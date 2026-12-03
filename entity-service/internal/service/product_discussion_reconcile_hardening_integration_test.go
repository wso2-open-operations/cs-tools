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
	"fmt"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// The reconcile hardening (dead links recover, missed board moves, repositories without a
// board, the first-response watermark, the alert counts) end to end against PostgreSQL, over
// the rcEnv harness. Skipped without ENTITY_TEST_DATABASE_URL.
//
//	ENTITY_TEST_DATABASE_URL=postgres://... go test ./internal/service/ -run ProductDiscussionReconcileHardening

// runAll calls Reconcile until the run is done and returns every response in order.
func (e *rcEnv) runAll(svc *productDiscussionSync, limit int) []domain.ProductDiscussionReconcileResponse {
	e.t.Helper()
	var out []domain.ProductDiscussionReconcileResponse
	cursor := ""
	for i := 0; i < 200; i++ {
		resp, err := svc.Reconcile(e.ctx, domain.ProductDiscussionReconcileRequest{Cursor: cursor, Limit: limit})
		if err != nil {
			e.t.Fatalf("reconcile: %v", err)
		}
		out = append(out, resp)
		if !resp.More {
			return out
		}
		cursor = resp.NextCursor
	}
	e.t.Fatal("the run does not end")
	return nil
}

func (e *rcEnv) scalar(sql string, args ...any) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(e.ctx, sql, args...).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

// --- R1: dead links recover ---

func TestProductDiscussionReconcileHardening_DeadLinksRecover(t *testing.T) {
	e := rcSeed(t)
	e.exec(`DELETE FROM product_discussion_sync_state`)
	recovering := e.mkLinked(1, "recovering", "")
	dead := e.mkLinked(2, "still dead", "")
	flaky := e.mkLinked(3, "flaky", "")
	moved := e.mkLinked(4, "transferred", "")
	e.exec(`UPDATE github_issue_link SET link_state = 'INACCESSIBLE', last_synced_on = NULL WHERE work_item_id = ANY($1::uuid[])`, []string{recovering, dead, flaky})
	e.exec(`UPDATE github_issue_link SET link_state = 'TRANSFERRED' WHERE work_item_id = $1::uuid`, moved)

	reads := map[int]int{}
	flakyAnswer := error(&engineeringentity.Error{StatusCode: 502}) // a transient error
	eng := &fakeSyncEng{}
	eng.detail = func(_, _ string, n int) (engineeringentity.IssueDetail, error) {
		reads[n]++
		switch n {
		case 1:
			return engineeringentity.IssueDetail{Number: 1, NodeID: "I_rc1", Title: "recovered title", State: "open", Labels: []string{"Origin/CS"}, UpdatedAt: "2026-11-09T10:00:00Z"}, nil
		case 2:
			return engineeringentity.IssueDetail{}, &engineeringentity.Error{StatusCode: 500, GitHubStatus: 404}
		case 3:
			return engineeringentity.IssueDetail{}, flakyAnswer
		}
		return engineeringentity.IssueDetail{}, &engineeringentity.Error{StatusCode: 500}
	}
	svc := e.service(eng)

	// One link per call: the answer of the calls before the last carries no alert count.
	resps := e.runAll(svc, 1)
	last := resps[len(resps)-1]
	for _, r := range resps[:len(resps)-1] {
		if r.LinksNeedingAttention != 0 || r.CommandsFailed != 0 || r.CommandsStuck != 0 {
			t.Fatalf("an intermediate call carries alert counts: %+v", r)
		}
	}
	recovered, failed := 0, 0
	for _, r := range resps {
		recovered += r.LinksRecovered
		failed += r.Failed
	}
	if recovered != 1 || last.LinksRecovered > 1 {
		t.Errorf("linksRecovered = %d, want 1", recovered)
	}
	if failed < 1 {
		t.Errorf("a transient error did not count as failed")
	}
	needing := e.scalar(`SELECT count(*)::text FROM github_issue_link WHERE link_state IN ('INACCESSIBLE', 'TRANSFERRED')`)
	if fmt.Sprint(last.LinksNeedingAttention) != needing || last.LinksNeedingAttention < 3 {
		t.Errorf("linksNeedingAttention = %d, want %s (dead, flaky and transferred, in the first recheck run of the day)", last.LinksNeedingAttention, needing)
	}
	if e.link(recovering).LinkState != "ACTIVE" || e.subject(recovering) != "recovered title" {
		t.Errorf("recovered link = %+v subject %q", e.link(recovering), e.subject(recovering))
	}
	if l := e.link(dead); l.LinkState != "INACCESSIBLE" || l.Synced == nil || time.Since(*l.Synced) > time.Minute {
		t.Errorf("a link still not found keeps its state and is stamped: %+v", l)
	}
	if l := e.link(flaky); l.LinkState != "INACCESSIBLE" || l.Synced != nil {
		t.Errorf("a transient error leaves the link untouched: %+v", l)
	}
	if e.link(moved).LinkState != "TRANSFERRED" || reads[4] != 0 {
		t.Errorf("a TRANSFERRED link is not rechecked")
	}

	// The next run: the stamped and the recovered links are not read again within 23 hours, the
	// flaky one is, and no alert count is reported (the marker says it was, within 23 hours).
	reads = map[int]int{}
	flakyAnswer = &engineeringentity.Error{StatusCode: 500, GitHubStatus: 403} // forbidden: not "gone"
	resps = e.runAll(svc, 0)
	last = resps[len(resps)-1]
	// (The recovered link is ACTIVE now: the board's missing phase reads it like any other.)
	if reads[2] != 0 || reads[3] != 1 {
		t.Errorf("second run read %v, want the stamped link left alone and the link whose read failed read again", reads)
	}
	if last.LinksNeedingAttention != 0 {
		t.Errorf("linksNeedingAttention = %d in a second run within 23 hours, want 0", last.LinksNeedingAttention)
	}
	if last.Failed < 1 {
		t.Errorf("a 403 is not counted as failed: %+v", last)
	}
	if l := e.link(flaky); l.LinkState != "INACCESSIBLE" || l.Synced != nil {
		t.Errorf("a 403 leaves the link untouched, not stamped: %+v", l)
	}
	// The link is read again by the next run; GitHub now says it is gone: stamped.
	reads = map[int]int{}
	flakyAnswer = &engineeringentity.Error{StatusCode: 500, GitHubStatus: 410}
	e.runAll(svc, 0)
	if reads[3] != 1 {
		t.Errorf("third run read %v", reads)
	}
	if l := e.link(flaky); l.LinkState != "INACCESSIBLE" || l.Synced == nil {
		t.Errorf("a 410 stamps the link: %+v", l)
	}
	// Nothing due: nothing read, nothing reported.
	reads = map[int]int{}
	resps = e.runAll(svc, 0)
	if reads[2]+reads[3] != 0 || resps[len(resps)-1].LinksNeedingAttention != 0 {
		t.Errorf("fourth run read %v / %+v", reads, resps[len(resps)-1])
	}
	// A link stamped 24 hours ago is due again.
	e.exec(`UPDATE github_issue_link SET last_synced_on = NOW() - interval '24 hours' WHERE work_item_id = $1::uuid`, dead)
	reads = map[int]int{}
	e.runAll(svc, 0)
	if reads[2] != 1 {
		t.Errorf("a link not looked at for 24 hours was read %d times, want 1", reads[2])
	}
}

// --- R2: board moves that end where they started ---

func TestProductDiscussionReconcileHardening_MissedRoundTripIsRecoveredOnce(t *testing.T) {
	e := rcSeed(t)
	wi := e.mkLinked(1, "round trip", "WOC")
	closed := e.mkLinked(2, "closed", "WOC")
	t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	e.seedEvent(wi, "WOC", "wh-0", t0)
	e.exec(`UPDATE github_issue_link SET github_state = 'CLOSED', status_history_checked_on = NULL WHERE work_item_id = $1::uuid`, closed)
	e.exec(`UPDATE github_issue_link SET status_history_checked_on = NULL WHERE work_item_id = $1::uuid`, wi)

	histCalls := map[int]int{}
	eng := &fakeSyncEng{}
	eng.history = func(n int) ([]engineeringentity.ProjectStatusHistory, error) {
		histCalls[n]++
		return []engineeringentity.ProjectStatusHistory{{ProjectNumber: rcBoard, CurrentStatus: strp("WOC"), Changes: []engineeringentity.ProjectStatusChange{
			{EventNodeID: "e0", NewStatus: strp("WOC"), OccurredAt: t0.Add(time.Second).Format(time.RFC3339)}, // the webhook's own event, a second later
			{EventNodeID: "e1", PreviousStatus: strp("WOC"), NewStatus: strp("Open"), OccurredAt: t0.Add(time.Hour).Format(time.RFC3339), ActorLogin: strp("octo")},
			{EventNodeID: "e2", PreviousStatus: strp("Open"), NewStatus: strp("WOC"), OccurredAt: t0.Add(2 * time.Hour).Format(time.RFC3339), ActorLogin: strp("octo")},
		}}}, nil
	}
	svc := e.service(eng)

	resp := e.run(svc)
	if resp.StatusHistoriesChecked != 1 || resp.StatusEventsRecovered != 2 || histCalls[1] != 1 || histCalls[2] != 0 {
		t.Fatalf("run 1 = %+v history calls %v", resp, histCalls)
	}
	evs := e.events(wi)
	if len(evs) != 3 || evs[1].Raw != "Open" || !evs[1].At.Equal(t0.Add(time.Hour)) || evs[1].Key != "e1" || evs[1].Source != "RECONCILE" ||
		evs[2].Raw != "WOC" || !evs[2].At.Equal(t0.Add(2*time.Hour)) || evs[2].Key != "e2" {
		t.Fatalf("events = %+v, want the webhook's WOC and the two recovered moves with GitHub's timestamps", evs)
	}
	if l := e.link(wi); l.Raw != "WOC" {
		t.Errorf("the current column moved to %q", l.Raw)
	}
	for _, ev := range evs {
		if len(ev.Key) > 10 && ev.Key[:10] == "reconcile:" {
			t.Errorf("a synthetic event was written: %+v", ev)
		}
	}
	if e.scalar(`SELECT (status_history_checked_on IS NOT NULL)::text FROM github_issue_link WHERE work_item_id = $1::uuid`, wi) != "true" {
		t.Error("status_history_checked_on was not stamped")
	}

	// Not read again within 23 hours.
	if resp = e.run(svc); resp.StatusHistoriesChecked != 0 || histCalls[1] != 1 {
		t.Errorf("run 2 = %+v history calls %v", resp, histCalls)
	}
	// Read again after a day: nothing is recorded twice.
	e.exec(`UPDATE github_issue_link SET status_history_checked_on = NOW() - interval '24 hours' WHERE work_item_id = $1::uuid`, wi)
	if resp = e.run(svc); resp.StatusHistoriesChecked != 1 || resp.StatusEventsRecovered != 0 || histCalls[1] != 2 || len(e.events(wi)) != 3 {
		t.Errorf("run 3 = %+v history calls %v events %d", resp, histCalls, len(e.events(wi)))
	}
	if histCalls[2] != 0 {
		t.Errorf("a closed issue's history was read")
	}
}

// --- R3: repositories without a board ---

func TestProductDiscussionReconcileHardening_BoardlessRepositoryLinksAreRefreshed(t *testing.T) {
	e := rcSeed(t)
	e.exec(`INSERT INTO product_repo_mapping (created_by, updated_by, product_name, abbreviation, owner, repository, github_label)
	        VALUES ('test', 'test', $1, 'rcn-nb', $2, 'rcn-repo-nb', 'product/rcnnb')`, rcProduct+" NoBoard", rcOwner)
	t.Cleanup(func() {
		_, _ = e.pool.Exec(e.ctx, `DELETE FROM product_repo_mapping WHERE product_name LIKE $1`, rcProduct+"%")
	})
	open := e.mkLinked(1, "boardless open", "")
	closed := e.mkLinked(2, "boardless closed", "")
	onBoard := e.mkLinked(3, "on a board", "")
	e.exec(`UPDATE github_issue_link SET repository = 'rcn-repo-nb' WHERE work_item_id = ANY($1::uuid[])`, []string{open, closed})
	e.exec(`UPDATE github_issue_link SET github_state = 'CLOSED', last_synced_on = NOW() - interval '2 days' WHERE work_item_id = $1::uuid`, closed)

	reads := map[int]int{}
	eng := &fakeSyncEng{}
	eng.items = func(_ string, board int, _ string) (engineeringentity.ProjectItemsPage, error) {
		if board != rcBoard {
			return engineeringentity.ProjectItemsPage{}, nil
		}
		it := boardItem("I_rc3", 3, "Open")
		it.Content.Repository, it.Content.Title = rcOwner+"/"+rcRepo, "on a board"
		it.Content.UpdatedAt = "2026-11-01T10:00:00Z"
		return engineeringentity.ProjectItemsPage{Items: []engineeringentity.ProjectItem{it}}, nil
	}
	eng.detail = func(_, _ string, n int) (engineeringentity.IssueDetail, error) {
		reads[n]++
		st := "open"
		if n == 2 {
			st = "closed"
		}
		return engineeringentity.IssueDetail{Number: n, NodeID: fmt.Sprintf("I_rc%d", n), Title: "t", State: st, Labels: []string{"Origin/CS"}, UpdatedAt: "2026-11-09T10:00:00Z"}, nil
	}
	svc := e.service(eng)
	_ = onBoard

	resp := e.run(svc)
	if resp.NotOnBoard != 1 || reads[1] != 1 || reads[2] != 0 || reads[3] != 0 {
		t.Fatalf("run 1 = %+v reads %v: the boardless open link is read, a recently synced closed one and a link seen on a board are not", resp, reads)
	}
	// An open one daily, not on every hourly run.
	if resp = e.run(svc); reads[1] != 1 || reads[3] != 0 {
		t.Errorf("run 2 reads %v: a boardless link refreshed in the last 23 hours was read again", reads)
	}
	e.exec(`UPDATE github_issue_link SET last_synced_on = NOW() - interval '24 hours' WHERE work_item_id = $1::uuid`, open)
	if resp = e.run(svc); reads[1] != 2 || reads[3] != 0 {
		t.Errorf("run 3 reads %v: a boardless link last synced 24 hours ago was not read", reads)
	}
	// A closed one weekly.
	e.exec(`UPDATE github_issue_link SET last_synced_on = NOW() - interval '9 days' WHERE work_item_id = $1::uuid`, closed)
	e.run(svc)
	if reads[2] != 1 {
		t.Errorf("a closed boardless link last synced 9 days ago was read %d times, want 1", reads[2])
	}
}

// --- R4: the first-response watermark and its order rules ---

func TestProductDiscussionReconcileHardening_FirstResponseWatermark(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	reads := 0
	eng := commentsEng(func(int, int) ([]engineeringentity.IssueComment, error) {
		reads++
		return nil, nil // no reply yet
	})
	svc := e.service(eng)
	e.run(svc)
	if reads != 1 || e.scalar(`SELECT (first_response_checked_on IS NOT NULL AND first_response_checked_on <= NOW())::text FROM github_issue_link WHERE work_item_id = $1::uuid`, wi) != "true" {
		t.Fatalf("run 1: reads = %d, watermark not stamped", reads)
	}
	e.run(svc)
	if reads != 1 {
		t.Errorf("an unchanged link was read again within 24 hours (reads %d)", reads)
	}
	e.exec(`UPDATE github_issue_link SET content_changed_on = NOW() WHERE work_item_id = $1::uuid`, wi)
	e.run(svc)
	if reads != 2 {
		t.Errorf("a link whose content changed was not read again (reads %d)", reads)
	}
	e.run(svc) // the read began after the change: the watermark holds again
	if reads != 2 {
		t.Errorf("reads %d after the change was read", reads)
	}
	e.exec(`UPDATE github_issue_link SET first_response_checked_on = NOW() - interval '25 hours' WHERE work_item_id = $1::uuid`, wi)
	e.run(svc)
	if reads != 3 {
		t.Errorf("a link not read for 25 hours was not read again (reads %d)", reads)
	}
}

func TestProductDiscussionReconcileHardening_NewestFirstInputStillGivesTheEarliestReply(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	eng := commentsEng(func(_, page int) ([]engineeringentity.IssueComment, error) {
		if page > 1 {
			return nil, nil
		}
		return []engineeringentity.IssueComment{ // descending by creation
			rcComment(9100005, "eve", "late", "2026-11-18T12:00:00Z", "2026-11-18T12:00:00Z"),
			rcComment(9100004, "dana", "tie, higher id", "2026-11-18T10:00:00Z", "2026-11-18T10:00:00Z"),
			rcComment(9100003, "frank", "tie, lower id", "2026-11-18T10:00:00Z", "2026-11-18T10:00:00Z"),
			rcComment(9100001, "dependabot[bot]", "automation", "2026-11-18T08:00:00Z", "2026-11-18T08:00:00Z"),
		}, nil
	})
	resp := e.run(e.service(eng))
	if resp.FirstResponsesSet != 1 || resp.CommentsChecked != 4 {
		t.Fatalf("resp = %+v", resp)
	}
	on, by, _ := e.firstResponse(wi)
	if on == nil || !on.Equal(time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)) || by == nil || *by != "frank" {
		t.Errorf("first_response_on=%v by=%v, want the earliest human comment (frank, lowest id of the tie)", on, by)
	}
}

func TestProductDiscussionReconcileHardening_BracketBotNeverCountsAsFirstReply(t *testing.T) {
	e := rcSeed(t)
	only := e.openLink(1)
	eng := commentsEng(func(n, _ int) ([]engineeringentity.IssueComment, error) {
		return []engineeringentity.IssueComment{
			rcComment(9200001, "github-project-automation[bot]", "moved", "2026-11-18T09:00:00Z", ""),
			rcComment(9200002, "Renovate[Bot]", "update", "2026-11-18T09:30:00Z", "")}, nil
	})
	svc := e.service(eng)
	resp := e.run(svc)
	if resp.FirstResponsesSet != 0 {
		t.Fatalf("resp = %+v", resp)
	}
	if on, _, _ := e.firstResponse(only); on != nil {
		t.Errorf("a [bot] comment set first_response_on=%v", on)
	}
	// The repository refuses it too (the shared write path of the webhook and the manual link).
	for _, login := range []string{"x[bot]", "X[BOT]"} {
		out, err := e.repo.RecordFirstResponseCandidate(e.ctx, firstResponseCandidate(only, 9200010, login))
		if err != nil || out.Changed || out.Echo {
			t.Errorf("%s: outcome %+v err %v", login, out, err)
		}
	}
	if on, _, _ := e.firstResponse(only); on != nil {
		t.Errorf("a [bot] candidate set first_response_on=%v", on)
	}
}

func TestProductDiscussionReconcileHardening_BracketBotWebhookCommentNeverCounts(t *testing.T) {
	e := pwhSeed(t)
	svc := e.front(e.old)
	e.ok(svc, pwhCommentCreated(t, "pwh-hard-bot", 7300000001, "dependabot[bot]", "2026-11-17T05:00:00Z"))
	if on, by, changed := e.firstResponse(e.wi2); on != nil || by != nil || changed == nil {
		t.Errorf("after a [bot] comment: first_response_on=%v by=%v content_changed_on=%v, want none set and the content stamped", on, by, changed)
	}
	e.ok(svc, pwhCommentCreated(t, "pwh-hard-human", 7300000002, "dana", "2026-11-17T06:00:00Z"))
	if on, by, _ := e.firstResponse(e.wi2); on == nil || !on.Equal(time.Date(2026, 11, 17, 6, 0, 0, 0, time.UTC)) || *by != "dana" {
		t.Errorf("a person's comment after it: %v %v", on, by)
	}
}

// An echo of a waiting command that is found after the reply is adopted in the same read.
func TestProductDiscussionReconcileHardening_EchoAdoptionAndReplyShareOneRead(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	cmd := pweCommand(t, e.pwhEnv, wi, "portal text", "PENDING", time.Minute)
	eng := commentsEng(func(_, page int) ([]engineeringentity.IssueComment, error) {
		if page > 1 {
			return nil, nil
		}
		return []engineeringentity.IssueComment{
			rcComment(9300002, "portal-app", "portal text", "2026-11-18T11:00:00Z", ""),
			rcComment(9300001, "octo", "human", "2026-11-18T10:00:00Z", "")}, nil
	})
	if resp := e.run(e.service(eng)); resp.FirstResponsesSet != 1 {
		t.Fatalf("resp = %+v", resp)
	}
	if st, gid := e.command(cmd); st != "DELIVERED" || gid == nil || *gid != 9300002 {
		t.Errorf("command = %s %v, want adopted with the echo's id", st, gid)
	}
	if on, by, _ := e.firstResponse(wi); on == nil || *by != "octo" {
		t.Errorf("first_response_on=%v by=%v", on, by)
	}
}

// --- R5: alert counts ---

func TestProductDiscussionReconcileHardening_AlertCountsAtTheEndOfARun(t *testing.T) {
	e := rcSeed(t)
	e.exec(`DELETE FROM product_discussion_sync_state`)
	wi := e.mkLinked(1, "commands", "")
	e.mkLinked(2, "second unit", "")
	e.mkLinked(3, "third unit", "")
	baseFailed, baseStuck, err := e.repo.CommandAlertCounts(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	add := func(status string, ago string) {
		e.exec(`INSERT INTO github_command (work_item_id, kind, payload, status, requested_by, created_on, updated_on)
		        VALUES ($1::uuid, 'ADD_COMMENT', '{"body":"x"}'::jsonb, $2, 'a@wso2.com', NOW() - $3::interval, NOW() - $3::interval)`, wi, status, ago)
	}
	t.Cleanup(func() { _, _ = e.pool.Exec(e.ctx, `DELETE FROM github_command WHERE work_item_id = $1::uuid`, wi) })
	add("FAILED", "64 minutes") // counted
	add("FAILED", "66 minutes") // not
	add("PENDING", "1 hour 59 minutes")
	add("PENDING", "2 hours 30 minutes") // counted
	add("PENDING", "3 hours 10 minutes")
	add("DELIVERED", "30 minutes")
	e.exec(`DELETE FROM product_discussion_sync_state`) // the marker is absent again: 65 minutes back
	failed, stuck, err := e.repo.CommandAlertCounts(e.ctx)
	if err != nil || failed != baseFailed+1 || stuck != baseStuck+1 {
		t.Fatalf("counts = %d, %d (base %d, %d) err %v, want one more of each", failed, stuck, baseFailed, baseStuck, err)
	}

	// Through a run, one unit per call: zero until the last call.
	e.exec(`DELETE FROM product_discussion_sync_state`)
	eng := &fakeSyncEng{}
	resps := e.runAll(e.service(eng), 1)
	if len(resps) < 3 {
		t.Fatalf("only %d calls", len(resps))
	}
	for _, r := range resps[:len(resps)-1] {
		if r.CommandsFailed != 0 || r.CommandsStuck != 0 {
			t.Errorf("an intermediate call reports counts: %+v", r)
		}
	}
	if r := resps[len(resps)-1]; r.CommandsFailed != failed || r.CommandsStuck != stuck {
		t.Errorf("last call = %+v, want %d failed and %d stuck", r, failed, stuck)
	}
}

func firstResponseCandidate(wi string, id int64, login string) repository.FirstResponseComment {
	return repository.FirstResponseComment{WorkItemID: wi, CommentID: id, Body: "automation", Author: login, CreatedOn: time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)}
}
