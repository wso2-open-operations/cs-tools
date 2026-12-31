# Case Paging from customer cases

Read when changing paging that starts from a customer case (`cases.go`).

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

### Case Paging from customer cases (`cases.go`)

The rules are `task-call-alert-flow/Case Alerts Rules.xlsx` (which replaced
`Case Paging Rules.xlsx` on 2026-11-04), the source of truth; change a rule
there first. Its "Case types & SLA" tab, and `task-call-alert-flow/case-types.yaml`
(checked by `case-types.schema.json`), say per case type whether and how it is
paged. Both engines read the
case events from the shared topic (`case.created`, `case.severity_changed`,
`case.assigned`, `case.comment_added`, `case.status_changed`); the ladder state
is keyed by the case id, and `Trigger.Record` is `case`.

- **Start**: `case.created` for a support case (`caseType` CASE) or a security
  report (`SECURITY_REPORT_ANALYSIS`, below); service request, engagement and
  announcement are never paged (`pagedCaseType`). S0 pages CRE and SRE, S1-S4
  CRE only; which severities CRE pages is `cre.trigger.priorities` (the local
  file leaves S4 out: paging S4 is optional).
- **Once acknowledged, `case.created` starts no chain.** A ladder that stops a
  case chain by acknowledgement (`stopAcknowledged`: CRE's assigned + assignee
  comment, an engineer's comment on a severity chain, SRE's assignment or
  assignee comment) records it per ladder (`incident:escalation:[sre:]case:acknowledged:<id>`,
  SET NX, 180 days, one key), and a later `case.created` for that case is
  skipped. entity-service sends one when a case is converted into a security
  report analysis (for its Chat card) and a redelivery repeats the original:
  on prod (8 Dec) a case answered at 12:05 and converted at 12:30 got a new
  chain timed from its 11:59 creation, which rang every level already due up
  to the heads. A severity raise still pages; a closed, exhausted or manually
  stopped chain records nothing. The record is written before the stop, so a
  failed write fails the event with the chain still running; a record that
  cannot be read pages the case (WARN). Tests: `paging/case_acknowledged_test.go`,
  `paging/case_acknowledged_store_test.go`.
- **Response SLA already met: `case.created` starts no chain either.** The record
  above misses a case answered while no chain ran (calls stopped by hand, or the
  ladder ran out). So, when there is no record, `case.created` reads the case's
  RESPONSE clock (`EntityClient.CaseResponseMet`, `GET /sla-status/clock-state?target=RESPONSE`,
  the clients' shared credential) and starts no chain when its latest clock is
  `ACHIEVED` or `COMPLETED` (an engineer replied, or the case was closed).
  `CANCELLED` is not met: a conversion cancels only a clock still running, so an
  unanswered converted case is still paged. No clock, a read that fails (WARN,
  status or error kind only) or no entity client pages as before. A chain
  already stored for the case is checked first and repaired (`resumeRunning`
  re-seeds its missing wakes) before either check can return: both decide only
  whether a new chain starts, and a redelivered `case.created` is what repairs a
  chain whose wake writes failed part way (a CodeRabbit finding). Severity changes
  and incidents never read the clock. Tests also: `paging/case_created_repair_test.go`. Wired
  by `NewEngine` from the notes client, so no new setting. Any CS engineer's
  qualifying reply meets the clock, not only the assignee's. Tests:
  `paging/case_response_met_test.go`, `paging/case_response_met_client_test.go`.
- **A security report** (decided 2026-12-04, workbook row T17) has no severity
  and a 1h response SLA, S1's. `triggerFromCaseCreated` gives it
  `securityReportPriority` (CRITICAL) and `Trigger.CaseType`, so it runs the S1
  CRE chain by the case's ABT (no ABT: U1/U2, even with `requireKnownTeam` on,
  since `cre-case` states no team and so sets `TeamOptional`), passes the gate
  only while S1 is in `cre.trigger.priorities`, and never pages SRE (S0 only).
  Stop rules are a support case's. entity-service does not stop a severity being
  set on one, and `case.severity_changed` carries no case type, so `handleCase`
  checks the stored chain: on a security report the change is recorded and
  ignored, never replacing or stopping the chain (the first severity set, with an
  empty `oldSeverity`, is already refused by `events.Validate`). A case converted
  while its support chain still runs keeps that chain (the conversion's
  `case.created` only repairs it), so a severity change there is a support case's.
  Everything shown
  (`Trigger.shownPriority`: rung cards, unanswered and no-one-on-call cards, the
  stop reply, the call script, the rung emails' subject, rung line and colours)
  says `notifications.SecurityReportAnalysisLabel`, never S1 or CRITICAL; the
  colours and the Chat mark are S1's. A chain saved before `CaseType` existed
  decodes as a support case. Tests: `paging/security_report_test.go`.
- **A case on no ABT team** (no CRE team on the case's account, or one that is
  not an ABT) routes by `UnassignedRule` (`U1` by IST day, `U2` at night) unless
  `cre.teams.unassignedLeads` is `rules` (Alert Settings, "Case with no ABT
  team"; default `shift_leads`, so the zero value too), which brings back the
  rule table's R1a/R1b/R3/R4b/R5/R6 rows. `UnassignedRule`: no Level 0 or 2,
  Level 1 the shift's leads (`SourceShiftLeads`: every ABT lead, not
  `teamLeadsToCall` of them, plus the Australia team's lead -- found among the
  `cre` teams by key, with a warning when there is none -- on LK_MORNING; the
  Americas leads at night), then the heads. A rung of more than three leads is
  called once (`shiftLeadsRepeatMax`, plan.go), so seven leads and both heads
  fit a cap of 12. The L1 email goes to those leads and nobody else (not the
  case team's own lead), with every ABT list in Cc by day. An unknown
  `unassignedLeads` value is logged and read as `shift_leads`. The ABT lead pool
  is found by team type when `teams.abts` is empty; entity-service compares
  `team.type` lower-cased, so a synced `CRE-ABT` matches `cre-abt`. When that
  read finds no lead (an entity-service from before the lower-cased match, or a
  type stored with a trailing space, which `lower()` does not trim; prod on 17
  Nov and 11 Dec: every "Team leads" rung -- R2's LEVEL_2, U1's LEVEL_1 -- went
  to the heads while `isABT` still routed the case as on an ABT),
  `abtLeadsByKey` reads the catalogue's teams by key and keeps the leads whose
  type matches as `isABT` compares it (trimmed, any case), logged as "found the
  leads by team key" (`TestABTLeadPool_*`). It reaches only the teams the
  catalogue lists: a type with a leading space does not start with `cre`, so
  entity-service leaves that team out of the catalogue (and the Team Schedule)
  and its lead out of the pool. Each lead is taken once (`eachLeadOnce`, named
  teams or by type): the members read returns a row per membership, and a lead
  of two ABT teams took two of the rung's slots.
  `TestNoCRECaseCallsTheHeadsFirst` pins, for every shift, ABT and no ABT, both
  modes, that a head is never a chain's first call; with nobody below at all the
  heads' calls stay held (`Safety.CallHeadsWithoutLowerTiers`, off).
- **Severity change**: a change stops the running chain and starts a new one
  for the new severity, from the first tier, even after acknowledgement. A
  severity a ladder does not page stops its chain (SRE below S0; S4 while it is
  off). The event has no timestamp, so the chain runs from now, and a
  redelivery is recognised by the chain already running at that severity.
- **A lowered severity starts no CRE chain** (`severityLowered`, S0 highest):
  a running chain carries on unchanged until it is acknowledged, and a stopped
  one stays stopped. Lowering into a severity CRE does not page (S4 while it is
  off) still stops it, and SRE is unchanged (it pages only S0, so a lowering
  always stops it). An old or new severity the code does not recognise counts
  as a raise, so a malformed event still pages (an empty one never gets here:
  the payload's validation refuses it).
- **Stop**: CRE needs an engineer assigned AND that engineer's public comment
  (`acknowledgement.requireBoth`). SRE on an S0 case stops when any engineer is
  assigned, or -- on a case already assigned when it became S0 -- on the
  assignee's public comment. Only gestures after the chain started count. A
  customer's comment and a work note never stop paging. A support engineer's
  comment before they are assigned is remembered and counts once they are. A
  closed case (`case.status_changed` "Closed", or a resolved/cancelled label)
  stops both.
- **After a severity change** any support engineer's public comment stops the
  new chain, on both ladders (`cancelEngineerComment`). The assignee is known
  only from a `case.assigned` this service saw, so on a case assigned before
  that the assignee's own comment went unmatched and the calls ran on (seen on
  prod, 2026-11-03). New-case chains keep the rule above. Three guards, each
  off when its field is absent (older publishers):
  - a comment whose `createdOn` is more than `commentClockSkew` (1m) before the
    chain's `Trigger.ChangedAt` (`changedAt` on `case.severity_changed`) is a
    redelivered old comment and does not stop it;
  - `supportEngineerUnknown` (entity-service could not check the role) with a
    `@wso2.com` author counts as an engineer's comment;
  - each ladder keeps the latest handled `changedAt` per case in Redis
    (`…case:severity-changed:<caseId>`, 7 days, `SetSeverityChangedAt` never
    moves it back, in one compare-and-set script), so a replayed or older
    severity change is ignored even after its chain stopped and its state was
    deleted. A failed read or write of that record is logged and handled as
    before.
  - the check, the new chain and the record run under a per-case lock for the
    ladder (`…case:severity-lock:<caseId>`, 30s, released by token), because
    the live and dead-letter consumers can each hold a change for one case:
    unlocked, an older change could pass the check and replace the newer
    chain. A change that finds it held waits up to `severityLockWait` (10s),
    then errors so the consumer retries; a Redis error proceeds unlocked.
    The lock is a lease: building a plan makes sequential entity-service
    calls (25s timeout each), so it can outlast 30s. The holder renews it
    every `severityLockRenew` (10s, token-checked `RenewCaseSeverity`), and
    the work runs under a context that is cancelled when a renewal finds the
    lock lost or Redis unreachable -- its writes then fail and the change is
    retried, rather than overwriting the chain of whoever holds it now.
  The new fields are decoded strictly: deploy this service before the
  entity-service that sends them.
- **SRE team**: an S0 case's SRE ladder pages its account's SRE team
  (`sreTeamName` on `case.created`/`case.severity_changed`, entity-service's
  `account.sre_team_id`), carried as `RoutingContext.SRETeam`; `Trigger.Team`
  stays the CRE team. Who is called (`ownSRETeam`, the rota), the card spaces
  (`chatTeams`), the team's channel (`channelFor`) and the closing replies all
  follow it. The name must resolve, through `sre.teams.aliases`, to a team in
  `sre.teams.abts` (and to a `sre.teamChats` key for its own space); one that
  does not, or a case with none, pages every team on `defaultRota` and posts
  to `teamlessChats`, as before. Until 2026-10-26 every S0 case was paged that
  way. Both fields are new and this service decodes strictly: deploy it before
  the entity-service that sends them.
- **Assignee**: the starting events carry none, so the current assignee is kept
  in Redis from `case.assigned` (`incident:escalation:case:assignee:<caseId>`,
  shared by both ladders).
- **Summary**: written onto the case as a work note, `POST /cases/{id}/comments`
  `{type: work_note, actorEmail}`. The actor is `INCIDENT_ESCALATION_NOTE_ACTOR`
  (default `system-m2m@wso2.com`), and this service's client id must be in
  entity-service's `M2M_CLIENT_IDS`. A failure is logged, never retried.
- The voice message and card say "Assign the case to yourself and add a public
  comment to stop further calls"; the card links to `/cases/<id>`.

**Configuration** is the file's `sre:` section, the same shape as `cre:` plus
`timing` and `teams.abts`/`teams.aliases`; who climbs it is `DefaultRouting`, in code. Each
ladder's own keys are refused on the other (a `timing:` under `cre:` is an
error, not ignored), and a team in both `cre.teams.abts` and `sre.teams.abts` is
an error -- its lead would still be called on every CRE ladder's
`all_team_leads` rung.

**Numbers**: the rota holds none. `INCIDENT_ESCALATION_PHONES` (JSON, e-mail ->
E.164) or `INCIDENT_ESCALATION_TEST_CALL_TO` (every call to one number) fill
them through `TeamScheduleResolver.WithPhoneBook`. A chat-only ladder needs
neither. The phone book is a fallback: a valid CSM profile number replaces its
entry (`ProfilePhoneResolver`); `TEST_CALL_TO` is never replaced, and the
roster resolver applies it too (`RosterResolver.WithTestCallTo`).

**Where alert-born incidents come from.** `sre-alert-core-service` creates the
CSM incident (`engine.deliverAndPersist` -> `notify.NotifyCSM` -> `POST
/incidents` on csm-integration-service, which passes the body through to
entity-service). entity-service publishes `incident.created` through
`publishIncidentCreatedEvent` on every data source, plain `postgres` included,
once the insert commits; the event is enriched from the stored incident, so it
carries the team, priority and contact type routing reads. The create request
sends `contactType` when the alert's source has one (AZURE, SITE_247,
SENTINEL), which the `monitoring` rule matches. It sends no assignment group:
entity-service assigns the incident to its service's support group (#2353), and
that group's family is what the `sre-abt-team` rule matches. The local
end-to-end tools (`sre-e2e.sh`, `trigger-escalation.sh`) still publish the
event themselves, through `entity-service/internal/tools/publishincident`, to
drive a ladder without creating an incident.

**Incident topic.** With `INCIDENT_EVENT_HUB_TOPIC` set (e.g. `sre-events`), entity-service publishes every `incident.*` event there instead of the shared topic, and the SRE ladder adds a consumer on it (group `PAGING_SRE_INCIDENT_CONSUMER_GROUP`, default `csm-notification-service-paging-sre-incidents`; a new group, so it takes the Case Paging name, while the existing groups keep theirs because renaming a group drops its offsets) while keeping its shared-topic consumer for customer cases (a case S0 pages SRE). The CRE ladder never reads it. All of an incident's events move together, so its stop signals arrive where its trigger did. Roll out here first, then on entity-service; reading both topics through the switch is harmless (create-if-absent). The dispatcher must keep seeing `incident.created` (its default on-call call): when `SRE_EVENT_HUB_TOPIC` is the same topic the `sre-events` consumer (`HandleShared`) already reads it, otherwise `incidentDispatchConsumer` starts a dispatcher consumer on it (group `INCIDENT_CONSUMER_GROUP`, default `<EVENT_HUB_CONSUMER_GROUP>-incidents`, dead-lettering to the case DLQ where these records went before).

**Wiring** (`cmd/server/main.go`): inside the Redis block, started only when
the ladder has somebody to resolve rungs from (`escalationStartProblem`): the
Team Schedule, with `INCIDENT_ESCALATION_RESOLVER=team-schedule` and
`CUSTOMER_ENTITY_BASE_URL` set, or else a non-empty
`INCIDENT_ESCALATION_ROSTER` — a ladder that can never call anyone is worse
than an absent one, because it looks like coverage. The roster is required
only when it is what the ladder reads (it used to be required in both modes);
one that is set but does not parse stops the engine either way. Shares `CALL_SENDING_ENABLED` with the dispatcher's call. Startup
warns when `INCIDENT_DEFAULT_CALL_TO` is also set: the dispatcher's single
immediate call predates the ladder and is **not** in the specification (its
initial reaction is the Chat alert and an email); unset it once the ladder
covers an environment, or an incident gets both.

**On leave** (`cre.onLeave`, `sre.onLeave`, `sme.onLeave`: `skip`, the
default, or `call`). Someone who holds a rung but is on leave that day is left
out under `skip` -- the rung goes to whoever else holds it, or the ladder
climbs past -- and rung under `call`, after anyone available on the same tier
(`preferAvailable`). The rota rungs (CRE rota pairs, SRE tiers, SME tiers) ask
`GET /team-schedule/on-duty` for people on leave only under `call`
(`includeOnLeave=true`; they come back marked `onLeave`). The CRE responder,
lead and head rungs come from membership, which knows nothing of leave, so
under `skip` they are filtered by `POST /team-schedule/absences/search` for the
incident's date in IST (`withoutAway`; a span that moves someone to another
team is work, not leave); if that read fails the rung is rung as it is. The
engine stamps the ladder's setting on `RoutingContext.CallOnLeave`. Before
2026-10-09 the CRE membership rungs rang people on leave regardless.

**Phone numbers** come from each person's own CSM Portal profile. The Team
Schedule names who to call but holds no numbers, and a call plan drops anyone
without one (`NO_NUMBER`). `ProfilePhoneResolver` wraps whichever resolver is
in use and fills a missing number. **CSM answers first**: one batched
`GET /team-schedule/paging-contacts?emails=` per rung (3 s) returns, per person,
`dialPhone` -- the number on their profile (`"user".phone`, which the portals
write since the "store the user's phone" change) when it is E.164, else the
paging-only number a lead or admin stored (`paging_contact`) -- and `dialSource`
(`profile` / `paging`). **Asgardeo is the fallback** for people CSM has no
callable number for (`scim.Client.MobileNumber` reads the `mobile` phone the
portal's profile dialog writes there), once per person per two minutes, 3 s per
lookup; it exists until `"user".phone` has been filled from Asgardeo, and
`PAGING_PHONE_SCIM_FALLBACK=false` turns it off (paging then never calls
Asgardeo; the onboarding flow keeps its own use of `SCIM_BASE_URL`). The CSM
portal backend reads the same variable for the Case Paging readiness strip. A CSM lookup that fails falls back to Asgardeo for
everyone. An older entity-service sends only the paging-only number (no
`dialSource`); it is then used after the Asgardeo profile, as before. Order
(first match wins): `INCIDENT_ESCALATION_TEST_CALL_TO` (`Recipient.PhoneFixed`,
never replaced), then the person's **CSM profile number**, then a number they
already carry (the phone book, `paging-alert.yaml`, the roster), then their
alert-only number in CSM, then Asgardeo's. Until 2026-10-18 the configured
number came first and an old phone-book entry beat a corrected profile. A lookup that fails, times out or is not E.164 leaves that one
person `NO_NUMBER` and never fails the tier. `phones.source: none` turns it all
off. Applies to the CRE and SRE ladders and the SME page alike. Nothing is
persisted outside the plan, and the number is never logged.

**Test calls** (`testcall.go`): `paging.test_call_requested` (entity-service,
on the main topic, `entityId` = userId) reaches `dispatch` and is handed to
`paging.TestCaller` (wired in `main.go` when Redis and `CUSTOMER_ENTITY_BASE_URL`
are set). One request per person per 2 minutes (Redis SETNX); the file's
`testCall` section (`enabled`, default on; `allowedNumbers`, empty = any) and
`CALL_SENDING_ENABLED` gate it, and a refusal is reported `failed`. One short
call is placed and the event acknowledged; a goroutine on the server context
asks Twilio for the call's status (`TwilioClient.GetCall`) after 60 s, then
every 20 s up to 3 min (still in progress at the end is `completed`, anything
else `no-answer`), and PUTs `completed`/`no-answer`/`busy`/`failed` to
`/team-schedule/paging-contacts/{userId}/test-result` (three attempts). A
restart during the wait leaves the status `pending` (accepted for phase 1).

**Call outcomes** (`call_outcome.go`, `ALERTING_CALL_OUTCOME_CHECK`, default
on, `false` turns it off): a rung's call is logged `ALERT TRIGGERED ...
status=queued`, which only says Twilio took it. Unless the flag is `false`,
`Engine.WithCallOutcomeWatcher` gives
both engines one `CallOutcomeWatcher`, and every call `placeVia` places (a
`ChannelCall` delivery with a sid) is asked of Twilio the same way a test call
is -- after 60 s, every 20 s, up to 3 min -- then logged once as
`escalation: call outcome` with `callSid`, `result`
(`completed`/`no-answer`/`busy`/`failed`/`canceled`, or `unresolved` with the
last `twilioStatus`), at info when answered and warn otherwise. Logging only:
the ladder never reads it. Not a `StatusCallback` on purpose -- that needs a
public route this service does not have. `completed` means Twilio connected
the call; a voicemail pickup is `completed` too. A restart during the wait
loses that line.

**People in logs are ids.** Every paging log line names a person as
`recipientId` = `Recipient.LogID()`: the CSM user id the Team Schedule gave
(`Recipient.UserID`, filled from on-duty assignments and team members), else
`e:` + 12 hex of the SHA-256 of the lower-cased email (heads and leads named in
configuration have no user id), never a name, email or number. Chat cards and
the execution summary still name people; they are for people to read.

**Calls switch on when the ABT lead pool is verified.** Before any call is
placed, `applySafety` asks the resolver for its whole lead pool
(`LeadPoolResolver`; every `lead` on the ABT teams, numbers filled from
profiles) and, if any lead has no E.164 number, holds the plan's calls
(`safety.callWithoutVerifiedLeads: true` overrides). Without this, a lead tier
with no numbers is skipped as `NO_NUMBER` and an unanswered incident of any
priority climbs from LEVEL_0 straight to the heads. Separately, the heads
(LEVEL_3/LEVEL_4) are held when no call on LEVEL_0..LEVEL_2 has a number
(`safety.callHeadsWithoutLowerTiers: true` overrides).

Both holds are setup, not incident outcomes, so they are **logged only, never
written to the work note**: a call-only ladder held by the gate schedules
nothing and writes no note (`Plan.CallsHeld`); with `both`, entries keep their
chat cards and only the call is skipped (`PlannedCall.HoldCall`). A resolver
without a lead pool (the hand-maintained roster, whose entries carry numbers)
is not checked. To keep calls off entirely regardless, use `channel: chat` or
`log`.

**Rung email** (`rung_email.go`, `cre.email`, off unless `enabled`): one email
per rung of a customer case's CRE chain, sent when the rung opens; LEVEL_0 gets
none. Recipients (agreed 2026-10-13/15): L1 To the case's ABT team lead
(`TeamLeadResolver`) Cc that team's list, L2 To every ABT team lead (`LeadPool`)
Cc every ABT team list; at night (USA/USA_WEEKEND) L1 and L2 **add** the
Americas -- L1 also To the Americas team leads, L2 also To the America Team
lead (the night calls' own rungs), both also Cc the Americas team list; L3 To
the CRE head Cc
`creTeamList`, L4 To the CS head Cc `csTeamList`. Lists are
`cre.email.teamLists` (team key -> address; the case team through
`teams.aliases`); a list not configured sends with no Cc. Every rung of a chain
shares one subject, `[Attention needed] [Case Alerts] S0 CS0099001 Respond to
avoid Response SLA breach`, so a case's emails group into one Gmail conversation (the email service sets no threading
headers, and Gmail splits on a changed subject; agreed 2026-10-15); the body's
first line names the rung (`S0 alert at L1 for Atlas ABT Team Lead`, night
adding `and Americas Team Leads`), the second says where the case stands and what is
still missing to stop the chain, read from the ladder's state at send time
(`caseStillNeeded`: e.g. `Current state: assigned, but the assignee has not
added a public comment yet. To stop the alerts: the assignee adds a public
comment.`; no line once both gestures are in), each email lists the rungs already emailed,
and it signs off "CSM Case Alerts". It
is not a notifier: a notifier delivers one attempt to one person (an L2 email
would go once per lead), and a call plan drops people without a number and
holds every call until the leads are verified. So `schedule` records what each
rung resolved to (`recordingResolver`, no second lookup), `planEmails` adds
`Plan.Emails` **before** `applySafety` (held calls do not hold the emails;
`safety.maxLevel` is honoured), and each email has its own wake entry
(`<caseId>|email|<n>`) on the same clock, dropped with the calls by an
acknowledgement, a closed case or a severity change (which starts a new series).
`LadderState.EmailSent` is parallel to `Plan.Emails`; `AllSettled` waits for
both. Sending follows `EMAIL_SENDING_ENABLED`/`EMAIL_DEBUG_MODE`, **not**
`CALL_SENDING_ENABLED`; a transient failure retries each tick for
`emailGiveUpAfter` (15m), a 4xx is not retried. Logs carry counts, never
addresses. Not on the work note yet. The template is
`notifications/templates/case_paging.html` (agreed 2026-10-15): a bar and rung
callout in the severity's colour, the logo, the rung line first, then
rows for case number, WSO2 case ID, short description, severity, account, team,
escalation level (coloured L1 blue to L4 red), created, waiting for, already
notified, next escalation, and a "View case" button; tables and inline styles
only, ASCII only. It never shows a customer escalation (`case.escalated` is a
separate flow). Every rung's email opens "Case <n> (<sev>) is still in open
state and response SLA remaining time is <t>" ("...was breached <t> ago" once
past it), with the SLA part highlighted as a badge in the severity's colours (red
once breached), counted from the chain's start against the `response` clock of the
SLA duration policy the SLA engine fetches at startup (`RungEmailSending.SLADurations`),
else WSO2's published defaults (S0 15m, S1 1h, S2 4h, S3 6h, S4 24h, as migration
0192 seeds them). `cre.email` is set on the Alert Settings tab like any other
CRE value, so no new setting goes into the mounted file: `email.enabled`,
`email.teamLists` (team key -> address), `email.creTeamList`,
`email.csTeamList` (`caseAlertKeys`, `caseAlertValueSpecs` in entity-service).
A saved key replaces the file's, an unsaved one keeps it
(`TestRungEmail_SavedSettingsReplaceTheFile`); the three list keys log
"changed", never an address. A list for a team that is neither in
`teams.abts` nor `teams.americas` is dropped with a change line before
`Config.validate` (`dropUnknownEmailTeamLists`), so one stale list cannot
refuse the whole merge. A file that still has the block keeps working. Leave
its lists out rather than empty in the shipped files, so the two load alike.

**Not built**: the two
erroneous-scenario emails (section 12.0), LEVEL_0 availability filtering
(section 8.0), a ServiceNow-backed `Resolver`. **No longer relevant**: `abtEligible` was never populated by any publisher, so
every incident used to route as `UNKNOWN_ABT`. The updated rule table does not
ask: whether an incident is on an ABT team is answered from the team's own
`team.type`, which entity-service already records, and the matched rule's id is
stamped onto the routing context by `BuildPlan` and reported everywhere. The
field remains on the payload for decode compatibility and is unread.

**Testing**: `matrix_test.go` walks all fourteen rules against all five
priorities; `store_test.go` runs against a real Redis when one is reachable
(`REDIS_URL` first, then `REDIS_ADDR`) and skips otherwise. See "Testing the
incident call escalation" in `README.md` for exercising a ladder end-to-end
against the local Team Schedule or the full service.
