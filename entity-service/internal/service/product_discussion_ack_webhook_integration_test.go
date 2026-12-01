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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// A GitHub comment delivered by the webhook acknowledges the issue: the follow-up the delivery
// runs (inline here) recalculates the clocks and the RESPONSE clock completes at the comment's
// time. Skipped without ENTITY_TEST_DATABASE_URL.
func TestProductDiscussionEffectsIntegration_CommentDeliveryAcknowledgesTheIssue(t *testing.T) {
	e := pwhSeed(t)
	sla, rule, _ := pieNewEffects(t, e.pool)
	// The second seeded issue (the one fixture 28's comment belongs to) as a P1 created at 05:00Z.
	if _, err := e.pool.Exec(e.ctx, `UPDATE product_discussion SET priority = 'P1' WHERE id = $1::uuid`, e.wi2); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE github_issue_link SET github_created_on = $2 WHERE work_item_id = $1::uuid`, e.wi2, pieCreated); err != nil {
		t.Fatal(err)
	}
	if err := sla.RegisterWorkItemClocks(e.ctx, e.wi2); err != nil {
		t.Fatal(err)
	}
	response := func() (stage string, end *time.Time, breached bool) {
		err := e.pool.QueryRow(e.ctx, `
			SELECT s.stage::TEXT, s.end_on, COALESCE(s.has_breached, FALSE)
			  FROM sla s JOIN sla_policy sp ON sp.id = s.sla_policy_id
			 WHERE s.work_item_id = $1::uuid AND sp.target = 'RESPONSE'`, e.wi2).Scan(&stage, &end, &breached)
		if err != nil {
			t.Fatalf("response clock: %v", err)
		}
		return
	}
	if stage, _, _ := response(); stage != "IN_PROGRESS" {
		t.Fatalf("response clock before the comment: %s", stage)
	}

	svc := WithProductDiscussionDeliveries(e.old, NewProductDiscussionDeliveries(repository.NewProductDiscussionSyncRepository(repository.NewScoped(e.pool)), nil).
		WithInlineFollowUps().WithWorkItemSLA(sla, rule))
	created := pwhFixture(t, "28") // test-user's comment on the second issue, created 2026-11-17T05:22:37Z
	e.ok(svc, created)
	stage, end, breached := response()
	if stage != "ACHIEVED" || end == nil || !end.Equal(time.Date(2026, 11, 17, 5, 22, 37, 0, time.UTC)) || breached {
		t.Errorf("response clock after the comment: %s end=%v breached=%v", stage, end, breached)
	}
	// The same comment again under another delivery id changes nothing.
	e.ok(svc, created.mutate(t, "pwh-ack-again", func(m map[string]any) {}))
	if stage2, end2, _ := response(); stage2 != "ACHIEVED" || end2 == nil || !end2.Equal(*end) {
		t.Errorf("response clock after a duplicate: %s %v", stage2, end2)
	}
	if n := e.count(`SELECT count(*) FROM sla s JOIN sla_policy sp ON sp.id = s.sla_policy_id WHERE s.work_item_id = $1::uuid AND sp.target = 'RESPONSE'`, e.wi2); n != 1 {
		t.Errorf("response clocks = %d, want 1", n)
	}
}

// A later delivery of an older comment lowers the first response, and the recalculation moves the
// completed RESPONSE clock back to it.
func TestProductDiscussionEffectsIntegration_OlderCommentMovesTheAcknowledgementBack(t *testing.T) {
	e := pwhSeed(t)
	sla, rule, _ := pieNewEffects(t, e.pool)
	if _, err := e.pool.Exec(e.ctx, `UPDATE product_discussion SET priority = 'P1' WHERE id = $1::uuid`, e.wi2); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE github_issue_link SET github_created_on = $2 WHERE work_item_id = $1::uuid`, e.wi2, pieCreated); err != nil {
		t.Fatal(err)
	}
	if err := sla.RegisterWorkItemClocks(e.ctx, e.wi2); err != nil {
		t.Fatal(err)
	}
	svc := WithProductDiscussionDeliveries(e.old, NewProductDiscussionDeliveries(repository.NewProductDiscussionSyncRepository(repository.NewScoped(e.pool)), nil).
		WithInlineFollowUps().WithWorkItemSLA(sla, rule))
	responseEnd := func() *time.Time {
		var stage string
		var end *time.Time
		if err := e.pool.QueryRow(e.ctx, `
			SELECT s.stage::TEXT, s.end_on FROM sla s JOIN sla_policy sp ON sp.id = s.sla_policy_id
			 WHERE s.work_item_id = $1::uuid AND sp.target = 'RESPONSE'`, e.wi2).Scan(&stage, &end); err != nil {
			t.Fatal(err)
		}
		if stage != "ACHIEVED" {
			t.Fatalf("response clock stage = %s, want ACHIEVED", stage)
		}
		return end
	}
	e.ok(svc, pwhFixture(t, "28")) // 05:22:37Z
	if end := responseEnd(); end == nil || !end.Equal(time.Date(2026, 11, 17, 5, 22, 37, 0, time.UTC)) {
		t.Fatalf("response clock end = %v", end)
	}
	// A newer comment changes nothing.
	e.ok(svc, pwhCommentCreated(t, "pwh-ack-newer", 7100000001, "late", "2026-11-17T06:30:00Z"))
	if end := responseEnd(); !end.Equal(time.Date(2026, 11, 17, 5, 22, 37, 0, time.UTC)) {
		t.Errorf("a newer comment moved the response clock to %v", end)
	}
	// An older one lowers the first response and the clock follows.
	e.ok(svc, pwhCommentCreated(t, "pwh-ack-older", 7100000002, "early", "2026-11-17T05:10:00Z"))
	if end := responseEnd(); !end.Equal(time.Date(2026, 11, 17, 5, 10, 0, 0, time.UTC)) {
		t.Errorf("response clock end = %v, want the older comment's time", end)
	}
}

// An edit or a delete of a comment never acknowledges the issue: only a created comment does.
func TestProductDiscussionEffectsIntegration_EditedOrDeletedCommentDoesNotAcknowledge(t *testing.T) {
	for _, prefix := range []string{"29", "30"} {
		t.Run(prefix, func(t *testing.T) {
			e := pwhSeed(t)
			sla, rule, _ := pieNewEffects(t, e.pool)
			if _, err := e.pool.Exec(e.ctx, `UPDATE product_discussion SET priority = 'P1' WHERE id = $1::uuid`, e.wi2); err != nil {
				t.Fatal(err)
			}
			if _, err := e.pool.Exec(e.ctx, `UPDATE github_issue_link SET github_created_on = $2 WHERE work_item_id = $1::uuid`, e.wi2, pieCreated); err != nil {
				t.Fatal(err)
			}
			if err := sla.RegisterWorkItemClocks(e.ctx, e.wi2); err != nil {
				t.Fatal(err)
			}
			svc := WithProductDiscussionDeliveries(e.old, NewProductDiscussionDeliveries(repository.NewProductDiscussionSyncRepository(repository.NewScoped(e.pool)), nil).
				WithInlineFollowUps().WithWorkItemSLA(sla, rule))
			e.ok(svc, pwhFixture(t, prefix))
			var stage string
			if err := e.pool.QueryRow(e.ctx, `
				SELECT s.stage::TEXT FROM sla s JOIN sla_policy sp ON sp.id = s.sla_policy_id
				 WHERE s.work_item_id = $1::uuid AND sp.target = 'RESPONSE'`, e.wi2).Scan(&stage); err != nil {
				t.Fatal(err)
			}
			if stage != "IN_PROGRESS" {
				t.Errorf("response clock = %s, want IN_PROGRESS: an edit or a delete does not acknowledge", stage)
			}
		})
	}
}
