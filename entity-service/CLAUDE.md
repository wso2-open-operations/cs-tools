# Entity Service

Go HTTP server (`net/http`, standard library only) that owns all core CS-platform entities: users, accounts, projects, products, deployments, deployed products, cases, and case comments. It exposes a REST API consumed by portal BFFs and other internal services.

## How these instructions are organised

This file holds what applies to every change in this service: the architecture, how to build, test and run it, and the conventions for layering, errors, logging, authorization, migrations and tests. Feature and endpoint notes live in topic files under [`docs/agent-notes/`](docs/agent-notes/README.md). They are not loaded automatically. Before changing a feature, open the topic file the index at the end of this file names for it.

A code comment or document that cites a section of this file by title may mean a section that has moved: [`docs/agent-notes/README.md`](docs/agent-notes/README.md) lists where every section lives.

## Architecture

> PostgreSQL is the only data source; there is no `DATA_SOURCE` setting. Migration 0325 dropped the `sn_writeback_failures` table and the
> `sn_sys_id` columns on `customer_call` and `time_card`; `work_item_tag.sn_sys_id` remains because migrated tag rows carry a value there.

> **`cmd/` holds exactly one directory: `cmd/api`.** Never add a second
> `package main` there — Choreo's build picks this service's main package from
> `cmd/`, and a second directory fails the pipeline. It also drags dev-only
> code into everything `go build ./...`, `go vet` and gosec walk. Put one-off
> verification tooling in an env-var-guarded `TestServe*Harness` in
> `internal/server/`, or in `scripts/`, or keep it out of the repo.

Strict four-layer stack — no shortcuts across layers:

```
Handler → Service → Repository → PostgreSQL (pgx/v5)
```

All wiring happens explicitly in `internal/server/routes.go` (no DI framework). The dependency graph is built there: `NewRepository(db) → NewService(repo) → NewHandler(svc)`, collected in `routeDeps` (`routes_deps.go`), then registered on a `net/http.ServeMux` by one `register<Family>Routes` function per family (`routes_<family>.go`). The announcement registry, product repository mapping and audit log handlers are the exception: their registrars build them next to their routes.

Middleware chain wraps the mux: **CorrelationID → UserAgent → Recovery → Logger → UserIDToken → auth.Middleware → Timeout** (60 s per request by default, `REQUEST_TIMEOUT`; see [`docs/agent-notes/auth-and-access.md`](docs/agent-notes/auth-and-access.md) for what `auth.Middleware` does).

`CorrelationID` reads the `X-CSM-Correlation-ID` request header forwarded by the portal BFF, or generates a UUID v4 if absent. The ID is stored in the request context and echoed in the response header. All access log lines and panic logs include the correlation ID for end-to-end request tracing.

`Logger`'s access log line also carries `callerId` — the same Asgardeo user UUID `apps/csm-portal/backend`/`apps/customer-portal/backend` already log for the request that reached them (their `UserInfo.UserID`, the `userid` claim), decoded here from the `x-user-id-token` those BFFs forward — so one request can be traced across services by that one value, not just the correlation ID. Falls back to the client id from a pure machine-to-machine caller's own `x-jwt-assertion` token when there's no end user in the loop, or `-` when neither validated (no tokens presented, or a token that failed validation — its claims are never trusted or logged). This needs its own plumbing (`auth.IdentityHolder`, a mutable pointer `Logger` installs into the request context before `auth.Middleware` runs) rather than the simpler `auth.WithIdentity`/`IdentityFromContext` pair every handler/service already uses to read the caller's identity: `auth.Middleware` returns early with a 401 without ever calling `next.ServeHTTP` on an invalid token, so a value it only ever handed *forward* down the chain (the normal way `context.WithValue` works) would never reach `Logger`, which wraps it — and a rejected request must still show up in this access log. See `auth.IdentityHolder`'s own doc comment for the full reasoning.

`UserAgent` (`internal/middleware/useragent.go`) puts the caller's User-Agent in the context for the access log (`userAgent="..."`, last on the line) and the panic log. It is the portal backends' forwarded `X-CSM-User-Agent` (the end user's browser; their own requests carry a Go HTTP client User-Agent that says nothing about the person), else the request's own `User-Agent` (an integration calling directly), else `"-"`. **The value is caller-chosen text, so it is never trusted:** `SanitizeUserAgent` keeps only printable ASCII (every other byte, rune or invalid UTF-8 becomes `?`, which removes CR/LF, ESC, NUL and bidi/zero-width look-alikes) and cuts at 256 characters with a trailing `...`; the log line prints it with `%q`, so quotes and `status=200`-style text stay inside the field. A new log line that prints a header must do the same. It is logged in these two places only, not on every log line the way the correlation id is on the portal backends.

## Running locally

```bash
cp .env.example .env   # fill in DB_* vars
go run ./cmd/api/main.go
```

The server loads `.env` automatically on startup (silently ignored if absent). Port defaults to `8080`; override with `SERVER_PORT`.

## Build, test and lint

```bash
make build     # go build ./...
make test      # go test ./...
make lint      # go vet ./...
make migrate   # apply migrations/*.sql, see "Database migrations"
```

- Unit tests sit beside the code they cover. Service tests use a fake repository.
- Tests in `*_integration_test.go` files run against a real PostgreSQL with every migration applied. They are skipped unless `ENTITY_TEST_DATABASE_URL` is set, so a green `go test ./...` without it has not exercised the database. Set it and run the affected package before calling a repository change done.
- Run packages that share the test database one at a time (`go test -p 1 ./...`), as the pull request workflow does.
- Run `govulncheck ./...` before opening a pull request, see "Security".

## Environment variables

The full table, the connection pool settings and the startup validation rules are in [`docs/agent-notes/configuration-and-operations.md`](docs/agent-notes/configuration-and-operations.md). `.env.example` is the template. When adding a variable, update `internal/config/config.go`, `.env.example` and that table together.

## Authorization

The complete rules are in [`docs/agent-notes/auth-and-access.md`](docs/agent-notes/auth-and-access.md). Read it before adding a route or a query that returns account, project or case data. In short:

- Token validation (`auth.Middleware`) is always on. There is no configuration flag to disable it.
- An `x-user-id-token` that is present but invalid is a 401 on every route. It is never treated as "no token".
- What a caller may see is decided in this service by `AccessService`, next to the data, and the scope filter belongs in the query's `WHERE` clause.
- A project or case outside the caller's scope is a 404, the same as one that does not exist. It is never a 403.
- A new route that returns customer data must be wired to the same scoping.
- Several tables force row level security, driven by the caller identity set on the database session. Through `repository.Scoped`, a query with no identity on the context fails (`ErrNoCallerIdentity`); SQL sent any other way (the raw pool) gets **zero rows and no error** from those tables. Code with no request behind it (workers, drainers, startup jobs) must pass `repository.WithSystemIdentity(ctx)`.
- Test such queries as a `NOSUPERUSER NOBYPASSRLS` role. A superuser skips every policy, so a test run as `postgres` proves nothing about access.
- Staff who use the customer portal are scoped by the `x-scope-to-memberships` and `x-view-all-read-only` headers. Those rules are in the "Staff on the customer portal" item of [`docs/agent-notes/audit-log.md`](docs/agent-notes/audit-log.md#what-is-logged).

## Audit log

Tables are audited by database triggers. Before adding a table, changing the key or masked columns of an audited table, or writing a function that touches the audit tables, read "Rules for new code" in [`docs/agent-notes/audit-log.md`](docs/agent-notes/audit-log.md).

## Adding a new entity

Follow these steps in order:

1. **Domain types** (`internal/domain/<aggregate>.go`) — add request/response structs and any enums to the file of their aggregate (`case.go`, `incident.go`, ...)
2. **Repository** (`internal/repository/<entity>_repo.go`) — define the `<Entity>Repository` interface in the same file, then implement it against pgx; use parameterized queries only, never string-interpolate user-supplied values
3. **Service** (`internal/service/<entity>_service.go`) — implement the business logic (validation, pagination normalization); register the interface in `internal/service/interfaces.go`
4. **Handler** (`internal/handler/<entity>_handler.go`) — follow the handler pattern below
5. **Route** — wire repo → svc → handler in `internal/server/routes.go`, declare the handler in `routeDeps` (`routes_deps.go`) and set it in `NewRouter`'s `routeDeps` literal, then register routes in the matching `routes_<family>.go` using Go 1.22 method-prefixed patterns (e.g. `"POST /widgets/{id}/search"`). A new family file's `register<Family>Routes` must also be called from `NewRouter`, or its routes answer 404
6. **OpenAPI spec** (`openapi.yaml`) — document every new path; declare 400/404/500 responses on every endpoint

## Adding a new endpoint to an existing entity

1. Add the method to the repository interface and implement it
2. Add the method to the service interface (`interfaces.go`) and implement it in the service
3. Add the handler func
4. Register the route in its family's `routes_<family>.go` (`internal/server`)
5. Document in `openapi.yaml`

## Handler conventions

Every handler follows the same skeleton:

```go
func (h *WidgetHandler) CreateWidget(w http.ResponseWriter, r *http.Request) {
    var req domain.CreateWidgetRequest
    if !decodeRequest(w, r, &req) {   // enforces 1 MiB cap + unknown-field rejection
        return
    }
    result, err := h.svc.CreateWidget(r.Context(), req)
    if err != nil {
        writeServiceError(w, r, err)  // maps service errors to HTTP status codes
        return
    }
    w.Header().Set("Content-Type", "application/json")
    w.WriteHeader(http.StatusCreated)
    _ = json.NewEncoder(w).Encode(result)
}
```

- `decodeRequest` (in `internal/handler/decode.go`) enforces a 1 MiB body cap, rejects unknown fields, and rejects trailing data after the JSON object
- `writeServiceError` (same file) maps the `apierror` types to their statuses (see "Error types" below), a read-only view violation and `repository.ErrNoCallerIdentity` → 403, `context.DeadlineExceeded` → 408; a canceled request gets no response; everything else → 500
- Never write custom status mappings inline in a handler

## Service conventions

- Validate all input **before** hitting the repository; return `*apierror.ValidationError` for bad input
- UUID fields must be validated with `validateUUIDs()` (defined in the service package)
- Pagination: call `normalizePagination()` — it caps `limit` at 100 and sets defaults
- Use `validXxx` maps (e.g. `validCaseState`, `validCasePriority`) to validate enum fields; add a map entry whenever you add an enum constant
- Service methods must not import the `handler` or `repository` packages
- **Caller-supplied aliases for an enum field** (e.g. `caseTypeAliases` in `case_service.go`, resolving `"default_case"` to the canonical `"case"`) exist because a real, currently-in-production caller was built against a different value than this service's own canonical one — usually the raw ServiceNow wire value, from before this service introduced its own domain-level enum. Normalize via the alias map as the FIRST thing that happens to the value, before it reaches any `validXxx` map, or the Postgres repository/DB enum cast — every one of those must only ever see the canonical value, never the alias. Add a new alias here rather than either (a) teaching every downstream consumer about a second valid spelling, or (b) asking the caller to change, since the caller is an already-deployed frontend, not something this change can update in lockstep.

## Repository conventions

- Each entity gets one file; the `<Entity>Repository` interface lives at the top of the same file
- Use `pgx.ErrNoRows` to detect missing rows and return `*apierror.NotFoundError`
- Wrap unexpected errors with `fmt.Errorf("operation name: %w", err)` for traceability
- PostgreSQL enum casts are required for enum columns (e.g. `$1::case_state_enum`)
- For queries that need both a COUNT and a SELECT, run them concurrently with `errgroup` (see `SearchCases` and `SearchCaseComments` in `case_repo.go`)
- A search whose caller never shows a total sets `skipTotal` on its request (`domain.SearchCasesRequest`, `SearchIncidentsRequest`, `SearchChangeRequestsRequest`, `SearchProblemsRequest`, `SearchConversationsRequest`): the repository then skips the COUNT entirely and the response's `total` is `domain.TotalNotComputed` (-1), not a lower bound. Three paths ignore the flag and keep reporting a total: a case search with `groupBy` (bucket counts), `POST /announcements/registry/cases` (the number returned) and `POST /announcements/registry/rows` (the number of grouped rows), so a consumer treats -1 as "no total" and must not assume the reverse. Global search (the CSM portal's quick-nav palette) sends it; the COUNT costs as much as the page query and holds a second pool connection. The default is unchanged. Request bodies are decoded with `DisallowUnknownFields`, so a caller must not send `skipTotal` to a build that predates it (the portal webapp falls back to the plain search on a 400). `search_skip_total_integration_test.go` records the statements each repository sends to prove the COUNT is not run and the page is identical.

## Domain types

Types live in `internal/domain`, one file per aggregate; `entity.go` keeps only the types several aggregates share. Conventions:

- JSON field names use camelCase (`json:"fieldName"`)
- Request structs include only the fields a caller can supply; ID fields injected from path params use `json:"-"`
- Optional fields in request structs use pointer types (`*CasePriority`) so absent fields are distinguishable from zero values
- Response structs return the full entity row
- **Date/time field naming:** all timestamp fields in response structs must use the `On` suffix: `createdOn`, `updatedOn`, `closedOn`. Never use `At` (`createdAt`, `updatedAt`, `closedAt`). Domain-specific date fields that carry a business meaning (e.g. `startDate`, `endDate`, `activationDate`) keep the `Date` suffix. This applies to both Go struct field names and JSON tags.
- **Empty strings must never appear in responses where the value is absent.** Use pointer types (`*string`, `*EntityRef`, `*DeployedProductRef`, etc.) for any response field that may be absent, and leave them `nil` so they serialise as JSON `null`. Never assign an empty-string value to a non-pointer field as a stand-in for "not present". For optional sub-fields within a required struct (e.g. `UserRef.ID` when only the email is known), add `omitempty` to the JSON tag so they are omitted rather than serialised as `""`.
- **Request enum field naming:** enum fields in request structs use plain field names with no suffix — both in the Go struct field name and the JSON tag (e.g. `State \`json:"state"\``, `Priority \`json:"priority"\``, `Type \`json:"type"\``; arrays: `States \`json:"states"\``, `Priorities \`json:"priorities"\``). UUID ID fields use the `ID` / `IDs` suffix: `ProjectID \`json:"projectId"\`` / `ProjectIDs \`json:"projectIds"\`` (no `Key`). Response structs follow the same plain naming. When mapping to ServiceNow SN payload structs internally, field names in those private structs may use `Key` suffix where required by the Choreo API contract (e.g. `riskKey`, `stateKey`).
- **Enum fields in responses (search and detail):** always render enum-valued fields as plain nullable strings using `UPPER_SNAKE_CASE` domain enum values (e.g. `"priority": "HIGH"`, `"state": "IN_PROGRESS"`, `"category": "SECURITY"`). Never return raw labels (e.g. `"1 - High"`, `"In Progress"`) or `{id, label}` objects. If a stored value has no domain mapping, leave the field `nil` rather than falling back to the raw label.

## Error types (`internal/apierror`)

| Type                    | HTTP status | When to use                              |
|-------------------------|-------------|------------------------------------------|
| `*ValidationError`      | 400         | Invalid input supplied by the caller     |
| `*NotFoundError`        | 404         | Requested resource does not exist        |
| `*ServiceUnavailableError` | 503      | Downstream dependency temporarily down   |
| `*UnauthorizedError`    | 401         | Caller is not authenticated              |
| `*ForbiddenError`       | 403         | Authenticated but not permitted          |
| `*ConflictError`        | 409         | Conflicts with the resource's current state |
| `*GoneError`            | 410         | Removed on purpose                       |
| `*TooManyRequestsError` | 429         | Repeated inside a cooldown               |
| `*DownstreamError`      | 500         | Dependency refused and gave a caller-safe reason, which is returned |

`apierror.WriteJSON(w, status, msg)` writes `{"code": <status>, "message": "<msg>"}`.

**Machine-readable `errorCode`.** The `message` is wording for people and changes as it is improved, so a client must never branch on it. A refusal a client has to tell apart from the others of its status carries a stable `errorCode` string beside the message: `{"code": 409, "message": "...", "errorCode": "change_request_on_hold"}` (`apierror.ErrorResponse.ErrorCode`, written by `apierror.WriteJSONWithCode`; omitted when there is none, so an unnamed refusal's body is exactly what it always was). `*ConflictError`, `*ForbiddenError` and `*ValidationError` have a `Code` field (set where the refusal is raised, `Code: apierror.CodeChangeRequestOnHold`; `writeServiceError` writes it). Rules: **no database change** (it is attached in code, nothing is stored); the status and the message of the refusal are untouched by naming it; the constants live in `internal/apierror/codes.go`, are lower `snake_case`, are **only ever added to, never renamed or reused for another meaning** (`TestCodes_AreStableLowerSnakeCase` pins them), and the OpenAPI `ErrorResponse.errorCode` description lists them (deliberately not a closed enum, so a client treats a value it does not know as "no more specific than the status"). The customer portal's PATCH `/change-requests/{id}` (a customer's answer or proposed implementation time) and the approvals decision route name these:

The table of the `errorCode` values in use, with the refusal each one names and the tests that pin them, is in [`docs/agent-notes/error-codes.md`](docs/agent-notes/error-codes.md). Add a row there when adding a code.

**Never put `pgErr.Detail` verbatim in a `ValidationError.Msg`.** `writeServiceError`'s own comment states a `ValidationError`'s message is always safe to return to the caller as-is, but a Postgres foreign-key violation's `Detail` field quotes the real table and column name (e.g. `` Key (assigned_to_id)=(...) is not present in table "user". ``) — handing an API caller schema internals. When a `23503` can be attributed to a specific request field (e.g. via `pgErr.ConstraintName`, since none of this schema's inline `REFERENCES` get an explicit `CONSTRAINT` name, so Postgres's default `<table>_<column>_fkey` naming applies), name that field instead. See `change_request_repo.go`'s `changeRequestPatchFKField` map for the pattern. Several older `23503` handlers elsewhere in `internal/repository/` (`case_repo.go`, `time_card_repo.go`) still return `pgErr.Detail` this way — a known pre-existing gap, not newly introduced, and not yet fixed.

## Database migrations

The full rules, with the history behind them, are in [`docs/agent-notes/migrations-and-schema.md`](docs/agent-notes/migrations-and-schema.md). Read it before writing any migration. In short:

- Migrations are plain SQL files in `migrations/`, named `NNNN_<description>.sql` with a 4-digit number. One file per migration, forward only, no rollback file. Undoing a change is a new migration.
- Statements use `IF NOT EXISTS` and `IF EXISTS` guards so a file is safe to run again. A file carries no tracking statement: `make migrate` records it.
- Row-level security policies and their helper functions go in a separate 6-digit track, `1NNNNN_*.sql`, which runs after every 4-digit file. Take the next number in that track, not the next 4-digit number.
- The database is shared with `operations/csm-sync-service`. For a shared table, check that service's `migrations/` for the next free number first. Rebase onto the target branch before opening a migration pull request, because two branches can pick the same number without a merge conflict.
- Copy the SQL of a mirrored file, never its license header. Every migration here opens with the Apache 2.0 header.
- `ALTER TYPE ... ADD VALUE` is the only statement in its file. Files are applied with autocommit, never inside one wrapping transaction.

The runner adds no transaction, so a file that must apply all or nothing writes its own `BEGIN;` and `COMMIT;`. Apply migrations in order before starting the service: `make migrate` does this (PostgreSQL 18 or newer).

Key conventions enforced at the DB level:
- Primary keys are `UUID DEFAULT uuidv7()` (migration 0179 moved the existing defaults)
- Human-readable IDs (e.g. `CASE-001`, `WSO2-001`) are generated from dedicated sequences via column defaults
- Enum types (e.g. `case_state_enum`, `case_priority_enum`) enforce valid values at the DB level; Go enum validation in the service layer is an additional guard
- Triggers enforce relational constraints that foreign keys alone cannot express (e.g. deployment must belong to the same project as the case)
- **Table names are always singular** (`case`, `user`, `comment`, `product_vulnerability`, `case_attachment`, ...), never plural (`cases`, `users`, `case_attachments`). A plural name (`case_attachments`) has been introduced by mistake before and had to be renamed later — check this before adding a new `CREATE TABLE`. **Existing plural tables keep their names** (`announcement_requests`, `announcement_request_deliveries`, `announcement_request_updates`, `cloud_status_events`, `event_publish_failures`, `outage_notifications`, `sn_writeback_failures`): the rule is for new tables. Migrations and Go code address these by their names, so a rename is a migration of its own, never a side effect, and a migration that declares one again must use the existing name. `0351_cloud_status_events_table.sql` therefore creates `cloud_status_events` under the plural name 000086 gave it, which 0213 and `cloud_status_repo.go` use.
- **Timestamp columns always use the `_on` suffix** (`created_on`, `updated_on`, `resolved_on`, `started_on`, `due_on`, ...), never `_at` (`created_at`, `updated_at`). This mirrors the JSON `On`-suffix convention under "Domain types" above — the DB column and the wire field should read the same way. Several migrations (`alert_incident_mapping`, `event_publish_failures`, the now-removed `sla_clocks`, `case_attachment`, `scheduled_task_run`, `sn_writeback_failures`, `announcement_requests`) used `_at` before being fixed — check this before adding a new `TIMESTAMPTZ` column.

## OpenAPI spec

`openapi.yaml` is the source of truth for the API contract.

- Error responses reference `$ref: '#/components/schemas/ErrorResponse'`
- Path parameters that accept UUIDs must declare `format: uuid`
- Every writable endpoint (POST, PATCH) needs 400 and 404 responses in addition to the success response
- Schema names should match the Go domain type names (e.g. `CreateCaseRequest`, `Case`)

## Pagination response conventions

All search responses must use `total` (not `totalRecords`) as the JSON field name for the count of matched records. This applies to every `SearchXxxResponse` struct in `internal/domain`.

## Security

- Never commit secrets — use environment variables; `.env` is git-ignored
- Never log request bodies, passwords, or tokens; log only IDs and sanitised error summaries
- All SQL uses parameterized queries; never interpolate user input into query strings
- Validate and reject unexpected input at the handler boundary before it reaches the service or repository
- **Running gosec** — this module's `go.mod` floor is newer than the Go bundled in
  `securego/gosec:latest`, and that image sets `GOTOOLCHAIN=local`, so the scan
  silently loads **zero files** and reports `Issues: 0` — a pass that examined
  nothing. Pass `GOTOOLCHAIN=auto` and check the `Files:` count is non-zero:

  ```bash
  docker run --rm -v "$PWD":/src -v gomod:/go/pkg/mod -w /src \
    -e GOTOOLCHAIN=auto securego/gosec:latest -fmt=text ./...
  ```

- **Security fixes in PRs** — when a change is made to fix a security issue (gosec findings, input sanitization, etc.), do not mention it in the PR title or description; describe the change in neutral functional terms only
- **Run govulncheck on every change** — `govulncheck ./...` (install once: `go install golang.org/x/vuln/cmd/govulncheck@latest`) must report no vulnerabilities before opening a PR. Most findings here are Go standard-library CVEs tied to the toolchain patch version pinned in `go.mod`'s `go` directive — bump it to the latest `1.26.x` patch (and run `go mod tidy` so the toolchain download matches) rather than working around the symptom. A finding in a third-party module (e.g. `golang.org/x/text`, pulled in transitively via `pgx`) is fixed with `go get <module>@<fixed-version>`

## Topic files

Each line is a file and when to read it. The section-by-section map is in [`docs/agent-notes/README.md`](docs/agent-notes/README.md).

- [`docs/agent-notes/team-schedule-and-alerts.md`](docs/agent-notes/team-schedule-and-alerts.md): read when working on the team schedule, responder slots, public holidays, SME leads, call alert stops or chains, or Case Alerts group routes.
- [`docs/agent-notes/notifications-events-and-announcements.md`](docs/agent-notes/notifications-events-and-announcements.md): read when publishing or changing events, case emails, allocation events, announcements, the announcement registry or portal banners. The case and incident publisher details are in `membership-registration.md`.
- [`docs/agent-notes/audit-log.md`](docs/agent-notes/audit-log.md): read when adding a table, changing audited columns, touching the audit triggers or functions, or operating audit retention.
- [`docs/agent-notes/configuration-and-operations.md`](docs/agent-notes/configuration-and-operations.md): read when adding or reading an environment variable, tuning the connection pool, or touching health probes, the user cache or scheduled task runs.
- [`docs/agent-notes/incidents-problems-and-outages.md`](docs/agent-notes/incidents-problems-and-outages.md): read when working on incidents, problems, incident tasks, conversations, outages, incident reports or work state on non-case types.
- [`docs/agent-notes/reports-and-dashboards.md`](docs/agent-notes/reports-and-dashboards.md): read when changing a report endpoint, a dashboard aggregate or saved custom dashboards.
- [`docs/agent-notes/accounts-and-projects.md`](docs/agent-notes/accounts-and-projects.md): read when changing account or project reads, writes, counts, closure state, the account AI tool setting or internal accounts and projects.
- [`docs/agent-notes/salesforce-ingest.md`](docs/agent-notes/salesforce-ingest.md): read when touching any Salesforce ingest path (accounts, projects, opportunities, memberships, partners), the ingest ledger or its retry job.
- [`docs/agent-notes/membership-registration.md`](docs/agent-notes/membership-registration.md): read when changing `POST /users/me/memberships/register` or the registration rules behind it. It also holds the case and incident event publishers (payloads, deployment order) and the time card billability recompute, so read it when changing those too.
- [`docs/agent-notes/membership-writes.md`](docs/agent-notes/membership-writes.md): read when changing portal-driven membership writes, their ordering, deferred writes or project and account roles.
- [`docs/agent-notes/attachments.md`](docs/agent-notes/attachments.md): read when changing attachment storage, upload, download or metadata.
- [`docs/agent-notes/sla-status.md`](docs/agent-notes/sla-status.md): read when changing SLA status reads, `GET /sla-duration-policy`, service offerings or task SLAs.
- [`docs/agent-notes/sla-clock-engine.md`](docs/agent-notes/sla-clock-engine.md): read when changing how SLA clocks start, pause, resume, breach or complete.
- [`docs/agent-notes/sla-clock-engine-historical.md`](docs/agent-notes/sla-clock-engine-historical.md): read when you need the history of the earlier SLA clock design to understand old data or old code paths.
- [`docs/agent-notes/case-closure-and-reopen.md`](docs/agent-notes/case-closure-and-reopen.md): read when changing case closure, auto-closure, the auto-closure hold, or the ACP reopen that puts a suspended project back to Open.
- [`docs/agent-notes/case-updates-and-states.md`](docs/agent-notes/case-updates-and-states.md): read when changing `PATCH /cases/{id}`, case state transitions, type transfer, de-escalation, escalation tables or log collection.
- [`docs/agent-notes/case-creation-and-detail.md`](docs/agent-notes/case-creation-and-detail.md): read when changing case creation, case numbers, case detail reads, case-like work item types, feedback or conversation links. It also holds how `GetMe` returns roles and groups, and the group and team filters of `POST /users/search`.
- [`docs/agent-notes/case-search.md`](docs/agent-notes/case-search.md): read when changing case search filters, counts, grouping or excluded fields.
- [`docs/agent-notes/comments-vulnerabilities-and-time-cards.md`](docs/agent-notes/comments-vulnerabilities-and-time-cards.md): read when working on comments, product vulnerabilities or time cards, including the time card aggregate. The time card billability rules are in `membership-registration.md`.
- [`docs/agent-notes/tags-watchers-contacts.md`](docs/agent-notes/tags-watchers-contacts.md): read when working on case tags, the watch list, account or project contacts, or user roles. The time card billability rule behind the `"patch"` tag is in `membership-registration.md`.
- [`docs/agent-notes/change-requests-overview.md`](docs/agent-notes/change-requests-overview.md): read when starting any change request work: tags, approval tables, customer project and deployments, assignment group, change model and activity.
- [`docs/agent-notes/change-requests-approval-flow.md`](docs/agent-notes/change-requests-approval-flow.md): read when changing how a change request moves through approvals for each change type, including emergency changes.
- [`docs/agent-notes/change-requests-approval-stages.md`](docs/agent-notes/change-requests-approval-stages.md): read when changing approval stages, eligible approvers, approval groups, or the Customer Approval and Customer Review steps.
- [`docs/agent-notes/change-requests-customer-lock-and-visibility.md`](docs/agent-notes/change-requests-customer-lock-and-visibility.md): read when changing what stays editable after approval is requested, the read-only approved state, or what a customer can see.
- [`docs/agent-notes/change-requests-proposed-time.md`](docs/agent-notes/change-requests-proposed-time.md): read when changing how a customer proposes a new implementation time and how staff respond.
- [`docs/agent-notes/change-requests-customer-answers-part-1.md`](docs/agent-notes/change-requests-customer-answers-part-1.md): read when changing customer answers sent through PATCH, the Assess and Authorize checkpoints or approver provisioning.
- [`docs/agent-notes/change-requests-customer-answers-part-2.md`](docs/agent-notes/change-requests-customer-answers-part-2.md): read when changing the Review checkpoint, forward moves, creation state, rejection cascades, linking or customer outcome flags.
- [`docs/agent-notes/migrations-and-schema.md`](docs/agent-notes/migrations-and-schema.md): read when writing any migration: numbering, the row-level security track, mirroring rules, table naming history and staging schema drift.
- [`docs/agent-notes/deployments-and-products.md`](docs/agent-notes/deployments-and-products.md): read when changing deployments, deployed products, the product catalogue or air-gapped deployments.
- [`docs/agent-notes/usage-tracking.md`](docs/agent-notes/usage-tracking.md): read when working on instances, usage summaries or telemetry ingestion.
- [`docs/agent-notes/services-catalog-and-reference-data.md`](docs/agent-notes/services-catalog-and-reference-data.md): read when working on IT services, call requests, the service-request catalog, skills or the metadata endpoints.
- [`docs/agent-notes/users.md`](docs/agent-notes/users.md): read when changing user search, user reads, user creation, activation, the internal flag or `/users/me`.
- [`docs/agent-notes/auth-and-access.md`](docs/agent-notes/auth-and-access.md): read when adding a route, reading tenant data, or changing token validation, caller identity or access scoping.
- [`docs/agent-notes/knowledge-base.md`](docs/agent-notes/knowledge-base.md): read when changing knowledge base article search, history or the public flag.
- [`docs/agent-notes/plg.md`](docs/agent-notes/plg.md): read when working on the `/plg/*` endpoints.
- [`docs/agent-notes/error-codes.md`](docs/agent-notes/error-codes.md): read when adding or reading a machine-readable `errorCode`.
