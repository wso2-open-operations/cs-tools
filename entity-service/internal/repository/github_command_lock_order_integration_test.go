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

package repository_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// linkedDiscussion is a product discussion with its GitHub link row.
func (e gcEnv) linkedDiscussion(t *testing.T) string {
	t.Helper()
	wi := e.productDiscussion(t)
	e.exec(t, `INSERT INTO github_issue_link (work_item_id, owner, repository, issue_number, node_id)
		VALUES ($1::uuid, $2, 'gc-repo', 5, $3)`, wi, "gc-org-"+wi[24:], "I_gc_"+wi)
	return wi
}

func isDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}

// The worker's delivery completion and the webhook's adoption of the same comment's
// echo both touch the command row and the link row; they must take the link first, as
// the webhook does, or two of them deadlock (SQLSTATE 40P01).
func TestGitHubCommandRepo_DeliveryAndEchoAdoptionDoNotDeadlock(t *testing.T) {
	e := gcSetup(t)
	wi := e.linkedDiscussion(t)
	sync_ := repository.NewProductDiscussionSyncRepository(e.db)
	base := time.Now().UnixNano() % 1_000_000_000_000

	for i := range 50 {
		body := fmt.Sprintf("B concurrent %d", i)
		res, err := e.repo.InsertPortalComment(e.ctx, repository.PortalCommentInput{WorkItemID: wi, Text: "t", GitHubBody: body, RequestedBy: "u@example.test"})
		if err != nil {
			t.Fatal(err)
		}
		ghID := base + int64(i) + 1
		start := make(chan struct{})
		var wg sync.WaitGroup
		var deliverErr, adoptErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, deliverErr = e.repo.MarkCommentDelivered(e.ctx, res.Command.ID, 1, ghID)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, adoptErr = sync_.RecordComment(e.ctx, repository.CommentDelivery{
				WorkItemID: wi, EchoOnly: true,
				Reply: &repository.FirstResponseComment{CommentID: ghID, Body: body, Author: "bot", CreatedOn: time.Now().UTC()},
			})
		}()
		close(start)
		wg.Wait()
		if isDeadlock(deliverErr) || isDeadlock(adoptErr) {
			t.Fatalf("iteration %d: deadlock (deliver err = %v, adopt err = %v)", i, deliverErr, adoptErr)
		}
		if deliverErr != nil || adoptErr != nil {
			t.Fatalf("iteration %d: deliver err = %v, adopt err = %v", i, deliverErr, adoptErr)
		}
		got := e.scalar(t, `SELECT status || '/' || github_comment_id::text FROM github_command WHERE id = $1::uuid`, res.Command.ID)
		if want := fmt.Sprintf("DELIVERED/%d", ghID); got != want {
			t.Fatalf("iteration %d: command = %s, want %s", i, got, want)
		}
	}
}
