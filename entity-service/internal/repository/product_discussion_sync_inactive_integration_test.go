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

// A webhook writer re-checks link_state after taking the link lock: a link a concurrent delivery
// moved off ACTIVE between the service's lookup and the write is left alone, whatever the writer.
// Skipped without ENTITY_TEST_DATABASE_URL.
func TestWebhookWriters_LinkNoLongerActiveWritesNothing(t *testing.T) {
	e := pdsSeed(t, "OPEN", pdsStr("OPEN"))
	if _, err := e.pool.Exec(e.ctx, `UPDATE github_issue_link SET link_state = 'DELETED' WHERE work_item_id = $1::uuid`, e.wi); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := e.sync.ApplyIssueSnapshot(e.ctx, IssueSnapshot{WorkItemID: e.wi, Title: "changed", State: "CLOSED",
		RecordStateEvent: true, DedupeKey: "inactive-1", OccurredAt: now, UpdatedOn: &now, ClosedOn: &now}); !errors.Is(err, ErrProductDiscussionLinkInactive) {
		t.Errorf("ApplyIssueSnapshot err = %v, want ErrProductDiscussionLinkInactive", err)
	}
	if _, err := e.sync.RecordBoardStatus(e.ctx, BoardStatusParams{WorkItemID: e.wi, RawStatus: "In Progress", OccurredAt: now, DedupeKey: "inactive-2"}); !errors.Is(err, ErrProductDiscussionLinkInactive) {
		t.Errorf("RecordBoardStatus err = %v, want ErrProductDiscussionLinkInactive", err)
	}
	if err := e.sync.RecordBoardItem(e.ctx, e.wi, "item-1", 2); !errors.Is(err, ErrProductDiscussionLinkInactive) {
		t.Errorf("RecordBoardItem err = %v, want ErrProductDiscussionLinkInactive", err)
	}
	if _, err := e.sync.RecordComment(e.ctx, CommentDelivery{WorkItemID: e.wi}); !errors.Is(err, ErrProductDiscussionLinkInactive) {
		t.Errorf("RecordComment err = %v, want ErrProductDiscussionLinkInactive", err)
	}
	var state string
	var board, item *string
	var content *time.Time
	if err := e.pool.QueryRow(e.ctx, `SELECT github_state, board_status, board_item_id, content_changed_on FROM github_issue_link WHERE work_item_id = $1::uuid`, e.wi).
		Scan(&state, &board, &item, &content); err != nil {
		t.Fatal(err)
	}
	if state != "OPEN" || board == nil || *board != "OPEN" || item != nil || content != nil {
		t.Errorf("link changed: state=%s board=%v item=%v content=%v", state, board, item, content)
	}
	if evs := e.events(""); len(evs) != 0 {
		t.Errorf("status events written: %+v", evs)
	}
	var subject string
	if err := e.pool.QueryRow(e.ctx, `SELECT subject FROM work_item WHERE id = $1::uuid`, e.wi).Scan(&subject); err != nil || subject != "pds seed" {
		t.Errorf("subject = %q err=%v", subject, err)
	}
}
