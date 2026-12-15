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

// The SME Git issue state (migration 0315) against a live PostgreSQL: what
// GitHub's webhooks said about an issue and its project board items, read
// back for the P0 calls' stop check. Skipped unless ENTITY_TEST_DATABASE_URL
// is set. It touches only its own fixtures.

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"
)

const (
	stateTeamID = "0f000000-0000-4000-8000-0000000005e4"
	stateRepo   = "example-org/sme-git-issue-state-it"
	stateNode   = "I_state_it_" // + issue number
)

func TestSMEGitIssueState(t *testing.T) {
	_, pool := newScheduleIntegrationRepo(t)
	ctx := WithCallerIdentity(context.Background(), SearchScope{Unrestricted: true, ViewerEmail: "fixture@example.com"})
	cleanup := func() {
		mustExec(t, pool, `DELETE FROM sme_git_issue_board_pending WHERE issue_node_id LIKE $1 || '%' OR issue_node_id LIKE 'I_not_ours%'`, stateNode)
		mustExec(t, pool, `DELETE FROM sme_git_issue_board_item WHERE issue_node_id LIKE $1 || '%' OR issue_node_id = 'I_not_ours'`, stateNode)
		mustExec(t, pool, `DELETE FROM sme_git_issue_state WHERE repository IN ($1, 'example-org/nobody-owns-it')`, stateRepo)
		mustExec(t, pool, `DELETE FROM sme_git_issue_team WHERE team_id = $1`, stateTeamID)
		mustExec(t, pool, `DELETE FROM team WHERE id = $1`, stateTeamID)
	}
	cleanup()
	t.Cleanup(cleanup)
	mustExec(t, pool, `
		INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
		VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', 'State IT', 'state-it', 'sme-state-it')`, stateTeamID)
	mustExec(t, pool, `
		INSERT INTO sme_git_issue_team (team_id, repository, created_by, updated_by)
		VALUES ($1, 'Example-Org/SME-Git-Issue-State-IT', 'fixture', 'fixture')`, stateTeamID)

	repo := NewSMEGitIssueStateRepository(NewScoped(pool))
	t0 := time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC)
	node := func(number int) string { return fmt.Sprintf("%s%d", stateNode, number) }
	issue := func(number int, state string, at time.Time, assignees ...string) SMEGitIssueObservation {
		return SMEGitIssueObservation{Repository: "Example-Org/SME-Git-Issue-State-IT", Number: number,
			NodeID: node(number), AuthorLogin: "filer", State: state, Assignees: assignees, UpdatedAt: at}
	}
	record := func(o SMEGitIssueObservation, wantOwned bool) {
		t.Helper()
		owned, err := repo.Record(ctx, o)
		if err != nil || owned != wantOwned {
			t.Fatalf("record %+v: owned %v, %v", o, owned, err)
		}
	}
	// status sets the board item's Status field to value.
	status := func(number int, item, value string, at time.Time) SMEGitIssueBoardObservation {
		return SMEGitIssueBoardObservation{ItemNodeID: item, IssueNodeID: node(number), ProjectNodeID: "PVT_board",
			UpdatedAt: at, Field: &SMEGitIssueBoardFieldChange{FieldNodeID: "PVTSSF_status", FieldName: "Status", Value: value}}
	}
	onBoard := func(number int, item string, removed bool, at time.Time) SMEGitIssueBoardObservation {
		return SMEGitIssueBoardObservation{ItemNodeID: item, IssueNodeID: node(number), ProjectNodeID: "PVT_board",
			UpdatedAt: at, Removed: &removed}
	}
	board := func(b SMEGitIssueBoardObservation, wantKnown bool) {
		t.Helper()
		known, err := repo.RecordBoard(ctx, b)
		if err != nil || known != wantKnown {
			t.Fatalf("record board %+v: known %v, %v", b, known, err)
		}
	}
	read := func(number int) (found, closed, inProgress, taken bool, takenBy string) {
		t.Helper()
		st, err := repo.Status(ctx, stateRepo, number)
		if err != nil {
			t.Fatalf("status #%d: %v", number, err)
		}
		return st.Found, st.Closed, st.InProgress, st.Taken, st.TakenBy
	}

	// Scenario: a repository no SME team owns writes nothing.
	o := issue(1, "open", t0)
	o.Repository = "example-org/nobody-owns-it"
	record(o, false)
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_state WHERE repository = 'example-org/nobody-owns-it'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("unowned rows %d, %v", n, err)
	}

	// Scenario: an issue never seen is not found.
	if found, _, _, _, _ := read(1); found {
		t.Fatal("unseen issue found")
	}

	// Scenario: a board event for an issue no SME repository has (the org
	// webhook sends every board) writes nothing.
	b := status(1, "PVTI_other", "In Progress", t0)
	b.IssueNodeID = "I_not_ours"
	board(b, false)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_board_item WHERE issue_node_id = 'I_not_ours'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows for another issue %d, %v", n, err)
	}

	// Scenario: assigned, then In Progress: taken, by the first assignee.
	record(issue(1, "open", t0, "sme-lead", "second"), true)
	if found, closed, ip, taken, _ := read(1); !found || closed || ip || taken {
		t.Fatalf("assigned only: found %v closed %v inProgress %v taken %v", found, closed, ip, taken)
	}
	board(status(1, "PVTI_1", "In Progress", t0.Add(time.Minute)), true)
	if _, _, ip, taken, by := read(1); !ip || !taken || by != "sme-lead" {
		t.Fatalf("assigned and in progress: inProgress %v taken %v by %q", ip, taken, by)
	}

	// Scenario: In Progress with no assignee is not taken; assigning it
	// later takes it. The option name is matched ignoring case and spaces.
	record(issue(2, "open", t0), true)
	board(status(2, "PVTI_2", "  in progress ", t0), true)
	if _, _, ip, taken, _ := read(2); !ip || taken {
		t.Fatalf("no assignee: inProgress %v taken %v", ip, taken)
	}
	record(issue(2, "open", t0.Add(time.Minute), "sme-lead"), true)
	if _, _, _, taken, _ := read(2); !taken {
		t.Fatal("not taken once assigned")
	}

	// Scenario: moved on from In Progress (or cleared) is no longer taken; a
	// late, older "In Progress" never puts it back. One with no updated_at
	// never replaces either.
	record(issue(3, "open", t0, "sme-lead"), true)
	board(status(3, "PVTI_3", "In Progress", t0.Add(time.Minute)), true)
	board(status(3, "PVTI_3", "WOC", t0.Add(3*time.Minute)), true)
	board(status(3, "PVTI_3", "In Progress", t0.Add(2*time.Minute)), true)
	board(status(3, "PVTI_3", "In Progress", time.Time{}), true)
	if _, _, ip, taken, _ := read(3); ip || taken {
		t.Fatalf("late in progress came back: inProgress %v taken %v", ip, taken)
	}
	board(status(3, "PVTI_3", "", t0.Add(4*time.Minute)), true)
	if _, _, ip, _, _ := read(3); ip {
		t.Fatal("cleared status still in progress")
	}

	// Scenario: the item deleted from the board no longer counts, and an
	// edit arriving after the deletion does not bring it back. A repeated
	// delivery changes nothing.
	record(issue(4, "open", t0, "sme-lead"), true)
	ip4 := status(4, "PVTI_4", "In Progress", t0.Add(time.Minute))
	board(ip4, true)
	board(ip4, true)
	board(onBoard(4, "PVTI_4", true, t0.Add(2*time.Minute)), true)
	board(ip4, true)
	if _, _, ip, taken, _ := read(4); ip || taken {
		t.Fatalf("deleted item still counts: inProgress %v taken %v", ip, taken)
	}

	// Scenario: archived, then restored: counts again; a late "created"
	// older than the archive does not restore it.
	record(issue(5, "open", t0, "sme-lead"), true)
	board(status(5, "PVTI_5", "In Progress", t0), true)
	board(onBoard(5, "PVTI_5", true, t0.Add(2*time.Minute)), true)
	board(onBoard(5, "PVTI_5", false, t0.Add(time.Minute)), true)
	if _, _, ip, _, _ := read(5); ip {
		t.Fatal("a late created restored an archived item")
	}
	board(onBoard(5, "PVTI_5", false, t0.Add(3*time.Minute)), true)
	if _, _, ip, taken, _ := read(5); !ip || !taken {
		t.Fatalf("restored item: inProgress %v taken %v", ip, taken)
	}

	// Scenario: on two boards, In Progress on either is enough.
	record(issue(6, "open", t0, "sme-lead"), true)
	board(status(6, "PVTI_6a", "Open", t0), true)
	other := status(6, "PVTI_6b", "In Progress", t0)
	other.ProjectNodeID = "PVT_other_board"
	board(other, true)
	if _, _, ip, taken, _ := read(6); !ip || !taken {
		t.Fatalf("two boards: inProgress %v taken %v", ip, taken)
	}

	// Scenario: a late, older issue delivery (the "unassigned" before the
	// "assigned") never puts back the old state; one with no updated_at
	// never replaces either. Closed, then reopened.
	record(issue(7, "open", t0.Add(2*time.Minute), "sme-lead"), true)
	record(issue(7, "open", t0.Add(time.Minute)), true)
	record(issue(7, "closed", time.Time{}), true)
	board(status(7, "PVTI_7", "In Progress", t0), true)
	if _, closed, _, taken, _ := read(7); closed || !taken {
		t.Fatalf("late delivery replaced the state: closed %v taken %v", closed, taken)
	}
	record(issue(7, "closed", t0.Add(3*time.Minute), "sme-lead"), true)
	if _, closed, _, _, _ := read(7); !closed {
		t.Fatal("not closed")
	}
	record(issue(7, "open", t0.Add(4*time.Minute), "sme-lead"), true)
	if _, closed, _, _, _ := read(7); closed {
		t.Fatal("still closed after reopening")
	}

	// Scenario: only the Status field takes the issue. Another field set to
	// "In Progress" (here Phase) while Status is Todo does not, whatever the
	// order; Status moving to In Progress then does. The field name is
	// matched ignoring case and spaces.
	field := func(number int, item, fieldID, name, value string, at time.Time) SMEGitIssueBoardObservation {
		b := status(number, item, value, at)
		b.Field.FieldNodeID, b.Field.FieldName = fieldID, name
		return b
	}
	record(issue(8, "open", t0, "sme-lead"), true)
	board(field(8, "PVTI_8", "PVTSSF_phase", "Phase", "In Progress", t0), true)
	board(status(8, "PVTI_8", "Todo", t0), true)
	if _, _, ip, taken, _ := read(8); ip || taken {
		t.Fatalf("another field took the issue: inProgress %v taken %v", ip, taken)
	}
	board(field(8, "PVTI_8", "PVTSSF_status", " status ", "In Progress", t0.Add(time.Minute)), true)
	if _, _, ip, taken, _ := read(8); !ip || !taken {
		t.Fatalf("status in progress: inProgress %v taken %v", ip, taken)
	}

	// Scenario: two issue snapshots with the same updated_at (GitHub's
	// timestamps are whole seconds) cannot be ordered, so neither replaces
	// the other outright: only the assignees both name are kept, and the
	// issue is closed only when both say so. In either delivery order an
	// unassign and an assign in one second leave it unassigned, so the calls
	// go on until a later delivery says otherwise. A repeated snapshot
	// changes nothing; a newer one replaces as before.
	t9 := t0.Add(10 * time.Minute)
	record(issue(9, "open", t0), true)
	board(status(9, "PVTI_9", "In Progress", t0), true)
	record(issue(9, "open", t9), true)
	record(issue(9, "open", t9, "sme-lead"), true)
	if _, _, _, taken, _ := read(9); taken {
		t.Fatal("unassign then a late same-second assign: taken")
	}
	record(issue(9, "open", t9.Add(time.Second), "sme-lead", "second"), true)
	record(issue(9, "open", t9.Add(time.Second)), true)
	if _, _, _, taken, _ := read(9); taken {
		t.Fatal("assign then a late same-second unassign: taken")
	}
	both := issue(9, "open", t9.Add(2*time.Second), "sme-lead", "second")
	record(both, true)
	record(both, true)
	if _, _, _, taken, by := read(9); !taken || by != "sme-lead" {
		t.Fatalf("repeated snapshot: taken %v by %q", taken, by)
	}
	record(issue(9, "open", t9.Add(2*time.Second), "second", "sme-lead"), true)
	if _, _, _, taken, by := read(9); !taken || by != "sme-lead" {
		t.Fatalf("same assignees in another order: taken %v by %q", taken, by)
	}
	record(issue(9, "closed", t9.Add(3*time.Second), "sme-lead"), true)
	record(issue(9, "open", t9.Add(3*time.Second), "sme-lead"), true)
	if _, closed, _, _, _ := read(9); closed {
		t.Fatal("closed and open in one second: closed")
	}
	record(issue(9, "closed", t9.Add(4*time.Second), "sme-lead"), true)
	if _, closed, _, _, _ := read(9); !closed {
		t.Fatal("a newer closed snapshot did not replace")
	}

	// Scenario: board events that arrive before the issue's first delivery
	// (GitHub does not deliver in order) are held, not dropped, and applied
	// in order once the issue is recorded: here an older In Progress arrives
	// after the newer WOC, so the item ends at WOC; a second item's In
	// Progress then takes the issue. Nothing reaches the board tables before
	// the issue is known, and nothing is held once it is.
	board(status(10, "PVTI_10a", "WOC", t0.Add(2*time.Minute)), false)
	board(status(10, "PVTI_10a", "In Progress", t0.Add(time.Minute)), false)
	board(status(10, "PVTI_10b", "In Progress", t0.Add(time.Minute)), false)
	board(onBoard(10, "PVTI_10b", false, t0), false)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_board_item WHERE issue_node_id = $1`, node(10)).Scan(&n); err != nil || n != 0 {
		t.Fatalf("board rows before the issue %d, %v", n, err)
	}
	record(issue(10, "open", t0, "sme-lead"), true)
	if _, _, ip, taken, _ := read(10); !ip || !taken {
		t.Fatalf("held board events not applied: inProgress %v taken %v", ip, taken)
	}
	var value string
	if err := pool.QueryRow(ctx, `SELECT value FROM sme_git_issue_board_value WHERE item_node_id = 'PVTI_10a'`).Scan(&value); err != nil || value != "WOC" {
		t.Fatalf("held events applied out of order: %q, %v", value, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_board_pending WHERE issue_node_id = $1`, node(10)).Scan(&n); err != nil || n != 0 {
		t.Fatalf("held rows left after the issue was recorded %d, %v", n, err)
	}
	board(status(10, "PVTI_10b", "Done", t0.Add(3*time.Minute)), true)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_board_pending WHERE issue_node_id = $1`, node(10)).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a known issue's event was held %d, %v", n, err)
	}

	// Scenario: an issue no SME repository has (the org webhook sends every
	// board) is only held, never written to the board tables, and what is
	// held goes once it is older than GitHub's redelivery window.
	held := status(1, "PVTI_not_ours_2", "In Progress", t0)
	held.IssueNodeID = "I_not_ours_2"
	board(held, false)
	mustExec(t, pool, `UPDATE sme_git_issue_board_pending SET created_on = NOW() - INTERVAL '4 days' WHERE issue_node_id = 'I_not_ours_2'`)
	fresh := status(1, "PVTI_not_ours_3", "In Progress", t0)
	fresh.IssueNodeID = "I_not_ours_3"
	board(fresh, false)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_board_pending WHERE issue_node_id = 'I_not_ours_2'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("expired held rows kept %d, %v", n, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_board_pending WHERE issue_node_id = 'I_not_ours_3'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("a fresh held row was not kept: %d, %v", n, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_board_item WHERE issue_node_id LIKE 'I_not_ours%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("another org issue reached the board tables %d, %v", n, err)
	}
}
