# Customer Portal Backend (v2)

Go HTTP server (`net/http`, Go 1.26+) that acts as a backend-for-frontend (BFF) for the customer
portal. It authenticates callers, forwards requests to `cs-tools/entity-service`, and shapes
responses for the frontend. It is modeled on `apps/csm-portal/backend`'s conventions — read that
backend's own CLAUDE.md too if something here is underspecified.

**Status: in progress.** 107 routes are wired up so far, across seven upstream services:
entity-service, the WSO2 Updates service, SCIM, the AI chat agent, the product-consumption
service, the registry (robot-account) service, and the project-contact onboarding service (see
[`docs/agent-notes/upstream-services.md`](docs/agent-notes/upstream-services.md) for each of the last four, none of which is entity-service-backed at
all). Route list: `GET /health`, `GET`/`PATCH /users/me`, `POST /accounts/search`,
`GET /accounts/{id}`, `POST /projects/search`, `GET /projects/{id}`,
`POST /projects/{id}/cases/search`,
`GET /cases/{id}`, `POST /cases`, `PATCH /cases/{id}`, `POST /cases/{id}/comments`,
`POST /cases/{id}/activities/search`,
`POST /projects/{id}/deployments/search`, `POST /projects/{id}/deployments`,
`PATCH /projects/{projectId}/deployments/{id}`,
`POST /deployments/{deploymentId}/products/search`, `POST /deployments/{deploymentId}/products`,
`PATCH /deployments/{deploymentId}/products/{id}`, `GET /products`,
`POST /products/search`,
`POST /products/{id}/versions/search`, `POST /products/vulnerabilities/search`,
`GET /products/vulnerabilities/{id}`,
`POST /deployments/products/{deployedProductId}/catalogs/search`,
`GET /catalogs/{catalogId}/items/{itemId}`, `POST /projects/{id}/time-cards/search`,
`POST /comments`, `POST /comments/search`, `POST /change-requests`,
`POST /projects/{id}/change-requests/search`, `GET /change-requests/{id}`, `PATCH /change-requests/{id}`,
`GET /change-requests/{id}/approvals`, `POST /change-requests/{id}/approvals/decision`,
`POST /cases/{caseId}/call-requests`, `POST /cases/{caseId}/call-requests/search`,
`PATCH /cases/{caseId}/call-requests/{id}`,
`POST /cases/classify`, `POST /conversations/recommendations/search`,
`POST /projects/{id}/conversations/search`, `POST /projects/{id}/conversations`,
`GET /conversations/{id}`, `PATCH /conversations/{id}`, `GET /conversations/{id}/messages`,
`POST /projects/{projectId}/conversations/{conversationId}/messages`,
`GET /projects/{id}/conversations/{conversationId}/summary`, `GET /ws`,
`POST /projects/{projectId}/deployments/{deploymentId}/license`, `POST /deployment-usages`,
`GET /projects/{id}/filters`, `GET /projects/{id}/features`, `GET /projects/{id}/stats`,
`GET /projects/{id}/stats/cases`, `GET /projects/{id}/stats/conversations`,
`GET /projects/{id}/stats/support`, `GET /projects/{id}/stats/time-cards`,
`GET /projects/{id}/stats/change-requests`, `GET /projects/{id}/stats/usage`,
`POST /projects/{id}/cases/time-cards/search`,
`GET /metadata`, `POST /search`, `GET /products/vulnerabilities/meta`,
`GET /cases/{id}/feedback`, `POST /cases/{id}/feedback`, `GET /cases/{id}/attachments`,
`GET /deployments/{deploymentId}/attachments`, and the Azure attachment routes listed under
"Stored attachments" in [`docs/agent-notes/attachments-and-cutover-flags.md`](docs/agent-notes/attachments-and-cutover-flags.md),
`POST /deployments/{deploymentId}/products/{productId}/metrics/search`,
`POST /deployments/{deploymentId}/products/{productId}/metrics/usage-counts/search`,
`POST /cases/{caseId}/escalations`, `POST /cases/{caseId}/escalations/search`, the 15-route
instances fan-out (see "Instances — fan-out, not passed through" in [`docs/agent-notes/response-shaping-details.md`](docs/agent-notes/response-shaping-details.md)),
`POST /projects/{id}/registry-tokens`, `POST /projects/{id}/registry-tokens/search`,
`DELETE /registry-tokens/{id}`, `POST /registry-tokens/{id}/regenerate`,
`GET /projects/{id}/integration-users`, `GET /projects/{id}/contacts`,
`POST /projects/{id}/contacts`, `DELETE /projects/{id}/contacts/{email}`,
`PATCH /projects/{id}/contacts/{email}`, `POST /projects/{id}/contacts/validate`,
`GET /updates/product-update-levels`, `POST /updates/levels/search`.

The existing backend exposes a handful more routes still not ported here: escalations/incidents/
problems/task SLAs/tasks are already partly covered above where they exist on `cs-tools/entity-service`;
what remains unported is mostly generic user search, project update, groups/service-offerings/
configuration-items, and anything genuinely lacking a `cs-tools/entity-service` equivalent (see
"Which entity-service" below on how to tell before porting one). Follow the recipe below to add the
next one.

## How this file is organised

This file holds only what applies to every change in this backend. Feature notes live in topic files under `docs/agent-notes/` and are listed in the index at the end. Load a topic file before you touch the area it covers; do not load them all. `README.md` covers setup, configuration and the route reference.

## Rules for every change

1. Never return an entity-service response struct to the frontend. Map it through `internal/dto` (see "Response shaping" below).
2. Read JSON request bodies with `readJSONBody`, so ids are normalized. Do not decode a JSON `r.Body` directly. Raw binary bodies are the exception: `POST /deployment-usages` reads its ZIP with `readBinaryBody`, and attachment chunk uploads stream the capped `r.Body` straight to the store (`stored_attachments_blob.go`).
3. Every endpoint except health goes through `middleware.Auth`; `GET /ws` is the single documented exception.
4. Follow "Adding a new endpoint" and "Handler conventions" below for every new or changed route.
5. No secrets in source, and no request bodies, token payloads or personal data in logs (see "Security" below).
6. Before opening a pull request run `make test` and `gosec -fmt=text ./...`.
7. When a change makes a note in a topic file wrong, correct that topic file in the same pull request. Add new feature notes to a topic file, not to this file.

## Which entity-service

This backend targets **`cs-tools/entity-service`** (this repo, `../../../entity-service`), *not*
the earlier entity service that the original Ballerina implementation of this backend
calls. The two are different services with overlapping but not identical APIs — before porting an
endpoint, verify it actually exists on `cs-tools/entity-service` (check
`entity-service/internal/server/routes*.go` and `entity-service/openapi.yaml`), and note that many
of its routes are only registered under particular settings (see
`entity-service/internal/config/config.go`) — a deployment without them will 404. If the existing
backend has an endpoint with no `cs-tools/entity-service`
equivalent at all (e.g. `GET /metadata` — entity-service has no metadata endpoint), do not invent
one; add a code comment at the call site noting the gap and flag it instead of fabricating a
response.

**Existing on `cs-tools/entity-service` is necessary but not sufficient — also confirm the
existing backend actually exposes it as a customer-portal feature.** `cs-tools/entity-service`
implements plenty of routes this backend should *not* port: some are genuinely customer-facing but
belong to a different portal (e.g. `POST /cases/{id}/github-issues` — filing an engineering bug
against an internal repo is a support-agent action with zero precedent anywhere in the existing
customer-portal backend), and some read like customer features but the existing backend actually
serves the equivalent from an entirely different, non-`cs-tools` microservice (e.g.
`POST /accounts/{id}/contacts/search` / `POST /projects/{id}/contacts/search` look like read
analogues of the existing backend's project-contact endpoints, but those are actually backed by
the separate `user_management` module/microservice, not entity-service at all — porting the
`cs-tools/entity-service` version would expose a different, unrelated dataset under a
similar-looking URL). Before implementing anything new, grep
`apps/customer-portal/backend/modules/entity/entity.bal` (or the relevant sibling module) for the
function that would call it, and check what it actually resolves to — a route only earns
a place in this backend once both checks pass.

## Middleware chain

`CORS → SecurityHeaders → CorrelationID → UserAgent → Auth → Logger → NormalizeSysIDs → Mux`

`NormalizeSysIDs` (`internal/middleware/normalize_ids.go`) sits directly in front of both muxes
(REST and WebSocket). Ids used to reach this API without hyphens, so a client holding one from before
the switch (cached bundle, persisted query state, bookmarked URL) would otherwise hit the strict
`uuidRe` checks — or entity-service's own `validateUUIDs` — and get a 400 on page load. The backend
converts every bare 32-hex sysid to a dashed lowercase UUID before entity-service sees it:

- **Path segments and query values** — rewritten by `NormalizeSysIDs` before routing, so every
  `r.PathValue(...)` and `r.URL.Query()` read is already canonical. Handlers need no per-route
  conversion, and `uuidRe` is correct for path params.
- **JSON body ids** — rewritten inside `readJSONBody` (`internal/handler/normalize_body_ids.go`),
  at any depth, but **only under the keys in `sysidBodyKeys`** — the id fields entity-service
  validates as UUIDs. A 32-hex value under any other key (an `applicationId` issued by the
  product-consumption service, free text) is deliberately left as sent, and a body with nothing to
  rewrite is returned byte-for-byte. When a new request field carries an entity-validated id, add
  its (lowercased) key to `sysidBodyKeys`. Every JSON handler must read its body via
  `readJSONBody`; decoding `r.Body` directly bypasses this.
- **WebSocket frames** never pass through either, so `conversationId` is normalised with
  `dashIfSysID` where the frame is parsed.

Do not add a path route that carries an id issued by another service without excluding it from
`NormalizeSysIDs`, since it must go back in whatever form it was issued.

A 5xx written after the client cancelled the request is recorded and sent as 499 (`client_abort.go`), and ERROR records logged with that cancelled context drop to WARN. Deadlines (including the server's body read deadline) and cancellations this service causes itself stay 5xx and ERROR. Work detached with `context.WithoutCancel` keeps its ERROR log level, but the response status follows the request, so it can still be recorded as 499.

Apart from `CORS`, identical to `apps/csm-portal/backend`'s chain — see that backend's CLAUDE.md for
the rationale of each layer. `middleware.ConfigureLogger()` must be called at startup.

**This chain covers the REST listener (`PORT`, 8080) only.** The WebSocket listener (`WS_PORT`,
8081) runs a shorter chain — `SecurityHeaders → CorrelationID → UserAgent → Logger → NormalizeSysIDs → Mux` — with **no `Auth`
and no `CORS`**: `Auth` is impossible there (a browser cannot send `x-jwt-assertion` on a WebSocket
handshake, so `WebSocketHandler` authenticates the token itself), and `CORS` is irrelevant since a
WebSocket handshake is not subject to preflight. See "The AI chat agent" in [`docs/agent-notes/upstream-services.md`](docs/agent-notes/upstream-services.md).

## Response shaping — the "wrapper" pattern

**Never return an entity-service response struct directly to the frontend.** This is the one
deliberate difference from `apps/csm-portal/backend` (which does raw `[]byte` passthrough for most
entity responses) — every entity-service response is reshaped into a portal-owned DTO before it
reaches the frontend.

Concretely:

- `internal/entity` decodes entity-service's raw JSON into typed Go structs that mirror its wire
  format 1:1 (see `internal/entity/types.go`) — these types are internal to that package.
- `internal/dto` defines the portal's own response structs and one `Map*` function per entity type
  that translates entity → portal, dropping fields the customer portal has no business showing:
  - Salesforce/internal IDs (e.g. `ProjectDetailsView.SfID`)
  - CSM/WSO2-internal-only fields that entity-service itself documents as such (e.g.
    `CaseView`'s `BestCaseFixEta`/`MostLikelyFixEta`/`WorstCaseFixEta` — see the comments in
    `entity-service/internal/domain/case.go` on `CaseView`)
  - WSO2-internal team routing (e.g. `AccountRef.CreTeam`/`SreTeam`)
  - Internal opaque identifiers not meaningful to a customer (e.g. `SearchCaseView.InternalID`,
    though `CaseDetails.internalId` on the single-case read path IS exposed — the frontend's own
    `CaseDetails` type reads it directly, unlike the search-list item)

  Not everything that looks internal-only actually is — `ProjectAccountRef.AgentEnabled`/
  `KbReferencesEnabled` and `CaseView.WatchList` both looked like CSM/engineer-only fields from
  their entity-service-side doc comments, but the frontend reads both directly
  (`ProjectAccount.hasAgent`/`hasKbReferences`, `CaseDetails.watchList` — a customer's own
  self-service watch-list, not an internal annotation) — see `internal/dto/project.go`'s
  `ProjectAccount` and `internal/dto/case.go`'s `CaseDetails` for the corrected mapping. Verify
  against the live frontend TypeScript, not just an entity-service doc comment, before excluding a
  field as "obviously internal."
- `internal/handler` calls the entity client, passes the result through the matching `dto.Map*`
  function, and writes the DTO with `writeJSONValue`.

When you add a new endpoint, add the equivalent trimming — read the field carefully before
including it; when in doubt whether a field is customer-appropriate, leave it out and note why in
a comment on the DTO struct (see `internal/dto/case.go` for examples).

## Adding a new endpoint

1. **Confirm the route exists on `cs-tools/entity-service`** — check `internal/server/routes*.go` and note whether
   it's Postgres-only, ServiceNow-only, or both (see "Which entity-service" above). If it doesn't
   exist, stop and add a comment instead of faking it.
2. **Entity types** (`internal/entity/types.go`) — add the request/response structs, copied field-
   for-field (name, type, `json` tag) from the struct's file under `entity-service/internal/domain/`
   (one file per aggregate). Don't guess — read the actual struct.
3. **Entity client method** (`internal/entity/<feature>.go`) — add a method on `Client` using
   `c.getJSON`/`c.postJSON`; `url.PathEscape()` every path parameter.
4. **Portal DTO** (`internal/dto/<feature>.go`) — add the trimmed response struct and a `Map*`
   function. See "Response shaping" above for what to exclude.
5. **Handler** (`internal/handler/<feature>.go`) — extend or add a local interface naming only the
   entity-client methods this handler needs; handler method sequence: auth check → path/body
   guards → call entity client → `mapUpstreamError` on failure → map to DTO → `writeJSONValue`.
6. **Route** (`cmd/server/main.go`) — register using Go 1.22 method-prefixed patterns:
   `"POST /cases/{id}/comments"`. **`net/http.ServeMux` panics at startup — crashing the whole
   server — if a new pattern is ambiguous with an existing one** (neither is strictly more specific;
   this can happen even with a different number of literal segments in a different position, e.g.
   `/deployments/products/{id}/instances/metrics/search` vs.
   `/deployments/{deploymentId}/products/{productId}/metrics/search`, which both match
   `/deployments/products/products/instances/metrics/search`). Registration order does NOT matter
   for this — the panic fires regardless of which one is registered first. This is NOT a
   theoretical concern: it took the server down in production once already (see the merged fix for
   exactly this pair of routes). Before opening a PR that adds a route with a wildcard segment,
   sanity-check it against every other route sharing that many-or-fewer path segments; if two
   patterns are ambiguous, merge them under one wildcard pattern and dispatch manually using
   `r.SetPathValue` to inject the values each handler expects (see
   `dispatchDeploymentsProductsMetricsSearch` in `main.go` for the pattern) rather than renaming
   either route — the URL shapes themselves are an external contract with the frontend.
7. **README** — add the endpoint under "API Endpoints" in `README.md`.
8. **OpenAPI spec** (`openapi.yaml`) — add the path with `200`/`400`/`401`/`403`/`500` responses
   (`404` too for get-by-id, `413` too for endpoints with a request body); every endpoint must
   declare `403` since `mapUpstreamError` can return it.
9. **gosec** — run `gosec -fmt=text ./...` (must report 0 issues) before opening a PR.

## Handler conventions

- **Auth**: always check `middleware.UserInfoFromContext(r.Context()) == nil` first → 401.
- **Body size**: use the shared `readJSONBody(w, r)` helper (`internal/handler/response.go`) — caps
  at `maxRequestBodyBytes` (1 MiB) and validates the body is well-formed JSON.
- **Path params**: guard against empty string after `r.PathValue("id")`; validate UUID-shaped IDs
  with the package-level `uuidRe` and return 400 on mismatch before calling entity-service. Bare
  sysids in the path are already dashed by `NormalizeSysIDs`, so `uuidRe` is correct here.
- **Body/query ids**: already dashed by `NormalizeSysIDs` (query) and `readJSONBody` (body) — see
  the middleware chain section. Only WebSocket frame fields need `dashIfSysID` by hand.
- **Upstream errors**: always use `mapUpstreamError(w, err, "<fallback message>")` — never write
  custom status mappings inline. For a 400, this now returns entity-service's own message
  (`apiErr.Body`) verbatim to the caller instead of a generic string — entity-service's validation
  errors are already written to be safe and specific (see its `apierror.ValidationError`), so
  swallowing them loses real, actionable detail for no security benefit. 401/403/404 still always
  use a fixed message regardless of the upstream body — never pass through upstream text for those
  statuses.
- **`GetMe` maps an upstream 404 to 403, not 404.** A 404 here means the caller's own authenticated
  identity has no backing user row — not a missing resource the caller asked for by ID — and the
  webapp's data-fetching hook for this endpoint had no handling for a bare 404, so it spun forever
  instead of showing anything. Since "you don't have permission" is already a handled UI state,
  `GetMe` treats this upstream 404 as 403 for the response while still logging the real cause at
  `ERROR`. Follow this same substitution if another identity-bound "fetch my own X" endpoint hits
  the same failure mode.
- **Logging**: use `slog.ErrorContext` with `summarizeErr(err)`, never the raw error — an
  unrecognized error can stringify with the full request URL including query params.
  `summarizeErr` DOES include the upstream status and message for a typed `*apierror.Error` (e.g.
  `"upstream status 400: caseTypes must be valid UUIDs"`) — entity-service's error bodies are
  already caller-safe validation text, not sensitive internal detail, so logging them verbatim is
  fine. `apierror.NewUpstreamError` (`internal/apierror/apierror.go`) is what populates `apiErr.Body`
  with just the extracted `message` field (not the upstream's raw response) — every upstream
  client in this backend (entity, registry, updates, scim, productconsumption, aichatagent,
  usermanagement) constructs its non-2xx errors through this one shared function rather than each
  reinventing its own inline body-truncation/excerpt fallback. Body is left empty when the response
  isn't the expected `{"message": "..."}` shape, relying on each caller's existing "empty Body → generic
  fallback" logic (`mapUpstreamError`'s 400 case, `writeUpstreamMessage`) — never add a new
  upstream-error construction site that falls back to a raw excerpt instead of calling this function.

## Security

- **Never commit secrets** — `.env`, `Config.toml`, or any file with real credentials must never be
  staged.
- **No sensitive data in logs** — do not log request bodies, JWT payloads, or PII such as email/name. The opaque `userID` claim (`UserInfo.UserID`) is not PII and may be logged for correlation/support purposes, as every handler does today.
- **JWT is the only inbound auth mechanism** — every non-health endpoint must go through
  `middleware.Auth`, with exactly one exception: `GET /ws`, which cannot receive the
  `x-jwt-assertion` header at all and so validates its own token through the same
  `middleware.TokenValidator` instead (see "The AI chat agent" in [`docs/agent-notes/upstream-services.md`](docs/agent-notes/upstream-services.md)). It is still JWT-authenticated —
  do not add a second exception without the same browser-level justification.
- **Run gosec on every change** — `gosec -fmt=text ./...` must report 0 issues before opening a PR.

**An account owner's read-only session is refused here for writes entity-service never sees.** `entity.ViewAllReadOnly(ctx)` is set for an owner outside the staff groups; entity-service refuses their writes itself, but the registry token routes (create, delete, regenerate) and the product-consumption routes (license, usage import) are served by other upstreams, so those handlers call `refuseReadOnlyOwner` first (403). A new write handler that does not end in an entity-service write must do the same. An owner is read only only where they are not a contact: on a project they are an active contact of they act as a customer (and as that project's admin if they hold its `ADMIN` role), so the project-scoped writes (registry token create/delete/regenerate, license) use `refuseReadOnlyOwnerUnlessContact` with the project id, and contact writes already reach entity-service, which resolves them as a customer on their contact projects. `ImportDeploymentUsage` has no project id in the request, so it stays refused for every read-only owner. Their first-access registration (`RegisterInvitedMemberships`) drops the marker, as it is the caller's own record.

## Topic index

- [`docs/agent-notes/upstream-services.md`](docs/agent-notes/upstream-services.md): read when changing product catalogue visibility, or a route backed by the Updates service, SCIM, the AI chat agent (including `GET /ws`), the product-consumption service, the registry service, or the project-contact onboarding service.
- [`docs/agent-notes/response-shaping-details.md`](docs/agent-notes/response-shaping-details.md): read when adding or changing a DTO mapper, request translation in the DTO layer, the instances fan-out, or project metadata and stats.
- [`docs/agent-notes/middleware-details-and-project-guards.md`](docs/agent-notes/middleware-details-and-project-guards.md): read when changing REST timeouts, CORS, user agent forwarding, the suspended or restricted project guards, or how internal users are treated.
- [`docs/agent-notes/change-request-permissions.md`](docs/agent-notes/change-request-permissions.md): read when changing who may approve, reject or review a change request, `customerCanAnswer`, change request creation, validation of planned times (create, PATCH and a customer's proposed time), or which change requests a customer sees in search, filters and stats.
- [`docs/agent-notes/attachments-and-cutover-flags.md`](docs/agent-notes/attachments-and-cutover-flags.md): read when changing the stored attachment routes, a data source cutover flag, first-access registration after `GET /users/me`, or any project contact read or write (list, validate, add, update, remove), which carry the project admin check even when no flag changes.
