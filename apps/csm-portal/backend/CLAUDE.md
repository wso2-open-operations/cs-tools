# CSM Portal Backend

Go HTTP server (`net/http`, Go 1.26+) that acts as a backend-for-frontend (BFF) for the CSM portal. It authenticates callers, forwards requests to upstream services, and shapes responses for the frontend.

## How this file is organised

This file holds only what applies to every change in this backend. Feature notes live in topic files under `docs/agent-notes/` and are listed in the index at the end. Load a topic file before you touch the area it covers; do not load them all.

## Layout in brief

- `cmd/server/main.go`: configuration, wiring and every route registration.
- `internal/middleware`: the chain below.
- `internal/handler`: one file per resource. Each handler declares the minimal client interface it needs; `access.go` holds the access guard.
- `internal/<upstream>` (`entity`, `scim`, `updates`, `csmai`, `csmnotification`, `csmintegration`, `risk`, `viewer`, `plg`): one client package per upstream service.
- `internal/dashboard`, `dashboards.example/`: the config-driven dashboards.
- `openapi.yaml`: the published contract. `README.md`: setup, configuration and security scanning.

## Rules for every change

1. Every route is registered through `route(pattern, perm, handler)` with an explicit permission (see "Access control (roles)" below). A route that must require several permissions at once uses `routeAll(pattern, handler, perms...)` instead: the `/announcement-requests` writes and the request list need both `PermWrite` and `PermCreateAnnouncement`. The one exception is `POST /announcement-requests/{id}/approve`, which stays on `route` with `PermWrite` alone, because someone other than the creator may record the decision (see [`docs/agent-notes/access-control-permissions.md`](docs/agent-notes/access-control-permissions.md)).
2. Every handler follows "Handler conventions" below: identity check first, body cap, path parameter guards, and `mapUpstreamErrorGeneric` for upstream errors unless a documented exception applies.
3. Update `openapi.yaml` whenever the API changes (see "OpenAPI spec" below).
4. Portal-built JSON is camelCase; raw passthrough keeps upstream naming.
5. No secrets in source, no request bodies, token payloads or personal data in logs, and no upstream error detail in responses. The exceptions are the handlers named under "Upstream errors" in "Handler conventions" below (the PATCH and update handlers such as `PatchCase`, and the other writes listed there, which use `mapUpstreamError`) and those in [`docs/agent-notes/handler-error-exceptions.md`](docs/agent-notes/handler-error-exceptions.md): they keep an upstream message that was written for the caller (see "Security" below).
6. Before opening a pull request run `make test`, `gosec -fmt=text ./...` and `govulncheck ./...`.
7. When a change makes a note in a topic file wrong, correct that topic file in the same pull request. Add new feature notes to a topic file, not to this file.
8. Never compare the token's `userid` claim (`UserInfo.UserID`, the identity provider's id) with a platform user id or record id such as `assignedEngineer.id`: they are different id spaces and never match. Resolve the caller's platform id through `GET /users/me` (`resolveCurrentUserID`) and compare ids. Compare email addresses (case-insensitively) only where the record carries nothing else, as comment authorship does: `user.email` is not unique, so an email match can name a different user row.

## Middleware chain

`SecurityHeaders → CorrelationID → UserAgent → Auth → Logger → Mux`

- `SecurityHeaders` (`internal/middleware/security_headers.go`): sets `X-Content-Type-Options: nosniff`, `Content-Security-Policy: upgrade-insecure-requests`, and `Strict-Transport-Security: max-age=31536000; includeSubDomains` on every response; outermost so headers are present even on auth failures
- `CorrelationID` (`internal/middleware/correlation.go`): reads `X-CSM-Correlation-ID` from the incoming request or generates a UUID v4; stores the ID in context for the slog handler and for the entity client to forward; echoes the ID in the response header
- `UserAgent` (`internal/middleware/useragent.go`): sanitizes the request's `User-Agent` (`SanitizeUserAgent`: printable ASCII only, anything else becomes `?`; cut at 256 characters with a trailing `...`), stores it in the context for the slog handler (every record carries `userAgent`) and for the entity clients, which send it to entity-service as `X-CSM-User-Agent` so its access log shows the user's browser rather than this backend's HTTP client. It is a client-controlled header, so only the sanitized value is logged or forwarded, and only to entity-service (not csm-ai, the engineering entity or any other upstream). The PLG sub-client has its own context key, so `plgmw.ForwardUserAgent` copies the value across, as `ForwardCorrelationID` does; a new outgoing entity-service request builder must set the header beside `X-CSM-Correlation-ID`
- `Auth` (`internal/middleware/auth.go`): validates the `x-jwt-assertion` JWT and sets `UserInfo` in context. When `TokenValidatorEnabled` is true, the JWKS fetch runs through `x5cStrippingTransport`, which strips the `x5c` field from every key before `MicahParks/jwkset` parses the response — some IdPs (Asgardeo included) publish JWKS certs with a negative serial number, which Go's `crypto/x509` rejects since Go 1.23 and would otherwise make the whole JWK Set fail to load, even though verification only needs `n`/`e`. In Choreo deployments `TokenValidatorEnabled` is false (the gateway validates the JWT upstream), so this path only runs in local dev.
- `Logger` (`internal/middleware/logger.go`): logs every completed request (method, path, status, elapsed) via slog; runs after Auth so both `correlationID` and `userID` are present in every record. A 5xx written after the client cancelled the request is recorded and sent as 499 (`client_abort.go`), and ERROR records logged with that cancelled context drop to WARN. Deadlines (including the server's body read deadline) and cancellations this service causes itself stay 5xx and ERROR. Work detached with `context.WithoutCancel` keeps its ERROR log level, but the response status follows the request, so it can still be recorded as 499

`middleware.ConfigureLogger()` must be called at startup — it wraps the default slog handler so that every `slog.*Context(r.Context(), …)` call anywhere in the codebase automatically includes `correlationID=<id>` (and `userAgent=<value>`) when the context carries one.

## Access control (roles)

`Auth` only proves identity. Authorisation is `handler.AccessGuard` (`internal/handler/access.go`): it checks the caller's `roles` claim — decoded into `middleware.UserInfo.Roles` — against the role names configured per role. It makes **no upstream call**; a check is a set lookup. (Do not switch it to the entity service `GET /users/me` role data: that adds an upstream call (and a cache to offset it) per request for no gain.)

- **Per-role config.** Each role has an `AUTH_<ROLE>_ROLES` env var (comma-separated role names, any one grants the role), read once at startup by `loadAccessConfig` in `cmd/server/main.go`. There is deliberately **no default** (role names are organisation vocabulary and must not be committed, same as `CSM_TEAM_REGISTRY`): an unset/empty variable means nobody holds that role, and startup warns naming each one. Tests use dummy names via `testAccessConfig()` in `access_test.go`, never real ones. Matching is exact and case-sensitive. Adding a role means a new `AccessConfig` field, its env var, and its place in `NewAccessGuard`.
- **The `roles` claim is a string for one role and an array for several** (Asgardeo does this). `middleware.stringList` accepts both; a plain `[]string` would reject a single-role user's whole token with a 401. Any other shape fails the token.
- **Every route goes through `route(pattern, perm, handler)` in `cmd/server/main.go`.** `perm` is a required argument with no default — pick `PermView` for reads/searches/aggregates, `PermViewOperations` for reads under the Operations area (incidents, change requests, problems, incident tasks, outages, alerts), `PermTimeCardsAndUpdates` for every time-card route (CS engineer, admin and time-card approver — viewing/managing, not approving, see `PermApproveTimeCard` in [`docs/agent-notes/access-control-permissions.md`](docs/agent-notes/access-control-permissions.md)) except the totals, `POST /time-cards/aggregate`, which is `PermViewTimeCardTotals` (CS engineer and admin only, see "Time card totals" in [`docs/agent-notes/users-teams-roles-and-time-cards.md`](docs/agent-notes/users-teams-roles-and-time-cards.md)), `PermViewUpdates` for the two read-only update-level lookups (those same roles plus Viewer; separate so Viewer does not gain time cards), `PermWrite` for other state changes, `PermAdmin` for the handful of actions reserved for admin alone (`POST /users`, creating a new platform user, and `POST /teams/{id}/lead`, reassigning a team's lead), `PermViewSecurityCenter` for Security Center (both `/products/vulnerabilities/*` routes; see "Security Center access" in [`docs/agent-notes/access-control-permissions.md`](docs/agent-notes/access-control-permissions.md) for how `/cases/*` is handled), `PermViewCustomerHealth` for the Customer Health dashboard (`/customer-health/*` plus the `GET /products` and `GET /abt-teams` lists its filters read; Viewer, `cs_engineer` and `admin` — see its own note in [`docs/agent-notes/access-control-permissions.md`](docs/agent-notes/access-control-permissions.md)), or one of the narrower ones (`PermEscalate`, `PermDownloadAttachment`). `PermApproveTimeCard` is not a route-level permission at all — see its own note in [`docs/agent-notes/access-control-permissions.md`](docs/agent-notes/access-control-permissions.md). Creating a case, incident or change-request comment is `PermWrite` (or `PermCreateWorkNote` for a work note — see [`docs/agent-notes/access-control-permissions.md`](docs/agent-notes/access-control-permissions.md)); editing or deleting one by id (`PATCH`/`DELETE /comments/{id}`) is `PermUpdateDeleteComment` — see its own note in [`docs/agent-notes/access-control-permissions.md`](docs/agent-notes/access-control-permissions.md). `PermAuthenticated` (no role needed) is only for the caller's own `/users/me`. `/health` is the only route registered directly on the mux.
- **The policy is `NewAccessGuard`.** `admin` satisfies every permission, including `PermAdmin`; `cs_engineer` satisfies every other route permission (view, download, write, including comments, security center, time cards and updates) but **not** `PermAdmin`, `PermEscalate`, or `PermApproveTimeCard` — escalating a case and approving a time card are each a dedicated responsibility, held only by their own role (`escalator` / `timecard-approver`) plus admin, the same way `PermAdmin` is admin-only; `escalator`/`attachment-downloader` grant only their one ability plus view (so a view-only role cannot read Operations — `PermViewOperations` is CS engineer and admin only, matching the frontend's `canUseOperations`); `timecard-approver` grants view plus `PermTimeCardsAndUpdates` plus `PermApproveTimeCard`; `usage-metrics-viewer` also grants `PermUsageMetricsViewer` (the Usage Metrics domain, `/usage-metrics/*` — see that permission's own doc comment in `access.go` for why it's gated directly rather than layered on `PermViewerAccess` like its Viewer-only ex-"Support Portal Lite" siblings (User Scan, the Time report), and why plain `viewer` deliberately does NOT hold it); `dashboard-designer` grants only view here (no backend route for that feature); the frontend gates it. Every role implies view, **except** `PermViewSecurityCenter` — a plain viewer/escalator/attachment_downloader/usage_metrics_viewer/timecard_approver/dashboard_designer holds `PermView` but not this.

## Running locally

```bash
# from apps/csm-portal/backend
go run ./cmd/server/main.go
```

The server auto-loads `.env` from the working directory at startup (silently ignored if absent). No need to `source .env` manually.

`cp .env.example .env` is enough to start: `DASHBOARDS_DIR` points at the committed `dashboards.example/` (a missing directory is fatal). For a real dashboard set, `cp -r dashboards.example dashboards` and repoint it — `./dashboards` is gitignored.

`CSM_TEAM_REGISTRY` (team vocabulary: `teamKey|Display Name|FAMILY|groupId` rows, comma separated) and `CSM_USER_ROLES` (assignable-role allow-list) are read **here**, not in `entity-service` — they moved. Both are resolved once at startup into `internal/directory`, so `POST /roles/search` makes no upstream call. `POST /teams/search` lists the entity service's `team` table (`ReferenceHandler.WithEntityClient`) and swaps each team whose name matches a registry row for that row's entry (registry key as `id`, family, group ids) — consumers resolve a team id by key, so a matched team must keep it; an unmatched team is listed by its `team` id and name, plus, when its `type` is `cre-abt`/`sre-abt`, that family and its row id as `creGroupId`/`sreGroupId` (an account-based team's row id is the group id its accounts' `cre_team_id`/`sre_team_id` hold), so a team missing from or renamed against the registry still appears in the Cases CRE/SRE Team dropdowns. That derived name is capitalised when stored all lower case (as the registry spells them), and an account-based type that entity-service reports with `hasAccounts: false` (a rota-only team no account names) is left out; an entity-service that sends no `hasAccounts` is not filtered. A request with a `family` filter, or a handler with no entity client, is answered from the registry alone, because family lives only there. A malformed row, an unknown family, or a duplicate team key/display name is fatal at startup, naming the row. Both are flat single-line strings on purpose: the deployment platform's configuration UI is one-dimensional and stringifies nested collections, so a structured registry cannot be deployed at all. Do not introduce nested-collection configuration.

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
- **Upstream errors**: use `mapUpstreamErrorGeneric(w, err, "<fallback message>")` for every endpoint by default — never write custom status mappings inline. Only the ten PATCH/update handlers (`PatchCase`, `PatchCallRequest`, `PatchMe`, `UpdateProject`, `PatchDeployment`, `PatchDeployedProduct`, `PatchChangeRequest`, `UpdateTimeCard`, `UpdateTask`, `PatchIncident`), plus the customer-health lifecycle/mutation handlers (`OpenRisk`, `CloseRisk`, `MarkHealthy`, `RevertReview`, `CreateActionItem`, `UpdateActionItemStatus`, `UpdateActionItem`, `CreateActionItemComment` — `internal/handler/customer_health.go`/`customer_health_action_items.go`), the internal account writes (`InternalAccountHandler`: `POST /accounts`, `POST /accounts/{id}/projects`, `POST /projects/{id}/contacts`, `internal/handler/internal_accounts.go`: a repeated account name or project key, an address outside the allowed domains), and the custom dashboard writes (`SaveCustomDashboard`, `AddCustomDashboardShare`, `AddCustomDashboardTeamShare` — `internal/handler/custom_dashboards.go`: a duplicate dashboard name, the 50-dashboard limit, an unknown or non-staff user, sharing with yourself), use `mapUpstreamError` instead, which surfaces the upstream 400/409/422 reason (e.g. "Invalid state transition") — appropriate there because the request body just submitted is what's being rejected: entity-service's own lifecycle refusals on these endpoints (e.g. "action items can only be added to open risks", "resolutionComment is required when status is RESOLVED or CANCELLED") are caller-actionable, not internal detail to hide. Every other endpoint (search/create/get/delete) forwards a payload that's only partially validated at this layer, so a 4xx from upstream isn't reliably something the caller could have avoided; `mapUpstreamErrorGeneric` returns the fixed fallback message for those instead of echoing upstream detail. Both log the full reason via the caller's `slog.ErrorContext(ctx, ..., "err", err)` regardless of which is used.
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

## Topic index

- [`docs/agent-notes/access-control-permissions.md`](docs/agent-notes/access-control-permissions.md): read when adding or changing a `Perm*` permission, an in-handler permission check, a route that needs more than one permission (`routeAll`, as the announcement request routes do with `PermCreateAnnouncement`), a PLG route or PLG configuration (route permissions, the PLG identity check, Cloud region rules), how `GET /users/me` or `GET /users/{id}` report roles, the `product_team` role, Security Center access, project closure state, case reopening, or de-escalation.
- [`docs/agent-notes/users-teams-roles-and-time-cards.md`](docs/agent-notes/users-teams-roles-and-time-cards.md): read when changing `/users/*` routes (phone, create, update, roles, internal flag, activation, on-demand provisioning), `/teams/*`, internal accounts, the account AI tool setting, or the time card approver and totals routes.
- [`docs/agent-notes/cases-comments-attachments-change-requests.md`](docs/agent-notes/cases-comments-attachments-change-requests.md): read when changing stored attachments, inline image redaction, comment passthrough, change request tags, change request create and patch validation, or the approval stage assignment group route.
- [`docs/agent-notes/reports-audit-health-and-config.md`](docs/agent-notes/reports-audit-health-and-config.md): read when changing the audit log routes, the MTTR report, subscription downloads, the health endpoints, record link base URL configuration, or the `CSM_MIGRATION_*` feature flags.
- [`docs/agent-notes/handler-error-exceptions.md`](docs/agent-notes/handler-error-exceptions.md): read when a handler needs to keep an upstream error message, or you touch the error mapping of the Team Schedule tag, holiday availability, the public holiday editor, the SME Git issue alert writes, the product catalogue, the rota, skills or `GetMe`, or the internal project contact invite.
- [`docs/agent-notes/upstream-modules-and-risk.md`](docs/agent-notes/upstream-modules-and-risk.md): read when adding or changing an upstream client package under `internal/` (entity, scim, updates, csmai and others), shared OAuth2 credentials, request timeouts, or `internal/risk`.
- [`docs/agent-notes/viewer-access-and-customer-health.md`](docs/agent-notes/viewer-access-and-customer-health.md): read when changing a viewer-access route, its optional upstreams, or the Customer Health summary, detail, filters and risk flags.
- [`docs/agent-notes/custom-dashboards.md`](docs/agent-notes/custom-dashboards.md): read when changing `/dashboards/generate`, `/dashboards/custom/*` or `/dashboards/shared/*`.
