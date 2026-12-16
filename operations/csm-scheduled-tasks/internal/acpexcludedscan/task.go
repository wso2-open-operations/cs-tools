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

// Package acpexcludedscan is the weekly excluded-projects report sub-cron: it
// fetches every project whose automatic-closure exclusion flag is set and
// mails a three-column table (project key, project name, suspended reason) to
// the ACP standing recipients, asking them to review the exclusions and turn
// each one off when it is ready.
//
// It depends on an entity-service build whose project search accepts the
// suspensionProcessOverridden filter. An older build would ignore it and
// return every project; acpexcludedreport.Fetch drops any project that is not
// flagged, so the report can never list an unflagged one, but it would page
// through every project to get there.
package acpexcludedscan

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acpexcludedreport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/notify"
)

// TaskName is the registry (and SUB_CRON_SCHEDULES / SUB_CRON_RECIPIENTS)
// name of the task.
const TaskName = "acp_excluded_projects_report"

// DefaultSchedule is every Monday at 05:00 UTC (10:30 in Colombo): after the
// day's acp_reopen_check (03:30) and acp_closure (04:00) runs, so the report
// shows the state they left.
const DefaultSchedule = "0 5 * * 1"

// Subject is the mail subject.
const Subject = "Projects excluded from automatic closure: weekly review"

// EmailSender is the subset of *notify.Client this package depends on.
type EmailSender interface {
	SendEmail(ctx context.Context, to, cc []string, subject, htmlBody string) error
}

// Options are the task's settings beyond its client and audience.
type Options struct {
	// PortalBaseURL is the CSM portal's base URL; when set, the project key
	// and name link to the project's page. Empty renders plain text.
	PortalBaseURL string
	// EmailsEnabled is cmd/server/main.go's ALERTS_ENABLED. When false the
	// handler succeeds without contacting entity-service.
	EmailsEnabled bool
}

// SendReport returns a registry.Task.Handler that mails the report to to (with
// cc). With no to the handler succeeds with a log line and sends nothing,
// unless the sender redirects (debug mail mode or a run-now override), which
// is how a report is tried without its real recipients. With no flagged
// project nothing is sent either: there is nothing to review, and a weekly
// "all clear" mail would only teach the recipients to ignore it.
func SendReport(s acpexcludedreport.Searcher, email EmailSender, to, cc []string, opts Options) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if !opts.EmailsEnabled {
			slog.Info("ACP excluded projects report: emails are disabled (ALERTS_ENABLED); not sent")
			return nil
		}
		if len(to) == 0 && !notify.Redirects(email) {
			slog.Info("ACP excluded projects report has no recipients (ACP_STANDING_CC_RECIPIENTS is empty); skipping")
			return nil
		}
		projects, err := acpexcludedreport.Fetch(ctx, s)
		if err != nil {
			return fmt.Errorf("acpexcludedscan: fetch projects: %w", err)
		}
		if len(projects) == 0 {
			slog.Info("ACP excluded projects report: no project is excluded from automatic closure; not sent")
			return nil
		}
		slog.Info("sending the ACP excluded projects report", "projects", len(projects), "to", len(to), "cc", len(cc))
		body := notify.RenderAcpExcludedProjectsReport(projects, opts.PortalBaseURL)
		if err := email.SendEmail(ctx, to, cc, Subject, body); err != nil {
			return fmt.Errorf("acpexcludedscan: send report: %w", err)
		}
		return nil
	}
}
