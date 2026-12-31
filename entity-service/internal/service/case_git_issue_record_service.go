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
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// CaseGitIssueRecordService records the Git issues filed from cases and tells
// csm-notification-service about each new one.
type CaseGitIssueRecordService interface {
	Record(ctx context.Context, caseID string, req domain.RecordCaseGitIssueRequest) (domain.CaseGitIssueRecord, error)
}

type caseGitIssueRecordService struct {
	repo      repository.CaseGitIssueRecordRepository
	access    AccessService
	publisher EventPublisherService // the operations topic; nil publishes nothing
	outbox    repository.OutboxQueue
}

// NewCaseGitIssueRecordService constructs the service. publisher is the
// operations-topic (SRE_EVENT_HUB_TOPIC) publisher, or nil; outbox is the
// queue of the opened events (repository.NewCaseGitIssueOpenedOutbox), used
// only with a publisher.
func NewCaseGitIssueRecordService(repo repository.CaseGitIssueRecordRepository, access AccessService, publisher EventPublisherService, outbox repository.OutboxQueue) CaseGitIssueRecordService {
	return &caseGitIssueRecordService{repo: repo, access: access, publisher: publisher, outbox: outbox}
}

var (
	gitIssueRepositoryRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
	gitIssuePriorityRe   = regexp.MustCompile(`\bP([0-3])\b`)
)

// normalizeGitIssuePriority accepts P0-P3 or a label that carries one
// ("Priority/Immediate(P0)"); empty stays empty.
func normalizeGitIssuePriority(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", true
	}
	m := gitIssuePriorityRe.FindStringSubmatch(strings.ToUpper(p))
	if m == nil {
		return "", false
	}
	return "P" + m[1], true
}

func validateRecordCaseGitIssue(caseID string, req *domain.RecordCaseGitIssueRequest) error {
	if err := validateUUIDs("caseId", []string{caseID}); err != nil {
		return err
	}
	req.Repository = strings.TrimSpace(req.Repository)
	if !gitIssueRepositoryRe.MatchString(req.Repository) {
		return &apierror.ValidationError{Msg: "repository must be owner/repo"}
	}
	if req.IssueNumber <= 0 {
		return &apierror.ValidationError{Msg: "issueNumber must be a positive number"}
	}
	req.IssueURL = strings.TrimSpace(req.IssueURL)
	u, err := url.Parse(req.IssueURL)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" {
		return &apierror.ValidationError{Msg: "issueUrl must be an https://github.com/ link"}
	}
	p, ok := normalizeGitIssuePriority(req.Priority)
	if !ok {
		return &apierror.ValidationError{Msg: "priority must be P0, P1, P2 or P3"}
	}
	req.Priority = p
	req.IssueType = strings.TrimSpace(req.IssueType)
	req.ProductName = strings.TrimSpace(req.ProductName)
	if utf8.RuneCountInString(req.IssueType) > 64 {
		return &apierror.ValidationError{Msg: "issueType is longer than 64 characters"}
	}
	if utf8.RuneCountInString(req.ProductName) > 255 {
		return &apierror.ValidationError{Msg: "productName is longer than 255 characters"}
	}
	return nil
}

func (s *caseGitIssueRecordService) Record(ctx context.Context, caseID string, req domain.RecordCaseGitIssueRequest) (domain.CaseGitIssueRecord, error) {
	if err := RequireInternalCaller(ctx, s.access, "Git issue records are only for internal staff"); err != nil {
		return domain.CaseGitIssueRecord{}, err
	}
	// The engineer who filed it: their own token, forwarded by the portal.
	actor := auth.IdentityFromContext(ctx).UserEmail
	if actor == "" {
		return domain.CaseGitIssueRecord{}, &apierror.ForbiddenError{Msg: "recording a Git issue needs the engineer's user token, not a service credential"}
	}
	if err := validateRecordCaseGitIssue(caseID, &req); err != nil {
		return domain.CaseGitIssueRecord{}, err
	}
	facts, err := s.repo.GitIssueCaseFacts(ctx, caseID)
	if err != nil {
		return domain.CaseGitIssueRecord{}, err
	}
	// The event is queued with the record, then published at once; a failed
	// publish stays queued for CaseGitIssueOpenedDrainer, so a P0 issue's SME
	// call is never lost to one Event Hub error. Without a publisher nothing
	// is queued: nothing would ever drain it.
	var event func(domain.CaseGitIssueRecord) (json.RawMessage, error)
	if s.publisher != nil && s.outbox != nil {
		event = func(g domain.CaseGitIssueRecord) (json.RawMessage, error) { return caseGitIssueOpenedPayload(facts, g) }
	}
	g, outboxID, err := s.repo.Record(ctx, actor, caseID, req, event)
	if err != nil {
		return domain.CaseGitIssueRecord{}, err
	}
	if outboxID != 0 && event != nil {
		s.publishQueued(ctx, outboxID, g)
	}
	return g, nil
}

func caseGitIssueOpenedPayload(f repository.GitIssueCaseFacts, g domain.CaseGitIssueRecord) (json.RawMessage, error) {
	return json.Marshal(events.CaseGitHubIssueOpenedPayload{
		CaseID: g.CaseID, CaseNumber: f.Number, WSO2CaseID: f.WSO2ID, CaseTitle: f.Subject, Severity: f.Severity,
		Repository: g.Repository, IssueNumber: g.IssueNumber, IssueURL: g.IssueURL,
		IssueType: g.IssueType, Priority: g.Priority, ProductName: g.ProductName,
		OpenedBy: g.OpenedBy, OpenedOn: g.OpenedOn,
	})
}

// publishQueued publishes the queued event now (publishGitIssueEvent).
func (s *caseGitIssueRecordService) publishQueued(ctx context.Context, outboxID int64, g domain.CaseGitIssueRecord) {
	publishGitIssueEvent(ctx, s.outbox, s.publisher, outboxID,
		"caseId", g.CaseID, "repository", g.Repository, "issue", g.IssueNumber)
}

// publishGitIssueEvent publishes a queued case.github_issue_opened event now.
// It is best effort: a failure is counted on the queued row and logged,
// never returned, and CaseGitIssueOpenedDrainer tries again after the
// backoff. logAttrs name the issue (ids only).
func publishGitIssueEvent(ctx context.Context, outbox repository.OutboxQueue, publisher EventPublisherService, outboxID int64, logAttrs ...any) {
	// The event is committed to the queue, so this first attempt outlives the
	// caller rather than leaving it to the drainer's next pass.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), caseGitIssueOpenedPublishTimeout+postCommitTimeout)
	defer cancel()
	_, err := outbox.Process(ctx, outboxID, func(ctx context.Context, key string, payload json.RawMessage) error {
		pctx, cancel := context.WithTimeout(withoutPublishFailureRecord(ctx), caseGitIssueOpenedPublishTimeout)
		defer cancel()
		return publisher.Publish(pctx, events.TypeCaseGitHubIssueOpened, key, payload)
	})
	if err == nil {
		return
	}
	attrs := append([]any{"outboxId", outboxID}, logAttrs...)
	if _, recErr := outbox.RecordFailure(ctx, outboxID, err.Error(), CaseGitIssueOpenedMaxAttempts); recErr != nil {
		slog.ErrorContext(ctx, "case Git issue: record a failed publish", append(attrs, "err", recErr)...)
	}
	slog.WarnContext(ctx, "case Git issue: publish failed, queued for retry", append(attrs, "err", err)...)
}
