# Housekeeping, run-now, alerting and per-task report emails

Read when adding or changing any sub-cron schedule (it holds the `TZ=UTC` requirement), the housekeeping task, `--run-now`, failure alerting, per-task report emails, or considering event publishing.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Housekeeping

`internal/housekeeping.CleanupResolvedRuns`, registered as `"housekeeping_cleanup"`, is this
component's first real sub-cron and the thing that finally calls
`DELETE /scheduled-tasks/attempts?resolvedBefore=<ts>` — that endpoint existed in entity-service
from the start (see that repo's own CLAUDE.md, "Scheduled task runs"), but nothing called it until
this. Deletes every `scheduled_task_run` row that succeeded or was superseded more than
`HOUSEKEEPING_RETENTION_DAYS` (default 30) ago, by its own resolution time — a row still
failed/retrying is never touched, regardless of age. Default schedule `0 3 * * *` (daily at 03:00,
a low-traffic hour); override via `SUB_CRON_SCHEDULES` like any other task. `envDays`
(`cmd/server/main.go`) parses the retention setting as a plain integer number of days rather than
requiring Go duration syntax (`"720h"`) — friendlier for a "how many days of history" knob.

`housekeeping.CleanupAttachmentUploads`, registered as `"attachment_upload_cleanup"` (daily at 03:30), is a
trigger only: it calls entity-service's `POST /attachments/uploads/cleanup`, which marks uploads that were never
confirmed `FAILED` and removes unlinked comment images and report drafts from Azure itself. This component's
client id must be in entity-service's `M2M_CLIENT_IDS` (the endpoint is internal-only). A file that could not be
removed is logged as a warning and tried again next run; only a failed call fails the run.

`housekeeping.ExpireClosedAttachments`, registered as `"attachment_retention_expire"` (daily at 04:00), removes the
files of work items that have been closed for `ATTACHMENT_RETENTION_DAYS` (default 90, at least 30). It is a trigger
only: it calls entity-service's `POST /attachments/retention/expire`, which removes the files from Azure and marks
the rows `EXPIRED`. It deletes customers' files, so it is **off unless `ATTACHMENT_RETENTION_ENABLED=true`** and it
**starts as a dry run** (`ATTACHMENT_RETENTION_DRY_RUN` defaults to `true`): read the `expired` count in the log,
then set it to `false`. It asks for `ATTACHMENT_RETENTION_BATCH_SIZE` (default 100) at a time while entity-service
says there are more, at most 20 pages a run, and stops at a page where nothing was removed. If any file could not
be removed the run fails once the pages are done (so the ledger shows it); those files are tried again next run,
behind the others. A value below 30 days refuses to start. A `TRYOUT_TASK=attachment_retention_expire` is always forced to a dry run. Deploy entity-service with
migrations 0284 and 0285 first, and this component's client id must be in its `M2M_CLIENT_IDS`.

Cron expressions have no timezone of their own — `internal/schedule.PeriodKey` interprets every
schedule (this one included) in whatever `time.Time.Location()` the process's clock returns, i.e.
the container's local time. "03:00" only means 03:00 UTC if the deployment actually runs with
`TZ=UTC`; a non-UTC container silently shifts every period key by its own offset. Set `TZ=UTC` in
the Choreo component's environment rather than relying on the platform's default.

If a task is later removed from the registry entirely while it still has an open failed row, that
row is orphaned: nothing ever supersedes it (superseding only happens on a future `Attempt` call
for that same task name, which no longer exists), and `housekeeping_cleanup` only deletes resolved
(succeeded/superseded) rows, never an open one — so it sits in `status=failed` monitoring output
indefinitely. Deregistering a task requires manually resolving or deleting its open row in
entity-service; there is no automatic cleanup for this case.

## Running a task now (`--run-now`)

`--run-now=<task name>` runs that task's handler once, right now, then exits (0 on success, 1 on failure), so an
operator does not have to edit an env var and remember to revert it. Any task registered in this process can be
named (`cmd/server/runnow.go`). It is **real**: unlike `TRYOUT_TASK` it is not forced to a dry run and not forced
to a debug audience. At start it logs one WARN with the task name and its effective settings, so it is visible
in Choreo logs.

Refusals (non-zero exit, a message, never a fall-through to the schedule): an unknown flag, a stray positional
argument, an empty or malformed value, `--run-now` together with `TRYOUT_TASK`, and a name that is not a
registered task. A task is registered only when its own enable flag and config allow it (for example
`case_autoclosure` only with `AUTOCLOSURE_ENABLED=true`), so a disabled task is refused as "not a registered
task", and the message lists the registered names.

| Argument | Meaning |
|---|---|
| `--run-now=<task>` | Run that registered task once now |
| `--dry-run` | Force a dry run. Only for tasks with a narrowing hook (today `case_autoclosure`, `incident_autoclose` and `acp_closure`) |
| `--limit=N` | Daily limit for this run, `N` > 0; at most the configured limit when that is non-zero. Same tasks as `--dry-run` |
| `--full-sweep` | Evaluate every project live, no screening, for this run. `acp_closure` only |
| `--states=a,b` | Work only these states, each among the configured ones. `case_autoclosure` only |
| `--from-date=YYYY-MM-DD` `--to-date=YYYY-MM-DD` | Report an explicit inclusive window, plain dates in Asia/Colombo. Only `cs_worklogs_weekly_report` and `cs_worklogs_daily_report`. Both are required together, `--to-date` not before `--from-date`, at most 92 days (the entity-service cap), else a startup error. Weekly uses the range as is (any length up to 92 days); daily needs `--from-date` equal to `--to-date` |
| `--recipients=a@x,b@y` `[--cc=c@x]` | **Replace** the report's whole audience for this one run (To and Cc both; see "Recipient override" below). Every report task takes it. Plain comma list, no spaces or display names; an empty entry, whitespace, or a malformed or dotless-domain address is a startup error. `--cc` needs `--recipients` |
| `--project-key=KEY` `--to=a@x,b@y` `--cc=c@x` | **Only `time_card_report`** (see "Monthly time card report" below). `--project-key` runs one project, configured or not; `--to` replaces the project's derived contacts with your list (one mail, all in To); `--cc` adds copies. Same address rules as `--recipients`, at most 50 addresses per list, one bare key. `--to` and `--recipients` cannot be combined; every other task refuses `--to` and `--project-key` |
| `--managers=a@x,b@y` | **Only `account_manager_product_usage_report`**: send only these account managers' emails, for real (see "Monthly account manager product usage emails"). At most 100 addresses, same address rules as `--recipients` |

`--dry-run`, `--limit` and `--states` are valid only together with `--run-now`, and only for a task that
implements the optional `registry.Task.RunNowNarrow` hook; any other task exits non-zero with `<flag> is not
supported by task <name>`. The hook can only tighten the task's configured values, never loosen them. Do not add
per-task flags to a task that does not need them.

The window flags are valid only with `--run-now` and only for the two CS Worklogs report tasks, and the recipient
flags only for report tasks (each lists them in `registry.Task.RunNowFlags`; any other task exits non-zero with
`<flag> is not supported by task <name>`, and the report tasks refuse `--dry-run`, `--limit` and `--states` the same way). They are
refused together with `TRYOUT_TASK`, like every run-now, so they cannot weaken the tryout's debug-recipients rule.
`--recipients` wins over a `debug` list in `SUB_CRON_RECIPIENTS`. The subject of a window run is prefixed
`[Manual range]`, and `[Test copy]` when recipients are replaced; a scheduled run's subject is unchanged.

Example (test a custom week to one inbox, nothing reaches the real audience):

```
csm-scheduled-tasks --run-now=cs_worklogs_weekly_report --from-date=2030-01-07 --to-date=2030-01-15 \
  --recipients=jane.doe@example.com --cc=john.roe@example.com
```

**Recipient override (`--recipients`, `--cc`).** Valid for every report task: the two CS Worklogs reports,
`migration_case_report`, `open_cases_report`, `stale_cases_report`, `unresolved_products_digest`, the three
`product_regression_report_*`, `eol_product_usage_report`, `deprecated_product_usage_report`, `account_manager_product_usage_report`, `plg_overview_report` (when enabled) and the two `query_hours_*` tasks (`reportTaskNames` in `cmd/server/runnow.go`; startup
refuses to run if one of them is registered without the hook, `tasksMissingReportRunNow`). One mechanism: each task's
`RunNowNarrow` is `reportRunNow(normal, raw, build)` (the CS Worklogs ones `worklogsRunNow`, which also takes the window
flags), and `build` is the task's own handler constructor, so the scheduled `Handler` is untouched. With
`--recipients`, `build` gets `notify.ForRunNow(raw, recipients, cc)`: the mail goes to the given addresses only, the
Cc is the `--cc` list or empty, the subject is prefixed `[Test copy]`, and a notice at the top of the body names the
real To and Cc, which are never addressed. The To passed to the handler is the task's real To, or the override list
when it has none (`orRecipients`), so a task that skips or errors on an empty audience still sends. The explicit list
wins over the task's `debug` list (the override sender wraps the raw client, not the debug-mode one); without
`--recipients` a run-now still honours the debug list. Failure alerts to `ALERT_RECIPIENTS` are not affected. The
rota reminders send to the rota's people, not a report audience, and are not covered. Refused with `TRYOUT_TASK` and
without `--run-now`; `--cc` needs `--recipients`; `ALERTS_ENABLED=false` still silences the mail. The log carries
counts of replaced recipients, never the addresses. A report that sends nothing when it has nothing to report stays
silent, and a query-hour notification whose account has no internal owner is still skipped (that task also
recomputes and stores thresholds, as every run of it does, so a `--recipients` run of it consumes the crossings it
finds: the real owners never get those notices later, and the run-now WARN carries a `warning` key saying so).

Example: `csm-scheduled-tasks --run-now=migration_case_report --recipients=jane.doe@example.com`. It needs the normal
env (entity-service, email service, `ALERTS_ENABLED=true`) but no recipient config.

**Ledger.** An override run writes **no ledger row**, like every run-now: `runOnDemand` runs the handler and exits
without the engine, so `ledger.Attempt`, `Complete` and `Fail` are never called (`cmd/server/main.go`, the run-now
branch returns before `engine.New`). It therefore cannot mark a scheduled period done or take its claim, and the
next scheduled run is unaffected. The flip side is the one stated below: the report mails are not idempotent.

**Email.** A run-now of a task that sends email sends to its real recipients, or to its `debug` list in
`SUB_CRON_RECIPIENTS` if it has one, exactly as a scheduled run does. `ALERTS_ENABLED=false` still silences the
report emails. Use `TRYOUT_TASK` to see a report land in a debug inbox without touching the real audience.

**It writes no ledger row.** A row would either mark the period done (suppressing the scheduled run) or compete
with it for the claim. The consequence is plain: the scheduled run for the same period still fires, so a task
that is **not idempotent** sends or does its work again. Safe to run now are the idempotent tasks only. From
reading the handlers' code and doc comments (a judgement, not a test):

- **Idempotent (safe):** `case_autoclosure` (entity-service's per-ticket compare-and-set claim and its audit-table
  daily limit); `incident_autoclose` (entity-service's row-locked re-check and per-call daily budget); `acp_closure` (each notice and suspension is recorded in CSM, so the scheduled run does not repeat
  them; it is a real run, sending real notices and suspending, with the configured `ACP_*` settings);
  `acp_reopen_check` (entity-service records each reopen); `product_discussion_reconcile` (writes only what differs from GitHub, deduplicated); `product_discussion_sla_snapshot` (one snapshot per day, replaced on a re-run by entity-service); `product_discussion_webhook_redelivery` (redelivers only deliveries still failed; a re-run finds fewer); `usage_rollup_daily`, `usage_rollup_monthly` (rebuild rows, documented idempotent);
  `housekeeping_cleanup` (deletes resolved rows older than retention); `publish_scheduled_announcements` and
  `cloud_status_webhooks` (a handled item leaves the due or pending set; documented idempotent per period);
  `rota_manual_reminder` (claims waiting requests, each reported once).
- **Not idempotent (will send again):** the report and digest emails, whose handlers send a mail on every run:
  `stale_cases_report`, `open_cases_report`, `plg_overview_report`, `migration_case_report`, `cs_worklogs_daily_report`,
  `cs_worklogs_weekly_report`, `query_hours_weekly_report`, the `product_regression_report_<key>` monthly reports,
  `eol_product_usage_report` (a run-now sends whatever the date),
  `time_card_report` (customer-facing: a repeat mails every contact of the project again).
  `unresolved_products_digest` also mails every run it finds anything.
- **Not verified (handler not read for this):** `availability_recalculation` (a recompute sweep, likely safe, not
  confirmed), `query_hours_usage_notifications` (mails crossings it derives in process; whether a repeat re-sends
  depends on stored state), `rota_weekday_reminder`, `rota_monday_reminder`, `rota_weekend_notice`, `rota_weekend_reminder` (the weekend
  notice records its send in entity-service, the weekday reminder was not checked for a repeat guard).

When unsure, treat it as not idempotent.

**Example: staged rollout of case auto-closure.** Set `AUTOCLOSURE_ENABLED=true` and `AUTOCLOSURE_SCHEDULED=false`
(the task stays configured but the normal tick never fires it; anything but a boolean refuses to start), then,
from a Choreo Manual Task component (or the scheduled task, if it accepts per-run arguments), run in order,
reading the logs between steps:

1. `--run-now=case_autoclosure --dry-run` : see what is due, change nothing.
2. `--run-now=case_autoclosure --states=solution_proposed --limit=20` : a small real batch of one state.
3. Raise `--limit`, then drop `--states` (or add `awaiting_info`), as far as `AUTOCLOSURE_DAILY_LIMIT` and
   `AUTOCLOSURE_STATES` allow.

When satisfied, set `AUTOCLOSURE_SCHEDULED=true` (or remove it) so the daily 02:30 UTC run takes over. For this task
the run-now is safe beside the scheduled run for the reason above: entity-service decides everything. Its
`--limit` may not exceed `AUTOCLOSURE_DAILY_LIMIT` unless that is `0`, and `--states` must be within
`AUTOCLOSURE_STATES` (both when unset). The price of no ledger row: a run-now is not in the run history, only in
the logs (`run-now: ...`).

## Alerting

Two layers, combined:

- `ALERT_RECIPIENTS` (env var) is a standing ops/on-call audience — emailed on every failed
  attempt, for every task, unconditionally. Most tasks will leave `To`/`Cc` unset and rely on this
  alone.
- `registry.Task.To`/`Task.Cc` are additional recipients specific to that one task, populated from
  `SUB_CRON_RECIPIENTS` (see below) — set only for the sub-crons that need a different or extra
  audience, e.g. a billing job's own on-call team alongside the standing list. `To` gets merged
  into the same `To` line as `AlertRecipients` (not `Cc`), so a task's own recipients and the
  standing list both land as real primary recipients, not one buried in Cc; `Cc` stays purely
  per-task.

A task's failures send no email only if **both** `ALERT_RECIPIENTS` and that task's own `To` are
empty — it still fails and retries normally either way, just silently as far as email goes.

`ALERTS_ENABLED` (env var, default `true`) is a global kill switch above both layers —
`engine.Engine.AlertsEnabled` — for going quiet during a maintenance window or a known-noisy period
without editing any recipients config. Despite the name, it's not limited to failure alerts: it's
the single switch for every email this component sends, so `stale_cases_report`'s and
`open_cases_report`'s own report emails (see "Stale cases report"/"Open cases report" above) each
read the same underlying value directly too, since neither is sent through `Engine.recordFailure`
at all. For a failed task, `false` only silences the email — the failure is still recorded in
entity-service and logged either way, and retries proceed normally. For either report task
specifically, `false` skips the entity-service query and report rendering entirely, not just the
send (see `stalecases.SendReport`/`opencases.SendReport`'s own doc comments) — the task still
succeeds and its ledger row still updates, it just does no work that tick. When `ALERTS_ENABLED` is
`false`, `EMAIL_BASE_URL` is also no longer required at startup even if recipients are configured,
since no email will ever actually be sent — see cmd/server/main.go's startup check.

**Every single failed attempt sends an alert, not just a final give-up** — there is no "fully
failed" or exhausted state in this design (see "The core mechanism" above), so this fires each time
a handler returns an error, however many times that happens before the task either succeeds or gets
superseded by its own next period. A task retrying every tick for hours alerts every tick too; if
that's too noisy for a given task in practice, the fix is a notification-frequency policy layered
on top later, not a retry cap.

The email itself (`internal/notify/templates/alert.html`, rendered by `notify.RenderAlertEmail`) is
a plain HTML template in the same table-based, configurable-branding style (see "Logo and company
name" below) `integrations/csm-notification-service`'s own templates use (`escapeHTML`/
`escapeMultiline` mirror that service's own functions of the same name) — task name, period,
attempt count, next retry time, and the failure's error message.

The engine itself still never sends a success email on any task's behalf — `stale_cases_report`'s
and `open_cases_report`'s own reports (see "Stale cases report"/"Open cases report" above) are each
sent from inside that task's own handler, not through this alerting path at all. See "Per-task
report emails" below for why that's not a generic engine feature.

## Per-task report emails

`engine.recordSuccess` still only ever updates the ledger — it never sends anything, and
`registry.Task` still has no generic "report recipients" field. A generic one-size-fits-all "task
succeeded" template was tried and dropped early on: different sub-crons want genuinely different
report content (a usage report reads nothing like a billing summary), so one shared shape would
either stay generic to the point of being useless or grow special cases per task.

`stale_cases_report`, `open_cases_report` (see "Stale cases report"/"Open cases report" above),
`migration_case_report` and the three `product_regression_report_*` tasks (see "Monthly product regression
reports" above) are the real instances of the shape that replaced it. `migration_case_report` differs in
two ways worth knowing: entity-service builds the whole report (`GET /reports/migration-cases`,
client in `internal/migrationreport`) and derives part of the audience from the team table, so the
task merges those mail groups with its own `SUB_CRON_RECIPIENTS` entry (`migrationscan.Audience`)
and **fails the run when the merged audience is empty** rather than quietly skipping — a scan nobody
receives looks exactly like a quiet week. Its `registry.Task` leaves `To`/`Cc` nil so failure
alerts reach `ALERT_RECIPIENTS` only, never the team mail groups. Each sub-cron's own package
(`internal/stalecases`, `internal/opencases`) owns its own template
(`internal/notify/templates/{stale,open}_cases_report.html`, following `alert.html`'s pattern) and
its own recipients (its own `SUB_CRON_RECIPIENTS` entry, passed in as plain `to`/`cc` slices) — the
report is sent from inside the `Handler` closure itself, entirely outside `engine.Engine`'s own
success/failure path. What they *do* share is the long-open report client (`internal/longopenreport.Client`)
and the row-rendering helpers in `internal/notify` (`humanizeState`/`severityLabel`/etc.) — real,
already-duplicated logic worth sharing, as distinct from the report's own template/copy, which
stays owned per task on purpose. A future report-sending sub-cron follows the same split: reuse
whatever's genuinely identical (a case-search method, a rendering helper), but keep its own
template, its own render function, and its own recipients wired through in `cmd/server/main.go` —
there still isn't, and isn't meant to be, one shared "send a report" mechanism in `engine`.

## Future: events

Not built yet. `engine.Engine`'s `recordSuccess`/`recordFailure` are the one place a status
transition (succeeded/failed/superseded) is known — a future `onTransition(task, period, status)`
hook there, publishing to Event Hub, would be a small addition rather than a rework, and would let
email delivery move from "this component sends it" to "this component publishes,
`csm-notification-service` sends it" — the same division of labor the rest of this system already
uses for `case.*` events. `superseded` transitions aren't currently observable at all from this
component's own code (entity-service's `Attempt` response doesn't report whether it just
superseded something) — that's a real gap if a "period X was abandoned" notice is wanted later; it
would need a small addition to the `ClaimScheduledTaskRunResponse` contract, not just to this
component.
