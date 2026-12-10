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

// Package registry defines the Task type — the shape every sub-cron takes —
// and nothing else. cmd/server/main.go owns the actual list of registered
// tasks; this package deliberately has no built-in tasks of its own, so
// adding a real sub-cron never means editing this package.
package registry

import (
	"context"
	"time"
)

// Task is one registered sub-cron. See this component's own CLAUDE.md
// ("Adding a sub-cron") for the full walkthrough of adding a real one.
type Task struct {
	// Name is this task's stable identity — it is sent to entity-service as
	// scheduled_task_run.taskName and used as the ledger key. Renaming a
	// task orphans its prior history there; treat it like an API contract,
	// not a display label.
	Name string
	// Schedule is a standard 5-field cron expression (minute granularity)
	// — e.g. "0 2 * * *" for daily at 02:00 UTC — or a 6-field one with a
	// leading seconds field (e.g. "*/30 * * * * *") for faster cadences;
	// see internal/schedule.PeriodKey's own doc comment. Must be valid per
	// github.com/adhocore/gronx.IsValid, checked once at startup
	// (see cmd/server/main.go) rather than silently skipped every tick.
	Schedule string
	// Handler does the actual work for one period. A non-nil error is
	// recorded as a failed attempt (see engine.Engine.Tick) and never
	// retried more than once per driver tick — the ledger, not this
	// function, decides whether/when to try again.
	//
	// Handler must be idempotent per period: there is no checkpointing, so a
	// worker that crashes mid-run has its claim reclaimed once it looks
	// orphaned (see entity-service's StaleClaimAfterSeconds), and the next
	// claimant re-runs Handler from scratch for that same period key.
	Handler func(ctx context.Context) error
	// RetryBackoff is how far into the future the next retry is scheduled
	// after a failure. Defaults to the driver's own tick interval when
	// zero (see cmd/server/main.go) — there is no point backing off
	// shorter than how often this process even runs.
	RetryBackoff time.Duration
	// MaxAttempts caps how many times one period is attempted, the first
	// run included; 0 means no cap. Once a failed attempt reaches it, the
	// engine schedules no further retry for that period (the next period
	// supersedes it as usual). For a task whose retry repeats an outward
	// effect, such as acp_closure re-sending a notice whose record failed.
	MaxAttempts int
	// To/Cc are additional recipients emailed when this specific task
	// fails, on top of the standing ALERT_RECIPIENTS audience every task
	// already alerts (see engine.Engine.AlertRecipients' own doc comment)
	// — deliberately per-task, not shared: two sub-crons can alert
	// completely different extra audiences (e.g. a billing job's own
	// on-call team vs. a usage report's product owner). Set from
	// cmd/server/main.go's SUB_CRON_RECIPIENTS config (via
	// recipientsFor), not hardcoded here — see this component's own
	// CLAUDE.md, "Adding a sub-cron." Both nil is the common case: this
	// task has no audience beyond ALERT_RECIPIENTS. There is no separate
	// success email yet — see "Future: per-task report emails" in that
	// same doc.
	To []string
	Cc []string
	// RunNowNarrow is optional and set only by a task that supports the
	// narrowing flags of an on-demand run (--dry-run, --limit, --states; see
	// cmd/server/runnow.go). It returns the handler to run with the options
	// applied, and the effective settings to log. It may only tighten what the
	// task is configured with, never loosen it, and returns an error for a
	// value it cannot honour. Nil means the task takes no narrowing flags and a
	// run-now of it runs Handler as is.
	//
	// The one deliberate exception is time_card_report (--project-key, --to,
	// --cc): its flags may WIDEN a run, to a project that is not configured or
	// to an audience that is not the project's contacts. They exist so an
	// operator can send one customer's report on demand, or a safe test send to
	// themselves, which a configured list cannot express. Every address is
	// validated, the list is capped, and the run-now WARN says what changed.
	RunNowNarrow func(o RunNowOptions) (handler func(ctx context.Context) error, settings []any, err error)
	// RunNowFlags names the run-now flags RunNowNarrow honours ("--dry-run",
	// "--limit", "--states", "--from-date", "--to-date", "--recipients",
	// "--cc", "--to", "--project-key"). A flag on the command line that is not listed is refused for
	// this task rather than ignored.
	RunNowFlags []string
}

// RunNowOptions are the narrowing arguments of an on-demand run. A zero value
// means "not given".
type RunNowOptions struct {
	// DryRun forces a dry run.
	DryRun bool
	// Limit is the daily limit for this run; 0 means not given.
	Limit int
	// FullSweep forces a run to evaluate every project live (acp_closure).
	FullSweep bool
	// States is the subset of states to work; nil means not given.
	States []string
	// FromDate and ToDate are an explicit inclusive reporting window, plain
	// calendar dates as UTC midnights; both zero means not given. Only report
	// tasks that list them in RunNowFlags take them.
	FromDate, ToDate time.Time
	// Recipients and Cc replace the audience of one manual run; nil means not
	// given. Only report tasks that list them in RunNowFlags take them.
	Recipients, Cc []string
	// ProjectKey names the one project a manual run covers, whether or not it is
	// configured; empty means not given. Only time_card_report takes it, and for
	// that task Recipients carries its --to list.
	ProjectKey string
	// Managers limits a manual run of account_manager_product_usage_report to
	// these account managers' emails, sent for real; nil means not given.
	Managers []string
}
