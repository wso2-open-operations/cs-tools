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
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
)

// caseGithubIssuePublisher is the one method of EventPublisherService the
// issue services need, so a test can stand in with a two-line fake (the same
// narrowing crNoticePublisher does). *EventPublisherService satisfies it; a
// nil EventPublisherService converts to a nil caseGithubIssuePublisher.
type caseGithubIssuePublisher interface {
	Publish(ctx context.Context, eventType events.Type, entityID string, payload json.RawMessage) error
}

// publishCaseGithubIssueCreatedTimeout bounds the publish so a slow Event
// Hub cannot hold the HTTP response of an issue that already exists.
const publishCaseGithubIssueCreatedTimeout = 5 * time.Second

// githubIssuePriorityP0 matches the "P0" token in the priority label the CSM
// portal applies to a Discussion-type issue ("Priority/Immediate(P0)", then
// P1..P3): P0 as a whole token, any case, so a reworded label keeps
// publishing while "P01" or "XP0Y" never do.
var githubIssuePriorityP0 = regexp.MustCompile(`(?i)(^|[^a-z0-9])p0([^0-9]|$)`)

// isP0GithubIssuePriority reports whether a filed issue's priority label is
// P0. A Patch-type issue carries no priority at all and is never P0.
func isP0GithubIssuePriority(priorityLevel *string) bool {
	return githubIssuePriorityP0.MatchString(derefString(priorityLevel))
}

// publishCaseGithubIssueCreated publishes case.github_issue_created for a
// P0 issue that has been filed and linked. Shared by the native and the
// ServiceNow-backed CaseGithubIssueService so both announce the same fact
// in the same shape.
//
// P0 ONLY, BY PRODUCT DECISION. The event exists to page the product's
// on-duty engineer, and only an immediate-attention issue warrants a call,
// so a P1..P3 or a Patch (no priority) publishes nothing at all rather than
// an event the consumer would have to drop.
//
// BEST EFFORT, NEVER AN ERROR TO THE CALLER. By the time this runs the
// issue exists on GitHub and the case points at it; failing the request now
// would have the caller retry and file a duplicate. A failed publish is
// logged here and recorded by EventPublisherService itself
// (event_publish_failures), which is the place to re-drive it from.
//
// cv is the case as read before the issue was filed: the fields this
// payload carries (number, severity, product, team, project, account) are
// not changed by filing an issue, so a second read would buy nothing.
func publishCaseGithubIssueCreated(ctx context.Context, publisher caseGithubIssuePublisher, cv domain.CaseView, req domain.CreateCaseGithubIssueRequest, issue domain.CaseGithubIssueDetail) {
	if publisher == nil || !isP0GithubIssuePriority(req.PriorityLevel) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishCaseGithubIssueCreatedTimeout)
	defer cancel()

	payload := events.CaseGithubIssueCreatedPayload{
		CaseID:         req.CaseID,
		CaseNumber:     cv.Number,
		WSO2CaseID:     cv.InternalID,
		CaseTitle:      cv.Subject,
		CaseType:       strings.ToUpper(derefString(cv.Type)),
		Severity:       strings.ToUpper(string(derefSeverity(cv.Severity))),
		Product:        caseProductName(cv),
		Team:           caseTeamName(cv),
		IssueURL:       issue.URL,
		IssueNumber:    issue.Number,
		IssueRepo:      issue.Repo,
		Reason:         string(req.Reason),
		IssueTypeLabel: strings.TrimSpace(derefString(req.IssueTypeLabel)),
		PriorityLevel:  strings.TrimSpace(derefString(req.PriorityLevel)),
		FiledByEmail:   auth.IdentityFromContext(ctx).UserEmail,
	}
	if cv.ProjectDetails != nil {
		payload.ProjectID = cv.ProjectDetails.ID
	}
	if cv.AccountDetails != nil {
		payload.AccountID = cv.AccountDetails.ID
	}

	body, err := json.Marshal(payload)
	if err != nil {
		slog.ErrorContext(ctx, "github: encode case.github_issue_created payload failed", "caseId", req.CaseID, "error", err)
		return
	}
	if err := publisher.Publish(ctx, events.TypeCaseGithubIssueCreated, req.CaseID, body); err != nil {
		slog.ErrorContext(ctx, "github: publish case.github_issue_created failed", "caseId", req.CaseID, "issueNumber", issue.Number)
		return
	}
	slog.InfoContext(ctx, "github: case.github_issue_created published", "caseId", req.CaseID, "issueNumber", issue.Number)
}
