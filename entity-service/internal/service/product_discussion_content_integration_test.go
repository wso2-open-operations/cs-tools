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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// A portal comment is queued, delivered by the worker, and the live content then shows
// it as the portal's with the user's own text. A read made before the delivery is
// cached, and the delivery (which stamps content_changed_on) must not let the second
// read be served from it. Skipped without ENTITY_TEST_DATABASE_URL.
func TestProductDiscussionContent_PortalCommentAfterDelivery(t *testing.T) {
	e := pwcSetup(t)
	content := NewProductDiscussionContentService(
		engineeringentity.New(e.eng.srv.URL, engineeringentity.ClientCredentialsConfig{}),
		repository.NewProductDiscussionContentRepository(repository.NewScoped(e.pool)), internalAccess{}, time.Hour)

	e.eng.on("GET", pwcIssue+"/content", answer(200, `{"body":"Issue text","bodyEditedOn":null,"updatedOn":"2026-11-19T10:00:00Z","authorLogin":"octo",
		"comments":[
			{"id":5,"body":"from github","createdOn":"2026-11-19T09:00:00Z","updatedOn":"2026-11-19T09:00:00Z","editedOn":null,"authorLogin":"octo"},
			{"id":777,"body":"**Ann Lee** (CS) wrote:\n\nhello team","createdOn":"2026-11-19T10:00:00Z","updatedOn":"2026-11-19T10:00:00Z","editedOn":null,"authorLogin":"portal-bot"}],
		"commentsTotal":2,"rateLimit":null}`))

	res := e.comment("hello team")
	first, err := content.Content(pwCtx(), e.wi1)
	if err != nil {
		t.Fatal(err)
	}
	if first.Conversation[1].Origin != "GITHUB" {
		t.Fatalf("before delivery the comment is not known as the portal's: %+v", first.Conversation[1])
	}
	if first.Description == nil || *first.Description != "Issue text" {
		t.Fatalf("description %v", first.Description)
	}

	time.Sleep(50 * time.Millisecond) // the delivery's content_changed_on must be after the first read
	e.eng.on("POST", pwcComments, answer(201, `{"id":777,"nodeId":"IC_1","body":"x","createdAt":"2026-11-19T10:00:00Z","updatedAt":"2026-11-19T10:00:00Z"}`))
	e.run()
	if r := e.row(res.Command.ID); r.status != "DELIVERED" {
		t.Fatalf("row = %+v", r)
	}

	second, err := content.Content(pwCtx(), e.wi1)
	if err != nil {
		t.Fatal(err)
	}
	if n := e.eng.count("GET", pwcIssue+"/content"); n != 2 {
		t.Fatalf("content reads = %d, want 2: the delivery must evict the cached read", n)
	}
	c := second.Conversation[1]
	if c.Origin != "PORTAL" || c.Body != "hello team" || c.Author == nil || *c.Author != "a@wso2.com" || c.CommandID == nil || *c.CommandID != res.Command.ID || c.GitHubCommentID != 777 {
		t.Fatalf("portal comment after delivery: %+v", c)
	}
	if second.Conversation[0].Origin != "GITHUB" || second.Conversation[0].Body != "from github" {
		t.Errorf("github comment %+v", second.Conversation[0])
	}
	if second.Stale {
		t.Error("stale")
	}
	// A third read is now served from the cache.
	if _, err = content.Content(pwCtx(), e.wi1); err != nil || e.eng.count("GET", pwcIssue+"/content") != 2 {
		t.Fatalf("third read: err=%v reads=%d, want a cache hit", err, e.eng.count("GET", pwcIssue+"/content"))
	}
}
