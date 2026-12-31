# Accounts and projects

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Account AI tool setting (`account.ai_tool_use_enabled`)

Migration `0325` adds `account.ai_tool_use_enabled BOOLEAN NOT NULL DEFAULT TRUE`: whether the AI tools may be used for the account. It is separate from the Novera chat flag (`ai_gen_response_enabled`, returned as `agentEnabled`).

- **Internal only.** It is returned as `isAiUseEnabled` on `GET /accounts/{id}` (an internal-only route, so internal staff and internal service clients) and as `account.isAiUseEnabled` on `GET /projects/{id}`, the project one only for internal staff on an internal portal (`scope.Unrestricted && !scope.ViaCustomerPortal`, like the onboarding price), so the customer portal's backend never receives it and its DTOs do not carry it. Both are read by their own query, so a database that has not applied the migration still serves the account and the project: only a missing column (SQLSTATE `42703`) leaves the field out; any other failure on the account read is an error, so a stored `false` never reads as enabled. It is on no search or other customer-facing shape.
- **Changed through the existing `PATCH /accounts/{id}`** (`isAiUseEnabled`, alone or with the team fields). A request that carries it is admitted only for the CSM portal backend's client id acting for a signed-in person (`WithAIToolUsageAdmin`, the same split as who may de-escalate: its `PermAdmin` route gate is the one admin check); any other caller gets a 403. A request with only team fields keeps the old rule (any internal caller), and its SQL never names the new column, so team edits work on a database that has not applied the migration yet.
- **Salesforce never writes it** (`TestUpdateAccountFromSalesforceQuery_ColumnSet` pins that).

## Internal accounts and projects (no Salesforce record)

`POST /accounts` and `POST /accounts/{id}/projects` (CSM portal backend acting for a person only, `requireCSMPortalAdminCaller`) create an account and an `Internal App Support` project (with its `Production` `PRIMARY_PRODUCTION` deployment, written in the same statement) that exist only here. Products of the new `INTERNAL_APP` class (`product_category_enum`, migration 0327) have no product versions. An `INTERNAL_APP` product can have only one active deployed product per deployment (a repeat is a 409; the check runs under an advisory lock on deployment and product, so two simultaneous adds cannot both pass). Their `sf_id` is NULL and `account.is_internal` (migration 0343) is the one marker for "no Salesforce record" (a project is internal when its account is); the account number starts with `ACCT`; the account's `activation_date` and the project's `start_date` are the day of creation (migration 0350 filled older ones); `created_by` is the caller's email. A project can only be added under an `is_internal` account. Internal account names are unique among live internal accounts (partial index `account_internal_name_uq`, migration 0343, backing the friendlier check in `createAccountQuery`; a race maps to the same 409), and Salesforce's link-by-number step skips `is_internal` rows.

- **Own routes, no flag:** the CSM portal adds, removes and re-roles internal people through `POST /projects/{id}/internal-contacts`, `.../internal-contacts/remove` and `.../internal-contacts/roles` (`InternalMemberService`, `InternalMemberHandler`). They are registered whenever there is a database, need neither `CSM_MIGRATION_PORTAL_WRITES_ENABLED` nor the Sales Entity settings, and refuse a project that has a Salesforce record with a 400, so customer onboarding is untouched. The `/contacts` routes keep their internal branch for the Customer Portal. An internal project takes only the `Portal user` and `Admin` roles on every one of these paths (invite, add, re-role; `checkInternalProjectRoles`, a 400 for any other), so Security Contact and Lead cannot be given there even by a direct API call.
- **Who can be invited:** `Invite` on such a project (`inviteInternalUser`, `InternalMembershipRepository`) accepts an address in one of the domains in `metadata` key `internal_invitation_allowed_domains` (comma-separated, migration 0329, audited; read per invite, so an admin changes it without a deploy); anything else is a 400. The user is the one whose `user_name` is the address, else the one holding it as an email (more than one at either step is a 409), else it is created (an existing one is left as it is, and an integration user is refused; a contact already on the address under another user is a 409) and given the `internal` role at invite time, never removed when the membership is deactivated (it is the domain allow-list that vouches for the person, as for `CreateUser`), `account_contact` (no `sf_id`, the table needs one) and `project_contact` (+ groups) are written `REGISTERED` at once (the person already has an account, so there is no invitation to accept). A user who was deactivated on purpose (`is_active = FALSE`) is refused with a 400 until reactivated through user management: adding never reactivates anyone, and nothing goes to Salesforce. The `project_contact.invited` event is still published, now with `isInternalMember: true` (set by the internal-invite path, which runs only when `account.is_internal`) and `projectId`, with the user's stored first and last name (an existing user keeps their own, so the email greets them by name, not by the address prefix), so csm-notification-service skips the Asgardeo step and sends an "added to the project" email linking to the project in the Customer Portal; it is keyed by `domain.InternalMembershipKey` (`CSM_INTERNAL-<project_contact id>`) because the consumer needs a membership id and only checks it is non-empty and equals the entity id; the same key is used for its onboarding steps.
- **Deployed products:** an Internal App Support project takes only `INTERNAL_APP` products and those go nowhere else; `versionId` is empty for them and required for every other product (`checkDeployedProductRules`), except a `SERVICE` (cloud) product in a `Cloud Support` or `Cloud Evaluation Support` project (`domain.CloudProjectTypeNames`, matched exactly on `project_type.name`), where it is optional and, when sent, must still belong to the product. Nothing else is newly refused: a `SERVICE` product elsewhere and a `SOFTWARE` product in a cloud project stay valid with a version, because both exist in synced data and the CSM portal's picker is what steers staff away from them. A project counts as internal by its account's `is_internal`, not its type name. The type has both `has_deployment_*_access` flags off (migration 0328), so the Customer Portal hides them. The flags are only returned as project features; no write endpoint checks them.
- **Registration and resend:** `POST /users/me/memberships/register` first runs `RegisterInternalMemberships`, one `UPDATE ... RETURNING` that now only catches contacts added before people were registered on being added: it moves the caller's INVITED / RE-INVITED contacts on such projects to `REGISTERED` (matched on email, case-insensitively), records the `REGISTRATION` step and publishes `project_contact.registered` (Welcome email), both keyed by `InternalMembershipKey` and best effort. It touches no Salesforce and runs even when the person has no Salesforce membership; the route's existing switches (`CSM_MIGRATION_MEMBERSHIP_REGISTRATION_ENABLED` and the Salesforce clients it is gated on) still decide whether it is registered at all. Resend publishes the invited event with the same key and skips the Salesforce-id checks.
- **Update roles, deactivate and the dry run** (`UpdateRoles`, `Deactivate`, `ValidateInvitation`) take the same branch (`isInternalProject`): the groups are replaced or the contact set `DEACTIVATED` in this database (`SetInternalMemberGroups`, `DeactivateInternalMember`), nothing goes to Salesforce, and an unknown address is a 404. Admin on an internal project is the project's `Admin` group alone: no internal write grants or revokes the account-level `customer_admin` (it has no project column, so it would make the person an admin of every project), and `syncDerivedAdminRole` ignores memberships on internal-only projects so a Salesforce write never turns that group into the global role either (no migration removes a role already granted that way; an admin removes it by hand). The Customer Portal backend already lets a project `ADMIN` manage that project's contacts, and its Settings page shows user management to the caller's own project Admin. The dry run applies the domain and existing-contact rules and writes nothing. A REGISTERED member of an internal project in its Admin group (`InternalMembershipRepository.IsProjectAdmin`) may write that project's contacts (`authorizeMembershipWrite`) without any global role, and on such a project a global `customer_admin`/`partner_admin` does not count without it (the Customer Portal backend and Settings page apply the same rule); other projects still need `customer_admin`/`partner_admin`.
- **Account names:** `POST /accounts` refuses a name another internal account already has (ignoring case and surrounding spaces) with a 409, checked in the INSERT itself and not by a constraint (the database stays free to hold duplicates, e.g. from Salesforce); two requests at the same instant can still both pass. The account search takes `internalOnly` (`is_internal`) so the portal can list just these accounts.
- **Request limits:** `isCsIntegrationUser: true` on an invite is a 400. A project key clash is a 409 only for the `project_key_key` constraint; account `name` and project `name` limits count characters (VARCHAR(255)).

## GET /projects/{id} and POST /projects/search were missing most of a project's own fields

Found by diffing the Postgres and ServiceNow customer-portal responses field-for-field
(HAR capture comparison) against the real customer-portal-backend traffic: `GetProjectByID`
never selected most of `ProjectDetailsView`'s own fields, even though every one of them has a
real Postgres column (migration 0014) -- `account.ownerEmail`/`technicalOwnerEmail`,
`closureState`, `onboardingStatus`, `goLivePlanDate`, `onboardingExpiryDate`, and all six
query/onboarding-hours balances (`totalQueryHours`, `consumedQueryHours`, `remainingQueryHours`,
`totalOnboardingHours`, `consumedOnboardingHours`, `remainingOnboardingHours`) all came back as
their zero value regardless of what was actually stored. Fixed by extending `GetProjectByID`'s
query and scan:
- `mgr`/`tow` are two new `LEFT JOIN "user"` aliases resolving `account.account_manager_id`/
  `technical_owner_id` to `.email` -- the same two FKs `account_repo.go`'s own
  `accountSelectColumns` already resolves for `GET /accounts/{id}`, reused here under the same
  alias names. `TechnicalOwnerEmail`'s mapping is exact (the column is literally named
  `technical_owner_id`); `OwnerEmail` is inferred as `account_manager_id` -- the account's other
  named "owner" role, and the one ServiceNow's own project payload pairs with
  `technicalOwnerEmail` the same way. Revisit if that pairing turns out to be wrong.
- `wso2_closure_state`/`onboarding_status`/`onboarding_go_live_date`/`onboarding_go_live_plan_date`/
  `onboarding_expiry_date` scan straight into `ProjectDetailsView`'s already-pointer fields --
  no local var needed, same NULL-tolerance as every other optional column here.
- The six query/onboarding-hours balances are stored as `INTERVAL`, not a plain number;
  `EXTRACT(EPOCH FROM ...) / 3600.0` converts to hours in SQL (matching
  `project_case_stats_repo.go`'s existing `EXTRACT(EPOCH ...)` convention for a duration column)
  and scans directly into the matching `*float64` field -- a NULL interval extracts to a NULL
  numeric, preserving "not tracked" instead of becoming a fabricated `0`.

`ProjectClosureFields.ClosureState`'s own doc comment used to say "(ServiceNow data source only)"
-- stale even before this fix, since `project.wso2_closure_state` was always a real column; only
the query never read it. Corrected.

`POST /projects/search` had the same gap for `closureState` specifically, but through a second,
independent bug on top of the first: `project_repo.go`'s `SearchProjects` query never selected
`wso2_closure_state` at all (so `domain.Project` had nowhere to put it), **and**
`project_service.go`'s `domain.Project` -> `domain.ProjectView` mapping didn't copy the field
across even after it was added to the repo type -- the same shape of bug this file's own
`StartDate` fix (see "SearchProjects crashed..." below) already hit once for a different field on
this exact mapping. Both had to be fixed together: `domain.Project` gained a `ClosureState *string`
field, the repo query now selects `p.wso2_closure_state::TEXT`, and the service layer's
`ProjectView` construction now sets `ProjectClosureFields: domain.ProjectClosureFields{ClosureState: p.ClosureState}`.

Two things intentionally left untouched by this same audit, not code bugs:
- `GET /projects/{id}/features`' `acceptedSeverityValues`/`has*Access` flags being empty on some
  environments is a **migration data-backfill gap, not a code bug** -- confirmed live: migration
  000085's `ADD COLUMN`s exist, but its `UPDATE ... WHERE name = '<project type>'` backfill never
  ran, because that environment's schema is owned by a separate sync tool (its own
  `csm_migration_*` tracking tables, an entirely different numbering/naming scheme) that mirrors
  column shape but has no way to replicate entity-service's own custom seed-data logic embedded in
  a migration file. Redeploying entity-service will not fix this on its own; the backfill has to be
  run directly against that environment.
- `GET /projects/{id}/filters`' `severityBasedAllocationTime` has no real Postgres source and was
  deliberately not derived from `sla_policy` (migration 0136 and its ServiceNow-synced rows) as a
  substitute -- checked directly against real data, and none of that table's `RESPONSE`-target
  durations match the actual per-severity minutes a real project's filters response returns, so
  synthesizing a value from it would risk returning a plausible-looking but wrong number. This
  stays an explicit TODO (see `project_metadata_service.go`'s own comment) rather than a fix.

## PATCH /projects/{id}: closureState is a direct admin override

`project.wso2_closure_state` was, until now, always derived — recomputed via `wso2ClosureStateRule`
from the three sub-state fields (`endDateClosureState`/`invoiceDueDateClosureState`/
`complianceViolationClosureState`) whenever a PATCH touched any of them (see `updateProjectTx`).
`domain.ProjectUpdateRequest` gained a fourth, independent field, `ClosureState *string
json:"closureState,omitempty"`, letting a caller set the overall status directly to one of
`wso2_closure_state_enum`'s five values (`OPEN`/`READ_ONLY`/`CLOSED`/`RESTRICTED`/`SUSPENDED`,
validated the same case/whitespace-tolerant way the three sub-state fields already are --
`wso2ClosureStateLabels`, `validateClosureFields`) — this is what backs the CSM Portal's "admin can
set a project's closure state directly" feature.

- **Applied in `updateProjectTx` *after* the sub-state recompute**, so a request naming both (rare,
  not rejected) leaves the caller's own explicit value in place rather than whatever the three
  sub-states would otherwise derive -- the plain `UPDATE project SET wso2_closure_state =
  $2::wso2_closure_state_enum WHERE id = $1` runs unconditionally whenever `req.ClosureState != nil`,
  independent of (and after) the existing `IF any sub-state set THEN recompute` block.
- **A deliberately simple, documented-caveat mechanism, not a tracked override** -- no new column
  records that a value was set manually rather than derived. The accepted trade-off: a LATER PATCH
  that touches any of the three sub-state fields recomputes `wso2_closure_state` from them again,
  silently overwriting the override with no memory that one was ever set. Chosen over a
  tracking-column design specifically because this endpoint has no production traffic pattern yet
  that depends on surviving a sub-state write afterward -- the same "don't build for a regression
  that doesn't exist yet" judgment call this file's own usage-metrics fix made earlier (see "Instances
  and usage tracking" above).
- **`hasStoredProjectFields` includes `ClosureState`**, so a request naming only it is recognized
  as having something to write (previously it hit the "at least one field must be provided" error).
- **No admin-only enforcement at this layer.** Same posture as every other field on this request:
  entity-service only authorizes the caller against the project itself (`authorizeProject`); which
  *human roles* may set `closureState` specifically is enforced entirely in `apps/csm-portal/backend`
  (see that repo's own `CLAUDE.md`), the established "narrow a shared endpoint in-handler" pattern
  this codebase already uses for `PermCreateAnnouncement`/Security Center rather than re-gating the
  whole route (which other fields on this same PATCH, like `hasAgent`, still need `cs_engineer` to
  reach).

## GetProjectByID 404'd on any project with no linked account

Found in the same audit pass as the SearchProjects fix below, by explicitly
testing a project confirmed to have `account_id IS NULL` (not just spot
checking one that had an account, which the first pass over this endpoint
missed). `GetProjectByID`'s `JOIN account a ON p.account_id = a.id` was an
INNER JOIN, so a project with no linked account produced zero rows and came
back as `&apierror.NotFoundError{Msg: "project not found"}` even though the
project genuinely exists -- confirmed live against one of the 14 (of 1956)
such projects. Same class of false-404 `GetCaseByID` already had for its own
optional joins (see "Case-like work_item types" history above) before that
was fixed. Fixed the same way: `JOIN` -> `LEFT JOIN`, with `a.id`/`a.name`
scanned into nullable locals and left as `ProjectAccountRef`'s zero value
(`""`, not fabricated) when no account matched -- `Account` stays a required,
always-present object on the wire (`ProjectDetailsView.Account` has no
`omitempty` and no doc comment claiming otherwise), just with empty fields,
rather than changing the JSON contract to nullable. `ActivationDate`/`Region`
already tolerated a LEFT JOIN's NULLs without any change, since
`ProjectAccountRef` already types them as pointers.

## SearchProjects crashed on any page containing a NULL start_date/end_date/account_id

Found while auditing whether `GetProjectByID`/`SearchProjects` still work
correctly. `project.start_date`/`end_date`/`account_id` (migration 0014)
are all nullable, but `domain.Project` (the internal repository<->service
handoff type `SearchProjects` uses -- never serialized directly; `ProjectView`
is what actually reaches a caller) had non-pointer `time.Time`/`string`
fields for them, so `project_repo.go`'s scan failed with `cannot scan NULL
into *time.Time` the moment any of the 13-14 (of 1956) rows with a NULL date
reached the query -- confirmed live, and this wasn't a rare edge case: the
very first unfiltered page (most-recently-created projects first) already
contained one. Fixed by making `Project.AccountID`/`StartDate`/`EndDate`
pointers, matching `ProjectDetailsView`'s own already-pointer `StartDate`/
`EndDate` (which already carries a doc comment for exactly this
"may legitimately be unset" reality). Also fixed a second, smaller
gap found in the same pass: `project_service.go`'s mapping into `ProjectView`
never set `StartDate` at all (only `EndDate`), even though `ProjectView.
StartDate` is a real, already-documented field -- both now pass through
directly rather than being re-boxed through a local copy. `ProjectView.
Account` stays `nil`: a deliberate scope boundary, not a bug. Verified by paging through
all 1956 projects (every NULL row included) with no error afterward.

## SearchProjects silently dropped GoLiveDate -- only GetProjectByID selected it

`project.onboarding_go_live_date` was selected by `GetProjectByID`'s own
query but not by `SearchProjects`'s -- the same class of "two independently-
written queries against the same table can drift in which columns they
SELECT" gap this file's own `ClosureState`/`StartDate` history already
covers. Found by a caller that needs to know whether a project has gone
live when searching by account rather than fetching one project at a time
(`apps/csm-portal/backend`'s customer-health `hasNoGoLive` risk flag -- see
that repo's own `CLAUDE.md`). Fixed across all three layers: `domain.Project` and
`domain.ProjectView` both gained a `GoLiveDate *time.Time` field,
`project_repo.go`'s `SearchProjects` query now selects
`p.onboarding_go_live_date` alongside `p.onboarding_status`, and
`project_service.go`'s `domain.Project` -> `domain.ProjectView` mapping
copies it across (`TestSearchProjects_GoLiveDateReachesResponse` pins this
last step specifically, the same way `TestSearchProjects_ClosureStateReachesResponse`
already does for `ClosureState`). On the wire, `ProjectView.GoLiveDate`
marshals as a full RFC3339 timestamp -- a different format from
`AccountView.ActivationDate`'s plain `YYYY-MM-DD` (see `dateOnlyOrNil` in
`account_service.go`), so a caller reading both needs two different
`time.Parse` layouts.

## project.number, the three sf_id columns, and project's secret fields have no Go code yet, deliberately

Migrations 000075-000077 add `project.primary_secret_key`/`secondary_secret_key`/
`license_secrets`, `sf_id` on `account_contact`/`project_contact`/`"user"`, and
`project.number` -- schema only, no repository/service/handler/route wiring, and
that gap was checked deliberately rather than left as an oversight:

- **`project.number` mirrors `account.number`'s own precedent, including the
  "never read back" part.** `account.number` is written by `UpsertFromSalesforce`
  (`account_repo.go`) but not selected by any query, not on `AccountRow`, and not
  on `AccountView`/`AccountDetail` -- it exists purely so the Salesforce upsert has
  somewhere to put the value. `project.number`'s own migration comment says it
  follows that exact precedent, so it stays unexposed the same way until something
  needs it.
- **No code in this repo writes `project`, `account_contact`, `project_contact` or
  `"user"` rows at all** (confirmed: no `INSERT`/`UPDATE` against any of the four
  outside `UpsertFromSalesforce`, which only touches `account`). The real-time
  Salesforce sync only handles `Customer`/`account` events
  (`salesforce_event_service.go`, `internal/salesentity`) -- there is no
  project/contact/user event handler to extend, so the three new `sf_id` columns
  have no producer yet. The migration's own comment says as much for `"user"`: "has
  no mapping populating it yet."
- **`AccountContact`/`ProjectContact` expose no row-level identifier at all today**
  (`ProjectContact.ID` is the linked *user's* id, not `project_contact.id`) --
  contacts are always nested search results, never fetched by their own id, so
  there is no existing shape to add `sfId` to without inventing one.
- **The three secret columns hold credential material.** Nothing in this API
  exposes a secret today, and adding one without being asked would be a real
  security decision, not a schema follow-up -- left alone entirely.
- **The `work_item_activity.updated_on`/`updated_by` columns these migrations also
  drop are not selected anywhere** (`case_repo.go`/`incident_repo.go` only read
  `id`/`created_on`/`user_email`/`field_name`/`old_value`/`new_value`), so removing
  them needed no code change either.

## Project list counts on `POST /search`

The customer portal's project list (the table behind "View more", and the project results of its search box) shows **Action Required**, **Outstanding** and **Active Chats** for each project. They used to be hard-coded to 0 (`activeChatsCount` / `actionRequiredCount` / `outstandingCount`
on `GlobalSearchProject`, left as a TODO), so every project read 0 in all three.

`globalService.fillProjectActivityCounts` now fills them for the page of projects a search returns, from
`GlobalSearchRepository.ProjectActivityCounts`: three grouped queries for the whole page (not three per
project), run concurrently, through `Scoped` with the caller's identity (the same scope the search itself
used). They are the numbers the project's own dashboard shows, from the same state groupings, so the two
cannot drift:

| Count | Made of | States (the project stats constants, passed in) |
|---|---|---|
| Outstanding | cases, service requests, engagements, security report analyses + change requests | cases: every state **but `CLOSED`**, an item with no state of its own type left out (`caseStateClosed`; the dashboard tile's rule, `projectCaseStatsService`; see "Cards count what their lists show"); change requests `crOutstandingStatesFor(scope)` (a customer's Authorize counts, and so does a staff user's on the customer portal; staff anywhere else do not) |
| Action Required | the same items waiting on the customer | `caseStatsActionRequiredStates` (Awaiting Info, Solution Proposed); change requests Customer Approval, Customer Review |
| Active Chats | conversations | `conversationActiveStates` (OPEN, ACTIVE) |

- **Outstanding is "not closed", not "in an open state".** A state added to the enum is outstanding without
  being listed anywhere. It counts only an item that has a state **of its own type** (below), the same
  definition as the dashboard's Outstanding tile (`GET /projects/{id}/stats/cases`). Until an earlier fix this
  line said the opposite (a state-less item counted, to match the tile, which then read higher than the list
  behind it); the tile, the dashboard chart, the Support card and this list now all leave it out.
- **Announcements are not counted**, as on the dashboard (its tiles combine case, service request,
  engagement and security report analysis only).
- **Change requests apply the customer visibility rule** (`CRVisibility.andClause`, see "Customer visibility
  and the cutover"): a customer's row counts only the change requests they may see, exactly as the stat
  cards do. `NewGlobalSearchRepository` therefore takes the `CRVisibility` like `NewProjectStatsRepository`
  does, wired in `routes.go`. The new query touches `change_request`, so it also has to pass
  `TestChangeRequestVisibilityLint_*`.
- **A failed count never fails the search.** The service logs a warning and leaves the three at 0: the list is
  the portal's way into a project. That makes a failure look like a real zero, so look for the
  `global search: project counts degraded to zero` warning before trusting a column of zeros.
- **Not narrowed by the caller's role.** The dashboard also drops a type the user's role cannot use
  (`hasSR`, `hasCR`, ...), which is not known per project here, so a user without access to a type still has
  its items in the list's totals.
- **Cost, and the narrowing for callers on many projects.** Only the customer portal calls `POST /search` (the
  CSM portal does not), so staff are unaffected, and the queries are over the page's projects only. Measured on
  a staging-like copy (409k work items) as the non-superuser application role: staff, a page of 50 of the
  heaviest projects ~31 ms; a customer on 3-4 projects 10-75 ms. Every row-level-security policy re-parses
  `app.viewer_project_ids` (the viewer's whole project list) into a `uuid[]` for each row it checks, so the cost
  per item grows with the length of that list: a synthetic customer registered on the 50 heaviest projects took
  ~300-360 ms for a page of 10, ~350-380 ms for 25 and ~430-470 ms for 50 when nothing was done about it.
  `ProjectActivityCounts` therefore serves a **non-staff caller registered on more than 10 projects
  (`projectActivityChunkSize`) in chunks of 10 projects, each in its own `Scoped` transaction whose
  `app.viewer_project_ids` is first narrowed to the chunk** (`narrowViewerProjectIDsSQL`). Same customer after:
  page of 10 ~115 ms, 25 ~160 ms, 50 ~240 ms. Everyone else (staff, a customer on 10 projects or fewer) takes
  the single-statement path exactly as before.
  **This does not weaken row-level security**, and the tests are built to prove it rather than assume it:
  the narrowing is an *intersection computed in the database* with the list `Scoped` established one statement
  earlier in the same transaction (from `project_contact`, `REGISTERED`), so it can only remove projects from
  what the policies let through, never add one, and nothing caller-supplied is trusted as membership
  (`scope.ProjectIDs` only decides whether narrowing is worth doing); it is `set_config(..., true)`, so it
  reverts at commit and cannot reach another statement on the connection; policies, `Scoped`, `runSearch` and
  every other repository are untouched; an internal caller's list is `{}` and is never narrowed. For the rows
  the query asks for, the result is identical to the un-narrowed one (checked against the dashboard's own
  repositories for all 50 projects: 0 mismatches). Mutation-checked: making the narrowing widen, or making it
  session-level, each fails `TestProjectActivityCountsIntegration`.
- **The list's CSV/PDF export** used to read `POST /projects/search`, whose response has no
  `actionRequiredCount` / `outstandingCount` / `activeChatsCount` (the customer portal backend maps only
  `activeCasesCount`), so every exported row said 0. `fetchAllProjectsForExport` (customer portal webapp,
  `projectsExport.ts`) now reads `POST /search` (projects only), the request the Projects tables themselves use,
  for the user's, the partner's and the Projects-page exports alike. The status column keeps its old format
  (`Open`, `Read Only`, `Pending Notified`): `POST /search` returns the raw lowercase value, the endpoint the
  export used to read title-cased it, so the export does the same. **Still on `POST /projects/search`**: the
  home page's project card grid and `ProjectListTable`, which `ProjectHub` shows only for a non-partner user with
  one project or whose projects are all suspended (everyone else gets `UserGlobalSearch` / `PartnerGlobalSearch`,
  which read `POST /search`), so they still show their placeholder / 0; a separate, rarely reached gap.
- **A request that runs out of time during the counts fails**, like the search itself would, instead of
  answering 200 with zeros (`fillProjectActivityCounts` returns the context's error; only a lookup failure that
  is not the request ending degrades to zero).
- Tests: `TestGlobalSearch_*Count*` (service: the states handed over, per caller, not asked for a cases-only
  search, a failure leaves the list intact, a request that ends during the lookup fails), `TestProjectActivityCountsIntegration` (real Postgres, run as the
  non-superuser application role and as a superuser; `CASE_STATS_TEST_DSN`: staff and customer callers,
  strict and legacy change request visibility, announcements excluded, an item with no state of its own type (none at all, or an engagement's row under a CASE) left out,
  another customer's project, the search's own ids keying the result, and a partner on 12 projects: chunked and
  narrowed gives the same numbers as un-narrowed, a project they are not a member of stays at zero even inside a
  chunk of members, and the narrowed list does not outlive the call on a reused connection). The webapp's export:
  `projectsExport.test.ts`.

## Cards count what their lists show

The customer portal's dashboard and Support cards (Outstanding, Closed (Last 30d), Active Chats) each link to a
list and a customer compares the two. They are built from different code (the stats repositories for the card,
`SearchCases` / `SearchConversations` with the filters the portal sends for the list), and on a Managed Cloud
project of the dev database (Customer 3 Project) they disagreed three ways: Outstanding 602 against 578, Closed
(Last 30d) 30 against 23, Active Chats 0 against 281.

- **State of its own type: `caseLikeOwnStateColumn`.** A list filtered by state matches each type in its own
  extension table (`caseLikeStateLookupTables`), while `caseLikeStateColumn` COALESCEs the five tables. Synced data
  has work items the two read differently: 830 of 11,977 `CASE` rows have a state in no extension table at all, 63 are typed
  `CASE` with a state only in another type's table (on dev, the 24 behind the 602 / 578 gap: 21 and 3). Neither shows in
  any list filtered by state, so every count a card shows reads the state through `caseLikeOwnStateColumn`:
  `StateSeverityCounts`, `StateEngagementTypeCounts`, `ResolvedBuckets` (`projectCaseStatsRepo`), `OutstandingCounts`
  (`GET /projects/{id}/stats`' per-type counts) and `ProjectActivityCounts` (the project list). Such a row comes back
  with an empty `State`; `projectCaseStatsService` keeps it in `totalCount` and leaves it out of
  `activeCount` / `outstandingCount` (`State != "" && != CLOSED`), so the dashboard's Outstanding card, its
  Outstanding Support Cases chart (which has always skipped it: no severity) and the list agree. Not changed:
  `ClosedByCreatedWindow` (a change-rate figure with no list) and `SLAStatusInputs`.
- **`closedOn` filter reads the extension table of the item's own type.** `buildCaseSearchWhere` used to match
  `"case".closed_on` only, so the Closed (Last 30d) list never found a closed service request or engagement although
  the card (`ResolvedBuckets`) counts them. Both now use `caseLikeOwnClosedOnColumn` (the closure time of the table
  of `wi.type`, like `caseLikeOwnStateColumn`), so a CASE-typed item whose only extension row is an engagement's does
  not match on the engagement's date. `GetCaseByID` keeps `caseLikeClosedOnColumn` (it shows whatever closure time
  the item has). `resolvedOn`
  is still `"case".resolved_on` only (nothing links a card to it). Same plan cost as before on the staging-like copy
  (the extension joins were already in the query): 55-69 ms for the heaviest project's closed-in-30-days count,
  either way.
- **Change requests for staff on the customer portal.** `crOutstandingStatesFor` counts Authorize as outstanding for
  a customer only, but the customer portal's change request list shows Authorize to a staff user as well, so a staff
  account saw 7 on the Outstanding card and 16 in the list. `AccessScope.ViaCustomerPortal` (set in `ResolveScope` for
  the customer portal backend's client id, whoever the user is; the data scope is unchanged) makes the card count
  Authorize for staff on that path too. Staff on the CSM portal, and machine clients, keep the plain grouping.
  Without `CUSTOMER_PORTAL_BACKEND_CLIENT_ID` configured the flag is never set (no change). Tests:
  `TestAccessService_ResolveScope_ViaCustomerPortal`,
  `TestProjectChangeRequestStats_AuthorizeIsOutstandingForStaffOnTheCustomerPortal`.
- **Test:** `TestCardsAgreeWithTheirListsIntegration` (real Postgres, `CASE_STATS_TEST_DSN`) seeds the three kinds of
  row and asserts card = list for case, service request and engagement; against the old code it fails on all three.
  `TestGetProjectCaseStats_RowsWithoutAStateAreNotOutstanding` is the service half.
- **Active Chats** is the customer portal backend's: it read the Active count by ServiceNow's numeric id out of a
  state breakdown whose ids are raw enum labels, so the card was absent/0 (see
  `apps/customer-portal/backend/CLAUDE.md`). entity-service's `activeCount` here is Open + Active; the portal
  card and its list use the Active state alone.
- **Resolved via Chat (Last 30d) is really 30 days.** A conversation has no resolved-on column, so "resolved in the
  last 30 days" is state `RESOLVED` and `work_item.updated_on` within 30 days (a resolved chat is rarely touched
  again). The card is `ProjectConversationStatsResponse.ResolvedPastThirtyDays` (`ResolvedConversationsPastThirtyDays`,
  a pointer, absent on older builds, where the portal backend falls back to the
  Resolved entry of `stateCount`, which has no period). The list is `SearchConversations` with
  `filters.startUpdatedDate` / `endUpdatedDate` (inclusive; an end before the start is a 400). The customer portal's list sends only the start. Test:
  `TestConversationResolvedWindowIntegration`.
- **Deploy:** entity-service first (card counts, the closed-date filter, the 30-day figure and filter), then the
  customer portal backend (Active Chats, Resolved via Chat), then the webapp (the list's window). Entity-service
  rejects unknown request fields, so the backend must not go out before it. No migration.

## SearchProjects crashed on any page containing a NULL project.sf_id

Reported live: `POST /projects/search` failing with `cannot scan NULL into
*string`. `project.sf_id` is declared `NOT NULL` (migration 0014), but that
constraint turned out not to be actually enforced against real data — the
same class of gap `CaseView.InternalID`'s own doc comment describes for
`wso2_id`, and `SearchDeployments`'s for `deployment.type` (see that section
above) — and `project_repo.go`'s `SearchProjects` scanned the column straight
into `domain.Project.SfID` (a required, non-pointer field). Fixed the same
way as those: the wire contract stays a required string, only the scan side
changes — `p.sf_id` now scans into a `*string` local, defaulted to `""` when
NULL, rather than widening `Project.SfID` to `*string` and touching every
other reader of it. `GetProjectDetails`'s own `sf_id` scan (a separate query,
a separate endpoint) was not touched -- not reported broken, so left alone
rather than fixed speculatively.
