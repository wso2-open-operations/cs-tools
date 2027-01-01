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

// Package acp is the acp_closure sub-cron: the Account Closure Process,
// moved here from integrations/acp-closure-service. One run evaluates every
// open project, sends the end-date and invoice notices that are due and
// suspends the projects that reached day 0. The rules live in the
// subpackages (closure, sweep, recipients, ...), which came over unchanged;
// this file only wires them to the engine. See this component's CLAUDE.md,
// "ACP closure".
package acp

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/entity"
	acpnotify "github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/sweep"
)

// EmailSender is the send surface ACP's notices go through: this
// component's notify.Sender, normally wrapped by notify.ForReport so a
// "debug" list in SUB_CRON_RECIPIENTS redirects every notice.
type EmailSender interface {
	SendEmail(ctx context.Context, to, cc []string, subject, htmlBody string) error
}

// Clients are the services one run talks to. CSM (entity-service) has the
// open-project list, closure states and notices sent; Salesforce (through
// sales-entity-service) has the dates, people, opportunities and invoices,
// and takes State__c=Suspended on suspension.
type Clients struct {
	CSM *entity.Client
	// SalesEntity is read by the live path and takes the State__c write of a
	// suspension. Nil only with Config.NoSalesEntityReads in a dry run.
	SalesEntity SalesEntity
	Email       EmailSender
}

// SalesEntity is the sales-entity-service client: the reads of the live path
// and the one write, a suspended project's State__c. Satisfied by
// *salesentity.Client.
type SalesEntity interface {
	sweep.SalesforceReader
	UpdateProjectStatus(ctx context.Context, id, status string) error
}

// Config is the ACP_* configuration, read in cmd/server/main.go.
type Config struct {
	// DryRun decides, sends and logs, but writes nothing to CSM or
	// Salesforce. ACP_DRY_RUN, default true. It does not stop emails: with
	// EmailEnabled the notices are sent, and because no notice is recorded
	// they are sent again on every run, so cmd/server allows that only with
	// a debug list.
	DryRun bool
	// EmailEnabled sends notices for real; when false they are only logged.
	// ACP_EMAIL_SEND_ENABLED, default false. A real run (DryRun false) needs
	// it: Run refuses one without it.
	EmailEnabled bool
	// AllowNonWSO2Recipients lets notices reach addresses outside
	// @wso2.com. ACP_ALLOW_NON_WSO2_RECIPIENTS, default false; production
	// only.
	AllowNonWSO2Recipients bool
	// StandingRecipients are the distribution lists added to every notice.
	// ACP_STANDING_CC_RECIPIENTS.
	StandingRecipients []string
	// TestProjectID scopes the run to one CSM project. ACP_TEST_PROJECT_ID.
	TestProjectID string
	// ExcludedProjectIDs are CSM project ids the run skips.
	// ACP_EXCLUDED_PROJECT_IDS.
	ExcludedProjectIDs map[string]bool
	// ExcludedProjectTypes are the project types the run skips.
	// ACP_EXCLUDED_PROJECT_TYPES. nil is the default list
	// (sweep.DefaultExcludedProjectTypes); an empty map excludes no type.
	ExcludedProjectTypes map[string]bool
	// RunOnWeekends runs on a Saturday or Sunday too. Set for a
	// TRYOUT_TASK=acp_closure only, which emails nobody but its debug list:
	// someone trying it out on a weekend must not read an empty run as "no
	// projects due".
	RunOnWeekends bool
	// DailyLimit caps how many projects one run acts on (a notice sent or
	// recorded, or a suspension attempted), most overdue first; 0 is no cap.
	// ACP_DAILY_LIMIT.
	DailyLimit int
	// OverdueGraceDays is the calendar days between the internal warning for a
	// project found past its end date and its suspension. ACP_OVERDUE_GRACE_DAYS.
	// nil is sweep.DefaultOverdueGraceDays.
	OverdueGraceDays *int
	// CustomerEmailMaxOverdueDays: a project more than this many days past its
	// end date is suspended without the customer notice; 0 is no limit.
	// ACP_SUSPENSION_CUSTOMER_EMAIL_MAX_OVERDUE_DAYS. nil is
	// sweep.DefaultCustomerEmailMaxOverdueDays.
	CustomerEmailMaxOverdueDays *int
	// Screening turns on hybrid evaluation: projects CSM's copy of the
	// Salesforce data shows cannot be acted on are skipped before any live
	// read (sweep.screen). ACP_SCREENING, default on.
	Screening bool
	// FullSweepWeekday is the Colombo weekday on which a screening run
	// evaluates every project live. ACP_SCREENING_FULL_SWEEP_WEEKDAY, default
	// Monday.
	FullSweepWeekday time.Weekday
	// FullSweep forces every project live for this run (--run-now
	// --full-sweep). It can only widen the live scope.
	FullSweep bool
	// Repair posts, for each record a live read shows has drifted from CSM's
	// copy, one Salesforce change event to entity-service's existing ingest.
	// ACP_REPAIR, default on. RepairMaxEvents bounds the events one run posts;
	// 0 is repair off. ACP_REPAIR_MAX_EVENTS, default 200.
	Repair          bool
	RepairMaxEvents int
	// NoSalesEntityReads (ACP_SALES_ENTITY_READS=off) makes no
	// sales-entity-service read at all: every decision is taken from CSM's
	// copy through entity-service, so there is no live confirmation, and
	// screening, the full sweep and the repair have nothing to compare and are
	// off. The State__c write of a suspension is a write and stays. The zero
	// value is reads on.
	NoSalesEntityReads bool
	// BulkReads (ACP_BULK_READS=on) lists the open projects with POST
	// /acp/projects/search and reads live only the projects the run has
	// something to do for. It applies only with NoSalesEntityReads. The zero
	// value is off.
	BulkReads bool
}

// repairFor is the run's repair setup, nil when repair is off.
func repairFor(clients Clients, cfg Config) *sweep.Repair {
	if !cfg.Repair || cfg.RepairMaxEvents <= 0 || clients.CSM == nil {
		return nil
	}
	return &sweep.Repair{Poster: clients.CSM, MaxEvents: cfg.RepairMaxEvents, DryRun: cfg.DryRun}
}

// screeningApplies reports whether this run screens, and when it does not
// although ACP_SCREENING is on, why. A run scoped to one test project is
// always live.
func screeningApplies(cfg Config, now time.Time) (apply bool, whyNot string) {
	switch {
	case !cfg.Screening:
		return false, ""
	case cfg.TestProjectID != "":
		return false, "a single-project run is always live"
	case cfg.FullSweep:
		return false, "--full-sweep"
	case now.In(operationsZone).Weekday() == cfg.FullSweepWeekday:
		return false, "the weekly full sweep weekday"
	}
	return true, ""
}

// Run returns the acp_closure handler. A sweep that could not list the
// projects, or one in which any project failed, returns an error, so the
// engine records the run as failed, alerts and retries it after the task's
// RetryBackoff. A retry is safe: notices sent and suspensions are recorded
// in CSM, so a project already handled is not handled again.
func Run(clients Clients, cfg Config) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		now := time.Now()
		runID := newRunID()
		slog.InfoContext(ctx, "acp: starting",
			"runID", runID,
			"dryRun", cfg.DryRun,
			"emailEnabled", cfg.EmailEnabled,
			"testProjectID", cfg.TestProjectID,
			"excludedProjectIDs", sortedKeys(cfg.ExcludedProjectIDs),
			"excludedProjectTypes", excludedTypesForLog(cfg.ExcludedProjectTypes),
			"dailyLimit", cfg.DailyLimit,
			"overdueGraceDays", overdueGraceForLog(cfg.OverdueGraceDays),
			"customerEmailMaxOverdueDays", customerEmailMaxForLog(cfg.CustomerEmailMaxOverdueDays),
			"screening", cfg.Screening,
			"repair", cfg.Repair && cfg.RepairMaxEvents > 0 && !cfg.NoSalesEntityReads,
			"salesEntityReads", !cfg.NoSalesEntityReads,
			"bulkReads", cfg.BulkReads && cfg.NoSalesEntityReads,
			"standingRecipientsCount", len(cfg.StandingRecipients),
		)

		// A real run records each notice and suspends on day 0 whether or
		// not the notice was emailed, so without email it would suspend
		// customers who were never told. cmd/server refuses this
		// configuration at startup; this is the last guard.
		if !cfg.DryRun && !cfg.EmailEnabled {
			return fmt.Errorf("acp run %s: refusing a real run with emails off: it would record notices nobody received and suspend on day 0", runID)
		}

		// The schedule is weekdays only, but a retry of Friday's run can
		// land on a Saturday. Succeeding without doing anything closes that
		// period; Monday's run is a new one and catches up.
		if isWeekend(now) && !cfg.RunOnWeekends {
			slog.WarnContext(ctx, "acp: Saturday or Sunday in Colombo: this run did nothing (no project evaluated, no notice sent, no project suspended); Monday's run catches up", "runID", runID)
			return nil
		}

		var updater interface {
			UpdateProject(ctx context.Context, id string, body []byte) ([]byte, error)
			CheckRecordWritable(ctx context.Context, id string, state []byte) error
			SuspendInSalesforce(ctx context.Context, sfID string) error
		} = sweep.NewWriter(clients.CSM, clients.SalesEntity)
		if cfg.DryRun {
			updater = &sweep.DryRunProjectUpdater{}
		}

		var ntf interface {
			Send(ctx context.Context, n acpnotify.Notice) (delivered bool, err error)
		} = &acpnotify.LoggingNotifier{Logger: slog.Default()}
		if cfg.EmailEnabled {
			ntf = &acpnotify.EmailNotifier{
				Sender:                 clients.Email,
				Logger:                 slog.Default(),
				AllowNonWSO2Recipients: cfg.AllowNonWSO2Recipients,
				StandingRecipients:     cfg.StandingRecipients,
			}
		}

		var details sweep.DetailSource
		var bulk sweep.BulkReader
		screening, whyNot := screeningApplies(cfg, now)
		repair := repairFor(clients, cfg)
		if cfg.NoSalesEntityReads {
			// Nothing live to confirm or compare against.
			details = sweep.CSMOnlyDetails(clients.CSM, clients.CSM)
			screening, whyNot, repair = false, "", nil
			if cfg.BulkReads {
				bulk = clients.CSM
			}
		} else {
			if clients.SalesEntity == nil {
				return fmt.Errorf("acp run %s: no sales-entity-service client: set ACP_SALES_ENTITY_* or ACP_SALES_ENTITY_READS=off in a dry run", runID)
			}
			details = sweep.NewSalesforceDetails(clients.SalesEntity)
		}
		if !cfg.DryRun && clients.SalesEntity == nil {
			return fmt.Errorf("acp run %s: a real run needs the sales-entity-service client for the State__c write of a suspension", runID)
		}
		if whyNot != "" {
			slog.InfoContext(ctx, "acp: screening is on but this run evaluates every project live", "runID", runID, "reason", whyNot)
		}
		ctx = entity.WithCorrelationID(ctx, runID)
		result, err := sweep.RunWith(ctx, clients.CSM, details, updater, ntf, now, cfg.TestProjectID, cfg.ExcludedProjectIDs,
			sweep.Options{Limit: cfg.DailyLimit, ExcludedTypes: cfg.ExcludedProjectTypes, OverdueGraceDays: cfg.OverdueGraceDays, CustomerEmailMaxOverdueDays: cfg.CustomerEmailMaxOverdueDays, Screening: screening, Repair: repair, Bulk: bulk})

		slog.InfoContext(ctx, "acp: finished",
			"runID", runID,
			"dryRun", cfg.DryRun,
			"stoppedEarly", err != nil,
			"projectsEvaluated", result.ProjectsEvaluated,
			"projectsExcluded", result.ProjectsExcluded,
			"projectsActed", result.ProjectsActed,
			"projectsScreenedOut", result.ProjectsScreenedOut,
			"projectsNotEvaluatedByLimit", result.NotEvaluatedByLimit,
			"projectsOverdueWarned", result.ProjectsOverdueWarned,
			"projectsOverdueWarningUndelivered", result.ProjectsOverdueWarningUndelivered,
			"projectsCustomerEmailSkippedOld", result.ProjectsCustomerEmailSkippedOld,
			"projectsSkipped", len(result.Skipped),
			"failureCount", len(result.Failures),
		)
		for _, f := range result.Failures {
			slog.ErrorContext(ctx, "acp: project failed", "runID", runID, "projectID", f.ProjectID, "err", f.Err)
		}
		// A skipped project's record needs fixing; a retry cannot help it,
		// so it does not fail the run (and alert on every retry).
		for _, s := range result.Skipped {
			slog.WarnContext(ctx, "acp: project skipped, its record needs fixing", "runID", runID, "projectID", s.ProjectID, "err", s.Err)
		}
		if err != nil {
			return fmt.Errorf("acp run %s: %w", runID, err)
		}
		return failuresError(runID, result.Failures)
	}
}

// maxFailedIDsInError caps how many project ids the failure alert lists;
// the log has every one with its error.
const maxFailedIDsInError = 20

// failuresError is the handler's error for a run in which projects failed,
// nil when none did. It names the run and the failed project ids, not
// their errors: the alert email carries this text, and the errors can
// include response bodies with customer data. The log has the full detail.
func failuresError(runID string, failures []sweep.ProjectFailure) error {
	if len(failures) == 0 {
		return nil
	}
	ids := make([]string, 0, min(len(failures), maxFailedIDsInError))
	for _, f := range failures[:min(len(failures), maxFailedIDsInError)] {
		ids = append(ids, f.ProjectID)
	}
	more := ""
	if n := len(failures) - len(ids); n > 0 {
		more = fmt.Sprintf(" and %d more", n)
	}
	return fmt.Errorf("acp run %s: %d project(s) failed: %s%s; see the log for each error", runID, len(failures), strings.Join(ids, ", "), more)
}

// operationsZone is the timezone "weekend" is judged in: UTC+05:30, the CS
// team's local time (Sri Lanka has no DST, so a fixed offset is exact and
// needs no tzdata in the container).
var operationsZone = time.FixedZone("UTC+05:30", 5*60*60+30*60)

// isWeekend reports whether now falls on a Saturday or Sunday in
// operationsZone. No emails go out on weekends, so the whole run is skipped
// — not just the sends. Skipping only the sends would break the notice
// cascade: a day-0 suspend on Saturday would flip the project to closed, and
// Monday's run would then treat its suspension notice as already handled
// and never send it. Skipping the run is safe instead because notice windows
// and suspension are threshold-based (days remaining <= window), so Monday's
// run picks up everything that came due over the weekend — a weekend day 0
// suspends on Monday.
func isWeekend(now time.Time) bool {
	switch now.In(operationsZone).Weekday() {
	case time.Saturday, time.Sunday:
		return true
	}
	return false
}

// ParseProjectIDs parses ACP_EXCLUDED_PROJECT_IDS: a comma-separated list
// of CSM project ids the run skips entirely, never fetching or evaluating
// them. Per an explicit design decision: this is for
// deliberate, verified business exclusions — expected to be empty in
// production almost all the time. Not a substitute for fixing genuine data
// issues; a project put here produces zero signal about whatever might
// actually be wrong with it. Entries are trimmed; empty ones are dropped.
func ParseProjectIDs(v string) map[string]bool {
	ids := map[string]bool{}
	for raw := range strings.SplitSeq(v, ",") {
		if id := strings.TrimSpace(raw); id != "" {
			ids[id] = true
		}
	}
	return ids
}

// customerEmailMaxForLog is the customer-email age limit in force (0 is no
// limit), the default for nil.
func customerEmailMaxForLog(n *int) int {
	if n == nil {
		return sweep.DefaultCustomerEmailMaxOverdueDays
	}
	return *n
}

// overdueGraceForLog is the grace days in force, the default for nil.
func overdueGraceForLog(n *int) int {
	if n == nil {
		return sweep.DefaultOverdueGraceDays
	}
	return *n
}

// excludedTypesForLog is the sorted excluded project types, the default list
// for nil.
func excludedTypesForLog(m map[string]bool) []string {
	if m == nil {
		m = sweep.DefaultExcludedProjectTypes()
	}
	return sortedKeys(m)
}

// sortedKeys returns m's keys in sorted order, so the same configuration
// logs the same way on every run.
func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// newRunID generates a UUID v4 identifying one run, forwarded as the
// correlation ID on every outbound call so a run's log lines and upstream
// requests can be tied together.
func newRunID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("acp: failed to read random bytes: " + err.Error())
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant bits
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
