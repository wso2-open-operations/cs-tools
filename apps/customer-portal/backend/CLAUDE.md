# Customer Portal Backend (v2)

Go HTTP server (`net/http`, Go 1.26+) that acts as a backend-for-frontend (BFF) for the customer
portal. It authenticates callers, forwards requests to `cs-tools/entity-service`, and shapes
responses for the frontend. It is modeled on `apps/csm-portal/backend`'s conventions — read that
backend's own CLAUDE.md too if something here is underspecified.

**Status: in progress.** 107 routes are wired up so far, across seven upstream services:
entity-service, the WSO2 Updates service, SCIM, the AI chat agent, the product-consumption
service, the registry (robot-account) service, and the project-contact onboarding service (see
"The AI chat agent", "The product-consumption service", "The registry service", and "The
project-contact onboarding service" below — none of the last four is entity-service-backed at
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
"Stored attachments" below,
`POST /deployments/{deploymentId}/products/{productId}/metrics/search`,
`POST /deployments/{deploymentId}/products/{productId}/metrics/usage-counts/search`,
`POST /cases/{caseId}/escalations`, `POST /cases/{caseId}/escalations/search`, the 15-route
instances fan-out (see "Instances — fan-out, not passed through" below),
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

## Which entity-service

This backend targets **`cs-tools/entity-service`** (this repo, `../../../entity-service`), *not*
the `digiops-cs/entity-service` that `apps/customer-portal/backend` (the original implementation)
calls. The two are different services with overlapping but not identical APIs — before porting an
endpoint, verify it actually exists on `cs-tools/entity-service` (check
`entity-service/internal/server/routes.go` and `entity-service/openapi.yaml`), and note that many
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

## Product catalogue visibility

`GET /products` and `POST /products/search` share `ProductHandler.writeCustomerProducts`: it asks
entity-service for one page with `classes` set to the customer-visible classes (`software` only; the portal's `product_model` hint
means software), so `service` and `internal_app` never reach a customer. Customers do not add
cloud (service) products themselves, the support team does, so they stay out of the add-product list
and `totalRecords`/`hasMore` describe the filtered set. The class filter runs in entity-service
before pagination; never paginate upstream and filter afterwards, that is what left the add-product
dropdown with short pages. The client's `class` is a hint (`product_model` or `software`, both meaning software); POST
rejects any other value (`service` and `internal_app` included) with 400, GET returns an empty page
for it without an upstream call. Deploy entity-service first. Today's entity-service decodes strictly, so one without
`classes` rejects the field with a 400, which the portal forwards (400 with entity-service's message)
on both routes until entity-service is deployed. For an entity-service that ignores the field instead,
the handler checks every returned item against the customer-visible classes and answers 500 (logging
only a count) if any is not. That check is a deploy-order safety net, not a filter: it never trims or
re-pages. `POST /products/search` was unregistered once as an unscoped route and is registered
again with these rules. There is no rate limiting on these routes.

## Other upstream services

Not everything comes from entity-service. Two more upstream service clients exist, each following
the same `Config{BaseURL, TokenURL, ClientID, ClientSecret, Scopes}` + `Client` + `NewClient` +
private `do()` shape as `internal/entity`:

- **`internal/updates`** — the WSO2 Updates service (product update levels, update descriptions
  between levels). Its own types are already portal-shaped camelCase (`internal/updates/types.go`
  defines both the upstream snake_case wire structs and the portal camelCase structs, translated by
  `internal/updates/mapper.go`) — so handlers write its return values directly via `writeJSONValue`
  with **no** further `internal/dto` mapping layer. This is the one deliberate exception to the
  "always map through dto" rule below, because the mapping already happened inside the client.
- **`internal/scim`** — the SCIM operations service, used only to read a user's data
  (`SearchUser`, `SearchUserWithName`), such as the phone number `GET /users/me` returns. The portal
  cannot change it: `PATCH /users/me` takes only `timeZone`. Its `UserInfo` return type is already a
  small portal-clean struct, so it's merged directly into `dto.UserMeResponse` in
  `internal/handler/users.go` — again no separate mapping layer needed.

All seven service clients (entity, updates, SCIM, the AI chat agent, the product-consumption
service, the registry service, the project-contact onboarding service) authenticate as the same
shared OAuth2 client-credentials app in `cmd/server/main.go` — only each service's
`*_BASE_URL`/`*_SCOPES` env vars differ.

## The AI chat agent

`internal/aichatagent` is a fourth upstream client, but unlike entity/updates/SCIM it talks to a
**separate Python service that has no relationship to `cs-tools/entity-service` at all**. It has
its own HTTP API (`internal/aichatagent/client.go`) and a distinct WebSocket endpoint
(`internal/aichatagent/ws.go`, using `github.com/gorilla/websocket` — the one third-party
dependency in this otherwise-stdlib-only backend, since `net/http` has no server-side WebSocket
support).

`internal/handler/ai_chat.go` (case classification, KB recommendations, conversation
create/get/update/search, conversation messages, conversation summary) and
`internal/handler/websocket.go` (the real-time chat proxy) both mix calls to the AI agent with
calls to entity-service's conversation/comment routes by design: a conversation thread lives in
entity-service; the AI agent only handles the live message exchange. `entity-service` now has
`createConversation`/`getConversation`/`updateConversation` (see
`internal/entity/conversations.go`), so `POST /projects/{id}/conversations`
(`AIChatHandler.CreateConversation`) implements the full composite flow: create the conversation →
call the AI agent → optionally fetch KB recommendations (only when both `region` and `tier` are
supplied on the request) → persist the AI's reply as a comment → auto-resolve the conversation if
the agent reports `resolved: true`. Conversation creation, the AI call, and comment persistence are
fatal (mapped via `mapUpstreamError`) with **no compensating rollback** of earlier steps if a later
one fails (a conversation can exist in entity-service even though the client got a 500 from a later
step); recommendations and auto-resolve are best-effort and never fail the request. The same
persist-reply-and-auto-resolve pattern is replicated in `SendConversationMessage` (follow-up
messages — no recommendations call there; KB recommendations are attached only on a conversation's
first message) and in `websocket.go`'s `handleMessage`.

**The agent's `<thinking>` reasoning is removed before an answer leaves this backend.** The agent can
put its reasoning inside the answer text as `<thinking>…</thinking>`, and an unfiltered answer would
reach the browser and be stored as the conversation comment (which the CSM portal then renders too).
`aichatagent.StripThinkingBlocks` (`internal/aichatagent/thinking.go`) removes it at the two places a
complete answer arrives: `Client.CreateChat` (the REST turns) and the `final` event in
`WSClient.StreamChat`, whose cleaned payload is also what the handler persists. Everything else
`StreamChat` forwards is still verbatim, and a `final` event whose answer carried no reasoning is
forwarded byte for byte. An answer that was *only* reasoning comes out empty, and entity-service
rejects a comment with no content, so every place that stores the agent's reply skips it when empty
(`websocket.go`'s `handleMessage`, and `CreateConversation` / `SendConversationMessage` in
`ai_chat.go`) — the turn still succeeds and `resolved` is still honoured; the Ballerina `service.bal`
does the same. **Streamed `token` events are not filtered**: they can still carry the
reasoning until the `final` event replaces them, which the webapps cover by stripping it for display
(that fallback also covers answers stored before this existed). The webapps and the Ballerina backend
(`ai_chat_agent:stripThinkingBlocks`) carry the same rule; keep the behaviour in step.

One gap remains, flagged with a doc comment at each call site rather than worked around — do not
build a workaround for this; wait for `entity.CreateCommentRequest` to gain the field:

- **No `createdBy` override on `entity.CreateCommentRequest`** — a distinct "chat agent" identity
  for the AI's own replies isn't available; `cs-tools/entity-service` always attributes a created
  comment to the caller's own authenticated identity. Both the customer's message and the AI's
  reply are therefore saved under the *same* (the caller's) identity here — there is currently no
  way to distinguish them by author alone. See the `agentReplyCreatedByCaveat` doc comment in
  `internal/handler/ai_chat.go`.

`GET /ws?sessionId={projectId}` names its query parameter `sessionId` even though it actually
carries the *project* ID, not a session ID, for wire compatibility with existing clients — the AI
agent's own per-conversation session key is derived as `"{projectId}:{conversationId}"` inside the
handler. This connection still only supports *resuming* an existing conversation — the browser must
supply a `conversationId` in its first message, or the handler returns an `error` event rather than
silently failing; start a brand-new conversation via `POST /projects/{id}/conversations` first,
then resume it over the WebSocket. Go's `http.Server` runs each upgraded connection in its own
goroutine, and the handler's `ReadMessage` → `handleMessage` loop is a single blocking sequence — it
does not read or process the next frame until `handleMessage` returns, and never starts a
concurrent read or upstream stream. So there's no need for an explicit "already streaming"
busy-flag/mutex; the client
can still send another frame at any time, this handler simply won't look at it until the current
one finishes.

**`GET /ws` is the one route that does NOT go through `middleware.Auth`, and it runs on its own
listener and port (`WS_PORT`, default 8081) rather than 8080.** This mirrors
`apps/customer-portal/backend`, which serves REST on 9090 and its WebSocket on 9091 — read that
backend's `ws` upgrade resource in `service.bal` before changing anything here.

The reason is a browser limitation, not a preference: **a browser cannot set custom headers on a
WebSocket handshake**, so the `x-jwt-assertion` header `middleware.Auth` requires can never arrive.
The frontend instead smuggles its tokens through the `Sec-WebSocket-Protocol` header as

```
choreo-oauth2-token, <accessToken>, cs-customer-portal, <userIdToken>
```

(see `WS_CHOREO_OAUTH2_TOKEN`/`WS_CUSTOMER_PORTAL` in the webapp's `constants/apiConstants.ts` and
`features/support/api/useChatWebSocket.ts`). Choreo's gateway consumes the leading
`choreo-oauth2-token, <accessToken>` pair for its own authorization and forwards only the
remainder, so **the token this backend needs is always the last comma-separated value** — which
holds whether or not the gateway is in the path, so a direct local connection works identically.
`handler.userIDTokenFromRequest` implements exactly that, trying the `x-user-id-token` header first
for non-browser callers.

**The token that arrives is NOT the same token the `Auth` middleware validates, and this trips
people up.** `middleware.Auth` validates the `x-jwt-assertion` that Choreo's gateway injects. What
the WebSocket handshake carries is the browser's **Asgardeo-issued ID token** — different issuer
(`https://api.asgardeo.io/t/<org>/oauth2/token`), different audience (the SPA's client ID plus
`choreo:deployment:<env>`), different signing key. Passing it to `TokenValidator.Validate` therefore
fails on issuer/audience/signature every single time, which is exactly how this surfaced: **every
WebSocket connection returned 401**. `HandleWebSocket` calls
`middleware.TokenValidator.DecodeUnverified` instead, which decodes the claims without verifying
signature/issuer/audience, then rebuilds the context (`middleware.WithUserInfo` +
`entity.WithUserIDToken`) that `Auth` would normally have populated.

That is safe **only** because Choreo's API Manager gateway has already authenticated the caller's
access token (the leading `choreo-oauth2-token, <accessToken>` subprotocol pair) before forwarding
the handshake — the same trust boundary described under "Why no Auth middleware". The ID token
*identifies* an already-authenticated caller; it does not authenticate one. The Ballerina backend
does the same thing for the same reason (`authorization:getUserInfoFromTokens` calls plain
`jwt:decode`). **Never use `DecodeUnverified` on a route reachable without the gateway** — it will
accept a forged, unsigned, or expired token. If that assumption ever changes, the fix is to validate
the ID token against Asgardeo's own JWKS/issuer/audience via separate config, not to point
`Validate` at it.

`Upgrader.Subprotocols` must keep listing `cs-customer-portal`: the client offers it, and a browser
aborts the connection if the server selects a subprotocol it never offered. It is not cosmetic.

The second reason the listener is separate: the REST server's `ReadTimeout`/`WriteTimeout` would
cap the lifetime of an upgraded connection. The handler clears those deadlines after upgrading, but
a listener without them is safe by construction. `handler.wsIdleTimeout` bounds the connection
instead, per frame.

`WebSocketHandler`'s `gorilla/websocket.Upgrader.CheckOrigin` is a defense-in-depth hook against
cross-site WebSocket hijacking that could restrict which browser `Origin`s may open the connection,
but `main.go` currently passes it `nil` (allow any origin) — there is no env var for this.

## The product-consumption service

`internal/productconsumption` is a fifth upstream client for **another separate service unrelated
to entity-service** — it actually covers two independently-configurable upstream endpoints, a
subscription/license API and a usage-tracking API. This backend models them as one Go package (one
shared `*Client`, one OAuth2 app) but keeps their base URLs distinct: `Config.SubscriptionBaseURL`
backs the subscription/license API, `Config.TrackingBaseURL` backs the usage-tracking API. They may
happen to point at the same host in some deployments, which is why `TrackingBaseURL` falls back to
`SubscriptionBaseURL` when left unset — but they are independently configurable
(`PRODUCT_CONSUMPTION_SUBSCRIPTION_URL` vs `PRODUCT_CONSUMPTION_TRACKING_BASE_URL`) and not
guaranteed to always match, so don't collapse them into a single field.

It backs two routes:
- `POST /projects/{projectId}/deployments/{deploymentId}/license` — returns the deployment's
  license. `PRODUCT_CONSUMPTION_LICENSE_MODE` selects how `ProcessLicenseDownload`
  (`internal/productconsumption/subscription.go`, the single dispatch point) provisions it:
  - `service` (**the default**; unset or empty means service): **one call** to the subscription
    service's `POST /projects/{projectId}/deployments/{deploymentId}/license`; the provisioning
    state machine lives in that service, not here.
  - `legacy` (must be set explicitly; an environment that must keep the old flow sets
    `PRODUCT_CONSUMPTION_LICENSE_MODE=legacy`): the backend itself drives the subscription
    service's per-project state machine (`subscription_legacy.go`, `types_legacy.go`,
    `jsonint.go`): consumption-status check, create application, patch project, subscribe,
    generate-credentials, generate-secret-keys, then fetch the license, each step only once and
    resuming from the project's current state. Up to 5 sequential upstream requests.
  Any other value fails startup (`productconsumption.ParseLicenseMode`). **The two modes must
  never both drive the state machine for the same deployment**: in `legacy` the backend is the
  driver, in `service` the subscription service is, and two drivers can create a duplicate
  application. Switch the mode for the whole environment at once. In both modes the client refuses a `success:false` answer, missing
  subscription data or a missing signature as a data error rather than handing back an unusable
  license. The handler
  first calls `entity.GetProject` purely as an access-control gate, discarding the result —
  entity-service is still the authorization boundary for "does this caller own this project."
  Provisioning a first license can take several upstream calls (made by this backend in `legacy`,
  inside the subscription service in `service`), so the handler extends its own write deadline via
  `http.NewResponseController(w).SetWriteDeadline`, which only works because
  `middleware.responseWriter` forwards `SetWriteDeadline`/`SetReadDeadline` to the underlying
  `ResponseWriter`, the same reason it forwards `Hijack` for the WebSocket route above.
- `POST /deployment-usages` — imports a deployment-usage zip file. Unlike every other endpoint in
  this backend, the request body is **raw binary**, not JSON — see `readBinaryBody` in
  `internal/handler/response.go` (a `readJSONBody` counterpart with a larger size cap,
  `maxZipUploadBytes`) and the `Content-Type: application/zip`/`application/x-zip-compressed`
  check in the handler, which together validate the upload the way the upstream service requires.
  The Go client base64-encodes the bytes before forwarding to the upstream service, matching its
  JSON contract exactly (`{"email": "...", "zip": "<base64>"}`).
  **The upload names no project, so the report decides whose usage it is.** A usage report is a
  ZIP holding one JSON file as WSO2 products export it; `usageReportDeploymentNumber`
  (`internal/handler/usage_report.go`) reads only its `export_metadata.deployment_id`
  (decompression capped at `maxUsageReportBytes`), and the handler looks that deployment number up
  with entity-service's `POST /deployments/search` (`numbers`, inactive included) **as the caller**.
  entity-service returns it only to an internal user or a registered contact of its project, so a
  report for someone else's deployment is a 404 and is never forwarded. Anything that is not such a
  report is a 400. The product-consumption service then verifies the report's signature against that
  deployment's key and refuses a report the product marked invalid; this backend checks neither.
  **`PRODUCT_CONSUMPTION_USAGE_IMPORT_MODE`** (independent of the license mode) selects whether
  that pre-check runs, dispatched in one place in `ImportDeploymentUsage`:
  - `service` (**the default**; unset or empty means service): the behaviour just described.
  - `legacy` (must be set explicitly): the upload is forwarded as is, with no report inspection
    and no deployment lookup, so the 400-for-non-report and 404-for-invisible-deployment
    answers above do not occur from this backend (only the content-type and size checks and the
    upstream's own errors remain). The request and response shapes are the same in both modes.
  Any other value fails startup (`productconsumption.ParseUsageImportMode`).

  **Holding an environment on the old behaviour:** set both `PRODUCT_CONSUMPTION_LICENSE_MODE=legacy`
  and `PRODUCT_CONSUMPTION_USAGE_IMPORT_MODE=legacy`. The two flags are independent, so all four
  combinations work.

## The registry service

`internal/registry` is a sixth upstream client for **another separate service unrelated to
entity-service** — a container/robot-account registry (Harbor-style) that issues registry access
tokens ("robot accounts") scoped to a project, and looks up a project's integration (service
account) users.

It backs five routes (`internal/handler/registry.go`, `RegistryHandler`):
- `POST /projects/{id}/registry-tokens` — create a token. Only admins (per `AUTH_ADMIN_ROLE`,
  checked against `entity.GetUserMeResponse.Roles`) may create **service** tokens or tokens
  `createdFor` someone other than themselves; non-admins can only ever create **user** tokens for
  their own email.
- `POST /projects/{id}/registry-tokens/search` — non-admins are forced to `userEmail: <themselves>`
  server-side; admins see every token for the project.
- `DELETE /registry-tokens/{id}` / `POST /registry-tokens/{id}/regenerate` — **authorization here is
  indirect, not path-scoped.** Neither route is nested under `/projects/{id}`; instead,
  `RegistryHandler.authorizeTokenAction` fetches the token, parses its opaque `Description` field
  (`registry.DeriveTokenInfoFromDescription`, format
  `<snAccountId>##<snProjectId>##<TokenType>##<createdFor>##<createdBy>`) to recover which project
  it belongs to, then re-verifies the caller's access to *that* project via `entity.GetProject` —
  the registry service itself has no concept of project membership at all. Only then does it check
  admin/ownership and proceed. Read this function before changing either route; it's the one
  non-obvious authorization pattern in this backend.
- `GET /projects/{id}/integration-users` — a simple project-access-gated passthrough, keyed on the
  project's Salesforce ID (`entity.ProjectDetailsView.SfID`), same as the project-contact routes
  below.

Several of the registry service's own error responses are surfaced to the caller verbatim (not a
generic fallback) — see `writeUpstreamMessage` in `internal/handler/registry.go`, which reads
`apierror.Error.Body` (the upstream's own `message` field, extracted by the client) and maps it to
the matching HTTP status, passing through the upstream's own error text rather than a generic one.
Regular entity-service calls in the same handlers still use the shared `mapUpstreamError`.

## The project-contact onboarding service

`internal/usermanagement` is a seventh upstream client for **yet another separate service** (not
entity-service, not SCIM) that manages a project's customer-side contacts/memberships — add,
remove, list, update role, and validate before onboarding. It is keyed on the project's Salesforce
ID (`entity.ProjectDetailsView.SfID`), same as the registry service's integration-users route
above — not the project's `id` or `key`.

**The core reshaping this package does: the upstream service represents a contact/membership's
roles as a single semicolon-delimited string** (e.g. `"Admin;Lead"`), but this backend exposes them
as four separate booleans (`isCsAdmin`, `isLead`, `isPortalUser`, `isSecurityContact`), matching the
portal's own contract. `internal/usermanagement/types.go`'s unexported
`getRoles`/`hasRole`/`toContact`/`toMembership` do this translation in both directions. When adding
a new field here, translate through these helpers, don't reach for the raw `role` string directly.

It backs five routes (`internal/handler/contacts.go`, `ContactHandler`):
- `GET /projects/{id}/contacts` — list.
- `POST /projects/{id}/contacts` — add; `adminEmail` sent upstream is always the caller's own
  email, never client-supplied (`dto.BuildOnBoardContactPayload`).
- `DELETE /projects/{id}/contacts/{email}` / `PATCH /projects/{id}/contacts/{email}` — remove /
  update role; same `adminEmail`-is-always-the-caller rule.
- `POST /projects/{id}/contacts/validate` — validates a contact before onboarding. The upstream
  service uses the **HTTP status code itself** to distinguish three outcomes (not just success/
  failure), so `usermanagement.Client.ValidateProjectContact` returns a 3-way result
  `(contact *Contact, conflict bool, err error)` rather than the usual `(T, error)`: `201` means a
  deactivated contact with this email already exists (`contact` non-nil), `202` means the contact
  is new and can be onboarded (`contact` nil, `err` nil), `409` means an active contact already
  exists (`conflict` true), anything else is a genuine error. Don't collapse this back into a plain
  2-tuple when touching this code — the three cases produce different HTTP responses to the portal.

Like the registry service, several of this service's error responses are surfaced verbatim via
`writeUpstreamMessage` rather than `mapUpstreamError`'s generic fallback — see
`usermanagement.extractErrorMessage`, which parses the upstream's own `{"message": "..."}` body.

## Instances — fan-out, not passed through

`POST /projects/{id}/instances/*`, `/deployments/{id}/instances/*`, and
`/deployments/products/{id}/instances/*` (15 routes total) all read from just 5 entity-service
endpoints (`SearchInstances`, `SearchInstanceMetrics`, `SearchInstanceUsage`,
`SearchInstanceMetricsStats`, `SearchInstanceUsageStats`). Each is fanned out into three
differently-scoped views (project/deployment/deployed-product) rather than exposed as one generic
filterable endpoint, and `internal/handler/instances.go` implements that fan-out. Each of the 5
unexported `search*` methods on `InstanceHandler` takes an `instanceIDFilters` struct (exactly one
of `projectIDs`/`deploymentIDs`/`deployedProductIDs` non-empty by construction — never
client-controlled, always derived from which of the 3 public wrapper methods was called) and the
3 exported wrapper methods per metric type just supply that struct plus the path param. When adding
a 6th instance metric type from a future entity-service endpoint, follow this same shape rather
than inventing a new fan-out mechanism.

**The project-scoped routes check project access; the other two scopes do not.** `projectScope`
alone sets `instanceIDFilters.accessProjectID`, and every shared `search*` method calls
`h.requireProjectAccess` (one `entity.GetProject`, result discarded — the license route's pattern)
right after the UUID check; a refusal from entity-service is mapped straight through as 403/404. The
deployment-/deployed-product-scoped routes leave `accessProjectID` empty and are scoped by
entity-service itself. When adding a 6th metric type, keep the check in the new shared method.
(Covered by `instances_authz_test.go`.)

**One deliberate asymmetry, by design, not "fixed":** `InstanceMetricsStatsRequest`'s `DataSource`
field is never forwarded to entity-service in `searchInstanceMetricsStats` (all 3 scopes), even
though the request type carries it, while the sibling `.../instances/stats/usages/search` family
(`searchInstanceUsageStats`) does forward it. This asymmetry is intentional, not a bug — see the
doc comment above `searchInstanceMetricsStats` before "fixing" it.

## Project metadata and stats — reshaped, not passed through

`GET /projects/{id}/filters`, `/features`, `/stats`, `/stats/cases`, `/stats/conversations`,
`/stats/support`, `/stats/time-cards`, and `/stats/change-requests` all read from seven
entity-service endpoints (`GetProjectMetadata`, `GetProjectCaseStats`,
`GetProjectConversationStats`, `GetProjectDeploymentStats`, `GetProjectStats`,
`GetProjectTimeCardStats`, and `GetProjectChangeRequestStats`). A handful of raw entity-service
responses are fanned out into eight differently-shaped, purpose-built views rather than exposed
1:1, and `internal/dto/project_stats.go` implements that fan-out:

- **`/filters` and `/features` both call `GetProjectMetadata`** — there is no `GET /projects/{id}/metadata`
  passthrough endpoint in this backend at all; the metadata response is only ever exposed split into
  these two narrower views. `ChoiceListItem`/`ReferenceTableItem` (entity-service's two "list of
  valid options" shapes) both collapse into one `dto.ReferenceItem{id, label, count?}` for the
  frontend. `/filters`' `changeRequestStates` additionally drops the three internal ServiceNow workflow
  state IDs (`dto.restrictedChangeRequestStateIDs`: New `-5`, Assess `-4`, Authorize `-3`) that
  were never meant to be a customer-facing filter option -- by their ServiceNow numeric id, so
  only where the data source is ServiceNow. On Postgres the same states arrive as raw enum
  labels, where only New and Assess are dropped and Authorize is kept (a designated change
  request waits there after the customer proposed a new time).
- **`/stats` and `/stats/support` are composite, graceful-degradation endpoints** — each combines
  multiple independent entity-service calls (`/stats` combines case/conversation/deployment/activity
  stats; `/stats/support` combines case/conversation stats) and returns `200` even if every one of
  them fails, simply omitting that source's fields from the response (`dto.BuildProjectDashboardStats`/
  `dto.BuildProjectSupportStats` take `*entity.XxxResponse`, nil meaning "this source failed to
  load"). It logs each failure and moves on rather than failing the whole request. `/stats/cases`,
  `/stats/conversations`, `/stats/time-cards`, and `/stats/change-requests`, by contrast, are **not**
  graceful — each is a single entity-service call and a failure there is a hard failure
  (`mapUpstreamError`), verified individually per endpoint rather than assumed from the composite
  endpoints' pattern.
- **State-ID-based derived counts are hardcoded, not configurable.** `dto.caseStateIDOpen` and the
  `conversationStateID*` constants pick specific counts out of a state-count breakdown (e.g. "how
  many cases are in the *open* state") using this deployment's default ServiceNow state IDs. If
  cs-tools' ServiceNow instance uses different state IDs for these, these constants need to become
  configurable here too — they are not currently.
  The breakdown a lookup reads is normalised to those ids first: on the Postgres data source
  entity-service sends the raw enum label as the id (`{"id":"ACTIVE"}`), so `MapConversationStats`
  runs `normalizeConversationStateChoices` before `countForState`, as `MapProjectCaseStats` does for
  case states. Without it Support's Active Chats / Resolved via Chat cards were absent (0) while the
  lists behind them, which filter on the same numeric state keys, held hundreds of conversations
  (digiops-cs#3390). Active Chats is the Active state alone (ServiceNow's meaning, and what its list
  shows), not entity-service's `activeCount` (Open + Active), which `GET /projects/{id}/stats` still passes through.
  Resolved via Chat (Last 30d) is entity-service's `resolvedPastThirtyDays` (Resolved and updated in the past 30
  days; a pointer, so an older entity-service or the ServiceNow data source, which send none, fall back to the
  Resolved entry of the breakdown). Its list sends `filters.startUpdatedDate` (RFC 3339; anything else is a 400,
  `ErrInvalidConversationDate`) on `POST /projects/{id}/conversations/search`, forwarded to entity-service.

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

Apart from `CORS`, identical to `apps/csm-portal/backend`'s chain — see that backend's CLAUDE.md for
the rationale of each layer. `middleware.ConfigureLogger()` must be called at startup.

**This chain covers the REST listener (`PORT`, 8080) only.** The WebSocket listener (`WS_PORT`,
8081) runs a shorter chain — `SecurityHeaders → CorrelationID → UserAgent → Logger → NormalizeSysIDs → Mux` — with **no `Auth`
and no `CORS`**: `Auth` is impossible there (a browser cannot send `x-jwt-assertion` on a WebSocket
handshake, so `WebSocketHandler` authenticates the token itself), and `CORS` is irrelevant since a
WebSocket handshake is not subject to preflight. See "The AI chat agent" above.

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

## Permissions: who may answer a change request

Route access comes from one matrix, `permissionMatrix` in `internal/middleware/rbac.go`
(module x action -> canonical roles), enforced per route by `RequirePermission`. Change requests
are the one module with a fifth action, **`decide`**: the customer's own answer on a change request
that is waiting on them (approve / reject a Customer Approval, confirm / fail a Customer Review,
propose a new implementation time) -- and nothing that edits one.

| Action | Roles |
|---|---|
| `create`, `update` | admin, agent, internal |
| `delete` | admin |
| `read` | the above + customer_admin, customer_user, partner_admin, partner_user |
| `decide` | admin, agent, internal + customer_admin, customer_user, partner_admin, partner_user |

A role with no entry (the old "stakeholder", an unrecognised wire role) holds nothing. Customers
answer in the customer portal -- the CSM portal is for WSO2 staff -- so customer-side roles
need `decide` on exactly two routes:

- `POST /change-requests/{id}/approvals/decision` -> `RequirePermission(..., ActionDecide)`.
- `PATCH /change-requests/{id}` -> `RequirePermissionOneOf(..., ActionUpdate, ActionDecide)`, which
  records the level that let the request in (`middleware.GrantedActionFromContext`). At `update` the
  handler honours `dto.ChangeRequestUpdateRequest` as before (keys outside it, `state` and
  `assignedTeamId` among them, are dropped by the decode) with one exception: a body that carries
  `expectedPlannedStartOn` / `expectedPlannedEndOn` is a **400** (`errMsgStaffPatchExpected`), nothing
  sent, because the window goes with a customer's answer, which staff cannot give -- dropping it would
  silently lose a check the caller asked for (`TestPatchChangeRequest_StaffCannotCarryTheExpectedWindow`;
  `null` reads as absent). `isCustomerApproved` / `isCustomerReviewed` from staff are forwarded and
  entity-service refuses them (400) on its PostgreSQL data source; at anything else -- including a
  request that never passed through the middleware, so the restriction cannot be lost by not
  wiring it -- it decodes the body into `dto.ChangeRequestCustomerUpdateRequest` (exactly
  `isCustomerApproved`, `isCustomerReviewed`, `plannedStartOn`, `plannedEndOn`, and the answer's
  `expectedPlannedStartOn` / `expectedPlannedEndOn`, the window the customer was shown) with **unknown
  fields refused (403)**, refuses an answer combined with a proposed time, both outcomes, or the expected
  window without an answer (400), and builds the entity-service request from those six fields alone. Sending `title`, `state`,
  `requestApproval`... with an answer cannot get them through: they are not fields of the struct.

**Error body and the machine-readable `errorCode`.** The body of an error is `{"message": "..."}`, plus `"errorCode": "<snake_case name>"` for the few refusals the webapp has to tell apart (`errorBody.ErrorCode`, `writeErrorCode`; omitted when there is none). The message is wording for people (it can change, no client branches on it); the code is the contract. It comes from entity-service's error body (`apierror.Error.Code`, parsed by `apierror.NewUpstreamError` and kept only when it is a plain lower-case snake_case name of at most 64 characters: nothing else reaches a client through it) and `mapUpstreamError` puts it on the **400, 403, 409 and 422** it belongs to -- the 403 included, whose message stays the fixed `ErrMsgForbidden` -- and on no other status (never a 401, 404 or a failure of the upstream). This layer raises one itself: the 403 for a field a customer may not set carries `change_request_forbidden`. For PATCH `/change-requests/{id}` the codes are `change_request_on_hold` (409), `change_request_schedule_changed` (409), `change_request_approval_not_pending` (409), `change_request_not_proposable` (409), `change_request_proposal_not_now` (409: another approval is being asked too), `change_request_no_planned_window` (409: no planned window to move), `change_request_not_asked` (403) and `change_request_forbidden` (403); the full table, with what each means, is in entity-service's CLAUDE.md ("Error types"). An older entity-service names none and the body is as it always was; the webapp then says "something went wrong, refresh" for a 409, never "already answered". Pinned by `TestMapUpstreamError_PassesTheMachineReadableCodeThrough`, `TestPatchChangeRequest_EntityRefusalCodesReachTheCustomer` (the real entity client against a stand-in answering as entity-service does) and `TestNewUpstreamError_*`.

`decide` is granted to every role that can read a change request on purpose: **this matrix is a
coarse gate, entity-service decides who may answer which change request.** It resolves the caller
from the forwarded `x-user-id-token` and accepts an answer only from a REGISTERED `PORTAL_USER`
contact of that change request's own project (a customer of another project is refused, whatever
role they hold here), only in the state the answer belongs to (409 otherwise, e.g. a second contact
answering after the first), and only on the caller's own pending approval. entity-service also keeps
its own whitelist for external callers, so a request that bypassed this layer still could not edit a
change request. Route wiring is `registerChangeRequestRoutes` in `cmd/server/main.go`, covered by
`TestChangeRequestRouteGating`.

**A proposed time waits for WSO2: `customerProposal` on the detail.** The customer's `PATCH {plannedStartOn,
plannedEndOn?}` ("propose new implementation time") is a proposal of a START: the change keeps its planned length,
the portal sends the start plus the end that keeps it (start + planned length) and entity-service refuses any other
end (400), a start alone is accepted, an end alone is a 400; this API forwards the window it validated
(`ValidatePlannedWindow`, still-to-come, order) and nothing else. The change request STAYS in Customer Approval --
a proposal writes one column, the proposed start (`customer_updated_on`) -- so the detail carries
`customerProposal {startDate, endDate?, answer, proposerRecorded?, proposedByViewer?}`
(`dto.ChangeRequestCustomerProposal`, mapped from `entity.ChangeRequestCustomerProposal`): `answer` is `pending`
(waits for WSO2; the change's own `startDate` / `endDate` are still WSO2's plan and a colleague's Approve approves
that plan), `agreed` (WSO2 accepted: the change is Scheduled for the proposal), `disagreed` (WSO2 asked for another
time: the window is its new one and the customer is asked again) or `unanswered` (history). Only the customer's part
of it is decoded: the proposer's name and email, `proposedOn`, `canAccept` and `acceptBlockedReason` are staff facts
the entity type has no field for, so they cannot reach the portal whatever entity-service sends
(`TestMapChangeRequestDetails_NeverPassesOnWhoProposedOrWSO2sOwnFacts`, `TestGetChangeRequest_CarriesTheCustomerProposal`);
`proposerRecorded` is true whenever it is present for a customer: entity-service tells a customer a time is
`pending` (waiting for WSO2) only when a registered contact is recorded as having proposed it, and reads a stored time
nobody is recorded as having proposed (a WSO2 user's date, an old one) as `unanswered` (history), with neither field --
so no page says WSO2 is deciding on a time the customer never proposed, and none can claim a colleague proposed it. A proposal is never mirrored to the previous system while the dual-write runs (it has no field for
it): proposals and WSO2's answers are PostgreSQL-only until the sync stops, and the sync can rewrite the columns.

**`customerCanAnswer` on the change-request detail.** `GET /change-requests/{id}` (`dto.ChangeRequestDetails`)
passes through entity-service's per-caller `customerCanAnswer` (`entity.ChangeRequest.CustomerCanAnswer`, a
`*bool`, `omitempty`): whether the signed-in customer may answer the change request right now -- approve or
reject in Customer Approval, confirm or fail the review in Customer Review, and in Customer Approval propose a
new implementation time unless the change is on hold (a held change refuses a proposal, so the detail also carries the boolean `isOnHold`, never the reason, and the webapp turns Propose off when it is true). It is the
portal's source for showing those buttons: `hasCustomerApproved` / `hasCustomerReviewed` are the recorded
OUTCOME and are false for as long as the change waits for the customer, so they cannot say "waiting for me".
Contract: **present true/false** when entity-service computed it for this customer (PostgreSQL data source);
**absent** when it did not (ServiceNow data source, a non-customer caller, a failed check) -- *absent is not
false*, a client falls back to what it did before. The BFF adds nothing, drops nothing and recomputes nothing
(`TestMapChangeRequestDetails_PassesCustomerCanAnswerThrough`, `TestGetChangeRequest_CarriesCustomerCanAnswer`),
and the customer's detail still exposes none of the approvals or WSO2 approvers' identities: the detail's whole
key set is pinned by `TestMapChangeRequestDetails_ExposesOnlyTheCustomerFields`, so a field added to the DTO has
to be added there on purpose. The PATCH response is unchanged (id / updatedOn / updatedBy); the webapp re-reads
the detail after an answer.

**`customerApprovalRequired` / `customerReviewRequired` on the change-request detail.** The two requirement
boxes (does the change need the customer's approval before it is scheduled / the customer's review before it is
closed), decoded from entity-service's detail as `*bool` (`entity.ChangeRequest`) and passed on **only with a
read entity-service computed for a customer on the PostgreSQL data source**, which is the read that carries
`customerCanAnswer` (`dto.MapChangeRequestDetails`). They are the REQUIREMENT, never the outcome
(`hasCustomerApproved` / `hasCustomerReviewed`), and the webapp's workflow reads them for one thing: a customer
step the change passed with no approval on record says "Not required" when its box is false, "No approval
recorded" when it is true or unknown. Absent means *unknown*, never "not required": on the previous system's data
source entity-service does not compute the boxes and sends them as `false`, so a plain pass-through would call a
change "not required" on no evidence
(`TestMapChangeRequestDetails_PassesTheRequirementBoxesOnlyWithACustomerRead`,
`TestGetChangeRequest_CarriesTheRequirementBoxesOnlyWithACustomerRead`). The webapp reads the approvals
(`GET /change-requests/{id}/approvals`, unchanged: internal stages as label + status only) for the rest of its
evidence; see the customer webapp's README, "Change request workflow: evidence, not position".

**Which change requests a customer sees is entity-service's decision, never this API's.** A customer sees a
change request once it was *designated* to them (it reached Customer Approval and/or Customer Review and they
were one of the contacts asked), in every later state (Scheduled,
Implement, Review, Closed, Rollback, Canceled), and nothing else: no change request before it first reached a
customer stage, none that never needs the customer, none designated only to other contacts, none of another
project. entity-service enforces that on every read and write (search, totals, stats, detail, approvals,
decision, PATCH, comments): a change request that is not visible to the caller is a `404` there, so this API
forwards the caller's own token and decides nothing. `POST /projects/{id}/change-requests/search` therefore
sends **only the states the caller named** (`dto.BuildEntitySearchChangeRequestsRequest`; none named means no
state filter, i.e. every change request the customer may see, in every state). It used to narrow every search to
the states other than New / Assess / Authorize (`restrictToCustomerVisibleStates`); that was a stand-in for the
rule above, hid a designated change request sitting in Authorize and showed a non-designated one in Customer
Approval, and is gone. The state vocabulary a response may carry has `authorize` (`-3`, "Authorize") in it for the
same reason; New and Assess have no response id or label (nothing visible is ever in them), and
`GET /projects/{id}/filters` and the change-request stats leave them out (`isRestrictedChangeRequestState`), but a
search that NAMES them (`-5`, `-4`, `crStateFilterOnlyIDs`) is forwarded as asked and answers "none" instead of
silently becoming "no filter".

**Authorize is Postgres-only here.** That paragraph is the Postgres data source's rule (designation). On the
ServiceNow data source nothing is designated: a customer sees every state except New, Assess and **Authorize**, and
ServiceNow's own search does not enforce that. entity-service applies it (a customer's search is narrowed to the
visible states, and the project's metadata leaves the three out: `entity-service/CLAUDE.md`, "The ServiceNow data
source"), and this API keeps the three ServiceNow ids (`-5`, `-4`, `-3`) out of the filter options and the stat counts
as the second line, because the webapp builds every state it asks for from those options: offering `-3` there made
the webapp ask ServiceNow for Authorize. The id is what tells the data sources apart (a Postgres id is a raw label),
so Authorize survives under `AUTHORIZE` and not under `-3`. This API cannot tell the data sources apart on a search,
so it does not narrow one.

**A planned time is checked here first and again upstream.** `dto.ValidatePlannedWindow` (`planned_window.go`)
refuses, with a readable 400 and before anything is sent, a `plannedStartOn` / `plannedEndOn` (PATCH) or
`plannedStartDate` / `plannedEndDate` (create) that is not RFC 3339 or `YYYY-MM-DD HH:MM:SS` (UTC) in the years
2000 to 2100 -- so `tomorrow`, `now`, `infinity`, a bare date and a zone name never leave the API. Both
layouts work on every data source behind entity-service (its ServiceNow service converts an RFC 3339 value to
the zoneless UTC layout before forwarding it). A customer's
proposal (the `PATCH` the customer level serves) is held to two more rules, the ones entity-service applies to
it: a bound must be still to come (`h.now`, a field so a test can fix the clock) and, with both bounds, the start
must be before the end. A staff edit and a create are checked for form and range only. The messages are
entity-service's own, so the webapp's mapping of a 400 reads either layer's answer. This is never the only layer:
entity-service parses the window with the same two layouts and the same bounds, against the stored value too (an
end-only proposal after the stored start has passed is refused there), and is the authority. The values the
customer was SHOWN (`expectedPlannedStartOn` / `expectedPlannedEndOn`) are not proposed times and are not
validated here.

**When you add a field a customer may set, add it to `ChangeRequestCustomerUpdateRequest` and say
why here; a field in `ChangeRequestUpdateRequest` is staff-only.**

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
renewal account manager), which entity-service reports as `ownsAccounts` on `GET /users/me` (cached with the roles).
`ScopeInternalNonStaff` then sends `x-view-all-read-only: true` instead of `x-scope-to-memberships`, and entity-service
(which re-checks ownership in the data) gives them every project for reads; a write is resolved as a customer of their contact projects (allowed there, refused
elsewhere), except the registry and product-consumption writes below, which are refused for them everywhere; their own `PATCH /users/me` still works (the backend drops the header for it). The
memberships header wins when both are sent, so "My projects" still narrows. `canViewAllProjects` is true for staff (in
the write groups) and for an account owner: the webapp then offers "My projects" / "All projects". "My projects" sends `filters.scope: "mine"` on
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
    `entity-service/internal/domain/entity.go` on `CaseView`)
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

**Shape normalization is a second job of the DTO layer.** Unlike projects and cases,
entity-service's account endpoints (`GET /accounts/{id}`, `POST /accounts/search`) have structs
that carry both the PostgreSQL shape and the earlier ServiceNow-era one — see
`internal/entity/types.go`'s `AccountDetail`/`AccountSummary` comments for how the two shapes are
unioned into one Go struct (their JSON keys never collide) and `internal/dto/account.go` for how
the DTO mapper picks whichever fields entity-service populated (e.g. `Tier` prefers entity-service's
`tier`, falling back to `classification`) to produce one consistent contract for the frontend. This is
a genuine advantage of the DTO-mapping convention over raw passthrough — `apps/csm-portal/backend`
has to model this as an OpenAPI `oneOf` in its spec and pass the ambiguity on to the frontend;
here, it's resolved once in the mapper. Also deliberately excluded from account DTOs: `ArrToday`
(annual recurring revenue — WSO2-internal financial data, never expose to the customer) and `Pod`
(WSO2-internal account routing). `POST /products/search` and `POST /products/{id}/versions/search`
(`internal/entity/types.go`'s `ProductView`/`ProductVersionView`) use the exact same superset-struct
technique — e.g. `ProductVersionView.ReleaseDate` is typed `*string` even though the Postgres shape
is `time.Time` and the ServiceNow shape is a plain string, because a Go `*string` field decodes a
JSON string value regardless of which the source type actually was.

**When the frontend's contract expects a thinner shape than entity-service's own struct, match the
frontend's contract, not entity-service.** `POST /projects/{id}/time-cards/search`'s `dto.TimeCardSummary`
excludes entity-service's per-category time breakdowns (`timeAnalyzing`, `timeSettingUp`, etc.),
`issueComplexity`, `workLogComment`, `rejectionReason`, and the eligible-approvers list — not
because any of them are individually dangerous, but because the frontend's existing contract never
exposed them either. When porting an endpoint, read the frontend's existing response shape for the
equivalent feature, not just the request/response pair on `cs-tools/entity-service` — that shape is
itself a design decision about what a customer should see, and entity-service's superset shouldn't
leak through it by default.

**The DTO layer's job isn't only response trimming — it also absorbs entity-service's own request
contract changes, so the frontend never has to know they happened.**
`POST /projects/{id}/cases/search` is the example: entity-service redesigned its case-search
filters from named fields into a generic predicate array (`filters: [{field, op, values}]`,
`internal/entity/types.go`'s `CaseFieldFilter`) and now rejects any request using the old shape
outright (`decodeRequest`'s `DisallowUnknownFields`). The frontend was never updated — it still
sends the *old Ballerina backend's* named-field shape (`statusIds`, `severityIds`, `issueIds`,
`caseTypes`, `engagementTypeKeys`, date-range fields — see `CaseSearchFilters` in
`apps/customer-portal/webapp/src/features/support/types/cases.ts`, the one shared type every
case-search call site imports), not entity-service's own vocabulary — so
`dto.CaseSearchRequest`/`CaseSearchFilters` mirror *that* shape as this backend's own stable
contract, frozen at whatever the frontend already sends, and `dto.BuildEntitySearchCasesRequest` is
the only place that builds an `entity.CaseFieldFilter` array, translating each portal filter field
into the "field in/eq/gte/lte values" entry entity-service's `case_filters.go` expects (see that
file for the authoritative field/op table if entity-service adds a new filter). `CreatedByMe`
becomes a `createdBy`+`eq` filter carrying the literal string `"__current_user_email__"` — this must
match entity-service's own `currentUserFilterPlaceholder` constant exactly, not just be "some
sentinel". If entity-service ever changes another request contract this way, the fix is the same
shape: keep the portal-facing dto type frozen at whatever the frontend already sends, and write a
`BuildEntityXRequest` translator rather than pushing the new shape onto the frontend or, worse,
decoding the incoming request directly into an `internal/entity` type (which is how this bug
happened in the first place — there was no dto/entity separation on the request side for this one
endpoint, unlike every response, which already goes through `dto.Map*`).

**Some fields need a second translation layer on top of the dto/entity split: ServiceNow/Choreo
numeric choice-list ids ⇄ entity-service's string enums.** The frontend was built against the old
Ballerina backend, which forwarded these raw numeric choice-list keys (case status/severity/
issue-type/engagement-type, call-request state, change-request state/impact, conversation state,
deployment type, product-vulnerability severity) directly — it still sends and expects those exact
numbers today, even though `cs-tools/entity-service`'s own contract is plain lowercase-snake-case
string enums (or, for conversation state, an upper-snake-case one). Six files hold this backend's
own copies of the numeric-id↔enum tables, one pair of directions each:
`internal/dto/case_enum_mapping.go` (mirrors `snStateIDMap`/`snSeverityIDMap`/`snIssueTypeIDMap`/
`snEngagementTypeIDMap` in `internal/service/sn_case_service.go`),
`internal/dto/call_request_enum_mapping.go` (mirrors `callRequestKeyToState` in
`sn_call_request_service.go`), `internal/dto/change_request_enum_mapping.go` (mirrors
`snCRStateIDMap`/`snCRImpactIDMap` in `sn_change_request_service.go`),
`internal/dto/conversation_enum_mapping.go` (mirrors `snConversationStateKeyMap` in
`sn_conversation_service.go`), `internal/dto/deployment_enum_mapping.go` (mirrors
`deploymentTypeToKey` in `sn_deployment_service.go`), and
`internal/dto/product_vulnerability_enum_mapping.go` (mirrors `vulnerabilityPriorityToSeverityID`
in `sn_product_vulnerability_service.go`). These ids are each service's own stable upstream
configuration, not something entity-service computes, so duplicating them is safe, but if
entity-service's copies ever change, update the matching file here too. Two directions:
- **Request → entity-service**: the frontend's numeric filter ids (`statusIds`, `severityIds`,
  `issueIds`, `engagementTypeKeys`, `stateKeys`) translate via an id→enum map
  (`caseIDsToEnums`/`callRequestStateKeyToEnum`) before reaching `BuildEntityXRequest`; an
  unrecognized id is silently dropped (search) or produces an empty enum that entity-service's own
  validation then rejects with 400 (update) — never forwarded to entity-service as a raw number,
  which would always 400 anyway (entity-service only accepts its own enum vocabulary).
- **Response → frontend**: entity-service's plain-string enum-valued fields (case search's `state`/
  `severity`/`issueType`/`engagementType`, already ServiceNow's raw display *label* text for the
  ServiceNow-backed search path, not a normalized enum — see `SearchCaseView`'s doc comment) become
  `{id, label}` (`IDLabelRef`) via a label-parsing helper per field (`caseStatusRef`,
  `caseSeverityRef`, etc.) that mirrors entity-service's own label-parsing functions
  (`snCaseStateMap`, `snSeverityLabelMap`, `snIssueTypeToEnum`) closely enough to resolve the same
  id, falling back to a label-only ref (empty id) for a label neither table recognizes rather than
  dropping the field.

If a future endpoint has this same problem (frontend still expects a legacy numeric id/label pair
entity-service no longer speaks), follow this same two-file, two-direction pattern rather than
inventing a new one per endpoint.

**Work In Progress and Waiting On WSO2 are one state to customers, "In Progress".** Customers act on
Awaiting Info; the split between the other two only says the case is with the support team. The
merge is display-only and lives in this backend (`isInProgressFamily` and friends in
`case_enum_mapping.go`): entity-service, the database and every internal view keep the real states.
What it covers, so a new endpoint that surfaces a case state should go through the same helpers:
`caseStatusRef` (id `10`, label `In Progress`), `normalizeCaseStateChoices` (filter lists and
`stateCount`, counts added), `expandInProgressStateIDs` (a filter on `10` also matches
`waiting_on_wso2` cases, otherwise they would vanish from results) and the activity feed
(`MapSearchCaseActivities` rewrites state changes to the merged label and drops a move between the
two, which shows the customer nothing), and global search (`globalSearchCaseState` in `global.go`:
`POST /search` feeds the Project Hub's case lists, search and export, and passed the state through
as entity-service sent it until it was added here). `PATCH /cases/{id}` still accepts `1003`, because the
"Wait on WSO2" and "Reject Solution" actions send it directly now that it is not in the state list.
Not covered: emails to customers still carry the real status text.

**Project scoping via a `{id}` path parameter is the source of truth — never a client-settable body
field, even when entity-service's own request struct has one.**
`POST /projects/{id}/cases/search` and `POST /projects/{id}/deployments/search` both scope every
search to the one project in the URL: `dto.CaseSearchFilters` has no `projectIds` field at all (the
frontend has never sent one), and `dto.BuildEntitySearchCasesRequest(projectID, req)` always adds a
`projectId`+`in` filter carrying that path value. `entity.SearchDeploymentsRequest` does still have
a `ProjectIDs` field (it mirrors entity-service's own struct 1:1, per the no-DTO-layer exception for
this endpoint — see "Response shaping" below), but the handler forcibly overwrites it with the path
value right after decoding, the same way `AIChatHandler.SearchConversations` already does for
`entity.SearchConversationsRequest.Filters.ProjectIDs`. Letting the body set project scope
independently of the path would both be a needless IDOR surface and risk the same
unsatisfiable-AND-filter bug `CreatedBy`/`CreatedByMe` had if the two values ever disagreed.

**`json.RawMessage` on a request field usually means "preserve three states," not "skip validation."**
`entity.UpdateDeployedProductRequest.Description` is `json.RawMessage` specifically so entity-service
can distinguish "field absent" (omit), `"description": null` (clear the value), and
`"description": "value"` (set it) — a plain `*string` can't represent "absent vs. explicitly null."
When a portal request decodes straight into a struct with such a field (no restricted DTO needed
here, since Cores/TPS/Description/Active are all customer-appropriate), the raw bytes the client
sent pass through unchanged and this three-state semantic is preserved automatically — don't
"simplify" the field to `*string` when porting a similar endpoint.

Request bodies are usually the exception: incoming search/filter/create payloads are decoded
directly into the entity package's request structs (e.g. `entity.SearchProjectsRequest`,
`entity.CreateCaseRequest`) with no separate DTO layer, since those shapes are already what the
frontend needs to send and every field is customer-appropriate — there is nothing to hide.

**But when entity-service's request contract mixes customer-safe fields with internal-only ones,
build a restricted portal request DTO too.** `entity.UpdateCaseRequest` (`PATCH /cases/{id}`) is
the example: it has 18 optional fields, but `workState`, `assigneeEmail`, `parentId`/
`relatedCaseId`/`deploymentId`/`deployedProductId` (case relinking), `autocloseHoldUntil`, and the
`fixEta`/`bestCaseFixEta`/`mostLikelyFixEta`/`worstCaseFixEta` quartet are internal WSO2 support
operations, not things a customer should be able to set on their own case. `dto.UpdateCaseRequest`
(`internal/dto/case.go`) exposes only the customer-safe subset (state, severity, subject,
description, watchList, resolutionCode, cause, closeNotes), and
`dto.BuildEntityUpdateCaseRequest(id, req)` builds the full entity-service request from it, leaving
every excluded field zero/nil — so even if a client sends `{"workState": "ongoing"}`, it's silently
dropped (the portal struct has no such field) rather than forwarded.

**`PATCH /cases/{id}` edits the watch list by delta (`addWatchers` / `removeWatchers`, emails), not by replacing it.**
`watchList` replaces the whole stored list, so a page loaded before a colleague added a watcher
overwrote it on save, and it can never be empty (so the last watcher could not be removed).
`PatchCase` resolves each delta list's emails to user ids the same way as `watchList`
(`resolveWatchListUserIDs`), forwards only the resolved delta, and entity-service applies it against
the list stored at that moment. One of the three primary fields (`stateKey`, `watchList`, the delta
pair) per request; a delta whose emails all fail to resolve is a 400, a remove-only request is valid,
and unresolved emails are dropped with a count in the log, never the address. The webapp sends only
what the user changed (`diffWatchList`). Postgres data source only upstream.

**`PATCH /cases/{id}`'s `stateKey` carries no transition-legality check in this backend, on
purpose.** An earlier version of this handler carried its own copy of the legacy ServiceNow
scoped-app's `ALLOWED_STATE_TRANSITIONS` table (which from→to state moves a customer may make), the
same way `apps/csm-portal/backend`'s own `state.go` ports the agent-facing
`SUPERUSER_STATE_TRANSITIONS` table. That copy was removed once entity-service grew its own,
authoritative enforcement of both legacy tables (see entity-service's own CLAUDE.md, "Case
state-transition legality") — entity-service now rejects an illegal move with 400 regardless of
which BFF forwarded the request, so duplicating the table here would only risk drifting out of sync
with the real rule. `PatchCase` just forwards `stateKey` (translated to entity-service's domain enum
via `dto.BuildEntityUpdateCaseRequest`) and relays whatever response entity-service gives back,
including its refusal. If a future endpoint here needs to know a case's own legal next states ahead
of calling entity-service (e.g. to render which actions a customer may take), read entity-service's
own `case_state_transitions.go` rather than reintroducing a local copy.

The same pattern applies to `POST /cases/{id}/comments`: entity-service accepts `type: work_note|comment|activity`, but
`dto.BuildEntityCreateCaseCommentRequest` always forces `type: comment`, regardless of what the
client sends — a customer should never be able to create an internal work-note or system-activity
entry. When you add a write endpoint, check the entity-service request struct for fields that read
as "internal support operation" rather than "customer self-service action" before deciding whether
to pass it through directly or build a restricted DTO.

Two more examples, both in this same "restrict, don't mirror" category:
- `PATCH /change-requests/{id}` (`dto.ChangeRequestUpdateRequest`) excludes case/project/deployment
  relinking and `assignedEngineerId`/`assignedTeamId` (support assignment) for the same reasons as
  case updates, plus `state` specifically — state transitions go through the dedicated
  `isCustomerApproved`/`isCustomerReviewed`/`requestApproval` fields (which *are* exposed, since
  they're literally the customer's own approval actions) rather than letting the customer set an
  arbitrary ServiceNow workflow state directly.
- `PATCH /cases/{caseId}/call-requests/{id}` (`dto.CallRequestUpdateRequest`) excludes `meetingDate`/`assignee`/
  `notes`/`plan`/`attendees`/`actionItems`/`actualDurationMin` — entity-service's own doc comment
  labels these "agent-side fields, set when an engineer schedules or concludes the call." They're
  still exposed on the *read* side (`dto.CallRequestSummary`) since the customer should be able to
  see the outcome of their own call, just not set it themselves.
- `POST /comments` / `POST /comments/search` (generic comments — distinct from `POST /cases/{id}/comments`,
  these attach to any reference entity: case, conversation, change_request, deployment, incident)
  restrict in *both* directions: `dto.BuildEntityCreateCommentRequest` forces `type: comment` on
  write for the same reason as case comments, and `dto.BuildEntitySearchCommentsRequest` forces
  `filters.type: comment` on **read** too — entity-service's search endpoint returns `work_note`
  entries verbatim unless the caller filters them out, and those are internal WSO2 annotations that
  must never reach the customer regardless of which reference entity they're attached to.
- `POST /cases/{id}/activities/search` (`CaseHandler.SearchCaseActivities`) forces
  `ExcludeWorkNotes: true` onto every request it forwards, regardless of what the client sends —
  the same restrict-don't-mirror shape as the generic comments endpoints above, for the case
  activity feed specifically. Found live: entity-service's own `total` counted a
  `WORK_NOTE`-type comment the same as a public one, while this handler's `dto.MapSearchCaseActivities`
  already filtered work notes out of the *array* — so a case with one internal note showed
  `totalRecords: 2` against one visible activity. Forcing the new flag server-side (entity-service's
  own `SearchCaseActivitiesRequest.ExcludeWorkNotes`, nil/false everywhere else — see that repo's own
  CLAUDE.md) makes `totalRecords` agree with what's actually rendered, instead of recomputing a count
  client-side after the fact (which would only ever be correct for a single page, not across pages).
  The same response carries `createdByIsInternal` per activity, mapped from entity-service's
  `createdBy.isInternal` (true when the author's email resolves to an INTERNAL-type user) — the
  webapp's `CommentBubble` badges a support engineer's avatar from it. It is a plain boolean, never
  the author's user id or type, and never derived here from a name marker or an extra user lookup;
  entity-service is the one place that decides it. A system/automation author gets no flag.
  `GET /cases/{id}` carries the same signal as `createdByIsInternal` on the case and `isInternal` on
  each `watchList` entry (from entity-service's `createdBy.isInternal` / `watchList[].user.isInternal`),
  so the details panel can badge the creator and show customers and support engineers as two groups.

**Not every field worth restricting is a security decision — some are just an entity-service scoping
convenience, and the path (not the body) is the more reliable source for it.**
`PATCH /deployments/{deploymentId}/products/{id}`'s `deploymentId` field is an IDOR-style scope
guard entity-service documents (verify the deployed product belongs to this deployment before
mutating it), not a way to relink the resource — but the frontend's own `PatchDeploymentProductRequest`
body never actually carries a `deploymentId` field, so trusting the body would leave the guard
permanently unset. `dto.BuildEntityUpdateDeployedProductRequest` always injects it from the URL's
`{deploymentId}` path segment instead, the same way project/deployment scoping is forced from the
path everywhere else in this backend (see "Project scoping via a `{id}` path parameter" below). Read
the entity-service doc comment on a field like this before deciding whether path-injection or
body-passthrough is the right source — don't pattern-match on field name alone (e.g. "any ID field"
or "any assignee-shaped field").

**"Exactly one" vs. "at least one" is per-entity, read entity-service's own doc comment.**
`PATCH /cases/{id}` requires *exactly one* of its primary fields (entity-service's doc comment says
so explicitly); `PATCH /change-requests/{id}` requires *at least one* (its doc comment says "at
least one must be provided"). Don't assume one pattern generalizes to the other — copying the wrong
validation produces a portal that's stricter or looser than the upstream contract, and CodeRabbit
caught exactly this mismatch once already (see the case-update fix in this backend's PR history).

Where entity-service defines many enum-like fields (change request category/priority/impact/type/
state/risk, call request state, etc.) as named Go string types with const blocks, this file's
convention is to flatten them to plain `string` in the mirrored struct (matching how `CaseView`
already treats `Severity`/`State` as plain strings) — skip re-declaring the const blocks unless a
specific value needs to be checked in Go code (e.g. `ChangeRequestApprovalDecisionRequest.Decision`
validation in the handler compares against literal `"approved"`/`"rejected"` strings, not enum
constants).

**All pagination responses use `totalRecords`. Do not introduce `total` on a paginated envelope.** The frontend's shared
`PaginationResponse` type (`apps/customer-portal/webapp/src/types/common.ts`) is
`{offset, limit, totalRecords}`, and the large majority of this backend's paginated responses were
renamed to match it during a full request/response type-alignment pass against the old Ballerina
backend and the live frontend (see git history for `fix/customer-portal-v2-align-response-types`).
The last three stragglers (`internal/dto/account.go`, `attachment.go`, `escalation.go`) were
renamed from `total` to `totalRecords` after the legacy key silently broke the case-detail
Attachments tab: `useGetCaseAttachments` destructures `totalRecords` with **no** array-length
fallback (unlike the calls and escalations panels, which fall back to `data.length` and so masked
the same drift), so `attachmentCount` stayed `undefined` and the tab rendered "Attachments (0)"
against a perfectly good 200 response.

`internal/dto/project_stats.go`'s `ResolvedCountBreakdown.total` is **not** part of this drift and
must keep its name — it is a stats breakdown (`{total, currentMonth, pastThirtyDays}`), not a
pagination envelope, and the frontend reads `total` there (`features/dashboard/types/charts.ts`).
Renaming it would break the dashboard charts.

New endpoints should default to `totalRecords`; verify against the specific frontend hook's decoded
field name before assuming (check `apps/customer-portal/webapp/src/api/` and
`src/features/*/api/`), and prefer a key-name assertion test (`internal/dto/case_display_labels_test.go`)
over trusting the struct tag by eye.

**Some routes nest a resource's own ID in the path purely for RESTful shape, not because the
handler needs it.** `PATCH /cases/{caseId}/call-requests/{id}` is the example: entity-service's
`UpdateCallRequest` is keyed on the call request's own `id` alone, so `caseId` is read from the URL
only to make the path match the frontend's nesting (`/cases/{caseId}/call-requests/{id}`) — the
handler never looks at it. Don't add a spurious "does this call request belong to this case" check
just because the path implies one; that authorization already happens for `POST` and `POST .../search`
on the same nested resource (`CaseID` is forced from the path there because entity-service's request
struct actually carries it), and a stray extra check on `PATCH` would just be dead weight.

## Adding a new endpoint

1. **Confirm the route exists on `cs-tools/entity-service`** — check `routes.go` and note whether
   it's Postgres-only, ServiceNow-only, or both (see "Which entity-service" above). If it doesn't
   exist, stop and add a comment instead of faking it.
2. **Entity types** (`internal/entity/types.go`) — add the request/response structs, copied field-
   for-field (name, type, `json` tag) from `entity-service/internal/domain/entity.go`. Don't guess
   — read the actual struct.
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

## Stored attachments (Azure Blob Storage, authorized by entity-service)

Work item, comment-image and deployment attachments are stored in Azure Blob Storage. This service holds the
Azure credentials and moves the bytes (`internal/handler/stored_attachments_blob.go`, `libs/azblobstore`);
entity-service never touches a file. It keeps the access check (row-level security), the size/type rules and the
storage key, and hands the key to this service on calls the browser cannot make
(`/attachments/upload/{id}/authorize`, `/attachments/locate`, `/attachments/inline/{id}/location`). **The key is
for this process only: it is never put in a response, a header or a log.** The handlers are
`internal/handler/stored_attachments.go` (start and delete, relayed) and `stored_attachments_blob.go` (bytes);
the entity-service calls are in `internal/entity/stored_attachments.go`.
They are the only attachment routes besides the two listings (`GET /cases/{id}/attachments`,
`GET /deployments/{deploymentId}/attachments`, which read entity-service's `POST /attachments/search`). There is no
base64 or ServiceNow attachment path: files go to Azure in chunks, for cases, deployments and comment images alike, and
a security report's files are uploaded FIRST, as drafts of the project (`POST /attachments/upload` with `type: "work_item"`
and `projectId`), and `POST /cases` names them in `attachmentIds` (entity-service checks and links them, and refuses a
security report with none); every other case is created first and its files are uploaded afterwards. `cmd/server/stored_attachment_routes_test.go` registers the routes on one mux, since Go's mux panics at
startup on an ambiguous pair.

| Route | Module / action | Does |
|---|---|---|
| `POST /attachments/upload` `{type, parentId \| projectId, name, contentType?, sizeBytes}` | create | relayed; only `attachmentId` and `maxBytes` come back. For `type: "comment"` exactly one of `parentId` (an existing work item) or `projectId` (a UUID; a draft description image uploaded before the case exists, linked at create) is required, else 400; a `work_item` upload may also carry `projectId` (a draft security report file, linked by `attachmentIds` on create; entity-service validates it); the body is forwarded untouched |
| `PUT /attachments/upload/{id}/chunks/{index}?type=` | create | authorize, then Put Block (<= 8 MiB, index within the size limit) |
| `GET /attachments/upload/{id}/chunks?type=` | create | the stored chunks, to resume |
| `POST /attachments/upload/{id}/confirm` `{type, chunks}` | create | authorize, commit, read the stored size, ask entity-service to confirm; a refusal (4xx but 401, 408, 409, 429) deletes the file |
| `GET /attachments/download/{id}/content?type=` | read | locate, then stream, single `Range` supported, always `attachment` + `application/octet-stream` |
| `GET /attachments/inline/{id}/content` | cases read | locate, then stream; only four image types are shown inline A description image still in the project's drafts folder comes back with `relocateTo`: the first read after its case exists copies the file to the work item's `inline_attachments` folder, calls entity-service `POST /attachments/inline/{id}/relocated`, then removes the draft copy (`relocateInlineImage`); on any failure the draft file is read instead and nothing is lost. |
| `POST /attachments/delete` `{type, id}` | create (the module's delete is admin only; entity-service enforces uploader-only) | locate, entity-service deletes the row (uploader only), then the file is removed best effort |

- **Entity-service decides who may see an attachment** (Postgres row-level security), so these handlers add no
  `authorizeAttachmentAccess`-style lookups. The only check here is the portal's module permission, which depends
  on the body's `type` (cases for `work_item`/`comment`, deployments for `deployment`), so it is made in the
  handler through `middleware.CheckPermission` (the body-aware twin of `RequirePermission`) instead of at
  registration. An unknown `type` is a 400 before anything is called.
- **Bodies are relayed as raw JSON** and entity-service validates them; the field is `type`, not `kind`.
- **Errors keep their status** (400/401/403/404/409/503 through `mapUpstreamError`); 429, which entity-service
  returns when a caller makes too many requests, is passed through by `mapStoredAttachmentError`.
- **Inline images are streamed, never buffered**, with one of the four image types or
  `application/octet-stream`, `nosniff`, a sandboxing `Content-Security-Policy`, `Content-Disposition: inline`
  and `Cache-Control: private, max-age=300`. The webapp uses the route as the `<img src>`: the session
  authenticates it and entity-service checks access on every load.

Config (all required at startup; the service exits if the container cannot be reached): `AZURE_STORAGE_ACCOUNT` and
`AZURE_STORAGE_CONTAINER`, plus how to sign in: **an Entra app (recommended)**,
`AZURE_TENANT_ID` + `AZURE_CLIENT_ID` + `AZURE_CLIENT_SECRET`, with the role "Storage Blob Data Contributor" on the
container only; or `AZURE_STORAGE_KEY` (the account's shared key, full control of the account); or
`AZURE_STORAGE_CONNECTION_STRING` (Azurite). Optional `AZURE_STORAGE_ENDPOINT` for Azurite. The secret and the key live in
the secret store, never in the repo or a log. With a container-scoped role the container must already exist: the backend only checks it is reachable at startup, and creates it only when `AZURE_STORAGE_CREATE_CONTAINER=true` (Azurite, development).
`libs/azblobstore` is a separate Go module, required by version (`libs/azblobstore/v0.1.0`). Not done yet: the job
that deletes orphan files (`POST /attachments/uploads/cleanup`, then `.../acknowledge`).

**Releasing `libs/azblobstore`:** a change to the library reaches this backend only through a version tag. Merge the
library change to `main`, tag a commit on `main` as `libs/azblobstore/vX.Y.Z` and push the tag, then run
`go get github.com/wso2-open-operations/cs-tools/libs/azblobstore@vX.Y.Z` and `go mod tidy` here and commit `go.mod`
and `go.sum`. `apps/csm-portal/backend` and `apps/customer-portal/backend` must move to the same version together. The
full steps are in `libs/azblobstore/README.md`, "Releasing a new version". Never move or delete a published tag.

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

## ServiceNow-to-CSM cutover flags

Flags named `CSM_MIGRATION_*` belong to the migration off ServiceNow onto the CSM database. They are **opt-in** — on only when the environment value is exactly `"true"` — and off in every environment until cutover day, which is a config change rather than a release. "Off" is stronger than "does nothing": the guarded block is never entered, so no client is built and no request leaves the process, and the portal's behaviour is bit-for-bit what it is today. Don't add one that defaults on, and don't fold one into an existing `!= "false"` killswitch, whose default is the opposite.

`CSM_MIGRATION_FIRST_ACCESS_ENABLED` (`UserHandler`) — after `GET /users/me` has written its response, calls entity-service `POST /users/me/memberships/register`, which completes onboarding for any membership of the caller still in state `INVITED`: it clears the contact's Salesforce "Locked Out" flag, sets the membership to `REGISTERED` and refreshes the CSM database. Three deliberate properties, all of them load-bearing:

- **It runs after the response.** `GetMe` writes the profile first and only then starts the call, on `context.WithoutCancel(r.Context())` with its own timeout, so it can neither delay the profile nor be killed when the request ends.
- **Its failure is a log line.** entity-service being down — or not registering the route at all, which is the normal state before cutover — must be invisible. The Salesforce event that follows an invitation reaches entity-service by its own path anyway, so nothing is lost.
- **It is a no-op for almost every call.** The profile is loaded on every page, but entity-service answers immediately for a caller with nothing `INVITED`, which is every caller after their first sign-in.

The portal deliberately does **not** write to Salesforce itself for this. entity-service already holds the Sales Entity client and the ingest, so the logic lives there and the portal stays free of Salesforce write credentials.

`CSM_MIGRATION_PORTAL_CONTACTS_ENABLED` (`ContactHandler`) — moves project contacts off the pre-cutover onboarding service: the contact list and the admin check read the CSM database, and the writes go to entity-service, which updates Postgres and Salesforce in one transaction. It is one flag on purpose: the admin check behind every write reads the same list, so the list and the writes must never point at different sources. The invite pre-check (`POST /projects/{id}/contacts/validate`) follows it too: on, it calls entity-service's dry run `POST /projects/{id}/contacts/validate` (same `InvitationValidator` as the invite, no writes) after `requireProjectAdmin`, and maps the verdict onto the unchanged webapp contract (200 + `isContactValid`, 409 with the fixed conflict message, 403/400 with entity-service's user-facing message; a failed check gets a generic message via `mapUpstreamError`).

- **Invite, role change and remove** each have both paths. Off, they take the pre-cutover path unchanged, so the rollback is this flag. The flag is ANDed with the entity client being non-nil, so a misconfiguration cannot select a path with no client behind it.
- **An INTERNAL-type user's own Admin contact has the customer-admin privileges on that project, whatever their global role; external users are unchanged.** `PATCH /projects/{id}` (AI and verification settings; `PatchProject`) and the registry-token admin powers (`RegistryHandler.isAdminFor`: service tokens, other users' tokens, all-token search/delete/regenerate) accept a global `customer_admin` (registry: also `partner_admin`) or, only when `GET /users/me` says `userType` is INTERNAL, the caller's own non-deactivated `ADMIN` contact row on that project (which also ties them to it). An external user without the global role is refused there, as before. A read-only account owner is an admin only through that Admin contact, never through a global role. Contact writes (`requireProjectAdmin`) are unchanged. The `PATCH` route uses `middleware.RequirePermissionOrDefer`: a caller holding `projects:update` is let through with the granted action recorded (`GrantedActionFromContext`), any other caller is let through unrecorded and `PatchProject` then requires the project Admin contact, so a route that defers must keep its handler check unconditional. On an Internal App Support project the global role never counts: only the project's own `ADMIN` does (the configured WSO2 `adminRole` still counts for the registry). If the project-contact read fails, `isAdminFor` falls back to non-admin (logged) so an owner can still list, delete or regenerate their own token; it never grants admin on an unknown answer.
- **Adding a user to an Internal App Support project takes the name from SCIM, not the form.** With portal contacts on, `POST /projects/{id}/contacts/validate` and `POST /projects/{id}/contacts` read the project's `subscriptionType` (one `GetProject`) after `requireProjectAdmin`, and only for `internal_app_support` call SCIM `SearchUserWithName` for the email. Validate answers `contactDetails` with the SCIM first and last name, so the webapp shows them read-only; create overwrites the body's names with the SCIM ones (never trusts the browser). No SCIM user, a missing first or last name (the webapp needs both), or a SCIM failure is a 400 with a fixed message, as in the CSM portal's Add User. entity-service then adds the person as REGISTERED at once, creating the user only if missing and keeping an existing user's stored name, and sends the same "added to the project" email as the CSM portal. Other project types are untouched and never call SCIM; if the project read fails it is logged and the add takes that same flow, so this check never blocks an add. `ContactHandler.WithIdentityLookup` wires it; unset, nothing changes. Only `SearchUserWithName` requests the SCIM `name` attribute; the plain `SearchUser` (profile and phone) is unchanged.
- **The portal authorizes every write itself.** entity-service only checks that the caller is an allow-listed internal client, so `requireProjectAdmin` refuses with `403` unless the caller is an admin by either signal and also has an active membership on the project being changed. The signals are the global account admin role (`customer_admin` or `partner_admin`, from `GET /users/me`) or the project-level `ADMIN` role on the caller's own, non-deactivated contact row in that project's list. On an Internal App Support project the global role does not count (one `GetProject` read of `subscriptionType`, made only when the caller holds it): only the project's own `ADMIN` does. The membership check is required in every case and is what ties an admin to a project, since `user_role` has no project column. The contact list keeps two separate flags: `isCsAdmin` is the project `ADMIN` role only and is the editable one (the webapp sends it back on edit), while `isAccountAdmin` is read-only and true when the contact row's `accountRoles` has an account admin role; it is never read on the write path. The Admin badge, `isCsAdmin || isAccountAdmin`, is for the UI to compose. Never add a write on this path without it. When this path is on, the route middleware for the five contact write routes (`middleware.RequireRolesOrDefer`, chosen in `registerContactRoutes` from `ContactHandler.PortalContactsEnabled()`) defers to that check, so a project-only admin reaches the handler; the internal-write-role gate still applies first. On the legacy path the routes keep `middleware.RequireRoles` and still require the account-level role.
- **Writes outlive the request.** Each entity-service write runs on `entityWriteContext`: the request's values without its cancellation, bounded by `entityWriteTimeout`. A closed tab or dropped connection must not abandon a write that has already reached Salesforce. When the invite outlasts the entity client's 25-second timeout, `CreateProjectContact` answers `202` with `status: PROCESSING` instead of an error, because entity-service keeps going and commits; the webapp keeps the row pending and refreshes the list. Role change, remove and resend still report a timeout as an error.
- **Resend invitation** (`POST /projects/{id}/contacts/{email}/resend-invitation`) exists only on the new path, so with the flag off it answers `404` rather than pretending to have resent anything.
- **Roles change vocabulary at the boundary.** The portal's wire contract is four booleans; entity-service takes the raw Salesforce `Role__c` labels. `internal/dto/membership_roles.go` is the only place the two meet, and its labels must equal entity-service's own constants exactly, because Salesforce matches the picklist by literal string.
- **The contact list is read from the CSM database too.** `GET /projects/{id}/contacts` calls entity-service `POST /projects/{id}/contacts/search`, paging through its 50-row limit, instead of the onboarding service's live Salesforce query. The database row has no integration-user flag, no split first and last name and no account block, so `dto.MapEntityProjectContact` splits the name at its first space, reports `isCsIntegrationUser` as false and omits the partner badge.

## Security

- **Never commit secrets** — `.env`, `Config.toml`, or any file with real credentials must never be
  staged.
- **No sensitive data in logs** — do not log request bodies, JWT payloads, or PII such as email/name. The opaque `userID` claim (`UserInfo.UserID`) is not PII and may be logged for correlation/support purposes, as every handler does today.
- **JWT is the only inbound auth mechanism** — every non-health endpoint must go through
  `middleware.Auth`, with exactly one exception: `GET /ws`, which cannot receive the
  `x-jwt-assertion` header at all and so validates its own token through the same
  `middleware.TokenValidator` instead (see "The AI chat agent"). It is still JWT-authenticated —
  do not add a second exception without the same browser-level justification.
- **Run gosec on every change** — `gosec -fmt=text ./...` must report 0 issues before opening a PR.

**An account owner's read-only session is refused here for writes entity-service never sees.** `entity.ViewAllReadOnly(ctx)` is set for an owner outside the staff groups; entity-service refuses their writes itself, but the registry token routes (create, delete, regenerate) and the product-consumption routes (license, usage import) are served by other upstreams, so those handlers call `refuseReadOnlyOwner` first (403). A new write handler that does not end in an entity-service write must do the same. An owner is read only only where they are not a contact: on a project they are an active contact of they act as a customer (and as that project's admin if they hold its `ADMIN` role), so the project-scoped writes (registry token create/delete/regenerate, license) use `refuseReadOnlyOwnerUnlessContact` with the project id, and contact writes already reach entity-service, which resolves them as a customer on their contact projects. `ImportDeploymentUsage` has no project id in the request, so it stays refused for every read-only owner. Their first-access registration (`RegisterInvitedMemberships`) drops the marker, as it is the caller's own record.
