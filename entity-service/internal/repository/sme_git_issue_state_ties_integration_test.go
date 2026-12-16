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
// in either order, a renamed Status field (and deliveries older than the
// rename), held events past their lifetime, and a draft item converted to an
// issue, before or after its own late edits. Every rule fails toward the calls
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
		mustExec(t, pool, `DELETE FROM sme_git_issue_board_field WHERE field_node_id LIKE 'PVTSSF_tie%'`)
		mustExec(t, pool, `DELETE FROM sme_git_issue_board_conversion WHERE item_node_id LIKE 'PVTI_tie%'`)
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
	// Each issue gets its own Status field: a field's name is the field's,
	// shared by every item on it, so one test's rename would reach the rest.
	field := func(n int, name, value string, at time.Time) SMEGitIssueBoardObservation {
		return SMEGitIssueBoardObservation{ItemNodeID: item(n), IssueNodeID: node(n), ProjectNodeID: "PVT_board",
			UpdatedAt: at, Field: &SMEGitIssueBoardFieldChange{FieldNodeID: fmt.Sprintf("PVTSSF_tie_status%d", n), FieldName: name, Value: value}}
	}
	renamed := func(n int, name string, at time.Time) SMEGitIssueBoardObservation {
		b := field(n, name, "Something", at)
		b.Field.RenameOnly = true
		return b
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
		board(renamed(6, "Stage", t0.Add(time.Second)))
		if taken(6) {
			t.Fatal("a field no longer named Status still takes the issue")
		}
	})

	t.Run("an In Progress on a field not named Status never takes the issue", func(t *testing.T) {
		assigned(7)
		other := field(7, "Priority", "In Progress", t0)
		other.Field.FieldNodeID = "PVTSSF_tie_priority"
		other.Field.RenameOnly = true
		board(other)
		if taken(7) {
			t.Fatal("an In Progress on a Priority field took the issue")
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

	t.Run("a delayed name older than the stored Status does not rename it", func(t *testing.T) {
		assigned(11)
		board(status(11, "In Progress", t0.Add(2*time.Second)))
		board(renamed(11, "Stage", t0.Add(time.Second)))
		if !taken(11) {
			t.Fatal("an older field name renamed a newer Status")
		}
	})

	t.Run("a delayed name older than a held Status does not rename it", func(t *testing.T) {
		board(status(12, "In Progress", t0.Add(2*time.Second))) // issue #12 not recorded yet: held
		board(renamed(12, "Stage", t0.Add(time.Second)))
		assigned(12)
		if !taken(12) {
			t.Fatal("an older field name renamed a held, newer Status")
		}
	})

	t.Run("a Status edit older than a rename does not bring the name back", func(t *testing.T) {
		assigned(13)
		board(status(13, "Todo", t0))
		board(renamed(13, "Stage", t0.Add(3*time.Second)))
		board(status(13, "In Progress", t0.Add(2*time.Second))) // delayed
		if taken(13) {
			t.Fatal("a Status edit made before the rename restored the Status name")
		}
		board(status(13, "In Progress", t0.Add(4*time.Second))) // renamed back, later
		if !taken(13) {
			t.Fatal("a Status edit newer than the rename did not count")
		}
	})

	t.Run("a rename and a Status edit at one second never read as In Progress, in either order", func(t *testing.T) {
		assigned(14)
		board(renamed(14, "Stage", t0)) // nothing stored for the field yet
		board(status(14, "In Progress", t0))
		if taken(14) {
			t.Fatal("rename then Status at one second: taken")
		}
		assigned(15)
		board(status(15, "In Progress", t0))
		board(renamed(15, "Stage", t0))
		if taken(15) {
			t.Fatal("Status then rename at one second: taken")
		}
	})

	t.Run("a draft edit that arrives after its conversion goes to the issue", func(t *testing.T) {
		assigned(16)
		conv := placed(16, false, t0.Add(2*time.Second))
		conv.Converted = true
		board(conv)
		late := status(16, "In Progress", t0.Add(time.Second))
		late.IssueNodeID, late.Draft = "", true
		board(late)
		if !taken(16) {
			t.Fatal("a draft edit delivered after the conversion was lost")
		}
	})

	t.Run("a late draft edit is held for a converted issue not yet recorded", func(t *testing.T) {
		conv := placed(17, false, t0.Add(2*time.Second))
		conv.Converted = true
		board(conv)
		late := status(17, "In Progress", t0.Add(time.Second))
		late.IssueNodeID, late.Draft = "", true
		board(late)
		assigned(17)
		if !taken(17) {
			t.Fatal("a late draft edit was not applied when its converted issue arrived")
		}
	})

	// Two items share one field, as every item on a board does. A value
	// changed while the field had another name must not come back as In
	// Progress when another item's edit names the field Status again.
	shared := func(n int, fieldID, name, value string, at time.Time) SMEGitIssueBoardObservation {
		b := field(n, name, value, at)
		b.Field.FieldNodeID = fieldID
		b.Field.RenameOnly = name != "Status"
		return b
	}

	t.Run("a value changed under another name is not brought back by a rename back to Status", func(t *testing.T) {
		const f = "PVTSSF_tie_shared18"
		assigned(18)
		assigned(19)
		board(shared(18, f, "Status", "In Progress", t0))
		board(shared(18, f, "Stage", "Todo", t0.Add(time.Second)))
		board(shared(19, f, "Status", "Todo", t0.Add(2*time.Second)))
		if taken(18) {
			t.Fatal("the value from before the rename came back when the field was Status again")
		}
	})

	t.Run("a newer value under another name, delivered first, is not undone by an older Status edit", func(t *testing.T) {
		const f = "PVTSSF_tie_shared22"
		assigned(22)
		assigned(23)
		board(shared(22, f, "Stage", "Todo", t0.Add(2*time.Second)))       // newer, nothing stored yet
		board(shared(22, f, "Status", "In Progress", t0.Add(time.Second))) // older, delayed
		board(shared(23, f, "Status", "Todo", t0.Add(3*time.Second)))      // the field is Status again
		if taken(22) {
			t.Fatal("an older In Progress outlived a newer value delivered before it")
		}
	})

	t.Run("a held value changed under another name is not brought back either", func(t *testing.T) {
		const f = "PVTSSF_tie_shared20"
		board(shared(20, f, "Status", "In Progress", t0)) // issue #20 not recorded yet: held
		board(shared(20, f, "Stage", "Todo", t0.Add(time.Second)))
		assigned(21)
		board(shared(21, f, "Status", "Todo", t0.Add(2*time.Second)))
		assigned(20)
		if taken(20) {
			t.Fatal("a held In Progress outlived a later value set under another name")
		}
	})
}
