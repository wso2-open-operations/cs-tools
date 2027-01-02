# Upstream services other than entity-service

Read when changing product catalogue visibility, or a route backed by the Updates service, SCIM, the AI chat agent (including `GET /ws`), the product-consumption service, the registry service, or the project-contact onboarding service.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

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
`handler.userIDTokenFromRequest` implements exactly that, reading only the subprotocol offer (no
request header is consulted).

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
  update role; same `adminEmail`-is-always-the-caller rule. **Deprecated**: the address in the URL
  path lands in gateway access logs. Replacements address the membership by its row id
  (`membershipId`, listed on every `GET /projects/{id}/contacts` row) and share the same inner
  handlers (`contactTarget` is the email or the id): `PATCH` and `DELETE
  /projects/{id}/memberships/{membershipId}` and `POST
  /projects/{id}/memberships/{membershipId}/resend-invitation` (replaces the `{email}/resend-invitation`
  route). They exist only on the database-backed path (`404` with the flag off) and call entity-service's
  matching row-id routes, which look the id up inside the project in the path (another project's id or an
  unknown one is `404`). No write rule here depends on the target's address, so the id path skips nothing;
  the caller checks are `requireProjectAdmin`, by the caller's own email.
  `middleware.Logger` redacts the address segment of the old routes in this service's own log.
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
