# CSM Scheduled Tasks

A single scheduled-task component (Go) that runs several independently-scheduled recurring jobs
("sub-crons") behind one shared platform trigger, with failure tracking and automatic retry backed
by the entity-service.

Each invocation runs exactly one tick and exits. There is no long-running process and no HTTP
surface, unlike most other Go components in this repository. The hosting platform's own scheduled
trigger supplies the cadence.

## Contents

- [Architecture](#architecture)
  - [Registered tasks](#registered-tasks) and the [sub-crons overview](docs/sub-crons.md)
- [Developer guide](#developer-guide)
- [Configuration](#configuration)

## Architecture

### Purpose and place in the platform

This component is the platform's recurring-job runner: housekeeping, scheduled reports, scheduled
publishing, and similar work that must happen on a clock rather than in response to a user action.
It sits beside the other backend services, holds no database of its own, and talks only to
entity-service (and an email service) over HTTPS using OAuth2 client credentials. For how it fits
into the wider CSM platform, see the
[platform architecture](../../apps/csm-portal/README.md#architecture).

```text
 platform scheduled trigger (every DRIVER_INTERVAL)
            |
            v
   csm-scheduled-tasks  (one Engine.Tick per invocation, then exit)
      |             |
      |             +--> email service      (failure alerts, report emails)
      v
   entity-service  (scheduled_task_run ledger, case search, announcements, ...)
```

### Trigger model

- **Driver cadence.** The component is created as a "Scheduled Task" (not a "Service") in the
  hosting platform, whose cron trigger fires it. `DRIVER_INTERVAL` must be set to match that
  trigger. It must be at least as frequent as the tightest sub-cron registered, because every
  sub-cron's schedule is only evaluated when the process runs.
- **Sub-cron schedules.** Each registered task has its own 5-field cron expression (a 6-field form
  with a leading seconds field is also accepted). Schedules are evaluated in the process's local
  time zone; set `TZ=UTC` in the deployment so the documented times mean UTC.
- **Why one component.** Scheduling is per component trigger, not per job, so fanning out
  internally is operationally simpler than one component per job.

### Period keys, retry and supersede

For a task's cron expression `E` and the current time, `internal/schedule.PeriodKey` returns the
most recent firing of `E` at or before now. Every tick between two firings derives the same key, so
retries land on the same ledger row.

On each tick, for each registered task, `internal/engine` does one pass:

1. Compute the current period key.
2. Ask entity-service to claim an attempt (`POST /scheduled-tasks/attempts`). It atomically allows
   or denies: a new period supersedes any still-open older period for the same task and is claimed;
   an existing failed row whose retry time has arrived is claimed again; anything else is denied.
3. If allowed, run the task's handler, then report the outcome
   (`PATCH /scheduled-tasks/attempts/{id}`) as success or failure. A failure sets a next-retry time;
   there is no retry cap.

A failing task therefore retries on every eligible tick until it succeeds or its own next period
comes due, at which point the old attempt is abandoned ("superseded"). Handlers must be idempotent
per period. Every failed attempt sends a failure alert email (see [Alerting](#alerting)).

### Registered tasks

| Task name (ledger key) | Default schedule | Enabled | What it does |
|---|---|---|---|
| `housekeeping_cleanup` | `0 3 * * *` | Always | Deletes resolved (succeeded or superseded) ledger rows older than `HOUSEKEEPING_RETENTION_DAYS`. Open or failed rows are never deleted. |
| `attachment_retention_expire` | `0 4 * * *` | Only when `ATTACHMENT_RETENTION_ENABLED=true` | Asks entity-service to remove the files of work items closed for `ATTACHMENT_RETENTION_DAYS` (default 90). Starts as a dry run (`ATTACHMENT_RETENTION_DRY_RUN=true`). |
| `attachment_upload_cleanup` | `30 3 * * *` | Always | Asks entity-service to clean up attachment uploads that were never confirmed and comment images and report drafts that were never linked. Entity-service removes the files itself. |
| `stale_cases_report` | `0 7 * * *` | Always | Emails the long-open cases report from entity-service (`GET /reports/long-open-cases`, deploy entity-service first): cases open for more than 30 days (fixed window), in two tables, "Ongoing cases" and "Ongoing cases on onboarding projects". Sends nothing and still succeeds when both tables are empty or the task has no `to` recipients. |
| `open_cases_report` | `30 3 * * *` | Always | Emails the open-before-yesterday report from entity-service (`GET /reports/long-open-cases?variant=open-before-yesterday`, deploy entity-service first): cases still in the `open` state that were created before the start of yesterday. entity-service computes that day boundary in Asia/Colombo and caps the list; a cut list says so in the mail with the full total. 03:30 UTC is 09:00 Asia/Colombo, when the original report sends. Sends nothing and still succeeds when there are no such cases or the task has no `to` recipients. |
| `migration_case_report` | `30 22 * * 0` | Always | Emails the weekly migration case scan: migration engagements still open after `MIGRATION_CASE_REPORT_OLDER_THAN_DAYS`, in three tables (customer asked to hold, waiting on the accounts team, neither). Sent to the mail groups of the teams entity-service is configured with (`MIGRATION_CASE_REPORT_TEAM_KEYS` there) plus this task's own `to`/`cc`; fails the run when that audience is empty. Always sent, even with empty tables. |
| `deprecated_product_usage_report` | `30 4 * * 1` | Only does anything once `SUB_CRON_RECIPIENTS` names its recipients | Emails the monthly deprecated product usage report on the first Monday (the schedule fires every Monday; it sends only on the 1st to the 7th; a failed run retries until the next Monday and still sends as of the first Monday): customers running a product version whose support status is Deprecated in an active Primary Production deployment (from entity-service's `GET /reports/deprecated-product-usage`), one table per region, to each listed account's manager and technical owner plus its `to` (the CS leadership group). A month with none sends a short note to its `to`/`cc`. |
| `deprecated_product_usage_report` | `30 4 * * 1` | Only does anything once `SUB_CRON_RECIPIENTS` names its recipients | Emails the monthly deprecated product usage report, subject "Deprecated Product Version Usage Monthly Report - <Month YYYY>", on the first Monday (the schedule fires every Monday; only a Monday from the 1st to the 7th sends; a failed run retries until the next Monday and still sends, dated the day it runs, since the list is the versions' current status): customers running a product version whose support status is Deprecated in an active Primary Production deployment (from entity-service's `GET /reports/deprecated-product-usage`), one table per region, to each listed account's manager and technical owner plus its `to` (the CS leadership group). A month with none sends a short note to its `to`/`cc`. With only a `debug` list (no `to`) it still runs and sends to the debug list alone. |
| `cs_worklogs_daily_report` | `55 3 * * *` | Always | Emails the CS Worklogs daily report for yesterday. 03:55 UTC is 09:25 Asia/Colombo, when the ServiceNow original sends. The reported day is derived in Asia/Colombo, not UTC. Does nothing and still succeeds if the task has no `to` recipients. |
| `cs_worklogs_weekly_report` | `0 16 * * 1` | Always | Emails the CS Worklogs weekly report for the Monday-to-Sunday just gone. 16:00 UTC Monday is 21:30 Asia/Colombo, matching `WeeklyReportAutomation V2`. Does nothing and still succeeds if the task has no `to` recipients. |
| `query_hours_usage_notifications` | `15 * * * *` | Always | Recomputes query hour figures in entity-service (`POST /query-hours/recompute`) and mails one notice per project whose threshold state rose to 75, 90 or 100 percent, to that account's manager and technical owner. A crossing with no internal owner is logged and skipped. `QUERY_HOURS_RECIPIENT_OVERRIDE` replaces the derived audience for testing. |
| `query_hours_weekly_report` | `0 4 * * 1` | Always | Emails the weekly query hour consumption report (`GET /reports/query-hours`): accounts over or close to their allowance. The audience is derived from those accounts, with this task's `to`/`cc` added. Always sent, even when empty; fails the run when the audience is empty. |
| `publish_scheduled_announcements` | `*/15 * * * *` | Always | Finds scheduled announcements whose publish time has arrived and asks entity-service to publish each one. Every due item is attempted independently; failures are joined into one error. |
| `time_card_report` | `30 5 2 * *` | Always, but does nothing until `TIME_CARD_REPORT_PROJECT_KEYS` is set | Customer-facing: mails each configured project's contacts last calendar month's approved effort per case, one email per address. Two attempts per period at most (`MaxAttempts` 2), because a retry mails already-served projects again. See [docs/agent-notes/periodic-usage-and-time-card-reports.md](docs/agent-notes/periodic-usage-and-time-card-reports.md), "Monthly time card report". |
| `product_regression_report_apim`, `product_regression_report_iam`, `product_regression_report_integration` | `30 3 1 * *` each | Always (each sends only with a `to`) | Monthly regression case report per business unit (`GET /reports/product-regressions`), grouped by product. A month with no regression cases sends a short "no regressions" note. Product lists can be replaced with `PRODUCT_REGRESSION_REPORT_PRODUCTS`. |
| `cloud_status_webhooks` | `*/5 * * * *` | Only if `CLOUD_STATUS_ENABLED=true` | Asks entity-service which service-status transitions owe an outbound webhook, posts each to its configured status-dashboard base URL, and records delivery. |
| `availability_recalculation` | `0 3 * * *` | Only if `AVAILABILITY_RECALC_ENABLED=true` | Triggers entity-service to recompute service availability figures; fails the run on a partial sweep or an empty subject list. The arithmetic runs in entity-service. |
| `audit_log_maintenance` | `0 1 * * 1` | Only if `AUDIT_LOG_MAINTENANCE_ENABLED=true` | Triggers entity-service to create the audit log's coming monthly partitions, check its health and put back missing audit triggers. Fails (and is mailed) when a step could not run, or it found a health problem, repaired a trigger or could not repair one. |
| `usage_rollup_daily` | `30 0 * * *` | Only if `USAGE_ROLLUP_ENABLED=true` | Triggers entity-service to rebuild the daily usage rows of the last `USAGE_ROLLUP_DAILY_LOOKBACK_DAYS` days (default 2) before today from the hourly rows. The arithmetic runs in the database. |
| `usage_rollup_monthly` | `30 1 * * *` | Only if `USAGE_ROLLUP_ENABLED=true` | Triggers entity-service to rebuild last month's and the current month's monthly usage rows from the daily rows. |
| `plg_moesif_sync` | `*/15 * * * *` | Only if `PLG_MOESIF_SYNC_ENABLED=true` | Reads WSO2 Cloud registration events from Moesif and lands each in the PLG portal by company id, user id and product. Rejected events are recorded once in `plg_ingest_failure`. |
| `plg_product_activation` | `0 3 * * 1` (weekly) | Only if `PLG_MOESIF_SYNC_ENABLED=true` and `PLG_MOESIF_SYNC_ACTIVATION_ENABLED=true` | Adds a product to an organisation the first time its console is opened. One Moesif aggregation returns the earliest event per organisation and product over the trial (`PLG_MOESIF_SYNC_ACTIVATION_TRIAL_DAYS`); a product already marked is left alone and nothing is created for an unregistered organisation. |
| `plg_registration_validation` | `20 * * * *` | Only if `PLG_REGISTRATION_VALIDATION_ENABLED=true` | Fills each product's registration playbook from its Moesif activity and, when configured, the owner's email-domain classification (read from the Cloud of the organisation's region). An ELIGIBLE registration is closed and moved to the PLG CS Eligible stage. A dry run (logs only) until `PLG_REGISTRATION_VALIDATION_DRY_RUN=false`. |
| `wso2_cloud_mau` | `0 2 * * *` | Only if `WSO2_CLOUD_MAU_ENABLED=true` (a dry run until `WSO2_CLOUD_MAU_DRY_RUN=false`) | Counts each WSO2 Cloud org's monthly active users (different people with a console action) from Moesif, for the current month so far and the previous month, and stores the counts in entity-service for the CSM portal's org page. Counts only. |
| `unresolved_products_digest` | `0 6 * * *` | Only does anything once `SUB_CRON_RECIPIENTS` names its recipients | Emails the deployment nodes seen in the last 24 hours whose reported product or version is not in the product catalogue (from entity-service's `GET /instances/unresolved-products`). Sends nothing on a day with nothing to report. |
| `eol_product_usage_report` | `30 4 * * 1` | Only does anything once `SUB_CRON_RECIPIENTS` names its recipients | Emails the monthly EOL product usage report, subject "EOL Product Version Usage Monthly Report - <Month YYYY>", on the first Monday (the schedule fires every Monday; only a Monday from the 1st to the 7th sends; a failed run retries until the next Monday and still sends as of the first Monday): customers running a product version past its EOL date in an active Primary Production deployment (from entity-service's `GET /reports/eol-product-usage`), one table per region, to each listed account's manager and technical owner plus its `to` (the CS leadership group). A month with none sends a short note to its `to`/`cc`. With only a `debug` list (no `to`) it still runs and sends to the debug list alone. |
| `account_manager_product_usage_report` | `0 5 * * 1` | Only does anything once `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` is set | On the first Monday, after the full reports: one email per account manager (many emails per run) with only their customer accounts on EOL or deprecated versions (two sections, from the same two entity-service reports), subject "EOL and Deprecated Product Usage - Your Accounts - <Month YYYY>", To the manager plus its optional `SUB_CRON_RECIPIENTS` `to`, Cc its optional `cc`; the accounts with no usable account manager in one email to `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` only. Nothing listed sends nothing. |
| `rota_weekday_reminder` | `30 3 * * 0-4` | When `EMAIL_BASE_URL` is set; scheduled sends also need the weekday switch on the portal's Rota Settings tab | Emails the people on the next working day's rotation windows at 09:00 IST the day before (Sunday announces Monday), one email per window with a calendar invitation. |
| `rota_monday_reminder` | `30 3 * * 5` | Same as above, weekday switch | Friday 09:00 IST extra reminder for the coming Monday's Morning and Evening windows, on top of Sunday's: the same emails, worded as an advance notice, with the same invitations (Sunday's then arrive as updates), copied to the rota admins. |
| `rota_weekday_mark_check` | `30 11 * * 0-3,6` | Same as above, weekday switch | 17:00 IST the evening before each weekday reminder: emails the CRE rota admins when a weekday rotation of the day the reminder will announce has fewer people than `ROTA_REMINDER_WEEKDAY_REQUIRED` (default `CRE_EVENING=7`). Sends nothing when it is fully marked; the reminders still go out to whoever is marked, copied to the rota admins. |
| `rota_weekend_notice` | `30 3 * * 1-4` | Same as above, weekend switch | Once the coming weekend is fully marked, sends the weekend summary and one invitation per team per day, once. Until then it asks the rota admins each morning (09:00 IST, Monday to Thursday). |
| `rota_weekend_reminder` | `30 3 * * 5` | Same as above, weekend switch | Friday 09:00 IST re-send of the weekend summary, with updated invitations and cancellations. Sends even when not fully marked, listing the gaps. |
| `rota_manual_reminder` | `*/5 * * * *` | When `EMAIL_BASE_URL` is set | Claims waiting "Send now" and "Send a test to me" requests from the Rota Settings tab and sends them. Due at every driver tick. |
| `case_autoclosure` | `30 2 * * *` | Only if `AUTOCLOSURE_ENABLED=true` | Reminds and closes cases idle in Awaiting Info or Solution Proposed. A trigger only: entity-service decides eligibility, wording and the daily limit (`AUTOCLOSURE_DAILY_LIMIT`). `AUTOCLOSURE_SCHEDULED=false` leaves it to on-demand runs. See [docs/agent-notes/case-reports-closure-and-maintenance.md](docs/agent-notes/case-reports-closure-and-maintenance.md), "Case auto-closure". |
| `acp_reopen_check` | `30 3 * * *` | Only if `ACP_REOPEN_CHECK_ENABLED=true` | Drives entity-service's daily ACP reopen check (`POST /acp/reopen-check`, page by page): reopens projects ACP suspended whose renewal or payment an event missed, and finishes ones a person set back to Open. Needs entity-service with `CSM_ACP_REOPEN_ENABLED=true`. See [docs/agent-notes/acp-closure-and-reopen-check.md](docs/agent-notes/acp-closure-and-reopen-check.md), "ACP reopen check". |
| `product_discussion_reconcile` | `0 * * * *` | When `PRODUCT_DISCUSSION_RECONCILE_ENABLED=true` | Drives entity-service's hourly reconciliation of linked product discussions with GitHub (`POST /product-work-items/reconcile`, call after call): corrects state, labels and board status, recovers missed board moves and inaccessible links, and records the first reply, where a missed webhook left them stale. Needs entity-service with `GIT_INTERNALS_ENABLED=true` (a 404 means the feature is off there: logged, the run succeeds, no alert). A run also fails, and alerts, when the last response reports failed or stuck write-back commands (`commandsFailed`, `commandsStuck`) or links needing attention (`linksNeedingAttention`). A GitHub rate limit of up to 15 minutes is waited out (3 times a run at most); a longer one fails the run. A run stops before the next slot (it fails if it gets there) and is not retried: the next hourly run starts from the beginning. See [docs/agent-notes/acp-closure-and-reopen-check.md](docs/agent-notes/acp-closure-and-reopen-check.md), "Product discussion reconcile". |
| `product_discussion_sla_snapshot` | `25 18 * * *` (23:55 IST) | When `PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED=true` | One call of entity-service `POST /product-work-items/sla-snapshots?date=YYYY-MM-DD` (the Asia/Kolkata date of the scheduled firing, so a run at the next hourly tick, after IST midnight, still labels the scheduled day; a 400 for a date older than yesterday fails the run) that stores the day's SLA snapshot of open product discussions for the product-lead dashboard's trends; logs `snapshotDate`, `written`, `deleted`. Needs entity-service with `GIT_INTERNALS_ENABLED=true` (a 404 means the feature is off there: logged, the run succeeds, no alert). Any other error fails the run and alerts; not retried. See [docs/agent-notes/acp-closure-and-reopen-check.md](docs/agent-notes/acp-closure-and-reopen-check.md), "Product discussion SLA snapshot". |
| `product_discussion_webhook_redelivery` | `50 * * * *` | Only if `PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED=true` | Calls entity-service `POST /product-work-items/webhook-redeliveries` (no body) to redeliver failed GitHub webhook deliveries. A 404 (feature off) or `{"skipped":"not_configured"}` is logged and succeeds; `failed > 0` fails the run (alert); `givenUp > 0` (events past three redelivery attempts) only logs a WARN. `MaxAttempts` 1. |
| `product_discussion_weekly_report` | `30 3 * * 1` (Mon 09:00 IST) | Only if `PRODUCT_DISCUSSION_REPORTS_ENABLED=true` | Weekly product discussion report (issues raised from support cases): one all-products mail to this task's `SUB_CRON_RECIPIENTS` `to`/`cc` (skipped when `to` is empty) and one per product lead from entity-service (`GET /reports/product-discussions/recipients`) covering their products. Reports the previous Monday to Monday week in Asia/Kolkata, derived from the run's period key so a retry reports the same week. `MaxAttempts` 2: a retry re-sends. Needs entity-service with `GIT_INTERNALS_ENABLED=true` (a 404 is logged and the run succeeds). See [docs/agent-notes/acp-closure-and-reopen-check.md](docs/agent-notes/acp-closure-and-reopen-check.md), "Product discussion reports". |
| `product_discussion_monthly_report` | `30 3 1 * *` (1st 09:00 IST) | Only if `PRODUCT_DISCUSSION_REPORTS_ENABLED=true` | The same report for the previous calendar month. |
| `acp_excluded_projects_report` | `0 5 * * 1` | Only if `ACP_EXCLUDED_PROJECTS_REPORT_ENABLED=true` | Weekly mail to the ACP standing recipients (`ACP_STANDING_CC_RECIPIENTS`): a table of every project excluded from automatic closure (project key, project name, derived suspended reason), asking them to review and turn the exclusion off when ready. Sends nothing when no project is flagged or the list is empty. Needs an entity-service whose project search has the `suspensionProcessOverridden` filter. See [docs/agent-notes/periodic-usage-and-time-card-reports.md](docs/agent-notes/periodic-usage-and-time-card-reports.md), "Weekly excluded-projects report". |
| `acp_closure` | `0 4 * * 1-5` | Only if `ACP_ENABLED=true` | The Account Closure Process: sends the end-date and invoice notices that are due (90/60/30/15/7 days) and suspends projects the day after their date (a day count below 0) in CSM and Salesforce. Dry run by default (`ACP_DRY_RUN`), optionally capped per run (`ACP_DAILY_LIMIT`). Skips weekends in Colombo time. Retried after 4 hours, not every tick. See [docs/acp-closure.md](docs/acp-closure.md) and [docs/agent-notes/acp-closure-and-reopen-check.md](docs/agent-notes/acp-closure-and-reopen-check.md), "ACP closure". |

A page that walks through every task (triggers, reads, writes, failure handling, config) is
[docs/sub-crons.md](docs/sub-crons.md).

Effective promptness of any task is bounded by the shared driver cadence, not by its schedule
string alone. Task names are API contracts: renaming one orphans its history and stops matching any
`SUB_CRON_SCHEDULES` or `SUB_CRON_RECIPIENTS` entry.

### Debug mail mode and tryouts

Two settings exist for checking a report in a real deployment, production included, before its
audience sees it:

- A `debug` list on a report task's `SUB_CRON_RECIPIENTS` entry puts **that one report** in debug
  mail mode: it goes to the listed addresses instead of its real audience, with the real To/Cc named
  in a notice at the top of the body and `[Test copy]` prefixed to the subject. Everything else is
  exactly what the audience would get, built from the deployment's real data. Other reports and
  every failure alert are unaffected.
- `TRYOUT_TASK=<task name>` runs that one task's handler once, right now, and exits. The schedule
  is ignored, the ledger is not touched (the run is neither recorded nor retried), and the engine
  never ticks. It refuses to start unless that task has a `debug` list: a tryout is for checking,
  and checking should not reach the real audience. The `debug` list covers the report tasks, `acp_closure` and the rota tasks (a rota tryout runs as a test sent to the `debug` list, alerts included, and records nothing; `rota_manual_reminder` cannot be tried out, use the Rota Settings tab's "Send a test to me"); tasks that write elsewhere really write. The task names are the ones in the table above.

The intended routine in Choreo: add the task's `debug` list, set `TRYOUT_TASK`, run the scheduled
task once by hand, confirm the mail in the debug inbox, then remove both. Leaving a `debug` list in
place silently keeps that report away from its audience, which is why startup names every report
on trial in a warning.

### Running a worklog report for a custom window or recipient list

`--run-now=<task>` runs one registered task once and exits, without the ledger (see [docs/agent-notes/housekeeping-run-now-alerting.md](docs/agent-notes/housekeeping-run-now-alerting.md), "Running a task
now"). For the two CS Worklogs reports it also takes a manual window and a replacement audience, for testing:

| Flag | Meaning |
|---|---|
| `--from-date=YYYY-MM-DD --to-date=YYYY-MM-DD` | Inclusive window in Asia/Colombo, both required, at most 92 days. Weekly takes any such range; daily needs the two equal |
| `--recipients=a@example.com,b@example.com` | Replace the whole audience for this run (see "Mailing any report to a chosen list" below) |
| `--cc=c@example.com` | The only Cc of that run; needs `--recipients` |

```
csm-scheduled-tasks --run-now=cs_worklogs_weekly_report --from-date=2030-01-07 --to-date=2030-01-15 \
  --recipients=jane.doe@example.com
```

The subject is prefixed `[Manual range]` for a window and `[Test copy]` when recipients are replaced, so it cannot
be mistaken for the scheduled mail. These flags are valid only with `--run-now` and are refused with `TRYOUT_TASK`.
A window alone still goes to the task's `debug` list if it has one. An override run writes no ledger row, so it
never marks a scheduled period done.

### Mailing any report to a chosen list

Every report task takes `--recipients` and `--cc` on `--run-now`, to preview the mail without its real audience
receiving it:

```
csm-scheduled-tasks --run-now=migration_case_report --recipients=jane.doe@example.com
csm-scheduled-tasks --run-now=stale_cases_report --recipients=jane.doe@example.com --cc=john.roe@example.com
```

Tasks: `cs_worklogs_daily_report`, `cs_worklogs_weekly_report`, `migration_case_report`, `open_cases_report`,
`stale_cases_report`, `unresolved_products_digest`, `product_regression_report_apim`, `_iam`, `_integration`,
`eol_product_usage_report`, `deprecated_product_usage_report`, `account_manager_product_usage_report`, `query_hours_usage_notifications` and `query_hours_weekly_report`. Failure alerts to `ALERT_RECIPIENTS` and the rota
reminders are not affected.

- `--recipients` replaces the whole audience for that one run: the real To and the real Cc are both never
  addressed. `--cc` is the only Cc of the run, and without it the mail has no Cc at all. `--cc` needs `--recipients`.
- The report is fetched as usual, with real data. Only the destination changes. A task that has no audience of its
  own still sends.
- The subject is prefixed `[Test copy]` and a notice at the top of the body names who the real To and Cc would have
  been.
- An explicit `--recipients` wins over the task's `debug` list: the debug inbox is not addressed. Without
  `--recipients` a run-now still goes to the debug list, as before.
- It needs the normal environment (entity-service, the email service, `ALERTS_ENABLED=true`) but no recipient
  configuration, and no env var change. A report that sends nothing when it has nothing to report (for example the
  unresolved products digest) still sends nothing. The query-hour notifications run reports only the threshold
  crossings that exist, and skips one whose account has no internal owner. **Warning:** that task stores the
  thresholds it recomputes, so a `--recipients` run of it consumes the crossings it finds: they go to your list only,
  and the real account owners never get those notices later. The run-now log says so.
- Refused without `--run-now`, and with `TRYOUT_TASK`. A plain `--run-now=<task>` and the scheduled run are unchanged.

### Monthly time card report on demand

`time_card_report` mails each project in `TIME_CARD_REPORT_PROJECT_KEYS` its contacts' previous-month time card
report on the 2nd at 05:30 UTC (unset keys: it does nothing). It is the one task whose `--run-now` flags can widen
a run, so a single customer's report can be sent on demand:

| Flag | Meaning |
|---|---|
| `--project-key=PRJ-1` | Run only this project, whether or not it is configured |
| `--to=a@example.com,b@example.com` | Replace the project's contacts with this list (one mail, all in To); at most 50 |
| `--cc=c@example.com` | Extra Cc on every mail |

```
csm-scheduled-tasks --run-now=time_card_report --project-key=PRJ-1 --to=jane.doe@example.com
```

A derived audience gets one mail per address, so customers never see each other. A run-now writes no ledger row and
can mail a period that was already sent. Details: [docs/agent-notes/periodic-usage-and-time-card-reports.md](docs/agent-notes/periodic-usage-and-time-card-reports.md), "Monthly time card report".

### Alerting

- `ALERT_RECIPIENTS` is a standing audience emailed on every failed attempt of every task.
- A task's own `to`/`cc` in `SUB_CRON_RECIPIENTS` is added to the failure alert for that task (its
  `to` is merged into the same To line). For `stale_cases_report`, `open_cases_report` and `unresolved_products_digest`, that `to`/`cc` is
  also the report audience. The migration, worklogs, query hour and regression reports leave it
  out of failure alerts, and for `time_card_report` it is the failure-alert audience only (the
  project contacts receive the report).
- A task's failures send no email only when both lists are empty. The failure is still recorded
  and retried.
- `ALERTS_ENABLED=false` is a global kill switch for every email the component sends, including
  reports; the report tasks then skip their work entirely for that tick.

### Code structure

```text
csm-scheduled-tasks/
├── cmd/server/main.go            # Entry point: reads config, builds the task list, runs one Engine.Tick, exits
├── internal/
│   ├── schedule/                 # PeriodKey(cronExpr, now): most recent scheduled firing
│   ├── registry/                 # Task{Name, Schedule, Handler, RetryBackoff, To, Cc}
│   ├── engine/                   # Tick: claim -> run -> report back, once per task per invocation
│   ├── ledger/                   # entity-service client for run state (Attempt/Complete/Fail/DeleteResolvedBefore)
│   ├── announcementpublish/      # Client + handler for publish_scheduled_announcements
│   ├── cloudstatus/              # Client, outbound webhook poster and handler for cloud_status_webhooks
│   ├── availability/             # Client + handler for availability_recalculation
│   ├── housekeeping/             # Handlers for housekeeping_cleanup and attachment_upload_cleanup
│   ├── stalecases/               # Handler for stale_cases_report
│   ├── longopenreport/           # Client + types for entity-service's long-open cases report
│   ├── opencases/                # Handler for open_cases_report
│   ├── migrationscan/            # Handler for migration_case_report
│   ├── migrationreport/          # Client + types for entity-service's migration case scan
│   ├── worklogreport/            # Client, wire types and audience resolver for the CS Worklogs reports
│   ├── worklogsreport/           # Handlers for cs_worklogs_daily_report and cs_worklogs_weekly_report
│   ├── acp/                      # Handler for acp_closure, and the ACP rules and clients (closure, sweep, recipients, notify, entity, salesentity, ...)
│   ├── moesif/                   # Moesif Management API client shared by the Moesif sub-crons
│   ├── plgsignups/               # Client + handler for plg_moesif_sync
│   ├── plgvalidation/            # Clients (entity-service, Cloud Directory, CSM AI service) + handler for plg_registration_validation
│   ├── plgactivity/              # Counts a registration's user actions from its Moesif events
│   ├── cloudmau/                 # Client + handler for wso2_cloud_mau
│   ├── notify/                   # Email client and HTML templates (alert, stale/open case reports, CS Worklogs, migration case scan)
│   ├── httpsec/                  # Shared https-only URL guard and redirect guard for the HTTP clients
│   └── apierror/                 # Typed upstream-error wrapper shared by the clients
├── .env.example                  # Configuration template
└── go.mod
```

There is no `.choreo/component.yaml`: the component is created as a Scheduled Task directly in the
hosting console, where its cron trigger is configured, and it declares no endpoints.

**Single `package main` rule.** `cmd/server` must remain the only `package main` in this module. The
Google Go buildpack used for deployment picks the package to build by listing `main` packages; with
two it cannot choose and fails with `no Go files in /workspace`, a message that names neither
offending directory.

### Entity-service dependency

All claim, retry, success and failure state lives in entity-service's `scheduled_task_run` table
and its `/scheduled-tasks/attempts` endpoints. Deploy an entity-service version that includes them
before this component's first real invocation.

## Developer guide

### Prerequisites

- Go 1.26.6 or newer (per `go.mod`).
- An entity-service instance this component can reach over HTTPS (plain `http` is accepted only
  for `localhost`/loopback addresses), and an OAuth2 client-credentials client that entity-service
  accepts.
- Optional: an email service endpoint, needed only if alert or report recipients are configured.

### Build, run, test

```bash
# from operations/csm-scheduled-tasks
cp .env.example .env      # then fill in the required values (see Configuration)
go run ./cmd/server       # runs exactly one tick against the configured entity-service, then exits

go build -o server ./cmd/server
go vet ./...
go test -race ./...
```

`.env` in the working directory is loaded automatically at startup if present; variables already
set in the real environment take precedence. `.env` is git-ignored; never commit it. Logs are JSON
on stdout.

Because a run is a single tick, re-run the command to simulate further ticks. A task is only
claimed if its period key is new or its retry time has arrived, so a second immediate run usually
does nothing for tasks that already succeeded. For quick local testing of a handler, a task
schedule can be overridden through `SUB_CRON_SCHEDULES`.

### Adding a new task

1. **Write the handler** in its own package under `internal/`: a
   `func(ctx context.Context) error`. Return `nil` on success and a descriptive error on failure.
   It must be idempotent per period and needs no knowledge of retries, periods or the ledger. If it
   needs a new entity-service endpoint, add a small dedicated client in the same package (follow
   `announcementpublish` or `longopenreport`) and build it with `httpsec`-guarded https URLs.
2. **Register it** in the `tasks` slice in `cmd/server/main.go` as a `registry.Task`:
   - `Name`: a stable ledger key.
   - `Schedule`: `scheduleFor(scheduleOverrides, "<name>", "<default cron>")`, so the default lives
     in code and can be overridden by `SUB_CRON_SCHEDULES`.
   - `Handler`: your handler.
   - `To`/`Cc`: from `recipientsFor(recipientOverrides, "<name>")`. Do not hardcode addresses.
   - Optionally `RetryBackoff`; it defaults to `DRIVER_INTERVAL` when zero.
3. **Gate risky tasks** behind an explicit `*_ENABLED` flag (default false) and register them only
   when enabled, as `cloud_status_webhooks` and `availability_recalculation` do, so a switched-off
   task leaves no ledger rows.
4. **Report-style tasks** own their email template (`internal/notify/templates/`) and recipients
   inside the handler; the engine never sends success emails.
5. **Add tests** next to the handler with a fake client (handlers depend on small interfaces for
   this reason), and add any new variable to `.env.example` and the table below.

The schedule of every registered task is validated at startup; an invalid cron expression stops the
component from starting.

## Configuration

Variables are read from the process environment, with `.env` in the working directory used as a
fallback. Booleans use Go `strconv.ParseBool` syntax (`true`/`false`/`1`/`0`); a malformed value
falls back to the default with a warning. JSON-valued variables that fail to parse are logged and
treated as unset, except where noted. All example values are placeholders.

| Variable | Required | Default | Description | Example |
|---|---|---|---|---|
| `OAUTH2_TOKEN_URL` | Yes | none | OAuth2 token endpoint for the client-credentials grant. One shared credential set backs the entity-service and email clients. Startup fails if unset. | `https://auth.example.com/oauth2/token` |
| `OAUTH2_CLIENT_ID` | Yes | none | OAuth2 client id. Startup fails if unset. | `<client-id>` |
| `OAUTH2_CLIENT_SECRET` | Yes | none | OAuth2 client secret. Startup fails if unset. | `<client-secret>` |
| `CUSTOMER_ENTITY_SERVICE_BASE_URL` | Yes | none | Base URL of entity-service. Must be `https` (loopback hosts may use `http`). | `https://entity.example.com` |
| `CUSTOMER_ENTITY_SERVICE_SCOPES` | No | empty | Comma-separated OAuth2 scopes requested for every entity-service client. | `scope-a,scope-b` |
| `EMAIL_BASE_URL` | Conditional | empty | Email service base URL (`/send-email` is appended). Required at startup when `ALERTS_ENABLED` is true and `ALERT_RECIPIENTS` or any task's `to` list is non-empty. Must be `https` if set. | `https://email.example.com` |
| `EMAIL_SCOPES` | No | empty | Comma-separated OAuth2 scopes for the email client. | `scope-a` |
| `EMAIL_FROM_ADDRESS` | No | empty | Fixed From address on every email sent. | `noreply@example.com` |
| `EMAIL_LOGO_LIGHT_URL` | No | built-in light logo if unset | Logo for `internal/notify`'s report/alert templates, all of which share one dark navy header (so they need a light-colored logo). This component's own name for its equivalent of `integrations/csm-notification-service`'s `EMAIL_LOGO_WHITE_URL`. | `https://example.com/logo-light.png` |
| `EMAIL_LOGO_DARK_URL` | No | built-in navy logo if unset | Logo for `internal/acp/notify`'s ACP closure templates, which share one light background (so they need a dark-colored logo). Same name `integrations/csm-notification-service` uses. | `https://example.com/logo-dark.png` |
| `EMAIL_TEMPLATE_COMPANY_NAME` | No | `Choreo Labs` | Company name in every email's copyright line, report column headers, footer disclaimer and signoff, across both notify packages. | `Acme` |
| `WORKLOG_RECIPIENTS_SOURCE` | No | `configured` | Where the CS Worklogs audience comes from. `configured` uses `SUB_CRON_RECIPIENTS`; `derived` uses the audience entity-service builds from the team registry (team leads and each team's `group_email`). Switching changes who receives the report, so it is deliberate — the drift line logged on every send shows how much it would change first. An unrecognised value stops startup. | `derived` |
| `CSM_PORTAL_WEB_BASE_URL` | No | empty | CSM portal base URL each issue key in a CS Worklogs report links to (`<base>/cases/<id>`), matching csm-notification-service, and the account and project links in the monthly EOL and deprecated product usage reports when their own `*_USAGE_REPORT_PORTAL_BASE_URL` is unset. The reports go to engineers, so this is the CSM portal, not the customer one. Empty renders the keys as plain text. Must be https when set; an invalid value stops startup. | `https://csm.example.com` |
| `ALERTS_ENABLED` | No | `true` | Global kill switch for all emails (failure alerts and report emails). When false, failures are still recorded and retried, and report tasks skip their work. | `false` |
| `ALERT_RECIPIENTS` | No | empty | Comma-separated standing audience emailed on every failed attempt of every task. | `oncall@example.com` |
| `TRYOUT_TASK` | No | empty | Runs the named task once, immediately, outside its schedule and the ledger, then exits. Refuses to start unless that task has a `debug` list in `SUB_CRON_RECIPIENTS`. See "Debug mail mode and tryouts". | `migration_case_report` |
| `SUB_CRON_RECIPIENTS` | No | empty | JSON object of per-task recipients keyed by task name: `{"<task>": {"to": [...], "cc": [...], "debug": [...]}}`. Extra failure-alert audience for most tasks; the actual report audience for `stale_cases_report` and `open_cases_report`. `debug`, on a report task, puts that one report in debug mail mode (see "Debug mail mode and tryouts"). | `{"stale_cases_report":{"to":["team@example.com"],"cc":[],"debug":["you@example.com"]}}` |
| `MIGRATION_CASE_REPORT_OLDER_THAN_DAYS` | No | `180` | The age, in days, a migration must reach before `migration_case_report` lists it. | `180` |
| `MIGRATION_CASE_REPORT_LINK_BASE_URL` | No | empty | The support portal's case page prefix; the migration case scan links each issue to `<prefix>/<case UUID>`. Unset leaves the keys as plain text. Must be https. | `https://support.example.com/cases` |
| `DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL` | No | empty | The CSM portal's base URL; the deprecated product usage report links each account and project to its page (`<base>/customers/accounts/<id>`). Unset leaves plain text. Must be https. | `https://csm.example.com` |
| `EOL_USAGE_REPORT_PORTAL_BASE_URL` | No | empty | The CSM portal's base URL; the EOL product usage report links each account and project to its page (`<base>/customers/accounts/<id>`). Unset leaves plain text. Must be https. | `https://csm.example.com` |
| `DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL` | No | empty | The CSM portal's base URL; the deprecated product usage report links each account and project to its page (`<base>/customers/accounts/<id>`). Unset uses `CSM_PORTAL_WEB_BASE_URL`; with neither set, names are plain text. Must be https. | `https://csm.example.com` |
| `DEPRECATED_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` | No | empty | Comma-separated email domains; the deprecated product usage report adds an account's manager or technical owner to To only when the address is in one of them. Malformed addresses are always left out (and counted in the log). Unset applies no domain check. The configured `SUB_CRON_RECIPIENTS` are not filtered. | `wso2.com` |
| `EOL_USAGE_REPORT_PORTAL_BASE_URL` | No | empty | The CSM portal's base URL; the EOL product usage report and the account manager emails link each account and project to its page (`<base>/customers/accounts/<id>`). Unset uses `CSM_PORTAL_WEB_BASE_URL`; with neither set, names are plain text. Must be https. | `https://csm.example.com` |
| `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` | No | empty | Comma-separated email domains; the EOL product usage report adds an account's manager or technical owner to To only when the address is in one of them. The account manager emails fall back to this when `ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` is unset. Malformed addresses are always left out (and counted in the log). Unset applies no domain check. The configured `SUB_CRON_RECIPIENTS` are not filtered. | `wso2.com` |
| `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` | To run `account_manager_product_usage_report` | empty | Comma-separated addresses for the monthly email listing the customer accounts with no usable account manager (and the partial-failure notice); nobody else is on it. Unset, the task does nothing. | `no-am-list@example.com` |
| `ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` | When `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` is set (or `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS`) | empty | Comma-separated email domains; an account manager whose address is outside them is never mailed, and their accounts go in the no-AM email. Unset uses `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS`; with neither, startup refuses. Malformed and quoted-local-part addresses are always left out. | `example.com` |
| `SUB_CRON_SCHEDULES` | No | empty | JSON object overriding task schedules by name: `{"<task>": "<cron>"}`. Unlisted tasks keep their built-in default. An invalid cron expression stops startup. | `{"housekeeping_cleanup":"0 4 * * *"}` |
| `DRIVER_INTERVAL` | No | `1h` | Expected invocation cadence; must match the platform trigger. Go duration syntax, must be positive. Used as the default retry backoff and to size the orphaned-claim safety margin. | `15m` |
| `ATTACHMENT_RETENTION_ENABLED` | No | `false` | Registers `attachment_retention_expire`, which removes the files of work items closed for a long time. | `true` |
| `ATTACHMENT_RETENTION_DAYS` | No | `90` | Days a work item must have been closed before its files are removed. At least 30, else startup is refused. | `90` |
| `ATTACHMENT_RETENTION_DRY_RUN` | No | `true` | Count what would be removed and remove nothing. Set `false` only after reviewing the count. | `false` |
| `ATTACHMENT_RETENTION_BATCH_SIZE` | No | `100` | Attachments handled per call to entity-service (at most 500). | `100` |
| `HOUSEKEEPING_RETENTION_DAYS` | No | `30` | Days of resolved ledger history kept by `housekeeping_cleanup`. Plain positive integer, not a duration string. | `30` |
| `AVAILABILITY_RECALC_ENABLED` | No | `false` | Registers `availability_recalculation`. Enable only once no other process writes the same availability data, otherwise rows can be duplicated. | `true` |
| `AUDIT_LOG_MAINTENANCE_ENABLED` | No | `false` | Registers `audit_log_maintenance`. Enable only once entity-service has `CSM_AUDIT_LOG_ENABLED=true`, migration `0295` applied and its database role has `EXECUTE` on the audit functions; until then every daily run fails. | `true` |
| `USAGE_ROLLUP_ENABLED` | No | `false` | Registers `usage_rollup_daily` and `usage_rollup_monthly`. Enable only once ServiceNow's usage aggregation jobs and csm-sync-service's mirroring of the same tables are off, otherwise the rows are fought over. | `true` |
| `USAGE_ROLLUP_DAILY_LOOKBACK_DAYS` | No | `2` | How many days before today the daily rollup rebuilds each night. | `3` |
| `PLG_MOESIF_SYNC_ENABLED` | No | `false` | Registers `plg_moesif_sync`. | `true` |
| `MOESIF_API_KEY` | When `PLG_MOESIF_SYNC_ENABLED`, `PLG_REGISTRATION_VALIDATION_ENABLED` or `WSO2_CLOUD_MAU_ENABLED` is true | – | **Secret.** Moesif Management API token, shared by every Moesif sub-cron. | – |
| `MOESIF_BASE_URL` / `MOESIF_TIMEOUT` | No | `https://api.moesif.com` / `30s` | Moesif API host and the ceiling on one call. | – |
| `PLG_MOESIF_SYNC_WINDOW_MINUTES` | No | 2 × `DRIVER_INTERVAL`, at least 120 | How far back each run reads. Keep it above the interval so a missed run is covered. | `120` |
| `PLG_MOESIF_SYNC_EVENTS` | No | the registration event | Comma-separated `action_name`s that mark a signup. | – |
| `PLG_MOESIF_SYNC_METADATA_PREFIX` | No | `metadata.` | Prefix of the visit and UTM fields on an event (`utm_source`, `initial_utm_campaign`, `referring_domain`, `preferred_language`, …); `-` for none. | – |
| `PLG_MOESIF_SYNC_PRODUCT_FIELDS` | No | `metadata.initiating_product,metadata.product` | Where an event holds the product; the first present wins. | – |
| `PLG_MOESIF_SYNC_BATCH_SIZE` / `PLG_MOESIF_SYNC_MAX_PAGES` | No | `100` / `100` | Registrations per ingest call; pages of 100 events per run. | – |
| `PLG_MOESIF_SYNC_ENABLED` | No | `false` | Registers `plg_moesif_sync`. | `true` |
| `MOESIF_API_KEY` | When `PLG_MOESIF_SYNC_ENABLED=true` | – | **Secret.** Moesif Management API token, shared by every Moesif sub-cron. | – |
| `MOESIF_BASE_URL` / `MOESIF_TIMEOUT` | No | `https://api.moesif.com` / `30s` | Moesif API host and the ceiling on one call. | – |
| `PLG_MOESIF_SYNC_WINDOW_MINUTES` | No | 2 × `DRIVER_INTERVAL`, at least 120 | How far back each run reads. Keep it above the interval so a missed run is covered. | `120` |
| `PLG_MOESIF_SYNC_EVENTS` | No | the registration event | Comma-separated `action_name`s that mark a signup. | – |
| `PLG_MOESIF_SYNC_METADATA_PREFIX` | No | `metadata.` | Prefix of the visit and UTM fields on an event (`utm_source`, `initial_utm_campaign`, `referring_domain`, `preferred_language`, `region`, …); `-` for none. | – |
| `PLG_MOESIF_SYNC_PRODUCT_FIELDS` | No | `metadata.initiating_product,metadata.product` | Where an event holds the product; the first present wins. | – |
| `PLG_MOESIF_SYNC_ACTIVATION_ENABLED` | No | `false` | Registers `plg_product_activation` (weekly by default; its own schedule through `SUB_CRON_SCHEDULES`), which adds a product to an organisation the first time its console is opened (an activation): one Moesif aggregation returns the earliest event per organisation and product, and a product already marked is left alone. Needs `PLG_MOESIF_SYNC_ENABLED=true`. The organisation must already be registered; nothing is created from an activation. | `true` |
| `PLG_MOESIF_SYNC_ACTIVATION_EVENTS` | No | `amp.console.session.start`, `integration-platform.console.session.start`, `iam-platform.organization.overview-view`, `identity-platform.organization.overview-view` | Comma-separated `action_name`s that count as opening a product's console. Add the API Platform's once it publishes one. | – |
| `PLG_MOESIF_SYNC_ACTIVATION_TRIAL_DAYS` | No | `30` | How long a registration gives access to every product; after that access is read-only and nothing can be activated. The activation read looks back this many days, and entity-service ignores a console event later than the organisation's registration plus this. | `30` |
| `PLG_MOESIF_SYNC_ACTIVATION_MAX_ORGANISATIONS` | No | `5000` | The most organisations read per product in one run (one Moesif aggregation row each); more fails the run after sending what it read. | – |
| `PLG_MOESIF_SYNC_PLATFORM_PRODUCTS` | No | `Agent Manager=agent-manager`, `Integration Platform=integration-platform`, `Identity Platform=identity-platform`, `API Platform=api-platform` | Maps an activation event's `metadata.platform` (its product's display name, case-insensitive) to the product key entity-service knows. An unmapped platform is counted and warned about, never a failure. | – |
| `PLG_MOESIF_SYNC_BATCH_SIZE` / `PLG_MOESIF_SYNC_MAX_PAGES` | No | `100` / `100` | Registrations per ingest call; pages of 100 events per run. Each at least 1 when set. | – |
| `PLG_REGISTRATION_VALIDATION_ENABLED` | No | `false` | Registers `plg_registration_validation`; needs `MOESIF_API_KEY`. | `true` |
| `PLG_REGISTRATION_VALIDATION_DRY_RUN` | No | `true` | Derive and log, write nothing, until `false`. | `false` |
| `PLG_REGISTRATION_VALIDATION_PRODUCTS` | No | `WSO2_CLOUD,AGENT_PLATFORM,IAM,API_PLATFORM,INTEGRATION_PLATFORM` | Entry products to validate; at least one, each known. | – |
| `PLG_REGISTRATION_VALIDATION_WINDOW_HOURS` / `_GRACE_HOURS` | No | `12` / `24` | Hours of activity counted after signup (whole number, at least 1) / how long a closed window stays in the queue (whole number, at least 0; non-numeric or negative is refused at start). | – |
| `PLG_REGISTRATION_VALIDATION_ELIGIBLE_ACTIONS` / `_MODERATE_ACTIONS` | No | `10` / `5` | Actions for ELIGIBLE and HIGH / for MODERATE. Each at least 1; moderate must not exceed eligible. | – |
| `PLG_REGISTRATION_VALIDATION_MAX_PAGES` | No | `100` | Pages of 100 events one Moesif query reads; whole number, at least 1 (refused at start otherwise); a batch over it is split, a single company over it is validated from the partial read (a lower bound). | – |
| `PLG_REGISTRATION_VALIDATION_CLASSIFY_MAX_PER_RUN` | No | `200` | Email classification attempts (a Directory read and an AI call) per run across all products, at least 1; the rest are classified on later runs. A 429 from the AI service or Directory stops classification for the rest of the run (one warning, no retry). A dry run does not classify at all. | – |
| `CSM_AI_SERVICE_BASE_URL` / `CSM_AI_SERVICE_SCOPES` | No | – / – | The CSM AI service (shared `OAUTH2_*` credentials) used to classify an owner's email domain. Classification is off unless this and `CLOUD_API_BASE_URL` are set. | – |
| `CLOUD_API_BASE_URL` / `CLOUD_API_TOKEN_URL` / `CLOUD_API_CLIENT_ID` / `CLOUD_API_CLIENT_SECRET` / `CLOUD_API_SCOPES` | With classification on (all but the scopes) | – | The US (default) Cloud Directory API that returns an owner's email. **The client secret is a secret.** | – |
| `CLOUD_API_USER_EMAIL_PATH` | No | `/users/{userId}/email` | Directory path of a user's email. | – |
| `CLOUD_API_EU_BASE_URL` / `CLOUD_API_EU_TOKEN_URL` / `CLOUD_API_EU_CLIENT_SECRET` | No; all three or none | – | The EU Cloud Directory API, used for an organisation whose signup region is `eu`; the `CLOUD_API_*` settings above are the US (default) Cloud. The client id and scopes are shared. Without them EU organisations are looked up on the US Cloud. **The client secret is a secret.** | – |
| `WSO2_CLOUD_MAU_ENABLED` / `WSO2_CLOUD_MAU_DRY_RUN` | No | `false` / `true` | Registers `wso2_cloud_mau`; a dry run counts and logs the totals and stores nothing. This component's client id must be in entity-service's `M2M_CLIENT_IDS`. | `true` / `false` |
| `WSO2_CLOUD_MAU_EXCLUDED_ACTIONS` | No | `registered-gateway,rotated-gateway-token` | Actions that do not make anyone active, matched as the whole name or the end of a dotted one (`x` also leaves out `a.x`, `a.x` also leaves out `b.a.x`); set but empty counts every action. | – |
| `WSO2_CLOUD_MAU_MAX_ORGS` / `WSO2_CLOUD_MAU_PARTITIONS` | No | `10000` / `1` | Orgs per Moesif aggregation, and how many aggregations a month is split into. A month whose orgs do not all fit fails the run. | – |
| `WSO2_CLOUD_MAU_MOESIF_TIMEOUT` | No | `2m` | The ceiling on one MAU aggregation call (a month of events), used instead of `MOESIF_TIMEOUT`. | – |
| `ACP_ENABLED` | No | `false` | Registers `acp_closure`. No other `ACP_*` setting is read while false. This component's client id must be in entity-service's `M2M_CLIENT_IDS`. | `true` |
| `ACP_DRY_RUN` | No | `true` | Decide and log, write nothing to CSM or Salesforce. A malformed value is true. `false` needs `ACP_EMAIL_SEND_ENABLED=true` (startup refuses otherwise). With `ACP_EMAIL_SEND_ENABLED=true` too, a dry run records nothing and would send the same notices on every run, so startup refuses it unless `acp_closure` has a `debug` list in `SUB_CRON_RECIPIENTS`. A `TRYOUT_TASK=acp_closure` without `ACP_TEST_PROJECT_ID` is always a dry run. | `false` |
| `ACP_EMAIL_SEND_ENABLED` | No | `false` | Sends the notices for real (needs `EMAIL_BASE_URL` and `EMAIL_FROM_ADDRESS`); false logs them. `ALERTS_ENABLED=false` turns `acp_closure` into a dry run without emails. A `debug` list for `acp_closure` in `SUB_CRON_RECIPIENTS` redirects every notice; startup refuses one with `ACP_DRY_RUN=false` unless `ACP_TEST_PROJECT_ID` is set. | `true` |
| `ACP_ALLOW_NON_WSO2_RECIPIENTS` | No | `false` | Lets notices reach addresses outside `@wso2.com`. Production only. | `true` |
| `ACP_STANDING_CC_RECIPIENTS` | No | empty | Comma-separated distribution lists added to every notice. Leave empty outside production. | `lifecycle@example.com,billing@example.com` |
| `ACP_TEST_PROJECT_ID` | No | empty | Scopes a run to one CSM project id. | `<csm-project-id>` |
| `ACP_EXCLUDED_PROJECT_IDS` | No | empty | Comma-separated CSM project ids a run skips. | `<id>,<id>` |
| `ACP_SUSPENSION_CUSTOMER_EMAIL_MAX_OVERDUE_DAYS` | No | `30` | A project more than this many calendar days past its end date is suspended without the customer notice (the internal notice is still sent). `0` is no limit. A malformed or negative value stops startup. | `30` |
| `ACP_OVERDUE_GRACE_DAYS` | No | `7` | Calendar days between the internal warning for a project found past its end date (no 7-day notice recorded) and its suspension. The warning counts only once delivered: with no usable internal recipient or email sending off, nothing is recorded and the project is never suspended by ACP. `0` suspends in the next run. A malformed or negative value stops startup. | `7` |
| `ACP_EXCLUDED_PROJECT_TYPES` | No | unset = `evaluation_subscription,cloud_support,cloud_evaluation_support,internal` | Comma-separated project (subscription) types a run skips, snake_case. Set but empty excludes no type. An unknown value stops startup. | `evaluation_subscription,internal` |
| `ACP_DAILY_LIMIT` | No | `0` (no cap) | Most projects one `acp_closure` run acts on (sends or records a notice, or suspends), most overdue first. Projects that are skipped or have nothing due do not count, and reaching the cap is not a failure. A dry run counts the same way. A malformed or negative value stops startup. `--run-now=acp_closure --limit=N` can only tighten it. | `25` |
| `ACP_SCREENING` | No | `on` | Hybrid evaluation, **on by default** (unset or empty is on; `off` evaluates every project live on every run; anything else stops startup). A run skips, before any Salesforce call, the open projects CSM's copy of the Salesforce data shows have nothing to do (end date more than 90 days away, nothing recorded, no unpaid invoice due within 90 days); the rest go through the live path unchanged, so nothing is sent or suspended from the copy. Any read problem sends every project live. Because it defaults to on, the first run after deploy screens; the weekly full sweep is the safety net. `--run-now=acp_closure --full-sweep` forces a full live run. | `off` |
| `ACP_SCREENING_FULL_SWEEP_WEEKDAY` | No | `Mon` | The Colombo weekday (Mon to Sun) on which a screening run evaluates every project live. Bounds the delay of any event the copy missed to about a week. Use Mon to Fri: the task does nothing on a Colombo weekend, so Sat or Sun never runs the sweep (startup warns). A malformed value stops startup. | `Mon` |
| `ACP_SALES_ENTITY_READS` | No | `on` | `off` makes `acp_closure` make no sales-entity-service read at all and decide only from CSM's copy through entity-service. There is then no live confirmation (a stale CSM value can cause a wrong notice or suspension), so screening, the weekly full sweep and the repair are disabled. The Salesforce state write of a suspension stays: `ACP_SALES_ENTITY_*` are required for a real run, not for a dry run. Anything but `on` or `off` stops startup. | `off` |
| `ACP_BULK_READS` | No | `off` | `on` lists the Open projects in pages with `POST /acp/projects/search` and reads one at a time only those the run has something to do for. Nothing is sent or written from the bulk copy. Takes effect only with `ACP_SALES_ENTITY_READS=off`. Deploy entity-service first; a failed or incomplete listing logs one WARN and the run reads as with `off`. See `docs/acp-closure.md`, "Bulk reads". Anything but `on` or `off` stops startup. | `on` |
| `ACP_REPAIR` | No | `on` | During the live pass ACP already makes, compare the Salesforce values its decisions use (project dates, account partner flag, invoice due, paid and invoice dates) with CSM's copy and post one event per drifted record to entity-service's existing Salesforce event ingest, which re-fetches and upserts it. No extra Salesforce call; never changes a decision; a failed post is ignored; a dry run posts nothing. Anything but `on` or `off` stops startup. | `off` |
| `ACP_REPAIR_MAX_EVENTS` | No | `200` | Most repair events one run posts. `0` turns the repair off. A malformed or negative value stops startup. | `50` |
| `ACP_SALES_ENTITY_BASE_URL` / `ACP_SALES_ENTITY_TOKEN_URL` / `ACP_SALES_ENTITY_CLIENT_ID` / `ACP_SALES_ENTITY_CLIENT_SECRET` | Yes, when `ACP_ENABLED` is true | none | sales-entity-service (Salesforce) and its own client credentials. Must be `https`. | `https://sales-entity.example.com` |
| `ACP_SALES_ENTITY_SCOPES` | No | empty | Space-separated scopes for the sales-entity-service client. | `scope-a scope-b` |
| `ACP_REOPEN_CHECK_ENABLED` | No | `false` | Registers `acp_reopen_check`. Needs entity-service with `CSM_ACP_REOPEN_ENABLED=true`; whether anything is written is entity-service's `CSM_ACP_REOPEN_DRY_RUN`. Switch it on together with entity-service's live reopen (`CSM_ACP_REOPEN_DRY_RUN=false`): they are a pair. | `true` |
| `PRODUCT_DISCUSSION_RECONCILE_ENABLED` | No | `false` | Registers `product_discussion_reconcile` when `true`. Needs entity-service with `GIT_INTERNALS_ENABLED=true` and this client's id in its `M2M_CLIENT_IDS`. | `true` |
| `PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED` | No | `false` | Registers `product_discussion_sla_snapshot` when `true`. Same entity-service needs as the reconcile. | `true` |
| `PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED` | No | `false` | Registers `product_discussion_webhook_redelivery`. Same entity-service needs as the reconcile. | `true` |
| `PRODUCT_DISCUSSION_REPORTS_ENABLED` | No | `false` | Registers `product_discussion_weekly_report` and `product_discussion_monthly_report`. Needs entity-service with `GIT_INTERNALS_ENABLED=true`; product leads come from `product_repo_mapping.lead_emails`. | `true` |
| `PRODUCT_DISCUSSION_REPORT_LINK_BASE_URL` | No | (unset) | https base of the CSM portal. When set, the product discussion reports link the dashboard (`{base}/dashboard/product-discussions`) and each case (`{base}/cases/{caseId}`); otherwise plain text. | `https://portal.example.com` |
| `PRODUCT_DISCUSSION_REPORT_LEAD_DOMAINS` | No | `@wso2.com` | Comma-separated domains (each starting with `@`) a product lead may be mailed at; a lead outside them is skipped (logged by count). A malformed entry refuses to start. | `@wso2.com` |
| `ACP_EXCLUDED_PROJECTS_REPORT_ENABLED` | No | `false` | Registers `acp_excluded_projects_report`. Enable only once entity-service's project search has the `suspensionProcessOverridden` filter. | `true` |
| `ACP_EXCLUDED_PROJECTS_REPORT_PORTAL_BASE_URL` | No | empty | The CSM portal's base URL; the excluded-projects report links each project key and name to `<base>/customers/projects/<id>`. Unset uses `CSM_PORTAL_WEB_BASE_URL`; with neither set, plain text. Must be https. | `https://csm.example.com` |
| `CLOUD_STATUS_ENABLED` | No | `false` | Registers `cloud_status_webhooks`. Enable only once no other system posts the same status events, otherwise each event is published twice. | `true` |
| `CLOUD_STATUS_WEBHOOK_URLS` | Yes, when `CLOUD_STATUS_ENABLED` is true | none | JSON object mapping a cloud slug to the status dashboard's base URL (`/api/v1/webhook` is appended). Empty or unparseable stops startup. | `{"cloud-a":"https://status-a.example.com"}` |
| `CLOUD_STATUS_WEBHOOK_SECRETS` | Yes, when `CLOUD_STATUS_ENABLED` is true | none | JSON object of the full `X-Webhook-Signature` header value, per cloud slug, with a `default` key as fallback. The value is the whole header, including any scheme prefix the receiver expects. Empty or unparseable stops startup. | `{"default":"Secret <token>"}` |

Notes:

- Not configurable by environment: the stale cases report's age window (fixed at 30 days) and the
  per-request HTTP timeouts.
- The component sets no execution timeout of its own; the platform's scheduled-task time limit
  bounds a run. On `SIGTERM` it cancels in-flight requests and exits.
- Obsolete: `SUB_CRON_RECIPIENTS` entries for the former outage-email tasks are ignored; those
  emails are now sent by other services.
