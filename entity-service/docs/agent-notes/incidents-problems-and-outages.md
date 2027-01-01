# Incidents, problems and outages

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Cases and incidents are different entities

A **case** is `POST /cases`, `domain.CaseView`, the `case.*` events. An
**incident** is `POST /incidents`, `domain.IncidentView`, the `incident.*`
events. Separate endpoints, separate domain types, separate handlers and
separate service files (`sn_case_service.go` against `sn_incident_service.go`).
A "comment added" on one is not a "comment added" on the other, which is why
both `case.comment_added` and `incident.comment_added` exist and carry
different payloads. Don't collapse the vocabulary: the two event families
cannot be merged without two different payloads sharing one name.

**"SRE incident" is not a third thing.** `integrations/sre-alert-ingestion-service`
turns a vendor alert (Azure, Grafana, Site24x7, OpenSearch) into a platform
incident by calling the same `POST /incidents` through csm-integration-service
(and, in v2, this service's own alert processor calls the same incident service
in-process; see "SRE alert pipeline (v2)"), so an alert-born incident is exactly the entity the `incident.*` events
describe. csm-notification-service's call-escalation ladder escalates it like
any other.

**`IncidentView` carries the incident's linked project (`project.id`/`name`/`key`/`subscriptionType`),
sourced via `work_item.project_id`** — the same column every other `work_item` type already carries,
incident included (`incident.id = work_item.id`), but one the `incident` table and `IncidentView`
never surfaced on their own before. `subscriptionType` is the project's `project_type.name`
(`project.project_type_id`) run through the same `projectTypeNameToSubscriptionType` mapping
`ProjectView.SubscriptionType` already uses — not re-derived, the one function reused. Nil/zero
when the incident has no project linked (a valid, pre-existing state, the same as
`CaseView.ProjectDetails`); `name` is `null` (a `*string`) for a linked project with no name,
since `project.name` is nullable, unlike `project.key`; `subscriptionType` is likewise `null` (a `*SubscriptionType`) when the project has no project type, and an unrecognized type name passes through as its derived string (the schema is a plain string, not a closed enum). Only `GetIncidentByID` (the detail read) populates it today;
`SearchIncidents`/`SearchIncidentView` do not carry it yet. Added so a consumer can match an
incident to its project's `key`/`subscriptionType` without a second lookup — see
`apps/csm-portal/backend`'s own `CLAUDE.md` for the consumer.

## An open outage only exists under an open incident

Enforced where the rows are written, so the portal, bulk edit and the API all meet it (requirements CHG-229, CUS-611 to CUS-613).

- **Ending the incident** (`updateIncidentLifecycleTx`, state to RESOLVED / CLOSED / CANCELED from another state): every open outage (`outage.work_item_id` = the incident, `end_on IS NULL`) must be named in the request's `closeOutages`, or the update is a 409 "Close outage <n> before resolving this incident." and nothing is saved. Named ones are closed in the same transaction (end time given, else now; duration set like an outage's own update, so the outage notice and outbox triggers fire as for a close from the outage page). An id that is not an outage of the incident is a 400; one already closed is skipped. A move to another state never checks, and `closeOutages` with one is a 400. A re-send of the state the incident is already in is not checked, but a `closeOutages` list sent with it is acted on. A listed outage with no end is closed at now, held to the same "not before its start" rule as a given end (an open outage can start in the future).
- **Outage writes** (`insertOutage`, `guardOpenUnderEndedIncident`): create under a Resolved/Closed/Canceled incident needs an end (400); reopening a closed outage (end set to null), or moving an open outage to such an incident, is a 409 worded per state. An outage already open under an ended incident (data from before the rule) stays editable and can be closed.
- **Lock order is the contract.** Both sides take the incident row first (`FOR UPDATE` in the incident update, `FOR SHARE` in `lockIncidentState`) and the outage rows after, so a resolve racing an outage create or reopen serializes instead of leaving one open (and never deadlocks). A new writer that opens an outage or changes an incident's state must keep that order.

## Problem service: the problem's own, else its incident's

`problem.service_id` is set on only a small share of problems (the incident-report flow, and since the portal create copies it, new ones from an incident), but most problems have a primary incident that has a service. So the `serviceId` search filter and the `service` on a search row read `COALESCE(problem.service_id, primary incident.service_id)` (the `psv` join in `problemFromJoins`) rather than the column alone, which would match almost nothing; nothing is backfilled. A new reader that lists or counts problems per service must use the same expression.

## Incident assignment group on create

`POST /incidents` decides the incident's group once, before anything is written, in
`resolveAssignmentGroup` (`internal/service/incident_assignment_group.go`), the same for
every caller:

1. `assignmentGroupId` sent: used when it is in the **support-group set**, else 400
   `assignmentGroupId must be an active group incidents can be assigned to` with `errorCode`
   `incident_assignment_group_not_allowed`, which the CSM portal BFF passes through
   (non-UUID: 400 without a code; blank: not sent).
2. Not sent: the service's support group (`service.support_group_id`).
3. The service has none (or does not exist): the support group of `INCIDENT_DEFAULT_SERVICE_ID`, slog WARN.
4. No default group (unset, missing, groupless): unassigned, slog ERROR. Not a request failure.
5. A lookup failure returns its error; nothing is created.

The **support-group set** is `supportGroupSetSQL` (`support_group_repo.go`): active `"group"` rows
(`is_active` NULL counts as active) that are the support group of at least one service. The
**incident-assignable set** is that plus active `"group"` rows whose id is in
`INCIDENT_EXTRA_ASSIGNMENT_GROUP_IDS` (`incidentAssignableGroupSQL`, same file; groups that own no
service, matched by id never by name). The create check (`IncidentRepository.IsSupportGroup`) and
`POST /groups/search` with `filters.supportGroupsOnly` (`GroupRepository.SearchSupportGroups`, which
reads `"group"`, not the `team` registry) share the incident-assignable set, so the picker never
offers a group the create refuses. `filters.incidentExtraGroupsOnly` (`SearchIncidentExtraGroups`,
`incidentExtraGroupSQL`) narrows the search to the active allowlisted groups alone (empty allowlist:
empty result; wins over `supportGroupsOnly`; the set may include a group that is also a service's
support group, so it can overlap `supportGroupsOnly`). The case-alert route options (`case_alert_settings_repo.go`) keep
reading plain `supportGroupSetSQL` and never gain the extra groups. The allowlist reaches the
repositories through `NewIncidentRepository` / `NewGroupRepository` (variadic ids). A work note records the choice ("Assignment group set from service X's
support group" / "Assignment group chosen by <actor>" / "Service X has no support group; assigned
to the default team (G)"), after the caller's own `workNotes`.
`GET /incidents/create-defaults` (internal only) reports the default service and its group.

## ABT case alert spaces (migration 0390)

`service.ABTAlertRuleService` (`abt_alert_rule_service.go`, repo `abt_alert_rule_repo.go`). Behavior and routes: `docs/specs/team-schedule.md`, "ABT case alert spaces".

- **Permissions** (`whoIsAsking`): CRE's alert-settings right (admin roles, then `pagingAuthority.managesCREAlerts`, shared with `caseAlertSettingsService`), the Team lead (role `lead`) of any CRE ABT, the America lead and the Americas team's Team leads (`AmericasTeamKeys`, keys compared ignoring case). All but the ABT Team leads manage every space; an ABT's Team lead who is none of the others manages only the spaces of the ABTs they lead (PR review: a lead could otherwise repoint another ABT's space to a Chat space they control): `abtTeams` lists only their ABTs, `canManageEveryAbt` is false, other spaces have `canEdit` false, and create, change (checked in the merge callback on the row under `FOR UPDATE`, before and after the merge), delete (`DeleteRule` with an `ABTAlertRuleCheck`, which locks and checks the row in the delete's transaction, so a refusal stays a 403 and a missing space a 404) and test of any other space are a 403. `americas_team_lead` counts only on an Americas team: Case Paging can give it on any CRE team, so `leadsABTOrAmericas` does not use `authorityOf`'s `leadOf` (which treats it as a lead of whatever team holds it). Anyone else internal gets 200 from `List` with empty `rules`/`abtTeams` and `canView: false` (as Case Alerts does), and 403 from create, edit, delete and test. `canEdit`/`canManageEveryAbt` say what the caller may do, so the CRE tab shows other ABTs' spaces "View only" and offers a lead only their ABTs.
- **`team_key` NULL is every ABT, unless `no_abt` (0393).** `Runtime` expands every ABT to each `cre-abt` team's name at read time, so csm-notification-service matches by team name. A `no_abt` space (CHECK: no team) is sent with `teams: []` and `noAbt: true` for cases with no ABT; every-ABT spaces do not get those. `noAbt` and `teamKey` are one scope: `checkABTScope` refuses `noAbt` true with a non-empty key, PATCH refuses `noAbt` false alone, and a move to or from no ABT is merged under the row lock like a team change. A space whose key is not a current CRE ABT is left out of `Runtime` (one warning with the ids) but stays in `List`. `Runtime` reads spaces, URLs and ABTs in one `RuntimeSnapshot` (Repeatable Read, read-only).
- **Test card.** `Webhook` returns the URL with the space's `webhook_set_at`; `RecordTest` saves the result only `WHERE webhook_set_at` and `last_test_at` (the test's own claim) still match (checked on the row it updates, so a change holding the lock is seen), else `SendTestCard` answers 409 and the claim's `last_test_at` keeps the cooldown. Otherwise a URL saved mid-test was shown as tested, and a test outliving the cooldown overwrote a newer one's result.
- **Writes.** `CreateRule`/`UpdateRule` return the space read inside their transaction, so a failed read after commit never makes a client retry a create. `UpdateRule` locks the row (`FOR UPDATE`, then a fresh read) and merges the request into it there, so a PATCH of one field keeps a concurrent change to another. A PATCH with `expectedUpdatedOn` is compared to that locked row's `updated_on` (`errABTSpaceChanged`, 409, nothing written). The change callback also gets the CRE ABTs read after that lock, so a changed team is checked against the list as it is then (an unchanged key is exempt). `CreateRule`, and `UpdateRule` for a changed key, then `lockABTTeam`: `FOR SHARE` on the team row, still `cre-abt`, held to commit, so a sync reclassifying it in between gives `ErrABTTeamNotABT` (400). A team key that trims to empty is refused; only `""` is every ABT. `fitABTWebhookHint` cuts a long space id so the hint fits `webhook_hint` (64): `parseChatWebhook` accepts space ids up to 64 characters. The test card reads the space and its URL together (`Webhook`, one read-only snapshot), so its ABT name and destination are one revision. `ClaimTest` claims only while `webhook_set_at` is still that read's (else `ABTTestWebhookChanged`: 409, nothing sent, no cooldown) and clears `last_test_status`; `RecordTest` re-checks `webhook_set_at` and `last_test_at`.
- **Options.** One `abt_alert_rule_option` row per ticked alert. Its CHECKs mirror `normalizeOption` (severities on `case_*` only; one to three SLA levels on `*_sla` only, multiples of 5 from 10 to 100, 0391). `domain.ABTAlertKinds` is the one list of kinds and their order. `replaceABTAlertOptions` leaves unchanged rows alone so the audit log records only real changes.
- **Audit.** The field-level log (0295) reads `app.audit_actor`, so `inTx` sets it as well as `app.actor`; `nameTheActor` alone would log the database role. `abt_alert_rule_webhook` is `exclude_from_audit`ed, since the new-table event trigger warns about a table neither registered nor excluded. 0395's `abt_alert_test_cooldown` (the test card's last time per webhook URL, by its SHA-256, never the URL; `ClaimTest` claims the space and the URL in one transaction and rolls both back when the URL had a test within two minutes) is excluded too: it holds no setting. 0390 registers or excludes each table only while it has no `audit_config` row, and 0392 only while `webhook_url` is not yet stored as excluded (an enabled row keeps its state, keys and masked columns and only gains the exclusion), so a re-run never undoes an admin's audit setting. 0394 adds a `BEFORE INSERT OR UPDATE` trigger on `audit_config` for this table's row only: `webhook_url` as key or masked, or an enabled row without it excluded, is refused; a disabled row gets it added. It refuses rather than adds on turn-on because `register_audit` builds the table trigger from its arguments, not the row. Its refusals carry `CONSTRAINT = 'abt_alert_rule_webhook_audit_guard'`: `auditChangeError` maps that (`repository.IsABTWebhookAuditGuard`) to a 409, and `planChange` refuses such a request for this table before it is filed (`checkABTWebhookAudit`). The audit admin screen lists an excluded table as stopped and its "turn on" request reuses the stored columns, so 0392 stores `webhook_url` as excluded (`register_audit` then `exclude_from_audit`) before anyone can turn it on.
- **Event fields.** `case.status_changed` gains `team`/`severity` (via `eventSeverity`)/`caseType`/`product`/`projectName`, `case.severity_changed` gains `projectName`/`caseType`, `case.escalated` gains `team`/`projectName`/`wso2CaseId`/`productName`/`caseType`. csm-notification-service decodes strictly, so payloads go through `.ABTGated()`: the fields are off unless `CASE_EVENTS_ABT_FIELDS_ENABLED=true` (the package default is off too; tests that need them call `withABTFields`) (`events.SetABTFields`, `cmd/api/main.go`), so any deploy order is safe. Rolling csm-notification-service back is not just turning this off: events already queued keep the fields, so the new build must drain the main topic and DLQ first (`docs/specs/abt-case-alerts.md`, "Rollback of csm-notification-service"). Add any new ABT field to `ABTGated` too. `abtTeam`/`noAbt` (on those three and `case.created`) come from `caseABTTeam`: the view's CRE team, else `AccountCRETeam` (Postgres, via the project); `noAbt` only when that lookup is conclusive and finds no ABT (no CRE team, or one whose `team` row's type is not `cre-abt`: `AccountCRETeam` classifies the case view's team by name, else the account's by `cre_team_id`; `GetClockState` the same), so a failure never routes an ABT's case to no-ABT spaces. The lookup has its own `abtTeamLookupTimeout` (2 s) on the caller's parent context (`context.WithoutCancel` for `case.escalated`, whose publish already uses it), run outside the publish timeout and only after the early returns (no project, no recipients), so a slow Postgres never costs the event or its email and an unsent event costs no lookup. `team` keeps the view's value. No lookup runs while the fields are off. `GET /sla-status/clock-state` returns the same pair (`clockStateABT`).

## Incident, Problem, IncidentTask, and Conversation (migrations 000057-000060, 000066)

A large schema addition (10 migrations: `conversation`, `incident`, `problem`,
`change_task`, `communication_plan`, `communication_task_definition`,
`incident_alert`, `incident_alert_task`, `incident_task`, plus incident/
problem subcategory lookup tables) landed on `dev-app-csm-portal` in one
batch. None of these 11 tables exist on the staging database this was
developed against yet (checked directly) -- same recurring gap as several
other recently-merged migrations. `change_task`/`communication_plan`/
`communication_task_definition`/`incident_alert`/`incident_alert_task` have
**no endpoint** and are left unimplemented.
`incident_repo.go`/`problem_repo.go`/`incident_task_repo.go`/`conversation_repo.go`
(+ matching `*_service.go`) back `Incident`/`Problem`/`IncidentTask`/`Conversation`.

**`IncidentView`/`SearchIncidentView`/`ProblemDetail`/`SearchProblemView`/
`IncidentTaskDetail` render State/Priority/Category/Subcategory/ContactType/
ResolutionCode as plain, unvalidated strings** (per those fields' own doc
comments) -- so reads need no enum reconciliation against
`domain.IncidentState`/`IncidentPriority`/etc at all; the real Postgres enum
text is simply passed through as-is. Only the **search filter path** uses
the strict domain enums (`SearchIncidentsFilters.Priorities`, the generic
`Filters` array's `"state"` on both Incident and Problem), and reading the
migration SQL side by side with `domain.go`'s Go constants (a static,
line-by-line comparison, not something that needed live data) turned up
three real, easy-to-miss mismatches:

- `incident_state_enum`'s cancelled label is `'CANCELED'` (one L), not
  `domain.IncidentStateCancelled`'s `"CANCELLED"` (two Ls).
- `incident_priority_enum` has no `'PLANNING'` label at all (only
  `CRITICAL`/`HIGH`/`MODERATE`/`LOW`) -- `domain.IncidentPriorityPlanning`
  is rejected with a `ValidationError` rather than
  silently dropped or bound into an invalid enum cast.
- `conversation_state_enum`'s closed label is `'CLOSE'` (no D), not
  `domain.ConversationStateClosed`'s `"CLOSED"`.

`incidentStateToEnum`/`incidentPriorityToEnum` (`incident_service.go`) and
`conversationStateToEnum`/`conversationStateFromEnum` (`conversation_repo.go`)
hold these mappings, used consistently on every read/write/filter path so
none of them can drift from the others -- each has a unit test locking in
the exact mismatch. `domain.ProblemState`'s values match `problem_state_enum`
by identity (a rarer case in this codebase where no mapping was needed at
all).

**`ParseIncidentFieldFilters`/`ParseProblemFieldFilters`/
`ParseIncidentTaskFieldFilters` are NOT reused for the "state" filter.** All three
translate a caller's `domain.IncidentState`/`ProblemState` value into ServiceNow's raw
numeric state keys (`parsedIncidentFilters.StateKeys` and siblings), which mean nothing
for Postgres's enum columns. Each `*_service.go` has its own
`parse*FieldFiltersPostgres` that reuses those files' field/op allow-lists,
`requireFilterValues`/`badFilterCombo` helpers and the date/bool parsers, but maps `"state"`
through the Postgres enum functions above. `incident_task` has no unambiguous state key
list, so its `"state"` filter takes the `incident_task_state_enum` label strings
(case-insensitive) directly.

**Incident `productName` is applied, by the incident's service name.** An incident has no product of its own, so the filter matches `inc.service_id` against the `service` rows whose name (trimmed, case-insensitive) is one of the values, as a union; an incident with no service never matches. It was once accepted and ignored, which made the Product filter on the incidents list return every incident. Incident `assignmentGroupId` is applied too (`wi.assignment_group_id`).

**The incident search result carries `service`** (`SearchIncidentView.Service`, from `LEFT JOIN service ssv ON ssv.id = inc.service_id` in `incidentSearchGroupJoin`, selected last in `incidentSelectColumns`). It was only on the detail view, so the CSM list had no Service column and nothing to export. An incident with no service reads `null`; the count query does not join `service`, so it is unaffected.

**Filters with no backing column are accepted, validated, and silently not
applied** (never rejected outright) -- matching `changeRequestWhereClause`'s
own established precedent for the identical class of gap (e.g.
`change_request`'s own `assignmentGroupId`): `assignmentGroupId` on
Problem/IncidentTask and `configurationItemId`. **`incidentStateKeys` is not one of them**: it is
ServiceNow's legacy `incident_state` field, which this schema has no column
for, but ignoring it is not harmless -- a request for the New and In Progress
incidents of a service then answers with every incident the service ever had
(a dashboard tile read 21,628 instead of 22 that way). The keys are mapped onto
`state` (`incidentStatesFromSNKeys`: 1 New, 2 In Progress, 3 On Hold, 6
Resolved, 7 Closed, 8 Canceled), ANDed with any `state` filter, and a key with
no state, or a `state` filter that shares none with the keys, is a 400 rather
than an empty list (which would read as "no filter"). Do not add another
accepted-but-ignored filter without asking whether a caller could be misled by
the wider answer. `madeSla` reads `incident.is_sla_met`, which the sync fills
with `true` for nearly every incident (no row is `false`, a few are NULL), so it
cannot find a breach; use `slaViolated` (below) for that.
`businessServiceId` on Incident IS applied,
mapped to `incident.service_id` -- "business service" is ServiceNow's own
name for what this schema calls `service`, the same identification
`service_offering_repo.go` already makes. `assignedUserId` on
Problem/Incident IS applied too, mapped to `work_item.assigned_to_id`, a
real, direct column. `madeSla`/`slaViolated` on Incident map to
`incident.is_sla_met` and an `EXISTS`/`NOT EXISTS` check against `sla.has_breached`
(migration 0048) respectively.

**`SearchIncidentActivities` reuses `scanCaseActivity`'s exact query shape**
(`case_repo.go`) -- an activity feed entry (comment or field change) is not
inherently case-specific, and `comment`/`work_item_activity` are both keyed
by the generic `work_item_id`. Unlike `SearchCaseActivities`, there is no
`case_attachment`-equivalent table for incidents, so this feed can never
have an `"attachment"` kind entry.

**`UpdateConversation` and `CreateConversation` are both implemented.**
`CreateConversation` takes its number from `next_work_item_number('CONVERSATION')`
(migration 0180; originally `next_portal_work_item_number()`, migration 0140), starts the conversation `ACTIVE`, and stores the first
message the way csm-sync-service lands ServiceNow's `u_initial_message`:
`work_item.subject` (first 100 runes) and `work_item.description` (in full).
`InitialMessage` on reads is that description, falling back to the earliest
comment. Migration 0190 replaced
0146's internal-only INSERT policy on `conversation` with `conversation_write`
(internal or project member, same as `case_write`); the work_item and
conversation rows are inserted as two statements in one transaction because
that policy's work_item lookup cannot see a sibling CTE's insert. Without
this, every Novera chat on Postgres failed at create and nothing was
persisted.

**`SearchConversations` picks the page first, and its COUNT carries no display joins.**
`conversationSearchQueries` (`conversation_repo.go`) counts over `work_item`/`conversation`
only (every filter reads just those two), and selects the page's `wi.id`s in an inner query
(WHERE, the caller's sort with the `wi.id` tie-break, LIMIT/OFFSET) before joining the
project, linked case and creator onto those rows, as `SearchCases` does. The creator is a
`LEFT JOIN LATERAL ... ORDER BY id LIMIT 1` on `LOWER(email)`, not a plain join: `"user".email`
is not unique (111 duplicated addresses on staging), so the plain join fanned a conversation out
into one row per user while the COUNT disagreed, and for some free-text terms the planner chose a
nested loop that rescanned `"user"` once per matching conversation (hundreds of milliseconds of
database time per query, two queries per request). Do not put the display joins back into the
COUNT or the inner page query. `conversation_repo_search_integration_test.go` replays the
previous SQL as an oracle against a real RLS-forced database (internal caller, project member and
stranger, every filter, both sorts, page by page) and `TestConversationSearchQueries` pins the shape.

**`CreateProblem`/`CreateIncident`** take their numbers from `next_work_item_number('PROBLEM')` /
`next_work_item_number('INCIDENT')` (migration 0180; originally
`next_portal_work_item_number()`, migration 0140 -- see "CreateCase and case numbers" above):
`ProblemRepository.CreateProblem`/`IncidentRepository.CreateIncident`, called from
`problemService`/`incidentService`. Neither needs `wso2_id`: both are excluded from
`work_item_wso2_id_required_by_type`. `problem.state` has no column default
of its own (unlike `incident.state`, which defaults to `'NEW'`), so
`CreateProblem` hardcodes it to `'NEW'::problem_state_enum`
explicitly. `CreateConversation` is described above.

**`HandOffIncidentToSpecialist`**
`incident_handoff_service.go` ports `IncidentHandoffUtils.handOff` (the
"Escalate to Special Ops" UI action): eligibility as 409s, and one
transaction that moves `work_item.assignment_group_id`, clears the assignee,
opens a TASK-numbered `[Runbook Task]` (in the same Special Ops group --
WSO2 SRE Team no longer exists) and writes the reason JSON as a work note.
Routing is configuration, not code or tables: `SPECIALIST_HANDOFF_CONFIG`
(one line of JSON, `specialist_handoff_config.go`, validated at startup --
a bad value refuses to start) lists products, each with its service ids,
its Special Ops teams (`key` = the handoff's `escalationTeam`, `label`,
`groupId`) and an optional GitHub repo. A team with no `groupId` is the
Team Schedule team keyed `key` (`{"key":"u2"}`): at startup
`ResolveTeamGroups` (`specialist_handoff_group_repo.go`) takes the team's id
as its group id and its name as an empty `label`, `smeTeam` defaults to the
key, and a `"group"` row with that id and name is added when missing --
`work_item.assignment_group_id` references `"group"`, so the incident needs
one. ServiceNow-synced teams already share their group's id; an existing
row is never touched. A key no team holds is logged and the team refuses
handoffs (409) until the team exists and the service restarts. NewRouter
resolves its copy of the config at startup; the alert drainer's copy (main.go)
resolves on demand instead (`WithSpecialOpsAlertTeamGroups`): a group change
matching no team while a team-only team is unresolved resolves them first,
and a failed lookup is returned so the change is retried -- a handoff the
router took always raises its alert. A product with several teams
(Choreo) requires `escalationTeam`; one with a single team (Asgardeo) takes
it and records no team, as SN does. `GET /specialist-handoff-teams?serviceId=`
feeds the dialog, and `IncidentView.CanHandOffToSpecialist` (SN's
`canEscalateToSpecialOps`; false when the incident is already with any of
its product's groups) is computed in the service from the config.
The GitHub issue and the "Escalated to Special Ops team." note follow,
best effort. Each product's repo picks a token by `github.credential`
(default: its owner) from the secret `SPECIALIST_HANDOFF_GITHUB_TOKENS`
(`{"<credential>":"<token>"}`, falling back to `GITHUB_TOKEN`), one client
per credential (`WithHandoffIssueCreators`), independent of the
change-request GitHub sync. No token: the handoff still succeeds and reports
`githubIssueError`. No webhook -- SN never reads anything back from the
issue. `IncidentView.SpecialistHandoff` is derived at
read time from those notes and the task, as SN's `getHandoffSummary` does.

**`incident.special_ops_alert`** (on `SRE_EVENT_HUB_TOPIC`, for csm-notification-service's port of
ServiceNow's "Incident Special Ops Escalation Notification Flow"): published whenever an incident's
assignment group **changes to** a Special Ops group -- every team's `groupId` in
`SPECIALIST_HANDOFF_CONFIG` -- however it changed, as ServiceNow's flow triggers. Migration 0207's
`work_item` trigger records an incident's group change as an `'incident'` `event_outbox` row
(`changes.assignment_group_id`, `snapshot.updated_by/updated_on`); the incident report drainer,
which already claims those rows, publishes the alert (`WithSpecialOpsAlerts`, main.go) and
acknowledges any other group as a no-op. A failed publish is retried and parked like the report
flows. Payload: `events.IncidentSpecialOpsAlertPayload` (incident, service, product/team, both
groups, who and when), keyed by the incident id. `smeTeam` is the matched team's `smeTeam` from
`SPECIALIST_HANDOFF_CONFIG` (the Team Schedule key of the SME rota Case Paging pages), omitted when
the team names none. The team is found by the group the incident moved into; when two teams share
that group, the alert takes the one the handoff's reason note names (`escalationTeam`, written in
the same transaction as the move, read back by `SpecialOpsAlertSource.HandoffNote`), so the SME rota
of the team picked in the dialog is paged; with no note naming one of them, the first (logged).
A handoff needs an assignee: an unassigned incident is a 409 `incident_handoff_needs_assignee`
(the assignee answers for the page to the SME on duty). `incident.assigned` carries `assignedOn`,
which the SME page compares alerts against. Off without the topic; unknown to the consumer
until it adds the type (`HandleShared` skips unknown types on sre-events).

**`UpdateProblem` is not implemented here**: `UpdateProblem.Transition` has no fixed, confirmed
transition rule set to reimplement (see that field's own doc comment --
deliberately not a closed enum for exactly this reason).
**`UpdateIncident` is** (`incidentService.UpdateIncident`): the
state transition, work notes / comments, and the record's own fields, written in one transaction
(`IncidentRepository.UpdateIncidentLifecycle`). A change to
impact or urgency recomputes priority with ServiceNow's lookup; a new category that does not hold
the current subcategory clears it; `watchList` replaces `work_item_watcher`. A field sent as
`null` is ignored; only `parentIncidentId` and `environment` can be cleared (`UpdateIncidentRequest.UnmarshalJSON`
keeps their explicit `null` apart from an omitted field).

`IncidentView.WatchList` is read from `work_item_watcher` (`incidentWatchers`), the
table `UpdateIncidentLifecycle`'s `watchList` replaces. The CSM list's bulk edit adds
people to, or removes them from, the list it reads, so an empty read would replace
the stored watchers instead. `TestIncidentUpdateIntegration_DetailReadsWatchList`
holds the round trip. `LinkedServiceRequests` is still always an empty slice
(never populated) -- `work_item.parent_id` reverse lookups could back it,
matching the pattern `ProblemRepository.GetProblem`'s `LinkedIncidents` already uses
for `incident.problem_id`'s own reverse lookup -- left as a known, flagged gap.

**`SearchIncidentActivities`/`SearchCaseActivities` verify the id is
actually an incident/case-like work item before reading its activity
feed** (`EXISTS (SELECT 1 FROM incident WHERE id = $1)` and the
`caseLikeWorkItemTypes`-filtered equivalent respectively) -- found as a
real IDOR during review: `comment`/`case_attachment`/`work_item_activity`
are all keyed by the generic `work_item_id` with no type filter of their
own, so without this check a caller could pass any other work item's UUID
(a change request, a different case, ...) through either endpoint and read
that record's comments/attachments/field changes instead of a 404.
`SearchCaseActivities`'s copy of this gap pre-dated this change (inherited
from the original comment/attachment UNION ALL implementation) and was
fixed alongside the new incident one rather than left for later, since it's
the identical bug.

## Work state and resolution code on non-case types (migration 0184)

PR #2289 made `UpdateCase` write the right extension table for each case-like
type, and rejected `severity`/`workState`/`resolutionCode` for every type but
`case`. In practice in-progress service requests, engagements and security
report analyses carry a work state (Ongoing / Paused), and closed ones carry a
resolution code. Announcements carry neither. Severity is effectively case-only;
service requests use a different priority scale, which this does not model.

With `workState` rejected, the portal's Start progress left a service request
in Work in Progress with an empty work state, shown as "Paused", and public
replies stayed locked, since both the BFF and the webapp require `ongoing`.

- **Migration 0184** adds `work_state case_work_state_enum` and
  `resolution_code case_resolution_code_enum` (the "case" enum types) to
  `service_request`, `engagement` and `security_report_analysis`. Applied by
  hand like 0179-0181; the sync service does not create or fill them yet.
- **`validateUpdateCaseFieldsForType`**: `severity` stays case-only;
  `workState`/`resolutionCode` are rejected only for announcements.
- **Update queries** for the three types write both columns (`$5`/`$6`) and
  return `work_state`. `caseLikeExtensionUpdate` builds the statement and
  arguments for every non-case type, shared by `UpdateCase` and the
  one-Ongoing path.
- **One Ongoing per engineer** now spans case, service request, engagement and
  security report analysis (`workStateWorkItemTypes`), matching the webapp's
  own conflict lookup, which searches every case-like type.
- **Reads** (`GetCaseByID`, `SearchCases`, the `workState` filter and
  aggregate) use `caseLikeWorkStateColumn`/`caseLikeResolutionCodeColumn`.

## Incident report flows (migration 0181)

Ports two ServiceNow flows, both "Incident Updated where State changes to X", one step each:

| SN flow | Trigger | Postgres effect |
|---|---|---|
| Create Incident Report Task | state → `IN_PROGRESS` | inserts `work_item` (type `INCIDENT_TASK`, number from `next_portal_work_item_number()`) + `incident_task`: subject `[Incident Report] Create the incident report for <number>`, service / assignment group / assignee copied from the incident, priority `CRITICAL`, type `INCIDENT_REPORT`, state `OPEN` |
| Incident Report Generator | state → `RESOLVED` | overwrites `incident.incident_report` with SN's HTML template: number, priority label, created time (UTC) filled; Timeline … Next Steps left as `-` |

It writes Postgres only (the drainer has no user token and calls nothing external).

**Mechanism.** 0181 attaches 0051's `trg_event_outbox` to `incident` (AFTER UPDATE only — like
SN, an incident *inserted* already In Progress creates no task). `IncidentReportDrainer`
(`internal/service/incident_report_service.go`) reads `entity_type = 'incident'` rows.

**Unlike the CR / cloud-status drainers, nothing is marked done at claim time.** Each row is
locked (`FOR UPDATE SKIP LOCKED`), applied, and marked published in ONE transaction; a crash or
failed write rolls all of it back and the row is retried. 0181 adds `attempts`, `last_error`,
`last_attempt_on` to `event_outbox` for this: backoff 30s doubling to a 1h cap, parked after
`IncidentReportMaxAttempts` (10, ≈3h). Re-drive a parked row with
`UPDATE event_outbox SET published_on = NULL, attempts = 0 WHERE id = …`.

The generator's own write is an incident UPDATE too, so it lands in the outbox — with only
`incident_report` in its diff, which the drainer acknowledges as a no-op. Do not "fix" that by
filtering in the trigger.

**No on/off switch.** The drainer starts whenever there is a database
pool (`INCIDENT_REPORT_POLL_INTERVAL`, default 5s, is the only setting), because a drainer that is off lets the trigger's rows pile up and replays
them as stale tasks when it comes on. Always running means there is never such a backlog, so there
is no start cutoff and no age limit: a change is applied however late, and an outage only delays.

Tests: `incident_report_service_test.go` (unit), `incident_report_integration_test.go`
(`INCIDENT_REPORT_TEST_DSN`, real DB with all migrations: both flows, rollback, backoff, retry).

### [WSO2 Cloud Ops] Post resolution tasks (migration 0188)

Runs in the same Resolved handler, after the report, in the same transaction. SN condition:
service Choreo or Asgardeo, state changes to Resolved. **Deliberate divergence:** the alert tasks
keep that service limit, but the workaround problem is created for an incident on **any** service
(product decision, 2026-10-06). Every block is an independent If on the incident as it is now:

| Condition (`resolution_code`) | Effect |
|---|---|
| `FALSE_ALARM` | incident_task `[Alert Task][Falser Alarm] <number> alert is a false alarm` (SN's spelling), `CRITICAL`, group WSO2 SRE Team |
| `DUPLICATE` or `DUPLICATE_ALERT` | `[Alert Task][Duplicate Alert] <number> alert is a duplicate`, `CRITICAL`, WSO2 SRE Team. Both spellings are SN's one "Duplicate" choice: the sync writes `DUPLICATE_ALERT`, the portal `DUPLICATE` |
| `NOT_ACTIONABLE_ALERT` | `[Alert Task][Not Actionable Alert] <number> is not an actionable alert`, `HIGH`, WSO2 SRE Team |
| `SOLVED_WORK_AROUND` and no `problem_id` | problem `Fix the root cause of <number>` with the incident's service, impact, urgency and priority (0188 adds `problem.service_id/impact/urgency`), `incident_id` = the incident, group Choreo Special Ops (Choreo), Asgardeo Operations Team (Asgardeo), otherwise the incident's own assignment group (none if it has none); then `incident.problem_id` = it |

The workaround problem is created by this flow (`incident_report_service.go`) in the same
transaction, with the incident's service, impact, urgency and priority.

The services and groups are SN sys_ids as Postgres UUIDs, constants in
`incident_report_service.go`. A group missing from the database leaves the record unassigned
rather than failing the change (the insert looks the id up). **Not ported:** the runbook block
(`u_runbook_solve_the_issue = 2` and not a workaround → `[Runbook Task] Modify the runbook`):
the field has no column and no portal input. `MissingSchema` also checks 0188's columns.

Tests: `post_resolution_tasks_test.go` (unit), `post_resolution_tasks_integration_test.go`.

## Child incidents: the parent link, `parentIncidentIds`, and the resolve cascade (migration 0256)

An incident's parent incident is `incident.parent_incident_id` (ServiceNow's `parent_incident`,
read as `parentIncident`, written as `parentIncidentId`). It is **not** `work_item.parent_id`
(`parent` / `parentId`), the generic parent record a case or change request uses.

- **Children by search:** `POST /incidents/search` (and `/aggregate`) take
  `filters.parentIncidentIds` (UUIDs), matched as `inc.parent_incident_id = ANY(...)`; `parentIds`
  keeps matching `work_item.parent_id`. The ServiceNow data source answers 400 for it (the
  integration has no `parent_incident` filter). An SLA-filtered search delegated to ServiceNow
  (`SLA_DATA_SOURCE=servicenow`) therefore refuses it too.
- **No loops:** `UpdateIncidentLifecycle` refuses (400) a `parentIncidentId` that is the incident
  itself or any incident below it (`checkParentIncident`: `WITH RECURSIVE ... UNION` up the
  parent chain, under a transaction advisory lock so two concurrent re-links cannot each pass).
  Create needs no check: a new incident has no children. `{"parentIncidentId": null}` unlinks the
  incident (the edit dialog's cleared picker); an unlink needs no check.
- **Resolve cascade** (`cascadeChildIncidentResolution`, ServiceNow's OOB "Update Child
  Incidents"): when an incident enters RESOLVED, every child not RESOLVED/CLOSED/CANCELED (NEW and
  ON_HOLD too) is resolved in the same transaction: the child's own `resolution_code` and
  `close_notes` if it has them, else the parent's, the parent's stored `resolved_by_id`,
  `resolved_on = NOW()`, `resolved_with_parent = TRUE`, `work_item.updated_on/updated_by`, and
  "Resolved based on resolution of Parent Incident." as a COMMENT (no work note). These rules were
  read off WSO2's production ServiceNow (185 children resolved within 5 seconds of their parent,
  2026-10-29): the code came from the parent in 175, and the other 10 kept a code they already had
  (Duplicate, Not Actionable Alert); the resolver was the parent's in all 185; the journal held the
  comment and no work note. It recurses
  (ServiceNow's rule fires again on each child), children locked `ORDER BY id`, with a visited set
  and a 10-level cap (a 400 naming the child). Any failure rolls back the parent's resolve. CLOSED,
  CANCELED and a re-open do not cascade; there is no incident auto-close yet.
- **After commit** (`afterChildIncidentsResolved`, best-effort): `state`/`resolution_code`
  activity rows per child, as the parent's actor, and `incident.acknowledged` for a child that
  left NEW. No ServiceNow mirror per child: in dual-write ServiceNow's own rule resolves its side.
  Accepted gap: the link and the resolve are mirrored on different dispatcher keys (the child's,
  the parent's), so a child linked moments before its parent is resolved can reach ServiceNow after
  the parent's resolve, and ServiceNow then leaves it open. Postgres follows the order its own
  commits landed in (a child linked before the resolve committed is resolved with it); only
  ServiceNow's copy can differ.
- **`resolved_with_parent`** (0256) is set by the cascade and cleared when an incident is resolved
  by its own update (a re-open leaves it as it was, like `resolved_on`). `IncidentView`
  exposes it as `resolvedWithParent`. The incident report drainer still writes a child's report but
  skips the post-resolution follow-ups (workaround problem, alert tasks) for it, reading the flag
  from the outbox **snapshot** (the row as that change left it), so they are raised once, for the
  parent. A snapshot from before 0256 has no flag and counts as a resolve of its own.

Tests: `incident_child_cascade_integration_test.go` (`INCIDENT_TASK_GATE_TEST_DSN`),
`TestPostResolutionIntegration_ChildResolvedWithParentGetsNoFollowUps`
(`INCIDENT_REPORT_TEST_DSN`), `incident_child_resolve_test.go` (unit).
