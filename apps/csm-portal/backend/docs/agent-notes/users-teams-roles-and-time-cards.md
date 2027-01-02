# Users, teams, role grants, internal accounts and time cards

Read when changing `/users/*` routes (phone, create, update, roles, internal flag, activation, on-demand provisioning), `/teams/*`, internal accounts, the account AI tool setting, or the time card approver and totals routes.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## The user's phone (`/users/me`)

`phoneNumber` is read from and written to the platform user record only (the entity
service's `"user".phone`), never the identity provider. `GET /users/me` returns the
record's `phone` as `phoneNumber` (omitted when the record has none), and `PATCH /users/me`
with `phoneNumber` writes it to the record through the entity service, in the same call as a
`timeZone` change when the request carries both. The phone is trimmed first; an empty or blank
one clears it. The identity provider is neither read nor
written for the phone. A user whose record has no phone shows none until they set one.
Tests: `TestGetMe`, `TestPatchMe`.

## Internal accounts (POST /accounts, POST /accounts/{id}/projects, POST /projects/{id}/contacts, POST /projects/{id}/contacts/remove, POST /projects/{id}/contacts/roles; the contact routes call entity-service's internal-contacts routes, and roles its internal-contacts/roles route)

Admin-only (`PermAdmin`) pass-throughs to entity-service, which validates and owns the rules (null `sf_id` and `isInternal` on the account, the Internal App Support type, allowed invitation domains). The body goes through unchanged, so nothing here duplicates those checks. Adding a person calls entity-service `POST /projects/{id}/internal-contacts`, and `POST /projects/{id}/contacts/remove` with `{"email"}` in the body (`RemoveProjectContact`; the address is kept out of the URL) calls `.../internal-contacts/remove`. Those upstream routes need no feature flag, never reach Salesforce and answer 400 for a project that has a Salesforce record, so an admin cannot add to a customer project here. Remove also checks the project's account is internal first (`ProjectIsInternal`) and refuses a customer project with a 400. `POST /projects/{id}/contacts/roles` with `{"email", "roles"}` (`UpdateProjectContactRoles`) replaces the person's roles the same way (email in the body, internal-project check first, at least one role required because entity-service reads an empty list as no roles); the Internal accounts page uses it for Edit, where the only choice is whether the person is also an admin (entity-service accepts only Portal user and Admin on an internal project, so Edit sends just those).

## Creating a user (POST /users)

Admin-only (`PermAdmin`, see "Access control" above) — the CSM portal's Add User UI is the one
caller. `UsersHandler.CreateUser` (`internal/handler/users.go`) validates `roles` against
`Directory.IsValidRole` (the same startup-resolved `CSM_USER_ROLES` allow-list `POST /roles/search`
serves) before forwarding a rebuilt body (see `buildEntityCreateUserBody`) carrying just
`firstName`/`lastName`/`email`/`roles` to the entity service's own `POST /users` — entity-service
deliberately does not validate role names itself (see that repo's own `domain.UserRole` doc comment),
so this is the one place that does. `roles` is optional; the Add User form's "User type" selector is
the one caller-facing use of it — it sends exactly one of `["internal"]`/`["external"]`, since
entity-service derives `user_type` from role membership rather than a plain settable column (see that
repo's own `recompute_user_type` trigger, migration 0011). "External" is currently disabled in that
selector and rejected server-side if sent anyway — see the constraint below.

A separate, unrelated field on the same request, `grantRoles`, is the Asgardeo-backed way to also put
the new user into one or more portal-permission roles (`cs_engineer`, `escalator`, ...) at creation
time — see "Granting portal roles on user creation" below for the full mechanism. It is validated and
acted on independently of `roles`/`CSM_USER_ROLES` and never reaches entity-service at all.

**`firstName`/`lastName`/phone are sourced from SCIM when the Add User form sends neither name field.**
The webapp's Add User dialog only collects an email (plus the type/portal-role selectors) — no name
fields at all. When `CreateUser` sees a request with both `firstName` and `lastName` blank, it runs a
SCIM search by `email` (`scim.Client.SearchUser`, the same call `provisionCsEngineerUser` above uses)
and fills `req.FirstName`/`req.LastName` from the result before building the entity-service request; if
SCIM has no matching user, or has one but no name on file either, the request is rejected with a 400
naming the problem (`please verify the email address` / `please provide a first or last name`) rather
than forwarding a name-less create upstream. A caller that DOES send a name (any other API consumer) is
untouched — this only fires for the email-only case, so it never overrides a caller-supplied name.
Phone is handled the same way `provisionCsEngineerUser` handles it: entity-service's `POST /users` has
no phone field, so a SCIM-sourced phone number is set with a second, best-effort `PATCH /users/{id}`
call once the create has returned the new user's id — a failed phone patch does not undo the create.
Unlike `provisionCsEngineerUser`, the created `lastName` here is **not** marked with `" Ⓦ"` — that
marker is specific to the on-demand `cs_engineer` auto-provisioning path, not the admin Add User flow.

**Constraint: an internal-type user must have a `@wso2.com` email.** Found live: the Add User form sent
no `roles` at all, so every user it created resolved to `user_type = NOT_AVAILABLE` (the trigger's
fallback for "no matching role, not a system user") — a real, existing data-quality gap (128 such users
in staging at the time this was checked), not a hypothetical one. Fixing that by wiring up a type
selector raised the obvious next risk: nothing stopped an admin from granting `internal`/`admin` (both
resolve to `user_type = INTERNAL`) to a non-WSO2 address. `requestsInternalUserType`
(`internal/handler/user_external_account.go`, next to `wso2EmailDomain`/`isWso2Email`) checks `roles`
case-insensitively against that same two-name list and rejects the request with 400 before forwarding
to entity-service if the email isn't `@wso2.com` — a fast, friendly failure. **This is not the real
enforcement boundary**: entity-service's own `userService.CreateUser` (`user_service.go`) runs the
identical check against `req.Roles`/`req.Email` and is what actually protects the database, since
`POST /users` is entity-service's own route and this backend is not its only conceivable caller. The
two lists (`internalUserTypeRoles` here, its unexported twin there) are kept in sync by hand, the same
way `wso2EmailDomain` itself already is between the two repos.

**Constraint: creating an external-type user is temporarily disabled.** `requestsExternalUserType`
(same file, `externalUserTypeRoles = ["external", "partner", "customer", "partner_admin",
"customer_admin"]` — every role name entity-service's trigger maps to `user_type = EXTERNAL`) rejects
the request with 400 regardless of email, mirroring entity-service's own identical, authoritative
check. The Add User form's type selector disables its "External" option for the same reason rather
than offering a choice the backend will reject. All three layers (here, entity-service, the webapp)
are meant to come out together once external-type creation is ready.

## Updating another user's profile (PATCH /users/{id})

Restricted to `cs_engineer` or `admin` (`PermWrite`, held by exactly those two roles — see "Access
control" above). Unlike `PATCH /users/me`, which always resolves the caller's own id from their
token, this lets one of those roles update someone else's profile by id — `timeZone`/`phone`, both
optional pointers, at least one required (`UsersHandler.UpdateUser` forwards whatever was sent
straight to entity-service's own `PATCH /users/{id}`, which applies the identical trim/length/clear
rules `PATCH /users/me` already has for `phone`). Added for the team-lead reassignment feature
below: the incident call-escalation ladder dials the lead's own phone number (`"user".phone`), so a
newly assigned lead with none on file is a silent paging gap until this is set here.

## A team's own Chat space link and lead (GET/PATCH /teams/{id}, POST /teams/{id}/lead)

Two routes on `TeamHandler`, all backed by entity-service's own `team.chat_webhook_url`/
`team_member.role` columns (see that repo's own `CLAUDE.md`):

- **`GET`/`PATCH /teams/{id}`** — view or change the team's own id/name/type and Google Chat space
  link. A single generic team resource (mirroring `GET`/`PATCH /users/{id}`) rather than a dedicated
  `/teams/{id}/chat-webhook` route — `chatWebhookUrl` is the only settable field today, but a second
  one later is a new field on the existing request/response shape, not a new route. The route-level
  floor is `PermViewSharedEntity` (same as `GET /teams/{id}/members`), but
  `TeamHandler.authorizeChatWebhookActor` narrows it further, in-handler: only an Asgardeo admin
  (`AccessGuard.Permits(PermAdmin, ...)`) or **this specific team's own lead**
  (`TeamHandler.callerIsTeamLead`, which fetches the team's roster via the existing
  `GET /teams/{id}/members` client call and matches the caller's email, case-insensitively, against
  whichever member holds `role: "lead"`) may reach either verb — everyone else gets 403, since a Chat
  webhook URL is a bearer credential once set (anyone holding it can post into that space).
  entity-service itself validates the URL on PATCH (must be a well-formed
  `https://chat.googleapis.com/...` URL, or empty to clear) and its refusal reason is echoed
  verbatim (`mapUpstreamError`).
- **`POST /teams/{id}/lead`** — reassign the team's one lead. Admin-only via the route's own
  `PermAdmin` (same posture as `POST /users`: the handler does not re-check the caller's role
  itself — unlike `PATCH /users/{id}`, which is `PermWrite`, i.e. `cs_engineer` or admin, not
  admin-only). **This writes the real, paging-connected `team_member.role` column** — not a
  cosmetic label; entity-service's own incident call-escalation ladder reads this exact column to
  decide who gets paged for this team, so reassigning it changes who gets called during an incident,
  immediately. The UI must make this consequence obvious when offering this control, and should
  prompt to set the new lead's phone number in the same flow (`PATCH /users/{id}` above) if none is
  on file.

## ABT case alert spaces (/team-schedule/abt-alerts/rules)

Separate from the team Chat space above. Each space gets one CRE ABT's cases, every ABT's
(`teamKey` empty), or those with no ABT (`noAbt` true, which every-ABT spaces do not get), for the alerts it ticks (each with its own severities and up to three SLA
levels), through its own webhook; an ABT may have any number of spaces. `ABTAlertRulesHandler` is
a pass-through on `PermView` (list) / `PermWrite` (create, change, delete, test): entity-service
decides who may, so nothing is re-checked here. Bodies are rebuilt from the known fields, and
entity-service's 400/403/404/409/429/503 reasons pass through `CaseAlertSettingsHandler.forward`.
`teamKey` is bounded only (64 characters, no control characters), not `rotaTeamKeyRe`: a key made
from a team's name keeps its spaces ("team draco", 0152), and entity-service checks it against its CRE ABTs.
`noAbt` true with a non-empty `teamKey`, or `noAbt` false with no `teamKey`, is refused here with this
backend's own reason, as entity-service refuses it; a create needs `teamKey` or `noAbt` true.
A change's optional `expectedUpdatedOn` (the `updatedOn` the editor opened) is checked only for RFC 3339
and forwarded as the string sent, so no precision is lost; entity-service gives 409 when the space was
saved since. A create drops it whatever its value (`abtAlertRuleCreateBody`), so a garbled one is not a 400.
The webhook URL is never logged or returned (only a hint). csm-notification-service's runtime
read, which carries the URLs, is not proxied.

## Listing time card approvers via SCIM (GET /users/time-card-approvers)

Who may approve a time card is granted by real Asgardeo role membership (see `AUTH_TIMECARD_APPROVER_ROLES`
in "Access control" above), but `POST /users/search`'s `roleIds` filter — the only other way to list
"who holds role X" — reads entity-service's own Postgres `role`/`user_role` tables instead, a separate,
syncable mirror that is not guaranteed to agree with Asgardeo's real membership at any given moment.
`GetTimeCardApprovers` (`internal/handler/users.go`) answers the question directly: it calls
`scim.Client.GetRole` with a configured Asgardeo role id and returns that role's real `users` list
(`{id, email}` per member), authoritative rather than a potentially-stale mirror.

**`ASGARDEO_ROLE_IDS`** (`internal/directory.ParseRoleIDs`) is a JSON object string, e.g.
`{"example-timecard-approver-role":"11111111-1111-1111-1111-111111111111"}` — a general
real-role-name → role-id mapping, not a single-purpose env var, so a second SCIM-backed role lookup
later is a config row plus a small handler, not a redesign. **Keyed by the real role name exactly as
it appears on the token's `roles` claim** (the same strings `AUTH_<ROLE>_ROLES` already lists), not an
invented portal-role key — `AUTH_<ROLE>_ROLES` can list more than one real name granting the same
portal permission, and only a real name identifies a specific role an id can actually belong to.
JSON rather than this package's usual flat `key|value,key|value` form specifically because the key
here is an opaque, deployment-specific role name that may itself contain punctuation (e.g.
`example.namespaced-role`) — delimiter-splitting that reliably would need its own escaping, which JSON
already provides. Parsed once at startup (`cmd/server/main.go`, right after `loadDirectory()`) into a
plain `map[string]string`; deliberately **not** folded into `directory.Directory` itself, since that
type's own charter (team registry + assignable-role allow-list) is a different, narrower concept than
"which roles have a SCIM-backed lookup wired up" — this is role *ids* for a specific feature, not
organisation vocabulary every caller needs.

`handler.ResolveGrantableRoles(accessCfg, roleIDsByName)` (`internal/handler/grantable_roles.go`) is
what bridges this real-name-keyed map back to the portal-role vocabulary (`cs_engineer`, `escalator`,
...): for each portal role, it checks `AccessConfig`'s own configured real name(s) against this map and
keeps the portal role only if at least one resolves to a known id — the stable `[]handler.GrantableRole{Key,
RoleID}` list every caller downstream actually works with. No default and no required keys: a real name
with no entry here just means that role has no SCIM-backed feature wired up in this deployment —
`timecardApproverRoleIDs` in `main.go` is derived from this same resolved list
(`handler.RoleIDsForKey(grantableRoles, "timecard_approver")`), not a second, parallel lookup into the
raw map. It is a slice, not a single id: `AUTH_TIMECARD_APPROVER_ROLES` can list more than one real role
name, each resolved to its own id, and an approver holding any one of them must still show up — unlike
granting (`RoleIDForKey`, singular, used by `CreateUser`), which only ever needs one specific role to add
a new user to, reading membership must not silently miss someone who only holds the second configured
role. `GetTimeCardApprovers` queries `scim.Client.GetRole` once per configured id and merges the results,
deduplicated by member id. **`GET /users/time-card-approvers` is registered unconditionally**, deliberately
unlike this file's other optionally-wired features (`ENGINEERING_ENTITY_BASE_URL`, the `CSM_MIGRATION_*`
flags), which skip registration entirely when off: it collides with the wildcard `GET /users/{id}` route, so
leaving it unregistered would have the request fall through to `GetUser`, which rejects the literal
segment `"time-card-approvers"` as an invalid UUID with 400 — a confusing status for "this feature isn't
configured." Registering it unconditionally and 404ing from inside the handler (when
`timecardApproverRoleIDs` is empty) gives a clean, correct status either way.

**`AccessGuard.WithRoleIDs(roleIDsByName)`** (`cmd/server/main.go`, chained onto `NewAccessGuard`
immediately) is a third, separate bridge over the same raw `roleIDsByName` map -- deliberately not
`ResolveGrantableRoles` reused for this, since that function's own candidate list only covers the 11
portal roles relevant to *granting* a role on user creation (missing `security_team`/`comment_updater`,
which cannot be granted that way) where this needs the complete, all-13-role vocabulary `RolesFor` itself
matches against, for a different purpose: recognizing which roles a user *already holds*, not which an
admin may hand out. It extends each `portalRole`'s own `names` set (already built in `NewAccessGuard`) with
the matching Asgardeo role **ids** from `roleIDsByName`, so `AccessGuard.RolesForIDs` (see "`GET /users/{id}`
reports a target's CSM portal-role vocabulary" above) can resolve a role by id with no further lookup. Both
bridges read the identical config; they just project it onto two different, non-overlapping consumer needs.

## Time card totals (POST /time-cards/aggregate)

`TimeCardHandler.AggregateTimeCards` forwards the body to entity-service's `POST /time-cards/aggregate`
(counts and summed minutes per `state`, `user`, `project`, `day` or `team`; the rules are in entity-service's
`CLAUDE.md`) and passes the response through unchanged. It needs `PermViewTimeCardTotals`, held by the CS engineer
and admin only. That is narrower on purpose than `PermTimeCardsAndUpdates`, which every other time card
route uses and which the time card approver also holds. Who may see totals per user is still to be
decided, and this keeps the totals to CS engineers and admins until then. The decision changes one line
in `access.go`. `cmd/server/time_card_routes_test.go` pins both permissions, and
`TestAccessGuard_TimeCardTotalsAreForCsEngineersAndAdmins` pins who holds the new one. Errors go through
`mapUpstreamErrorGeneric` ("Failed to aggregate time cards."), the same as the other aggregates, so
entity-service's 400 text (for example the 31-day `day` limit) is logged, not shown to the caller.

## Granting portal roles on user creation (`grantRoles`, `GET /roles/grantable`)

`POST /users`' own `roles` field only ever controls entity-service's `user_type` (internal/external) —
it has no connection to the Asgardeo-backed portal permissions `AUTH_<ROLE>_ROLES` grants
(`cs_engineer`, `escalator`, ...). Before this, there was no way for the Add User flow to also put a new
user into one of those roles; an admin had to do it by hand, outside the portal. `createUserRequest`'s
separate `grantRoles` field (portal role keys, e.g. `["cs_engineer"]`) closes that gap:
`CreateUser` resolves each key against `UsersHandler.grantableRoles` (set once at startup via
`WithGrantableRoles`, the same `[]handler.GrantableRole` `ResolveGrantableRoles` produces) up front —
before anything is created, so an unknown key is a clean 400 — then, once the entity-service user
exists, calls `scim.Client.AddRoleMembers(ctx, roleID, []string{req.Email})` once per resolved role.

**`grantRoles` never reaches entity-service.** `createUserRequest` is still parsed in full (so
`grantRoles` can be validated), but the body actually forwarded to entity-service is rebuilt from
scratch (`buildEntityCreateUserBody`) carrying only `firstName`/`lastName`/`email`/`roles` —
entity-service's own decoder rejects unknown fields, so the raw request body (which does carry
`grantRoles`) can't be forwarded unchanged the way most of this handler's other POST/PATCH bodies are.
Same "rebuild from what was actually validated" precedent `CreateCaseComment`'s own work_note rebuild
follows in `cases.go`.

**The SCIM grant is best-effort, after the fact.** By the time `AddRoleMembers` runs, the platform user
already exists — a SCIM failure (an unreachable SCIM service, a role the configured credentials can't
write to) is logged and does **not** fail the create response, the same posture `ensureUserProvisioned`
(`cases.go`) takes for the mirror-image direction of this same mechanism (provisioning a platform user
on demand for a worknote/escalation author who already holds the Asgardeo role but has no platform row
yet). A failed grant here leaves the user created but without the intended role — recoverable by hand,
unlike a failed *create*, which leaves nothing to recover.

**`GET /roles/grantable`** (`handler.GrantableRolesHandler`, admin-only — the same `PermAdmin` gate
`POST /users` itself sits behind) reports just the resolved portal role keys, never the real role
name/id behind them, so the webapp's Add User dialog can render a checkbox per grantable role without
ever learning anything about the identity provider's own vocabulary. The webapp maps each key to a
display label itself (`grantableRoleLabels.ts`) — this backend has no notion of a human-readable role
name at all.

**A SCIM 401/403 is never passed through to the caller as 401/403.** A failure fetching the role (e.g.
this backend's own OAuth2 app lacking a roles-read scope on `SCIM_SCOPES` — see the "Operational
follow-up" note on the PR that added the SCIM operations service's role endpoint) is this backend's own
credentials problem, not anything about the calling portal user's permissions — `mapUpstreamErrorGeneric`'s
usual 401/403 pass-through would otherwise tell an ordinary `viewer` "you don't have permission" for what
is really a deployment misconfiguration. `GetTimeCardApprovers` checks for those two codes specifically
and reports a sanitized 502 instead; every other SCIM failure status still goes through the normal
`mapUpstreamErrorGeneric` mapping.

## Changing a portal role on an existing user (`PATCH /users/{id}/roles`)

`grantRoles` above only ever fires at the moment a new platform user is created — there was no way
to change an *existing* user's portal roles afterward without an admin doing it by hand in the
identity provider. `UsersHandler.PatchUserRoles` (`internal/handler/users.go`) closes that gap, and
grants and revokes in one call because the portal edits roles with checkboxes: the body is the
*changes* — `{"add": [...], "remove": [...]}`, portal role keys from `GET /roles/grantable` — not the
full set, so a role the user holds that is named in neither list is left alone. Admin-only, same
`PermAdmin` gate as `POST /users` and `GET /roles/grantable`. It replaced an earlier grant-only
`POST /users/{id}/roles`; one route does both, so don't add a second.

- **A SCIM failure is not best-effort.** `CreateUser` treats a failed grant as recoverable because the
  platform user it just created is the point of that call. Here the role change *is* the point, so
  swallowing a failure would return a 200 to an admin who just watched nothing happen. Every change is
  attempted independently — one bad role never blocks the others — and the answer is `200` all made,
  `502` none, `207` a mix, with `{added, removed, failed}` (`failed` holds the keys whose change was
  not made, from either list; a key can't be in both, so which change failed is clear).
- **The target's email is resolved via `entity.GetUser(id)`, not taken from the caller.** SCIM changes
  roles by email, not platform user id, so a caller cannot change a role for an email that doesn't
  match the `{id}` they named.
- **Refused with a 400 when the target isn't a `@wso2.com` account** (`isWso2Email`,
  `internal/handler/user_external_account.go`) — a portal role only ever resolves on the read side for a
  wso2.com account (`withPortalRoles`' own gate), so a change for any other target would silently edit
  a SCIM role in the wrong org, looking like it worked (a 200 from SCIM) while doing nothing anyone
  could observe. `CreateUser`'s `grantRoles` has the identical guard.
- **Contradictions and bad keys fail before anything changes.** An unknown key in either list, a key in
  both lists, or both lists empty is a 400, decided before the target is even looked up.
- **Adding targets one real role, removing clears all of them.** `RoleIDForKey` for add (as `CreateUser`
  does), `RoleIDsForKey` for remove: the read side (`csmPlatformRoles`) reports a key as held when the
  user holds *any* of its real roles, so removing only the first would leave the key showing.
- **Removing goes through the SCIM service's own resource.** `scim.Client.RemoveRoleMembers` POSTs
  `/organizations/internal/roles/{id}/users/remove`; gateway scopes are per resource, so it needs its
  own scope on `SCIM_SCOPES`, separate from the add one.
- **A failed SCIM call logs only its status** (`scimFailureCause`). `apierror.Error`'s text carries up to
  256 bytes of the upstream response body, which can echo the user's email; the 403/404 body on a
  role call is the likely place for it. Don't log `err` raw on a SCIM call.
- **Group-held roles are untouched.** A portal role granted through `ASGARDEO_ROLE_GROUP_NAMES` lives in
  the group membership, which this does not change.

## Flipping an existing user to internal (`PATCH /users/{id}`'s `makeInternal` field)

A different, unrelated gap from the two sections above: entity-service's `user_type` (internal vs.
external/customer) is trigger-derived from `user_role` membership, not a plain settable column — a
one-off manual fix (editing the column directly in the database) reverts the moment any role row
for that user changes, found live chasing exactly that symptom. There was no admin action anywhere
to fix it properly.

This is `makeInternal` on the existing `PATCH /users/{id}` (`UsersHandler.UpdateUser`), not a
dedicated route — a standalone `POST /users/{id}/internalize` was the first design, folded into
this existing endpoint once it was clear it could serve the same request with no change to any
other caller's behavior (`updateUserRequest.MakeInternal`, combinable with `timeZone`/`phone` in
the same call or sent alone). The route stays `PermWrite` (cs_engineer or admin) like every other
`PATCH /users/{id}` write, but `UpdateUser` narrows `makeInternal` specifically to admin in-handler
— the same shape `ProjectHandler.UpdateProject` already uses to narrow `closureState`/
`suspensionProcessOverridden` to `PermAdmin` on its own otherwise-`PermWrite` route (see "PATCH
/projects/{id}" above): `h.access.Permits(PermAdmin, user.Roles)`, checked only when
`payload.MakeInternal` is true, so a plain timezone/phone PATCH is unaffected. `true` forwards to
entity-service's own `PATCH /users/{id}` with `{"makeInternal": true}` (see that repo's own
`CLAUDE.md`), which does the actual grant (`internal`) and revoke
(`external`/`customer`/`partner`/`customer_admin`/`partner_admin`) in one transaction.

**Same `@wso2.com` pre-check as `PatchUserRoles`, for the same reason.** The target's email is
resolved via `entity.GetUser(id)` first (identical identity-resolution step `PatchUserRoles` already
takes), and a non-`@wso2.com` address is refused with a 400 before entity-service is ever called —
a fast, friendly failure. This is **not** the real enforcement boundary: entity-service's own
`userService.UpdateUser` runs the identical restriction on `req.MakeInternal` and is what actually
protects the database, the same relationship `CreateUser`'s own wso2-email check already has to its
entity-service-side twin (see "Creating a user" above).

**Whether the caller is a CSM admin is decided once, by this handler's own in-body `PermAdmin`
check — not a second time by entity-service.** entity-service re-checks only that the call came
from this backend specifically (`CSM_PORTAL_BACKEND_CLIENT_ID` plus a forwarded signed-in person),
the same posture `POST /case-escalation-access/deescalators/{userId}` already has (see
"De-escalation: team leads and the admin-named list" above) — not a second, independently-configured
admin-role list that could silently disagree with this backend's own `PermAdmin`.

The response is passed through untouched — `userType` rides along inside the same
`PatchUserMeResponse` shape (`{"id", "updatedBy", "updatedOn", "userType": "internal", ...}`), set
only when this request's `makeInternal` was true.

## Activating / deactivating a user (`PATCH /users/{id}`'s `active` field)

`updateUserRequest.Active` (`*bool`) on the same `UsersHandler.UpdateUser` as `makeInternal`, narrowed to
admin in-handler the same way (`h.access.Permits(PermAdmin, ...)`, checked when `makeInternal` or
`active` is present; a `cs_engineer` gets 403). It is forwarded as `{"active": bool}` and the
entity-service response (`active` echoed back) is passed through. There is no `@wso2.com` pre-check
(unlike `makeInternal`) and no self-check here: entity-service refuses an admin deactivating their own
account with a 400 whose message `mapUpstreamError` passes on. The effect is entity-service's, and
partial: an inactive user is refused on the paths that read the user's row (Customer Portal, direct
user-token callers) once no other active row shares the email, but a staff member's own CSM Portal calls are resolved without reading the flag
(`ResolveScope`'s CSM-backend branch), so deactivating staff does not remove their CSM Portal data
access. Nothing changes in Asgardeo, so the person can still sign in.

## Provisioning a "user" row on demand (`ensureUserProvisioned`)

A `worknote_creator`-, `escalator`- or `product_team`-only caller reaches
`POST /cases/{id}/comments` (the `!hasFullWrite` branch), `POST /cases/{id}/escalations`
or `POST /incidents/{id}/comments` (its own `!hasFullWrite` branch) purely on the strength
of an Asgardeo role grant — unlike the admin-only "Add User" flow above, none of
`AUTH_WORKNOTE_CREATOR_ROLES`, `AUTH_ESCALATOR_ROLES` or `AUTH_PRODUCT_TEAM_ROLES`
provisions a `"user"` row anywhere. Without one, entity-service's own identity resolution for the write
(`emailFromJWT` → `GetUserByEmail`) fails it outright — a real gap for a caller whose
only path onto the portal is one of these narrow roles, since none of them is routed
through the entity-service-backed Salesforce membership ingest or the admin `POST
/users` flow.

`ensureUserProvisioned` (`internal/handler/ensure_user.go`) closes this: called
immediately before the entity-service write in `CreateCaseComment`'s worknote-only
branch, `CreateCaseEscalation` and `CreateIncidentComment`'s own `!hasFullWrite`
branch, it calls `GetUserMe` first and, only
on a `404` (no row at all — any other failure is logged and treated as best-effort,
same posture as `caseIsClosed`'s own fail-open guard elsewhere in `cases.go`), creates
one via `POST /users` using `FirstName`/`LastName`/`Email` straight off the caller's
own validated token (`middleware.UserInfo`, which now also decodes `given_name`/
`family_name` — see that struct's own doc comment) and `roles: ["internal"]`. Work-note
creation, escalation and incident commenting are all internal-staff-only actions by
construction (their own `AUTH_<ROLE>_ROLES` grants are organisation-internal role
names), so `"internal"` is never a guess the way `CreateUser`'s admin-facing "User type"
selector has to make.

**The create body also sends `systemProvisioned: true`.** Before this, the request
forwarded the caller's own `x-user-id-token` as-is (the same one `Auth` attached for
the rest of the request), so entity-service's own actor resolution
(`emailFromJWT(x-user-id-token)`) stamped `created_by`/`updated_by` on the new row as
the very email being provisioned — a brand-new work-note/escalation author's row read
as though they had created their own platform user record. `systemProvisioned` tells
entity-service's `userService.CreateUser` to stamp `created_by`/`updated_by` as
`domain.SystemActor` ("SYSTEM") instead — see that repo's own `CLAUDE.md`, "POST
/users creates a new `user` row", for the trust gate that keeps this from being a
caller-supplied actor override. The admin-facing Add User flow
(`UsersHandler.CreateUser`, below) never sends this field, so an admin-created row
still carries the admin's own email as usual.

**`CreateCaseComment` skips calling this entirely for a caller who already holds full
`PermWrite`** (`cs_engineer` or `admin`, via the same `hasFullWrite` the
`PermCreateWorkNote`-narrowing check above already computes) — assumed already
provisioned, so the overwhelmingly common path (a CS engineer's own work notes/replies)
pays no extra `GetUserMe` round trip. `CreateCaseEscalation` has no equivalent skip:
its route only requires `PermView`, so the caller may be an escalator-only user or a
case team lead holding no other role, exactly the audience this exists for.

**`GET /users/me` has its own, separate on-demand provisioning path for `cs_engineer`,
sourced from the token, not SCIM** (`UsersHandler.provisionCsEngineerUser`, `users.go`,
called from `GetMe`'s existing 404 branch, right where it already checks
`len(resp.Roles) == 0`). A `cs_engineer` caller with no `"user"` row yet — the same
provisioning gap `ensureUserProvisioned` closes for worknote/escalation authors — gets
one created on the first `GET /users/me` after the role is granted, rather than only on
their next case comment or escalation.

**`firstName`/`lastName`/`phone` come straight off the caller's own validated token**
(`middleware.UserInfo`'s `given_name`/`family_name`/`phone_number` claims — the last of
these a new field this feature added, same posture `ensureUserProvisioned` already takes
for name, extended here to phone too since the token carries it). No SCIM call is made at
all: unlike the admin Add User flow below, which has no token for the person it's creating
and so has to look them up in SCIM by email, this caller IS the person being provisioned,
so their own token already has everything needed. The created `lastName` has `" Ⓦ"`
appended (`withCsEngineerLastNameMarker`), so a row created this way is identifiable later
as distinct from one entered by hand or via the admin Add User flow. Unlike
`ensureUserProvisioned`, this path does not fall back to the email's local part when both
name claims are blank — it creates the user with whatever the token has (possibly just the
marker alone as `lastName`).

`POST /users` has no `phone` field (see "Creating a user" above), so a non-blank token
phone is set with a second call, `PATCH /users/{id}` (`entityUserClient.UpdateUser`), once
the create has returned the new user's id — best-effort, same as everything else in this
path: a failed phone patch does not undo the create. A token with no `phone_number` claim
simply creates the user without a phone. Any failure anywhere in this path (create, phone
patch) is logged and falls through to `GetMe`'s existing token-only answer rather than
failing the request.

## Account AI tool setting (`isAiUseEnabled` on `PATCH /accounts/{id}`)

The existing `PATCH /accounts/{id}` (`AccountHandler.UpdateAccountTeams`, `PermAdmin`, body forwarded as is) also carries `isAiUseEnabled`, which turns the AI tools on or off for an account (`account.ai_tool_use_enabled`, default on). Only admins reach it here, and entity-service admits that field only from this backend's client id acting for a signed-in person (a team-only PATCH keeps its old rule). The value comes back as `isAiUseEnabled` on `GET /accounts/{id}` (absent reads as on). It is internal: the customer portal backend never maps it. The case schema's `isNoveraChatEnabled` (the Novera chat flag, a different setting) and `isAiUseEnabled` (this one) are spec only: nothing in this backend fills either.
