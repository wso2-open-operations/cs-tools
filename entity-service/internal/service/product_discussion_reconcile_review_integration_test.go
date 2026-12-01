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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
)

// Fixes of the reconcile review, against PostgreSQL over the rcEnv harness: recovery of the same
// issue only, compare-and-set on the link state, the page cap, the link's own board, the durable
// alert markers, bot-authored echoes and the watermark after an adoption, padded mapping rows.
// Skipped without ENTITY_TEST_DATABASE_URL.

func (e *rcEnv) resetMarkers() {
	e.t.Helper()
	e.exec(`DELETE FROM product_discussion_sync_state`)
}

func (e *rcEnv) markerAge(key string) string {
	e.t.Helper()
	return e.scalar(`SELECT COALESCE((SELECT extract(epoch FROM NOW() - reported_on)::int::text FROM product_discussion_sync_state WHERE key = $1), 'none')`, key)
}

// Recovery needs the issue read back to be the one the link points at.
func TestProductDiscussionReconcileReview_RecoveryRequiresTheSameIssue(t *testing.T) {
	e := rcSeed(t)
	e.resetMarkers()
	numberMoved := e.mkLinked(1, "redirected to another number", "")
	nodeMoved := e.mkLinked(2, "number reused", "")
	same := e.mkLinked(3, "same issue", "")
	noNode := e.mkLinked(4, "no stored node id", "")
	e.exec(`UPDATE github_issue_link SET link_state = 'INACCESSIBLE' WHERE work_item_id = ANY($1::uuid[])`, []string{numberMoved, nodeMoved, same, noNode})
	e.exec(`UPDATE github_issue_link SET node_id = NULL WHERE work_item_id = $1::uuid`, noNode)

	eng := &fakeSyncEng{}
	eng.detail = func(_, _ string, n int) (engineeringentity.IssueDetail, error) {
		d := engineeringentity.IssueDetail{Number: n, NodeID: "I_rc" + string(rune('0'+n)), Title: "read back", State: "open", Labels: []string{"Origin/CS"}, UpdatedAt: "2026-11-09T10:00:00Z"}
		switch n {
		case 1:
			d.Number = 900 // GitHub redirected to the transferred issue
		case 2:
			d.NodeID = "I_other" // the number now belongs to another issue
		case 4:
			d.NodeID = "I_anything"
		}
		return d, nil
	}
	resps := e.runAll(e.service(eng), 0)
	recovered := 0
	for _, r := range resps {
		recovered += r.LinksRecovered
	}
	if recovered != 2 {
		t.Errorf("linksRecovered = %d, want 2 (the same issue, and the link with no node id)", recovered)
	}
	for _, id := range []string{numberMoved, nodeMoved} {
		if l := e.link(id); l.LinkState != "TRANSFERRED" {
			t.Errorf("a different issue: link state %s, want TRANSFERRED", l.LinkState)
		}
		if sub := e.subject(id); sub == "read back" {
			t.Errorf("the other issue's snapshot was applied to %s", id)
		}
	}
	for _, id := range []string{same, noNode} {
		if e.link(id).LinkState != "ACTIVE" || e.subject(id) != "read back" {
			t.Errorf("the same issue: link %+v subject %q", e.link(id), e.subject(id))
		}
	}
}

// A webhook that changed the link while it was being read is not overwritten.
func TestProductDiscussionReconcileReview_ConcurrentStateChangeIsNotOverwritten(t *testing.T) {
	e := rcSeed(t)
	e.resetMarkers()
	deleted := e.mkLinked(1, "deleted meanwhile", "")
	e.exec(`UPDATE github_issue_link SET link_state = 'INACCESSIBLE' WHERE work_item_id = $1::uuid`, deleted)
	eng := &fakeSyncEng{}
	eng.detail = func(_, _ string, n int) (engineeringentity.IssueDetail, error) {
		e.exec(`UPDATE github_issue_link SET link_state = 'DELETED' WHERE work_item_id = $1::uuid`, deleted)
		return engineeringentity.IssueDetail{Number: n, NodeID: "I_rc1", Title: "must not land", State: "open", UpdatedAt: "2026-11-09T10:00:00Z"}, nil
	}
	resps := e.runAll(e.service(eng), 0)
	for _, r := range resps {
		if r.LinksRecovered != 0 {
			t.Errorf("a link another writer changed was counted recovered: %+v", r)
		}
	}
	if e.link(deleted).LinkState != "DELETED" || e.subject(deleted) == "must not land" {
		t.Errorf("the concurrent change was overwritten: %+v subject %q", e.link(deleted), e.subject(deleted))
	}
	// The repository's compare-and-set, directly.
	ok, err := e.repo.SetLinkStateIf(e.ctx, deleted, "INACCESSIBLE", "ACTIVE")
	if err != nil || ok {
		t.Errorf("SetLinkStateIf on a link in another state = %v, %v", ok, err)
	}
}

// A link whose comments reach the page cap is stamped, counted failed once and not read every hour.
func TestProductDiscussionReconcileReview_PageCapBacksOffTheLink(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	pages := 0
	eng := commentsEng(func(_, page int) ([]engineeringentity.IssueComment, error) {
		pages++
		out := make([]engineeringentity.IssueComment, reconcileCommentPageSize)
		for i := range out {
			out[i] = rcComment(int64(page*1000+i+1), "octo", "b", "2026-11-18T10:00:00Z", "")
		}
		return out, nil
	})
	eng.detail = func(_, _ string, n int) (engineeringentity.IssueDetail, error) {
		return engineeringentity.IssueDetail{Number: n, NodeID: "I_rc1", Title: "t", State: "open", Labels: []string{"Origin/CS"}, UpdatedAt: "2026-11-09T10:00:00Z"}, nil
	}
	svc := e.service(eng)
	resp := e.run(svc)
	if resp.Failed != 1 || pages != reconcileMaxCommentPages {
		t.Fatalf("run 1: %+v after %d pages, want failed 1 after %d", resp, pages, reconcileMaxCommentPages)
	}
	if e.scalar(`SELECT (first_response_checked_on IS NOT NULL)::text FROM github_issue_link WHERE work_item_id = $1::uuid`, wi) != "true" {
		t.Fatal("the link was not stamped")
	}
	resp = e.run(svc)
	if resp.Failed != 0 || pages != reconcileMaxCommentPages {
		t.Errorf("run 2: %+v after %d pages, want the link left alone", resp, pages)
	}
	e.exec(`UPDATE github_issue_link SET first_response_checked_on = NOW() - interval '25 hours' WHERE work_item_id = $1::uuid`, wi)
	e.run(svc)
	if pages != 2*reconcileMaxCommentPages {
		t.Errorf("a link not read for 25 hours was not read again (%d pages)", pages)
	}
}

// The history of a link that sits on a board is that board's, never another board's.
func TestProductDiscussionReconcileReview_HistoryUsesTheLinksOwnBoard(t *testing.T) {
	e := rcSeed(t)
	e.exec(`INSERT INTO product_repo_mapping (created_by, updated_by, product_name, abbreviation, owner, repository, github_label, board_project_number)
	        VALUES ('test', 'test', $1, 'rcn-b2', $2, $3, 'product/rcnb2', 99)`, rcProduct+" Second", rcOwner, rcRepo)
	t.Cleanup(func() {
		_, _ = e.pool.Exec(e.ctx, `DELETE FROM product_repo_mapping WHERE product_name LIKE $1`, rcProduct+"%")
	})
	onHigher := e.mkLinked(1, "on the higher board", "Open")
	noBoard := e.mkLinked(2, "no board yet", "")
	e.exec(`UPDATE github_issue_link SET board_project_number = 99, status_history_checked_on = NULL WHERE work_item_id = $1::uuid`, onHigher)
	e.exec(`UPDATE github_issue_link SET status_history_checked_on = NULL WHERE work_item_id = $1::uuid`, noBoard)
	t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	eng := &fakeSyncEng{}
	eng.history = func(n int) ([]engineeringentity.ProjectStatusHistory, error) {
		k := string(rune('0' + n))
		return []engineeringentity.ProjectStatusHistory{
			{ProjectNumber: rcBoard, CurrentStatus: strp("Low board"), Changes: []engineeringentity.ProjectStatusChange{
				{EventNodeID: "low" + k, NewStatus: strp("Low board"), OccurredAt: t0.Format(time.RFC3339)}}},
			{ProjectNumber: 99, CurrentStatus: strp("High board"), Changes: []engineeringentity.ProjectStatusChange{
				{EventNodeID: "high" + k, NewStatus: strp("High board"), OccurredAt: t0.Add(time.Hour).Format(time.RFC3339)}}},
		}, nil
	}
	e.run(e.service(eng))

	keys := func(wi string) string {
		var parts []string
		for _, ev := range e.events(wi) {
			parts = append(parts, ev.Key)
		}
		return strings.Join(parts, ",")
	}
	if got := keys(onHigher); got != "high1" {
		t.Errorf("link on board 99: events %q, want only its own board's (high1)", got)
	}
	if l := e.link(onHigher); l.Board == nil || *l.Board != 99 {
		t.Errorf("board_project_number = %v, want 99 kept", l.Board)
	}
	// A link with no board falls back to today's choice (the lowest-numbered board).
	if got := keys(noBoard); got != "low2" {
		t.Errorf("link with no board: events %q, want the fallback board's (low2)", got)
	}
	if l := e.link(noBoard); l.Board == nil || *l.Board != rcBoard || l.Raw != "Low board" {
		t.Errorf("fallback link = %+v, want board %d and its column", l, rcBoard)
	}
}

// A late, repeated or capped run reports each command once; the links once per 23 hours.
func TestProductDiscussionReconcileReview_DurableAlertMarkers(t *testing.T) {
	e := rcSeed(t)
	wi := e.mkLinked(1, "commands", "")
	t.Cleanup(func() {
		_, _ = e.pool.Exec(e.ctx, `DELETE FROM github_command WHERE work_item_id = $1::uuid`, wi)
		_, _ = e.pool.Exec(e.ctx, `DELETE FROM product_discussion_sync_state`)
	})
	add := func(status, created, updated string) {
		e.exec(`INSERT INTO github_command (work_item_id, kind, payload, status, requested_by, created_on, updated_on)
		        VALUES ($1::uuid, 'ADD_COMMENT', '{"body":"x"}'::jsonb, $2, 'a@wso2.com', NOW() - $3::interval, NOW() - $4::interval)`, wi, status, created, updated)
	}
	counts := func() (int, int) {
		f, s, err := e.repo.CommandAlertCounts(e.ctx)
		if err != nil {
			e.t.Fatal(err)
		}
		return f, s
	}

	// A run three hours late: the marker is from 3 hours ago.
	e.resetMarkers()
	e.exec(`INSERT INTO product_discussion_sync_state (key, reported_on) VALUES ('command_alerts', NOW() - interval '3 hours')`)
	add("FAILED", "5 hours", "2 hours")    // failed within the gap: counted
	add("FAILED", "5 hours", "30 minutes") // counted
	add("FAILED", "5 hours", "4 hours")    // before the marker: reported by the run that moved it
	add("PENDING", "4 hours", "4 hours")   // its two-hour mark fell 2 hours ago: counted
	add("PENDING", "10 minutes", "10 minutes")
	add("PENDING", "6 hours", "6 hours") // its mark fell 4 hours ago: reported by the run before
	if f, s := counts(); f != 2 || s != 1 {
		t.Fatalf("late run: %d failed, %d stuck, want 2 and 1", f, s)
	}
	if f, s := counts(); f != 0 || s != 0 {
		t.Errorf("repeated run: %d failed, %d stuck, want 0 and 0", f, s)
	}
	if age := e.markerAge("command_alerts"); age != "0" && age != "1" {
		t.Errorf("the marker is %s s old, want it moved to now", age)
	}
	// A pending command whose two-hour mark fell after the marker is reported once, later.
	e.exec(`UPDATE product_discussion_sync_state SET reported_on = NOW() - interval '5 minutes' WHERE key = 'command_alerts'`)
	add("PENDING", "2 hours 1 minute", "2 hours 1 minute")
	if _, s := counts(); s != 1 {
		t.Errorf("a pending command whose mark fell in the window: %d stuck, want 1", s)
	}
	if _, s := counts(); s != 0 {
		t.Errorf("the same pending command reported twice")
	}

	// The marker never reaches back over 24 hours.
	e.exec(`DELETE FROM github_command WHERE work_item_id = $1::uuid`, wi)
	e.exec(`UPDATE product_discussion_sync_state SET reported_on = NOW() - interval '3 days' WHERE key = 'command_alerts'`)
	add("FAILED", "30 hours", "25 hours") // beyond the cap
	add("FAILED", "30 hours", "23 hours") // inside it
	if f, _ := counts(); f != 1 {
		t.Errorf("capped marker: %d failed, want 1", f)
	}

	// Links needing attention: once per 23 hours.
	e.resetMarkers()
	e.exec(`UPDATE github_issue_link SET link_state = 'INACCESSIBLE' WHERE work_item_id = $1::uuid`, wi)
	take := func() int {
		n, err := e.repo.TakeLinksNeedingAttention(e.ctx)
		if err != nil {
			e.t.Fatal(err)
		}
		return n
	}
	if n := take(); n < 1 {
		t.Fatalf("first report = %d, want the dead link counted", n)
	}
	if n := take(); n != 0 {
		t.Errorf("second report within 23 hours = %d, want 0", n)
	}
	e.exec(`UPDATE product_discussion_sync_state SET reported_on = NOW() - interval '24 hours' WHERE key = 'link_attention'`)
	if n := take(); n < 1 {
		t.Errorf("report after 24 hours = %d, want the count again", n)
	}
}

// The portal's own comment is posted by the bot account: it is matched to its command before the
// bot skip, is not a reply, and the adoption does not make the link read again next hour.
func TestProductDiscussionReconcileReview_BotAuthoredEchoIsAdoptedAndNotReadAgain(t *testing.T) {
	e := rcSeed(t)
	wi := e.openLink(1)
	cmd := pweCommand(t, e.pwhEnv, wi, "portal text", "PENDING", time.Minute)
	reads := 0
	eng := commentsEng(func(_, page int) ([]engineeringentity.IssueComment, error) {
		if page > 1 {
			return nil, nil
		}
		reads++
		return []engineeringentity.IssueComment{rcComment(9400001, "portal-app", "portal text", "2026-11-18T11:00:00Z", "")}, nil
	})
	svc := e.service(eng)
	svc.bots = botLoginSet([]string{"portal-app"})
	resp := e.run(svc)
	if resp.FirstResponsesSet != 0 || reads != 1 {
		t.Fatalf("run 1 = %+v reads %d", resp, reads)
	}
	if st, gid := e.command(cmd); st != "DELIVERED" || gid == nil || *gid != 9400001 {
		t.Errorf("command = %s %v, want adopted with the echo's id", st, gid)
	}
	if on, _, _ := e.firstResponse(wi); on != nil {
		t.Errorf("the portal's own comment set first_response_on=%v", on)
	}
	e.run(svc)
	if reads != 1 {
		t.Errorf("the link was read again after its own adoption (%d reads)", reads)
	}
	if e.scalar(`SELECT (first_response_checked_on >= content_changed_on)::text FROM github_issue_link WHERE work_item_id = $1::uuid`, wi) != "true" {
		t.Error("the watermark is older than the adoption's content_changed_on")
	}
}

// A mapping row padded with spaces does not let a link fall between the board and boardless phases.
func TestProductDiscussionReconcileReview_PaddedMappingRowStillCoversTheLink(t *testing.T) {
	e := rcSeed(t)
	e.exec(`UPDATE product_repo_mapping SET owner = ' ' || owner || ' ', repository = repository || '  ' WHERE product_name = $1`, rcProduct)
	wi := e.openLink(1)
	detailReads, commentReads := 0, 0
	eng := &fakeSyncEng{}
	eng.detail = func(_, _ string, n int) (engineeringentity.IssueDetail, error) {
		detailReads++
		return engineeringentity.IssueDetail{Number: n, NodeID: "I_rc1", Title: "t", State: "open", Labels: []string{"Origin/CS"}, UpdatedAt: "2026-11-09T10:00:00Z"}, nil
	}
	eng.comments = func(_, page int) ([]engineeringentity.IssueComment, error) {
		if page > 1 {
			return nil, nil
		}
		commentReads++
		return []engineeringentity.IssueComment{rcComment(9500001, "dana", "hello", "2026-11-18T10:00:00Z", "")}, nil
	}
	resp := e.run(e.service(eng))
	if detailReads != 1 || commentReads != 1 || resp.FirstResponsesSet != 1 {
		t.Errorf("detail reads %d, comment reads %d, %+v: the board phases must cover the link exactly once", detailReads, commentReads, resp)
	}
	if on, _, _ := e.firstResponse(wi); on == nil {
		t.Error("first_response_on was not set")
	}
}
