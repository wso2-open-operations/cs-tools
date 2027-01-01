# Audit log, reports, health endpoints and configuration flags

Read when changing the audit log routes, the MTTR report, subscription downloads, the health endpoints, record link base URL configuration, or the `CSM_MIGRATION_*` feature flags.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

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
