# Rota reminders, holiday availability reminders, availability recalculation

Read when changing rota reminders, holiday availability reminders, or availability recalculation.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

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

**It is inert until the upstream sync mirrors `service_offering_commitment`.** That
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
