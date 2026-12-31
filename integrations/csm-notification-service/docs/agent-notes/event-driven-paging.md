# Event-driven paging: SME calls, alert-email escalation, manual stop, call reporting

Read when changing SME calls for a Git issue (no calls while the saved SME alert setting is off; when it is on, P0 always passes the priority filter and P1 to P3 pass only when the saved priorities list them), alert-email phone escalation, stopping calls by hand, or reporting call chains to entity-service.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

### SME calls for a P0 Git issue from a case (`case.github_issue_opened`)

`internal/smegitissue` calls a product team's **SME roster** (L1, then L2, then L3) when a CRE engineer opens a
**P0** Git issue from a case, and the team's SME leads when the roster has nobody to call. Separate from
`internal/paging` and `internal/mailpaging`; it shares the Twilio client and `paging.EntityClient`
(`DialNumbers`, `AppendCaseWorkNote`, and `SMEGitIssueAlerts` and `SMETierHolders`, added for it).

- **Rules from a flow file.** `flows/sme.flow.yaml` (package `flows`, embedded, decoded with unknown keys
  refused, documented by `flows/alert-flow.schema.json`, which `flows_test.go` keeps in step with the
  decoder) holds the trigger (P0 to P3 can call; P0 always does, P1-P3 only when the saved settings'
  `priorities` list them, `priorityOn`, else the event is recorded only and nothing is stored, so the
  same issue raised to a priority that is on is scheduled then; a schedule already running for the
  issue keeps going, nothing restarts, and a case event for it still adopts the case, with that case's
  product leads (`teamLeads`), even when its priority has been switched off since, `adoptIntoRunning`), the default schedule (first call at
  10 min, then every 10 min), the stop rule and the limits the saved settings must keep within. There are
  always 3 rounds, one per roster level (`calls.who: smeRoster`, `resolve: [rosterTier, productLeads,
  teamLeads]`): a saved `rounds` is ignored, and the Alert Settings SME tab no longer offers it.
  A saved value outside them is ignored with a WARN and the file's value used (`CaseGitIssues.Effective`).
  A broken file turns the flow off at startup (logged), never the service.
- **Teams, leads, settings from entity-service** (`GET /team-schedule/sme-git-issue-alerts`, read on
  every event; teams, members and leads are kept on the portal's Rota Settings tab, the settings on the Alert
  Settings SME tab): the team is the one whose `repository` is the issue's; the leads (the roster's
  fallback) are those named for the issue's product, else the team's all-products leads. The portal now
  makes every lead an all-products lead; a product-scoped lead saved before still counts. Off unless the
  saved `enabled` is on. No team: a `NO_SME_TEAM` work note and nobody is called. A team with no lead still
  calls its roster; only a level that would fall back to the leads calls nobody.
- **Schedule** (Redis): `{smegi}:page:<repo>#<n>` (7 days) so a repeated event schedules once;
  `{smegi}:state:<id>` (the schedule as JSON, 48 h) and one sorted set `{smegi}:wake`. Every SME key
  carries the `{smegi}` hash tag, so all of them share one cluster slot: the production Redis is
  sharded behind one endpoint and refuses a script whose keys span slots (CROSSSLOT), which the
  untagged keys hit on the first prod P0. `pager_cluster_slots_test.go` fails any multi-key call that
  spans slots; a single-node Redis (miniredis, the local stack) would not show it. The marker, the
  schedule and its wake entry are written by one Lua script (`scheduleScript`), the marker last, so a
  crash never leaves a marker without calls; with nobody to call, the marker alone is set (SETNX) so the
  work note is written once. `RunTicker` (every `smegitissue.TickInterval`, 15s, fixed) claims a due
  entry by **leasing** it (`claimScript` moves its score to now + `claimLease`, only while still due: one
  replica acts), checks GitHub, calls the round when its time has come, and stores the next wake. The
  entry is never removed before that store, so a failed store or a dead replica is picked up again when
  the lease ends. A round is stored as placed ("placed, result not recorded") before anyone is rung, so a
  recovery never rings it twice and never drops the rounds after it (`pager_recovery_test.go`).
- **Stop check** every `observe.checkEvery` (1 min): closed stops it; so does an assignee plus a
  Status of "In Progress" on a project board the issue is on (`allOf: [issueAssigned, issueInProgress]`).
  With `caseResolved` in `stopWhen`, a linked case that is closed or has a solution proposed stops it too
  (`WithCaseState`, `paging.EntityClient.CaseState`: `GET /cases/{id}`, its `state` only; checked after the
  GitHub check, only when the schedule has a case). A case read that fails is logged and the calls go on.
  A failed check never stops the calls. The one source is entity-service (`EntityIssueChecker`, no GitHub
  token): `GET /sme-git-issues/status` (`paging.EntityClient.SMEGitIssueStatus`, a service credential:
  this service's client id must be in entity-service's `M2M_CLIENT_IDS`), which entity-service builds
  from GitHub's webhooks (its migration 0315) and answers `taken` by that rule; `takenBy` is the first
  assignee. Each SME repository's webhook must send **Issues**, and the GitHub organization
  needs an **organization** webhook sending **Projects v2 items** to the same `csm-webhooks` endpoint with
  the same secret (GitHub sends board events to no repository webhook). Without the board events the
  calls never stop on "In Progress", only on close. An issue it has no delivery for (`found: false`,
  logged as `errKind=issue_not_recorded`), a 404 from an entity-service without the endpoint, or an
  unreadable answer is an error: the calls go on. Deploy entity-service first; the other order is safe
  too, the calls just keep ringing. `SME_GIT_ISSUE_GITHUB_TOKEN` (the old GitHub check by an assignee
  plus a comment) is no longer read; a deployment that still sets it logs a warning at startup.
- **Who each round calls** (`pager_rota_test.go`): round N is level LN. At the round's own time
  `SMETierHolders` reads who is on duty on the team's SME roster (its Day 09:30-18:30 and Night
  18:30-09:30 IST windows, entity-service migration 0321; people on leave left out, and anyone the
  catalogue no longer lists among the team's members, who are its active internal members) and calls
  everyone holding that level. An empty L1 or L2 is skipped while someone holds another level; nobody rostered at
  all, nobody holding L3, or a roster that cannot be read calls the leads in that round instead, so a P0
  level is never silenced. A team with no lead still calls its roster. A schedule stored before the roster
  (no `teamKey`) keeps calling its own leads. The case notes say who was called at each level, and the
  call names the issue's priority ("A P two GitHub issue", `spokenPriority`; P0 for an older schedule)
  and asks the SME to assign the issue and set it to In Progress.
- **Calls**: each round calls everyone resolved for it (their CSM number from `DialNumbers`); `channel: log`
  or `CALL_SENDING_ENABLED=false` calls nobody and records "logged". `both` places the calls and posts a
  Chat card per round (who was reached, never someone with no number or whose call failed, or why
  nobody was, and how to stop the calls) and one when the calls
  end, to the SME team's own space (the team's name as the audience: `team.chat_webhook_url`), all in one
  thread per issue (`WithChat`, `notifications/googlechat_sme.go`; names only, no email or number). A card
  that fails is logged (WARN `Chat card not posted`) and never stops or repeats a call; a team with no space
  posts nothing. The case gets a work note when calls are scheduled and a summary when they end.
- **Issues with no case.** entity-service also sends the event for a P0 issue seen on GitHub in an SME
  team's repository, case or no case. With no case, `caseId`/`caseNumber` are empty (validation lets
  them be, and then does not match the entity id), the call names the issue number instead of a case,
  and nothing is written anywhere but the log lines. If the case's event comes later for the same
  issue, it is a repeat for scheduling, but the schedule adopts that case (`{smegi}:case:<id>`, first one
  wins): the case gets an "already scheduled" note at once and the end summary later
  (`pager_github_issue_test.go`). When the case names a product with leads of its own, those leads
  replace the GitHub event's all-products choice from the next round (stored with the adopted case). An adopted case that can't be read skips the step until the claim lapses, rather than calling the
  schedule's own leads. The link is written only while the schedule exists (`adoptScript`), so an
  ended schedule can't be adopted; a case whose event finds no lead but whose issue already has a
  running schedule adopts it instead of getting a "nobody is called" note; and the link is re-read
  after the GitHub check, so a case adopted meanwhile is used in that very round.
- **Each round that falls back re-reads the leads** (`stillLeads`): a scheduled lead who is no longer listed (removed,
  left, or no longer an active internal user, which the entity service leaves out) is not called. A
  failed read keeps the scheduled leads, so a missed read never silences a P0 round.
- **Ending the calls is one Lua step** (`finishScript`): it reads the case link and removes the
  schedule, the link and the wake entry together, so a case that adopts the schedule up to that
  moment gets the summary. If it fails nothing goes and no summary is written; the leased wake entry
  brings the step back to end it then.
  A "nobody is called" outcome marks only its note (`{smegi}:none:<id>|<case>`), never the schedule's
  `{smegi}:page:` marker, so a later event that does find a lead still schedules the calls.
- **Logs** carry case id, repository, issue number, counts, never emails or numbers. A failure is logged
  by `errAttrs` (an upstream's status, else the error's kind), never its text: the number lookup's
  transport error carries the leads' emails in its URL, and Twilio's or entity-service's answer can name
  a number or echo a body. **A round that calls nobody is always logged**: WARN `nobody called this
  round` (with `reason` and `lastRound`) when there was nobody to call, nobody it meant to call had a
  number, or every call failed, INFO `round skipped` for an empty L1/L2 while
  someone else is rostered. The round's text otherwise lives only in the schedule, which is
  deleted at the end, so for an issue with no case the log is the only record
  (`pager_skip_log_test.go`).
- **Deploy order**: `case.github_issue_opened` is decoded strictly; deploy this service before the
  entity-service that publishes it (`HandleShared` would otherwise skip an unknown type on sre-events,
  so a P0 issue filed in between calls nobody).
- Tests: one per scenario (`TestScenario_*`, `TestEntityScenario_*`, `TestCaseGitIssueScenario_*`):
  `internal/smegitissue/pager_test.go`, `pager_scenarios_test.go`, `pager_chat_case_test.go` (the Chat
  cards and the case stop) and `pager_recovery_test.go` (miniredis;
  stop rules, channels, failures, retries, two replicas, crash and lease recovery),
  `entity_scenarios_test.go` (the entity-service check), `internal/dispatch/case_github_issue_test.go`, `flows/flows_test.go`,
  `internal/events/case_github_issue_test.go`, `internal/notifications/googlechat_sme_test.go`,
  `internal/paging/case_state_test.go`. A new rule gets its scenario test first.

### Alert-email phone escalation (`mail.alert.received`)

`internal/mailpaging` calls people by phone for an alert email that csm-mail-paging-service matched, one level at a time. It is **separate from `internal/paging`** (whose ladders are driven by cases and incidents): what it shares is `TwilioClient.MakeCall` and `paging.EntityClient.DialNumbers`, and nothing existing is changed for it. Off unless `MAIL_ESCALATION_CONFIG` names the ladder file *and* Redis and `CUSTOMER_ENTITY_BASE_URL` are configured; otherwise `mail.alert.received` is acknowledged and ignored (a bad file logs an error and leaves it off, it never stops the service). The mail service publishes to the topic this service already reads (its `EVENT_BUS_TOPIC` = this service's `EVENT_HUB_TOPIC`), so the main consumer, its dedupe and its DLQ handle the event like any other; there is no consumer of its own.

- **Config** (`config.go`): a JSON file keyed by the mail rule's `name` — `{"rules": {"<name>": {"levelWait": "3m", "levels": [{"name": "R1", "emails": [...]}, ...]}}}`. **Emails, not phone numbers**: a person's number lives in entity-service. Strict decode (an unknown key — including `phones` — is refused, so a misspelt field cannot drop a level), emails lower-cased and de-duplicated per level, unique level names (default `R<n>`), `levelWait` 10s–1h, default 3m. A rule with no entry is ignored.
- **Flow** (`engine.go`): `HandleAlert` schedules level 1 for now; `RunTicker` (`MAIL_ESCALATION_TICK_INTERVAL`, default 5s) **leases** each due step, **schedules the next level first**, resolves the level's numbers, calls everyone, and only then removes the step. A worker that stops mid-level leaves the step stored, and it is placed again when the lease (2 minutes) runs out: **at-least-once, so a person may be called twice, never zero times** (a single-level ladder has no next level to cover for a lost one). A failed call or an unreachable number lookup is logged and counts as finished, so a broken dependency cannot repeat a level for ever. No acknowledgement: every level is called.
- **Numbers** (`numbersFor`): resolved **when the level fires**, not at config load, so a number someone just changed is used — one `DialNumbers` request per level (their CSM profile number, else the paging-only one; no Asgardeo fallback). Up to 3 attempts, 1s apart, then the level's calls are skipped and the ladder carries on. Someone with no number, or one that is not E.164, is counted (`noNumber` in the log) and skipped.
- **State** (`store.go`): one sorted set `mailpage:wake` whose member is a self-contained step (alert id, rule, subject, level), plus `mailpage:started:<dedupeKey>` so a redelivered event starts no second ladder, and `mailpage:start:<dedupeKey>`, the ladder's start, for a manual stop (see "Stopping calls by hand"). Every Redis call touches one key, because a sharded Redis rejects a call across slots (CROSSSLOT). A step is leased with a one-key Lua script that moves its score to the lease expiry (so of two replicas racing, the second sees a future score) and removed with `ZREM` once done.
- **Wiring**: `dispatch.WithMailAlertPaging`, `events.TypeMailAlertReceived` (+ `MailAlertReceivedPayload`, mirroring the mail service's `poller.Payload`). Honours `CALL_SENDING_ENABLED` (false logs each call instead of placing it).
- **Logs** carry rule and level names and counts, never emails or phone numbers. The spoken subject is email-supplied text: control characters dropped, cut at 100 runes; the Twilio client builds the TwiML with `encoding/xml`, so it cannot inject markup.

### Stopping calls by hand (`paging.stop_requested`)

entity-service's `POST /call-alert-stops` (the portal admin and the CRE and CS heads; a CRE rota
admin or the Americas Team Lead for a case, an SRE rota admin for an incident, any rota admin for a
Git issue or alert email;
see its `CLAUDE.md`) publishes `paging.stop_requested` on the main topic, keyed by the
target: `{targetType: case|incident|git_issue|mail_alert, targetId, reason, requestedBy (a name, never
an email), requestedAt}`. Decoded strictly (`events.Validate`: a known type, `entityId == targetId`,
RFC 3339 `requestedAt`; entity-service sends it with its fraction of a second, an older one in whole
seconds), so **deploy this service before the entity-service that publishes it**. A chain started after
the stop's cutoff is newer than it and keeps running. Every target reads the cutoff through
`events.PagingStopRequestedPayload.Cutoff`: the time as sent when it has a fraction, else the last
nanosecond of its second (the format is read from the text), and compares with it exactly.
Only what is running stops; nothing is remembered past it, so a later event starts a new chain.

- **case / incident** (`paging/manual_stop.go`, `Engine.handleStopRequest`): each paging engine (CRE,
  SRE) reads the main topic in its own group, finds its chain under the id and stops it with the cancel
  reason `Stopped manually: <reason>` (reason one line; 300 runes are kept, longer adds `...`). It does not name who
  stopped it: `requestedBy` is not used, only the reason is shown (the SME Git issue summary reads
  `stopped manually: <reason>` the same way). A chain of the other kind under that id is left running. An
  incident stop also closes the incident's SME pages raised up to the cutoff (`closeSMEPages`, which
  now takes the reason): it stops each listed page's ladder first (`Store.SMEPagesThrough`, read-only)
  and only then closes the pages, so a ladder whose stop failed is still found by the retry. Each
  SME call also re-reads the incident's closed watermark first (`smeAlreadyClosed` in `processDue`;
  an assignment writes it too): a ladder whose press is at or before it stops with `cancelSMEClosed`
  ("SME page closed") instead of calling, which catches a ladder no stop pass could find (created
  after both passes, its page lost by a failed pass, or its page expired after 24 hours). A watermark
  that cannot be read holds the call to the next tick; a card still owed for a call already placed
  posts regardless. A newer press for a team whose ladder is still stored but already covered by the
  watermark (or cancelled) retires that ladder, with its summary, and gets its own
  (`replaceAnsweredSMELadder` in `startSMELadder`); only the same live press reuses the stored one,
  since the covered ladder's next call would delete it and leave the new page open with nobody called.
  The old ladder's key and wake members are the new one's, so a stop of it still under way (a tick,
  a manual stop) would take the new ladder's state and calls: the replacement and every SME ladder
  stop hold the ladder's lock (`sme_ladder_lock.go`, one key `ladder-lock:<key>`, 2 minutes), and a
  stop works only on the chain it read (`stopSMELadder`). A press or stop waits up to the lock's
  lapse, then fails and is retried; a tick does not wait (the next tick retries). A finished SME
  ladder is deleted only while it is still the state just saved (`DeleteIfUnchanged`).
  The watermark only moves forward (`setClosedLaterScript`, one key, nine fraction
  digits compared as strings; a value an earlier build wrote is padded first), so an assignment and a
  stop closing pages at once cannot move it back. The stopped card says "Stopped manually" with the reason
  (`stoppedWording`), and the case or incident note carries it.
- **git_issue** (`smegitissue.Pager.Stop`, through `dispatch.WithGitIssueStops`): sets
  `{smegi}:stop:<id>` (only while the schedule exists and was made at or before the cutoff: the
  schedule's `scheduledOn`, 19-digit Unix nanoseconds compared as strings in the same Lua step, so a
  stop delivered late never ends a schedule made after it; a schedule with none, from an earlier
  build, is marked; one-key Lua, `stateTTL`); `step` reads it after
  adopting a case, and again just before a due round is placed (the GitHub and case checks take time),
  and ends the calls through `finish` (which reads and deletes the marker with the
  schedule in one step, so a stop made while the last round rang still gives its reason), so the case
  gets its summary with the reason. A mark that cannot be read holds the step back until the lease
  lapses, rather than ringing past an accepted stop. A stop takes effect at the next step: within
  `observe.checkEvery` when the stop check is on, else at the next round time; no round rings after it.
- **mail_alert** (`mailpaging.Engine.StopRule`, through `dispatch.WithMailRuleStops`): marks the rule
  stopped (`mailpage:stopped:<rule>` = the cutoff in Unix nanoseconds, written by a one-key Lua step
  only when newer than the stored mark, so a retried older stop never moves it back; `stoppedTTL` 2
  hours, past the longest level wait plus the lease; a mark in seconds or milliseconds from an earlier
  build still reads, seconds as the end of their second) and removes
  every pending step of the rule whose ladder started at or before the cutoff. The start is kept
  beside the step, not in it: `HandleAlert` fixes it once per dedupe key before scheduling level 1
  (`Store.FirstStart`, `mailpage:start:<key>`, SET NX, 7 days, Unix nanoseconds; `receivedAt`, else
  now), and the stop
  reads it (`Store.StartOf`). The step itself is exactly the member main's build writes, so an older and
  a newer replica sharing Redis during a rollout schedule one member per level, not two
  (`TestStep_MemberIsTheSameAsBeforeTheStop`). A step with no recorded start (scheduled by an older
  build) counts as started before the stop. A start that cannot be read fails the stop (retried) but
  lets a due level call. A level in flight checks the mark before scheduling the next one, and the next
  one checks it again when it comes due. An alert after the stop starts a new ladder.
  csm-mail-paging-service still sends `receivedAt` in whole seconds, so an alert in the stop's own
  second counts as before it until that producer sends fractions.
- The dispatcher acknowledges case and incident stops (the engines handle them) and a stop for a flow
  that is off here. A stopper error is returned and retried.
- **Chat "Stop calls" links**: `PortalLinks.StopLink(type, id)` =
  `<CSM_PORTAL_WEB_BASE_URL>/operations/call-alerts/stop?id=<id>&type=<type>`, on the rung card and
  rung reply (`EscalationAlert.StopURL`), the SME incident card (`StopLink`, a button) and the SME Git
  issue round card (`Pager.WithStopLink`). A link, because a webhook card cannot carry an action; the
  portal checks who may stop. Mail alerts post no card, so their stop is reached from the portal only.
- **Logs** never carry the reason, the name or an email: `loggedReason` / `loggedWhy` log only the
  "Stopped manually" prefix.
- Tests: `paging/manual_stop_test.go`, `smegitissue/pager_manual_stop_test.go`,
  `mailpaging/manual_stop_test.go`, `dispatch/call_stop_test.go`, `events/paging_stop_test.go`,
  `notifications/stop_calls_link_test.go`; failures, retries, repeats and missing links in
  `paging/manual_stop_more_test.go`, `paging/manual_stop_links_test.go`,
  `paging/sme_closed_watermark_test.go`, `paging/sme_closed_store_test.go`,
  `paging/sme_ladder_lock_test.go`,
  `mailpaging/manual_stop_cutoff_test.go`,
  `smegitissue/pager_manual_stop_cutoff_test.go`, `events/paging_stop_cutoff_test.go`,
  `mailpaging/manual_stop_errors_test.go`, `smegitissue/pager_manual_stop_more_test.go`,
  `dispatch/call_stop_more_test.go`, `events/paging_stop_more_test.go`,
  `notifications/stop_calls_link_more_test.go`; the reason bounds in
  `paging/manual_stop_reason_test.go` and `dispatch/call_stop_reason_test.go`.
- **Known gap**: if `RemoveWakes` fails after the chain was marked cancelled, the retry finds
  `Cancelled` set and skips the stopped reply, so the room never sees it (the stop itself still
  completes). `TestManualStop_RemoveWakesAndDeleteErrorsAreReturned` leaves that reply count unpinned.

### Reporting call chains to entity-service (the portal's Call alerts tab)

The live state of a case or incident chain is only in Redis, and this service has no inbound API, so it
**pushes** each chain's snapshot: `PUT /call-alert-chains/{chainId}` on entity-service
(`paging/chain_report.go`, `EntityClient.PutCallAlertChain`). The portal reads them back from there.

- **When**: on every save of a running CRE or SRE chain (start, replace, a level placed, a partial
  acknowledgement), as `finished` before the exhausted chain is deleted, and on a stop (`reportEnded`:
  `stopped` for a manual reason, `acknowledged` for the acknowledgement reasons, `ended` otherwise).
  A chain whose last rung email ends it (`rung_email.go`) is reported `finished` too.
  A partial acknowledgement is reported for incidents only (a case's half-acknowledgement is not).
  Only case and incident chains: SME pages (`Routing.SMETeam`) and the other flows are not reported.
- **Id**: `<CRE|SRE>:<case|incident>:<targetId>:<started, Unix ms>`; entity-service checks it against the
  body. Milliseconds, so two chains for one record started within one second keep their own rows.
- **Snapshot**: the levels and their roles as the ladder names them (`Level.LabelIn`, `Level.RoleIn`:
  "L1 Support" on the SRE ladder, "First responders" on the CRE one), each planned call's outcome
  (`scheduled`, `called`, `posted` for a chat-only plan, `failed`, `cancelled` once the chain ended
  before it rang; a held call (number not verified) is a `scheduled` call with `held: true`), the next call time, and per level the
  issue codes only (`NO_NUMBER`, ...), each code once and at most 50 (entity-service's bound). A level
  over 200 calls (entity-service's bound) is cut there and carries `MORE_CALLS_NOT_SHOWN`, which is
  listed first so the issue bound never pushes it out. With `CALL_SENDING_ENABLED=false` the snapshot's channel is `log`,
  so the tab reads its steps as logged, not called. Calls are listed in the plan's order, which never
  changes within a chain: entity-service tells two people with one name apart by that order when it
  merges outcomes. **Names only**: an empty name or one holding `@` is "Unnamed";
  never an email or a phone number.
- **Best effort, in order**: `ChainReporter` queues 256 reports and drops (WARN with the chain id) when
  full, so a slow entity-service never delays a call; one goroutine sends them in order, 3 attempts
  (5 s each), a 4xx other than 429 is not retried. Wired only when the entity client is configured.
  entity-service keeps the newest report and ignores any for a chain that already ended, so a
  dropped or late report never rewinds the tab; call outcomes only move forward there.
- **A call that went out while the chain was being stopped** (`processDue` placed it, then found
  the chain cancelled, replaced or gone: the end report froze it as `cancelled`) is reported again
  as `called` (or `failed`) by `reportLateOutcome`, a `running` report stamped when the chain was
  read (before the stop), so it is never newer than the end and only corrects that one outcome.
- **The `finished` report is sent before the wakes are cleared**, right after the last save, so a
  failed `RemoveWakes` never leaves the tab showing a finished chain as running.
- **Names**: control characters are collapsed to one space before the "Unnamed" check, so a name
  of only control characters is "Unnamed" (entity-service refuses an empty one).
- **Deploy order: this service first, then entity-service (migration 0326).** Until entity-service has
  the endpoint every PUT is refused and logged and the calls are unaffected, while the other order breaks
  the manual stop (above: entity-service would publish `paging.stop_requested` that this service refuses).
- Tests: `paging/chain_report_test.go`; late outcomes, the finished report and names in
  `paging/chain_report_late_test.go`; every way a chain ends, never-reported chains and the SRE flow in
  `paging/chain_report_ends_test.go`; the entity-service wire, retries and snapshot details in
  `paging/chain_report_reporter_test.go`.
