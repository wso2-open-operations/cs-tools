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
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// A portal comment's echo (the issue_comment created delivery for the comment the
// worker posted) is the portal's own: it never counts as the issue's first response, and
// the command that posted it is marked DELIVERED with the GitHub comment id.

// pweCommand queues an ADD_COMMENT command with the given body and status.
func pweCommand(t *testing.T, e *pwhEnv, wi, body, status string, createdAgo time.Duration) string {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"body": body})
	var id string
	if err := e.pool.QueryRow(e.ctx, `
		INSERT INTO github_command (work_item_id, kind, payload, status, requested_by, created_on)
		VALUES ($1::uuid, 'ADD_COMMENT', $2::jsonb, $3, 'a@wso2.com', NOW() - $4::interval) RETURNING id::TEXT`,
		wi, payload, status, createdAgo.String()).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *pwhEnv) command(id string) (status string, githubID *int64) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.ctx, `SELECT status, github_comment_id FROM github_command WHERE id = $1::uuid`, id).Scan(&status, &githubID); err != nil {
		e.t.Fatal(err)
	}
	return
}

func pwhCommentBody(t *testing.T, d pwhDelivery) string {
	t.Helper()
	var p struct {
		Comment struct {
			Body string `json:"body"`
		} `json:"comment"`
	}
	if err := json.Unmarshal(d.Raw, &p); err != nil {
		t.Fatal(err)
	}
	return p.Comment.Body
}

// With an empty bot list (the guard that would drop a portal-account comment is absent) the
// echo of a pending or failed command is recognised by its body: it does not count, the
// command is DELIVERED with the comment id, and no comment is stored.
func TestProductDiscussionWebhookIntegration_PortalCommentEchoDoesNotCountAndAdoptsTheCommand(t *testing.T) {
	for _, tc := range []struct{ name, status string }{{"pending command", "PENDING"}, {"failed command", "FAILED"}} {
		t.Run(tc.name, func(t *testing.T) {
			e := pwhSeed(t)
			echo := pwhFixture(t, "28") // issue_comment created on wi2, comment id 6939407244
			// Line endings differ: GitHub may return CRLF for what was sent with LF.
			cmd := pweCommand(t, e, e.wi2, strings.ReplaceAll(pwhCommentBody(t, echo), "\n", "\r\n"), tc.status, time.Minute)
			svc := e.front(e.old)
			e.ok(svc, echo)
			if on, _, changed := e.firstResponse(e.wi2); on != nil || changed == nil {
				t.Errorf("the echo set first_response_on=%v (content_changed_on=%v), want NULL and stamped", on, changed)
			}
			if st, gid := e.command(cmd); st != "DELIVERED" || gid == nil || *gid != 6939407244 {
				t.Errorf("command = %s %v", st, gid)
			}
			e.noContent(e.wi2)
			// The same echo again (another delivery) is recognised by the comment id now.
			e.ok(svc, echo.mutate(t, "pwh-echo-again", func(map[string]any) {}))
			if on, _, _ := e.firstResponse(e.wi2); on != nil {
				t.Errorf("the repeated echo set first_response_on=%v", on)
			}
			// The worker has nothing to do for it: it is delivered, not due.
			repo := repository.NewGitHubCommandRepository(repository.NewScoped(e.pool))
			cmds, _ := repo.ClaimDue(e.ctx, 10)
			for _, c := range cmds {
				if c.ID == cmd {
					t.Error("an adopted command was claimed again")
				}
			}
		})
	}
}

// A comment whose id a command already carries is the portal's own, whatever its body says
// (the worker delivered it and recorded the id before the webhook arrived).
func TestProductDiscussionWebhookIntegration_CommentWithACommandsGitHubIdDoesNotCount(t *testing.T) {
	e := pwhSeed(t)
	cmd := pweCommand(t, e, e.wi2, "the text that was sent", "DELIVERED", time.Minute)
	if _, err := e.pool.Exec(e.ctx, `UPDATE github_command SET github_comment_id = 6939407244 WHERE id = $1::uuid`, cmd); err != nil {
		t.Fatal(err)
	}
	e.ok(e.front(e.old), pwhFixture(t, "28"))
	if on, _, _ := e.firstResponse(e.wi2); on != nil {
		t.Errorf("a comment carrying a command's GitHub id set first_response_on=%v", on)
	}
	// A command of another work item does not make it an echo here.
	e2 := pwhSeed(t)
	cmd2 := pweCommand(t, e2, e2.wi1, "x", "DELIVERED", time.Minute)
	if _, err := e2.pool.Exec(e2.ctx, `UPDATE github_command SET github_comment_id = 6939407244 WHERE id = $1::uuid`, cmd2); err != nil {
		t.Fatal(err)
	}
	e2.ok(e2.front(e2.old), pwhFixture(t, "28"))
	if on, _, _ := e2.firstResponse(e2.wi2); on == nil {
		t.Error("another work item's command suppressed a real reply")
	}
}

func TestProductDiscussionWebhookIntegration_DifferentCommentStillCountsAndLeavesThePendingCommand(t *testing.T) {
	e := pwhSeed(t)
	cmd := pweCommand(t, e, e.wi2, "a different body", "PENDING", time.Minute)
	e.ok(e.front(e.old), pwhFixture(t, "28"))
	if on, _, _ := e.firstResponse(e.wi2); on == nil {
		t.Error("a comment with another body did not count")
	}
	if st, gid := e.command(cmd); st != "PENDING" || gid != nil {
		t.Errorf("a command adopted a comment with another body: %s %v", st, gid)
	}
}

// Two pending commands with one body: the oldest is adopted by the first echo, the next by the
// second; a third comment with that body counts.
func TestProductDiscussionWebhookIntegration_OldestMatchingCommandIsAdoptedFirst(t *testing.T) {
	e := pwhSeed(t)
	echo := pwhFixture(t, "28")
	body := pwhCommentBody(t, echo)
	older := pweCommand(t, e, e.wi2, body, "PENDING", 2*time.Minute)
	newer := pweCommand(t, e, e.wi2, body, "PENDING", time.Minute)
	svc := e.front(e.old)
	e.ok(svc, pwhCommentCreated(t, "pwh-echo-1", 8000000001, "someone", "2026-11-17T05:22:37Z").mutate(t, "pwh-echo-1", func(m map[string]any) { m["comment"].(map[string]any)["body"] = body }))
	if st, gid := e.command(older); st != "DELIVERED" || gid == nil || *gid != 8000000001 {
		t.Errorf("older = %s %v", st, gid)
	}
	if st, _ := e.command(newer); st != "PENDING" {
		t.Errorf("newer = %s, want PENDING", st)
	}
	e.ok(svc, pwhCommentCreated(t, "pwh-echo-2", 8000000002, "someone", "2026-11-17T05:22:38Z").mutate(t, "pwh-echo-2", func(m map[string]any) { m["comment"].(map[string]any)["body"] = body }))
	if st, gid := e.command(newer); st != "DELIVERED" || gid == nil || *gid != 8000000002 {
		t.Errorf("newer = %s %v", st, gid)
	}
	if on, _, _ := e.firstResponse(e.wi2); on != nil {
		t.Errorf("echoes set first_response_on=%v", on)
	}
	e.ok(svc, pwhCommentCreated(t, "pwh-echo-3", 8000000003, "someone", "2026-11-17T05:22:39Z").mutate(t, "pwh-echo-3", func(m map[string]any) { m["comment"].(map[string]any)["body"] = body }))
	if on, _, _ := e.firstResponse(e.wi2); on == nil {
		t.Error("a third comment with the same body (no command left) did not count")
	}
}

// pweDeliveredCommand queues an ADD_COMMENT for body and completes it the way the worker
// does: DELIVERED with the given GitHub comment id, body and text removed, the body hash kept.
func pweDeliveredCommand(t *testing.T, e *pwhEnv, wi, body string, githubID int64) string {
	t.Helper()
	id := pweCommand(t, e, wi, body, "DELIVERED", time.Minute)
	if _, err := e.pool.Exec(e.ctx, `
		UPDATE github_command
		   SET github_comment_id = $2,
		       payload = jsonb_build_object('bodySha256', encode(sha256(convert_to(replace(payload->>'body', E'\r\n', E'\n'), 'UTF8')), 'hex'))
		 WHERE id = $1::uuid`, id, githubID); err != nil {
		t.Fatal(err)
	}
	return id
}

// A retried command may have posted its comment twice. The second copy (another comment
// id, the same body) is the portal's too: the hash kept in the payload of a delivered command
// recognises it, whatever the command's status. A different body is a real reply.
func TestProductDiscussionWebhookIntegration_SecondCopyOfADeliveredPortalCommentDoesNotCount(t *testing.T) {
	e := pwhSeed(t)
	echo := pwhFixture(t, "28") // comment id 6939407244 on wi2
	cmd := pweDeliveredCommand(t, e, e.wi2, pwhCommentBody(t, echo), 111)
	e.ok(e.front(e.old), echo)
	if on, _, changed := e.firstResponse(e.wi2); on != nil || changed == nil {
		t.Errorf("the second copy set first_response_on=%v (content_changed_on=%v)", on, changed)
	}
	if st, gid := e.command(cmd); st != "DELIVERED" || gid == nil || *gid != 111 {
		t.Errorf("the hash match changed the command: %s %v", st, gid)
	}

	other := pwhSeed(t)
	pweDeliveredCommand(t, other, other.wi2, "a different body", 112)
	other.ok(other.front(other.old), pwhFixture(t, "28"))
	if on, _, _ := other.firstResponse(other.wi2); on == nil {
		t.Error("a comment with another body than the delivered command's did not count")
	}
}

// The reconcile's first-response pass applies the same rule.
func TestProductDiscussionReconcile_SecondCopyOfADeliveredPortalCommentIsAnEcho(t *testing.T) {
	e := pwhSeed(t)
	pweDeliveredCommand(t, e, e.wi2, "the portal text", 113)
	repo := repository.NewProductDiscussionRepository(repository.NewScoped(e.pool)).(interface {
		RecordFirstResponseCandidate(context.Context, repository.FirstResponseComment) (repository.FirstResponseOutcome, error)
	})
	out, err := repo.RecordFirstResponseCandidate(e.ctx, repository.FirstResponseComment{
		WorkItemID: e.wi2, CommentID: 900001, Body: "the portal text", Author: "someone", CreatedOn: time.Now()})
	if err != nil || !out.Echo || out.Changed {
		t.Fatalf("second copy: %+v %v", out, err)
	}
	out, err = repo.RecordFirstResponseCandidate(e.ctx, repository.FirstResponseComment{
		WorkItemID: e.wi2, CommentID: 900002, Body: "a real reply", Author: "someone", CreatedOn: time.Now()})
	if err != nil || out.Echo || !out.Changed {
		t.Fatalf("real reply: %+v %v", out, err)
	}
}

// The portal's own account's comment adopts a command whose post succeeded but whose
// answer was lost, so the retry does not post a second copy; it never counts as a reply.
func TestProductDiscussionWebhookIntegration_BotEchoAdoptsThePendingCommand(t *testing.T) {
	e := pwhSeed(t)
	svc := e.front(e.old, "test-user", "github-project-automation[bot]")
	c := pwhFixture(t, "08") // issue_comment on wi1 sent by a listed bot
	var p struct {
		Comment struct {
			ID int64 `json:"id"`
		} `json:"comment"`
	}
	if err := json.Unmarshal(c.Raw, &p); err != nil || p.Comment.ID == 0 {
		t.Fatalf("fixture comment id: %v", err)
	}

	// An edited or deleted comment from the bot only stamps content_changed_on.
	cmd := pweCommand(t, e, e.wi1, pwhCommentBody(t, c), "PENDING", time.Minute)
	for _, a := range []string{"edited", "deleted"} {
		d := c.mutate(t, "pwh-bot-echo-"+a, func(m map[string]any) { m["action"] = a })
		if out := e.ok(svc, d); out.Skipped == "" || e.claimed(d.ID) {
			t.Errorf("bot %s: %+v", a, out)
		}
		if st, gid := e.command(cmd); st != "PENDING" || gid != nil {
			t.Fatalf("a bot %s adopted the command: %s %v", a, st, gid)
		}
	}

	// A bot comment that matches no command changes nothing but content_changed_on.
	e.clearContentChanged(e.wi1)
	noMatch := c.mutate(t, "pwh-bot-nomatch", func(m map[string]any) { m["comment"].(map[string]any)["body"] = "matches nothing" })
	if out := e.ok(svc, noMatch); out.Skipped == "" {
		t.Errorf("no match: %+v", out)
	}
	if st, gid := e.command(cmd); st != "PENDING" || gid != nil {
		t.Fatalf("a non-matching bot comment changed the command: %s %v", st, gid)
	}
	if on, _, changed := e.firstResponse(e.wi1); on != nil || changed == nil {
		t.Errorf("no match: first_response_on=%v content_changed_on=%v", on, changed)
	}

	// The matching created comment adopts the command: same skip outcome, id recorded, payload cleaned.
	out := e.ok(svc, c)
	if out.Skipped != "comment was sent by the portal's own account" {
		t.Errorf("outcome = %+v", out)
	}
	if st, gid := e.command(cmd); st != "DELIVERED" || gid == nil || *gid != p.Comment.ID {
		t.Fatalf("command after the bot echo = %s %v", st, gid)
	}
	var hasBody, hasText, hasHash bool
	if err := e.pool.QueryRow(e.ctx, `SELECT payload ? 'body', payload ? 'text', payload ? 'bodySha256' FROM github_command WHERE id = $1::uuid`, cmd).Scan(&hasBody, &hasText, &hasHash); err != nil {
		t.Fatal(err)
	}
	if hasBody || hasText {
		t.Errorf("adopted payload still has body=%v text=%v", hasBody, hasText)
	}
	if on, _, _ := e.firstResponse(e.wi1); on != nil {
		t.Errorf("a bot echo set first_response_on=%v", on)
	}
	// The worker has nothing left to post for it.
	repo := repository.NewGitHubCommandRepository(repository.NewScoped(e.pool))
	cmds, _ := repo.ClaimDue(e.ctx, 10)
	for _, cc := range cmds {
		if cc.ID == cmd {
			t.Error("an adopted command was claimed again")
		}
	}
}
