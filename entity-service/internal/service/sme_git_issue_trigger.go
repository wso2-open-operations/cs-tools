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
		// The issue sync has run; the issue's calls were not queued. The
		// delivery fails, so it shows as failed on GitHub and can be
		// redelivered: a redelivery queues the calls again, and the sync
		// answers it as already applied.
		return Outcome{}, fmt.Errorf("sme git issue: the issue's calls were not queued: %w", queueErr)
	}
	return out, err
}

// labelPriority is the priority a label names ("Priority/Immediate(P0)",
// "p2"), P0 to P3; ok is false for any other label.
func labelPriority(name string) (string, bool) {
	p, ok := normalizeGitIssuePriority(name)
	return p, ok && p != ""
}

// startsCalls returns the priority of an issues delivery that opens an open
// issue carrying a priority label (the highest when there are several), or
// adds one to it; ok is false for every other delivery, including any other
// label added to an issue that already has a priority. Every priority P0 to
// P3 is queued: csm-notification-service calls only those switched on in
// Settings (P0 always), so a P2 seen while P2 is off stops nothing later.
func startsCalls(d Delivery) (string, bool) {
	p := d.Payload
	if d.Event != "issues" || strings.EqualFold(p.Issue.State, "closed") || p.Issue.Number <= 0 {
		return "", false
	}
	switch p.Action {
	case "opened":
		best := ""
		for _, l := range p.Issue.Labels {
			if prio, ok := labelPriority(l.Name); ok && (best == "" || prio < best) {
				best = prio // "P0" < "P1" < "P2" < "P3": the highest priority
			}
		}
		return best, best != ""
	case "labeled":
		if p.Label != nil {
			return labelPriority(p.Label.Name)
		}
	}
	return "", false
}

// trigger queues and publishes the event. A failure to queue is returned, and
// HandleWebhook fails the delivery once the issue sync has run; a failure to
// publish is not (the queued event is retried by the drainer).
func (t *smeGitIssueTrigger) trigger(ctx context.Context, d Delivery) error {
	priority, ok := startsCalls(d)
	if !ok {
		return nil
	}
	p := d.Payload
	repo := p.Repository.Owner.Login + "/" + p.Repository.Name
	attrs := []any{"delivery", d.ID, "repository", repo, "issue", p.Issue.Number, "priority", priority}
	openedOn := t.now().UTC().Format(time.RFC3339)
	id, owned, err := t.repo.QueueObservedGitIssue(ctx, repository.ObservedGitIssue{Repository: repo, Number: p.Issue.Number},
		func(l repository.LinkedGitIssue) (json.RawMessage, error) {
			ev := events.CaseGitHubIssueOpenedPayload{
				Repository: repo, IssueNumber: p.Issue.Number, IssueURL: p.Issue.HTMLURL, Priority: priority,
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
		slog.ErrorContext(ctx, "sme git issue: could not queue the issue's calls", append(attrs, "err", err)...)
		return err
	case !owned:
		// An issue in a repository no SME team owns: nobody to call.
	default:
		slog.InfoContext(ctx, "sme git issue: priority issue seen on GitHub; calls queued", attrs...)
		publishGitIssueEvent(ctx, t.outbox, t.publisher, id, attrs...)
	}
	return nil
}
