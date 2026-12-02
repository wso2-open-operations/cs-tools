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
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// smeGitIssueTrigger starts the SME calls for a P0 Git issue seen on GitHub,
// whether or not it was filed from a case: an issue opened with a P0 label,
// or given one later, in a repository an SME team owns. It runs in front of
// the GitHub issue sync, which skips repositories it does not map and the
// issues our own account files, and then hands every delivery on to it
// unchanged.
//
// It queues the same case.github_issue_opened event the case record does,
// carrying the case when the CSM portal recorded one for the issue and none
// otherwise. csm-notification-service calls each issue once (a seven-day
// marker per repository and number), so the case record's event and this
// one, or GitHub's opened and labeled deliveries for one new issue, never
// call twice.
type smeGitIssueTrigger struct {
	GithubSyncService
	repo      repository.CaseGitIssueRecordRepository
	publisher EventPublisherService
	outbox    repository.OutboxQueue
	now       func() time.Time
}

// WithSMEGitIssueTrigger puts the P0 Git issue trigger in front of the
// GitHub issue sync. publisher and outbox are the case record's (the
// operations topic and its event queue); without a publisher the sync is
// returned as it is.
func WithSMEGitIssueTrigger(svc GithubSyncService, repo repository.CaseGitIssueRecordRepository, publisher EventPublisherService, outbox repository.OutboxQueue) GithubSyncService {
	if svc == nil || publisher == nil || outbox == nil {
		return svc
	}
	return &smeGitIssueTrigger{GithubSyncService: svc, repo: repo, publisher: publisher, outbox: outbox, now: time.Now}
}

// HandleWebhook implements GithubSyncService.
func (t *smeGitIssueTrigger) HandleWebhook(ctx context.Context, d Delivery) (Outcome, error) {
	queueErr := t.trigger(ctx, d)
	out, err := t.GithubSyncService.HandleWebhook(ctx, d)
	if queueErr != nil {
		// The issue sync has run; the P0 issue's calls were not queued. The
		// delivery fails, so it shows as failed on GitHub and can be
		// redelivered: a redelivery queues the calls again, and the sync
		// answers it as already applied.
		return Outcome{}, fmt.Errorf("sme git issue: the P0 issue's calls were not queued: %w", queueErr)
	}
	return out, err
}

// isP0Label is a label that names priority P0 ("Priority/Immediate(P0)").
func isP0Label(name string) bool {
	p, ok := normalizeGitIssuePriority(name)
	return ok && p == "P0"
}

// startsCalls: an issues delivery that opens an open issue carrying a P0
// label, or adds a P0 label to one. Any other label added to an issue that
// already has P0 starts nothing.
func startsCalls(d Delivery) bool {
	p := d.Payload
	if d.Event != "issues" || strings.EqualFold(p.Issue.State, "closed") || p.Issue.Number <= 0 {
		return false
	}
	switch p.Action {
	case "opened":
		for _, l := range p.Issue.Labels {
			if isP0Label(l.Name) {
				return true
			}
		}
	case "labeled":
		return p.Label != nil && isP0Label(p.Label.Name)
	}
	return false
}

// trigger queues and publishes the event. A failure to queue is returned, and
// HandleWebhook fails the delivery once the issue sync has run; a failure to
// publish is not (the queued event is retried by the drainer).
func (t *smeGitIssueTrigger) trigger(ctx context.Context, d Delivery) error {
	if !startsCalls(d) {
		return nil
	}
	p := d.Payload
	repo := p.Repository.Owner.Login + "/" + p.Repository.Name
	attrs := []any{"delivery", d.ID, "repository", repo, "issue", p.Issue.Number}
	openedOn := t.now().UTC().Format(time.RFC3339)
	id, owned, err := t.repo.QueueObservedGitIssue(ctx, repository.ObservedGitIssue{Repository: repo, Number: p.Issue.Number},
		func(l repository.LinkedGitIssue) (json.RawMessage, error) {
			ev := events.CaseGitHubIssueOpenedPayload{
				Repository: repo, IssueNumber: p.Issue.Number, IssueURL: p.Issue.HTMLURL, Priority: "P0",
				OpenedBy: "github:" + p.Issue.User.Login, OpenedOn: openedOn,
			}
			if g := l.Record; g != nil {
				ev.CaseID, ev.CaseNumber, ev.WSO2CaseID, ev.CaseTitle, ev.Severity = g.CaseID, l.Facts.Number, l.Facts.WSO2ID, l.Facts.Subject, l.Facts.Severity
				ev.IssueType, ev.ProductName, ev.OpenedBy = g.IssueType, g.ProductName, g.OpenedBy
			}
			return json.Marshal(ev)
		})
	switch {
	case err != nil:
		slog.ErrorContext(ctx, "sme git issue: could not queue the P0 issue's calls", append(attrs, "err", err)...)
		return err
	case !owned:
		// A P0 issue in a repository no SME team owns: nobody to call.
	default:
		slog.InfoContext(ctx, "sme git issue: P0 issue seen on GitHub; calls queued", attrs...)
		publishGitIssueEvent(ctx, t.outbox, t.publisher, id, attrs...)
	}
	return nil
}
