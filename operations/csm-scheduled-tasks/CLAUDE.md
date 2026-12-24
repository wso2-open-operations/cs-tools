# CSM Scheduled Tasks

A single Choreo Scheduled Task that internally fans out to any number of independently-scheduled
sub-crons on one shared driver cadence. Go 1.26+, no HTTP surface at all — Choreo invokes this
binary fresh on its own trigger, `main` runs exactly one `engine.Engine.Tick` over the registered
task list, and exits. There is no internal ticker/cron loop; Choreo's own trigger IS the driver.

This process has no database of its own — durable claim/retry state lives in entity-service's
`scheduled_task_run` table (see that repo's own `CLAUDE.md`, "Scheduled task runs"), the same
division of labor `integrations/csm-notification-service`'s `internal/slaengine` uses.

## The core mechanism: period keys

For a sub-cron's cron expression `E` and a point in time `now`, `internal/schedule.PeriodKey(E,
now)` returns `E`'s most recent scheduled firing time ≤ `now` (via
`github.com/adhocore/gronx.PrevTickBefore`). A daily expression returns the *same* timestamp for
every call between that firing and its next one — every tick in between re-derives the identical
key, so retries land on the same ledger row instead of a new one, no matter how many hours or days
pass.

A row keeps retrying on every eligible tick until either it succeeds (done, forever, for that
period), or the *next* period comes due while it's still unresolved — at which point entity-service
marks it **superseded** (abandoned; only the newest period gets chased from then on). This is what
bounds the ledger to at most one open row per task at any time, and is why there is no
`max_attempts` anywhere in this design: a broken job just keeps retrying — and alerting — until
either it's fixed or its own next period supersedes it.

## Engine tick — one pass, one rule

`engine.Engine.Tick` does exactly one thing per registered task, once per invocation:

1. Compute the task's current period key.
2. Call `POST /scheduled-tasks/attempts` (`internal/ledger.Client.Attempt`) — entity-service
   atomically decides allow/deny: a period this task hasn't seen before first supersedes any other
   still-open row for the same task, then claims fresh; an existing row whose retry time has
   arrived is bumped and claimed; anything else is denied.
3. If allowed, run `Task.Handler` with the claimed period in its context (`schedule.WithPeriod`; a handler that
   depends on its period reads it with `schedule.PeriodFromContext` rather than re-deriving it from the clock, which
   after slow earlier tasks in the same tick can already be the next period), then report back via
   `PATCH /scheduled-tasks/attempts/{id}`
   (one endpoint for both outcomes, `internal/ledger.Client.Complete`/`Fail` on the Go side) —
   `Complete` (success) or `Fail` (failure —
   sets `nextRetryOn`, never a permanent give-up state).

A denied claim (not this task's window, or the period already done) is logged at debug only, so a
tick's info output is the tasks that ran plus one `tick complete` summary line.

There is deliberately no second "sweep" pass here: an earlier design had one whose job was to
rescue an old failed period after the calendar moved past it, but once the rule became "only ever
chase the newest period," there is nothing left to rescue — an unresolved old period is meant to be
abandoned, not resurrected. See `internal/engine/engine.go`'s own package doc for the full
reasoning, and the design artifact linked from the PR that introduced this component for the
worked examples that led here.

## Adding a sub-cron

`internal/housekeeping` (registered as `"housekeeping_cleanup"` in `cmd/server/main.go`) is the
first real one, and doubles as the worked example for adding another:

1. Write the handler: `func(ctx context.Context) error` — return nil on success, a non-nil error
   (with enough detail to be useful in an alert email) on failure. It does not need to know
   anything about retries, periods, or the ledger — the engine handles all of that.
   `housekeeping.CleanupResolvedRuns(ledgerClient, retention)` returns exactly this shape, closing
   over the ledger client and a retention `time.Duration` rather than taking them as `Handler`
   arguments (the engine only ever calls `Handler(ctx)`, nothing else).
2. Add a `registry.Task{Name, Schedule, Handler, ...}` entry to the `tasks` slice in
   `cmd/server/main.go`, with a sensible default `Schedule` hardcoded in code. `Name` is the
   entity-service ledger key **and** the key both `SUB_CRON_SCHEDULES` and `SUB_CRON_RECIPIENTS`
   below look it up by — treat a rename like a breaking API change: it orphans the task's prior
   history in entity-service, and silently stops matching any existing schedule *or* recipients
   override in either config (they're two separate JSON maps — see step 4 — but both keyed on this
   same exact `Name`, so a rename has to be updated in both at once).
3. Leave `To`/`Cc` unset in the struct literal itself — they're populated from config, not
   hardcoded (see step 4 and "Alerting" below).
4. Wire up both config surfaces for it, by exact `Name`:
   - Schedule: `scheduleFor(scheduleOverrides, "<task.Name>", "<default>")` for the task's
     `Schedule` field, where `scheduleOverrides := parseSubCronSchedules(os.Getenv("SUB_CRON_SCHEDULES"))`
     is computed once, above the `tasks` slice, and reused for every task in it.
   - Recipients: `recipientsFor(recipientOverrides, "<task.Name>")` returns `(to, cc []string)`
     for the task's `To`/`Cc` fields, where `recipientOverrides := parseSubCronRecipients(os.Getenv("SUB_CRON_RECIPIENTS"))`
     is likewise computed once and reused — leave both unset (call returns `nil, nil`) unless
     `SUB_CRON_RECIPIENTS` actually mentions this task.

Every task's cadence and per-task recipients can both be set without a code change:
`SUB_CRON_SCHEDULES` is `{"<task.Name>": "<cron expression>"}`; `SUB_CRON_RECIPIENTS` is
`{"<task.Name>": {"to": [...], "cc": [...]}}` — both single JSON objects shared by the whole
registry, rather than a dedicated env var per task that would need inventing again for every new
sub-cron added here. `scheduleFor`/`recipientsFor` look up each task's override by its exact
`Name`; anything not mentioned just keeps its own hardcoded default (schedule) or gets nil (To/Cc).

## Retry backoff

`registry.Task.RetryBackoff` defaults to the driver's own interval (`DRIVER_INTERVAL`, see below)
when zero — there is no point backing off shorter than how often this process even runs. Set it
explicitly only if a specific task needs to back off harder than "every tick."

`registry.Task.MaxAttempts` (0, the default, is no cap) limits how many times one period is
attempted, the first run included. A failed attempt that reaches it gets no retry: the ledger has
no "give up" state, so the engine gives it a retry time ten years out, the next period's claim
supersedes the row as usual, and the failure alert says no retry is coming. Only for a task whose
retry repeats something outward (today `acp_closure`, 2: see "ACP closure").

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

## Rota reminders

`internal/rotareminder`, registered as **`rota_weekday_reminder`**, **`rota_monday_reminder`**, **`rota_weekend_notice`**,
**`rota_weekend_reminder`** and **`rota_manual_reminder`** (the Rota Settings tab's "Send now" and
"Send a test to me"), emails the people rostered on a rotation shift in the Team Schedule, with a
calendar invitation for their window. **Turned on and off only on the Rota Settings tab** (the
"CRE rota reminders" card): nothing in this component's configuration switches them on. The tasks
are registered whenever `EMAIL_BASE_URL` is set, so Send now and "Send a test to me" work without
a redeploy; a family that has never saved the card gets no scheduled reminder
(`rotareminder.withSettings`), and the card's weekday and weekend switches apply from the next run.
`ROTA_REMINDERS_ENABLED` is no longer read.

| Task | Default schedule | Announces |
|---|---|---|
| `rota_weekday_reminder` | `30 3 * * 0-4` (09:00 Colombo, Sun–Thu) | the next working day's weekday rotations (`CRE_MORNING`, `CRE_MORNING_OC`, `CRE_EVENING`): always tomorrow, so **Monday from Sunday** |
| `rota_monday_reminder` | `30 3 * * 5` (09:00 Colombo, Fri) | the coming Monday's weekday rotations again (`ComingMonday`), on top of Sunday's: an extra reminder before the weekend, worded as an advance notice. Same emails and invitations as Sunday's (same event ids, so Sunday's arrive as updates); follows the card's **weekday** switch; the rota admins are copied, as on Sunday's |
| `rota_weekday_mark_check` | `30 11 * * 0-3,6` (17:00 Colombo, Sat–Wed) | nothing to the rota: the evening before each `rota_weekday_reminder` run, tells the rota admins when a weekday rotation of the day that run will announce is short (see "Weekday rota check" below) |
| `rota_weekend_notice` | `30 3 * * 1-4` (09:00 Colombo, Mon–Thu) | the coming weekend (`CRE_WEEKEND`, `CRE_WEEKEND_NIGHT`, `CRE_WEEKEND_NIGHT_OC`), **once it is fully marked**: the summary and the invitations, sent once (on Monday when it is already marked); until then the rota admins are asked every morning |
| `rota_weekend_reminder` | `30 3 * * 5` (09:00 Colombo, Fri) | this weekend again: the summary, the invitations as updates, cancellations, gaps listed |
| `rota_manual_reminder` | `*/5 * * * *` (finer than the driver, so due at every run) | whatever was asked for on the Rota Settings tab since the last run: a Morning, Evening or weekend "Send now", or a test sent only to the person who asked (see "Send now" below) |

The schedule decides only *when* a task runs. Which days it announces comes from the day it runs
(`NextWorkingDay`, `ComingMonday`, `ComingWeekend`), counted in `ROTA_REMINDER_TIME_ZONE` (default
`Asia/Colombo`), so a schedule moved by `SUB_CRON_SCHEDULES` still announces sensible days. The
schedules assume `TZ=UTC` like every other here.

- **The rota comes from entity-service** (`internal/teamschedule`): `GET /team-schedule/catalogue`
  for labels, windows, team names and each team's leads, and `POST /team-schedule/assignments/search` with
  `excludeAbsent: true`, so **people on leave are left out by entity-service**, by the same rule
  the pager uses. An entity-service that predates `excludeAbsent` answers 400 (unknown field) and
  the task fails and alerts rather than reminding somebody on leave: deploy entity-service first.
  The Team Schedule is internal-only, so this client's id must be in entity-service's
  `M2M_CLIENT_IDS`.
- **Weekday: one email per shift window**, sent to the people on that window only. A window is
  a shift and its on-call variant (`<CODE>_OC`), which share hours: Morning (with its on-call
  person) and Evening. The email lists its window's people.
- **Weekend: one summary email plus one invitation email per team per day.** The summary goes
  to everybody on the weekend, LK and Americas (with the Americas On-call person) alike: "Hello Team,",
  one sentence with the dates and two short points (check your hours, tell your team lead about a
  swap; no "confirm your contact details": the email shows none), then **one plain table per day** ("Saturday, 14 November"):
  Rotation | CRE Team | SRE Team, **a row per window** in rota order, so two rows, LK and Americas
  (`dayRows`): the rotation with that day's hours on its own clock under it ("06:00 AM – 09:00 PM
  IST"; the Americas rotations in PDT/PST), the CRE people one per line (the on-call person in
  their window's row as "Jay (on-call)"), and the SRE people whose turns fall in it.
  A turn on other hours than its window's row gets a row of its own; the SRE column is left out
  when there are no SRE turns. Then a **Rotation Definitions** table, one row per CRE window
  (a shift and its on-call variant share it): Rotation with its member count ("2 members + 1
  on-call") | Local time | UTC window | Role ("General support", "General support + On-call";
  no zone prefix, the local time names it). A general-support window longer than 10 hours with
  2+ people every day gets "Please sync internally and ensure coverage throughout the window."
  under its role. SRE rotations are not defined there. (Folding the definitions into the day
  rows was tried and rejected: the separate table read better.) The email is up to 900px wide.
  Under the definitions, the zone legend (with each
  zone's UTC offset) and one daylight saving note per window; then a Notes list only when something
  is not yet marked (the invitation line was dropped by request); then the Handover paragraphs,
  the schedule link and "Regards, CSM Team Schedule" (`notify.RenderWeekendRota`).
  The Americas Weekend's hours, and the Americas On-call's that cover it, are 08:00-18:00
  America/Los_Angeles (`ROTA_REMINDER_WINDOWS`), not the Team Schedule's 21:00-06:00 IST; the
  invitations use the same hours. Then each window (LK
  Saturday, Americas Saturday, LK Sunday, Americas Sunday) gets its own email to its own people,
  carrying its invitation with all of them as guests, so they can start a group chat from the
  event. One recipient is greeted by full name, several with "Dear all,".
- **The CRE weekend summary also lists the SRE weekend people** (`Config.Support`,
  `rotareminder.SREWeekendSupport`, set in `main.go` when `ROTA_REMINDER_FAMILY` is CRE): a
  second `POST /team-schedule/assignments/search` with `family: "SRE"` reads `SRE_WE_TZ1`
  ("SRE Weekend (TZ1 + TZ2)") and `SRE_TZ3` ("SRE Night (TZ3)") for the same two days, and
  the weekend Day/Night windows that replace them once switched on, `SRE_WE_DAY` ("SRE
  Weekend (Day)") and `SRE_WE_NIGHT` ("SRE Night (Weekend Night)"). They
  are in each day's SRE Team column, each turn in the CRE window whose hours it overlaps most
  (SRE Weekend with LK, SRE Night with Americas; the nearest start when none overlaps): "Kim (L1)"
  (name and the turn's `tier`), one per line, with only the turn's IST hours under them
  ("06:00 PM – 06:00 AM IST"): no rotation name, since the column is the SRE team's and the
  tier and hours say which turn it is (by request). No disclaimer (dropped as noise, by request). They are added to the summary's To. That is all: they never count
  toward the weekend minimums, get no invitation or cancellation, and are not in the weekend
  record; IaaS and PaaS turns are not listed. The SRE read happens only when the summary is
  being sent, and a failed read is logged and the summary goes without the SRE column.
  The card's "Who gets it" preview lists the same codes (`SRE_WEEKEND` in the webapp's
  `RotaReminderSendNow.tsx`): change both together.
- **Settings saved on the Rota Settings tab win.** Every run first reads
  `GET /team-schedule/reminder-settings/{family}` (entity-service, migration 0242; the
  "CRE rota reminders" card, editable by a CSM admin or the CRE rota admin). When something
  is saved: `weekdayEnabled` / `weekendEnabled` turn that task off (the run succeeds and
  sends nothing), `invitesEnabled` can turn invitations off but never on where the deployment
  has them off (`ROTA_REMINDER_INVITES_ENABLED`, or no organizer), `inviteRotations`
  (migration 0271) turns them off for one rotation at a time, by its window's code
  (`CRE_MORNING`, `CRE_EVENING`, `CRE_WEEKEND`, `CRE_WEEKEND_NIGHT`; a code not named keeps
  them, `Config.invitesFor`): that rotation's reminder goes out without its invitation, the
  weekend summary mentions invitations only while one still follows, and an invitation already
  sent is neither updated nor withdrawn (it stays in the weekend record, so it is not cancelled
  as a window gone from the rota), `weekendRequired` and
  `windows` override `ROTA_REMINDER_WEEKEND_REQUIRED` / `ROTA_REMINDER_WINDOWS` code by code
  (a code the saved settings do not name keeps the configured value; the card saves a code
  only once somebody changes it there), and `copyTo` is copied on top of the configured copy
  list on the reminder emails only (`Config.Copy`: the weekday reminders, the weekend summary and the
  rota admins' email, never an email carrying an invitation or a cancellation; a weekday reminder
  that carries its invitation goes to its people Cc the invitation copies, and the `copyTo` addresses
  not on it get a separate copy without the invitation, `buildReminderCopy`, uncounted and never
  failing the run), `weekendCopyTo` (migration 0271) on the weekend summary only (`Config.WeekendCopy`: never on
  a weekday reminder, an invitation email or a cancellation), and `inviteCopyTo` (migration 0284) on
  the emails carrying an invitation or a cancellation only (`Config.InviteCopy`; Cc, never a guest), and
  `markCheckCopyTo` (migration 0310, "Cc on rota-mark warnings only") on the rota-mark warning only
  (`Config.MarkCheckCopy`, beside `Config.Copy`). So saving one field never replaces a deployment setting nobody changed. **Nothing
  saved (a 404, also from an entity-service without the route) sends no scheduled reminder**:
  only the card's switches turn them on. Send now still goes out, with the environment's values.
  A failed read fails the run, so it is retried
  rather than sent with settings somebody turned off. Not on the card, on purpose: the
  send times, `ROTA_REMINDER_REDIRECT_TO`, the family, the shift codes and names, and the
  email service settings.
- **"Send now" (`rota_manual_reminder`, every run).** The card's Send now button queues a
  request in entity-service (`team_schedule_reminder_request`, migration 0242; asked for by a
  CSM admin or the family's rota admin, refused while one that sends any of the same emails is waiting
  and within 10 minutes of the last that did not fail: `weekday` overlaps `morning` and `evening`). This task has no address to call, so at every run it claims the
  waiting requests (`POST .../reminder-requests/{family}/claim`, up to 5 a run) and sends each
  with the code above: `morning` is the next working day's Morning with its on-call, `evening` its
  Evening (each found by its code ending `_MORNING` / `_EVENING` in `ROTA_REMINDER_WEEKDAY_SHIFTS`;
  `windowRotations`), `weekday` both (what the card sent before it offered them apart), `weekend` the coming weekend
  (this one from a Saturday or a Sunday), sent even when not fully marked, as on Friday, and
  recorded like Friday's, so invitations update and cancellations follow. The saved on/off
  switches do not stop it; the saved minimums, hours, invitations switch and copy list apply.
  Each request is reported `SENT` ("Sent N emails.", counted where each reminder is sent: a
  weekday window's email by its final outcome, the weekend summary and each invitation, never the
  rota admins' email, cancellations or alerts; or "Nothing was sent: <why>.", the reason each
  window was skipped) or `FAILED` with the reason
  (`PUT .../{id}/result`); only a failed claim or report fails the run. A request claimed but
  never reported (the run died) is claimed again after 2 hours, so in that rare case its
  emails go out twice. How soon it is sent is the driver's cadence (`DRIVER_INTERVAL`, an hour by
  default); its schedule (`*/5 * * * *`) is finer than the driver, so it is due at every tick.
- **"Send a test to me".** The same queue with `test: true` (its own queue per person, 2 minutes
  apart, never held up by a real request). The run sends exactly what Send now would, but every
  email -- admins' and failure alerts included -- goes only to the person who asked, with
  "[Test]" in the subject and the "[Test copy] Not sent to the rota. ... would have been sent
  to: ..." line; nothing is copied; invitations carry test event ids (`...-test@csm-team-schedule`),
  so a test event never stands in for or blocks the real one; and the weekend's send record is
  neither read nor written, so the real reminders are unaffected. Works in every environment,
  production included, and needs no `ROTA_REMINDER_REDIRECT_TO`.
- **Weekday rota check, and the rota admins on every weekday reminder.** A weekday reminder is never
  held back. `rota_weekday_mark_check` runs at 17:00 IST the evening before each
  `rota_weekday_reminder` run and checks the day it will announce (`NextWorkingDay` of tomorrow:
  Saturday checks Monday, Wednesday Friday). A shift with fewer people than
  `ROTA_REMINDER_WEEKDAY_REQUIRED` (default `CRE_EVENING=7`; people on leave are not counted, the
  on-call variant does not count, one person counts once) gets one email to the family's rota admins
  (`GET /team-schedule/rota-admins/{family}`; the task's alert audience when there are none) with a
  Day | Rotation | Marked | Needed table naming the reminder's own date, Cc the `copyTo` and
  `markCheckCopyTo` lists (each address once, never anybody in To); a fully marked day sends
  nothing. Only codes the weekday reminders announce are checked, and a retry that runs after the
  09:00 reminder sends nothing (the admins are already copied on it). The weekday switch on the
  card applies; the minimums are not on the card. Then every weekday reminder, scheduled and Send now,
  copies (Cc) the rota admins, the email carrying the invitation included, and never makes them guests
  of the event (`Config.Admins` / `AdminCopy`); the plain `copyTo` copy skips them. A failed admin read
  is logged and the reminders go without the copy. "Send a test to me" copies nobody.
- **The leads of the teams not marked are copied** on the weekday rota check
  (`rota_weekday_mark_check`), for the Evening only (`rotareminder.teamsNotMarked`, `isEvening`):
  each ABT team gives the Evening a person, while the Morning and the weekend are the rota admins'
  to fill, so their rows and the weekend emails to the admins name no team and copy no lead (as
  before). The Team Schedule keeps only a family-wide headcount per rotation, so the teams that
  take the Evening are read from the rota itself: a second `POST /team-schedule/assignments/search`
  over the eight weeks before the day checked, made only when the Evening is short. A team that had
  somebody on it then and has nobody on it that day (people on leave do not count) is named in a
  "Teams not marked" column, and its leads (the catalogue's `leads`, which keep a lead who holds a
  management role on another team; from an entity-service that does not send it, `members` with
  role `lead`, then `heads`) are Cc'd after the copy lists, each address once (trimmed), never
  anybody in To. A lead or head
  the catalogue marks `isActive: false` (somebody who left) is not copied; an entity-service that
  does not send the field is read as active, so either can deploy first. A day whose Evening is
  fully marked sends nothing, so no lead is told about a team that is simply light. A failed read
  of the weeks before is logged and the email goes as before, with "-" in the column and no lead
  copied. A redirected or test send copies nobody, as before.
- **Only a fully marked weekend is announced.** `ROTA_REMINDER_WEEKEND_REQUIRED` (default
  `CRE_WEEKEND=3,CRE_WEEKEND_NIGHT=1`) is how many people each shift needs on each day; the on-call
  variant does not count. Until that holds, `rota_weekend_notice` emails the family's rota admins
  (entity-service `GET /team-schedule/rota-admins/{family}`; the task's alert audience when there
  are none) a table of what is missing, every morning, and sends nothing to the rota. Friday's
  `rota_weekend_reminder` sends anyway, listing the gaps, and tells the admins.
- **The weekend send is recorded in entity-service** (`team_schedule_reminder_sent`, migration
  0241, `GET`/`PUT /team-schedule/reminders/{family}/weekend_notice/{saturday}`): a morning run that
  finds the record sends nothing, and Friday compares its invitations with the recorded ones and
  sends a cancellation (`METHOD:CANCEL`) to anybody taken off a window, or to everybody on a window
  that is gone. A failure to record is reported in the partial-failure alert; the emails are not
  re-sent for it.
- **Calendar invitations** (`ROTA_REMINDER_INVITES_ENABLED`, default true; needs
  `EMAIL_FROM_ADDRESS`, the organizer) are `text/calendar; method=REQUEST` attachments built in
  `ics.go`. Through the email service Gmail shows them as invitation cards and adds the event (an
  `.ics` attached by hand in Gmail compose does not). Each event's identity is the rota day and
  shift (`inviteUID`), and its sequence the minute it was sent, so a re-send updates it. The
  email service binds an attachment to `byte[]`, so `notify.Attachment` sends it as an array of
  byte values, not base64. Weekday emails carry their window's invitation in the same email. If the email service rejects a weekday email's invitation (HTTP 400), the email is sent again
  without it, so the reminder still arrives; a weekend invitation email has no such fallback.
  Nothing from the rota or the configuration can add a line to an invitation: names and notes
  are escaped and stripped of control characters, an attendee whose address is not a plain
  address is left out (`ValidInviteAddress`), and the event's URL is written only when it is
  http(s) (`ValidScheduleURL`). The organizer is `EMAIL_FROM_ADDRESS`'s address
  (`InviteOrganizer`): a plain `no-reply@example.com` as it is, or the address inside
  `Customer Service <no-reply@example.com>`, whose display name the emails keep. At startup an
  `EMAIL_FROM_ADDRESS` that is unset or holds no address turns invitations off, and a
  `ROTA_REMINDER_SCHEDULE_URL` that is not http(s) is dropped from every email, both with a
  warning.
- **The task's `SUB_CRON_RECIPIENTS` are not copied** unless
  `ROTA_REMINDER_COPY_TASK_RECIPIENTS=true`; they still get its failure alerts, as everywhere
  here. Nobody is ever both a recipient and copied, or copied twice (case-insensitive).
- **A plain, formal message, not a branded template** (by request). A weekday email, an invitation
  email and the rota admins' email (`notify.RenderRotaReminder`): a greeting, one line about the
  window -- its date and hours on the rotation's own clock (`clockOf`: IST, except a rotation in
  `ROTA_REMINDER_WINDOWS`, e.g. the Americas Weekend in PDT/PST) -- a Name | Rotation table, the
  swap instruction with the Team Schedule link written out, and a sign-off. The weekend summary
  (`notify.RenderWeekendRota`, described above): "Hello Team,", the two points, a table per day (LK and Americas rows),
  the rotation definitions, the zone note, the notes and the handover paragraphs. Still plain: greys only, no logo or branding. Rotation names come from config
  (`CODE=Name`). Names are escaped. Every subject starts `[<family>]`
  (`[CRE] Weekend Rotation – …`; a test adds `[Test] ` in front).
- **A retry announces what its scheduled run would have.** The engine retries a failed run every
  tick until the next period, which for `rota_weekend_notice` is days later. So the rota days are
  counted from the period the engine claimed (`schedule.PeriodFromContext`; `Config.Anchor`, from
  `schedule.PeriodKey`, only outside the engine), not the clock. A "Send now" (`Config.Manual`)
  keeps its own anchor instead (from a Saturday, the Friday before, so it is this weekend):
  Thursday's run retried after midnight still announces Friday, not Monday, and Friday's weekend
  notice retried on Saturday announces this weekend, not the next. "Tomorrow" / "today" in the text
  are from the clock, as the reader sees them.
- **A tryout of a rota task reaches only its `debug` list and changes nothing.** With
  `TRYOUT_TASK` naming a rota task, `main.go` runs it as "Send a test to me" aimed at its `debug`
  list (`rotareminder.AsTryout`): every email, alerts and the rota admins' included, goes there
  with "[Test]", invitations carry test event ids, and the weekend send record is neither read nor
  written. `holiday_availability_reminder`'s tryout sends to its `debug` list and records no stage
  (`holidayreminder.Config.Tryout`). `rota_manual_reminder` cannot be tried out (`tryoutRefusal`):
  it would claim real "Send now" requests and report them sent; use the card's test instead.
- **A window that has started is not sent** (a late retry); it is logged. A weekend email
  retried on Saturday goes to the people on the windows still to come.
- **The run fails only when no email went out.** The handler keeps no record of what it sent, so
  a retry re-sends every window. When some windows went out and some failed, the run succeeds and
  the handler itself emails the task's alert audience (its `SUB_CRON_RECIPIENTS` and
  `ALERT_RECIPIENTS`, as the engine would) a "PARTLY FAILED" alert listing each failed window and
  its people, to be told by hand. When nothing went out, the run fails and is retried as usual,
  which repeats nothing.
- **Nobody to email is a success**: an empty rota, or a shift whose people have no address (logged).
- **`ROTA_REMINDER_REDIRECT_TO`** sends every reminder to a test inbox instead, naming the intended
  recipients in its first line. Use it in any environment that holds the real rota but must not mail
  people. `ALERTS_ENABLED=false` silences these like every other email here.
- With `EMAIL_BASE_URL` unset the rota tasks are not registered (logged at startup): nothing
  could be sent.
- **Not built**: a "your shift changed" email when a lead edits the rota after the reminder went
  out (Friday's reminder is the only re-send; it needs entity-service to announce rota changes,
  see "Future: events"), SRE and SME rotas (set
  `ROTA_REMINDER_FAMILY` and the shift lists; the date rules assume CRE's weekday and weekend
  split), and cancelling a weekday invitation (weekday sends are not recorded). Unlike the report
  tasks, these own no template file.

## Holiday availability reminders

`internal/holidayreminder`, registered as **`holiday_availability_reminder`** (default
`30 3 * * 1-5`, 09:00 Colombo on weekdays), emails each CRE team's leads and rota managers
**one notice** ahead of a public holiday so they mark who works that day. Registered with the
rota reminders (whenever `EMAIL_BASE_URL` is set); `ALERTS_ENABLED=false` silences it.

- **The rule is entity-service's** (its CLAUDE.md, "Working on a public holiday"): a CRE member
  is tagged "Public holiday" for a holiday of their country, off the timesheet and the rota; a
  lead removes the tag from whoever works. Nothing is confirmed. This task asks
  `POST /team-schedule/holiday-availability/reminders/due {today}` (today in
  `ROTA_REMINDER_TIME_ZONE`, from the run's period key) which notices are due -- one per team
  and holiday, from 14 days before it (a holiday added later gets it on the next run) -- sends
  each, and records it (`PUT .../reminders/{teamKey}/{date}/{stage}`), so it goes once. The
  week / two-day / one-day follow-ups are gone; a follow-up stage an older entity-service still
  returns reads as the notice. Deploy entity-service first.
- **To** the team's leads and rota managers, **Cc the CRE rota admins**
  (`GET /team-schedule/rota-admins/CRE`, read once per run), minus anyone already in To; a team
  with neither leads nor rota managers goes To the rota admins. A failed admin read sends the
  notice without the copy (as the weekday rota reminders do), but fails a team that only the
  admins could receive. `ROTA_REMINDER_REDIRECT_TO` and `ROTA_REMINDER_SCHEDULE_URL` apply as for
  the rota reminders (a redirected notice names its To and Cc and copies nobody). No new setting.
- **A plain message**: the holiday, its date, how far off it is, the members with "Off (Public
  holiday)" / "Working" / "Away", the rota turns with nobody, and what to do (remove the tag from
  whoever works, keep every turn covered; no confirmation, no further notice).
- **Failures.** A send that fails is not recorded and fails the run (retried next tick, which
  sends only what is still unrecorded). A send whose record fails also fails the run and goes
  once more. Deploy entity-service (migration 0283) first: against an older one the run fails
  with a 404 and alerts.

## Availability recalculation

Recomputes every committed service offering's uptime and rewrites
`service_availability`. Task name **`availability_recalculation`**, default
schedule `0 3 * * *`. The Go port of ServiceNow's `Calculate Availability`
job, which has run nightly since 2022-11-01 and whose 212,904 rows the Cloud
Status Dashboard reads on every page load.

**Off unless `AVAILABILITY_RECALC_ENABLED=true`** (default false): neither the client nor the
task is created otherwise. ServiceNow's "Calculate Availability" job keeps writing the same
table through csm-sync-service, and `service_availability` has no unique constraint on a
period's natural key, so both running can leave two rows for one period. Turn it on in the
same change that switches ServiceNow's job off (the `CLOUD_STATUS_ENABLED` pattern).

*** THIS IS THE PRODUCER FOR THREE ALREADY-PORTED ENDPOINTS. ***
`/cloud-status/monitors`, `/availabilities` and `/availability-history` all
read that table and were ported long before anything wrote it: the rows come
from csm-sync-service mirroring ServiceNow's output. At cutover the
dashboard's uptime figures would simply stop advancing, with no error
anywhere — reading a table nobody updates looks exactly like reading a table
where nothing happened. This task is what takes over.

**The arithmetic is in entity-service, not here.** This task is a trigger.
The sweep reads every outage for ~146 subjects and writes up to eight period
rows each into a table the dashboard is concurrently reading; doing that over
HTTP would pull the whole working set across the wire every night, and this
component holds no database credentials. Same split as `outage_communication`
and `cloud_status`.

*** IT PORTS v2, AND THE INSTANCE RUNS v1. *** `com.snc.availability.v2` is
false on wso2sndev, so every stored row was written by the legacy calculator.
The two genuinely disagree — v1's "last 30 days" spans 29 under PRB1304264,
v2's spans 30 — so **the existing table is not a baseline to diff against.**

**It emits `LAST_90_DAYS`, which v2 does not define.** v2 registers seven
period types and that is not one of them; v1 writes it. But `/monitors` and
`/availabilities` both query it and both render a "Last 90 days" figure, so
shipping pure v2 would delete a number from the customer-facing status page
silently. `LAST_1_DAYS` is the mirror image — v1 writes it, nothing reads it,
not emitted.

**A partial run fails the task.** entity-service keeps going when one subject
fails and still returns 200, so the handler checks the `failed` count and the
subject count: a sweep that skipped offerings, or found none at all, is an
alert rather than a quiet success. Zero subjects is what an unmapped
`service_offering_commitment` looks like.

**It is inert until digiops-cs mirrors `service_offering_commitment`.** That
table is the join saying which offering answers to which commitment, and the
calculator builds its entire subject list from it. Everything else in the
family is already mirrored (`service_availability` migration 0084,
`service_commitment`, `outage_affected_ci`, `schedule`, `schedule_span`).

**Registering it is a paired change with disabling ServiceNow's `Calculate
Availability` job.** Two writers on one table, keyed differently — the sync
on the mirrored `sys_id`, this on the natural key — would double every
subject's rows.

Timeout is five minutes, not the sixty seconds the neighbouring sweeps use.
Volume is the normal case here, and cutting a healthy run off partway leaves
some subjects updated and the rest stale.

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

## ACP closure

`internal/acp.Run`, registered as **`acp_closure`** (default `0 4 * * 1-5`, 09:30 Colombo on
weekdays; TZ=UTC caveat as above), is the Account Closure Process, moved here from
`integrations/acp-closure-service` (still in the repo until this task runs in production; it now
refuses to start unless it is a log-only dry run, so the two can never both run for real, and its
rules are frozen: change them here). **Off
unless `ACP_ENABLED=true`**: it emails customers and suspends their projects, so it is never on by
accident, and while it is off no `ACP_*` setting is read, so a deployment without them still starts.
When it is on, a missing `ACP_SALES_ENTITY_*` setting stops startup.

The rules came over unchanged in `internal/acp/...` (`closure`, `sweep`, `suspensionstate`,
`recipients`, `notify` for the notice templates, `entity`, `salesentity`, and ACP's own `httpsec`
and `apierror`, which differ in shape from this component's). The service's own `CLAUDE.md` and
`README.md` describe the windows, recipients and invoice rules. entity-service's automatic reopen
keeps a copy of the invoice rules (`internal/service/acp_reopen_rules.go`); a rule change goes in
both places.

- **Reads and writes.** CSM (entity-service, `CUSTOMER_ENTITY_SERVICE_BASE_URL` with the shared
  `OAUTH2_*` client) gives the open-project list, closure states and notices sent, and takes the
  notice and suspension writes (`PATCH /projects/{id}`): **this component's client id must be in
  entity-service's `M2M_CLIENT_IDS`**. Salesforce, through sales-entity-service
  (`ACP_SALES_ENTITY_*`, its own credentials), gives the dates, people, opportunities and invoices,
  and takes `State__c=Suspended`. The standalone service reached the same entity-service endpoints
  through csm-integration-service, which forwards them unchanged.
- **Reopening is not here.** Until entity-service's ACP reopen (PR #3124) is deployed with
  `CSM_ACP_REOPEN_ENABLED=true`, a renewed or paid project stays suspended until someone reopens
  it by hand. Once it is, entity-service reopens an ACP-suspended project when a Salesforce
  event shows it renewed or paid, and once a day over every ACP-suspended project (the
  `acp_reopen_check` task below drives that); csm-notification-service sends the "Back to Open
  state" email (each one's CLAUDE.md, "ACP reopen"). entity-service keeps a copy of the invoice and
  date rules; `closure/rules_parity_test.go` and `sweep/rules_parity_test.go` run ACP's rules over
  the cases in `entity-service/internal/service/testdata/acp_rules_parity.json`, which entity-service
  runs over its copy too (skipped when that file is absent; `ACP_RULES_PARITY_FILE` points at
  another path). A rule changed here and not there makes ACP suspend a project every day and the
  reopen check reopen it, so change both and the file together.
- **Salesforce first, then one CSM update.** A suspension sets Salesforce `State__c` to Suspended
  (`suspendInSalesforce`), then writes the closure state **and** the suspension's record
  (`"event_type": "suspend"` with `"suspended_on": "YYYY-MM-DD"`, Colombo date) to CSM in one
  `PATCH` (`writeSuspension`). The day-0 notice before it is recorded as `"suspend_notice"`, which
  reads as window 0, so a retry sends no second notice and only retries the suspension.
  `"suspend"` is never written on its own: an Open project with a `"suspend"` record is what
  entity-service's reopen reads as "a person set it back to Open", and it would set Salesforce Open
  and email "Back to Open" for a project that was never suspended (PR #3124/#3126 review). So a
  Salesforce failure leaves the project Open in CSM with `"suspend_notice"` only, and the next run
  tries again (CSM first used to leave it for someone to fix by hand); and a reopen running between
  the two writes, after an event or the Salesforce echo of ACP's own write, finds nothing to reopen
  or finish. `suspended_on` is what entity-service checks before emailing for a project set back to
  Open by hand (only for a suspension in the last 7 days).
- **Dry run by default** (`ACP_DRY_RUN`, unset or malformed is true): decide and log, write
  nothing to CSM or Salesforce. Notices are only logged unless `ACP_EMAIL_SEND_ENABLED=true`
  (which needs `EMAIL_BASE_URL` and `EMAIL_FROM_ADDRESS`). Addresses outside `@wso2.com` are
  dropped unless `ACP_ALLOW_NON_WSO2_RECIPIENTS=true` (production only).
  `ACP_STANDING_CC_RECIPIENTS` adds the distribution lists to every notice; leave it empty
  outside production.
- **Startup refuses the unsafe combinations** (`acpConfig`, `cmd/server/acp_config.go`, table
  tests beside it), because each one either suspends customers who were never told or sends
  them the same notice on every run (PR #3126 review):
  - `ACP_DRY_RUN=false` without `ACP_EMAIL_SEND_ENABLED=true`. A real run records each notice and
    suspends on day 0 whatever the notifier did, so with emails off it would record notices nobody
    received and suspend customers who never got one. `acp.Run` refuses it again as a last guard.
  - `ACP_DRY_RUN=true` with `ACP_EMAIL_SEND_ENABLED=true` and no `debug` list. A dry run records
    nothing and windows are thresholds, so every run would send every due notice again (a project
    90 days out would get the 90-day notice on about 30 weekdays). With a debug list the
    repetition reaches only testers, which is the point.
  - A `debug` list with `ACP_DRY_RUN=false` and no `ACP_TEST_PROJECT_ID`. Notices would reach only
    the debug list while every project is recorded as notified and suspended on day 0.

  **`ALERTS_ENABLED=false` (this component's switch for all email) turns `acp_closure` into a dry
  run without emails** (logged at startup) instead of refusing: refusing would stop every other
  task too, and a real run with emails silenced is the first case above. Nothing is written, so no
  notice is recorded as sent; once alerts are back, the next real run sends the notice due then.
  **Notices are not caught up**: only the narrowest window reached is sent (`closure.dueWindow`),
  so after a pause longer than a window a project that crossed the 15- and 7-day windows meanwhile
  gets neither, and one whose end date passed gets the overdue warning (see "Overdue warning") and is
  suspended a grace period later. Keep a pause short, or check which projects crossed a window during it.
- **Overdue warning.** ACP never suspends a project on the end-date track without a notice before it
  (`sweep.gateOverdueSuspension`, all project types, whatever `ACP_EXCLUDED_PROJECT_TYPES` says). When the
  decision is to suspend (the day after the end date) and no notice of window 7 or narrower is recorded:
  - **Case A (first sight, past the end date).** The run sends an internal-only warning (Account Owner,
    Renewal Manager, Technical Owner; never the customer, subject `[ACP] Overdue Project Warning of ...`,
    saying the project is past its end date and will be suspended on or after a date) and records it in
    `based_on_subscription_end_date` as `7_days_notice` plus `overdue_warned_on` (YYYY-MM-DD in the
    operations zone). It does not suspend and does not email the customer. **The warning is recorded only if
    it was delivered**: when it reached nobody (no usable internal recipient, or a notifier that only
    logs: email sending off, a dry run) nothing is written, the next run tries again, and
    `Result.ProjectsOverdueWarningUndelivered` counts it. So a project with no deliverable internal
    recipient, or with email sending disabled, is **never suspended by ACP, by design**: it is never
    suspended unless a warning was really delivered. `Result.ProjectsOverdueWarned` counts the delivered
    ones; the "acp: finished" line carries both. `ProjectsActed` counts a warning only when it was
    delivered, and does not count a project already closed.
  - **Case B (a notice is recorded).** A `7_days_notice` carrying `overdue_warned_on` suspends only once
    that date is at least `ACP_OVERDUE_GRACE_DAYS` calendar days ago; before that the run does nothing
    (no repeat email). Then the existing day-0 path runs: the customer and internal suspension notices,
    then the suspension. **Undated events are not made to wait**: a `7_days_notice` recorded on schedule
    (before the end date, no `overdue_warned_on`) and a `suspend_notice` (a suspension being retried) behave
    as before. The date field is what tells an overdue warning from a notice sent on schedule.
  - `ACP_OVERDUE_GRACE_DAYS`: non-negative integer, unset or empty is 7, anything else refuses to start.
    `0` means warn in one run and suspend in the next (a run never warns and suspends together).
  - **Old projects are not emailed.** A project more than `ACP_SUSPENSION_CUSTOMER_EMAIL_MAX_OVERDUE_DAYS`
    calendar days past its end date (overdue days = `-DaysRemaining`, the value the decision used; strictly
    more than the limit) is still suspended, with the internal suspension notice, but gets no customer notice
    and no no-business-contact nudge (`applyCustomerEmailAgeLimit`). Unset or empty is 30, `0` is no limit,
    a negative or non-numeric value refuses to start. The overdue warning (internal only) and the grace wait
    come first as for any project. The notice record gains `actionSendCustomerNotification: "SKIPPED_OLD"`
    (an optional string field readers ignore; the suspension record carries it over).
    `Result.ProjectsCustomerEmailSkippedOld` counts these, on the "acp: finished" line; the limit is on the
    "acp: starting" line. End-date track only.
  - A project the other track already closed gets no warning. A renewal clears the warning only when the end
    date moves out so far that more days remain than the recorded window (more than 7 days for a
    `7_days_notice`, `movedOut`): the track is then reset to `open`. An end date moved to 7 days away or
    less keeps the warning, and the project is suspended once the grace has passed and the date is overdue. A dry run records nothing, so it logs the
    warning again every run. The invoice track is not changed: its notices and partner grace rules differ
    and it still suspends from its own record.
- **Testing.** A `debug` list for `acp_closure` in `SUB_CRON_RECIPIENTS` sends every notice there
  instead (`notify.ForReport`, `[Test copy]` subject), as for a report task. `ACP_TEST_PROJECT_ID`
  scopes a run to one CSM project. A `TRYOUT_TASK=acp_closure` is forced to a dry run unless
  `ACP_TEST_PROJECT_ID` is set, since a tryout talks to the real CSM and Salesforce, and it runs
  on weekends too (it emails only its debug list). A `--run-now=acp_closure` is a real run with
  the configured settings, the same as a scheduled one, unless narrowed with `--dry-run` or
  `--limit=N` (below).
- **Daily limit (`ACP_DAILY_LIMIT`).** A plain integer, default `0` = no cap; malformed or negative stops
  startup (`parseACPDailyLimit`). It caps the projects one run **acts on**: at least one notice sent or
  recorded, or a suspension attempted (decided from the cascades before they run, so a project whose
  action then fails still counts; a reset to open and a skipped project do not). Projects are walked
  most overdue first (the list is sorted by end date ascending), so the cap takes those; once it is
  reached the rest are not evaluated, one INFO line logs the counts (never names or addresses), and
  the run is **not** a failure. A dry run counts the same way, so a dry run with the limit shows what a
  capped real run would do. Projects excluded or filtered out do not consume it. The `acp: finished`
  line carries `projectsActed` and `projectsNotEvaluatedByLimit`. Unlike `AUTOCLOSURE_DAILY_LIMIT`
  there is no per-day ledger: the cap is per run, so a retry the same day acts on up to the cap again
  (the projects already handled are no longer due, so it takes the next ones).
- **Run-now narrowing.** `--run-now=acp_closure` takes `--dry-run`, `--limit=N` and `--full-sweep` (`RunNowFlags`
  `--dry-run`, `--limit`, `--full-sweep`; `--states` and the report flags are refused). They only tighten: `--dry-run`
  forces a dry run and cannot turn a configured one off; because a dry run records nothing, forcing it
  also turns emails off unless a `debug` list is set (otherwise the next run would send the same notices
  again, the combination startup refuses); `--limit=N` needs `N` > 0 and at most `ACP_DAILY_LIMIT` when
  that is non-zero (refused otherwise), else it sets the cap for the run. Suggested first real run:
  `--run-now=acp_closure --dry-run --limit=20`, read the log, then `--limit=20` for real.
- **Only an Open track acts.** A project is listed because its overall state is Open, but each track
  (end date, invoice) has its own closure state, and a person's reopen can leave one at "Pending
  Suspended", "Pending Closed", "Notified" and so on. A track whose own state is not Open does nothing:
  no read, no probe, no notice, no record, no suspension, no reset to open (`buildSubscriptionCascade`,
  `buildInvoiceCascade`, and `actSubscription` / `actInvoice` as a second guard). Before this, ACP sent the
  day-0 notice ("your project has been suspended") and recorded `suspend_notice` while `suspend` then
  skipped the track, so a customer was told of a suspension that never happened. The skipped track also
  does not mark the project closed for the other one, so an Open invoice track still notifies before it
  suspends.
- **A completed suspension is not repeated.** The legacy process re-ran an event only when its type
  changed or an action failed, so a project suspended and then reopened by a person was left alone until
  its date or invoice moved the event. An Open track whose saved `event_type` is `suspend` (and whose
  `actionSuspendProject`, if present, is `SUCCESSFUL`) does nothing when the decision is to suspend: no notice,
  no suspension, no record, and it does not mark the project closed for the other track
  (`suspensionstate.SuspensionCompleted`, `SuspensionCompletedForInvoices`). A date that has moved out past the
  recorded window (`movedOut`: more days remain than the recorded window's day count, 0 for a recorded
  suspend) resets the event to `open`, which clears this; the reset applies to any distance, not only
  beyond 90 days (a date extended from +7 to +45 starts the next term's reminders over).
- **Hybrid evaluation (screening, `ACP_SCREENING`, default ON).** Today every open project costs about six
  sequential Salesforce-backed calls, so a run takes tens of minutes. With screening on, a run first decides
  from **CSM's own copy** of the Salesforce data (entity-service's `/invoices/search` and
  `/project-opportunity-links/search`, Postgres `sf_invoice` / `sf_opportunity_link`, kept fresh by Salesforce
  events; M2M callers are internal callers there, `access_service.go` `M2MClientIDs` is `Unrestricted`) which
  projects the live path could act on, and skips the rest **before** the re-read and every live call
  (`Result.ProjectsScreenedOut`, one INFO with counts: listed, screened out, candidates by reason). The copy
  only decides **who to look at**; every notice, probe, record and suspension still runs on the live read,
  unchanged, so a lagging copy can delay an action but never cause a wrong one. **Because the default is on,
  the first run after deploy screens from the CSM copy; the weekly full sweep is the safety net.**
  - *Superset rule.* A project is a candidate if any of: (date) its CSM end date is missing or on or before
    today + 91 days (the widest window plus a day of margin; past dates included); (state) its
    `suspensionProcessState` records anything but "open" for either track, or cannot be parsed
    (`suspensionstate.HasRecordedEvent`; the reset still runs for a project whose date moved out past its recorded window);
    (invoice) it owns, through a link, an unpaid invoice with a due date on or before today + 91 days. The
    invoice test is safe because the suspend date is the due date, or invoice date + 60 days when the grace
    period applies and the credit period is at most 60 days, which is never earlier than the due date: a
    suspend date within the horizon implies a due date within it. The opportunity's stage and EULA version
    and the invoice's classification are not tested in the screen (the live path does that), so the two copies
    of the rules cannot drift. An invoice with no opportunity is ignored: the live path reaches invoices only
    through project, link and opportunity.
  - *How it reads.* The routes have no unpaid or due-date filter and a page is at most 50 rows, so all
    invoices are listed once (at most 1,000 pages, 50,000 invoices) and filtered in memory, then the links of
    the opportunities that own a relevant invoice are read by opportunity.
  - *Fail open.* Any read error, a page cap reached, a listing with fewer distinct invoices than it reported
    (offset paging over a changing table can skip a row), or an invoice whose due date does not parse sends
    **every** project through the live path for that run, with one WARN (candidates by reason `failOpen`).
    It never fails closed.
  - *Full sweep.* On `ACP_SCREENING_FULL_SWEEP_WEEKDAY` (Mon to Sun, Colombo time, default Mon) a run
    evaluates every project live, exactly as with screening off; this bounds a missed event to about a week.
    `--run-now=acp_closure --full-sweep` does the same for one run (it only widens the live scope; it
    leaves `--dry-run` and `--limit` alone). A run scoped to `ACP_TEST_PROJECT_ID` is always live.
  - *What a miss costs.* A late action by up to a week at worst (an event that never reached the copy, or a
    CSM end date that lags Salesforce's), never a wrong one. Known limit: the screen cannot see an invoice
    that never reached the CSM copy, nor a Salesforce end date that is earlier than CSM's; the full sweep
    catches both. `ACP_SCREENING=off` restores evaluating every project live on every run. Screened-out
    projects are not evaluated and never count against `ACP_DAILY_LIMIT`.
- **Repairing the CSM copy (`ACP_REPAIR`, default ON; `ACP_REPAIR_MAX_EVENTS`, default 200, 0 = off).** In the
  pass ACP already makes over Salesforce for a project (a candidate, or every project on a full-sweep day),
  it compares what it read with the CSM copy it has, with **no extra Salesforce call**, and posts one
  synthetic event `{eventType: "UPDATED", entity, referenceId}` per drifted record to entity-service's
  existing `POST /salesforce/events` (`entity.Client.PostSalesforceEvent`), whose ingest re-fetches the
  record and upserts it behind its stale-version guard. Compared: the project's start and end dates
  (`Project__c`, the project's Salesforce id), the account's partner flag (`Account`, the Salesforce account
  id), and each invoice's due, paid and invoice date by Salesforce id, an invoice missing from the copy
  counting as drifted (`Invoice__c`; entity-service ingests its opportunity inline). Anything else is
  ignored. It runs after the decision (the invoice part) and never changes it; a failed post is logged
  once (WARN) and ignored, never a project failure, never against the cap; a dry run posts nothing and only
  counts; a project the filters skip or screening leaves out is never compared; one event per record per
  run, at most `ACP_REPAIR_MAX_EVENTS` a run (over the bound: counted, not posted); one INFO per run with
  counts by entity (`compared`, `drifted`, `posted`, `failed`, `overCap`), no names or ids. The copy of
  invoices is the same one-off listing screening reads (`copySnapshot`), read lazily on a full-sweep day.
  entity-service acts on the events only for the families it has ingest enabled for
  (`CSM_MIGRATION_SALESFORCE_{ACCOUNT,PROJECT,OPPORTUNITY}_INGEST_ENABLED`); otherwise it acknowledges and
  ignores them (204). The route has no per-route check, so an M2M client works (`routes.go`
  `POST /salesforce/events`, `HandleEvent` never calls `ResolveScope`). Not repaired, because the copy
  cannot be matched or read: the opportunity's stage and EULA and link existence (CSM's rows carry no
  Salesforce id), the account's status and primary partner (CSM's account read does not return them).
- **Running without sales-entity-service reads (`ACP_SALES_ENTITY_READS`, `on` default, `off`).** With `off`
  ACP makes **no** sales-entity-service read (project, customer, contacts, linked opportunities, opportunities,
  invoices) and decides only from CSM's copy through entity-service (`sweep.CSMOnlyDetails`, the CSM client's
  existing reads: project dates and account, `GET /accounts/{id}` for the people and `hasPrimaryPartner`,
  project and account contacts, links, opportunities, invoices). The account life cycle is not in any
  account read, so the Customer accounts are listed once per run (`POST /accounts/search`,
  `filters.lifeCycle=Customer`, exact match; `csmOnlyDetails.prepare`): an account outside the list is "not
  Customer" (`ProjectsFilteredStatus`), a project with no account has no status (`ProjectsFilteredNoStatus`),
  and a list that cannot be read in full (error, page cap, fewer distinct accounts than reported) stops the
  run before anything is evaluated, fail closed. Primary-partner presence is entity-service's approximation
  (any partner link in `account_relationship`; no "primary" marker), which can only make a suspend date
  later, never earlier. **There is no live confirmation: the decision is only as good as the CSM copy**, so a
  stale invoice, end date or partner flag can cause a wrong notice or suspension. Screening, the weekly
  full sweep and the repair are off in this mode (nothing live to compare), logged at startup. The filters
  keep working from the CSM data. The `State__c` write of a suspension is a write and stays: the
  `ACP_SALES_ENTITY_*` settings are required for a real run (startup error if missing) and not for a dry
  run, where no sales-entity-service client is built at all. `acp.Clients.SalesEntity` is an interface so a
  test can prove a whole run makes zero reads and exactly one `State__c` write.
- **Selection filter.** The legacy process evaluated only some projects. A project is read and skipped
  (never a failure, never counted against `ACP_DAILY_LIMIT`, one INFO line with the counts, no names) when:
  - its `suspensionProcessOverridden` flag is true (`Result.ProjectsFilteredOverridden`): the legacy
    selection never evaluated such a project. The flag is on the CSM project record (set by the data sync or
    directly in the database) and entity-service returns it on `GET /projects/{id}` and
    `POST /projects/search`, always present, default false. ACP reads it from the fresh re-read, the
    record it decides from. **A response without the flag is skipped too** (fail closed, counted in
    `ProjectsFilteredOverrideUnknown`, with a WARN saying entity-service did not return it), because an
    entity-service that predates the field would otherwise put every exempted project back into the run.
    **Deploy order: entity-service with the field (and its migration) before this task runs**, else every
    project is skipped as unknown: safe, and visible in the count and the WARN;
  - its `subscriptionType` is in the excluded list (`skipIneligible`, `Result.ProjectsFiltered`; decided
    from the project read, before the Salesforce read). The list is `ACP_EXCLUDED_PROJECT_TYPES`, a
    comma-separated list of entity-service `SubscriptionType` values (trimmed, lowercased, blanks and
    duplicates dropped). **Unset** (variable absent) is the default `evaluation_subscription`,
    `cloud_support`, `cloud_evaluation_support`, `internal`. **Set but empty** (or only spaces and commas)
    excludes no type. An entry that is not a known `SubscriptionType` value refuses to start, naming it
    (`sweep.ParseExcludedProjectTypes`; the known list is a copy of the enum, since this is a separate Go
    module). A `ACP_TEST_PROJECT_ID` run uses the same list. The active list is on the "starting" line
    and on the skip-counts line (`excludedProjectTypes`);
  - its account's status is not `Customer`, trimmed and case-insensitive (`Result.ProjectsFilteredStatus`).
    The status is the sales-entity `/customer-search` row's `status` (`salesentity.Customer.Status`; the
    live `isRealTime` query ACP uses selects the account status field), which is what CSM's account life
    cycle mirrors. **A missing or empty status is skipped too** (fail closed, counted separately in
    `ProjectsFilteredNoStatus`), since the legacy selection required Customer; a project with no linked
    account is the same case. Applies only when the details come from Salesforce, as they do in a real run;
  - its account is itself a partner (`accountClassification == "Partner"`, `Result.ProjectsFilteredPartner`):
    both cascades are skipped. This is not `hasPrimaryPartner` (a customer that has a partner), which the
    invoice cascade still handles with its grace-period rule. The invoice cascade's own
    `isPartner && !hasPrimaryPartner` rule is kept and tested but a partner account is now skipped before
    the cascades, so Run no longer reaches it.

  The account filters run after the details are read (`skipByAccount`, in `evaluate`), so they apply to a
  scoped `ACP_TEST_PROJECT_ID` run as well, and an `ACP_TEST_PROJECT_ID` project that is a Prospect or a
  partner is skipped, not tested. The flag and project-type checks run on the re-read project, before the
  Salesforce read. `ACP_EXCLUDED_PROJECT_IDS` stays as the manual per-project exclusion (no flag needed).
  One difference remains: the legacy process evaluated Open and Restricted projects; the list here asks
  for Open only.
- **Parity with the previous process (checked 2026-11, rule tests updated).** The date itself is still the
  7-day window: a project is suspended the day AFTER its end date or invoice due date (`daysRemaining < 0`
  in `closure.decideFromDaysRemaining`, shared by both tracks, which the previous process counted alike).
  A customer contact's email must match `^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$` as stored
  (`recipients.validEmail`, both tiers); a malformed one counts as no address, so its tier falls through.
  Checked and already matching, no change: partner accounts are never selected by the previous process either
  (a customer with a primary partner is, and keeps the grace-period rule); the four excluded project types are
  the same set; its internal-account special case never applies, since that account has no `Customer` status
  and is filtered by the status rule above. entity-service's reopen copy still reads "reopen only above 0
  days" (`acpDaysBetween`'s comment): that is safe (a project is never suspended on day 0 now) but is
  conservative by one day for a paid project.
- **Before the first real run**, run once with `ACP_DRY_RUN=false` scoped to the test project
  (`ACP_TEST_PROJECT_ID`, a `debug` list) and read the project back from CSM and Salesforce: its
  `suspensionProcessState` and closure state must have changed. A 200 from the PATCH is not proof
  (this component calls entity-service directly, not through csm-integration-service as the
  standalone service did, so its write path is new).
- **Weekends.** The schedule is weekdays only, and the handler also succeeds without doing anything
  on a Colombo Saturday or Sunday, for a retry that lands there, logging a WARN that says the run
  did nothing. Monday's run catches up: windows and suspension are thresholds. A tryout runs
  anyway.
- **Fresh read.** The open projects are all listed first, then each one is read again from CSM
  (`GetProject`) right before it is decided: by the last project the listing is as old as the
  run, and every record write sends the whole `suspensionProcessState` rebuilt from what was read,
  so deciding from the listing could undo a change made since (entity-service's reopen, say). CSM
  reads its own database, so the re-read sees every committed write. The write itself is not
  conditional: entity-service has no version check on `PATCH /projects/{id}`.
- **Failures.** A failed project never stops the others, with one exception: a CSM write failure
  every project would hit (401/403, 429, 5xx, or no response; `writesFailingError` in
  `sweep/writer.go`) stops the run. Notices go out before they are recorded, so carrying on would
  send every remaining due notice unrecorded and the next run would send them all again. A project
  whose own record is unusable (no Salesforce id, one Salesforce does not have, a date that does
  not parse; `dataError`) is **skipped** with a WARN and does not fail the run: no retry can fix
  it, and failing would retry and alert every weekday until someone fixed the record. Any other
  failure makes the run return an error, so the engine alerts and retries. The error names the
  run id and at most 20 failed project ids, never their errors (they can carry customer data); the
  log has each one. `RetryBackoff` is **4 hours** and **`MaxAttempts` is 2** (one retry a day,
  `registry.Task.MaxAttempts`): a retry repeats nothing already recorded in CSM, except a notice
  whose email went out while its CSM record failed, which is sent again, so the rest waits for the
  next weekday's run.
- **A write is tried before every notice** (`probeRecordWrite`, `CheckRecordWritable`): the project's
  `suspensionProcessState` is written back unchanged (`{}` when it has none). If CSM refuses it for
  the project's own reason (400, 404, 409, 422), nothing is sent and the project is skipped as a
  `dataError`, on every run until its record is fixed. Without it, a project whose record CSM
  refuses would get the same notice every weekday, sent and never recorded (PR #3126 review). A
  refusal every project would get stops the run before the first notice. The cost is one extra CSM
  write per notice.

## Product discussion reports

`productdiscussionscan.Send`, registered as **`product_discussion_weekly_report`** (`30 3 * * 1`, Monday 09:00 IST)
and **`product_discussion_monthly_report`** (`30 3 1 * *`, the 1st 09:00 IST) by `productDiscussionReportTasks`
(cmd/server/product_discussion_reports.go), **only when `PRODUCT_DISCUSSION_REPORTS_ENABLED=true`**. Data comes from
entity-service (`internal/productdiscussionreport`): `GET /reports/product-discussions?period=week|month&date=YYYY-MM-DD&products=a,b`
and `GET /reports/product-discussions/recipients` (`{"leads":[{"email","productNames"}]}`); all metrics are
computed there, this component only renders (`notify.RenderProductDiscussionReport`).

- The period is derived from the engine's period key (`schedule.PeriodFromContext`; `Options.Anchor` is the
  fallback outside the engine), in Asia/Kolkata: weekly sends `date` = the Monday of the week before the
  anchor's week, monthly the 1st of the previous month. A retry passes the same date.
- Audiences: the task's `SUB_CRON_RECIPIENTS` `to`/`cc` get the all-products report (skipped when `to` is
  empty, the leads are still mailed); each lead gets a report filtered to their products, `to` = the lead
  only (a lead who is also in `to` gets both). Everything goes through `notify.ForReport(..., debugFor(task))`
  and `ALERTS_ENABLED`. One audience failing does not stop the others. Every failure (network, timeout, any 4xx or 5xx from
  entity-service or the email service, a failed send, a
  response whose `products` echo is not the requested filter) is joined and returned after all audiences were
  attempted, so the engine retries and alerts `ALERT_RECIPIENTS`; failures are logged without addresses. Known cost:
  a retry re-mails the audiences already sent in the failed run. A lead with no product names, or with a product name
  containing a comma, is a lasting data problem: logged and skipped, not returned, so it does not re-mail everyone on
  every run. Only a 404 from entity-service on the report or
  recipients route (git internals off) is logged and returns nil; an email-service error, a 404 included
  (`sendError`), is never read as "feature off".
- `MaxAttempts` is 2, and a retry re-sends the audiences that had already succeeded (no memory).
- The `products` filter is comma-separated, so a product name containing a comma is refused for that lead
  (logged and skipped, never a different filter). The recipients are in `regressionTasksWithRecipients` for the
  EMAIL_BASE_URL startup check; `registry.Task.To/Cc` stay empty so failures alert `ALERT_RECIPIENTS` only.
- `PRODUCT_DISCUSSION_REPORT_LINK_BASE_URL` (optional, https): dashboard `{base}/dashboard/product-discussions`, case
  `{base}/cases/{caseId}`; unset means plain text.
- Lead addresses come from entity-service data nothing here reviews, and the mail carries case numbers and subjects, so a
  lead is mailed only at an address in `PRODUCT_DISCUSSION_REPORT_LEAD_DOMAINS` (comma-separated, each starting with `@`,
  matched as a suffix of a single-`@` address; unset = `@wso2.com`; a malformed entry refuses to start). A lead outside
  them is skipped and logged by count only, not returned (a lasting data problem).
- Both tasks are in `reportTaskNames()` (run-now `--recipients`/`--cc`); the startup check expects them only
  when the flag is on (`reportTaskNamesFor`).

## Product discussion reconcile

`productdiscussions.RunReconcile`, registered as **`product_discussion_reconcile`** (default `0 * * * *`, hourly;
override via `SUB_CRON_SCHEDULES`), drives entity-service's reconciliation of the product discussions linked to
GitHub (git internals): `POST /product-work-items/reconcile`, `{cursor, limit: 200}`, call after call from the
start while the answer says `more`, following `nextCursor`. entity-service reads each product's tracking
board, corrects the linked issues' title, labels, state and board status (writing the missed status
changes as events), refreshes the linked issues a board no longer lists, recovers missed board moves and inaccessible links,
and records the first reply; see its CLAUDE.md, "Product discussions". This
task decides nothing itself. **Off unless `PRODUCT_DISCUSSION_RECONCILE_ENABLED=true`** (parsed by
`envBool`; an unparseable value keeps the default, off, so the feature arrives with configuration only), and it needs entity-service with
`GIT_INTERNALS_ENABLED=true` and an engineering entity URL, and this client's id in `M2M_CLIENT_IDS`. When
entity-service has the feature off the route is not registered and the first call answers 404: the run logs
a warning (404 from entity-service, with the request path and the base URL's host, never its credentials) and succeeds, with
no alert. Only a 404 on the first call is treated so; any other status, or a 404 later in a run, fails it.

- **Single-flight by a deadline.** The engine does not stop a new period's run starting beside a still-running
  one, so each run ends before the next slot: its deadline is the schedule's next firing after the run's
  period (`schedule.PeriodFromContext`; a `--run-now` has none and uses the clock, skipping a slot closer than
  a call plus the margin) minus 1 minute. No call and no rate-limit wait is started that could reach past it
  (the 2-minute call timeout counts); a run that gets there fails with the position it reached and alerts.
- **Stale-claim cap.** The ledger treats a claim as orphaned after 2 x `DRIVER_INTERVAL`, so a later tick could
  re-claim the period while the run still goes; the deadline is therefore the earlier of the next slot - 1 minute
  and claim + 2 x `DRIVER_INTERVAL` - 1 minute (`engine.StaleClaimAfter`).
- **Schedule check at startup.** A `SUB_CRON_SCHEDULES` override whose firings are at most a call plus the margin
  (3 minutes) apart refuses to start (`productdiscussions.CheckSchedule`): every run would fail at its first call. A
  wider gap is accepted: a run starts at the first driver tick after its firing, so one can still fail when that tick
  lands within 3 minutes of the next firing (with a fixed trigger phase, every run of that schedule would).
- **No retry.** `MaxAttempts` is 1: a failed or cut-short run is not retried. The next hourly run starts from
  the beginning and does the same work (a retry could also overlap it).
- **Registered last** in the tick (after the short, bounded redelivery task): a run can take most of an hour, and a tick's tasks run one after another,
  so it does not delay the others of the same tick. A run occupies the process until its deadline, so tasks due in
  later ticks of the same hour wait when `DRIVER_INTERVAL` is shorter than 1 hour.
- A call that answers `retryAfterSeconds` (GitHub rate limit through the engineering entity): up to 900 s
  is waited out (the wait respects the run's context) and the run continues from the returned cursor, at
  most 3 waits a run, and only when the wait and the next call fit before the deadline. Otherwise the run
  returns an error naming the board/cursor reached and the items checked. The per-call HTTP timeout is
  2 minutes, above entity-service's default `REQUEST_TIMEOUT` of 60 s.
- entity-service answers 409 `reconcile_in_progress` when another reconcile call is running; that fails the run.
- A run in which boards or issues failed (`failed` summed over the calls) returns an error (entity-service's
  log names each one). A call error, a call that makes no progress (`more` with a cursor that did not move)
  or more than 5,000 calls also fail the run.
- The response may carry `commandsFailed`, `commandsStuck` and `linksNeedingAttention` (running totals of
  write-back commands, absent = 0; decoded tolerantly). They are read from the LAST response of the run, and
  any non-zero value fails the run like `failed > 0` (same alert path); the error names each non-zero count in
  words (portal actions not delivered to GitHub, waiting more than 2 hours, linked issues needing attention).
- The `finished` log line carries `boards`, `itemsChecked`, `linksUpdated`, `statusEventsWritten`,
  `notOnBoard`, `failed`, `commentsChecked`, `firstResponsesSet`, `linksRecovered`,
  `statusHistoriesChecked`, `statusEventsRecovered`, `creationsRecovered`, `creationsAbandoned` (all summed over
  the calls; absent = 0, no alerting), and the three last-response counts above.
- Calls entity-service with the shared `OAUTH2_*` client through `acp/entity`, 2-minute timeout per call
  (entity-service stops short of its own request deadline and answers with a cursor).
- There is no backfill task: the one-off backfill of existing issues is an operator's tool (entity-service
  `POST /product-work-items/backfill`, see its CLAUDE.md).

## Product discussion webhook redelivery

`productdiscussions.RunWebhookRedelivery` (internal/productdiscussions/redelivery.go), registered as
**`product_discussion_webhook_redelivery`** (default `50 * * * *`, override via `SUB_CRON_SCHEDULES`) **only when
`PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED=true`** (default `false`). One call of entity-service
`POST /product-work-items/webhook-redeliveries` (no body, same client as the reconcile; timeout the smaller of 2 minutes and the stale-claim window, 2 x `DRIVER_INTERVAL`, less the reconcile's 1-minute margin) that
redelivers failed GitHub webhook deliveries. Answer `{"checked","redelivered","skipped","failed"}` or
`{"skipped":"not_configured"}` (`skipped` is a string there, so it is decoded raw by its first byte: absent or
`null` = 0, a number = that count, exactly `"not_configured"` = log and succeed, any other string fails the run
quoting it). A 404 (feature off in entity-service; logged as a warning with path and host) and `not_configured`
succeed with no alert; `failed > 0` fails the run naming the counts (engine alert path); any other error fails it. `MaxAttempts` 1: the next hourly run does the work again.
The answer may also carry `givenUp` (events that already had three redelivery attempts and are no longer retried;
absent = 0): it never fails the run on its own, but when it is above 0 and the run otherwise succeeded one WARN line
"N webhook deliveries were given up after three redelivery attempts" is logged. Counts (including `givenUp`) are logged on success.

## Product discussion SLA snapshot

`productdiscussions.RunSLASnapshot` (internal/productdiscussions/slasnapshot.go), registered as
**`product_discussion_sla_snapshot`** (default `25 18 * * *`, 23:55 Asia/Kolkata every day; written in UTC
because schedules are read in the process's own time zone, TZ=UTC caveat as above; override via
`SUB_CRON_SCHEDULES`), **off unless `PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED=true`** (`envBool`). One call of
entity-service `POST /product-work-items/sla-snapshots?date=YYYY-MM-DD` (no body, same client as the reconcile, 2-minute
timeout) that stores the day's SLA snapshot of open product discussions for the product-lead dashboard's
trends. Answer `{"snapshotDate","written","deleted"}`, logged on success. A 404 (feature off in entity-service)
is logged as a warning with path and host and succeeds, as in the reconcile; any other status, a transport
error or an unreadable answer fails the run (engine alert). `MaxAttempts` 1: tomorrow's run takes the next
snapshot. Needs entity-service with `GIT_INTERNALS_ENABLED=true` and this client's id in `M2M_CLIENT_IDS`.

- **Day label.** With the default hourly `DRIVER_INTERVAL` the 18:25 UTC firing is executed at the next tick
  (19:00 UTC, 00:30 IST), after IST midnight. The call therefore sends `date`: the Asia/Kolkata calendar
  date of the run's period (`schedule.PeriodFromContext`, the scheduled firing instant; the current time
  for a `--run-now`, which has none), so that run labels the snapshot with the scheduled day. entity-service
  accepts today or yesterday (Asia/Kolkata); an older date (a run delayed by more than a day) is a 400,
  which fails the run and alerts.
- **Registered before the reconcile** (next to the short redelivery task), so a long reconcile in the same tick cannot delay it.

## ACP reopen check

`acp.RunReopenCheck`, registered as **`acp_reopen_check`** (default `30 3 * * *`, 09:00 Colombo every
day, half an hour before `acp_closure`; TZ=UTC caveat as above), drives entity-service's daily safety
net for ACP suspensions: `POST /acp/reopen-check`, `{cursor, limit: 5}`, page after page while
the answer says `more` (a page short of time stops early, after at least one project, with `more`
set). entity-service checks every project ACP's record still shows suspended,
reopens the ones whose renewal or payment an event missed, and finishes a project a person set back
to Open (Salesforce Open, the "Back to Open state" email). A project an admin set to Open with the
portal's "Edit closure state" dialog (overall state only, the track still suspended) is reopened
once renewed or paid; one set by hand to anything else is left alone. See its CLAUDE.md, "ACP reopen". This task
decides nothing itself. **Off unless `ACP_REOPEN_CHECK_ENABLED=true`**, and it needs entity-service
with `CSM_ACP_REOPEN_ENABLED=true` (the route is not registered otherwise: the run fails with a 404
and alerts). Whether anything is written is entity-service's `CSM_ACP_REOPEN_DRY_RUN`, so after that
is switched off the next run reopens everything that was only logged as "would reopen" during the
dry run. Independent of `ACP_ENABLED`.

**Turn it on together with entity-service's live reopen.** `ACP_REOPEN_CHECK_ENABLED=true` here and
`CSM_ACP_REOPEN_ENABLED=true` with `CSM_ACP_REOPEN_DRY_RUN=false` in entity-service are a pair. With
entity-service's reopen live and this off, a reopen that fails past Service Bus's redeliveries is never
retried, and a project set back to Open by hand is never finished. With this on and entity-service's
reopen off, every run fails with a 404 (or a 403 if this client is not in `M2M_CLIENT_IDS`).

- **Runs before `acp_closure`**: registered first, so a tick that covers both (the driver late, or a
  restart after 04:00 UTC) still reopens a project before `acp_closure` could send it a reminder.
- Calls entity-service with the shared `OAUTH2_*` client (its id in entity-service's
  `M2M_CLIENT_IDS`, as for ACP), with a 2-minute timeout per page.
- A run in which a project failed returns an error naming at most 20 project ids (the errors are in
  entity-service's log); retried after 4 hours, like `acp_closure`, and at most once a day
  (`MaxAttempts` 2), so a failure that lasts (entity-service's reopen not on yet) alerts twice a day,
  not five times; the next day's run catches up. A page error, a page that makes no progress, or more
  than 2,000 pages stops the run with an error.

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

## PLG signups from Moesif

**`plg_moesif_sync`** (default `*/15 * * * *`) lands WSO2 Cloud signups in the PLG portal. Moesif is the
source of truth: a registration event (`metadata.initiating_product`, once per signup) becomes one
registration, by company id, user id and product (the entry product),
posted to entity-service's `POST /plg/registrations/ingest`. entity-service maps the product name to a
portal product. The subscription events a signup also emits (one per product) are not read by default, so
each organisation gets one registration; add `cloud-core.billing.select-subscription-plan` to
`PLG_MOESIF_SYNC_EVENTS` to read them. The Overview's charts (trend, entry product, UTM campaign, email,
qualification, qualified by UTM campaign) count each organisation once, by its earliest registration; the seventh, Organisations by Activated Product, counts the activation time below. The API's
summary total, registrations by product, lifecycle stage and subscription mix count registrations
(pairings), so they also include pairings earlier syncs stored from subscription events until those are cleared. **Off unless `PLG_MOESIF_SYNC_ENABLED=true`**; `MOESIF_API_KEY` is then required.

- **Window, not a cursor.** Each run reads the last `PLG_MOESIF_SYNC_WINDOW_MINUTES` (default 2 ×
  `DRIVER_INTERVAL`, at least 2 hours) of events, ending now. Ingest is idempotent, so the overlap only
  refreshes what is stored, and a failed or superseded period is covered by the next run as long as the
  outage is shorter than the window. The handler reads the wall clock, not the period start. Startup
  refuses a window shorter than the schedule's longest gap between runs plus `DRIVER_INTERVAL`
  (`schedule.LongestGap`), since events in between would never be read, and a schedule limited to
  certain days of the month, months or years, whose gaps an eight-day sample cannot bound.
- **Country.** Read from the event's `request.geo_ip.country_name` (the country's name; the geo object also holds the IP address and coordinates, which are never requested) and sent as `countryName`; entity-service stores it on the organisation, and the first country stored is kept: an event with none leaves it as it is, and a later event (a subscription event, say) never replaces it.
- **Failures.** An event with no company id or product, or one entity-service rejects, is recorded in
  `plg_ingest_failure` under its Moesif event id, by ids only; entity-service keeps one open row per
  event id (a partial unique index, migration 0288), so later runs do not repeat it. Neither fails the
  run, but a failure that cannot be recorded does, after every other failure was attempted. Moesif or entity-service unreachable,
  or a window larger than `PLG_MOESIF_SYNC_MAX_PAGES` pages, fails it (retried and alerted as usual).
- **Visit and UTM metadata.** Each registration also carries the event's `utm_source` / `utm_medium` /
  `utm_campaign` (the landing URL of the visit that led to the signup), `initial_utm_*` (the first visit,
  kept across visits only with Targeting cookie consent), `referring_domain`, `initial_referring_domain`,
  `sign_in_method` and `preferred_language`, read from `metadata.<name>` (`PLG_MOESIF_SYNC_METADATA_PREFIX`,
  `-` for top-level fields) and sent as `metadata`; entity-service stores them per pairing.
- **Personal data.** Only time, action, user id, company id, the product fields and that marketing
  metadata (no names or emails) are requested from Moesif; names and emails are never read. `internal/moesif` never logs or returns a response body.
- **`internal/moesif`** is the shared Management API client (event search with `search_after` paging, sorted on `request.time` then `_id` so same-millisecond events are not skipped at a page edge).
  Later Moesif sub-crons (activity data) reuse it and `MOESIF_API_KEY`; keep their runs bounded, since
  sub-crons run one after another.

## PLG registration validation

**`plg_registration_validation`** (default `20 * * * *`) fills each product's registration playbook from
its Moesif activity. **Off unless `PLG_REGISTRATION_VALIDATION_ENABLED=true`**, and a dry run (derive and
log, write nothing) until `PLG_REGISTRATION_VALIDATION_DRY_RUN=false`. A registration
is the entry product (`WSO2_CLOUD`, `AGENT_PLATFORM`, `IAM`, `API_PLATFORM` or `INTEGRATION_PLATFORM`, all five by
default) and is checked against **every** platform, not only its own, so a Cloud signup, which has no platform of
its own, is validated by its work on any of them. `plgvalidation.Platforms` lists the Moesif `metadata.platform`
values read: `Agent Manager`, `Identity Platform`, `API Platform`, `Integration Platform`. Each product needs an
active registration playbook in entity-service, or it is skipped with a warning. Every
product's action is read from the event's `action_name` (`plgvalidation.ActionField`), the one property
populated in all of them: `amp.console.onboarding.wizard-step-viewed` (Agent Manager),
`identity-platform.organization.overview-view`, `apip.admin.landing-page-open`,
`integration-platform.console.navigation.page-view`.

- **Each run**: `POST /plg/registrations/validation-queue` lists the product's REGISTRATION pairings signed
  up within `WINDOW_HOURS` (12) plus `GRACE_HOURS` (24); Moesif is read for 50 companies per query
  (company id, time and `action_name` only); `internal/plgactivity` counts the user's actions in the first
  `WINDOW_HOURS` after signup; one `PUT /plg/pairings/{id}/registration-validation` per pairing writes the
  summary and values. entity-service attaches the playbook, never overwrites an engineer's value, and
  closes and abandons the pairing when the outcome is EXCLUDED. This client's id must be in
  entity-service's `M2M_CLIENT_IDS`.
- **Rules**: the onboarding tasks are not derived, they are left to the engineer.
  An action is any platform action, deletions and page views included (the dotted names above count; an
  action starting `cloud-core.` is an account event and does not); `registered-gateway` and
  `rotated-gateway-token` are not (the platform emits them minutes after signup), nor are account events
  such as `Select Subscription Plan`. `ELIGIBLE_ACTIONS` (10) or more is ELIGIBLE and HIGH;
  `MODERATE_ACTIONS` (5) or more is MODERATE, fewer LOW, none NONE, all MONITOR. A CORPORATE email is
  ELIGIBLE; INTERNAL or DISPOSABLE is EXCLUDED.
- **Email classification**, when the pairing has none or UNKNOWN: the owner's email is read from the
  Cloud Directory API (`CLOUD_API_*`), kept in memory only, and reduced to its domain and a role-mailbox
  flag (`admin@`, `test+1@`). Only the domain goes to the CSM AI service's
  `POST /ai/email-domains/classify`; a PERSONAL domain with a role mailbox becomes DISPOSABLE. A Directory
  or AI failure leaves it unset for the next run. Off, with a warning at start, unless
  `CSM_AI_SERVICE_BASE_URL` and `CLOUD_API_BASE_URL` are both set. Never log the email or the domain. Each run's "done" line counts the Directory reads it made (`classifyAttempts`).
- **Queue order**: pairings never validated come first, then the least recently validated, so a
  queue over `QueueLimit` (1000) cannot starve the same pairings every run.
- **Stale exclusions**: entity-service abandons only when the classification the run will hold still
  excludes (an engineer may have changed it since the queue was read). Otherwise it writes nothing and
  answers `stale`; the job counts it and the next run decides again. A zero `WINDOW_HOURS` fails the run.
- **Failures**: Moesif or the queue failing fails the run. A failed write is logged and the others go
  on; the run then fails naming at most 10 pairing ids. A product without an active registration
  playbook is skipped with a warning.

## PLG signups from Moesif

**`plg_moesif_sync`** (default `*/15 * * * *`) lands WSO2 Cloud signups in the PLG portal. Moesif is the
source of truth: a registration event (`metadata.initiating_product`, once per signup) becomes one
registration, by company id, user id and product (the entry product),
posted to entity-service's `POST /plg/registrations/ingest`. entity-service maps the product name to a
portal product. The subscription events a signup also emits (one per product) are not read by default, so
each organisation gets one registration; add `cloud-core.billing.select-subscription-plan` to
`PLG_MOESIF_SYNC_EVENTS` to read them. The six Overview charts (trend, entry product, UTM, email,
qualification, qualified by UTM) count each organisation once, by its earliest registration. The API's
summary total, registrations by product, lifecycle stage and subscription mix count registrations
(pairings), so they also include pairings earlier syncs stored from subscription events until those are cleared. **Off unless `PLG_MOESIF_SYNC_ENABLED=true`**; `MOESIF_API_KEY` is then required.

- **Window, not a cursor.** Each run reads the last `PLG_MOESIF_SYNC_WINDOW_MINUTES` (default 2 ×
  `DRIVER_INTERVAL`, at least 2 hours) of events, ending now. Ingest is idempotent, so the overlap only
  refreshes what is stored, and a failed or superseded period is covered by the next run as long as the
  outage is shorter than the window. The handler reads the wall clock, not the period start. Startup
  refuses a window shorter than the schedule's longest gap between runs plus `DRIVER_INTERVAL`
  (`schedule.LongestGap`), since events in between would never be read, and a schedule limited to
  certain days of the month, months or years, whose gaps an eight-day sample cannot bound.
- **Failures.** An event with no company id or product, or one entity-service rejects, is recorded in
  `plg_ingest_failure` under its Moesif event id, by ids only; entity-service keeps one open row per
  event id (a partial unique index, migration 0288), so later runs do not repeat it. Neither fails the
  run, but a failure that cannot be recorded does, after every other failure was attempted. Moesif or entity-service unreachable,
  or a window larger than `PLG_MOESIF_SYNC_MAX_PAGES` pages, fails it (retried and alerted as usual).
- **Activations (`plg_product_activation`; optional, `PLG_MOESIF_SYNC_ACTIVATION_ENABLED=true`, off by default, needs the sync enabled).** Its own
  task, **weekly by default** (`0 3 * * 1`, `plgsignups.DefaultActivationSchedule`; override with `SUB_CRON_SCHEDULES`; `--run-now=plg_product_activation`
  runs it on demand), not part of the 15-minute sync: it reads the whole trial every run, so it needs no more often. It adds a product to an
  organisation the first time its console is opened, and records when (entity-service's `plg_org_platform.activated_on`, which the Overview's activations chart counts). It does **not** read every console event: one Moesif aggregation
  (`moesif.Client.FirstSeen`: the events of `PLG_MOESIF_SYNC_ACTIVATION_EVENTS`, grouped by `metadata.platform` and `company_id`, with the
  minimum `request.time`) returns one row, the earliest event, per organisation and product. The default events are the Agent Manager and
  Integration Platform `*.console.session.start`, the Identity Platform `*.organization.overview-view` under both its `iam-platform` and
  `identity-platform` prefixes, and the API Platform's `apip.admin.landing-page-open` (its admin console's landing page). The product comes from the event's **`metadata.platform`** display name, mapped by
  `PLG_MOESIF_SYNC_PLATFORM_PRODUCTS` (case-insensitive; the defaults cover all four, API Platform included). Setting `PLG_MOESIF_SYNC_ACTIVATION_EVENTS` replaces the default list, so a deployment that sets it must add `apip.admin.landing-page-open` itself. Each row is sent with `existingOrganizationOnly`, with **no user and no
  metadata** (whoever opened a console is not necessarily the owner), and an activation never creates an organisation: entity-service
  answers `skipped` for an unknown company. **A product that already has its pairing** (its entry product, or one an earlier activation added) is not added again: entity-service only records `activated_on` on it (status `updated`), and only ever earlier, so a repeat or an older event changes nothing (`unchanged`) and an activation is done once; a new product adds a pairing in Registration (shown in New Registrations), up to a week after the
  console was opened, with the first event's time as its registration time. **The trial bounds it:** registering gives access to every product
  for `PLG_MOESIF_SYNC_ACTIVATION_TRIAL_DAYS` (30), then access is read-only and nothing can be activated. So the read looks back that many days,
  and each activation carries `activationTrialDays`; entity-service answers `expired` for an event later than the organisation's registration
  plus that (checked on the time it would store, after its clamps), so a read-only visit after the trial never activates anything. There is no cursor, so startup refuses a trial shorter than the
  schedule's longest gap plus `DRIVER_INTERVAL` (a missed run would lose activations; a week is far inside 30 days, so one missed run is covered).
  **Backfill.** The read looks back over the trial, so activations from before the task ran are missed unless one run reads further: set `PLG_MOESIF_SYNC_ACTIVATION_BACKFILL_FROM=YYYY-MM-DD` (the oldest PLG registration; the earliest event Moesif still keeps bounds it) and run `--run-now=plg_product_activation`, then unset it (a malformed date refuses to start; startup warns while it is set). The read still returns each organisation's earliest event, and entity-service still ignores one later than that organisation's own trial, so an organisation that activated in its trial is dated correctly however long ago; nothing is lost by repeating it. Raise `PLG_MOESIF_SYNC_ACTIVATION_MAX_ORGANISATIONS` for it: a product over the cap fails the run after sending what it read. The "done" line counts `activated` (a product added or its time recorded), `alreadyMarked`, `skippedNotRegistered` and `afterTheTrial`; an unmapped platform is warned about by name. A
  product with more organisations in the window than `PLG_MOESIF_SYNC_ACTIVATION_MAX_ORGANISATIONS` (5000), or more than 100 distinct platform names in it, fails the run after sending what it read (Moesif reports the cut-off groups, so a configured product is never silently skipped). A pairing an activation adds is validated like any other (the entity-service queue also reaches recently stored rows).
- **Visit and UTM metadata.** Each registration also carries the event's `utm_source` / `utm_medium` /
  `utm_campaign` (the landing URL of the visit that led to the signup), `initial_utm_*` (the first visit,
  kept across visits only with Targeting cookie consent), `referring_domain`, `initial_referring_domain`,
  `sign_in_method`, `preferred_language` and `region`, read from `metadata.<name>` (`PLG_MOESIF_SYNC_METADATA_PREFIX`,
  `-` for top-level fields) and sent as `metadata`; entity-service stores them per pairing.
- **Personal data.** Only time, action, user id, company id, the product fields and that marketing
  metadata (no names or emails) are requested from Moesif; names and emails are never read. `internal/moesif` never logs or returns a response body.
- **`internal/moesif`** is the shared Management API client (event search with `search_after` paging, sorted on `request.time` then `_id` so same-millisecond events are not skipped at a page edge).
  Later Moesif sub-crons (activity data) reuse it and `MOESIF_API_KEY`; keep their runs bounded, since
  sub-crons run one after another.

## Weekly PLG overview report

`internal/plgoverview.SendReport`, registered as **`plg_overview_report`**, mails the PLG Overview's charts for the
last week and a table of the corporate, eligible registrations in it. **Off unless `PLG_OVERVIEW_REPORT_ENABLED=true`**
(default false); its audience is only its own `SUB_CRON_RECIPIENTS` entry (`{"plg_overview_report": {"to": [...], "cc": [...]}}`),
unrelated to `ALERT_RECIPIENTS`, and with no `to` (or `ALERTS_ENABLED=false`) it sends nothing and succeeds. It needs the shared `OAUTH2_*`
client in entity-service's `M2M_CLIENT_IDS`, and entity-service with `POST /plg/analytics/eligible-corporate-registrations`
(deploy it first: against an older one the run fails with a 404 and alerts).

- **When.** Default `30 3 * * 1`: Monday 09:00 Colombo (03:30 UTC), after the activation task's 03:00 run so the week's
  activations are in. Cron is read in the container's time zone (`TZ=UTC`, as for every task), and the schedule is
  changed by `SUB_CRON_SCHEDULES` (`{"plg_overview_report": "<cron>"}`) without a code change.
- **Period.** The `PLG_OVERVIEW_REPORT_DAYS` (default 7) days before the run's date, up to now, so a Monday run covers the
  week since the last one with a few hours' overlap and never a gap. Both reads take the same `from`. The period's end is the run's claimed period (`schedule.PeriodFromContext`), not the clock, so a late retry still covers the days it was due for; both reads then also send `to` (the day after the period's date, which entity-service reads as that midnight) so nothing registered after the period's day is in it (the trend drops the extra day entity-service buckets for that `to`). The Registrations headline is the dashboard summary's total (the trend leaves out registrations with no region); a cancelled run stops before the next owner lookup.
- **Body: HTML with the charts as inline images, no file attached.** A one-line description of the report (its period), then two headline tiles (registrations and
  Corporate Registrations, the corporate and eligible ones; there is no activations total, the chart shows each product's own), then the Overview's cards drawn in Go as PNGs
  (`plgoverview/charts.go`, on the standard library and `golang.org/x/image`'s vector rasteriser, OpenType reader and the Go
  fonts it ships: pure Go, no cgo, no headless browser, and no dependency outside the Go project). Each is a rounded card on the
  chart surface, drawn at twice its shown size so it stays sharp on a dense screen and reads the same when a client darkens the
  page. The look follows the data-visualisation rules, except that the bars are big, by request: 30px bars (and trend columns that fill their
  slot) with only a 2px gap of surface between neighbours, so a ranking reads as one block, each with a rounded tip and a square base,
  a hairline grid, one colour for the trend line, one colour within a chart, and some charts with a colour of their own (regions orange, entry products aqua, UTM campaigns violet; the trend and activated products stay blue; no pink), a 2px gap (not an outline) between touching marks, ink for text and the data colour only on marks, the validated
  categorical palette (blue, orange, aqua, yellow, magenta, violet) and the status colours for the outcomes. The daily trend (a line: 2px, round joins, a faint wash under it, a dot on every day and that day's count on its dot) and the regions (a column per region with its count on top) are side by side, drawn the same height; the email-class and qualification donuts are side by side, drawn the same height, with the total in the ring and a legend (a donut keeps at most six parts, the rest one "Other", because a
  part-to-whole ring is for a handful); entry and activated products are ranked bars side by side (the activation chart's subtitle
  says it is created by tracking console access events); UTM campaigns are ranked bars, not a ring of eleven parts, beside the outcomes per
  campaign as stacked bars (drawn the same height so the two cards line up). A bar chart lists at most 12 bars (the Overview's ten busiest, "Other" and one more).
  They go as inline attachments (`notify.Attachment` `Inline` + `ContentID`, sent as `inline`/`contentId`, which the email service's
  `POST /send-email` takes; `notify.redirected` passes them through a debug or run-now redirect) and the HTML refers to each as
  `cid:plg-overview-<name>@report`, never a `data:` URI or SVG, which Gmail drops. Each image has alt text carrying its figures, for a
  client that blocks images, and a sender that cannot attach files sends the email without them. Cards in a row are separated by
  spacer cells, so each is exactly as wide as its neighbours, and a row stacks on a narrow screen. Then the Corporate Registrations table:
  organisation id, region, email, registered, entry product and UTM campaign (the owner's user id is used to look the email up but is not
  shown, and neither is the tier). Signed "Best regards, PLG CS Team". The body text is set in Inter (Google Fonts, as the other reports load their font) with Segoe UI, the system font and Arial as the fallback for a client that does not load web fonts; the charts are images, in the Go font. `notify.RenderPlgOverviewReport`, template
  `plg_overview_report.html` (listed in `logoTemplates()`). It is sent even when the table is empty: the charts are the report. The
  eight images are about 0.5 MB together.
- **The email is masked here.** entity-service stores no email: a row carries the owner's Cloud user id, and the task
  looks each one up in the Cloud Directory of the organisation's signup region (`CLOUD_API_*`, the registration
  validation's client, so US by default and EU with its own three settings) and shows only the domain,
  `***@example.com` (`MaskEmail`; anything that is not one plain address shows a dash). The address is never logged or
  put in the mail, and a lookup that fails leaves that row's email a dash and does not fail the run (a note says how many).
  Without `CLOUD_API_BASE_URL` the table goes without emails and says so.
- **Rows.** At most `PLG_OVERVIEW_REPORT_MAX_ROWS` (default 200), newest first, with "Showing the newest N of TOTAL"
  above it when the period holds more (entity-service caps a request at 1000).
- **Not idempotent** (a repeat sends again): `--run-now=plg_overview_report` takes `--recipients`/`--cc` like every report.

## PLG registration validation

**`plg_registration_validation`** (default `20 * * * *`) fills each product's registration playbook from
its Moesif activity. **Off unless `PLG_REGISTRATION_VALIDATION_ENABLED=true`**, and a dry run (derive and
log, write nothing) until `PLG_REGISTRATION_VALIDATION_DRY_RUN=false`. A registration
is the entry product (`WSO2_CLOUD`, `AGENT_PLATFORM`, `IAM`, `API_PLATFORM` or `INTEGRATION_PLATFORM`, all five by
default) and is checked against **every** platform, not only its own, so a Cloud signup, which has no platform of
its own, is validated by its work on any of them. `plgvalidation.Platforms` lists the Moesif `metadata.platform`
values read: `Agent Manager`, `Identity Platform`, `API Platform`, `Integration Platform`. Each product needs an
active registration playbook in entity-service, or it is skipped with a warning. Every
product's action is read from the event's `action_name` (`plgvalidation.ActionField`), the one property
populated in all of them: `amp.console.onboarding.wizard-step-viewed` (Agent Manager),
`identity-platform.organization.overview-view`, `apip.admin.landing-page-open`,
`integration-platform.console.navigation.page-view`.

- **Each run**: `POST /plg/registrations/validation-queue` lists the product's REGISTRATION pairings signed
  up within `WINDOW_HOURS` (12) plus `GRACE_HOURS` (24); Moesif is read for 50 companies per query
  (company id, time and `action_name` only); `internal/plgactivity` counts the user's actions in the first
  `WINDOW_HOURS` after signup; one `PUT /plg/pairings/{id}/registration-validation` per pairing writes the
  summary and values. entity-service attaches the playbook, never overwrites an engineer's value,
  closes and abandons the pairing when the outcome is EXCLUDED, and closes it and moves it to the
  PLG CS Eligible stage when the outcome is ELIGIBLE (`promote`; see "Promotion" below). This client's id must be in
  entity-service's `M2M_CLIENT_IDS`.
- **Rules**: the onboarding tasks are not derived, they are left to the engineer.
  An action is any platform action, deletions and page views included (the dotted names above count; an
  action starting `cloud-core.` is an account event and does not); `registered-gateway` and
  `rotated-gateway-token` are not (the platform emits them minutes after signup), nor are account events
  such as `Select Subscription Plan`. `ELIGIBLE_ACTIONS` (10) or more is ELIGIBLE and HIGH;
  `MODERATE_ACTIONS` (5) or more is MODERATE, fewer LOW, none NONE, all MONITOR. A CORPORATE email is
  ELIGIBLE; INTERNAL or DISPOSABLE is EXCLUDED.
- **Email classification**, when the pairing has none (an UNKNOWN answer is final: the AI service does not cache it, so asking again every run would repeat the model call; an engineer can set it): the owner's email is read from the
  Cloud Directory API (`CLOUD_API_*`), kept in memory only, and reduced to its domain and a role-mailbox
  flag (`admin@`, `test+1@`). Only the domain goes to the CSM AI service's
  `POST /ai/email-domains/classify`; a PERSONAL domain with a role mailbox becomes DISPOSABLE. A Directory
  or AI failure leaves it unset for the next run; the AI reply must be one of CORPORATE, PERSONAL,
  DISPOSABLE, INTERNAL, UNKNOWN (trimmed, upper-cased), anything else is an error and nothing is written.
  A 429 (`ErrThrottled`) stops all classification for the rest of the run: one warning, no retry, the rest
  count as `classifySkipped`. **A dry run does not classify** (no Directory read, no AI call, no cap spent). Off, with a warning at start, unless
  `CSM_AI_SERVICE_BASE_URL` and `CLOUD_API_BASE_URL` are both set. Never log the email or the domain. Each run's "done" line counts the Directory reads it made (`classifyAttempts`) and the pairings left unclassified by the cap (`classifySkipped`).
  **Capped per run**: `PLG_REGISTRATION_VALIDATION_CLASSIFY_MAX_PER_RUN` (default 200, at least 1) limits classification attempts (Directory read plus AI call) across all products in one run; once reached, the remaining pairings are still validated and written without a new classification, are retried next run, and one info line logs the count skipped.
- **Region picks the Cloud.** The queue item carries the organisation's signup region (`us`, `eu`; its
  earliest registration that has one), and the owner's email is read from that region's Directory:
  the `CLOUD_API_*` settings are the **US** Cloud and the default, for an organisation with no region
  or one that is neither us nor eu; the **EU** Cloud has its own `CLOUD_API_EU_BASE_URL`,
  `CLOUD_API_EU_TOKEN_URL` and `CLOUD_API_EU_CLIENT_SECRET` (the client id and scopes are shared). The three EU
  settings come together or not at all (a partial set refuses to start); with none, EU organisations are
  looked up on the US Cloud and a warning says so at start. The classification itself is region-free (only the domain goes to the AI service).
- **Promotion.** An ELIGIBLE outcome sends `promote`; entity-service writes the run's close task and moves the pairing from
  REGISTRATION to PLG_CS_ELIGIBLE with a history row, so it leaves the queue and is no longer re-assessed (a MONITOR one still is).
  Not while the owner's email is still to be classified (a failed or capped lookup, retried next run): an internal or disposable
  owner must still be excluded, and a promoted pairing is never looked at again. An UNKNOWN answer counts as classified (it is final). An
  engineer's own outcome or close, or a classification an engineer has set to an excluding one, keeps it where it is. A dry run logs `promote`
  and writes nothing. `choreolabs.com` counts as internal like `wso2.com` (the AI service's rule).
- **Queue order**: pairings never validated come first, then the least recently validated, so a
  queue over `QueueLimit` (1000) cannot starve the same pairings every run.
- **Stale exclusions**: entity-service abandons only when the classification the run will hold still
  excludes (an engineer may have changed it since the queue was read). Otherwise it writes nothing and
  answers `stale`; the job counts it and the next run decides again. A zero `WINDOW_HOURS` fails the run.
- **Overflow splits, never fails**: a batch of companies whose events exceed `MAX_PAGES` pages is split in
  half by company and each half read (recursively) down to one company. A single company that still
  overflows is logged as a warning with its company id only and its pairings are written from the partial
  read (oldest events first, so a lower bound for actions, events, first event and first session); the done
  line counts them as `partial`. `more` is reported only if a probe after the last allowed page finds
  another event, so exactly pages*size events is not an overflow. Raise `PLG_REGISTRATION_VALIDATION_MAX_PAGES`
  for a complete read.
- **Startup checks** (`validatePLGConfig`, `cmd/server/plg_config.go`): the process refuses to start when
  `WINDOW_HOURS`, `ELIGIBLE_ACTIONS`, `MODERATE_ACTIONS`, `CLASSIFY_MAX_PER_RUN`, `MAX_PAGES`, `PLG_MOESIF_SYNC_MAX_PAGES`
  or `PLG_MOESIF_SYNC_BATCH_SIZE` is set but not a whole number of at least 1, or `GRACE_HOURS` is not a whole
  number of at least 0 (unset keeps the default; no silent fallback), when `MODERATE_ACTIONS` exceeds `ELIGIBLE_ACTIONS`, or when `PRODUCTS` is empty after
  trimming or names an unknown product. Each task's settings are checked only when that task is on.
- **Failures**: Moesif or the queue failing fails the run. A failed write is logged and the others go
  on; the run then fails naming at most 10 pairing ids. A product without an active registration
  playbook is skipped with a warning.

## WSO2 Cloud monthly active users

**`wso2_cloud_mau`** (default `0 2 * * *`, `internal/cloudmau`) counts each WSO2 Cloud org's monthly active users
for the CSM portal's org page: the different Moesif user ids with at least one console action (an event with a
`company_id`, a `user_id` and an `action_name`) in the calendar month (UTC), leaving out the platform's automatic
actions (`WSO2_CLOUD_MAU_EXCLUDED_ACTIONS`, default `registered-gateway,rotated-gateway-token`, as
`internal/plgactivity`). MAU means the org's console users, not end users of their apps. **Off unless
`WSO2_CLOUD_MAU_ENABLED=true`**, and a dry run (count and log totals, store nothing) until
`WSO2_CLOUD_MAU_DRY_RUN=false`.

- **Counts only.** One Moesif aggregation per month (`moesif.Client.AggregateEvents`, `size: 0`): a `filter`
  aggregation (Elasticsearch ignores `post_filter` for aggregations) over `terms` on `company_id.raw` with a
  `cardinality` of `user_id.raw` (`precision_threshold` 40000, near exact below it). No event and no user id comes
  back; logs carry totals only, not org ids.
- **Each run** counts the previous month (late events) and the current month so far, and posts them to
  entity-service's `POST /wso2-cloud/monthly-active-users` in batches of 500 (one empty batch for a month with no
  activity, so the month reads 0 rather than unknown). A month's last batch carries `final: true`, and
  entity-service reads a month only once one has arrived, so a run that fails part way leaves a new month unknown
  rather than 0. Both months are always tried: one failing does not stop the other, and the run's error joins
  both. There is no retry inside a run: a failed run is retried on the engine's next tick (`RetryBackoff`). Org ids are lower-cased; a key that is not an org id is
  skipped and counted in the log. Two keys that differ only in case keep the larger count, which may undercount
  (Moesif returns counts, not users); the log's `caseVariantOrgIds` says how often that happened.
- **Too many orgs.** If Moesif reports orgs left out (`sum_other_doc_count`), the run fails before storing that
  month: raise `WSO2_CLOUD_MAU_PARTITIONS` (the terms `include` partitions) or `WSO2_CLOUD_MAU_MAX_ORGS`.
- **Its own Moesif timeout.** A month's aggregation is far heavier than a PLG page, so the task uses a Moesif client of
  its own with `WSO2_CLOUD_MAU_MOESIF_TIMEOUT` (default `2m`), not `MOESIF_TIMEOUT`. A refused or failed aggregation
  names the status and Elasticsearch's `error.type` (only that name; the body is never logged), so an unsupported
  query can be told from an outage.
- **Excluded actions are matched literally**: `\`, `*` and `?` are escaped before they go into the `wildcard` pattern
  that matches the end of a dotted name.
- **Not yet checked against real Moesif** (needs the Dev key): that it accepts these aggregations and field names.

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

## Logo and company name

Every email this component sends — `internal/notify`'s eight report/alert templates and
`internal/acp/notify`'s five ACP closure templates alike — carries a configurable logo and company
name, mirroring `integrations/csm-notification-service`'s own equivalent config.
`EMAIL_LOGO_DARK_URL`/`EMAIL_TEMPLATE_COMPANY_NAME` are the same env var names that service uses,
reusable verbatim across a deployment; `EMAIL_LOGO_LIGHT_URL` is this component's own name for its
equivalent of that service's `EMAIL_LOGO_WHITE_URL`. Unset keeps every built-in default: the company name `Choreo Labs`,
a light logo for `internal/notify` and a navy logo for `internal/acp/notify`.

- **`EMAIL_LOGO_LIGHT_URL`** overrides `internal/notify.SetLogoURL` — all eight of that package's
  templates share one dark navy header, so they all need the same light-colored logo.
  **`EMAIL_LOGO_DARK_URL`** overrides `internal/acp/notify.SetLogoURL` — all five of that package's
  templates share one light background, so they need a dark-colored logo instead. The two are
  deliberately separate env vars, not one shared value, since the two packages' templates need
  opposite logo colors.
- **`EMAIL_TEMPLATE_COMPANY_NAME`** overrides both packages' `SetCompanyName` with the same value —
  it is the same real-world company name regardless of which package sends the email. Replaces the
  default name "Choreo Labs" in: the copyright line and the "Choreo Labs Case Id"/"Choreo Labs Case
  ID"/"Choreo Labs ID"/"Choreo Labs Product" report column headers (`internal/notify`); the footer disclaimer ("sent by Choreo Labs's
  support system") and logo alt text, across all five ACP templates (`internal/acp/notify`); and
  the plain-text ACP suspension/invoice notice bodies' own "Choreo Labs Team" signoffs and "Choreo Labs
  subscription"/"Choreo Labs Account Manager"/"Choreo Labs services" body copy (`internal/acp/sweep`'s
  `sweep.go`/`invoice.go`, which call `notify.CompanyName()` — note this is `internal/acp/notify`'s
  `CompanyName`, not `internal/notify`'s own same-named function; the two packages are independent
  and only share the config value, never package state).
- **Deliberately NOT routed through this config**: `internal/notify.humanizeState`'s own "wso2" ->
  "WSO2" case-state mapping (e.g. "Waiting On WSO2") stays hardcoded — see that function's own doc
  comment for why (an internal-only report audience, no branding reason to vary it).
  `time_card_report.html` (the one genuinely customer-facing email in this component) and the rota
  reminder emails carry no logo or company name at all, by design — see "Monthly time card report"
  and "Rota reminders" above.
- **Gmail dark mode.** Gmail ignores `prefers-color-scheme` and recolours emails itself, which turned the navy
  header and its white title grey. Each template's header band and title cell therefore carry the navy as
  `background-image: linear-gradient(...)` as well as `background-color`, the white title and the worklogs
  figures sit in a span with the white gradient clipped to the text (`-webkit-background-clip: text`, transparent
  fill), and a `.headerBand` rule pins the band in the dark-mode block. The span is wrapped in `[if !mso]`
  comments because Outlook desktop ignores the clip and would show an invisible title; there the cell's own white
  applies. Reuse this for any new white-on-navy text.
- A template baked with `bakeLogo` must also be listed in `logoTemplates()` (internal/notify), or neither
  override reaches it; `TestLogoTemplates_ListsEveryBakedTemplate` fails when one is missing.
- Wired once, unconditionally, in `cmd/server/main.go`, right after `loadDotEnv`/the logger setup —
  before anything else in `main` constructs an email client or renders a template.

## Environment variables

| Variable | Required | Description |
|---|---|---|
| `OAUTH2_CLIENT_ID` / `OAUTH2_CLIENT_SECRET` / `OAUTH2_TOKEN_URL` | Yes | Shared OAuth2 client credentials — used by the entity-service client and the email client below, and by any future service client this component grows. Mirrors `integrations/csm-notification-service`'s own `OAUTH2_*` convention: the real deployments these point at authenticate every caller through the same shared gateway app, scoped per-client via each client's own `*_SCOPES` var, not a separate app per consumer |
| `CUSTOMER_ENTITY_SERVICE_BASE_URL` | Yes | entity-service base URL |
| `CUSTOMER_ENTITY_SERVICE_SCOPES` | No | Comma-separated OAuth2 scopes for the entity-service client, using the shared credentials above |
| `EMAIL_BASE_URL` | No, but required if `ALERTS_ENABLED` is true and `ALERT_RECIPIENTS` or any task's `SUB_CRON_RECIPIENTS` "to" is non-empty (checked at startup) | Internal email notification service base URL (`POST /send-email`) — same service `integrations/csm-notification-service` uses. Authenticates with the same shared `OAUTH2_*` credentials, not its own |
| `EMAIL_SCOPES` | No | Comma-separated OAuth2 scopes for the email client, using the shared credentials above |
| `EMAIL_FROM_ADDRESS` | No | Fixed "From" address for every email this component sends |
| `ALERTS_ENABLED` | No (default `true`) | Global kill switch for every email this component sends — failure alerts and report-style tasks' own success emails alike — see "Alerting" above |
| `ALERT_RECIPIENTS` | No | Comma-separated email addresses alerted on every failed sub-cron attempt, for every task — see "Alerting" above |
| `TRYOUT_TASK` | No | Runs the named task's handler once, now, outside the schedule and the ledger, then exits (`runTryout` in `cmd/server/main.go`). Refuses unless that task has a `debug` list in `SUB_CRON_RECIPIENTS` |
| `DRIVER_INTERVAL` | No (default `1h`) | This component's own expected invocation cadence — must match the cron trigger configured on the Choreo Scheduled Task component itself |
| `SUB_CRON_SCHEDULES` | No | JSON object `{"<task.Name>": "<cron expression>"}` overriding any registered task's schedule by name — see "Adding a sub-cron" above. A task not mentioned keeps its own hardcoded default |
| `SUB_CRON_RECIPIENTS` | No | JSON object `{"<task.Name>": {"to": [...], "cc": [...], "debug": [...]}}` giving a registered task its own extra failure-alert audience, on top of `ALERT_RECIPIENTS` — or, for a report-style task, its report's actual recipients (see "Alerting" above for which tasks work which way). `debug` on a report task is debug mail mode for that report alone (`notify.ForReport`): it goes to that list only, `[Test copy]`-prefixed, with the intended To/Cc named in the body; startup warns naming every such task. A task not mentioned gets no per-task recipients |
| `ROTA_REMINDER_REDIRECT_TO` | No | Comma-separated test inbox(es) that receive every rota reminder instead of the people on the shift |
| `ROTA_REMINDER_SCHEDULE_URL` | No | Link to the CSM portal's Team Schedule page, shown in every reminder |
| `ROTA_REMINDER_COPY_TASK_RECIPIENTS` | No (default `false`) | Also copies each task's `SUB_CRON_RECIPIENTS` on every reminder |
| `ROTA_REMINDER_INVITES_ENABLED` | No (default `true`) | Attaches each window's calendar invitation; off when `EMAIL_FROM_ADDRESS` is unset or holds no address (`Name <address>` is fine) |
| `ROTA_REMINDER_WEEKEND_REQUIRED` | No (default `CRE_WEEKEND=3,CRE_WEEKEND_NIGHT=1`) | `CODE=N` pairs: how many people each weekend shift needs on each day before the weekend is announced |
| `ROTA_REMINDER_WEEKDAY_REQUIRED` | No (default `CRE_EVENING=7`) | `CODE=N` pairs: how many people each weekday shift needs; `rota_weekday_mark_check` tells the rota admins the evening before when one is short |
| `ROTA_REMINDER_FAMILY` / `ROTA_REMINDER_WEEKDAY_SHIFTS` / `ROTA_REMINDER_WEEKEND_SHIFTS` | No (defaults `CRE` and the codes in "Rota reminders") | Which rota, and which shifts each task announces as `CODE=Name` pairs (the name the email shows) |
| `ROTA_REMINDER_WINDOWS` | No (default `CRE_WEEKEND_NIGHT=08:00-18:00 America/Los_Angeles,CRE_WEEKEND_NIGHT_OC=08:00-18:00 America/Los_Angeles`) | A rotation's hours on its own clock, used in the emails and invitations instead of the Team Schedule's (`CODE=HH:MM-HH:MM Zone`, comma-separated). The Americas Weekend and the Americas On-call that covers it are 08:00-18:00 Pacific time, so it moves an hour in UTC and IST when US daylight saving changes; the weekend summary says so when a change is within five weeks. A malformed value stops startup |
| `ROTA_REMINDER_TIME_ZONE` | No (default `Asia/Colombo`) | The calendar "tomorrow" and "the coming weekend" are counted in |
| `ACP_ENABLED` / `ACP_DRY_RUN` / `ACP_EMAIL_SEND_ENABLED` / `ACP_ALLOW_NON_WSO2_RECIPIENTS` | No (defaults `false` / `true` / `false` / `false`) | The `acp_closure` sub-cron and its safety switches — see "ACP closure" above |
| `ACP_SCREENING` / `ACP_SCREENING_FULL_SWEEP_WEEKDAY` | No (defaults `on` / `Mon`) | Hybrid evaluation of `acp_closure` (on unless `off`) and the weekday it evaluates every project live; anything malformed refuses to start — see "ACP closure" above |
| `ACP_SALES_ENTITY_READS` | No (default `on`) | `off` makes `acp_closure` read nothing from sales-entity-service and decide only from CSM's copy (no live confirmation; screening, full sweep and repair off); anything but `on`/`off` refuses to start. `ACP_SALES_ENTITY_*` are then needed only for a real run (the suspension write) — see "ACP closure" above |
| `ACP_REPAIR` / `ACP_REPAIR_MAX_EVENTS` | No (defaults `on` / `200`) | Repair of CSM's copy by synthetic Salesforce events during a live pass; `off` or `0` posts nothing; malformed refuses to start — see "ACP closure" above |
| `ACP_DAILY_LIMIT` | No (default `0` = no cap) | Most projects one `acp_closure` run acts on, most overdue first; malformed or negative refuses to start — see "ACP closure" above |
| `ACP_STANDING_CC_RECIPIENTS` / `ACP_TEST_PROJECT_ID` / `ACP_EXCLUDED_PROJECT_IDS` | No | Distribution lists on every notice; one CSM project to scope a run to; CSM project ids to skip |
| `ACP_SUSPENSION_CUSTOMER_EMAIL_MAX_OVERDUE_DAYS` | No (default `30`) | A project more than this many calendar days past its end date is suspended without the customer notice (internal notice only); `0` is no limit; malformed or negative refuses to start — see "Overdue warning" above |
| `ACP_OVERDUE_GRACE_DAYS` | No (default `7`) | Calendar days between the internal overdue warning (a project found past its end date with no 7-day notice) and its suspension; `0` suspends in the next run; malformed or negative refuses to start — see "Overdue warning" above |
| `ACP_EXCLUDED_PROJECT_TYPES` | No (unset = `evaluation_subscription,cloud_support,cloud_evaluation_support,internal`) | Project (subscription) types a run skips; set but empty excludes none; an unknown value refuses to start — see "Selection filter" above |
| `ACP_SALES_ENTITY_BASE_URL` / `_TOKEN_URL` / `_CLIENT_ID` / `_CLIENT_SECRET` / `_SCOPES` | When `ACP_ENABLED=true` (scopes optional, space-separated) | sales-entity-service (Salesforce) and its own client credentials |
| `ACP_EXCLUDED_PROJECTS_REPORT_ENABLED` | No (default `false`) | Registers `acp_excluded_projects_report`, see "Weekly excluded-projects report" |
| `ACP_EXCLUDED_PROJECTS_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the project links in the excluded-projects report (`<base>/customers/projects/<id>`). Unset uses `CSM_PORTAL_WEB_BASE_URL`; with neither set, plain text |
| `ACP_REOPEN_CHECK_ENABLED` | No (default `false`) | Registers `acp_reopen_check`, entity-service's daily ACP reopen check — see "ACP reopen check" above |
| `PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED` | No (default `false`) | Registers `product_discussion_webhook_redelivery` (see "Product discussion webhook redelivery") |
| `PRODUCT_DISCUSSION_RECONCILE_ENABLED` | No (default `false`) | Registers `product_discussion_reconcile` when `true`, entity-service's hourly reconciliation of linked product discussions with GitHub; needs entity-service with `GIT_INTERNALS_ENABLED=true` — see "Product discussion reconcile" above |
| `PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED` | No (default `false`) | Registers `product_discussion_sla_snapshot` when `true`, the daily SLA snapshot of open product discussions (`POST /product-work-items/sla-snapshots`); needs entity-service with `GIT_INTERNALS_ENABLED=true` — see "Product discussion SLA snapshot" above |
| `PRODUCT_DISCUSSION_REPORTS_ENABLED` | No (default `false`) | Registers `product_discussion_weekly_report` and `product_discussion_monthly_report`; needs entity-service with `GIT_INTERNALS_ENABLED=true` — see "Product discussion reports" |
| `PRODUCT_DISCUSSION_REPORT_LINK_BASE_URL` | No | https base of the portal; links the dashboard and cases in those reports, plain text when unset |
| `PRODUCT_DISCUSSION_REPORT_LEAD_DOMAINS` | No (default `@wso2.com`) | Domains a product lead may be mailed at; others are skipped — see "Product discussion reports" |
| `DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the account and project links in the deprecated product usage report (`<base>/customers/accounts/<id>`, `<base>/customers/projects/<id>`). Unset renders plain text |
| `ATTACHMENT_RETENTION_ENABLED` / `ATTACHMENT_RETENTION_DAYS` / `ATTACHMENT_RETENTION_DRY_RUN` / `ATTACHMENT_RETENTION_BATCH_SIZE` | No (defaults `false` / `90` / `true` / `100`) | Registers and tunes the `attachment_retention_expire` sub-cron — see "Housekeeping" above |
| `DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the account and project links in the deprecated product usage report (`<base>/customers/accounts/<id>`, `<base>/customers/projects/<id>`). Unset uses `CSM_PORTAL_WEB_BASE_URL`; with neither set, plain text |
| `DEPRECATED_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` | No | Comma-separated email domains (e.g. `wso2.com`); the deprecated product usage report adds an account's manager or technical owner to To only when the address is in one of them. Unset applies no domain check; malformed addresses are always left out |
| `HOUSEKEEPING_RETENTION_DAYS` | No (default `30`) | Plain integer number of days of resolved history the `housekeeping_cleanup` sub-cron keeps — see "Housekeeping" above |
| `AUDIT_LOG_MAINTENANCE_ENABLED` | No (default `false`) | Registers the `audit_log_maintenance` sub-cron — see "Audit log maintenance" above |
| `INCIDENT_AUTOCLOSE_ENABLED` / `INCIDENT_AUTOCLOSE_DAYS` / `INCIDENT_AUTOCLOSE_DRY_RUN` / `INCIDENT_AUTOCLOSE_DAILY_LIMIT` / `INCIDENT_AUTOCLOSE_SCHEDULED` | No (defaults `false` / `14` / `false` / `0` / `true`) | Registers and tunes the `incident_autoclose` sub-cron — see "Incident auto-close" above |
| `USAGE_ROLLUP_ENABLED` | No (default `false`) | Registers the `usage_rollup_daily` and `usage_rollup_monthly` sub-crons — see "Usage rollups" above |
| `USAGE_ROLLUP_DAILY_LOOKBACK_DAYS` | No (default `2`) | Plain integer number of days before today the daily rollup rebuilds each run |
| `PLG_MOESIF_SYNC_ENABLED` / `MOESIF_API_KEY` / `MOESIF_BASE_URL` / `MOESIF_TIMEOUT` / `PLG_MOESIF_SYNC_*` | No (default `false`; the key is required, and a secret, once enabled) | Registers and tunes `plg_moesif_sync` — see "PLG signups from Moesif" above |
| `PLG_REGISTRATION_VALIDATION_ENABLED` / `_DRY_RUN` / `_PRODUCTS` / `_WINDOW_HOURS` / `_GRACE_HOURS` / `_ELIGIBLE_ACTIONS` / `_MODERATE_ACTIONS` / `_MAX_PAGES` / `_CLASSIFY_MAX_PER_RUN` | No (defaults `false` / `true` / `WSO2_CLOUD,AGENT_PLATFORM,IAM,API_PLATFORM,INTEGRATION_PLATFORM` / `12` / `24` / `10` / `5` / `100` / `200`) | Registers and tunes `plg_registration_validation` — see "PLG registration validation" above |
| `WSO2_CLOUD_MAU_ENABLED` / `_DRY_RUN` / `_EXCLUDED_ACTIONS` / `_MAX_ORGS` / `_PARTITIONS` / `_MOESIF_TIMEOUT` | No (defaults `false` / `true` / `registered-gateway,rotated-gateway-token` / `10000` / `1` / `2m`) | Registers and tunes `wso2_cloud_mau` — see "WSO2 Cloud monthly active users" above |
| `CSM_AI_SERVICE_BASE_URL` / `CSM_AI_SERVICE_SCOPES` | No | The CSM AI service, called with the shared `OAUTH2_*` credentials, for the registration validation's email classification |
| `CLOUD_API_BASE_URL` / `_TOKEN_URL` / `_CLIENT_ID` / `_CLIENT_SECRET` / `_SCOPES` / `_USER_EMAIL_PATH` | With `CLOUD_API_BASE_URL` (path default `/users/{userId}/email`) | The US (default) Cloud Directory API (the CSM portal's Directory client) for the owner's email. The secret is a Choreo secret: never commit it |
| `CLOUD_API_EU_BASE_URL` / `_EU_TOKEN_URL` / `_EU_CLIENT_SECRET` | No; all three or none | The EU Cloud Directory API, used for an organisation whose signup region is `eu` (client id, scopes and path are the shared ones above). Without them EU organisations are looked up on the US Cloud. The secret is a Choreo secret |
| `PLG_OVERVIEW_REPORT_ENABLED` / `_DAYS` / `_MAX_ROWS` | No (default `false` / `7` / `200`) | Registers and tunes `plg_overview_report` (its audience is its `SUB_CRON_RECIPIENTS` entry; the owners' emails need `CLOUD_API_*`) — see "Weekly PLG overview report" above |
| `MIGRATION_CASE_REPORT_OLDER_THAN_DAYS` | No (default `180`) | Plain integer number of days a migration must have been open before the `migration_case_report` sub-cron lists it — see "Per-task report emails" below |
| `TIME_CARD_REPORT_PROJECT_KEYS` | No (default empty) | Comma-separated project keys the `time_card_report` sub-cron mails each month (spaces trimmed, empties and duplicates dropped). Empty or unset: the task is registered but does nothing, with a log line, so a deployment sends nothing until it names its projects. Needs `EMAIL_BASE_URL` when set (checked at startup) — see "Monthly time card report" below |
| `MIGRATION_CASE_REPORT_LINK_BASE_URL` | No | The support portal's case page prefix (https), for the links in the migration case scan (`<prefix>/<case UUID>`). Unset renders plain text |
| `EOL_USAGE_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the account and project links in the EOL product usage report (`<base>/customers/accounts/<id>`, `<base>/customers/projects/<id>`). Unset renders plain text |
| `EOL_USAGE_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the account and project links in the EOL product usage report and the account manager emails (`<base>/customers/accounts/<id>`, `<base>/customers/projects/<id>`). Unset uses `CSM_PORTAL_WEB_BASE_URL`; with neither set, plain text |
| `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` | No | Comma-separated email domains (e.g. `wso2.com`); the EOL product usage report adds an account's manager or technical owner to To only when the address is in one of them. The account manager emails fall back to it when `ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` is unset. Unset applies no domain check; malformed addresses are always left out |
| `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` | To run `account_manager_product_usage_report` | Comma-separated addresses that get the monthly email listing the customer accounts with no usable account manager (and the partial-failure notice); nobody else is on it. Unset, the task does nothing — see "Monthly account manager product usage emails" |
| `ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` | When the task is on (or `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS`) | Comma-separated email domains; an account manager outside them is never mailed and their accounts go in the no-AM email. Unset uses `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS`; with neither, startup refuses (fail closed) |

No app-level execution timeout is configured here — Choreo's own Scheduled Task execution-time
limit already bounds how long one invocation can run. `cmd/server/main.go` instead cancels its
context via `signal.NotifyContext` on `SIGTERM`, so however that signal arrives (Choreo's own
timeout firing, a redeploy, a manual stop), in-flight HTTP calls to entity-service abort promptly
instead of being cut off mid-request with no chance to react.

`.env` is auto-loaded from the working directory at startup if present (silently ignored if
absent), matching `integrations/csm-notification-service`'s own convention.

## Monthly deprecated product usage report

`internal/deprecatedusagescan.SendReport`, registered as **`deprecated_product_usage_report`**, is the port of
the previous system's *Deprecated Product Version Usage Monthly Report*: the customers running a product version whose support
status is Deprecated in an active Primary Production deployment, mailed to the people who should act on it.
entity-service builds the list (`GET /reports/deprecated-product-usage?asOf=YYYY-MM-DD`, client in
`internal/deprecatedusagereport`; the joins and the Deprecated rule live there) and this task mails it through its own
template (`internal/notify/templates/deprecated_product_usage_report.html`,
`notify.RenderDeprecatedProductUsageReport`): the previous mail's opening sentence and a call to action, then one
table per region, each account's cells (account, CS ABT, account manager, technical owner) spanning its rows and each
project's cell spanning its versions; there is no Region column, as each region has its own heading. A version with
no EOL date yet shows "Not set". It has the same structure and behaviour as the EOL product usage report; only the
version rule differs. A deprecated version whose EOL date has passed is in both reports, on purpose.

- **When.** Default schedule `30 4 * * 1`: every Monday at 10:00 India Standard Time, in UTC (same `TZ=UTC` caveat
  as "Housekeeping"). Cron cannot say "the first Monday", so the handler takes its run's date in Asia/Colombo and
  sends only when it is a Monday from the 1st to the 7th; any other date succeeds without fetching anything. That Monday is the
  run's claimed period (`schedule.PeriodFromContext`; `Options.Anchor` only outside the engine), not the clock: the engine retries a
  failed run on every tick until the next Monday, and a retry on the 8th or later must still send the month's report.
  A month is lost only when every retry fails for the whole week; each failure alerts `ALERT_RECIPIENTS`, and the
  report can then be sent by hand with `--run-now=deprecated_product_usage_report`. A `--run-now` sends whatever the
  date (`Options.AnyDay`) and takes `--recipients`/`--cc` like every report task (`reportTaskNames`). A
  `TRYOUT_TASK` runs the scheduled handler, so it sends only in the first week; use `--run-now` with `--recipients`
  to test on another day.
- **Report date.** The day the run actually happens, in Asia/Colombo: the list is the versions' current Deprecated
  status, so a first-Monday run retried on Thursday shows Thursday's catalogue and is dated Thursday. Only the "is it
  the first Monday" check uses the period key. (The EOL report differs on purpose: its date drives its query.)
- **One report for everyone.** Every recipient gets the whole report, all regions, not only their own accounts: the
  audience agreed with CS. It is internal only.
- **Subject.** `deprecatedusagescan.SubjectFor`: the report name and the month it runs, e.g. "Deprecated Product Version
  Usage Monthly Report - December 2026" (the report is dated the day it runs), on the report and on the "no usage" note,
  so each month's mail is its own thread. A run-now or debug copy keeps its "[Test copy]" prefix.
- **Audience.** To is the task's own `SUB_CRON_RECIPIENTS` "to" (the CS leadership group) plus every listed
  account's manager and technical owner, each address once (ignoring case); Cc is its "cc", minus anyone already in
  To. With no "to" the task skips its query and succeeds, as the regression reports do. Its `registry.Task` leaves
  `To`/`Cc` nil for the same reason as theirs: failures go to `ALERT_RECIPIENTS` alone, never to every account
  manager on each retry. Because of that, `main.go` checks its own audience against `EMAIL_BASE_URL` at startup.
- **No deprecated usage.** An empty report **is sent**: a short "no customers are using deprecated product
  versions" note to the configured to/cc only, so the leadership group knows the report ran.
- `DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL` optionally links account and project names to their CSM portal pages;
  unset, the report uses `CSM_PORTAL_WEB_BASE_URL` (the portal URL the other reports link to), and with neither set
  names stay plain text. A non-https value refuses to start.
- **An empty `to` only switches the report off for a plain sender.** With a debug list (debug mail mode) or a run-now
  recipient override, `notify.Redirects` is true and both monthly reports still build and send, to the redirect only;
  configuring a debug list without a `to` is how a report is tried without its real recipients.
- **Same checks as the EOL report.** A scheduled run sends only when its date is a Monday from the 1st to the 7th, and
  `Audience` adds an account manager or technical owner only when it is a single plain address (`net/mail`) and, when
  `DEPRECATED_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` is set, in one of those domains; the rest are dropped and counted
  in a warning. Keep the two tasks' rules the same when changing either.

## Monthly product regression reports

`internal/regressionscan.SendReport`, registered three times -- `"product_regression_report_apim"`,
`"product_regression_report_iam"` and `"product_regression_report_integration"` -- is the port of
ServiceNow's three *Monthly Product Regression Report* scheduled reports. Each one was a plain list
report on cases filtered by the regression tag, "Fix ETA shared on last month", and that business
unit's product list, mailed as a PDF on the 1st at 09:00 India Standard Time to a fixed address
list. Here entity-service builds the list (`GET /reports/product-regressions?products=...`, client in
`internal/regressionreport`; the tag and the month window live there) and this task mails it as an
inline table grouped by product, with the introduction the ServiceNow mail carried, through its own
template (`internal/notify/templates/product_regression_report.html`,
`notify.RenderProductRegressionReport`).

The three reports are one handler constructor over a `regressionscan.Variant` (key, label, product
list): `regressionscan.DefaultVariants` holds the three product lists ServiceNow filtered on, and
`PRODUCT_REGRESSION_REPORT_PRODUCTS` (a JSON object of key to names) replaces any of them without a
code change -- an unknown key or an empty list refuses to start rather than mailing an empty report
every month. Three registry entries rather than one task sending three mails so that each report
keeps its own `SUB_CRON_SCHEDULES` and `SUB_CRON_RECIPIENTS` entry by exact task name, the way
every other task here is configured. Default schedule `30 3 1 * *`: 09:00 IST on the 1st, the hour
the reports have always arrived, in UTC (same `TZ=UTC` caveat as "Housekeeping" above). The month
reported is decided by entity-service in Asia/Colombo (the same +05:30), so a retry later in the
month still reports the same month.

A month with no regression cases is **still mailed**, as a short good-news note (subject
`<report subject> - No Regressions`, no table or action items; the template's `IF_NONE` region):
the ServiceNow reports omitted themselves when empty, which readers could not tell from a task that
had not run. The audience is **only** the task's own `SUB_CRON_RECIPIENTS` entry, reproduced from
ServiceNow, where the address lists were fixed per report. With no `to`, the task skips its query and succeeds, like the stale and open case reports.
Each `registry.Task` leaves `To`/`Cc` nil, as `migration_case_report` does: the audience is business
unit mail groups, and a failed period is retried on every tick, so failure alerts go to
`ALERT_RECIPIENTS` only.
`PRODUCT_REGRESSION_REPORT_LINK_BASE_URL` optionally turns each case id into a link
(`<prefix>/<case number>`); unset keeps the plain text the PDF had.

## Monthly EOL product usage report

`internal/eolusagescan.SendReport`, registered as **`eol_product_usage_report`**, is the port of the previous system's *EOL
Product Version Usage Monthly Report*: the customers still running a product version past its EOL date in an active
Primary Production deployment, mailed to the people who should act on it. entity-service builds the list (`GET
/reports/eol-product-usage?asOf=YYYY-MM-DD`, client in `internal/eolusagereport`; the joins and the EOL rule live
there) and this task mails it through its own template (`internal/notify/templates/eol_product_usage_report.html`,
`notify.RenderEolProductUsageReport`): the introduction the previous mail carried, then one table per region, each
account's cells (account, CS ABT, account manager, technical owner) spanning its rows; there is no Region column, as each region has its own heading and table and each project's cell
spanning its versions.

- **When.** Default schedule `30 4 * * 1`: every Monday at 10:00 India Standard Time, in UTC (same `TZ=UTC` caveat
  as "Housekeeping"). Cron cannot say "the first Monday", so the handler takes its run's Monday in Asia/Colombo and
  sends only when it is the 1st to the 7th; a later Monday succeeds without fetching anything. That Monday is the
  run's claimed period (`schedule.PeriodFromContext`; `Options.Anchor` only outside the engine), not the clock: the engine retries a
  failed run on every tick until the next Monday, and a retry on the 8th or later must still send the month's report.
  A month is lost only when every retry fails for the whole week; each failure alerts `ALERT_RECIPIENTS`, and the
  report can then be sent by hand with `--run-now=eol_product_usage_report`. A `--run-now` sends whatever
  the date (`Options.AnyDay`). A `TRYOUT_TASK` runs the scheduled handler, so it sends only in the first week; use
  `--run-now` with `--recipients` to test on another day.
- **Report date.** The report is fetched as of the run's Monday in Asia/Colombo, so a retry later in the week lists
  the same versions.
- **One report for everyone.** Every recipient gets the whole report, all regions, not only their own accounts: the
  audience agreed with CS (account managers, technical owners and leadership see the same list). It is internal
  only.
- **Audience.** To is the task's own `SUB_CRON_RECIPIENTS` "to" (the CS leadership group) plus every listed
  account's manager and technical owner, each address once (ignoring case); Cc is its "cc", minus anyone already in
  To. With no "to" the task skips its query and succeeds, as the regression reports do. Its `registry.Task` leaves
  `To`/`Cc` nil for the same reason as theirs: failures go to `ALERT_RECIPIENTS` alone, never to every account
  manager on each retry; `eolUsageTaskWithRecipients` carries its audience to the startup `EMAIL_BASE_URL` check.
- **No EOL usage.** Unlike the regression reports, an empty report **is sent**: a short "no customers are using EOL
  product versions" note to the configured to/cc only, so the leadership group knows the report ran.
- `EOL_USAGE_REPORT_PORTAL_BASE_URL` optionally links account and project names to their CSM portal pages; unset
  keeps plain text, and a non-https value refuses to start.

## Monthly EOL product usage report

`internal/eolusagescan.SendReport`, registered as **`eol_product_usage_report`**, is the port of the previous system's *EOL
Product Version Usage Monthly Report*: the customers still running a product version past its EOL date in an active
Primary Production deployment, mailed to the people who should act on it. entity-service builds the list (`GET
/reports/eol-product-usage?asOf=YYYY-MM-DD`, client in `internal/eolusagereport`; the joins and the EOL rule live
there) and this task mails it through its own template (`internal/notify/templates/eol_product_usage_report.html`,
`notify.RenderEolProductUsageReport`): the introduction the previous mail carried, then one table per region, each
account's cells (account, CS ABT, account manager, technical owner) spanning its rows; there is no Region column, as each region has its own heading and table and each project's cell
spanning its versions.

- **When.** Default schedule `30 4 * * 1`: every Monday at 10:00 India Standard Time, in UTC (same `TZ=UTC` caveat
  as "Housekeeping"). Cron cannot say "the first Monday", so the handler takes its run's date in Asia/Colombo and
  sends only when it is a Monday from the 1st to the 7th; any other date succeeds without fetching anything. That Monday is the
  run's claimed period (`schedule.PeriodFromContext`; `Options.Anchor` only outside the engine), not the clock: the engine retries a
  failed run on every tick until the next Monday, and a retry on the 8th or later must still send the month's report.
  A month is lost only when every retry fails for the whole week; each failure alerts `ALERT_RECIPIENTS`, and the
  report can then be sent by hand with `--run-now=eol_product_usage_report`. A `--run-now` sends whatever
  the date (`Options.AnyDay`). A `TRYOUT_TASK` runs the scheduled handler, so it sends only in the first week; use
  `--run-now` with `--recipients` to test on another day.
- **Report date.** The report is fetched as of the run's Monday in Asia/Colombo, so a retry later in the week lists
  the same versions.
- **One report for everyone.** Every recipient gets the whole report, all regions, not only their own accounts: the
  audience agreed with CS (account managers, technical owners and leadership see the same list). It is internal
  only.
- **Subject.** `eolusagescan.SubjectFor`: the report name and the report date's month (the run's first Monday), e.g.
  "EOL Product Version Usage Monthly Report - December 2026", on the report and on the "no usage" note, so each month's
  mail is its own thread; a retry later in the week keeps the month. A run-now or debug copy keeps its "[Test copy]"
  prefix.
- **Audience.** To is the task's own `SUB_CRON_RECIPIENTS` "to" (the CS leadership group) plus every listed
  account's manager and technical owner, each address once (ignoring case); Cc is its "cc", minus anyone already in
  To. With no "to" the task skips its query and succeeds, as the regression reports do. Its `registry.Task` leaves
  `To`/`Cc` nil for the same reason as theirs: failures go to `ALERT_RECIPIENTS` alone, never to every account
  manager on each retry; `eolUsageTaskWithRecipients` carries its audience to the startup `EMAIL_BASE_URL` check.
- **No EOL usage.** Unlike the regression reports, an empty report **is sent**: a short "no customers are using EOL
  product versions" note to the configured to/cc only, so the leadership group knows the report ran.
- `EOL_USAGE_REPORT_PORTAL_BASE_URL` optionally links account and project names to their CSM portal pages; unset,
  the report uses `CSM_PORTAL_WEB_BASE_URL` (the portal URL the other reports link to), and with neither set names
  stay plain text. A non-https value refuses to start.
- **Account contacts are checked before they are mailed.** The report names customers, projects and versions, and the
  manager and owner addresses come from user rows. `Audience` adds one only when it is a single plain address
  (`net/mail`) and, when `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` is set, in one of those domains; the rest are
  dropped and counted in a warning. The configured to/cc are taken as given.
- **First Monday, checked on the run's own date.** A scheduled run sends only when its date (the claimed period, so a
  retry later in the week still counts) is a Monday from the 1st to the 7th, so a schedule overridden to fire daily
  does not mail the report seven times.

## Monthly account manager product usage emails

`internal/amusagescan.SendReport`, registered as **`account_manager_product_usage_report`**, sends each account
manager only their own customer accounts from the two full reports above: entity-service's EOL and deprecated usage
reports (the same two endpoints and clients, so the same Customer-only rule and filters; no entity-service change),
regrouped by `internal/amusagereport.Group` and rendered by `notify.RenderAccountManagerUsageReport`
(`templates/account_manager_product_usage_report.html`): an EOL section and a Deprecated section (a section with
nothing is left out), columns Account, Project, Product Version, Support Status, EOL Date, Technical Owner (no CS
ABT, no Account Manager, no region split). A deprecated version past its EOL date is in both sections, as in the
full reports. The wording (intro, call to action, section notes) is the text agreed with CS; change it there first.

- **When.** Default `0 5 * * 1` (10:30 IST), half an hour after the full reports, with their rules: first Monday
  only, dated from the claimed period, both reports fetched as of that Monday, `--run-now` sends any day.
- **Audience.** A run sends many emails: one per account manager in the reports (matched by email ignoring case),
  subject "EOL and Deprecated Product Usage - Your Accounts - <Month YYYY>", To the manager plus the task's optional
  `SUB_CRON_RECIPIENTS` "to", Cc its optional "cc". The accounts with no account manager, or one whose address is
  malformed or outside `ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` (the guardrail against mailing a
  customer list to an outside party; unset, the EOL report's `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` applies),
  go in one more email, "... - Customer Accounts Without an Account Manager - <Month YYYY>", each with a reason under
  its name ("No account manager set" / "Account manager address not allowed"),
  to `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` only (no "to", no "cc"). That variable is also the switch:
  unset, and no redirect, no run. Links use the EOL report's portal base.
  `registry.Task.To`/`Cc` stay nil: failures alert `ALERT_RECIPIENTS` only.
- **Fails closed.** With the task on and no domain list (neither variable), startup refuses: an outside address on a
  CSM user row would otherwise receive customer data. A quoted local part (`"a@x"@domain`) is rejected too.
- **Only this task checks addresses.** `notify.Client` passes To/Cc to the email service as given, and nothing
  here relies on the email service to refuse an outside address. The configured lists (no-AM recipients, "to",
  "cc") are not filtered: whoever deploys the task sets them.
- **Nothing listed sends nothing.** Unlike the full reports there is no "no usage" note; the full reports already
  say so to leadership.
- **Failures.** A fetch failure fails the run. Each email is sent on its own, and a retry would re-send all of them,
  so the run fails only when every email failed; when only some did, it succeeds and sends a `[PARTLY FAILED]`
  notice to `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` naming the managers not reached, with the exact
  `--run-now=account_manager_product_usage_report --managers=...` command that re-sends theirs. The notice has its own
  30-second context, so it goes out even when the run's context is ending. If the notice itself fails, the run fails
  (alert, and a retry that re-sends every email, accepted for that double failure). A cancelled context stops the
  loop and fails the run. Errors carry counts only: the engine logs them and stores them in the ledger.
- **`--managers=a@x,b@y`** (run-now only, this task only, at most 100) sends just those managers' emails, for real,
  dated today: no no-AM email, no notice, and any failure or a listed manager with nothing to send fails the run.
  Combined with `--recipients`, those emails go to the override as test copies instead.
- **Testing.** A `debug` list or `--recipients` redirects every email of the run (one per manager) there, each
  `[Test copy]`-prefixed with its real To named in the body.

## Weekly excluded-projects report

`internal/acpexcludedscan.SendReport`, registered as **`acp_excluded_projects_report`**, mails the ACP standing recipients
a table of every project whose automatic-closure exclusion flag (`suspensionProcessOverridden`, the portal's "Exclude
this project from automatic closure") is set, asking them to review and turn the exclusion off when it is ready. The
data side is `internal/acpexcludedreport` (paging, the guard, the reason derivation); the mail is
`notify.RenderAcpExcludedProjectsReport` over `internal/notify/templates/acp_excluded_projects_report.html`.

- **Off unless `ACP_EXCLUDED_PROJECTS_REPORT_ENABLED=true`.** Independent of `ACP_ENABLED`. Deploy entity-service's
  `suspensionProcessOverridden` project-search filter first. An older build ignores the unknown body field and returns
  every project; `acpexcludedreport.Fetch` drops any project whose flag is not true (and logs a warning), so the
  report never lists an unflagged project, at the price of paging through all of them.
- **When.** Default schedule `0 5 * * 1`: Monday 05:00 UTC (10:30 in Colombo), after that day's reopen check and
  `acp_closure`. Override with `SUB_CRON_SCHEDULES`.
- **Selection.** The flag alone, no closure-state condition: an open flagged project is never suspended and a reopened
  one is never suspended again, so all flagged projects need review. `POST /projects/search`, limit 50 (the maximum; a
  larger limit is a validation error), offset increasing until `hasMore` is false, capped at 200 pages.
- **Columns.** Project key, Project name, Suspended reason. Key and name both link to
  `<portal base>/customers/projects/<path-escaped id>` (`ACP_EXCLUDED_PROJECTS_REPORT_PORTAL_BASE_URL`, else
  `CSM_PORTAL_WEB_BASE_URL`; neither leaves plain text). Everything is HTML-escaped.
- **Suspended reason** is derived (`acpexcludedreport.Reason`; the mapping is in its doc comment), never stored, and
  is the LAST suspension in the closure process record whatever the project's state now (an Open project reopened
  after a suspension still shows it; `closureState` is not read). A track (subscription end date, unpaid invoice,
  compliance) is suspended when its `suspensionProcessState` section has `event_type` `suspend` or
  `actionSuspendProject` `SUCCESSFUL`, or its per-track closure state is Suspended or Closed. The text is
  "Suspended: " plus the suspended tracks in that order; among tracks with a `suspended_on` date only the latest
  is kept (undated ones stay). No suspended track: "Never suspended" when the record is a non-empty JSON object,
  "Reason not recorded" when it is empty, `{}`, null or unparseable.
- **Audience.** To is `ACP_STANDING_CC_RECIPIENTS`, kept to `@wso2.com` unless `ACP_ALLOW_NON_WSO2_RECIPIENTS=true`
  (the ACP safeguard; `acpExcludedRecipients`). A `SUB_CRON_RECIPIENTS` `to` for the task replaces it, its `cc` is the
  Cc, its `debug` list redirects the mail. `registry.Task.To`/`Cc` stay nil: failures alert `ALERT_RECIPIENTS` alone.
  An empty audience succeeds with a log line and does not call entity-service.
- **Nothing flagged sends nothing** (a log line), unlike the usage reports' "no usage" note: there is nothing to
  review, so a weekly all-clear mail would only be ignored.
- **Run now.** Takes `--recipients` and `--cc` like every report (`--run-now=acp_excluded_projects_report`), and is a
  required report task at startup only while the task is enabled.

## Monthly time card report

`internal/timecardreport.SendReports`, registered as `"time_card_report"`, emails each project's contacts the
previous calendar month's approved effort, per case. It is **customer-facing**: the recipients are the project's
own contacts, not an internal list. Layering is the usual one: `internal/timecards` (entity-service client and wire
types), `internal/timecardreport` (the task), `internal/notify` (`RenderTimeCardReport`, `TimeCardReportSubject`,
`FormatMinutes`, template `templates/time_card_report.html`: table layout, inline styles, no vendor name or logo).

- **Projects.** `TIME_CARD_REPORT_PROJECT_KEYS`, comma-separated keys. Empty or unset is a logged no-op, never an
  error. Each key is resolved to a project id with `POST /projects/search` (a substring match on name, key and
  subscription type), keeping only the result whose `key` equals the configured one ignoring case; none, or more than
  one, fails that project.
- **Window.** The calendar month before the **period key's** month, in UTC (`PreviousMonth`): the first through the
  last day, so January reaches back to December of the previous year and February is 28 or 29 days. It derives
  from the period key (the cron firing), never the clock, so every retry of a period asks for the same window.
  Default schedule `30 5 2 * *` (05:30 UTC on the 2nd), overridable in `SUB_CRON_SCHEDULES`. Consequence for
  `--run-now`: it uses the period the schedule is in *now*, so run on the 1st before the 05:30 firing of the 2nd and
  it reports the month before last. The run-now log line has the exact from and to.
- **Report data.** `GET /projects/{id}/time-cards/report?from=&to=` (approved cards only, durations in whole minutes).
  A month with no approved time is **still sent**, with a "No time card data found for the selected period." card in
  place of the summary cards and table. Durations are formatted once, from integer minutes, as `<h>h <m>m`
  (`FormatMinutes`: 119 is `1h 59m`, 60 is `1h 0m`, never `60m`). Case type is humanised (`service_request` is
  `Service request`). Subject: `Time Card Report - <project name> - <Month YYYY>` (the key stands in for a missing name).
- **Recipients.** `POST /projects/{id}/contacts/search` (all pages): every contact with a non-empty email,
  de-duplicated ignoring case. One filter beyond legacy's none: integration users (`isCsIntegrationUser`, machine
  accounts that never read mail) are left out. Deactivated memberships are already excluded by entity-service.
  Invited-but-unregistered contacts ARE included, as legacy did. A project with no recipients is skipped with a
  WARN (project key and counts, never addresses) and does not fail the run.
- **Privacy.** The mail client has no Bcc, so a derived audience gets **one mail per address**: no customer ever sees
  another's address. Any Cc (manual runs only) is on every one of those mails.
- **Failures and retries.** Projects are independent: one failing never stops the rest, and the handler returns a
  single error naming every failed project key (`N of M projects failed (PRJ-2, PRJ-4)`), with each project's reason
  (status codes only, never addresses). A project whose mails partly failed counts as failed. **The handler has no
  memory of what it sent**, so when any project fails the engine retries the whole run on a later tick and the
  projects that already succeeded are mailed again. The only brake is `MaxAttempts: 2` on the task (one retry; the
  failure alert says no retry is coming), the same device `acp_closure` uses; there is no per-project ledger.
  To re-send one project after that, use `--run-now=time_card_report --project-key=KEY`.
- **Failure alerts.** `SUB_CRON_RECIPIENTS` `to`/`cc` for this task are the failure-alert audience, as for every
  task (the customers' addresses are never configured anywhere). A `debug` list redirects every mail to it (so one
  copy per would-be recipient), with `[Test copy]` in the subject.
- **`ALERTS_ENABLED=false`** silences it like every report.

**On-demand run (`--run-now=time_card_report`).** The one task whose run-now flags can **widen** a run, which is why
it is the deliberate exception to the "narrowing only" rule of `registry.Task.RunNowNarrow`: an operator has to be
able to send one customer's report (a missed month, a retry) or send a test to themselves, and neither is a subset of
the configured projects and contacts.

| Flags | Projects | Mailed to |
|---|---|---|
| none | `TIME_CARD_REPORT_PROJECT_KEYS` | each project's derived contacts (as scheduled) |
| `--project-key=KEY` | only `KEY`, whether configured or not | its derived contacts |
| `--project-key=KEY --to=a@x,b@y` | only `KEY` | the list, one mail, all in To |
| `--to=a@x,b@y` | every configured project | the list, one mail per project |
| any of the above plus `--cc=c@x` | unchanged | unchanged, plus Cc on every mail |

`--to` goes out with the **raw mail client**: no `[Test copy]` rewrite and it wins over a `debug` list (the operator
chose the audience, and may be re-sending to a customer on purpose). Without `--to` the task's normal sender
(debug mode included) is used. Each address is validated with `net/mail` (bare address, no display name, any invalid
one is refused, at most 50 per list); contacts are not fetched when `--to` is given. Like every run-now it writes **no
ledger row**, so it can mail a period the schedule already sent, and the start-of-run WARN says so. The window,
project count and recipient counts are logged (counts only, never addresses). The other tasks refuse `--to` and
`--project-key` as `not supported by task <name>`.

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

## `cmd/server` is the ONLY package main in this component

> **Do not add a second directory under `cmd/`, and do not add `package main`
> anywhere else in this module. It breaks the Choreo build.**

Choreo builds this with the Google Go buildpack, which picks the package to
build by running

```
go list -f '{{if eq .Name "main"}}{{.Dir}}{{end}}' ./...
```

With exactly one result it builds that. With two it cannot choose, falls back
to the module root, finds no `.go` files there and fails the build with

```
no Go files in /workspace
```

The failure names neither of the offending directories, so it reads like a
broken build path rather than an extra main package. It has happened twice:
`cmd/availdiff`, then `cmd/mockdashboard`.

A development tool that needs its own entry point belongs outside this
module, or as a test helper, or behind `GOOGLE_BUILDABLE=./cmd/server` set on
the Choreo build — but the default assumption here is one `cmd/` directory.

## Running locally

```bash
# from operations/csm-scheduled-tasks
go run ./cmd/server
```

Runs exactly one tick against whatever `CUSTOMER_ENTITY_SERVICE_BASE_URL` points at, then exits — there is
no server to leave running.

## Commands

```bash
go vet ./...              # vet
go test -race ./...       # race-detector tests
```

**Logo size is set by height, not width.** Every logo `<img>` in `internal/notify/templates` has a `height` attribute and `style="height:30px; width:auto"` (30 is the old 120px width divided by the built-in logo's 1277 x 317 ratio), so a configured logo shows at the same height the built-in one has and keeps its own proportions. The built-in logo looks as before. `TestEveryLogoIsSizedByHeight` enforces it for a new template.
