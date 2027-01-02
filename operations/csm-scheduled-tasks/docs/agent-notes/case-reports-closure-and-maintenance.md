# Case reports, case auto-closure, audit log maintenance, usage rollups, product digests

Read when changing the stale cases or open cases reports, case auto-closure, audit log maintenance, usage rollups, the unresolved products digest, or looking for the outage emails that moved out.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Stale cases report

`internal/stalecases.SendReport`, registered as `"stale_cases_report"`, is this component's first
sub-cron that sends an email on success rather than only on failure; see "Per-task report emails"
below for why that's not a generic engine feature. It mails entity-service's long-open cases report:
`internal/longopenreport.Client` calls `GET /reports/long-open-cases?olderThanDays=30` (same base URL
and OAuth client credentials as the other entity-service clients, no extra env vars) and
`notify.RenderLongOpenCasesReport` renders the result as two tables, in this order: "Ongoing cases"
(the report's `cases`, projects that are not being onboarded) and "Ongoing cases on onboarding
projects" (`onboardingCases`). Columns: Case, Choreo Labs Case ID, Integration CS Team, Assignee, State,
Severity (S0-S4), Last updated, Created. Which cases count as ongoing, the split between the tables, the
oldest-first order and the per-table row cap all live in entity-service; this task only fetches,
renders and sends. The 30-day window is a fixed constant (`staleCaseOlderThanDays` in
`cmd/server/main.go`), not an env var, and the subject is
`[Action-Required][Report] Cases open for more than 30 days`.

This depends on the entity-service long-open cases endpoint: deploy entity-service first. Against an
entity-service without it the task fails (404) and the engine alerts.

A table that entity-service cut at its cap carries a "Showing only the oldest N of TOTAL" note, and an
empty table shows "No cases." If both tables are empty the report omits itself: nothing is sent, a
count-only line is logged, and the run succeeds. Both case columns link to `<CSM_PORTAL_WEB_BASE_URL>/cases/<case UUID>` (the `id` of each report row; the portal cannot open a case by number or internal ID), as plain text when the base is unset or a row has no `id`.

Default schedule `0 7 * * *` (daily at 07:00, same `TZ=UTC` caveat as "Housekeeping" above);
override via `SUB_CRON_SCHEDULES`.

Recipients are **not** `ALERT_RECIPIENTS`: that standing audience is about failure alerting, not
report distribution. This task's report goes only to its own `SUB_CRON_RECIPIENTS` entry (`"to"`/
`"cc"`, the same config surface every task's failure-alert recipients use; see "Alerting" below);
a deployment that wants the same people getting both configures the same addresses in both places.
If this task isn't mentioned in `SUB_CRON_RECIPIENTS` at all (`to` is empty), or `ALERTS_ENABLED` is
false, the handler skips the entity-service call entirely and just succeeds. A fetch or send failure
returns an error. `--run-now=stale_cases_report --recipients=... [--cc=...]` works through
`reportRunNow` like every report: it mails the override list only, even for a task with no `to` of its
own.

## Open cases report

`internal/opencases.SendReport`, registered as `"open_cases_report"`, is a narrower, more urgent
sibling of "Stale cases report" above: it flags a case nobody has even started working on yet,
rather than any case that's merely been open a long time. It mails entity-service's
open-before-yesterday report: `internal/longopenreport.Client.OpenBeforeYesterday` calls
`GET /reports/long-open-cases?variant=open-before-yesterday` (same client, base URL and OAuth client
credentials as the stale cases report) and `notify.RenderOpenCasesReport` renders its `cases` (oldest
first). Which items count (a case, service request or security report analysis, as each row's `type`
says; engagements and announcements are left out; state exactly `open`, created before the start of yesterday), the
calendar-day boundary (computed by entity-service in Asia/Colombo, not by this task) and the row cap
(5000) all live in entity-service; this task only fetches, renders and sends. Columns: Case, Type
(Case, Service request, Security report analysis), Account, Assigned To, State, Severity, Days Open
(whole days since creation, computed here at send time), Updated. Each row's number links to the item's
CSM portal page, built from `CSM_PORTAL_WEB_BASE_URL` and the item's UUID (`/cases/<id>`,
`/operations/service-requests/<id>` or `/security-center/security-reports/<id>`); plain text when the
base is unset or the row has no id or a type with no known route. With no matching rows no mail is
sent. Subject: `[Immediate-Action-Required][Report] Opened before yesterday cases`.

If the report has no cases the task sends nothing (a count-only line is logged) and succeeds, as
the original report does. If entity-service cut the list at its cap (`casesTruncated`), the mail
is still sent and says "This list is cut: showing only the oldest N of TOTAL".

This depends on the entity-service `variant` parameter: deploy entity-service first. Against an
entity-service without it the parameter is ignored and the default age-based report would come
back, so deploy order matters.

Default schedule `30 3 * * *` (daily at 03:30 UTC, which is 09:00 Asia/Colombo, when the original
report sends; same `TZ=UTC` caveat as "Housekeeping" above, since it's a cron schedule); override
via `SUB_CRON_SCHEDULES`. Recipients work exactly like "Stale cases report" above: this task's own
`SUB_CRON_RECIPIENTS` entry, unrelated to `ALERT_RECIPIENTS`, no report sent (and no entity-service
query run) if empty. Has its own template (`internal/notify/templates/open_cases_report.html`) per
this component's own "Per-task report emails" below. `--run-now=open_cases_report
--recipients=... [--cc=...]` works as for the other report tasks.

## Case auto-closure

`internal/autoclosure.Run`, registered as **`case_autoclosure`** (default schedule `30 2 * * *`: 02:30 UTC =
08:00 IST, daily including weekends, the slot of the legacy job it replaces; TZ=UTC caveat as above, and the real
firing is the first driver start after the slot), reminds and closes tickets that sit in Awaiting Info / Solution Proposed with no activity.
**Off unless `AUTOCLOSURE_ENABLED=true`**: it comments on and closes customers' tickets, so it is never on by
accident. This component's client id must be in entity-service's `M2M_CLIENT_IDS`. entity-service's `AUTOCLOSURE_SYSTEM_USER_EMAIL` is optional: empty acts as "System user" (no user row, no `closed_by`).

This task is a **trigger only**. Everything that decides anything (eligibility, whether a ticket is still due,
the comment text, how it is closed, the daily limit) is in entity-service; see its CLAUDE.md, "Case
auto-closure". Each run works through four stages in order -- `release_hold`, `close`, `second_reminder`,
`first_reminder` -- asking `POST /autoclosure/candidates` for what is due and `POST
/autoclosure/cases/{id}/advance` for each ticket. A ticket moves at most one stage per run.

- A failure on one ticket never stops the others; a failed listing does not stop the other stages.
- The run **returns an error if anything failed**, so the engine alerts and retries on the next tick. That is
  safe: tickets already advanced are no longer due, and entity-service takes what today has already done off the
  daily limit, so the limit holds across retries.
- The alert lists at most 10 failures and counts the rest.
- **Paging.** A listing returns at most one page, so each stage asks again until nothing new comes back (at most 20 passes of 500 new tickets, but entity-service never returns more than 5,000 in one listing, so at most 5,000 tickets are attempted per stage per run; the request limit grows with the tickets already attempted so ones that stay due -- skipped or failed -- do not hide those behind them). One known edge: entity-service also clamps a listing to the day's remaining budget, so when the budget is almost spent and the tickets at the front of the list are skipped or failed, the loop can stop early with later due tickets left; harmless because the budget is nearly gone. A ticket is attempted once per run. With a non-zero daily limit that limit bounds a day's work; with `AUTOCLOSURE_DAILY_LIMIT=0` (no cap) only the 20-pass page cap per stage and the schedule do, so a large backlog is then worked through at that pace.
- The summary log line carries evaluated / reminded / closed / holdsReleased / wouldAdvance / skipped / failed / **quarantined**. Quarantined is how many due tickets entity-service left out because they failed the stage 3 times in 7 days; when it is above zero the run also logs a WARN saying nobody will be reminded or closed for them until someone looks (`case_autoclosure_event`, outcome `FAILED`). It deliberately does **not** fail the run: a failed run alerts, and is retried and alerted again every tick, so a permanent quarantine would become the permanent alert noise the cap exists to remove. Getting this in front of a person by email needs the per-task report email that does not exist yet (see "Future: per-task report emails"); until then watch the log or alert on the WARN.
- **A dry run is not sign-off on closures.** It claims nothing, so it can only preview what is due *now*: first reminders for tickets still at `DEFAULT`, plus whatever second reminders and closes already-advanced tickets (for example from the old flow's steps) are due for. Tickets reach the second reminder and the close only after a real first reminder has moved them, so a clean dry run on a fresh backlog says nothing about the close stage. Validate the close rules on a small real batch first (`AUTOCLOSURE_STATES=solution_proposed`, a low `AUTOCLOSURE_DAILY_LIMIT`).

| Env var | Default | Meaning |
|---|---|---|
| `AUTOCLOSURE_ENABLED` | `false` | Register the task |
| `AUTOCLOSURE_SCHEDULED` | `true` | `false` keeps the task configured but off the schedule: the normal tick never fires it, and it runs only on demand with `--run-now=case_autoclosure` (see "Running a task now"). Affects only this task. Needs `AUTOCLOSURE_ENABLED=true` to matter; anything but a boolean refuses to start |
| `AUTOCLOSURE_INTERVAL_DAYS` | `7` | Days each stage waits (calendar days); above 365 refuses to start |
| `AUTOCLOSURE_DAILY_LIMIT` | `500` | Reminders + closures per UTC day, across all stages; `0` = no cap |
| `AUTOCLOSURE_DRY_RUN` | `false` | Decide and log only (entity-service records `DRY_RUN` audit rows, not counted against the budget; this task spends the daily limit itself, so the totals are what a real run would do). **A `TRYOUT_TASK=case_autoclosure` is always forced to a dry run**: a tryout skips the ledger but still talks to the real entity-service, and would otherwise comment on and close real tickets |
| `AUTOCLOSURE_STATES` | both | Comma list of `awaiting_info`, `solution_proposed`. Run `solution_proposed` alone first, add `awaiting_info` after watching it; an unknown value refuses to start |
| `AUTOCLOSURE_TEMPLATES` | built-in | JSON `{"<state>.<kind>": "text"}` overriding comment wording; kinds `first_reminder`, `second_reminder`, `closure`; a malformed value refuses to start (it would otherwise silently post the built-in wording) |

First run: expect a large backlog (thousands of eligible tickets); the daily limit spreads the notifications over
days. Set a hold on tickets that customers asked to keep open **before** enabling.

## Incident auto-close

`internal/incidentautoclose.Run`, registered as **`incident_autoclose`** (default schedule `0 * * * *`, hourly;
TZ=UTC caveat as above), closes incidents that have been Resolved for `INCIDENT_AUTOCLOSE_DAYS` (default 14, the
threshold measured in the previous system: 399 of 400 of its auto-closes came 14 days after resolution), with no
comment and no work note. It follows the decisions made for "Case auto-closure" above rather than new ones:

- **Off unless `INCIDENT_AUTOCLOSE_ENABLED=true`.** It closes incidents, so it is never on by accident. Run it once
  per environment with `INCIDENT_AUTOCLOSE_DRY_RUN=true`, review the count (including the incidents with no
  `resolved_on`, measured from their last update), then enable it. Deploy entity-service with migration 0273 first.
- **The close is entity-service's own incident update**, as the system user `AUTOCLOSURE_SYSTEM_USER_EMAIL`
  (optional; empty acts as "System user" with no user row, so `closed_by` stays empty), the same user case
  auto-closure closes as. In dual-write the close is therefore mirrored to the backing data source like any other
  incident update. The previous system's own auto-close job still closes its copy until it is retired; while both
  run, a mirrored close of an incident that job already closed may be refused there, which is recorded in
  `sn_writeback_failures` and never undoes the close in Postgres (not verified against the backing data source).
  Switching that job off before enabling this under dual-write is a decision for the team, as it is for case
  auto-closure. Once it is retired, this task is what closes both copies.
- **Config is checked at startup**, as `autoclosure.RunConfig.Validate` is: a day count outside 1-3650 (what
  entity-service accepts) refuses to start rather than failing and alerting every hour. So does a daily limit
  that is negative, above 100000 or not a whole number, and a non-boolean `INCIDENT_AUTOCLOSE_SCHEDULED`.
- **Daily limit.** `INCIDENT_AUTOCLOSE_DAILY_LIMIT` is sent as `dailyLimit` on every request. entity-service
  subtracts the incidents closed since 00:00 UTC today from it and recomputes that from its database on every
  call, so no state is carried between pages or runs. **Manual closes count toward the limit**, so a busy day of
  hand-closing leaves the job less (or nothing). When the response says `dailyLimitReached` the run stops: it is
  logged at Info, is not an error and does not alert, and the run succeeds; the rest waits for the next run or the
  next UTC day. `0` or unset is no cap.
- **Staged rollout**, as for case auto-closure: `INCIDENT_AUTOCLOSE_SCHEDULED=false` keeps the task registered
  (so `--run-now` and `TRYOUT_TASK` find it) but off the engine tick, the same mechanism as
  `AUTOCLOSURE_SCHEDULED=false`. Then, from a Choreo Manual Task component, reading the logs between steps:
  1. `--run-now=incident_autoclose --dry-run` : review how many are due (a dry run asks one page only).
  2. `--run-now=incident_autoclose --limit=20` : a small real batch.
  3. Raise `--limit`, as far as `INCIDENT_AUTOCLOSE_DAILY_LIMIT` allows.

  Then set `INCIDENT_AUTOCLOSE_SCHEDULED=true` (or remove it) so the hourly run takes over. The task's run-now
  flags are `--dry-run` and `--limit` only (`--states` is refused: there are no states). They narrow and never
  loosen: `--dry-run` cannot turn off a configured `INCIDENT_AUTOCLOSE_DRY_RUN=true`, and `--limit=N` lowers the
  daily limit for that run and is refused when it exceeds a configured `INCIDENT_AUTOCLOSE_DAILY_LIMIT` (when that
  is `0` or unset, it sets a limit for the run, at most 100000). A run-now writes no ledger row; it is safe beside
  the scheduled run because entity-service re-checks each incident under its row lock and recomputes the daily
  budget on every call.

This component's client id must be in entity-service's `M2M_CLIENT_IDS`, and entity-service must run on Postgres:
under `DATA_SOURCE=servicenow` the endpoint answers 503 and every run fails and alerts, so leave the task off there.

This task is a **trigger only**. entity-service's `POST /incidents/autoclose` picks what is due (oldest resolved
first), closes each incident through its incident service (which re-checks it under the row lock and closes its
open tasks as a manual close would), and reports `closed`, `failed`, `more` (the page was full) and
`dailyLimitReached`. See
entity-service's CLAUDE.md, "Incident auto-close".

- **Paging.** Each call asks for 200 new incidents (`PageSize`); the handler asks again while `more` is true, at
  most 20 pages (`MaxPages`, 4,000 incidents) a run. Reaching the cap with `more` still true logs a WARN and the
  run succeeds; the next hourly run continues. entity-service lists the oldest due first with no offset, and an
  incident that fails stays Resolved and due, so it comes back at the head of every later page. The request limit
  therefore grows with the failures already seen (200 + failures, at most entity-service's 1,000), so failing
  incidents do not hide the ones behind them. If a full page still holds only incidents that already failed (more
  than 800 failing), the run stops and its error says that later due incidents were not reached.
- **Timeout.** A page must finish inside entity-service's `REQUEST_TIMEOUT` (60s by default); the client waits
  the same 60s. A page cut short comes back as an error with no `closed`/`failed` lists, so the run fails and
  alerts, but no work is lost: each incident commits on its own, and the rest are still due next run.
- **Failures fail the run.** A failed call, or any `failed` entry, returns an error naming the incidents (at most
  10, then a count; each message cut to 200 characters), so the engine alerts and retries on the next tick.
  Retrying is safe: closed incidents are no longer due. One incident failing does not stop the others on its page
  or later pages; it is named once per run even when later pages report it again.
- **A dry run asks once.** Nothing is closed, so a second call would return the same page; the run logs each
  incident it would close and, when `more` is true, that more are due. A response that says it was not a dry run
  when one was asked for fails the run.
| Env var | Default | Meaning |
|---|---|---|

| `INCIDENT_AUTOCLOSE_ENABLED` | `false` | Register the task |
| `INCIDENT_AUTOCLOSE_DAYS` | `14` | Days an incident stays Resolved (from `resolved_on`) before it is closed; a value outside 1-3650 or not a whole number refuses to start |
| `INCIDENT_AUTOCLOSE_DRY_RUN` | `false` | List what is due, close nothing. A malformed value refuses to start rather than falling back to a real run. **A `TRYOUT_TASK=incident_autoclose` is always forced to a dry run**, as for `case_autoclosure` |

## Audit log maintenance

**`audit_log_maintenance`** (default `0 1 * * 1`, Mondays at 01:00 UTC) is the weekly upkeep of entity-service's field-level audit log (its migration `0295`). It is a trigger, not a calculator: `internal/auditlog.Client` calls `POST /audit-log/maintenance` (service credentials only: this component's client id must be in entity-service's `M2M_CLIENT_IDS`), and the work runs in the database. Entity-service creates the coming monthly partitions, checks the log's health and puts back audit triggers that were missing, disabled or different from their registration; its own CLAUDE.md ("Audit log maintenance") has the details. This is the only scheduler of that upkeep: entity-service has none of its own.

A 200 from entity-service means the steps ran, not that all is well, so `auditlog.Maintenance` reads the lists in the response and **returns an error for any of them**: a step that could not run (`stepErrors`), a health problem (rows in the catch-all partition, a missing monthly partition from this month to the months entity-service creates ahead), a trigger that was repaired (the history had a gap while it was off) or one still wrong after the repair. The error names each, the engine mails it, and the next tick retries. The upkeep is safe to repeat, so the retry succeeds once nothing is wrong any more, which is also how a repaired trigger stops alerting.

**Off unless `AUDIT_LOG_MAINTENANCE_ENABLED=true`** (default false): neither the client nor the task is created otherwise. Turn it on only once entity-service has `CSM_AUDIT_LOG_ENABLED=true` (without it the endpoint answers 404), migration `0295` applied and its database role has `EXECUTE` on `audit_create_partitions(int)`, `audit_partition_health(int)`, `audit_reconcile(boolean)`, `audit_delete_expired_partitions(int, text)` and `audit_delete_expired_default_rows(int, text)`; before that every run fails and mails. A failed audit write does not fail the business write (the trigger logs a WARNING and skips it), so a stopped upkeep costs audit history, not availability: a month with no partition sends its rows to the catch-all partition, which then blocks that partition until someone moves them. Alert on `SELECT count(*) FROM audit_partition_health()` too, which does not depend on this task.

Deleting audit data older than 18 months is part of the same entity-service call (its last step, `CSM_AUDIT_LOG_RETENTION_MONTHS`): the response lists the dropped partitions as `partitionsDeleted` and the expired catch-all rows as `defaultRowsDeleted`, which this task ignores because a deletion is the expected outcome, not a problem. A step that could not run still arrives in `stepErrors` and fails the run like any other (see entity-service's CLAUDE.md).

## Usage rollups

Two sub-crons that rebuild the usage summary tables: **`usage_rollup_daily`** (default `30 0 * * *`)
rebuilds the daily rows of the last `USAGE_ROLLUP_DAILY_LOOKBACK_DAYS` UTC days before today
(default 2, newest first), and **`usage_rollup_monthly`** (default `30 1 * * *`) rebuilds the
previous calendar month and then the current one. They are the Go replacement for ServiceNow's
`UsageAggregator` (`runAggregationForDate` / `runAggregationForMonth`).

**Off unless `USAGE_ROLLUP_ENABLED=true`** (default false): neither the client nor the tasks are created
otherwise. ServiceNow's aggregation jobs keep writing `u_daily_usage_summary` and
`u_monthly_usage_count`, which csm-sync-service mirrors into the same Postgres tables, so two
writers would fight over those rows, and csm-sync's `delete_sync` would delete rows ServiceNow
does not have. Turn it on in the same change that switches those ServiceNow jobs and csm-sync
jobs off (the `AVAILABILITY_RECALC_ENABLED` pattern).

**Backfill and late uploads.** These tasks rebuild only recent days and months. entity-service
rebuilds a late upload's months itself when its own `USAGE_ROLLUP_ENABLED` is on, and its
CLAUDE.md describes the one-time backfill to run when the rollups are switched on.

**The arithmetic is in entity-service, not here.** Each task is a trigger: it POSTs to
`/instances/usage-rollups/daily` or `/monthly`, which run set-based SQL in the database
(`rollup_daily_usage`, `rollup_monthly_usage`, migration 0245). Summing every node's hourly rows
over HTTP would drag the working set across the wire each night, and this component holds no
database credentials. The endpoints are internal-only: this component's client id must be in
entity-service's `M2M_CLIENT_IDS`. The rule (counters such as `TRANSACTION_COUNT`, `M2M_TOKEN` and
`AGENT_*` are summed; everything else takes its latest reading) is documented there.

Today is left out of the daily run because entity-service keeps the current day's rows current as
reports arrive; this run settles each day once it is over. Several days are rebuilt, not just
yesterday, so a report that reaches PCT late, or a night this task did not run, is picked up by the
next run. Both rollups are idempotent (a rerun over unchanged rows writes nothing), so the overlap
costs nothing. One failing day or month does not stop the others; the handler returns every failure
together and the engine retries the whole run. Days and months are UTC, so run with `TZ=UTC`.

## Unresolved products digest

`internal/unresolvedproducts.SendDigest`, registered as **`unresolved_products_digest`** (default
`0 6 * * *`), emails the deployment nodes seen in the last 24 hours whose reported product or
version is not in the product catalogue, so someone adds the missing catalogue entry. It replaces
ServiceNow's `PRODUCT_NOT_FOUND_ALERT_EMAIL`, which emailed one hard-coded address on every miss.

entity-service keeps what each node reported (`deployment_node.reported_product`/`reported_version`,
migration 0247) and lists the unresolved ones, grouped by what they reported, at the internal-only
`GET /instances/unresolved-products`; this task only fetches and sends. Same shape as the other
report sub-crons ("Per-task report emails"): its own template
(`internal/notify/templates/unresolved_products_report.html`), its own recipients from its
`SUB_CRON_RECIPIENTS` entry, a no-op without recipients or with `ALERTS_ENABLED=false`. Unlike
them it **sends nothing when the list is empty**: the email exists to prompt an action, and a daily
"nothing to do" would train its recipients to ignore it. The 24-hour window is fixed to match the
daily schedule; change both together.

**A node is listed every day until its catalogue entry is added**, on purpose: the digest is the
list of entries still missing, not a one-off alert (the previous system emailed on every miss).
Each row shows when the node went unresolved (`unresolvedSince`, entity-service's
`deployment_node.unresolved_since`), not when it first reported, and a list entity-service cut off
at its 5000-node limit says it is incomplete.

## Outage emails (moved out)

The two outage emails -- `outage_internal_notification` (internal
stakeholders) and `outage_communication` (SRE declaration/resolution) -- used
to be sub-crons here. They now run in entity-service's outage notice drainer,
which publishes them on the `outage-events` topic, and csm-notification-service
sends them: seconds after the change, as ServiceNow's record-triggered flows
do, instead of on this component's tick. Their recipients moved with them
(`OUTAGE_NOTIFICATION_RECIPIENTS` / `OUTAGE_COMMUNICATION_RECIPIENTS` on
entity-service); `SUB_CRON_RECIPIENTS` entries for the two old task names are
now ignored.
