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

package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// ProductDiscussionContentLink is what the live content read needs of the link: where the
// issue is, whether the link is ACTIVE, and when its content last changed (stamped
// by webhook deliveries and by a delivered portal command).
type ProductDiscussionContentLink struct {
	WorkItemID        string
	Owner, Repository string
	IssueNumber       int
	LinkState         string
	// ContentChangedOn is stamped with the database's NOW(), the start of the stamping
	// transaction.
	ContentChangedOn *time.Time
	// DBNow is the database's clock_timestamp() read in the same query. A cached read is
	// versioned with it, so it and ContentChangedOn are on one clock.
	DBNow time.Time
}

// PortalCommentRef is a portal comment that was delivered to GitHub.
type PortalCommentRef struct {
	GitHubCommentID int64
	CommandID       string
	// RequestedBy is the e-mail of the user who wrote the comment.
	RequestedBy string
}

// ProductDiscussionContentRepository is the database side of the live content read.
type ProductDiscussionContentRepository interface {
	// ContentLink reads the link; 404 when the work item is not a product discussion.
	ContentLink(ctx context.Context, workItemID string) (ProductDiscussionContentLink, error)
	// PortalComments returns the work item's ADD_COMMENT commands that have a GitHub
	// comment id.
	PortalComments(ctx context.Context, workItemID string) ([]PortalCommentRef, error)
}

type productDiscussionContentRepo struct{ db *Scoped }

// NewProductDiscussionContentRepository constructs the repository.
func NewProductDiscussionContentRepository(db *Scoped) ProductDiscussionContentRepository {
	return &productDiscussionContentRepo{db: db}
}

func (r *productDiscussionContentRepo) ContentLink(ctx context.Context, workItemID string) (ProductDiscussionContentLink, error) {
	ctx = WithSystemIdentity(ctx)
	var l ProductDiscussionContentLink
	if !validate.IsUUID(workItemID) {
		return l, &apierror.NotFoundError{Msg: "product discussion not found"}
	}
	err := r.db.QueryRow(ctx, `
		SELECT wi.id::TEXT, g.owner, g.repository, g.issue_number, g.link_state, g.content_changed_on, clock_timestamp()
		  FROM work_item wi
		  JOIN product_discussion pd ON pd.id = wi.id
		  JOIN github_issue_link g ON g.work_item_id = wi.id
		 WHERE wi.id = $1::uuid AND wi.type = 'PRODUCT_DISCUSSION'`, workItemID).Scan(
		&l.WorkItemID, &l.Owner, &l.Repository, &l.IssueNumber, &l.LinkState, &l.ContentChangedOn, &l.DBNow)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, &apierror.NotFoundError{Msg: "product discussion not found"}
	}
	if err != nil {
		return l, fmt.Errorf("read product discussion content link: %w", err)
	}
	return l, nil
}

func (r *productDiscussionContentRepo) PortalComments(ctx context.Context, workItemID string) ([]PortalCommentRef, error) {
	ctx = WithSystemIdentity(ctx)
	rows, err := r.db.Query(ctx, `
		SELECT github_comment_id, id::TEXT, requested_by
		  FROM github_command
		 WHERE work_item_id = $1::uuid AND kind = 'ADD_COMMENT' AND github_comment_id IS NOT NULL`, workItemID)
	if err != nil {
		return nil, fmt.Errorf("read portal comments: %w", err)
	}
	defer rows.Close()
	out := []PortalCommentRef{}
	for rows.Next() {
		var c PortalCommentRef
		if err := rows.Scan(&c.GitHubCommentID, &c.CommandID, &c.RequestedBy); err != nil {
			return nil, fmt.Errorf("scan portal comment: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
