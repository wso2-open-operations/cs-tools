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

package repository

import (
	"errors"
	"testing"
	"time"
)

func TestRecordBoardStatus_SkipsMoveAlreadyRecordedFromTimeline(t *testing.T) {
	t0 := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	e := pdsSeed(t, "OPEN", pdsStr("OPEN"))
	// The move was recorded from the board's history, keyed by the timeline node id.
	e.event("IN_PROGRESS", "In Progress", StatusSourceReconcile, "timeline-node-"+e.wi, t0)

	for i, at := range []time.Time{t0, t0.Add(-time.Second)} {
		out, err := e.sync.RecordBoardStatus(e.ctx, BoardStatusParams{
			WorkItemID: e.wi, ProjectNumber: 1, ItemID: "item", RawStatus: "In Progress",
			DedupeKey: "pds-delivery-" + string(rune('a'+i)), Source: StatusSourceWebhook, Actor: "x", OccurredAt: at,
		})
		if err != nil {
			t.Fatal(err)
		}
		if out.Inserted || out.Applied || out.Adopted {
			t.Errorf("move at %s: outcome = %+v, want nothing written", at, out)
		}
		if n := len(e.events("")); n != 1 {
			t.Errorf("move at %s: %d status events, want 1", at, n)
		}
	}
}

// Two real moves into the same column within the tolerance are two moves: a
// card dragged away and straight back must not lose its return.
func TestRecordBoardStatus_ReturnToAColumnWithinTheToleranceIsRecorded(t *testing.T) {
	t0 := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	e := pdsSeed(t, "OPEN", pdsStr("OPEN"))
	moves := []struct {
		raw string
		at  time.Time
	}{{"In Progress", t0}, {"Open", t0.Add(20 * time.Second)}, {"In Progress", t0.Add(40 * time.Second)}}
	for i, m := range moves {
		out, err := e.sync.RecordBoardStatus(e.ctx, BoardStatusParams{
			WorkItemID: e.wi, ProjectNumber: 1, ItemID: "item", RawStatus: m.raw,
			DedupeKey: "pds-return-" + string(rune('a'+i)), Source: StatusSourceWebhook, Actor: "x", OccurredAt: m.at,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !out.Inserted || !out.Applied {
			t.Errorf("move %d to %q: outcome = %+v, want inserted and applied", i, m.raw, out)
		}
	}
	if n := len(e.events("")); n != 3 {
		t.Errorf("%d status events, want 3", n)
	}
}

// A timeline event does not hide a later move back to its column when another
// column lies in between.
func TestRecordBoardStatus_TimelineEventWithAnotherColumnBetweenDoesNotMatch(t *testing.T) {
	t0 := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	e := pdsSeed(t, "OPEN", pdsStr("OPEN"))
	e.event("IN_PROGRESS", "In Progress", StatusSourceReconcile, "timeline-a-"+e.wi, t0)
	e.event("OPEN", "Open", StatusSourceReconcile, "timeline-b-"+e.wi, t0.Add(20*time.Second))
	out, err := e.sync.RecordBoardStatus(e.ctx, BoardStatusParams{
		WorkItemID: e.wi, ProjectNumber: 1, ItemID: "item", RawStatus: "In Progress",
		DedupeKey: "pds-between", Source: StatusSourceWebhook, Actor: "x", OccurredAt: t0.Add(40 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Inserted || !out.Applied {
		t.Errorf("outcome = %+v, want inserted and applied", out)
	}
}

// pdsFirstResponse reads the link's first-response and content-changed columns.
func pdsFirstResponse(t *testing.T, e *pdsEnv) (on *time.Time, by *string, changed *time.Time) {
	t.Helper()
	if err := e.pool.QueryRow(e.ctx, `SELECT first_response_on, first_response_by, content_changed_on FROM github_issue_link WHERE work_item_id = $1::uuid`, e.wi).
		Scan(&on, &by, &changed); err != nil {
		t.Fatal(err)
	}
	return on, by, changed
}

func pdsCommentCount(t *testing.T, e *pdsEnv) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM comment WHERE work_item_id = $1::uuid`, e.wi).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A created comment sets first_response_on and _by; an older one lowers it (LEAST), a newer
// one does not; edited and deleted never move it but always stamp content_changed_on; no
// comment row is written.
func TestRecordComment_FirstResponseIsTheEarliestReplyAndNothingIsStored(t *testing.T) {
	e := pdsSeed(t, "OPEN", nil)
	t1 := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	reply := func(id int64, who string, at time.Time) *FirstResponseComment {
		return &FirstResponseComment{CommentID: id, Body: "b" + who, Author: who, CreatedOn: at}
	}
	out, err := e.sync.RecordComment(e.ctx, CommentDelivery{WorkItemID: e.wi, Reply: reply(1, "alice", t1)})
	if err != nil || !out.Changed || out.Echo {
		t.Fatalf("first reply: %+v %v", out, err)
	}
	on, by, changed := pdsFirstResponse(t, e)
	if on == nil || !on.Equal(t1) || by == nil || *by != "alice" || changed == nil {
		t.Fatalf("after the first reply: on=%v by=%v changed=%v", on, by, changed)
	}
	// A newer reply does not change it.
	if out, err = e.sync.RecordComment(e.ctx, CommentDelivery{WorkItemID: e.wi, Reply: reply(2, "bob", t1.Add(time.Hour))}); err != nil || out.Changed {
		t.Fatalf("newer reply: %+v %v", out, err)
	}
	// An older one lowers it, and the author follows.
	if out, err = e.sync.RecordComment(e.ctx, CommentDelivery{WorkItemID: e.wi, Reply: reply(3, "carol", t1.Add(-time.Hour))}); err != nil || !out.Changed {
		t.Fatalf("older reply: %+v %v", out, err)
	}
	if on, by, _ = pdsFirstResponse(t, e); !on.Equal(t1.Add(-time.Hour)) || *by != "carol" {
		t.Errorf("after the older reply: on=%v by=%v", on, *by)
	}
	// Edited / deleted (no Reply) stamp content_changed_on only.
	if _, err := e.pool.Exec(e.ctx, `UPDATE github_issue_link SET content_changed_on = NULL WHERE work_item_id = $1::uuid`, e.wi); err != nil {
		t.Fatal(err)
	}
	if out, err = e.sync.RecordComment(e.ctx, CommentDelivery{WorkItemID: e.wi}); err != nil || out.Changed {
		t.Fatalf("edited: %+v %v", out, err)
	}
	if on, by, changed = pdsFirstResponse(t, e); changed == nil || !on.Equal(t1.Add(-time.Hour)) || *by != "carol" {
		t.Errorf("after an edit: on=%v by=%v changed=%v", on, *by, changed)
	}
	if n := pdsCommentCount(t, e); n != 0 {
		t.Errorf("%d comment rows, want none", n)
	}
	// MarkContentChanged alone.
	if _, err := e.pool.Exec(e.ctx, `UPDATE github_issue_link SET content_changed_on = NULL WHERE work_item_id = $1::uuid`, e.wi); err != nil {
		t.Fatal(err)
	}
	if err := e.sync.MarkContentChanged(e.ctx, e.wi); err != nil {
		t.Fatal(err)
	}
	if _, _, changed = pdsFirstResponse(t, e); changed == nil {
		t.Error("MarkContentChanged did not stamp content_changed_on")
	}
}

// The echo of a portal comment never counts: by the command's recorded GitHub id, or by body
// against a pending ADD_COMMENT command, which is then marked DELIVERED with that id.
func TestRecordComment_EchoOfAPortalCommentDoesNotCount(t *testing.T) {
	e := pdsSeed(t, "OPEN", nil)
	if _, err := e.pool.Exec(e.ctx, `
		INSERT INTO github_command (work_item_id, kind, payload, status, requested_by, created_on)
		VALUES ($1::uuid, 'ADD_COMMENT', '{"body": "hello\r\nthere"}', 'PENDING', 'u@example.test', NOW() - interval '2 minutes'),
		       ($1::uuid, 'ADD_COMMENT', '{"body": "hello\r\nthere"}', 'PENDING', 'u@example.test', NOW() - interval '1 minute')`, e.wi); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	// (b) body match, line endings normalised: adopted, not a reply.
	out, err := e.sync.RecordComment(e.ctx, CommentDelivery{WorkItemID: e.wi, Reply: &FirstResponseComment{CommentID: 700, Body: "hello\nthere", Author: "somebody", CreatedOn: at}})
	if err != nil || !out.Echo || out.Changed {
		t.Fatalf("body echo: %+v %v", out, err)
	}
	if on, _, _ := pdsFirstResponse(t, e); on != nil {
		t.Errorf("first_response_on = %v after an echo, want NULL", on)
	}
	var st string
	if err := e.pool.QueryRow(e.ctx, `SELECT status || '/' || github_comment_id FROM github_command WHERE work_item_id = $1::uuid AND github_comment_id = 700`, e.wi).Scan(&st); err != nil || st != "DELIVERED/700" {
		t.Fatalf("adopted command = %q %v", st, err)
	}
	// Only the oldest matching command was adopted.
	var pending int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM github_command WHERE work_item_id = $1::uuid AND status = 'PENDING'`, e.wi).Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("pending commands = %d %v, want 1", pending, err)
	}
	// (a) the same comment id again (a redelivery with another delivery id, or a reconcile read).
	if out, err = e.sync.RecordComment(e.ctx, CommentDelivery{WorkItemID: e.wi, Reply: &FirstResponseComment{CommentID: 700, Body: "changed", Author: "somebody", CreatedOn: at}}); err != nil || !out.Echo {
		t.Fatalf("id echo: %+v %v", out, err)
	}
	// Another comment counts.
	if out, err = e.sync.RecordComment(e.ctx, CommentDelivery{WorkItemID: e.wi, Reply: &FirstResponseComment{CommentID: 701, Body: "real", Author: "dana", CreatedOn: at}}); err != nil || !out.Changed {
		t.Fatalf("real reply: %+v %v", out, err)
	}
}

// The delivery claim commits with the write; a second delivery with the same id is refused.
func TestRecordComment_DuplicateDeliveryIsRefused(t *testing.T) {
	e := pdsSeed(t, "OPEN", nil)
	ctx := WithDeliveryClaim(e.ctx, DeliveryClaim{ID: "pds-dup-" + e.wi, Event: "issue_comment", Action: "created"})
	d := CommentDelivery{WorkItemID: e.wi, Reply: &FirstResponseComment{CommentID: 1, Body: "x", Author: "a", CreatedOn: time.Now().UTC()}}
	if _, err := e.sync.RecordComment(ctx, d); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.pool.Exec(e.ctx, `DELETE FROM github_webhook_delivery WHERE delivery_id = $1`, "pds-dup-"+e.wi)
	})
	if _, err := e.sync.RecordComment(ctx, d); !errors.Is(err, ErrDeliverySeen) {
		t.Fatalf("second delivery: err = %v, want ErrDeliverySeen", err)
	}
}

// The reconcile pass candidate write: no delivery row, inactive links untouched.
func TestRecordFirstResponseCandidate_InactiveLinkWritesNothing(t *testing.T) {
	e := pdsSeed(t, "OPEN", nil)
	if err := e.sync.SetLinkState(e.ctx, e.wi, LinkStateDeleted); err != nil {
		t.Fatal(err)
	}
	out, err := e.rec.RecordFirstResponseCandidate(e.ctx, FirstResponseComment{WorkItemID: e.wi, CommentID: 5, Body: "x", Author: "a", CreatedOn: time.Now().UTC()})
	if err != nil || !out.Inactive || out.Changed {
		t.Fatalf("outcome = %+v %v", out, err)
	}
	if on, _, _ := pdsFirstResponse(t, e); on != nil {
		t.Errorf("first_response_on = %v on an inactive link", on)
	}
}
