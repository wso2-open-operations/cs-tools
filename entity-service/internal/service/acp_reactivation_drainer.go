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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// ProjectReactivationMaxAttempts is how many times a "Back to Open state"
// notice is tried before it is parked: with the outbox's backoff (30s,
// doubling, at most an hour) that is about 14 hours.
const ProjectReactivationMaxAttempts = 20

// projectReactivationBatch is how many queued notices one pass takes.
const projectReactivationBatch = 50

// projectReactivationPublishTimeout bounds one publish: it runs while the
// notice's row is locked and a pool connection is held, so a hung producer
// must not hold them for long.
const projectReactivationPublishTimeout = 30 * time.Second

// ProjectReactivationDrainer publishes the "Back to Open state" notices the
// ACP reopen queued (repository.ACPReactivationOutbox) as project.reactivated
// on the project topic. A notice is marked done only once Event Hub took it;
// a failure is retried with backoff, and parked (logged at ERROR, kept in
// event_outbox with its last error) after maxAttempts. A failed attempt is
// not also written to the publish-failure table (withoutPublishFailureRecord):
// event_outbox is the one record, so nothing re-drives a notice the drainer
// is still retrying. Delivery is at least
// once: a publish that succeeded just before its row could be marked done is
// published again.
//
// OutboxDrainer is that drainer for any one OutboxQueue; NewCaseGitIssueOpenedDrainer
// is the other one.
type OutboxDrainer struct {
	outbox      repository.OutboxQueue
	publisher   EventPublisherService
	interval    time.Duration
	maxAttempts int
	eventType   events.Type
	name        string // the log prefix
	timeout     time.Duration
}

// ProjectReactivationDrainer is the OutboxDrainer of the "Back to Open state" notices.
type ProjectReactivationDrainer = OutboxDrainer

// CaseGitIssueOpenedMaxAttempts is how many times a queued
// case.github_issue_opened event is tried before it is parked: with the
// outbox's backoff (30s, doubling) that is about two hours, past which an SME
// call for the issue would come too late to help.
const CaseGitIssueOpenedMaxAttempts = 10

// caseGitIssueOpenedPublishTimeout bounds one publish of the event, inline
// in the record request or from the drainer.
const caseGitIssueOpenedPublishTimeout = 15 * time.Second

// NewCaseGitIssueOpenedDrainer publishes the case.github_issue_opened events
// that CaseGitIssueRecordService queued but could not publish at once
// (repository.NewCaseGitIssueOpenedOutbox), on the operations topic.
func NewCaseGitIssueOpenedDrainer(outbox repository.OutboxQueue, publisher EventPublisherService, interval time.Duration) *OutboxDrainer {
	if interval <= 0 {
		interval = projectReactivationDefaultInterval
	}
	return &OutboxDrainer{outbox: outbox, publisher: publisher, interval: interval, maxAttempts: CaseGitIssueOpenedMaxAttempts,
		eventType: events.TypeCaseGitHubIssueOpened, name: "case Git issue events", timeout: caseGitIssueOpenedPublishTimeout}
}

// projectReactivationDefaultInterval is the poll interval used when the one
// given is not positive (time.NewTicker panics on it).
const projectReactivationDefaultInterval = 5 * time.Second

// NewProjectReactivationDrainer constructs the drainer. A non-positive
// interval is replaced by projectReactivationDefaultInterval.
func NewProjectReactivationDrainer(outbox repository.ACPReactivationOutbox, publisher EventPublisherService, interval time.Duration, maxAttempts int) *ProjectReactivationDrainer {
	if interval <= 0 {
		interval = projectReactivationDefaultInterval
	}
	return &ProjectReactivationDrainer{outbox: outbox, publisher: publisher, interval: interval, maxAttempts: maxAttempts,
		eventType: events.TypeProjectReactivated, name: "acp reactivation notices", timeout: projectReactivationPublishTimeout}
}

// Run drains the queue every interval until ctx is cancelled.
func (d *OutboxDrainer) Run(ctx context.Context) {
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	for {
		d.DrainOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// DrainOnce publishes every notice that is due, once.
func (d *OutboxDrainer) DrainOnce(ctx context.Context) {
	ids, err := d.outbox.Pending(ctx, projectReactivationBatch)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, d.name+": list pending failed", "err", err)
		}
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		_, err := d.outbox.Process(ctx, id, func(ctx context.Context, projectID string, payload json.RawMessage) error {
			publishCtx, cancel := context.WithTimeout(withoutPublishFailureRecord(ctx), d.timeout)
			defer cancel()
			return d.publisher.Publish(publishCtx, d.eventType, projectID, payload)
		})
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			// Shutting down: the notice stays queued, untouched, for the
			// next run; recording a failure here would only fail too.
			return
		}
		parked, recErr := d.outbox.RecordFailure(ctx, id, err.Error(), d.maxAttempts)
		switch {
		case recErr != nil:
			slog.ErrorContext(ctx, d.name+": record failure failed", "outboxId", id, "err", recErr, "cause", err)
		case parked:
			slog.ErrorContext(ctx, d.name+": giving up after repeated failures", "outboxId", id, "err", err)
		default:
			slog.WarnContext(ctx, d.name+": publish failed, will retry", "outboxId", id, "err", err)
		}
	}
}
