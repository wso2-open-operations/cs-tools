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

// The board state's edge cases against a live PostgreSQL: equal-time edits
// in either order, a renamed Status field, held events past their lifetime,
// and a draft item converted to an issue. Every rule fails toward the calls
// going on. Skipped unless ENTITY_TEST_DATABASE_URL is set.

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"
)

const (
	tieTeamID = "0f000000-0000-4000-8000-0000000005e5"
	tieRepo   = "example-org/sme-git-issue-ties-it"
	tieNode   = "I_ties_it_" // + issue number
)

func TestSMEGitIssueStateTies(t *testing.T) {
	_, pool := newScheduleIntegrationRepo(t)
	ctx := WithCallerIdentity(context.Background(), SearchScope{Unrestricted: true, ViewerEmail: "fixture@example.com"})
	cleanup := func() {
		mustExec(t, pool, `DELETE FROM sme_git_issue_board_pending WHERE issue_node_id LIKE $1 || '%' OR item_node_id LIKE 'PVTI_tie%'`, tieNode)
		mustExec(t, pool, `DELETE FROM sme_git_issue_board_item WHERE issue_node_id LIKE $1 || '%'`, tieNode)
		mustExec(t, pool, `DELETE FROM sme_git_issue_state WHERE repository = $1`, tieRepo)
		mustExec(t, pool, `DELETE FROM sme_git_issue_team WHERE team_id = $1`, tieTeamID)
		mustExec(t, pool, `DELETE FROM team WHERE id = $1`, tieTeamID)
	}
	cleanup()
	t.Cleanup(cleanup)
	mustExec(t, pool, `
		INSERT INTO team (id, created_on, updated_on, created_by, updated_by, name, key, type)
		VALUES ($1, NOW(), NOW(), 'fixture', 'fixture', 'Ties IT', 'ties-it', 'sme-ties-it')`, tieTeamID)
	mustExec(t, pool, `
		INSERT INTO sme_git_issue_team (team_id, repository, created_by, updated_by)
		VALUES ($1, $2, 'fixture', 'fixture')`, tieTeamID, tieRepo)

	repo := NewSMEGitIssueStateRepository(NewScoped(pool))
	t0 := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	node := func(n int) string { return fmt.Sprintf("%s%d", tieNode, n) }
	item := func(n int) string { return fmt.Sprintf("PVTI_tie%d", n) }
	assigned := func(n int) {
		t.Helper()
		if _, err := repo.Record(ctx, SMEGitIssueObservation{Repository: tieRepo, Number: n, NodeID: node(n),
			AuthorLogin: "filer", State: "open", Assignees: []string{"sme-1"}, UpdatedAt: t0}); err != nil {
			t.Fatalf("record #%d: %v", n, err)
		}
	}
	field := func(n int, name, value string, at time.Time) SMEGitIssueBoardObservation {
		return SMEGitIssueBoardObservation{ItemNodeID: item(n), IssueNodeID: node(n), ProjectNodeID: "PVT_board",
			UpdatedAt: at, Field: &SMEGitIssueBoardFieldChange{FieldNodeID: "PVTSSF_status", FieldName: name, Value: value}}
	}
	status := func(n int, value string, at time.Time) SMEGitIssueBoardObservation {
		return field(n, "Status", value, at)
	}
	placed := func(n int, removed bool, at time.Time) SMEGitIssueBoardObservation {
		return SMEGitIssueBoardObservation{ItemNodeID: item(n), IssueNodeID: node(n), ProjectNodeID: "PVT_board",
			UpdatedAt: at, Removed: &removed}
	}
	board := func(b SMEGitIssueBoardObservation) {
		t.Helper()
		if _, err := repo.RecordBoard(ctx, b); err != nil {
			t.Fatalf("record board %+v: %v", b, err)
		}
	}
	taken := func(n int) bool {
		t.Helper()
		st, err := repo.Status(ctx, tieRepo, n)
		if err != nil {
			t.Fatalf("status #%d: %v", n, err)
		}
		return st.Taken
	}

	t.Run("equal-time Status edits that disagree never read as In Progress, in either order", func(t *testing.T) {
		assigned(1)
		board(status(1, "In Progress", t0))
		board(status(1, "Todo", t0))
		if taken(1) {
			t.Fatal("In Progress then Todo at one second: taken")
		}
		assigned(2)
		board(status(2, "Todo", t0))
		board(status(2, "In Progress", t0))
		if taken(2) {
			t.Fatal("Todo then In Progress at one second: taken")
		}
		// A strictly newer edit settles it.
		board(status(2, "In Progress", t0.Add(time.Second)))
		if !taken(2) {
			t.Fatal("a newer In Progress did not take the issue")
		}
	})

	t.Run("equal-time edits that agree keep their value", func(t *testing.T) {
		assigned(3)
		board(status(3, "In Progress", t0))
		board(status(3, "In Progress", t0))
		if !taken(3) {
			t.Fatal("the same value twice at one second lost In Progress")
		}
	})

	t.Run("an equal-time restore never puts back a removed item, in either order", func(t *testing.T) {
		assigned(4)
		board(status(4, "In Progress", t0))
		board(placed(4, true, t0.Add(time.Second)))
		board(placed(4, false, t0.Add(time.Second)))
		if taken(4) {
			t.Fatal("removed then restored at one second: taken")
		}
		assigned(5)
		board(status(5, "In Progress", t0))
		board(placed(5, false, t0.Add(time.Second)))
		board(placed(5, true, t0.Add(time.Second)))
		if taken(5) {
			t.Fatal("restored then removed at one second: taken")
		}
		// A strictly newer restore puts it back.
		board(placed(5, false, t0.Add(2*time.Second)))
		if !taken(5) {
			t.Fatal("a newer restore did not put the item back")
		}
	})

	t.Run("a renamed Status field stops counting at its next edit", func(t *testing.T) {
		assigned(6)
		board(status(6, "In Progress", t0))
		if !taken(6) {
			t.Fatal("not taken before the rename")
		}
		renamed := field(6, "Stage", "In Progress", t0.Add(time.Second))
		renamed.Field.RenameOnly = true
		board(renamed)
		if taken(6) {
			t.Fatal("a field no longer named Status still takes the issue")
		}
	})

	t.Run("an edit to a field never stored as Status writes nothing", func(t *testing.T) {
		assigned(7)
		other := field(7, "Priority", "In Progress", t0)
		other.Field.FieldNodeID = "PVTSSF_priority"
		other.Field.RenameOnly = true
		board(other)
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_board_value WHERE item_node_id = $1`, item(7)).Scan(&n); err != nil || n != 0 {
			t.Fatalf("values stored %d, %v", n, err)
		}
	})

	t.Run("a held event past its lifetime is not applied when the issue arrives", func(t *testing.T) {
		board(status(8, "In Progress", t0)) // issue #8 not recorded yet: held
		mustExec(t, pool, `UPDATE sme_git_issue_board_pending SET created_on = NOW() - interval '4 days' WHERE issue_node_id = $1`, node(8))
		assigned(8)
		if taken(8) {
			t.Fatal("a held event older than its lifetime was applied")
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM sme_git_issue_board_pending WHERE issue_node_id = $1`, node(8)).Scan(&n); err != nil || n != 0 {
			t.Fatalf("held rows left %d, %v", n, err)
		}
	})

	t.Run("a draft's Status carries over when it is converted to an issue", func(t *testing.T) {
		draft := status(9, "In Progress", t0)
		draft.IssueNodeID, draft.Draft = "", true
		board(draft)
		assigned(9)
		conv := placed(9, false, t0.Add(time.Second))
		conv.Converted = true
		board(conv)
		if !taken(9) {
			t.Fatal("the draft's In Progress did not carry over to the converted issue")
		}
	})

	t.Run("a draft converted before its issue is recorded carries over too", func(t *testing.T) {
		draft := status(10, "In Progress", t0)
		draft.IssueNodeID, draft.Draft = "", true
		board(draft)
		conv := placed(10, false, t0.Add(time.Second))
		conv.Converted = true
		board(conv)
		assigned(10)
		if !taken(10) {
			t.Fatal("the draft's In Progress was lost when the issue arrived after the conversion")
		}
	})
}
