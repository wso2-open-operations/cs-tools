# Incident call escalation: ladder, SRE, Special Ops

Read when changing `internal/paging` or `internal/escalation`: the call ladder, the SRE ladder and team schedule, or the Special Ops (SME) page.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Incident call escalation

The ladder lives in `internal/paging`, not `internal/escalation`: that
package is the customer-frustration detector's client (next section), and
"escalation" is the customer-initiated feature's word. The two share no
code, types or configuration.

`internal/paging` runs the incident call-escalation ladder from the
"Synchronizing Twilio Alerts for New Incoming Incidents Based on ABT Model"
specification: an unattended incident climbs five rungs (LEVEL_0 rotation
lead/members — rotations only — then ABT leads, ABT team leads, Head of BU,
Head of CRE), each rung placing several calls spaced apart before escalating,
on a clock set entirely by the incident's priority (section 7.0's table, in
`policy.go`'s `DefaultPolicy`, verbatim — with two documented divergences
where the document's own rows don't sum to its stated totals; the formula
wins and tests pin both). Like `internal/slaengine`, it is its own consumer
group on the shared topic (`INCIDENT_ESCALATION_CONSUMER_GROUP`) plus a
ticker, with Redis as its only durable state — the same `REDIS_URL`/
`REDIS_ADDR` client, its own keys. Structure:

- **`policy.go` / `plan.go` — pure.** `Lookup` resolves a priority (P-notation
  or a label: both the case-severity vocabulary and ServiceNow's incident
  priority enum, whose `MODERATE` is the spelling `MEDIUM` — `PLANNING` is
  deliberately absent, section 7.0 has no row below P4). `BuildPlan` expands a
  `Trigger` into every `PlannedCall`, resolving recipients **once per rung**
  (a live roster could otherwise answer two attempts of one rung
  differently). `ExecutionSummary`/`WorkNote` render section 11.0's work note,
  titled "Call alert summary", each level opening with "Start : Call level" (they
  were "Execution Summary Of the Escalation Flow" and "Start : Escalation Step";
  a call alert is not an escalation, EL1-EL4), from the engine's *placed flags*, not from scheduled times — a cancellation
  and a call due at the same instant race, the cancellation wins, and
  reporting by time alone claimed calls that never happened.
- **`resolver.go` — the seam.** `RoutingContext.HasNotificationLevel` decides
  whether LEVEL_0 exists: rotation shifts only, **and on USA_WEEKEND only when
  not ABT-eligible** (rule R10 has no notification level, R12/R14 do — the one
  input that changes the ladder's shape rather than who answers).
  `ABTEligible` is a `*bool` in both the payload and the routing context,
  because there are three states: eligibility splits the rule table in half,
  so "nobody told us" is genuinely different from "told no" — and it is the
  common case, since no publisher sets it. Unknown reports the rule as
  `UNKNOWN_ABT` rather than a confident wrong row, and keeps LEVEL_0 on a
  USA_WEEKEND rotation (waking one extra person is the recoverable error;
  dropping the fastest rung on a weekend night is not).
  `RoutingContext.Rule` names which of section 5.0's fourteen rows an incident
  routes by; nothing branches on it, it exists so the path is *reportable* —
  it's in the schedule log line, every placed call, both endings, and the work
  note. `Resolver` is the interface the rule table's data plugs into.
  **`RosterResolver` is a stopgap**: the specification resolves recipients
  from ServiceNow (`sys_user_group_type`, `u_team_member_role`, the On-Call
  Scheduling module), none of which is reachable here, so an operator roster
  (`INCIDENT_ESCALATION_ROSTER`, JSON) implements the table's specificity
  order — team, then shift pool, then default — against hand-maintained data.
  Section 8.0's LEVEL_0 availability filtering is not implemented (no
  schedule to read). `StaticResolver` is for tests.
- **`shift.go`.** `ShiftAt` derives the effective shift from the trigger
  time in IST (section 6.0's boundaries); the night shift straddles midnight,
  so pre-06:00 hours belong to the shift-day that opened the night before.
  This assumes ServiceNow's `openedOn`/`createdOn` are UTC — the whole repo's
  existing `parseSNDateTime` assumption, but a 5.5-hour error here puts an
  incident in the wrong shift entirely, so confirm it against a real record.
- **`engine.go` / `store.go` — the two halves.** `Handle` reacts to four
  events: `incident.created` claims the incident **create-if-absent** (a
  redelivered trigger must not restart a ladder from LEVEL_0; one with
  `suppressPaging` starts none);
  `incident.priority_elevated` deliberately **replaces** a running ladder,
  retiring its outstanding calls; `incident.acknowledged` (leaving NEW) and a
  public `incident.comment_added` are the two halves of an acknowledgement and
  **both are required**: each is recorded on the ladder's own state as it
  arrives, in either order, and the ladder keeps climbing until the second one
  does. A status move on its own is what a dispatcher does while triaging a
  queue, and treating it as an answer silenced the pager for incidents nobody
  had picked up. `acknowledgement.requireBoth: false` restores the old
  either-gesture rule. A work note
  (`isPublic: false`) is ignored. `Tick` (every `INCIDENT_ESCALATION_TICK_INTERVAL`,
  default 5s — finer than the SLA engine's, since P0's calls are a minute
  apart) scans the wake ZSET, and for each due call: **place, then record,
  then drop the wake entry** — a crash between the first two repeats the call
  next tick, which is the direction to fail in for a paging system.
  Before dialling, the replica **claims** the call (`Store.ClaimCall`, a SETNX
  keyed by call and chain, one-minute TTL): two replicas -- a rolling restart
  always has two for a moment -- cannot both dial it, and a replica that dies
  mid-call delays it by at most the TTL instead of losing it. A transient
  failure releases the claim so the next tick retries.
  **A trigger whose last call is already in the past is dropped**: this
  group reads the topic from its first offset the first time it exists, so
  the first deployment replays retention, and without that guard the next
  tick burst-dials every rung of every stale incident. A short backlog still
  catches up correctly (offsets are from the report time on purpose).
- **`client.go`.** A narrow entity-service client whose one job is PATCHing
  the execution summary onto the incident as a work note. **Optional**
  (`CUSTOMER_ENTITY_BASE_URL` unset → summary logged instead), unlike the SLA
  engine's — this engine's job is placing calls; the summary is a record.
  Loop-safe: a work-notes-only PATCH publishes no escalation signal, and
  `incident.comment_added` comes from a different endpoint this never calls.
- **`config.go` — what a deployment may spend.** `INCIDENT_ESCALATION_CONFIG`
  points at a YAML file governing **both** ladders (`cre:`/`sre:` sections):
  an `enabled` master switch, a per-ladder `channel`, `trigger` conditions
  (`priorities`/`teams`/`excludeTeams`/`shifts`/`requireKnownTeam`) deciding
  which incidents get a ladder at all, and `safety` caps
  (`maxCallsPerLadder`/`maxLevel`/`allowedNumbers`) capping what one ladder may
  spend. It is a file rather than more environment variables because every
  knob in it changes how many calls get placed, and therefore the bill — and
  because the answer to "what will this deployment dial" should be one
  readable thing, not eight variables assembled by hand from a container spec.
  Rules worth keeping: an **unreadable or invalid file disables both ladders**
  and logs it, never a silent fall back to defaults nobody chose; an
  **unknown key is an error** (`KnownFields(true)`), because a misspelled
  `maxCallsPerLadder` that is quietly dropped leaves an operator certain they
  have capped the spend when they have not; `safety.maxLevel` is a **`*int`**
  so absent and `0` are different — LEVEL_0 is a legitimate cap and the zero
  value of the struct (what a deployment with no file, and every hand-built
  `EngineConfig` in tests, gets) must mean *no* cap, not "truncate every ladder
  to one rung". With **no `INCIDENT_ESCALATION_CONFIG` set at all** the service
  behaves exactly as it did before the file existed, so adopting it is opt-in;
  `INCIDENT_ESCALATION_ENABLED` overrides the file's master switch in both
  directions, so a ladder can be stopped without editing and shipping a file
  mid-incident. `Engine.applySafety` trims a freshly built plan to the caps
  **before it is stored**, recording a `PlanIssue` (`LEVEL_CAPPED`,
  `NUMBER_NOT_ALLOWED`, `CALL_CAP_REACHED`) for each, so a ladder reaching
  fewer people than the rules say lands on the work note rather than being a
  quiet saving.
- **`case_alert_settings.go`, `case_alert_values.go` + `cmd/server/case_alert_settings.go`
  — settings saved on the Team Schedule.** `PAGING_CONFIG_SOURCE` (an env var, not a
  file key: the file is decoded strictly, so a new key would turn paging off on
  older builds) is `db` when unset: everything saved, for CRE, SRE and SME
  (rooms, routes, ladder values; SME values via `smeCaseAlertKeys`), each key
  in place of the file's; nothing saved is the file. A saved SME room replaces
  or adds that team's `sme.teamChats` entry; an SME team with no room of its own
  uses `sme.chat` (`smeNotifiersFor`), never no card. `off` never asks
  entity-service.
  `shadow` reads `GET /team-schedule/case-alerts/settings/runtime` once at start,
  logs what `MergeCaseAlertSettings` would change, and runs on the file; `db`
  runs on the merge. The merge only replaces what was saved -- a ladder's shared
  room, an SRE team's room (and its teamless flag), an alias or a default group
  -- and puts each saved URL in a `CASE_ALERTS_ROOM_*` variable so the engine
  reads it like any webhook (`Chat.WebhookURLEnv`) and nothing in it changes.
  The result must pass `Config.validate`; entity-service down, a refused merge
  or a failed setenv all keep the file, never `DefaultConfig`. Group names are
  matched case-insensitively, as the resolver does. The equivalence test
  (`SavedLikeTheFileChangesNothing`) pins that settings saved to match the file
  page exactly as the file does.
  **Ladder values** (`case_alert_values.go`) are the rest of `cre:`/`sre:`:
  one key each (`teams.abts`, `heads.cre`, `trigger.priorities`,
  `timing.interval`, ...), in the file's shape, applied before rooms and routes
  by a setter per key in `caseAlertKeys` (which must match entity-service's
  `caseAlertValueSpecs`; `TestCaseAlertKeysMatchTheTab` lists them). An unknown
  key or one for the other ladder is skipped and logged; a value in the wrong
  shape refuses the merge. Each ladder's own switches are keys too:
  `enabled`, `channel` (CRE, SRE, SME), `safety.maxCallsPerLadder`,
  `safety.callWithoutVerifiedLeads` and `safety.callHeadsWithoutLowerTiers`
  (CRE, SRE), so a ladder can be turned on, put on chat only or have its
  holds changed from the tab (a file with no `sme:` section still gets the SME
  page from a saved `enabled`). The file's top-level `enabled`, the
  `INCIDENT_ESCALATION_ENABLED` kill switch, `safety.maxLevel`,
  `safety.allowedNumbers`, `phones`, `testCall` and `rules` are not keys: they
  stay in the file. The applied report also carries `channels`
  (`EffectiveChannels`): per ladder whether it runs, its channel, and each SRE
  and SME team's channel in use (the ladder's narrowed by the team's own) and
  whether it has a room. Saved values still apply only at start-up.
  It also carries `groups` (`CaseAlertGroupRouting`): per ladder the
  assignment-group aliases (lower-cased group to team key), and for SRE the
  default groups and the teams with a room but no rota, so the tab can say
  where each group goes and stop warning about groups the file routes.
  The applied report carries `running` (`RunningCaseAlertValues`): every
  ladder value the process runs with and whether it came from the file or the
  tab -- in shadow the file's, so the tab can copy them. Heads go with a name
  and email, never a phone. It also carries `fileOnly`: what only the file
  sets (on/off, channel, safety caps, phones.source, `ackChat`), shown read-only on the
  tab; allowed numbers are counted, never listed. CRE's also carries the rung emails
  (`email.enabled`, `email.teamLists` counted, `email.creTeamList`/`email.csTeamList`
  as set or not, never an address; the tab hides that row now that the four are
  tab values, which `running` reports with their addresses, like a head's), `rules.custom` and `timing` (`creChainTiming`:
  severity to the minutes each step L0-L4 is called, from `DefaultPolicy`, so the
  tab cannot drift from the code), so every CRE setting shows on the tab. `SmallFilePlusSavedIsTheFullFile` pins that
  `paging-alert.minimal.yaml` plus everything copied from the full file pages
  exactly as the full file.
  **Team channels** (`team_channel.go`): a saved SRE team row may carry a
  channel; it becomes `LadderConfig.TeamChannels` (`yaml:"-"`, never from the
  file). `channelFor` reads the incident's own SRE team (through aliases) and
  `narrowChannel` keeps only what both the team and the ladder's file channel
  allow -- a team can drop calls, drop chat or go to log, never add a channel.
  It is used where the plan is built, in `applySafety` and in `place`
  (`withChannel` filters the notifiers). An incident with no SRE team of its
  own uses the ladder's channel.
  A **db start** retries entity-service for `PAGING_CONFIG_WAIT` (default 2m;
  network errors, 5xx and 429 only), then falls back to the last settings a db
  start loaded, kept in Redis under `incident:escalation:case-alerts:last-loaded`
  without webhook URLs (so rooms come from the file), and only then to the
  file. A fallback start does not report.
- **`notifier.go` - which channel a rung reaches people on.** The ladder's
  timing, routing and cancellation are channel-agnostic; only the last hop
  differs. `INCIDENT_ESCALATION_CHANNEL` picks `call` (the specification's
  own, and the default), `chat` (a card in the incident's Google Chat space
  via `SendEscalationAlert`), `both`, or **`log`** — which runs the entire
  ladder and writes a line per rung naming who it *would* have reached,
  reaching nobody. `log` exists because the two channels that reach people
  both need an account: calls cost money per rung, chat needs a webhook for a
  room real colleagues sit in, and neither is something to point at a test.
  It is a channel rather than a global dry-run flag so it appears where every
  other delivery decision does, and it is **exclusive** — `Channel.Uses`
  reports false for `log` against `both`, so a log ladder wires that notifier
  and nothing else; a live ladder that also emitted "would notify" lines would
  read like a dry run mid-page. It logs the recipient's `recipientId`
  (`Recipient.LogID`), never a name, address or number. **A chat card does not wake anyone**
  - the initial Chat alert already exists and the ladder exists because it
  was not enough overnight - so `chat` alone is a real reduction in what the
  feature does. Where it earns its place is alongside the calls, giving the
  room sight of an escalation climbing, and as the only channel exercisable
  end to end without a telephony account. Chat posts **once per rung**, not
  per attempt: a rung's repeats exist because a phone went unanswered, a
  question a posted card cannot ask, and a P1 ladder's fourteen attempts
  would bury the room. With `both`, each channel is attempted even if the
  other fails.
- **`internal/notifications/ssml.go`.** `MakeSSMLCall` speaks a typed
  `Speech` tree as real nested SSML inside `<Say>`. It exists because
  `MakeCall`'s chardata escaping — correct, and what stops TwiML injection —
  read an SSML *string*'s tags aloud. The tree keeps both properties: markup
  on the wire, text that can never become markup (caller text only ever
  reaches the document through `xml.CharData`). Opt-in via
  `INCIDENT_ESCALATION_SSML=true`. No `<speak>` root: in TwiML, `<Say>` is
  the root.

### The SRE ladder (`sre.go`, `teamschedule_sre.go`)

There are two ladders, and **one engine per ladder**: `cmd/server/main.go`
starts a CRE engine and an SRE engine (`EngineConfig.Kind`), each with its own
channel, its own consumer group (`INCIDENT_ESCALATION_CONSUMER_GROUP`,
`INCIDENT_ESCALATION_SRE_CONSUMER_GROUP`) and its own Redis namespace
(`Store.ForLadder` -- the CRE ladder keeps the original keys, so ladders stored
before this existed are still found). One engine per ladder because **a P0 CRE
incident climbs both at once**: sharing one namespace would make the second
SETNX look like a redelivery, and sharing one wake index would let each tick
place the other ladder's calls over its own channel.

**Which ladders a record climbs is code, not configuration**: `DefaultRouting`
in `routing.go`. It used to be the file's `routing:` section; on 2026-10-07 it
was taken out of the file on purpose -- these rules are the Case Paging design,
and changing them should be a reviewed code change, not a file edit on a running
deployment. A file that still has a `routing:` section is refused (unknown key).
`EngineConfig.Routing` remains for tests only. `Engine.claims` matches the
record kind (`case`/`incident`), the team family (`sre` / `cre` / `none`, from
`TeamScheduleResolver.TeamFamily`), `contactType` and priority against the
rules, and an engine claims the record when a matching rule names its ladder --
so one record can climb both. A rule with **no** `team` condition takes
team-less records and overrides that ladder's `trigger.requireKnownTeam`
(`excludeTeam` does not count as a team condition). The rules:

    cre-case      record [case]                                        -> cre
    cre-p0        record [case], priority [S0]                         -> sre   (S1 Critical: CRE only)
    sre-abt-team  record [incident], team [sre]                        -> sre   (sheet "Yes" rows)
    monitoring    record [incident], contactType [AZURE, SITE_247,
                  SENTINEL], excludeTeam [cre]                         -> sre   (sheet "No" rows)

An incident on a CRE team matches nothing: CRE work arrives as a case. The
ladder-mechanics tests drive the CRE ladder with incidents through an explicit
`incidentRouting` (engine_test.go), not the default.

`contactType` comes from entity-service's `incident.created`
(`IncidentCreatedPayload.ContactType`, the incident view's label, falling back
to the create request's); it is compared ignoring punctuation, so `SITE_247`
matches the database's `SITE_24_7`. The one rule kept in code is a property of
the SRE ladder, not of routing: its clock ignores priority, so an elevation
starts an SRE ladder only through a rule that conditions on priority.
`crePriorities` (the earlier SRE-only setting) is gone -- an unknown key, so a
file still carrying it fails to load rather than being silently ignored.

An incident is an SRE team's when its assignment group (after
`sre.teams.aliases`) is in `sre.teams.abts`; with no list configured, the Team
Schedule catalogue's team `family` answers.

    LEVEL_0  L1 support   at once
    LEVEL_1  L2 support   +interval (5m)
    LEVEL_2  L3 support   +interval
    LEVEL_3  L4 support   +interval, only with sre.timing.includeL4 (NOT CONFIRMED)

**One call, one person per rung**, the same clock for every priority, and **no
priority gate** -- `PolicyFor` gates only the CRE ladder on priority; an SRE
incident at PLANNING still gets its clock. The clock is `sre.timing`
(`SRETiming.Policy`); without a file, `INCIDENT_ESCALATION_SRE_L4` still turns
L4 on. A rung is whoever holds that **tier** on an SRE window at the instant
**that rung opens** (on-duty `tier`, else the window's own) -- not the report
instant: a ladder reported at 13:25 opens L2 at 13:30, inside TZ2, and asked
at 13:25 it called TZ1's L2 after they had gone home, or nobody when TZ1 had
no holder for the tier. `BuildPlan` sets `RoutingContext.At` to the rung's
opening time for the SRE ladder only; the CRE ladder keeps the report instant,
its rungs being fixed by the shift the incident arrived in. **An SRE team's
incident reaches only its own team** (`tierPicks`): by day another team's
holder never answers, so an Apollo L1 on leave or off the rota leaves the L1
rung empty and the ladder goes on to Apollo's L2 (it used to borrow Artemis's
L1). The exception is the shared night crew, `sharedCrewZone` (TZ3, 21:00-06:00
IST, weekends included), whose holders answer either SaaS team. **When nobody
holds L1, L2 or L3, the L3 rung calls the team lead** (one of them), at the L3
slot; an incident with no SRE team of its own (a default group, a CRE P0 with
no SRE team) calls one lead of every team on its rota instead (both SaaS
teams). A missing tier with somebody on another one is just an empty rung. An
incident with no SRE team of its own still takes whoever holds the tier.
Picked in this order: on-leave holders only when nobody else in the team holds
the tier; then the zone whose L1 block is live -- weekdays
12:00-15:00 IST the TZ1 and TZ2 escalation windows are both live, and the SRE
team confirmed only one person is called; then `sre.teams.abts` order; then
email. The rota has no L4 tier, so L4 is the lead of the answering team -- the
incident's own, or for an incident with no SRE team of its own (a CRE P0) the
team of the first tier somebody holds, L1, then L2, then L3 -- and it calls
nobody when the leads were already called on the L3 rung. An assumption.

**"Default" group** (`sre.teams.defaultGroups`, opt-in): an incident whose
assignment group is listed (the alert flow's "Default") is an SRE incident
with no team of its own: it climbs the SRE ladder on `defaultRota`, each rung
reaching whoever holds that tier on the live window, as a team-less monitoring
alert does -- whatever its contact type. A group may not also be in
`teams.abts`.

**An incident's paging follows its card** (no configuration): when the
incident's assignment group has an `INCIDENT_CHAT_SPACES` space (after
`INCIDENT_CHAT_FANOUT`, through the shared `notifications.IncidentGroups` the
dispatcher's card also uses), every rung, the closing message and the
escalated-to-SME message are posted there as short replies in the
"Incident Reported" card's thread (`notifications.IncidentThreadKey`), whatever
`sre.chat`/`sre.teamChats` say (`Engine.incidentRooms`). Chat threads a reply
under a card only through the same webhook, which is why this is the incident
space and not the ladder's own. A customer case, or an incident whose group has
no incident space, keeps the rules below and the full card.

**Each team's own space** (`sre.teamChats`, opt-in): team key -> a `chat`
section. A listed team's rung cards go to its own space; an incident of an
unlisted team, or with none, uses `sre.chat`. `Engine.notifiersFor` picks by
the incident's team through `sre.teams.aliases`. Startup logs the teams that
have a space, and warns (never refuses: that would stop both ladders) about a
key that is not in `sre.teams.abts`, an alias target or `defaultGroups`
(`unknownSRETeamChats`; skipped when `abts` is empty). SaaS Apollo, SaaS
Artemis and IaaS each in their own space, through `NewEngine` and the webhook
variables: `team_chat_spaces_test.go` (SME teams too).

**An incident with no SRE team of its own** (`sre.teamlessChats`, opt-in):
a default group (a service mapped to no SRE team), a customer case at S0 whose account has no known SRE team, a
monitoring alert with no team. `teamlessChats: [apollo, artemis]` posts its
cards and closing message to every space named (`Engine.chatTeams`); each
entry must be a `teamChats` key (refused at load otherwise). Empty, such an
incident uses `sre.chat`, as before. An SRE team of its own without a space
stays in `sre.chat`; with `teams.abts` empty any named group counts as an SRE
team. The call (and log) notifiers are always the ladder's own: a team's
space contributes only its Chat notifier, so routing never decides whether a
rung rings. Two or more spaces share that ONE call notifier (the rung rings its
engineer once) and one `fanoutChat`: a failed card is retried to every space
at once, so a space that fails while another took the card counts as
delivered (logged), and only a card no space took is retried. With
`channel: both` the call alone decides whether a rung is retried; a card that
fails transiently after the call went out is retried on its own
(`LadderState.CardPending`), never re-dialling, for up to 15 minutes after the
rung was due (`cardRetryWindow`); a rejected card is logged and dropped. The SME handoff
message still goes by the group it left: a default group is never a SaaS SRE
team, so it is never handed to SME.

**Closing message** (`sre.unansweredChat`, opt-in): when every rung has been
called and nobody acknowledged, `postUnanswered` posts "Unanswered: <chain>
paging ended" with who each rung reached. For an incident whose group has an
`INCIDENT_CHAT_SPACES` space it replies under the "Incident Reported" card, once
per space the card went to (`Engine.incidentRooms`); otherwise it goes to the
team's own space, else `sre.chat` -- whatever `sre.channel` is, so a call-only
ladder still tells the room. Best effort (logged, never retried). An SME ladder has its own,
`sme.unansweredChat`: the SME team's own space (`sme.teamChats`), else
`sme.chat`.

**Escalated-to-SME message** (`sre.smeHandoffChat`, opt-in): when a SaaS SRE
incident's escalation starts an SME page, `postSMEHandoff` posts who escalated
it, SRE paging stopped, and whether the SMEs are being paged. When the group it
left has an `INCIDENT_CHAT_SPACES` space it replies under the incident card, one
message per space the card went to (after `INCIDENT_CHAT_FANOUT`); otherwise one
message to the SRE team space (through `sre.teamChats`, else `sre.chat`). Once
per SME page (the page's dedup), best effort.

**Stopped reply** (`cre.ackChat` / `sre.ackChat`, on unless set false):
when a ladder stops, `postStopped` replies in its thread, in the rooms its
rung cards went to (`Engine.cardRooms`, the same choice `place` makes, so an
incident's replies sit under the incident card): "Acknowledged" with who (a
case's assignee) and how, "Case closed", "Severity changed to S4", or --
when a severity or priority change replaces the chain -- "Severity changed to
X: paging restarts". It lists who was paged and how many calls were
cancelled. Posted only from the first stop (a retried stop finds `Cancelled`
set) and only once a rung has gone out with sending on, so a room never hears
about a chain it did not see; before any rung, a room the incident card
reached (`IncidentCards`, e.g. an SME ladder whose L1 was empty) counts as
having seen it. A hand-off to the SMEs posts nothing here; its
own message says it. An SRE incident that is answered (acknowledged, assigned
or commented on) posts no stopped reply in any room, under its incident card
included; only an assignment ends the ladder's own thread with "Incident
Acknowledged.". A priority change restarting its chain still replies. The SRE setting covers the SME ladders. Best effort.

**Stops on** (an SRE incident): `incident.assigned` (an engineer set as the
assignee, published by entity-service) or `incident.acknowledged` (leaving NEW,
whatever the new state -- confirmed 2026-10-07). A public comment
does **not** stop an SRE ladder -- it may be a third party triaging -- and an
assignee does not stop a CRE one (the engine's `Kind` decides; there is no
per-plan check). An elevation never restarts an SRE team's ladder: its clock
does not depend on priority. The voice message and card say "assign the
incident to yourself", and the rule is reported as `SRE_TIERS`.

**SaaS and IaaS SRE are separate chains.** SRE has three sub-teams, each with
its own L1 -> L2 -> L3: SaaS SRE (apollo, artemis; rota `SRE_SAAS`; zones
TZ1-TZ3), IaaS SRE (`iaas`, type `sre-iaas`, assignment group "SRE IaaS";
rota `SRE_IAAS`; Day/Night zones) and PaaS (none yet). The catalogue carries
`rotaCode` on teams and zones; the engine stamps the incident's rota on the
routing context (`RoutingContext.Rota`, from `TeamScheduleResolver.SRERota`):
its own SRE team's rota, or `sre.teams.defaultRota` (default `SRE_SAAS`) for an
incident with no SRE team (a case S0 whose account has none, a team-less monitoring alert). Only SRE
windows whose zone is on that rota are read, so a SaaS incident never reaches
an IaaS engineer or the other way round. A catalogue with no rota codes at all
(an entity-service from before rotas) reads every SRE window, as before. The
card's rung, the voice message and the work note name the chain ("SaaS SRE",
"IaaS SRE"); with no rota they read exactly as before.

### The Special Ops (SME) page (`sme.go`)

entity-service publishes `incident.special_ops_alert` on the operations topic
(`sre-events`) whenever an incident's assignment group changes **into** a
Special Ops group, however it changed -- the "Escalate to Special Ops Team"
button today -- and only when it has `SRE_EVENT_HUB_TOPIC` set. Here it arrives
through the dispatcher's sre-events consumer (`HandleShared`), which hands it
to the SRE engine (`Dispatcher.WithSpecialOpsPage` -> `Engine.HandleSpecialOpsAlert`);
the paging engines' own consumers ignore the type, even when
`INCIDENT_EVENT_HUB_TOPIC` is the same topic, so one alert pages once. The
engine is built after the consumers start, so `main.go` calls
`DeferSpecialOpsPage` first and an early alert waits for it. Off unless the
file's `sme.enabled`:

- **Gate**: the group the incident left (`previousAssignmentGroupName`, else
  its id, through `sre.teams.aliases`) must be a SaaS SRE team (`SaaSSRETeam`:
  its rota is `SRE_SAAS`; without rota codes, an SRE team not typed
  `sre-iaas`). IaaS, CRE and unknown groups are logged and ignored.
- The running SRE chain is stopped (`Escalated to SME`, the usual summary).
- The SME team is the payload's `smeTeam`, else `sme.teams[teamKey]`; neither
  is `NO_SME_TEAM` on the work note.
- **The SME ladder** (since 2026-10-09; it was one call before): L1 of the
  SME team's current Day/Night window at once, L2 after `sme.timing.interval`,
  L3 after two (five minutes each by default; `sme.timing` has the shape of
  `sre.timing`, `includeL4` ignored). Each rung asks for its tier at the moment
  it opens (`resolveSME`): the holder of that tier on an SME-family window of
  the team, longest since last called, then email; someone rostered there with
  no tier counts as L1. It runs on the SRE engine's ticker under its own key,
  `smeLadderKey` (`<incidentId>:sme:<team>`), so several SME teams can climb on
  one incident; its work notes and summary still go to the incident. Calls go
  over `sme.channel` (log/chat/call/both, `sme.chat`, `sme.safety.allowedNumbers`)
  -- `Engine.place` picks the SME notifiers for an SME plan -- and the card
  names the rung ("Special Ops L2 on duty").
- **Each team's own Chat space** (`sme.teamChats`, opt-in): SME team key ->
  a `chat` section (`webhookUrlEnv`, `audience`). Only the SME team an
  incident is escalated to is notified. With `audience` alone the space is that
  audience's `GOOGLE_CHAT_SPACES` entry, so the nine teams need no variable of
  their own (the committed example does this; `team_chat_spaces_test.go`
  uncomments it and checks each team gets its own space). Unset, every team's
  cards go to `sme.chat`, as before. Set, a listed team's cards go to its own space and
  a team not listed uses `sme.chat`, never no card (a room saved on the Alert
  Settings tab counts as listed). `Engine.smeNotifiersFor` picks by `Routing.SMETeam`.
- **The "Incident Escalated" card is the escalation's, not L1's** (since
  2026-10-23): `postSMEIncidentCard` posts it to the SME team's spaces when the
  alert is handled, with chat in `sme.channel` and sending on, whoever is on
  call. Nobody rostered on any tier: the card still goes out ("Nobody
  rostered") and no ladder starts. L1 empty: the card goes out at once rather
  than with L2, and names the first rostered tier and when it is called
  ("Nobody rostered before L2", then the L2 and the time). The rooms it reached are saved on the ladder (`IncidentCards`)
  before any rung is scheduled, so the first rung posts only its reply; a room
  the card missed gets it from the first rung, as before. At the start a work note says who
  L1 is, or why nobody can be paged (`NO_RECIPIENTS`, `NO_NUMBER`,
  `NUMBER_NOT_ALLOWED`, `NO_CHANNEL`); a rung with nobody is logged ("SME rung
  cannot be called") and skipped; the usual execution summary is written when
  the ladder finishes or is stopped.
- **Dedup**: a SETNX key per (incident, SME team), 24 h: the same team alerted
  again while open is ignored, another team gets its own ladder. A page that
  reaches nobody is released.
- **Answered by an assignment, compared by time**: `incident.assigned`
  (incident topic, SRE engine) carries `assignedOn` (entity-service stamps it;
  the handling time stands in when absent). It closes the pages raised at or
  before it (`changedOn`) and stops their ladders ("Assignee set"), keeps any
  raised after it, and records the time (`Store.CloseSMEPages`). An alert raised at or before that time pages nobody,
  so it does not matter which topic is read first; the alert reads the time
  again after opening its page, so the two cannot cross. A later escalation
  pages again. `assignedOn` is a new field and this service decodes strictly:
  deploy it before the entity-service that sends it.
- **Needs an assignee**: entity-service refuses a handoff on an unassigned
  incident (409 `incident_handoff_needs_assignee`) and the CSM portal disables
  the button with the reason: the assignee answers for the page.
- **Try it locally**: `scripts/csm-compose/sre-e2e.sh create`, then
  `sre-e2e.sh sme -s choreo-runtime -k choreo-runtime-team` (rosters L1-L3 on
  the live SME window, publishes the alert on `sre-events`, follows the ladder;
  mount a copy of the config with a shorter `sme.timing.interval` through
  `ESCALATION_CONFIG_FILE` to watch it climb in minutes).
- **Known edge**: the escalation and `incident.created` come on different
  topics. If the alert is handled first (a restart or backlog), the SRE chain
  starts after the escalation and runs until an assignment stops it.
