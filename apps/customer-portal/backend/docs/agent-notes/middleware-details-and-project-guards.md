# Middleware details: timeouts, CORS, user agent, suspended and restricted project guards, internal users

Read when changing REST timeouts, CORS, user agent forwarding, the suspended or restricted project guards, or how internal users are treated.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Timeouts, CORS, user agent and project guards (continues the "Middleware chain" section kept in `CLAUDE.md`)

**REST timeouts are configurable** (`cmd/server/timeouts.go`): `REST_READ_TIMEOUT` (60s),
`REST_WRITE_TIMEOUT` (60s) and `ENTITY_SERVICE_TIMEOUT` (60s), as Go duration strings. Each must parse
and be > 0, otherwise the server exits at startup; no ordering between them is enforced. Advice only:
keep the entity timeout shorter than the write timeout so the handler can return a clean error. The
defaults leave room for a create-case body whose description embeds images (`maxCaseBodyBytes`, 15 MiB).

**`CORS` must be outermost, wrapping everything including `Auth`.** A CORS preflight is a bare
`OPTIONS` request with no JWT at all; if `Auth` ran before `CORS`, it would reject every preflight
with 401 before the browser ever received a CORS header — which the browser then reports as
"blocked by CORS policy", masking the real cause. `main.go` currently calls `middleware.CORS(nil)`
(allow any origin, no env var) — `middleware.CORS` accepts an allow-list parameter if this ever
needs to be restricted, but nothing in this backend currently sets one.

**`UserAgent` records the browser's User-Agent like the correlation id.** `internal/middleware/useragent.go` sanitizes
`User-Agent` (`SanitizeUserAgent`: printable ASCII only, anything else becomes `?`; cut at 256 characters with a trailing
`...`), stores it in the context, adds it to every slog record as `userAgent` (`ctxHandler`), and `entity.WithUserAgent` makes
the entity client send it to entity-service as `X-CSM-User-Agent`, whose access log then shows the user's browser instead of
this backend's HTTP client. It is a header any client can set to anything, so only the sanitized value is ever logged or
forwarded; the slog text handler quotes it, so quotes and `key=value` text stay inside the field. It goes to entity-service
only, never to SCIM, the updates service or the chat agent. A new outgoing entity-service request builder must set it beside
`X-CSM-Correlation-ID` (`userAgentFromContext`, `userAgentHeader`).

**A suspended project is closed to the API, and a restricted project is closed to writes.** `entity.Client` sends `x-exclude-suspended-projects: true` on every
entity-service request, and entity-service then leaves suspended projects out of the caller's scope (its CLAUDE.md, "Suspended projects"), so every
project-scoped read or write (cases, deployments, conversations, instances, contacts, stats, attachments, the global search, anything that gates on
`GetProject`) answers 404. Only the reads the suspended-project page itself makes are wrapped in `middleware.AllowSuspendedProjects` in `main.go`:
`GET /users/me`, `POST /projects/search`, `GET /projects/{id}` and its `/filters` and `/features`; `CreateCase` also asks with
`entity.WithSuspendedProjectsVisible` so it can still answer 403 "Cannot create cases for a suspended project". A new route is closed by default;
wrap it only if the suspended-project page needs it. entity-service answers 404 for what it hides (a project out of scope looks like one that does
not exist), so `middleware.SuspendedStatusGuard` (inside `NormalizeSysIDs`, in front of the mux) turns that into 403 "This project is suspended."
for the caller's own suspended projects: any path under `/projects/{id}` except the three page reads, and a 404 from a route addressed by a case,
conversation, change request or deployment id whose resource belongs to a suspended project (looked up with `WithSuspendedProjectsVisible`). It only
changes the status of what entity-service already refused, costs nothing for a caller with no suspended project, and leaves a failed lookup as the
404. Its per-process 30 s cache (`SuspendedProjectIndex.IDs`) is only a hint that the caller may have a suspended project: a 403 is sent only after a
live lookup (`Fresh`) confirms the project is suspended now, because the cache is per pod with no cross-pod invalidation and a stale entry must never
block a reopened project. A route addressed by another id (a deployed product, a registry token, an attachment) still answers 404.

A **restricted** project (the end-date track has lapsed) can be read but not changed. Entity-service leaves it out of the scope of any write (see its
CLAUDE.md), and the status guard answers 403 "This project is restricted." for a write under `/projects/{id}`, or a refused write to a case, conversation,
change request or deployment of a restricted project, after the same live confirmation (`isWriteRequest` mirrors entity-service's `isReadRequest`: a GET, and
a POST to a `/search`-style route, are reads; everything else is a write). **A write under `/projects/{id}` is checked live, never from the hint**, and it fails closed: if the
project read fails (transport error, 5xx, timeout) the write is refused with 503 and the handler does not run, because the handler's own project read is a GET,
which a restricted project still allows; only a 400, 401, 403 or 404 (the caller cannot see the project) is left to the handler. It costs
one project read and no list lookup, and it must not depend on this pod's cache, because some writes go to a service entity-service does not guard (the
deployment license call, registry tokens), so a project restricted a moment ago must not slip through while the hint is still empty. A token addressed by its
own id (`DELETE /registry-tokens/{id}`, `POST /registry-tokens/{id}/regenerate`) is refused in `authorizeTokenAction` once the token's project is known (live,
staff exempt), for the same reason. `CreateCase` and every chat WebSocket message (a chat turn writes) refuse a
restricted project too. The routes with no project in them treat it like a suspended one: refused only when every project of the caller is suspended or
restricted. A restricted project can still be opened and read in the web UI, which already hides its action buttons (`isProjectRestricted`). Both guards share one
`SuspendedProjectIndex`. Every 403 they send is logged at WARN as "request blocked: project is suspended" with the user id, method and path, so the reason is in the
log and not only the status. The status guard and the WebSocket add the project id; the member guard, whose routes are not tied to one project, logs
the number of suspended projects and the caller's total instead. Its decision uses those two exact totals, never the capped list the status guard reads. The routes with no project in them (`/updates/*`, `/products/vulnerabilities/*`, `POST /cases/classify`,
`POST /conversations/recommendations/search`, `POST /deployment-usages`) cannot be tied to one project (the request does not say which project it is
for), so `middleware.SuspendedMemberGuard` refuses them (403) only for a caller whose EVERY project is suspended or restricted: a caller with at least one
project that is neither keeps them. It reads one live listing of the caller's own memberships (each project carries its own state, so none is counted twice) on every request, and a
caller with more projects than one listing holds is judged on the exact totals instead; it fails closed with 503. WSO2 staff are exempt from both guards (`StaffChecker`, `CachedRoleResolver.IsStaff`, the
complement of `IsInternalNonStaff` among internal users), as entity-service leaves them unrestricted. The chat WebSocket checks the project at connect
(403) and again on every message after a ping (a chat turn or a side channel), so a project suspended while a socket is open refuses the next
message before the AI agent is called (`projectOpen`, fail closed). The guards lower-case the path, since the handlers accept an uppercase UUID.

## Internal users: customer on their contact projects, staff elsewhere

An INTERNAL-type user (entity-service's `user_type`) is scoped here by who they are and by the project, with no
tab, header or flag:

- **In `AUTH_INTERNAL_WRITE_GROUPS`** (the JWT `groups` claim of the token they signed in with, CS engineers and
  admins; comma-separated, optional, see README.md): staff. They see every project and keep today's staff
  privileges, except on a project they are a registered contact of, where entity-service treats them as the
  customer (customer state table, no resolution fields). Staff who are not a contact cannot close a case here;
  they close it from the CSM portal.
- **Not in those groups**: `middleware.ScopeInternalNonStaff` (right after `Auth`) marks the request so the
  entity client sends `x-scope-to-memberships: true` on every call. Entity-service then scopes them to the
  projects they are a registered contact of and treats them as a customer there, so every customer feature
  works for them and nothing else is visible. It honours the header only from this backend's client id and it only ever
  narrows. `GetMe` itself is never scoped (`entity.Client.GetMe` strips the marker). If the groups cannot be
  resolved the request is marked anyway, so a failure only narrows.
- Unset `AUTH_INTERNAL_WRITE_GROUPS` marks nobody, so every internal user is staff.
- A customer or partner is untouched by all of this.

There is no write gate in the route middleware: a write is allowed or refused by `permissionMatrix` and then by
entity-service, which knows the project. `PATCH /change-requests/{id}` takes the customer path for a request
carrying the marker (`entity.ScopedToMemberships`), whatever the role grants.

**Told to the webapps: `contactProjectIds`.** `GET /users/me` adds it for an internal user: the projects they
are a registered contact of, from a member-scoped `POST /projects/search` (not cached; a failed lookup is logged
and the field left empty). It is always present for an internal user, as `[]` when they have none (`*[]string`, because `omitempty` drops an empty slice), and never sent to a customer, so the webapp can tell the two apart. The webapps give them the customer's features on those projects only.
`isReadOnly` is true only for an **account owner** outside the staff groups: an internal user named in any of the
five owner columns of `account` (customer success manager, technical owner, secondary technical owner, account manager,
renewal account manager), which entity-service reports as `ownsAccounts` on `GET /users/me` (cached with the roles). Our `GET /users/me` also returns
`ownedProjects` (project ids per owner role, straight from entity-service's response) for that user and nobody else.
`ScopeInternalNonStaff` then sends `x-view-all-read-only: true` instead of `x-scope-to-memberships`, and entity-service
(which re-checks ownership in the data) gives them the projects of the accounts they own, plus their contact projects, for reads (never another account's project); a write is resolved as a customer of their contact projects (allowed there, refused
elsewhere), except the registry and product-consumption writes below, which are refused for them everywhere; their own `PATCH /users/me` still works (the backend drops the header for it). The
memberships header wins when both are sent, so "My projects" still narrows. `canViewAllProjects` is true for staff (in
the write groups) and for an account owner: the webapp then offers "My projects" / "All projects" ("Owned projects" for an owner). "My projects" sends `filters.scope: "mine"` on
`POST /projects/search` and `POST /search` (projects and cases); `handler.scopedByFilter` turns that into the
same `x-scope-to-memberships` marker, so it can only narrow, whoever sends it. Any other value is a 400.

`user_type` plumbing: `entity.GetUserMeResponse.UserType` (`internal/entity/types.go`,
`entity.UserTypeInternal = "internal"`).

**Known gap, not covered by this change**: a handful of write-shaped routes are registered as bare
`mux.HandleFunc` with no `RequirePermission`/`RequirePermissionOneOf`/`RequireRoles` wrapper at all
today — `POST`/`PATCH /projects/{id}/conversations*`, `PATCH /conversations/{id}`,
`POST /projects/{projectId}/deployments/{deploymentId}/license`, and
`POST /deployment-usages`. The gate above only ever fires through those three guard functions, so an
`INTERNAL` caller with no configured write group can still reach these specific routes. This predates
the gate (those routes were already open to any authenticated caller of any role) and wasn't widened
or narrowed by this change — closing it means first deciding what module/action (or a new one) each
belongs under in `permissionMatrix`, which is a separate decision.
