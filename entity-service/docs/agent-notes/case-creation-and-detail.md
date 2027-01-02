# Case creation and detail

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Linking a case to its originating conversation, and the activity feed's work-note count

Reported live: a case created from a Novera chat ("create case" from an
active conversation) showed no chat history at all on its Activity tab. `work_item.conversation_id (migration 0021) is a
real, already-indexed self-reference into `work_item` — exactly the mechanism needed — but
nothing ever wrote or read it: `CreateCaseRequest.ConversationID` reached
`caseService.CreateCase`, but `case_repo.go`'s `create*PortalQuery` never included
`conversation_id` in its INSERT, and `GetCaseByID`
never selected or joined it back into `CaseView.Conversation`. The webapp's own Activity tab
(`CaseDetailsActivityPanel.tsx`) already merges in `GET /conversations/{id}/messages` whenever
it sees a non-null `conversation.id` on the case detail — it needed no changes at all once
entity-service started actually populating the field.

**Fix, no migration needed (the column already existed):** `createCaseTx`
now binds `req.ConversationID` into every create query's `conversation_id` column, and
`GetCaseByID` resolves it back via a `LEFT JOIN work_item conv ON conv.id = wi.conversation_id`,
populating `CaseView.Conversation` with the conversation's own `subject` as its display name. Only applies going forward: a
case created before this shipped has no stored link and cannot get one retroactively.

**A CodeRabbit-equivalent security review caught a real gap in the first version of this fix**:
`req.ConversationID` was only validated as a well-formed UUID, with no check that it was a
conversation the caller actually had any business linking to — a caller could set it to any
other `work_item` id, including a real conversation belonging to a different project entirely,
and `GetCaseByID`'s join would then surface that other project's chat subject back through
their own case, a genuine cross-tenant disclosure. Fixed with the same discipline this file
already uses elsewhere for a caller-supplied cross-table reference (see `caseLikeWorkItemTypes`
existence checks, and the IDOR fix on `SearchCaseActivities`/`SearchIncidentActivities`
documented above):

- **Write side (`createCaseTx`)**: before anything is inserted, one
  `SELECT EXISTS (... WHERE id = $1 AND type = 'CONVERSATION'::work_item_type_enum AND
  project_id = $2::uuid)` requires the conversation to belong to the *same project* the case is
  being created under — a real conversation's `project_id` always matches the project it was
  created under (`POST /projects/{id}/conversations`), so this never rejects a legitimate
  caller. A mismatch is a `ValidationError` ("conversationId must reference an existing
  conversation in this project") — one message for "doesn't exist" and "exists but wrong
  project" alike, so the error itself can't be used to probe for other projects' conversation
  ids.
- **Read side, defense in depth (`GetCaseByID`)**: the `conv` join itself now also requires
  `conv.type = 'CONVERSATION'::work_item_type_enum AND conv.project_id = wi.project_id`, so even
  a row that somehow ended up with a mismatched link (a legacy row, a future bug elsewhere)
  can never surface a foreign-project subject through this endpoint — the read side doesn't
  rely on the write side alone having gotten this right.

**A second, unrelated bug surfaced in the same report**: the customer portal's Activity tab
also showed `totalRecords` higher than the number of activities actually rendered. Root cause:
`SearchCaseActivities`'s `total` (comment + attachment [+ field-change] counts) never
discriminated by `comment.type`, so a `WORK_NOTE`-type comment (an internal WSO2 annotation)
counted toward `total` the same as a public one, while the customer-portal BFF's own
`MapSearchCaseActivities` correctly filtered work notes out of the *array* but forwarded this
repository's unfiltered `total` unchanged. `SearchCaseActivitiesRequest` gained
`ExcludeWorkNotes *bool` (same optional-pointer convention as `IncludeFieldChanges` right next
to it): nil/false — every existing caller, including the CSM portal, which must still see work
notes and their correct count — preserves the exact original behavior; `true` adds
`type IS DISTINCT FROM 'WORK_NOTE'::comment_type_enum` to both the count query and the comment
branch of the data query (`IS DISTINCT FROM`, not `<>`, so a comment with no type at all still
counts/shows — a plain `<>` against NULL is neither true nor false in a `WHERE` clause and would
silently exclude it too). Only `apps/customer-portal/backend`'s handler sets it, and always
forces it server-side rather than trusting the request body — see that repo's own CLAUDE.md.

## Fixing case enum-casing/mapping bugs and GetCaseByID's false 404s

Found in production logs after the plural/singular fix shipped: every
`case_state_enum`/`case_issue_type_enum`/`case_work_state_enum`/
`engagement_type_enum` filter and write in `case_repo.go` cast a
`domain.CaseState`/`CaseIssueType`/`CaseWorkState`/`EngagementType` value
(all lowercase, e.g. `"work_in_progress"`) straight into its Postgres enum
column (all `UPPER_SNAKE_CASE`, e.g. `'WORK_IN_PROGRESS'`), so every
`SearchCases` state/severity/issueType/workState/engagementType filter and
every `UpdateCase` state/severity/workState write failed with `invalid input
value for enum ... (SQLSTATE 22P02)`. Fixed with `strings.ToUpper(...)` at
every write/filter site and `strings.ToLower(...)` at every read site
(`GetCaseByID`, `SearchCases`, `scanUpdatedCase`) — for state, issue type,
work state, and engagement type, whose domain and real-column values match
1:1 once case-folded.

**Severity is the one exception**: `case_severity_enum`'s real labels are
`'S0'`..`'S4'`, completely unrelated to `domain.CaseSeverity`'s
catastrophic/critical/high/medium/low — case-folding alone can't bridge
that. `caseSeverityToEnum`/`caseSeverityFromEnum` (`case_repo.go`) map
between them using the standard S0=most-severe/S4=least-severe ITSM
convention, since no migration comment or other table states the intended
correspondence. Flagged in the maps' own doc comment in case that
assumption is ever wrong — but without some mapping, severity can't be
written or filtered on Postgres at all.

**`GetCaseByID` also had a separate, unrelated bug**: it inner-joined
`deployment`/`deployed_product`/`product` (all nullable FKs on `work_item`,
same as `SearchCases` already documented for the same three tables), so any
case missing one of those links came back zero rows — misreported as 404
"case not found" — while still appearing correctly in `SearchCases`'s
result list, since that query already used `LEFT JOIN` for these three.
Fixed by matching `SearchCases`'s join type; `CaseView.DeploymentDetails`/
`DeployedProductDetails` are already pointer fields, so this needed no
domain/contract change, only nil-checks in the scan.

## A freshly created case silently omitted escalationLevel/isEscalated entirely

Found the same way as the project-fields gaps above (HAR diff, this time against case-creation
traffic): `GET /cases/{id}` genuinely has real Postgres backing and working code for both fields
(`GetCaseByID` already selects `current_escalation_level`/`is_escalated` and `SearchCases`'
own escalation filter already treats a NULL row as "not escalated" -- see this file's own
"escalation (isEmpty / isNotEmpty)" note), but a brand-new case has NULL for both columns
(case creation sets neither), and the read path passed that NULL straight through as `nil` --
which `omitempty` then drops from the response entirely, rather than rendering the same
"never escalated" default ServiceNow's own case response always includes (`escalationLevel:
{id: "0", label: "EL0"}`, `isEscalated: false`) from the moment a case exists. Fixed by
defaulting NULL to that same state in `GetCaseByID`, matching the semantic the filter side
already gives NULL rather than inventing a new one.

## CreateCase and case numbers

**Table names are fixed.** `caseRepo.CreateCase` used to `INSERT INTO cases`, a
table that does not exist (staging has no plural entity tables: it is `work_item`
plus the `"case"` extension). It now writes a `work_item` row (type `CASE`) and a
`"case"` row in one transaction; a failure on the second insert leaves no
`work_item` row. Following the synced data, `work_item.created_by` holds the
creator's **email** (6,995 of 8,066 staging cases), so it is taken from the
`"user"` row of `req.CreatedBy` (a user id, also stored as `opened_by_user_id`);
an unknown creator is a validation error. Verified against the real schema with
`PREPARE` on staging and end to end on a local database built from all
migrations.

**Creates use ServiceNow's number format.** `case_repo.go`'s
five `create*PortalQuery` statements (case, announcement, service request, engagement,
security report analysis) call `next_work_item_number('<TYPE>')` (`CS0000123`, one shared
`cs_number_seq`) and `next_wso2_id(project)` (`<project key>-<n>`, `project.wso2_id_counter`)
from migration `0180`, instead of the `CS-PORTAL-` / `-PORTAL-` generators below. The same
switch applies to **incident** (`INC...`), **change request** (`CHG...`), **problem**
(`PRB...`, both `problem_repo.go` and the incident report flow) and **conversation**
(`CHAT...`); incident tasks were already on the `TASK` series (migration 0201, started at
`TASK1000000`). The portal generators remain only for records already created and for
`incident_task_cascade_integration_test.go`'s raw SQL.

**Deploy preconditions, not optional.** (1) ServiceNow must have **stopped allocating** these
numbers and ids and the final sync must be done: both sides draw from the same series, so a
number issued here can otherwise be issued by ServiceNow too, and the second insert then
fails on `work_item_number_key` / `work_item_wso2_id_key`. Re-running the seed after a late
sync moves *our* counters past ServiceNow's new maximum, but it cannot undo a number that was
already issued on both sides, so it is not a substitute for stopping ServiceNow first (the
seed script's own header says the same: run it after the final sync, with the sync stopped).
If the two systems have to run side by side, this change needs disjoint ranges instead (for
example seeding the counters well above ServiceNow's range, as incident tasks do). (2) Every
counter starts at 0/1, so each database must run `scripts/cutover/seed_native_numbering.sql`
(dry run by default; `-v apply=1` to apply) right before this build is deployed to it, or a
new case's `<key>-1` collides with an existing synced id and a `CS` number does once the
sequence reaches a synced one. Existing `CS-PORTAL-` records are not renamed. (3) While the seed runs, stop every native
allocator -- the entity-service API **and its background workers** (for example the incident report
drainer, which creates `TASK`-numbered tasks) -- wait for in-flight work to finish, and keep them stopped
until the seed has committed: `setval()` is not atomic with the maximum it was computed from, so an
allocation in between can be overwritten and a number issued twice.

**Update (migration `0290`): `next_wso2_id` heals a stale counter.** It now checks each candidate
`<key>-<n>` against `work_item.wso2_id` (the unique index) and advances `project.wso2_id_counter`
past any existing id, never lowering it, so the counter seed is no longer required for `wso2_id`
correctness and precondition (2) no longer applies to it (`CS` numbers and the other series still
need the seed). The check runs with `app.is_internal = 'true'` set by `set_config` inside the body
around the `work_item` reads only (saved and restored before return or raise), so a
customer-initiated create also sees ids it cannot read; the caller's own visibility is unchanged. Not
a function-level `SET app.is_internal`: that needs superuser or `GRANT SET ON PARAMETER`, which the
migration role lacks.

> **Historical.** The rest of this section, down to the `CaseRepository.CreateCase` paragraph, describes
> migration `0140`'s `CS-PORTAL-` / `<key>-PORTAL-<n>` generators as they were introduced. Everything it
> says about *which functions the create queries use* is superseded by the update above (migration
> `0180`'s generators); the portal generators now remain only for records already created and for the raw
> SQL in `incident_task_cascade_integration_test.go`.

**Resolved by migration `0140_portal_created_work_item_numbering.sql`**, which
this section used to say was still an open product decision. `number` for
every work_item type comes from `next_portal_work_item_number()`
(`'CS-PORTAL-' || a zero-padded sequence value`, `portal_work_item_number_seq`)
-- a visually distinct prefix rules out any collision with ServiceNow's own
still-running `CS` + 7-digit sync, the same reasoning migrations `0113`/`0115`
already used for GitHub-sourced records (`CHG-GH-...`/`SR-GH-...`).
**Exception: `INCIDENT_TASK`** (migration `0201`) takes ServiceNow's format
from 0180's TASK series, `next_work_item_number('INCIDENT_TASK')`, started at
`TASK1000000` -- far above ServiceNow's range (TASK0084630 on staging,
2026-10-07), as outages did with `OUT0010000`. The cutover seed script only
moves sequences forward, so it is unaffected. `wso2_id`
(required, by `work_item_wso2_id_required_by_type`, only for the five
case-like types -- CASE/SERVICE_REQUEST/ENGAGEMENT/SECURITY_REPORT_ANALYSIS/
ANNOUNCEMENT) comes from `next_portal_wso2_id(project_id)`
(`'<project.key>-PORTAL-' || a per-project counter column`,
`project.portal_wso2_id_counter`) -- the real prefix stays recognizable as
belonging to the project, with a distinct marker inside the id rather than a
wholesale distinct prefix, since the counter (unlike `number`) is per-project,
not global. Both functions `RAISE EXCEPTION` on a bad input (an unknown
`project_id` for the latter), mapped by `mapCreateCaseError`'s existing
`P0001` branch to a `ValidationError`.

`CaseRepository.CreateCase` (`case_repo.go`'s `createCaseTx`) now dispatches
on `req.Type` to one of five `*PortalQuery` consts (`createCasePortalQuery`/
`createAnnouncementPortalQuery`/`createServiceRequestPortalQuery`/
`createEngagementPortalQuery`/`createSecurityReportAnalysisPortalQuery`),
which generate identity with `gen_random_uuid()`/
`next_work_item_number('<TYPE>')`/`next_wso2_id($N)` (before the update above:
`next_portal_work_item_number()`/`next_portal_wso2_id($N)`). Every initial state
literal (`'OPEN'`) was confirmed against the live enum catalog for each of
the five state enums, not assumed from case's own convention.
`caseService.CreateCase`'s own type switch handles all five types.

What the data still says, for context on the format choice:
- Real synced `number` is `CS` + 7 digits in **one series shared by every
  work-item type** (cases, service requests, engagements, security reports,
  announcements), max `CS0442200` when checked. ServiceNow allocated them and
  the sync is still running, so a locally generated number in that same
  series could collide with a synced one -- the whole reason for a visually
  distinct prefix instead. The leftover `cases_number_seq`/`cases_wso2_id_seq`
  sequences (both 63) were never attached to any column and were dropped by
  migration `0140` itself (`DROP SEQUENCE IF EXISTS`), not reused.
- Real synced `wso2_id` is `<project key>-<per-project counter>` (prefix
  equals `project.key` for 1,101 of 1,233 linked cases; the rest are renamed
  or malformed keys) and the counters have gaps.
- The migrations define a `work_item_wso2_id_required_by_type` CHECK (a case-like
  type needs a `wso2_id`) that **staging does not have** -- staging's schema is
  built by the sync service's own migration list, which differs from this
  directory (see "Staging schema drift" below).

## GetCaseByID's CloseNotes was silently swapped with ResolutionNotes

Found via a HAR comparison against the ServiceNow-era response for the same
case: `closeNotes` was always `null` in every Postgres `GetCaseByID`
response, while `resolutionNotes` held what was actually close-notes data.
`caseLikeCloseNotesColumn` (`COALESCE(c.close_notes, eng.close_notes,
sr.close_notes, sra.close_notes, ann.close_notes)`) was scanned into a
local variable named `resolutionNotes` and assigned to
`cv.ResolutionNotes` -- but this schema has no separate `resolution_notes`
column anywhere (only `close_notes`, on all five case-like tables). Fixed by scanning into `closeNotes` and assigning it to
`cv.CloseNotes`; `cv.ResolutionNotes` now correctly stays `nil`
(no confirmed column for it), rather than being double-filled from
`close_notes`.

## CaseView.ProjectDetails / SearchCaseView.Project are now optional

Both were required (non-pointer) `EntityRef` fields, but `work_item.project_id`
has no `NOT NULL` constraint and a meaningful fraction of real cases have no
project linked. `project` was still an `INNER JOIN` in both `GetCaseByID` and
`SearchCases`, which silently dropped/404'd those cases entirely -- the same
class of bug the deployment/deployed-product/product joins had (see the
enum-casing/false-404s section above), just for a required rather than
optional field, so fixing it required a response contract change: both
fields are now `*EntityRef`, `null` when absent, and `project` is a
`LEFT JOIN` in both queries.

## Case-like work_item types, GetMe roles/groups, and groups

**GetCaseByID/SearchCases now serve all five case-like work_item types**
(`validCaseType` in `case_service.go`: case/engagement/service_request/
security_report_analysis/announcement), not just `CASE`. Previously
`GetCaseByID` hard-filtered `wi.type = 'CASE'`, so the other four 404'd on
detail lookup even though `SearchCases` already returned them; `SearchCases`
itself defaulted to *no* type restriction when the caller passed no `types`
filter, which meant every work_item type (including change requests,
incidents...) leaked into unfiltered case search results. Both are fixed via
`caseLikeWorkItemTypes`/`caseLikeJoins`/`caseLike*Column` (`case_repo.go`):
`state`/`cause`/`close_notes`/`resolved_on`/`closed_on` are `COALESCE`d
across whichever of the five extension tables actually matches (exactly one
ever does, since each is a shared-PK extension keyed to a specific
`wi.type`) — `announcement_state_enum`'s `CLOSE` (not `CLOSED`) is
normalized to match the other four's vocabulary. `severity`/`issue_type`/
`current_escalation_level`/`is_escalated` remain `"case"`-only, since no
other extension table has those columns. `work_state`/`resolution_code` are
not: see "Work state and resolution code on non-case types" below.
`GetCaseByID` also now populates `Cause`/`ResolutionCode`/`ResolutionNotes`/
`ResolvedOn`/`EscalationLevel`/`IsEscalated` for the first time — real
columns that were simply never selected before, not previously believed
unavailable. `EscalationLevel` strips `case_escalation_level_enum`'s `EL`
prefix (`'EL2'` -> `"2"`) per `CaseView.EscalationLevel`'s own doc comment.

**`GetMe.Roles`/`GetMe.Groups`** were hardcoded to empty slices even though
the tables to back them already existed and were queried elsewhere:
`UserRepository.GetUserRoles`/`GetUserGroups` (`user_repo.go`) join
`user_role`/`role` and `team_member`/`team` respectively for the caller's
own id.

**`POST /groups/search`** is Postgres-backed (`group_repo.go`), against the
`"group"` table (migration 0074, mirrored from ServiceNow's `sys_user_group`),
so its ids are the same ones `GET /groups/{id}` and
`approval_stage.assignment_group_id` use. `Active` is `"group".is_active`
(NULL = active); `Parent` is resolved from `parent_id`. Members on
`GET /groups/{id}` come from `group_member` (migration 0140, mirrored from
`sys_user_grmember`) plus the `team_member` shapes described there. It used to
read the curated `team` registry, whose ids `GET /groups/{id}` could not resolve.

**`POST /teams/search`** (`team_repo.go` `SearchTeams`, Postgres only, registered
beside `GET /teams/{id}/members`) lists the `team` table — `{id, name, type}`,
ordered by name, with an optional case-insensitive substring `searchQuery` on the
name. The CSM portal backend calls it for its own `POST /teams/search` and enriches
rows from its configured registry. **Deliberately never includes
`chat_webhook_url`** (see the next paragraph) — a webhook URL is a bearer
credential, and this route has no caller restriction beyond `auth.Middleware`
letting any validated token through.

**`GET /teams/chat-webhooks`** (`team_repo.go` `ListChatWebhooks`, migration `0240`)
is the replacement for configuring a team's own Chat space by hand in
`integrations/csm-notification-service`'s `GOOGLE_CHAT_SPACES` env var:
`team.chat_webhook_url` (nullable TEXT, never written by the ServiceNow sync —
same "platform-owned config, not synced vocabulary" posture as `team.key`/
`group_email`) holds the team's own incoming-webhook URL, set directly by
platform operators. The endpoint returns `{teams: [{name, chatWebhookUrl, key}]}` for
every team that has one set (`key` is `team.key`, omitted when empty: an
incident's SLA alert finds its SRE team's space by key, a case's by name) — a team with none is left out, same as today's
"not in `GOOGLE_CHAT_SPACES`" case. **Internal-caller-only**
(`TeamService.ListChatWebhooks` → `RequireInternalCaller`, the same gate
`GET /sla-status` uses) — a webhook URL lets anyone holding it post
into that team's Chat space, so this is reference data for a backend service
(fetched periodically, not once at startup, since operators can add a team's
webhook while this service keeps running — see that repo's own `CLAUDE.md`),
never something a portal caller should reach. Standing audiences that aren't
teams at all ("Incident Monitor", "Onboarding", "Americas", "Evaluation") stay
config-driven on that service's own side — this table only ever holds a real
team's own space.

**`GET /teams/group-emails`** (`team_repo.go` `ListGroupEmails`, `team.group_email`,
migration `0117`) mirrors `GET /teams/chat-webhooks` exactly, for a team's own
notification mailbox instead of its Chat webhook: `{teams: [{key, groupEmail}]}`
for every team that has one set, a team with none left out. **Keyed by
`team.key` (migration `0152`), not `name`** — unlike the Chat-webhook route,
this one exists so a caller can look up one *specific* team's email by its
stable handle (e.g. `csm-notification-service`'s SLA breach engine looking up
`"americas_cre_team"` to also email that team during its overnight coverage
window — see that repo's own `CLAUDE.md`, "SLA breach-alerting engine"), and a
team's `name` is a display string with no such stability guarantee the way
`key` is designed to have. **Internal-caller-only**
(`TeamService.ListGroupEmails` → `RequireInternalCaller`), same reasoning as
`GET /teams/chat-webhooks` even though a plain email address is less
sensitive than a webhook URL — this is still routing data for an internal
notification feature, not general-purpose team data (`POST /teams/search`
deliberately never includes `group_email` either, same as it excludes
`chat_webhook_url`).

**`GET`/`PATCH /teams/{id}`** (`team_repo.go`'s `GetTeamDetail`/
`SetChatWebhookURL`, the latter against the same `team.chat_webhook_url`
column) is the single-team counterpart to the bulk `GET /teams/chat-webhooks`
above — added so `apps/csm-portal/backend` can let a team manage its own Chat
space without handing out every other team's webhook URL in the same
response. **A single generic team resource (id/name/type/chatWebhookUrl),
mirroring `GET`/`PATCH /users/{id}`, rather than a dedicated
`/teams/{id}/chat-webhook` route** — `chatWebhookUrl` is the only settable
field today, but a second one later is a new field on `UpdateTeamRequest`,
not a new route; `POST /teams/search` still never includes it (a webhook URL
is a bearer credential). **Internal-caller-only**, identical gate.
`UpdateTeam` (`team_service.go`) requires at least one field (today, only
`chatWebhookUrl`, so omitting it is a 400) and validates: a non-empty
`chatWebhookUrl` must parse as a well-formed URL whose scheme is `https`,
whose hostname (case-folded, trailing dot stripped) is exactly
`chat.googleapis.com`, and which carries no embedded userinfo
(`https://chat.googleapis.com@evil.example/...`) — a plain `strings.HasPrefix(
..., "https://")` check used to be the whole validation, which would have let
this endpoint's caller point `csm-notification-service` at an arbitrary
internal host (SSRF: that service fetches and unattendedly POSTs to whatever
URL is stored here) or a cloud metadata endpoint; empty clears the stored
value. **Fine-grained authorization — an Asgardeo admin, or that specific
team's own lead, may call the PATCH — is enforced entirely by the caller**
(`apps/csm-portal/backend`), never here: this route's only gate is "internal
service", same as every other route in this section.

**`POST /teams/{id}/lead`** (`team_repo.go`'s `AssignTeamLead`, a single
transaction: check team exists, check user exists, demote any other current
`'lead'` to `'engineer'`, then upsert the chosen user's `team_member` row to
`'lead'`) reassigns a team's one lead. **This writes the real,
paging-connected `team_member.role` column** — not a cosmetic label;
`csm-notification-service`'s incident call-escalation ladder reads this exact
column to decide who gets paged at its LEVEL_2 rung for this team, so
reassigning it changes who gets called during an incident, immediately.
Internal-caller-only here too; **fine-grained authorization (Asgardeo admin
only) is the caller's job**, same posture as the chat-webhook PATCH above. The
chosen user does not need to already be a member of the team — a user with no
existing `team_member` row is inserted with role `'lead'` directly.

**`PATCH /users/{id}`** (`user_service.go`'s `UpdateUser`, `user_repo.go`'s
`UpdateUserProfile`, reusing the same write path `PATCH /users/me` already
uses) is the admin-settable counterpart to `PATCH /users/me`: that route
always resolves the caller's own id from `x-user-id-token`, so there was
previously no way to update *someone else's* profile. Needed once a team's
lead can be reassigned through `POST /teams/{id}/lead` above: the incident
call-escalation ladder dials `"user".phone` (migration 0141) for whoever
holds `'lead'`, so a newly assigned lead with no phone on file is a silent
paging gap until this is set here. Both `timeZone` and `phone` are optional
pointers (unlike `PATCH /users/me`'s own `timeZone`, which can never be
cleared), but at least one must be present; `phone` has the identical
trim/length/clear rules as `PATCH /users/me`'s own field. Internal-caller-only;
a malformed id, neither field present, or an over-`maxPhoneLen`-character
phone is a `ValidationError`. No fine-grained authorization of its own beyond
"internal service" — `apps/csm-portal/backend` restricts this to its
`cs_engineer`/admin roles (the same two roles its own `PermWrite` holds), a
looser bar than `POST /teams/{id}/lead`'s own admin-only gate, since recording
a phone number is a lower-stakes action than reassigning who gets paged.

`POST /users/search` keeps the two id spaces apart: `filters.groupIds` are `"group"`
ids matched against `group_member`, `filters.teamIds` are `team` ids matched against
`team_member.team_id`, and `filters.groupNames` matches `team.name` through
`team_member` (the portal resolves registry team keys to those names).

**Not wired up**: `project_type` has no corresponding field anywhere on
`domain.Project`/`ProjectDetail` today, so there is nothing to populate
without first adding a new response field — left alone pending that
decision, not overlooked.

## CaseView/SearchCaseView/Case.InternalID stays a required string (fixed the panic without changing the wire type)

Found via a direct query against `work_item` grouped by `type`: `wso2_id`
(`InternalID`) is `NULL` for a handful of real `CASE`/`ENGAGEMENT`/
`SERVICE_REQUEST` rows, even though the `work_item_wso2_id_required_by_type`
`CHECK` constraint (migration 0021) requires it `NOT NULL` for those
types -- **the constraint is evidently not actually enforced against this
data** (added after these rows already existed, and never backfilled/
revalidated). Don't trust a `CHECK` constraint's claim over what a direct
query of the actual data shows.

**First attempt made `InternalID` `*string`** (rendering `null` for those
rows) but still scanned into a non-pointer `string` local, so it kept
crashing in production with `cannot scan NULL into *string` -- fixing the
wrong half of the problem. **Second attempt** made the scan itself
`*string`-safe but kept the `*string` response type -- CodeRabbit caught
that this breaks compatibility: `openapi.yaml` declares `internalId` as a
required, non-nullable `string` in every `Case`/`CaseView`/`SearchCaseView`/
`GlobalSearchCase` schema, and the customer-portal Ballerina client and
backend-v2 both declare it as plain `string` too -- a Ballerina client
deserializing `{"internalId": null}` into a non-nilable `string` field
throws at runtime (unlike Go, which silently zero-values it). Changing the
wire type to fix an internal scan panic isn't worth risking every other
consumer of this response.

**Final fix**: `InternalID` stays `string` on `Case`/`CaseView`/
`SearchCaseView` (unchanged wire contract, `""` when absent, matching the
declared OpenAPI schema and every other consumer's expectations). The panic
is fixed entirely on the scan side: `GetCaseByID`/`SearchCases`/
`scanUpdatedCase` (`case_repo.go`) scan `wso2_id` into a `*string` local,
then `stringOrEmpty(...)` converts it to `""` for the response -- crash-safe
internally, contract-identical externally.

**`CaseView`/`Case`.`Severity`/`IssueType`/`State` are now optional too --
a much bigger version of the same problem.** A direct query against
`"case"` (7,681 real `CASE` rows) found `severity IS NULL` for **86%**
and `issue_type IS NULL` for **99%** of them -- not an edge case, the
common case (`state IS NULL` for only 5 rows, but still non-zero).
`Severity`/`IssueType`/`State` were required (non-pointer) fields on both
`domain.Case` and `CaseView`, so the overwhelming majority of real case
responses were rendering `"severity": ""`/`"issueType": ""` -- values that
aren't even valid `domain.CaseSeverity`/`CaseIssueType` labels, let alone
real ones. `SearchCaseView.Severity`/`IssueType` were already `*string`
(so already correct); only its `State` needed the same fix. Fixed by
making all five (`Case.Severity/IssueType/State`, `CaseView.Severity/
IssueType/State`, `SearchCaseView.State`) pointers, and
`CaseRepository.UpdateCase`'s `previousSeverity` return value too (used for
its own internal LOW-severity-boundary check — see "Event Hub publishing"
above, `recomputeTimeCardsBillable` — which treats a nil severity as "not
LOW" on either side of the comparison rather than crashing or silently
comparing against `""`).

`domain.UpdatedCase.State`/`Severity` (the `PATCH /cases/{id}`
response) became pointers too, matching the sibling `WorkState` field's
existing pointer convention there.

## Case feedback silently 404'd instead of a documented 503

Reported live: a case's Activity timeline always showed "Could not load Case
Feedback" — on every case, every time. Unlike tasks (previous section) and
other entities with no store, `routes.go` left `feedbackHandler` `nil`, so both
`POST /cases/feedback/search` and `/aggregate` were **unregistered**: a silent
404, even though `openapi.yaml` documents a `503` `ErrorResponse` for both
paths. Fixed by adding `unavailableFeedbackService` (`feedback_service.go`), a
mirror of `unavailableTaskService`: every method returns the documented
`*apierror.ServiceUnavailableError`. A documented 503 instead of an
undocumented 404 callers can't tell from a missing resource.

**Update:** the "no feedback table" premise above is stale. Migration `0102`
added `work_item_feedback`, and `pgFeedbackService`
(`pg_feedback_service.go`, over `feedback_repo.go`) now serves `POST
/cases/feedback/search` and `/aggregate`. `unavailableFeedbackService` is now only a
fallback for an unrecognised data source. The `reasons_*` aggregate buckets
(`reasons_very_dissatisfied`=rating 1 ... `reasons_very_satisfied`=5) count the
ticked reasons in `work_item_feedback_reason` (migration `0128`), grouped by
reason text over feedback of that rating (`bucketStart`=reason, `avgRating`=the
rating, most-ticked first); the older "no reason chips are stored" gap is closed.
`GET`/`POST /cases/{id}/feedback` (the emoji submission contract) now has a
real Postgres implementation too — see the dedicated section below.

## GET/POST /cases/{id}/feedback and GET /metadata's feedbackEmojies

`GET`/`POST /cases/{id}/feedback` used to be a hardcoded 503.
Migration `0127`/`0128` (`work_item_feedback_metric`/
`work_item_feedback_metric_option`/`work_item_feedback_reason`, mirrored
from the same upstream sync that already populates `work_item_feedback`
itself) give this a real implementation:
`internal/repository/case_feedback_repo.go` (`CaseRepository.GetCaseFeedback`/
`CreateCaseFeedback`), wired into `case_service.go`'s own `GetCaseFeedback`/
`SubmitCaseFeedback`.

**The emoji catalog is five rows, resolved by name, not by a stored FK.**
`work_item_feedback` (migration `0102`) has no column saying which emoji/
metric a submission picked — only a plain `rating` (1-5) and `rating_label`
(e.g. `"Very Satisfied"`), the exact shape the upstream sync already writes.
Every `"<rating> - Reasons"` row of `work_item_feedback_metric` is, by
construction, its clean rating label plus the fixed `" - Reasons"` suffix,
so `rating_label || ' - Reasons'` always resolves back to the one metric row
a submission's `emojiId` pointed at — `caseFeedbackRatingByLabel`/
`resolveCaseFeedbackRating` hold this fixed, closed 5-value correspondence,
reused by both the per-case endpoints and
`ReferenceDataRepository.ListFeedbackEmojis` (`GET /metadata`'s
`feedbackEmojies` field) so the two can never disagree on what a "rating"
means. A reason's own `option_value`/`reason` are kept as recorded with no
FK to `work_item_feedback_metric_option` (migration `0128`'s own design), so
a since-renamed-or-removed option has no current id to report — that chip
is left out of `GetCaseFeedback`'s result entirely rather than guessed at.

**Two guards, both enforced inside `CreateCaseFeedback`'s own transaction,
in this order:**

1. **The case must already be closed.** This form is a post-closure
   satisfaction survey — the portal only ever offers it once a case has
   closed — so a submission against a case that's still open is rejected
   with a `409 ConflictError` ("feedback can only be submitted once the
   case is closed"), checked via the same `caseLikeStateColumn`/
   `caseLikeJoins` resolution `GetCaseByID`/`SearchCases` already use for
   every case-like type, so "closed" can never drift between this check and
   what the case detail page itself shows.
2. **One submission per case, ever.** `work_item_feedback.work_item_id` is
   `UNIQUE`; the insert is `ON CONFLICT (work_item_id) DO NOTHING`, and zero
   rows returned is a second `409 ConflictError` ("feedback has already
   been submitted for this case").

Every chip submitted must belong to the submitted `emojiId`'s own option
set — a chip from a different emoji's question is rejected with a
`ValidationError`, not silently accepted. `CreateCaseFeedback` validates
`emojiId` against both `work_item_feedback_metric.is_active` and
`selected_image IS NOT NULL` — the exact same definition `ListFeedbackEmojis`
uses for "a real catalog emoji", so a submission can never be accepted for
an id `GET /metadata` would never have offered as a choice in the first
place.

**`GetCaseFeedback` (the read side) is internal-caller-only — an
external/customer caller gets `403 Forbidden` before the repository is even
reached, by explicit product decision.** A case's submitted feedback (the
customer's own satisfaction rating/comment) is a one-way signal meant for
WSO2 staff, never shown back to the customer who submitted it — not even
for a case they are themselves a registered contact on. `caseService.
requireInternalCaller` delegates to the shared `RequireInternalCaller`
(`require_internal.go`), the identical "no scope short of internal is safe
to hand this out under" gate `slaStatusService`'s own `requireInternalCaller`
already uses for the same reasoning.

**`CreateCaseFeedback` (the write side) needs no equivalent explicit
check** — a caller may only submit feedback for a case they actually have
access to, but this is enforced entirely by RLS on the existence/state query
above, not by a second access check in the service layer. Every request's
identity is already stamped onto its context once, by
`callerIdentityMiddleware` (`internal/server/identity_middleware.go`),
before any handler runs; `CreateCaseFeedback` runs inside a transaction that
reads that same identity and sets it as session GUCs, so `work_item`'s own
`FORCE ROW LEVEL SECURITY` already makes a case outside the caller's scope
return zero rows on that one query — the same "exists, just not yours ->
NotFoundError" posture every by-id case read already has. An earlier
revision added an explicit `GetCaseByID` call here (mirroring
`EscalationService.CreateEscalation`'s own check-then-mutate shape) before
realizing it was pure duplication: `GetCaseByID` is the single most
expensive read in this file (~15 joins plus two extra round trips for
tags/watchers), re-proving something the one lightweight query
`CreateCaseFeedback` already runs provides for free. Removed; see
`TestCaseFeedbackIntegration_RejectsSubmissionForAnOutOfScopeCase`
(`case_feedback_repo_integration_test.go`) for the real, RLS-level
regression guard — a service-layer test with a stub repository cannot
exercise this at all, since RLS only exists in real Postgres.

**Identity, not invention.** `AssessmentID` (`CaseEmojiFeedback`/
`CaseFeedbackResult`'s own wire field) is left at its Go zero value:
there is no assessment-instance concept anywhere in this schema to populate it from.
`SubmittedByUserID` comes from `resolveActor`, the same
`x-user-id-token`-derived lookup every other Postgres-native write in this
file already uses.

## closed_by_user_id was never written or read

Reported live: an externally-closed case showed "Case closed by system"
regardless of who actually closed it. `closed_by_user_id` is a real column
on all five case-like extension tables (migrations `0023`/`0024`), and the
field it backs (`CaseView.ClosedBy`) was already wired up on the read path — but `case_repo.go` never selected it in `GetCaseByID`, and
`UpdateCase`'s own state-transition write never set it either. Confirmed
directly against a real case: `work_item_activity` already had the correct
closer's email recorded for its `state` field-change entry (the identity
was available at close time, it just never reached this column).

Fixed on both sides:

- **Write**: `CaseRepository.UpdateCase` gained an `actorID *string`
  parameter — the resolved caller's own `"user"` id, threaded through
  `updateCaseQuery` and the four `caseLikeExtensionUpdate` queries. It is
  stamped onto `closed_by_user_id` only on a transition **to** closed, and
  cleared back to `NULL` on a transition **away** from closed — the
  identical transition-gated shape `closed_on` itself already has.
  `caseService.UpdateCase` resolves `actorID` via the same `resolveActor`
  call its `recordFieldChangeActivity` already uses, from the caller's
  `x-user-id-token` **only** — never from the request body, and never
  guessed at for a pure machine-to-machine caller with no end-user token
  (that caller's close simply leaves `closed_by_user_id` unset, the same
  best-effort posture `actorEmail` already has there).
- **Read**: `GetCaseByID` now joins `"user" closer ON closer.id =` the new
  `caseLikeClosedByUserIDColumn` (a `COALESCE` across all five extension
  tables' own `closed_by_user_id`, mirroring `caseLikeClosedOnColumn`'s
  existing shape) and populates `CaseView.ClosedBy`.

**Forward-only, deliberately.** A case closed before this change keeps
`closed_by_user_id = NULL` forever unless backfilled separately — nothing
here retroactively derives it (e.g. from `work_item_activity`'s own
recorded email), since that would be a data migration decision, not a code
fix.

## CreateCase enforces a project type's product-category allow-list for case/SR

`project_type.default_case_product_categories`/`sr_product_categories`
(`deployed_product_category_enum[]`, migration
`0130_project_type_feature_entitlement.sql`, transcribed from ServiceNow's
own `ProjectTypeFeatureManager.FEATURE_MATRIX`) were, until now, purely
advisory: `ReferenceDataRepository.GetProjectByID` already surfaced them as
`ProjectFeatures.DefaultCaseProductCategories`/`SrProductCategories` via
`GET /projects/{id}/features`, read-only, for the frontend's own product
dropdown to filter against (and `SearchDeployedProducts`' fail-open
NULL-category handling — see that query's own doc comment — exists
specifically so an uncategorized product isn't hidden from that dropdown).
Nothing ever stopped a caller from creating a `case`/`service_request`
against a deployed product whose category didn't match the project type's
own configured requirement at all — the matrix was real configuration with
no enforcement behind it.

`caseService.validateDeployedProductCategoryForType` (`case_service.go`)
closes this at `CreateCase` time, for `type: "case"` (checked against
`DefaultCaseProductCategories`) and `type: "service_request"` (checked
against `SrProductCategories`) only — the two types the matrix actually
names; every other type is unaffected, and a project type with no entry for
the request's own type ("N/A" in the matrix, an empty/nil slice) stays
unrestricted exactly as before this check existed.

**Staff-only items are exempt.** When CSM-portal staff raise a service
request from a `csm_only` catalog item (migration 0311), this check is skipped
(`isStaffOnlyItemRaisedByStaff`, `case_csm_only.go`): they raise it on a
customer's behalf, so the categories a customer may raise against don't apply
(the Component Log Request for a CDP customer's `cl` product, which no project
type allows). Any other caller isn't looked up and gets this check exactly as
before. For staff, the catalog then offers every other item only where the
project's own type allows a service request on the product
(`availableCatalogItemsCTE`, `catalog_repo.go`), so opening a project or
product for a staff-only item never offers an item that would be refused;
customers' catalog is unchanged. A `csm_only` item also matches a routing
rule's `product_unit` only on a known, equal unit. The cloud products have no
unit recorded, so it is taken from their product line ("WSO2 Developer
Platform" is CHOREO, Bijira and Devant are BIJIRA and DEVANT; Asgardeo stays
unknown): the Component Log Request's CL + CHOREO/BIJIRA/DEVANT rules (0313 for CHOREO;
CL + BIJIRA and CL + DEVANT are rows inserted directly in each environment's database, not
by a migration) put it on CDP Choreo, Bijira and Devant, not Asgardeo.

**Fail-closed on an uncategorized deployed product, by deliberate product
decision — the opposite of `SearchDeployedProducts`' own read-side
posture.** A deployed product with no `product_category` set (the majority
of real rows today) now FAILS this check once a project type restricts the
request's type, rather than being treated as a wildcard match. The whole
point of this gate is to make categorizing a deployed product matter; the
CSM Portal's own Create/Edit Deployed Product dialogs are what let staff set
one (`apps/csm-portal/webapp`'s `CreateDeployedProductDialog.tsx`/
`EditDeployedProductDialog.tsx`), closing the loop this check opens.

**One call site, nil-safe.** `validateDeployedProductCategoryForType` is called from
`CreateCase` right after the existing `deploymentId`/`deployedProductId`
UUID validation. It depends on two optional `caseService` fields
(`referenceDataRepo`/`deployedProductRepo`), wired via
`WithProductCategoryEnforcement(svc, referenceDataRepo, deployedProductRepo)`
(a post-construction step, so existing `NewCaseService` call sites keep
compiling). Both fields nil (the default) skips the check entirely, like every
other optional `caseService` dependency.

`DeployedProductRepository.GetDeployedProductCategory(ctx, id)` is the one
new repository method this needed — a single-row lookup
(`SELECT product_category::TEXT FROM deployed_product WHERE id = $1`,
lower-cased before returning), deliberately not reusing
`SearchDeployedProducts`' list/filter machinery for a one-row check.

## A deployed product's default category comes from its project's type (migrations 0375/0376)

`project_type.default_deployed_product_category` (0375, entity-service's own column like 0130's, seeded by type
name only where unset): Managed Cloud Subscription `MS`; Subscription, Professional Services, Evaluation Subscription,
Internal `PS`; Cloud Support, Cloud Evaluation Support `CL`; every other type none. The create
(`CreateDeployedProduct`) writes `COALESCE(<request category>, <the project type's default>)` in the same
`INSERT` (`projectTypeDefaultCategorySQL`), so a category in the request always wins and a type with no default leaves it
unset. Read once, at create: a later change of the project's type or of the default does not touch existing products,
and PATCH never applies it. 0376 backfilled every product with no category the same way, finding the project through the
deployment when `project_id` is NULL, as the RLS policy does. Tests: `deployed_product_default_category_integration_test.go`
(`CASE_STATS_TEST_DSN`).
