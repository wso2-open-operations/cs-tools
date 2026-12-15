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

// The SME Git issue state recorder on the GitHub webhook: one test per
// scenario. It feeds GET /sme-git-issues/status, csm-notification-service's
// stop check for the P0 Git issue calls (assigned, and In Progress on a
// project board).

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type fakeStateRepo struct {
	owned, known bool
	err          error
	recorded     []repository.SMEGitIssueObservation
	board        []repository.SMEGitIssueBoardObservation
}

func (f *fakeStateRepo) Record(_ context.Context, o repository.SMEGitIssueObservation) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	f.recorded = append(f.recorded, o)
	return f.owned, nil
}

func (f *fakeStateRepo) RecordBoard(_ context.Context, b repository.SMEGitIssueBoardObservation) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	f.board = append(f.board, b)
	return f.known, nil
}

func (f *fakeStateRepo) Status(context.Context, string, int) (domain.SMEGitIssueStatus, error) {
	return domain.SMEGitIssueStatus{}, nil
}

var stateUpdatedAt = time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC)

const stateIssueNodeID = "I_issue42"

// stateIssue is an issues delivery for example-org/integration-repo#42,
// opened by "reporter" and assigned to "sme-lead".
func stateIssue(action string) Delivery {
	var p IssuePayload
	p.Action = action
	p.Issue.Number, p.Issue.State, p.Issue.NodeID = 42, "open", stateIssueNodeID
	p.Issue.User.Login = "reporter"
	p.Issue.Assignees = []github.User{{Login: "sme-lead"}}
	p.Issue.UpdatedAt = stateUpdatedAt
	p.Repository.Name, p.Repository.Owner.Login = "integration-repo", "example-org"
	return Delivery{ID: "d-" + action, Event: "issues", Payload: p}
}

// smeBoardItem is an organization webhook's projects_v2_item delivery for the
// issue's item on a board. fieldValue, when set, is the raw changes.field_value.
func smeBoardItem(action, fieldValue string) Delivery {
	var p IssuePayload
	p.Action = action
	p.ProjectsV2Item = &ProjectsV2Item{NodeID: "PVTI_item1", ProjectNodeID: "PVT_board1",
		ContentNodeID: stateIssueNodeID, ContentType: "Issue", UpdatedAt: stateUpdatedAt}
	if fieldValue != "" {
		var fv ProjectsV2FieldValueChange
		if err := json.Unmarshal([]byte(fieldValue), &fv); err != nil {
			panic(err)
		}
		p.Changes = &PayloadChanges{FieldValue: &fv}
	}
	return Delivery{ID: "b-" + action, Event: "projects_v2_item", Payload: p}
}

const statusToInProgress = `{"field_node_id":"PVTSSF_status","field_type":"single_select","field_name":"Status",
	"from":{"id":"o1","name":"Open"},"to":{"id":"o2","name":"In Progress"}}`

func newStateRig(repo *fakeStateRepo) (*innerSync, GithubSyncService) {
	inner := &innerSync{}
	return inner, WithSMEGitIssueStateRecorder(inner, repo)
}

// Scenario: an issue delivery records the issue as GitHub sent it -- node id,
// state, author, assignees, updated_at -- and the sync still gets the
// delivery, its outcome being the answer.
func TestSMEGitIssueStateRecorder_IssueDeliveryIsRecorded(t *testing.T) {
	repo := &fakeStateRepo{owned: true}
	inner, svc := newStateRig(repo)
	out, err := svc.HandleWebhook(context.Background(), stateIssue("assigned"))
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.recorded) != 1 {
		t.Fatalf("recorded %d, want 1", len(repo.recorded))
	}
	o := repo.recorded[0]
	if o.Repository != "example-org/integration-repo" || o.Number != 42 || o.NodeID != stateIssueNodeID ||
		o.State != "open" || o.AuthorLogin != "reporter" || len(o.Assignees) != 1 ||
		o.Assignees[0] != "sme-lead" || !o.UpdatedAt.Equal(stateUpdatedAt) {
		t.Fatalf("observation %+v", o)
	}
	if len(inner.deliveries) != 1 || out.Action != "inner" {
		t.Fatalf("issue sync got %v, outcome %+v", inner.deliveries, out)
	}
}

// Scenario: a closed issue is recorded closed.
func TestSMEGitIssueStateRecorder_ClosedIssue(t *testing.T) {
	repo := &fakeStateRepo{owned: true}
	_, svc := newStateRig(repo)
	d := stateIssue("closed")
	d.Payload.Issue.State = "closed"
	if _, err := svc.HandleWebhook(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if repo.recorded[0].State != "closed" {
		t.Fatalf("state %q", repo.recorded[0].State)
	}
}

// Scenario: an issue_comment delivery still records the issue it carries
// (its assignees may have changed); the comment itself takes nothing.
func TestSMEGitIssueStateRecorder_CommentDeliveryRecordsTheIssueOnly(t *testing.T) {
	repo := &fakeStateRepo{owned: true}
	_, svc := newStateRig(repo)
	d := stateIssue("created")
	d.Event = "issue_comment"
	if _, err := svc.HandleWebhook(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if len(repo.recorded) != 1 || repo.recorded[0].Number != 42 || len(repo.board) != 0 {
		t.Fatalf("recorded %+v, board %+v", repo.recorded, repo.board)
	}
}

// Scenario: a board item's Status moved to In Progress is recorded against
// the issue's node id, with the field and the option's name, ordered by the
// item's updated_at. The sync still gets the delivery (and skips it).
func TestSMEGitIssueStateRecorder_StatusEditIsRecorded(t *testing.T) {
	repo := &fakeStateRepo{known: true}
	inner, svc := newStateRig(repo)
	if _, err := svc.HandleWebhook(context.Background(), smeBoardItem("edited", statusToInProgress)); err != nil {
		t.Fatal(err)
	}
	if len(repo.board) != 1 {
		t.Fatalf("board %d, want 1", len(repo.board))
	}
	b := repo.board[0]
	if b.ItemNodeID != "PVTI_item1" || b.IssueNodeID != stateIssueNodeID || b.ProjectNodeID != "PVT_board1" ||
		b.Removed != nil || !b.UpdatedAt.Equal(stateUpdatedAt) || b.Field == nil ||
		b.Field.FieldNodeID != "PVTSSF_status" || b.Field.FieldName != "Status" || b.Field.Value != "In Progress" {
		t.Fatalf("board observation %+v field %+v", b, b.Field)
	}
	if len(inner.deliveries) != 1 {
		t.Fatalf("sync got %v", inner.deliveries)
	}
}

// Scenario: the value a single select moved to, in the shapes it may come
// in: an option object, a plain name, null (cleared). A field type that is
// not a single select, or an edit that carries no value at all, records
// nothing.
func TestSMEGitIssueStateRecorder_WhichFieldEditsCount(t *testing.T) {
	cases := []struct {
		name, fieldValue string
		record           bool
		value            string
		renameOnly       bool
	}{
		{"option object", statusToInProgress, true, "In Progress", false},
		{"plain name", `{"field_node_id":"F","field_type":"single_select","field_name":"Status","to":"In Progress"}`, true, "In Progress", false},
		{"cleared", `{"field_node_id":"F","field_type":"single_select","field_name":"Status","from":{"name":"In Progress"},"to":null}`, true, "", false},
		{"no field type, option object", `{"field_node_id":"F","field_name":"Status","to":{"name":"In Progress"}}`, true, "In Progress", false},
		// Only the Status field takes the issue: "Phase: In Progress" while
		// Status is still Todo must not stop the calls.
		{"status, any case and spaces", `{"field_node_id":"F","field_type":"single_select","field_name":" status ","to":{"name":"In Progress"}}`, true, "In Progress", false},
		// Another field's edit only carries its name (a renamed Status
		// field stops counting); the repository stores nothing new for it.
		{"another field", `{"field_node_id":"F","field_type":"single_select","field_name":"Phase","to":{"name":"In Progress"}}`, true, "In Progress", true},
		{"no field name", `{"field_node_id":"F","field_type":"single_select","to":{"name":"In Progress"}}`, false, "", false},
		{"a text field", `{"field_node_id":"F","field_type":"text","to":"In Progress"}`, false, "", false},
		{"no field type, plain text", `{"field_node_id":"F","to":"In Progress"}`, false, "", false},
		{"no value sent", `{"field_node_id":"F","field_type":"single_select"}`, false, "", false},
		{"no field id", `{"field_type":"single_select","to":{"name":"In Progress"}}`, false, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := &fakeStateRepo{known: true}
			_, svc := newStateRig(repo)
			if _, err := svc.HandleWebhook(context.Background(), smeBoardItem("edited", c.fieldValue)); err != nil {
				t.Fatal(err)
			}
			if !c.record {
				if len(repo.board) != 0 {
					t.Fatalf("recorded %+v", repo.board)
				}
				return
			}
			if len(repo.board) != 1 || repo.board[0].Field == nil || repo.board[0].Field.Value != c.value ||
				repo.board[0].Field.RenameOnly != c.renameOnly {
				t.Fatalf("board %+v, want value %q rename only %v", repo.board, c.value, c.renameOnly)
			}
		})
	}
}

// Scenario: the item leaving or coming back to the board. Deleted and
// archived remove it; restored, created and converted put it back; an edit
// with no field change and a reorder record nothing.
func TestSMEGitIssueStateRecorder_ItemOnAndOffTheBoard(t *testing.T) {
	cases := map[string]*bool{
		"deleted": ptrBool(true), "archived": ptrBool(true),
		"restored": ptrBool(false), "created": ptrBool(false), "converted": ptrBool(false),
		"reordered": nil, "edited": nil,
	}
	for action, want := range cases {
		t.Run(action, func(t *testing.T) {
			repo := &fakeStateRepo{known: true}
			_, svc := newStateRig(repo)
			if _, err := svc.HandleWebhook(context.Background(), smeBoardItem(action, "")); err != nil {
				t.Fatal(err)
			}
			if want == nil {
				if len(repo.board) != 0 {
					t.Fatalf("recorded %+v", repo.board)
				}
				return
			}
			if len(repo.board) != 1 || repo.board[0].Removed == nil || *repo.board[0].Removed != *want ||
				repo.board[0].Field != nil || repo.board[0].Converted != (action == "converted") {
				t.Fatalf("board %+v, want removed %v", repo.board, *want)
			}
		})
	}
}

func ptrBool(b bool) *bool { return &b }

// Scenario: a draft item's Status edit is recorded as a draft's (no issue
// yet), so it can carry over when the draft is converted; a draft's other
// actions record nothing.
func TestSMEGitIssueStateRecorder_DraftStatusEdit(t *testing.T) {
	draft := smeBoardItem("edited", statusToInProgress)
	draft.Payload.ProjectsV2Item.ContentType = "DraftIssue"
	draft.Payload.ProjectsV2Item.ContentNodeID = "DI_draft1"
	repo := &fakeStateRepo{}
	inner, svc := newStateRig(repo)
	if _, err := svc.HandleWebhook(context.Background(), draft); err != nil {
		t.Fatal(err)
	}
	if len(repo.board) != 1 || !repo.board[0].Draft || repo.board[0].IssueNodeID != "" ||
		repo.board[0].ItemNodeID != "PVTI_item1" || repo.board[0].Field == nil || repo.board[0].Field.Value != "In Progress" {
		t.Fatalf("board %+v", repo.board)
	}
	if len(inner.deliveries) != 1 {
		t.Fatalf("sync got %v", inner.deliveries)
	}
	for _, action := range []string{"created", "deleted", "archived", "reordered"} {
		d := smeBoardItem(action, "")
		d.Payload.ProjectsV2Item.ContentType = "DraftIssue"
		repo := &fakeStateRepo{}
		_, svc := newStateRig(repo)
		if _, err := svc.HandleWebhook(context.Background(), d); err != nil {
			t.Fatal(err)
		}
		if len(repo.board) != 0 {
			t.Fatalf("draft %s recorded %+v", action, repo.board)
		}
	}
}

// Scenario: a board item that is not an issue or a draft (a pull request),
// or one with no ids, records nothing and goes to the sync.
func TestSMEGitIssueStateRecorder_BoardItemNotAnIssue(t *testing.T) {
	pr := smeBoardItem("edited", statusToInProgress)
	pr.Payload.ProjectsV2Item.ContentType = "PullRequest"
	noContent := smeBoardItem("edited", statusToInProgress)
	noContent.Payload.ProjectsV2Item.ContentNodeID = ""
	noItem := smeBoardItem("edited", statusToInProgress)
	noItem.Payload.ProjectsV2Item.NodeID = ""
	missing := smeBoardItem("edited", statusToInProgress)
	missing.Payload.ProjectsV2Item = nil
	for name, d := range map[string]Delivery{"pull request": pr, "no content": noContent,
		"no item id": noItem, "no item": missing} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeStateRepo{known: true}
			inner, svc := newStateRig(repo)
			if _, err := svc.HandleWebhook(context.Background(), d); err != nil {
				t.Fatal(err)
			}
			if len(repo.board) != 0 || len(inner.deliveries) != 1 {
				t.Fatalf("recorded %+v, sync got %v", repo.board, inner.deliveries)
			}
		})
	}
}

// Scenario: a board event for an issue no SME repository has (the org
// webhook sends every board in the organization) is handed on; the
// repository writes nothing for it.
func TestSMEGitIssueStateRecorder_BoardItemOfAnotherIssue(t *testing.T) {
	repo := &fakeStateRepo{known: false}
	inner, svc := newStateRig(repo)
	if _, err := svc.HandleWebhook(context.Background(), smeBoardItem("edited", statusToInProgress)); err != nil {
		t.Fatal(err)
	}
	if len(inner.deliveries) != 1 {
		t.Fatalf("sync got %v", inner.deliveries)
	}
}

// Scenario: a delivery that is not about an issue (another event, no
// repository, no issue number) records nothing and goes to the sync.
func TestSMEGitIssueStateRecorder_NotAnIssue(t *testing.T) {
	noRepo := stateIssue("opened")
	noRepo.Payload.Repository.Owner.Login = ""
	noNumber := stateIssue("opened")
	noNumber.Payload.Issue.Number = 0
	push := stateIssue("opened")
	push.Event = "push"
	for name, d := range map[string]Delivery{"push": push, "no repository": noRepo, "no number": noNumber} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeStateRepo{owned: true}
			inner, svc := newStateRig(repo)
			if _, err := svc.HandleWebhook(context.Background(), d); err != nil {
				t.Fatal(err)
			}
			if len(repo.recorded) != 0 || len(repo.board) != 0 || len(inner.deliveries) != 1 {
				t.Fatalf("recorded %d/%d, sync got %v", len(repo.recorded), len(repo.board), inner.deliveries)
			}
		})
	}
}

// Scenario: a repository no SME team owns is handed on as it is (the
// repository writes nothing for it).
func TestSMEGitIssueStateRecorder_NotAnSMERepository(t *testing.T) {
	repo := &fakeStateRepo{owned: false}
	inner, svc := newStateRig(repo)
	if _, err := svc.HandleWebhook(context.Background(), stateIssue("opened")); err != nil {
		t.Fatal(err)
	}
	if len(inner.deliveries) != 1 {
		t.Fatalf("sync got %v", inner.deliveries)
	}
}

// Scenario: a write that fails, issue or board, fails the delivery before
// the sync runs, so it shows as failed on GitHub and a redelivery records it
// and syncs it then.
func TestSMEGitIssueStateRecorder_FailedWriteFailsTheDelivery(t *testing.T) {
	for name, d := range map[string]Delivery{"issue": stateIssue("assigned"), "board": smeBoardItem("edited", statusToInProgress)} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeStateRepo{err: errors.New("connection refused")}
			inner, svc := newStateRig(repo)
			if _, err := svc.HandleWebhook(context.Background(), d); err == nil {
				t.Fatal("want an error")
			}
			if len(inner.deliveries) != 0 {
				t.Fatalf("sync ran: %v", inner.deliveries)
			}
		})
	}
}

// Scenario: GitHub's redelivery of a delivery already recorded is recorded
// again (the repository's writes are idempotent) and handed on.
func TestSMEGitIssueStateRecorder_Redelivery(t *testing.T) {
	repo := &fakeStateRepo{owned: true, known: true}
	inner, svc := newStateRig(repo)
	for range 2 {
		if _, err := svc.HandleWebhook(context.Background(), smeBoardItem("edited", statusToInProgress)); err != nil {
			t.Fatal(err)
		}
	}
	if len(repo.board) != 2 || len(inner.deliveries) != 2 {
		t.Fatalf("recorded %d, sync got %v", len(repo.board), inner.deliveries)
	}
}

// Scenario: without a repository the sync is returned unwrapped.
func TestSMEGitIssueStateRecorder_NoRepository(t *testing.T) {
	inner := &innerSync{}
	if got := WithSMEGitIssueStateRecorder(inner, nil); got != GithubSyncService(inner) {
		t.Fatalf("got %T", got)
	}
}

// Scenario: the bodies as GitHub sends them (extra keys included: the
// organization, the installation, the option's colour) decode into the
// delivery payload, and the board edit and the issue are read from them.
func TestSMEGitIssueStateRecorder_DecodesGitHubBodies(t *testing.T) {
	const boardBody = `{"action":"edited",
	 "projects_v2_item":{"id":9001,"node_id":"PVTI_item1","project_node_id":"PVT_board1",
	   "content_node_id":"I_issue42","content_type":"Issue","creator":{"login":"someone","type":"User"},
	   "created_at":"2026-12-04T04:59:00Z","updated_at":"2026-12-04T05:00:00Z","archived_at":null},
	 "changes":{"field_value":{"field_node_id":"PVTSSF_status","field_type":"single_select","field_name":"Status",
	   "project_number":7,"from":{"id":"o1","name":"Open","color":"GRAY","description":""},
	   "to":{"id":"o2","name":"In Progress","color":"YELLOW","description":""}}},
	 "organization":{"login":"example-org","id":1},"sender":{"login":"sme-lead","type":"User"},
	 "installation":{"id":1,"node_id":"x"}}`
	const issueBody = `{"action":"assigned",
	 "issue":{"number":42,"node_id":"I_issue42","title":"t","state":"open","updated_at":"2026-12-04T05:00:00Z",
	   "user":{"login":"reporter","type":"User"},"assignees":[{"login":"sme-lead","type":"User"}],"labels":[]},
	 "assignee":{"login":"sme-lead"},
	 "repository":{"name":"integration-repo","owner":{"login":"example-org"}},"sender":{"login":"x"}}`
	decode := func(event, body string) Delivery {
		var p IssuePayload
		if err := json.Unmarshal([]byte(body), &p); err != nil {
			t.Fatalf("%s: %v", event, err)
		}
		return Delivery{ID: "raw-" + event, Event: event, Payload: p}
	}
	repo := &fakeStateRepo{owned: true, known: true}
	_, svc := newStateRig(repo)
	for _, d := range []Delivery{decode("issues", issueBody), decode("projects_v2_item", boardBody)} {
		if _, err := svc.HandleWebhook(context.Background(), d); err != nil {
			t.Fatal(err)
		}
	}
	if len(repo.recorded) != 1 || repo.recorded[0].NodeID != stateIssueNodeID || len(repo.recorded[0].Assignees) != 1 {
		t.Fatalf("issue %+v", repo.recorded)
	}
	if len(repo.board) != 1 || repo.board[0].IssueNodeID != stateIssueNodeID || repo.board[0].Field == nil ||
		repo.board[0].Field.Value != "In Progress" || !repo.board[0].UpdatedAt.Equal(stateUpdatedAt) {
		t.Fatalf("board %+v", repo.board)
	}
}
