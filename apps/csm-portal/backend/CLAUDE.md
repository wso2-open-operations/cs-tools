# CSM Portal Backend

Go HTTP server (`net/http`, Go 1.26+) that acts as a backend-for-frontend (BFF) for the CSM portal. It authenticates callers, forwards requests to upstream services, and shapes responses for the frontend.

## Middleware chain

`SecurityHeaders → CorrelationID → Auth → Logger → Mux`

- `SecurityHeaders` (`internal/middleware/security_headers.go`): sets `X-Content-Type-Options: nosniff`, `Content-Security-Policy: upgrade-insecure-requests`, and `Strict-Transport-Security: max-age=31536000; includeSubDomains` on every response; outermost so headers are present even on auth failures
- `CorrelationID` (`internal/middleware/correlation.go`): reads `X-CSM-Correlation-ID` from the incoming request or generates a UUID v4; stores the ID in context for the slog handler and for the entity client to forward; echoes the ID in the response header
- `Auth` (`internal/middleware/auth.go`): validates the `x-jwt-assertion` JWT and sets `UserInfo` in context. When `TokenValidatorEnabled` is true, the JWKS fetch runs through `x5cStrippingTransport`, which strips the `x5c` field from every key before `MicahParks/jwkset` parses the response — some IdPs (Asgardeo included) publish JWKS certs with a negative serial number, which Go's `crypto/x509` rejects since Go 1.23 and would otherwise make the whole JWK Set fail to load, even though verification only needs `n`/`e`. In Choreo deployments `TokenValidatorEnabled` is false (the gateway validates the JWT upstream), so this path only runs in local dev.
- `Logger` (`internal/middleware/logger.go`): logs every completed request (method, path, status, elapsed) via slog; runs after Auth so both `correlationID` and `userID` are present in every record

`middleware.ConfigureLogger()` must be called at startup — it wraps the default slog handler so that every `slog.*Context(r.Context(), …)` call anywhere in the codebase automatically includes `correlationID=<id>` when the context carries one.

## Access control (roles)

`Auth` only proves identity. Authorisation is `handler.AccessGuard` (`internal/handler/access.go`): it checks the caller's `roles` claim — decoded into `middleware.UserInfo.Roles` — against the role names configured per role. It makes **no upstream call**; a check is a set lookup. (Do not switch it to the entity service `GET /users/me` role data: that adds an upstream call (and a cache to offset it) per request for no gain.)

- **Per-role config.** Each role has an `AUTH_<ROLE>_ROLES` env var (comma-separated role names, any one grants the role), read once at startup by `loadAccessConfig` in `cmd/server/main.go`. There is deliberately **no default** (role names are organisation vocabulary and must not be committed, same as `CSM_TEAM_REGISTRY`): an unset/empty variable means nobody holds that role, and startup warns naming each one. Tests use dummy names via `testAccessConfig()` in `access_test.go`, never real ones. Matching is exact and case-sensitive. Adding a role means a new `AccessConfig` field, its env var, and its place in `NewAccessGuard`.
- **The `roles` claim is a string for one role and an array for several** (Asgardeo does this). `middleware.stringList` accepts both; a plain `[]string` would reject a single-role user's whole token with a 401. Any other shape fails the token.
- **Every route goes through `route(pattern, perm, handler)` in `cmd/server/main.go`.** `perm` is a required argument with no default — pick `PermView` for reads/searches/aggregates, `PermViewOperations` for reads under the Operations area (incidents, change requests, problems, incident tasks, outages, alerts), `PermTimeCardsAndUpdates` for every time-card route (CS engineer, admin and time-card approver — viewing/managing, not approving, see `PermApproveTimeCard` below) except the totals, `POST /time-cards/aggregate`, which is `PermViewTimeCardTotals` (CS engineer and admin only, see "Time card totals" below), `PermViewUpdates` for the two read-only update-level lookups (those same roles plus Viewer; separate so Viewer does not gain time cards), `PermWrite` for other state changes, `PermAdmin` for the handful of actions reserved for admin alone (`POST /users`, creating a new platform user, and `POST /teams/{id}/lead`, reassigning a team's lead), `PermViewSecurityCenter` for Security Center (both `/products/vulnerabilities/*` routes; see "Security Center access" below for how `/cases/*` is handled), `PermViewCustomerHealth` for the Customer Health dashboard (`/customer-health/*` plus the `GET /products` and `GET /abt-teams` lists its filters read; Viewer, `cs_engineer` and `admin` — see its own note below), or one of the narrower ones (`PermDownloadAttachment`). `PermEscalate` is not a route-level permission either: `POST /cases/{id}/escalations` is `PermView`, and `CreateCaseEscalation` enforces the action-dependent rule itself (ESCALATE needs `PermEscalate`; DEESCALATE needs being one of the case's team leads, with no escalation role, and a non-lead holding `PermEscalate` is still refused). `PermApproveTimeCard` is not a route-level permission at all — see its own note below. Creating a case, incident or change-request comment is `PermWrite` (or `PermCreateWorkNote` for a work note — see below); editing or deleting one by id (`PATCH`/`DELETE /comments/{id}`) is `PermUpdateDeleteComment` — see its own note below. `PermAuthenticated` (no role needed) is only for the caller's own `/users/me`. `/health` is the only route registered directly on the mux.
- **The policy is `NewAccessGuard`.** `admin` satisfies every permission, including `PermAdmin`; `cs_engineer` satisfies every other route permission (view, download, write, including comments, security center, time cards and updates) but **not** `PermAdmin` or `PermApproveTimeCard` — approving a time card is a dedicated responsibility, held only by `timecard-approver` plus admin, the same way `PermAdmin` is admin-only (`cs_engineer` DOES hold `PermEscalate`, with `escalator` and admin); `escalator`/`attachment-downloader` grant only their one ability plus view (so a view-only role cannot read Operations — `PermViewOperations` is CS engineer and admin only, matching the frontend's `canUseOperations`); `timecard-approver` grants view plus `PermTimeCardsAndUpdates` plus `PermApproveTimeCard`; `usage-metrics-viewer` also grants `PermUsageMetricsViewer` (the Usage Metrics domain, `/usage-metrics/*` — see that permission's own doc comment in `access.go` for why it's gated directly rather than layered on `PermViewerAccess` like its Viewer-only ex-"Support Portal Lite" sibling (the Time report), and why plain `viewer` deliberately does NOT hold it); `dashboard-designer` grants only view here (no backend route for that feature); the frontend gates it. Every role implies view, **except** `PermViewSecurityCenter` — a plain viewer/escalator/attachment_downloader/usage_metrics_viewer/timecard_approver/dashboard_designer holds `PermView` but not this.
- **Customer Health has its own audience: `PermViewCustomerHealth` (Viewer, `cs_engineer`, `admin`).** The dashboard was built for the viewer audience, but CS engineers and admins work the same accounts, so every `/customer-health/*` route, plus the `GET /products` and `GET /abt-teams` lists its filters read, is registered on this permission and the same handlers check it themselves (`requireCustomerHealthAccess`, a sibling of `requireViewerAccess` over one shared `requirePermission`). It is deliberately **not** a widening of `PermViewerAccess`: the Time report, the account escalation list and Drive files stay Viewer-only, and `access_test.go` pins both directions. The webapp's `canViewCustomerHealth` (`portalAccess.ts`) must stay in step with this set.
- **`PermApproveTimeCard` gates a state transition inside a shared route, not a route of its own.** `PATCH /time-cards/{id}` carries EITHER a plain field edit OR an approve/reject transition (`state: "approved"`/`"rejected"`, entity-service's `UpdateTimeCardRequest`) — the same shared-endpoint problem Security Center's `POST /cases/search` has, solved the identical way: `TimeCardHandler` (wired with `WithAccessGuard`, same pattern as `CaseHandler`) inspects the request body itself (`timeCardUpdateTargetsStateTransition`, checking for a non-nil `state`) and additionally requires `PermApproveTimeCard` only when it's present. A CS engineer without `timecard-approver`/`admin` can still search/create/edit their own time cards (`PermTimeCardsAndUpdates`), just not approve/reject one.
- **`PermCreateAnnouncement` narrows `PermWrite`, it does not replace it.** Creating and sending a customer announcement needs the `announcement_creator` role (`AUTH_ANNOUNCEMENT_CREATOR_ROLES`) or `admin`, **in addition to** the caller's own `PermWrite`: a `cs_engineer` without the role keeps every other write and loses this one, and a holder of the role who cannot write still cannot send anything. The role implies nothing else, not even view (same shape as `worknote_creator`). Two mechanisms, because the feature is not backed by routes of its own: (1) every write on `/announcement-requests` (create, edit, dry run, submit, schedule, publish, add an update, record deliveries) is registered with `routeAll(pattern, handler, handler.PermWrite, handler.PermCreateAnnouncement)`, which goes through `AccessGuard.RequireAll` (every permission must be held, an empty list denies); the request LIST (`POST /announcement-requests/search`, the webapp's Requests tab: drafts and requests awaiting approval) is the creators' workspace and is registered the same way, while reading ONE request and its updates and deliveries stays `PermView` because a published announcement in the main list opens the same request dialog; (2) `POST /cases` is the one generic create route and makes an announcement (the dry-run case and every per-project case of a publish) as readily as a support case, so `CaseHandler.CreateCase` additionally requires `PermCreateAnnouncement` when the body asks for `type: announcement` (`caseCreateTargetsAnnouncement`, a token scan of the top-level keys so every spelling and every repeat of `type` is judged; a nil guard fails closed, like the Security Center check). **Approving a request is `PermApproveRequest` (approver or admin), not `PermWrite`** — see "Approval requests" below. An unset `AUTH_ANNOUNCEMENT_CREATOR_ROLES` means only `admin` can create announcements, so startup warns about it and it must be set (to the Asgardeo role the announcement creators hold) before this ships to an environment. `cmd/server/announcement_routes_test.go` pins how each `/announcement-requests` route is registered, and `openapi_routes_test.go` reads `routeAll` registrations too. Not covered here: posting an update as ordinary case comments (`POST /cases/{id}/comments`) is the normal comment route and unchanged.
- **`PermUpdateDeleteComment` widens the `PATCH`/`DELETE /comments/{id}` route floor, it does not narrow it.** Unlike `PermCreateAnnouncement`, which removes an ability from `cs_engineer` by requiring a second permission alongside `PermWrite`, this is the same shape as `PermCreateWorkNote`: `comment_updater` (`AUTH_COMMENT_UPDATER_ROLES`) is a new, additional way to reach the handler, on top of `cs_engineer`/`admin`'s existing access — a `cs_engineer` keeps editing/deleting comments exactly as before. This permission only decides who may reach the handler at all; it says nothing about which specific comment they may act on — that finer-grained decision is `PermUpdateDeleteAnyComment`, below. An unset `AUTH_COMMENT_UPDATER_ROLES` is a normal, supported state (same as `AUTH_WORKNOTE_CREATOR_ROLES`): `cs_engineer`/`admin` already hold this permission regardless, so leaving it empty just means the role isn't provisioned yet, never a lockout.
- **`PermUpdateDeleteAnyComment` is the in-handler check that decides whether THIS caller may act on a comment they did not author — entirely inside this backend, nothing forwarded to or re-checked by entity-service.** Held by `admin` and `comment_updater` ONLY — deliberately NOT `cs_engineer`, unlike `PermUpdateDeleteComment` above. `CommentHandler.authorizeCommentActor` (called from both `UpdateComment` and `DeleteComment`) calls `entityCommentClient.GetComment` first, purely to learn the comment's author, then allows the request through when either the caller's own email matches that author (case-insensitively) or `h.access.Permits(PermUpdateDeleteAnyComment, user.Roles)` is true — otherwise it writes a 403 itself and never calls entity-service's `UpdateComment`/`DeleteComment` at all. entity-service's `comment_service.go` performs **no author or role check of its own** on `GetComment`/`UpdateComment`/`DeleteComment`/`GetCommentEditHistory` any more — not even its own former Postgres `admin`-role lookup, dropped as redundant with (and a source of confusion against) this backend's own Asgardeo roles, which is the only caller of this path. Net effect: a `cs_engineer` can still only successfully edit/delete a comment they themselves authored; `comment_updater`/`admin` can act on any comment, decided once, here.
- **`PermManageOnboarding` is checked in-handler on `PATCH /projects/{id}`, behind a wider route floor, `PermUpdateProject`.** Held by `onboarding_lead` (`AUTH_ONBOARDING_LEAD_ROLES`) and `admin` ONLY, not `cs_engineer`. `PermUpdateProject` (`cs_engineer` ∪ `admin` ∪ `onboarding_lead`) only lets an `onboarding_lead` reach the handler; `ProjectHandler.UpdateProject` then reads the body's keys (case-insensitively, like the `closureState` check) and requires `PermManageOnboarding` for `onboardingStatus`, `onboardingOwner` and the five onboarding dates (`onboardingStartDate`, `onboardingGoLivePlanDate`, `onboardingGoLiveDate`, `onboardingExpiryDate`, `onboardingProductionReadinessCompletionDate`; the `projectOnboardingKeys` set) and `PermWrite` for any other field, so an `onboarding_lead` alone can never edit anything else and a `cs_engineer` alone can never set the onboarding fields or dates. `suspensionProcessOverridden` stays `PermAdmin`-only, and `closureState` is `PermManageProjectClosureState` (below). The role is config-only and grants no read permission. A nil guard fails closed. An unset variable is a normal state (admin still holds the permission), so startup does not warn.
- **`PermManageProjectClosureState` is checked in-handler on `PATCH /projects/{id}` for `closureState` and `suspensionProcessOverridden`, behind the same `PermUpdateProject` route floor (now also `project_state_manager`).** Held by `project_state_manager` (`AUTH_PROJECT_STATE_MANAGER_ROLES`) and `admin` ONLY, not `cs_engineer`. It is the suspend / reactivate action (and the other closure states) plus the "Exclude this project from automatic closure" switch; `ProjectHandler.UpdateProject` matches the keys case-insensitively (`projectClosureKeys`, presence alone, even a null) and `projectUpdateTargets` leaves them out of the `PermWrite` "other fields" check, so a `project_state_manager` alone can set those two fields and nothing else (any other field is still `PermWrite`, onboarding fields `PermManageOnboarding`). Config-only like `onboarding_lead`: no read permission, an unset variable is a normal state (admin still holds it) so startup does not warn, and it is a `ResolveGrantableRoles` candidate so it appears in the Grant role dialog once `AUTH_PROJECT_STATE_MANAGER_ROLES` and its `ASGARDEO_ROLE_IDS` entry are set.
- **`PermManageProductCatalog` gates the catalogue writes of entity-service's products API**: `POST /products`, `PATCH /products/{id}`, `POST /products/{id}/versions` (a version with all its profiles, one call), `PATCH /product-versions/{id}` (listing fields apply to every profile), `POST /product-versions/{id}/retire` (the whole listing), and `POST`/`PATCH`/`retire` on `/release-lines`. Held by `product_catalog_manager` (`AUTH_PRODUCT_CATALOG_MANAGER_ROLES`) and `admin` ONLY, not `cs_engineer`. The catalogue reads (`GET /products/{id}`, `POST /product-versions/search`, `GET /product-versions/{id}`, `GET /release-lines`, `GET /carbon-platform-history`, `GET /carbon-kernel-releases`) stay `PermView`, as do the existing `POST /products/search` and `POST /products/{id}/versions/search`. The role is config-only and grants no read permission (same shape as `onboarding_lead`); an unset variable is a normal state (admin still holds the permission), so startup does not warn. This is the only role check: entity-service accepts catalogue writes only from this backend's client id (`CSM_PORTAL_BACKEND_CLIENT_ID`) for a signed-in person, as it does for banners, so the variable is set on this service only. Writes apply immediately upstream — there is no draft or publish step. `ProductCatalogHandler` (`internal/handler/product_catalog.go`) proxies these under the same paths: it checks `{id}` is a UUID and a body is one JSON object, and leaves the fields and rules to entity-service; writes use `mapUpstreamError` so entity-service's 400/409 reason (an unknown field, an EOL date before the release date) reaches the UI, while reads use `mapUpstreamErrorGeneric`.
- **`PermViewProductDiscussionDashboard` gates `GET /product-work-items/dashboard`** (the lead dashboard of product discussions, i.e. internal GitHub issues linked to cases; registered inside the `if gitInternalsOn {` block in `main.go`, so it 404s with `GIT_INTERNALS_ENABLED` off). Held by `cs_lead` (`AUTH_CS_LEAD_ROLES`) and `admin` ONLY, not `cs_engineer`. The role is config-only and grants no read permission (same shape as `product_catalog_manager`; `cs_lead` is not in `grantableRoles`); an unset variable is a normal state (admin still holds the permission), so startup does not warn. `ProductWorkItemHandler.GetProductDiscussionDashboard` forwards ONLY the query parameters `from`, `to`, `bucket` and `products` (re-encoded, everything else dropped) to entity-service's `GET /product-work-items/dashboard`, passes the 200 body through, passes a 400 with its reason (entity-service validates the values), and maps every other failure with `mapUpstreamErrorGeneric`. The `product_discussion` dashboard widget resource type (`internal/dashboard`) resolves through `POST /product-work-items/search` (`PermView`) and is not in `generatedResourceRules`, so generated dashboards cannot use it; it supports count, list, and pie/bar with `slices` (the registry refuses `groupBy` and `line` for it: there is no product-discussion group-by or volume-trend endpoint).
- **PLG's routes go through this guard too, and through a second one of their own.** `internal/plg/plg.go` registers all 29 as `accessGuard.Require(perm, identity(fn))` — the guard OUTSIDE PLG's `identity` middleware, deliberately, because the guard is a set lookup while `identity` is an entity-service round trip, so a denied caller costs nothing upstream. Three permissions: `PermViewPlgOverview` (every `PermView` holder, so any internal portal role) for the one route `GET /plg/analytics/dashboard`, the Overview's counts-only charts, still behind `identity` (active INTERNAL staff only). The rows behind a clicked chart segment, `POST /plg/analytics/dashboard/registrations`, are `PermUsePlg`, not this one: they list registrations (organisation ids, masked identity), which the counts-only Overview must not; `PermUsePlg` (CS engineer and admin) for 24 routes (the reveal, `POST /plg/organizations/{organizationId}/reveal`, among them: one organisation per call, `Cache-Control: no-store`, limited per user by `PLG_REVEAL_LIMIT_PER_MINUTE` / `PLG_REVEAL_LIMIT_PER_DAY`; the limiter is `csmhandler.NewGenerateRateLimiter`, a type built for dashboard generation and reused as is, and it is in memory per instance, so with N replicas the effective cap is N times the configured one; organisation search matches only STORED values: Cloud organisations store no name or email, so the `query` filter is the Cloud organisation id only; names and emails are matched through `organizationName` / `registeredEmail`) and `PermManagePlaybooks` (admin only) for the four that author a playbook template. `PermUsePlg` is narrower than `PermView` on purpose — every portal role holds `PermView`, but PLG is a worklist staff act on, and a view-only role that could open it would meet a 403 on every control; so the web app offers those roles the Overview alone (`canViewPlgOverview`, `requires` on the PLG section, with every other PLG page naming `canUsePlg`), and `TestRoutes_ViewOnlyRolesReachOnlyTheOverview` pins it. Reading a playbook (`GET /plg/playbooks`, `GET /plg/playbooks/{id}`) and assigning one to a pairing (`POST .../playbook-runs`) are `PermUsePlg`, NOT `PermManagePlaybooks`: running a template and writing one are different jobs, so gating on the `/plg/playbooks` path prefix would be wrong. `PermManagePlaybooks` is kept separate from `PermAdmin`, which it currently matches exactly, so granting playbook authoring to a future PLG-admin role does not also hand out platform-user creation. `identity` still runs and is not redundant: it resolves the `"user".id` every PLG write records as `actorId`, and refuses anyone who is not ACTIVE INTERNAL staff — a roles claim cannot tell you somebody was offboarded this morning. `internal/plg/routes_access_test.go` pins every route's permission and the middleware ordering.
- **The reveal picks the Cloud by the organisation's region.** entity-service's identity read carries the organisation's signup region (`us`, `eu`: its earliest registration that has one), and `cloudclient.Regional` sends both Directory calls (organisation, owner email) to that region's Cloud. The `CLOUD_API_*` settings are the **US** Cloud and the default, used for an organisation with no region or one that is neither; the **EU** Cloud has its own `CLOUD_API_EU_BASE_URL`, `CLOUD_API_EU_TOKEN_URL` and `CLOUD_API_EU_CLIENT_SECRET` (client id, scopes and paths shared). The three come together or the backend refuses to start, and they need the US ones set (its fallback and client id); with none, a startup warning says EU organisations are looked up on the US Cloud. The EU secret is redacted in the logged config like the others.
- **`GET /users/me` reports `roles`** (from `AccessGuard.RolesFor`): the stable keys of the portal roles the token roles grant — several possible, fixed order — and is **not** the entity service's role data, which the response no longer carries. The frontend decides what to show or hide from these roles (there is deliberately no derived `permissions` list); the backend's `403` is the real gate. Dashboard-designer access is only the `AUTH_DASHBOARD_DESIGNER_ROLES` role (the old `DASHBOARD_DESIGNER_EMAILS` email allow-list is gone).
- **`GET /users/{id}` reports a target's CSM portal-role vocabulary alongside entity-service's own, via SCIM instead of a JWT -- and matches by role ID, not by display name.** `GetUser`'s own `withPortalRoles` (`internal/handler/user_portal_roles.go`) reaches the same vocabulary for the profile being *viewed* in two SCIM calls: `scim.SearchUser` by the target's email to resolve their own Asgardeo user ID (there is no other lookup key available here -- entity-service stores no SCIM id), then `scim.GetUserByID` by that ID for the target's full, canonical role assignment list. The result lands in a separate `csmPlatformRoles` field -- this used to overwrite the response's own `roles` outright for an internal target, but that read as though the Customer Portal's own role vocabulary (`admin`/`commenter`/`customer`/`customer_admin`/`partner`/`partner_admin`/`external`/`internal`/`timecard_approver`/`agent`, the `CSM_USER_ROLES` set -- a genuinely different, unrelated vocabulary from the CSM-portal-access one, not something SCIM has any equivalent for) had disappeared for that person, and left the whole section looking empty for a target holding no configured Asgardeo role at all. Both vocabularies describe real, different things about the same person, so neither hides the other. Things worth knowing:
  - **Why `GetUserByID`, not `SearchUser`'s own `roles` field (which a search response does carry too).** A `/Users/.search` result only returns whichever attributes the caller requested, where a direct `GET /Users/{id}` is the canonical resource read and always returns the complete representation. The decisive reason to pay for the second round trip: matching a held role correctly needs each role's own Asgardeo ID, not just its display name, and two distinct roles can share a display name -- a name-based match can silently credit (or deny) the wrong one. `scim.scimUserByID`/`scimRoleAssignments` (`internal/scim/types.go`) decode the GET-by-id response keeping both `value` (ID) and `display` (name) per role, unlike the plain-search decoder `scimRoles`, which only ever kept `display`.
- **Searching users by Asgardeo ID (`POST /users/search`).** The entity service stores no Asgardeo ID, so `withAsgardeoIDMatch` (`user_search_asgardeo_id.go`) runs after `resolveUserSearchFilters`: `canonicalizeUserSearchKeys` first renames a differently-cased `filters`/`searchQuery` to the canonical spelling (the entity decoder is case-insensitive; a body spelling either twice is a 400) and drops every spelling of a caller-sent `searchQueryEmails`, so only the SCIM result can set it. Then, if the trimmed `filters.searchQuery` is UUID-shaped (forwarded trimmed, since the entity service's UUID check is anchored) it calls `scim.LookupEmailByID` (GET `/organizations/{internal,external}/users/{id}`, internal first; 400/404 = "not in that org", `userName` with a `domain/` prefix is stripped) and, when found, forwards the email as `filters.searchQueryEmails`, which the entity service ORs with its username/email/user-id match. Best-effort: a miss or SCIM failure forwards the body untouched, so the database-id match still works. The external-org GET-by-id path is the same shape as the internal one but has not been checked against a live SCIM service.
  - **Matching is by ID, via `AccessGuard.RolesForIDs`, not `RolesFor`.** `RolesFor` (what `GetMe` still uses, unchanged, on the JWT `roles` claim's plain role-name strings) matches a *name* against `AUTH_<ROLE>_ROLES`; `RolesForIDs` matches a *role ID* against `ASGARDEO_ROLE_IDS`, resolved once at startup via `AccessGuard.WithRoleIDs(roleIDsByName)` (`cmd/server/main.go`) -- which cross-references each portal role's own configured `AUTH_<ROLE>_ROLES` name(s) against `ASGARDEO_ROLE_IDS`'s name-\>id map to build an internal id-\>portal-role index. A role with no entry in `ASGARDEO_ROLE_IDS` simply never matches here, the same "no entry means not wired up" posture that config already has for its other two consumers (`GetTimeCardApprovers`, grantable roles on user creation) -- so a deployment that has never populated `ASGARDEO_ROLE_IDS` for a given role gets no `csmPlatformRoles` entry for it, same empty-array outcome as a person holding no role at all.
  - SCIM's role list spans every Asgardeo application the person holds a role in, not just this portal, so `withPortalRoles` hands the whole, unfiltered list straight to `RolesForIDs` -- a role belonging to another application has no configured ID here either, so it never matches anything, no separate narrowing step needed or safe to add. An earlier version first filtered SCIM's roles to a hardcoded prefix (`scim.CSMAppRolePrefix`) before calling `RolesFor` by name, guessed at rather than confirmed against this deployment's real Asgardeo role-naming convention -- found live to not match it at all, silently dropping every role and never resolving anyone's `csmPlatformRoles`. Matching against configuration (by name for `RolesFor`, by ID for `RolesForIDs`) rather than a guessed shape is what rules out that whole class of failure.
  - **A portal role can also be granted by Asgardeo GROUP membership, matched by the group's own display NAME -- via `AccessGuard.RolesForIDsAndGroupNames`, a second, independent path alongside the role-ID matching above, not a replacement for it.** Some deployments assign a portal role (e.g. `cs_engineer`) to whoever belongs to a specific Asgardeo group, rather than (or in addition to) assigning a dedicated role. `scim.GetUserByID`'s response already carries the target's `groups` array alongside `roles` (same canonical GET-by-id read -- see `scim.scimGroupAssignments`, mirroring `scimRoleAssignments`' own `{value,display}`-shape decoding, so no second SCIM call is needed), and `ASGARDEO_ROLE_GROUP_NAMES` (`internal/directory.ParseRoleGroupNames`, wired via `AccessGuard.WithGroupNames(groupNamesByRoleKey)` in `cmd/server/main.go`, same place `WithRoleIDs` is chained) maps a group's display name directly to the portal role key it grants. **Keyed differently from `ASGARDEO_ROLE_IDS` on purpose, and matched by NAME rather than ID by explicit deployment choice**: a group has no "real role name" on the token to cross-reference against `AUTH_<ROLE>_ROLES`, so this config is keyed by the portal role's own stable key (`"cs_engineer"`, `"admin"`, ...) rather than a real Asgardeo name, and each value is the group's own display name (the one visible in the Asgardeo console), not its opaque id -- unlike role matching, which deliberately switched to ID specifically to rule out two roles sharing a display name, group matching here is by name on purpose: a deployment names a group directly, the same way `AUTH_<ROLE>_ROLES` already names a role directly, rather than requiring its id to be looked up separately. Its value is an array since more than one group can grant the same portal role, matched case-sensitively (the same exact-match convention `AUTH_<ROLE>_ROLES` itself uses). `withPortalRoles` calls `RolesForIDsAndGroupNames(roleIDs, groupNames)` -- not `RolesForIDs` alone -- which matches a portal role by EITHER a held role ID or a held group name in one fixed-order pass, so a role reachable through a role assignment, a group, or both is reported exactly once, never twice. A portal role key with no entry in `ASGARDEO_ROLE_GROUP_NAMES` simply never matches by group, the same "no entry means not wired up" posture `ASGARDEO_ROLE_IDS` already has -- and leaving the variable unset entirely (the pre-existing, group-less behavior) is unaffected: `RolesForIDsAndGroupNames` then degrades to exactly `RolesForIDs`' own output, proven by a dedicated regression test (`TestAccessGuard_RolesForIDsAndGroupNames_NoGroupConfigMatchesRolesForIDsExactly`).
  - This is gated on the target's **email domain** (`isWso2Email`), not `userType` -- a wso2.com address is reserved for WSO2 staff regardless of what `userType` the backing data source happens to have recorded for that row, the same edge case `withExternalAccountStatus` (`internal/handler/user_external_account.go`) already special-cases to skip its own SCIM "external" org lookup for a wso2.com address even when `userType` isn't `internal`. A wso2.com account mistakenly tagged `external` still has a real Asgardeo CSM role assignment worth showing; a non-wso2.com address gets no `csmPlatformRoles` field at all, whatever its `userType` says. Best-effort like every other `GetUser` enrichment (teams, external-account status): a failure at either SCIM step, or no AccessGuard wired, leaves `csmPlatformRoles` absent entirely, never a failed request.
  - `GET /users/{id}` also reports the target's own Asgardeo UUID as `asgardeoUserId`, for support to copy: `withPortalRoles` sets it from the `SearchUser` result it already has (so it is still reported when the role read after it fails), `withExternalAccountStatus` from `SearchExternalUser`, whose request asks for the `id` attribute explicitly because a SCIM search only returns what it is asked for. Absent when the user has no account in that org or the lookup failed; the profile shows "Not available" then.
  - SCIM's role-list attributes do **not** follow the JWT `roles` claim's "bare string or array of strings" convention (`middleware`'s own unexported `stringList`) — against a real SCIM service each comes back as an array of `{value, display, audienceType, ...}` objects instead (confirmed live: the naive string-array assumption failed every `GetUser` call for an internal user with `"json: cannot unmarshal object into Go value of type string"`). `scim.scimRoles` (search responses) and `scim.scimRoleAssignments` (`GetUserByID` responses) each have their own `UnmarshalJSON` accepting a bare string, an array of strings, a bare object, and an array of objects, since Asgardeo's own singular/plural convention elsewhere means a bare single value can't safely be ruled out either, even though only the array-of-objects shape has actually been observed. **`value` on that object is the role resource's own opaque id (a UUID), not its name** — extracting it instead of `display` was a second bug found in the same original fix, confirmed live: a role id is a UUID and never a readable string, so anything trying to recognize a role by matching against `Value` would always silently match nothing. `display` is the actual role name, in whatever convention this deployment's Asgardeo org actually uses; this package doesn't assume, strip, or otherwise special-case its shape.
- The role check is separate from resource-level guards inside handlers (e.g. the assigned-engineer check on public case comments) — both must pass.
- **`PermViewAllDashboards` (CS engineer and admin) is the one permission with no route.** A `dashboard.Dashboard` may set `"restricted": true`; `DashboardHandler` calls the newly-exported `AccessGuard.Permits(perm, roles)` itself to filter it out of `GET /dashboards` and 403 a direct `GET /dashboards/{id}` for anyone else, while both routes stay `PermView` so the list route still runs for every viewer. `Permits` exists specifically for this — a handler that must gate one specific resource against a caller's roles from inside its own logic, not a whole route via `Require`.
- Handler tests call handlers directly and bypass the guard; test the guard in `access_test.go`. `dashboards_test.go`'s `withRestrictedDashboard` temporarily swaps the package-level `dashboard.Active()` registry for one that adds a `Restricted` dashboard, restored via `t.Cleanup` — every other test in that file depends on the shared two-dashboard fixture's exact count, so never add a permanent third dashboard to it.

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

## `product_team`: viewing incidents and commenting, except on restricted projects

A role for internal product-team members who need to see Incidents and comment on them, but
nothing else in the Operations area (change requests, problems, incident tasks, outages,
alerts) — and who may be blocked from commenting on a configured set of projects.

**Named for the audience, not the capability — a deliberate departure from `worknote_creator`/
`comment_updater`'s own naming convention.** Those two are named for the one ability they add
(`PermCreateWorkNote`/`PermUpdateDeleteComment`) because that is genuinely all they ever grant.
`product_team` is named for *who holds it* instead, the same way `security_team` is: it is meant to
be a reusable audience bucket for this specific group of internal staff, one that is expected to
gain further capabilities later (e.g. viewing service requests) without needing a second role or a
rename — "incident commenter" would have been accurate only for what this role grants *today*, and
would have stopped describing the role the moment anything else was added to it. If a future
capability for this audience doesn't fit the existing `PermViewIncidents`/`PermCreateIncidentComment`
pair, add a new permission and widen this role's own allowed-set in `NewAccessGuard`, the same way
`security_team` already composes several permissions under one audience name — don't invent a second,
narrower role for the same people.

- **Two new permissions, same route-floor-widening shape `worknote_creator`/`PermCreateWorkNote`
  already establishes.** `PermViewIncidents` (`access.go`) is registered in place of
  `PermViewOperations` on exactly the incident-specific read routes — `POST /incidents/search`,
  `POST /incidents/aggregate`, `GET /incidents/create-defaults`, `GET /incidents/{id}`,
  `POST /incidents/{id}/comments/search`, `POST /incidents/{id}/activities/search` — and is held
  by `cs_engineer`/`admin`/`security_team` (the identical set `PermViewOperations` grants) plus
  `product_team`. Every other Operations-area route stays on `PermViewOperations`, which is
  what keeps this capability pair scoped to incidents alone, today. `PermCreateIncidentComment`
  is registered on `POST /incidents/{id}/comments` in place of `PermWrite`, held by `product_team`
  ∪ `cs_engineer` ∪ `admin`.
- **The project restriction is in-handler, not a permission, and is keyed by project *type*, not
  project key.** `IncidentHandler.CreateIncidentComment` computes `hasFullWrite :=
  h.access.Permits(PermWrite, user.Roles)` (the same shape `CreateCaseComment`'s own worknote-only
  branch uses) and, only when `!hasFullWrite`, parses `project.subscriptionType` out of the
  `GetIncident` response it already fetched for the existence check and refuses (403) when that
  value is in `PRODUCT_TEAM_INCIDENT_RESTRICTED_PROJECT_TYPES` (comma-separated `subscriptionType`
  values -- entity-service's `IncidentProjectRef.SubscriptionType`, itself derived from
  `project_type.name`; see that repo's own `CLAUDE.md` for the mapping -- loaded by
  `loadProductTeamRestrictedProjectTypes` in `main.go`, same shape/no-committed-default posture as
  `CSM_ANNOUNCEMENT_EXCLUDED_PROJECT_KEYS`). A `cs_engineer`/`admin` caller (`hasFullWrite`) is never
  restricted, whatever this list contains. Unset/empty means nobody is restricted — the opt-in
  default, not a lockout. **The real-world value this is configured with today is
  `managed_cloud_subscription`** (Managed Cloud Subscription projects) — not hardcoded anywhere in
  this codebase, purely a deployment's own `PRODUCT_TEAM_INCIDENT_RESTRICTED_PROJECT_TYPES` value, same
  as every other project named here is config-driven, never code-driven. This is why
  `IncidentView`/`project.subscriptionType` had to be added to entity-service's own response first
  (see that repo's own `CLAUDE.md`). An incident with no linked project, or one whose project
  carries no `subscriptionType`, has no type to match and is deliberately **not** restricted.
- **The restriction is only as good as the id the forwarded body carries, so `injectReferenceFields`
  (`cases.go`) drops every caller spelling of `referenceId`/`referenceType` before injecting the
  URL's own.** Go marshals a map's keys sorted and entity-service's decoder lets the last
  case-insensitive match win, so a body with `"referenceid": "<other incident>"` used to sort after
  the injected `referenceId` and override it upstream — a `product_team` caller could pass the
  check against an unrestricted incident's URL while the comment landed on a restricted one. Caught
  in review; `inject_reference_fields_test.go` pins it for every caller of the helper.
- **Beyond comments, `product_team` may also assign an incident to itself and attach files to incidents -- nothing else.** `PermAssignIncident` is the route floor of `PATCH /incidents/{id}` (`product_team` ∪ `cs_engineer` ∪ `admin`); `IncidentHandler.authorizeAssignToSelf` narrows a caller without full `PermWrite` (`productTeamPatch`) to bodies made only of `assignedEngineerId` (the caller's own platform user id, i.e. claiming), `state` and the `resolutionCode`/`resolutionNotes` that go with it, matched case-insensitively with each key allowed once (a second spelling or any other field is a 403), and carrying at least a claim or a state. A state change is allowed only on an incident already assigned to the caller, or an unassigned one claimed in the same patch (the incident page's In Progress button sends `{state, assignedEngineerId}`); the existing state-transition table and the close-only-by-assignee rule still apply after it, so it is the same Change state menu a CS engineer has. `ensureUserProvisioned` runs first, and every form is refused on a restricted project type. Creating an incident (`POST /incidents`) and every other edit stay `PermWrite`. `PermUploadAttachment` is the route floor of the upload initiate/chunks/confirm routes (`PermWrite`'s holders plus `product_team`); `StoredAttachmentHandler.InitiateUpload` narrows a caller without full `PermWrite` to a `parentId` that `GetIncident` resolves (so only incidents; a draft upload with `projectId` is refused), outside the restricted types, and a nil guard fails closed. The chunk and confirm routes are keyed by the upload id initiate created and authorized by entity-service for the caller, so they need no narrowing here. Deleting an attachment stays `PermWrite`.
- **`PATCH /incidents/{id}` forwards `closeOutages`** (outage id and optional end, validated as UUIDs here): an incident can't be resolved, closed or cancelled while one of its outages is open, and entity-service answers 409 naming the outage unless it is listed to be closed in the same request. The 409's words reach the caller (`mapUpstreamError`). A `product_team`-only caller can't send it (`productTeamPatch` allows only its four keys), the same as it can't write outages (`PermWrite`), so such a caller who resolves an incident with an open outage gets the refusal and a CS engineer has to close the outage first.
- **`AUTH_PRODUCT_TEAM_ROLES`** follows the same unconfigured-is-normal posture as
  `worknote_creator`/`comment_updater`: `cs_engineer`/`admin` already hold both permissions
  regardless, so an unset variable is not a lockout and startup does not warn about it.
- **Grantable via the existing "Grant role" admin feature, no new UI.** `product_team` is a
  candidate in `ResolveGrantableRoles` (`grantable_roles.go`), so once `AUTH_PRODUCT_TEAM_ROLES`
  and its entry in `ASGARDEO_ROLE_IDS` are configured, it appears in `GET /roles/grantable` and the
  webapp's Grant role dialog like any other role — no dedicated route or dialog was added for this.
- **`product_team` also reads the Team Schedule, narrowed to its own SME teams, read-only.** It holds no `PermView`, so on its own it reaches none of the schedule (and a plain viewer's own role never offers it); `PermViewSmeSchedule` (every `PermView` holder plus `product_team`) is the route floor of exactly six reads: `GET /team-schedule/catalogue`, `POST /team-schedule/{assignments,absences,engagement-allocations,public-holidays}/search` and `GET /team-schedule/edit-markers`. Every other schedule route stays `PermView` or `PermWrite`, so a `product_team` caller gets nothing of paging, alerts, on-duty, activity or the editors. `ScheduleHandler.smeScopeFor` (`schedule_sme_scope.go`, wired by `WithSmeScope(accessGuard, customerEntityClient)` in `main.go`) narrows a caller who holds `product_team` but neither `PermWrite` nor `comment_updater` (`smeLimited`; `viewer` or another read role beside it does not lift it, while `comment_updater` keeps its own behaviour): it resolves their platform id (`GET /users/me`), reads the catalogue and keeps the SME teams whose active members include that id. The catalogue is filtered to those teams (with their members) and the rotas they run; the rota searches are rewritten to `teamKeys` = those teams, plus `family: SME` for an assignments search only (an absences search has no `family` field and entity-service decodes it strictly, so it gets none; every spelling of both keys is dropped first, naming another team is a 403, and a body that is not a JSON object is a 400); `userIds` bodies naming anyone off those teams are a 403; edit markers are filtered to their people and recounted. A failed lookup, or a caller on no SME team, is refused or sees nothing, never everything. A holder of `PermWrite` as well (a `cs_engineer` or `admin` who also has `product_team`), or of `comment_updater`, is not narrowed and costs no lookup; neither is anyone without `product_team`. A nil guard means no narrowing, so `team_schedule_routes_test.go` pins both the six routes and the wiring. Membership is whatever the catalogue's `members` lists: `team_member` for ordinary SME teams and `sme_git_issue_member` for the Product SME (Git issue) teams, which entity-service unions into the same field; a person on two SME teams sees both.
- **Known gap: incident tasks are not covered.** `IncidentTaskHandler`'s own routes (`/incident-tasks*`)
  stay on `PermViewOperations`, unchanged — widening them to `PermViewIncidents` too was out of scope for
  this role's first cut, since they're a separate handler/route group from the incident routes themselves.
  A `product_team` caller may therefore see a 403 on an incident-task read even while the rest of
  an incident's detail page loads fine (see `apps/csm-portal/webapp`'s own `CLAUDE.md` for the webapp-side
  note on this same gap).

## Salesforce resync (`POST /salesforce/resync/preview`, `POST /salesforce/resync/apply`)

Admin-only (`PermAdmin`), thin pass-through in `internal/handler/salesforce_resync.go`: the preview compares one
account's or project's Salesforce data with the database (writes nothing), the apply overwrites the components the
admin chose. The entity service owns the comparison, re-checks admin and serialises resyncs per target; this layer
validates only the obvious (scope is `account` or `project`, `id` non-empty, apply has at least one component) and
forwards the body unchanged. It maps errors with `mapUpstreamError`, not the Generic mapper, so a 409 (a resync is
already running for the target) and the entity service's validation 400 reach the admin with their reason; 403 and 404
keep the fixed messages and 5xx never echoes the upstream body. The request body is never logged (it carries ids).
A resync can take about a minute, which is the same as the default `ENTITY_SERVICE_TIMEOUT` and `REST_WRITE_TIMEOUT`
(60s each): raise both together if resyncs start timing out.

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

## Security Center access (PermViewSecurityCenter / PermViewSecurityReportCases)

Security Center (the webapp's Security reports + Vulnerabilities tabs) is restricted to `cs_engineer`,
`admin` and `security_team` — every other role, even though it holds `PermView`, is denied. This needed
two different mechanisms, because the feature isn't backed by its own exclusive routes:

- **`/products/vulnerabilities/search` and `/products/vulnerabilities/{id}`** are genuinely
  Security-Center-exclusive, so they're gated the ordinary way: `route(..., handler.PermViewSecurityCenter, ...)`
  in `cmd/server/main.go`. `PermViewSecurityCenter` is held by `cs_engineer`/`admin`/`comment_updater`/
  `security_team` only — `viewer` does not hold it, and reading these two routes is unaffected by the
  API-only change below.
- **`POST /cases/search`** is the shared, generic case-search endpoint every case-type tab uses
  (Support, Operations sub-tabs, Engagements, Security reports) — it stays registered at `PermView`,
  since narrowing that route-level permission would lock out every other tab too. Instead,
  `CaseHandler.SearchCases` inspects the request body itself: `caseSearchTargetsSecurityReports`
  (`internal/handler/cases.go`) reads the generic filter expression (`filters.filters[]`, and each
  `filters.anyOf[]` branch) for a `{field: "type", op: "in", values: [...]}` predicate naming
  `security_report_analysis`, and if one is found, additionally requires `PermViewSecurityReportCases`
  (not `PermViewSecurityCenter` itself) via `CaseHandler.access` (wired with `WithAccessGuard`, the
  same pattern `UsersHandler` uses) — a caller holding neither gets 403 instead of the search running.
  This only catches an *explicit* request for that type, the same way Security Center's own
  `caseTypes`-locked search (`CsmIssuesView`, webapp) always sends one; a hypothetical unfiltered
  "every case type" search that happens to also return security-report rows is a known, narrower gap,
  not handled here.
  - **`PermViewSecurityReportCases` is a deliberately separate, narrower permission from
    `PermViewSecurityCenter`** — held by everyone `PermViewSecurityCenter` holds (`cs_engineer`/
    `admin`/`comment_updater`/`security_team`) *plus* `viewer`, added by explicit request so `viewer`
    callers can fetch/search `security_report_analysis` cases over the API without also gaining
    `/products/vulnerabilities/*` access, which stays on `PermViewSecurityCenter` alone. This is an
    **API-only** change — the webapp's own Security Center nav/tab gating (`canUseSecurityCenter` in
    `portalAccess.ts`) is untouched, so a `viewer` still sees no Security reports/Vulnerabilities tab
    in the UI; they can only reach this data by calling the API directly.
  - **`service_request` cases have no equivalent gate at all, and never did.** `caseSearchTargetsSecurityReports`
    only ever matched `security_report_analysis`; every `PermView` holder (`viewer` included) could
    already search/fetch `service_request` cases over the API the whole time — the "only admin/cs_engineer
    can view SR" behavior some callers observe is purely the webapp's own Operations nav gating
    (`canUseOperations`), not a backend restriction, and is unaffected by this change.
- **`GET /cases/{id}` has no equivalent check, deliberately.** `CaseView.type` (entity-service's own
  `openapi.yaml`) is only populated for ServiceNow cases — null on Postgres — so there is no reliable
  way for this handler to tell a security-report case apart from any other by inspecting the response
  alone, and a check that silently does nothing on one data source would be worse than no check at
  all (it would look like protection without being any). See `CaseHandler.WithAccessGuard`'s own doc
  comment for the full reasoning. **This is not a hard per-case-type ACL** — only an *explicit*
  `security_report_analysis` type filter on `POST /cases/search` is blocked for a caller holding
  neither `PermViewSecurityCenter` nor `PermViewSecurityReportCases` (see the unfiltered-search caveat
  above); a search that targets some other type, or no type at all, is not inspected for this and can
  still return security-report rows (ids included) in its result set if the upstream query happens to
  match any. A caller who obtains an id this way, from a pre-existing bookmark, or by guessing, can
  still fetch it directly by `GET /cases/{id}`. Closing either gap fully needs entity-service itself to
  resolve and enforce it (it has reliable type data on either data source), not this BFF layer.

## PATCH /projects/{id}: closureState and suspensionProcessOverridden require PermManageProjectClosureState, the onboarding fields PermManageOnboarding, every other field PermWrite

Same mechanism as `caseSearchTargetsSecurityReports` above, applied to a write instead of a search:
`PATCH /projects/{id}` is registered at the `PermUpdateProject` route floor (`cs_engineer` ∪ `admin` ∪
`onboarding_lead`, see the `PermManageOnboarding` entry above), and `ProjectHandler.UpdateProject` then
checks each field group itself: every other field on this endpoint (`hasAgent`, `hasKbReferences`, the
three closure sub-state fields, `suspensionProcessState`) needs `PermWrite`, which is ordinary
`cs_engineer` territory — re-gating the whole route to `PermAdmin` would lock `cs_engineer` out of
fields nobody asked to restrict. `closureState`
(entity-service's direct, Postgres-only override of a project's overall closure status — see that
repo's own `CLAUDE.md`, "PATCH /projects/{id}: closureState is a direct admin override") needs the narrower
`PermManageProjectClosureState` (admin or the `project_state_manager` role; see the bullet under "Access control"): an admin or that role can set a project to OPEN/READ_ONLY/CLOSED/RESTRICTED/
SUSPENDED directly, bypassing the usual derivation from the three sub-state fields, and that's an
admin-only action by product decision, not something every `cs_engineer` should be able to flip.

`ProjectHandler.UpdateProject` inspects the raw request body itself: `projectUpdateTargetsClosure`
(`internal/handler/projects.go`) reads the top-level keys as a case-insensitive token stream (mirroring
`caseCreateTargetsAnnouncement`'s own reasoning: entity-service's JSON decoder matches a key to a
struct field without regard to case, so a check that only looked for one spelling could be walked
around by a body that spells the key differently) and, if `closureState` or `suspensionProcessOverridden` (entity-service's flag that exempts a project from the automatic Account Closure Process, Postgres only; both keys share one check) is present at all — even an
explicit `null` — additionally requires `PermManageProjectClosureState` (`project_state_manager` or `admin`) via `ProjectHandler.access` (wired with
`WithAccessGuard`, the same pattern `CaseHandler`/`UsersHandler` already use). A caller holding
`PermWrite` but not that permission (a plain `cs_engineer`) gets 403 and the entity service is never
called; every other field on the same PATCH is unaffected and keeps reaching the entity service for a
caller holding `PermWrite` (the onboarding fields, including the four dates, are checked the same way against
`PermManageOnboarding`). A nil `access` (no guard wired) fails closed, same as every other
in-handler permission check in this codebase.

## PATCH /cases/{id}: reopening a closed case requires PermAdmin

Closed is terminal for every other caller — `state.go`'s `nextStates(caseStateClosed)` returns
`[]string{}`, matching entity-service's own `case_state_transitions.go` (neither table has an entry
for closed). `CaseHandler.PatchCase` carves out one exception: when the current state (fetched via
`GetCase`, same lookup the existing transition check already does) is closed and the requested
`state` is anything else, it requires `PermAdmin` via `h.access` instead of running the ordinary
`isValidStateTransition` check, which would always reject it. A caller without `PermAdmin` (or no
access guard wired) gets 403, same as `ProjectHandler.UpdateProject`'s admin-only fields above.

On success, `sanitizeAdminReopenAttrs` (`state.go`) rewrites the forwarded body itself rather than
passing the client's own JSON through: it strips whatever the client sent for `adminReopen`
unconditionally and re-adds it as the literal `true` only for this one, already-permission-checked
transition — entity-service's `UpdateCaseRequest.AdminReopen` never sees a client-supplied value,
regardless of what a raw API caller sends. `reopenReason` (optional, free text) rides along only in
that same case and is otherwise stripped too; entity-service stores it write-only (never returned
by any response, never shown in the UI — see its own `CLAUDE.md`, "Case state-transition legality").
Reopening this way also skips the usual SLA recompute and `case.status_changed` email, by design.

## Stored attachments (`internal/handler/stored_attachments.go`, `stored_attachments_blob.go`)

Attachment files live in Azure Blob Storage, and **entity-service is the only service that talks to it**: this backend holds no storage credential, imports no storage library, and never sees a storage key. The routes below forward to entity-service's stored-attachment API (the request field is `type`: `work_item`, `comment` or `deployment`), next to `POST /attachments/search`, which lists a case's attachments. There is no base64 or ServiceNow attachment route: the older `POST /attachments`, `GET`/`PATCH`/`DELETE /attachments/{id}` and `GET /attachments/{id}/content` are removed, and a create-case body carries no file bytes (a security report's files are uploaded first as drafts of the project, `type: "work_item"` with `projectId`, and `POST /cases` names them in `attachmentIds`; entity-service refuses a security report with none, and this service forwards the create body untouched, so the ids reach it as sent). A browser's chunk is forwarded to entity-service as it arrives and a download is streamed back from it (`stored_attachments_blob.go`); entity-service keeps the access check (row-level security, with the caller's own token, which `entity.CustomerEntityClient` forwards as `x-user-id-token`), the size/type rules and the files. The module permission is the route's own (`PermWrite` to upload and delete, `PermDownloadAttachment` to read), so the handler only checks `type`.

| Route | Permission | Does |
|---|---|---|
| `POST /attachments/upload` `{type, parentId \| projectId, name, contentType?, sizeBytes}` | `PermUploadAttachment` | relayed untouched; no storage address comes back, only `attachmentId`, `maxBytes` and `directUpload` (true for a large file that may go straight to Azure through the signed links of `POST /attachments/{id}/upload-links`). For `type: "comment"` exactly one of `parentId` (an existing work item) or `projectId` (a UUID; a draft description image uploaded before the case exists, linked at create) is required, else 400; a `work_item` upload may also carry `projectId` (a draft security report file, linked by `attachmentIds` on create; entity-service validates it) |
| `PUT /attachments/upload/{id}/chunks/{index}?type=` | `PermUploadAttachment` | checks the id, index, `type` and a declared length of at most 8 MiB, then forwards the bytes to entity-service (`PutStoredAttachmentChunk`); entity-service checks access again for every chunk |
| `GET /attachments/upload/{id}/chunks?type=` | `PermUploadAttachment` | the stored chunks, to resume (entity-service's answer, as it is) |
| `POST /attachments/upload/{id}/confirm` `{type, chunks}` | `PermUploadAttachment` | forwards only `type` and `chunks`: entity-service commits the blocks, reads the real size, runs the checks and removes a file it refuses |
| `GET /attachments/download/{id}/content?type=` | `PermDownloadAttachment` | streams entity-service's response, a single `Range` supported; always `attachment` + `application/octet-stream` |
| `GET /attachments/inline/{id}/content` | `PermDownloadAttachment` | streams entity-service's response; only four image types are shown inline. Entity-service moves a description image from the project's drafts folder to its work item's on the first read after its case exists |
| `GET /attachments/limits` | `PermView` | entity-service's `{maxFileBytes, maxInlineImagesTotalBytes}`, relayed untouched with `Cache-Control: private, max-age=300` (the webapps read their upload limits here instead of configuring them); `PermView` because every role that can upload holds it |
| `POST /attachments/delete` | `PermWrite` | entity-service deletes the row (the uploader, or a portal admin) and then the file. The backend rebuilds the body for entity-service (`withAdminDelete`): it drops any `asAdmin` key the browser sent, under any spelling, and sets `asAdmin: true` only when the caller's token roles give `PermAdmin` (`AccessGuard.Permits`). Entity-service honours the flag only from this backend's client id, so a forged flag does nothing |

**The file client.** `entity.CustomerEntityClient` has a second `http.Client` (`fileHTTP`) for these routes, with **no total timeout** (the ordinary 60 s one would cut off a large download or a slow chunk; the OAuth2 helper copies the token fetch's own 10 s timeout onto the client it returns, so it is cleared explicitly, `TestFileClientHasNoTotalTimeout`). Each file call is bounded by a deadline the handler puts on its context (`attachmentChunkDeadline` 10 min per chunk, `attachmentStreamWriteDeadline` 30 min per download), and the handler extends the server's read and write deadlines for the same calls. Only the file's own headers are passed on (`streamedHeaders`); `X-Content-Type-Options: nosniff` and a sandboxing CSP are always set here too. A 416 from entity-service becomes `entity.RangeNotSatisfiableError` so its `Content-Range` reaches the browser. Entity-service answers refusals in words written for the person ("This case is closed...", "Only the person who uploaded an attachment can delete it", "too many file transfers are in progress"); `mapStoredAttachmentError` passes the 400, 403, 409 and 429 messages on (read only from its JSON envelope, never a raw body), maps 404, 401 as usual, 410 to `attachment_removed`, 502/503/504 to 503 and anything else to a fixed fallback.

**Direct links for large files.** When entity-service has direct transfers on, the upload start answers
`directUpload: true` for a large file, and two more routes relay entity-service's signed links untouched:
`POST /attachments/{id}/upload-links?type=` (one write-only link per chunk) and
`POST /attachments/{id}/download-links?type=` (a read-only download link). The permission is PermUploadAttachment to get upload links, PermDownloadAttachment for a download link; entity-service does the access
check. The links are credentials: the answers are never cached and neither the links nor the answers are logged
(a failed call logs only a summary of the error). The chunk route and the content route stay, as the fallback.

**Config.** None of this backend's own: `AZURE_STORAGE_*` belong to entity-service. The orphan-file cleanup (`POST /attachments/uploads/cleanup`) is entity-service's too.

## Redacting raw base64 inline images (`internal/handler/inline_image_redact.go`)

A pasted screenshot in a comment or case/incident/change-request description is stored as a real,
`PermDownloadAttachment`-gated attachment and referenced by id. Content authored before that
— never went through that extraction: the image stays as a raw `data:image/...;base64,...` `<img>`
src embedded directly in the comment/description HTML itself, which every read response already
returns to *any* caller holding `PermView` — there is no separate attachment resource for
`PermDownloadAttachment` to gate. Found live: a `viewer`/`escalator` role, neither of which holds
`canDownloadAttachment`, could see a pasted screenshot in a case comment although referenced attachments
were correctly gated.

`redactRawBase64Images` strips the base64 payload out of raw response bytes (a compiled regex over
`data:image/...;base64,<payload>`, replaced with a short inert placeholder that still starts with
`data:image/` — the frontend's own `useResolvedInlineImageHtml` still recognizes and hides it, see
`apps/csm-portal/webapp`'s own `CLAUDE.md`) for a caller who fails `shouldRedactInlineImages` (no
`PermDownloadAttachment`, or `access == nil`, which fails closed the same way `CaseHandler`'s own
Security Center check does). It operates on the raw `[]byte` response — comment/description HTML
appears under different field names across endpoints (`content`, `bodyHtml`, `description`, ...) and
this backend already treats these responses as raw passthrough (see "Response shape" below); a
byte-level substitution keeps that convention and can't miss a field by name the way a typed reshape
could.

**Wired into every read response that can carry comment/description HTML**: `CaseHandler.SearchCases`/
`SearchCaseComments`/`SearchCaseActivities`/`GetCase`, `IncidentHandler.SearchIncidents`/`GetIncident`/
`SearchIncidentComments`/`SearchIncidentActivities`, `ChangeRequestHandler.SearchChangeRequests`/
`GetChangeRequest`/`SearchChangeRequestComments` — each calls `WithAccessGuard` at construction (same
pattern as `CaseHandler`'s own Security Center wiring) and checks `shouldRedactInlineImages(h.access,
user.Roles)` immediately before its final `writeJSON`. A *create* endpoint (`CreateCaseComment` and
its incident/change-request equivalents) is deliberately **not** redacted: the caller is the one who
just submitted that exact content, so echoing it back leaks nothing new to them.

This is the server-side half of a two-part fix — `apps/csm-portal/webapp`'s own `denyRawBase64`
mitigation (added first, still in place) only ever hid the image *after* the bytes had already
reached the browser; this is what stops them being sent at all to a caller who shouldn't see them.

## Standard changes (`internal/handler/standard_changes.go`)

Operations > Change requests > Standard changes: the CAB-approved standard change templates and the proposals that
create, revise or retire them (entity-service CLAUDE.md, "Standard changes"). The thirteen routes
are a thin proxy (`CustomerEntityClient.StandardChangeCall`, the path built from validated UUIDs
only): reads are `PermViewOperations`, every write `PermWrite`. Who may act on a given template or
proposal (the proposer edits and submits, a CAB member other than the proposer decides, the owner
or a CAB member suspends) is entity-service's decision, so a 400 / 403 / 404 / 409 keeps its
message and `errorCode` (a 403 here is a reason the page shows, unlike `mapUpstreamError`'s generic
one); a 5xx is the generic fallback. Suspend's body `{reason}` is optional (`optionalBody`: empty
is forwarded as none, otherwise a JSON object under the 1 MiB cap). A change request raised from a template is an ordinary
`POST /change-requests` carrying `standardChangeTemplateId`, `standardChangeTemplateVersionId` and
`standardChangeParameters`, forwarded like every other create field. A template is one customer's
(entity-service migration 0254): templates and proposals carry `customer` {id, name}, the search
bodies' `accountId` filter and a proposal's `accountId` pass through raw, and raising a change request
from a template for another customer's project (or none), or a PATCH moving it there, is entity-service's
400 `standard_change_template_other_customer`, echoed with its message and code by `mapUpstreamError`
(`standard_change_customer_test.go`).
## A comment author's `isInternal` passes through untouched

`POST /cases/{id}/comments/search` (and the incident / change-request comment
searches) are raw `[]byte` passthroughs, so the `createdBy.isInternal` flag
entity-service now sets on a comment author (true when the author's email
resolves to an INTERNAL-type user; see that repo's own `CLAUDE.md`) reaches the
webapp with no code change here — only `openapi.yaml`'s `UserReference` schema
documents it. The webapp's comment bubble badges a staff author from it; it is
deliberately not derived in this backend from the token or an extra user
lookup.

## WSO2 Cloud requests (`internal/handler/wso2_cloud_requests.go`, `internal/wso2cloud`)

The WSO2 Cloud tab's requests (upgrade or delete an organization; lock, unlock, disable, enable or
delete a user), stored by entity-service (`/wso2-cloud-requests`, migration 0311). Same paths here:

| Route | Permission | Notes |
|---|---|---|
| `POST /wso2-cloud-requests` | `PermWrite` | requester taken from the token by entity-service; an upgrade's `planCode` must be a configured plan of its `product`, and its `region` one this deployment reaches (400 here) |
| `POST /wso2-cloud-requests/search`, `GET /wso2-cloud-requests/{id}` | `PermViewOperations` | |
| `POST /wso2-cloud-requests/{id}/resolve` | `PermApproveWso2CloudRequest` | `wso2_cloud_approver` (`AUTH_WSO2_CLOUD_APPROVER_ROLES`) or admin; not cs_engineer |
| `DELETE /wso2-cloud-requests/{id}` | `PermWrite` | the requester or an admin (`PermAdmin`), checked in the handler; a nil guard lets only the requester |
| `GET /wso2-cloud/organizations/{orgId}/subscriptions` | `PermViewOperations` | the org's product subscriptions, from its region's WSO2 Cloud (`?region=`, optional with one region); 503 when not connected; 404 "not found in the <REGION> region" when that region answers 404 or 400 |
| `GET /wso2-cloud/ai-credits`, `GET /wso2-cloud/ai-credits/stats` | `PermViewOperations` | the organizations' console agent AI credit usage and totals in a region (`?region`, `?period=current\|previous`; the list pages with `?limit` 1-100, `?offset`); 404 "not available in the <REGION> region yet" when billing has no such metric there; 503 when not connected or billing could not answer |
| `GET /wso2-cloud/organizations/{orgId}/ai-credit-overrides` | `PermViewOperations` | one organization's AI credit overrides, active and ended, read only when a raise is requested (never per row of the list) |
| `GET /wso2-cloud/regions` | `PermViewOperations` | the regions this deployment reaches (`WSO2_CLOUD_REGIONS`; dry_run: us and eu; not connected: none) |
| `GET /wso2-cloud/plans` | `PermViewOperations` | `WSO2_CLOUD_ENTERPRISE_PLANS`, product to `[{code, label}]`; the key is the product code the subscription shows, not a short name, so a product with no key cannot be upgraded |
| `GET /wso2-cloud/organizations/{orgId}`, `GET /wso2-cloud/users/{userId}` | `PermUsePlg` | an org's name and handle, a user's email, from WSO2 Cloud's Directory API (`?region`; without it the regions are asked in turn, US first, until one knows the id); `Cache-Control: no-store`; 404 when no region knows the id, 429 over this backend's per-user limit, 503 not connected or the Directory API's own rate limit |
| `POST /wso2-cloud/organizations/lookup` | `PermUsePlg` | the one org whose handle matches exactly, case ignored (`{"handle"}` in the body, never the URL, never logged; `?region` as above); the Directory API has no partial, name or email search. 400 not a handle (2 to 63 lower-case letters, digits, hyphens, first a letter or digit), 404 none, 409 more than one, 429 and 503 as above |
| `GET /wso2-cloud/organizations/{orgId}/salesforce` | `PermViewOperations` | the org's Salesforce record and account, from entity-service |
| `GET /wso2-cloud/organizations/{orgId}/monthly-active-users` | `PermViewOperations` | the org's monthly active users (different people who used the WSO2 Cloud console), newest month first, `?months` 1-24 (default 12), from entity-service; counted daily from Moesif by csm-scheduled-tasks' `wso2_cloud_mau`; counts only |
| `GET /wso2-cloud/salesforce-accounts/{accountId}` | `PermViewOperations` | check an Account id before raising a customer upgrade; the id is validated here |
| `PUT /wso2-cloud-requests/{id}/salesforce-link` | `PermApproveWso2CloudRequest` | retry a failed Salesforce link |

- **An upgrade follows WSO2 Cloud's billing admin API guide** (base path `/admin/api/v1`; the `upgrade` steps of
  WSO2 Cloud's own admin script): it moves one subscription to an Enterprise plan billed by wire transfer. The request
  names `subscriptionId`, `product`, `planCode`, optionally `previousPlanCode`, and `contractEnd` (the contract's last
  day). `BillingApplier` reads the subscriptions (`ErrSubscriptionGone`, 409, when it is no longer there; `ErrSubscriptionProduct`, 409, when its product is not the
  request's, whose plans the `planCode` was checked against). One
  already on the plan is not changed again (the guide's step 2); only the request's `contractEnd`, when it has one,
  is sent (`UpdateContract`, `{contract_end, notes}`, the guide's "extend a contract"), so an approval is never
  recorded with its contract end unapplied. It then picks the organization's active wire billing
  account: none, it creates one (`{"channel":"wire"}`); one, it reuses it; several, the one the subscriptions are on,
  else `ErrBillingAccountUnclear` (409, `wso2_cloud_billing_account_unclear`) and nothing is created. Last,
  `PATCH /organizations/{org}/subscriptions/{id}` with `billing_period: monthly` (how often WSO2 Cloud invoices and
  resets usage, whatever the contract's length), `notify_customer: false`, `contract_end` (left out when the
  request has none: WSO2 Cloud then runs the term one year), and the notes ("CSM portal request WCR…: <note>", the
  requester's optional `reason`).
- **An approval is applied before it is recorded, under a claim.** The handler checks the `/resolve` body as
  entity-service decodes it (`decodeWso2CloudDecision`: `status` and `remark` only, any key case, nothing
  after the object; 400 before anything else), reads the request, refuses (409) one that is not pending and
  (403) the requester's own (`sameWso2CloudPerson`: the same name before the @ on any company domain, as entity-service
  compares them; the cancel rule uses it too), then claims it (entity-service `POST /wso2-cloud-requests/{id}/claim`, 409 with
  its reason when someone else's approval is already being applied), calls `wso2cloud.Applier.Apply` with the
  request as the claim returned it (not the copy read before, so a billing account an earlier attempt recorded
  is reused), and only when that worked posts `/resolve`, which drops the claim. An approval's remark is checked
  as entity-service checks it (trimmed, no NUL, at most 2000 characters) before anything is applied. The
  `/resolve` of an applied change is retried twice more on a 5xx or no answer, on a detached context; a retry refused with a 409 reads the
  request again, and approved means an earlier attempt was recorded and only its answer was lost (a success). A failed apply (or a failed subscription
  re-check) releases the claim (`DELETE .../claim`, on a detached 5s context); a claim left behind lapses
  after 5 minutes. While claimed, the request cannot be rejected or cancelled, and a second approval (a
  double click) is refused instead of applying the change twice. For an upgrade `BillingApplier` records the
  wire billing account it picked or created on the request through entity-service's
  `POST /wso2-cloud-requests/{id}/billing-account` (`billingAccountRecorder`), then updates the subscription. A
  recorded account is reused and a subscription already on the plan gets only its contract end, so a failed
  approval can be approved again. Recording it is tried up to three times on a 5xx or no answer, on a detached
  context. An account created but still not recorded is logged at ERROR with its id; a retry finds it as the
  organization's only wire account and reuses it. A resolve that fails after the apply is logged at ERROR with `alert=wso2_cloud_approval_not_recorded` and ids
  only (`wso2_cloud_alert.go`; alerts match on that key, so never rename it); its claim is kept until it lapses, and the
  approver is told (503) to approve again in 5 minutes, which is safe. A rejection is forwarded
  straight away.
- **Customer and internal upgrades.** An upgrade names `upgradeKind`. A customer upgrade names a Salesforce
  account with an active subscription and one of its projects, which the org is linked to (entity-service checks both
  on create; the body is forwarded as it is, so `salesforceProjectId` needs nothing here; see its `CLAUDE.md`, "WSO2 Cloud requests:
  the Salesforce side of an upgrade"). **Raised by someone who holds `PermApproveWso2CloudRequest` (`mayApprove`) it needs
  no second person**; raised by anyone else (a `cs_engineer` alone) it waits for an approver, and the 201 is the pending
  request: the subscription shows the account pays, not that the named org is that customer's, so someone allowed to
  approve must stand behind it. For an approver `CreateRequest`
  stores it, then approves it at once as the requester through the same `approve` steps an approver's Approve runs:
  re-read the account (`GET .../salesforce-account`; no active subscription is a 409 `wso2_cloud_no_subscription`
  and nothing is applied), apply, `/resolve`, then `PUT .../salesforce-link` (a link failure never undoes the upgrade;
  the request shows the failed link). It answers 201 with the approved request, or the apply error with the request
  left pending and its `requestId` and `requestNumber` in the body (`raisedRequestWriter`). Retrying it is an approval
  through `/resolve`, which an approver may do for a customer upgrade they raised (the
  own-request rule does not apply to it). An internal upgrade waits for someone else's approval and never touches Salesforce.
- **A failed apply leaves the request pending** (`writeApplyError`): 503 when WSO2 Cloud is not
  connected or has no API for the type (only upgrades and AI credit raises have one: `ErrNotAvailable`), or its billing answered 503
  (`ErrBillingUnavailable`: it could not write its audit row and did nothing); 409 with
  `errorCode: wso2_cloud_refused` and WSO2 Cloud's own reason when it refused (usage over the plan's limits, a
  linked product (its plan follows another of the org's products: upgrade that one), a change that has to wait for the period end), and 409 for `ErrSubscriptionGone`, `ErrSubscriptionProduct` and
  `ErrBillingAccountUnclear` (above); 502 when it did not authorize the CSM backend (`ErrNotAuthorized`: a missing
  scope, a configuration problem) or for anything else. **A write with no clear answer is not a failure:** a POST or
  PATCH that may have reached billing and then failed (the connection broke after sending, the answer was cut
  short, a 5xx other than 503) is `ErrOutcomeUnknown`. The change may have been made, so the claim is **kept**
  (it lapses in 5 minutes), the `wso2_cloud_approval_not_recorded` alert is logged, and the approver gets a 503
  to approve again then, which is safe. A token failure, a connection never opened, a 4xx and a 503 are clear
  and release the claim as before.
- **`WSO2_CLOUD_APPLY_MODE`** (`wso2cloud.FromEnv`): empty (default) is `NotConnected`, which refuses every
  approval and every subscription lookup; `dry_run` records approvals without changing anything (nor
  Salesforce: a customer upgrade is not linked, and the link retry is a 409) and gives every organization two
  sample subscriptions, in both regions (local and test stacks only, warned at startup);
  `billing_api` uses one `BillingClient` per region; anything else, or `billing_api` with a setting missing,
  fails startup.
- **One billing admin API per region.** WSO2 Cloud runs one per region, each with its own client (Dev and
  Stage have one region, production has us and eu), and there is no API that says which region an org is in.
  `WSO2_CLOUD_REGIONS` lists this deployment's regions (`us`, `eu`); each region needs
  `WSO2_CLOUD_<REGION>_BILLING_BASE_URL`, `_TOKEN_URL`, `_CLIENT_ID`, `_CLIENT_SECRET` (`_SCOPES`, default
  `DefaultBillingScopes`, and `_TOKEN_RESOURCE`, default `urn:wso2:cloud:billing`, optional). A region that sets
  neither `_CLIENT_ID` nor `_CLIENT_SECRET` uses `CLOUD_API_CLIENT_ID` / `CLOUD_API_CLIENT_SECRET`, the `CSM_PORTAL`
  app this backend already holds for PLG's Directory API, so each environment keeps one copy of the secret; a region
  that sets either half uses only its own (never one half of each). Both URLs must be https (plain http only for
  a loopback host), since the secret and the token go to them. Every upgrade names its `region` (picked in
  the form, prefilled from the org's Salesforce record); `CreateRequest` refuses one this deployment does not
  reach, and the applier (`regionalBilling`) sends the upgrade to that region's client. A request with no
  region (raised before regions were recorded) is applied only when there is a single region; otherwise the
  approval is a 409 and the request stays pending. Keep the real URLs out of the repo (`.env.example` has
  placeholders). The token is the platform IdP's `CSM_PORTAL` app's `client_credentials` token for the
  billing resource (`resource=urn:wso2:cloud:billing`, an endpoint param; all of it is in `NewBillingClient`),
  cached until it expires (fetched before each call, under one deadline with the call, and waited for in a way
  that stops when the caller's context ends; sent by Basic auth, so a refused token is one exchange, not two).
  The client never logs the token or secret. The Admin API sits behind a VPN-only WAF,
  so each environment's outbound IPs must be allowed by WSO2 Cloud.
- **Names are never stored; they are read from WSO2 Cloud's Directory API.** Its terms say not to store names,
  handles or emails, so a request keeps only `targetId` (entity-service migration 0314 dropped `target_label`). The
  webapp reads the org's handle or the user's email through the two directory routes above when it shows a request,
  and the Salesforce link (after an approval, and its retry) reads the handle just before and sends it in the PUT's
  body (`linkBody`); a handle that cannot be read is sent blank and entity-service records a failed link. Each region
  has its own Directory API (`wso2cloud.Directory`, `directory.go`, reusing PLG's `cloudclient`):
  `WSO2_CLOUD_<REGION>_DIRECTORY_BASE_URL`, else `CLOUD_API_BASE_URL` when there is one region; the token URL is
  `_DIRECTORY_TOKEN_URL`, else `CLOUD_API_TOKEN_URL` with the shared base URL, else the region's billing token URL;
  the client is the region's billing client. A region with none shows ids only (startup warns). `dry_run` answers
  sample names, and knows four sample orgs (`dryRunOrgs`) by id and by handle;
  any other handle is not found there. Nothing here caches what it reads.
- **Each user's Directory lookups are capped** (`WithDirectoryRateLimit`, reusing `GenerateRateLimiter`): the Directory API
  allows 600 calls a minute for all its callers together (PLG's reveal included), so `GET /wso2-cloud/organizations/{orgId}`,
  `POST /wso2-cloud/organizations/lookup` and `GET /wso2-cloud/users/{userId}` share one per-user budget,
  `WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE` (default 30) and `_PER_DAY` (default 2000), whole numbers > 0 (startup fails
  otherwise). Over it is a 429 with `Retry-After` and `errorCode: wso2_cloud_directory_rate_limited`, and WSO2 Cloud is
  not called; a request refused for bad input does not count (a `?region=` this deployment does not reach is
  such input: it is refused before the budget is touched). A lookup with no `?region=` may ask every region, so it counts
  once per region this deployment has, and startup fails when the per-minute limit is below that number. These three routes
  need `PermUsePlg` (cs_engineer, admin), as PLG's reveal of the same names and emails does, not `PermViewOperations`:
  a `security_team` reader of Operations has no need of them. The limits are per backend instance (in memory). The
  Salesforce link's handle read after an approval is not counted (it is not a person's lookup).
- **Each user's billing reads are capped too** (`WithBillingReadLimit`), because each one writes a row to WSO2 Cloud's
  audit log: the subscriptions list and the three AI credit reads share `WSO2_CLOUD_BILLING_READ_LIMIT_PER_MINUTE`
  (default 60) and `_PER_DAY` (default 2000), by the same rules; over it is a 429 with `Retry-After` and
  `errorCode: wso2_cloud_billing_rate_limited`. The calls an approval makes are not counted.
- **A failed Directory call is logged by kind** (`directoryCause`): a transport error's own text has the request URL and
  the token endpoint's answer in it.
- **Every billing call names the person it is made for** (`X-Acting-User`, WSO2 Cloud's audit log): the handler
  puts the caller's identity provider user id (the token's `UserID`, never the email, which WSO2 Cloud refuses)
  in the context with `wso2cloud.WithActingUser`: the approver on an approval, the requester on a customer
  upgrade, the caller on the subscriptions list. A call without one, or with an id WSO2 Cloud would refuse
  (letters, digits, `.`, `_`, `-`, at most 128), is not made (`ErrNoActingUser`). Every call, reads included,
  writes an audit row there, so the webapp loads subscriptions once per page, never on a timer or window focus.
- **The subscription shape is provisional.** The guide names `id`, a nested `product.code` and `plan_code`;
  `parseSubscriptions` also accepts `subscription_id`, `product` as a plain code, `product_code`, a nested
  `plan.code`, the billing account as `billing_account_id` or `billing_account.id`, and (like the billing
  accounts and overrides lists) a bare array or one under `data`/`subscriptions`/`billing_accounts`/
  `entitlement_overrides`/`overrides`/`items`, because the full schema (`billing-admin-api.v1.yaml` in the
  `wso2cloud` repo) was not readable when this was written. Any other answer is an error, never an empty list (an
  unrecognised accounts answer read as "none" would create a second wire account). Tighten it once it is.
- **AI credits** (`internal/wso2cloud/ai_credits.go`): WSO2 Cloud's console agent spends AI credits per org
  (`console_agent_ai_credits` on the private `wso2cloud` product, 1 credit = USD 0.001, monthly UTC reset) up to a plan
  allowance. The three read routes above go to billing's `GET /metrics/{metric}/organizations`, `.../stats` and the
  organization's `entitlement-overrides`, under `billing-admin:organizations:read`, with the caller as the acting user.
  A raise is a request of type `raise_ai_credit_limit` (region, the full new allowance, its last day, a reason with a
  ticket link) that someone else approves; applying it creates a `replace` entitlement override (scope
  `billing-admin:entitlement-overrides:manage`, now in `DefaultBillingScopes`) ending at 23:59:59 UTC of that day,
  with the notes "CSM portal request WCR…: <reason>". Repeating it creates the same override again, which ends the
  one before. Billing's list and override schemas were not seen when this was written, so the parsers accept the
  usual spellings (numbers as strings too), and an org name or active override in the list is passed on when present.
  `dry_run` serves sample usage.
- **Not done yet** (not open to clients in WSO2 Cloud): payment confirmation, trial extension, limit
  overrides. Organization search/details and the user operations are not part of this API either.
- Refusals from entity-service (400, 403, 404, 409) keep their message and `errorCode`, as for standard
  changes; a 5xx is the generic fallback.
- `wso2_cloud_approver` grants nothing else (no read): an approver needs a viewing role too. An unset
  variable is not a lockout (admin holds the permission), so startup does not warn.

## Change request tags go through the case tag routes

`GET /change-requests/{id}` is a raw pass-through, so the `tags` array the
entity service now puts on a change request's detail (the same shape as a
case's `tags`; null when it did not load them) reaches the webapp untouched
(`TestGetChangeRequest_PassesTagsThrough`). There is deliberately **no**
`/change-requests/{id}/tags` route: the entity service's `POST /cases/{id}/tags`,
`DELETE /cases/{id}/tags/{tagId}` and `POST /tags/search` take a work item id
and accept a change request's, and this BFF already routes them at `PermWrite`
/ `PermView` -- the same permissions a change request write / read needs
(`PATCH /change-requests/{id}` is `PermWrite` too), so the change request
detail page calls those three as they are (`CaseHandler.AddCaseTag` /
`RemoveCaseTag` / `SearchTags`, unchanged). Tags are staff bookkeeping: the
entity service leaves them null for a customer, and they are never mirrored to
the previous system (see entity-service's `CLAUDE.md`, "Change requests: Tags").

## Change request create/patch validation (`internal/handler/change_requests.go`)

`POST /change-requests` and `PATCH /change-requests/{id}` forward their JSON body
to the entity service as-is (no field allow-list), with two checks on top:

* `POST` requires `type` of `standard`, `normal` or `emergency` (`validateChangeRequestCreateType`).
* **An Emergency change takes no customer step** (the previous system has no Emergency CAB and acts on an Emergency
  change without the customer's consent): a `POST` with `type: emergency` and either box true, a `PATCH` that
  turns a box on of an Emergency change, and a `PATCH {type: emergency}` that leaves a box ticked are refused by
  the entity service with a 400 ("Emergency changes proceed without customer consent, so customer approval and
  customer review cannot be required ..."), which reaches the form verbatim -- the BFF does not repeat the rule
  (`TestCreateChangeRequest_CustomerGateFlags`, `TestPatchChangeRequest_CustomerGateFlags`). An Emergency
  change's approvals are one `CAB Approval` stage (an in-flight one from an earlier build may read `ECAB Approval`).
* **Every body guard of the change request handlers reads keys the way the entity service's decoder
  does -- without regard to case.** The entity service decodes with `encoding/json`, which matches a
  key to a field case-insensitively, so `ISCUSTOMERAPPROVED`, `iscustomerreviewed` and
  `{"isCustomerApproved": null, "ISCUSTOMERAPPROVED": true}` are the flag there (a body that names a
  field twice is read as the last spelling reached, `null` included). A guard that looked up one
  exact key let them through. All
  the guards below (the two customer flags, the two requirement boxes, `type`, `projectId`,
  `deploymentIds`, `deploymentProductIds`, `customerGroupId`, `environmentIds`, `category`,
  `comment`, `workNote`) look a field up through `payloadValues`, which returns the value under
  **every** spelling of the key and judges all of them: the customer flags are refused when any
  spelling carries a value that is not `null` (the null/true pair in either order too).
  `TestPatchChangeRequestRefusesTheCustomersAnswer` and
  `TestChangeRequestBodyGuardsIgnoreTheCaseOfKeys`.
* **Compliance rule: nobody here records the customer's approval or review on the customer's
  behalf.** `PATCH` refuses (400, no upstream call) a body that carries `isCustomerApproved` or
  `isCustomerReviewed` with any value but `null` -- `true` or `false`, alone or with a state
  (`validateChangeRequestCustomerOutcomeFlags`): `isCustomerApproved cannot be set on the
  customer's behalf: the customer's approval can only be given by the customer in the Customer
  Portal` (likewise `isCustomerReviewed` / "review"). The customer gives it in the Customer
  Portal (`apps/customer-portal`); the answer is the customer's decision and the change request's record
  of it is audited. The state half -- no manual `{state: "scheduled"}` out of Customer Approval,
  no `{state: "closed"}` out of Customer Review -- needs the change request's state, so it is the
  entity service's refusal, echoed verbatim (below). There is no "Bypass customer approval" /
  "Bypass customer review".
* **A customer's proposed time is answered through the same `PATCH`.** The customer proposes a start in
  the Customer Portal; the change request stays in `customer_approval` and its detail carries
  `customerProposal` (`answer: "pending"`, the proposed `startOn` / `endOn`, `proposerRecorded` and the
  proposer when it is knowable, `canAccept` / `acceptBlockedReason`), passed through untouched. WSO2
  answers with `{confirmCustomerUpdatedDate: "agree", expectedCustomerUpdatedOn, expectedPlannedStartOn,
  expectedPlannedEndOn}` ("Accept proposed time": the change request is Scheduled with the proposal as
  its start, no CAB, no second ask) or `{state: "authorize", plannedStartOn?, plannedEndOn?,
  expectedCustomerUpdatedOn, ...}` ("Propose a different time" / a decline: DISAGREE, the customers
  asked again). The BFF forwards both unchanged and checks only that `confirmCustomerUpdatedDate`,
  `expectedCustomerUpdatedOn`, `expectedPlannedStartOn` and `expectedPlannedEndOn` are strings, in any
  spelling of the key (`validateChangeRequestTimeAnswerFields`: `<field> must be a string`, no upstream
  call); the route is `PermWrite` like every other PATCH, so there is no new permission. The entity
  service's refusals (409 stale proposal / window, 400 on hold, 409 the proposed start has passed, ...)
  are echoed verbatim; the compliance guard above is untouched (an Accept that also carries
  `isCustomerApproved` is refused as the customer's answer). `TestPatchChangeRequest_TimeAnswerFields`.
* Both accept the creation form's two checkboxes, **`customerApprovalRequired`**
  and **`customerReviewRequired`**, and refuse (400, "… must be a boolean (true
  or false)") any value that is not a JSON boolean, `null` included
  (`validateChangeRequestCustomerGateFlags`). Which transitions they enable, and
  until when they are editable, is the entity service's call — see its CLAUDE.md,
  "Customer Approval / Customer Review checkboxes". `PATCH` and `POST` echo the entity service's 400 message (`mapUpstreamError`), so its
  refusals ("customerApprovalRequired can no longer be changed …", "customer
  review is required …") reach the form verbatim (`POST` does the same, see below). Among them,
  the **customer requirements lock's nobody-to-ask refusal**: Request Approval (`{state:
  "assess"}`) on a change that has a customer box set and a Customer Project with nobody who can
  be asked (no registered portal-user contact other than the requester), and turning a box on
  after it, are a 400 `customer approval is required but nobody on this project can be asked (no
  registered contact other than the requester): register a contact for the project first`
  (`customer review is …` / `customer approval and customer review are …`); a change with no
  Customer Project at all keeps `approval cannot be requested: … no Customer Project is set …`.
  The BFF neither decides nor pre-checks any of it (it has no contact data; the entity service's
  `customerGroupCanBeAsked` is the one test, the same the customer stage's provisioning
  applies), so `TestPatchChangeRequest_CustomerGateFlags/surfaces_the_entity_service's_refusal_messages`
  pins that these words come through unchanged.
* Both shape-check the customer-scope and journal fields
  (`validateChangeRequestScopeFields`): `projectId` a UUID string; `deploymentIds`,
  `deploymentProductIds` arrays of UUID strings (at most 100, `null` is not an
  array); `category`, `comment`, `workNote` strings; on PATCH `comment`/`workNote`
  not blank. **`customerGroupId` and `environmentIds` are no longer accepted** —
  any value, `null` included, is refused at the BFF (no upstream call) with the
  entity service's own 400 text: `customerGroupId is no longer accepted: the
  customer group is derived from the customer project's registered contacts` /
  `environmentIds is no longer supported: deployments carry the environment`.
  Whether the deployments belong to the project, the deployment products match
  (they are read-only/derived) and the edit window (only before the change reaches
  `implement`) are the entity service's call — see its CLAUDE.md, "Customer
  project, deployments and deployment products".
* **`POST` now echoes the entity service's 400/409 message too** (`mapUpstreamError`,
  like `PATCH`): the form has to show "deploymentIds contains a deployment that does
  not belong to the selected project: …". 5xx and unmapped statuses still map to the
  generic "Failed to create change request." — upstream internals are never echoed.
* `POST /change-requests/link-options` (`PermViewOperations`) is the form's lookup:
  `{projectId, deploymentIds?}` → `{deployments:[{id,name,type}],
  deploymentProducts, customerContacts:[{id,name,email?}]}`. `projectId` is required
  (400 "projectId is required"). Project search for the picker is the existing
  `POST /projects/search`; the Customer Group is not searched or picked — it is the
  project's registered contacts, returned here as `customerContacts` (read-only).
  The body and the entity response are passed through untouched.
* The detail response carries `customerApprovalRequired`/`customerReviewRequired`
  and `legalNextStates` untouched; the webapp renders `legalNextStates` as-is. It also
  carries `project`, `deployments`, `deploymentProducts`, `customerContacts` (the
  derived, read-only Customer Group) and `category`.
* **Customer Group approvals (not decided here).** The change's customer group (the
  project's registered contacts) answers Customer Approval / Customer Review **in the
  customer portal**, not through this BFF: customers do not sign in to the CSM portal, and
  the decision route (`POST /change-requests/{id}/approvals/decision`) is `PermWrite`
  (cs_engineer / admin) for internal approvers. The stages "Customer Approval" / "Customer
  Review" still appear in `GET .../approvals` (see the entity service's CLAUDE.md,
  "Customer Group") so the Approvals tab can show who was asked and the outcome. While such a
  stage is live `legalNextStates` for Customer Review is just `["canceled"]` (Customer Approval
  keeps Re-schedule / Propose a different time: `["authorize", "canceled"]` -- the state does not move; Assess and Authorize offer `["canceled"]` only --
  the peer / CAB approval moves them on -- and the entity service accepts exactly the states
  `legalNextStates` offers, see its CLAUDE.md, "The transition graph of `PATCH {state}`": a change
  that is closed, canceled or rolled back cannot be moved by any request, and no request skips a
  step), and a manual `{state: "scheduled"}` /
  `{state: "closed"}` PATCH is a 400 -- live stage or not, whatever the project (see the entity
  service's CLAUDE.md, "There is no "Schedule" action") -- whose message is echoed
  verbatim (`state "scheduled" cannot be set manually from customer_approval: the customer's
  approval can only be given by the customer in the Customer Portal; cancel the change or
  re-schedule it instead`); a CSM user's decision on it is a 403 whose reason is shown
  (`mapApprovalDecisionError` already surfaces any 403 reason: `only members of the customer
  group (the registered contacts of this change request's project) can approve or reject …`).
  A rejected Customer Approval cancels the change, a rejected Customer Review moves it to
  `rollback`. `TestCustomerGroupApprovalMessages` pins both refusal messages as they are echoed,
  `TestPatchChangeRequestRefusesTheCustomersAnswer` the BFF's own refusal of the two flags.
* **A stale approval is a 409.** A decision on a stage whose state the change has left
  (a Review approver once the change is in Customer Review / Closed -- the entity
  service cancels such rows when the change moves on, and refuses a decision on one it
  missed; see its CLAUDE.md, "An approval is only actionable in its stage's state") comes
  back as a **409** `this approval is no longer pending: the change request is in
  Closed, but the Review stage can only be decided while it is in Review`.
  `mapApprovalDecisionError` passes the entity service's message through for a **409
  as well as a 403** on the decision endpoint (a 409 with no readable `message`
  envelope stays the generic 409); every other endpoint keeps the generic mapping.
  `TestDecideChangeRequestApproval` pins both ("a 409 carrying the entity service's
  reason shows it", "... without a readable reason stays generic"). `canDecide` is
  `false` on such a row, so the portal does not offer the buttons in the first place.

**The refusals' machine-readable `errorCode`.** entity-service names the refusals a client has
to tell apart with a stable `errorCode` string in its error body (`change_request_approval_not_pending`
for the 409 above, `change_request_not_asked` / `change_request_forbidden` for its 403s,
`change_request_on_hold`, `change_request_schedule_changed`, `change_request_not_proposable`,
`change_request_proposal_not_now`, `change_request_no_planned_window`, and for staff
`change_request_proposer_not_recorded` (Accept proposed time on a stored time nobody is recorded as having
proposed), and the 400s of the deviation from the implementation plan (`implementationDeviation`, forwarded
untouched on PATCH and on create): `change_request_deviation_not_yet`, `change_request_deviation_final` and
`change_request_deviation_not_incorporated`; the table is in its CLAUDE.md, "Error types"). The BFF passes it through, beside the message, with the status it
gives it: `mapUpstreamError` (the PATCH handlers) on the 400, 403, 409 and 422, and
`mapApprovalDecisionError` on the decision route's 403 and 409 (`errorBody.ErrorCode`, `writeErrorCode`,
`upstreamErrorCode`). The code is read from the upstream envelope (`apierror.Error.Body` holds it whole,
`maxEntityErrBody`) and kept only when it is a plain lower-case snake_case name of at most 64
characters, so nothing else reaches a client through it; a refusal with none (an older entity
service) adds no key, and `mapUpstreamErrorGeneric` (every other endpoint) never echoes it, as it never
echoes the message. The CSM webapp does not branch on it today (it keys on the 409 status); it is
there for the next client that has to. Pinned by `TestUpstreamErrorCodesPassThrough`.

## Opening an approval stage's assignment group (`GET /groups/{id}`)

`GET /change-requests/{id}/approvals` now carries `assignmentGroup: {id, name}` on
each stage (`null` for Customer Approval / Customer Review, whose approvers are the
project's registered contacts rather than a group); the response is still passed
through untouched. `GET /groups/{id}` (`GroupHandler.GetGroup`, `PermView` -- the same
level as `POST /groups/search` and `POST /users/search`, which already expose staff
names and emails) forwards to the entity service's `GET /groups/{id}` and returns its
`{id, name, description, email, manager, members: [{id, name, email, userType, role}],
total}` untouched.

* `id` is a **group** id (the `assignmentGroup.id` from the approvals response), not a
  team id -- `POST /groups/search` lists the same group ids, while `GET /teams/{id}/members` is the team registry.
  It must be a UUID (400 `ErrMsgInvalidUUID` otherwise, no upstream call).
* **Internal staff only.** The BFF does not widen it: entity-service refuses an
  external caller with 403 and the BFF returns that as 403 (`mapUpstreamErrorGeneric`);
  an unknown group is 404, and a group with no members is a 200 with `members: []`.
* PostgreSQL data source only (entity-service does not register the route otherwise).
* Declared in `openapi.yaml` (`/groups/{id}`, `GroupDetail`, and
  `ChangeRequestApprovalGroup` on `ChangeRequestApproval`), so
  `TestEveryRegisteredRouteIsInOpenAPI` does not list it. Tests: `TestGetGroup`,
  `TestGetChangeRequestApprovals_PassesAssignmentGroupThrough` (`groups_test.go`) and
  `TestGetGroupSendsGetToGroupsID` (`internal/entity/customer_client_test.go`).

## De-escalation: team leads and the admin-named list

`POST /cases/{id}/escalations` is registered at `PermView`, not `PermEscalate`, and `CaseHandler.CreateCaseEscalation`
checks `PermEscalate` itself (through the access guard; a nil guard fails closed): escalating needs it. De-escalating
(`DEESCALATE`) is allowed for somebody an admin named (`deescalators`), who needs **no** escalation role, or for one of
the case's ABT team leads (`teamLeads`), who still needs `PermEscalate`. Both lists come from entity-service's
`GET /cases/{id}/escalations` (`deescalationStanding`); matched by platform id, else case-insensitive email when an id
is missing. It fails closed on any lookup error. The admin names them through `CaseEscalationAccessHandler`
(`GET /case-escalation-access/deescalators`, `PUT`/`DELETE .../{userId}`), all `PermAdmin`, forwarded to
entity-service, which does not re-check the admin role: it trusts this backend's client id (the one admin check is `PermAdmin` here), refuses any other caller, and keeps its own refusal reason.

## Approval requests (`/approval-requests`, banners and announcements)

A portal banner or a customer announcement needs an approver's sign-off before it goes out; entity-service holds the `approval_request` rows and refuses to publish without one (a banner save with `status: published` is a 409 `approval_required` without an approved request for its current content; an announcement is approved through its own route). This backend is the one role check, and the one place the approvers' emails are found:

- **Permissions.** `PermApproveRequest` (`AUTH_APPROVER_ROLES` ∪ `admin`, not `cs_engineer`) is the route permission of `POST /approval-requests/{id}/approve|reject` and of `POST /announcement-requests/{id}/approve` (it was `PermWrite`). `PermViewApprovals` (every `PermView` holder plus `approver`) reads `GET /approval-requests` and `/{id}`, so an approver who holds nothing else can open the requests waiting for them without being given the rest of `PermView`. `POST /approval-requests` (ask for a banner) is `PermAdmin` like every banner write; cancel is `PermWrite`, and entity-service holds it to the requester. `approver` is a portal role key (reported by `GET /users/me`, a `ResolveGrantableRoles` candidate), so the webapp decides whether to show Approve from `roles`. An unset `AUTH_APPROVER_ROLES` is supported (admin still approves) and does not warn.
- **The requester never decides their own request.** Entity-service compares the signed-in person's email with the requester's and answers 403 `approval_self_decision`; this backend does not repeat it, because it would be a second copy of a rule that must hold for every caller.
- **Who is emailed: `ApproverEmailResolver` (`approver_emails.go`).** Members of the role IDs `RoleIDsForKey(grantableRoles, "approver")` (so the role needs an `ASGARDEO_ROLE_IDS` entry), read with `scim.GetRole` like `GET /users/time-card-approvers`, merged, de-duplicated, company-domain addresses first, any other address after them in the places left, the requester left out, at most 50 (the people a requester adds, at most 20, come on top; entity-service accepts 70). It is sent to entity-service as `notifyEmails` (banner create, announcement submit), which publishes the event csm-notification-service turns into the email. **It is best effort and never fails the request**: no role ID, a nil resolver or a SCIM failure gives `[]` and a log line naming the status only (a SCIM body can echo an email), and the request is still created; startup warns when no approver role ID is configured.
- **Errors on these routes are echoed (`mapUpstreamError`)**, an exception to the generic default: the banner save, the announcement approve and the approval create/decide/cancel routes return entity-service's 4xx message and `errorCode` because the person can act on it ("needs an approved request", "cannot decide your own request", "already pending"). Reads and the announcement submit keep the generic mapping.
- **The requester can also email more people** (`extraRecipients` on `POST /approval-requests` and on the optional body of `POST /announcement-requests/{id}/submit`): company addresses only (`@wso2.com`, `@choreolabs.com`), at most 20, each once, validated by `cleanExtraRecipients` (400 with the reason otherwise) and merged after the approvers by `mergeRecipients` (never the requester). The webapp offers them through `ApprovalRecipientsField`: the internal users, searched and loaded as the list is scrolled, plus a box for an address that is not listed.
- `CreateApprovalRequest` only takes `entityType: banner` (400 otherwise): an announcement opens its request when it is submitted. The body is decoded strictly, so a caller cannot send `requestedBy`; the requester is the signed-in person entity-service resolves from the forwarded token. Pinned by `cmd/server/approval_routes_test.go` and `access_test.go`.

## Account AI tool setting (`isAiUseEnabled` on `PATCH /accounts/{id}`)

The existing `PATCH /accounts/{id}` (`AccountHandler.UpdateAccountTeams`, `PermAdmin`, body forwarded as is) also carries `isAiUseEnabled`, which turns the AI tools on or off for an account (`account.ai_tool_use_enabled`, default on). Only admins reach it here, and entity-service admits that field only from this backend's client id acting for a signed-in person (a team-only PATCH keeps its old rule). The value comes back as `isAiUseEnabled` on `GET /accounts/{id}` (absent reads as on). It is internal: the customer portal backend never maps it. The case schema's `isNoveraChatEnabled` (the Novera chat flag, a different setting) and `isAiUseEnabled` (this one) are spec only: nothing in this backend fills either.

## Audit log screen (`/audit-log/...`, Admin > Audit log)

`AuditLogAdminHandler` proxies entity-service's audit log API for the admin screen: `POST /audit-log/search`, `GET /audit-log/tables`,
`GET /audit-log/tables/{table}/columns`, and the change requests: `POST` and `GET /audit-log/requests`, `POST /audit-log/requests/{id}/approve`,
`.../reject` and `.../cancel`. All are `PermAdmin`, and entity-service accepts only this backend's client id acting for the signed-in person (the
same trust as the de-escalators), so a table name or request id is only checked for shape here. **There is no route that starts, edits or stops
auditing directly**: an admin asks (`START`, `EDIT`, `STOP`, `RESUME`) and a different admin approves; entity-service enforces that the asker cannot
approve or reject their own request and that only the asker can cancel, and re-checks the table at approval. The decision calls pass entity-service's
403 reason on (fixed text such as "another admin has to approve your request", no internals), where every other call maps a 403 to the fixed
message. The log holds old and new values of every audited field, so responses are `Cache-Control: no-store`, nothing from a row is logged, and a
refused request keeps entity-service's own reason (a column that does not exist, a missing reason, a request already waiting) while a failure inside
gets a fixed message. entity-service serves it only with `CSM_AUDIT_LOG_ENABLED=true`; without it every call is a 404.

## MTTR report (`GET /reports/mttr`) backs the dashboard builder's `mttr` resourceType

A thin `PermView` proxy of entity-service's own `GET /reports/mttr` (`MTTRReportHandler`,
`internal/entity/customer.go`'s `GetMTTRReport`) — mean time to resolution by severity band
(S1-S4, S1-S3, S1, S2, S3, S4), over a trailing `months` window (1/3/6/12 only), optionally
restricted to one or more CRE teams via a repeated `creTeamId` (each validated as a UUID here
before the upstream call, same convention as `GetGroup`'s `id`). Response is passed through
untouched.

**The dashboard builder's one `resourceType` with no raw record at all.** Every other
`WidgetTemplate.resourceType` resolves to a real search endpoint, even one with no standalone
list page (`task`, `case_feedback`); `mttr` has none — `GET /reports/mttr` only ever returns
the one fixed six-band aggregate, never a page of individual records. `internal/dashboard`'s
`ResourceMTTR` rules (`generated_resources.go`) reflect that: shape `bar` only, never `pie` (the
six bands overlap — S1-S4 and S1-S3 are sums of the individual ones — so they can never be wedges
of one whole, and `DashboardPieChart`'s percentage, `slice.value / total`, would divide hours by a
case count anyway, which is meaningless even setting the overlap aside), `groupBy` only
(`noSlices: true` — a severity band isn't something a query filter can isolate, so there's
no per-band slice to hand-author), and its one bucket, `"severity"`, is fixed rather than
chosen (`buckets: []string{"severity"}`, `requiredFlat: []string{"months"}` — there is no default
window). `registry.go`'s `validGroupByBuckets` carries `"severity"` alongside `case_feedback`'s own
bucket names. A generated widget's `creTeamIds`
(team keys/names, same vocabulary as a case's `creTeam` filter) are resolved to real CRE group
ids once, right after generation, by `dashboardTeams.resolveMTTRTeams` (`dashboard_teams.go`) —
the `mttr`-specific sibling of `resolveTimeCardTeams`; CRE-only, since an MTTR widget has no SRE
equivalent and no `"__current_team__"` concept.

The window is exactly one of `months` (1/3/6/12) or `days` (7, the trailing seven days; `GET /reports/mttr?days=7`). `S0` is its own band (the combined S1-S4/S1-S3 bars never include it). `shape: "count"` shows one band's number (`query.bands` names exactly one, no `groupBy`; the webapp reads the same report call and shows hours). The optional flat `bands` key (S0, S1..S4) only chooses which bars the webapp draws
(`useMttrReportData` filters the one response client-side); with none named the webapp draws S1 to S4, each its own
bar, and the generator is told to always name them and never use the combined `S1-S4`/`S1-S3` values (still accepted
only so a dashboard saved earlier loads). The optional flat `unit` (`hours`, the default, or `days`) is display only:
the webapp divides the report's hours by 24 and formats ("7.1d" on a bar, "7.08 d" in the tooltip and count tile). The
request to `GET /reports/mttr` is unchanged.

Tests: `TestGetMTTRReport` (`mttr_report_test.go`), `TestParseGenerated_MTTRBands`, `TestParseGenerated_AcceptsMTTRWidgets` /
`_RejectsInvalidMTTRWidgets` / `_TheCatalogueMTTRExamplesAreValid` (`internal/dashboard/generated_mttr_test.go`
— the last one runs the AI integration service's own catalogue section 5f examples through
`ParseGenerated`, same "catalogue can't teach a widget the save would refuse" contract as the
time-card-totals test above).

## Subscription downloads (`POST /usage-metrics/license-downloads/search`)

`PermUsageMetricsViewer`, backs the Usage & Metrics "Subscription downloads" tab. It is entity-service's `POST /projects/search` with the licence-download filters (`licenseDownloaded`, `licenseDownloadedFrom`/`To`), returning `{id, name, key, downloadedOn}` per project. `downloadedOn` is `project.consumption_tracking_file_generated_on`, the last time the licence secrets were generated: nobody is recorded as the downloader and repeat downloads are not kept. A "not downloaded" filter cannot be combined with a date window (a project with no download date never falls inside one, so it matches nothing), so the webapp turns a window into `downloaded: true`.

## Health endpoints

Two, registered directly on the mux in `cmd/server/main.go` (not through `route()`) and both exempt
from `Auth` (`internal/middleware/auth.go` checks the exact path) — the same split entity-service
already established for its own `/health` vs `/health/database`:

- **`GET /health`** — pure liveness, always `200`, zero dependency calls. This is the one Choreo (or
  whatever orchestrator) should wire up as the restart/drain-triggering probe.
- **`GET /health/dependencies`** (`internal/handler/health.go`) — aggregates this backend's own
  upstream integrations: `"SCIM Service"`, `"Updates Service"`, `"CSM Notification Service"`,
  `"CSM Integration Service"`, `"Engineering Entity Service"`, `"CSM AI Integration Service"`, `"Customer Entity Service"` — the response's `name` values are
  human-readable display names, not package/env-var identifiers, so use these exact strings (not
  `csm-notification-service` or similar) when checking a caller against this response. `"Entity
  Service"` is this backend's own core `entity-service`, pinged on its dependency-free `GET /health`
  (main port): it proves the service is up, not its database. Each
  listed dependency reports one of `ok`/`down`/`not_configured` — `not_configured` when that
  dependency's base URL env var is unset (`CSM_NOTIFICATION_SERVICE_BASE_URL`/
  `CSM_INTEGRATION_SERVICE_BASE_URL`/`ENGINEERING_ENTITY_BASE_URL`/`CSM_AI_INTEGRATION_SERVICE_BASE_URL`, all optional; SCIM/Updates/Customer Entity Service are
  always configured so only ever report `ok`/`down`). Checks run concurrently, each bounded by its
  own 5s timeout so one slow upstream can't hang the whole response. Overall `status` is `degraded`
  (HTTP `503`) if any dependency is `down`; `not_configured` never counts as a failure on its own.
  **Never wire this one up as a
  liveness/restart probe** — a brief SCIM or Updates outage failing this endpoint must not have the
  orchestrator restart or drain an otherwise-healthy instance of this backend, the same reasoning
  entity-service's own `/health` vs `/health/database` split documents. The response body carries no
  failure detail (no error message, no upstream status code) since this route is unauthenticated and
  public, mirroring entity-service's own explicit "failure bodies carry no detail" convention for the
  same reason. **The result is cached for `dependencyHealthCacheTTL` (10s)**, and a cache-miss
  recomputation holds `HealthHandler.mu` for its full duration rather than just the read/write of the
  cached fields — a request that arrives mid-recomputation blocks on that same mutex instead of
  starting its own concurrent fan-out, collapsing every request within one TTL window onto a single
  set of upstream calls (the same effect `golang.org/x/sync/singleflight` would give, without adding
  it as a dependency for one call site). This exists because the route has no auth check: without it,
  an unauthenticated caller repeating the request could trigger unbounded concurrent calls to every
  configured upstream on every hit. The recomputation runs against `context.Background()`, not the
  triggering request's own context, since it may be serving several other callers besides the one
  that started it — a client disconnect must not cancel a check every queued caller is waiting on.

## Upstream service modules

Each upstream service has its own client package under `internal/`:

| Package | Upstream | Notes |
|---------|----------|-------|
| `entity` | Multiple entity services (see below) | Hosts `CustomerEntityClient` (this repo's entity-service; most case/account/project endpoints, raw `[]byte` passthrough, including `StartLogCollection`, which starts the log collection pipeline after a Component Log Request is created when `LOG_COLLECTION_CATALOG_ITEM_ID` is set (`CaseHandler.WithLogCollection`, `internal/handler/case_log_request.go`: in the background, bounded retry, a work note either way, and a best-effort `component-log-request` tag on the case once started: without it, closing does not delete the logs and the pipeline's retention period does), and `PurgeLogCollection` when `PatchCase` closes a case carrying that tag (Postgres keeps no catalog item on a service request, so the tag is how a closed one is recognised)) and `EngineeringEntityClient` (a separate internal engineering entity service; `CreateGitIssue`, typed request/response, plus `Health(ctx)` backing `GET /health/dependencies` — see "Health endpoints" above). `EngineeringEntityClient` is constructed in `cmd/server/main.go` only when `ENGINEERING_ENTITY_BASE_URL` is set, and then `CaseHandler.CreateCaseGithubIssue` uses it (via `WithEngineeringClient`) instead of the entity service: the target is the case product's `product_repo_mapping` row (looked up through the entity service's `GET /products/github-repo`; `repoOverride` is ignored), and after filing it writes the issue URL to the case as a best-effort work note. The issue body is the engineer's description, then the optional sections the dialog filled in (`Reproducing Steps :` and `Related Internal Issue(s) :` as free text keeping their line breaks, `Priority Justification : <text>` (free text, on one line) for a P0, P1 or P2, the `Hotfix Required : Yes` line with `Hotfix Reason : <option>` on the line after it; the hotfix reason is checked against a fixed list in `case_github_issue.go`, shared with the webapp's `githubIssueOptions.json`, but not required, since the dialog requires it). The priority label is the Internal Issue Handling Policy's: `Priority/Immediate(P0)`, `Priority/High(P1)`, `Priority/Medium(P2)`, `Priority/Low(P3)` (a P0/P1 also needs "Reviewed by CS Leadership" ticked in the dialog, which is not sent), then an automated footer of always the same seven lines, in this order and spelling (`Product`, `Update level`, `WSO2 case id`, `Case number`, `Public Git Issue`, `ABT Team`, `Opened by`; a value that is not known is written as `undefined`, a line is never dropped, and a value holding a newline is collapsed onto its line). **Do not change the spelling, order or the `undefined`: other things read this body.** The internal repositories' `ABT Team Notifications` workflow finds `WSO2 case id :`, `Case number :`, `ABT Team :` and `Opened by :` with a case-sensitive fixed-string match to build its Chat card (a different capital letter and the card loses the case id and the opener's name), `Patch Creation Tracker` does the same for `Case number :` / `WSO2 case id :`, the IAM repository's workflows read `Public Git Issue : <url>`, and the Git Internals dashboard reads the last `ABT Team`/`Opened by` line as the automated one (hence the footer goes last). `Opened by` is the signed-in engineer, `ABT Team` the case's account's CRE team (the assigned team only as a fallback), and `Product` is `<abbreviation>-<version>` (e.g. `wso2is-6.1.0`) from a best-effort `POST /deployed-products/search` by the case's deployment (5s timeout, at most four pages, every failure logged with its reason and falling back to the deployed product's display name, then the catalogue name, then the repository label). Without `ENGINEERING_ENTITY_BASE_URL` the request goes to the entity service, whose decoder refuses unknown fields: `entityGitHubIssueRequest` writes `reproducingSteps`, `priorityJustification`, `hotFixReason`, `relatedInternalIssues`, `businessUseCase` and `relatedGitIssues` into `description` as the same sections, removes them in any spelling, and forwards a request with none of them byte for byte. A Feature Request (`issueTypeLabel` `Type/Feature`) gets the `Type/Feature` label and no priority label, and adds free-text `Business Use Case :` and `Related Git Issue(s) :` sections; the dialog sends it with `updateLevel` `-`. A Patch (`Type/Patch`) gets `Type/Patch` and `patch` and no priority label. Fields of the other types are ignored (`scopedToIssueType`): a Feature Request's priority, justification, reproducing steps, hotfix, regression and related internal issues, a Patch's priority, justification, related internal issues, business use case and related Git issues, a Discussion's business use case and related Git issues; on the entity-service path only the sections written into `description` are scoped |
| `scim` | SCIM service | User/group/role lookups. Two orgs: `SearchUser` queries the "internal" org (WSO2 staff — phone number, last password update, and the target's own Asgardeo user id for `GetUserByID`). `SearchExternalUser` queries the "external" org (customer/partner contacts — existence + lock status, mirroring `infra-operations/operations/asgardeo-user-check`'s `{exists, locked}` contract). `GetUser` calls the latter only when the entity response's `userType` isn't `internal`, and treats a lookup failure as best-effort — logged, response returned unchanged, never a failed request. `GetUserByID(ctx, userID)` fetches the full canonical SCIM user record (internal org only) via the SCIM operations service's `GET /organizations/internal/users/{id}` and returns its complete role assignment list AND group assignment list (one `UserAssignments{Roles, Groups}` struct, both off the same response, no second call), each entry keeping both the resource's Asgardeo id and its display name — used by `withPortalRoles` instead of trusting `SearchUser`'s own `roles` field, since a search response only returns whichever attributes were requested. `AccessGuard.RolesForIDsAndGroupNames` is what actually matches these: a role by its id (not just its name, since two roles can share one), but a group by its display NAME, not its id, by deliberate deployment choice — see "`GET /users/{id}` reports a target's CSM portal-role vocabulary" above for why the two are matched differently. `GetRole(ctx, roleID)` fetches an Asgardeo *role's* real member users (internal org only) via the SCIM operations service's `GET /organizations/internal/roles/{id}` — a plain get-by-id, not a search, so the caller supplies the role's own Asgardeo id directly (see `ASGARDEO_ROLE_IDS` below); a member's SCIM `display` (`"<domain>/<email>"`, e.g. `"DEFAULT/jane@wso2.com"`) is unwrapped to a bare email |
| `updates` | Updates service | Product update levels; returns typed structs (not raw passthrough) |
| `csmnotification` | `integrations/csm-notification-service` | Health check only today (`Health(ctx)`, backing `GET /health/dependencies` — see "Health endpoints" below). Optional: unconfigured (`CSM_NOTIFICATION_SERVICE_BASE_URL` unset) means this dependency reports `not_configured` |
| `csmintegration` | `integrations/csm-integration-service` | Same shape and same one purpose as `csmnotification` above, for `integrations/csm-integration-service` |
| `csmai` | `integrations/csm-ai-integration-service` | The dashboard generator's model calls (`POST /ai/dashboards/generate`) plus `Health(ctx)`. Each request carries the correlation id and the signed-in user's id as `X-CSM-User-ID` (never the email), which the service logs with the call's token usage. Optional (`CSM_AI_INTEGRATION_SERVICE_BASE_URL`, `_SCOPES`, `_TIMEOUT` default 55s; https, or http for a local host only). When set, `handler.NewServiceDashboardGenerator` (`dashboard_generator_service.go`) is the generator: the service builds the prompt and calls the model; this backend still converts the draft (`draftToDefinition`), sends the registry teams that have a group, keeps the last candidate `dashboard.ParseGenerated` accepts, sends the PLG playbook answers and checks their codes (`WithPlaybooks`, "PLG widgets"), swaps team keys for group ids (`WithDashboardTeams`) and maps the service's error `code` to the same statuses and messages (`serviceGenerateError`): `usage_limit` (the model gateway's 429) becomes 503 with "The AI assistant has reached its usage limit", never 429, which stays this backend's own per-user limit; `truncated` has its own message ("too large to create in one go"), apart from `unusable`. Unset: the sample. **This backend holds no model client or model SDK** (`cmd/server/no_model_sdk_test.go` fails if `go.mod` requires, or any file imports, one); the catalogue lives in the service, and `internal/dashboard`'s `TestParseGenerated_TheCatalogueExampleIsValid` reads the service's `catalogue.md` so its example keeps passing this backend's check |

New upstream services get their own package under `internal/` following the same `Client` + `do()` pattern. `entity` is the exception: because it hosts multiple, separately-deployed/differently-authenticated services, it uses a `<Name>Config`/`<Name>Client` pair per service/file instead of one shared `Client` for the whole package — `CustomerEntityClient`/`EngineeringEntityClient`.

**Notifications (email, Google Chat, and future channels like SMS/voice-Twilio) have moved out of this backend** into `integrations/csm-notification-service`, a standalone Go service invoked over HTTP. This backend no longer constructs or calls any notification client directly, and no longer publishes domain events to Azure Event Hub either — that responsibility (case.created/case.acknowledged/case.severity_changed/incident.created, and the like) now belongs entirely to `entity-service`, the one publisher of the `case-events` topic. This backend previously had its own producer-side pipeline (`internal/eventbus`/`internal/events`/`internal/eventpublisher`, publishing `case.comment_added`/`case.status_changed` from `CaseHandler`) — it was removed entirely to avoid two independent services writing to the same topic. Per-recipient portal-link resolution (which of the customer/CSM portal a given recipient's email lands on) **does not live in this backend** either — it's in `csm-notification-service`'s own `internal/recipientlinks`/`internal/entity`, since that's the service actually composing and sending the email.

**Registry tokens (read-only)**: `GET /projects/{id}/registry-tokens` (`RegistryTokenHandler`, `internal/handler/registry_tokens.go`, `PermView`) lists a project's container registry tokens for staff who cannot hold the project's admin contact role. It reads the project from the entity service for the account id, then calls the registry service (`internal/registry`, `POST /robot-accounts/search` with `isAdmin: true`, `REGISTRY_BASE_URL`/`REGISTRY_SCOPES`, shared `OAUTH2_*` credentials). Tokens are returned unfiltered (`tokenType` a plain string, disabled and expired included); the upstream `description` field and any secret are never decoded or returned. A registry failure is an error, never an empty list; the registry's own 401/403/404 become 502 (they are about this backend's credentials, not the caller or the project). `REGISTRY_BASE_URL` unset answers 503.

**Shared OAuth2 credentials**: `CustomerEntityClient` and `EngineeringEntityClient` (both in `entity`), `updates`, `scim`, and PLG's `internal/plg/entityclient` all authenticate as the same OAuth2 client-credentials app — `cmd/server/main.go` reads `OAUTH2_CLIENT_ID`/`OAUTH2_CLIENT_SECRET`/`OAUTH2_TOKEN_URL` once and passes them into every service's `Config`; only `<SERVICE>_BASE_URL`/`<SERVICE>_SCOPES` are per-service. `EngineeringEntityConfig` still has its own `ClientID`/`ClientSecret`/`TokenURL` fields (matching every other service's `Config` shape), but when it's wired into `main.go` those should be filled with the same shared `oauth2ClientID`/`oauth2ClientSecret`/`oauth2TokenURL` values, not new `ENGINEERING_ENTITY_*` env vars. Follow this pattern for any new upstream service client unless it genuinely uses a different OAuth2 app. PLG is the one client that **inherits** rather than being passed a `Config` per field: `main.go` hands `plg.Mount` a `plgconfig.EntityDefaults` carrying `CUSTOMER_ENTITY_BASE_URL` and the three shared `OAUTH2_*` values, because PLG reaches the same entity-service as `CustomerEntityClient` and a second copy of those settings is one that goes stale on the next secret rotation. `PLG_ENTITY_BASE_URL`/`PLG_ENTITY_OAUTH_*` exist as overrides and are normally unset. Exception: PLG's reveal (`internal/plg/cloudclient`) calls the WSO2 Cloud Directory API with its own client (`CSM_PORTAL`, `CLOUD_API_*`), never the shared app. Names and emails are never cached or stored.

**Request timeouts**: `REST_READ_TIMEOUT` / `REST_WRITE_TIMEOUT` (default 60s) and `ENTITY_SERVICE_TIMEOUT` (default 60s, applied to `CustomerEntityClient` only) are parsed by the pure `loadTimeouts` in `cmd/server/timeouts.go`; all must be > 0, else startup fails; no ordering between them is enforced (client timeout < write timeout is advisable, not required). Defaults were raised from 30s/25s so slow upstream calls are not cut off; an attachment chunk or download extends its own deadline. Other upstream clients (engineering, updates, SCIM, notifications) keep their own fixed timeouts.

## Customer-health risk tracking (`internal/risk`) is entity-service-backed, not MySQL

`internal/risk` used to be this backend's own standalone MySQL client (`database/sql` + `github.com/go-sql-driver/mysql`, `SPL_RISK_MYSQL_DSN`) for the `project_health_status`/`project_risk`/`risk_action_item`/`action_item_comment` tables SupportPortalLite's customer-health feature owns. That database has been migrated into entity-service's own Postgres (migration `0219_customer_health_risk_tables.sql` in that repo); this backend no longer opens any database connection of its own at all. `risk.Client` (`internal/risk/client.go`) is now a thin wrapper over the already-shared `customerEntityClient`, delegating to typed methods on `*entity.CustomerEntityClient` (`internal/entity/customer_health.go`) that call entity-service's `/projects/{id}/risk`, `/risks/{id}/close`, `/accounts/{id}/action-items`, etc. `cmd/server/main.go` wires it with a single `risk.NewClient(customerEntityClient)` — no DSN, no ping, no startup failure mode of its own; see `NewCustomerHealthHandler`'s call site.

Two boundary conversions live entirely inside `internal/risk` (never in the handler layer or the frontend) so every existing caller's wire contract stays exactly what it was under the MySQL-backed version:

- **sys_id ↔ UUID.** The old MySQL tables keyed `project_sys_id`/`account_sys_id` as plain upstream sys_ids (32-char hex, no dashes); entity-service's Postgres tables reference `project(id)`/`account(id)` directly, which (per entity-service's own `CLAUDE.md`) store that same sys_id reformatted with dashes as a real UUID. `sysIDToUUID`/`uuidToSysID` (`client.go`) convert at the call boundary, so `ProjectSysID`/`AccountSysID` on every request/response type keep their original sys_id shape. The risk/action-item/comment rows themselves are genuinely new resources with no upstream sys_id at all — their own `id`/`riskId`/`actionItemId` are entity-service-assigned UUID strings, not the MySQL tables' old auto-increment ints (a real, unavoidable wire-contract change — see `types.go`'s own doc comment). The frontend (`apps/csm-portal/webapp`) already types these as `string`, so this needed no frontend change.
- **Enum case.** entity-service's Postgres enums are `UPPER_SNAKE_CASE` (`"AT_RISK"`, `"IN_PROGRESS"`, its own established convention), but every existing caller of this feature — the portal frontend's string-literal comparisons, ported from the original Ballerina backend — compares against lowercase (`"at_risk"`, `"in_progress"`). `lowerEnum`/`upperEnum`/`upperEnumPtr` (`mappers.go`) convert at the same boundary: every status/priority value entity-service returns is lowercased before it reaches a caller, and every one a caller supplies (priority on create/update, status on a transition or filter, the `healthStatus` search/filter value) is uppercased before it reaches entity-service. Found and fixed before this ever reached the frontend (a casing mismatch here would have silently broken every status comparison, defaulting to whatever `else` branch each component falls back to) — if a future endpoint in this feature forgets this conversion, that is the exact failure mode to look for.

The actor is no longer passed as an explicit `email` parameter either: entity-service resolves it server-side from the `x-user-id-token` this backend's own `Auth` middleware already attaches to every request context, forwarded automatically by `entity.CustomerEntityClient.do()` — the same mechanism every other entity-service write in this backend already relies on. Error handling also moved onto this backend's standard `mapUpstreamError`/`mapUpstreamErrorGeneric` convention (see "Handler conventions" below) instead of a bespoke `*risk.ValidationError` type the handler had to explicitly check for.

**The Customer Health dashboard's health-status filter returned the wrong accounts, and silently blocked one of its three values.** Two bugs, found live via a HAR capture: filtering by "At Risk" also returned accounts whose displayed status was Healthy or To Be Reviewed, and selecting "To Be Reviewed" always showed zero accounts.

- `risk.Client.GetAccountsByHealthStatus` (`internal/risk/health.go`) used to short-circuit `healthStatus != "at_risk" && healthStatus != "healthy"` to an empty list with no round trip — on the belief that entity-service only supported those two values. It always supported all three (its own `validProjectHealthStatusValue` set); the guard just never let `"to_be_reviewed"` through. Fixed by widening it to also pass `"to_be_reviewed"` to entity-service.
- The mismatched-accounts half was an entity-service bug, not this backend's: `GetAccountsByHealthStatus` queried a *different* table (`project_risk`, "is there an OPEN risk row?") than the one used to compute the status actually *displayed* for each account (`project_health_status`, the same aggregate `GetBatchAccountHealthSummaries` uses) — the two can disagree for data that predates the synchronized writes `OpenProjectRisk`/`CloseProjectRisk`/`MarkProjectHealthy` perform, or that was written some other way. Fixed in entity-service's own repository to read `project_health_status` for both the filter and the display, so they can no longer disagree by construction; see that repo's own `customer_health_repo.go` doc comment on `GetAccountsByHealthStatus`.
- The webapp's own health-status filter dropdown (`CustomerHealthFilters.tsx`) only ever offered "At Risk"/"Healthy" — "To Be Reviewed" was missing from the UI entirely, independent of the backend bug above. Added as a third `MenuItem`, with the dropdown's and the result-count summary's wording sharing one `HEALTH_STATUS_LABELS` map (`customerHealthTypes.ts`) so the two can't drift apart.

## Viewer-access (SupportPortalLite) routes are always registered; each upstream is independently optional

`viewerHandlerSet` (`cmd/server/main.go`) used to be gated behind one blanket `SPL_ENABLED` flag: off (the default) meant none of its routes were registered at all, and on meant every one of ServiceNow/Google Drive/the Scan User entity service's credentials became required (`mustEnv`) or the process refused to start. That all-or-nothing shape meant a deployment with no real credentials for those three upstreams (a dev environment, for instance) couldn't register even the sub-features that don't need any of them — customer-health's own risk-tracking writes (`internal/risk`, entity-service-backed, see above), usage metrics, user-info, and the product list (`internal/handler/lookups_postgres.go`'s `GetProductList`) are all entity-service-only.

`SPL_ENABLED` is gone. `loadViewerConfig` now reads every remaining upstream's config with plain `os.Getenv` (not `mustEnv`) and every route in `viewerHandlerSet` is registered unconditionally. Google Drive is independently optional the same way: unset leaves only the endpoints that genuinely need it (`GET /files`/`GET /files/search`) failing at call time with a normal mapped upstream error, instead of the whole route being a bare Go 404 or the process refusing to start.

**The ServiceNow integration is gone entirely.** `internal/servicenow` (the Table API / scoped-app client and every type in it) is deleted, `cmd/server/main.go` no longer constructs an `snClient`, and the six routes that could only ever work against ServiceNow are removed along with their handlers and OpenAPI entries: `POST /accounts/{accountId}/cases/{caseId}/escalate`, `GET /cases/{caseId}/attachments-info`, `GET /attachments/{attachmentId}/download`, `GET /abt-team-schedule`, `GET /generate-sla-report` and `GET /report-details` (the last two came back later, rebuilt on entity-service, below). `TEAM_SCHEDULE_URL` went with `GET /abt-team-schedule`, its only reader. The SLA and CS reports were first retired rather than ported, because their statistics only existed inside ServiceNow scoped-app scripts. Both are back, built from Postgres: the CS report (`GET /report-details`, from entity-service's project, case and deployment searches; its SLA block stays empty) and the SLA report (`GET /generate-sla-report?projectId&from&to`, `PermView`, from entity-service's `GET /projects/{id}/slas/report`, which reads `sla_live` and does the 95th percentile; see `entity-service/docs/sla.md`), next to the Time report (`GET /generate-timelogs-breakdown-report`). Every remaining viewer-audience route is entity-service-backed; Google Drive (`GET /files`, `GET /files/search`) is the only separate, independently optional upstream — see `loadViewerConfig`. The User Scan feature (`POST /scan-user`, its handler, the sales-side entity GraphQL client `internal/entity/sales.go` with `SALES_ENTITY_BASE_URL`) was removed; `CustomerEntityClient.ResendProjectContactInvitation` (a project-contact operation) deliberately stays; `PermViewerAccess` and the shared `entityPagination`/`entityProjectView` types it used are still used by other routes and stay. The wire types those routes still share (the customer-health `AccountDetail`/`ProjectDetail` family and its `GoLiveStatus`, `EscalationDetail`, `TimeLogBreakdownDetails`/`TimeLogBreakdownCase`/`TimeCardDetails`) now live in `internal/viewer`, together with the `ErrAccountNotFound`/`ErrProjectNotFound` sentinels the handlers map to 404; `ValidateMetricsDateRange` moved into `internal/handler/usage_metrics.go` as `validateMetricsDateRange`. `CustomerHealthHandler`'s account-detail dependency, formerly `customerHealthSNClient`, is `customerHealthDetailClient` (implemented by `postgresCustomerHealthClient`).

**`GET /abt-teams` moved onto entity-service.** The ServiceNow hierarchy it used to read (`sys_user_group` children of a `CS_INT_CRT_LK` group) was never mirrored into entity-service's own `"group"` table — checked directly against a real database: every row's `parent_id` is NULL, so there is no group hierarchy there at all. The equivalent data does exist, under a different shape: entity-service's `team` table (the hand-curated CSM_TEAM_REGISTRY, already exposed via `POST /teams/search`) tags each ABT team's own row with a `type` ending in `-abt` (`"Apollo sre-abt"`, `"Atlas cre-abt"`, confirmed against real rows) rather than a separate name/hierarchy. `postgresLookupsClient.GetABTTeamList` (`internal/handler/lookups_postgres.go`) now pages through `SearchTeams`, keeps only rows whose `type` contains `"abt"` (case-insensitive), and returns the bare team name — the same shape the old ServiceNow-backed implementation returned.

**`GET /accounts/{accountId}/escalations` moved onto entity-service; the account-scoped escalate route is removed.** `work_item.account_id` is a direct, real column (unlike ServiceNow's own account-level `sn_customerservice_escalation`, which groups several cases under one escalation record — entity-service's `case_escalation` has no such grouping, only a per-case `current_level`/`previous_level` history), so `postgresViewerAccountClient.GetEscalationsByAccount` (`internal/handler/accounts_postgres.go`) resolves the account's own case ids via `POST /cases/search` (`accountId`, `in`) and feeds them into entity-service's existing `POST /escalations/search`. Each `case_escalation` row becomes its own result row — `severity` is the raw current-level **number** (`"3"`, not `"EL3"`: entity-service's own `Escalation.CurrentLevel.ID` wire shape already strips the `case_escalation_level_enum` prefix, confirmed directly against a real escalation; no equivalent of ServiceNow's "High Severity"/"Medium Severity" picklist exists) and `state` is derived (`"0"` = de-escalated back to baseline, anything else = escalated), since the table has no open/closed column of its own. `POST /accounts/{accountId}/cases/{caseId}/escalate` (`EscalateCase`) is removed with the ServiceNow client: it had zero callers in the webapp or microapp — `CsmAccountDetailPage.tsx`'s `EscalationsSection` is deliberately read-only (see its own doc comment), and the real "escalate a case" UI (`EscalateCaseDialog.tsx`) goes through the unrelated, entity-service-backed `POST /cases/{id}/escalations` instead.

**Found live, against the real database, while verifying this change: `POST /cases/search`'s `accountId` filter is `in`/`notIn` only, never `eq`** (`eq` is a 400 `does not support op "eq"`) — this was caught by actually calling the real entity-service HTTP API end to end rather than trusting a unit test built on a hand-written fake, which happily accepted whatever shape the fake expected. A second, more serious bug surfaced the same way: `accountId`+`in` was *accepted* by entity-service's own filter parser but **silently never applied** by its Postgres repository — a real, pre-existing entity-service bug this discovery led to fixing (see that repo's own `CLAUDE.md`, "case search accountId filter"). Before that fix, `GetEscalationsByAccount`'s own case-id lookup returned every case in the system instead of the account's own — confirmed directly (22,361 cases returned for an account verified by direct SQL to have exactly 1,585). Anyone touching a case-search-backed Postgres filter should verify it the same way: a hand-rolled fake test double proves the Go code calls the client correctly, never that the client's *filter* actually narrows anything on the real data.

**`POST /customer-health/summary` and `GET /customer-health/accounts/{id}` moved onto entity-service.** The original implementation (`GetCustomerHealthSummary`/`GetCustomerHealthDetail` in `internal/servicenow/customer_health.go`) called a legacy upstream service to compute seven account/project risk flags (`hasNoGoLive`, `hasRecentCases`, `hasEolProduct`, `hasAbandonedMigrations`, `hasMigrationDelays`, `hasRecentEscalations`, `noSupportCases6mo`). This was first ported from an approximation, then corrected once the legacy system's own precise rules for each flag were confirmed — see "Risk flags corrected against the legacy system's own rules" below for the precise fixes and how each was verified against real data. `postgresCustomerHealthClient` (`internal/handler/customer_health_postgres.go`) originally derived all seven flags here from real, populated Postgres columns. Both endpoints are now computed server-side by entity-service (the summary by `POST /accounts/search`, the account detail by `GET /accounts/{id}/health-detail`, see "The account detail is one request" below); the rule descriptions that follow are the history of why each flag has the semantics entity-service implements:

- `hasNoGoLive` — `projectGoLiveStatus`/`accountGoLiveStatus`: a project with a recorded `onboarding_go_live_date` (`ProjectView.GoLiveDate`) has gone live; otherwise the account's `activationDate` decides — no activation date is `"N/A (No Start Date)"` (pending, not a risk), an activation before a **fixed** grandfather-clause date (`customerHealthLegacyActivationCutoff`, `2024-01-01` — not a rolling "N years ago" window that moves forward with time) is treated as a long-standing live customer, and only an activation 6+ months old (using a `30.4375`-day average month length, not a calendar-month diff) with no go-live date is the real risk (`"Hasn't Gone Live in 6 months"`, `isRisk: true`). Both "has gone live" branches report the identical plain `"Has Gone Live"` status string — confirmed against a live sample of real accounts predating the cutoff; an earlier version of this port invented a distinct `"Has Gone Live ( Customer for over 2 years )"` string for the legacy-activation branch with no real-data confirmation, since corrected. `project.onboarding_status` plays no part in this decision at all (see the history note below — it used to, incorrectly).
- `hasEolProduct` — any deployed product under the account's projects' deployments has a product version whose `supportEoLDate` has passed, fetched with `includeInactive: true` (`entityDeploymentsSearchRequest.IncludeInactive`, entity-service's own `SearchDeploymentsRequest.IncludeInactive` — additive, see that repo's own `CLAUDE.md`): a deactivated/decommissioned deployment can still carry real EOL product history that must count toward this flag. The project detail view's own plain "Deployments" list (`deploymentRefs`) keeps a separate, `includeInactive: false` fetch, so that list's own active-only semantics are unchanged.
- `hasRecentCases` / `noSupportCases6mo` — a case-**like** work item (`isCustomerHealthCaseLikeType`: case/service_request/engagement/security_report_analysis — explicitly **not** announcement) created within the last 180 days (`customerHealthRecentWindow`); the two flags are exact inverses. Expressed as an inclusion filter (`type`/`in`) rather than an exclusion, since entity-service's case-search `type` filter only supports `op: "in"`, never `notIn`.
- `hasAbandonedMigrations` / `hasMigrationDelays` — a still-open (`state != closed`) `type: engagement, engagementType: migration` case older than 180 days (`customerHealthAbandonedWindow`) / 60 days (`customerHealthDelayWindow`) respectively — two thresholds over the same underlying signal, both this file's own judgment call, not a ported spec.
- `hasRecentEscalations` — any of the account's cases has a `case_escalation` row (via `accounts_postgres.go`'s same case-id-then-escalations-search pattern) created within the last 90 days (`customerHealthEscalationWindow`).

**Superseded:** the summary list no longer scans or derives flags in this backend at all: every `POST /customer-health/summary` request is one `POST /accounts/search` with `includeHealthSummary` (see "The health-status-filtered summary path 400'd" below), and `filteredAccounts`, `scanAccountsPage`, `accountHasProduct`, `accountFlags` and the per-account flag helpers described in this paragraph and the next are deleted. What follows is the history of why each of the six filters (`email`/`phrase`/`risks`/`region`/`product`/`abtTeam`) now has the semantics entity-service implements: `region` matches the account's sub-region, `abtTeam` its CRE/SRE team name, `product` any deployed product, `risks` any one of the seven flags (OR).

**All six filters — `email`/`phrase`/`risks`/`region`/`product`/`abtTeam` — are applied now.** Found live (via a captured record of real traffic): only `email`/`phrase` actually narrowed results; `risks`/`product`/`abtTeam` were accepted on the wire (the `customerHealthSNClient` interface already declared them) but silently never passed into `filteredAccounts` at all, and `region` was compared against the wrong account field (`Region`, a coarser value like `"APAC"`/`"NA"`) instead of the one the filter dropdown's values actually match (`SubRegion`, e.g. `"ASIA"`/`"NA - WEST"` — see entity-service's own `CLAUDE.md`, the `AccountView.SubRegion` addition), so every region value matched zero accounts. `filteredAccounts` now runs a single `customerHealthAccountQuery` (`region`/`risks`/`product`/`abtTeam`) through a bounded scan-and-filter path over the base-filtered (life_cycle+hasProject+email+phrase) account set: `region` matches `a.SubRegion`, `abtTeam` matches `a.CreTeam`/`a.SreTeam.Name`, `product` matches any deployed product (active or not) under the account's projects' deployments via `accountHasProduct` (reusing `deployedEolProducts`'s own second return value), and `risks` matches any of the account's seven computed flags via `customerHealthAccountMatchesAnyRisk` (OR within the requested risk list). `GetCustomerHealthDetail`'s per-project `ProjectDetail` rows reuse the identical flag logic scoped to one project, with drill-down lists (`detailedRecentCases` grouped by severity, `detailedAbandonedCases`/`detailedMigrationDelays`/`detailedEscalatedCases` as case links, `softwareModel` as the EOL product list) built from the same queries each flag's own computation already ran. `riskClient`'s own risk-tracking (`internal/risk` — `OpenRisk`/`CloseRisk`/`MarkHealthy`/`GetAccountHealthStatus`/action items) is unrelated and untouched: that's a human-driven health-status override layered on top of these seven computed flags by `customer_health.go`'s own `enrichAccountSummaries`, not replaced by it.

**Three more bugs found the same way — by calling a real, locally-run entity-service against the real database, not just a hand-written fake — while verifying this change further:**

- `ProjectView.OnboardingStatus` on the wire is `"Not-Started"`/`"In-Progress"`/`"Completed"`/`"Not-Applicable"` (hyphenated, title-case), not the raw `NOT_STARTED`/`IN_PROGRESS` enum label the database column stores — entity-service's own `project_repo.go` reshapes it with `INITCAP(REPLACE(p.onboarding_status::TEXT, '_', '-'))` before it ever reaches a caller. A check written against the raw enum compiles and passes every fake-backed unit test, then matches nothing against real data — `hasNoGoLive` would never fire for any account, silently. Fixed with `projectNeedsGoLive`, which checks the real hyphenated values.
- (Superseded: `GetCustomerHealthDetail` is now one entity-service request and none of the helpers named here exist any more.) `GetCustomerHealthDetail` originally re-fetched a project's entire case list from scratch, separately, once per flag (recent/abandoned/delayed/escalated) and again per project — for a real account with 21 projects and ~1,600 cases this took over two minutes and timed out. Fixed by fetching the account's cases and escalations exactly once (`accountCasesFull`/`searchEscalationsForCaseIDs`, bounded pagination) and grouping/filtering them client-side per project (`projectDetail` now takes the pre-grouped slices instead of making its own network calls). A fake test double that returns instantly can't surface a cost bug like this; it only shows up against real data volume.
- entity-service's own pagination hard cap is 50 rows per search request (`limit cannot exceed 50`), confirmed live — the former `searchEscalationsForCaseIDs` originally requested up to 200 in one call and got a 400. Both this and `GetEscalationsByAccount` (whose own caller-facing `limit` can be up to 100) now loop across entity-service pages instead of assuming one call covers the request.

**A fourth bug, found later a different way — comparing the old (legacy-backed) `/customer-health/summary` response against this one for the identical request, rather than against real entity-service data**: the two endpoints reported very different account counts for the same request, with the new endpoint's extra rows including accounts that are not real, currently-active customers. `filteredAccounts` applied no active/inactive filter at all — every account ever synced, deactivated or not, counted. This was first (incorrectly) addressed by requiring `account.deactivation_date IS NULL`, reasoned from an unrelated legacy account-search endpoint's own exclusion of accounts whose status was "lost" — since superseded (see "Risk flags corrected against the legacy system's own rules" below) once the real account-scoping rule for this specific endpoint was confirmed. `GetCustomerHealthDetail`'s own account lookup (by a specific, already-known account id, not a list) is deliberately left unscoped: a CS engineer may legitimately want to view a deactivated account's health history.

**Risk flags, and the account list itself, corrected against the legacy system's own confirmed rules.** Once those rules were obtained and checked against this port, several things disagreed, each confirmed against real staging data (not just hand-written fakes) by querying the real Postgres database directly and comparing against the legacy endpoint's own response for the identical account/request:

1. **`hasNoGoLive` read the wrong signal entirely.** The old approximation checked `project.onboarding_status` (`Not-Started`/`In-Progress`); the correct rule instead checks whether the project has a recorded go-live date at all, and if not, how long ago the account activated. `ProjectView` had no `GoLiveDate` field on `SearchProjects`'s own response at all — only `GetProjectByID` selected `project.onboarding_go_live_date` — so entity-service's `domain.Project`/`domain.ProjectView`/`project_repo.go`'s `SearchProjects` query/`project_service.go`'s mapping all gained a `GoLiveDate *time.Time` field (the same class of "repository selects it, service layer drops it" bug this file's own history already has precedent for — `ClosureState`/`StartDate`). `entityAccountView` gained `ActivationDate *string` (`account.activation_date`, plain `YYYY-MM-DD`) and `entityProjectView` gained `GoLiveDate *string` (RFC3339 — entity-service marshals `*time.Time`, a different format from `ActivationDate`, so the two needed different `time.Parse` layouts). `projectGoLiveStatus`/`accountGoLiveStatus` (`customer_health_postgres.go`) are the faithful port.
2. **`hasRecentCases`/`noSupportCases6mo` counted announcements as cases.** The correct rule explicitly excludes `Announcement`-type work items; `accountHasCasesSince` applied no type filter at all, so an account whose only recent activity was an announcement was wrongly reported as having recent cases (and, by the inverse, wrongly *not* flagged as having no support cases in 6 months). Since entity-service's case-search `type` filter only supports `op: "in"` (never `notIn` — see that repo's own `CLAUDE.md`, "`case_filters.go`"), "exclude announcement" is expressed as "include every other case-like type" (`customerHealthCaseLikeTypes`), applied consistently to both the recent-cases check and `projectDetail`'s own case grouping.
3. **`hasEolProduct` missed deployments that had been deactivated.** See the bullet above and entity-service's own `CLAUDE.md` for the full fix (`SearchDeploymentsRequest.IncludeInactive`) — found by a live reproduction against a real staging account whose only deployments carrying real, expired product versions were all `is_active = false`, which `SearchDeployments`'s permanent `is_active = TRUE` filter (a deliberate default for every other caller, e.g. a project's own deployment listing) silently excluded.
4. **The account list itself was scoped wrong (see the fourth bug above).** The correct rule is `account.life_cycle = 'Customer'` (a distinct column from `account.classification`, a different, business-segment axis) **and** the account has at least one project — not `account.deactivation_date IS NULL`. Confirmed directly against staging: `life_cycle = 'Customer'` alone still overcounts; adding "has at least one project" narrows that to exactly the legacy endpoint's own reported count for the identical, unfiltered request. Notably the correct rule has **no** active/inactive check at all — several of the matching accounts are themselves deactivated and must still be included, which is why `SearchAccountsFilters` gained `LifeCycle`/`HasProject` (both additive; entity-service's own `CLAUDE.md` has the repository-level details) rather than this continuing to ride on `Active`.

Verified end to end against real staging data for one account exercising the first three fixes at once: `account.activation_date` and both projects' `onboarding_go_live_date` are NULL (→ `"N/A (No Start Date)"`, pending, matching the legacy endpoint exactly); the account's only `work_item` rows are three `ANNOUNCEMENT`-type records (→ `hasRecentCases: false`/`noSupportCases6mo: true`, matching); and every EOL-expired deployed product on the account lives on a deployment with `is_active = false`, while the account's two active deployments carry zero deployed products at all (→ `hasEolProduct: true` only with `includeInactive: true`, matching). All seven flags for this account now match the legacy endpoint's own response exactly, and the account-list count matches for the unfiltered request too.

**`GetCustomerHealthDetail` 404'd for every account — a real, 100%-reproducing bug, not a data gap.** It resolved the account via `POST /accounts/search` with `Filters.SearchQuery` set to the account's own UUID — but entity-service's `SearchQuery` filter only ever matches `account.name`/`sf_id`/`number` with `ILIKE`, never `account.id` (see that repo's own `account_repo.go`), so a UUID search query matches nothing and the account was always reported not-found, regardless of whether it existed. Confirmed against the legacy implementation this ports: it resolves the account with a direct by-id lookup and maps only a genuine upstream not-found response to its own 404 — the same shape this should have had from the start. Fixed by calling entity-service's real by-primary-key `GET /accounts/{id}` (`entity.CustomerEntityClient.GetAccount`, already used elsewhere in this backend — `accounts.go`'s own `GetAccount` handler) instead, mapping only a genuine upstream 404 (`apierror.Error.StatusCode == 404`) to `viewer.ErrAccountNotFound` so a real unknown-account 404 still reaches the caller the same way it always did. Verified end to end against real staging data: a real account id now returns its full detail payload (previously 404 for every account without exception); an unknown id still 404s. The sibling account-detail-page endpoints (`GET /accounts/{id}/project-health-statuses`, `/health-summary`, `/action-items`, all backed by `internal/risk` → entity-service's own by-id routes) were checked too and were never affected — this bug was isolated to the one method that used a search instead of a direct lookup.

**The account detail is one request (`GET /accounts/{id}/health-detail`).** `GET /customer-health/accounts/{id}` used to make a stream of gateway calls per click: `GET /accounts/{id}`, a projects search, a case search that paged every case of the account (50 per request, up to 20,000), an escalation search for those cases, then a deployment search (twice) and a deployed-product search per project, and it got 429-throttled on larger accounts. `postgresCustomerHealthClient.GetCustomerHealthDetail` now makes exactly one call, `entity.CustomerEntityClient.GetAccountHealthDetail`, and `accountDetailFromEntity` reshapes the answer into `viewer.AccountDetail`; entity-service computes the flags, windows and drill-down lists in a fixed number of statements however many projects and cases the account has. The wire format is unchanged: every id (`sysId`, `escalationSysId`, case, deployment and project ids) is the flat 32-character form (`uuidToSysID`, dashes stripped) that `internal/risk` uses, so the webapp can still match a project's card to its health-status row; every list is `[]`, never `null`; a `detailedEscalatedCases` entry carries `number`, `escalationSysId` and `escalationNumber` (the case number: an escalation has no number of its own) and no `sysId`. A 404 from entity-service (no such account) still becomes `viewer.ErrAccountNotFound` and the handler's 404; any other error goes through `mapUpstreamErrorGeneric` (a 429 surfaces as 500, 502/503/504 as 503). Go-live status, abandoned/delayed windows and the escalation rule now live in entity-service only; this backend no longer re-implements them. Deleted with this change: `accountCasesFull`, `searchEscalationsForCaseIDs`, `accountProjects`, `projectDeployments`, `deployedEolProducts`, `projectDetail` and its grouping helpers, `projectGoLiveStatus`, the case-page and window constants, and the entity search view types only they used.

**Removed as dead code**: case attachments (`GET /cases/{caseId}/attachments-info`, `GET /attachments/{attachmentId}/download`) and the ABT team schedule (`GET /abt-team-schedule`) had zero callers anywhere in the webapp or microapp — the real case-attachment feature calls entity-service's `POST /attachments/search`/`GET /attachments/{id}/content` directly, and the real team-schedule feature (`CsmTeamSchedulePage.tsx`) calls the separate, entity-service-backed `/team-schedule/*` routes (`cmd/server/main.go`'s unconditionally-registered `scheduleHandler`). All three went with the ServiceNow client (see the top of this section).

**Marking a project at-risk/healthy silently failed to update on screen — a dashed-vs-flat sys_id mismatch between two sibling endpoints.** `GetCustomerHealthDetail`'s `ProjectDetail.SysID` (and every other sys_id-shaped field it builds — deployment/case/escalation sys_ids) was a raw dashed entity-service UUID, while `internal/risk`'s own `GetAccountHealthStatus` (backing `GET /accounts/{id}/project-health-statuses`) returns `ProjectSysID` in the flat, no-dashes sys_id shape documented in `internal/risk`'s own "sys_id ↔ UUID" conversion (see its CLAUDE.md). The webapp joins these two responses by comparing `s.projectSysId === project.sysId` — a format mismatch meant the join could never match, so every project card silently fell back to its default "to be reviewed" display regardless of the real stored status, and a status mutation appeared to do nothing because the page immediately re-read the now-current data through the same broken join. Fixed by adding `uuidToSysID` (`customer_health_postgres.go`, mirroring `internal/risk`'s own private helper of the same name and purpose) and applying it everywhere `GetCustomerHealthDetail` builds a sys_id-shaped field, so both endpoints now agree on the flat format. A second, related bug in `summaryFilteredByHealthStatus` (the Customer Health list's health-status filter) compared the opposite way — an `idSet` built from flat sys_ids against `acc.AccountSysID`, which is dashed — so every health-status filter selection matched zero accounts; fixed with the inverse helper, `sysIDToUUID`. Verified end to end against real staging data for a real account's projects, confirming `ProjectDetail.SysID` now outputs the same flat value `GET /accounts/{id}/project-health-statuses` reports for the identical project.

**The health-status-filtered summary path 400'd on every single request — a pagination-cap mismatch.** `summaryFilteredByHealthStatus` (`customer_health.go`, now `summaryViaSearch`) paginates through entity-service's `POST /accounts/search` while intersecting a health-status filter against the full account set, and used `batchSize = 200` — but entity-service's own `normalizePagination` hard-caps `limit` at 50 ("limit cannot exceed 50"), rejecting the whole request with a 400 regardless of how many accounts would have matched. Selecting Healthy/At Risk/To Be Reviewed on the Customer Health dashboard could never return a result. Fixed by lowering `batchSize` to 50 (and `maxBatches` from 500 to 2000, to keep the same ~100,000-account ceiling). **Superseded:** that paging loop (and the in-memory intersection with `GetAccountsByHealthStatus`) is gone, and so is the branching: `GetSummary` is now, for EVERY request with or without a health-status filter, exactly one `POST /accounts/search` (`entity.CustomerEntityClient.SearchAccountsWithHealth`) carrying the `lifeCycle`/`hasProject` base filter, `searchQuery`, `ownerEmail` (always the caller's token email), `subRegion`, `risks`, `product`, `abtTeam`, `healthStatus` and `includeHealthSummary`; entity-service filters, paginates, returns the filtered `total` and each row's health flags, so the cost no longer grows with the account count (the old path made thousands of gateway calls and was throttled with a 429, surfaced as a generic 500). `limit` is cut to entity-service's cap of 50 for every request (`healthSummarySearchMaxLimit`; the webapp sends at most 25; the old unfiltered path allowed this backend's 100); the `healthStatus` filter is omitted from the body when the request carries none, and an unrecognised non-empty `healthStatus` still answers empty without an upstream call. Each row's `healthStatus` is the lowercase value from its `healthSummary`; an account with no recorded health rows reads `to_be_reviewed`, exactly what the batch health-summary lookup the unfiltered branch used to call reported. The per-account fan-out (`accountFlags` per account, `GetBatchHealthSummaries`) and the 10,000-account client-side scan that region/risks/product/abtTeam filters used are deleted.

**The "My Accounts" email filter trusted a caller-supplied email verbatim — an IDOR.** The webapp's only caller of this field (`CustomerHealthDashboardPage.tsx`'s "My Accounts" scope toggle) always sends the signed-in user's own email, with no UI path to send anyone else's — but `GetSummary` passed whatever `email` the request body carried straight to entity-service, so any caller could substitute a colleague's email and see that colleague's own "my accounts" results. `GetSummary` now overrides any non-empty `payload.Email` with the authenticated caller's own token email (`middleware.UserInfo.Email`) before forwarding — a non-empty value in the body is only ever read as "filter to my own accounts," never as whose.

**Superseded (deleted):** **Combining more than one client-side filter (region/risks/product/abtTeam) was slow — each of up to 10,000 scanned accounts computed its risk flags via a dozen+ sequential entity-service calls, one account at a time.** `filteredAccounts`' per-page account loop now delegates to `scanAccountsPage`, which evaluates the accounts of one page concurrently (`golang.org/x/sync/errgroup`, bounded to `customerHealthScanConcurrency` = 8 accounts at once) instead of sequentially. Each account's own calls still happen in the same internal order as before (intra-account parallelization was tried and reverted — it broke a test fixture that depends on `SearchCases` call order, and a real `-race` data race once two accounts' calls landed on the same connection concurrently); only the cross-account fan-out is new. Order is preserved exactly: each goroutine writes its verdict into an index-addressed slice, and the matched set is reassembled by walking that slice in the original page order afterward, so pagination stays stable across repeated identical requests (`TestPostgresCustomerHealthClient_RisksFilter_PreservesAccountOrder`). The whole scan, including `scanAccountsPage` and `customerHealthScanConcurrency`, is gone: region/risks/product/abtTeam are server-side filters of the single `POST /accounts/search` call, so there is nothing left to parallelize.

## Custom dashboards (`/dashboards/generate`, `/dashboards/custom/*`, `/dashboards/shared/*`)

A saved dashboard is the definition the user saved, stored by entity-service as opaque text
(`custom_dashboard.definition`). Every read checks it again with `dashboard.ParseGenerated`, the check
it passed when it was saved (`GetCustomDashboard`, `GetSharedDashboard` in
`internal/handler/custom_dashboards.go`).

**Known limitation: saved definitions are not migrated.** When a widget type, field or rule changes so
that a saved definition no longer passes, the owner's and every recipient's view answer 422 (the
message asks the owner to generate it again), and the only repair is regenerating it. Drawing it
anyway could run queries the current rules refuse. A change that would break saved dashboards needs
its own plan: keep accepting the old form, or migrate the stored rows.

**A save of a served dashboard must store it unchanged.** The webapp's "Edit with AI" Save and its
Rename both PUT `/dashboards/custom/{id}` with the dashboard as `GET /dashboards/custom/{id}` served it
(a rename changes only `displayName`); `SaveCustomDashboard` turns that back into the file format with
`draftToDefinition` (widget ids renamed back, the injected `type` filters stripped). Saved dashboards are
live in production, so that round trip is what keeps a rename from changing anything but the name:
`TestDraftToDefinition_RoundTrip` pins it. A new served field, or a change to `widgetViews` /
`widgetTemplates` / `StripImpliedTypeFilters`, must keep that test passing, or every rename and edit
would rewrite the stored definition.

**Who can reach what** (pinned by `cmd/server/custom_dashboard_routes_test.go`): generating, saving,
deleting and sharing (`/dashboards/generate`, `/dashboards/custom/*`) are `PermWrite`, CS engineers and
admins. Reading what was shared with you (`/dashboards/shared*`) is `PermView`, like the system
dashboards, because the share picker offers every internal user and a team share reaches every member:
with `PermWrite` a view-only recipient would be handed a dashboard that answers 403. Opening one grants
no data: each widget calls its own search route with the viewer's permissions (time cards, incidents
and change requests keep theirs), so a widget outside the viewer's role fails on its own.

**A closest dashboard's note.** When a request cannot be built exactly, the catalogue (section 1) has the
model build the closest dashboard it can and add a top-level `note`, one sentence on what differs from the
request; it declines only when nothing close answers it. `splitGeneratedNote`
(`internal/handler/dashboard_generator_service.go`) takes the note off each candidate before
`ParseGenerated` and starts the chat `reply` with it. The note is never part of the dashboard, so the
draft, a save and a share never carry one, and `ParseGenerated` stays strict: a saved definition with a
`note` is refused like any unknown field. A note that is not a string or is over
`generatedNoteMaxChars` (500) makes that candidate invalid.

**Cases that moved to a state.** A case-family widget may filter on `stateEntered` (`in`, case states)
and `stateEnteredOn` (`gte` / `lte`, one date): the cases whose logged state history has a change to one of
those states in that window ("moved to Waiting on WSO2 today"), whatever their state now (entity-service's
`CLAUDE.md` has the search side). Case queries are otherwise passed through unchecked, so
`checkGeneratedStateEntered` (`internal/dashboard/generated_state_entered.go`) checks just these two at
generation, where the model can retry, rather than leaving a tile to fail on load: `in` with case states,
`gte` / `lte` with one date, a window only with a `stateEntered` in the widget (a slice's window may lean on
the widget's own `stateEntered`, as the webapp merges slices by field), a window of two plain dates or
instants that does not end before it starts (read as entity-service reads it: the last bound wins, a
date-only `lte` covers its day; a relative date is not compared), and neither in an `anyOf` branch. A
widget without them is not touched, so no saved dashboard changes. The catalogue (sections 5, 8 and 9)
teaches the model these widgets, and `TestParseGenerated_TheCatalogueStateEnteredExamplesAreValid` runs
every section 5 example that uses them through `ParseGenerated`. Deploy entity-service (which must accept
the fields) before the catalogue that teaches them.

**Time card totals widgets.** A time card widget may group on the server (`groupBy.field` `state`,
`user`, `project` or `day`, through `POST /time-cards/aggregate`, see "Time card totals" above), and only
a time card widget grouped by a field may set `groupBy.measure`: `count` (the default) or `hours`. The
registry refuses a measure anywhere else, so no other widget's groupBy changes meaning. A `day` grouping
needs `query.startDate` and `query.endDate`, at most 31 days, both counted (`checkDayWindow` in
`internal/dashboard/generated_resources.go`). Because every read checks a saved dashboard again, a window
of two relative dates must hold on **every** day, not just the day it was saved: `checkDayWindow`
resolves the pair on each day of 2024-2027 (`relativeDate` mirrors the webapp's resolver). So
`__daysAgo:30__`..`__today__` and last month (`__startOfMonth:-1__`..`__endOfMonth:-1__`) pass, while
"this quarter so far" is refused: it is short at a quarter's start and too long by its end. (The
catalogue teaches "last N days" on any time card widget as `__daysAgo:<N-1>__`..`__today__`, exactly N
days, so `__daysAgo:30__` is only the validator's upper bound; cases keep `__daysAgo:N__`.) A plain date
paired with a relative one is refused outright, because that window grows by a day every day.
`TestDraftToDefinition_KeepsTimeCardMeasure` pins the measure through a rename. Time card widgets
could not group before this, so no saved dashboard changes. The AI integration service's catalogue
(section 5a) teaches the model these widgets, and
`TestParseGenerated_TheCatalogueTimeCardTotalsExamplesAreValid` runs every grouped time card example
there through `ParseGenerated`, so the catalogue cannot teach a widget the save would refuse.

**Time cards by team.** A generated time card widget may hold `query.teamIds`: 1 to 20 team keys or names
(`valuesTeamNames`), or `["__current_team__"]`, the cards of those teams' current members. `groupBy.field`
`team` (one bar per team) needs the widget's own `query.teamIds`. Right after generation `WithDashboardTeams`
(`resolveTimeCardTeams` in `internal/handler/dashboard_teams.go`) swaps each key or name for the team's
group id (a CRE team's CRE group id, an SRE team's SRE group id), which is the Team Schedule's team id
that entity-service's `teamIds` matches; a group id already there is kept and `__current_team__` is left
for the webapp. An unknown team, or a team with no group configured, is an `errDashboardTeam` (422 with
the reason), as for a case's team filter. Only the generator checks these keys, so no saved dashboard
changes.

**Projects by team and by onboarding owner.** A generated project widget may hold `query.onboardingOwnerTeamIds`
(team keys or names, resolved to group ids by `WithDashboardTeams` exactly like a time card's `teamIds`: entity-service
matches the owner through `team_member`) and may group on the server (`groupBy.field` `onboardingOwner`,
`onboardingStatus` or `region`, through `POST /projects/aggregate`). Unlike time cards, `__current_team__` is refused
there (`errDashboardTeam`): it resolves only on a team-based dashboard with a team picker, and on a personal
dashboard it would quietly count nothing, so the model is taught to name the team.

**Projects by licence download and usage.** A generated project widget may hold `licenseDownloaded` and
`usagePublished` (JSON booleans), `licenseDownloadedFrom` / `To` and `usagePublishedFrom` / `To` (a date or a
relative date, UTC days; "the last 30 days" is `__daysAgo:29__` to `__today__`, both ends count) and `usageSource`
(`API_CALL` or `FILE_UPLOAD`), and may group on the server by `licenseDownloaded` or `usagePublished` (up to two
groups, yes and no, on a pie or bar; a usage grouping's window and source define the groups, they do not narrow the
projects). They are forwarded as they are to `POST /projects/search` and `/projects/aggregate`, which answer them
for internal callers only (entity-service's `CLAUDE.md` has the semantics: usage is matched by the node's project
key, a window or source alone reads as "has usage there", `usagePublished` false as "none there").
`projectConsumptionConflict` (`internal/dashboard/generated_resources.go`) refuses, for generated widgets **and**
file-loaded definitions (`validateWidgets`), what entity-service answers 400 or would count differently from what
was asked: `"licenseDownloaded": false` beside a download window (the effective flag, a slice's winning over the
widget's, as the webapp merges them), and a grouping beside the filters it already splits the projects by
(`licenseDownloaded` takes no `licenseDownloaded` or download window, `usagePublished` no `usagePublished`; the
usage window and source stay). The widgets count **projects**, never usage amounts, so "how much usage" is not
expressible. Deploy entity-service (which must accept the fields) before this backend, and this backend before
the catalogue that teaches them. `generated_project_consumption_test.go` pins the rules, and the catalogue's
section 5c examples run through `ParseGenerated`.

**Line widgets: `series`.** A `line` widget may set `series` to `["opened"]` or `["closed"]` to draw only
that line ("new cases per day", "cases closed per day", or an Edit with AI request such as "remove the closed
line"); without it both lines are drawn. `validateLineSeries` (`internal/dashboard/registry.go`) refuses an
empty list (leave the field out for both), an unknown or repeated value, and `series` on any other shape.
Every line widget saved or served before the field has none, so none of them changes. The view and the draft
carry it (`widgetViews` / `widgetTemplates`), so a rename or an edit keeps it:
`TestDraftToDefinition_KeepsLineSeries`, and the round trip fixture has a line widget with `series`. The
catalogue (sections 4, 8 and 9) teaches the model when to set it. Deploy this backend before the AI service
whose catalogue teaches it: an older backend refuses `series` as an unknown field, so those prompts would fail.

**Line widgets: a fixed window.** Instead of `days` (the trailing window ending today), a `line` widget may
set `startDate` / `endDate` (both inclusive) and `bucket` (`day`, the default, `week` or `month`), so a past
period such as "cases per day in December 2025" or "per month in 2025" can be a line; the frontend passes
them to `POST /cases/volume-trend`, which this backend forwards as is (entity-service's `CLAUDE.md` has the
endpoint's side). `validateLineWindow` (`internal/dashboard/registry.go`) refuses them on any other shape,
`days` with them, one date without the other, a `bucket` without dates or unknown, and a window over the
bucket's limit (90 days / 54 weeks / 24 months, mirroring entity-service's; a whole year by week is 54
weeks in a leap year that starts on a Sunday, such as 2040). The dates are two plain `YYYY-MM-DD` dates or
two relative dates, never one of each (that window grows daily); two relative dates must stay within the
limit on every day, because a saved dashboard is checked again on every read (`__startOfYear:0__` to
`__today__` by day is refused, by month it passes). That is checked exactly, on every day of one 400-year
Gregorian cycle (the calendar, weekdays included, repeats every 400 years), once per window and kept
(`relativeLinePoints`): sampling a few years missed windows that are too long only in rare years. Every line widget saved before these fields has none, so none of them changes. The view
and the draft carry them: `TestDraftToDefinition_KeepsLineWindow`. Deploy order: entity-service (which
must accept the fields first), then this backend, then the webapp, then the AI service (its catalogue). An older
entity-service ignores `startDate` / `endDate` / `bucket` and answers its trailing 30 days without an
error, so `CaseHandler.VolumeTrend` refuses (502) a fixed window answered without its echo
(`windowEchoed`) rather than show it as the window. Rolling this backend back once dashboards with `series`
or a window are saved makes those dashboards fail to open (an older `ParseGenerated` refuses fields it does
not know, a 422 on every read) until it is deployed again.

**Line widgets: `chart`.** A `line` widget may set `chart: "bar"` to draw the same points as bars ("cases
opened per month this year as a bar chart"): the same `POST /cases/volume-trend` data, `days` or window and
`series`, one request, and a relative window keeps moving with the date (which month slices on a `bar`
widget could not do: no token names "January of this year"). `"line"` or no `chart` draws lines, so no line
widget saved before the field changes. The registry refuses an unknown value and `chart` on any other shape.
The view and the draft carry it (`widgetViews` / `widgetTemplates`): `TestDraftToDefinition_KeepsLineWindow`.
Deploy this backend before the catalogue that teaches it, as for `series`.

**PLG widgets.** A widget's `resourceType` may be `plg_organization` (`POST /plg/organizations/search`)
or `plg_registration` (`POST /plg/registrations/search`, one row per organisation and product). Both
take the PLG searches' flat filters, and a generated one only those a prompt can name
(`generatedResourceRules` in `internal/dashboard/generated_resources.go`): `productCodes`,
`lifecycleStages`, `subscriptionTiers` (exact-case values from `plg/domain` and the products seeded in
`plg_product`), `registeredFrom` / `registeredTo` (a date or a relative date token), `unowned` (a JSON
boolean), `ownerIds` **only** as `["__current_user__"]` ("my PLG organisations": the webapp resolves it to
the viewer's user id, which is what an owner is), `ownerEmails` (another person's organisations: 1 to 20
email addresses, each with text on both sides of an `@` and at most 254 characters, never with `unowned`,
in one query or a widget's and a slice's together; the catalogue uses only addresses the request gives
and declines a name without one, as for a case's `createdBy`), `countryNames` (1 to 20 names as written, each 1 to 100
characters) and `countryUnknown` (a JSON boolean, never with `countryNames`, in one query or a widget's
and a slice's together), the playbook answer filter `playbookTask` (one task code) with `playbookAnswers`
(1 to 20 option codes) or `playbookUnanswered` (a JSON boolean; each needs `playbookTask` in the query or
the slice's, and the two never come together) and, on registrations only, `unacknowledgedOnly`. Never
another owner id or free text. Shapes: `count`; `list` (an organisation list sorts by `name` or `registeredOn`, a registration
list has one order and takes no `sortBy`); `pie` / `bar` with `slices` (each slice's query held to the
same filters) or `groupBy` on the server, organisations by `owner` or `country`
(`POST /plg/organizations/aggregate`) and registrations by `country` or `playbookAnswer` (with
`playbookTask` in the widget's query; `POST /plg/registrations/aggregate`; a registration is counted in
each answer it holds, a checklist's every ticked option and every answer its runs of several playbooks
asking the same task gave, so the groups can add up to more than the registrations, while each group
still matches its own click-through), on a pie or bar only; and, on registrations only, `line` (`POST /plg/registrations/volume-trend`: one
line, "Registered", with the case line's `days` or fixed window and `chart`, never `series`; the
registry allows a line on `case` or `plg_registration`). The three routes are `PermUsePlg` passthroughs in
`internal/plg` that check the filters as the searches do and leave the grouping, `maxGroups` and the
window to entity-service, whose 400 message comes back as it is (`trend_aggregate_wiring_test.go`).
`generated_plg_test.go` pins the generator's rules. The playbook codes are checked against the live
playbooks, not by `ParseGenerated`: `handler.WithPlaybooks` (`dashboard_playbook_answers.go`) makes the
service generator read every PLG playbook on each message (`plg.NewPlaybookLister`, PLG's own
entity-service configuration, which `cmd/server/main.go` shares with `plg.Mount`), send the AI service
`playbookAnswers` (`playbookAnswerFields`: the active playbooks' active, non-bookend single choice and
checklist tasks with options, one per code, sorted, table characters cleaned, a name or label cut at 100
characters and a code over 100 left out, so an admin's wording cannot grow the prompt, at most the AI service's
200 codes of 100 answers each; left out when none), and
refuse a dashboard naming a task or an answer they do not have (`errDashboardPlaybook`: 422,
`generate_playbook`, the reason and the known codes). A slice is checked as the webapp runs it, merged
over its widget key by key: a slice that names its own `playbookTask` but no answers runs with the
widget's `playbookAnswers`, so those are checked against the slice's task (an answer of another task
would count nothing). When the playbooks cannot be read, none are sent
and any playbook answer filter is refused. **Deploy the AI integration service first**: it refuses a
request field it does not know. The AI integration service's catalogue (section 5e)
teaches the model these widgets, and `TestParseGenerated_TheCataloguePlgExamplesAreValid` runs its
examples through `ParseGenerated`. **Access:** the PLG routes need `PermUsePlg` (CS engineer and admin),
narrower than `PermView`. Every role that can generate or save a dashboard (`PermWrite`) also holds it
(`TestAccessGuard_DashboardWritersCanReadPlg`), so the author can always see what they built; a
recipient of a shared dashboard without PLG access gets a 403 on those widgets alone, and the webapp's
tile says so. PLG widgets are new resource types, so no saved dashboard changes.

**Sharing by link** (entity-service's `CLAUDE.md`, "Saved custom dashboards: sharing by link", has the
rules). The owner's routes `GET` / `PUT` / `DELETE /dashboards/custom/{id}/link` are `PermWrite` like
the other share routes; `POST /dashboards/shared/link` (`OpenDashboardLink`) is `PermView`, for the same
reason as the Shared list: anyone internal with the link may view. The link id is a bearer secret:
it comes in the body (`{linkId}`), never the path, is checked against `uuidRe` before any upstream call
(a 400 with `errMsgDashboardLinkInvalid`, "copied in full"), lower-cased and passed on, and is never
logged or quoted back. An upstream 404 (the link is off, unknown, or the caller is not internal staff:
entity-service does not tell them apart) gets its own readable message (`errMsgDashboardLinkNotFound`);
everything else goes through `mapUpstreamErrorGeneric`. `sharedViaLink` on both Shared responses says
the caller has the dashboard only through its link. The routes are in
`cmd/server/custom_dashboard_routes_test.go`'s must-exist list.

**Why a dashboard cannot be generated.** A 422 carries a reason the webapp shows under its lead line.
The model's own sentence (`{"error": ...}`, catalogue section 1: why, and what to ask instead) goes through
`declineMessage` (`dashboard_generate_errors.go`): control characters dropped, whitespace collapsed, cut at
`maxDeclineRunes` (300) on a word with "…", and `errMsgGenerateRefused` when nothing is left. The name
resolvers below give their own reasons.

**Names in a generated case filter become what the case search matches.** The model only knows what the
user wrote, so wrappers around the generator (`cmd/server/main.go`, in this order) resolve it once, right
after generation; from then on the dashboard holds what the search matches, so the reply, Save, a share
and every read need nothing more:

- `WithDashboardTeams`: a `creTeam` / `sreTeam` key or name becomes the team's group id.
- `WithDashboardProducts` (`dashboard_products.go`): each `product` value (`in` or `notIn`) becomes the
  product's catalog name ("API Manager" -> "WSO2 API Manager": the search matches it exactly), and a
  `productVersion` value becomes that product's recorded versions ("4.3" every 4.3.x, "4.x" every 4.*).
- `WithDashboardProjects` / `WithDashboardAccounts` (`dashboard_projects.go`, `dashboard_accounts.go`,
  one shared `namedResolver` in `dashboard_named_filters.go`): a `project` (key or name) or `account`
  (name or account number) filter becomes `projectId` / `accountId` with the same op, on the record's
  id, so a renamed project still matches. An exact key / number wins, then one exact name, then the only
  match of the caller's own search (`/projects/search`, `/accounts/search`, scoped to what they may see).
  The search is read page by page, up to `namedSearchPages` (10 pages of 50): a key is taken as soon as
  it is seen, but one exact name only once every page has been read, since another record of that name
  (or the key) may be on a later page; a name matching more than those pages hold is "matches several".
- `WithDashboardRegions` (`dashboard_regions.go`): a `region` filter stays `region` (entity-service
  matches it trimmed and lower-cased), but each value is checked against the regions of the caller's
  cases, read once per dashboard with `/cases/aggregate {groupBy: region}` and only when a region filter
  is present, and becomes that region's label ("apac" -> "APAC"), duplicates dropped. A region no case's
  account has is a 422 (`generate_region`) listing the regions there are; a failed read is a 502
  (`generate_region_lookup`).

A value that names nothing, or several, is a 422 (`generate_product`, `generate_project`,
`generate_account`) naming the candidates, e.g. `"quartz labs" matches several projects (Quartz Labs
(QRTZ-PROJ1), Quartz Labs (QRTZ-PROJ2)); name the one you mean.`; a search that fails is a 502 (`_lookup`).
The 422 is logged as which filter it was only, never its reason: that names what the user typed and the
records it matched, such as a customer's name. Never
dropped: a `notIn` that left out nothing would count every product or project under a title that says
otherwise. `ParseGenerated` checks the shapes first (`generated_product_version.go`,
`generated_project.go`): `product`, `project`, `account` and `region` are `in` or `notIn` with names,
the last three never in an `anyOf` branch; `productVersion` is `in`, never in an `anyOf` branch, and needs exactly one
product kept (`in`) in the same search (a slice's product filter of any op replaces its widget's, as the
webapp merges a slice by field); a grouping by `productVersion` needs it in the widget's own query.
`TestParseGenerated_TheCatalogue{Product,ProductVersion,Project,Region}ExamplesAreValid` run the catalogue's
section 7 examples through the same check. An edit sends the resolved ids back to the model; the
catalogue tells it to keep `projectId` / `accountId` filters as they are. Nothing saved before these
filters had them, so no saved dashboard changes. Deploy entity-service first (product `notIn`,
`productVersion`, `region`, grouping by `project`, `productVersion` and `region`), then this backend,
then the AI service.

**What one user can spend on model calls.** Every `POST /dashboards/generate` that passes the prompt
checks counts against the caller's `handler.GenerateRateLimiter` (keyed by the token's user id):
`DASHBOARD_GENERATE_LIMIT_PER_MINUTE` (default 10) in any minute and `DASHBOARD_GENERATE_LIMIT_PER_DAY`
(default 100) in any 24 hours, else 429 with `Retry-After` before the generator is asked. The counts are
in memory, so per backend instance and reset on restart: a cost guard, not an exact quota. The draft is
capped too: over `generateDraftMaxBytes` (64 KiB, the size entity-service allows a saved definition) as a
definition is a 413 before any call, and csm-ai-integration-service refuses the same with a 400, so one
call sends the model at most the catalogue, a 2,000-character prompt and a 64 KiB draft.

## Running locally

```bash
# from apps/csm-portal/backend
go run ./cmd/server/main.go
```

The server auto-loads `.env` from the working directory at startup (silently ignored if absent). No need to `source .env` manually.

`cp .env.example .env` is enough to start: `DASHBOARDS_DIR` points at the committed `dashboards.example/` (a missing directory is fatal). For a real dashboard set, `cp -r dashboards.example dashboards` and repoint it — `./dashboards` is gitignored.

`CSM_TEAM_REGISTRY` (team vocabulary: `teamKey|Display Name|FAMILY|groupId` rows, comma separated) and `CSM_USER_ROLES` (assignable-role allow-list) are read **here**, not in `entity-service` — they moved. Both are resolved once at startup into `internal/directory`, so `POST /roles/search` makes no upstream call. `POST /teams/search` lists the entity service's `team` table (`ReferenceHandler.WithEntityClient`) and swaps each team whose name matches a registry row for that row's entry (registry key as `id`, family, group ids) — consumers resolve a team id by key, so a matched team must keep it; an unmatched team is listed by its `team` id and name, plus, when its `type` is `cre-abt`/`sre-abt`, that family and its row id as `creGroupId`/`sreGroupId` (an account-based team's row id is the group id its accounts' `cre_team_id`/`sre_team_id` hold), so a team missing from or renamed against the registry still appears in the Cases CRE/SRE Team dropdowns. That derived name is capitalised when stored all lower case (as the registry spells them), and an account-based type that entity-service reports with `hasAccounts: false` (a rota-only team no account names) is left out; an entity-service that sends no `hasAccounts` is not filtered. A request with a `family` filter, or a handler with no entity client, is answered from the registry alone, because family lives only there. A malformed row, an unknown family, or a duplicate team key/display name is fatal at startup, naming the row. Both are flat single-line strings on purpose: the deployment platform's configuration UI is one-dimensional and stringifies nested collections, so a structured registry cannot be deployed at all. Do not introduce nested-collection configuration.

## Salesforce record links: `SALESFORCE_WEB_BASE_URL`

Optional. An absolute https base URL of the Salesforce org (e.g. `https://example.lightning.force.com`; trailing slash trimmed; no userinfo, query or fragment). `loadSalesforceBaseURL` (`cmd/server/salesforce_config.go`) validates it at startup: empty means off, a malformed value refuses to start. When set, `AccountHandler`, `ProjectHandler` and `UsersHandler` (`WithSalesforceBaseURL`, `internal/handler/salesforce_links.go`) add an optional `salesforceUrl` string to `GET /accounts/{id}`, each row of `POST /accounts/search`, `GET /projects/{id}` and `GET /users/{id}`, built from the record's `sfId`: `<base>/lightning/r/Account/<id>/view`, `<base>/lightning/r/Project__c/<id>/view` and `<base>/lightning/r/Contact/<id>/view` (a user's `sfId` is its contact record), id path-escaped. It is omitted when the base is unset, the record has no `sfId`, or the body is not a JSON object. Project search rows carry no `sfId`, so they get no link; user search and `POST /users/by-ids` rows get none either (only the detail page shows it). The base URL lives here, never in the webapp.

## Feature flags: `CSM_MIGRATION_*`

Flags named `CSM_MIGRATION_<FEATURE>_ENABLED` gate customer-onboarding cutover features. Each is **off unless its value is exactly `true`** (whitespace-trimmed — `1`, `TRUE`, `yes` are all off), deliberately stricter than `strconv.ParseBool` leniency: these are cutover switches that must never flip on by accident. Off means **no behaviour change at all**: the handler is not constructed and the route is not registered in `cmd/server/main.go`, so the path 404s like any unknown one. Resolve a flag with a `load<Feature>Enabled()` in `main.go` backed by a pure `<feature>Enabled(raw string) bool` that `main_test.go` table-tests.

- `CSM_MIGRATION_ONBOARDING_STATUS_ENABLED` → `GET /projects/{id}/onboarding-steps` (`OnboardingStepHandler`, `internal/handler/onboarding_steps.go`, `PermView`). It pages through the entity service's onboarding ledger (`CustomerEntityClient.SearchOnboardingSteps`, `internal/entity/onboarding.go` — a **typed** method, unlike the raw-passthrough rest of `customer.go`, because the handler regroups rows) with `filters.projectId`, at the upstream cap of 50 rows a page and at most `maxOnboardingStepPages` (40) pages, then regroups the flat newest-first rows into one entry per membership (invited email) with steps in flow order IDENTITY → DATABASE → EMAIL → REGISTRATION. It reports only what the ledger row holds (`step`, `status`, `attemptCount`, `lastError`, `eventType`, `eventModifiedOn`, `updatedOn`) — nothing derived or enriched; `lastError` is upstream error text and is passed through untouched for the webapp to render as plain text. Hitting the page cap sets `truncated: true` and logs a warning rather than failing. The webapp matches memberships to the project's contact rows by lower-cased email because `ProjectContact` carries no membership or `project_contact` id.

## Git internals: `GIT_INTERNALS_ENABLED` (product work items)

Off unless exactly `true` (`loadGitInternalsEnabled` / pure `gitInternalsEnabled` in `main.go`). Off changes nothing: `POST /cases/{id}/github-issues` keeps its engineering-client / entity-service paths (the engineering client, its config and health entry stay), and the routes below are not registered. On:

- `POST /cases/{id}/github-issues` (`CaseHandler.WithGitInternals`) takes precedence over both paths and forwards to the entity service's `POST /cases/{id}/product-work-items` (`CustomerEntityClient.CreateCaseProductWorkItem`). The body is validated as before, then **rebuilt** from the parsed fields (the entity service rejects unknown fields; `repoOverride` is dropped) with `idempotencyKey` from the `Idempotency-Key` header (1-200 printable characters, else 400; forwarded as `bffk-` + hex SHA-256 of (caller user id, key), because the entity service keys a replay by case and key only, so two users sending the same key must not share a result) or, when absent, a **deterministic** `bff-` + hex SHA-256 of (caller user id, case id, canonical rebuilt create body), so a double click or a retry after a 503 ("issue created but not recorded") reuses the first key and the entity service replays or resumes instead of filing a second issue. A user who really wants a second identical issue must change something (title or description) or send a new `Idempotency-Key`. `Idempotency-Key` is in the CORS allow-list. The entity service builds the issue body, footer and labels and writes the work note and the `patch` tag; this backend writes none. The request is scoped (`scopedToIssueType`) and the six body-only fields (`priorityJustification`, `reproducingSteps`, `hotFixReason`, `relatedInternalIssues`, `businessUseCase`, `relatedGitIssues`) are forwarded (`omitempty`, so the derived key of a request without them is unchanged); the entity service's builders are held to this backend's by the shared fixture `entity-service/internal/service/testdata/github_issue_parity.json`. `CreateCaseGithubIssue` runs `validateGitHubIssueChoices` on the scoped request before choosing a path, so all three paths refuse the same choices (a body that does not decode is left to its path). The webapp contract is kept: 201 for its 201 and its 200 replay (the client does not expose the status), `kind`/`workItem` pass through. Errors use `mapUpstreamErrorEnvelope` (`mapUpstreamError` but a 409/422 shows the upstream `message`/`errorCode` only from a proper JSON error envelope, else a fixed message; 400 reasons reach the dialog, 5xx generic; `Retry-After` is not carried).
- `ProductWorkItemHandler` (`internal/handler/product_work_items.go`) proxies, raw `[]byte`: `GET /cases/{id}/product-work-items`, `GET /product-work-items/{id}` (inline-image redaction applied: the conversation holds GitHub comment text), `GET /product-work-items/{id}/content` (`GetProductWorkItemContent`, the issue body and conversation read live from GitHub, same redaction; the entity client captures the upstream `Retry-After` into `apierror.Error.RetryAfter` for every non-2xx answer, and only this handler forwards it, only for an upstream 503, only as a whole number of seconds from 0 to 3600, a larger value sent as 3600; the create-issue path above still does not carry it; the entity service's `errorCode` also passes through on 404 `github_issue_not_found`, 409 `link_not_active` (with its message, via `mapUpstreamErrorEnvelope`) and 503 `github_unavailable`, kept only when a plain lower-case name, 404 and 503 keeping fixed messages; every other status is the generic mapping), `POST /product-work-items/search` at `PermView` with `mapUpstreamErrorGeneric`; `POST /cases/{id}/product-work-items/links` (201 when a link was created, 200 when the case was already linked; upstream status passed through) and `DELETE /cases/{id}/product-work-items/{workItemId}/link` (204) at `PermWrite` with `mapUpstreamErrorEnvelope`. Path ids must be UUIDs and bodies one JSON object, else 400 with no upstream call. The entity service re-checks that the caller is internal.
- `GET /product-work-items/{id}/github-assets?url=` (`ProductWorkItemHandler.GetProductWorkItemGitHubAsset`, `PermDownloadAttachment`, a strict subset of `PermView`) streams a GitHub-hosted asset of the discussion. The `url` must pass `validGitHubAssetURL` (`internal/handler/github_asset_url.go`, the contract allowlist; `/files/` refused) or it is 400 with no upstream call, and is never logged. Over 25 MB is 413 before any byte is written. Only png/jpeg/gif/webp are served inline; anything else is `application/octet-stream` + `attachment`; always `nosniff`, CSP `sandbox`, `Cache-Control: private, max-age=3600`. This is the first **streaming** entity-client call: `CustomerEntityClient.GetProductWorkItemGitHubAsset` uses `streamHTTP` (the OAuth2 client copied with no `Timeout`, which would cut a streamed body), so the caller's context deadline (55 s, inside the 60 s REST write timeout) bounds it; errors are `*apierror.Error` as in `doStatus`.
- Write-back (Phase 3), `PermWrite`, same handler: `POST /product-work-items/{id}/comments`, `/board-status`, `/close` and `/commands/{commandId}/retry` queue a command in the entity service, which delivers it to GitHub later. The optional `Idempotency-Key` is validated and forwarded (`CustomerEntityClient.doStatus`); the upstream 202 (new) or 200 (replay) is passed through; refusals use `mapUpstreamErrorEnvelope`, so the `errorCode` (`not_waiting_on_cs`, `command_pending`, ...) and message reach the dialog. `close` and `retry` accept an empty body as `{}`. A comment on a closed issue is refused with `discussion_closed`.
- The flag-off engineering path builds the same body and labels as the entity service (P0-P3 priority labels, the six body sections, Feature Request, a Patch `Type/Patch` only, onboarding `Affected/Onboarding`), held to it by `TestGitHubIssueBuilders_MatchSharedParityFixture` over the same shared fixture.
- `GET /users/me` reports the flag as `gitInternalsEnabled`, always present (`UsersHandler.WithGitInternals`). The webapp shows its product discussion dashboard page and Type filter option from it, so this flag is the only switch; the webapp's `CSM_GIT_INTERNALS_ENABLED` is a fallback for a backend without the field.

## Commands

```bash
make setup   # wire up git hooks (once after clone)
make test    # vet + race-detector tests
make build   # runs tests then compiles ./cmd/server
```

Tests run automatically on `git push` via the pre-push hook.

## Adding a new endpoint

Follow these steps in order:

1. **Upstream client** (`internal/<module>/`) — add a method on `Client` that calls `c.do()`; use `url.PathEscape()` for every path parameter
2. **Handler interface** — extend the local interface in the relevant handler file (e.g. `entityCaseClient` in `cases.go`); keep it minimal — only methods that handler actually calls
3. **Handler func** — auth check → path/body guards → call client → `mapUpstreamErrorGeneric` on failure (see Handler conventions below for the one PATCH-handler exception) → write response
4. **Route** (`cmd/server/main.go`) — register with `route(...)` using Go 1.22 method-prefixed patterns and the permission the caller needs (see Access control): `route("POST /cases/{id}/comments", handler.PermComment, caseHandler.CreateCaseComment)`
5. **OpenAPI spec** (`openapi.yaml`) — add the path with 200/400/401/403/404/500 responses; `403` is always required because `mapUpstreamError`/`mapUpstreamErrorGeneric` can return it
6. **Tests** — add handler tests; update the mock in `helpers_test.go` to satisfy the extended interface
7. **gosec** — run `gosec -fmt=text ./...` (see README's Security Scanning section) before opening the PR; it must report 0 issues

## Handler conventions

- **Auth**: always check `middleware.UserInfoFromContext(r.Context()) == nil` first → 401
- **Body size**: cap with `http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)` (1 MiB) before reading
- **Path params**: guard against empty string after `r.PathValue("id")`; if the param is a UUID, also validate format using the package-level `uuidRe` compiled regex and return 400 on mismatch — fail fast before calling the upstream
- **Field naming**: case create/patch use bare names without `Key`/`Keys` suffix — `state`, `severity`, `workState`, `type`, `engagementType`, `catalogId`, `catalogItemId`, `variables` (PATCH — the latter four only meaningful transferring into `engagement`/`service_request` respectively), `type`, `severity`, `issueType` (POST); search filters use `states`, `severities`, `types`, `issueTypes`, `engagementTypes`; deployment search uses `deploymentTypes`; case comments use `type` (not `typeKey`); case create accepts `type: "case"`, `"service_request"`, or `"security_report_analysis"` (ServiceNow only for the latter two); case-type transfer via PATCH accepts `type: "case"`, `"engagement"`, `"security_report_analysis"`, or `"service_request"` (ServiceNow only)
- **Deployment ID injection**: two helpers exist in `deployments.go` — `injectDeploymentID` (injects `deploymentIds: [id]` array, used by search) and `injectDeploymentIDField` (injects `deploymentId: id` string, used by create/update). Use the correct one for the endpoint's upstream contract.
- **Inviting a person to an internal project takes the name from SCIM.** `InternalAccountHandler.InviteProjectContact` (`POST /projects/{id}/contacts`) fills `firstName`/`lastName` from `scim.SearchUser` when the body has neither (any key casing, as the entity-service decoder is case-insensitive; a non-text `email`/`firstName`/`lastName` or an `email` given under two spellings is a 400) and the project is internal (`ProjectIsInternal`); other projects are forwarded untouched. No SCIM user, no name on file or a failed lookup is a 400 with the same wording as Add User (`CreateUser`). entity-service keeps an existing user's stored name and creates the user only if missing. Wired by `WithIdentityLookup`; unset, the body is forwarded as sent.
- **Upstream errors**: use `mapUpstreamErrorGeneric(w, err, "<fallback message>")` for every endpoint by default — never write custom status mappings inline. Only the ten PATCH/update handlers (`PatchCase`, `PatchCallRequest`, `PatchMe`, `UpdateProject`, `PatchDeployment`, `PatchDeployedProduct`, `PatchChangeRequest`, `UpdateTimeCard`, `UpdateTask`, `PatchIncident`), plus the customer-health lifecycle/mutation handlers (`OpenRisk`, `CloseRisk`, `MarkHealthy`, `RevertReview`, `CreateActionItem`, `UpdateActionItemStatus`, `UpdateActionItem`, `CreateActionItemComment` — `internal/handler/customer_health.go`/`customer_health_action_items.go`), the internal account writes (`InternalAccountHandler`: `POST /accounts`, `POST /accounts/{id}/projects`, `POST /projects/{id}/contacts`, `internal/handler/internal_accounts.go`: a repeated account name or project key, an address outside the allowed domains), and the custom dashboard writes (`SaveCustomDashboard`, `AddCustomDashboardShare`, `AddCustomDashboardTeamShare` — `internal/handler/custom_dashboards.go`: a duplicate dashboard name, the 50-dashboard limit, an unknown or non-staff user, sharing with yourself), use `mapUpstreamError` instead, which surfaces the upstream 400/409/422 reason (e.g. "Invalid state transition") — appropriate there because the request body just submitted is what's being rejected: entity-service's own lifecycle refusals on these endpoints (e.g. "action items can only be added to open risks", "resolutionComment is required when status is RESOLVED or CANCELLED") are caller-actionable, not internal detail to hide. Every other endpoint (search/create/get/delete) forwards a payload that's only partially validated at this layer, so a 4xx from upstream isn't reliably something the caller could have avoided; `mapUpstreamErrorGeneric` returns the fixed fallback message for those instead of echoing upstream detail. Both log the full reason via the caller's `slog.ErrorContext(ctx, ..., "err", err)` regardless of which is used.
- **Adding a Team Schedule tag is a further documented exception** (`ScheduleHandler.CreateScheduleAbsenceKind`, `mapScheduleRefusalError` in `internal/handler/schedule.go`): a 400 from entity-service keeps its own `message`, as 403 and 409 already do through `mapScheduleWriteError`. Those texts are written for the lead typing the tag ("you run more than one family's rota: say which family the tag is for", a name too close to an existing tag, a leave tag that cannot exclude from the timesheet) and are the only way the New tag form can say why a tag was refused. A 400 for a body that does not decode names only the request's own fields or JSON position (entity-service's `decodeErrMsg`), never a host, path or stack, and the form always sends a well-formed body. The message is read only from the JSON envelope (`upstreamErrorMessageStrict`); 5xx and every other status still go through `mapUpstreamErrorGeneric`. Pinned by `TestCreateScheduleAbsenceKindPassesTheReason`. **Confirming or withdrawing a team's holiday availability** (`ScheduleHandler.ConfirmHolidayAvailability` / `WithdrawHolidayAvailability`) is the same exception through the same `mapScheduleRefusalError`: a 400 there means the day is not a date or the holiday has passed, and the lead needs to see which. Pinned by `TestHolidayAvailability`. **The public holiday editor** (`ListPublicHolidays`, `AddPublicHolidays`, `DeletePublicHoliday`: `GET`/`POST /team-schedule/public-holidays`, `DELETE /team-schedule/public-holidays/{country}/{date}`, `PermView` / `PermWrite` / `PermWrite`) is the same exception again: an add's 400 names the day that is wrong ("holiday 2: ... is not a YYYY-MM-DD date"), a list's 400 the window, and the 403 says only a portal admin or a rota admin may change the holidays, which entity-service decides (the route floor is only `PermWrite`). Pinned by `TestPublicHolidayEditor`. **The SME Git issue alert writes** (`SMEGitIssueAlertsHandler.PutLead`, `DeleteLead`, `PutSettings`, `CreateTeam`, `PatchTeam`, `PutMember`, `DeleteMember`: `PUT`/`DELETE /team-schedule/sme-git-issue-alerts/teams/{teamKey}/leads/{userId}`, `PUT .../settings`, `POST .../teams`, `PATCH .../teams/{teamKey}`, `PUT`/`DELETE .../teams/{teamKey}/members/{userId}`) are the same exception: the 403 says who may change SME teams and leads (entity-service decides), a 400 names the product the team does not have, the value out of range or the bad key or repository, and a 409 says someone else saved the settings first (and who, shown with Reload), that a key or repository is already used by another team, that a lead must be a member first, or that a lead must be removed as a lead before leaving the team. The read (`Get`) stays on `mapUpstreamErrorGeneric`. Pinned by `TestSMEGitIssueAlerts_ShowsTheEntityServicesRefusal` and `TestSMEGitIssueAlerts_StaleSettingsSaveIs409`. Their logs carry the upstream status only (`smeErrAttrs`), never the body: the stale-save 409 names who saved last. Pinned by `TestSMEGitIssueAlerts_LogsTheStatusNotTheBody`.
- **Product catalogue writes are a further documented exception** (`internal/handler/product_catalog.go`, the `write` helper: `POST /products`, `PATCH /products/{id}`, `POST /products/{id}/versions`, `PATCH /product-versions/{id}`, `POST /product-versions/{id}/retire`, and `POST`/`PATCH`/`retire` on `/release-lines`) use `mapUpstreamError`, so a catalogue manager sees why a save was refused ("version 4.6.0 already has a row for Gateway", "the EOL date is before the release date", "releaseLineId: no such release line"). entity-service writes those messages for the caller and never includes database detail (`changeError` maps each constraint to a request field instead of echoing `pgErr.Detail`). The catalogue reads use `mapUpstreamErrorGeneric`.
- **The SaaS rota's writes are a further documented exception** (`internal/handler/rota_generate.go`: `GenerateRotaMonth`, `SetRotaSpecialRotation`, `ImportRota`): a 400, 403 or 404 (and 409 for Generate month) from entity-service keeps its own `message`, read only from the JSON envelope (`upstreamErrorMessageStrict`). Those texts tell the lead what to do next ("regenerate", "that month is over", "endsOn is before startsOn", "needs a lead of one of its teams, or an SRE rota admin", an import entry at fault) and carry no internal detail; the Generate month and Special rotation dialogs have no other way to say why. 5xx and every other status still go through `mapUpstreamErrorGeneric`. Pinned by `TestGenerateRotaMonth_KeepsTheRefusalReason` and `TestSetRotaSpecialRotation_KeepsTheRefusalReason`.
- **Skills handlers are a further documented exception** (`internal/handler/skills.go`, `writeSkillError`): on every `/skills/...` route (the profile, catalogue, categories, requests, directory and capabilities routes; the newer ones go through `skillProxy` / `CustomerEntityClient.SkillCall` with paths built from fixed segments and validated UUIDs) a 400, 403, 404 or 409 from entity-service keeps its own `message` (and `errorCode` when named). Those texts are written by entity-service's skills module for the caller (e.g. "level is not part of this skill's scale", "skill is already on your profile", "duplicate skill name") and are the only way a user can tell why an add or edit was refused; they carry no internal detail. 5xx and every other status still go through `mapUpstreamErrorGeneric`.
- **Alert mute rule writes are a further documented exception** (`internal/handler/alert_mute_rules.go`: create, `PATCH`, `/extend`, `/end`, `DELETE` on `/alert-mute-rules`) use `mapUpstreamError`. Entity-service owns every rule (window at most 72h, `service` and `environment` conditions required, edit/delete only while scheduled, end only while active) and its 400/409 messages are the only way the engineer learns why a save was refused. Search and get use `mapUpstreamErrorGeneric`. `GET /alert-mute-rules/active` is not exposed here; alert-core reads it through csm-integration-service.
- **ABT case alert spaces are a further documented exception** (`internal/handler/abt_alert_rules.go`, through `CaseAlertSettingsHandler.forward`): on list, create, `PATCH`, `DELETE` and `/test` under `/team-schedule/abt-alerts/rules`, a 400/403/404/409/429/503 from entity-service keeps its `message`, read only from the JSON envelope (`upstreamErrorMessageStrict`). A manager needs to see why a space was refused ("the webhook URL must start with https://chat.googleapis.com/…", a team that is not a CRE ABT, the two-minute test wait); entity-service writes those as fixed text, never quoting the webhook URL or a driver error. Every other status goes through `mapUpstreamErrorGeneric`.
- **`GetMe` maps an upstream 404 to 403, not 404 — unless the caller's token already grants a portal role.** A 404 here means the caller's own authenticated identity has no backing user row — not a missing resource the caller asked for by ID — and the webapp's data-fetching hook for this endpoint has no handling for a bare 404, so it spun forever instead of showing anything. Since "you don't have permission" is already a handled UI state, `GetMe` treats this upstream 404 as 403 by default, while still logging the real cause at `ERROR` (without the caller's email, to stay off the PII list above). But a caller can hold a real `AUTH_<ROLE>_ROLES` grant via their token with no entity-service `"user"` row yet to show for it (the same provisioning gap `ensureUserProvisioned` exists for, just not yet hit for this caller) — 403ing them outright would lock out someone the access policy already decided should be in. So when `resp.Roles` (computed from the token before the entity-service call) is non-empty, `GetMe` answers 200 instead, built entirely from the token: `email`/`firstName`/`lastName`/`roles` (SCIM phone lookup still runs, best-effort as usual), with `id`/`timeZone`/`team` left `null` since those only ever come from the entity-service row that doesn't exist. Both `id` and `team` are `json:"id"`/`json:"team"` (no `omitempty`) specifically so this null is visible on the wire rather than silently absent. Follow this same substitution if another identity-bound "fetch my own X" endpoint hits the same failure mode.
- **Response**: return raw `[]byte` with `writeJSON` for simple passthroughs; unmarshal into typed structs only when the response shape needs to change

## OpenAPI spec

**`openapi.yaml` must be updated whenever the API changes** — new endpoints, removed endpoints, changed request/response shapes, new error codes. It is the contract consumed by the frontend and other teams; an out-of-date spec is worse than no spec.

- Error responses use `$ref: '#/components/schemas/ErrorPayload'`
- Every endpoint must declare a `403` response
- Path parameters that expect UUIDs must declare `format: uuid` on the schema
- The `Case` schema includes a computed `nextStates` read-only field populated server-side from `state`
- Binary-download endpoints (e.g. attachment content) must document the `Content-Disposition: attachment` and `X-Content-Type-Options: nosniff` security headers in their description

## Response shape

- For **portal-owned/transformed** responses (typed structs constructed by the portal), all JSON fields must use **camelCase** (e.g. `createdAt`, `projectId`, `issueType`); use `json:"fieldName"` struct tags to enforce this
- **Raw passthrough** responses may retain upstream field naming as-is — do not reshape them unless there is an explicit requirement to do so
- The `nextStates` field is portal-constructed and follows camelCase like all other portal-owned fields

## Security

- **Never commit secrets** — API keys, tokens, passwords, and service URLs with credentials must not appear in source code or config files; use environment variables
- **No sensitive data in logs** — do not log request bodies, JWT payloads, or user PII; log only IDs and error summaries
- **JWT is the only auth mechanism** — all endpoints must validate the caller via `middleware.UserInfoFromContext`; there are no public endpoints
- **Audience** — `Config.Audiences` is `[]string`; a token is accepted if its `aud` claim contains **any** of the configured values (OR logic). Set via `AUTH_AUDIENCE` as a comma-separated string
- **Input validation** — validate and reject unexpected input at the boundary (path params, body size, JSON structure) before forwarding to upstream services
- **Error messages** — never leak upstream error details or stack traces to the caller; use the fixed `ErrMsg*` constants or a short fallback message. This is what `mapUpstreamErrorGeneric` enforces by default; see the Handler conventions section for the narrow PATCH-handler exception that uses `mapUpstreamError` instead
- **Security fixes in PRs** — when a change is made to fix a security issue (gosec findings, input sanitization, etc.), do not mention it in the PR title or description; describe the change in neutral functional terms only
- **Run gosec on every backend change** — `gosec -fmt=text ./...` (install once: `go install github.com/securego/gosec/v2/cmd/gosec@latest`) must report 0 issues before opening a PR touching this backend; fix the root cause of any finding rather than suppressing it, unless a `#nosec` annotation with a justification comment already covers that exact case
- **Run govulncheck on every backend change** — `govulncheck ./...` (install once: `go install golang.org/x/vuln/cmd/govulncheck@latest`) must report no vulnerabilities before opening a PR touching this backend. Most findings here are Go standard-library CVEs tied to the toolchain patch version pinned in `go.mod`'s `go` directive — bump it to the latest `1.26.x` patch (and run `go mod tidy` so the toolchain download matches) rather than working around the symptom. A finding in a third-party module is fixed with `go get <module>@<fixed-version>`

## Testing

- Mocks live in `internal/handler/helpers_test.go` — when you extend a handler interface, add the new field and method to the mock there
- `upstreamErrors(fallback)` is the error table for the ten `mapUpstreamError` PATCH-handler tests (surfaces the upstream 400/409/422 reason); `upstreamErrorsGeneric(fallback)` is its counterpart for every other handler's tests, which call `mapUpstreamErrorGeneric` and always expect `fallback` for those statuses instead
- `withUser()` injects a test user into the request context
- `decodeJSON[T]()` decodes response bodies in assertions
- Use real UUIDs (e.g. `"11111111-1111-1111-1111-111111111111"`) for UUID path param test values — not fake slugs like `"case-1"`
