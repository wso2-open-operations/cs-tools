# Case closure and reopen

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## ACP reopen (back to Open state)

The Account Closure Process (ACP: the `acp_closure` sub-cron of `operations/csm-scheduled-tasks`)
suspends a project when its end date passes (end-date track: `end_date_closure_state = CLOSED`) or an
invoice stays unpaid past its suspend date (invoice track: `invoice_due_date_closure_state =
SUSPENDED`). It never reopens one. The previous process reopened automatically on a renewal or a
payment ("Back to Open state" email); this ports that. Code: `internal/service/acp_reopen.go` (flow
and the daily check), `acp_reopen_rules.go` (the ACP rules), `acp_reactivation_drainer.go` (the
email), `internal/repository/acp_reopen_repo.go`, `acp_reactivation_outbox_repo.go`,
`internal/salesentity/acp_reopen.go`. Off unless `CSM_ACP_REOPEN_ENABLED=true` (with a database and the `SALES_ENTITY_*` client, else a startup warning says it
stays off), and dry run unless `CSM_ACP_REOPEN_DRY_RUN=false`.

**Go live with the daily check.** `CSM_ACP_REOPEN_DRY_RUN=false` here and `ACP_REOPEN_CHECK_ENABLED=true`
in csm-scheduled-tasks are a pair: switch them on together. Without the daily check a reopen that fails
past Service Bus's redeliveries is never retried, a project set back to Open by hand is never finished,
and its stale "suspend" record is never cleared. This service cannot see the other flag, so a live
reopen logs a WARN at every start as the reminder.

- **Two ways it runs.** (1) After a `Project__c` or `Invoice__c` envelope on `POST /salesforce/events`
  (CREATED / UPDATED / RESTORED, never DELETED), once the ingest returned no error, whether or not the
  Project / Opportunity ingest flags are on (it reads Salesforce itself). (2) **The daily check**,
  `POST /acp/reopen-check` (any internal service credential, a client in `M2M_CLIENT_IDS`, via
  `serviceOnly`: a user token, internal or not, gets 403; csm-scheduled-tasks' `acp_reopen_check`
  sub-cron calls it
  page by page): every project whose `suspension_process_state` still records an ACP suspension is
  checked the same way (the caller calls again from `nextCursor` while `more` is true). It catches what an event missed (lost, dead-lettered, or sent while the check
  was off or in a dry run: switching the dry run off is followed by the next daily check reopening
  every "would reopen"), a reopen that failed, a project ACP suspended on data read just before a
  renewal arrived, and a project a person set back to Open (below). Body `{cursor?, limit?}` (limit
  default 10, max 50); answer `{checked, reopened, finished, skippedSetByHand, failed, failedProjectIds,
  nextCursor, more}`. A page short of time stops early, but only after its first project, so every call makes
  progress whatever `REQUEST_TIMEOUT` is; `more` says whether to call again.
- **A failure fails the Salesforce event** (live mode), so Service Bus delivers it again (five
  redeliveries within seconds, then the dead-letter queue): a customer who renewed or paid is reopened
  at once, not at the next daily check. The ingest before it is safe to run again. In a dry run, which
  wrote nothing, a failure is only logged. Bad data is never a failure (see the last point). An
  `Invoice__c` event first asks the database whether a project of that invoice has an ACP-suspended
  invoice track (`ACPSuspendedInvoiceTrackFor`: `sf_invoice` -> its opportunity -> `sf_opportunity_link`
  -> project); with none, which is nearly always, it makes no Salesforce call. When the local tables do
  not link the invoice to a project yet (the invoice, its opportunity or the link is missing), it falls
  back to "does any project have one", so the local tables can only narrow the check. A `Project__c` event costs one database read when the project
  is not ACP-suspended.
- **Inactive projects are skipped.** A project soft-deleted by a DELETED event (`is_active = FALSE`;
  NULL counts as active) is not listed by the daily check and not counted by the invoice pre-check:
  the data source no longer returns it, so checking it would fail every day. The event path still
  reads it (`GetProjectBySfID`): a Salesforce event names a record that exists, and a RESTORED event
  must reach the check even with the Project ingest off, which is what reactivates the row. A RESTORED
  event or a later upsert sets it active again and daily scanning resumes (with the Project ingest
  off, the row stays inactive until it is turned on, so only the event path reopens it). A scanned
  project that errors still fails the check: only this filter is quiet.
- **Suspension process overridden (`project.suspension_process_overridden`, migration 0281).** A
  CSM-owned `BOOLEAN NOT NULL DEFAULT FALSE`: when true, ACP must not evaluate the project. Exposed as
  `suspensionProcessOverridden` (always present, `false` by default) on `GET /projects/{id}` and
  `POST /projects/search` (carried by `domain.ProjectClosureFields`). **Writable** via `PATCH /projects/{id}`
  (`suspensionProcessOverridden`, boolean; null or omitted leaves it unchanged).   Setting it touches no closure state or `suspension_process_state`; it stamps `updated_by`/`updated_on`
  and the PATCH response echoes the stored value. Admin-only is enforced in the BFF, not here (this
  service only authorises the caller against the project). The legacy ACP does not see
  this flag. This reopen check does not read it yet.
- **Only what ACP suspended.** A track is a candidate only when its closure state is suspended AND
  its `suspension_process_state` section (`based_on_subscription_end_date` /
  `based_on_due_invoices`) has `event_type: "suspend"`, which ACP writes when it suspends. A project
  suspended by hand has no such record and is never touched. **A project whose overall closure state
  was set by hand** (the admin "Edit closure state" action: `wso2_closure_state` differs from what
  `wso2ClosureStateRule` gives for its sub-states) is left alone too, checked before any Salesforce
  call and again under the row lock. Such a skip is a WARN and is counted in the daily check's
  `skippedSetByHand`. **Except a closure state set by hand to Open** (`acpSetByHandBlocks`): the
  portal's dialog changes only the overall state, so reopening a project by hand there leaves the
  ACP-suspended track underneath. The person wanted it open, so once the track is renewed or paid it
  is reopened as usual (track Open, Salesforce Open, the notice), but only when that leaves the whole
  project Open: the transaction recomputes the overall state from the tracks, and a track still due
  would store Suspended over the person's Open (a WARN, counted as `skippedSetByHand`). Not yet
  renewed or paid: `still suspended`, nothing written, the person's Open kept. A project set by hand
  to anything else is held on purpose and stays untouched. Migrated rows whose overall state the legacy system computed differently match
  too, without anyone having touched them. **Before going live**, count them read-only; if the count is
  not near zero, fix the rule or the data first:

  ```sql
  SELECT COUNT(*) FROM project p
  WHERE (p.suspension_process_state -> 'based_on_subscription_end_date' ->> 'event_type' = 'suspend'
         OR p.suspension_process_state -> 'based_on_due_invoices' ->> 'event_type' = 'suspend')
    AND p.wso2_closure_state::TEXT IS DISTINCT FROM CASE
          WHEN p.end_date_closure_state::TEXT IN ('CLOSED', 'SUSPENDED')
            OR p.invoice_due_date_closure_state::TEXT LIKE 'SUSPENDED%'
            OR p.compliance_violation_closure_state::TEXT = 'SUSPENDED' THEN 'SUSPENDED'
          WHEN p.end_date_closure_state::TEXT = 'RESTRICTED'
            OR p.invoice_due_date_closure_state::TEXT LIKE 'RESTRICTED%' THEN 'RESTRICTED'
          ELSE 'OPEN' END;
  ```
- **The decision is ACP's own**, read live from Salesforce as ACP reads it. The rules are copied in
  `acp_reopen_rules.go`; `testdata/acp_rules_parity.json` holds the cases both copies must agree on
  (`TestACPRulesParity` here, ACP's parity tests over the same file), since a disagreement makes ACP
  suspend a project every day and this check reopen it:
  - end-date track: the Salesforce project end date is set and not yet past (`acpDaysBetween >= 0`;
    ACP suspends only once the date is past, `acpDaysBetween < 0`, so a project renewed to an end date
    of today reopens and is not suspended again);
  - invoice track: no counted invoice is past its suspend date (`acpDaysBetween(suspend date) >= 0`, same boundary). Counted = opportunity stage
    "50 - Closed Won" with a EULA that is present and not "Customer contract" (an empty EULA text
    counts, as in ACP); invoice unpaid, has a due date, not PP/CO/TAM, not "Auto Created PS", not due
    before the project start. The earliest due one decides; its suspend date is the due date, or with
    the grace period (primary partner, or EULA 3.3 or older) the invoice date + 60 days unless the due
    date is later. A Partner account with no primary partner has no invoice track, so it is clear. A
    date that cannot be read keeps the track suspended.
- **Writes, in one transaction** (`ACPReopenRepository.Reopen`): lock the project row, re-check under
  the lock (still ACP-suspended, not set by hand, and the overall closure state unchanged since the
  decision, so an admin's edit in between is decided again later), set the track to `OPEN`, set its section to
  `{"event_type":"open"}` (every other section kept byte for byte) so ACP's reminders start over,
  `updated_by = acp-reopen`, recompute `wso2_closure_state` with `wso2ClosureStateRule`. Then, still
  inside the transaction and **only when the overall state is now OPEN** (every track, compliance
  included), `PATCH /projects/{sfId} {"status":"Open"}` on sales-entity-service (Salesforce removes
  "[S]" from the name), with its own 20 s deadline (token refresh and retry included), so the row
  lock is held at most that long. A refusal rolls the database back; the daily check tries again. A
  commit failure after Salesforce accepted leaves the project suspended in CSM: the daily check
  reopens it and sets Salesforce Open again, which is harmless. Finally, in the same transaction, the
  notice is queued (below).
- **A project a person set back to Open.** When a person sets the remaining suspended track to Open
  (PATCH /projects/{id} with the track field; the portal's "Edit closure state" dialog sets only the
  overall state, the case above), the project is Open in CSM but Salesforce still says Suspended, no email
  went out, and the section still says "suspend". The daily check finishes it: sections set to
  "open", Salesforce Open, the notice queued with no reason ("The following project has been
  reopened."), and the copy to the previous system. It reads the Salesforce project first: one
  already Open is not written again, and one in a state ACP never sets (neither Open nor Suspended)
  is left as it is, with a WARN. **The notice goes only for a recent suspension**: a section dated
  (`suspended_on`, which ACP writes with "suspend") at most 7 days ago. An older one, and an undated
  one (every record written before ACP dated them), is finished silently: the first live run finds
  every project ever reopened by hand, and those must not all get an email that day. Run the daily
  check in dry run first: `would finish ... notice=true/false` shows how many there are. Finishing
  also clears a stale "suspend" record, so a later manual suspension of that project is not mistaken
  for ACP's; nothing else clears it (PATCH /projects/{id} does not), which is one more reason the daily
  check must be live.
- **Email: queued, then published.** The "Back to Open state" notice (`project.reactivated`,
  `events.ProjectReactivatedPayload`) is written to `event_outbox` (entity_type
  `project_reactivated`, the notice as the snapshot) in the reopen transaction, so a reopen and its
  notice commit or roll back together. `ProjectReactivationDrainer` (started in routes.go when an
  event publisher is configured, every `ACP_REACTIVATION_POLL_INTERVAL`) publishes it to
  `PROJECT_EVENT_HUB_TOPIC` keyed by the project id, each publish bounded to 30 s (it runs under the
  row lock), and marks it done only when Event Hub took it; a failure is retried with backoff (30 s
  doubling, at most an hour, checked again when the row is locked, so a second replica never retries
  early) and parked after 20 attempts. A failed attempt is **not** written to
  `event_publish_failures`: the outbox row is the one record, so nobody re-drives a notice the drainer
  is still retrying
  (logged at ERROR, the row kept with its last error; re-drive with `UPDATE event_outbox SET
  published_on = NULL, attempts = 0 WHERE id = ...`). Delivery is at least once. Payload: project id
  / Salesforce id / name (as Salesforce had it before the reopen, "[S]" included, as the legacy
  email showed it) / key, start and end date, account owner name and email, `reasons` (`renewal`,
  `invoice_paid`, none for a project opened by hand), `recipients` and `reactivatedOn`.
  **Recipients** are the account owner, renewal account manager and technical owner, each once,
  keeping only well-formed plain addresses in the internal domains (`acpInternalAddress`,
  `ACP_INTERNAL_EMAIL_DOMAINS`, default `@wso2.com`): it is an internal
  notice, the technical owner in Salesforce is sometimes a customer's person, and the notification
  service rejects the whole event for one bad address. csm-notification-service sends the email and
  adds its own CC list. **Deploy csm-notification-service with `project.reactivated` first**: it
  rejects an unknown event type, retries and drops it.
- **Races with ACP.** ACP writes its "suspend" record only in the same update as the suspended
  closure state, after Salesforce took State__c=Suspended (csm-scheduled-tasks, #3126). So a reopen
  running in between, after an event or the Salesforce echo of ACP's own write, finds nothing
  ACP-suspended and no stale record, and the project ends suspended everywhere; if it was in fact
  renewed or paid, the next daily check reopens it. (Written before the suspension, a half-done
  suspension looked like a project set back to Open by hand, and would have been "finished".)
- **Bad data** (a corrupt `suspension_process_state`, a date that is not a date) is logged and
  acknowledged.

Tests: `acp_reopen_test.go` / `acp_reopen_check_test.go` / `acp_reopen_rules_test.go` /
`acp_rules_parity_test.go` (service), `internal/salesentity/acp_reopen_test.go`,
`acp_reopen_repo_integration_test.go` (real Postgres, including the queued notice and the daily
check's listing; skipped without `ENTITY_TEST_DATABASE_URL`).

## Auto-closure hold (`autocloseHoldUntil`)

`PATCH /cases/{id} {autocloseHoldUntil}` is the CSM portal's "Hold auto-closure"
action. `"case"`, `service_request`, `engagement` and `security_report_analysis` all carry
`autoclosure_step VARCHAR(50)` and `autoclosure_state_on TIMESTAMPTZ` (migrations 0023/0024),
the columns csm-sync-service filled from ServiceNow's `u_autoclosure_step` /
`u_autoclosure_state_time` (staging holds `DEFAULT`, `FIRST_COMMENT`, `ON_HOLD`,
`SECOND_COMMENT`; the `ON_HOLD` rows carry midnight-UTC dates). `announcement`
has neither column, so a hold on one is a 400, never a silent no-op.

- **Write** (`setAutocloseHoldTx`, called from `updateCaseFieldsTx`, same
  transaction as the other plain fields): `autoclosure_step = 'ON_HOLD'` and
  `autoclosure_state_on` = the UTC calendar day at midnight, on whichever
  extension table owns the row. The hold has day granularity.
- **The date contract: the day is the UTC date of `autocloseHoldUntil`, so a
  client sends the chosen day at 00:00 UTC.** The CSM portal used to send the end
  of the picked local day converted to UTC, which is the *next* UTC day for anyone
  west of UTC: 23:59 on 22 Oct in New York is 03:59 on 23 Oct UTC, so the hold
  landed on 23 Oct (a day late), (the same under ServiceNow, since July).
  East of UTC it was harmless (23:59 on 22 Oct in Colombo is 18:29 on 22 Oct UTC).
  The portal now sends `2026-10-22T00:00:00.000Z`, and reads the stored day back
  with the UTC date. This service keeps taking the UTC date, so a deployed older
  portal behaves exactly as before: nothing here changes with deploy order.
- **It is a plain combinable field**, counted in `combinableCount`, so it obeys
  the same "never with an exclusive field" rule as `subject`.
- **Read**: `GetCaseByID` returns `autoclosureStep` / `autoclosureStateTime` from
  `caseLikeAutoclosureStepColumn` / `caseLikeAutoclosureStateOnColumn`. A case with no step omits both. **This puts
  `FIRST_COMMENT` / `SECOND_COMMENT` on about 5,800 staging cases that showed
  nothing before**; only `ON_HOLD` is a hold, and the CSM webapp's chip and dialog
  prefill key on `ON_HOLD` for that reason.
- Not done: the case *search* views carry no auto-closure fields, and nothing here releases a hold early or moves a case between the
  other steps (the raw step stays unsettable by design).
- Tests: `case_repo_autoclose_hold_integration_test.go` (real Postgres, run as a
  non-superuser so row-level security is in force; `CASE_STATS_TEST_DSN`),
  `TestCaseService_UpdateCase_AcceptsAutocloseHold`.

## Case auto-closure (reminders and automatic closure)

Tickets that sit in **Awaiting Info** or **Solution Proposed** with no activity are reminded twice and
then closed. This is native to this service: nothing in it reads or writes ServiceNow,
and it replaces ServiceNow's "Auto Close Resolved Cases" flow It is switched on by the scheduler (`AUTOCLOSURE_ENABLED`); `AUTOCLOSURE_SYSTEM_USER_EMAIL` is **optional**. It is driven
by `operations/csm-scheduled-tasks`'s `case_autoclosure` task (see that component's CLAUDE.md).

| Env var | Meaning |
|---|---|
| `AUTOCLOSURE_SYSTEM_USER_EMAIL` | Optional. The `"user"` row (type `SYSTEM`) the reminder and closure comments are written as and `closed_by` is stamped with. **Empty (the normal case): the workflow acts as the system itself, shown as "System user"**: comments are authored "System user", the activity entry and the Pending Verification card's "Added by" say "System user", and `closed_by_user_id` stays empty (no user row exists to point at) |

**Who is eligible** (one SQL predicate, `autoclosureBaseCTE` + `autoclosureNoOpenChild` in
`autoclosure_repo.go`, used by both the listing and the per-ticket re-check): a `"case"` (Query and
Incident are both a `"case"`) or a `security_report_analysis` in `AWAITING_INFO` / `SOLUTION_PROPOSED`,
with `autoclose_enabled` (migration 0249, default true), **no parent** (a child never has a workflow of
its own), and **no open child** (case-like children not closed; change-request children not
closed/canceled/rolled back). Who created the ticket does not matter, only its state. Engagements,
service requests and announcements take no part.

**The workflow position** is the existing `autoclosure_step` / `autoclosure_state_on` columns
(migrations 0023/0024; the sync used to fill them, so existing `FIRST_COMMENT` / `SECOND_COMMENT` /
`ON_HOLD` values simply continue). Stages, each one ticket and one step per run:

| Stage | Due when | Does |
|---|---|---|
| `release_hold` | step `ON_HOLD` and the held day is over | step `DEFAULT`, clock = now. Nothing posted |
| `first_reminder` | step none/`DEFAULT`, interval elapsed since the reference time | comment, step `FIRST_COMMENT`, clock = now |
| `second_reminder` | step `FIRST_COMMENT`, interval since the clock | comment, step `SECOND_COMMENT`, clock = now |
| `close` | step `SECOND_COMMENT`, interval since the clock | close, then closure comment |

The interval is **7 calendar days** for each stage (`intervalDays`; the support desk runs 24/7/365, so
business days are deliberately not modelled).

**First-reminder reference time.** Solution Proposed: the later of `resolved_on` and the activity entry
for entering the state. Awaiting Info: the later of the last **customer-visible comment by an INTERNAL user**
(never a work note, never the system user's own reminders, never a customer) and entering the state. A
ticket whose step is `DEFAULT` also waits the interval from the reset, so a ticket coming back from a hold
or from the customer gets a fresh clock rather than an instant reminder. Fallback: `work_item.updated_on`.

**Hold** keeps the existing contract (`PATCH autocloseHoldUntil`, "Auto-closure hold" above): step `ON_HOLD`
with the last protected UTC day in `autoclosure_state_on`. A hold suspends **everything** (no reminders,
no closure): `ON_HOLD` matches no stage. It ends when that day is over (`state_on + 1 day <= now`); the
ticket then restarts at `DEFAULT` with a fresh clock, so a ticket that was overdue during the hold is
**not** reminded the moment the hold ends.

**Reset trigger** (`autoclosure_reset`, migration 0249, `BEFORE UPDATE OF state` on `"case"` and
`security_report_analysis`): on **any** change of state, a parent ticket restarts the workflow (step `DEFAULT`,
clock = now) when the new state is `WAITING_ON_WSO2` or `REOPENED`, or is `AWAITING_INFO` / `SOLUTION_PROPOSED`
(entering a waiting state from anywhere, Work in Progress included, is a new request to the customer and must not
inherit an old clock). **One exception: a ticket on hold keeps its hold when it enters Awaiting Info or Solution
Proposed** (the customer asked for it not to be closed; swapping between the two waiting states does not cancel
that); Waiting on WSO2 and Reopened, which a customer reply causes, still end a hold. A trigger so every writer
(portal, API, sync) restarts the workflow identically. A customer reply moves a waiting ticket to Waiting on WSO2
through the existing customer-reply rule, which fires it.

**Routes** (internal callers only, `internalOnly`): `POST /autoclosure/candidates` lists what is due, oldest
reference time first, optionally capped by `dailyLimit`; `POST /autoclosure/cases/{id}/advance` performs one
stage on one ticket.

**`Advance` is idempotent and race-safe**: it re-runs the listing predicate for that one ticket (a stale
list is harmless), then **claims** the step with a compare-and-set on `(step, state_on, state)`
(`ClaimStep`); a run that loses the claim posts nothing. Only then does it act. If the action fails the
claim is restored (`RestoreStep`) so the next run retries, rather than leaving a ticket marked reminded that
never was. Every outcome writes a `case_autoclosure_event` audit row.

**Closing.** The close goes through the ordinary `caseService.UpdateCase`, as the system user, so events,
SLA effects, the activity entry and `closed_by_user_id`/`closed_on` are exactly those of a manual close.
Awaiting Info tickets get resolution code `ABRUPTLY_CLOSED_DUE_TO_NON_RESPONSIVENESS_THROUGH_AUTO_CLOSURE` (which
keeps them out of the KB process); Solution Proposed tickets keep the resolution they were proposed with and
never get that code. `close_notes` is the closure comment. The closure comment is written **after** the
close (a comment first and a refused close would leave "this case is closed" on a case that is not); a
failure of just the comment is logged and does not undo the close. A refused close (for example an open
child appeared since the listing) is rolled back and retried next run.

**Pending Verification.** A case the workflow closes is queued for the customer's own verification (the
Pending Verification feature: `pending_verification`, reason `AUTO_CLOSED`, `previous_status` = the state it was
closed from), so a case closed for inactivity does not silently disappear from their view. `queueForVerification`
runs after the close and never fails it. It follows the rules `pendingVerificationService.CreatePendingVerification`
enforces, but writes through `PendingVerificationRepository` as the system user, because that service needs an
end-user token for "added by" and the workflow has none (this closes the "no machine-to-machine path" gap noted
for that feature):
- **Cases only**: a security report analysis is closed but never queued.
- The project must have `verification_enabled` on; otherwise nothing is queued, quietly.
- One unverified entry per case: an existing entry (`ConflictError`) counts as done.
- Wired in `routes.go` with `WithPendingVerificationQueue`; without it (no feature) the close is unchanged.
- The audit row's `detail` says "queued for customer verification" (or why not, when something failed).
- **"Added by" is the system user's display name** (the `user.name`, e.g. "Support Team (auto-closure)"), not its email: the customer portal prints the stored value as it is. It falls back to the email if the name cannot be read.
- **A short `note`** explains the close on the customer's card ("Automatically closed: no response to our request for information after two reminders." / "...to the proposed solution after two reminders.").

**The one transition exemption.** No staff table lists Awaiting Info -> Closed (staff go through Waiting on
WSO2). `UpdateCase` allows it only when the context carries `withAutoclosureActor` (`autoclosure_context.go`),
which is unexported and set only by the workflow, and only for a close out of those two waiting states; it also
attributes the close to the system user. No HTTP request can ask for it.

**Daily limit.** `dailyLimit` is per UTC day across `first_reminder`, `second_reminder` and `close` (hold
releases send nothing and are exempt). What the audit table says today's `ADVANCED` events already are is
subtracted, so the three stages share one budget and a run the engine retries the same day cannot exceed it.
Oldest-first ordering means a backlog never starves the longest-waiting ticket. The limit is applied when
listing **and again in `Advance`, right before the claim** (`AutoclosureAdvanceRequest.DailyLimit`), so two
overlapping runs cannot both spend the same remaining budget. Residual: a ticket already in flight in each
concurrent run when the budget runs out can still complete, so the overshoot is at most one ticket per concurrent run.

**Dry run.** `AutoclosureAdvanceRequest.DryRun` runs the whole decision (still due? within the limit?), records a
`DRY_RUN` audit row and answers outcome `dry_run`; it posts nothing, claims nothing, closes nothing and queues
nothing. `DRY_RUN` rows are not counted by the daily limit. The scheduled task sets it from `AUTOCLOSURE_DRY_RUN`
and forces it for a `TRYOUT_TASK` of this task. A dry run claims nothing, so it can only preview what is due *now* (first reminders for tickets at `DEFAULT`, and later stages only for tickets already carrying a step); a clean dry run on a fresh backlog is therefore **not** sign-off on the close stage.

**A ticket that keeps failing is left out for a while.** A ticket with 3 `FAILED` events for the same stage in the
last 7 days (`autoclosureMaxFailures`, `autoclosureFailureWindowDays`) is dropped from the listing and the
per-ticket re-check, so one permanently bad ticket (a refused close, for example) does not raise the same alert on
every run. `FAILED` is the default: an error nobody has classified (a constraint violation, a wrapped internal error) repeats every run and must end up quarantined. Only errors that say nothing about the ticket are `FAILED_TRANSIENT`, which the cap ignores (a cancelled request or deadline, an unavailable dependency, a network or dropped-connection error, a database connection / resource / shutdown error), so a short outage cannot hide healthy tickets for a week. The listing returns the count it left out as `quarantined` (the scheduled task reports it in its run summary) and logs it. The rows age out of the window by themselves.

**Failure and crash handling.** A step is claimed before the action. If the action fails, or the request is
cancelled or times out, the claim is restored and the audit row written on a **detached context with its own 15 s
bound** (`cleanupContext`), so a client that gave up cannot leave the ticket marked reminded with no comment. The one
window this cannot close is a hard process kill between the claim and the comment: the ticket is then marked
reminded without having been. It is rare, visible in the audit table (no `ADVANCED` row for the new step), and a
sweep that re-opens such tickets is the follow-up if it is ever seen.

**Data source.** The workflow acts through the deployment's normal case service (`activeCaseSvc`), so its comments, state change and close are ordinary case writes. A close carries `resolutionCode`, `cause` (Unknown when the ticket has none) and `closeNotes`. Its own position (`autoclosure_step` / `autoclosure_state_on`) and the audit table are Postgres.

**Comment text** lives in `autoclosureDefaultTemplates` (`awaiting_info.` / `solution_proposed.` x
`first_reminder` / `second_reminder` / `closure`). A caller may send overrides by key in `templates`; the
scheduled task reads them from `AUTOCLOSURE_TEMPLATES`, so wording changes need no deploy of this service.
The defaults and any override are **HTML**: comments are rendered as HTML where customers read them, so plain
line breaks would collapse into one paragraph. Each default is a `<p>` per paragraph with `<br/>` inside the
sign-off, opens with `Dear Customer,`, is signed `Kind regards,<br/>Customer Success Team`, and the two closure texts end their body with "Thank you
for contacting us." No default may say "Support Team". An override is posted verbatim, never
transformed, so it must carry its own tags.
Closing keeps the case's existing close notes when it has any (as the legacy process did, which never wrote its
message there), and only when there are none does it set the plain-text form of the closure wording
(`autoclosurePlainText`: any `<br>` to a newline, the end of a list item to a newline, the end of any other block element such as `p`/`div`/`ul` to a blank line, other tags dropped, entities left as they are), . The closure message itself is the
customer-visible HTML comment posted after the close.

**Decisions worth knowing.**
- A ticket moves at most one stage per run, and an advance changes its step and clock, so it is no candidate
  for the next stage until a full interval has passed.
- Child tickets are never reminded or closed by the workflow, even one carrying a stale step.
- A non-closed child blocks every stage, re-checked on every advance and again by `UpdateCase` itself.
- `autoclose_enabled` has no UI yet; set it in SQL to exclude a ticket.
- Migration 0249 is idempotent (re-runnable). Upstream numbering moves fast: re-check it is still the next free number against the target branch before merging.

Run the two database test packages one at a time (`go test -p 1 ./internal/repository/ ./internal/service/ -run Autoclosure`): the daily-limit audit count is database-wide and the service tests write audit rows too.

Tests: `autoclosure_repo_integration_test.go` (repository: selection matrix, claim exclusivity, reset trigger,
audit count; `CASE_STATS_TEST_DSN`), `autoclosure_integration_test.go` (service end to end over the real case
service, lifecycle through to the closed row; `ENTITY_TEST_DATABASE_URL`; run as `csm_app` so row-level
security is in force), `autoclosure_service_test.go` / `autoclosure_close_test.go` (units).

## Component Log Request log collection (`POST` / `DELETE /cases/{id}/log-collection`)

The CSM portal backend calls `POST` right after a Component Log Request (a service request
from that catalog item) is created, and `DELETE` when one it started is closed.
`LogCollectionService` (`internal/service/log_collection_service.go`) sends a GitHub
repository dispatch to `LOG_COLLECTION_REPO`: `request_logs` with the form answers, or
`purge_case` with the case id. The workflows there collect the logs, post the result on the
case as a work note, and delete the logs a grace period after the close.

The caller chooses nothing but the case and the answers:

- **Repository and event type** come from config and the route. The router has no fallback
  token: only a `GITHUB_REPO_TOKENS` entry for `LOG_COLLECTION_REPO` (or its owner) may send
  them, and `Config.Validate` refuses to start without one.
- **Requester** (`requested_by`, shown on the SRE team's Chat alert) is the signed-in user
  from the token, never the body. The body refuses unknown fields.
- **Caller**: internal, the CSM portal backend's client id, and a signed-in person, as
  `PortalBannerService` checks. The catalog item is not stored on a service request, so the
  backend's check at creation is the only one; other callers would bypass it.
- **Case**: `POST` needs an open service request created in the last 10 minutes (the backend
  retries for up to 2); `DELETE` needs the `component-log-request` tag the backend adds once
  collection starts. Otherwise 409. A tag lookup that fails reads as no tag (see
  `CaseView.Tags`), so that close's logs go at the end of the pipeline's retention instead.

A failed dispatch is a 503, which the backend retries. Tests:
`log_collection_service_test.go`, `log_collection_handler_test.go`, and
`TestConfig_Validate_LogCollectionRepo`.

## Incident auto-close (`POST /incidents/autoclose`)

Closes incidents left RESOLVED for 14 days. Postgres had no such job, so every resolved incident stayed RESOLVED
for ever. The rule was measured on the previous system's data (400 recently auto-closed incidents): 399 closed
336.1-336.8 h after they were resolved, hourly, with **no comment and no work note**. It is driven by
`operations/csm-scheduled-tasks`'s `incident_autoclose` task (off until `INCIDENT_AUTOCLOSE_ENABLED=true`; see
that component's CLAUDE.md).

**It follows the decisions made for "Case auto-closure"** (above) rather than new ones:

- **The close goes through the incident service**, as case auto-closure closes through the case service:
  `incidentAutocloseService` calls the deployment's `IncidentService.UpdateIncident` with `{state: closed}` for each
  due incident. So the close, its activity entry, its task cascade and, under
  `DATA_SOURCE=postgres-servicenow-dual-write`, the write-back to the backing data source (a failure lands in
  `sn_writeback_failures` and never undoes the close) are exactly those of any incident update. The previous
  system's own auto-close job still closes its copy until it is retired; whether to switch it off before
  enabling this under dual-write is the same team decision case auto-closure records. Once it is retired, this is
  what closes both copies.
- **The system user is case auto-closure's**: `AUTOCLOSURE_SYSTEM_USER_EMAIL` (optional; empty acts as
  `domain.AutoclosureDefaultActor`, "System user"). `updated_by`, the activity entry and the task cascade's notes
  are written as that user, and `closed_by_id` is its user id when it has a `"user"` row, else NULL, as case
  auto-closure leaves `closed_by_user_id`. `closed_on` is the time of the close (`NOW()`), as for a case.
- **The exemptions ride an unexported context marker** (`withIncidentAutoclose`, `incident_autoclose_context.go`,
  the counterpart of `withAutoclosureActor`), so no HTTP request can ask for them. `UpdateIncident` reads it to
  resolve the actor and to set `IncidentLifecycleUpdate.AutocloseDueDays`, which makes `updateIncidentLifecycleTx`
  (1) re-check under the row lock that the incident is still due (`incidentAutocloseDue`), returning
  `repository.ErrIncidentNotDueForAutoclose` and writing nothing when it was re-opened, closed or touched since it
  was listed, and (2) close without the resolution code and notes a manual close needs.
- **Internal callers only**, checked twice as case auto-closure does: `internalOnly` on the route, and
  `RequireInternalCaller` in the service (403) before anything is listed. The scheduler's client id must be in
  `M2M_CLIENT_IDS`.
- **An incident with no `resolved_on`** (synced rows can lack it) is measured from `work_item.updated_on`, as case
  auto-closure's reference time falls back to it. Any later write to the work item pushes it back; review those in
  the first dry run.

The route takes `{resolvedForDays (required, 1-3650), limit (0/absent = 200, max 1000), dailyLimit (0/absent = no
cap, max 100000), dryRun}` (unknown fields are a 400) and answers `{dryRun, closed: [{id, number, resolvedOn}],
failed: [{id, number, error}], more, dailyLimitReached}`. `more` is true when `limit` incidents were selected: the
caller calls again, unless `dailyLimitReached` (below), when `more` is always false.

**Daily limit.** The first real run would otherwise close every incident Resolved since cutover, so, as case
auto-closure's `dailyLimit`, a positive `dailyLimit` caps how many incidents may enter CLOSED per UTC day. The
budget is `dailyLimit` minus the incidents with `closed_on >= 00:00 UTC today` (`CountIncidentsClosedSince`), and it
counts **every** close today, **manual ones included**, not only auto-closes. That is deliberate: it is the
conservative reading of a ceiling, needs no schema change, and avoids `closed_by_id`, which is NULL when the system
user has no `"user"` row, so auto-closes cannot be told apart reliably. A busy day of manual closes therefore
shrinks the auto-close's allowance. At the start of a call, `remaining <= 0` returns an empty page with
`dailyLimitReached: true` and nothing is listed; otherwise the page `limit` is clamped to `remaining`. A real run
re-reads the count before each close (a read, as case auto-closure does), so overlapping runs overshoot by a few at
most, and stops when it is used up. `dailyLimitReached` is true whenever the budget is used up (before the call, by
the call, or, in a dry run, by what it would close), and then `more` is false so the scheduler's paging loop ends
instead of running to its page cap; the scheduler logs it without alerting. A dry run applies the same budget and
clamp, so its `closed` count is what a real run would close; it returns one page only. The count filters on
`closed_on`, which has no index: it is one scan of `incident` per read, cheap at the table's current size, and a
partial index on `closed_on` is the follow-up if the table grows. Under `DATA_SOURCE=servicenow` (or without a
pool) it is a 503 (`NewUnavailableIncidentAutocloseService`; the reason is logged). A failure lands in `failed` (a
database error's text is only logged) and does not stop the rest; the incident stays RESOLVED and is selected
again. A dry run lists what is due as `closed` and changes nothing, so a repeated dry-run call returns the same
page.

- **Migrations.** 0273 adds `incident.closed_on` and `incident.closed_by_id` (`REFERENCES "user"(id) ON DELETE SET
  NULL`, as `resolved_by_id` in 0058) under a 5 s `lock_timeout`, as 0249 does; nothing is backfilled.
  0274 (`closed_by_id`) and 0275 (the partial `ON incident (resolved_on) WHERE state = 'RESOLVED'` the listing
  reads) build the indexes `CONCURRENTLY`, one per file, as 0263 does. `GetIncidentByID` selects the two columns,
  so **apply 0273 before deploying this build**.
- **A manual close records them too** (`updateIncidentLifecycleTx`): entering CLOSED from another state stamps
  `closed_on = NOW()` and `closed_by_id` = the acting user (NULL for a caller with no user row). Re-sending CLOSED,
  or re-opening, leaves both as they were. Read back as `closedOn` / `closedBy` on `IncidentView`.
- **Side effects checked**: `incident_outbox` (0181) records the change; `IncidentReportDrainer` acts only on a
  move to IN_PROGRESS or RESOLVED or a group change, so it acknowledges this as a no-op. No `incident.*` event is
  published (a manual close publishes none either).
- Tests: `incident_autoclose_integration_test.go` (`INCIDENT_AUTOCLOSE_TEST_DSN`: due / not due / NULL
  `resolved_on` / no close notes / other states, the default system user and one with a row, the task cascade,
  dry run, limit and `more`, the daily limit (manual closes counted, a second call closes none), the re-check under the lock, no comment rows, the manual close's stamps, and under
  dual-write, as case auto-closure's `TestAutoclosureIntegration_DualWrite*`: the close is mirrored as exactly
  `{state: closed}` with no user token, and a failing mirror neither fails the close nor repeats it),
  `incident_autoclose_service_test.go` (including the 403 for a caller that is not internal),
  `incident_autoclose_handler_test.go`.
