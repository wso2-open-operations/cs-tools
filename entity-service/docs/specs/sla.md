# SLA clocks — storage, pause/resume, breach

How entity-service stores and drives SLA clocks. Breach *alerting* (Chat/email) is not done here; see
[csm-notification-service spec, section 3.2.1](../../../integrations/csm-notification-service/docs/spec.md).

## Storage

- **`sla_policy`** (migration `0047`) — the rules. One row per policy: `target` (`RESPONSE` / `WORKAROUND` /
  `RESOLUTION`), `duration`, `schedule` (a calendar name; `WSO2 Business days` skips weekends, anything else is
  wall-clock), and five condition columns: `start_condition`, `stop_condition`, `pause_condition`,
  `resume_condition`, `cancel_condition`. `when_to_cancel` / `when_to_resume` say how cancel/resume are decided
  (see below). `applies_to` (migration `0312`, nullable, only `PRODUCT_DISCUSSION` allowed) names an explicit policy
  family: NULL rows (all today's) are classified by condition markers and are the only rows case and incident
  resolution list; a tagged row is listed only by its family's resolver and never reaches a case or incident.
- **`sla`** (migration `0048`) — one row per clock instance: `work_item_id`, `sla_policy_id`, `stage`
  (`IN_PROGRESS`, `PAUSED`, `ACHIEVED`, `BREACHED`, `CANCELLED`, `COMPLETED`), `is_active`, `start_on`, `duration`,
  `paused_on`, `pause_duration` (completed pause segments), `has_breached`, elapsed/remaining columns.
  A work item can have several rows per target (two matching policies, or a reset); readers take the latest.
- **`sla_live`** (view, migrations `0204`/`0245`/`0272`) — the read path. It computes elapsed %, remaining time,
  `has_breached` and stage at query time (wall-clock since `start_on` minus `pause_duration`), so nothing writes
  a recompute on a timer. All SLA reads go through it.

## Conditions

Condition columns use a small predicate language (`internal/slacondition`): `^` is AND, `^OR` ORs a clause with
the previous one, `^NQ` starts a new OR'd group. It is evaluated against the case's current facts (state,
priority, case type, project type, product, whether a CS engineer has replied, workaround provided, fix ETA
shared, has-account, created date). An unknown field never matches and never panics.

## Lifecycle (`internal/service/sla_engine_service.go`)

| Trigger | What happens |
|---|---|
| Case created | Every active policy whose `start_condition` matches registers a clock (`RegisterClock`; unique per work item + policy). |
| Severity / case-type change | Existing clocks are cancelled and fresh ones registered (`ReviseClocks`) — a new `start_on`. |
| State change or field change | Each open clock is evaluated against its **own** policy, in this order: `stop_condition` true → complete; cancel rule → cancel; `pause_condition` true → pause; resume rule → resume. Then any policy that newly matches is registered. |
| Case closed | Every open clock is force-completed, as a safety net on top of the stop condition, unless a matching cancel rule cancels it first. |
| Qualifying CS-engineer comment | Completes the RESPONSE clock. |

Cancel rule (`when_to_cancel`): `CANCEL_CONDITIONS_ARE_MET` (default) cancels when `cancel_condition` is true;
`START_CONDITIONS_ARE_NOT_MET` cancels when `start_condition` stops matching; `NEVER` never cancels.
Resume rule (`when_to_resume`): `RESUME_CONDITIONS_ARE_MET` (default) resumes when `resume_condition` is true;
`PAUSE_CONDITIONS_ARE_NOT_MET` resumes when `pause_condition` stops matching.

## Pause

Pausing sets `stage = PAUSED` and `paused_on`. Resuming adds the finished segment to `pause_duration` and clears
`paused_on`, so elapsed time = wall-clock since `start_on` minus pauses. Business-day clocks do the same
arithmetic on the business calendar (`internal/businessdays`, `America/New_York`). Which calendar a
schedule uses is decided in one place, `internal/slacalendar` (`For`, `NonFlatFor`); any schedule it does not
know is flat wall-clock time. `CS 12x5 IST` and `CS 24x7` are calendars only for a product discussion policy
(`sla_policy.applies_to` set): a case or incident policy (`applies_to` NULL) with one of those names stays flat,
as before they existed, and only `WSO2 Business days` is a calendar for it. The SQL routing in
`sla_engine_repo.go` (`calendarRoutingExpr`) applies the same rule.

## Product discussions

`PRODUCT_DISCUSSION` work items (internal GitHub issues raised from a case) run on the same engine through their own
subject (`internal/service/sla_product_discussion.go`, repository `sla_product_discussion_repo.go`). Their policies are the
seven rows of migration `0312` (`applies_to = 'PRODUCT_DISCUSSION'`, source `CSM`), two clocks per priority: an
Acknowledgement/Response clock (target RESPONSE) and a Resolution clock (target RESOLUTION). P0: Response 1h on
`CS 24x7`, no Resolution. P1: Acknowledgement 8h, Resolution 24h, both `CS 24x7`. P2: 12h / 24h and P3: 12h / 60h on
`CS 12x5 IST` (Mon-Fri 09:00-21:00 Asia/Kolkata). No priority (a Feature Request), no clock.
Facts:
`priority`, `state` (CLOSED when the GitHub issue is closed; REOPENED when a GitHub reopen is newer than the board's
last move to Resolved/Closed; else the board status; OPEN when not on a board), `waits_on` (CS only for
WAITING_ON_CS), `github_state`, `category`, and `acknowledged` ("TRUE" once `github_issue_link.first_response_on` is set: the creation time of the
first GitHub comment by a login outside `GIT_INTERNALS_BOT_LOGINS` that is not an echo of a portal comment, written by the
webhook or the reconcile first-response phase; no comment is stored; a comment deleted on GitHub still counts). Only WAITING_ON_CS pauses; RESOLVED or CLOSED stops. The RESPONSE clock also stops when
acknowledged (ACHIEVED at that comment's time) and its start condition carries `acknowledgedISEMPTY`, so a later
recalculation cannot register a second one.

- Status changes come from GitHub, so every write happens at the **event's** time (`*At` repository methods; the
  case paths still use the current time). A newest event is applied inline and then the clock is rebuilt; an older
  one only rebuilds. A rebuild replays `work_item_status_event` from the issue's creation (`github_created_on`) and
  ends with the link's current state when the history lacks it (backfill writes no close events).
- A reopen gets a new clock back-dated to creation; resolved/closed time does not count. A priority change cancels
  the old clock and back-dates the new one. Rebuilds are serialised per work item (advisory lock).
- A webhook `created` comment that sets or lowers `first_response_on` triggers the same asynchronous recalculate a status
  change does. Edits and deletes trigger nothing. A resolved/closed discussion that already has any product-discussion
  clock (retired policies included) is never given new ones by a recalculate (closed discussions keep their results);
  a reopen still registers through the applicable path.
- Product-discussion clocks are never published and never reach `/sla-status` (case-like types only).
- **Product-lead dashboard** (`GET /product-work-items/lead-dashboard`, `/timeseries`, `/items`; `internal/service/product_lead_dashboard.go`)
  reads both clocks of every open discussion through `computeProductDiscussionSLA` and buckets each one: `violated`
  (breached, clock not finished), `atRisk`, `onTrack`, `paused`, `finished` (ACHIEVED or COMPLETED) or `none`. Priority tiers are
  the `priority=X` terms of the active policies' `start_condition` (parsed with `internal/slacondition`), so a new tier is new
  policy rows only. `POST /product-work-items/sla-snapshots` (daily, service credential) stores each open discussion's buckets in
  `product_discussion_sla_snapshot` (0312; `?date=` may label it with today or yesterday in Asia/Kolkata, the state written is always the live one) for the trend; items and snapshots carry the effective state as `status`, and `options.statuses` lists the states an open discussion can have; rows older than 400 days are deleted. Nothing here changes a clock.

## Breach

A clock is breached when elapsed time reaches `duration` (`has_breached`, stage `BREACHED`). `BREACHED` stays
`is_active = TRUE` — a clock that ran out but is not yet satisfied is not finished. `ACHIEVED` and `CANCELLED`
set `is_active = FALSE`.

## Endpoints used by the notification service

- `GET /sla-status` — every active clock (internal callers only; page size default 500, max 2000). Used for the
  startup reconcile.
- `GET /sla-status/clock-state?workItemId=&target=` — the most recent row for one clock regardless of
  `is_active`, with `Found=false` when none exists. Used to re-verify a clock right before alerting.

## Project SLA report

`GET /projects/{id}/slas/report?from=&to=` (internal callers only; the CSM backend's `GET /generate-sla-report` calls it).
It is read-only and, like the other SLA reads, goes through `sla_live`, never `sla`, so elapsed time, stage and breach
reflect this moment.

- **Which cases.** Cases of the project created from..to inclusive (a date-only `to` covers the whole day, UTC). Only
  `case` work items; service requests, engagements and security reports are not in it.
- **Which clock.** The latest clock per (case, target) by `start_on`, with no `is_active` filter, because a report must
  include the clocks that already finished (the live status reads in `sla_status_repo.go` keep only active ones). A case
  with no clock for a target is still listed.
- **Target and elapsed.** The target is `sla_policy.duration`, never the clock's own `duration`. Elapsed is
  `live_business_duration`; a running `WSO2 Business days` clock is corrected in Go (`businessDayCorrectedLiveState`)
  exactly as the case SLA tab does, so the two never disagree. No `sla.source` filter: that column is gone.
  A finished clock whose stored elapsed time is missing (some rows never had `business_duration` written) is derived from
  its own `start_on` and `end_on`: business days (less its business pause) for a `WSO2 Business days` clock, wall-clock
  less its pause otherwise. If either timestamp is missing the elapsed time stays empty and the UI says "Not recorded".
- **Summary.** One row per case type (Incident, or Query for a `QUESTION` case) and severity that has a case. Per target:
  the 95th percentile (`percentile_cont`, linear interpolation) of the elapsed time of the clocks that **finished**
  (`ACHIEVED` or `COMPLETED`), the most common policy duration among the clocks, and three counts. **Met** finished within
  the target; **Missed** went past it, whether it finished late or is still running and already over; **Running** is still
  inside it (in progress or paused). A cancelled clock is in none. A still-running breached clock is only counted as
  missed: its elapsed time keeps growing, so it would otherwise push the percentile up for as long as it stays open.
- **Case rows.** Each case shows the elapsed time and status (`Met`, `Missed`, `Running`, `Paused`, `Cancelled`) of its
  three clocks.
- **Not available** when `SLA_DATA_SOURCE=servicenow` or `DATA_SOURCE=servicenow` (400): the Postgres clocks, or the local
  project and case rows, are not complete or the source of truth then.

## Caveats

- Every engine call is best-effort: a failure is logged and never fails the case request.
- `case_type` can only be `case`, `engagement`, `service_request`, `security_report_analysis` or `announcement`;
  a policy conditioned on a hosting type never matches.
- Service requests have SLA clocks but are UI-only; the notification service sends no breach alert for them.
