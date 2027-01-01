# Team schedule and alerts

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## A responder slot can be another team's (`team_member.alert_tier_team_id`, 0391)

Someone a rotation moves onto a CRE team without making them a member (the Brazil rotation onto
Americas) holds that team's responder slot on their **own** membership row: `alert_tier` plus
`alert_tier_team_id` = the team it is for (NULL = the row's own team). So a reader of `alert_tier`
must decide which: the slot's team is `COALESCE(alert_tier_team_id, team_id)` (the unique index,
the team-members read the pager uses, readiness), and a row's own tier is `alert_tier` only where
`alert_tier_team_id IS NULL` (Rota Settings, the own-team Case Paging row). Reading `alert_tier`
alone pages the person for the wrong team. A new writer of a tier goes through
`oneSlotWithALentOne` (locks all the person's memberships in id order): a person holds one slot
wherever a lent one is involved, across all their teams. A new write that makes someone a team's
lead or head calls `clearLentSlotOnPromotion`, or they stay that team's responder. Details: `docs/specs/team-schedule.md`,
"Responders on a rotation".

## SME leads for CRE case Git issues (`/team-schedule/sme-git-issue-alerts`)

Migration 0311; details in `docs/specs/team-schedule.md`, "SME leads for CRE case Git issues".
Two choices to keep:

- **The three product SME teams are typed `sme-integration`, `sme-apim`, `sme-iam`** and belong
  to the CRE case flow, not the SRE -> SME incident page. `routeGroupWhere` (Alert Settings route
  and room options) leaves out every team in `sme_git_issue_team`; a new reader of SME teams for
  the incident flow must leave them out the same way. Since 0321 each has an SME roster (its own
  rota, Day and Night windows, L1-L3 turns), so the Roster, the catalogue and the paging
  readiness SME teams include them. The catalogue reads their members from `sme_git_issue_member`
  (lead from `sme_git_issue_lead`), active internal users only (`smeGitIssueActiveInternal`), and so
  do `UserInTeam`, the lead lookups (`LeadsTeam`, `LeadTeamsFor`, `LeadFamiliesFor`) and the Rota
  Manager checks (`RotaMarkerTeamsFor`, `ListRotaMarkers`). Removing a member also removes
  their upcoming turns on the team (`DeleteMember`, one transaction), and a turn write that puts
  someone on the team holds that member's row (`lockSMEGitIssueMember`, `FOR KEY SHARE`, 409
  `sme_team_not_member`) so it and a removal serialize: a new turn (`CreateAssignment`), a turn given
  to another person (`UpdateAssignment`'s swap) and a range apply. An edit that keeps the same person
  and a window clear put nobody new on the team and take no lock. The ordinary `team_member` writes refuse these teams (409 `sme_git_issue_team`), and a
  new team whose `sme-<key>` type is taken is a 409 (one rota per type, so it would share one), and the worklog report's
  rota reads leave out every turn on these teams. `POST .../teams` adds the rota in its own
  transaction (`team_schedule_ensure_sme_git_issue_rota`). Settings `rounds` is fixed at 3.
  Settings `priorities` (0323, `TEXT[]`, default `{P0}`, a check keeps it within P0-P3 and with
  P0) is which Git issue priorities call: P0 always, P1-P3 when switched on. A save without it keeps
  the stored set (`COALESCE`), so an older page cannot reset it; `canonicalSMEPriorities` adds P0
  and orders the rest, and refuses anything else with a 400.
- **Their members live in `sme_git_issue_member`, not `team_member`** (0313). `team_member` is read
  by rotas, worklog/timesheet reports, CR approvals, escalations and profiles; a product SME put on
  one of these teams must not appear in any of them through `team_member`. Their own team's SME
  roster (0321, above) is the one rota they do appear on, read from `sme_git_issue_member`. A lead must be a member, and the database holds
  it: `sme_git_issue_lead (team_id, user_id)` references the member row (0313), so a racing lead
  write and member delete can't both commit (the delete answers "is a lead", the lead write "not a
  member"). Re-pointing a team's repository is refused (409 `sme_team_scoped_leads`) while a lead is
  called for a product the new repository has not got; a lead write takes the same team-row lock and
  re-checks its products against the current repository (409 `sme_team_repository_changed`), so the
  two can't race past each other. A blank product entry is a 400, never "all
  products". The SME writes refuse a body that is not a JSON object (`decodeSMEObject`): `null`
  decodes into an empty request, which for a lead would mean all products.
- **Their settings live in `sme_git_issue_setting`, not `paging_ladder_value`.**
  csm-notification-service decodes the saved ladder values strictly, so a key it does not know
  yet would make it refuse every saved setting, CRE and SRE included.
- **The `case.github_issue_opened` event is queued in `event_outbox`, never only published.**
  A P0 issue whose one publish failed would otherwise call nobody. `Record` writes the queue
  row in the record's transaction; the service publishes it at once and
  `CaseGitIssueOpenedDrainer` retries what failed (`OutboxDrainer` / `OutboxQueue`, shared with
  the ACP reactivation notices, by entity type). Every `event_outbox` drainer filters on its
  own `entity_type`, so a new type there needs its own drainer and nothing else.
- **An issue seen on GitHub calls too, case or no case** (`WithSMEGitIssueTrigger`, in front of
  the issue sync on `POST /github/deliveries`). An `issues` delivery that opens an issue with a
  priority label (P0-P3, the highest when there are several), or adds one, in a repository in
  `sme_git_issue_team` queues the same event with that priority. Every priority is queued:
  csm-notification-service calls only those switched on (P0 always), and keeps nothing for one that
  is off, so a P2 seen while P2 is off does not stop the issue calling once it is raised to P0
  (`QueueObservedGitIssue`), with the case if the portal recorded the issue. It runs before the sync
  because the sync skips unmapped repositories and our own account's issues. If the event cannot be
  queued, the sync still runs and then the delivery fails, so it shows as failed on GitHub and can be
  redelivered (the sync answers the redelivery as already applied); a failed publish is the
  drainer's to retry and fails nothing.
- **The issue sync skips an SME team's repository** (`IsSMETeamRepository`, skip reason
  `SkipReasonSMETeamRepository`) before the claim and before any config-file read or token
  use: those repositories send webhooks only for the recorder below. The handler logs that
  skip at DEBUG, every other outcome at INFO. A failed lookup is returned (the
  delivery answers 500 and stays retryable, but GitHub does not redeliver on its own: the
  delivery must be redelivered by hand from the repository's webhook settings, or by a
  recovery script; the recorder is idempotent, so that is safe), never read as "not an SME
  repository".
- **The stop check reads what the webhooks stored, not GitHub** (migration 0315,
  `WithSMEGitIssueStateRecorder`, `GET /sme-git-issues/status`, service credential
  only). The calls stop when the issue is assigned and "In Progress" on a project
  board, or closed. The recorder wraps the P0 trigger on the delivery handler and
  records every `issues` / `issue_comment` delivery for an SME repository (state,
  assignees, node id) and every `projects_v2_item` delivery for one of those issues'
  board items, with or without an event publisher. Board events come only from an
  **organization** webhook (GitHub sends them to no repository webhook), which sends
  every board in the organization: an event whose issue's node id is not yet in
  `sme_git_issue_state` is held in `sme_git_issue_board_pending` (0322) and applied
  when the issue is first recorded (GitHub does not deliver in order; dropping it
  lost an "In Progress" set in that window), and held rows go after 3 days. Record
  and RecordBoard take an advisory lock on the issue node id, so a held event can't
  commit after its issue already took the held ones. A failed write fails the delivery before the
  trigger and the sync run (every write is safe to repeat). Ordered by GitHub's own
  `updated_at`; it is whole seconds, so an issue snapshot with an equal one keeps
  only what both say (the assignees both name; closed only when both are). Board
  events at an equal second likewise never depend on arrival order: removed if
  either says so, a value kept only if both agree (else cleared). A held event
  past 3 days is never applied. A deleted or archived item is kept, marked removed, and an edit never
  brings it back. Only the board field named "Status" counts (recorder and `Status()`,
  ignoring case and leading or trailing spaces): its option "In Progress" (`smeGitIssueInProgress`) takes
  the issue, and another field with an "In Progress" option does not. Another field's
  edit is passed as `RenameOnly` and records that field's name (GitHub sends no
  rename event, so a renamed Status field stops counting at its next edit) and its
  value, in order: for a recorded issue it is stored like a Status edit, so an
  older "In Progress" delivered after it never comes back once another item's edit
  names the field Status again; for an issue not recorded yet only a held value is
  updated (`recordRenameOnly`, which takes the issue locks before the field-name
  row, in `RecordBoard`'s order). A field's
  name is kept per field (`sme_git_issue_board_field`, 0324), ordered by `updated_at`
  like a value: a delayed older delivery never renames it back, a Status edit made
  before a rename never brings the old name back, and two at one second stay Status
  only if both say Status, whichever arrives first. `Status()` reads that name (the
  value's own copy only for rows from before 0324). A draft item's Status edits are
  held under `draft:<item>` and move to the issue on `converted`; the conversion is
  remembered for 3 days (`sme_git_issue_board_conversion`, 0324), so a draft edit
  delivered after it goes to the issue instead of being held for nobody.
- **Only an active internal user counts as a lead.** `smeLeadSelect` joins on `is_active` and
  `user_type = 'INTERNAL'`; the pager reads that list, so a lead who leaves or becomes external is
  never called. The row stays, so one who comes back is a lead again. Only the delivery handler is wrapped: `githubSync`
  stays unwrapped because the `WithGithub*` options set fields on it in place. Needs the GitHub
  integration on (the route), each SME repository's webhook sending Issues events, and the
  organization webhook sending Projects v2 items, both to `operations/csm-webhooks/github`
  with its one secret.

## Team Schedule public holidays

Code: `internal/holidays` (the two clients), `service/public_holiday_service.go`,
`repository/public_holiday_repo.go`, `handler/public_holiday_handler.go`; tables
`team_schedule_public_holiday` and `team_schedule_person_location` (migration 0283).

- **Source** is the leave app's: `GET /holidays?countries=<country>&startTimeMin&startTimeMax`
  on the calendar-events service (people-ops-suite `calendar_events:fetchHolidaysForCountry`).
  An all-day event's end date is exclusive, so it becomes one row per day (`expandEvents`,
  as `getHolidaysFromEvents`); timed events are skipped. Two holidays on one day are one row,
  titles joined with " / ".
- **Whose holiday:** the employee-service location (`employee(email){location}`, as
  `employee:getEmployeeLocation`), stored per member. Unknown: India for a member of the
  India team (the team absence kind `ALLO_IND` moves people to), else Sri Lanka. The country
  string is the leave app's (`Sri Lanka`, `India`), passed to the calendar service as is.
- **Refresh:** daily (first run two minutes after start) in every replica, and on demand
  with `POST /team-schedule/public-holidays/refresh` (service credential, 202, background).
  One run at a time per process. It upserts the current and next year for every country in
  use plus the two fallbacks. A failed or empty country-year keeps what is stored, so a
  transient answer never wipes a year. Re-running is safe. The daily run starts **always**,
  calendar configured or not: with neither `HOLIDAY_CALENDAR_*` nor `HR_ENTITY_*` it fetches
  nothing but still places the Public holiday tags for the stored (manual) days.
- **Added by hand** (migration 0293, `team_schedule_public_holiday.source` = `CALENDAR` /
  `MANUAL`, `updated_by`): where no calendar is configured (prod today) this is the only
  source. `GET /team-schedule/public-holidays?from&to&country` (internal staff, at most 366
  days) lists the stored days with their source, the countries (stored ones plus Sri Lanka
  and India) and `canEdit`; `POST /team-schedule/public-holidays {country, holidays:[{date,
  title}]}` (up to 200 days, last year to two years ahead) stores them as MANUAL, a day
  already stored taking the new title; `DELETE /team-schedule/public-holidays/{country}/{date}`
  removes any stored day (404 when none). Writes are for a portal admin or a rota admin of
  any family (`HolidayEditorCheck`, `schedule_holiday_editor.go`); a lead or Rota Manager may
  not, because a holiday is per country and shared by every family. Each write places the
  tags again in the background (`placeSoon`, past the request deadline), which also takes
  away a removed day's untouched tags. **The refresh replaces only CALENDAR rows**
  (`ReplaceCountryRange`): it never deletes a manual day or retitles one, so a calendar
  configured later cannot wipe what was added by hand.
  The portal uses these same routes in two places: Rota Settings > Public holidays (a year, a
  paste or a file), and the Team Schedule roster's day header, which in edit mode opens that
  day's holidays to mark one (country and name) or clear one, for a reader with `canEdit`. Both
  the roster and This week mark a stored day's header PH (YE-VAC when every day stored there is
  a year-end vacation day), every country, named on hover. The list carries `updatedByName`
  (the `"user"` display name, else first and last name, for `updated_by`; absent when unknown or
  when neither is set, never the login, which can be an email), so the portal names who added a day
  and never shows the email.
- **Year-end vacation** (migration 0390): a stored day has a `kind`, `PUBLIC_HOLIDAY` (default,
  every calendar row) or `YEAR_END_VACATION` (only by hand: `POST` with `kind`). A day already
  stored takes the kind sent; with no `kind` (the Rota Settings paste or file) it keeps its own and
  a new day is a public holiday. One vacation add spans at most 31 days from its first day to its
  last, `maxVacationDays`, else 400, because one save tags every CRE member of the country for each
  weekday, and the portal's own limit is the same. The portal clears a whole vacation through the
  same per-day `DELETE`, one day after another, with `?kind=YEAR_END_VACATION`: the delete itself
  checks the kind, so a day that became a public holiday meanwhile is a 404 and stays. A vacation
  day is tagged with `YE-VAC` "Year-end vacation" instead
  of `PH`, same bucket, family, timesheet and rota rules (`HolidayTagKindCodeFor`), but its own
  colour token `VAC` (teal; PH is `EXC`, orange), so the portal tells the two apart everywhere.
  `team_schedule_holiday_tag_placed.kind` records which one a placement was, and a placement
  whose day is no longer stored **with the same kind** counts as cancelled: its untouched tag is
  removed and the next run places the other kind's (`PlaceHolidayTag` re-reads the kind under
  `FOR SHARE` and places nothing when it changed; `PlacedBetween`, behind the availability reads and
  the reminders, leaves such a placement out at once, before the cleanup runs). A placement whose tag
  a lead removed or changed moves to the day's new kind instead (`RemoveCancelledHolidayTags`), so
  whoever was made available stays available; it is forgotten only when the holiday itself is gone.
  `DueReminders` skips vacation days: a notice
  per team per day of a two-week break would only repeat itself. Covered by
  `TestHolidayAvailabilityRepository_DayChangesKind` and `..._KindChangeKeepsALeadsRemoval`.
- **Read:** `POST /team-schedule/public-holidays/search` reads only the stored copy, so the
  roster works while the services are down. A holiday is not leave and moves no shift.
- **Working on a public holiday (CRE only)**, `service/holiday_availability_service.go`,
  `repository/holiday_availability_repo.go`, `handler/holiday_availability_handler.go`, same
  migration (0283):
  - **The tag.** After every successful refresh (`WithHolidayTagPlacer`) the Team Schedule
    places a `PH` "Public holiday" tag (ALLOCATION, `excludes_from_timesheet`, family CRE,
    colour EXC, note "<title> — public holiday in <country>", actor `team-schedule-holidays`)
    on every member of a rostered CRE team (management left out) for each coming weekday holiday
    of their country, however far ahead (two years at most, a guard against a mistyped year), so
    the roster shows a holiday's tags as soon as it is stored; a past day is never tagged. Leave
    marked later over a tagged day cuts the tag out (`ApplyAbsence`), so an early tag blocks
    nobody, and since the placement is recorded the tag does not come back. Like every tag it takes the day off the timesheet (the
    worklog's `worklogLeaveQuery` rule) and the person off the rota (`absenceOn`), so Case
    Alerts does not call them. A lead or rota manager makes somebody available by removing the
    tag; then the person is on the rota and called as usual. No worklog or Case Alerts code
    changed.
  - **Placed once.** `team_schedule_holiday_tag_placed` (unique on user and day) records each
    placement and is kept after the tag is removed, so a removed tag is never placed again. A
    day the person already has any tag on (leave wins) is skipped and tried again the next day.
    A weekend holiday gets no tag. A holiday the calendar drops takes away its tags that nobody
    touched (still one day, created and updated by the actor) and forgets the placements. So does
    a tag whose country is no longer the person's (location changed, the India team became known)
    or whose person left CRE (`RemoveMisplacedHolidayTags`, every run); their own country's holiday
    is then placed. An empty member read removes nothing.
    **Removal versus a run already placing:** `PlaceHolidayTag` tags only a day still stored and
    holds that holiday row `FOR SHARE` until the tag commits, so a removal (by hand or by the
    calendar) waits for it and the cleanup it starts sees the tag; and the cleanup never
    forgets a placement whose tag is still standing untouched (one committed after its read),
    so the next run removes that tag instead of leaving it with no record. A tag the cleanup
    removes has its placement forgotten by its tag id in the same transaction, so a holiday
    stored again meanwhile cannot leave a placement with no tag. Both are covered by
    `TestHolidayAvailabilityRepository_RemovedHolidayRace`.
  - **Fully marked** = every rota turn (`is_rotation` assignment) the team holds that day has
    its person available (no tag that day) **and** the team is confirmed
    (`team_schedule_holiday_confirmation`, one row per team and day). Confirm
    (`PUT /team-schedule/holiday-availability/{teamKey}/{date}/confirmation`) and withdraw
    (`DELETE`) need a user token of whoever may change the team's rota (`RotaWriterCheck`: its
    lead, its rota manager, a CRE rota admin or the CRE/CS head, a portal or CSM admin); a
    confirm is refused with 409 `holiday_turns_uncovered`, naming the turns, while a turn has
    nobody. Statuses: `NEEDS_MARKING`, `AWAITING_CONFIRMATION`, `CONFIRMED`,
    `NEEDS_ATTENTION`. **Nothing uses the confirmation any more**: the portal dropped the
    "Public holidays coming up" card that offered it (adding the holiday places the tags, and a
    lead removes the tag from whoever works), and it no longer decides any reminder. The routes
    and the table stay until they are removed on purpose.
  - **Reads.** `POST /team-schedule/holiday-availability/search` (internal staff, at most 70
    days): one entry per team and day with each member's status (TAGGED / AVAILABLE / AWAY),
    the uncovered turns, the confirmation and `canConfirm` for the caller.
  - **Reminders** (service credential only, for csm-scheduled-tasks'
    `holiday_availability_reminder`): `POST .../reminders/due {today}` lists, per team and
    holiday in the next 14 days, the one `notice` not yet recorded (whether or not the team is
    marked; a holiday stored within 14 days still gets it), with the team's leads and rota
    managers; `PUT .../reminders/{teamKey}/{date}/{stage}` records it
    (`team_schedule_holiday_reminder_sent`). The `week` / `two_days` / `one_day` follow-ups are
    no longer due; they stay valid to record, as older rows carry them. The task copies the
    CRE rota admins on each notice.

## Stopping call alerts by hand (`POST /call-alert-stops`, migration 0325)

`CallAlertStopService` (`internal/service/call_alert_stop_service.go`) lets an allowed person stop a
call chain that is ringing now. Routes (registered with the paging chain routes in `routes_team_schedule.go`):
`GET /call-alert-stops/permission[?targetType=]` (`{canStop}`) and `POST /call-alert-stops` (`{targetType, targetId,
reason}` → 202 with the saved stop). The CSM portal backend proxies both behind `PermView` (a rota
admin may hold only the view role), so this check is the only one.

- **Who**: `canStopCalls(targetType)` over the paging caller authority (`pagingAuthority`). The portal
  admin and a head (CRE or CS) may stop anything; so may a holder of an `AUTH_ADMIN_ROLES` token role
  (`holdsAnyRole`, read as portal admin, as `rota_access_service` checks admins). Otherwise the rota
  admin of the family whose calls they are: a CRE rota admin a `case`'s, an SRE rota admin an
  `incident`'s; a `git_issue`'s or `mail_alert`'s any CRE/SRE/SME rota admin. A `case`'s calls also
  the Americas Team Lead (`americas_team_lead` on any team, `pagingAuthority.americasLead`), at any
  hour: they cover CRE at night with nobody else there to stop a false alarm. No `targetType` on the
  permission read ("may stop anything?") is any of these people. So an SRE rota admin is refused on a
  case, and a CRE rota admin or the Americas Team Lead on an incident (403 naming who may). No other
  team lead: a stop silences the calls for everyone. The caller must be internal with an email (403 otherwise). An unknown `targetType` on the
  permission read is a 400. The Call alerts tab (`GET /call-alert-chains`) uses the same check.
- **Targets** (`normalizeStopTarget`): `case`/`incident` a UUID (lower-cased), `git_issue`
  `owner/repo#n` (lower-cased, the SME pager's schedule id, at most 300 characters: the column), `mail_alert` a rule name (trimmed, at most
  200 runes, no control characters). Reason: control characters collapsed, 3 to 500 runes. Anything else
  is a 400 before anything is saved.
- **Order**: the row is saved in `call_alert_stop` (migration 0325: target, reason, requester email,
  `requested_on`, `published_on`), then `paging.stop_requested` is published on the main topic keyed by
  the target, then `published_on` is set. `requestedAt` is RFC 3339 with its fraction of a second, so the
  notification service can tell a chain started later in the stop's own second. A publish failure is a 503 and leaves the row without
  `published_on`; no publisher configured is a 503 before saving. A failed `published_on` write only logs.
- **The event names the person by name** (`requestedBy`, the `"user"` row's name; empty, or one holding
  `@`, becomes "someone"), never by email. The notification service no longer shows it: its card, case
  note and the Call alerts tab say only "Stopped manually: <reason>". The person stays in `call_alert_stop`.
- What stops, and that only the running chain stops, is the notification service's
  (`integrations/csm-notification-service/CLAUDE.md`, "Stopping calls by hand"). It decodes the event
  strictly: **deploy it first**.
- Logs carry the stop id and target type, never the target id, reason or email.
- Tests: `call_alert_stop_service_test.go` (who may, targets, refusals, the published payload, never an
  email as the name).

## Call alert chains (`/call-alert-chains`, migration 0326)

`CallAlertChainService` (`internal/service/call_alert_chain_service.go`) keeps the latest snapshot of each
case and incident call chain for the portal's Call alerts tab. csm-notification-service pushes it (its
`CLAUDE.md`, "Reporting call chains to entity-service"); the live state stays in its Redis.

- `PUT /call-alert-chains/{chainId}` (`serviceOnly`, and an internal caller with no user token): 204. The id
  is `<CRE|SRE>:<case|incident>:<targetId>:<started, Unix ms>` and must match the body (Unix seconds
  still accepted from an older sender; milliseconds keep two chains started within one second apart). `validateChainReport`
  bounds everything (levels `L0`-`L9`, issue codes `^[A-Z_]{1,40}$`, known outcomes and statuses, names
  required and never holding `@`, at most 200 calls a level), so a bad report is a 400 and nothing is stored.
- **Upsert** (`call_alert_chain_repo.go`, one transaction, under an advisory lock on target and ladder so two
  processes reporting at once cannot both leave a chain running): only a `running` row takes an update, and only from
  a report at least as new (`reported_on`), so a late or duplicate report never rewinds an ended chain.
  **Call outcomes only move forward** (`writeChainRow`, `mergeChainOutcomes`; the stored row is read
  `FOR UPDATE` and merged in Go): a call `called`, `posted` or `failed` in either report wins over
  `scheduled` or `cancelled` in the other (matched by level, attempt, time and name, and among calls
  alike in all four, two people with one display name, by their order in the level), in both
  directions, so a running report never undoes one and an ended or newer row still takes one. That
  is how a call that went out while the chain was being stopped (its end froze it as cancelled) is
  shown called, whichever report arrives first. Nothing else about an ended row changes. Then
  any older running row for the same target and ladder becomes `replaced` (ended at the new chain's start). A
  report under the seconds id (an older sender) is stored under the millisecond id
  (`millisecondChainID`, from `started_on`), and a row stored under the seconds id before (same prefix,
  same second, same `started_on`), running or ended, is renamed to the millisecond id, so the chain has
  one row whichever form arrives first. When both ids are already stored (reported before that), the
  seconds row is folded in before it is deleted (`foldLegacyChainRow`): it replaces a running
  millisecond row when it ended or was reported later, an ended millisecond row keeps its end, and no
  call outcome is lost either way.
- `GET /call-alert-chains?targetType=&targetId=`: newest first, at most 10. The same people as
  `canStopCalls(targetType)` (`stopCallsCaller`, shared with the stop service): a case's chains for a
  CRE rota admin or the Americas Team Lead, an incident's for an SRE rota admin, both for the portal
  admin and the heads; anyone else 403.
- Audited (`register_audit`, `snapshot` and `reported_on` left out: they change on every report).
- Tests: `call_alert_chain_service_test.go`; the merge in `call_alert_chain_outcome_test.go`; the lock in
  `call_alert_chain_repo_integration_test.go`, late outcomes and the fold in
  `call_alert_chain_outcome_integration_test.go` (real Postgres).

## Case Alerts group routes reference the assignment group (migration 0243)

`paging_group_route` (0233) matched an incident's assignment group by its typed name only.
0243 adds a nullable `group_id` (FK `"group"`, `ON DELETE SET NULL`), a unique partial index
`(ladder, group_id)` and a backfill where exactly one `"group"` row has the route's name;
`IF NOT EXISTS` throughout, re-runnable. `SaveRoute` with a `groupId` (Alert Settings picks it from
`routeOptions.assignmentGroups`, the active support groups, `supportGroupSetSQL`) stores the
group's own name and id, 400 when the id is not one of them. `ListRoutes`/`Runtime` read the
group's current name through `group_id`, so a rename of the group keeps its route.
`CaseAlertSettings.unmappedGroups` (SRE viewers only) lists the support groups no enabled SRE route
covers, no team is named after and the running config does not route (an alias or a default group in
the notifier's last report, `running.groups.SRE`; without a report only routes and team names count):
csm-notification-service posts their incident cards to the shared SRE room. Deploy entity-service before the BFF and webapp that send `groupId` (strict decoding).

**An SRE assignment group's own chat room (migration 0244).** `paging_chat_room.group_id` (FK
`"group"`, `ON DELETE CASCADE`; a check keeps such a room SRE-only with no team, teamless flag or
channel) gives one support group a webhook of its own; the room scope index became
`paging_chat_room_scope_group_uq` on `(ladder, team_key, group_id)` (the old
`paging_chat_room_scope_uq` is dropped, so deploy this build with the migration: the old build's
`ON CONFLICT` names the old index). `SaveRoom` with `groupId` checks it against the support-group
set (`AssignmentGroupByID`) and defaults the label to the group's name; `ListRooms` returns the
group's current name; `Runtime` sends a group room only with its URL, as `groupId`/`groupName`. A
group with an enabled room that has a URL is not listed in `unmappedGroups`. `routeOptions.
assignmentGroups[].services` lists each group's services by name (one aggregate over `service`).
Only the chat space follows the group: who is called still follows its route.

**Who may see and change each family's Case Alerts settings** (`whoIsAsking`): a CSM or
portal admin and the CS head (`cs_head` on any team): all three families; the CRE rota admin and
the CRE head (`cre_head`): CRE; the SRE rota admin: SRE; the SME rota admin: SME. Seeing and changing
go together, and another family's rooms, routes, values and running report are never sent. The saved
values include each ladder's own switches (`enabled`, `channel` for CRE, SRE and SME;
`safety.maxCallsPerLadder` 1-50, `safety.callWithoutVerifiedLeads`, `safety.callHeadsWithoutLowerTiers`
for CRE and SRE), so they follow the same per-family rule.
