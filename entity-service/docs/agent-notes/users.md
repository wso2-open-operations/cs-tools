# Users

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Fixing user_repo.go's NULL-scan crash and user_type-casing bug

`POST /users/search` failed on every call whose results included a user with
no `first_name` set: `scanUser` scanned `"user".first_name`/`last_name`
(both nullable, migration 0002) directly into `domain.User`'s required
(non-pointer) `FirstName`/`LastName` string fields — pgx v5 can't scan `NULL`
into a plain `*string` destination. `email` (also nullable on `"user"`) had
the same latent bug, not yet hit in production but certain to fail the same
way. Fixed by scanning all three into intermediate `*string` vars and
`stringOrEmpty(...)`-defaulting them, same pattern as every other nullable
column fix in this file.

**`user_type` had a casing/mapping bug on top of the same NULL-scan risk**:
`user_type_enum`'s real labels (migration 0011) are `SYSTEM`/`INTERNAL`/
`EXTERNAL`/`NOT_AVAILABLE`, scanned directly into `domain.UserType` (whose
values are lowercase `internal`/`customer`/`system`/`external`) with no
translation at all — never exercised before because `user_type` was
previously always `NULL` in practice or never appeared in a search result
that got fully inspected. `userTypeFromEnum` now maps `EXTERNAL` to
`UserTypeCustomer` specifically, not `UserTypeExternal` — see
`UserTypeExternal`'s own doc comment: "the postgres source emits customer,
ServiceNow emits external" for the same underlying concept (confirmed
against `recompute_user_type`'s trigger logic, migration 0011: `EXTERNAL`
is derived from `external`/`partner`/`customer`/... roles). `NOT_AVAILABLE`
(the trigger's fallback for a user with no matching role at all) has no
domain equivalent and is left `""` — same as a `NULL` `user_type` — rather
than inventing a fifth `UserType` value nothing else expects.

## POST /users/search sortBy

`userService.SearchUsers` accepts the `sortBy` the OpenAPI contract advertises
(`name`/`createdOn`/`updatedOn`; the CSM users page always sends `name`/`asc`).
It validates the field/order (`validUserSortField`/`validUserSortOrder`) and
`userOrderBy` maps them to fixed SQL expressions (never request text). `name`
orders on `LOWER(COALESCE(NULLIF(name,''), first + last, user_name))` because
`"user".name` is empty for a few synced rows (5 of 2,937 in staging); `u.id` is
always the last tie-break so pages are stable. No `sortBy` keeps newest-first.

## POST /users/search active filter

`userRepo.SearchUsers` filters on `"user".is_active` (the case detail page's Time
Tracking tab sends `{roleIds: ["timecard_approver"], active: true}` to only offer active
approvers):
`active: true` matches `is_active IS NULL OR is_active = TRUE` (a NULL row
counts as active, the same convention `AccessService.ResolveScope` already
uses for this exact column), `active: false` matches `is_active = FALSE`
strictly — a row with no `is_active` recorded at all is not known to be
inactive, so it must not satisfy that filter.

## POST /users/search userIds/groupIds/groupNames filters

_Superseded for `groupIds`: it now matches `group_member.group_id`, and the separate `teamIds` filter matches `team_member.team_id`. The current description is the `POST /users/search` paragraph in [Case-like work_item types, GetMe roles/groups, and groups](case-creation-and-detail.md#case-like-work_item-types-getme-rolesgroups-and-groups)._

`userRepo.SearchUsers` filters on `userIds`, `groupIds` and `groupNames`:
- `userIds` — `u.id = ANY($n::uuid[])`.
- `groupIds` — `EXISTS (SELECT 1 FROM team_member tm WHERE tm.user_id = u.id
  AND tm.team_id = ANY($n::uuid[]))` (migration 0033, the same table
  `GetUserGroups` reads).
- `groupNames` — the same `EXISTS` joined to `team` on `t.id = tm.team_id`,
  matching `t.name = ANY($n::text[])` instead of the id; kept alongside
  `groupIds` because callers' team registries are keyed by name (ids differ
  per environment and not every configured team has one).

`userService.SearchUsers` still validates `userIds`/`groupIds` as UUIDs
(`validateUUIDs`) before they reach the repository.

## POST /users/search roleIds silently matched nothing for a namespaced role name

Reported live: the Time Tracking tab's approver search
(`{roleIds: ["timecard_approver"], active: true}`) came back empty (not a 400
— the `active` fix above was already live) once the caller's list was scoped
to that one role. `userRepo.SearchUsers`'s `roleIds` predicate did an exact
`r.name = ANY(...)` match, but the synced `role.name` value carries a
namespace prefix for at least some roles (`sn_customerservice.
timecard_approver`, not the bare `timecard_approver` a caller sends — see the
CSM webapp's own `ResponsiveRoleChips.tsx`'s `ROLE_CATALOGUE_ALIASES`, which
exists purely to strip this same prefix back off for *display*; there was no
equivalent normalization for *searching*). Fixed by also matching on the
suffix after the last `.` (`regexp_replace(r.name, '^.*\.', '')`), so a filter
value matches whether the stored name is bare or namespaced — purely
additive: it can never match less than a plain `r.name = ANY(...)` did before.

## POST /users/search returns each user's roles

The Postgres `User` had no roles, so the CSM users page showed none even though
`user_role` holds them (2,803 of 2,937 staging users have at least one).
`userRepo.SearchUsers` now calls `attachRoles`, which reads the roles for the
whole page in **one** query (`user_role` joined to `role`), not one per user, and
`domain.User.Roles` is always non-nil (`[]` when none) in a search result. Other
lookups (`GetUserByEmail`) leave it nil. Two things worth knowing:
- `user_role` has **no unique constraint** on `(user_id, role_id)` and staging holds
  113 duplicated pairs (111 users), so the queries use `DISTINCT`; without it a
  user would show `["admin", "admin"]`. `GetUserRoles` (used by `GET /users/me`)
  got the same `DISTINCT`.

## POST /users/by-ids failed the whole batch on one non-UUID id

Reported live: the staff portal's Knowledge page called `POST /users/by-ids` to
resolve author names and got a 500 ("Failed to look up users."), so no row showed
an author. The page builds the id list from each article's `authorId` **and**
`updatedBy`, and `knowledge_article.updated_by` (migration 0044) is a free-text
`VARCHAR(255)`, not a user reference: on one page of 20 articles, 6 values were sent,
4 shaped like UUIDs, 1 like an email address and 1 a short plain string. `"user".id`
is a UUID column, so `WHERE id = ANY($1)` makes Postgres reject the whole statement
(`invalid input syntax for type uuid`, SQLSTATE 22P02) on the first value that is not
a UUID, which also drops the lookup for the valid ids in the same batch.

Fixed in `userService.GetUsersByIDs`: values that are not well-formed UUIDs
(`validate.IsUUID`, case-insensitive) are skipped before the repository is called,
and a batch with none left answers `{"users": []}` without querying. Skipping
rather than rejecting is deliberate: a value that is not a UUID can never match a
row, so the answer is the one a query would have given for an unknown id, and a 400
(what `validateUUIDs` returns for a single path or body id) would fail the page just
as the 500 did. The wire contract is unchanged (`openapi.yaml` only gained a
description), the repository is untouched, and no webapp change is needed: the
lookup tolerates whatever a caller builds its list from, and every caller of
`useUsersByIds` (the KB All, List, Admin and Review Queue pages and the article
timeline) benefits at once.

Because ids are filtered here, a free-text `updated_by` never resolves to a name; a
caller that wants to show one has to fall back to the raw value itself.

`user_service_by_ids_test.go` pins what reaches the repository (valid ids only, in
order; no query when none are valid; errors still propagate).
`user_by_ids_integration_test.go` (skipped without `CASE_STATS_TEST_DSN`) runs the
service over the real repository on a real `"user"` table; against the unfiltered
code it fails with Postgres's own `invalid input syntax for type uuid`.

## GET /users/{id}

It returns `domain.UserDetail`: the user (display name, `active`, type), `roles` (DISTINCT, see
above), `groups` (the teams from `team_member`, from which the BFF derives the
profile's team block) and, for customers only (`user_type` EXTERNAL, emitted as
`customer`), `projectAccess`.

- **`lockedOut` and per-project `notificationsEnabled` are omitted:** this schema stores
  neither, and the page shows a "Locked out: No" chip whenever `lockedOut` is present, so
  sending it would assert something unknowable. `timeZone` is a
  separate case — `"user".timezone` is a real column (see "GET/PATCH /users/me and
  the timezone column" below) — but `UserDetail` doesn't carry it today either, since
  nothing has asked for a user's timezone on this specific (by-id, not-self) profile
  read; only `GetMe`/`PatchMe` expose it so far.
- **`projectAccess`** is one row per `project_contact` invited under the user's email:
  `contactEmail` is the row's email, `contactRecordPresent` is `account_contact_id IS NOT
  NULL`, `contactRecordEmail` is the linked `account_contact.user_name` (it differs from
  the invited email on 20 of 357 staging rows), `registrationState` is the row's state, and
  `roles` come through `project_contact_group -> project_group_role -> project_role`
  (PORTAL_USER, SECURITY_CONTACT, LEAD_USER, BUSINESS_CONTACT).
- **`grantsCaseAccess` is exactly the rule `AccessService` enforces**: the contact is
  `REGISTERED` (`registeredContactState` in `access_repo.go`, shared by both). The
  The linked contact's email is not part of the rule, so it is not reported here.
- Enrichment failures are errors, not silently partial profiles (a database error is a real fault).
- Like the other user routes this does no per-caller scoping; the BFF gates it.

## GET/PATCH /users/me and the timezone column

`"user".timezone` (`VARCHAR(64) REFERENCES timezone(value)`) is a real column,
added by the sync-mirrored `0122_user_add_timezone.sql` — it was first confirmed
directly against the live database, before that migration was mirrored. The
`timezone` reference table it points at is the sync's too (see "GET /metadata and
GET /projects/{id}/metadata" above).
`"user".phone` (`VARCHAR(32)`, nullable, sync-mirrored `0141_user_add_phone.sql`) is returned
as `phone` by `GET /users/me` only, omitted when NULL: `GetUserByEmail` appends it to
`userColumns`, while the by-id and list reads do not select it. `PATCH /users/me` also writes it
(see below).
`GetMe` was already wiring `domain.User.Timezone` through to its own response
(`GetUserMeResponse.TimeZone`) before this was fixed — it just always came
back `nil`, since `userColumns`/`prefixUserColumns`/`scanUser` never selected
the column at all. Both now do.

**`PATCH /users/me`.** `UserService.PatchMe`/`UserRepository.UpdateUserProfile`
resolve the caller the exact same way `GetMe` does
(`x-user-id-token`'s email claim → `GetUserByEmail`, never a caller-supplied
id) and writing `"user".timezone` for that row alone — a user can only ever
update their own timezone through this endpoint. This service does not check the value against the
`timezone` reference table, so any non-empty value passes the service; on a database
with the sync's `0122` shape (the column REFERENCES `timezone(value)`) a value that is
not in that table is refused by the foreign key (`user_timezone_fkey`, SQLSTATE 23503)
and surfaces as a 500.
`PATCH /users/me` body is `{"timeZone"?: string, "phone"?: string|null}` . At least one field is required (else 400
`at least one of timeZone or phone is required`); an omitted or null field is left untouched
(absent and null are not distinguished, matching the existing `timeZone` convention, and
`timeZone` cannot be cleared). `phone` is whitespace-trimmed, no format check, over 32 characters
is a 400 (not a DB error), and an empty/blank value clears it to NULL. The 200 body is
`{"message", "user": {"id", "updatedBy", "updatedOn", "timeZone"?, "phone"?}}` with `timeZone`/`phone`
being the stored values after the write (omitted when NULL).

## POST /users creates a new "user" row

Before this, no code anywhere in this service wrote a `"user"` row at all — `UpsertFromSalesforce`
(`account_repo.go`) only ever touches `account`, and `project_membership_repo.go`'s own user upsert
only fires as a side effect of ingesting a Salesforce membership. `UserRepository.CreateUser`
(`user_repo.go`) is the first direct write path: `user_name` is always `lower(email)` (matching the
membership ingest's own convention), `is_active` is always `TRUE`, and `id`/`created_on`/
`updated_on` are supplied inline (`gen_random_uuid(), NOW(), NOW()`) since the column has no DB-side
default. `user_type` is never set directly — it's derived by a trigger (migration 0011) from
`is_system_user` (left unset here, so NULL/false) and role membership, the same as every other write
path in this codebase that touches `"user"`.

`roles` is optional; when supplied, `grantRoles` resolves every name against `role` (migration
000004) **before** inserting any `user_role` row — a partially-granted set on one unseeded name would
be a confusing half-success — and fails the whole request with a `ServiceUnavailableError` naming
the first bad one, the same posture `syncGlobalRoles` uses for the Salesforce membership ingest
(a role name is deployment config, not something this service validates against a fixed enum — see
`domain.UserRole`'s own doc comment). Everything happens in one transaction: a duplicate email (the
`user_name` `UNIQUE` constraint) or a missing role rolls back the insert too, never leaving an
orphaned `"user"` row with no roles.

The acting caller is resolved from `x-user-id-token` (`emailFromJWT`, the same helper `GetMe` uses)
and stamped as `created_by`/`updated_by` — this service still has no notion of "admin" itself;
restricting who may call this is `apps/csm-portal/backend`'s job (see that repo's own `CLAUDE.md`).

**`req.SystemProvisioned` overrides that actor to `domain.SystemActor` ("SYSTEM").** Found live:
`apps/csm-portal/backend`'s `ensureUserProvisioned` (its own `CLAUDE.md`, "Provisioning a `user` row
on demand") auto-creates a `"user"` row for a first-time worknote/escalation author by calling this
same `POST /users` with that caller's own forwarded `x-user-id-token` — so the row ended up
self-attributed, `created_by`/`updated_by` equal to the very email being provisioned, which reads as
though the brand-new user created their own account record. `userService.CreateUser` honors the flag
only when `AccessService.ResolveScope` resolves the caller to the one combination its
`CSMPortalBackendClientID` branch alone produces — `Unrestricted && HasInternalAccess` together with a
non-empty `ViewerEmail` (every other branch leaves at least one of the three unset or empty, see
`AccessService`'s own doc comment) — i.e. a verified call from `apps/csm-portal/backend` forwarding a
real `CSMPortalUserDomain` user token, never a caller-supplied actor override. Any other caller setting
the flag has it silently ignored and keeps the ordinary token-derived actor. The admin-facing Add User
flow (`UsersHandler.CreateUser` in that backend) never sets it, so an admin-created row still carries
the admin's own email as usual.

**`userService.CreateUser` also rejects granting an internal-resolving role to a non-`@wso2.com`
email.** `internalUserTypeRoles` (`user_service.go`, next to `emailRE`) is `["admin", "internal"]` —
the same two names `recompute_user_type`'s trigger maps to `user_type = INTERNAL` — and
`requestsInternalUserType` checks `req.Roles` against it case-insensitively before `repo.CreateUser`
runs; a match with `req.Email` not ending in `wso2EmailDomain` (`@wso2.com`, the same constant
`sn_case_service.go`'s `filterWso2Emails` already uses) is a `*apierror.ValidationError`. This is the
real enforcement boundary for that rule: `apps/csm-portal/backend`'s own `UsersHandler.CreateUser` runs
an identical, independently-maintained check for a fast 400 before ever reaching this service, but
this one is what actually protects the database — `POST /users` is this service's own route, and
nothing about role-name validation here should assume a single, trusted caller (see this file's own
note on `domain.UserRole` not being validated against a fixed enum for the same reasoning). Found live:
the CSM portal's Add User form sent no `roles` at all until it gained a type selector, so every user it
created resolved to `user_type = NOT_AVAILABLE` — checked directly against staging before this shipped
(128 such users). The type selector fixes that by granting `internal`/`external`; this check is what
stops it from being pointed at the wrong email.

**Creating an EXTERNAL-type user via `POST /users` is temporarily disabled.** `externalUserTypeRoles`
(next to `internalUserTypeRoles`) is `["external", "partner", "customer", "partner_admin",
"customer_admin"]` — every role name `recompute_user_type`'s trigger maps to `user_type = EXTERNAL` —
and `requestsExternalUserType` rejects any of them with a `*apierror.ValidationError` regardless of
email. This only affects `POST /users`: the Salesforce membership/contact ingest (its own, separate
`upsertMembershipUser`/`SalesforceContactRepository` write path, not `UserRepository.CreateUser`) is
unaffected and keeps creating external users exactly as before. `apps/csm-portal/backend`'s
`UsersHandler.CreateUser` mirrors the same check for a fast 400, and the webapp's Add User form
disables the "External" option in its type selector rather than offering a choice the backend will
reject — all three are temporary, meant to come out together once external-type creation is ready.

## Flipping an existing user to INTERNAL (`PATCH /users/{id}`'s `makeInternal` field)

`POST /users` (above) only sets `user_type` at creation time. There was no way to fix an
existing user afterward: a production user mistakenly flipped by hand (writing `"user".user_type`
directly, in a one-off SQL fix) reverts the moment any `user_role` row for that user changes,
because `user_type` is trigger-derived from role membership (`recompute_user_type`, migration
0011) and never a plain settable column — confirmed live, chasing exactly that symptom.

This is `req.MakeInternal` on the existing `UpdateUser` (`PATCH /users/{id}`), not a separate
route — a dedicated `POST /users/{id}/internalize` was the first design, dropped once it was clear
an existing endpoint could serve it the same way `PATCH /projects/{id}`'s `closureState` narrows a
shared route in-handler rather than getting its own endpoint (see that pattern's own reasoning
below). `true` grants the `internal` role and revokes every `externalSideRoles` role the user holds
(`external`/`customer`/`partner`/`customer_admin`/`partner_admin` — the same set
`recompute_user_type`'s trigger maps to `user_type = EXTERNAL`) in one transaction
(`UserRepository.MakeUserInternal`, `user_repo.go`), reusing the identical grant-and-revoke shape
`project_membership_repo.go`'s own `syncGlobalRoles` already established for a Salesforce-driven
account reclassification — just invoked directly here instead of from inside a membership upsert.
Combinable with `timeZone`/`phone` in the same call, or sent alone; `UpdateUser`'s own "at least one
field" check now accepts any of the four (`timeZone`, `phone`, `makeInternal`, `active`).

- **Restricted to a `@wso2.com` target**, the same `wso2EmailDomain` check `CreateUser`'s own
  `requestsInternalUserType` branch already enforces (see above) — an external/customer address
  must never become internal regardless of who asks.
- **`req.MakeInternal` needs a narrower gate than the rest of `UpdateUser`.** The route is
  internal-callers-only in general (`RequireInternalCaller`), but flipping a user's trust level is
  callable only by `apps/csm-portal/backend` specifically, via `requireCSMPortalBackendCaller` — the
  same pattern (and the same reasoning) as `CaseEscalationAccessService`/`portalBannerService`/
  `slaStatusService`/`caseSLARecalcService`'s own copies of this method: the caller's `ClientID`
  must equal `CSMPortalBackendClientID` *and* a forwarded `x-user-id-token` must carry a real
  signed-in person (`auth.IdentityFromContext(ctx).UserEmail`) — a pure M2M credential with no
  forwarded user is refused even from the right client id. Whether that signed-in person is a CSM
  admin is decided once, by that backend's own `PermAdmin` gate on the route; this service does not
  re-check it against a second, independently-configured role list. `UpdateUser` runs this check
  only when `req.MakeInternal` is true, so a plain timezone/phone PATCH keeps its existing,
  broader `RequireInternalCaller`-only gate.
- `PatchUserMeUpdated.UserType` carries the resulting `user_type` — read fresh after the role sync
  commits, not merely echoed back — set only when this request's `makeInternal` was true, omitted
  on every other `PATCH /users/{id}`.

## POST /users/search matches a pasted user id, and `searchQueryEmails`

When `searchQuery` is UUID-shaped, `userRepo.SearchUsers` ORs `u.id = $n::uuid` into the
username/email `ILIKE` group (the text is only bound as a uuid when `validate.IsUUID`
says it is one, so a plain query can never fail the cast). `searchQueryEmails` adds
`lower(u.email) = ANY(...)` to the same OR group, only inside a non-empty `searchQuery`.
It exists because the Asgardeo ID is not stored here: the CSM backend resolves it through
SCIM and sends the user's email. Test: `user_search_id_integration_test.go`
(`CASE_STATS_TEST_DSN`).

The `emails` filter matches the exact address. It also compares `lower(u.email)`, the
expression `idx_user_email_lower` indexes, only so that the index can serve it. Do not drop
the exact comparison: callers size their page by the number of addresses.

## Activating / deactivating a user (`PATCH /users/{id}`'s `active` field)

`req.Active` (`*bool`) sets `"user".is_active` through `UserRepository.SetUserActive`
(`updated_on`/`updated_by` stamped with the signed-in admin's email). There is no role change: the
access service already treats an explicit `is_active = FALSE` as "no scope" on the paths that resolve
the caller from their user row (`scopeForUser` -> `userTypes` skips inactive rows; `UsersByEmail` is
read per request, so no cache delay): the Customer Portal backend and direct user-token callers, once
no other active row shares the email (`user.email` is not unique and `SetUserActive` flips one row, so
another active row for the same address still grants access). **It
does not cover the CSM Portal's own staff**: `ResolveScope`'s CSM-backend branch returns
`Unrestricted` for a staff-domain email without reading `is_active`, so deactivating a staff member
does not remove their CSM Portal data access. Closing that would be a change to `ResolveScope`
(refusing only when the email has rows and all are inactive, since a staff member is provisioned on
first sign-in and an older inactive row can sit beside an active one). The user search's `active`
filter reads the column.

- **Same gate as `makeInternal`**: `requireCSMPortalBackendCaller(ctx, action)` now takes the action
  phrase for its refusal messages, and runs when either `makeInternal` or `active` is present, so a
  plain timeZone/phone PATCH keeps the broader `RequireInternalCaller` gate. The admin decision is
  the backend's `PermAdmin` check.
- **No self-deactivation**: `active: false` looks the target up first (`GetUserDetail`) and refuses
  (400) when its email equals the signed-in actor's, before anything is written, including a
  combined timeZone/phone write in the same request. An admin who deactivated themselves could not
  undo it from the portal. `active: true` needs no lookup, and a repeat of the current value
  succeeds.
- No `@wso2.com` restriction (customer contacts can be deactivated); no role or Asgardeo change, so
  the person can still sign in, they are just refused data.
- `cachedUserService.UpdateUser` invalidates the target's cached profile on an error as well as on
  success: the request can make up to three separate writes (profile, role sync, `active`), so a
  failure in a later one leaves an earlier one committed.
- `PatchUserMeUpdated.Active` carries the resulting value, set only when the request had `active`.
  Tests: `user_service_set_active_test.go`, `user_set_active_integration_test.go`
  (`CASE_STATS_TEST_DSN`).
