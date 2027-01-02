# Services, call requests, the service-request catalog, skills and metadata

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## IT services (CMDB services)

`service` (migration 0044) is the CMDB service catalogue: `incident`,
`incident_task`, `change_request`, `outage` and `cloud_monitor` reference it
via `service_id`, `service_offering` via `parent_id`, and its five group
columns (migration 0075) reference `"group"`. `ITServiceRepository.SearchITServices`
(`it_service_repo.go`) backs `POST /services/search`.
`domain.ITService.Class` is mapped from `service.category` (a free-text
`VARCHAR`) — the same choice already made for `product.category` ->
`domain.Product.Class` in `product_repo.go`, since there's no column
literally named "class". `BusinessCriticality` maps 1:1 (case-folded) via
`itServiceBusinessCriticalityFromEnum`. `ServiceClassification`
(business_service/technology_management_service/application_service in
ServiceNow) has no corresponding column on `service` at all —
`category`/`subcategory` are free text, not drawn from that three-value set
— so it is always left `nil` rather than guessed at.

**`SupportGroup` comes from `service.support_group_id`** (LEFT JOIN `"group"`).
It was never selected before, so the CSM portal's Create Incident page — which
defaults the incident's assignment group to the service's support group —
always showed it blank. Use `support_group_id`, not `service.assignment_group_id`:
support group is the ServiceNow/CSDM "team that handles this service's
incidents" field (in synced data, 98% of incidents with both a service and an
assignment group carry that service's support group), while a CI's own
`assignment_group` is a different, generic field that no synced service sets.
The incident's own group belongs on `work_item.assignment_group_id`.

### Searching services: ranked, not newest-first (the "Choreo" incident)

`POST /services/search` used to return the newest `limit` matches of a name substring
(`ORDER BY created_on DESC`). The CSM portal's Create Incident "Service" picker shows
20, so a service whose name is also the prefix of many newer records could not be
picked. Found on production: searching "Choreo" matches 55 records,
45 of them `service_offering` rows ("Choreo EU - DP ... Service Offering"), and the
plain **Choreo** service (`cmdb_ci_service`, support group Artemis SRE Group) is the
55th. An incident raised against an offering has no support group, so it was never
assigned to the SRE group and the Choreo alerts never fired.

With a non-empty query the results are now ranked: exact name, then name prefix, then a
word of the name starts with it, then anywhere (`itServiceMatchTier`); within a tier
services come before service offerings (not needed: offerings live in the separate
`service_offering` table), and equal ranks keep `created_on DESC` order. Matching is
case-insensitive and does not ignore runs of whitespace. The query is trimmed before it goes anywhere, so a whitespace-only query
is an empty one and lists everything.

- A `CASE` (`it_service_repo.go`) expression ahead of `created_on DESC`.
  Its four bound parameters (the query, then the prefix, word-prefix and hyphen-prefix patterns) go after the filter's and only into the data query; the
  count query binds none of them (Postgres rejects an unreferenced parameter).
**`filters.ids` (resolve ids to names).** `POST /services/search` also accepts
`filters.ids`, an array of service UUIDs (max 200, `validateUUIDs` + a
`ValidationError` over the cap), so the CSM portal can turn a service id restored from a
URL back into a name. It is ANDed with `searchQuery`; absent or `[]` means no id filter
(same convention as `SearchDeploymentsRequest.IDs`); unknown ids are ignored. SQL is
`s.id = ANY($n::uuid[])`.

Tests: `it_service_repo_integration_test.go` (real Postgres in a
private schema; `IT_SERVICE_TEST_DSN`, skipped without it).

## GET /metadata and GET /projects/{id}/metadata

`apps/customer-portal/backend`'s `/filters` and `/features` endpoints are built purely from
`GetProjectMetadata`, with no fallback.

**`GetProjectMetadata` has its own narrow interface**, `service.ProjectMetadataService`, and its own
handler, `ProjectMetadataHandler` (`internal/handler/project_metadata_handler.go`), separate from the
`/projects/{id}/stats/*` endpoints' `ProjectStatsService`. `GET /projects/{id}/metadata` is registered
in `routes_projects.go` and backed by `projectMetadataService`.

**`ReferenceDataRepository`** (`internal/repository/reference_data_repo.go`)
backs both endpoints:
- `ListProjectTypes`/`GetProjectByID` read the `project_type` table
  (migration 0031) and `project.project_type_id` (migration 0032) --
  confirmed live: 1952 of 1956 `project` rows have a `project_type_id` set.
- `EnumLabels` queries `pg_catalog.pg_enum`/`pg_type` directly (`WHERE
  t.typname = ANY($1::text[])`) rather than hardcoding each enum's label
  list, so `ProjectMetadataResponse`'s choice lists (case states/severities/
  issue types, deployment types, engagement types/payment types,
  change-request states/impacts, time-card states, conversation states)
  always match whatever the migrations currently define. Each label becomes
  a `ChoiceListItem{ID: label, Label: label}` -- Postgres enums have no
  separate numeric-id/display-label pair the way ServiceNow's `sys_choice`
  records do, so the raw enum label is used as both.
- `ProjectMetadataResponse.CaseTypes` is NOT queried -- it's
  `case_service.go`'s own `validCaseType` vocabulary (`case`, `engagement`,
  `security_report_analysis`, `service_request`, `announcement`), listed
  directly as `caseTypeRefItems` in `project_metadata_service.go` since it's
  a fixed filter vocabulary, not a database table.

**Left empty with a TODO comment, not fabricated** (per this codebase's
existing convention of flagging genuine data-source gaps rather than
inventing data): `SystemMetadataResponse.FeedbackEmojis` (static
ServiceNow-side config, not project/case data); `SeverityBasedAllocationTime`
(no SLA-allocation-time table exists);
`ProjectFeatures.AcceptedSeverityValues` and every `Has*Access`/product-
category field (no per-project feature-entitlement or severity-restriction
columns exist anywhere in the Postgres schema -- checked directly against
the `project` table's full column list, not just assumed). (`CallRequestStates`
used to be on this list; `customer_call` -- migration 0073 -- has since
landed, so it's now read live from `customer_call_state_enum` like every other
choice list. See "Call requests and the service-request catalog" below.
`TimeZones` used to be on this list too; see below.)

**`SystemMetadataResponse.TimeZones` is now read from a real `timezone`
table** (`value`, `label`, `utc_offset`, `dst`; 39 rows at the time this was
wired up) via `ReferenceDataRepository.ListTimeZones`, mapped `value -> id`/
`label -> label` into the same `{id, label}` `domain.ChoiceListItem` shape
the response already uses.
**The table is the sync's**: `0121_timezone_table.sql` (mirrored from
csm-sync-service) creates it, with the four columns above and no rows -- the rows
are ServiceNow's, so a local database gets stand-ins from
`scripts/csm-compose/fixtures/0121_timezone_table.sql`. Its column names/types
were first confirmed by querying the live staging database directly
(`information_schema.columns`), before that migration was mirrored. Deliberately
not reconciled against the old ServiceNow choice list's 54-entry version -- the
two lists disagree in both size and some labels (e.g. ServiceNow's separate
`Asia/Shanghai`="China" and `Asia/Singapore`="Singapore / Malaysia /
Philippines" entries are one consolidated `Asia/Singapore` row here), which
is this table's own deliberate, independent curation, not a migration gap to
fix. `utc_offset`/`dst` exist on the table but have no slot in
`ChoiceListItem` -- left unread rather than widening that contract for data
nothing consumes yet.

**`GlobalService.GlobalSearch` (`POST /search`) still has no Postgres
implementation** -- cross-entity project+case search is a materially larger
feature (its own query/ranking design across two tables) than the
reference-data reads `GetSystemMetadata` serves, so it returns a
`ValidationError` explaining the gap rather than 404 or a silently-empty result.

## Call requests and the service-request catalog (migrations 000067-000072)

Six tables landed together (`customer_call`, `sr_category`, `catalog_item`,
`catalog_item_category`, `catalog_variable`, `sr_category_routing_rule`) and
each backs a call-request / catalog feature (`callRequestRepo`/`catalogRepo`
in `routes.go`).

**Verification status**: the six tables exist in staging with exactly the
migrations' columns/types/enum labels, but are all **empty (0 rows)** -- so
the assumptions marked ASSUMPTION below could not be checked against real
synced rows. What *was* verified against staging: every read path executes
without error on real data (real cases, projects, deployed products), both
write statements `PREPARE` cleanly against the real schema (no write was made),
and the catalog matching logic was run with the real repository code on real
deployed products using session-local `TEMP` tables shadowing the empty ones.
The rest (create/update semantics, edge cases) was proven on a throwaway local
Postgres built from all 72 migrations.

**A data finding that changed the design**: `product.unit` is NULL for
**every** product in staging (17/17) and 214 deployed products have no
`product_id`, so a strict `rule.product_unit = product.unit` could never match
any rule that names a unit -- the catalog would always be empty. Unit matching
is therefore fail-open: it is only compared when both sides are known. Classification
(`deployed_product.product_category`, populated for ~88% of rows) stays strict:
a deployed product with no category only matches rules with no classification
requirement. TODO: make unit strict again once `product.unit` is populated.

### Call requests (`customer_call`) -- `call_request_repo.go`/`call_request_service.go`

**Per-caller scoping is enforced by Postgres row-level security, not by Go.**
Migration 0143 puts `FORCE ROW LEVEL SECURITY` on `customer_call`: a row is
visible to an internal caller, or to a caller who is a registered member of its
parent case's project (`is_project_member(work_item.project_id)`), so a call with
no parent case is visible to internal callers only. Both searches therefore apply
no project filter of their own, and any filter below is ANDed on top of what RLS
allows -- a filter can narrow a caller's view, never widen it. Call requests are
still not one of the operations `AccessService` is wired into (see that
section's "Not yet wired" list), and the `x-user-id-token` is read only to
attribute writes (`created_by`/`updated_by`, `opened_by_id`).

**Create needs the case in an open working state** (`callRequestOpenCaseStates`: WORK_IN_PROGRESS,
AWAITING_INFO, WAITING_ON_WSO2, SOLUTION_PROPOSED, REOPENED), checked inside the INSERT's own WHERE
on the case's own extension row locked `FOR SHARE` (`callRequestOpenCaseStateLocked`), so a closure
committed mid-statement is seen; any other state is a 409 naming it, a missing case stays 404. Announcements
are not checked. The legacy system refused the rest; the CSM portal's `CALL_REQUEST_ALLOWED_CASE_STATES`
is the same list, so change both together.

All four `CallRequestService` methods are implemented. `state` maps to
`customer_call_state_enum` by upper/lower-casing (all eight labels match
`domain.CallRequestStateType` exactly -- `CANCELED` both sides, no spelling
drift; `TestCallRequestStatesMatchMigration` diffs them against the real
migration file). Timestamps are RFC3339 UTC like the rest of the Postgres code.

- `case` ref <- `work_item` (LEFT JOIN: `customer_call.work_item_id` is
  nullable); `assignee` <- the `"user"` display name (falling back to email);
  `notes` <- `all_notes`; `meetingLink` <- `call_link`;
  `scheduleTime` <- `scheduled_on`; `durationMin` <- `duration` (INTERVAL).
- `preferredTimes` <- `final_times` (JSONB). Checked against 393 synced staging
  rows: the shape is an array of **objects**, `{"time": "...", "index": 0}`
  (sometimes with extra `state`/`datetime`/`user` keys), not strings, and the
  times come in two spellings (`MM/DD/YYYY HH:MM:SS` 324, `YYYY-MM-DD
  HH:MM:SS` 168), both UTC (`scheduled_on` equals the first time as a UTC
  instant). `decodeFinalTimes` reads objects ordered by `index` and, for rows
  this service wrote, plain strings; it returns RFC3339 UTC and **skips** any
  element that is not a time -- six synced "times" are actually ServiceNow
  script error text (`Error: Missing parameters (localTime or timezone).`).
  Note this service *writes* a plain string array, so one column holds two
  shapes; the reader handles both, but whether the sync reads written rows back
  is unknown.
- **ASSUMPTION**: `actualDurationMin` <- `actual_call_duration` (free VARCHAR),
  parsed as a whole number of minutes (what this service writes); any other
  format reads as `nil`.
- **ASSUMPTION**: create -> state `pending_on_wso2` (the customer raised it,
  WSO2 must schedule). `PATCH`'s `assignee` is interpreted as an **email**
  (resolved via `GetUserByEmail`).
- `callRequestStates` in project metadata uses the lowercase domain ids
  (`pending_on_wso2`) with display labels -- the vocabulary these endpoints
  accept -- unlike the other metadata choice lists, which still use the raw
  UPPER_SNAKE enum labels (see the metadata section above; not yet aligned
  with each list's own API vocabulary).
- Search-all's `assignedUserIds` and `assignmentTeamIds` both describe the
  **parent case**, as the csm-portal contract says, and the dashboards'
  "My Call Requests" / "Calls To Attend" widgets depend on that:
  `assignedUserIds` matches `work_item.assigned_to_id` (OR'd with the call's
  own `customer_call.assigned_to_id`, which is only set once an engineer
  schedules the call -- matching only that column left every
  `pending_on_wso2` call out of "My Call Requests");
  `assignmentTeamIds` matches the case's account CRE team
  (`account.cre_team_id`, the same path the case search's `creTeam` filter and
  `BeTeam.creGroupId` use). It used to be rejected with a 400 on the belief
  that nothing held a case's team, which made "Calls To Attend" fail to load
  on every dashboard. `work_item.assignment_group_id` is deliberately not
  used: it is unpopulated on synced cases (`assignedTeam` reads back null). A
  call with no parent case, or whose account has no CRE team, never matches a
  team filter.
  `call_request_search_all_integration_test.go` (real Postgres, skipped without
  `CALL_REQUEST_TEST_DSN`; needs a non-superuser, non-BYPASSRLS login, which it
  checks) pins both filters for an internal caller and for a customer
  registered on one project.
  `caseStates`/`excludeCaseStates` reuse `caseLikeStateColumn`/`caseLikeJoins`
  so they work for every case-like type.
- **Not done, deliberately (same "don't guess" rule as `CreateCase`)**:
  `number` is left NULL on create (no default, no sequence, no confirmed
  format -- returned as `""`); `cancellationReason` is **rejected with a 400**
  rather than accepted-and-dropped (no column: `reason` is the request's own
  reason -- note the customer portal passes it through, so cancelling *with* a
  reason fails until a column exists); `closed_on`/`closed_by_id`
  are never set (which states count as "closed" is unspecified); state
  transitions aren't validated against the current state, with one exception.
- **"Mark as completed"** is `PATCH state: concluded` with no
  notes, one click in the CSM portal. The "notes is required when state is
  concluded" rule was dropped for it (in `callRequestService`). What replaces it, in
  `callRequestRepo.UpdateCallRequest`:
  - **Staff only.** A conclude with no (or blank) notes from anyone but an
    internal (`Unrestricted`) caller is a `ForbiddenError` (403), answered before
    any lookup. This matters: the customer portal's backend forwards whatever
    state key it is given (key 8 is `concluded`), cannot send notes, and RLS lets
    a project member update their own project's calls, so the notes rule had been
    the only thing stopping a customer from concluding a call.
  - **Only from `scheduled` or `notes_pending`**, enforced in the UPDATE's own
    WHERE clause (atomic with the write); anything else (pending, rejected,
    canceled, already concluded, NULL) is a `ConflictError` (409) naming the
    current state. If the call became completable between the UPDATE and the
    lookup the 409 says it changed and to retry; a failed lookup is an error, not
    a 404.
  - **Blank notes are none**: never written, so completing a call cannot erase the
    notes it already has. Concluding WITH notes ("Send call notes") is not guarded.

### Service-request catalog -- `catalog_repo.go`/`catalog_service.go`

- **ASSUMPTION**: a "catalog" is an `sr_category` row (it's the only
  catalog-level entity with a UUID and a name; ServiceNow's `sc_catalog` level
  was collapsed into the plain `sr_category.catalog` enum), its items linked
  through `catalog_item_category`.
- Availability for a deployed product: a `sr_category_routing_rule` matches when
  `rule.product_unit = product.unit` and `rule.classification =
  deployed_product.product_category` (same label sets but distinct enum types,
  hence `::TEXT` casts). **ASSUMPTION**: a NULL on the rule side is a wildcard
  ("any"). A NULL unit on the deployed-product side does not exclude a rule
  (see the data finding above); a NULL classification only matches rules that
  don't specify one. Only active categories with at least one available item are returned;
  an unknown deployed product is a 404.
- `GetCatalogItemVariables` 404s unless the item is linked to that catalog.
  `catalog_variable`'s `read_only`/`hidden`/`reference_table`/`max_length`/
  `validation_name`/`validation_regex`/`validation_message` columns and the
  sibling `catalog_variable_choice` table (migration 0125) back
  `readOnly`/`hidden`/`maxLength`/`referenceTable`/`validation`/`choices` on
  now -- a NULL `read_only`/`hidden` reads as `false`, and
  `Choices` is only set when the variable has at least one `is_inactive IS NOT
  TRUE` choice row (an inactive choice is excluded entirely, not flagged). This
  data is kept current by a separate sync service, not written here. A NULL
  `is_active` counts as active.

## Skills (`/skills`)

`SkillService` (`internal/service/skill_service.go`, plus `skill_management_service.go`) serves the skill
catalogue and its categories, each internal user's own skills profile and skill requests, the directory of
everybody's skills, and the catalogue admin, over migration 0079's tables (`skill*`, `user_skill`,
`user_skill_history`) as revised by 0282-0286 (`skill_request` among them). Registered only with a database pool.

- **Who: capabilities, never role names in code.** Catalogue reads and `POST /skills/requests/check`: any
  internal caller. `/skills/me*` and `/skills/requests` (create, mine, withdraw): the token's own user, found by
  the token's email among active internal users; the identity provider's id is never compared with a platform
  id. Every other task is a `domain.SkillCapability`, held by `AUTH_ADMIN_ROLES` plus that capability's own list:
  `skills.directory.view` (`AUTH_SKILL_DIRECTORY_ROLES`: `POST /skills/users/search`,
  `/skills/directory/search`, `GET /skills/users/{userId}[/history]`), `skills.requests.review`
  (`AUTH_SKILL_REQUEST_REVIEWER_ROLES`: `/skills/requests/search`, `/approve`, `/reject`) and
  `skills.catalogue.manage` (`AUTH_SKILL_CATALOGUE_MANAGER_ROLES`: `POST/PATCH /skills`, `POST/PATCH
  /skills/categories`, and seeing inactive skills/categories and holder counts). Each list is empty by default,
  so only admins hold them; assigning a task to more people is setting its variable. `requireCapability` is the
  one gate; a service credential holds none. `GET /skills/me/capabilities` reports the caller's (and the pending
  request count to a reviewer). Lead status by team is no longer a gate (`IsCRESRELead` is unused by the
  service): give leads a role and list it.
- **Uniqueness is in the database now.** `ux_user_skill_own_active` (one own active row per person and skill),
  `ux_skill_name_lower` (skill names, ignoring case and outer spaces), `ux_skill_category_parent_name` (sibling
  categories), `ux_skill_request_pending_name` (one pending request per normalised name). The advisory locks
  stay: they turn a race into a clean outcome instead of a unique violation. Run `scripts/skill_data_checks.sh` (read-only;
  it exits 1 on any BLOCKER: data a new unique index or the history backfill would fail on) before applying 0282-0286
  to an environment.

- **Levels.** A level must belong to the skill's `level_type_id` scale (checked in the service; no FK does it). The profile
  write re-checks it inside its transaction under `FOR SHARE` on the skill row, which an admin's scale change
  (`FOR UPDATE`) queues behind; a scale swapped in between is a 409. Ids are lower-cased once validated.
  Inactive skills cannot be newly added. One scale is `is_default` (0283): new skills from requests and the
  request form use it. Inherited rows are never changed (409). A skill's scale cannot change while any
  `user_skill` holds a level of it (409).
- **Removal is a soft delete** (0284): `active = FALSE`; adding the skill back revives that row.
- **History** (0286) records an `action` (ADDED, LEVEL_CHANGED, REMOVED, READDED: an add where the pair has
  history before), the skill name and category path at the time, `created_by` = the actor's email, and
  `skill_request_id` when an approval made it. It is append-only: a trigger refuses UPDATE and DELETE, except
  the cascade from a deleted user; its skill and level FKs are RESTRICT. Test fixtures therefore delete the user
  to remove history.
- **Skill requests.** Create refuses a name an active skill has (409) and a second pending request for the same
  normalised name (409); `levelId` is required and must be on the default scale. Approve (`mode` create /
  reactivate / existing) runs in one transaction under the request row's lock: it creates, reactivates or points
  at the skill, marks the request APPROVED, and adds the skill to the requester's profile through the same locked
  add as `AddMySkill` (`addUserSkillLocked`), at the reviewer's `levelId`, else the requested level mapped onto
  the skill's scale (same level, else the same value or the closest lower, else the lowest); `auto_add_note`
  says what happened. Reject needs a reason. Every decision is conditional on the request still being PENDING,
  so a second reviewer gets a 409 naming who decided. Deleting a user cascades their requests. A reviewer may
  approve their own request on purpose: there are few reviewers, so requiring a second one would block requests.
- **Categories.** A sub-category goes only under an active parent with no skills filed directly under it, and
  turns the parent into a non-leaf; a rename rewrites the stored `category_path` of the subtree; deactivation is
  refused while an active child or skill is under it. Skills are filed only under active leaves.
- **Directory** (`POST /skills/directory/search`): one row per active internal person holding at least one active
  skill, with all their skills. `criteria` are (skill, minimum level value; 0 = any) pairs; `match` ALL needs
  every one, ANY at least one (best matches first); name search, team keys and categories (with descendants)
  narrow it, all in SQL. The older `POST /skills/users/search` (one row per person-skill) is kept, behind the
  same capability.
