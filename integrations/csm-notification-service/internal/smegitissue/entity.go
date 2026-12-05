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

package smegitissue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// IssueStatus is what the stop check found.
type IssueStatus struct {
	Closed bool
	// Taken: the issue has an assignee and is In Progress on a project
	// board.
	Taken bool
	// TakenBy is the issue's first assignee.
	TakenBy string
}

// IssueChecker reads an issue's state for the stop check.
type IssueChecker interface {
	Check(ctx context.Context, repository string, number int, since time.Time) (IssueStatus, error)
}

// StatusReader reads GET /sme-git-issues/status from entity-service
// (paging.EntityClient).
type StatusReader interface {
	SMEGitIssueStatus(ctx context.Context, repository string, number int) ([]byte, error)
}

// EntityIssueChecker is the stop check, with no GitHub token: entity-service
// keeps what GitHub's webhooks say about each issue in an SME team's
// repository (its state and assignees) and about its items on project boards
// (the organization webhook's projects_v2_item events), and decides "taken":
// assigned and In Progress. A failed read, or an issue the webhook never told
// it about, is an error, so the calls keep going.
type EntityIssueChecker struct {
	reader StatusReader
}

// NewEntityIssueChecker builds the checker.
func NewEntityIssueChecker(reader StatusReader) *EntityIssueChecker {
	return &EntityIssueChecker{reader: reader}
}

type entityIssueStatus struct {
	Found   bool   `json:"found"`
	Closed  bool   `json:"closed"`
	Taken   bool   `json:"taken"`
	TakenBy string `json:"takenBy"`
}

// errIssueNotRecorded: entity-service has no webhook delivery for the issue,
// which is what a repository whose webhook does not send Issues looks like.
var errIssueNotRecorded = errors.New("entity-service has no GitHub webhook delivery for the issue")

// errStatusNotJSON: entity-service's answer could not be read.
var errStatusNotJSON = errors.New("entity-service issue status is not JSON")

// Check implements IssueChecker. since is not needed: the webhooks keep the
// issue's current state.
func (c *EntityIssueChecker) Check(ctx context.Context, repository string, number int, _ time.Time) (IssueStatus, error) {
	raw, err := c.reader.SMEGitIssueStatus(ctx, repository, number)
	if err != nil {
		return IssueStatus{}, err
	}
	var st entityIssueStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		// Never the body: it is not for logs.
		return IssueStatus{}, fmt.Errorf("%w (%d bytes)", errStatusNotJSON, len(raw))
	}
	if !st.Found {
		return IssueStatus{}, errIssueNotRecorded
	}
	if st.Closed {
		return IssueStatus{Closed: true}, nil
	}
	if st.Taken {
		return IssueStatus{Taken: true, TakenBy: st.TakenBy}, nil
	}
	return IssueStatus{}, nil
}
