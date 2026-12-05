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

package domain

import "time"

// SMEGitIssueStatus is GET /sme-git-issues/status: what GitHub's webhooks
// last told us about an issue in an SME team's repository and its project
// board items, for csm-notification-service's stop check on the P0 Git issue
// calls.
type SMEGitIssueStatus struct {
	// Found is false when no delivery about the issue was ever recorded; the
	// other fields are then empty.
	Found  bool `json:"found"`
	Closed bool `json:"closed"`
	// InProgress: a project board item of the issue, still on its board, has
	// a single-select field (Status) set to "In Progress".
	InProgress bool `json:"inProgress"`
	// Taken: the issue has an assignee and is In Progress.
	Taken bool `json:"taken"`
	// TakenBy is the issue's first assignee when Taken.
	TakenBy   string   `json:"takenBy,omitempty"`
	Assignees []string `json:"assignees"`
	// UpdatedOn is when the issue's stored state last changed.
	UpdatedOn *time.Time `json:"updatedOn,omitempty"`
}
