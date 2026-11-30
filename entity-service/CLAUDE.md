# Entity Service

Go HTTP server (`net/http`, standard library only) that owns all core CS-platform entities: users, accounts, projects, products, deployments, deployed products, cases, and case comments. It exposes a REST API consumed by portal BFFs and other internal services.

## Architecture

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

All wiring happens explicitly in `internal/server/routes.go` (no DI framework). The full dependency graph is built there: `NewRepository(db) → NewService(repo) → NewHandler(svc)`, then registered on a `net/http.ServeMux`.

Middleware chain wraps the mux: **CorrelationID → Recovery → Logger → UserIDToken → auth.Middleware → Timeout** (10 s per request; `auth.Middleware` was missing from this list before — see "Token validation and caller-scoped access" below for what it does).

`CorrelationID` reads the `X-CSM-Correlation-ID` request header forwarded by the portal BFF, or generates a UUID v4 if absent. The ID is stored in the request context and echoed in the response header. All access log lines and panic logs include the correlation ID for end-to-end request tracing.

`Logger`'s access log line also carries `callerId` — the same Asgardeo user UUID `apps/csm-portal/backend`/`apps/customer-portal/backend-v2` already log for the request that reached them (their `UserInfo.UserID`, the `userid` claim), decoded here from the `x-user-id-token` those BFFs forward — so one request can be traced across services by that one value, not just the correlation ID. Falls back to the client id from a pure machine-to-machine caller's own `x-jwt-assertion` token when there's no end user in the loop, or `-` when neither validated (no tokens presented, or a token that failed validation — its claims are never trusted or logged). This needs its own plumbing (`auth.IdentityHolder`, a mutable pointer `Logger` installs into the request context before `auth.Middleware` runs) rather than the simpler `auth.WithIdentity`/`IdentityFromContext` pair every handler/service already uses to read the caller's identity: `auth.Middleware` returns early with a 401 without ever calling `next.ServeHTTP` on an invalid token, so a value it only ever handed *forward* down the chain (the normal way `context.WithValue` works) would never reach `Logger`, which wraps it — and a rejected request must still show up in this access log. See `auth.IdentityHolder`'s own doc comment for the full reasoning.

## Running locally

```bash
cp .env.example .env   # fill in DB_* vars
go run ./cmd/api/main.go
```

The server loads `.env` automatically on startup (silently ignored if absent). Port defaults to `8080`; override with `SERVER_PORT`.

## Environment variables

| Variable      | Required | Default | Purpose                   |
|---------------|----------|---------|---------------------------|
| `DB_HOST`     | no       | `localhost` | PostgreSQL hostname    |
| `DB_PORT`     | no       | `5432`  | PostgreSQL port            |
| `DB_USER`     | yes*     | —       | Database user              |
| `DB_PASSWORD` | yes*     | —       | Database password          |
| `DB_NAME`     | yes*     | —       | Database name              |
| `DB_SSLMODE`  | no       | —       | `disable` or `require`    |
| `DB_SCHEMA`   | no       | `DB_USER,public` | Pins the connection's `search_path` (`DSN`'s `options=-c search_path=...`), same purpose as `operations/csm-sync-service`'s own `DB_SCHEMA` — see that config's `withSchema`. The fallback makes explicit what Postgres' own default `search_path` (`"$user", public`) would already do implicitly — `public` must survive it, since every deployment's tables live there today (unqualified migrations). An explicit value is used verbatim, with no `public` appended |
| `DB_POOL_MAX_CONNS` | no | `20` | pgxpool max open connections (see "Connection pool settings" below) |
| `DB_POOL_MIN_CONNS` | no | `2` | pgxpool connections kept warm when idle; `0` is a valid, accepted value |
| `DB_POOL_MAX_CONN_LIFETIME` | no | `30m` | pgxpool connection rotation interval |
| `DB_POOL_MAX_CONN_IDLE_TIME` | no | `5m` | pgxpool idle-connection release interval |
| `SERVER_PORT` | no       | `8080`  | Main API listen port       |
| `HEALTH_PORT` | no       | `8081`  | Health probe listen port; `Validate` rejects it being equal to `SERVER_PORT` (see "Health probes" below) |
| `SERVER_READ_TIMEOUT` | no | `60s` | Main API server read timeout (Go duration, e.g. `60s`); must be > 0 |
| `SERVER_WRITE_TIMEOUT` | no | `60s` | Main API server write timeout; must be > 0 |
| `REQUEST_TIMEOUT` | no | `60s` | Per-request context timeout; must be > 0 |
| `UPSTREAM_CLIENT_TIMEOUT` | no | `60s` | Data-source HTTP client timeout; must be > 0 |
| `EVENT_HUB_BROKER` | no | — | Kafka-compatible bootstrap address; feature-gates `EventPublisherService` (see "Event Hub publishing" below) |
| `EVENT_HUB_CONNECTION_STRING` | no* | — | Event Hub namespace Shared Access Policy connection string. *Required once `EVENT_HUB_BROKER` is set |
| `EVENT_HUB_TOPIC` | no* | — | Event Hub (Kafka topic) name. *Required once `EVENT_HUB_BROKER` is set |
| `EVENT_PUBLISHING_ENABLED` | no | `false` | Must be `"true"` for `EventPublisherService` to actually get constructed, even with `EVENT_HUB_BROKER` fully configured — a separate safe-by-default kill switch |
| `CUSTOMER_ROLES` | no | — | Comma-separated ServiceNow role names whose presence on a case comment's resolved author marks a customer reply, `DATA_SOURCE=servicenow` only; the Postgres data sources decide this from the caller's identity instead — see "Customer-reply state transition" below |
| `SALES_ENTITY_BASE_URL` | no* | — | REST `sales/sales-entity-service` base URL (not GraphQL `sales/entity-graphql-service`). *Required once any `SALES_ENTITY_*` var is set |
| `SALES_ENTITY_TOKEN_URL` | no* | — | OAuth2 token endpoint (client_credentials grant) |
| `SALES_ENTITY_CLIENT_ID` | no* | — | Choreo connection client id |
| `SALES_ENTITY_CLIENT_SECRET` | no* | — | Choreo connection client secret |
| `SALES_ENTITY_SCOPES` | no | — | Optional space-separated OAuth2 scopes for REST `sales/sales-entity-service` |
| `ATTACHMENT_MAX_MB` | no | 10 | Largest uploaded file, in megabytes (1 MB = 1 MiB; a decimal is allowed). Provisional. An unparseable, non-positive or above-100 value falls back to the default (hard ceiling 100 MB). The older `ATTACHMENT_MAX_BYTES` (bytes) still works when the MB one is unset |
| `INLINE_IMAGES_TOTAL_MAX_MB` | no | 1 | Total size of all images in ONE comment or description, in megabytes (at most 5 images, `service.MaxInlineImagesPerContent`); one image can be at most that big too, there is no separate per-image setting. Same fallback rule, hard ceiling 25 MB; the older `INLINE_IMAGES_TOTAL_MAX_BYTES` still works |
| `CSM_MIGRATION_MEMBERSHIP_REGISTRATION_ENABLED` | no | `false` | Must be `"true"` for `POST /users/me/memberships/register` to be registered at all (see "Membership registration" below). Off = the route 404s and nothing on that path can write to Salesforce |
| `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED` | no | `false` | Must be `"true"` for `POST /salesforce/events` to act on `Project_Contact__c`/`Contact` envelopes, the Contact writer included (see "Salesforce membership ingest" and "The Contact writer" below). The Account branch is unaffected |
| `CSM_MIGRATION_SALESFORCE_ACCOUNT_INGEST_ENABLED` | no | `false` | Must be `"true"` for `POST /salesforce/events` to act on `Account` envelopes; off, they are acknowledged and ignored. Keep it off while the ServiceNow sync still writes `account`. The upsert resolves the row by `sf_id` (not unique since migration 0095), then links a same-`number` row with no `sf_id`, then inserts; a value Salesforce sends empty clears its column; see "Salesforce Account ingest" for the full column set |
| `CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED` | no | `false` | Must be `"true"` for `POST /salesforce/events` to act on `Opportunity` envelopes (`sf_opportunity` plus its `sf_opportunity_product` line items, see "Salesforce Opportunity ingest" below) and `Linked_Opportunity__c`, `Invoice__c` and standalone `OpportunityLineItem` envelopes (`sf_opportunity_link`, `sf_invoice`, `sf_opportunity_product`); off, they are acknowledged and ignored. Keep it off while csm-sync-service still copies these tables from ServiceNow: the two writers use different row ids and `sf_id` is not unique, so both on means duplicate rows |
| `CSM_MIGRATION_SALESFORCE_PROJECT_INGEST_ENABLED` | no | `false` | Must be `"true"` for `POST /salesforce/events` to act on `Project__c` envelopes (see "Salesforce Project ingest" below); off, they are acknowledged and ignored. Update-only unless the insert switch is on too |
| `CSM_MIGRATION_SALESFORCE_PROJECT_INSERT_ENABLED` | no | `false` | With the project flag on, lets the Project ingest and `EnsureProject` insert projects CSM does not have. Keep it off while csm-sync-service still inserts `project` rows (different id schemes and a UNIQUE `key`: its insert would fail forever); turn it on at cutover |
| `CSM_MIGRATION_SALESFORCE_PARTNER_INGEST_ENABLED` | no | `false` | Must be `"true"` for the partner-link refresh (`account_relationship` "Is Partner Of" / "Is Customer Of") to run after Account events and partner-contact membership events, and for `POST /salesforce/accounts/{sfId}/refresh-partners` to be registered (see "Salesforce partner relationships" below). Keep it off while csm-sync-service still copies `account_relationship` from ServiceNow |
| `CSM_ACP_REOPEN_ENABLED` | no | `false` | Must be `"true"` for the ACP reopen check to run after `Project__c` / `Invoice__c` events (see "ACP reopen" below). Also needs a pool and the `SALES_ENTITY_*` client. Independent of the ingest flags |
| `CSM_ACP_REOPEN_DRY_RUN` | no | `true` | The reopen check decides and logs `acp reopen: dry run, would reopen`, and writes nothing. Only an explicit `false` turns it off; an unparseable value keeps it on |
| `CSM_ACP_REOPEN_TEST_PROJECT_SF_ID` | no | — | When set, the reopen check acts on this one Salesforce project only (15- or 18-character id). For staging tests |
| `ACP_INTERNAL_EMAIL_DOMAINS` | no | `@wso2.com` | Comma-separated domains the "Back to Open state" notice may go to. Each must start with `@` (it is matched as a suffix, so `wso2.com` would admit `someone@notwso2.com`); `Validate` refuses anything else. Add a domain here, not in code, when internal addresses move to another one |
| `ACP_REACTIVATION_POLL_INTERVAL` | no | `5s` | How often `ProjectReactivationDrainer` looks for queued "Back to Open state" notices. Its own setting, so tuning `INCIDENT_REPORT_POLL_INTERVAL` never changes it |
| `CSM_AUDIT_LOG_ENABLED` | no | `false` | Registers `POST /audit-log/maintenance`, the audit log's upkeep (see "Audit log maintenance" below). Off = the route is not registered and answers 404, and nothing runs. Parsed as a boolean; an unparseable value keeps it off, with a warning. Turn it on only once migration `0295` is applied and the database role has `EXECUTE` on the audit functions, then turn on csm-scheduled-tasks' `AUDIT_LOG_MAINTENANCE_ENABLED` |
| `CSM_AUDIT_LOG_MONTHS_AHEAD` | no | `3` | Months past the current one that get an audit log partition when `POST /audit-log/maintenance` runs (see "Audit log maintenance" below). Must be 2 to 24: below 2 the log's own health check reports a problem every day. Any other value falls back to 3, with a warning naming it |
| `CSM_AUDIT_LOG_RETENTION_MONTHS` | no | `18` | How long audit rows are kept. Each weekly `POST /audit-log/maintenance` run deletes (detaches and drops) the monthly partitions that ended at least this many months ago; nothing is archived. Must be 12 to 120: the floor stops a typo from deleting recent history. Any other value falls back to 18, with a warning naming it |
| `SALESFORCE_INGEST_RETRY_INTERVAL` | no | `5m` | How often the Salesforce ingest retry worker re-runs memberships whose DATABASE step FAILED because their project or account was not in CSM yet, and how old such a failure must be before it is re-run (see "Salesforce ingest ledger and the delayed-retry job" below). `0` disables the job, and so does an unparseable or negative value (logged as a warning; it fails closed rather than falling back to `5m`). Only runs when `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED=true` |
| `CSM_MIGRATION_PORTAL_WRITES_ENABLED` | no | `false` | Must be `"true"` to register the four portal-driven membership write routes under `/projects/{id}/contacts` (see "Portal-driven membership writes" below). Also needs `DATA_SOURCE=postgres`, a pool, and the full `SALES_ENTITY_*` set (`Config.HasPortalMembershipWrites`). Off means the routes are **not registered at all**, not 403 |
| `SALESFORCE_DEFERRED_WRITES_ENABLED` | no | `false` | Must be `"true"` to let a portal invitation survive a sales-entity-service outage: the rows commit with NULL `sf_id`, a `salesforce_write_request` row is recorded, and `salesforce.membership_write.requested` is published for this service's own consumer to finish (see "Deferred Salesforce writes" under "Portal-driven membership writes"). Also needs `HasPortalMembershipWrites` and `EVENT_HUB_BROKER` + `EVENT_PUBLISHING_ENABLED=true`; without them it is logged and stays off. Off = an outage fails the invitation with 503 as before |
| `SALESFORCE_WRITE_EVENT_HUB_TOPIC` | no | `salesforce-writes` | Topic the deferred-write **commands** are published to, consumed by sales-entity-service (digiops-sales, `membershipwrite`). The Event Hub must exist or every deferred invitation's publish fails (recorded in `event_publish_failures`, the request stays unpublished) |
| `SALESFORCE_WRITE_RESULTS_TOPIC` / `SALESFORCE_WRITE_RESULTS_DLQ_TOPIC` | no | `salesforce-write-results` / `…-dlq` | Topics sales-entity-service **answers** on (`salesforce.membership_write.completed` / `.failed`) and this service's dead-letter copy of them. Both must exist |
| `SALESFORCE_WRITE_RESULTS_CONSUMER_GROUP` / `…_DLQ_CONSUMER_GROUP` | no | `entity-service-salesforce-write-results` / `…-dlq` | This service's consumer groups on the two results topics. Never shared with another component |
| `SALESFORCE_WRITE_RESULTS_RETRY_ATTEMPTS` / `…_RETRY_DELAY` | no | `3` / `2s` | Main results tier: attempts and fixed pause, then dead-letter. A result's handling waits on Sales Entity's REST reads and this database only; the **Salesforce** retry policy lives in sales-entity-service |
| `SALESFORCE_WRITE_RESULTS_DLQ_RETRY_ATTEMPTS` / `…_DLQ_RETRY_DELAY` / `…_DLQ_RETRY_MAX_DELAY` | no | `10` / `30s` / `15m` | Dead-letter results tier: exponential, capped. On its last attempt the request is marked FAILED naming the Salesforce ids it could not stamp (the Salesforce echo still stamps them) |
| `CSM_MIGRATION_CUSTOMER_ENGAGEMENT_INGEST_ENABLED` | no | `false` | Registers `POST /customer-engagements/allocation-events` (Postgres-authoritative only); see "Allocation events" below |
| `CUSTOMER_ENGAGEMENT_FIREFIGHTING_TYPE_ID` | no | — | ServiceNow sys_id written as `engagement_type_id` on firefighting engagements created by allocation events. Unset skips creating them |
| `REDIS_URL` | no | — | `rediss://:<key>@<host>:<port>` (TLS, Azure Managed Redis); wins over `REDIS_ADDR`. Turns on the user cache (see "User cache (Redis)" below). `Validate` requires a `redis`/`rediss` scheme and a host, and never echoes the URL |
| `REDIS_ADDR` / `REDIS_PASSWORD` | no | — | Plain, non-TLS Redis for local runs. Either this or `REDIS_URL` makes `Config.HasRedis` true |
| `USER_CACHE_TTL` | no | `10m` | Backstop lifetime of a cached user; an unparseable or non-positive value falls back to `10m` |
| `PRODUCT_VULNERABILITY_META_CACHE_TTL` | no | `24h` | Backstop lifetime of the cached product/version options of `GET /products/vulnerabilities/meta`; deleted on a successful vulnerability sync; unparseable or non-positive falls back to `24h` |
| `INCIDENT_EXTRA_ASSIGNMENT_GROUP_IDS` | no | — | Comma-separated `"group"` UUIDs an incident may be created in although they support no service (e.g. the security operations group). Trimmed, empty entries ignored; a non-UUID entry refuses to start. Joins the incident-assignable set (create check + `supportGroupsOnly` picker); never case-alert route options. See "Incident assignment group on create" |
| `INCIDENT_DEFAULT_SERVICE_ID` | no | — | UUID of the service whose support group a new incident gets when no `assignmentGroupId` is sent and its own service has no support group (logged WARN each time). Unset / missing / groupless: such incidents are created unassigned (logged ERROR). A non-UUID refuses to start; checked at startup, log only. See "Incident assignment group on create" |
| `ALERTING_VERSION` | no | `v1` | The SRE alert pipeline: `v1` off (the v1 alert services only); `hybrid` stores and decides every alert and records the decision (SHADOWED), raising nothing; `v2` raises incidents. `hybrid` and `v2` need the database, `INCIDENT_DEFAULT_SERVICE_ID`, `EVENT_HUB_BROKER`, `EVENT_HUB_CONNECTION_STRING` and at least one cloud below; `v2` also `ALERT_PROCESSOR_CALLER_ID`. Any other value refuses to start. See "SRE alert pipeline (v2)" |
| `ALERT_SERVICEBUS_CONNECTION_STRING` | no | none | A shared access policy's connection string (Listen) for the Azure gateway's Service Bus namespace; never logged. Unset leaves Azure out |
| `ALERT_SERVICEBUS_PRIORITY_QUEUES` / `ALERT_SERVICEBUS_STANDARD_QUEUES` | with Service Bus | none | Comma-separated queue names per tier; at least one each, no name twice (names ignore case) |
| `ALERT_SQS_PRIORITY_QUEUE_URLS` / `ALERT_SQS_STANDARD_QUEUE_URLS` | with SQS | none | Comma-separated SQS standard queue URLs per tier; at least one each, all in one region. None leaves AWS out |
| `ALERT_SQS_REGION` | no | from the first URL | The queues' region, for URLs that name none (a local stand-in) |
| `ALERT_SQS_ACCESS_KEY_ID` / `ALERT_SQS_SECRET_ACCESS_KEY` | no | default chain | An IAM user's keys, set together, with `sqs:ReceiveMessage`, `DeleteMessage`, `ChangeMessageVisibility`, and `SendMessage` on the dead-letter queue |
| `ALERT_SQS_DEAD_LETTER_QUEUE_URL` | no | none | Where a message that can never be stored goes, with its reason; unset leaves it to the queue's redrive policy |
| `ALERT_CONSUMER_CONCURRENCY` | no | `8` | Queue messages stored at once (1-64) |
| `ALERT_EVENT_HUB_TOPIC` | no | `alert-events` | The Event Hub `alert.created` goes over; must differ from every other topic setting (csm-notification-service dead-letters unknown types) |
| `ALERT_PROCESSOR_CONSUMER_GROUP` | no | `entity-service-alert-processor` | The processor's consumer group on it |
| `ALERT_SWEEP_INTERVAL` | no | `1m` | How often the sweep publishes alerts the consumer could not (unpublished for over a minute), retries that are due and alerts published but undecided for 5 minutes; it also runs at start |
| `ALERT_PROCESSOR_CALLER_ID` | v2 | none | The `"user"` UUID alert-born incidents are raised by (alert-core's `CALLER_ID`) |
| `ALERT_PROCESSOR_CONCURRENCY` | no | `4` | `alert.created` consumers per replica (1-16). `ALERT_CONSUMER_CONCURRENCY` + 2 (the sweep) + twice this must stay below `DB_POOL_MAX_CONNS` |
| `ALERT_PROCESSOR_MAX_INCIDENT_AGE` | no | `24h` | How old an open incident may be and still take new alerts of its fingerprint; `0` is no limit |
| `ALERT_RELATED_INCIDENT_WINDOW` | no | `2m` | How long after an incident of a fingerprint is resolved (or closed) a firing alert of it opens a new incident linked to it as its parent; it pages like any other. `0` links nothing; at most 7 days; a value that does not parse keeps the default |
| `ALERT_WORK_NOTE_ROLLUP_INTERVAL` | no | `5m` | The least time between two work notes repeat alerts add to one open incident; the alerts in between are summed up in the next note. `0` writes a note for every alert; at most 24h; a value that does not parse keeps the default |
| `<SOURCE>_ALERT_CONFIG` | no | per source | Each source transform's own settings, read as alert-ingestion reads them (`internal/alertsource`, `utils.AlertConfigRaw`) |
| `CR_STRICT_VISIBILITY_FROM` | no | — | RFC 3339 instant **with a zone**: change requests created at or after it are visible to a customer only when designated to them; earlier ones are "legacy" and keep today's visibility. Unset/empty = no cutover, every change request is legacy (the safe default and the rollback; a WARN is logged at startup). An unparsable value refuses to start. Set once per environment at release and never move it — see "Customer visibility and the cutover" |
| `MIGRATION_CASE_REPORT_HOLD_TAG` | no | `s_mig_hold` | Tag (ignoring case) for the weekly migration scan's "customer requested to hold" table |
| `MIGRATION_CASE_REPORT_ACCOUNTS_TAG` | no | `s_acc` | Tag (ignoring case) for its "waiting on accounts team" table |
| `MIGRATION_CASE_REPORT_TEAM_KEYS` | no | none | Team keys whose `group_email` the scan returns as recipients |
| `LONG_OPEN_CASES_REPORT_PROJECT_TYPES` | no | `Subscription,Managed Cloud Subscription,Cloud Support,Development Support,Professional Services` | Project type names (exact match) a case's project must have to be listed by `GET /reports/long-open-cases`. Blank falls back to the default |
| `LONG_OPEN_CASES_REPORT_EXCLUDED_TAGS` | no | `migrartion,migration-assistance` | Tag names (ignoring case) that remove a case from the long-open cases report. Blank falls back to the default |
| `HOLIDAY_CALENDAR_BASE_URL` / `HOLIDAY_CALENDAR_TOKEN_URL` / `HOLIDAY_CALENDAR_CLIENT_ID` / `HOLIDAY_CALENDAR_CLIENT_SECRET` | no* | — | Choreo connection to the calendar-events service the leave app reads holidays from (`GET /holidays`). All four or none (`Validate`). Unset: no holidays are fetched; the roster shows what is stored. See "Team Schedule public holidays" |
| `HR_ENTITY_BASE_URL` / `HR_ENTITY_TOKEN_URL` / `HR_ENTITY_CLIENT_ID` / `HR_ENTITY_CLIENT_SECRET` | no* | — | Choreo connection to the HR entity GraphQL service (the GraphQL endpoint URL), for each member's location. All four or none. Unset: every member falls back to their team's country |

\* `DB_USER`/`DB_PASSWORD`/`DB_NAME` are required when `DATA_SOURCE=postgres`
and **optional** when `DATA_SOURCE=servicenow`, where entity reads and writes
go to the SN integration service instead. They are all-or-nothing in both
modes — `Config.Validate` rejects a partial set, so a typo can't silently
disable the Postgres-only endpoints. With `DATA_SOURCE=servicenow` and no
database, `Config.HasDatabase` is false, `cmd/api/main.go` opens no pool, and
`NewRouter` skips registering the two Postgres-only feature sets
(`/event-publish-failures*`, `/sla-status`), which then 404.
A failed Event Hub publish is logged instead of recorded — see
`EventPublisherService.Publish`'s nil-`failures` branch.

`CSM_TEAM_REGISTRY` and `CSM_USER_ROLES` are **not read here**. The team registry
and the assignable-role allow-list are organisation vocabulary and live in the CSM
portal backend (`apps/csm-portal/backend`), resolved once at startup. This service
holds no organisation vocabulary at all — do not reintroduce it.

## Team Schedule public holidays

Code: `internal/holidays` (the two clients), `service/public_holiday_service.go`,
`repository/public_holiday_repo.go`, `handler/public_holiday_handler.go`; tables
`team_schedule_public_holiday` and `team_schedule_person_location` (migration 0283).

- **Source** is the leave app's: `GET /holidays?countries=<country>&startTimeMin&startTimeMax`
  on the calendar-events service (people-ops-suite `calendar_events:fetchHolidaysForCountry`).
  An all-day event's end date is exclusive, so it becomes one row per day (`expandEvents`,
  as `getHolidaysFromEvents`); timed events are skipped. Two holidays on one day are one row,
  titles joined with " / ".
- **Whose holiday:** the employee-service location (`employee(email){location}`, as
  `employee:getEmployeeLocation`), stored per member. Unknown: India for a member of the
  India team (the team absence kind `ALLO_IND` moves people to), else Sri Lanka. The country
  string is the leave app's (`Sri Lanka`, `India`), passed to the calendar service as is.
- **Refresh:** daily (first run two minutes after start) in every replica, and on demand
  with `POST /team-schedule/public-holidays/refresh` (service credential, 202, background).
  One run at a time per process. It upserts the current and next year for every country in
  use plus the two fallbacks. A failed or empty country-year keeps what is stored, so a
  transient answer never wipes a year. Re-running is safe. The daily run starts **always**,
  calendar configured or not: with neither `HOLIDAY_CALENDAR_*` nor `HR_ENTITY_*` it fetches
  nothing but still places the Public holiday tags for the stored (manual) days.
- **Added by hand** (migration 0293, `team_schedule_public_holiday.source` = `CALENDAR` /
  `MANUAL`, `updated_by`): where no calendar is configured (prod today) this is the only
  source. `GET /team-schedule/public-holidays?from&to&country` (internal staff, at most 366
  days) lists the stored days with their source, the countries (stored ones plus Sri Lanka
  and India) and `canEdit`; `POST /team-schedule/public-holidays {country, holidays:[{date,
  title}]}` (up to 200 days, last year to two years ahead) stores them as MANUAL, a day
  already stored taking the new title; `DELETE /team-schedule/public-holidays/{country}/{date}`
  removes any stored day (404 when none). Writes are for a portal admin or a rota admin of
  any family (`HolidayEditorCheck`, `schedule_holiday_editor.go`); a lead or Rota Manager may
  not, because a holiday is per country and shared by every family. Each write places the
  tags again in the background (`placeSoon`, past the request deadline), which also takes
  away a removed day's untouched tags. **The refresh replaces only CALENDAR rows**
  (`ReplaceCountryRange`): it never deletes a manual day or retitles one, so a calendar
  configured later cannot wipe what was added by hand.
- **Read:** `POST /team-schedule/public-holidays/search` reads only the stored copy, so the
  roster works while the services are down. A holiday is not leave and moves no shift.
- **Working on a public holiday (CRE only)**, `service/holiday_availability_service.go`,
  `repository/holiday_availability_repo.go`, `handler/holiday_availability_handler.go`, same
  migration (0283):
  - **The tag.** After every successful refresh (`WithHolidayTagPlacer`) the Team Schedule
    places a `PH` "Public holiday" tag (ALLOCATION, `excludes_from_timesheet`, family CRE,
    colour EXC, note "<title> — public holiday in <country>", actor `team-schedule-holidays`)
    on every member of a rostered CRE team (management left out) for each coming weekday holiday
    of their country, however far ahead (two years at most, a guard against a mistyped year), so
    the roster shows a holiday's tags as soon as it is stored; a past day is never tagged. Leave
    marked later over a tagged day cuts the tag out (`ApplyAbsence`), so an early tag blocks
    nobody, and since the placement is recorded the tag does not come back. Like every tag it takes the day off the timesheet (the
    worklog's `worklogLeaveQuery` rule) and the person off the rota (`absenceOn`), so Case
    Alerts does not call them. A lead or rota manager makes somebody available by removing the
    tag; then the person is on the rota and called as usual. No worklog or Case Alerts code
    changed.
  - **Placed once.** `team_schedule_holiday_tag_placed` (unique on user and day) records each
    placement and is kept after the tag is removed, so a removed tag is never placed again. A
    day the person already has any tag on (leave wins) is skipped and tried again the next day.
    A weekend holiday gets no tag. A holiday the calendar drops takes away its tags that nobody
    touched (still one day, created and updated by the actor) and forgets the placements. So does
    a tag whose country is no longer the person's (location changed, the India team became known)
    or whose person left CRE (`RemoveMisplacedHolidayTags`, every run); their own country's holiday
    is then placed. An empty member read removes nothing.
    **Removal versus a run already placing:** `PlaceHolidayTag` tags only a day still stored and
    holds that holiday row `FOR SHARE` until the tag commits, so a removal (by hand or by the
    calendar) waits for it and the cleanup it starts sees the tag; and the cleanup never
    forgets a placement whose tag is still standing untouched (one committed after its read),
    so the next run removes that tag instead of leaving it with no record. A tag the cleanup
    removes has its placement forgotten by its tag id in the same transaction, so a holiday
    stored again meanwhile cannot leave a placement with no tag. Both are covered by
    `TestHolidayAvailabilityRepository_RemovedHolidayRace`.
  - **Fully marked** = every rota turn (`is_rotation` assignment) the team holds that day has
    its person available (no tag that day) **and** the team is confirmed
    (`team_schedule_holiday_confirmation`, one row per team and day). Confirm
    (`PUT /team-schedule/holiday-availability/{teamKey}/{date}/confirmation`) and withdraw
    (`DELETE`) need a user token of whoever may change the team's rota (`RotaWriterCheck`: its
    lead, its rota manager, a CRE rota admin or the CRE/CS head, a portal or CSM admin); a
    confirm is refused with 409 `holiday_turns_uncovered`, naming the turns, while a turn has
    nobody. A turn that loses its person after the confirm reads `NEEDS_ATTENTION` and the
    reminders resume. Statuses: `NEEDS_MARKING`, `AWAITING_CONFIRMATION`, `CONFIRMED`,
    `NEEDS_ATTENTION`.
  - **Reads.** `POST /team-schedule/holiday-availability/search` (internal staff, at most 70
    days): one entry per team and day with each member's status (TAGGED / AVAILABLE / AWAY),
    the uncovered turns, the confirmation and `canConfirm` for the caller.
  - **Reminders** (service credential only, for csm-scheduled-tasks'
    `holiday_availability_reminder`): `POST .../reminders/due {today}` lists, per team and
    holiday in the next 14 days, the latest stage whose day has come -- `notice` (14 days
    before, always), `week` (7 days), `two_days` / `one_day` (working days; a Monday holiday:
    Thursday and Friday) only while not fully marked -- not yet recorded, with the team's
    leads and rota managers; `PUT .../reminders/{teamKey}/{date}/{stage}` records one
    (`team_schedule_holiday_reminder_sent`). A stage whose day passed unsent is not caught up.

## Audit log maintenance

Migration `0295_audit_log_foundation.sql` adds the field-level audit log: `csm_audit_log` (one row per changed field, one partition per UTC month) and `audit_config` (the tables that are audited). A table is audited only after `register_audit()` is called for it, normally in the migration that creates it.

### What is logged

- **Updates and deletes only.** Every audit trigger is `AFTER UPDATE OR DELETE`, `audit_config` included. An update logs each changed field (old and new value). A delete logs one row per record (migration `0307`): `field_name` is `__row__` and `old_value` holds the whole old row as a JSON object, so the record can still be read after it is gone. NULL, excluded and `updated_on` / `updated_by` columns are left out of it, a masked column reads `[hidden]`, and a value over 8192 bytes reads `[value too large]`, each column on its own so one large field does not hide the rest.
- **`updated_on` and `updated_by` are never logged**, on any table. `audit_log_row_change` always leaves them out: each log row already has the actor and the time, and jobs that rewrite them on every run (the Salesforce ingest) would only add noise. An update that changes only those two logs nothing.
- **Who added or changed a row is the row's own columns** (`created_by`, `created_on`, `updated_by`, `updated_on`), not the log. An audited table must carry them or an equivalent: `work_item`'s cover the 14 type tables that share its id, `case_attachment` has `uploaded_by`, `plg_note_revision` has `edited_by` / `edited_on`.
- **Adding the columns to a table that lacks them** goes in a migration of its own, as `0304` did: nullable, `created_on DEFAULT now()`, `created_by DEFAULT audit_actor()`, and a `BEFORE UPDATE` trigger `csm_stamp_update` (`audit_stamp_update()`) that sets `updated_on` / `updated_by`. It is an ordinary trigger, so it does not fire under `session_replication_role = replica`; the audit trigger does.
- **`created_by` is mandatory on `role`, `team`, `team_member`, `"user"` and `user_role`** (`0305`): `NOT NULL` with `DEFAULT audit_actor()`, so an insert that leaves it out is stamped instead of failing. A table that still holds a NULL stops the migration, naming the table and the row count.
- **Who is the actor.** The trigger reads `app.audit_actor`, then `app.viewer_email`, then the database role. `repository.WithSystemIdentity` clears the viewer, so it keeps the person in `SearchScope.AuditActor`, and `queueIdentity` / `setCallerIdentity` set `app.audit_actor` with `app.viewer_email`. `ResolveScope` fills `AuditActor` for staff on any portal and for an `M2M_CLIENT_IDS` service that forwards a user token. A job with no request has no person, so its rows name the database role.
- **A failing log insert does not fail the business write** (migration `0306`, which replaces the function `0295` installed; `0295` is not edited because prod had already applied it). `audit_log_row_change` runs its work in a block with an `EXCEPTION WHEN OTHERS` handler (a subtransaction per audited row change), so an error while logging (disk full, a damaged log table, a fault in the function) becomes one WARNING per row change, `audit: could not log UPDATE on public.user record <record id> columns [first_name, last_name]: <error> (SQLSTATE <code>)`, and the update or delete goes through. It names the table, the record (the audit key) and every column that was to be logged, never a value; it carries no actor, as an email is personal data. If working those out fails too, they read `(unknown)`. That change's log rows are all skipped, never half written. The cost is silent gaps in the history, so alert on that WARNING in the database log, on disk space and on `audit_partition_health()`. Measured on 10,000 audited updates, the handler adds no visible time. A transaction that logs more than 64 row changes holds more than 64 subtransaction ids; PostgreSQL then slows other sessions' snapshots until it ends (not measured here), so keep bulk jobs to short transactions. A missed month is not such an error: its rows go to the catch-all partition.
- The `INSERT` branch in `audit_log_row_change` and `'INSERT'` in the action check are unused but kept: a database with older INSERT triggers keeps working while it is converted.

### Tables that are audited

| Migration | Tables |
|---|---|
| `0296`, `0297` | `work_item` and its 14 types, every column |
| `0298` | `account`, `account_contact`, `project`, `project_contact`, `project_contact_group`, `user`, `role`, `user_role`; `account.sync_time_stamp` left out |
| `0299` | `case_attachment`, `case_escalation`, `comment`, `comment_attachment`, `customer_call`, `sla`, `time_card`, `work_item_attachment`, `work_item_feedback`, `work_item_watcher` |
| `0300` | `deployed_product`, `deployment`, `deployment_attachment`, `product`, `product_version`, `product_vulnerability`, `project_group`, `project_group_role`, `project_role`, `project_type` |
| `0301`, `0302` | `case_escalation_notification_list`; `team`, `team_member` |
| `0303` | `sf_invoice`, `sf_opportunity`, `sf_opportunity_link`, `sf_opportunity_product` (`sync_time_stamp` and `updated_on` left out), `sla_policy`, `plg_note_revision` |

Other tables are added in their own migration when wanted. The Salesforce ingest writes the `sf_*` tables, so a bulk run pays the audit cost per row, and its rows name the ingest's database role. A column added to an audited table later is recorded with no change. Exclusions, masks and the binary-column rule are fixed by column name at registration: a `bytea` column added later is recorded, and renaming an excluded or masked column starts recording it, so call `register_audit` again after either.

### The weekly upkeep

`POST /audit-log/maintenance` (`serviceOnly`; `service.AuditLogMaintenanceService`) is called by `operations/csm-scheduled-tasks`, weekly (Mondays) by default, (its `audit_log_maintenance` sub-cron, which retries a failed run and mails the failure). This service has no scheduler for it, and one must not be added.

- **Off unless `CSM_AUDIT_LOG_ENABLED=true`** (default false): the route is not registered and answers 404. Turning it on does not audit any table.
- **Steps, in order:** create the coming partitions (`CSM_AUDIT_LOG_MONTHS_AHEAD`, default 3), reconcile triggers, delete expired partitions, delete expired catch-all rows, check health. Every step runs even if an earlier one fails. The SQL functions take an advisory lock, so a repeated or concurrent call is harmless.
- **200 means the request was handled, not that all is well.** The body lists `partitionsDeleted`, `defaultRowsDeleted`, `healthProblems`, `repairedTriggers` (were missing, disabled or different from their registration, so the history had a gap), `unresolvedTriggers` (need a person) and `stepErrors` (a step that could not run, with no database detail; the full error is in this service's log). The scheduled task turns any problem into a failure and mails it. A 500 means only that the request was cancelled.
- **Reconcile runs twice**, with repair on and then off. What the second call still lists is unresolved. A table that cannot be repaired logs a WARNING and does not stop the others.
- **Locks are bounded.** The partition functions and a repairing `audit_reconcile` set a 2s `lock_timeout` first, so it covers the wait for the advisory lock too. A timeout is a step error, and the next weekly run tries again.
- **Health** (`audit_partition_health(p_months_ahead)`) reports rows in the catch-all partition, and the current month and any of the next `CSM_AUDIT_LOG_MONTHS_AHEAD` months with no monthly partition, checked month by month, so a missed month is reported on the next run. Data past retention is not reported: a failed deletion is already a step error, and a second alert would cost more than the storage it protects. `SELECT count(*) FROM audit_partition_health()` (2 months ahead) works for a monitoring role even if the scheduled task is down.

### Retention: 18 months, set in configuration

`CSM_AUDIT_LOG_RETENTION_MONTHS` (default 18, from 12 to 120) is the only place the period is set. The SQL functions take it as an argument. Nothing is archived, and nothing is deleted row by row.

- **Old partitions:** `audit_delete_expired_partitions` detaches and drops each monthly partition that ended at least that many months ago, in one transaction, so a failed drop puts it back. A partition that ended exactly 18 months ago goes; one that ended 17 months ago stays.
- **Catch-all rows:** `audit_delete_expired_default_rows` handles the default partition, which is not a range. The log is append-only, so a DELETE is refused. It swaps the partition instead, in one transaction: detach it, create a fresh one with its TRUNCATE guard, copy the younger rows back with one `INSERT ... SELECT`, check that kept plus expired equals the total (else roll back), and drop the old table. With no expired row, the usual case, it takes no table lock. It takes the advisory lock first, so the check and the swap are one decision.
- **Shared rules:** `audit_retention_cutoff` refuses a retention below 1 month, which would delete everything. Younger rows stay in the catch-all and keep raising a health problem, so a missed month is still alerted.
- **Cost:** a detach briefly blocks audit writes, so each deletion gives up after the lock timeout and retries the next day. Tables an admin detached by hand earlier are not tracked: drop them yourself.

### Operating it

- **Grants.** The application role needs `EXECUTE` on `audit_create_partitions(int)`, `audit_partition_health(int)`, `audit_reconcile(boolean)`, `audit_delete_expired_partitions(int, text)` and `audit_delete_expired_default_rows(int, text)`, and nothing on the audit tables. The functions are `SECURITY DEFINER` and revoked from `PUBLIC`, as is the trigger function `audit_log_row_change()` (a trigger needs no grant to run). The role must not own the audit tables, or it could drop the trigger or insert rows. Without the grants the daily run fails and mails every day. Re-running `0295` drops a function whose name or signature changed, and its grant goes with it.
- **Who may read the log.** It holds old and new field values, so `0295` revokes everything on `csm_audit_log` and `audit_config` from `PUBLIC` and grants `SELECT` on `csm_audit_log` only to the login-less role `csm_audit_reader`. It creates that role only when the migration role has `CREATEROLE`; otherwise it prints a notice and nobody but the owner can read. In prod a DBA runs this, adding only named people, never the application role or `PUBLIC`:

  ```sql
  CREATE ROLE csm_audit_reader NOLOGIN;  -- skip if it exists
  GRANT SELECT ON csm_audit_log TO csm_audit_reader;
  GRANT csm_audit_reader TO <person_role>, <person_role>;
  ```

  Members read through `csm_audit_log` (new partitions are covered; a query on a partition itself is refused), cannot read `audit_config` and cannot change anything. To review access:

  ```sql
  SELECT DISTINCT grantee FROM information_schema.role_table_grants
   WHERE table_name = 'csm_audit_log' AND privilege_type = 'SELECT';
  SELECT member::regrole FROM pg_auth_members WHERE roleid = 'csm_audit_reader'::regrole;
  ```

- **A database that applied an older `0295`** keeps the old functions and INSERT-firing triggers, because an applied migration does not re-run. To convert it: re-run the edited `0295` (safe to repeat), apply `0306` (the fail-open trigger) and then `0307` (a delete as one row), in the schema that holds the audit log (`make migrate` runs both for a database that is behind and skips one already recorded in `csm_migration_applied_migration`; a database that ran the dist script by hand may not have them recorded), rebuild the other tables' triggers, then redo the grants above. Read the registry into an array first: a loop still reading `audit_config` fails on its own row ("being used by active queries").

  ```sql
  DO $$
  DECLARE cfgs audit_config[]; c audit_config;
  BEGIN
      SELECT array_agg(a) INTO cfgs FROM audit_config a WHERE a.enabled;
      FOREACH c IN ARRAY cfgs LOOP
          PERFORM register_audit(c.schema_name, c.table_name, c.key_columns, c.excluded_columns, c.masked_columns);
      END LOOP;
  END $$;
  ```

- **Rows in the catch-all block their month.** Creating a monthly partition fails while rows for that month sit in `csm_audit_log_default`, so `audit_create_partitions` skips that month with a WARNING and `healthProblems` reports the rows. An admin moves them in one transaction (rename first: the old table must not keep the name `csm_audit_log_default`):

  ```sql
  BEGIN;
  SET LOCAL lock_timeout = '5s';
  -- Block audit writes first, so the count below stays true until COMMIT.
  LOCK TABLE csm_audit_log IN SHARE MODE;
  CREATE TEMP TABLE audit_rows_before ON COMMIT DROP AS SELECT count(*) AS n FROM csm_audit_log;
  ALTER TABLE csm_audit_log DETACH PARTITION csm_audit_log_default;
  ALTER TABLE csm_audit_log_default RENAME TO csm_audit_log_default_old;
  CREATE TABLE csm_audit_log_default PARTITION OF csm_audit_log DEFAULT;
  CREATE TRIGGER csm_audit_log_no_truncate BEFORE TRUNCATE ON csm_audit_log_default
      FOR EACH STATEMENT EXECUTE FUNCTION audit_log_reject_change();
  SELECT audit_create_partitions(<months>);   -- current and coming months only
  -- Past months: one partition each, explicit UTC bounds, with the TRUNCATE guard.
  CREATE TABLE csm_audit_log_2026_09 PARTITION OF csm_audit_log
      FOR VALUES FROM ('2026-09-01 00:00:00+00') TO ('2026-10-01 00:00:00+00');
  CREATE TRIGGER csm_audit_log_no_truncate BEFORE TRUNCATE ON csm_audit_log_2026_09
      FOR EACH STATEMENT EXECUTE FUNCTION audit_log_reject_change();
  INSERT INTO csm_audit_log SELECT * FROM csm_audit_log_default_old;
  -- Verify: this must return true, else ROLLBACK (everything above is undone).
  SELECT count(*) = (SELECT n FROM audit_rows_before) AS all_rows_moved FROM csm_audit_log;
  DROP TABLE csm_audit_log_default_old;
  COMMIT;
  ```

  The lock holds audit writes (and the business writes behind them) until `COMMIT`, which is why the lock timeout is short; if it times out, run it again. `audit_create_partitions` covers only the current and coming months, so a past month with rows in the catch-all needs its own `CREATE TABLE … PARTITION OF` as above. Rows whose month still has no partition land in the new catch-all.

### Rules for new code

- `register_audit` refuses a key column that is also excluded or masked, or that is binary (`bytea`, which is left out of the fields but would still go into the record id): the record id is built from the key columns and stored in clear. It also refuses a column name with a comma, which the trigger's comma-separated lists would split. A key is the primary key's key columns only, not its `INCLUDE` columns. A one-column key is the plain value (`42`); a composite key is a JSON array (`["acme","prod"]`), so two keys never share an id.
- `exclude_from_audit` on a registered table also drops its trigger, as `unregister_audit` does.
- Every partition carries its own `csm_audit_log_no_truncate` guard, because a statement trigger on the parent does not reach them. `audit_create_partitions` adds it to each new month.
- Everything lives in the schema the migration runs in (`current_schema()`), so the audit log works in `public` or in a `DB_SCHEMA`. The `SECURITY DEFINER` functions are installed through `DO` blocks that fill the schema into their search path and table names (`__SCHEMA__` / `__SCHEMA_LIT__`). A new function that touches the audit tables must be added the same way, never with `public` written in. Inside `format()` pass the schema as an argument (`%I`), never inside the format string. Their search path ends with `pg_temp`, so a caller's temp table cannot stand in for `audit_config`.
- A migration that replaces an audit function (`0306`, `0307`) must run in the schema that holds the audit log: from a session whose `search_path` points elsewhere (`public` when the log is in `DB_SCHEMA`) it would install a second, unused copy, or fail with "permission denied for schema public". `0307` checks first and stops with a message naming the schema; run `SET search_path TO <schema>;` before it.
- The new-table warning (an event trigger, needs superuser) watches that schema only.

### Tests

`audit_log_maintenance_service_test.go` (service, fake repository). Real Postgres with the migration applied, skipped without `ENTITY_TEST_DATABASE_URL`: `audit_log_migration_integration_test.go` (triggers and registration), `audit_log_retention_integration_test.go` (deletion, health, lock timeouts), `audit_log_columns_integration_test.go` (created and updated columns, the actor), and `audit_log_repo_integration_test.go`.

## Health probes

The process runs **two** HTTP listeners, and the split is a security boundary, not a
convenience:

- `SERVER_PORT` (8080) — the full API (`internal/server/routes.go`), published at
  **Organization** visibility.
- `HEALTH_PORT` (8081) — `internal/server/health.go`, a minimal mux carrying only the two
  probes below, published at **Public** visibility so external alerting can poll it with no
  credentials.

Both are declared as separate Choreo endpoints in `.choreo/component.yaml`, the public one
against its own `health-openapi.yaml`.

**`.choreo/component.yaml` hardcodes both ports and nothing reconciles them with the env vars at
deploy time.** Overriding `HEALTH_PORT` in a Choreo deployment routes public health traffic to a
port with no listener, and the symptom — a health endpoint that never answers — is
indistinguishable from the outage it exists to report. Leave `HEALTH_PORT` unset there; override
it locally only, and if the port ever has to change, change `component.yaml` in the same commit.
`SERVER_PORT` has carried this same coupling since before the health endpoint existed.

What is publicly reachable is decided by *which mux a handler is registered on* — true in this
process, visible in one file — rather than by a gateway basePath rule that lives in another
system and fails open if it is ever wrong. **Never register a business route on the health mux,
and never point the public Choreo endpoint at 8080.** That is the whole reason this is a second
listener rather than a second basePath.

| Probe | Where | Behaviour |
|---|---|---|
| `GET /health` | both listeners | Always `200 {"status":"ok"}`. Dependency-free by design: a liveness probe that fails on a database outage would have the orchestrator restart or drain an instance that is working fine. |
| `GET /health/database` | health listener only | `200 {"status":"ok","database":"up"}` after a successful `Ping`, `503 {"status":"unavailable","database":"down"}` when it fails. |

Conventions to preserve when touching these:

- **Only a deployment that has a pool can fail `DatabaseCheck`.** This probe alerts on a
  *PostgreSQL* outage; a no-pool deployment (`DATA_SOURCE=servicenow`) has no PostgreSQL to be
  out, so it answers `200` with `database: "not_configured"`. A 503 there would alert
  continuously against a database that is not supposed to exist. The distinct `database` value
  is what keeps the case visible to anyone reading the body.
- **Failure bodies carry no detail.** No driver message, host, or port — pgx errors routinely
  embed all three, and this endpoint is unauthenticated and public. Report only whether the
  dependency is up. There is a test asserting this specifically.
- **Both probes send `Cache-Control: no-store`.** A cached 200 keeps reporting healthy straight
  through the outage the probe exists to catch.
- **Pass an untyped nil, not a nil `*pgxpool.Pool`,** to `handler.NewHealthHandler`. A nil
  pointer stored in an interface makes the interface non-nil, so the handler's own `db != nil`
  guard would pass and `Ping` would be called on a nil pool. `server.NewHealthServer` does this
  conversion explicitly; keep it that way.
- **No `Logger` middleware on the health listener** — alerting polls continuously and would
  otherwise fill the logs. `Recovery` stays, since a panic there would take down the main API
  with it.

## Cases and incidents are different entities

A **case** is `POST /cases`, `domain.CaseView`, the `case.*` events. An
**incident** is `POST /incidents`, `domain.IncidentView`, the `incident.*`
events. Separate endpoints, separate domain types, separate handlers and
separate service files (`sn_case_service.go` against `sn_incident_service.go`).
A "comment added" on one is not a "comment added" on the other, which is why
both `case.comment_added` and `incident.comment_added` exist and carry
different payloads. Don't collapse the vocabulary: the two event families
cannot be merged without two different payloads sharing one name.

**"SRE incident" is not a third thing.** `integrations/sre-alert-ingestion-service`
turns a vendor alert (Azure, Grafana, Site24x7, OpenSearch) into a platform
incident by calling the same `POST /incidents` through csm-integration-service
(and, in v2, this service's own alert processor calls the same incident service
in-process; see "SRE alert pipeline (v2)"), so an alert-born incident is exactly the entity the `incident.*` events
describe. csm-notification-service's call-escalation ladder escalates it like
any other.

## Event Hub publishing

`internal/eventbus` (a minimal Kafka producer for Azure Event Hub's
Kafka-compatible endpoint, `EVENT_HUB_BROKER`/`EVENT_HUB_CONNECTION_STRING`/
`EVENT_HUB_TOPIC`) and `internal/events` (`Envelope{Type, EntityID, Payload}`,
the wire shape `csm-notification-service` consumes) are ported from
`apps/csm-portal/backend`'s own copies of the same packages — that backend's
`internal/eventbus`/`internal/events` predate these and remain in place; the
two are kept in sync by hand, same as `csm-notification-service`'s own copy.

`service.EventPublisherService` (`internal/service/event_publisher_service.go`)
wraps a `kafkaProducer` (satisfied by `*eventbus.Producer`) and publishes a
domain event via `Publish(ctx, eventType, entityID, payload)`, keyed by
`entityID` so every event about the same case/incident stays ordered on the
same partition. The case/incident producers set `BatchTimeout: eventbus.PromptBatchTimeout`
(5 ms): `Publish` is synchronous and sits inside requests and the alert processor's decisions, and
kafka-go's default would hold each lone record for a second. If Event Hub doesn't acknowledge the publish, it durably
records the failure via `EventPublishFailureService.CreateEventPublishFailure`
— called directly, in-process, unlike `apps/csm-portal/backend`'s own
`eventpublisher.Publisher`, which has to reach this same table over HTTP
(`POST /event-publish-failures`) since it lives in a different service.

**Wired in**: `NewEventPublisherService` is constructed in
`internal/server/routes.go` (not `cmd/api/main.go` — `NewRouter` owns the
whole dependency graph; see "Adding a new entity" below), gated on
`cfg.EventHubBroker != "" && cfg.EventPublishingEnabled` — the same
optional-wiring convention `apps/csm-portal/backend/cmd/server/main.go`
used to use for its own now-removed Event Hub pipeline, but keyed on Event
Hub config specifically, not `cfg.DataSource`: publishing is a distinct
concern from which backend serves reads. `EventPublishingEnabled` is a
second, independent kill switch on top of `EventHubBroker` — it defaults to
`false` (`EVENT_PUBLISHING_ENABLED` must be exactly `"true"`), so an
environment can have Event Hub fully configured and still publish nothing
until this is explicitly turned on; every publisher call site already
handles `eventPublisher == nil` as a no-op, so this required no changes
anywhere except `config.go`/`routes.go` themselves. `Config.Validate`
rejects a partial Event Hub configuration (e.g. `EVENT_HUB_BROKER` set but
`EVENT_HUB_CONNECTION_STRING`/`EVENT_HUB_TOPIC` empty) at startup — all
three must be set together or not at all, since `NewRouter`'s gate only
checks `EventHubBroker`, and constructing `EventPublisherService` with a
missing connection string or topic would make every publish attempt fail
silently while the deployment otherwise looks healthy;
`EventPublishingEnabled` isn't part of that all-or-nothing group — it's
just a bool, either `"true"` or not. `NewRouter` returns the constructed
`EventPublisherService` (nil if unconfigured) alongside the `http.Handler`,
threaded through `server.New` to `cmd/api/main.go`, which calls `Close()` on
it during shutdown, after `srv.Shutdown`.

## SRE alert pipeline (v2)

Turns SRE alerts from the alerting gateways' queues into incidents, in `hybrid` (shadow) or `v2` (live); off in `v1`.
Design, decisions, limits and phase 2: `docs/specs/sre-alerts-v2.md`. Wired in `server/alert_pipeline.go`, started
from `routes.go` after the incident service is fully built, and stopped first in `closePublishers`.

- **Consumer** (`service/alert_consumer.go`; adapters `internal/alertqueue/servicebus`, `internal/alertqueue/sqs`).
  Receivers long-poll every configured queue; a free worker takes a priority message before a standard one. Intake
  is bounded by 2 × `ALERT_CONSUMER_CONCURRENCY` tokens; with queues in both tiers each tier has its own half
  (`alertIntakeTokens`), so a standard long poll on an empty queue never holds the capacity a priority message needs.
  An SQS receive has a deadline (`receiveTimeout`, the 20 s poll plus 20 s), so a stalled connection gives its tokens
  back. A held message's lock (Service Bus) or visibility (SQS) is renewed every 20 s until it is settled. An alert's
  `received_on` is the gateway's `received_at` property, else when the queue accepted the message, else now: it
  survives a redelivery, so a fire whose first store failed still sorts before a resolve stored meanwhile. The `source` message
  property picks the transform in `internal/alertsource` (a copy of alert-ingestion's, kept in step until v1 is
  retired). Each alert becomes a row with its fingerprint; the message's raw body is kept on its first row. A message
  with no source, an unknown source, a body the transform refuses or no alerts is one ERROR row and is completed. The
  message is completed only after its rows commit **and** their `alert.created` is published (`publishThenComplete`:
  mark the message's undecided alerts published, publish them in message order, then complete); a database outage or
  a failed publish gives it back for redelivery, which stores nothing new and publishes again. After 3 failed
  publishes in a row the breaker (`alertPublishBreaker`) pauses every receiver, 1 s doubling to 30 s, so an Event Hub
  outage keeps messages in the queues instead of using up their delivery count; a success closes it. An error row
  needs no publish and is completed at once. A failed store is retried while the message is held (0.5 s, 1 s, 2 s,
  `alertStoreRetryDelays`), so a database blip costs no delivery; a refusal is not retried. Stored text is cleaned of
  NUL characters and invalid UTF-8 (`storableAlert`; the fingerprint and raw body are taken as received), so one bad
  field cannot make the database refuse a whole batch. Rows the database refuses become one `StoreRefused` error row,
  and only if even that is refused is the message dead-lettered.
- **Store** (`repository/alert_repo.go`, migrations 0308, 100029). The table is `sre_alert` (not `alert`: an earlier pipeline's table has that name in some environments); it is internal only (RLS); every reader and
  writer uses the system identity. The stored message id is `<queue>/<message id>`, unique with the alert's index, so a
  redelivery stores nothing.
- **Sweep** (`service/alert_sweep.go`, `repository/alert_outbox_repo.go`). The alert row is the outbox
  (`published_on`): an alert is marked and committed before its publish, no lock is held while publishing, and a
  failed publish clears `published_on` on it and the rest of the batch. `alert.created` is keyed by fingerprint, with a
  5 ms batch wait (`eventbus.PromptBatchTimeout`), and carries ids only, never the body. The sweep is the safety net
  behind the consumer: at start and every `ALERT_SWEEP_INTERVAL` it returns to the outbox alerts published over 5
  minutes ago that are undecided and unclaimed, then publishes, 50 at a time and priority first, alerts never
  published and older than a minute (a crash between the commit and the publish) and alerts whose retry is due. No
  LISTEN connection and no backpressure.
- **Processor** (`service/alert_processor.go`, rules in `alert_incident_rules.go`, `repository/alert_processor_repo.go`,
  migrations 0309, 0310). `ALERT_PROCESSOR_CONCURRENCY` consumers per replica share the group. An event claims the
  alert it names (2-minute lease) only while it is published, due and unclaimed; anything else is acknowledged and
  skipped. Under `pg_advisory_xact_lock` on the fingerprint, recorded in `sre_alert.decision`:
  1. an open incident (NEW, IN_PROGRESS, ON_HOLD) tagged `[fp:<12>:`, within `ALERT_PROCESSOR_MAX_INCIDENT_AGE`, takes
     the alert (ATTACHED);
  2. a resolving alert (OK, Clear) with none raises nothing (IGNORED);
  3. so does a firing alert when a resolving alert of the fingerprint was received after it (IGNORED): the resolve was
     decided first;
  4. otherwise `CreateIncident` (alert-core's request mapping, correlation id `[fp:<12>:<ms>]`, looked up first so a
     lost create is found, not repeated). When an incident of the fingerprint was resolved or closed within
     `ALERT_RELATED_INCIDENT_WINDOW` (`resolved_on`, set on entering RESOLVED), the new one gets it as
     `parentIncidentId` (RELATED), like related cases; the resolved one is never reopened or changed. Else CREATED.

  `hybrid` records `WOULD_CREATE` / `WOULD_ATTACH` / `WOULD_RELATE` / `WOULD_IGNORE` (SHADOWED) and writes no notes. A
  failure clears `published_on` and sets `next_attempt_on` (5 s doubling to 5 min); the next sweep after that
  republishes it; the 8th attempt, an unreadable alert or a create refused as invalid is FAILED (logged at ERROR).
  `processed_on` is `clock_timestamp()`, the decision's real end. No mute rules yet.
- **Rolled-up work notes.** An ATTACHED alert waits (`noted_on` NULL) for a note. When the incident's last note from
  its alerts (the creation note counts: the creating alert is recorded noted) is older than
  `ALERT_WORK_NOTE_ROLLUP_INTERVAL`, one note sums up every waiting alert: alert-core's `BuildWorkNote` text word for
  word for one alert ("Duplicate" / "OK"), else the counts, first and last arrival and the newest alert. It is written
  through `UpdateIncident{WorkNotes}` (the system actor) and its alerts are marked noted in the same fingerprint-locked
  transaction, by the decision that makes it due or, for the alerts after a burst, by the sweep
  (`AlertProcessor.FlushWorkNotes`, every pass, 50 incidents at most). A failed write leaves them for the next sweep;
  a note the incident refuses (gone, invalid) is dropped. The note commits in the incident service's own transaction,
  so a crash between it and the alert transaction's commit writes it again on the next pass.
- **Not audited.** 0308 excludes `sre_alert` from the audit log; its rows carry their own outcome.

Tests: `alert_consumer_test.go` (publish before complete, the breaker), `alert_processor_test.go`, `alert_sweep_test.go`
(service, fakes),
`internal/alertqueue/*/queue_test.go`, `internal/alertsource/...` (the ported transform tests),
`config/alerting_test.go`, and against real Postgres (skipped without `ENTITY_TEST_DATABASE_URL`; run as a role
without BYPASSRLS so the RLS test runs) `alert_repo_integration_test.go` and `alert_processor_repo_integration_test.go` (the processor and the outbox).

**End to end, before staging:** `scripts/csm-compose/alert-e2e.sh` (repo root; needs the base stack's `postgres` and
`kafka` running). It builds this service, copies `csm_platform` to a throwaway `csm_alert_e2e` with the alert
migrations, starts LocalStack SQS and the Azure Service Bus emulator (`alert-e2e.compose.yml`; the emulator and its SQL
Edge start with `ACCEPT_EULA=Y`), runs the build as `alert-entity-service` with short windows, and runs
`internal/server/alert_e2e_harness_test.go` (`TestServeAlertE2EHarness`, skipped unless `ALERT_E2E=1`): in `v2` E1
every source on both clouds and tiers (raw body byte for byte, one incident each), E2 duplicates, a resolve, three
unreadable messages and the rolled-up note, E3 the related incident window, E4 a 440-alert storm (priority p95 under
5 s), E5 Kafka paused during intake (nothing acknowledged or dead-lettered, all decided after); then in `hybrid` E11
(SHADOWED, no incident or note). Every check is SQL against the alert, incident and comment tables. It sends the
samples in `internal/alertsource/testdata/samples` (one per source, `e2e-svc` replaced per message), which
`samples_test.go` keeps valid in the ordinary test run. `ALERT_E2E_KEEP=1` leaves everything up; `alert-e2e.sh down`
removes it. Not covered yet: a crash between commit and publish, a crash mid-decision, a database outage, two
replicas, graceful shutdown mid-burst (plan E6-E10, E12).

## Service request events (`sr.*`)

`SRNoticeService` (`internal/service/sr_notice_service.go`) ports ServiceNow's
"SR New Request - Acknowledge & Chat Alert" flow (discovery scripts 73/74) and
publishes three events to the operations topic (`SRE_EVENT_HUB_TOPIC`,
sre-events), not the case topic: SRs belong to SRE. Types and payloads are in
`internal/events/service_request.go`; csm-notification-service turns them into
Chat cards in the SR's SRE-team space.

- `sr.created`: every SR created on the plain-Postgres path
  (`caseService.CreateCase`). Under dual-write the SR is created in ServiceNow
  first and its own flow still runs there, so nothing happens here.
  **An SR created from a GitHub issue** (`githubSyncService`; numbered natively -- CS number and
  `<KEY>-<n>` id -- when the repository maps to a project, `SR-GH-` series otherwise) gets the same `OnCreated` -- assignment, acknowledgement and
  `sr.created` -- in every mode (`WithGithubSRNotices`, routes.go): it exists
  only in Postgres, so no ServiceNow flow ever announces it. Only a new record;
  a delivery that finds the issue's record already there announces nothing.
  **A ServiceNow-first one** (dual-write with `GITHUB_SR_SERVICENOW_FIRST=true`,
  `github_sn_case.go`) is created through the ServiceNow integration service's
  `POST /github-cases` -- ServiceNow's GitHub case API, which needs only account and
  project, run as the integration service's M2M user (no token is sent, as for an
  alert's incident) -- and takes ServiceNow's sys_id, CS number and WSO2 Case ID like a
  portal SR. `OnCreated` still runs (no ServiceNow flow is relied on), as
  `OnCreatedMirrored`: the acknowledgement also goes to the case through `POST /comments`;
  the assignment stays Postgres-only (the case API has no group). Its description is
  ServiceNow's HTML (the workflow's FORMATTED_DESCRIPTION, ported byte for byte), kept on
  edits; issue edits go to `PATCH /github-cases`, issue comments to `POST /comments`.
- `sr.acknowledged`: when the SR's account SRE team is in
  `SR_ALERT_SRE_TEAM_IDS`, the SR is first assigned to that team, then gets
  ServiceNow's acknowledgement comment (word for word) and is moved to OPEN --
  a no-op for a native SR, which is created OPEN. The comment is written
  straight to the table, so no `case.comment_added` fires: the flow saves with
  `setWorkflow(false)`. ServiceNow acknowledges only when its card was sent;
  here the gate is the team being listed (product decision, 2026-10-07).
- `sr.comment_added`: every comment or work note on an SR, from
  `createCaseCommentAs` (plain and dual-write), independent of
  `case.comment_added`'s recipient gate. Carries the author and the SR's tags;
  the consumer decides the devops-sm customer-comment alert.

Wired in `routes.go` only when there is an SRE topic and a publisher: the
acknowledgement must never be posted with no card announcing the SR.

## User cache (Redis)

`GET /users/{id}` and `GET /users/me` are served cache-aside from Redis when
`Config.HasRedis()` and there is a pool. `NewRouter` wraps `userSvc` in
`service.NewCachedUserService(inner, cache)` (`internal/service/cached_user_service.go`),
a decorator over `UserService` that overrides `GetUser`, `GetMe`, `PatchMe`
and `CreateUser` and passes everything else straight through. The Redis side
lives in `internal/cache` (`NewRedisClient`, `UserCache`); the service layer
depends only on the `service.UserCache`/`service.UserCacheInvalidator`
interfaces in `interfaces.go`. `rdb.Close()` runs from `closePublishers` at
shutdown.

Keys (all under `entity:v1:user:`; bump `v1` when a cached shape changes):

| Key | Value |
|---|---|
| `detail:{id}` | `domain.UserDetail` for `GET /users/{id}` |
| `me:{id}` | `domain.GetUserMeResponse` for `GET /users/me` |
| `id-by-email:{sha256(lower(email))}` | user id, so `GetMe` (keyed by the caller's email) and email-only invalidations can find the id |

Conventions to preserve:

- **Invalidate after commit, by deleting.** Every writer of user, contact or
  membership rows calls `InvalidateUser(ctx, userID, email)` once its write has
  succeeded: `PatchMe`/`CreateUser` in the decorator, `writeContact`/
  `deactivateContact` (Contact writer), `ingestMembership` and the DELETED
  branch (membership ingest), and `Invite`/`UpdateRoles`/`Deactivate`
  (`project_membership_write_service.go`, via `MembershipWriteDeps.UserCache`).
  The `DeactivateBySfID` repos return the affected `[]domain.AffectedUser` for
  this. A new writer of `user`, `account_contact` or `project_contact` must do
  the same, or its change is invisible for up to `USER_CACHE_TTL`. Never write
  the new value into the cache from a writer; the next read repopulates it.
- **Fail open.** Every Redis call has a short timeout and a failure is a miss,
  never an error to the caller. Warnings are rate-limited (`warn`, once per
  30s); a failed invalidation is logged at ERROR with the user id only.
- **Never cache errors or not-found.** Only a successful inner result is
  stored. `GetUser` validates the id before touching the cache.
- **No PII in keys or logs.** Emails are hashed in keys and never logged;
  `REDIS_URL` holds the access key, so `Validate` and `NewRedisClient` return
  generic errors that never quote it.
- **Keep the invalidator a nil interface when the cache is off.**
  `userCacheInvalidator` in `routes.go` is declared as
  `service.UserCacheInvalidator` and assigned only when the cache is built;
  assigning a nil `*cache.UserCache` would make it non-nil (the same pitfall as
  the health handler's pool). `invalidateUser` treats a nil invalidator as a
  no-op.
- **`GetMe` checks the cached email.** A `me:{id}` entry whose `Email` does not
  match the caller is treated as a miss, which guards against a stale
  `id-by-email` entry after an email change.

Known limits: a read that races an invalidation can re-cache the old value
until the TTL; a degraded `GetMe` (e.g. groups unavailable) is cached like any
other success; `SearchUsers` and `GetUsersByIDs` are not cached. The client is
a plain `redis.NewClient`, so the target must not use the "OSS Cluster"
clustering policy.

## POST /cases/volume-trend: opened/closed counts for a dashboard chart

Backs the CSM portal's dashboard `"line"` widget (`apps/csm-portal/webapp`): exactly two
fixed series, "Opened" (by `work_item.created_on`) and "Closed" (by
`caseLikeOwnClosedOnColumn`, the per-type closure timestamp), one point per UTC calendar day
over a trailing window (`days`, default 30, 1-90). Deliberately narrow, unlike
`AggregateCasesRequest`'s open-ended `groupBy` -- this backs one chart, not a platform, so
there's no generic series config.

**A fixed window: `startDate`/`endDate` + `bucket`.** Instead of `days` (never both), a
request can name a fixed window -- plain `YYYY-MM-DD` dates or the relative placeholders
`resolveRelativeDate` knows, both inclusive UTC days -- for a past period such as "December
2025" that a trailing window can't reach. `testdata/relative_date_parity.json` holds the
tokens and the dates they resolve to that `resolveRelativeDate`, the CSM backend's
`relativeDate` and the webapp's resolver must agree on; all three run it, so a change to the
grammar goes there first. `bucket` groups its points: `day` (default, at most 90 days),
`week` (Monday to Sunday, at most 54 weeks, a whole leap year that starts on a Sunday) or
`month` (at most 24 months);
a week or month point carries `date` and `endDate`, the bucket's first and last day clipped
to the window. Counting doesn't change: every day is still computed and cached on its own
(below), and a week or month point is the sum of its days. A day after today counts 0 and is
never queried or cached -- caching it would pin a 0 under the stable TTL. A request without
these fields gets exactly the trailing-window response it always did.

**A naive `to_char(timestamp, 'YYYY-MM-DD') = ANY(days)` predicate is non-sargable --
confirmed against a real staging database (505k `work_item` rows), not assumed.** Wrapping
the indexed column in `to_char()` before comparing defeats any index on that column
outright, forcing a full sequential scan regardless of whether one exists: a single day's
query took ~380-550ms this way, a 30-day cold window over 3s. `CaseRepository.CaseVolumeTrend`
instead ANDs a sargable range (`col >= start AND col < end`, computed from the min/max of
the requested days) with the exact `to_char(...) = ANY(days)` membership check -- the range
half is what an index can actually serve; the exact check on top is what keeps the result
correct for a non-contiguous/sparse day list (a partially-warm cache asking for just the
days it's missing). Migration `0226` (`idx_work_item_type_created_on`) is what the "opened"
branch's range half now uses -- confirmed via `EXPLAIN (ANALYZE, BUFFERS)` against staging:
23.9ms, down from a full-table scan.

**The "closed" branch still can't use an index, and that's accepted, not a bug to chase
further.** `caseLikeOwnClosedOnColumn` is a `CASE wi.type WHEN 'CASE' THEN c.closed_on
WHEN 'ENGAGEMENT' THEN eng.closed_on ... END` spanning five joined tables -- the identical
structural limitation migration `0195` already documents for `caseLikeStateColumn`'s own
cross-table `COALESCE` (Postgres can't push an index scan through a CASE/COALESCE spanning
several joined tables). Migrations `0227`/`0228`/`0230` add a plain `closed_on` index on each of the three
case-like types this endpoint's own dashboard config actually requests (`case`/`engagement`/
`security_report_analysis` -- `announcement` and `service_request` are both excluded by that
config's own `type` filter, so there's no caller needing an `announcement.closed_on` or
`service_request.closed_on` index yet) anyway, at the
same explicit "keep it ready for the eventual sargable rewrite" request `0195`-`0198` already
established for `state` -- not wired up by this query yet. Confirmed via `EXPLAIN`: this branch still costs ~450-460ms per call on staging. The
caching below is what makes that acceptable rather than something worth a riskier query
rewrite right now.

**Caching is a plain per-pod in-memory map, deliberately not Redis-backed, by explicit product
decision** (`internal/cache/case_volume_trend_memory_cache.go`'s `InMemoryCaseVolumeTrendCache`,
wired directly as `service.CaseVolumeTrendCache` in `routes.go` -- no composite/Redis layer in
front of it). A day missing from a given pod's own map -- the normal case only right after a
fresh deployment, when every pod starts empty, or the first time any pod is asked about a given
day at all -- is the one case that queries Postgres; each pod then simply computes and caches
independently, which costs nothing worth a shared store's added complexity for data this cheap
to recompute and identical for every caller (see `service.CaseVolumeTrendCache`'s own doc
comment).

**"Today"'s own TTL is capped at whatever's left of the UTC day, not a flat duration --
`ttlUntilNextUTCMidnight` (case_service.go).** By explicit product decision, a day's count
only needs to be correct as of whenever it was last computed, not refreshed on any shorter
cycle -- "today" is cached for up to 24h, same as a fully-elapsed day's `caseVolumeTrendStableTTL`
(120 days) would suggest, except capped at the real day boundary: a flat duration written a few
minutes before midnight would otherwise still read as "valid" well into the next calendar day,
serving a snapshot of a day that's already over instead of forcing the one-time recompute that
actually finalizes it. The cap guarantees that recompute happens on the very first request after
midnight, on any pod, regardless of how recently "today" had last been refreshed before the day
ended -- once recomputed past midnight, the day is cached under `caseVolumeTrendStableTTL`
instead, since by then it's no longer `today`.

**Deliberately NOT keyed by caller identity -- and `CaseVolumeTrend` enforces, not just
assumes, that every caller is `Unrestricted`.** The portal-wide count is correct for everyone,
so a day's cache entry is shared globally, keyed only by the request's own filters (a plain
JSON encoding of `SearchCasesFilters`) and the day itself -- see `service.CaseVolumeTrendCache`'s
own doc comment. This is only safe because no caller ever gets a scope-restricted result cached
under that scope-independent key: `CaseVolumeTrend` calls `RequireInternalCaller` (the same gate
`GetCaseFeedback` in this same file already uses) before doing anything else, so a restricted
caller is refused with a 403 before the repository -- and therefore the cache -- is ever reached.
Without this, a restricted caller's own scope-filtered result (the repository call below still
takes `scope` and applies it) would get cached under the filters-only key and served back to the
next caller for the same filters regardless of THEIR scope -- a cross-tenant leak in either
direction, found and fixed by an automated security review rather than designed in from the
start. Don't add scope-based cache keys back without a real caller that needs per-caller counts;
doing so for a single-count, dashboard-wide endpoint like this one is needless complexity -- keep
the internal-only gate instead.

**The dashboard config decides which case types count, not this endpoint.** Like every
other widget-driving endpoint here, `CaseVolumeTrend` takes whatever `filters` the caller
sends and applies no default type exclusion of its own -- a caller that wants the "Case
Summary" dashboard's volume-trend widget to exclude announcements and service requests
(neither is a real support case) does so the same way `customerHealthCaseLikeTypes` already
does it elsewhere in this codebase: an inclusion-list `{"field": "type", "op": "in", "values":
["case", "engagement", "security_report_analysis"]}` filter, set in the dashboard's own JSON
config, not hardcoded into the endpoint.

## GET /reports/mttr: mean time to resolution by severity band

Backs a dashboard's MTTR numbers: for each severity band (`S1-S4`, `S1-S3`, `S1`, `S2`, `S3`,
`S4`, plus `S0`/catastrophic as its own band; the two combined bands S1-S4 and S1-S3 never include S0, so the overall figure keeps its original meaning), the average time from a case's `created_on` to the
**last** time it entered Solution Proposed, over cases whose last such entry falls within a
trailing window: `months` (`1`/`3`/`6`/`12`) or `days` (`7`), exactly one of them -- anything else is a 400; the response's `windowMonths` is 0 and `windowDays` set for a day window. An optional
repeated `creTeamId` query param restricts to cases whose account's CRE team
(`account.cre_team_id`) is one of the given `"group"` ids; omitted, every team is included.
`internalOnly`-gated at the route, like `/reports/long-open-cases`, and not registered at all
under `DATA_SOURCE=servicenow` -- it reads the Postgres case/`work_item_activity` tables only.

**Filtered by when a case was resolved, not when it was created.** An earlier case-created-date
filter was considered and rejected: a case opened four months ago and resolved last month should
count toward a 3-month MTTR, because the metric answers "how fast are we resolving things
lately" -- filtering on `created_on` instead would exclude it and bias the average toward only
recently-opened, already-fast cases. The same trade-off was seen on real data: counting only cases
opened in the window left out the older cases resolved in it, and made the figure look faster
than the support actually delivered (one severity read about 4 days instead of about 10).

**Only cases that are resolved now.** A case counts only while its current state (`"case".state`) is
Solution Proposed or Closed. A rejected proposal sends the case back (e.g. to Work In Progress) but its
earlier Solution Proposed entry stays in `work_item_activity`, so without this check the case would count as
resolved at that earlier time. It counts again once it is proposed again or closed. The check is on the
`"case"` row the query already joins by primary key, after the window has narrowed the rows.

**"Last entry", not "first entry", into Solution Proposed.** A case can be proposed a solution,
have it rejected (bounced back for more work), and have a later proposal actually stick before
the case closes. `work_item_activity` has no explicit "rejected" state -- it only logs state
transitions, not why a case left one -- so there is no way to tell "the customer rejected it"
apart from "we pulled it back for more work" from this table alone. Given that, `MAX(created_on)`
per case (not `MIN`) is the deliberate choice: it measures how long the case actually took to
reach a proposal that held, not how fast the first (possibly rejected) attempt was -- the explicit
call made when this was raised as an open question.

**Matches both casings the column actually carries.** `work_item_activity.new_value` for a
state entry is written as either the raw enum label (`SOLUTION_PROPOSED`) or the display label
(`Solution Proposed`), depending on the write path, confirmed directly against prod (roughly
90k rows of the former, ~1.5k of the latter). `LOWER(new_value) IN ('solution_proposed',
'solution proposed')` catches both -- the same case-insensitive convention the case search's own
`stateEntered` filter already uses (see that filter's own comment in `case_repo.go`), served by
the same partial index, `idx_work_item_activity_state_entered` (migration 0283).

**`work_item_activity` has `FORCE ROW LEVEL SECURITY`.** A plain `psql` session with no
`app.is_internal` session variable set sees zero rows from this table, not an error -- looking
empty when it is not. `MTTRReportService.BuildReport` runs its repository read under
`repository.WithSystemIdentity(ctx)` for exactly this reason, same as the long-open-cases report;
a raw query against this table (e.g. ad hoc investigation) needs the identical session variable
set, or it will silently read as empty.

`internal/domain/mttr_report.go`, `internal/repository/mttr_report_repo.go`,
`internal/service/mttr_report_service.go`, `internal/handler/mttr_report_handler.go`.

## Who may de-escalate a case: team leads and the `case_deescalator` role

De-escalating is allowed for the leads of the case's own ABT team (`team_member` role `lead` on
`account.cre_team_id`, `teamLeads` on `GET /cases/{id}/escalations`) **and** for anyone an admin named: holders of
the stored role `case_deescalator` (no migration seeds it: the first admin grant creates the role row, by name), returned as `deescalators` (active internal users only) on the
same response, so the portal decides from one read. A CSM admin manages the list through
`GET /case-escalation-access/deescalators` and `PUT`/`DELETE /case-escalation-access/deescalators/{userId}`
(`CaseEscalationAccessService`): all three are gated on the caller's client id (`CSM_PORTAL_BACKEND_CLIENT_ID`) plus a
forwarded signed-in person, exactly as portal banners are (`requireCSMPortalBackendCaller`), not on `AUTH_ADMIN_ROLES` or the
stored `admin` role: csm-portal-backend's `PermAdmin` gate on these routes is the one admin check, so a second,
separately-configured role list here cannot disagree with it (it did: a real admin got a 403 from an unset copy). Any other
caller is refused. A grant needs an active internal user; both changes are idempotent and audited; a deactivated person
(`is_active = FALSE`) is refused even through the portal backend. A holder who stops being active internal staff is listed as `active: false` (so
it can be removed) and is left out of `deescalators`. Escalating is unchanged (any internal engineer).
entity-service does not enforce de-escalation itself, as before: csm-portal-backend decides from this response.

## Salesforce Account ingest

`POST /salesforce/events` accepts the ASB envelope `{eventType, entity, referenceId}`
from `sales-apex-trigger-subscriber`, which dual-forwards every envelope to
ServiceNow and to this endpoint. The subscriber has no `dataSource` switch.
Wired in `internal/server/routes.go` only when entity-service
`DATA_SOURCE=postgres`, a pool is available, and all four `SALES_ENTITY_*`
vars are set — the same optional all-or-nothing style as Event Hub.
`Config.Validate` rejects a partial REST sales-entity-service set at startup.

`internal/salesentity` uses stdlib `net/http` and an OAuth2 `client_credentials`
grant, then REST `POST /customer-search` with `{ids, isRealTime: true, limit: 1}`
against Choreo id `sales/sales-entity-service` (not GraphQL
`sales/entity-graphql-service`). Token is refreshed on 401. An empty
search result on CREATED/UPDATED/RESTORED is a 503 so the caller can retry
(the event can arrive before Salesforce commits). This service does not call
Salesforce REST; the REST sales entity-service does.
Non-Account entities return 204 and are ignored (do not 400 — ASB would
retry forever).

**What the Account branch writes** (`upsertAccount` + `mapSalesEntityCustomer` in
`salesforce_event_service.go`, `UpsertFromSalesforce` in `account_repo.go`). The
UPDATE lists only Salesforce-owned columns; `account_repo_salesforce_test.go` pins
the list.

- Plain assignment (a value cleared in Salesforce clears here): `name`, `sf_id`,
  `industry`, `region`, `global_pod`, `phone` (a value over 64 characters keeps the
  stored phone), `sales_region`, `sub_region`, `life_cycle` (`status`),
  `naics_industry`, `sub_industry`, `classification`, `technical_owner_id`, the
  billing address (`street`, `city`, `state_province`, `postal_code`, `country`),
  `account_manager_id` (`owner.email`), `activation_date`, `lost_date`, `lost_reason`,
  `primary_partner_sf_id` (`primaryPartnerAccountId`, migration 0291).
  Also plain assignment: `customer_success_manager_id` (`csmEmail`),
  `secondary_technical_owner_id`, `renewal_account_manager_id`
  (`renewalManager.email`), `account_vertical`, `lost_reason_category`,
  `deactivation_date`. A NULL cleared in Salesforce clears the column. For the
  three person columns only, an empty email clears but an email CSM cannot resolve
  to a user (no match, provisioning off or failed) keeps the stored value
  (`Keep*` flags on `SalesforceAccountUpsert`, `$33`-`$35`); the event still succeeds.
- Never written: `number` on an existing row (a new row gets the Salesforce Id,
  decision D9), `cre_team_id`, `sre_team_id`, `support_tier`, `support_timezone`,
  `suspension_process_state`, the two AI flags, `drive_location`.
- Person references resolve by email against `"user"` (`LookupUserIDByEmail`); an
  email with no user logs a WARN with the role and email, and writes NULL
  (`account_manager_id`, `technical_owner_id`) or keeps the stored value (the three
  person columns above).
- A value longer than its VARCHAR column (`accountColumnLimits`) or a date that does
  not parse (`2006-01-02`) is written as NULL with a WARN, so one bad field cannot
  fail the event.
- A customer with no name is acknowledged (204, no retry, no dead letter), logged,
  and recorded FAILED in `salesforce_ingest_state`.

**Duplicate guard and ledger.** CREATED/UPDATED/RESTORED run `shouldSkipIngest`
with entity `account` and the customer's `lastModifiedDate`, then write the account
row and a SUCCEEDED ledger row in one transaction; a failed write records FAILED
(best effort) and returns the error so Service Bus redelivers. `EnsureAccount`
writes without the guard (the row is known to be missing).

**DELETED** sets `account.deleted_on` (migration 0171, decision D7) and writes a
DELETED ledger row in one transaction, stamped with the current time or the recorded
version when that is later (Salesforce's clock can run ahead of ours), so the row
really becomes DELETED and the RESTORED that follows is not skipped. No Sales Entity
read. `deactivation_date` is not touched: it is Salesforce's contract end date. Any
later CREATED/UPDATED/RESTORED clears `deleted_on`. Never `DELETE FROM account`
(project → account is `ON DELETE CASCADE`). `SearchAccounts` excludes
`deleted_on IS NOT NULL`; `GetAccountByID`, `LookupAccountIDBySfID` (so
`EnsureAccount`), the partner lookup and the joins from projects/cases/global search
still see the row.

**Primary partner and life cycle on the account reads.** `hasPrimaryPartner` on
`GET /accounts/{id}` and `POST /accounts/search` is `primary_partner_sf_id IS NOT NULL`;
it used to be "any partner link in `account_relationship`", which has no primary
marker and overstated it for an account with a non-primary partner. The column fills
only when the Account ingest writes the account, and until then `hasPrimaryPartner`
reads false. Its only reader is ACP's CSM-only mode (`ACP_SALES_ENTITY_READS=off` in
csm-scheduled-tasks), where it moves an invoice suspend date. Both reads also return
`lifeCycle` (`account.life_cycle`), and the opportunity and project-opportunity link
reads return `sfId` (`sf_opportunity.sf_id`, `sf_opportunity_link.link_sf_id`), all
`null` on the ServiceNow data source.

**Backfill after 0291: `POST /salesforce/accounts/{sfId}/refresh`, not replayed events.**
A replayed `UPDATED` event for an account the ledger already holds at that version is
skipped by the duplicate guard, so it never writes the new column. `RefreshAccount`
(`salesforce_account_refresh.go`) writes the account from its current Salesforce record
with the guard off; incoming events keep it. Internal callers only, registered only
with the Account ingest on; it does not refresh partner links. Call it once per account
(`SELECT sf_id FROM account WHERE sf_id IS NOT NULL AND deleted_on IS NULL`). Every
refresh stamps the account's ledger row (`updated_on`, and `status` FAILED when the
write failed), so before turning on ACP's CSM-only mode this must return 0, or only
accounts that are known to be broken (`<start>` = when the backfill began):

```sql
SELECT COUNT(*) FROM account a
LEFT JOIN salesforce_ingest_state s ON s.entity = 'account' AND s.sf_id = a.sf_id
WHERE a.sf_id IS NOT NULL AND a.deleted_on IS NULL
  AND (s.updated_on IS NULL OR s.updated_on < '<start>' OR s.status <> 'SUCCEEDED');
```

### One row per sf_id

`sf_id` is not unique, so every ingest write and parent lookup updates ONE row by `id`;
the tie-break lives in `internal/repository/sf_id_resolve.go`. Deletes still hit every copy.

## Salesforce membership ingest and onboarding steps

The same `POST /salesforce/events` endpoint also ingests customer **memberships**
— Salesforce `Project_Contact__c` (a Contact's membership of a project) and
`Contact` — when `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED=true`. Off by default:
`routes.go` then constructs the service with `NewSalesforceEventService`, which
acknowledges those entities with 204 and ignores them (the behaviour before this
branch existed). On, it uses `NewSalesforceEventServiceWithMembershipIngest`
with a `service.MembershipIngest` (membership repo, onboarding-step repo, the
same `salesentity.Client`, the Contact writer's `SalesforceContactRepository`,
and the optional `eventPublisher`). This is the
**only** writer of customer memberships into Postgres: the customer portal and
the hourly reconcile job never write these tables themselves, they replay the
envelope (`{eventType, entity: "Project_Contact__c", referenceId}`) to this
endpoint and let the ingest re-read Salesforce.

**Entity dispatch** (`salesforce_event_service.go` → `salesforce_membership_ingest.go`;
entity names are matched case-insensitively, `Project_Contact` is accepted as
an alias of `Project_Contact__c`, and the raw value is logged):

| Entity | Event | Action |
|---|---|---|
| `Project_Contact__c` | CREATED / UPDATED / RESTORED | `GetProjectContact` (REST `POST /project-contacts/search`) then `GetContact` (`POST /contacts/search`) → `ProjectMembershipRepository.Upsert` in one transaction → DATABASE step → publish `project_contact.invited` if the state is INVITED / RE-INVITED. It is published to **`PROJECT_EVENT_HUB_TOPIC`** (default `project-events`), not the shared `EVENT_HUB_TOPIC`: onboarding gets its own topic so a case-event backlog cannot delay an invitation, and its dead-letter queue can be watched on its own. Same broker and credentials, same failure recording — only the topic differs, and csm-notification-service consumes it with its own consumer group. |
| `Project_Contact__c` | DELETED | `project_contact.state = DEACTIVATED` for that `sf_id`, and in the same transaction the user's account-level admin role is re-derived (`syncDerivedAdminRole`; the contact is read for its classification and `isCsAdmin`, and an unreadable contact leaves the roles alone); unknown id is a no-op (still 204). Never `DELETE FROM` |
| `Contact` | CREATED / UPDATED / RESTORED | The Contact writer (below): `GetContact` once, write `"user"` / `account_contact` / contact-derived roles + ledger, then the CREATED/UPDATED path above for each of its `memberships` **with the fetched contact** (no second read); every membership is attempted, the first error is returned |
| `Contact` | DELETED | No fetch: `account_contact.is_active` and `"user".is_active` = FALSE by `sf_id`, ledger stamped DELETED. Never a hard delete |
| anything else | any | 204, ignored |

An empty sales-entity-service result is a 503 (the ASB event can arrive before
Salesforce commits), the same posture as the Account branch.

**Duplicate-event guard.** Salesforce emits several UPDATED events per save and
the portal replays the envelope after its own write, so the same version
arrives more than once. `ingestMembership` parses the record's
`lastModifiedDate` (`2026-09-18T06:37:07.000+0000`, `parseSalesforceLastModified`)
and skips the upsert (204) when the membership's DATABASE step is `SUCCEEDED`
with an `eventModifiedOn` that is not older. A `FAILED` step never blocks a
retry. An unparseable date logs a warning and just runs the (idempotent)
upsert with `now()`.

**The upsert** (`repository/project_membership_repo.go`, actor
`domain.SalesforceSyncActor` = `salesforce-sync`) resolves every row by natural
key first and stamps `sf_id` on the way, so the same envelope can be replayed
any number of times and old rows that pre-date the flow get their `sf_id`
back-filled instead of duplicated:

1. `project` by `key` (the Salesforce subscription key), then by `sf_id` → 404.
2. `account` by `sf_id = contact.customerId`; a non-PARTNER membership falls
   back to the project's own account → 404. (The Contact writer, which runs
   first on a Contact event, ensures the contact's account with
   `EnsureAccount`; this step does not.)
3. `"user"` by `sf_id`, else by `LOWER(email)` — exactly one (`"user".email` is
   not unique; two matches are a 409 rather than a guess) — else inserted with
   `user_name = lower(email)`, `is_active = true`, `is_system_user =
   isCsIntegrationUser`. An existing row gets name / email / `is_system_user`
   refreshed, **never `user_name`** (it is the join key to `account_contact`).
4. Global roles (`user_role`, `mapGlobalRoles`): always `external`, plus
   `partner` when the **contact's account classification** is `Partner`
   (case-insensitive) and `customer` otherwise — decision D1, the ServiceNow
   script's basis; it used to follow the membership type (`PARTNER CONTACT`).
   `{customer, partner}` is a managed pair (`ManagedGlobalRoles`): the other
   half is revoked, so a reclassified account flips the role. When the
   classification is unknown (a portal write that has just created the
   contact) the contact is a customer and nothing is revoked. An integration
   user gets no global roles at all and nothing is revoked. A role name
   missing from the `role` table is a 503 naming it — the ServiceNow sync
   seeds those rows. The admin role is **not** decided at this step — see
   step 8.
5. `account_contact` by (`sf_id`, account), else (account, `LOWER(user_name)`),
   else inserted (`is_active = true`). `is_primary_contact` is Salesforce's
   `isPrimaryContact` on insert and update; when Sales Entity sends none it is
   FALSE on insert and left alone on update (the portal writes send none).
6. `project_contact` by `sf_id`, else (project, account_contact), else
   inserted; `email` and `state` (`INVITED` / `REGISTERED` / `RE-INVITED` /
   `DEACTIVATED`, `normalizeMembershipState`; anything else is a 400) updated.
7. Project groups (`project_contact_group`, `mapProjectGroups`, §6.4 of the
   onboarding design): `Portal user` + `Security Contact` → `Full Access`;
   `Portal user` → `General Access`; `Security Contact` → `Security Only`;
   `Lead` additionally → `Lead User Group`; `Admin` additionally → `Admin`
   (the group carrying the `ADMIN` project role, migration 0128 — `Admin`
   used to be global-only and recorded nothing per project); `Business
   Contact` additionally → `Business Contact  Group` (**two spaces**, the name
   ServiceNow gave it and the one stored in `project_group`, matched exactly;
   it carries the `BUSINESS_CONTACT` project role), so a contact can be, say,
   Portal user + Business Contact. The six labels with no CSM group (Business
   Owner / Promoter / Detractor, Technical Owner / Champion / Detractor) are
   ignored by decision D2; they and any unknown label are logged once per
   membership (`ignoredRoles` at info level, `unknownRoles` as a warning) and
   never fail the ingest. The row set is replaced. A missing `project_group`
   row is a 503. `salesforceRolesForGroups` maps the group back to `Business
   Contact`, so a portal deactivation that writes the stored roles back to
   Salesforce keeps it; the portal writes do not accept it as input.
8. The derived account-level admin role (`syncDerivedAdminRole`), run
   **after** step 7 so the membership just written counts: the user is an
   admin when any of their live memberships carries the ADMIN project role or
   the contact's `isCsAdmin` is set; the role is `partner_admin` for a
   Partner-classified account and `customer_admin` otherwise (the same basis
   as step 4), and the other one is always revoked. See "Admin is a project
   role" below for the bugs this replaced.

The DATABASE `onboarding_step` is written **inside the same transaction**
(`upsertOnboardingStep` takes a `querier`, satisfied by both the pool and a
`pgx.Tx`), so it can never disagree with the rows. On failure the ingest writes
`DATABASE = FAILED` with `lastError` best-effort and returns the original error.
`project_contact.invited` (`events.ProjectContactInvitedPayload`: membership /
contact Salesforce ids, email, given / family name, project name and key, the
raw Salesforce roles, `isIntegrationUser`, `type`, `eventModifiedOn` = the
membership's Salesforce LastModifiedDate, and an optional `resend` marker) is
published only after the transaction committed, only for INVITED / RE-INVITED,
**and only when this event actually moved the membership into that state** —
the ingest created the `project_contact` row
(`SalesforceMembershipUpsertResult.CreatedProjectContact`), or the row's
stored state before the upsert
(`SalesforceMembershipUpsertResult.PreviousState`) was something else; a nil publisher
skips it, a publish failure is logged (and recorded by
`EventPublisherService`), never returned. csm-notification-service consumes it,
provisions the Asgardeo user via the SCIM service and sends the invitation,
then records IDENTITY and EMAIL through the endpoints below (SKIPPED for an
integration user).

**Echo suppression — the STATE TRANSITION is the signal, not the row insert.**
Every portal membership write (below) also writes Salesforce, and every
Salesforce write comes back here through the Service Bus subscriber as an
ordinary CREATED/UPDATED envelope. By the time that echo lands the row already
exists **and already carries the new state**, because the portal write wrote
both first — so `PreviousState` equals the state the echo carries and nothing
is published. Publishing for it would have csm-notification-service send a
**second invitation e-mail for the one invitation the customer admin sent** —
one click, two mails. An echo updates the row silently instead. A genuinely
Salesforce-originated invitation (someone invited in Salesforce itself, or the
historical backfill) still creates the row here and still publishes.

This used to gate on `CreatedProjectContact` alone, which silently dropped
**re-invitations made in Salesforce**: those move an existing DEACTIVATED row
to RE-INVITED, so no row is created and the person was never told. Comparing
the previous state catches that case (DEACTIVATED → RE-INVITED differs, so it
publishes) while still suppressing the portal's own echo (RE-INVITED →
RE-INVITED is unchanged, so it does not). Do not put the insert-only condition
back.

**Contact who already signed in:** Salesforce saves their new membership as REGISTERED. It still gets `project_contact.invited` (existing-account email) when the row is new (created < 24 h ago in Salesforce) or comes back from DEACTIVATED, but not on RESTORED. The portal invite stores the REGISTERED state Salesforce returns and publishes.

`project_contact.registered` (`events.ProjectContactRegisteredPayload`) is published the same way, only on an
existing row moving INVITED / RE-INVITED → REGISTERED; csm-notification-service sends the Welcome email (step `WELCOME_EMAIL`).

**Schema prerequisite**: the `sf_id` columns on `"user"`, `account_contact`
and `project_contact` come from the csm-sync migration 0076, which is not in
this repo's `migrations/`; the ingest fails at the first `SELECT ... sf_id`
without it. `role` must contain `external`, `customer`, `partner`,
`customer_admin`, `partner_admin`; `project_group` must contain the groups
above (`Business Contact  Group` included, for a membership carrying that
label).

### The Contact writer

Before it, a Contact event only refreshed the contact's existing memberships,
so a contact with no membership (how a commercial or billing contact is
onboarded) wrote nothing to CSM. The Contact writer
(`internal/service/salesforce_contact_ingest.go`,
`repository.SalesforceContactRepository`) owns a contact's `"user"` and
`account_contact` rows and the contact-derived part of `user_role`, under the
same `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED` flag; the membership
upsert stays the only writer of `project_contact`.

CREATED / UPDATED / RESTORED (`ingestContact`):

1. `GetContact` once. Sales Entity fields read beyond the membership path's:
   `isPrimaryContact`, `accountId` (else `account.id`), `account.classification`.
   `userActive` is decoded ahead of the Sales Entity release that exposes it
   and is not written yet.
2. Duplicate guard: `shouldSkipIngest` on the ledger (entity
   `domain.SalesforceIngestEntityContact` = `contact`) with the contact's
   `lastModifiedDate`. A duplicate skips the contact write but **not** the
   membership fan-out, so a membership that failed on the first delivery is
   retried by the redelivery (each membership has its own guard).
3. No account on the contact: logged, nothing written (account_contact needs
   one), fan-out still runs. Otherwise `EnsureAccount` on the contact's
   account; a failure (`NotFoundError` when the account is not in CSM and the
   Account ingest is off) records the ledger FAILED and fails the event, so
   Service Bus redelivers it, and the delayed-retry job re-runs it through
   `RetryContactIngest` once the account lands. A contact with no email (400)
   or a failed write also fails the event (not retried by the job).
4. One transaction, under a transaction-scoped advisory lock on the contact
   `sf_id`: `"user"` via `upsertMembershipUser` (by `sf_id`, then unique email;
   `user_name` never renamed; a user this writer soft-deleted — ledger
   DELETED — is reactivated, nobody else's `is_active` is touched); global
   roles via `syncGlobalRoles` with the managed `{customer, partner}` pair;
   `account_contact` via `upsertAccountContact` with `is_primary_contact`;
   the account move — the contact's active `account_contact` rows on other
   accounts go `is_active = FALSE`, **unless** the contact still holds a live
   (non-DEACTIVATED) membership on a project of that account (a partner
   contact legitimately keeps a row there); `syncDerivedAdminRole`; the ledger
   row SUCCEEDED.
5. Fan out to `contact.memberships` through `ingestMembership`, passing the
   fetched contact (re-read only if it is not the membership's own contact).
   The fan-out re-points each membership at the new account's
   `account_contact`.

Integration users keep the ingest's behaviour: a `"user"` with
`is_system_user = TRUE` and an `account_contact`, no global roles, no admin
decision.

DELETED (`deactivateContact`): no fetch (Salesforce hides deleted records).
`account_contact.is_active` and `"user".is_active` go FALSE by `sf_id`, and the
ledger row is stamped DELETED, keeping its recorded version (or now, for a
contact never ingested), so a later RESTORED is not skipped as a duplicate.
Nothing is hard-deleted: `project_contact` and `onboarding_step` reference these
rows. Roles are left alone (Salesforce deletes the memberships with their own
events).

**Onboarding steps API** (`onboarding_step`, migration 0118; Postgres-only,
404 without a pool, like `scheduled_task_run`): one row per
(`membershipSfId`, `step`), `step` ∈ IDENTITY / DATABASE / EMAIL /
REGISTRATION, `status` ∈ SUCCEEDED / FAILED / SKIPPED, `attemptCount`
incremented on every rewrite, `eventModifiedOn` = the Salesforce version the
write was based on.

- `PUT /onboarding-steps/{membershipSfId}/{step}` — body `{status, lastError?,
  eventType, eventModifiedOn, email, contactSfId?, projectId?,
  projectContactId?}` → 200 with the row. `lastError` is dropped unless
  `status` is FAILED (a stale error must not outlive a success) and truncated
  to 1000 characters (runes). Every method requires an internal caller
  (`AccessScope.Unrestricted`, i.e. `M2MClientIDs`); anyone else
  gets 403. `created_by`/`updated_by` is `onboarding-step-api` —
  callers are internal services, no identity is derived from the request.
- `GET /onboarding-steps/{membershipSfId}` → `{steps: [...]}` in step order; an
  unknown membership is an empty list, not a 404.
- `POST /onboarding-steps/search` — `{filters: {projectId?, membershipSfIds?,
  statuses?}, pagination}` → `{steps, total, limit, offset}`, newest first,
  `normalizePagination` (limit 20, max 50).

## Salesforce ingest ledger and the delayed-retry job

`salesforce_ingest_state` (migration 0170) is the per-record ledger of the
Salesforce ingest for every object that is not a membership (memberships keep
using `onboarding_step`). One row per (`entity`, `sf_id`), where `entity` is the
CSM table the record lands in (`domain.SalesforceIngestEntityAccount` = `account`,
`domain.SalesforceIngestEntityContact` = `contact` for the Contact writer, which
writes two tables; more to come per family); `status` ∈ SUCCEEDED / FAILED (CHECK constraint),
`event_modified_on` = the Salesforce `LastModifiedDate` the last write was based on,
`attempt_count` = consecutive failures (up while the row stays FAILED, back to 1 on
a success or on the first failure after one, so a record Salesforce saves often
never reaches the retry cap by succeeding). `repository.SalesforceIngestStateRepository`
(`Get`, `Upsert`, `ListMissingParentFailures`, `RecordRetryAttempt`) is generic over `entity`; a repository that writes
its own rows in a transaction records the ledger in that same transaction through
`upsertSalesforceIngestState(ctx, q querier, ...)`, like `upsertOnboardingStep`. The
upsert only moves the outcome columns when the incoming version is at least as new,
or the recorded row was stamped DELETED.

`shouldSkipIngest` (`internal/service/salesforce_ingest_guard.go`) is the duplicate
guard on that ledger, with `ingestMembership`'s three rules: skip when a SUCCEEDED
row's `event_modified_on` is not before the incoming version; a missing or
unparseable `LastModifiedDate` skips the guard (warning logged) and uses
`time.Now().UTC()`; a row last written by DELETED never blocks. FAILED rows never block.

`EnsureAccount(ctx, sfID)` on the Salesforce event service returns a parent
account's CSM id for a child ingest: it reads `account.id` by `sf_id`
(`SalesforceIngestSupport.Accounts`, wired regardless of flags); when absent and the
Account ingest is on it runs the ordinary `upsertAccount` and reads again; when
absent and the Account ingest is off it returns `NotFoundError`
`account not found for sfId "<sfId>"` — the prefix `repository.IsMissingParentError`
matches, so every child family's FAILED row is picked up by the delayed-retry job.

**The delayed-retry job** (`SalesforceIngestRetryWorker`,
`internal/service/salesforce_ingest_retry_worker.go`). Service Bus redelivers a
failed envelope five times within seconds, but a new project reaches CSM through
the ServiceNow sync up to five minutes later, so a membership on a brand-new project
dead-letters before its project exists. Started from `routes.go` (it needs the
membership-ingest-enabled service, publisher included) only when
`CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED=true` and
`SALESFORCE_INGEST_RETRY_INTERVAL` > 0; stopped by the `closePublishers` func
`cmd/api/main.go` calls on shutdown, before the producers close. Every tick (the
first one after one interval) it reads DATABASE steps with status FAILED, a
`last_error` starting "project not found" / "account not found", `updated_on`
older than the interval and `retry_count` < 12
(`OnboardingStepRepository.ListMissingParentFailures`), and re-runs
`ingestMembership` for each as UPDATED (`RetryMembershipIngest`), 30s timeout each,
at most 100 per tick. Each failed re-run counts one retry (`RecordRetryAttempt`:
`retry_count` + 1, `updated_on = now()`, `last_error` kept, while still FAILED);
redeliveries and new events never add to `retry_count` (migration 0174), and a
successful project/account ingest resets it on the rows whose error names that parent
(`RequeueMissingParentFailures`). So a parent that never arrives stops being retried after about an
hour at the default. FAILED ledger rows are read the same way
(`SalesforceIngestStateRepository.ListMissingParentFailures`, which applies the
registered-retrier, missing-parent and attempt-cap filters in SQL before the batch
limit, so a backlog of rows the job would skip cannot starve eligible ones) and handed to
`EntityRetriers[entity]`; `opportunity`, `linked_opportunity`, `invoice` and `opportunity_line_item` register one each
(`RetryOpportunityIngest`, `RetryLinkedOpportunityIngest`, `RetryInvoiceIngest`, `RetryOpportunityLineItemIngest`) when `CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED=true`, `project` one
(`RetryProjectIngest`) when `CSM_MIGRATION_SALESFORCE_PROJECT_INGEST_ENABLED=true`, and `contact` always
registers one (`RetryContactIngest`: the whole Contact writer as UPDATED, fan-out
included; it runs under the membership flag the job already requires), and
`account_partners` registers one (`RetryPartnerRefresh`) when
`CSM_MIGRATION_SALESFORCE_PARTNER_INGEST_ENABLED=true`. Other
entities are only counted (the Account ingest records FAILED rows but has no parent to wait for, so it
registers none).

## Salesforce Opportunity ingest

`POST /salesforce/events` acts on `Opportunity` envelopes when
`CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED=true` (off by default: they are
acknowledged and ignored). Code: `internal/service/salesforce_opportunity_ingest.go`
(attached to the event service with `WithOpportunityIngest` in `routes.go`),
`internal/repository/sf_opportunity_repo.go`, `GetOpportunity` in
`internal/salesentity/opportunity.go`. Plan: `docs/customer-onboarding/SALESFORCE_SYNC_PLAN.md` §7.

- **CREATED / UPDATED / RESTORED:** `POST /opportunities/search {id, limit: 1}` on the
  REST Sales Entity (empty result = `ServiceUnavailableError`, so Service Bus
  retries), then `shouldSkipIngest` on the ledger with entity `opportunity`, then
  `EnsureAccount(customerId)`, then one transaction that writes `sf_opportunity`, its
  line items and the SUCCEEDED ledger row.
- **`sf_opportunity`** by `sf_id` (not unique): advisory lock `"sf-opportunity:"+sfId`,
  update every row with the `sf_id`, else insert with `gen_random_uuid()`;
  `created_by`/`updated_by` = `salesforce-sync`, `sync_time_stamp = now()`. Written:
  `name`, `account_id`, `stage`, `is_won`, `close_date` (= `supportAccountEndDateRollUp`,
  not Salesforce `CloseDate`: what the ServiceNow script stored, decision D6),
  `eula_version`, `eula_version_decimal` (first `\d+\.\d+` in the version; `3.4` when
  the version is empty; NULL when it has no decimal). When Sales Entity does not send
  the `eulaVersion` key at all (a build without the field) both EULA columns are kept.
  **Never written:** `type`, `owner`, `engagement_code`, `query_hour_state`
  (ServiceNow-derived; `TestSfOpportunitySQL_NeverTouchesServiceNowColumns` pins the
  column lists). Values longer than their VARCHAR (migration 0080) are truncated and logged.
  Migration 0254 widened the line-item columns to fit the upstream field lengths:
  `name` is VARCHAR(376); `eng_product_code`, `product_name` and `product_code` are VARCHAR(255) (`eng_product_code`
  is a comma-separated list of product abbreviations and runs past 200 characters) and
  `product_description` is TEXT, never truncated. `product_unit`, `classification` and
  `environment` stay VARCHAR(40).
- **Line items (derived path):** the embedded `subscriptionLineItems` replace the
  opportunity's `sf_opportunity_product` rows as a set, in the same transaction:
  update by `line_item_sf_id` (else insert), then delete the rows under this
  `opportunity_id` the list does not mention. Written: `name`, `product_name`,
  `quantity`, `service_start_date`, `service_end_date`, `product_code`,
  `product_description`, `product_family`, `product_unit`, `eng_product_code`,
  `product_sf_id`, `classification`, `environment`, `total_price`. **Never written:**
  `development_support_hours`, `engagement_code`. With duplicate `sf_opportunity` rows
  for one `sf_id`, the row "One row per sf_id" picks owns the line items. Standalone `OpportunityLineItem`
  events are handled too (see "Standalone OpportunityLineItem" below).
- **DELETED:** hard delete `sf_opportunity WHERE sf_id = $1` (FKs cascade line items
  and project links, null invoices) plus a DELETED ledger row, in one transaction;
  a never-ingested opportunity is acknowledged and logged.
- **Failures:** an error after the fetch writes a FAILED ledger row (best effort,
  outside the rolled-back transaction). A missing account (Account ingest off) fails
  with `NotFoundError` "account not found for sfId ..." so the delayed-retry job
  re-runs it; with the Account ingest on, `EnsureAccount` ingests the account first.
  The retry job itself only runs while the membership ingest is on.
- **Duplicate guard:** the REST Sales Entity does not return `lastModifiedDate` for
  opportunities yet, so today the guard is skipped with a warning and the idempotent
  upsert runs on every event; it starts working once Sales Entity sends the field.
- **`Linked_Opportunity__c`** (also `Linked_Opportunity`), same flag:
  `internal/service/salesforce_linked_opportunity_ingest.go` (`WithLinkedOpportunityIngest`),
  `internal/repository/sf_opportunity_link_repo.go`, `GetLinkedOpportunity` on
  `POST /linked-opportunities/search`. CREATED/UPDATED/RESTORED: guard with entity
  `linked_opportunity`, resolve the opportunity through the shared `ensureOpportunity`
  (see "Invoice__c" below; the script's `_initOpportunity`), the project through
  `EnsureProject` (missing project with inserts off = `NotFoundError`, re-run by the retry
  job, which registers `RetryLinkedOpportunityIngest`), then upsert `sf_opportunity_link` by
  `link_sf_id` under lock `"sf-opportunity-link:"+id`: `number` (= Name), `opportunity_id`,
  `project_id`, `sync_time_stamp`. A link without a project or opportunity id is recorded
  FAILED and acknowledged. DELETED: hard delete by the 18-character `link_sf_id` plus a
  DELETED ledger row; a never-ingested link is acknowledged.

## Salesforce Project ingest

`POST /salesforce/events` acts on `Project__c` envelopes when
`CSM_MIGRATION_SALESFORCE_PROJECT_INGEST_ENABLED=true` (off by default: acknowledged and
ignored). Code: `internal/service/salesforce_project_ingest.go` (`WithProjectIngest` in
`routes.go`), `internal/repository/salesforce_project_repo.go`, `GetProject` in
`internal/salesentity/project.go`. Plan: `docs/customer-onboarding/SALESFORCE_SYNC_PLAN.md` §6.

- **CREATED / UPDATED / RESTORED:** `POST /projects/search {id, limit: 1}` (empty result =
  `ServiceUnavailableError`), `shouldSkipIngest` with entity `project` (Sales Entity sends
  `lastModifiedDate`, so the guard works), `EnsureAccount(customerId)`, `project_type_id` by
  exact `project_type.name` (unknown label = NULL + warning; types are never created), then
  one transaction: advisory lock `"project-sf:"+sfId`, resolve the row by `sf_id`, else by
  `key` (the `sf_id` is stamped on a key match), update, ledger row.
- **Written (only):** `sf_id`, `key`, `name`, `account_id` (kept when Salesforce names no
  account), `start_date`, `end_date`, `description`, `project_type_id`,
  `compliance_violation_date`, `onboarding_go_live_date` (`Go_Live_Date__c`: CSM owns it and
  writes it to Salesforce, decision D4, so this mirrors it back), plus `updated_on`/`updated_by`.
  Closure states, `wso2_closure_state`, hour counters, onboarding fields, credentials,
  `number`, `is_active` are never in the UPDATE (`TestSalesforceProjectSQL_ColumnList`).
- **Update-only by default:** with `CSM_MIGRATION_SALESFORCE_PROJECT_INSERT_ENABLED` off a
  project CSM does not have is `NotFoundError` "project not found for sfId ..." plus a FAILED
  ledger row, which the delayed-retry job re-runs. On, it is inserted with
  `is_active = TRUE` and an id chosen as in the next bullet.
- **Insert id (datasource switch):** the row id is `gen_random_uuid()` in plain
  `DATA_SOURCE=postgres` (no lookup, nothing else changes). Under
  `DATA_SOURCE=postgres-servicenow-dual-write`, where the backing system keeps its own copy
  of every project (fed by another subscriber), a project that has to be INSERTED takes the
  id that system already uses, so ids converge and a later backing-system-first write that
  addresses the project by id lands on a real record. The datasource is the only switch (no
  env var). Mechanics:
  - `ProjectIngest.IDResolver` (`service.ProjectIDResolver`, nil unless dual-write; `routes.go`
    builds it and panics if dual-write has no integration client, since a nil resolver would
    silently insert random ids). The adapter is `internal/service/sn_project_id_resolver.go`
    (`POST /projects/search` with `filters.searchQuery = key`, id = `sysidToUUID(sys_id)`);
    the ingest sees only the generic interface.
  - **Pre-check, no transaction open:** before the upsert, `ProjectExists(sf_id, key)` (the
    same two arms the write resolves by). Only when neither row exists is the resolver
    called, so updates, replays and duplicates make no call. The id goes in
    `SalesforceProjectUpsert.InsertID`; the write still takes the `"project-sf:"+sfId`
    advisory lock and re-resolves, so two concurrent events for one project cannot make two
    rows: the loser finds the winner's row and updates it (its `InsertID` is ignored).
  - **Miss:** the backing system has no such key (or the lookup identity cannot see it):
    `NotFoundError` "project not found in the backing system for key ... yet", FAILED ledger
    row, so `IsMissingParentError` matches and the retry worker re-runs it (12 attempts, 5m
    ticks by default). `RequireInsertID` makes the write refuse an insert without an id too:
    in this mode a random id is never used. A lookup error (backing system down, malformed
    id, ambiguity) is not a "project not found" and is not retried by the worker; it is
    redelivered by the bus and visible as FAILED.
  - **Exact key match:** the endpoint's `searchQuery` is a substring match on name and key,
    so results are filtered in Go to `TrimSpace(key) ==` the Salesforce key,
    case-sensitive (as `project.key = $2` is). A key that differs only in case is a miss
    (logged), not a match. Up to 10 pages of 50 are scanned; more candidates is an error.
    Two distinct ids for one key is a `ConflictError`: nothing is guessed or written.
  - **Derived-id collision:** if a row already holds the derived id but matched neither the
    sf_id nor the key, it is never overwritten: the write returns a `ConflictError` naming
    both keys, inserts nothing and writes no ledger row in that transaction (the service
    records FAILED). Not retried by the worker; it needs a person.
  - **Lookup identity:** the ingest has no end-user token, so the call carries only the
    service bearer and the integration service uses its own service identity, which must see
    every project (the endpoint restricts a non-privileged caller to its own projects, so an
    under-privileged identity looks like a permanent miss). The endpoint also only returns
    projects with a key, a Salesforce id and a type recorded, so a project the backing system
    has not fully populated yet is a miss until it is.
  - **Cutover:** switching `DATA_SOURCE` away from dual-write (to plain `postgres`) removes
    the resolver: new projects then get random ids and no backing-system call is made.
- **Empty `Project_Key__c` (decision D5):** refused: FAILED ledger row with the reason,
  event acknowledged (no retry can fix it).
- **DELETED:** `is_active = FALSE` on every row with the (18-character) `sf_id` plus a DELETED
  ledger row. RESTORED, or any upsert whose previous ledger row is a successful DELETED (or a
  failed RESTORED), sets `is_active = TRUE` again, in a separate statement touching only
  rows where it is FALSE.
- **`EnsureProject(sfId)`:** lookup by `sf_id` (`SalesforceIngestSupport.Projects`,
  flag-independent); when missing and the project flag and insert switch are both on, the
  project is fetched and upserted first. Otherwise `NotFoundError`. The membership ingest
  calls it when its upsert fails with "project not found" and retries the membership once;
  with inserts off it keeps the original error for the retry job.

### Invoice__c (same flag)

`Invoice__c` (also accepted as `Invoice`) envelopes are handled under
`CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED` too. Code:
`internal/service/salesforce_invoice_ingest.go` (`WithInvoiceIngest`),
`internal/repository/sf_invoice_repo.go`, `GetInvoice` in `internal/salesentity/invoice.go`,
and `ensureOpportunity` in `internal/service/salesforce_opportunity_ensure.go` (shared by
the linked-opportunity, invoice and line-item families).

- **CREATED / UPDATED / RESTORED:** `POST /invoices/search {id, limit: 1}` (empty =
  retryable), guard on entity `invoice` (Sales Entity sends `lastModifiedDate`), then
  `ensureOpportunity(opportunityId)` — look up `sf_opportunity` by `sf_id`, and when
  missing run the Opportunity branch inline (which ensures the account) **without the
  duplicate guard**, as `EnsureAccount` and `EnsureProject` do: a missing row means the
  ledger's "already written" is stale (a cascade or an out-of-band delete), so the
  opportunity is re-ingested at its current version — then one
  transaction under `"sf-invoice:"+sfId`: update every `sf_invoice` row with the `sf_id`,
  else insert, plus the SUCCEEDED ledger row. Every data column is written (`name`,
  `description`, `classification` — VARCHAR(80), VARCHAR(255) and VARCHAR(40) since
  migration 0254, truncated with a warning —
  `opportunity_id`, `invoiced_amount`, `invoice_date`, `invoiced_due_date`,
  `original_invoice_due_date` = `originalInvoiceDueDate ?? dueDate`, `invoiced_paid_date`,
  `service_start_date`, `service_end_date`, `sync_time_stamp`). An invoice with no
  `opportunityId` is written with a NULL `opportunity_id` and a warning. Auto-created
  invoices are included (the standalone search does not filter them).
- **DELETED:** hard delete by `sf_id` (widened to 18 characters) plus a DELETED ledger
  row; a never-ingested invoice is acknowledged.
- **Never from the Opportunity event:** the invoices embedded in an Opportunity lack the
  invoice date, the parent id and the original due date, and leave out auto-created
  invoices, so they are ignored (plan §7).
- **Retry:** `invoice` registers `RetryInvoiceIngest` with the delayed-retry job when the
  flag is on; a missing account under the inline Opportunity ingest fails with the
  "account not found ..." prefix it matches.

### Standalone OpportunityLineItem (same flag)

`OpportunityLineItem` envelopes are handled under
`CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED` too. Code:
`internal/service/salesforce_opportunity_line_item_ingest.go` (`WithOpportunityLineItemIngest`),
`internal/repository/sf_opportunity_line_item_repo.go`, `GetOpportunityLineItem` in
`internal/salesentity/opportunity_line_item.go`.

- **CREATED / UPDATED / RESTORED:** `POST /opportunity-line-items/search {id, limit: 1}`
  (empty = retryable; no `opportunityId` = retryable), guard on entity
  `opportunity_line_item`, `ensureOpportunity(opportunityId)`, then one transaction under
  the **parent opportunity's** lock `"sf-opportunity:"+opportunitySfId` (the lock the
  derived set replace holds, so the two paths cannot both insert one line item) that runs
  the derived path's own UPDATE-by-`line_item_sf_id`-else-INSERT with the same mapping
  (`mapSalesEntityLineItem`) plus the ledger row. `development_support_hours` and
  `engagement_code` are never written.
- **DELETED:** hard delete by `line_item_sf_id` (18 characters), under the owning
  opportunity's lock when the row is stored; a never-ingested line item is acknowledged.
- **Retry:** `opportunity_line_item` registers `RetryOpportunityLineItemIngest` when the
  flag is on.

## Allocation events (`POST /customer-engagements/allocation-events`)

Ports ServiceNow `processAllocationEvent` for allocation-app events, in one transaction, exactly as ServiceNow does: allocation types 76/83 find or create the Firefighting engagement by engagement id; every other type finds by line item only, or skips. Internal clients only. A skip answers 200 with a `reason`; only 5xx is retryable. Migration 0187's unique indexes back the `ON CONFLICT` upserts that make repeats safe. Stages and tasks are not ported. Stop csm-sync's `u_customer_engagement*` jobs before turning the flag on: their `delete_sync` removes rows written here.

## ACP reopen (back to Open state)

The Account Closure Process (ACP: the `acp_closure` sub-cron of `operations/csm-scheduled-tasks`)
suspends a project when its end date passes (end-date track: `end_date_closure_state = CLOSED`) or an
invoice stays unpaid past its suspend date (invoice track: `invoice_due_date_closure_state =
SUSPENDED`). It never reopens one. The previous process reopened automatically on a renewal or a
payment ("Back to Open state" email); this ports that. Code: `internal/service/acp_reopen.go` (flow
and the daily check), `acp_reopen_rules.go` (the ACP rules), `acp_reactivation_drainer.go` (the
email), `internal/repository/acp_reopen_repo.go`, `acp_reactivation_outbox_repo.go`,
`internal/salesentity/acp_reopen.go`. Off unless `CSM_ACP_REOPEN_ENABLED=true` (with a database, a
Postgres-authoritative `DATA_SOURCE` and the `SALES_ENTITY_*` client, else a startup warning says it
stays off), and dry run unless `CSM_ACP_REOPEN_DRY_RUN=false`.

**Go live with the daily check.** `CSM_ACP_REOPEN_DRY_RUN=false` here and `ACP_REOPEN_CHECK_ENABLED=true`
in csm-scheduled-tasks are a pair: switch them on together. Without the daily check a reopen that fails
past Service Bus's redeliveries is never retried, a project set back to Open by hand is never finished,
and its stale "suspend" record is never cleared. This service cannot see the other flag, so a live
reopen logs a WARN at every start as the reminder.

- **Two ways it runs.** (1) After a `Project__c` or `Invoice__c` envelope on `POST /salesforce/events`
  (CREATED / UPDATED / RESTORED, never DELETED), once the ingest returned no error, whether or not the
  Project / Opportunity ingest flags are on (it reads Salesforce itself). (2) **The daily check**,
  `POST /acp/reopen-check` (any internal service credential, a client in `M2M_CLIENT_IDS`, via
  `serviceOnly`: a user token, internal or not, gets 403; csm-scheduled-tasks' `acp_reopen_check`
  sub-cron calls it
  page by page): every project whose `suspension_process_state` still records an ACP suspension is
  checked the same way (the caller calls again from `nextCursor` while `more` is true). It catches what an event missed (lost, dead-lettered, or sent while the check
  was off or in a dry run: switching the dry run off is followed by the next daily check reopening
  every "would reopen"), a reopen that failed, a project ACP suspended on data read just before a
  renewal arrived, and a project a person set back to Open (below). Body `{cursor?, limit?}` (limit
  default 10, max 50); answer `{checked, reopened, finished, skippedSetByHand, failed, failedProjectIds,
  nextCursor, more}`. A page short of time stops early, but only after its first project, so every call makes
  progress whatever `REQUEST_TIMEOUT` is; `more` says whether to call again.
- **A failure fails the Salesforce event** (live mode), so Service Bus delivers it again (five
  redeliveries within seconds, then the dead-letter queue): a customer who renewed or paid is reopened
  at once, not at the next daily check. The ingest before it is safe to run again. In a dry run, which
  wrote nothing, a failure is only logged. Bad data is never a failure (see the last point). An
  `Invoice__c` event first asks the database whether a project of that invoice has an ACP-suspended
  invoice track (`ACPSuspendedInvoiceTrackFor`: `sf_invoice` -> its opportunity -> `sf_opportunity_link`
  -> project); with none, which is nearly always, it makes no Salesforce call. When the local tables do
  not link the invoice to a project yet (the invoice, its opportunity or the link is missing), it falls
  back to "does any project have one", so the local tables can only narrow the check. A `Project__c` event costs one database read when the project
  is not ACP-suspended.
- **Suspension process overridden (`project.suspension_process_overridden`, migration 0281).** A
  CSM-owned `BOOLEAN NOT NULL DEFAULT FALSE`: when true, ACP must not evaluate the project. Exposed as
  `suspensionProcessOverridden` (always present, `false` by default) on `GET /projects/{id}` and
  `POST /projects/search` (carried by `domain.ProjectClosureFields`). **Writable** via `PATCH /projects/{id}`
  (`suspensionProcessOverridden`, boolean; null or omitted leaves it unchanged). It is Postgres only: the
  legacy data source rejects it with a 400, and in dual-write mode it is written to Postgres and never
  forwarded to the legacy source (a request with only this field has nothing to mirror and succeeds).
  Setting it touches no closure state or `suspension_process_state`; it stamps `updated_by`/`updated_on`
  and the PATCH response echoes the stored value. Admin-only is enforced in the BFF, not here (this
  service only authorises the caller against the project). The legacy data source's own ACP does not see
  this flag, so until the legacy process is switched off, setting it in CSM does not exempt the project
  there. The legacy data source reads `false` always. This reopen check does not read it yet.
- **Only what ACP suspended.** A track is a candidate only when its closure state is suspended AND
  its `suspension_process_state` section (`based_on_subscription_end_date` /
  `based_on_due_invoices`) has `event_type: "suspend"`, which ACP writes when it suspends. A project
  suspended by hand has no such record and is never touched. **A project whose overall closure state
  was set by hand** (the admin "Edit closure state" action: `wso2_closure_state` differs from what
  `wso2ClosureStateRule` gives for its sub-states) is left alone too, checked before any Salesforce
  call and again under the row lock. Such a skip is a WARN and is counted in the daily check's
  `skippedSetByHand`. Migrated rows whose overall state the legacy system computed differently match
  too, without anyone having touched them. **Before going live**, count them read-only; if the count is
  not near zero, fix the rule or the data first:

  ```sql
  SELECT COUNT(*) FROM project p
  WHERE (p.suspension_process_state -> 'based_on_subscription_end_date' ->> 'event_type' = 'suspend'
         OR p.suspension_process_state -> 'based_on_due_invoices' ->> 'event_type' = 'suspend')
    AND p.wso2_closure_state::TEXT IS DISTINCT FROM CASE
          WHEN p.end_date_closure_state::TEXT IN ('CLOSED', 'SUSPENDED')
            OR p.invoice_due_date_closure_state::TEXT LIKE 'SUSPENDED%'
            OR p.compliance_violation_closure_state::TEXT = 'SUSPENDED' THEN 'SUSPENDED'
          WHEN p.end_date_closure_state::TEXT = 'RESTRICTED'
            OR p.invoice_due_date_closure_state::TEXT LIKE 'RESTRICTED%' THEN 'RESTRICTED'
          ELSE 'OPEN' END;
  ```
- **The decision is ACP's own**, read live from Salesforce as ACP reads it. The rules are copied in
  `acp_reopen_rules.go`; `testdata/acp_rules_parity.json` holds the cases both copies must agree on
  (`TestACPRulesParity` here, ACP's parity tests over the same file), since a disagreement makes ACP
  suspend a project every day and this check reopen it:
  - end-date track: the Salesforce project end date is set and not yet past (`acpDaysBetween >= 0`;
    ACP suspends only once the date is past, `acpDaysBetween < 0`, so a project renewed to an end date
    of today reopens and is not suspended again);
  - invoice track: no counted invoice is past its suspend date (`acpDaysBetween(suspend date) >= 0`, same boundary). Counted = opportunity stage
    "50 - Closed Won" with a EULA that is present and not "Customer contract" (an empty EULA text
    counts, as in ACP); invoice unpaid, has a due date, not PP/CO/TAM, not "Auto Created PS", not due
    before the project start. The earliest due one decides; its suspend date is the due date, or with
    the grace period (primary partner, or EULA 3.3 or older) the invoice date + 60 days unless the due
    date is later. A Partner account with no primary partner has no invoice track, so it is clear. A
    date that cannot be read keeps the track suspended.
- **Writes, in one transaction** (`ACPReopenRepository.Reopen`): lock the project row, re-check under
  the lock (still ACP-suspended, not set by hand), set the track to `OPEN`, set its section to
  `{"event_type":"open"}` (every other section kept byte for byte) so ACP's reminders start over,
  `updated_by = acp-reopen`, recompute `wso2_closure_state` with `wso2ClosureStateRule`. Then, still
  inside the transaction and **only when the overall state is now OPEN** (every track, compliance
  included), `PATCH /projects/{sfId} {"status":"Open"}` on sales-entity-service (Salesforce removes
  "[S]" from the name), with its own 20 s deadline (token refresh and retry included), so the row
  lock is held at most that long. A refusal rolls the database back; the daily check tries again. A
  commit failure after Salesforce accepted leaves the project suspended in CSM: the daily check
  reopens it and sets Salesforce Open again, which is harmless. Finally, in the same transaction, the
  notice is queued (below).
- **Dual-write.** On `DATA_SOURCE=postgres-servicenow-dual-write` a committed reopen is copied to the
  previous system's project through the shared `SNWritebackDispatcher`, with the fields PATCH
  /projects/{id} copies for ACP's suspension (`endDateClosureState` / `invoiceDueDateClosureState`
  "Open", `suspensionProcessState`); a failed copy lands in `sn_writeback_failures`.
- **A project a person set back to Open.** When a person sets the remaining suspended track to Open
  (PATCH /projects/{id}), the project is Open in CSM but Salesforce still says Suspended, no email
  went out, and the section still says "suspend". The daily check finishes it: sections set to
  "open", Salesforce Open, the notice queued with no reason ("The following project has been
  reopened."), and the copy to the previous system. It reads the Salesforce project first: one
  already Open is not written again, and one in a state ACP never sets (neither Open nor Suspended)
  is left as it is, with a WARN. **The notice goes only for a recent suspension**: a section dated
  (`suspended_on`, which ACP writes with "suspend") at most 7 days ago. An older one, and an undated
  one (every record written before ACP dated them), is finished silently: the first live run finds
  every project ever reopened by hand, and those must not all get an email that day. Run the daily
  check in dry run first: `would finish ... notice=true/false` shows how many there are. Finishing
  also clears a stale "suspend" record, so a later manual suspension of that project is not mistaken
  for ACP's; nothing else clears it (PATCH /projects/{id} does not), which is one more reason the daily
  check must be live.
- **Email: queued, then published.** The "Back to Open state" notice (`project.reactivated`,
  `events.ProjectReactivatedPayload`) is written to `event_outbox` (entity_type
  `project_reactivated`, the notice as the snapshot) in the reopen transaction, so a reopen and its
  notice commit or roll back together. `ProjectReactivationDrainer` (started in routes.go when an
  event publisher is configured, every `ACP_REACTIVATION_POLL_INTERVAL`) publishes it to
  `PROJECT_EVENT_HUB_TOPIC` keyed by the project id, each publish bounded to 30 s (it runs under the
  row lock), and marks it done only when Event Hub took it; a failure is retried with backoff (30 s
  doubling, at most an hour, checked again when the row is locked, so a second replica never retries
  early) and parked after 20 attempts. A failed attempt is **not** written to
  `event_publish_failures`: the outbox row is the one record, so nobody re-drives a notice the drainer
  is still retrying
  (logged at ERROR, the row kept with its last error; re-drive with `UPDATE event_outbox SET
  published_on = NULL, attempts = 0 WHERE id = ...`). Delivery is at least once. Payload: project id
  / Salesforce id / name (as Salesforce had it before the reopen, "[S]" included, as the legacy
  email showed it) / key, start and end date, account owner name and email, `reasons` (`renewal`,
  `invoice_paid`, none for a project opened by hand), `recipients` and `reactivatedOn`.
  **Recipients** are the account owner, renewal account manager and technical owner, each once,
  keeping only well-formed plain addresses in the internal domains (`acpInternalAddress`,
  `ACP_INTERNAL_EMAIL_DOMAINS`, default `@wso2.com`): it is an internal
  notice, the technical owner in Salesforce is sometimes a customer's person, and the notification
  service rejects the whole event for one bad address. csm-notification-service sends the email and
  adds its own CC list. **Deploy csm-notification-service with `project.reactivated` first**: it
  rejects an unknown event type, retries and drops it.
- **Races with ACP.** ACP writes its "suspend" record only in the same update as the suspended
  closure state, after Salesforce took State__c=Suspended (csm-scheduled-tasks, #3126). So a reopen
  running in between, after an event or the Salesforce echo of ACP's own write, finds nothing
  ACP-suspended and no stale record, and the project ends suspended everywhere; if it was in fact
  renewed or paid, the next daily check reopens it. (Written before the suspension, a half-done
  suspension looked like a project set back to Open by hand, and would have been "finished".)
- **Bad data** (a corrupt `suspension_process_state`, a date that is not a date) is logged and
  acknowledged.

Tests: `acp_reopen_test.go` / `acp_reopen_check_test.go` / `acp_reopen_rules_test.go` /
`acp_rules_parity_test.go` (service), `internal/salesentity/acp_reopen_test.go`,
`acp_reopen_repo_integration_test.go` (real Postgres, including the queued notice and the daily
check's listing; skipped without `ENTITY_TEST_DATABASE_URL`).

## Salesforce partner relationships

The partner links in `account_relationship` ("partner **Is Partner Of** customer",
read by the invitation validator through `AccountPartnerRepository`) are refreshed
from Salesforce when `CSM_MIGRATION_SALESFORCE_PARTNER_INGEST_ENABLED=true` (off by
default). Code: `RefreshPartners` in `internal/service/salesforce_partner_ingest.go`
(attached with `WithPartnerIngest` in `routes.go`),
`internal/repository/account_partner_write_repo.go`, `GetCustomerPartners` in
`internal/salesentity/partners.go`. Plan: `docs/customer-onboarding/SALESFORCE_SYNC_PLAN.md`
§4 and decision D8 (store a copy).

- **Read:** `POST /customer-search {ids: [id], isRealTime: true, includePartners: true}`.
  A response without the `partners` key (or with `null`) is a `ServiceUnavailableError`,
  never "no partners": an older Sales Entity build must not wipe the stored links.
- **Write:** `EnsureAccount` for the customer and every partner first (a missing one is
  ingested when the Account ingest is on, else the refresh fails with "account not
  found ..." before writing anything), then one transaction under the advisory lock
  `"account-partners:"+customerSfId`: insert each missing forward row (`from` = partner,
  `to` = customer, `Is Partner Of` / `Is Customer Of`, `is_reverse_relationship = false`)
  and its mirror (`from` = customer, `to` = partner, labels swapped, `true`), delete the
  forward and reverse partner rows whose partner left the set, and record a SUCCEEDED
  ledger row with entity `account_partners` (sf_id = the customer). Rows of any other
  label are never touched; `relationship_type_id` stays NULL (the reader matches labels).
- **Callers, all behind the one flag:** every Account CREATED/UPDATED/RESTORED after the
  upsert, including a replay the duplicate guard skipped (a partner change does not move
  the account's `LastModifiedDate`; a failure fails the event so Service Bus redelivers
  it); every membership event whose contact's account differs from the project's account
  (best effort: logged and recorded FAILED, never failing the membership); the internal
  route `POST /salesforce/accounts/{sfId}/refresh-partners` (internal callers only,
  registered only with the flag on; answers the stored set); and the delayed-retry job
  (`RetryPartnerRefresh` under `account_partners`).
- **Not built yet:** the nightly sweep over every account (TODO in `RefreshPartners`); it
  is the only way to catch a partner added in Salesforce with no related save.

## Membership registration (`POST /users/me/memberships/register`)

H-0 of the customer onboarding flow. A customer invited in the Customer Portal
gets a Salesforce Contact and a `Project_Contact__c` membership in state
INVITED; something has to mark that membership REGISTERED once the person
actually signs in. **ServiceNow owns that today** — its verification page
clears the contact's lockout flag on first sign-in. After cutover the Customer
Portal owns it, and the work lives here rather than in the portal, so the
portal never needs Salesforce write access of its own.

`POST /users/me/memberships/register` → **204, no body**, no request body either. The
caller is the Customer Portal acting on behalf of the signed-in user, so it
carries an end-user token and the caller is resolved exactly the way
`GET /users/me` resolves it: the `email` claim of the already-validated
`x-user-id-token` (`middleware.UserIDTokenFromContext` → `emailFromJWT`).
A missing header is a 401, an undecodable token a 400 — no new convention.

**Postgres-only and off by default.** `CSM_MIGRATION_MEMBERSHIP_REGISTRATION_ENABLED` must
be exactly `"true"` (same parse as every other flag here); while it is off
`routes.go` does not register the route at all, so it 404s and nothing on this
path can reach Salesforce. It also needs what it depends on — a pool, the four
`SALES_ENTITY_*` vars, and `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED=true` for the
re-ingest — so with the ingest off this 404s too, rather than flipping
Salesforce with no matching database write.

**The no-op fast path is the point.** The portal calls this on *every* profile
load, and a membership is only ever INVITED once, so the overwhelmingly common
outcome is: one indexed read of `project_contact`, no rows, return. Nothing is
logged and Salesforce is never touched. Keep it that way — anything added to
this path runs on every profile load of every user.

`MembershipRegistrationRepository.InvitedMembershipsByEmail` (`membership_registration_repo.go`) is
that read: `project_contact` joined to `account_contact`, matched on
`LOWER(pc.email)` (the same join `access_repo.go`'s `RegisteredProjectIDs`
uses for the mirror-image state), state ∈ INVITED / RE-INVITED, returning
`project_contact.sf_id` (the membership) and `account_contact.sf_id` (the
Contact). A row missing either id is left out — it could not be flipped in
Salesforce anyway. Same `sf_id` schema prerequisite as the membership ingest
(csm-sync migration 0076).

**THE ORDER OF THE TWO SALESFORCE WRITES IS LOAD-BEARING — do not reorder
them.** Salesforce's `SN_T_Project_Contact` trigger recomputes every
membership's `State__c` from the Contact's "Locked Out [ Service Now ]" boolean
(`Contact.State__c`) on **every** save: locked out → INVITED, not locked out →
REGISTERED, unless the membership is DEACTIVATED. So per membership, in this
order:

1. `UpdateContactLockout(contactSfId, false)` — `PATCH /contacts/{id}`
   `{lockoutStatus: false}`, 200 with no body.
2. `UpdateProjectContactState(membershipSfId, "REGISTERED")` —
   `PATCH /project-contacts/{id}` `{state}`, 200 with the record
   sales-entity-service re-read from Salesforce (a failed re-read there is
   still a 200 with an **empty body**, which the client returns as a zero
   record and no error).

Doing it the other way round has the trigger overwrite REGISTERED back to
INVITED on the state write's own save — verified by hand. If step 1 fails,
step 2 is **skipped** for that membership: with the flag still set the state
write would be a no-op that looked like a success.

3. **Re-ingest**, so Postgres matches Salesforce before the request returns
   instead of whenever the ASB envelope for the same save arrives. This calls
   `SalesforceEventService.HandleEvent` — the very same entry point
   `POST /salesforce/events` is backed by — with the envelope Salesforce itself
   would have emitted (`{eventType: UPDATED, entity: "Project_Contact__c",
   referenceId: membershipSfId}`). That seam is deliberate: the mapping, the
   `ProjectMembershipRepository.Upsert`, the DATABASE step and the duplicate
   guard are then literally the same code, none of it reimplemented. The flip
   changed the record's `LastModifiedDate`, so the duplicate guard does not
   skip it. `routes.go` hands the membership-registration service the *same*
   membership-ingest-enabled `SalesforceEventService` value the Salesforce
   event handler holds.
4. **`REGISTRATION` = SUCCEEDED / FAILED** per membership via the existing
   `OnboardingStepRepository.Upsert`, actor `domain.SalesforceSyncActor`
   (`salesforce-sync`, the same actor the ingest records steps under),
   `eventType` UPDATED and `eventModifiedOn` = the persisted record's own
   `LastModifiedDate` when Salesforce returned one, else `now()`. The whole
   per-membership attempt is guarded as one unit: any of the three writes
   failing records FAILED with the (1000-rune-truncated) error, since the
   membership is only really registered once Salesforce is flipped *and*
   Postgres has caught up. The step write itself is best-effort and bounded by
   its own 3s timeout — the Salesforce side is already committed by then, so it
   is logged, never returned.

**Error posture**: one membership failing never stops the others; each failure
is logged with the membership and contact ids. An error is returned only when
**every** membership failed (the first one, so its own status mapping
survives) — a partial success is a 204, and the memberships that did not flip
are still INVITED, so the caller's next profile load retries them.

**PII**: no log line on this path carries the user's email address. Membership
and contact Salesforce ids identify the record. (The `onboarding_step` row does
store `email` — that column is part of the existing ledger and the ingest fills
it the same way; the rule is about logs.)

The two write methods live on the same `salesentity.Client` as the reads
(`UpdateContactLockout`/`UpdateProjectContactState`, `patch`/`patchWithRetry`
mirroring `search`/`searchWithRetry` — same token handling, same
refresh-once-on-401). One status mapping differs on purpose: a **404 on a
PATCH is a `NotFoundError`**, not the `ServiceUnavailableError` the read path
returns, because on a write against a record this service has already ingested
a 404 means the record is genuinely gone, not "Salesforce has not committed it
yet, retry". A 400 (Salesforce rejected the write) stays a `DownstreamError`.
`service.SalesEntityMembershipWriteClient` is a separate interface from
`SalesEntityMembershipClient` so the ingest cannot accidentally gain write
access to Salesforce; `*salesentity.Client` satisfies both.

Ten call sites publish today, all ServiceNow-data-source-only (`DATA_SOURCE=servicenow`;
there is no Postgres-backed equivalent for any of them). There is also one
Postgres-only exception, but it is **not** an Event Hub publish at all, and
it lives entirely in `case_repo.go`, not the service layer:
`CaseRepository.UpdateCase`'s severity branch and `AddCaseTag`'s "patch"
branch both call `recomputeTimeCardsBillable`, which sets every time_card
row under a case to `isLow && !hasPatchTag` — entering LOW/S4 severity
(WSO2's own support-policy tier, same mapping `sla_policy.go` uses) makes a
case's time cards billable, leaving it makes them non-billable, *unless* the
case carries a `"patch"` tag (case/whitespace-insensitive), in which case
they stay non-billable regardless — WSO2 still covers a patch under support
even for an otherwise best-efforts S4 case.

This used to be designed as an `events.TypeCaseBillableStatusChanged`
publish for csm-notification-service to react to (committed that way,
commented out, for a while), but a same-database write entity-service
already has transactional access to has nothing to gain from an event-hub
round trip through a separate service with no database of its own — that
type and its consumer (`csm-notification-service`'s own
`internal/timecardengine`) have both been removed entirely. An intermediate
revision then called this directly from the **service** layer
(`caseService.detectBillableStatusChange`/`detectPatchTagBillableOverride`,
via a plain `CaseRepository.SetTimeCardsBillableForCase(ctx, caseID,
isBillable)`), which a CodeRabbit review on the PR caught two real bugs in:

1. **The patch override wasn't checked live.** `detectBillableStatusChange`
   computed `isBillable` from the severity transition alone, with no idea
   whether a `"patch"` tag already existed — so a case tagged `"patch"`
   *before* it ever crossed into LOW still got marked billable on that
   crossing, and leaving-then-re-entering LOW after an earlier override had
   the same effect. Fixed by `caseHasPatchTag` checking `work_item_tag`/`tag`
   fresh, every time a LOW-boundary crossing happens or a `"patch"` tag is
   added — never relying on a value computed at some earlier, possibly
   stale, point in time.
2. **No ordering guarantee between the severity write and the time-card
   write.** The service-layer version ran `SetTimeCardsBillableForCase` as
   a separate call *after* `UpdateCase`/`AddCaseTag` had already committed —
   two concurrent severity-changing requests on the same case could
   interleave such that the slower one's (now-stale) time-card write landed
   *after* the faster one's, leaving the final committed severity
   disagreeing with the final time-card billable state. Fixed by moving the
   recompute **inside** `UpdateCase`'s existing transaction (which already
   takes `SELECT severity::TEXT FROM "case" WHERE id = $1 FOR UPDATE` before
   writing — this reuses, not adds, that lock) and `AddCaseTag`'s own
   transaction (which now takes the identical lock on its `"patch"` branch
   before checking/writing) — the same case row's lock serializes two
   otherwise-racing writers against each other exactly like
   `AcknowledgeCase`'s own "first write wins" pattern already does, so
   whichever transaction commits last is also the one whose
   fresh-within-that-transaction read determines the final state. Both
   writes are still best-effort within their own transaction (a failure is
   logged, never allowed to roll back the severity/tag change that already
   succeeded) — the fix is ordering and freshness, not changing that
   posture.

`time_card` (migration 0041) already has a real `is_billable` column and
full Postgres CRUD (`time_card_repo.go`/`time_card_service.go`) — the
"Postgres has no time_cards table/repo/service" premise the original,
commented-out event design rested on was stale by the time any of this was
revisited.

- **`snCaseService.CreateCase`** publishes `case.created` via a private
  `publishCaseCreated` helper, called after the SN create call succeeds.
  Rather than building the payload from `req`/the create response (which
  carries only a few fields — see `snCreateCaseResponse`), it re-fetches the
  case via `GetCaseByID`, whose own SN response already resolves the
  reporter's display name, the project's name, and each watcher's email —
  exactly what `events.CaseCreatedPayload` needs. A case created with no
  recipients (either way, see below) is a normal state, not an error, so
  publishing is silently skipped rather than sending a payload
  `csm-notification-service`'s `events.Validate` would reject anyway for an
  empty `recipients` list.

  **`CaseCreatedPayload.EngagementType`** mirrors `CommentAddedPayload.EngagementType`'s
  own convention (`cv.EngagementType`'s lowercase value, e.g. `"migration"`; `""`
  for every non-engagement case-like type) — added so `csm-notification-service`'s
  SLA engine can tell a migration engagement apart from any other the same way
  `dispatch.checkFrustration` already can from `CommentAddedPayload`'s own copy
  of this field (see that repo's own `CLAUDE.md`, "SLA breach-alerting engine",
  for what this closes: a clock can get attached to an engagement via clock
  re-evaluation, which has no `case_type` gate the way registration at creation
  does, and its breach must be suppressed the same way a service request's is).
  Deploy `csm-notification-service` before this field starts being sent, or its
  strict decode rejects every `case.created` event outright.

  **Only `type: "case"` requires a severity to publish at all.**
  `CaseCreatedPayload.Priority` has no `omitempty` (a consumer always
  expects a real value) and `""` is not a real priority, so a nil severity
  used to skip the whole publish — but severity is a `"case"`-only column
  (`validateCreateCaseRequest`), so that gate previously meant the other
  four types `publishCaseCreatedEvent` also serves —
  `engagement`/`service_request`/`security_report_analysis`/`announcement`
  — never published `case.created` at all. **Fixed at explicit request**:
  the severity gate now only applies when `req.Type == "case"`; the other
  four publish regardless, with `Priority` simply left `""`
  (`csm-notification-service` already renders that gracefully — see its own
  `CLAUDE.md`).

  **`Recipients` depends on `req.Type`.** For `case`/`engagement`/
  `service_request`/`security_report_analysis` it's the case's own resolved
  watch list emails, unioned with the account's default-watcher
  stakeholders resolved fresh via `CaseRepository.AccountDefaultWatcherEmails`
  — see "Case watch list" below for why those are resolved at publish
  time rather than read from the persisted watch list. For `announcement`,
  `publishCaseCreatedEvent` instead resolves the audience via
  `CaseService.ProjectContactEmailsByRole` — every `project_contact`
  currently holding the `SECURITY_CONTACT` project role when
  `req.IsSecurityAnnouncement` is true, else every contact holding
  `PORTAL_USER` — bypassing the watch-list mechanism entirely, since a
  project contact often has no matching `"user"` row to add as a
  `work_item_watcher` (`work_item_watcher.user_id` is `NOT NULL`). Falls
  back to the case's own watch-list emails (still unioned with the account's
  default watchers) when no contact holds the requested role for that
  project — a project with nobody in the requested role must still notify
  someone, not silently notify no one. `ProjectContactEmailsByRole` is Postgres-only
  (`project_contact`/`project_role` have no ServiceNow equivalent); on
  `snCaseService` it delegates to `pgFallback` when configured, else
  returns empty (no error) — same "can't resolve, skip" posture as every
  other Postgres-only gap in this file.

  `csm-notification-service`'s own `handleCaseCreated` mirrors this split
  on the Chat side: its Google Chat alert is skipped entirely for these
  same four non-`"case"` types (an exclude-list keyed on
  `CaseCreatedPayload.CaseType`) — those types notify by email only, per
  the same explicit request. See that service's own `CLAUDE.md`.
- **`snIncidentService.CreateIncident`** publishes `incident.created` via
  `publishIncidentCreated`, called the same way. `Title`/`ShortDescription`
  come straight from `req.Subject`/`req.AdditionalComments` (the latter
  falling back to `Subject` when absent), and `Number`/`ReportedAt` from the
  create response. The **escalation fields** need one best-effort
  `GetIncidentByID` read: `csm-notification-service`'s call-escalation ladder
  (its `internal/paging`) is keyed on the incident's *priority*, which
  ServiceNow derives from impact and urgency and which neither `req` nor the
  create response carries, and on the assigned team's display name, where
  `req` has only a sys_id. That read is deliberately not fatal and not even
  required: if it fails, the event goes out with exactly the fields it
  carried before the ladder existed (every escalation field is `omitempty`
  on both sides), the direct call still happens, and the ladder simply
  doesn't start — losing the page would be strictly worse than losing the
  ladder. `Account`/`ABTEligible` are declared on the payload but **never
  populated** here: incidents have no account field in this domain model,
  and this service has no product→BU mapping to derive ABT eligibility from.
  `ABTEligible` is a `*bool` for exactly that reason — an absent value must
  stay absent rather than decoding as an explicit `false`, which would claim
  an answer nobody gave — see that service's own `CLAUDE.md` for what the
  missing flag does to the USA_WEEKEND routing rule.
  On `DATA_SOURCE=postgres` (`NewIncidentServiceWithPublisher`, with no
  ServiceNow behind it) later work notes also go through `PATCH /incidents/{id}`
  -- an alert-born SRE incident's follow-up alerts from `sre-alert-core-service`
  -- written as comments in one transaction (`CreateIncidentNotes`: a work note
  and a comment commit together or not at all), with no ServiceNow mirror. That
  create path publishes the same enriched `incident.created` (the read-back is a
  Postgres `GetIncidentByID`), so an alert-born incident reaches the ladder with
  its priority and team. The same update sends `incident.acknowledged`/
  `incident.assigned` when it moves the incident out of NEW or sets an assignee
  (`publishIncidentStopSignals`).
  `incident.created` has two reactions on the receiving side: a Twilio voice
  call and an "Incident Reported" Google Chat card in the assignment group's
  space (`INCIDENT_CHAT_SPACES` there), for which the event also carries
  `category`/`state`/`service`/`environment`; `incident.assigned` carries
  `number`/`team`/`updatedBy` (the incident view's last updater) for the
  threaded "Incident Acknowledged." reply. The consumer decodes strictly:
  deploy csm-notification-service before this. The escalation ladder's own `chat` channel is a different thing and
  is unaffected: it posts a card per *rung* of a climbing escalation, not one
  on creation. This service does not build or send an `IncidentLink` at all —
  it stays strictly a publisher of the fact that an incident was created;
  `csm-notification-service` builds its own portal link from the event's
  `EntityID` (`recipientlinks.Resolver.IncidentLink`), the same way it
  already builds `case.created`'s. `CallTo` (on-call number) is never set
  from this service either — per explicit decision, all notification-routing
  resolution belongs entirely in `csm-notification-service`, which
  substitutes its own configured `INCIDENT_DEFAULT_CALL_TO` when it is absent
  from the payload. `Product` is still accepted on the wire (decode
  compatibility) but no longer read by `csm-notification-service` at all.
  Consuming events and sending emails/Chat alerts/calls is never this
  service's job — only publishing the raw fact that something happened is.
- **`incidentService.createIncidentPortal`** (plain `DATA_SOURCE=postgres`)
  publishes the same `incident.created`, through the same
  `publishIncidentCreatedEvent` the dual-write path uses, once the insert
  has committed. That create reproduces ServiceNow's
  `IncidentUtils.createIncident`: state New, priority from impact × urgency
  (`incidentPriorityFor`), the optional fields it sets (subcategory,
  assigned engineer, `cmdb_ci_id`, watch list), and `additionalComments` /
  `workNotes` as COMMENT / WORK_NOTE rows, all in one transaction.
- **`incidentService.createIncidentSNFirst`** (dual-write, ServiceNow writes on)
  writes the same fields to Postgres as the plain create
  (`CreateIncidentFromServiceNow`): assignment group, assigned engineer,
  subcategory, `cmdb_ci_id`, the watch list and the journal rows. The CSM
  database is the record of truth, so nothing is left for a later sync to fill
  in. `configurationItemId` is accepted on this path; it used to be a 400,
  because Postgres had no column for it. Before ServiceNow is called,
  `CheckIncidentFromServiceNow` runs that same insert under a placeholder id and
  number, in a transaction that is always rolled back. A request Postgres would
  refuse (an id it does not hold, a subcategory of another category, an unknown
  watcher) is then refused before anything exists, and never leaves an incident
  in ServiceNow with no CSM row. Its rules are the insert's own, so the two
  cannot drift. A watch-list entry is checked for shape before any lookup,
  with the same wording as `watchListEmails`. An unknown one is named by its
  position, never its value, because an entry can be a third party's email
  and `writeServiceError` logs every ValidationError. Tests:
  - repository: `TestIncidentCreate_FromServiceNowPersistsEveryField`,
    `TestIncidentCreate_CheckFromServiceNow`;
  - service: `TestIncidentService_CreateIncident_ChecksPostgresBeforeServiceNow`,
    `..._StoresEveryFieldInPostgres`.
- **`snCaseService.CreateCaseComment`** publishes `case.comment_added` via
  `publishCommentAdded`, called after the SN comment-create call succeeds.
  Enriches via `GetCaseByID` for `ProjectID`/`CaseTitle`/`Recipients`, the
  same as `publishCaseCreated`. `events.CommentAddedPayload.Name` (the
  comment author's resolved display name) is the one field that call can't
  supply: ServiceNow's create-comment response (`snCreateCommentResponse`)
  carries only a raw, unresolved `CreatedBy` string, and every other
  resolved-author-name lookup in this file goes through a GET/search
  response, never a bare create-acknowledgment one. `publishCommentAdded`
  resolves it via a second call, `resolveCommentAuthorName`
  (`SearchCaseComments`, matching the just-created comment by id in a
  bounded first page — `resolveCommentAuthorNameSearchLimit`, currently 20;
  the new comment is essentially certain to be within that many of the
  case's most recent regardless of `SearchCaseComments`' own sort order,
  which this service doesn't control). If that lookup doesn't find it (an
  unlikely ordering edge case), publishing is skipped rather than sending an
  event with an empty or fabricated author name — same "skip rather than
  send something `events.Validate` would reject" precedent as an empty
  `Recipients` list. When `req.Type` is `domain.CommentTypeWorkNote` (an
  internal note — never meant for a customer to see), `Recipients` is
  filtered down to `wso2EmailDomain` (`@wso2.com`) addresses only via
  `filterWso2Emails`, regardless of who else is on the case's watch list —
  a case's watch list can include customer watchers, and an internal note
  must never notify them just because they happen to be watching the case.
  `wso2EmailDomain` mirrors `apps/csm-portal/backend`'s own constant of the
  same name. `events.CommentAddedPayload.IsInternalNote` is set to
  `req.Type == domain.CommentTypeWorkNote` on every publish — `csm-notification-service`
  renders a distinct email layout for it (`RenderInternalNoteEmail`, see
  that service's own `CLAUDE.md`), so it needs to know the comment's type,
  not just receive an already-filtered recipient list. `CommentAddedPayload`
  also carries `AuthorEmail` (the same resolved author identity as `Name`,
  just the address rather than the display name — `author.Email`/`actorEmail`
  at each of this payload's two call sites), `Product` (`caseProductName(cv)`),
  and `Team`/`IsEvaluationAccount`/`ProjectOnboardingStatus` — purely for
  `csm-notification-service`'s own consumption: `AuthorEmail` lets that
  service classify whether a new comment is customer-authored before running
  it through its frustration-detection step (see that service's own
  `CLAUDE.md`, "Frustration detection"), and `Team`/`IsEvaluationAccount`/
  `ProjectOnboardingStatus` let a resulting Chat alert route through
  `chataudience.Resolve` the same team-first way an SLA breach alert does,
  rather than always the fixed `Incident Monitor` audience. The latter two are
  resolved via the new `CaseRepository.ProjectOnboardingInfo(ctx, projectID)`
  (a small, on-demand `project`/`project_type` join — the same two facts
  `sla_status_repo.go`'s own bulk join already resolves for `GET
  /sla-status`, just read here per-comment instead of in bulk), reached from
  `snCaseService` via the same `pgFallback`-delegation pattern as
  `AccountDefaultWatcherEmails` just above (empty/`false` with no error on a
  pure-ServiceNow deployment with no Postgres pool). A lookup failure here is
  logged and the fields are simply left at their zero value — the email
  reaction `publishCommentAddedEvent` exists to drive must never be blocked
  by this enrichment failing.

- **`snIncidentService.UpdateIncident`** publishes the two signals that
  start and stop a call escalation, via `publishEscalationSignals`:
  `incident.acknowledged` when the incident genuinely **leaves NEW** (the
  specification's acknowledgement gesture for a newly reported incident), and
  `incident.priority_elevated` when its priority **strictly increases in
  urgency** (the second trigger, keyed on the new priority). A change to
  `Impact` or `Urgency` counts as a priority change for both purposes:
  ServiceNow derives priority from them — `CreateIncident` requires both and
  accepts no priority at all — so a PATCH raising urgency raises the priority
  just as surely as one naming it. Both are guarded
  against a no-op re-PATCH the same way `publishSeverityChanged` is, which
  needs the incident as it was *before* the PATCH — so `UpdateIncident`
  fetches a baseline first, but only when the request touches `State` or
  `Priority`, so every other PATCH pays no extra round trip. A failed
  baseline fetch publishes nothing rather than guessing at a transition. The
  elevated payload carries the same optional escalation fields as
  `incident.created`, from the post-PATCH view, plus `ElevatedAt` (`now`,
  the instant the ladder's offsets run from). Neither carries an actor:
  `UpdateIncidentRequest` has none and this service cannot resolve who
  performed an update. A third signal, **`incident.assigned`**
  (`publishIncidentAssigned`), goes out when `AssignedEngineerID` genuinely
  changes the assignee to someone (`incidentAssignment`: not on a re-send of
  the same assignee, not when it is cleared), carrying the assignee's id and
  display name from the post-PATCH view. It is the SRE escalation ladder's
  stop signal ("assignee set on incident"); the CRE ladder ignores it. It
  shares the pre-PATCH baseline fetch, which an `AssignedEngineerID` PATCH now
  also triggers.
- **`snCommentSearchService.CreateComment`** (the reference-generic comment
  service, ServiceNow branch only) publishes `incident.comment_added` via
  `publishIncidentCommentAdded` whenever a comment lands on an
  `incident`-type reference. This is the **only** stop signal an
  elevation-triggered ladder has: the specification's acknowledgement gesture
  for a priority elevation is a *public comment*, and an elevated incident
  has normally already left NEW, so `incident.acknowledged` can never fire
  for it again. Work notes are published too, with `IsPublic: false` — the
  consumer decides that only a public comment acknowledges, keeping the event
  a statement of fact rather than baking a notification policy into the
  service that owns the data. The payload carries **no author**, a recorded
  known gap: incidents have no customer-portal surface today, so a public
  comment on one is written by internal staff in practice; if that ever
  changes, an author must be added and checked (see
  `snCaseService.resolveCommentAuthor` for the lookup it would need). The
  comment service gained an optional `publisher EventPublisherService` for
  this, wired from `routes.go`'s existing `eventPublisher`; the Postgres
  comment service publishes nothing, same as every other publisher here.

`publishCaseCreated`, `publishCommentAdded`, `publishStatusChanged`, and
`publishCaseAssigned` — every `case.*` publisher above, not
`snIncidentService.CreateIncident` — also set `CaseNumber`
(`cv.Number`/`before.Number`, the case's human-readable ServiceNow
reference, e.g. `"CS0023001"`) and `WSO2CaseID` (`cv.InternalID`/
`before.InternalID`, ServiceNow's `u_wso2_case_id` custom field — the CSM
portal's own case identifier, e.g. `"WSO2-1000"`, distinct from
`CaseNumber`) alongside `CaseID` (the UUID) — `csm-notification-service`
displays `WSO2CaseID`/`CaseNumber` in every subject line and template slot
instead of the UUID, which is meaningless to an end user (a real, reported
bug before these fields existed at all); `CaseID` is unchanged for anything
link-related. `publishStatusChanged`/`publishCaseAssigned` additionally set
`CaseTitle` (`before.Subject`) — neither `case.status_changed` nor
`case.assigned` originally carried one at all, needed once
`csm-notification-service` started requiring every
`case.*` email's subject to follow one explicit standard format,
`"[WSO2 Support] (<wso2 case id>/<case number>) <title>"` (see that
service's own `CLAUDE.md`, `dispatch.subjectLine`).
`publishStatusChangedEvent` also sets `PreviousStatus` (the display label of
`before.State`, empty when the prior state is unknown) so a consumer can tell
whether the change is visible to a given audience: customers see Work In
Progress and Waiting On WSO2 as one "In Progress" state, so
`csm-notification-service` skips the customer email for a move between the two.
Entity-service itself never merges the states; it only supplies the previous one.
- **`snCaseService.UpdateCase`** publishes `case.status_changed` via
  `publishStatusChanged`, called only when the PATCH's own `req.State` was
  set (a `nil` `State` — e.g. an `assigneeEmail`-only PATCH — never
  triggers this; `State`/`Severity`/`WorkState`/`WatchList`/`AssigneeEmail`/
  `ParentID`/`Acknowledge` are already mutually exclusive per request, so a
  single `UpdateCase` call can never be both a status change and something
  else). `NewStatus` is the raw ServiceNow state label from the update
  response (`snResp.Case.State.Label`, e.g. `"Work In Progress"`) rather
  than `domain.CaseState`'s own enum conversion
  (`snCaseStateLabelToEnum`) — the enum conversion silently leaves the
  domain value unset on an unrecognized label, while the raw label is
  always present whenever `snResp.Case.State` is non-nil. `Recipients`/
  `ProjectID` need a fresh `GetCaseByID` call regardless:
  `snUpdateCaseResponse`'s own `WatchList` has emails but no project
  reference at all.

- **`snCaseService.UpdateCase`** also publishes `case.assigned` via
  `publishCaseAssigned`, called only when `req.AssigneeEmail` was set (the
  mirror image of the `case.status_changed` path above — `State`/
  `AssigneeEmail` are mutually exclusive per request, so a single
  `UpdateCase` call is never both). This was blocked for a while on
  identity: `csm-notification-service`'s `CaseAssignedPayload` used to
  require a non-empty `AssignerName`/`AssignerEmail` — the person who
  *performed* the assignment — and this service has no inbound-auth/
  identity layer able to resolve that (the `x-user-id-token` header
  `middleware.UserIDTokenFromContext` forwards is opaque, just a
  pass-through to ServiceNow, not a decodable identity). The actual
  unblock was realizing that's the wrong question: `req.AssigneeEmail` (the
  new assignee, not the assigner) is directly on the update request with
  no resolution needed at all, and `csm-notification-service`'s payload was
  renamed `AssigneeName`/`AssigneeEmail` to match — see that service's own
  `CLAUDE.md`. `publishCaseAssigned`'s `AssigneeName` comes from
  `snResp.Case.AssignedTo.Name` (ServiceNow's own resolved display name
  from the PATCH response), falling back to the email if that's empty;
  `AssigneeEmail` is `*req.AssigneeEmail` verbatim — guaranteed correct
  since it's exactly what the caller requested. Same pre-PATCH
  `GetCaseByID` no-op guard as `case.status_changed`: a caller re-PATCHing
  the case's own current assignee must not send every watcher a false
  "case assigned" email — compares `cv.AssignedEngineer.Email` against
  `*req.AssigneeEmail` before the PATCH, same as `cv.State` there.

- **`snCaseService.UpdateCase`** also publishes `case.acknowledged` via
  `publishCaseAcknowledged`, called only when `req.Acknowledge` was true and
  the acknowledge genuinely claimed the case for the first time —
  `resp.Case.AlreadyAcknowledged` distinguishes that from a repeat
  `Acknowledge:true` call that succeeded without changing anything (see
  `UpdateCaseRequest.Acknowledge`'s own doc comment); only the former is a
  real event worth a Chat alert. Chat-only, like `case.assigned` used to be
  blocked and now isn't — but `case.acknowledged` has no email reaction at
  all, ever, so its own `events.CaseAcknowledgedPayload` has no
  `Recipients`/watch-list concept whatsoever, unlike every other `case.*`
  payload. Re-fetches via `GetCaseByID` rather than trusting the PATCH
  response, same "re-fetch rather than trust a narrow response" precedent
  as `publishCaseCreated`: `snUpdateCaseResponse`'s acknowledge path only
  ever echoes `Number`/`AlreadyAcknowledged`/`AcknowledgedBy`, none of which
  cover `CaseNumber`/`WSO2CaseID`/`Severity`/`Product` — everything
  `csm-notification-service`'s Chat alert needs to display (see that
  service's own `CLAUDE.md` for the card's exact shape). Also sets
  `CaseType` (`strings.ToUpper(derefString(cv.Type))`, the same convention
  `publishCaseCreated`'s own `CaseType` uses) — added so
  `csm-notification-service` can render a security_report_analysis
  acknowledgement with its own dedicated, no-severity card instead of
  showing "Unknown" where a severity would be (that type never carries
  one). `caseService.publishCaseAcknowledged` (the plain-Postgres path) sets
  the identical field the same way. **`CaseType` is new on this payload, and
  `csm-notification-service`'s own event decoding rejects an unknown field —
  deploy that service's build that declares `CaseType` before deploying this
  one**, or an overlapping rollout has every `case.acknowledged` event fail
  validation there, retry, dead-letter, and eventually drop (see that
  service's own `CLAUDE.md`/`events.go` for the matching note).

- **`snCaseService.UpdateCase`** also publishes `case.severity_changed` via
  `publishSeverityChanged`, called only when `req.Severity` was set AND
  actually differs from the case's prior severity — the same pre-PATCH
  `GetCaseByID` no-op guard `case.status_changed`/`case.assigned` use
  (`req.State`/`req.Severity`/`req.AssigneeEmail` are already mutually
  exclusive per request, so this and the status/assignee blocks never both
  fire for the same call). Unlike `case.acknowledged`, this has both an
  email reaction (`Recipients`, the same watch-list-emails audience as
  `case.status_changed`/`case.assigned`) and a Chat alert (`Product`, same
  `caseProductName(before)` reasoning as `publishCaseCreated`/
  `publishCaseAcknowledged`) — `csm-notification-service`'s `dispatch`
  package fans this one payload out to both channels. `OldSeverity` comes
  from the pre-PATCH `GetCaseByID` enrichment (`before.Severity`);
  `NewSeverity` from the PATCH response's own echoed severity
  (`resp.Case.Severity`, only set when `snResp.Case.Severity != nil`) — no
  second `GetCaseByID` needed the way `publishCaseAcknowledged` needs one,
  since `UpdateCase`'s existing pre-PATCH enrichment already supplies
  everything this payload needs (`CaseNumber`/`WSO2CaseID`/`CaseTitle`/
  `Product`/`Recipients` all come from that same `before` `CaseView`). Same
  "empty `Recipients` list skips the whole publish" precedent as
  `publishCaseCreated` — including the Chat alert, since this event has no
  Chat-only path the way `case.acknowledged` does; a severity change with
  no watchers has nobody to notify by design.

`caseProductName(cv)` (a small shared helper) resolves
`cv.DeployedProductDetails.Product.Name` (e.g. `"WSO2 API Manager"`, `""`
when the case has no deployed product) — used by `publishCaseCreated`,
`publishCaseAcknowledged`, and `publishSeverityChanged` to populate their
payloads' `Product` field, a purely-display value in
`csm-notification-service`'s Chat cards. `CaseCreatedPayload.Product` was
previously never populated at all ("this service has no data source for it
yet"); it plays no role in Chat routing on the receiving side —
`csm-notification-service` removed its earlier per-product Chat-space
routing (`GoogleChatConfig.Spaces`, `DEFAULT_CHAT_PRODUCT`) once it became
clear this deployment has no real per-product Chat space need:
`case.created`/`case.acknowledged`/`case.severity_changed` now always route
to a single fixed Chat audience regardless of `Product` — see that
service's own `CLAUDE.md`.

`caseTeamName(cv)` (same shared-helper pattern) resolves
`cv.AccountDetails.CreTeam.Name` (e.g. `"Team Nova"`, `""` when the case
has no account or the account has no CRE team) — used by the same three
publishers to populate their payloads' `Team` field, also purely display in
`csm-notification-service`'s Chat cards for these three event types (SLA
breach alerts are the one place a case's team genuinely drives Chat
routing — see `csm-notification-service`'s own `CLAUDE.md`, "SLA
breach-alerting engine"). `cv.AccountDetails` (and its `CreTeam`) is
resolved by `GetCaseByID` from the case's own embedded ServiceNow account
object at no extra request cost — but as of this field's introduction,
that embedded object's `creTeam`/`sreTeam` are documented in
`snCaseAccount`'s own doc comment as not yet guaranteed to be populated by
the ServiceNow integration, even though the standalone accounts endpoint
does return them. `Team` may therefore come back empty in practice until
that catches up — not a bug in this service if so.

**`caseService.UpdateCase` (the Postgres data source) supports
`Acknowledge`/`AssigneeEmail` too** — `caseService.acknowledgeCase`/
`updateCaseAssignee` (own branches in `UpdateCase`, alongside
`updateCaseWatchList`/`updateCaseParent`/`updateCaseFields`) write
`work_item.acknowledged_by_user_id`/`assigned_to_id` via
`CaseRepository.AcknowledgeCase`/`UpdateCaseAssignee`.
`CaseRepository.AcknowledgeCase` claims a case first-write-wins inside a
transaction that row-locks `work_item` (`SELECT ... FOR UPDATE`) before
reading whether it's already claimed, so two concurrent Acknowledge calls on
the same case can't both believe they were first; it returns
`alreadyAcknowledged` plus whoever now holds the claim, read back from the
same "user" join regardless of which branch actually ran. `UpdateCaseAssignee`
has no such guard at all — it unconditionally writes `assigned_to_id` every
call, no no-op detection in the repository layer.
- **This service's own contribution on top of that**: neither
  `acknowledgeCase` nor `updateCaseAssignee` originally published a
  `case.acknowledged`/`case.assigned` event on the Postgres data source at
  all — Acknowledge/AssigneeEmail worked (the write itself succeeded,
  ServiceNow-mirror dispatch fired under dual-write mode), but
  `csm-notification-service` never heard about either one unless
  `DATA_SOURCE=servicenow`. Closing that gap added:
  - **`updateCaseAssignee`'s own no-op detection**, done at the service
    layer since the repository doesn't do it: a `GetCaseByID` fetch right
    before the write (gated on `s.publisher != nil`, so a deployment with no
    Event Hub configured pays nothing extra) compares
    `cv.AssignedEngineer.Email` against the requested `AssigneeEmail`
    case-insensitively — the same guard `snCaseService.UpdateCase`'s own
    AssigneeEmail path applies, just done here instead of in SQL.
  - **`publishCaseAcknowledged`/`publishCaseAssigned`**, reusing the exact
    same shared helpers/payload shapes ServiceNow's own versions do
    (`caseProductName`/`caseTeamName`/`watchListUserEmails`,
    `events.CaseAcknowledgedPayload`/`CaseAssignedPayload`) — both live in
    the same `service` package, so nothing needed duplicating.
    `publishCaseAcknowledged` only fires when `!alreadyAcknowledged` (a
    repeat `Acknowledge:true` against an already-claimed case changed
    nothing, so nothing to publish — the same distinction
    `snCaseService.publishCaseAcknowledged`'s own call site makes) and takes
    `acknowledgerName` straight from `AcknowledgeCase`'s own return value, no
    second lookup. `publishCaseAssigned` re-fetches the case via
    `GetCaseByID` *after* the write (the pre-write fetch above exists only
    to detect the no-op, not to reuse as a payload source) and guards
    `cv.ProjectDetails` as nilable — unlike ServiceNow's `CaseView`, which
    always has one, this data source's does not (see `GetCaseByID`'s own
    comment on why project/deployment joins are `LEFT JOIN`s here).
  - **`GetCaseByID`'s query now also joins `acknowledged_by_user_id`**
    (`LEFT JOIN "user" ack ON ack.id = wi.acknowledged_by_user_id`, same
    pattern as its pre-existing `assigned_to_id`/`ae` join) to populate
    `CaseView.AcknowledgedBy` — previously always nil on this data source
    even after a successful Acknowledge, since nothing read the column back
    for display outside `AcknowledgeCase`'s own one-off query.
- **Not carried over from the ServiceNow path**: there is no elevated-role
  check on `Acknowledge` here — `acknowledgeCase`'s own doc comment notes
  this is deliberate, not an oversight: no Postgres-side permission model
  exists yet, so this data source only requires a known authenticated
  caller, same as every other Postgres case mutation. `SearchCaseView` still
  has no `AcknowledgedBy` field either (matching ServiceNow's own
  `SearchCaseView`-equivalent, which doesn't surface it there either — only
  `GetCaseByID` does).

**`work_item_activity` (migration 0055) now gets written to on the
Postgres data source too.** `SearchCaseActivities`' own `field_change` branch
already rendered any `field_name` generically (`caseActivityFieldChangeLabel`
title-cases it, e.g. `"assigned_to_id"` → `"Assigned To Id"`) — the table was
fully wired up on the read side, but **nothing in this codebase ever wrote to
it** on this data source (the ServiceNow data source's own case activity
comes from a live upstream call instead, not this table; this table appears
to exist for the ServiceNow data source's own sync process to populate,
which this data source has no equivalent of). The practical symptom: a
Postgres-native state/severity/workState/assign/acknowledge/parent change
produced no entry in the case's own activity feed at all — a real, reported
gap ("with servicenow data source all are shown").
- **`CaseRepository.RecordCaseFieldChangeActivity(ctx, caseID, fieldName,
  oldValue, newValue, actorEmail)`** is the missing write half — a plain
  `INSERT INTO work_item_activity`. `caseService.recordFieldChangeActivity`
  wraps it best-effort (log and ignore on failure, same posture as every
  `publishXxx` helper in this file): the mutation itself has already
  succeeded by the time this runs, so a failure here must never undo it or
  report the request as failed. A blank `actorEmail` skips the write
  entirely (no anonymous rows) rather than inserting one with an empty
  `user_email`.
- **Old/new value convention, since there's no ServiceNow sync to match
  against**: `state`/`severity`/`work_state` store the raw lowercase domain
  enum value (e.g. `"work_in_progress"`), the same representation the JSON
  API already uses for these fields — no separate display-label map
  invented purely for this. `assigned_to_id`/`acknowledged_by_user_id`
  store a human display name instead (e.g. `"Jane Doe"`, or `"Unassigned"`
  for "no prior assignee") — a raw UUID would be useless to a human reading
  the activity feed, and `caseActivityFieldChangeLabel` already title-cases
  `field_name` itself to say *which* field, so the value only needs to say
  *who*. `parent_id` stores the parent case's own number (e.g.
  `"CS0001"`), fetched via an extra best-effort `GetCaseByID` before/after
  the write in `updateCaseParent` (rare operation, so the extra round trips
  are an acceptable cost) — an empty string if that lookup fails.
- **Call sites**: `updateCaseAssignee`/`acknowledgeCase`/`updateCaseParent`
  already resolve an `actor` for other reasons (ServiceNow mirror
  attribution, first-write-wins claiming) and reuse `actor.Email` directly.
  The main `UpdateCase` body's state/severity/workState branch is the one
  exception — it has never required an authenticated caller before (no
  permission model exists for Postgres-side case mutations at all yet), so
  it resolves the actor **best-effort**: a missing/invalid `x-user-id-token`
  just means this update's activity entry is skipped, not a newly-rejected
  request. That branch's own `before` `*domain.CaseView` fetch (previously
  gated on `s.publisher != nil && req.State != nil`, only for
  `case.status_changed`'s sake) is now unconditional whenever `req.State` or
  `req.WorkState` is set, since the activity write needs the prior value
  regardless of whether Event Hub is configured at all.
- **Workaround, fix ETAs, update released**: `updateCaseFields` logs
  `workaround_provided_on` (set stores the new timestamp, recall stores the
  prior timestamp as old and an empty new; a recall of an unset workaround
  logs nothing). It reads the prior stamp via `GetCaseWorkaroundProvidedOn`
  (`GetCaseByID` does not populate `WorkaroundProvidedOn` on this data
  source) only when `WorkaroundProvided` is in the request; a failed read is
  logged and never fails the update. `updateCaseMarkFixIssued` logs `fix_issued_on` as
  "Update Released" only when `!alreadySet`. Timestamps are RFC 3339 UTC so
  the feed renders them as date-times. `best_case_eta`/`most_likely_eta`/
  `worst_case_eta` are logged only when a date actually changed (`YYYY-MM-DD`,
  old empty when previously unset), read from a best-effort `GetCaseByID`
  before-state taken only when an ETA date is in the request; a failed read
  skips the ETA entries, never the update. `CaseRepository.UpdateCaseFields`
  also stamps `work_item.eta_shared_on = NOW()` server-side in the same
  UPDATE whenever a written date differs from the stored one (no request
  field, so a pure M2M caller stamps it too); that stamp is logged as
  `eta_shared_on` (RFC 3339 UTC) and makes the fix-ETA SLA clocks complete
  via `CompleteFixEtaSharedClocks`. Both paths resolve the
  actor with `resolveActorOrM2M`, so a pure M2M caller is attributed to its
  client id (the same value already stamped on `work_item.updated_by`)
  instead of being dropped by the blank-email guard; such a row has no
  matching `"user"` record, so the feed shows the client id and no display
  name. The rest of the plain-field bundle (Subject/Description/
  DeploymentID/DeployedProductID/RelatedCaseID) writes no activity entry.

Every helper above runs **synchronously** (not detached/async the way
`apps/csm-portal/backend`'s own `internal/handler/cases.go` `publishAsync`
is), each bounded by its own 5s `context.WithTimeout`
(`publishCaseCreatedTimeout`/`publishIncidentCreatedTimeout`/
`publishCommentAddedTimeout`/`publishStatusChangedTimeout`/
`publishSeverityChangedTimeout`) so a slow
ServiceNow or Event Hub round trip can't consume this service's own
request timeout — a deliberate simplicity trade-off over the async+
`WaitGroup`-drain pattern, made because this service (unlike that backend)
has no existing per-handler struct to hold a drain hook, and adding one
purely for this would be a larger change than the added latency (typically
well under a second) justifies. Revisit if that latency turns out to matter
in practice. Every helper's failure — enrichment or the publish call itself
— is logged (`slog.Error`/`slog.Warn`) and does **not** fail
`CreateCase`/`CreateCaseComment`/`UpdateCase`/`CreateIncident`'s own
response: the case/comment/incident already exists in ServiceNow by that
point, so a notification-side hiccup must not be reported to the caller as a
failed
create.

## Attachment files held by the portal backends (Azure Blob Storage)

Work item, comment-image and deployment attachment files (`work_item_attachment`,
`comment_attachment`, `deployment_attachment`; `case_attachment` is an older table: nothing writes it and
nothing lists it any more, existing rows are only moved with their ticket) are read and written by the portal backends (`apps/customer-portal/backend-v2`,
`apps/csm-portal/backend`) in Azure Blob Storage, through `libs/azblobstore`. **This service never
touches a file**: it has no file store and needs no storage setting. It keeps the access checks (the
caller's own row-level security), the three attachment tables, the size and type rules, and the
storage key layout (`filestore.Key`, the same layout the migrated files use).

Routes, registered only when `db != nil` (otherwise 404): `POST /attachments/upload`,
`POST /attachments/upload/{id}/authorize`, `POST /attachments/upload/{id}/confirm`,
`POST /attachments/locate`, `GET /attachments/inline/{id}/location`, `POST /attachments/delete`,
`POST /attachments/uploads/cleanup` and `POST /attachments/uploads/cleanup/acknowledge`. Code:
`internal/filestore` (the key layout), `service.StoredAttachmentService` (`stored_attachment_service.go`,
`stored_attachment_backend.go`), `repository.StoredAttachmentRepository`, `handler.StoredAttachmentHandler`.

**Listing, and what no longer exists.** `POST /attachments/search` (always registered, PostgreSQL only)
lists metadata for a case, change request, incident, conversation or deployment (`deployment_attachment`);
it never lists a pending, failed or deleted row. Attachments have no data source switch: the
`ATTACHMENT_DATA_SOURCE` setting, the ServiceNow attachment dual-write (`caseAttachmentDualWriteService`),
the ServiceNow attachment calls in `snCaseService`, the legacy routes (`POST /attachments`,
`POST /attachments/{id}/confirm`, `GET /attachments/{id}`, `GET /attachments/{id}/content`,
`GET /attachments/{id}/case`, `PATCH /attachments/{id}`, `DELETE /attachments/{id}`) and the base64
`attachments` array of `POST /cases` were all removed. Every request decoder rejects an unknown field, so
a client that still sends `attachments` on create-case gets a 400; a case is created without files and
they are uploaded afterwards. With `DATA_SOURCE=servicenow` the search is answered by PostgreSQL through
the service's own fallback. A comment image is authorized through `GET /attachments/inline/{id}/location`,
not through the removed parent-case route. The case activity feed follows `DATA_SOURCE` like every other
case route.

**The storage key is internal.** `authorize`, `locate` and `inline/{id}/location` return a
`storageKey`. It is for the portal backend that asked and **must never be sent to a browser**: a
backend must strip it from anything it forwards. Every response is `Cache-Control: no-store`.

**Access is the caller's own.** The repository holds a `*Scoped`, so reads and the INSERT run
under the attachment tables' RLS (migration 100026): an external caller needs to be a
`REGISTERED` member of the parent's project, a parent with no project is internal-only, and an
attachment of a `WORK_NOTE` comment stays internal because `comment_attachment`'s policy goes
through `comment`'s. An external INSERT must be `PENDING` with no `storage_key`. UPDATE and DELETE
are internal-only, which is why confirm runs `MarkComplete`/`MarkFailed` under
`repository.WithSystemIdentity` after its own checks. There is deliberately no `AccessService`
in the upload, locate and delete paths. The three tables have no row-level id default except
`work_item_attachment` (migration 0179), so `InsertPending` generates the id.

**The flow.**

1. `POST /attachments/upload` checks the parent as the caller (a hidden parent is 404), refuses a
   **closed work item for every caller, internal ones included** (409), checks size and type, inserts a
   `PENDING` row (`created_by` = the caller's email) and returns `attachmentId`, `number`, `maxBytes`
   and `expiresAt`. `expiresAt` is when an unconfirmed upload may be cleaned up
   (`abandonedUploadAge`, 24h). Charged one unit of the per-caller allowance (60 per minute, in
   memory and per pod).
2. The backend receives the file from the browser in chunks and, **for every chunk**, calls
   `POST /attachments/upload/{id}/authorize` (`{type}`). It checks, as the caller, that the upload is
   theirs, still `PENDING` and its work item still open, and returns `storageKey`, the declared
   `sizeBytes`/`contentType`, `maxBytes` and `name`. So access removed part-way stops the upload, and
   the backend never takes a path from the browser. Not charged against the allowance (a 100 MiB file
   is a handful of calls).
3. After the last chunk the backend commits the file, then calls
   `POST /attachments/upload/{id}/confirm` with `{type, sizeBytes, contentType?}`. This service cannot
   look at the file, so it trusts what the (internal) backend reports but **checks it against the
   declaration and the limits**: `sizeBytes` is required (400 without it, and that does not fail the
   upload), must equal the declared size and not exceed the limit, and for a comment image
   `contentType` (the type the backend found by reading the bytes) must be PNG, JPEG or WebP. A refusal
   records the row `FAILED` and **the backend must then delete the file it committed**. The row is
   marked `COMPLETE` with the key from `storageKeyFor`. A repeated confirm answers the same.
4. Read: `POST /attachments/locate` (`{type, id}`) checks the caller may see the attachment and returns
   its `storageKey`, or `available: false` with a reason (`NOT_STORED`, `FAILED`, `DELETED`); an
   attachment the caller cannot see is 404. Charged one unit of the per-caller allowance.
   `GET /attachments/inline/{id}/location` is the same for an inline image (comment row first, then a
   migrated work-item image; `410 attachment_removed`). Not charged.
5. Delete: `POST /attachments/delete` marks the row `DELETED` (soft delete; `deleted_on`/`deleted_by`,
   migration 0249). Only the person who uploaded it may delete (403 otherwise), **or a portal admin through
   the CSM portal backend**: the backend sets `asAdmin: true` in the body when the caller's token roles give
   `PermAdmin`, and this service honours it only when the caller's client id is `CSM_PORTAL_BACKEND_CLIENT_ID`
   (`WithStoredAttachmentAdminDelete`, like portal banners: the admin decision is made once, in the backend, not
   against a second `AUTH_ADMIN_ROLES` list here; from any other caller the flag is ignored and the 403 stands;
   the audit line carries `adminOverride`). Never once the work item
   is closed (409), even for an admin, an image embedded in a comment is not deleted on its own (400), and a repeated
   delete answers 204. It **does not remove the file**: the backend removes it afterwards, so it
   should `locate` first to get the key. A `DELETED` attachment has no file to download, and the case
   attachment lists and the activity feed skip it (`listedStoredAttachmentSQL`, which also hides
   `FAILED` rows and uploads still in flight). Each delete writes an `attachment deleted` audit line.

**Inline comment images** are uploaded against the work item before the comment exists, so a new image
is a `comment_attachment` row with `comment_id` NULL and `work_item_id` set (migration 0150), visible
only to its uploader. The portals upload a pasted image when the comment is sent, and the comment's
HTML refers to it as `src="/<attachment id>"`. When a comment is created or edited
(`caseService.createCaseCommentAs`, `commentService.CreateComment`/`UpdateComment`, through
`InlineImageLinker.LinkFromContent`) entity-service reads those ids out of the content and links each
image (`comment_id` set), but only if the comment's author uploaded it, it is stored, and it belongs to
the comment's own work item. That is best effort: a failure is logged and the comment is saved anyway.
Content that embeds a base64 image is saved as written (this service stores no file), but a NEW comment or a
record's description typed by a user is held to the same limits (`ValidateEmbeddedImages`: at most 5 images and
the total size, decoded). A machine caller (no user) and an edit of an existing comment are not checked.

**Limits per comment or description.** One comment or description shows at most 5 images
(`MaxInlineImagesPerContent`) and at most `INLINE_IMAGES_TOTAL_MAX_MB` together (1 MB by default); one image is at most
that big too. Comment create (`commentService.CreateComment`,
`caseService.createCaseCommentAs`) and edit (`UpdateComment`) call `InlineImageLinker.ValidateCommentImages`
BEFORE saving and answer a 400 in words; only the author's own images on the comment's work item are counted
(the same rule `LinkFromContent` links by). The check costs nothing for content with no image reference
(`mayHaveInlineImages`, one regexp).
On an edit, images already linked to that comment are kept: they count toward the 5 but not toward the size limit,
which applies to the images the edit adds (so lowering `INLINE_IMAGES_TOTAL_MAX_MB` never blocks editing an older comment).

**A security report's file is uploaded before the case exists.** A `security_report_analysis` must never
exist without its report, and creating the case first and uploading afterwards left a case with no file
whenever the upload was cancelled or the tab refreshed. So the file goes first: `POST /attachments/upload`
with `type: "work_item"` and `projectId` (instead of `parentId`) records a **draft** `work_item_attachment`
(`work_item_id` NULL, `project_id` set; migration 0280, policies 100028) that only its uploader can see and
that no list shows (every list joins `work_item`). The chunks and the confirm are the ordinary calls. Then
`POST /cases` carries `attachmentIds`: `validateReportDrafts` checks them BEFORE anything is created (each a
COMPLETE draft of that project uploaded by the caller, not linked, at most `MaxCreateAttachments` = 10) and,
for a `security_report_analysis` created by a user, refuses a request with none (400, `reportRequiredMessage`);
the link itself differs by data source. **Plain `postgres`: atomic.** `createCaseTx` calls `linkReportDraftsTx` in the
create transaction (the service passes the email it validated as `ReportDraftOwnerEmail`): one guarded UPDATE
takes only rows that are still COMPLETE drafts of that project uploaded by that email, and unless it takes every
named file the create fails with a 400 and rolls back, so a case never exists without the files it was created
with. Two creates naming the same file cannot both succeed: the second UPDATE waits on the row, then finds it
taken (`TestCaseCreateMemberRLS_LinksReportDraftsAtomically` races two creates). The UPDATE is internal-only, so the
transaction is marked internal for that one statement, as `insertAsCheckedProjectMember` does for the insert.
**Dual-write (`createCaseSNFirst`): not atomic, on purpose.** ServiceNow already has the case when the Postgres row
is written, and that insert must not fail (an orphaned ServiceNow case is the worse outcome, see
`CreateCaseFromServiceNow`), so `linkReportDrafts` runs after it, best effort: a link that fails leaves a case
whose file is still a draft and is logged at ERROR with the ids. A machine caller (no user token) is not held to the minimum.
A linked file keeps its `workitems/drafts/attachments/` storage key (the row holds the key, nothing moves).
**An abandoned draft is cleaned up.** A PENDING one is marked FAILED by the ordinary cleanup after 24 hours. A
COMPLETE one whose case was never created is handed over by `POST /attachments/uploads/cleanup` in `orphans`
(`type: "work_item"`, with its storage key; `ListUnlinkedReportDrafts`, served by
`idx_work_item_attachment_unlinked_drafts`) once it is 25 hours old, and marked DELETED only when the caller
acknowledges it, exactly like a comment image. The 1 hour past 24 is deliberate: `POST /cases` refuses a draft
older than 24 hours (`reportDraftUsableAge`, `ListReportDrafts` takes a `notBefore`), so a draft is never linked to a
case after its file was handed over for deletion. A form left open more than a day gets a 400 and the file must be
attached again. Still not built: the job in the portal backends that deletes the files and acknowledges them (it is
missing for comment images too).

**Description images (uploaded before the record exists).** A rich-text description can show inline images
before its case exists. `POST /attachments/upload` with `type: "comment"` takes `projectId` INSTEAD of
`parentId` (exactly one; both or neither is a 400): the row is a **draft** (`comment_attachment`:
`comment_id` and `work_item_id` NULL, `project_id` set, migration 0250). The caller must be a REGISTERED
member of the project (internal callers unrestricted, an unseen project is 404; `repo.GetProject`, since
`project` has no RLS); same PNG/JPEG/WebP rule and per-image limit. A draft's storage key is
`csm/projects/<project>/workitems/drafts/inline_attachments/<number>_<name>` (`storageKeyFor`, `draftFolder`);
it is stored at confirm. Once the image is linked to a record, the next time a portal backend reads it
`GET /attachments/inline/{id}/location` returns `relocateTo` (`csm/projects/<project>/workitems/<work item>/inline_attachments/<number>_<name>`,
the same folder as a comment's images; the number tells them apart); the backend copies the file there, removes the draft copy and
calls `POST /attachments/inline/{id}/relocated` with that key, which makes the row point at it (only the key this service computes is
accepted; `UpdateStorageKey` is guarded on the old key, so a repeat is harmless). Until then, and if the backend cannot move it,
the draft key stays valid. Authorize/confirm resolve the parent through
`parentOf` (the project for a draft). RLS (100027): a draft is visible only to its uploader while a project
member; a LINKED description image (`comment_id` NULL, `description_image` true, `work_item_id` set) is
visible to anyone who can see the work item's project, except a CHANGE REQUEST's (internal-only: the customer-visibility rule cannot be restated in RLS); an external INSERT of a draft must be PENDING, no
`storage_key`, `created_by` = their email, project member. UPDATE/DELETE stay internal-only.
Every create path with a rich-text description (`caseService.CreateCase`, both plain and dual-write, so all of
case/service_request/engagement/security_report_analysis/announcement, and `changeRequestService.CreateChangeRequest`)
calls `validateDescriptionImages` BEFORE creating anything (`ValidateDescriptionImages`: at most 5 distinct
images, total within the limit, each a COMPLETE draft of that project uploaded by the caller and not linked
elsewhere, no `src="blob:`; a 400 in words otherwise; unreferenced drafts are ignored) and `linkDescriptionImages`
right after the record exists (`LinkDescriptionImages`, best effort: one guarded UPDATE as the system that sets
`work_item_id` and `description_image = true` only while the row is still a draft of that project by that
email). Both are free for a description without an image reference. `data:image` base64 images are NOT
refused (other callers still send them) but count against the same 5-image and total-size limits when a
user typed them (`ValidateEmbeddedImages`; a machine caller is not checked). Incidents and problems have no project on their create request, so
they take no draft images; the ServiceNow-only data source stores no images.
`LinkInlineImages` (comments) never takes a `description_image` row.

**Cleanup.** Nothing here deletes a blob, so cleanup is a two-step handoff to a caller that can both
delete blobs and call this service (internal callers only). `POST /attachments/uploads/cleanup` marks
uploads still `PENDING` after 24 hours `FAILED` (an upload that was never confirmed leaves nothing in
storage: uncommitted blocks expire by themselves) and returns the comment images that were never linked
to a comment or (for drafts) a record's description in `orphans` (`{id, storageKey}`) **without marking them `DELETED`**, so every run lists them again until
the caller removes the files and then calls `POST /attachments/uploads/cleanup/acknowledge` with their
ids (at most 200). Only then are they marked `DELETED`. A `DELETED` row is never listed again, so marking
first would lose the key if the response were lost; this way nothing is lost and a repeated call is safe.
Acknowledge only marks an id that is still an orphan (re-read from the unlinked list), so it cannot be
used to delete an arbitrary image; others are counted as `skipped`. An unlinked image with no file is
marked `DELETED` straight away. A draft description image (no work item, `project_id` set) is abandoned after 24 hours like an unlinked comment image; a LINKED one (`description_image = true`) is never listed (`ListUnlinkedImages` filters `description_image = false`).

**Audit.** Each upload start, link, delete and cleanup writes an `audit: true` line with the
`callerId` (the user's UUID, else the client id of a machine caller), the `correlationId`, the kind and
the attachment id. The email is not logged (personal data) and a storage key is never logged.

Verification: unit tests use in-memory fakes; the repository integration test needs
`STORED_ATTACHMENT_TEST_DSN` (a role that does not bypass RLS, all migrations applied).

## Portal-driven membership writes

`CSM_MIGRATION_PORTAL_WRITES_ENABLED=true` (exactly `"true"`, off by default)
registers four write endpoints under the existing `/projects/{id}/contacts`
namespace. They are how **both** portals change who is a contact on a project:
the Customer Portal when a customer admin manages their own users, and the CSM
Portal when an account manager does it for them. Same endpoints, same
semantics, one implementation — `service.ProjectMembershipWriteService`
(`project_membership_write_service.go`), `handler.ProjectMembershipHandler`.

The CSM database is the source of truth. Salesforce is kept in step, not read
from as an authority. The Service Bus subscriber still feeds
Salesforce-originated changes into the ingest above, so a portal write and a
Salesforce edit converge on the same rows.

### The write ordering, and why the database commits last

Every one of the four follows the same shape:

1. Open the Postgres transaction. **Take a transaction-scoped advisory lock
   on the (project, address) pair**, then read the project and its account,
   and the membership that may already be there.
2. Write **Salesforce inside that transaction**, searching before every create.
3. Write the rows through the existing membership `Upsert`.
4. Commit.

The property this buys, agreed explicitly: **the database and Salesforce are
updated together or neither is, and the caller gets an error.** The reasoning
is one asymmetry — Salesforce has no transaction, so once its write returns it
is final; PostgreSQL does, and rolling it back costs nothing. So the only
participant that can be undone goes **last**. Anything that fails before the
commit leaves both systems exactly as they were.

`repository.ProjectMembershipRepository.UpsertWithin` is what holds the
transaction open across the Salesforce half: it takes a
`MembershipWritePlan`, a callback given the resolved
`MembershipWriteContext{Target, Existing}` and returning the
`SalesforceMembershipUpsert` to write. This deliberately **reuses
`upsertMembershipTx`**, the same seven-step resolve-and-write the Salesforce
ingest uses — there is exactly one writer of customer memberships into
Postgres, and it did not get a second copy.

Two details worth knowing:

- **The Salesforce half runs before the row write, not after**, even though
  the design reads "write the rows, then Salesforce". The rows need the
  Salesforce ids: `project_contact.sf_id`, `account_contact.sf_id` and
  `"user".sf_id` are stamped from the records this step creates or finds.
  What matters for correctness is unchanged — the commit is still last, and
  it is still the only thing that can be rolled back.
- **Every Salesforce create is preceded by a search.** The Sales Entity
  create endpoints are deliberately not idempotent, so searching first is
  what makes a retry, a hand edit made directly in Salesforce, and an
  orphaned record from a previous failure all get *adopted* rather than
  duplicated.
- **A contact the membership already links to is read by ID, not by
  address.** `project_contact.email` (the address the person was invited
  under) and the Salesforce Contact's own `Email` are different fields and do
  drift apart — `domain.UserContactAccess` compares them for exactly that
  reason. Resolving a known membership by address could therefore miss its
  Contact, and the search-first rule would then do the wrong thing very
  confidently: create a second Contact, create a second `Project_Contact__c`,
  and leave the real membership untouched while the role change or
  deactivation reported success. `writeSalesforce` calls `GetContact` with
  `MembershipWriteContext.Existing.ContactSfID` whenever it has one, and only
  falls back to the address search when that id does not resolve (so every
  self-healing path still works).
- **Concurrent writes for the same (project, address) are serialized**, by
  `pg_advisory_xact_lock(hashtextextended(projectId || '|' || email, 0))`
  taken as the transaction's first statement. Under READ COMMITTED the reads
  in step 1 see nothing of an uncommitted sibling, and those reads are what
  decide between "invite" and "change" — so a double-submitted invitation, or
  two admins inviting the same person at once, would both find no membership,
  both search Salesforce (both searches finishing before either create), and
  both create. Two Contacts, two `Project_Contact__c` records, two e-mails.
  The lock holds for the whole write *including* the Salesforce calls, which
  is the point: that is exactly the window. It is keyed per (project,
  address), so unrelated writes never queue behind each other — and the same
  address being invited to two different projects at once is still two
  Salesforce contact searches, which the search-first rule handles only if
  the first has committed. That narrow case is unchanged.

**The one residue.** A commit that fails *after* Salesforce succeeded leaves a
Salesforce record with no row behind it. The search-first rule makes that
self-healing — the next write for the same person adopts it — but it is also
recorded, so it can be retried rather than lost:
`repository.ErrMembershipCommitFailed` marks that specific case, and
`recordSalesforceOrphan` writes it to **`event_publish_failures`** with
`eventType = "salesforce.membership_write"`, the membership Salesforce id as
`entityId`, and a JSON payload of what should have happened (operation,
project, email, the ids, state, roles, whether the contact/membership was
created). That table was reused rather than a new one added: its shape already
fits exactly (a type, the id it is about, the JSON, the error, a `resolved_on`),
and it already has a repository, a service, a search endpoint and a resolve
endpoint — so the backlog is visible the day this ships instead of needing its
own API first. A dedicated `salesforce_write_failures` table would have been
the same five columns with a second copy of all of that around them. **Nothing
drains it automatically**; recording it is the whole of the commitment here.
The caller gets a 503 ("the change could not be saved; please try again"),
which is accurate: retrying is both safe and the right thing to do.

### The four endpoints

Authorized by `authorizeMembershipWrite`: trusted callers pass; a customer must be
REGISTERED on the project (else 404) and hold `customer_admin`/`partner_admin` (else 403), and their
own email replaces `inviterEmail`. No `M2MClientIDs` entry is needed for the portal.

`{id}` is the CSM project UUID, so these sit beside the search and get already
in that namespace. `{email}` keys the membership — the way the Customer Portal
addresses a contact today, and the only identifier a caller has before the
person exists in either system. `created_by`/`updated_by` is
`portal-membership-write` (`domain.PortalMembershipWriteActor`), distinct from
the ingest's `salesforce-sync`, and the DATABASE onboarding step records
`eventType = PORTAL_WRITE` stamped with the Salesforce record's own
`LastModifiedDate` so the echo of that very write is recognised as not newer
by the ingest's duplicate guard.

| Endpoint | Body | Success | Errors |
|---|---|---|---|
| `POST /projects/{id}/contacts` | `{email, firstName?, lastName?, roles: []}` | **201** + `ProjectMembership` | 400 bad address / unknown role / no roles, 403, 404 unknown project, 409 already an active contact or a missing Salesforce id, 503 |
| `POST /projects/{id}/contacts/validate` | `{email, inviterEmail?}` | **200** + `ProjectMembershipValidation` (`valid:false` + `reason` CONFLICT/FORBIDDEN/INVALID + `message` for a refusal; INVALID with the generic support message when a Salesforce id is missing) | 400 bad address, 403 not internal, 404, 503 |
| `PATCH /projects/{id}/contacts/{email}` | `{roles: []}` | **200** + `ProjectMembership` | 400, 403, 404, 409 missing Salesforce id, 503 |
| `DELETE /projects/{id}/contacts/{email}` | — | **204** | 400, 403, 404, 409 missing Salesforce id, 503 |
| `POST /projects/{id}/contacts/{email}/resend-invitation` | — | **204** | 400, 403, 404, 409 not INVITED or missing Salesforce id, **429** inside the cooldown, 503 |

- **Invite** resolves the project and its account, finds the Salesforce
  contact by address and creates it only if absent, finds the membership for
  (project, contact) and creates it only if absent (otherwise PATCHes its
  state and roles), writes the rows, commits, then publishes
  `project_contact.invited`. State is `INVITED`, or `RE-INVITED` when a
  previously DEACTIVATED membership is being brought back. An address that is
  already an **active** contact on the project is a 409 ("change their roles
  instead") — the adopt-don't-duplicate rule is about the *Salesforce* record,
  not about re-inviting somebody who is already there. At least one role is
  required: an invitation granting nothing would provision an identity that
  sees an empty portal.
- **Validate** is Invite's dry run: the same caller gate, the same "already
  an active contact" rule and the same `InvitationValidator`, run against the
  project and membership read outside any transaction
  (`ResolveWriteContext`, no advisory lock). Nothing is written and nothing
  is published. A refusal is a 200 with `valid:false` so the caller can tell
  it apart from a failed check; a valid answer carries the Salesforce contact
  the invitation would adopt, if any. The Customer Portal calls it before
  showing the invite form.
- **Change roles** replaces the portal-managed labels of the Salesforce
  `Role__c` picklist (Portal user, Security Contact, Lead, Admin) and, with
  them, the membership's project groups. `Role__c` is PATCHed as a whole list,
  so `mergePortalManagedRoles` keeps every other label already on the fetched
  Salesforce membership (Business Contact, the six D2 labels, anything
  unknown) after the requested ones; the groups are derived from that merged
  list, so a Business Contact keeps `Business Contact  Group`. When the fetched
  membership carries neither `roles` nor `role`, the write fails (503) rather
  than overwrite blind. A re-invitation PATCHes roles the same way. The state is
  untouched (the PATCH sends only `role`). An empty list is accepted and removes
  every portal-managed role.
- **Deactivate** sets `DEACTIVATED` in both systems. Never a delete:
  DEACTIVATED is a real value of both the Salesforce picklist and
  `project_contact_state_enum`, and it is what the portal does today. The
  roles are left exactly as they are — the derived admin role ignores
  deactivated memberships, so nothing has to be erased to drop it.
- **Resend invitation** writes nothing at all. It re-publishes
  `project_contact.invited` with `resend: true`, which is the one thing that
  makes csm-notification-service bypass its own already-sent guard (that guard
  is what stops a duplicate Salesforce event turning into a duplicate email,
  so a deliberate resend has to say so). Valid only while an invitation is
  outstanding — `INVITED` or `RE-INVITED`. REGISTERED means they already
  accepted and DEACTIVATED means they should not get one; RE-INVITED is not
  the product of a resend but the state **Invite** writes when it brings a
  deactivated contact back, so a person left in it by a failed notification
  has the same right to a retry as an `INVITED` one. A
  **five-minute cooldown per membership** is enforced from the EMAIL step's
  `updatedOn` in the onboarding ledger (the record of when an invitation was
  actually sent, written by csm-notification-service itself rather than
  guessed at here); inside it the call is a 429. No EMAIL step yet means none
  has been sent, so there is nothing to wait for. With no publisher
  configured this is a 503 rather than a silent success: unlike an
  invitation, whose database and Salesforce writes are the substance of the
  call, a resend **is** the event.

**A missing Salesforce id fails the write cleanly.** Every write needs the
project's `sf_id` and its account's `sf_id`; a write on a membership that is
already there (role change, deactivate, re-invite, resend) also needs that
membership's `project_contact.sf_id` and its contact's Salesforce id. If any
is NULL or blank, `requireSalesforceLinks` (resend: an inline check) refuses
the call with a **409** carrying a generic, per-operation message ("This
contact can't be updated right now. Please contact WSO2 support.") **before any
Salesforce call**, and logs the operation, the project and membership ids and
which ids were missing. The alternative was worse on every path: a NULL
`project.sf_id` failed the target read with a raw driver error (bare 500); a
blank one reached Salesforce and was refused there with an internal
validation message, sometimes after a Contact had been created; and a
membership with no `sf_id` was looked up by (project, contact) and, on a miss,
a second `Project_Contact__c` was created — for a deactivation, a new
DEACTIVATED record beside the real one. 409 rather than 400/404/503: the
request is well-formed, the rows exist, and retrying will not help until the
data is fixed; what blocks it is the rows' current state, and a
`ConflictError` message reaches the caller verbatim.

`apierror.TooManyRequestsError` was added for the cooldown (429 in
`writeServiceError`) — the first rate-limit this service applies, and a
deliberate caller-pacing decision rather than a downstream limit passed
through, so its message is returned to the caller.

`roles` on the wire are the raw Salesforce `Role__c` labels
(`Portal user` / `Security Contact` / `Lead` / `Admin`), matched
case-insensitively and normalised to Salesforce's own spelling before being
sent. A label Salesforce would reject is a **400 naming it**, not an
`ignoredRoles` log line: the ingest is right to tolerate an unknown role on a
record Salesforce already holds (refusing would strip a real membership over a
vocabulary gap), and wrong to tolerate one a caller is asking us to write.

### Deferred Salesforce writes (`project_membership_deferred_write.go`)

The ordering above makes every invitation fail with 503 while
sales/sales-entity-service (or Salesforce behind it) is down, and a customer
admin can do nothing about that. With `SALESFORCE_DEFERRED_WRITES_ENABLED=true`
a **first invitation** survives the outage; everything else keeps failing fast.
The Salesforce half then runs in **sales-entity-service** (digiops-sales,
`membershipwrite` package), the service that owns the Salesforce connection;
this service keeps the decision, the ledger and both CSM transactions.

1. `Invite` tries Salesforce synchronously as always. Only when the validator
   or the write fails with `ServiceUnavailableError` (connection error,
   timeout, 5xx, an answer with no id) **and** the project has no membership
   for the address yet does it fall through. A validation refusal, a conflict,
   or a re-invitation of a DEACTIVATED row (which already has Salesforce ids
   and would be an UPDATE there) is never deferred.
2. The rows commit with NULL `sf_id` columns (`"user"`, `account_contact`,
   `project_contact`; the repository never matches or stamps a blank id, and
   records **no** DATABASE onboarding step, because the ledger is keyed by
   the membership id) plus a `salesforce_write_request` row (migration 0249:
   the admin's request as JSON `intent`, status PENDING) in the same
   transaction. Then `salesforce.membership_write.requested` is published to
   `SALESFORCE_WRITE_EVENT_HUB_TOPIC`, keyed by the request id, **carrying the
   whole intent and the project's and account's Salesforce ids** (Sales Entity
   cannot read this database), and `published_on` is stamped. The caller gets
   **201** with `salesforceSync: "PENDING"` and empty ids.
3. sales-entity-service consumes the command on two tiers (its own
   `SALESFORCE_WRITES_*RETRY*` policies: short fixed, then a dead-letter topic
   with exponential backoff), performs the write **search-first** (contact by
   address, membership by project and contact; create on a miss, PATCH state
   and roles otherwise) so a redelivery adopts rather than duplicates, and
   publishes `salesforce.membership_write.completed` (both ids, the stored
   state and roles) or `.failed` (`terminal: true` for a Salesforce refusal,
   `false` when its retries ran out) to `SALESFORCE_WRITE_RESULTS_TOPIC`.
   Before writing it runs the invitation checks the validator could not run
   during the outage, from the command's `allowedAccountSfIds` (the project's
   account and its partners, read here at deferral time) and `inviterEmail`:
   at most one contact per address, the inviter on an allowed account, no
   take-over of another account's live membership, the address's domain in
   the base account's or a partner's domain list, and adoption of an existing
   contact only from an allowed account. A refusal is a terminal `.failed`.
4. `startSalesforceWriteResultConsumers` (`internal/server/salesforce_write_consumer.go`)
   consumes the results. `CompleteDeferredSalesforceWrite` re-reads the
   request (settled → acknowledge; this is what makes a duplicate result
   harmless), reads the records back through Sales Entity's REST API
   (`GetProjectContact`, `GetContact`) and maps them with the ingest's
   `buildMembershipUpsert`, then in **one transaction** upserts the rows with
   the ids, records the DATABASE step and marks the request SUCCEEDED, and
   only then publishes `project_contact.invited`. The invitation email and the
   identity provisioning therefore wait for the Salesforce id; nothing else
   publishes that event for a deferred row (the Salesforce echo stays silent
   because the row is already INVITED). `FailDeferredSalesforceWrite` marks
   the request **FAILED** with Sales Entity's reason.
5. A result whose handling cannot finish (Sales Entity REST or the database
   unavailable) is retried per the results policies; on the dead-letter
   tier's last call the request is marked FAILED naming the Salesforce ids it
   could not stamp, so it never sits PENDING with nothing behind it. A
   terminal problem (the row is gone, the records do not add up) is FAILED at
   once.
6. While a request is PENDING, `UpdateRoles`, `Deactivate` and
   `ResendInvitation` answer **409** with code `salesforce_sync_pending`
   ("still being synced to Salesforce"). Once it is FAILED, or was never
   published, `UpdateRoles` and `ResendInvitation` answer **409**
   `salesforce_sync_failed` and `Deactivate` runs **locally** (no Salesforce
   half to undo), closing the request as CANCELLED so nothing picks it up. A
   row with no id and no request keeps the generic missing-id refusal.
   `salesforce_write_request.retryable` tells a FAILED row's two causes apart
   (retries exhausted vs. refused). A PENDING request that was never
   published (the command publish failed) reads as FAILED everywhere -- the
   contact lists, the refusals and the local removal -- since nothing will
   consume it without a re-publish. The contact reads
   (`POST /projects/{id}/contacts/search`, `GET …/{contactId}`) carry
   `salesforceSync: PENDING | FAILED` from the latest request row, read
   best-effort through `WithProjectContactSalesforceSync`.

What the event path does **not** cover: a command or result that is never
delivered (the row stays PENDING, `published_on` says whether the command
left at all), and an outage that outlives Sales Entity's retries (the row
says FAILED). Both need a re-publish — a sweep or a manual retry — which is
deliberately not part of this change. `membership_registration_service.go`
already skips rows with a blank `sf_id`, so a person who signs in before the
sync lands is registered on a later login. The local stack exercises the
whole loop with `scripts/csm-compose/sf-deferred-e2e.sh` and a mock
sales-entity-service that plays the consumer.

### The Sales Entity write client (`internal/salesentity/membership_writes.go`)

`SearchContactByEmail` (`POST /contacts/search {email}`), `CreateContact`
(`POST /contacts`, 201), `SearchProjectContact`
(`POST /project-contacts/search {projectId, contactId}`),
`CreateProjectContact` (`POST /project-contacts`, 201),
`UpdateProjectContact`/`UpdateProjectContactState`/`UpdateProjectContactRoles`
(`PATCH /project-contacts/{id}` with `state` and/or `role`), and
`UpdateContactLockout` (`PATCH /contacts/{id}` `{lockoutStatus}`).

Two contract details that are easy to get wrong:

- **Absence is an answer, not an error.** The by-Id `GetContact`/
  `GetProjectContact` above map an empty result to a 503 (the Salesforce event
  can arrive before the record is visible). The two *search* methods here do
  the opposite and return `found = false` with no error — "no such contact" is
  exactly what tells the caller to create one. A row that comes back not
  actually carrying the address asked for is also `found = false`: a duplicate
  contact is recoverable, a membership written for the wrong person is not.
- **`PATCH /project-contacts/{id}` answers 200 with an EMPTY body** when its
  own re-read fails, even though the write itself succeeded. That is decoded
  as a zero `ProjectContact` and **no error** — treating it as a parse failure
  would roll back a transaction over a write that actually landed. The caller
  keeps the id it already held.

**Dependency**: the two create endpoints are being added to
`digiops-sales/sales-entity-service` in a parallel change (branch
`sales-entity-contact-create`) to exactly this contract. Until they are
deployed, `CSM_MIGRATION_PORTAL_WRITES_ENABLED` must stay off — which is why
the flag not registering the routes at all is the right default: a portal
built against them fails loudly with a 404 instead of writing one system and
not the other.

### Admin is a project role now, and the account-level role is derived

**The bug this fixes.** Salesforce's `Admin` role used to map straight to the
**global** `customer_admin`/`partner_admin` role on the user, with nothing
recorded per project — and `syncGlobalRoles` computed its revoke list as
`managedAdminRoles - wanted` from *the single membership being processed*. So
processing any one non-admin membership **revoked that user's admin
everywhere**. A customer admin on project A who was also an ordinary portal
user on project B lost their admin the moment B's membership was re-ingested.

**The agreed model.** Admin is stored per project, and the account-level role
is derived from it: admin on any project under an account means admin on every
project under that account, and nothing outside it.

- `project_role_enum` **already carried `ADMIN`** (migration 0028 declared
  all five values up front), so there was no enum to widen — the task brief
  expected one, and the schema had already done it. What was missing is the
  vocabulary a membership can attach to: a membership reaches its roles
  through `project_contact_group → project_group → project_group_role →
  project_role`, never `project_role` directly. **Migration 000084** seeds the
  `ADMIN` `project_role` row, an `Admin` `project_group`, and the link between
  them, idempotently (those rows are normally seeded by the ServiceNow sync,
  so this has to be safe against a database that already has them).
  `mapProjectGroups` maps Salesforce `Admin` → that group, alongside the
  existing PORTAL_USER / LEAD_USER / SECURITY_CONTACT mappings.
- `mapGlobalRoles` no longer decides admin at all. It returns `external` plus
  `customer`/`partner` (from the contact's account classification, decision
  D1), and separately reports **which** of the two admin roles this contact
  would hold (`SalesforceMembershipUpsert.AdminRoleName`: `partner_admin` for
  a Partner-classified account, else `customer_admin`) — never whether they
  hold it.
- `syncDerivedAdminRole` (step 8 of the upsert, after the project groups are
  written; also the Contact writer, and the membership DELETED path) decides
  that, as **one query over the user's memberships**:

  ```sql
  SELECT EXISTS (
    SELECT 1
    FROM "user" u
    JOIN account_contact ac ON LOWER(ac.user_name) = LOWER(u.user_name)
    JOIN project_contact pc ON pc.account_contact_id = ac.id
    JOIN project_contact_group pcg ON pcg.project_contact_id = pc.id
    JOIN project_group_role pgr ON pgr.project_group_id = pcg.project_group_id
    JOIN project_role pr ON pr.id = pgr.project_role_id
    WHERE u.id = $1
      AND pr.role = 'ADMIN'::project_role_enum
      AND (pc.state IS NULL OR pc.state <> 'DEACTIVATED'::project_contact_state_enum))
  ```

  It binds only the user id — nothing about the membership in hand — which is
  precisely what makes the old failure impossible. Running it *after* step 7
  is what makes the membership being written count. A failed derivation aborts
  the write rather than quietly deciding "not an admin", which would revoke a
  real admin's role on a transient error.

  **Which role is the contact's, not the membership's.** The admin role (like
  `customer`/`partner`) follows the contact's account classification, so it
  no longer matters which membership is in hand: every writer passes the same
  `AdminRoleName` for the same contact, the user holds that one role when
  they are an admin, and the other is revoked. An earlier version split the
  answer by `ac.account_id <> p.account_id` per membership, which disagreed
  with ServiceNow for a partner's employee on the partner's own project and
  gave `partner_admin` to a related contact on another account's project;
  before that, a single "admin anywhere" answer combined with the role of the
  membership in hand let a non-admin partner membership trade one role for
  the other. The contact's own Salesforce `isCsAdmin` is an additional grant,
  never a revocation condition.

A deactivated membership's `ADMIN` role does not count, which is how
deactivating someone's last admin project drops their account-level role
without erasing anything. A membership DELETED in Salesforce re-derives the
role in the same transaction as the deactivation.

### Account roles on the contacts search

`POST /projects/{id}/contacts/search` lists only live memberships: DEACTIVATED
rows (the ingest's soft delete; ServiceNow hard-deleted them, so no portal ever
listed one) are left out of both the page and `total`. The change-request notice
recipients (`cr_notice_repo.go` `ProjectContactEmails`) and the SLA-status
customer-admin check (`project_stats_repo.go` `hasCustomerAdminContactExists`)
leave them out the same way. It returns each contact's
**`accountRoles`** alongside their project `roles` — a separate list, never
merged: `roles` is what they may do on *this* project, `accountRoles` what they
are across the account. It is read from `user_role`/`role` (where
`syncDerivedAdminRole` materialises the derived admin role) restricted to the
five names this write path owns — `external`, `customer`/`partner`,
`customer_admin`/`partner_admin` — so an internal role a staff account happens
to hold can never leak into a customer-facing contact list. Empty for a row
with no linked `"user"`, and always empty on the ServiceNow data source, which
has no notion of this role set. The point of it is the admin entry: both
portals can render an Admin badge on a contact list without a second call per
row.

## SLA status

**Replaces the old `sla_clocks` table entirely** (removed in migration
`000079`) — see that migration's own comment, and the history below, for
why. `GET /sla-status` (`internal/domain/entity.go`'s `SLAStatus`,
`internal/repository/sla_status_repo.go`, `internal/service/sla_status_service.go`)
now reads SLA state **live from the `sla` table** (migration `0048`), which
ServiceNow's own SLA engine populates via sync — real
`businessElapsedPercent`/`hasBreached`/`stage` per `(work_item, sla_policy)`,
not a value this service computes, schedules, or approximates itself. There
is no registration step, no duration policy to guess, and no
pause/resume/completion to track in-process any more: the synced row already
reflects all of that, pauses included.

**History, for context on the removal.** `sla_clocks` was a stand-in built
*before* the `sla` table existed in Postgres: it hand-registered a clock per
case at creation time (`sn_case_service.go`'s old `publishSLAClockRegister`),
using a hardcoded severity->duration guess
(`internal/service/sla_policy.go`'s old `slaDurations`, approximating WSO2's
own [support policy](https://wso2.com/licenses/support-policy/6.0)) rather
than ServiceNow's real SLA computation, and needed a matching amount of
in-process bookkeeping to stay roughly correct (`applyResponseSLAOnComment`
completing the `response` clock early on a qualifying comment,
`applyCaseStateSLAEffects` pausing/resuming/completing `workaround`/
`resolution` on state changes) — all of that is now redundant: the `sla`
table already reflects a support-engineer response, a case being on hold, or
a case closing, because ServiceNow's own SLA engine reacted to those same
events on its own side and the sync carried the result in. Removing this
also fixed a real, if minor, side effect: the old `TestSNCaseService_CreateCase_PublishesCaseCreated`
test only passed some of the time because `publishSLAClockRegister` was a
second, unrelated `Publish` call folded into `CreateCase`'s response path.

**`GET /sla-status` returns every currently-active clock across every
case-like work item in one paginated list** (`sla.is_active = TRUE`,
joined through `sla_policy.target` for `clockType` — `response`/
`workaround`/`resolution`, lower-cased from `RESPONSE`/`WORKAROUND`/
`RESOLUTION`), not one clock for one case. **Historical note: an earlier
design had `integrations/csm-notification-service` poll this endpoint
continuously and diff `businessElapsedPercent` against what it already
alerted on itself — that poll was abandoned** (that repo's own
`internal/slaengine/client.go` doc comment: a single page measured
6-34+ seconds against real production data, reliably tripping the gateway
timeout) **in favor of a Redis-based engine that tracks and alerts entirely
on its own**, reacting to `case.*` events rather than polling this endpoint
at all. This is a genuinely different shape from every other paginated
endpoint in this file regardless: it returns every active case's SLA data
in one bulk list with no per-project/per-case filtering, so it has its own
pagination cap (`normalizeSLAStatusPagination` — default `500`, max `2000`)
well above the generic `20`/`50` `normalizePagination` uses everywhere else.

**There used to be a `source` query param (`csm`/`servicenow`) narrowing the
result to one `sla.source` value — removed along with the column itself
(migration `0268`).** It existed so `csm-notification-service`'s Redis
engine could scope its own reconciliation read to just this engine's own,
much smaller row set, separate from the previous system's own
continuously-running sync job's rows in the same table. At cutover, that
sync job stops writing SLA rows into this table at all, so there is only
ever one writer left and nothing to distinguish a row by — `source=csm` and
`source=servicenow` would always have meant the same thing. `GET
/sla-status`/`GET /sla-status/clock-state` now simply return every active
clock, unconditionally; a caller that still sends `source` is just ignored,
not rejected.

**`is_active` is now actually cleared when a clock finishes — a real,
reported bug.** `SLAEngineRepository.CompleteClock`/`ReviseClocks` used to
only ever set `is_active = TRUE`, at `RegisterClock`'s own INSERT, and never
touch it again — so a clock that had genuinely, cleanly completed
(`ACHIEVED`) or been cancelled kept reporting as "currently active" to this
endpoint forever, which is exactly backwards from what `GET /sla-status`'s
own contract ("every *currently-active* clock") and
`csm-notification-service`'s `Reconcile` (which trusts this list to decide
what still needs tracking) both assume. `CompleteClock` now sets
`is_active = FALSE` alongside `stage = 'ACHIEVED'`, and `ReviseClocks`'
cancellation branch does the same alongside `stage = 'CANCELLED'` —
`BREACHED` is deliberately left `is_active = TRUE` (a clock whose
wall-clock duration ran out without yet being satisfied is not finished —
see `slaEngineOpenStageFilter`'s own doc comment), so this stays additive
to, not a relaxation of, the terminal-stage distinctions this engine
already makes everywhere else. Migration `0218` backfills every
already-terminal `source='CSM'` row this fix's own `UPDATE` statements
never touch (they only fire on a FUTURE `CompleteClock`/`ReviseClocks`
call) — without it, every clock that had already completed before this
shipped would stay stuck reporting "active" forever, including the exact
rows a real, reported false-alert incident traced back to.

**`GET /sla-status/clock-state` is a separate, dedicated endpoint for
checking ONE specific clock's real state — deliberately not a filter on
`GET /sla-status` itself.** Added for `csm-notification-service`'s own
pre-alert verification: a confirmed, reproduced incident had its Redis-held
completion state for a clock (its `alertedTier` cursor) silently fall out
of sync with reality — the Redis write that should have recorded a clock
finishing (on a case closing, or a qualifying comment) can fail with no
retry (see that repo's own `CLAUDE.md`, "ApplyStateEffects") — so a wake
entry scheduled when the clock was first registered could still fire a
breach alert for a clock that had, in truth, already completed cleanly.
An earlier version of this fix tried adding a `workItemId` filter to the
existing active-only `GET /sla-status` instead, and a CodeRabbit review
caught why that's insufficient: an **active-only** list can't tell "this
clock genuinely, cleanly resolved" apart from "this clock was never
registered here at all" (entity-service's own CSM registration is
best-effort, on a different trigger than the Redis side) or "a severity
revision replaced it with a brand new incarnation" — all three look
identical to that caller ("not in the active list" / "some other active row
of this type exists"), and treating either of the latter two as "resolved"
would wrongly suppress a genuine alert. `domain.SLAClockState`
(`Found`/`ID`/`IsActive`/`Stage`/`HasBreached`/`StartedOn`) exists
specifically to make those three distinguishable: `GetClockState` returns
one row for `(workItemID, target)`, **regardless of `is_active`**, with
`Found=false` (every other field zero) when no row exists at all. `StartedOn`
is what lets the caller compare clock *incarnations*, not just clock types,
after a severity revision. (The `source` query param this endpoint used to
also take was removed along with `sla.source` itself — a caller that still
sends one is simply ignored.)

**`slaId`, an optional third parameter, narrows the lookup to one exact
`sla` row instead of this method's own default — the real fix for a former
"known, deliberate limitation" here.** Without it, this method always
picked "whichever row is most recently started" for `(workItemID, target)`
— a real problem once a caller tracks a *specific* clock over time, because
the per-policy registration guard genuinely lets two policies both have a
*open* clock on the same target at once (confirmed live, not theoretical —
see `ActiveClockPolicies`' own doc comment below for the Hosting-case
example, and staging/production both show plenty of real `RESPONSE`/
`RESOLUTION` cases with more than one simultaneously-active policy). A
caller with no row id to disambiguate could have this method's own terminal-
stage answer about one sibling policy wrongly confirmed as "resolved" for a
DIFFERENT, still genuinely due sibling. `csm-notification-service` found
this the hard way: `verifyTierStillDue`'s own terminal-stage check (see that
repo's own `CLAUDE.md`) had to be reordered to close a real production false
alert, and a CodeRabbit review on that fix caught that the reordering could,
in the two-simultaneously-open-policies case, now wrongly suppress a
genuine alert instead. `ID` (this exact row's own primary key, on both
`SLAClockState` and `SLAStatus`) is what that service now remembers — in its
own Redis-held `ClockMeta.SLAID` — and passes back here as `slaId` every
time it re-checks a clock it already tracks, so entity-service's answer is
about THAT specific row, not an ambiguous "whichever one is newest." Passing
`slaId=""` (or omitting it) keeps the original behavior, for a caller that's
discovering entity-service's current policy resolution rather than
re-verifying one it already knows (`ReviseClocks`'s own
`refreshAndReconcileClock` call, deliberately — see that function's own doc
comment there). A `slaId` matching no row for the given `(workItemID,
target)` reports `Found=false`, same as no row existing at all.

**`GetClockState` also resolves `AssigneeName`/`AssigneeEmail`/`TeamEmail`/
`TeamLeadName`** (`work_item`/`account`/`"group"`/`"user"` joins, the exact
same joins/column expressions `SearchActiveSLAStatuses`'s own
`activeSLAStatusFromJoins`/`scanSLAStatus` already use for the identical
fields on `GET /sla-status`) — added once `csm-notification-service`'s SLA
breach email reaction needed them, specifically from this call rather than
a second round trip: that service already calls `GetClockState` once per
tier crossing, right before sending its Chat card, for the stale-alert
suppression check above. Resolving the email fields here too means that
one existing call now serves both purposes, with no second query against
`GET /sla-status`. This is the one deliberate widening of this method's
otherwise narrow scope (see its own doc comment on why it has no
work_item/case/announcement join otherwise) — purely for these four
display-only fields, nothing else case-like is added.

**`GetClockState` also resolves `ProjectOnboardingStatus`/`IsEvaluationAccount`**
(`project`/`project_type` joins, the same ones `SearchActiveSLAStatuses` already
uses for the identical two fields) — added because `csm-notification-service`'s
own SLA breach Chat alert had been routing with these two facts hardcoded to
`false`/`""` ever since `case.created` stopped carrying them, so an
onboarding-stage case's breach alert never reached the Onboarding Chat space
at all, regardless of the project's real `onboarding_status` (the
frustration-detection alert, which gets these facts off its own event
payload instead, never had this gap). `csm-notification-service`'s
`Engine.sendBreachAlert` now reads both straight off this same `GetClockState`
call — see that repo's own `CLAUDE.md`, "SLA breach-alerting engine", and
`internal/chataudience`'s own doc comments for the routing side of this fix
(onboarding now adds the Onboarding Chat audience on top of the case's own
team space, so both the team actually working the case and whoever is
running the onboarding see the alert — unlike an Evaluation Subscription
case, which routes to Evaluation alone).

**`GetClockState` also resolves `OnboardingTeamEmail`, a SEPARATE field from
`TeamEmail`, not a swap of it** — the Customer Onboarding team's own
`group_email` (`team.key = "customer_onboarding_team"`), populated only when
`ProjectOnboardingStatus` is `IN_PROGRESS`/`NOT_STARTED`, `""` otherwise.
`TeamEmail`/`TeamLeadName` always stay the case's real CRE team, completely
unaffected by onboarding status — an earlier version of this fix swapped
them to the onboarding team entirely, which a CodeRabbit review caught
pairing the Customer Onboarding team's lead with the CRE team's own name on
the displayed Chat card/email (`meta.Team`), a real mismatch. By explicit
request, an onboarding-stage case's breach EMAIL should reach BOTH inboxes —
`csm-notification-service`'s `sendBreachEmails` sends to `TeamEmail` and
`OnboardingTeamEmail` together in one email's "to" list, the same two-
audience shape its breach CHAT card now posts to — never one in place of
the other. Matched by `team.key` (UNIQUE), not `team.name` (`team.name`
carries no uniqueness constraint) — same reasoning
`evaluationSubscriptionProjectTypeName`'s own doc comment gives for matching
`project_type` by name instead of id. `slaClockStateOnboardingStatuses`
(`sla_status_repo.go`) mirrors `csm-notification-service`'s own
`chataudience.onboardingStatuses` by hand — keep the two in sync, or the
Chat card and the email end up disagreeing on whether a given case counts
as "onboarding." Every other field this method resolves (`AssigneeName`/
`AssigneeEmail`, and the clock state itself) is unaffected by onboarding
status.

**`SearchActiveSLAStatuses` also resolves `EngagementType`** (`eng.type::TEXT`,
lowercased — `caseLikeJoins`' own `engagement` table, already joined for every
other case-like field here) — added for `csm-notification-service`'s
`Engine.Reconcile`, its startup rebuild of Redis from this bulk endpoint, so a
migration engagement's clock metadata survives a Redis wipe/restart instead
of being rebuilt with `EngagementType` dropped to `""` (a CodeRabbit-caught
follow-up on the fix above: `ClockMeta.EngagementType` also needs a LIVE
refresh path, not just a durable one — see `events.CaseTypeChangedPayload`'s
own new `NewEngagementType` field and `case_type_transfer_service.go`'s
`publishCaseTypeChanged`, which populates it from a fresh `GetCaseByID` the
same way `Product`/`Team` already are, for the event-driven half of this).

**`GET /sla-status` is internal-caller-only** (`slaStatusService.
requireInternalCaller`, mirroring `onboarding_step_service.go`'s own helper
of the same name/reasoning) — `AccessService.ResolveScope`'s scope must be
`Unrestricted` (an `M2MClientIDs` client, or `CSMPortalBackendClientID` with a
matching-domain caller), refused with
`ForbiddenError` otherwise. This is the one Postgres-backed read in this
file that genuinely has no narrower scope to fall back to instead: it
returns every active case's clock — case number, title, product, severity —
in one bulk list with no per-project/per-case filtering of its own, unlike
every other endpoint `AccessService` scopes by project membership. `auth.
Middleware` itself lets an unauthenticated request through by design (see
its own doc comment — enforcement is each endpoint's own job), so without
this check this endpoint would have handed out every active case's SLA data
to any caller able to reach the service at all, token or not — a real gap
this closed, not a hypothetical one.

**`sla` can carry more than one row per `(work_item, target)`** (a policy
reset re-applies the SLA — 662 of ~124,600 pairs, checked live), so the
repository picks the most recently started one per pair (`DISTINCT ON`,
falling back to most recently updated for the rare row with no `start_on`)
rather than an arbitrary one. `businessElapsedPercent` and `hasBreached` are
read straight off the row — `hasBreached` is not re-derived from the
percentage even though the two agree in every row checked so far
(`>= 100%` exactly where `hasBreached` is true): ServiceNow's own verdict is
what should be trusted if that ever changes. The eight display fields
(case number/WSO2 case id/title/type/product/team/priority/state) mirror
`GetCaseByID`'s own product/severity joins exactly, and — unlike the old
design's point-in-time registration snapshot — are read live alongside the
SLA data on every call, so they can't go stale between registration and a
breach firing days later. `team` now resolves via `account.cre_team_id`
joined to `"group"` (added alongside `ProjectOnboardingStatus`/
`IsEvaluationAccount` below — was previously always empty on this data
source, since nothing in this schema resolved a case to a team before this).

**`ProjectOnboardingStatus`/`IsEvaluationAccount` exist purely for
`csm-notification-service`'s own SLA breach-alert Chat-audience routing** —
the same team/onboarding/evaluation facts that service's own
`internal/chataudience.Resolve` uses to route its Chat alerts, per explicit
product direction: only SLA breach and (eventually) a
customer-frustration-detector alert route by real per-team/audience
resolution this way — `case.created`/`case.acknowledged`/
`case.severity_changed` all route to a single fixed
`chataudience.IncidentMonitor` audience instead, with no team detection at
all, and the `incident.*` cards route by assignment group (`INCIDENT_CHAT_SPACES`). `ProjectOnboardingStatus`
is `project.onboarding_status`'s raw enum label (e.g. `"IN_PROGRESS"`), `""`
when the work item has no project or the column is unset.
`IsEvaluationAccount` is true when the project's `project_type` matches the
fixed `evaluationSubscriptionProjectTypeName` ("Evaluation Subscription",
matched by name — see that constant's own doc comment for why not a
hardcoded id). Both are resolved via `LEFT JOIN`s added to
`activeSLAStatusFromJoins` (`account`/`"group"` for `team`,
`project`/`project_type` for the other two) — best-effort display/routing
enrichment, not part of the SLA clock itself; a work item with no
project/account simply reports the zero value for each.

**`AssigneeName`/`AssigneeEmail`/`TeamEmail`/`TeamLeadName` exist purely for
`csm-notification-service`'s own SLA breach-alert EMAIL reaction** (the
assignee/team-group emails sent alongside the existing Chat alert — see that
repo's own `CLAUDE.md`, "SLA breach-alerting engine") — not used by anything
in this service itself. `AssigneeEmail`/`AssigneeName` resolve via a
`LEFT JOIN "user" ae ON ae.id = wi.assigned_to_id`; `TeamEmail` is
`team.group_email` — **not** `"group".group_email`, a real, reported
documentation bug: the two are different, independently-synced values for
the same team, and `team.group_email` is the one other proven code
(`TeamGroupEmails`, `migration_case_report_repo.go`) already relies on.

**`TeamLeadName` does NOT come from `"group".manager_id` — a real, reported
bug in an earlier version of this field, now fixed.** That earlier version
noted (wrongly) that "no dedicated team lead column exists on this schema" —
it does: `team_member.role = 'lead'` on the team whose id is
`account.cre_team_id`, the identical join `EscalationRepository.CaseTeamLeads`
already uses to notify team leads from the escalation ladder
(`escalation_repo.go`). `"group".manager_id` is an unrelated field — for most
teams it's simply unset (manual, staging-only edits aside), and even where
it is set, it does not name the team's actual lead. The fix is a
`LEFT JOIN LATERAL` picking one `team_member` row with `role = 'lead'`
(oldest membership first, `tm.created_on`) per `account.cre_team_id`, then
the usual `LEFT JOIN "user" teamlead` on that row's `user_id` — a team can
genuinely have more than one lead (`team_member.role` has no per-team
uniqueness constraint for `'lead'`, unlike the one-per-team
`'americas_team_lead'` role — see migration `0185`'s own doc comment), so
this field, being a single string, only ever shows one. All four fields are
still best-effort, same posture as `ProjectOnboardingStatus`/
`IsEvaluationAccount` above: a work item with no assignee/account/CRE
team/lead simply reports an empty string for the ones that don't resolve.

### `GET /sla-duration-policy` — now computed from `sla_policy`, not a static table

**The static `sla_duration_policy` reference table (migration `0192`) is
dropped** (`migrations/0261_drop_sla_duration_policy.sql`, written but not
yet applied to any database — it WILL run automatically the next time
`make migrate` runs, per this repo's own "Database migrations" convention
above; see that migration's own doc comment, corrected after a code review
caught it wrongly claiming the opposite) — it was a hand-seeded,
severity→duration reduction of WSO2's published [Enterprise Support
Policy](https://wso2.com/licenses/support-policy/6.0), independent of the
real `sla`/`sla_policy` tables and with no case-type/product/project-type/
account awareness at all. **The endpoint itself is still live** —
`integrations/csm-notification-service`'s `internal/paging` rung-escalation
email fetches it once at startup to display a case's own "response SLA
remaining time," a real, live consumer this was mistakenly assumed to be
dead for briefly before being restored. The wire shape (`domain.
SLADurationPolicyItem`/`SLADurationPolicyResponse`, severity as the same
uppercase English word a `case.*` event's `Priority` carries) is unchanged.

`service.SLADurationPolicyService`/`slaDurationPolicyService.
ListSLADurationPolicy` (`internal-caller-only`, same `RequireInternalCaller`
gate as `GET /sla-status`) now computes its response live, via
`repository.SLAEngineRepository.ListCandidatePolicies` — the same method
`slaPolicyResolver.resolve` uses — rather than reading the dropped table.
For each of the 5 severities × 3 clock targets, `resolveDurationPolicy`
evaluates every active `source='SERVICENOW'` case policy's `start_condition`
(`internal/slacondition`, same `isCasePolicy` classification
`sla_policy_resolver.go` uses), **routed through `slaPolicyConditionText`
first** — the same translation the engine's own resolver applies; this path
used to call `slacondition.Parse` directly on the still-raw, vendor-encoded
text, which never matched on real data at all (a confirmed, reported bug:
this endpoint returned nothing) — against a **synthetic** `CaseFacts`
describing a plain, brand-new case at that severity: `case_type=case`,
`state=OPEN`, `project_type=Subscription` (WSO2's own most common type —
picked so a project-type-gated policy like `"P1 - Workaround (Open
Source)"` can still resolve), `created_on=now` (every real `opened_at`/
`sys_created_on` condition in the table is a `>=` check, so the synthetic
case must be newer than the threshold, not older), and no
account/product/workaround/fix-ETA. This synthetic fact set, combined with
the translator's own Incident/Query severity swap and Hosting-discard
behavior (above), is what excludes every Hosting-family and
product/project-type-mismatched policy, with no separate exclusion list
needed.

**Tie-break when more than one policy matches** (real in the live data —
e.g. a severity-specific resolution policy and a Query-style resolution
policy with no priority condition at all, matching every non-Incident
severity, can both match S4/RESOLUTION): the policy whose **translated**
`start_condition` names the severity explicitly (`"priority=S<n>"`) wins
over one that applies generically — more specific beats more general; the
specificity needle itself is matched against the translated text too (the
raw text never contains this spelling at all — it stores a numeric code).
Still ambiguous after that (none currently are in the real table): lowest
`sla_policy.id` wins deterministically, logged — the same fallback
`slaPolicyResolver.resolve` itself uses. A severity/clock-type pair with no
matching policy at all is simply omitted from the response (no fallback
value), same "no fallback duration" posture the old static table's absent
entry had.

**`events.CommentAddedPayload.IsSupportEngineerResponse`** is the other
half of enabling that: true when a comment is a public comment
(`req.Type == domain.CommentTypeComment`) authored by a user holding
`CSEngineerRole` — computed once per comment and shared by both the
CSM-native SLA engine's own response-clock completion and this new payload
flag, via `case_service.go`'s `isSupportEngineerAuthor` (Postgres,
`UserRepository.GetUserRoles`) and `sn_case_service.go`'s
`isSupportEngineerAuthorSN` (ServiceNow, `SNUserService.SearchUsers`) —
see `CS_ENGINEER_ROLE`'s own `.env.example` doc comment. This lets
`csm-notification-service` complete a case's own response clock the moment
a qualifying reply lands, with no role/identity resolution of its own —
the one signal entity-service is uniquely positioned to compute, since it
owns the role data. `case.created`/`case.status_changed` already carry
everything else that service's own tracking needs (`Priority`/`CreatedAt`,
`NewStatus`), so neither payload needed any change for this.

**The CSM portal's "Recalculate SLA" admin action**
(`SLAStatusService.RequestRecalculation`, `POST /sla-engine/recalculate`) —
for recovering `csm-notification-service`'s own Redis-held SLA tracking
(the 50/75/100% tier wake index that service's own `internal/slaengine`
keeps, nowhere else — see that repo's own CLAUDE.md, "SLA breach-alerting
engine") when it no longer agrees with this service's durable record (e.g.
after a bulk resync of the underlying case data changes which `sla` rows
exist). Scoped to `GET /sla-status`'s own case-like work item types —
incidents have no breach-alerting tracking of any kind in
`csm-notification-service` today (not a gap this action introduces; see
that repo's own CLAUDE.md), so they're deliberately out of scope here too.
Admin-gated the same way `portalBannerService` is, not the way
`skillService`/`rotaAccessService`'s own admin checks are: `RequireInternalCaller`
(reached through the portal BFF, not a bare end-user token) plus trusting
the caller's client id (`CSM_PORTAL_BACKEND_CLIENT_ID`), not a second,
independently-configured `AUTH_ADMIN_ROLES` role list —
`requireCSMPortalBackendCaller` (`sla_status_service.go`), mirroring
`portalBannerService.requireCSMPortalBackendCaller` exactly. This replaced
an `AUTH_ADMIN_ROLES` check that caused a real, reported bug: a genuine
admin, already past csm-portal-backend's own PermAdmin gate on this route,
got a 403 from entity-service whenever its own, separately-configured
`AUTH_ADMIN_ROLES` list didn't happen to include that admin's exact role
name. `SearchActiveSLAStatuses`'s own `admin=true` request is gated the
same way, on the same `SLAStatusService`:
it publishes `events.TypeSLARecalculationRequested` (a fixed `"sla-engine"`
partition key — there is no single case this request is "about") and
returns, carrying no instruction of its own beyond "rebuild everything" —
the actual wipe-and-rebuild logic lives entirely on the consuming side,
since that is where the Redis state and the entity-service client it
rebuilds from already live. A nil `EventPublisherService` (Event Hub
publishing not configured) is a `ServiceUnavailableError`, not a silent
no-op — unlike every other `publishXxx`-style call site in this service,
the entire point of this action is telling the caller whether the request
actually went out.

**`GET /sla-status` itself grew an `admin` query param rather than gaining
a second `/manage` route for this**, since `RequireInternalCaller` already
let any CSM portal caller through with no role check at all (the portal
backend's own OAuth2 client id unlocks `Unrestricted` scope for any
`@wso2.com` caller — see `AccessService.ResolveScope`'s own
`CSMPortalBackendClientID` branch) — a second route gated identically
would not have actually restricted anything a query param on the
original couldn't. `admin=true` additionally requires
`requireCSMPortalBackendCaller` (the caller's client id, not
`AUTH_ADMIN_ROLES` — see "The CSM portal's 'Recalculate SLA' admin action"
above for why); omitting it (every pre-existing caller,
`csm-notification-service`'s own startup reconciliation included) is
byte-identical to before this parameter existed — it only ever narrows
who may ask for the admin view, never widens the plain one. The portal's
admin page sends it to show which clocks are currently running,
typically right after `POST /sla-engine/recalculate`.

**Why this is a published Kafka event rather than a direct call into
`csm-notification-service`**: that service deliberately has no inbound
HTTP surface beyond `GET /health` any more (see that repo's own CLAUDE.md,
"Event-driven notifications" — its last inbound endpoints were removed on
purpose, once the backends started producing to Event Hub directly) —
adding one back just for this one admin action would mean inventing new
inbound auth for a service that has never needed any. Publishing instead
reuses the exact same event-bus path every other cross-service signal in
this file already takes.

## Portal banners: admin-gated on the caller's client id, not `AUTH_ADMIN_ROLES`

`PortalBannerService` (`internal/service/portal_banner_service.go`) is the one
admin-gated feature in this service that does **not** check
`holdsAnyRole(id.Roles, cfg.AuthAdminRoles)` the way its siblings (rota
access, SLA status's `admin=true`, skills, schedule admin) do. Its own
`requireCSMPortalBackendCaller` instead checks `id.ClientID ==
cfg.CSMPortalBackendClientID` directly — the same config value
`AccessService.ResolveScope` already uses to grant `Unrestricted` scope for a
`@<CSM_PORTAL_USER_DOMAIN>` caller, read here a second time for a narrower
purpose. **Deliberate, reported-live decision**: `AUTH_ADMIN_ROLES` has to be
configured identically in two separately-deployed services (csm-portal-backend
and this one) for the two to agree on who is an admin, and nothing in code
enforces that — a real admin was rejected here (403 "only a CSM admin can
change banners") because this service's own copy of `AUTH_ADMIN_ROLES` was
unset while csm-portal-backend's was correctly configured, even though
csm-portal-backend's own `PermAdmin` gate on this exact route (and the
webapp's identical frontend gate) had already recognized the caller as an
admin. Since every real "is this person an admin" decision for banners
already happens exactly once, in csm-portal-backend's `PermAdmin` check
before it ever proxies the request here, re-deriving the same answer from a
second, independently-configured role list added nothing but a second place
for the two services to silently disagree. Trusting the caller's client id
instead means there is only one admin check left for banners, and it lives
in the one service that actually resolves it from the live, normalized
`GET /users/me` role list the frontend also trusts — not a stale or
differently-shaped copy. This is narrower than csm-portal-backend's own
`AUTH_ADMIN_ROLES`-based `PermAdmin` gate being wrong in general: it only
removes the second, redundant check here, for this one feature, by explicit
decision — the other `AUTH_ADMIN_ROLES`-gated features above were not
touched, since each of them is reachable by more than just csm-portal-backend
(or is reasoned about independently) and a blanket switch away from
`AUTH_ADMIN_ROLES` was never the ask.

## Real, condition-driven SLA clock engine

`internal/service/sla_engine_service.go`/`sla_policy_resolver.go` were
rewritten to evaluate the real, decoded `sla_policy` conditions directly
(migrations `0250`-`0258`) instead of the deterministic, severity-keyed
`source='CSM'` policies described in "CSM-native SLA clock engine" below
(migration `0203`, now deleted — migration `0259` removed all 16 of those
rows). That whole subsection is **historical**: kept because the low-level
repository mechanics it documents (`CompleteClock`'s real elapsed-time math,
`SetPaused`'s accumulated pause duration, the `is_active`/`BREACHED`-is-not-
terminal fixes, the dual-write FK-ordering fix) are still true of the new
engine, which builds directly on that same `sla_engine_repo.go` — only the
*resolution* mechanism (how a policy is chosen) and `ApplyCaseStateEffects`
(how state changes are applied) actually changed. Read this section first;
treat every mention of "severity-keyed", "deterministically named `(CSM)`
row" or a hardcoded pause/resume/complete switch in the section below as
superseded.

**Why**: the name-keyed lookup this replaces was confirmed to silently
resolve nothing for most of the real table's 42 policies written by the
external sync job, which are gated on far more than severity (case type,
product, project type, account presence, creation date, whether a CS
engineer has already replied) and in several cases (`ServiceRequest SLA`,
the Query/SecReport Analysis family) on no severity at all.

- **`internal/slacondition`** parses one condition column
  (`start_condition`/`stop_condition`/`pause_condition`/`resume_condition`/
  `cancel_condition`) into an AST — `^NQ` splits OR'd `AndGroup`s, `^` ANDs
  terms within a group, `^OR` ORs a run of clauses into one term — and
  evaluates it against a `slacondition.Facts` implementation
  (`service.caseConditionFacts`, wrapping `repository.CaseFacts`). Unknown
  fields (the incident/escalation-only `business_service`/`category`/
  `active_escalation.*`/`escalation_severity`/`source_table`) and the
  space-containing `NOT IN` operator are parsed defensively — never panic,
  an unknown clause just always evaluates false.
- **The one incident policy, "Cloud Incident - High Priority", is stored
  decoded too (migration `0293`)**: `priorityINCRITICAL,HIGH^category=SERVICE_INTERRUPTION`
  starts its 4 h, 24 x 7 resolution clock for an incident of **any** service;
  On Hold, Resolved and Closed stop it as met; Canceled, a category change
  or a priority drop below High cancel it. The raw row's two
  `business_service` clauses (a gate on two named services) were dropped on
  purpose, so `isIncidentPolicy` now also recognises a row by a
  `category=`/`category!=` clause, not only by `business_service`.
  `translateIncidentSLACondition` still runs over the row at read time and
  leaves decoded text unchanged, so an environment that has not applied
  `0293` yet keeps evaluating the raw, service-gated row as before.
- **`repository.SLAEngineRepository.GetCaseFacts`** reads a case's current
  `state`/`priority`/`case_type`/`project_type`/`product`/
  `cs_engineer_response_comment`/workaround-provided/fix-ETA-shared/
  has-account/created-on fresh from Postgres (`work_item`/`"case"`/
  `project`/`project_type`/`deployed_product`/`product`, reusing
  `case_repo.go`'s own `caseLikeRowTypeColumn`/`caseLikeStateColumn`/
  `caseLikeJoins`). `cs_engineer_response_comment` has no dedicated column
  anywhere in this schema — it's a live `EXISTS` over `comment` joined to
  `"user"` (by email) and from there to `user_role`/`role`, true when a
  public (`type = 'COMMENT'`, never `WORK_NOTE`) comment was authored by a
  user holding the `CS_ENGINEER_ROLE` role (`slaEngineRepo.csEngineerRole`)
  — the same role `caseService.isSupportEngineerAuthor` checks before ever
  completing the RESPONSE clock, so the two agree: a case never reads as
  "already responded" from a commenter who could never actually complete
  that clock. `CS_ENGINEER_ROLE` unset makes this always false. Previous
  revisions derived this from the RESPONSE clock reaching `ACHIEVED`, then
  from any `user_type = 'INTERNAL'` commenter — both were confirmed wrong
  (a cancelled-but-never-achieved clock undercounted; any internal
  commenter overcounted against the narrower completion check) and are no
  longer how this works. `RegisterCaseClocks`/`ReviseCaseClocks` override
  `CaseFacts.Severity` from their own `severity *domain.CaseSeverity`
  parameter (a caller's in-flight value may be more current than a fresh
  read, e.g. on the ServiceNow dual-write path); `ApplyCaseStateEffects`
  overrides `CaseFacts.State` from its own `state` parameter the same way.
  **`case_type` can only ever be
  `case`/`engagement`/`service_request`/`security_report_analysis`/
  `announcement` on this data source** — `hosting`/`hosting_query`/
  `hosting_task` are real values in the sync job's own decoded vocabulary
  but `work_item_type_enum` has no matching label at all, so no Postgres
  `work_item` row can ever carry one; a policy conditioned on one of those
  three simply never matches. By explicit product decision these three are
  discarded outright, not a gap to close — Hosting-specific policies are no
  longer maintained upstream. Incident vs. Query is a related but distinct
  gap that IS closed, not structural: both decode to the identical
  `work_item.type`, but the translator (`sn_sla_condition_translate.go`)
  recovers the distinction from severity instead (Incident = S0-S3, Query =
  S4, confirmed against the real policy data) — see that file's own doc
  comment on `translateIncidentQueryCaseType`.
- **`slaPolicyResolver.resolve(ctx, target, facts)`** (target =
  `RESPONSE`/`WORKAROUND`/`RESOLUTION`) replaces the old severity-keyed
  `resolve`: it lists every active candidate for that target written by the
  external sync job (`ListCandidatePolicies`), classifies each as a genuine
  case policy via `isCasePolicy` (an explicit `case_type` token, or any
  other field that exists ONLY in this engine's own `CaseFacts` vocabulary —
  `account`, `product`, `project_type`, `cs_engineer_response_comment`,
  `u_workaround_provided`, `fix_eta_shared`, `opened_at`, `sys_created_on`
  — as long as none of the incident/escalation-only skip markers are
  present). **Deliberately excludes `priority`/`state`** — an earlier
  version included them, but a code review caught that both are generic
  field names real non-case rows also use with no skip marker present (an
  onboarding-task `stage=1^state=4` row, a bare-priority `"IR"` incident
  row — both in migration `0250`'s own data): either used to be
  misclassified as a case policy purely for containing the literal
  substring `"priority"`/`"state"`, risking a spurious match via
  `slacondition`'s not-equal-on-absent-field semantics. `isCasePolicy` is a
  strict inclusion check now — a policy must name a field this engine
  knows is case-exclusive, never "priority"/"state" alone — evaluates each
  survivor's `start_condition` against `facts`, and returns **every**
  match, not just one: `RegisterClock`/`ReviseClocks` register one clock
  per matching policy (see `ActiveClockPolicies`' own doc comment), since
  the real data has cases where two distinct policies legitimately both
  apply to the same target at once (a Hosting case's open-source-track and
  managed-services-track resolution clocks both ran historically). An
  earlier revision picked only the lowest-id match and silently dropped the
  rest — found, during review, to also silently double-register two
  functionally-identical RESPONSE policies for a security-report case
  (`"SecReport Analysis response (1 hour)"` and `"P1 - Response (Open
  Source)"`'s own SRA branch, confirmed against real staging data: same
  target, same duration, same trigger) once every-match registration
  shipped — **resolved**: the dedicated SRA policy was kept and the SRA
  branch stripped out of `"P1 - Response (Open Source)"` entirely (data
  migration, not code — applied directly to staging, same convention as
  every other `sla_policy` row fix; see "Database migrations" below). Zero
  matches is logged and treated as "no clock registered", exactly like the
  old design's absent map entry.
- **Clock registration at CREATE time is scoped to `slaClockEligibleCreateTypes`
  (`sla_engine_service.go`)**, not every case-like `req.Type` — checked at all
  three creation call sites (`case_service.go`'s `CreateCase` and
  `createCaseSNFirst`, `sn_case_service.go`'s `CreateCase`) before calling
  `RegisterCaseClocks`/`registerCaseSLAClocksEvent`. This used to be
  hardcoded to `"case"` alone, on the (now outdated) assumption that no other
  type had sla_policy coverage this resolver could cleanly match.
  `security_report_analysis` and `service_request` have since been confirmed
  clean (one RESPONSE, one RESOLUTION policy each — see the duplicate-policy
  fix just above and "Database migrations" below) and were added to the set.
  A real, confirmed-live gap this closed: every `service_request` case ever
  created — Customer Portal included — had registered **zero** SLA clocks
  from creation onward, despite `"ServiceRequest SLA"` being an active,
  correctly-matching RESPONSE policy the whole time; the gate, not the
  policy, was the problem. `engagement`/`announcement` remain excluded — no
  clean, confirmed sla_policy coverage exists for either yet, and
  registering clocks against the wrong or duplicate policy is worse than
  registering none. `ReviseCaseClocks`/`ApplyCaseStateEffects` (severity and
  state changes, below) are **not** gated this way — they already run for
  every case-like type, so a case of an eligible type that somehow missed
  clock registration at creation still picks it up on its first severity or
  state change.
- **`RegisterCaseClocks`/`ReviseCaseClocks`** iterate all three targets
  (`slaTargetOrder`) and resolve each independently — a clock target is
  registered only when some real policy's `start_condition` actually
  matches the case right now, not because a fixed severity→clock-types map
  said it should. This is a genuine behavior change for a LOW/S4 "case"
  (not one of the four specific WSO2-product-gated "[Cloud] P4" rows): the
  real table has no plain RESPONSE policy for `case_type=case^priority=S4`
  today, so such a case can register **no** clocks at all, where the old
  design always registered at least a RESPONSE clock from its own
  CSM-seeded fallback. This reflects the real, current policy table, not a
  regression to patch over here.
- **`ApplyCaseStateEffects`** no longer hardcodes a per-state
  pause/resume/complete switch. For each of the case's three targets with a
  currently open clock, it reads that clock's own bound policy
  (`ActiveClockPolicy` — the policy it was actually registered against,
  never a fresh re-resolution, so a clock never silently switches policies
  mid-flight) and evaluates, in order: `stop_condition` (→ `CompleteClock`),
  `cancel_condition` (→ the new `CancelClock`), `pause_condition` (→
  `SetPaused(true)`), `resume_condition` (→ `SetPaused(false)`); neither
  matching leaves the clock untouched. Closing a case completes every
  still-open clock whose own `stop_condition`/`cancel_condition` evaluation
  didn't already settle it — most real policies' `stop_condition` already
  includes `stateINCLOSED`/`state=CLOSED` so this safety net is usually a
  no-op in practice, but it is an explicit, unconditional CLOSED-transition
  completion (added back after a code review flagged its absence as a real
  risk: a clock must never be left running forever just because its
  specific policy's `stop_condition` text didn't happen to include a
  CLOSED-matching clause), not an inference from the condition data alone.
  `CompleteClock`/`CancelClock` are themselves idempotent against an
  already-settled clock, so this costs nothing extra when the
  condition-based path already handled it. RESPONSE is still never paused,
  same as before — not a special case here either, simply because no real
  RESPONSE policy has a `pause_condition` at all.
- **`internal/businessdays.Elapsed(start, end)`** is the new, from-scratch
  business-day calendar: Monday-Friday counts in full (not an 8-5 window),
  Saturday/Sunday never counts, day boundaries decided in `America/
  New_York` (blank-imports `time/tzdata` so this works with no system
  tzdata installed). Used wherever a clock's bound policy has
  `schedule = 'WSO2 Business days'` — `sla_engine_repo.go`'s
  `CompleteClock`/`SetPaused`/`RecomputeActive` each split into a `*Flat`
  path (unchanged flat-SQL wall-clock math, scoped away from business-day
  rows) and a `*BusinessDays` path (reads raw `start_on`/`paused_on`/
  `pause_duration`/`business_pause_duration` under a row lock, computes in
  Go, writes the result back) — deliberately in Go, not hand-rolled as a
  second SQL formula, per explicit instruction. Each pause/resume cycle's
  real business-day seconds are accumulated into `business_pause_duration`
  (an existing, previously-unused `sla` column) at the moment it closes, so
  multiple pause cycles are each measured against their own real calendar
  span rather than approximated from a single cumulative total. **Remaining
  display-only gap**: `sla_live` (migration `0204`/`0245`) itself still
  computes its own `live_*` columns with flat wall-clock SQL for any
  `IN_PROGRESS`/`BREACHED` row, business-day schedule or not — it has no
  calendar of its own and fixing it there would mean either hand-rolling
  this same calendar in SQL, or moving `GET /sla-status`/
  `POST /task-slas/search`'s read path into Go. A business-day clock's raw
  `sla_live.live_elapsed_percentage` can therefore drift briefly between
  whatever last wrote the base `sla` row (registration, pause, resume,
  completion) and the next one of those events — self-correcting at the
  next write, never persisted wrong. **What IS fixed (a code review caught
  this as a real, user-visible bug, not just a display nuance)**: both
  readers of that raw figure now correct it in Go before it ever reaches a
  caller, for a still-live (`IN_PROGRESS`/`BREACHED`) row bound to a
  `'WSO2 Business days'` policy — `SLAStatusRepository.GetClockState`
  (single-clock detail) did this from the start; `SearchActiveSLAStatuses`
  (bulk `GET /sla-status`, the CSM Portal table view) did not, so the exact
  same clock showed two different percentages in the two views. Both now
  call the same shared `businessDayElapsedSnapshot` helper
  (`sla_engine_repo.go`) for a live business-day row and leave every other
  row (24x7, or `PAUSED`/terminal regardless of schedule) reading
  `sla_live`'s own value unchanged, since those are already correct.
- **`sla_live` computes live figures from `sla_policy.duration` (joined on
  `sla_policy_id`), not from `sla.duration` (migration `0272`) — a real
  production incident, not a preemptive change.** `sla.duration` used to be
  the only input: a one-time snapshot of `sla_policy.duration`, copied in by
  `registerClockExec` at clock registration and never re-read after. That
  was only as safe as `sla_policy.duration` being trustworthy at the exact
  instant a clock registered — and it wasn't: the external sync job that
  populates `sla_policy` intermittently wrote a transient, wrong duration
  into it (the previous system has no real value configured for this field
  on several policies at all, and parsing its placeholder encoding can yield
  a small non-zero number instead of NULL), and any clock that happened to
  register during that window permanently baked the wrong number into its
  own `sla.duration`, with no way to self-correct once `sla_policy.duration`
  was right again moments later — confirmed against real production rows
  across more than a day of ordinary case/incident creation, not a single
  bulk event. Migration `0267`'s own fix (excluding a zero/NULL duration
  from `ListCandidatePolicies`' own candidate matching) only ever prevented
  a clock from registering AT ALL against a zero-duration policy; it did
  nothing for a transient NON-zero-but-wrong value, which is exactly what
  kept recurring. `sla.duration` itself is unchanged by this fix — still
  written at registration, still a useful historical record of what a clock's
  target was understood to be — it's simply no longer trusted for any LIVE
  calculation (`sla_engine_repo.go`'s own `cancelClock`/`completeClock`/
  `setPaused`/`ReviseClocks`, flat and business-day branches alike, read
  `sp.duration` the same way, everywhere `sla_policy` is already joined).
  Fixing only `sla_live` and leaving the rest reading the stale column would
  have left every one of those write paths free to keep baking in a
  wrong value read moments before a sync correction. A live join can never
  itself go stale the way a snapshot can: a future recurrence of the same
  upstream sync bug can only be wrong for as long as `sla_policy.duration`
  itself is wrong, and self-corrects the moment that's fixed — no backfill
  of already-registered clocks is ever needed again for this specific
  failure mode. (Already-broken clocks from before this fix still needed a
  one-time manual backfill of their stored `sla.duration` — not a migration,
  since it's data, not schema.)
- **`sla.source` is gone (migration `0268`) — this engine's clocks used to be
  tagged `source='CSM'`, kept apart from a separate, continuously-running
  external sync job's own `'SERVICENOW'`-tagged rows in the same table.**
  That column (migration `0134`'s enum) existed purely to stop the two from
  colliding on the same `(work_item_id, target)` pair, each silently
  overwriting state the other owned — see `repository.SLAEngineRepository`'s
  own doc comment, still accurate on the mechanism even though the column
  itself is gone. At the cutover migration `0268` ships with, that sync job
  stops writing SLA rows into this table at all, so there is only ever one
  writer left (`sla_engine_repo.go`, under every `DATA_SOURCE` mode) and
  nothing left to tag a row by. Every row already in the table at cutover —
  regardless of what it was previously tagged — is simply adopted in place:
  its own `start_on`/`duration`/`pause_duration` already reflect genuine
  elapsed and paused time, so this engine's stop/pause/resume/cancel
  evaluation picks it up and continues it correctly with no separate
  backfill step. `RegisterClock`'s own per-`(work_item, sla_policy)`
  uniqueness guard (`NOT EXISTS` against `sla`, no source filter any more)
  means a case that already has a row for a given policy simply keeps using
  that same row going forward — a fresh insert for the same pair is
  correctly refused, not duplicated. `GetClockState`/`SearchActiveSLAStatuses`
  no longer take a `source` parameter at all (see "SLA status" above).
- **Raw, vendor-encoded condition text is translated at evaluation time, not
  pre-decoded by a migration.** `sla_policy` is written by the external sync
  job on a recurring schedule, mapping its own `start`/`stop`/`pause`/
  `resume`/`cancel_condition` text verbatim on every delta sync and full
  backfill — a one-time data migration that rewrites the stored text into
  readable form would be silently reverted the next time that job runs.
  `service.translateSLACondition` (`sn_sla_condition_translate.go`, the one
  adapter file in this package that names the previous system) instead
  converts a policy's raw condition text — sys_ids, `u_`-prefixed field
  names, numeric state/priority codes, the trailing `EQ` terminator — into
  `internal/slacondition`'s own neutral predicate vocabulary on every read,
  gated on `SLAPolicyRef.Source == "SERVICENOW"` (any other source is
  assumed already-neutral and parsed as-is, so a future admin-authored
  policy per the SLA admin-configuration work is never translated). The
  case_type/product/project_type sys_id maps are hand-maintained Go tables,
  same convention as `sn_case_service.go`'s own `snCaseTypeSysidMap` — a
  value added upstream with no entry here fails closed (never matches), not
  silently. `slacondition.Condition.UnknownClauses()` is logged as a WARN
  whenever a translated condition still contains an unrecognized clause, so
  a translation gap is visible rather than a silent, permanent "never
  matches."
- **A target can resolve to more than one applicable policy at once, and
  every one gets its own, independent clock** —
  `slaPolicyResolver.resolve` returns every match, not just one;
  `RegisterClock`'s own uniqueness guard is scoped to `(work_item, target,
  sla_policy_id)`, not just `(work_item, target)`, so two distinct policies
  of the same target never block each other's registration.
  `ActiveClockPolicies` (plural) returns every currently open clock's bound
  policy for a target, and `ApplyCaseStateEffects` evaluates each one
  independently against its own condition columns via
  `CompleteClockByPolicy`/`CancelClockByPolicy`/`SetPausedByPolicy` — a
  per-policy-scoped sibling of `CompleteClock`/`CancelClock`/`SetPaused`,
  which stay as bulk, policy-agnostic operations for the callers that
  genuinely mean "every open clock of this type" (a qualifying comment, a
  workaround provided, a fix ETA shared). `CompleteClock`/`SetPaused`'s bulk
  form runs both the flat and business-day branches and combines their
  results (not "first branch to report a hit wins") for exactly this
  reason: two simultaneously-open policies of the same target can be on
  different schedules.
  `ApplyCaseStateEffects`'s own re-registration pass (below) skips a policy
  whose `cancel_condition` or `stop_condition` already holds against the
  case's current facts — registering a clock only to have the very next
  pass cancel or complete it at ~0% elapsed produced junk terminal rows
  with no real tracking value.
- **Known, accepted limitation: a read of one target returns only one row,
  even when two policies are simultaneously open on it.**
  `GetClockState`/`SearchActiveSLAStatuses`/the Redis clock
  `csm-notification-service` keeps are all keyed by `(work_item, target)`,
  not by clock id or policy — `GetClockState` deliberately has no stage
  filter at all (it must surface a terminal row to let a caller distinguish
  "cleanly resolved" from "never registered", a CodeRabbit-caught bug from
  an earlier round — do not add one), so the two reads pick different rows
  by different rules (`SearchActiveSLAStatuses` already excludes terminal
  rows via `is_active`; `GetClockState` does not). The real fix is keying
  the read and the Redis clock by policy, not target; deliberately out of
  scope while this is rare in practice.
- **`retroactive`/`when_to_cancel`/`when_to_resume` are read from
  `sla_policy` and change registration/cancellation/resume behavior**,
  not just display (`task_sla_repo.go` already read them for display only).
  `SLAPolicyRef.Retroactive`: a newly registered clock starts backdated to
  the case's own creation instant instead of `NOW()` — real policies set
  this on every P1-P3 response definition. `WhenToCancel`:
  `"START_CONDITIONS_ARE_NOT_MET"` (used by every policy whose own
  `cancel_condition` is empty) cancels once the policy's own
  `start_condition` stops matching, instead of never cancelling at all;
  `"NEVER"` never cancels via this mechanism; the default,
  `"CANCEL_CONDITIONS_ARE_MET"`, is the original condition-only behavior.
  `WhenToResume`: `"PAUSE_CONDITIONS_ARE_NOT_MET"` resumes a paused clock
  once its own `pause_condition` stops matching, for policies that carry no
  separate `resume_condition` at all; the default,
  `"RESUME_CONDITIONS_ARE_MET"`, is the original behavior. `ApplyCaseStateEffects`
  also re-resolves and attempts registration of every policy newly
  applicable to the case's current facts on every call, not just at case
  creation and severity change — `RegisterClock`'s own per-policy
  uniqueness guard makes this a no-op for a policy already registered, so a
  `start_condition` that only becomes true later in a case's lifecycle is
  now picked up on the next state-changing update.
  **Known, accepted simplification: `Retroactive` always backdates to case
  CREATION, regardless of which call site registers the clock** — correct
  for a policy registered at creation (every real P1/managed-services
  retroactive definition), an approximation for one that only becomes
  applicable LATER (e.g. a severity change into P2/P3 via this same
  re-registration pass), which upstream anchors to the triggering update
  instead — `sla_policy` has no column distinguishing the two anchors. See
  `registerCaseSLAClockStartOn`'s own doc comment.
- **"Already responded" is derived live from whether an INTERNAL-type user
  authored a public comment on the case, not from the response clock's own
  stage.** The response clock can be `CANCELLED` by a severity revision
  without ever reaching `ACHIEVED`, or never exist at all (an S0/S4 case has
  no response policy) — deriving "already responded" from the clock's own
  history meant a case genuinely already answered could still read as
  unanswered, letting a later severity change start a brand-new response
  clock on a case an engineer had already replied to. `GetCaseFacts`'s
  `CSEngineerResponseComment` is an `EXISTS` over `comment` joined to
  `"user"` by email (`cm.type = 'COMMENT'`, never `WORK_NOTE`, AND
  `u.user_type = 'INTERNAL'` — the real, role-membership-derived column this
  schema already keeps for this distinction), computed fresh on every read:
  no stored column, no backfill needed, and it already reflects every reply
  ever made, including ones posted before this engine existed.
- **Business-day `stage`/`has_breached` are corrected consistently with the
  already-corrected elapsed percentage, in every read path** —
  `businessDayCorrectedLiveState` (`sla_engine_repo.go`) is the one shared
  helper `GetClockState`, `SearchActiveSLAStatuses`, and
  `TaskSlaRepository`'s both read paths (`SearchTaskSlas`/`GetTaskSla`, the
  `POST /task-slas/search` case-detail SLA tab — previously missed
  entirely) all call for a live (`IN_PROGRESS`/`BREACHED`), 'WSO2 Business
  days'-scheduled row. Before this, only the elapsed *percentage* was
  corrected in some of these paths; `stage`/`has_breached` still came from
  `sla_live`'s own flat-wall-clock computation, so a clock could report
  `BREACHED` with a corrected percentage well under 100 in the same
  response.
- **`TaskSlaRepository`'s own business-day correction still fed itself from `sla.duration` after migration `0272` — a real, reported case, not a theoretical gap.** `migration 0272`'s own fix (above) made `sla_live`'s flat-time columns and `GetClockState`/`SearchActiveSLAStatuses` read `sla_policy.duration` exclusively, but `task_sla_repo.go`'s two queries (`SearchTaskSlas`'s `taskSlaViewColumns`, backing `POST /slas/search` — the case-detail SLA tab — and `GetTaskSla`) still computed the duration fed into `businessDayCorrectedLiveState` as `COALESCE(sla.duration, sla_policy.duration)`, preferring the clock's own frozen snapshot. A real case showed exactly the failure this invites: its `sla.duration` was permanently stuck at a value over an order of magnitude smaller than its policy's real duration, so the business-day correction confidently reported 1000%+ elapsed and `BREACHED` for a clock that was, by its own policy's real duration, only a fraction elapsed and still in progress — the portal's SLA tab and the raw `sla`/`sla_policy` tables visibly disagreed. Fixed the same way migration `0272` already decided for every other read path: `pol.duration` only, `sla.duration` never consulted. `GetTaskSla` already separately selected a pure `pol.duration` value (`policyDurationSecs`, for the definition's own displayed duration) — the fix removes the redundant, wrong-preferring second column entirely and reuses that one value for both purposes.
- **`RecomputeActive` was removed, not wired to a periodic worker** — see
  "CSM-native SLA clock engine" below for why a background recompute worker
  was already removed once before. `sla_live` (migration `0204`/`0245`)
  already computes `stage`/`has_breached`/the elapsed figures live, at read
  time, purely from the stored row's own instants — a periodic Go-side
  recompute of the same formula had no observable effect reads didn't
  already get from the view, and its own flat-wall-clock math ignored
  `pause_duration` entirely (a real bug: a paused clock would be marked
  breached early). Correctness for every LIVE read now goes through
  `sla_live` plus `businessDayCorrectedLiveState` above — there is no
  separate persisted "recomputed" state to keep in sync for a row that's
  still running. `has_breached` on a row that STOPS running (completion,
  cancellation) is a different concern and IS still written explicitly, at
  the moment it happens: `completeClockFlat`/`completeClockBusinessDays` set
  it from the same pause-aware elapsed-vs-duration comparison they already
  use for the percentage, and `ReviseClocks`' cancellation does the same
  (split flat/business-day the same way completion is, since a bulk SQL
  statement can't express a business-day calendar) — without this, a clock
  that ran out the wall clock without a periodic sweep ever marking it
  `BREACHED` first would complete or cancel with `has_breached` silently
  left at its stale prior value.
- **Incident vs. Query is resolved by severity, not by case_type — the two
  underlying case_type sys_ids both map to the identical `work_item.type`
  ('CASE'), and Postgres carries nothing else that could ever tell them
  apart.** Confirmed directly: Incident is case severity S0-S3, Query is S4
  (`case_severity_enum` has exactly five values — "not S4" and "S4" are
  complete, non-overlapping characterizations of the two).
  `translateIncidentQueryCaseType` (`sn_sla_condition_translate.go`) swaps a
  `case_type=<Incident/Query sys_id>` clause's FIELD to `priority`
  (`!=S4`/`=S4` respectively) rather than translating its value the way
  every other `case_type` sys_id does — case_type alone has no value that
  could carry this distinction. Not applied inside an `IN`/`NOT IN` list
  (confirmed absent from every real, active case-policy row).
- **Hosting/Hosting Query/Hosting Task are discarded by explicit product
  decision — won't be maintained.** Their sys_ids are deliberately NOT in
  `slaCaseTypeSysIDs`, so a clause naming one falls through to the generic
  "no translation known" path and stays raw, untranslated text: a real,
  decoded `CaseType` value can never equal a raw sys_id, so every policy
  gated on one of these three types is permanently inert (a positive clause
  always false, a negated one vacuously true) — achieved with no
  special-case code, not a bug to fix. The Admin Task sys_id
  (`slaAdminTaskCaseTypeSysID`) is the same: never covered by
  `snCaseTypeSysidMap` from the start, and confirmed with the team that
  Admin Task cases are no longer created at all, so it stays unmapped too.
- **A second, known, accepted limitation: the business-day schedule is
  matched on `sla_policy.schedule`'s literal display name** (`"WSO2 Business
  days"`), not a schedule id or a separate calendar table — confirmed, no
  such column exists in the live schema. A schedule renamed upstream, or a
  second business-day calendar ever introduced, silently falls back to flat
  24x7 time (the resolver logs a WARN for an unrecognized schedule name).
  Revisit once the SLA admin-configuration work gives calendars a real,
  stable identifier to key on instead.
- **Clock registration/revision runs BEFORE the matching `case.*` event
  publish, in every call site that does both — this order is load-bearing.**
  `csm-notification-service`'s own `RegisterClocks`/`ApplyStateEffects`
  handlers react to `case.created`/`case.status_changed`/
  `case.severity_changed` by reading the clock straight back from
  entity-service (`GetClockState`), with only a short, bounded retry for
  "not found yet" — publishing first can let that read race ahead of this
  service's own write, and the retry doesn't cover "found, but reflecting
  the pre-transition state" at all. `sn_case_service.go`'s `CreateCase`/
  `UpdateCase` and `case_service.go`'s `createCasePostgres`/
  `createCaseSNFirst`/`UpdateCase` (the severity-changed branch) all register
  or revise clocks (and, for a state change, apply SLA effects) before
  calling their own `publishCaseCreated`/`publishStatusChanged`/
  `publishSeverityChanged`.

- **`POST /cases/{id}/sla/recalculate` (CaseSLARecalcService, admin-only) corrects a case's stored pause_duration/business_pause_duration by replaying its real history, not by trusting what's currently on the row.** A single clock's own `start_on`/`pause_duration`/`business_pause_duration` are write-path state, accumulated incrementally at each live pause/resume event (`setPaused`) — if any one of those writes was ever wrong (the exact class of bug the business-day-elapsed-time fixes elsewhere in this file exist to close), nothing afterward self-corrects it; this action is the one place that does, by rebuilding the total from scratch. Decision order mirrors `applyCaseStateEffectsForPolicy` exactly (`decidePauseTransition`, `sla_case_recalc_service.go`) — stop/cancel/pause/resume, in that order, evaluated against the case's REAL state at each point in its own `work_item_activity` history, with every other fact (severity, product, etc.) pinned to today's current value. That's not an approximation: anything that would make a different fact change mid-clock (a severity revision, a case-type transfer) already cancels the clock outright and registers a fresh one (`ReviseCaseClocks`) rather than merely pausing the old one, so within one clock's own lifetime state is structurally the only fact that can ever matter to its own pause/resume decision.
  - **The ServiceNow-backed case path writes none of this history at all.** `work_item_activity` (migration 0055) is only ever populated by `caseService`'s own Postgres-native write path — `snCaseService` (what this deployment's real `DATA_SOURCE` actually uses for real cases) never calls `RecordCaseFieldChangeActivity`. A case with zero state-activity rows has `HasHistory: false` in the response and every one of its clocks is left exactly as it is — never guessed at from an empty log. This is the common case for a real case today, not a rare edge case.
  - **A later severity/case-type-change activity row (after the clock's own `start_on`) disqualifies that clock from correction entirely**, reported with a reason rather than corrected: if one happened, the real engine would already have cancelled this clock and registered a different one in its place, so finding one here means this row is either stale or something else is inconsistent.
  - **Both `IN_PROGRESS` and `PAUSED` clocks are corrected — only a terminal one (`COMPLETED`/`ACHIEVED`/`CANCELLED`/`BREACHED`) is skipped.** A `PAUSED` clock's own `business_elapsed_percentage`/`business_duration`/`remaining_business_duration` were frozen using its pause total at the exact moment it was written (`setPausedFlat`/`setPausedBusinessDays`); correcting `pause_duration`/`business_pause_duration` underneath it without also recomputing that frozen snapshot would leave the two disagreeing, so this recomputes and overwrites all five columns together (`UpdateClockPausedSnapshot`), using the exact same freeze formula those two functions already use, anchored on the clock's own `paused_on` instant rather than `NOW()`. The replay's own still-open trailing segment (from the last known state change up to now) is never folded into a `PAUSED` clock's total — only completed pause spans are, the same way the live engine's own incremental accumulation only ever grows on resume.
  - **If the replay itself concludes something the live engine disagrees with** (the clock should already have stopped/been cancelled partway through its own history, or its paused/running state at the end of the replay doesn't match what the live row says), that clock is reported and skipped, never force-corrected — a genuine disagreement needs a person, not a guess.
  - **A clock whose own pause_condition/resume_condition references anything other than `state` is skipped entirely, never replayed** (`clockPauseResumeReferencesOnlyState`). A real WORKAROUND-target policy's own `pause_condition` can reference `u_workaround_provided` instead of state — replaying that against `currentFacts`' today's-value snapshot rather than that fact's own history would misjudge the clock's past pause/resume state wherever that fact's value differed from today's, so such a clock is reported and skipped up front rather than silently mis-corrected.
  - **`work_item_activity`'s own "state" rows are recorded under their ServiceNow-style display label** (`"Awaiting Info"`, the same vocabulary `caseStateDisplayLabel` writes), **never the raw `case_state_enum` value** (`AWAITING_INFO`) every `pause_condition`/`resume_condition` is actually authored against — `normalizeActivityState` converts every recorded label back into that enum vocabulary (via `snCaseLikeStateLabels`) before it's ever compared against a condition. An activity row whose own state value this table doesn't recognize skips that clock rather than silently matching nothing.
  - **Admin-gated the same way `POST /sla-engine/recalculate` already is**: `CaseSLARecalcService` wraps `SLAEngineService` with its own `requireCSMPortalBackendCaller` check (trusting csm-portal-backend's own `PermAdmin` route gate, confirming only that the caller really is csm-portal-backend — see that method's own doc comment for why this doesn't *also* independently re-check an `AUTH_ADMIN_ROLES` list). Deliberately a separate wrapper type rather than adding `access`/`csmPortalBackendClientID` fields onto `SLAEngineService` itself: that interface's other dozen-plus methods are purely internal (called from case/incident handling code, never directly from an HTTP request) and are already constructed with no access dependency in several existing test files.

### CSM-native SLA clock engine (historical — the resolution mechanism below no longer exists)

`internal/service/sla_engine_service.go` (`SLAEngineService`) is what actually
keeps the `sla` table populated for a case-like work item this deployment
creates itself — real, durable rows, not a value ServiceNow's
own sync computes. This exists specifically for the dual-write pilot (and,
in principle, any future pure-Postgres mode): a case created there has no
ServiceNow-synced `sla` row of its own to read `GET /sla-status` from, so
without this engine it would simply never get SLA tracking at all,
regardless of severity.

- **(Historical.) Durations used to come from deterministic, severity-keyed
  `sla_policy` rows this engine seeded itself** (migration
  `0203_csm_sla_policy_by_severity.sql`, deleted by migration `0259`) — not
  the real, ServiceNow-synced `sla_policy` rows, and not a hardcoded map (the
  now-deleted `sla_clocks` design's old approach — see "SLA status" above for
  that history). An earlier version of this resolver looked up the real
  synced rows by a guessed exact name (`"<P0-P3|Query> - <Response|
  Workaround|Resolution> (<Managed Services|Open Source>)"`, with the "plan"
  half itself guessed from a case's project subscription type), falling
  back to a loose pattern match when that guess missed — **confirmed, against
  real staging data, to silently find nothing for every LOW-severity case**:
  the real synced rows for "Query" (LOW) are named things like `QuerySLA` and
  `Onboarding Case Customer Query Response`, which never matched that assumed
  naming convention under either plan label or the pattern fallback, so
  `RegisterCaseClocks` registered nothing at all for any LOW-severity case —
  this is why a real SLA breach alert (fired correctly by
  `csm-notification-service`'s own Redis engine) never showed up in the CSM
  Portal UI (`GET /sla-status` reads this table) for a LOW/S4 case. Migration
  0203 seeded one `source='CSM'` row per `(severity, clock_type)` pair
  `sla_duration_policy` (migration 0192) already defines, named
  deterministically (`"<severity> - <target> (CSM)"`, e.g.
  `"S4 - RESPONSE (CSM)"`) and with durations copied straight from that same
  table — `resolve` did a single exact-name lookup keyed on severity
  alone. This superseded migration `0136_csm_p0_sla_policies.sql`'s narrower
  precedent (CSM rows for P0/Catastrophic only, under the old naming
  convention) — 0136's own rows are left in place (harmless, unreferenced)
  rather than dropped, same as 0203's.
- **`recomputeActiveBusinessDays`'s per-row `UPDATE` is stage-guarded,
  matching its flat-path sibling.** It reads candidate rows via a `SELECT`,
  computes each one's new figures in Go (the business-day math can't be
  inlined into the single `UPDATE ... FROM` the flat path uses), then
  writes each one back — two separate statements, unlike the flat path's
  one atomic `UPDATE`. A code review caught that the `UPDATE`'s own `WHERE`
  only matched the row's `id`, with no re-check of `stage`: a
  `CompleteClock`/`SetPaused`/`CancelClock` landing in the window between
  this method's `SELECT` and its own later `UPDATE` would get silently
  reverted back to `IN_PROGRESS`/`BREACHED` by this method's stale,
  pre-computed values. Fixed by adding `AND stage IN ('IN_PROGRESS',
  'BREACHED')` to the `UPDATE`'s own `WHERE` — the same two values the
  `SELECT` already scoped to — so a concurrent terminal write in that
  window is never clobbered; the update simply matches zero rows instead.
- **`internal/repository/sla_engine_repo.go`'s `RecomputeActive`** computes
  the same flat wall-clock formula it always has (`(NOW() - start_on) /
  duration * 100`, no business-hours calendar, same crudeness the old
  deleted design had) — but it is no longer run by a periodic background
  worker. `SLAEngineRecomputeWorker` (which used to call it every 45s over
  every active `source='CSM'` row — a continuous Postgres write with no
  bearing on alerting, since `csm-notification-service`'s Redis engine fires
  breach alerts independently of this table) has been deleted. The `sla_live`
  view (migration `0204_sla_live_view.sql`) reproduces the identical formula
  live, at read time, instead: every reader of
  `business_elapsed_percentage`/`has_breached`/`business_duration`/
  `remaining_business_duration`/`stage` (`GET /sla-status`,
  `POST /task-slas/search`, `GET /task-slas/{id}`, the case/incident
  SLA-breach search filters) now reads `sla_live`'s `live_*` columns instead
  of `sla`'s own stored ones for an `IN_PROGRESS`/`BREACHED` row; a
  `PAUSED`/`COMPLETED`/`ACHIEVED`/`CANCELLED` row is already frozen at
  whatever `SetPaused`/`CompleteClock` last wrote and the view simply passes
  those columns through unchanged. `RecomputeActive` itself was later removed
  from `SLAEngineRepository` entirely (see "Real, condition-driven SLA clock
  engine" above) — it was never referenced by any production code path, and
  `sla_live` plus the business-day correction helper already give every
  reader the correct, live figures with no separate recomputed state to
  keep in sync.
- **A BREACHED clock is not terminal — it keeps being recomputed, and stays
  completable, until its own genuine finishing event.** A real, reported bug
  had `RecomputeActive` stop touching a row the instant it first flipped to
  `BREACHED` (its `WHERE` clause only ever matched `IN_PROGRESS`), freezing
  `business_elapsed_percentage`/`business_duration` forever at whatever the
  breaching tick happened to compute — e.g. a response SLA observed stuck at
  "59m" elapsed long after real time had moved well past that, because
  nothing ever recomputed it again. `CompleteClock`/`SetPaused` had the
  matching half of the same bug: both excluded `BREACHED` via
  `slaEngineActiveStageFilter`, so a RESPONSE clock that breached before a
  support engineer ever replied silently ignored that reply's own
  `CompleteClock` call — matching zero rows instead of finally finalizing
  it. Fixed by giving `CompleteClock`/`SetPaused` their own, narrower
  `slaEngineOpenStageFilter` (excludes only `ACHIEVED`/`CANCELLED`/
  `COMPLETED` — the stages a clock genuinely never leaves — not `BREACHED`
  too), and widening `RecomputeActive`'s own `WHERE` to `stage IN
  ('IN_PROGRESS', 'BREACHED')` (still excluding `PAUSED`, for the same
  "pause must actually stop accumulation" reason it always did).
  `business_elapsed_percentage` is no longer capped at 100 either, in both
  `RecomputeActive` and `CompleteClock` — a clock now shows its real,
  uncapped overrun (e.g. 134%) for as long as it stays unanswered/BREACHED,
  and still shows that same true number once it's finally completed,
  instead of an identical-looking 100% regardless of how late the real
  completion actually was. The webapp's `CaseSlaTable` already handles a
  percentage above 100 correctly (clamps the progress-bar fill, shows the
  real number as text), confirmed before uncapping this.
- **`SetPaused` now accumulates real pause duration, not just a
  currently-paused flag.** `sla.pause_duration`/`business_pause_duration`
  (migration 0048) existed from the start for ServiceNow-synced rows but
  were never written for a `source='CSM'` row — `SetPaused` only ever reset
  `paused_on` to "now" on pause and cleared it to `NULL` on resume, with no
  running total anywhere. Fixed: `paused_on` is now only set on the FIRST
  pause of a run (`COALESCE(paused_on, NOW())` — a duplicate/idempotent
  pause call, e.g. a redelivered `case.status_changed`, no longer resets it
  and silently shrinks the apparent pause), and a resume adds the just-ended
  segment (`NOW() - paused_on`) onto `pause_duration` before clearing
  `paused_on` — one UPDATE, correct for repeat pauses, repeat resumes, and
  several pause/resume cycles on the same clock. `business_pause_duration`
  is deliberately left untouched (still NULL for every `source='CSM'` row):
  this engine has no business-hours calendar, so there's nothing correct to
  compute for it (see `RecomputeActive`'s own "flat wall-clock" doc comment
  below). `sla_live` (migration 0204) now subtracts `pause_duration` from
  its live elapsed-percentage/business-duration/remaining-duration/
  has-breached calculations for an `IN_PROGRESS`/`BREACHED` row (migration
  0245) — a currently-running clock's "live" numbers finally reflect actual
  working time, not wall-clock time since `start_on` regardless of how long
  it sat paused. `domain.SLAStatus`/`SLAClockState` both gained
  `PausedOn`/`PauseDurationSeconds` (whole seconds, same convention as
  `SLADurationPolicyItem.DurationSeconds`) so a caller can read this
  directly from `GET /sla-status`/`GET /sla-status/clock-state` instead of
  re-deriving it — `integrations/csm-notification-service`'s own Redis-based
  SLA tracker uses exactly this to reschedule a clock's not-yet-alerted
  tiers forward on resume, and to rebuild an accurate due-date schedule from
  this durable record if its own Redis is ever wiped (see that repo's own
  CLAUDE.md, "SLA breach-alerting engine" → "resumeShift"/"Reconcile").
- **`SetPaused` now also freezes `business_elapsed_percentage`/
  `business_duration`/`remaining_business_duration` at the instant a clock
  pauses — the identical gap `CompleteClock`'s own doc comment already
  describes fixing for completion, just never carried over to pausing.**
  `sla_live` only computes these three live for an `IN_PROGRESS`/`BREACHED`
  row; for `PAUSED` it passes the stored columns through unchanged (see that
  view's own doc comment) — so as long as `SetPaused` left them untouched, a
  paused clock's case-detail SLA tab/`GET /sla-status` reading fell back to
  whatever was stored at `RegisterClock` time (effectively 0% elapsed, the
  full target duration still "remaining"), not the clock's true elapsed time
  up to the pause. Confirmed live: a workaround/resolution clock paused
  minutes after a case was created showed "0 Minutes" elapsed and the full
  policy duration still "left," even though real working time had passed.
  The freeze point is `COALESCE(paused_on, NOW())` — the same expression
  `paused_on` itself is set from, not a bare `NOW()` — so a duplicate/
  idempotent pause call (a redelivered `case.status_changed`) re-derives the
  identical frozen snapshot instead of silently advancing it as if the clock
  kept accumulating elapsed time while paused; the elapsed math itself
  subtracts the pause total already completed before this pause began
  (`pause_duration`, left unmodified by the pause branch), mirroring
  `sla_live`'s own live formula just evaluated at the pause instant instead
  of at read time. Resuming leaves these three columns alone — once the
  clock goes back to `IN_PROGRESS`, `sla_live` resumes computing them live
  on every read regardless of whatever stale snapshot is still stored.
- **Cancellation now freezes the same three columns `CompleteClock`/
  `SetPaused` already freeze at their own transitions — a real, reported
  gap, confirmed against a live case.** `cancelClockFlat`/
  `cancelClockBusinessDays` (`CancelClock`/`CancelClockByPolicy`) and
  `ReviseClocks`' own `flatCancelQuery`/`reviseClocksCancelBusinessDays`
  (the severity-change cancellation path — by far the most common real
  trigger for a CANCELLED row) used to set only `has_breached` on
  cancellation, leaving `business_elapsed_percentage`/`business_duration`/
  `remaining_business_duration` at whatever they were before — effectively
  0 for a clock that had never paused, since nothing else writes these
  columns during `IN_PROGRESS` (`sla_live` computes them live for that
  stage; the stored columns are reached only by a PAUSED/terminal row's
  fallback — see that view's own doc comment). A clock cancelled by a
  severity change therefore displayed 0% elapsed and 0 business duration no
  matter how much real time had passed — confirmed live: three clocks that
  had genuinely run for over two minutes each, cancelled by a severity
  change, all read `business_elapsed_percentage = 0`. All four cancellation
  code paths now freeze the real elapsed figure at the moment of
  cancellation, reusing `completedElapsedExpr` on the flat side exactly the
  way `CompleteClock` does, and the same `businessdays.Elapsed`-based
  per-row computation `completeClockBusinessDays` already does on the
  business-day side. Unlike completion, a cancelled clock's `has_breached`
  can still be true (the two are independent facts: did it run past its
  duration, and was it later cancelled rather than satisfied) — this
  doesn't change that, only how much of the clock's own elapsed time is
  shown. Fixed intentionally, not accidentally: an earlier version of
  `cancelClockBusinessDays`'s own doc comment argued a cancelled clock "was
  never actually satisfied, so there's no real outcome to freeze" — true of
  the ACHIEVED/CANCELLED distinction itself, but `sla_live`'s own fallback
  for ANY non-live stage is these columns regardless of which terminal
  stage it is, so leaving them at 0 was never actually "no outcome", it was
  a wrong one.
- **A case closing now finalizes all three clock types, not just
  resolution.** `ApplyCaseStateEffects`'s `CaseStateClosed` branch used to
  only resume+complete `resolution` and merely pause `workaround` forever
  (a documented, carried-forward gap from the old deleted design) — and
  never touched `response` at all, leaving a case closed before anyone ever
  replied with its response clock permanently `IN_PROGRESS`/`BREACHED`.
  Closing now resumes+completes `workaround` the same way `resolution`
  already was, and completes `response` directly (it's never paused at any
  state) — all three unconditionally, every close, since `CompleteClock`'s
  own stage filter is a no-op for whichever clock(s) already reached a
  genuine completion (an engineer's reply, an earlier close) before this
  ran.
- **`RegisterCaseClocks`/`ReviseCaseClocks`/`CompleteResponseClock`/
  `ApplyCaseStateEffects`** are all called directly, in-process, from
  `snCaseService`'s own case-lifecycle hooks (create/severity-change/
  qualifying-comment/state-change) — best-effort, same "must never fail the
  actual mutation" reasoning `publishCaseCreatedEvent` follows.
- **A real, fixed bug: SLA clock registration must run only after this
  case's Postgres `work_item` row actually exists.** `sla.work_item_id` has
  a hard, non-deferrable foreign key on `work_item(id)` (migration `0048`).
  `snCaseService.CreateCase` calls `registerCaseSLAClocks` right after its
  own ServiceNow POST succeeds — fine for plain `DATA_SOURCE=servicenow`,
  since that path has no Postgres insert of its own to wait for at all. But
  in dual-write mode, `caseService.createCaseSNFirst` reaches
  `snCaseService.CreateCase` *as its mirror*, calling it **before**
  `caseService`'s own `CreateCaseFromServiceNow` insert — so every
  dual-write case creation tried to insert an `sla` row referencing a
  `work_item_id` that didn't exist yet, failing with a foreign-key violation
  (`SQLSTATE 23503`), logged (`"sla engine: register clock failed"`) and
  silently dropped (best-effort, never retried, never surfaced) — meaning no
  SLA breach alert ever fired for any dual-write-created case. Fixed the
  same way this exact problem was already solved for the `case.created`
  publish (see `publishCaseCreatedEvent`'s own doc comment): `routes.go`
  constructs `snCaseMirrorSvc` with a **nil `slaEngine`**, so its own
  embedded registration call is a no-op when reached via the mirror path
  (mirroring its existing nil `publisher`), and `caseService` registers the
  clocks itself — `registerCaseSLAClocksEvent` (`sn_case_service.go`,
  factored out the same way `publishCaseCreatedEvent` was) — right after its
  own insert succeeds. Any future change that gives `snCaseMirrorSvc` a
  non-nil `slaEngine` again, or that adds another consumer of
  `snCaseService.CreateCase` as a mirror/pass-through, needs the same
  "does the referenced Postgres row exist yet at this call site"
  check — see `TestCaseService_CreateCase_RegistersSLAClocksOnlyAfterPostgresSucceeds`
  for the regression test.
- **The same "wired into `snCaseService` only" gap existed for every other
  `SLAEngineService` hook too, not just registration — all now fixed in
  `caseService` directly.** `snCaseService.applyResponseSLAOnComment`/
  `applyCaseStateSLAEffects`/`reviseCaseSLAClocks` are the plain-ServiceNow-
  mode's own hooks; `caseService.createCaseCommentAs`/`UpdateCase` (the
  active, Postgres-primary path in dual-write mode) had no equivalents at
  all — a support engineer's reply never completed the response clock, no
  state transition ever paused/resumed/completed workaround or resolution,
  and no severity change ever revised a case's clocks, for any dual-write
  case, full stop. Each is now its own hook on `caseService`:
  - **`completeResponseSLAOnComment`** (`createCaseCommentAs`) — gated on
    the same `CSEngineerRole` (`CS_ENGINEER_ROLE`) config
    `snCaseService.applyResponseSLAOnComment` already uses, shared rather
    than duplicated: "CS engineer" and "support engineer" are the same
    real-world role, just checked against a different role vocabulary here
    (`repository.UserRepository.GetUserRoles`, Postgres' own `user_role`
    table) than `snCaseService`'s own lookup. Resolves the
    comment author via `userRepo.GetUserByEmail` then `GetUserRoles` —
    tolerates both failing (the M2M `CreateCaseCommentAs` path has no
    guaranteed user row, per that method's own doc comment) by skipping,
    the same "can't confirm, skip" posture `CSEngineerRole` itself uses
    when unconfigured.
  - **`ApplyCaseStateEffects`** (`UpdateCase`) — fires unconditionally
    whenever `req.State != nil`, not gated on a genuine change, matching
    `snCaseService`'s own call site exactly: every effect it applies is
    idempotent, so a no-op re-PATCH just harmlessly re-applies the same
    effect.
  - **`ReviseCaseClocks`** (`UpdateCase`) — gated on a genuine severity
    change (unlike the state hook above), reusing the same `GetCaseByID`
    fetch the `case.severity_changed` publish already does, rather than a
    second round trip.
- **The workaround clock's own "provided" signal used to force-complete it
  directly — a confirmed bug, now fixed.** `WorkaroundProvided` (a real
  field on `UpdateCaseRequest`/`CaseView`, the "Provide Workaround" action)
  is the one genuine "workaround was provided" signal anywhere in the domain
  model, but the real WORKAROUND-target policies' own `pause_condition` text
  already reads `"...ORu_workaround_providedISNOTEMPTY"` — providing a
  workaround is supposed to PAUSE that clock (the engineer is now waiting on
  the customer), not complete it outright; it only actually stops on
  `stateINCLOSED` or `fix_eta_sharedISNOTEMPTY`. A hardcoded
  `SLAEngineService.CompleteWorkaroundClock` hook, called whenever
  `WorkaroundProvided` was set `true`, bypassed that condition text entirely
  and force-completed the clock anyway. Fixed by replacing that hook (and
  `CompleteFixEtaSharedClocks` below) with `SLAEngineService.
  ApplyCaseFieldEffects` — the same stop/cancel/pause/resume condition
  evaluation `ApplyCaseStateEffects` already runs on a state change, just
  triggered by a field change instead, with no state override and no
  CLOSED safety net (see that method's own doc comment). Called from both
  `caseService.updateCaseFields` and `snCaseService.UpdateCase` whenever the
  PATCH sets `WorkaroundProvided` or any of the three fix-ETA fields. One
  side benefit: a workaround RECALL (`WorkaroundProvided` back to `false`)
  is now picked up for free by the same policies' own `resume_condition`
  (`"u_workaround_providedISEMPTY^..."`) — there's no separate "uncomplete a
  clock" gap to accept any more, since nothing completes it in the first
  place.
- **That only fixed this engine's own Postgres-side clock — reported live as
  a separate, distinct gap: `csm-notification-service`'s own, independent
  Redis-based SLA engine had no way to hear about a workaround being
  provided at all.** Setting `workaroundProvided:true` published no event
  whatsoever — `updateCaseFields`/`snCaseService.UpdateCase`'s own
  `ApplyCaseFieldEffects` call above is deliberately independent of
  `s.publisher` (it never touches Event Hub), and no other code path
  published anything either, unlike response (a qualifying comment, already
  carried by `case.comment_added`'s own `IsSupportEngineerResponse`) or
  resolution (a status change to Closed, already carried by
  `case.status_changed`). So that service's own workaround clock could still
  fire a breach alert well after a workaround had genuinely been provided —
  the exact bug class `ApplyStateEffects`'s own "pause, don't complete"
  workaround treatment on close was already confirmed safe against (see
  that repo's own `CLAUDE.md`), just via a different trigger this time.
  Fixed with a new, minimal event, `case.workaround_provided`
  (`events.WorkaroundProvidedPayload`, carrying only the case id — no
  `Recipients`/email reaction and no Chat alert, a pure tracking signal),
  published by the shared `publishWorkaroundProvidedEvent` function
  (`sn_case_service.go`) from both `caseService.updateCaseFields` and
  `snCaseService.UpdateCase`, gated on `WorkaroundProvided != nil &&
  *req.WorkaroundProvided` — narrower than the `ApplyCaseFieldEffects` call
  above, which also fires on `false` (a recall) to let the matching
  `resume_condition` run; `false` is never published here, since
  csm-notification-service's own Redis engine has no recall handling to
  trigger (see that repo's own `CLAUDE.md`). `csm-notification-service`
  consumes it directly via a
  new `dispatch.handleWorkaroundProvided` → `slaengine.Engine.
  CompleteWorkaroundClock`, the same direct-call wiring `RegisterClocks`/
  `ApplyStateEffects`/`CompleteResponseClock` already get — see that repo's
  own `CLAUDE.md` for the consuming side.
- **`fix_eta_shared` used to be answered from `work_item.eta_shared_on` — a
  confirmed bug, now answered from the ETA values themselves.**
  `repository.CaseFacts.FixEtaShared` (the fact behind every policy's own
  `"...fix_eta_sharedISNOTEMPTY"` clause) used to be
  `wi.eta_shared_on IS NOT NULL`. `eta_shared_on` records a separate,
  explicit "Share fix ETA with customer" action (`domain.CaseView.
  EtaSharedOn`'s own doc comment — there is no equivalent column on
  ServiceNow's own `GET /cases/{id}` at all, unlike `BestCaseFixEta`/
  `MostLikelyFixEta`/`WorstCaseFixEta`, which are real ServiceNow fields),
  with no reliable connection to when the ETA values themselves were set —
  a case can sit for a long time with an ETA set but not yet shared, during
  which the real policy text already expects the clock to stop. Confirmed
  against a real case where setting an ETA value left the workaround clock
  running under the `eta_shared_on`-based reading. Fixed:
  `CaseFacts.FixEtaShared` is now `TRUE` when ANY of
  `best_case_eta`/`most_likely_eta`/`worst_case_eta` is set
  (`sla_engine_repo.go`'s `GetCaseFacts` query).
  A second, related hardcoded hook — `SLAEngineService.
  CompleteFixEtaSharedClocks`, which force-completed BOTH the workaround and
  resolution clocks whenever `GetCaseEtaSharedOn` returned non-nil,
  regardless of either clock's own condition text — was replaced at the
  same time by the generic `ApplyCaseFieldEffects` call described in the
  workaround bullet just above, now also triggered whenever any of the
  three fix-ETA fields is set. `eta_shared_on` itself is untouched and still
  read back into `CaseView.EtaSharedOn` for display — only the SLA
  condition fact changed what it's derived from.
- **`ApplyCaseFieldEffects` takes two overrides, `workaroundProvidedOverride`/
  `fixEtaSharedOverride` — a CodeRabbit-caught gap on `snCaseService`'s own
  call site specifically.** `snCaseService.UpdateCase` PATCHes the previous
  system first; entity-service's own Postgres mirror of that same case is
  only caught up by a separate, continuously-running sync job on its own
  schedule, not synchronously within this request. A fresh
  `repository.CaseFacts` read taken immediately after that PATCH can
  therefore still see the OLD workaround/fix-ETA value — the same mirror-lag
  reason `RegisterCaseClocks`'/`ApplyCaseStateEffects`' own severity/state
  parameters already exist for, which this call had no equivalent of at
  first. `snCaseService.UpdateCase` now passes `req.WorkaroundProvided`
  straight through as its own override, and `true` for `fixEtaSharedOverride`
  whenever any of the three fix-ETA fields is set in that same request (the
  one it didn't touch keeps the fresh read's value, already correct). Both
  are always `nil` on `caseService`'s own identical call site: the write
  that just happened there IS this service's own Postgres row, already
  committed by the time `ApplyCaseFieldEffects` runs, so a fresh read is
  already correct and needs no override.
- **Incidents are now wired into this same condition-driven engine too —
  previously case-only.** `repository.IncidentFacts`/`GetIncidentFacts`
  (small, no project/product/account-presence/response-comment concepts at
  all — an incident has none of those in this engine's vocabulary),
  `service.incidentConditionFacts` (the `slacondition.Facts` adapter),
  `isIncidentPolicy` (classifies a candidate the same strict-inclusion way
  `isCasePolicy` does, on `"business_service"` — the one marker confirmed
  incident-exclusive in the real table), and three new `SLAEngineService`
  methods — `RegisterIncidentClocks`/`ReviseIncidentClocks`/
  `ApplyIncidentStateEffects` — mirroring `RegisterCaseClocks`/
  `ReviseCaseClocks`/`ApplyCaseStateEffects` exactly. Wired into incident
  CREATE (`incidentService.createIncidentPortal`/`createIncidentSNFirst`,
  `snIncidentService.CreateIncident`) and UPDATE (both services' own
  `UpdateIncident`, gated on `req.State`/a genuine priority change the same
  way the case side gates on a genuine severity change). `slaEngineRepo`'s
  write operations (`RegisterClock`/`CancelClock(ByPolicy)`/
  `CompleteClock(ByPolicy)`/`SetPaused(ByPolicy)`/`ActiveClockPolicies`/
  `ReviseClocks`) needed **no changes at all** — they were already generic
  over `workItemID`, since `sla` is keyed by `work_item_id`, not anything
  case-specific. `WithIncidentSLAEngine` is one decorator handling both
  `*incidentService` and `*snIncidentService` (type switch), not a
  constructor parameter on either — both constructors already have several
  positional-argument test call sites, unlike `caseService`'s/
  `snCaseService`'s own `slaEngine` constructor parameters.

  **A separate translator was required, not a branch in the existing
  one — a real vocabulary collision, not a style choice.** Case and
  incident `sla_policy` rows share raw field *names* (`"priority"`,
  `"state"`) over completely different ServiceNow numeric code vocabularies:
  case state code `3` = `CLOSED`, incident state code `3` = `ON_HOLD`; case
  state code `6` = `SOLUTION_PROPOSED`, incident state code `6` = `RESOLVED`.
  Running an incident policy's condition text through the existing
  `translateSLACondition`/`slaCaseStateCodes` would have silently
  mistranslated `"Cloud Incident - High Priority"`'s own
  `stop_condition` (`stateIN3,6,7`) into `stateINCLOSED,SOLUTION_PROPOSED,7`
  — wrong on every value, confirmed by a test that asserts the two
  translators must NEVER agree on this input
  (`TestTranslateIncidentSLACondition_StateCodesDifferFromCaseTranslator`).
  `service.translateIncidentSLACondition` (`incident_sla_condition_translate.go`)
  is a fully separate function with its own `slaIncidentPriorityCodes`
  (`1`-`5` → `CRITICAL`/`HIGH`/`MODERATE`/`LOW`/`PLANNING`) and
  `slaIncidentStateCodes` (`1,2,3,6,7,8` →
  `NEW`/`IN_PROGRESS`/`ON_HOLD`/`RESOLVED`/`CLOSED`/`CANCELED`) maps — new
  `"business_service"`/`"category"` fields need no value translation at
  all, since ServiceNow's own raw sys_id/lowercase-label spellings already
  match `IncidentFacts`' output under `slacondition`'s case-insensitive
  comparison. Same "runs at evaluation time on every read, not a one-time
  migration" posture as the case translator, for the identical reason: the
  external sync job rewrites `sla_policy`'s raw text on every delta sync.

  **`incident_state_enum`'s real stored `CANCELED` value is spelled with
  ONE L; `domain.IncidentStateCancelled`'s Go constant is spelled
  `"CANCELLED"` with two** — confirmed directly against both the migration
  (`0058_incident_table.sql`) and staging. A pre-existing, unrelated
  mismatch, not fixed here — but `slaIncidentStateCodes`/`IncidentFacts`/
  the new `incidentStateDBLabel` map (`sla_engine_service.go`, normalizing
  an `ApplyIncidentStateEffects` caller's state override to the real DB
  spelling) all deliberately use `"CANCELED"` (one L), not the Go constant's
  string value — getting this wrong would make a just-cancelled incident's
  own clock silently fail to cancel by one letter, with no visible error
  (`slacondition`'s unknown/mismatched-clause failure mode is silent by
  design). Covered by
  `TestSLAEngineService_ApplyIncidentStateEffects_StateDBLabelNormalizesCancelledTypo`.

  **Only one real `sla_policy` row matches anything today** —
  `"Cloud Incident - High Priority"` (RESOLUTION, 4h, Choreo + Asgardeo
  `business_service` only, Critical/High priority,
  `category=service_interruption`), confirmed directly against the table,
  not assumed. No RESPONSE/WORKAROUND policy exists for incidents at all,
  and nothing covers Moderate/Low/Planning or any other service — the
  engine is wired generically (the same way `engagement`/`announcement`
  sit case-side with no confirmed policy coverage yet), but only this one
  policy actually registers a clock until more policy data exists. No new
  `sla_policy` row/migration was added as part of this — a pure code
  change.

## Customer-reply state transition

Unrelated to SLA tracking above, but lives in the same file and used to be
documented alongside it: `sn_case_service.go`'s `CreateCaseComment` calls
`applyCustomerReplyStateTransition` for every comment. When a
customer-visible comment arrives while the case is `Awaiting Info`/
`Solution Proposed`, from an author holding one of the configurable
`CUSTOMER_ROLES` env var (comma-separated ServiceNow role names,
deliberately no committed default — organisation-specific vocabulary, same
reasoning `apps/csm-portal/backend`'s own `CSM_TEAM_REGISTRY` uses; resolved
the same way as every other author-role check in this file, since this
service has no auth/identity layer of its own and the `x-user-id-token` it
forwards is opaque), this calls `s.UpdateCase` with `State: WaitingOnWSO2`
**in-process**, not a second, separate ServiceNow PATCH — reusing
`UpdateCase`'s own `publishStatusChanged` call rather than duplicating it.
Requires its own `GetCaseByID` call to read the case's current state —
nothing else in `CreateCaseComment`'s flow surfaces it (`publishCommentAdded`
fetches one for its own purpose but never shares it, and is itself skipped
when `s.publisher` is nil).

**KNOWN GAP**: the read (this function's own `GetCaseByID`) and the write
(`UpdateCase`'s PATCH) are not atomic — a case moved to some other state
(e.g. closed) in that window still gets unconditionally set back to
`Waiting on WSO2`. Not unique to this function: every `UpdateCase` caller
that sets `State`/`Severity`/`AssigneeEmail` has the same read-then-PATCH
race, since ServiceNow is the sole source of truth (no local row/version)
and the Choreo integration's PATCH has no conditional-update mechanism
(ETag/version/`sys_mod_count`) to close it with. Fixing this needs that
integration to expose one first — a cross-team dependency, not addressed
here.

### The same rule on the Postgres data sources

`case_service.go`'s `createCaseCommentAs` (behind `CreateCaseComment`,
`CreateInternalCaseComment` and the M2M `CreateCaseCommentAs`, so every
client — customer webapp, microapp — gets it) calls its own
`applyCustomerReplyStateTransition` last, after every other side effect of
the comment, for `DATA_SOURCE=postgres` and `postgres-servicenow-dual-write`.
Same semantics as the previous system's function above, ported rather than
reinvented:

- only a customer-visible comment (`type: comment`); a work note never
  triggers it;
- only when the record is currently `Awaiting Info` or `Solution Proposed`
  — exactly those two; `Open`/`Work In Progress`/`Reopened` are left alone,
  `Waiting on WSO2` is a no-op, and `Closed` stays closed (reopening is the
  customer's explicit action);
- only when the comment's author is a customer. This service does not look
  the author up: the caller's resolved `AccessScope` already says so
  (`isCustomerCommentAuthor`). An **external caller** — the scope is neither
  `Unrestricted` nor `HasInternalAccess`, the same predicate as
  `repository.IsExternalCaller` and the exact complement of the "internal
  caller" `UpdateCase`'s resolution-fields requirement uses — is a registered
  portal contact posting through the customer portal, so a customer. WSO2
  staff, a mixed identity that still has internal access, the system
  identity and an M2M client never trigger it. `CUSTOMER_ROLES` is
  deliberately **not** consulted on this path, although the Postgres user
  record carries roles (`UserRepository.GetUserRoles`): a resolved identity
  leaves it nothing to decide, and when no identity can be resolved the move
  could not be made anyway (`GetCaseByID` and every `Scoped` repository
  write refuse to run without one), so a role fallback would be dead code —
  an unresolvable scope simply answers "not confirmed";
- the move is the service's own `UpdateCase` with `State: waiting_on_wso2`,
  called **in-process** on the customer's own request context after the
  comment is committed — so the `work_item_activity` lifecycle entry
  (`State: Awaiting Info -> Waiting on WSO2`, `user_email` = the customer),
  `case.status_changed` (after `case.comment_added`, the order the
  previous system's function produces), `SLAEngineService.ApplyCaseStateEffects`
  and the dual-write `patchCaseFields` mirror of the one state write all
  happen exactly as for a manual `PATCH`, with no logic of the rule's own.
  A failed read or move is logged at ERROR with the case id and never fails
  the comment, which is already written.
- **One rule, no type-specific logic.** It never reads the record's type: a
  case and a service request go through the identical path, and
  `CaseRepository.UpdateCase` lands the write on the extension row that
  exists (`caseLikeRowTypeColumn`), so a work item whose `work_item.type`
  disagrees with its row moves too.

The previous system's function's **KNOWN GAP** applies here unchanged: the
rule's own `GetCaseByID` and `UpdateCase`'s write (its own `GetCaseByID`
only decides whether to publish/record the change; the `UPDATE` is
unconditional) are not atomic, so a record moved to another state in that
window is still set to `Waiting on WSO2`. Postgres could close it with a
conditional `UPDATE`, but that lives on the `UpdateCase` path this rule
deliberately reuses unchanged; flagged, not half-closed.

**One concrete failure mode of this race is fixed, though, not just
flagged: the dual-write mirror no longer re-sends a state the downstream
data source already holds.** Reported live via a dual-write failure record:
`Invalid transition from 'Waiting On WSO2' to stateKey 1003. Allowed
transitions: Closed.` — stateKey 1003 is `Waiting On WSO2` itself, so this
was a self-transition: the case was already in that state and a mirror
PATCH tried to set it there again, which that system's own workflow
doesn't list as a legal move (only `-> Closed` is). Root cause: `UpdateCase`'s
dual-write mirror dispatch (the `switch` over `State`/`Severity`/`WorkState`
a few paragraphs above "Customer tags/watch list/...") fired on every
`req.State != nil`, with no "did the state actually change" guard — unlike
the sibling activity-log and `case.status_changed`-publish blocks in the
same method, which both already check `before.State != *req.State` first.
Combined with this rule's own race above, two near-simultaneous customer
replies (or a duplicate delivery of one) can both read the case as
`Awaiting Info`/`Solution Proposed` and both call `UpdateCase` with the
same target state before either write commits: the first mirror PATCH
succeeds, and the second — now a same-state no-op against the downstream
system — is rejected exactly as observed. The dispatch now skips the
mirror call whenever `before.State` already equals the requested state, the
same no-op check its sibling blocks use. This does not close the general
race (a case moved to a genuinely *different* state in the window is still
set back to `Waiting on WSO2`, per the gap above) — only the specific,
reported self-transition case, which is also the one this rule's own
duplicate-firing race actually produces.

Tests: `case_service_customer_reply_test.go` (the recording repository: a
CASE and a SERVICE_REQUEST in the same table, every state, work note, staff /
mixed / M2M callers, unresolved identity, a failed move logged with the
comment still succeeding, and the dual-write mirror + SLA effect) and
`case_service_customer_reply_integration_test.go` (the real service and
repositories over `ENTITY_TEST_DATABASE_URL`, run as the superuser and as
`csm_app`: both record types from both states move with the lifecycle entry,
a `work_item.type`/row mismatch moves, Open/Closed/already-waiting stay, a
staff comment and a customer's work note change nothing).

### A relayed GitHub comment moves an Awaiting Info case

A customer-visible comment whose text starts with the GitHub relay header
(`@user (GitHub Comment) https://github.com/...`, the link optionally in
brackets; `IsGithubRelayedComment`) moves its case from **Awaiting Info** to
**Waiting on WSO2**, whoever posted it. Only Awaiting Info: Solution Proposed
is left alone. It runs from two places: `createCaseCommentAs` (in place of the
customer check above) and `githubSyncService.handleComment`, which writes the
comment through the mutation repository and so never reaches the case
service (wired with `WithGithubCaseStates` in `routes.go`). Both call
`caseService.MoveAwaitingInfoToWaitingOnWSO2`, which reads and moves the case
under the system identity through the ordinary `UpdateCase`, so the
activity entry, `case.status_changed`, SLA effects and the dual-write mirror
happen as for a manual move. With a user token the move is that user's;
without one (the webhook relay) the context carries `withSystemActor` ("System
user"), so the activity entry is still written. Unlike `withAutoclosureActor`
it grants no transition. When the move does not happen the customer-reply rule
still runs. Best effort: a failure is logged and never fails
the comment. A GitHub comment that reaches Postgres only through the
ServiceNow sync does not pass through here. Tests:
`github_comment_state_test.go`.

## Scheduled task runs

`scheduled_task_run` (migration `0108`, `internal/domain/entity.go`'s
`ScheduledTaskRun`, `internal/repository/scheduled_task_run_repo.go`,
`internal/service/scheduled_task_run_service.go`) is durable claim/retry
state for `operations/csm-scheduled-tasks` — a single Choreo Scheduled Task
that internally fans out to any number of independently-scheduled sub-crons
on one shared driver cadence. Like `event_publish_failures`, it has no
ServiceNow equivalent and is always backed by Postgres regardless of
`DATA_SOURCE`.

`taskName` is a caller-defined registry key, not a fixed enum: which
sub-crons exist, and on what schedule, is a policy decision made entirely by
`operations/csm-scheduled-tasks`' own registry, not something this service
tracks.

There is no stored status column: status is always derivable from which
timestamp is set, and each is independently useful on its own —
`succeededOn` (done, forever, for this period), `supersededOn` (abandoned:
the next period came due before this one ever succeeded), or `nextRetryOn`
(eligible for another attempt once it's in the past). See
`operations/csm-scheduled-tasks`'s own `CLAUDE.md` for the full design
behind "period keys" and "supersede" — this service only stores the result
of that design, it does not compute period keys or decide backoff itself.

Exposed at:

- `POST /scheduled-tasks/attempts` — the only endpoint with real decision
  logic. Named as a collection-create (like GitHub's `.../dispatches` or
  `.../deployments`), not a verb-suffixed action path — POST creates a new
  "attempt" resource in the `attempts` collection. Atomically claims
  `taskName`/`periodKey` if it's allowed to run right now: a period this
  task hasn't seen before first supersedes any other still-open row for the
  same `taskName` (there is at most one by construction), then inserts and
  claims fresh; an existing row whose `nextRetryOn` has arrived (or that
  looks like an orphaned claim — see `staleClaimAfterSeconds`) is bumped
  and claimed; anything else (already succeeded, already superseded, not
  yet due, genuinely still claimed by a live attempt) is denied. Concurrent
  callers racing for the same `taskName` — whether the exact same
  `periodKey` or two different ones — are serialized by a
  transaction-scoped Postgres advisory lock keyed on `taskName`
  (`pg_advisory_xact_lock(hashtext(taskName))`), not just the table's own
  `UNIQUE(task_name, period_key)` constraint: that constraint alone only
  stops two claims from colliding on the *same* period, not two concurrent
  claims for two different *new* periods of the same task, which would
  otherwise both find no existing row and both insert successfully —
  leaving two open rows for one task at once. The lock closes that window;
  at most one caller can ever see `allowed: true` for a given `taskName` at
  a time, regardless of which period it's for.
- `PATCH /scheduled-tasks/attempts/{id}` — reports an attempt's outcome,
  `{attemptCount, status: "succeeded"|"failed", error?, nextRetryOn?}` (the
  latter two required only when `status` is `"failed"`). One endpoint, not
  two separate action-style ones (an earlier version had `POST .../complete`
  and `POST .../fail`) — PATCH is the correct verb for a partial update to
  an existing resource's state, and "which outcome" is naturally the
  request body's job, not the URL's. Rejects the update (404) unless the
  caller's `attemptCount` still matches the active claim (the value
  `Attempt` returned) — a worker that stalls past `staleClaimAfterSeconds`
  and gets reclaimed by a different caller later finds its own stale report
  rejected instead of silently overwriting whatever the reclaiming caller's
  own attempt has since done. On `"failed"`, deliberately does not mark the
  row succeeded or superseded, so it stays eligible for another attempt, or
  for being superseded once the next period's own `Attempt` call comes in.
- `GET /scheduled-tasks/attempts?status=<failed|succeeded|superseded>` —
  monitoring only, not called by the engine's own claim/retry logic. Plain
  unpaginated list. `status=failed` stays small by construction (at most
  one open row per `taskName`), and `status=succeeded`/`superseded` now
  stays bounded too, as long as `operations/csm-scheduled-tasks`' own
  `housekeeping_cleanup` sub-cron (below) keeps running — that result set
  has no cap of its own, it's only ever kept small by that cleanup actually
  happening; don't assume it's small in a deployment where it isn't.
- `DELETE /scheduled-tasks/attempts?resolvedBefore=<RFC3339 timestamp>` — deletes
  every row that succeeded or was superseded before the cutoff, by its own
  `succeededOn`/`supersededOn` (not `createdOn` — a row open for 89 days
  before finally resolving on day 90 gets the same retention window as one
  resolved on day one, not an immediate deletion because it happens to look
  old by creation time). A row still `failed` is never deleted regardless
  of age — it represents a genuinely unresolved problem, not history to
  archive. Called daily by `operations/csm-scheduled-tasks`' own
  self-hosted `housekeeping_cleanup` sub-cron (`internal/housekeeping`
  there) — that endpoint existed from the start, but this is the first
  thing that actually calls it.

## Comment, product vulnerability, and time-card Postgres support

`comment` (migration 0040), `product_vulnerability` (migration 0038),
and `time_card`/`time_card_approver` (migration 0041) had tables from the
start but no repository/service ever queried them — every route backed by
these entities (`/comments*`, `/products/vulnerabilities/*`, `/time-cards/*`,
`/cases/time-cards/search`) was ServiceNow-only regardless of
`cfg.DataSource`. `comment_repo.go`/`comment_service.go`,
`product_vulnerability_repo.go`/`product_vulnerability_service.go`, and
`time_card_repo.go`/`time_card_service.go` wire up a Postgres-backed
implementation for each, following the same `routes.go` "SN branch vs.
Postgres branch, same service interface" pattern `caseRepo`/`projectRepo`
already use — no route path, request, or response shape changed.

- **Comments**: `comment.work_item_id` is a foreign key into `work_item(id)`,
  so only reference types that are themselves work_item subtypes can be
  commented on through Postgres — see
  `repository.ReferenceTypeToWorkItemType`. **`"case"` maps to all five
  case-like work_item types** (`CASE`/`ENGAGEMENT`/`SERVICE_REQUEST`/
  `SECURITY_REPORT_ANALYSIS`/`ANNOUNCEMENT`), not just literal `CASE` — found
  live as a real bug via a HAR comparison against the ServiceNow data
  source: a `CS`-numbered work_item whose real type was `SERVICE_REQUEST`
  returned zero comments through `POST /comments/search` (which
  `csm-portal-backend`'s case-scoped comment endpoint forwards to, injecting
  `referenceType:"case"`) even though it had real comment rows, because this
  map used to bind a single `"CASE"` value where `case_repo.go`'s own
  `GetCaseByID`/`SearchCases` have matched all five case-like types since
  "Case-like work_item types" landed — this file was simply never updated to
  match. `"deployment"` has no entry:
  `deployment` (migration 0018) is its own standalone table with its own
  primary key space, not a work_item subtype, so `CreateComment`/
  `SearchComments` reject it with a `ValidationError` before any query runs.
  `CreateComment` also refuses to write `CommentTypeActivity`
  (`comment_type_enum`'s `APPROVAL_HISTORY` label is reserved for
  ServiceNow's own audit trail, never a caller-authored comment) but still
  accepts it as a search filter, for reading rows a future SN-sourced ETL
  might load. `comment.created_by` is a free-text `VARCHAR`, not a foreign
  key into `"user"` (it mirrors ServiceNow's `sys_journal_field` author
  string, which can be a non-user integration account) — the Postgres path
  writes the caller's resolved email into it, the same identity mechanism
  `caseService.CreateCaseComment` uses (`x-user-id-token` → `emailFromJWT` →
  `UserRepository.GetUserByEmail`). **`SearchComments` now also resolves a
  display name for that email**, via the same `LEFT JOIN "user" ON
  LOWER(email) = LOWER(created_by)` (wrapped in its own `DISTINCT ON`
  subquery — email has no unique constraint) that `SearchCaseActivities`'s
  own comment branch already used — found live as a real, visible bug: a
  case's comment bubbles showed the commenter's raw email while that same
  case's Lifecycle/Attachment entries, on the sibling `/activities/search`
  endpoint, already showed a resolved name for the identical author, because
  only that second endpoint ever did the join. `CommentRow.CreatedByName`
  (`comment_repo.go`) is `""` for an address with no matching `"user"` row
  (an integration/automation account like `github_pipeline` — a real,
  legitimate case, not an error) — `commentRowToDomain` passes it through as
  the `UserReference.Name`, and the webapp's own `authorDisplayName` already
  falls back to the email whenever `Name` is empty, so this needed no
  webapp change at all, only entity-service. `CreateComment`'s own
  echoed-back response (`CaseCommentDetail.CreatedBy`) is a plain email
  string with no name field on its wire contract at all — deliberately left
  as-is; the webapp only reads a comment's display name from `SearchComments`
  once the list is (re)fetched, never from the create response.
- **A comment author's `UserReference` also carries `isInternal`** — true when
  the same `userByEmailJoin` row has `user_type = INTERNAL` (the join exposes
  `u2.user_type` for this), set by `SearchCaseComments` (`case_repo.go`),
  `SearchComments` (`comment_repo.go`, via `CommentRow.CreatedByInternal`) and
  the case/incident activity feeds (`SearchCaseActivities`/
  `SearchIncidentActivities`, every UNION branch carries `created_by_internal`
  since they share `scanCaseActivity` — the customer portal reads its comments
  from that feed), `omitempty` so every other `UserReference` is unchanged. Added so a portal
  can mark a support engineer's comment avatar without a per-comment user
  lookup: the webapp's own `authorRole` is NOT that signal — its mapper
  defaults every non-bot, non-system case comment to `"wso2_engineer"`, so a
  badge keyed on it marked customers as staff too (reported live). An
  automation/system author resolves to no `"user"` row (or a `SYSTEM` type)
  and gets no flag. `GET /cases/{id}` carries the same flag on `createdBy` and on
  each `watchList[].user` (`fetchCaseWatchers` reads `user_type` for the persisted
  and the stakeholder rows alike), so a portal can badge the creator and sort or
  group watchers by staff/customer from the response alone.
- **Adding a comment to a case stamps its `updated_on`/`updated_by`.** A comment
  is activity on a case — ServiceNow advances `sys_updated_on` for any journal
  entry — and the lists' Updated column, the `updatedOn` search filter (relative
  dates such as `__daysAgo:2__` included) and the dashboard reminder widgets all
  read `work_item.updated_on`. The insert used to leave it alone, so a case nudged
  through "Request update" kept its old Updated date and stayed in "My
  Reminders". There are **two** comment-create paths and each does it in the
  **same statement** as the insert (an `UPDATE` CTE, so the two commit or fail
  together and cost no extra round trip): `caseRepo.CreateCaseComment`
  (`POST /cases/{id}/comments`, the route Request update and every case reply
  take; it takes the id of ANY work item, a customer BFF forwards whatever id it
  is given) and `commentRepo.CreateComment` (`POST /comments`; on this data source
  it also accepts `referenceType: case`, the refusal of that reference type lives
  only in the ServiceNow service, and it serves change request, incident and
  conversation references). They are separate code and must be kept in step.
  Every comment type counts, work notes included, as in ServiceNow.
  Limits, each on purpose:
  - **Case-like work items only** (`caseLikeWorkItemTypes`; for `CreateComment`
    the reference must be `case`). A change request's `updated_by` is the record
    of who proposed a time (see "A customer's proposed time" below), so a comment
    must never replace it; a conversation's `updated_on` is what its "resolved in
    the last 30 days" count reads; an incident's `updated_by` is the last updater
    its events report. Comments on those keep exactly the behaviour they had.
  - **A live comment only.** A comment carrying its own past `createdOn` is
    ServiceNow history being mirrored in at dual-write case creation
    (`mirrorInitialSNComments`), or the description written as a case's first
    comment on the plain PostgreSQL create (`addDescriptionAsFirstComment`), not
    something happening now, so it does not move `updated_on`.
- **A case starts with its description as the first comment, on every data source.**
  ServiceNow's case-creation rules write the description as the case's first comment;
  dual-write copies it (`mirrorInitialSNComments`). With no ServiceNow behind the create
  (`DATA_SOURCE=postgres`) nothing wrote it, so a new case's activity started without its
  description. `caseService.addDescriptionAsFirstComment` now writes it right after the
  insert: a `COMMENT` holding the description HTML unchanged, by the creator, at the case's
  own `created_on`, through `CreateCaseCommentAsSystem` (no `case.comment_added`, no SLA
  response, no watcher, no `updated_on`). Skipped for an announcement (its description is
  shown already; the mirror drops ServiceNow's repeat too) and a blank description. Best
  effort: the insert has its own 5s deadline (so the SLA clocks and `case.created` after it
  keep their time), and a failure is logged by SQLSTATE or class only (`dbFailureReason`: a
  pgx connection error names the host, user and database) while the create still succeeds. Cases created before this have
  no such comment; nothing backfills them.
  - **Never backwards** (`updated_on <= NOW()`): `NOW()` is the transaction's
    start, so a comment that waited on the row lock behind a later-stamped write
    leaves that newer stamp, and its writer, alone.
  The extra `UPDATE` runs under the caller's own row-level security
  (`work_item_update` allows a project member, and `comment_write` admits no one
  `work_item_update` does not) and is skipped when the insert produced no row.
  Two other writers of a comment are deliberately not changed: the service
  request acknowledgement (`srNoticeRepo.Acknowledge`, one system comment written
  when the request is created, so its Updated time is already current) and the
  GitHub comment sync (`githubMutationRepository.AddComment`, change requests only).
  `comment_repo_updated_on_integration_test.go` (`CASE_STATS_TEST_DSN`, as a
  non-superuser) pins both paths, each limit, the refusals and concurrent comments.
- **Editing/deleting a comment, or viewing its edit history**
  (`UpdateComment`, `DeleteComment`, `GetCommentEditHistory`) performs **no
  author or role check of its own at all**. This service keeps no role table
  for this decision — it used to additionally allow its own Postgres
  `role.name = 'admin'` holders (the same mechanism "Time cards" above still
  uses for `TransitionTimeCardState`), and after that a short-lived design
  trusted a `csm-portal-backend`-asserted header, but both were dropped: the
  decision belongs entirely to `csm-portal-backend`, which already resolves
  the caller's real Asgardeo portal roles (`admin`, `comment_updater`) once
  per request and now also calls `GetComment` (see below) to learn a
  comment's author before deciding whether to proceed — a plain `cs_engineer`
  may only touch their own comment, `admin`/`comment_updater` may touch any,
  enforced entirely on that side. `resolveCommentActor` still runs on every
  one of these calls, but only to resolve the caller's email for attribution
  (`edited_by`/`deleted_by`), not for authorization. `commentAdminRoleName`'s
  own Postgres `admin`-role lookup still exists and is unchanged, but only
  backs `resolveCommentCallerVisibility` (`SearchComments`' soft-deleted-comment
  display logic) — a separate, read-time concern from this write/history
  path. **The route itself is `internalOnly`** (`routes.go`), unlike
  `POST /comments`/`POST /comments/search` (open to any validated caller,
  since customers post and read comments on their own cases): with no
  check left inside the service, an external/customer caller could otherwise
  reach any of these three directly with nothing but a valid token and act on
  a comment they don't own, bypassing `csm-portal-backend` entirely —
  `customer-portal-backend-v2` is confirmed to never call any of the three
  (only create/search), so this closes that gap for free.
- **`GET /comments/{id}`** returns a single comment by id, also with no
  author/role check and also `internalOnly` for the same reason — it exists
  purely so `csm-portal-backend` can look up a comment's author before
  deciding whether to allow an edit/delete (see above); nothing it returns
  isn't already visible to any internal caller who can see this comment at
  all via `POST /comments/search`.
- **Product vulnerabilities**: `SearchProductVulnerabilities`/
  `GetProductVulnerability`/`GetVulnerabilityMeta` are read-only queries
  against `product_vulnerability`, which mirrors ServiceNow's own
  vulnerability record 1:1 and is deliberately standalone (no FK into
  `product`/`product_version` — see that migration's own doc comment).
  `GetVulnerabilityMeta` reads `product_vulnerability_severity_enum`'s
  labels straight from Postgres's own enum catalog
  (`pg_enum`/`ListSeverities`) rather than hardcoding them, so it can never
  drift from the migration that defines the type.
  `SyncProductVulnerabilities` follows `DATA_SOURCE` (see
  `newProductVulnerabilityService` in `internal/server`): `servicenow`
  delegates everything to the ServiceNow service; `postgres` and
  `postgres-servicenow-dual-write` write to Postgres only and never call
  ServiceNow, even when a ServiceNow client exists for SLA/attachment reads.
  The Postgres sync is a full replace in ONE transaction under an advisory
  lock (the table has no `UNIQUE` index besides `id`): the item's `wso2Id` is
  matched to `business_key`, matches are updated, absent keys inserted, and
  every row whose key is not submitted (or has no key) is deleted. The service
  rejects an empty list, an empty or duplicate `wso2Id`, over-length fields and
  an unrecognised severity before touching the database. `scannerName` has no
  column and is not stored. Because it is destructive, the sync route accepts
  only callers whose client id is in `M2M_CLIENT_IDS` (403 for any other
  caller, user tokens included; 401 when unauthenticated); an empty list
  rejects everyone.
- **Time cards**: like comments, the Postgres path has no inbound-auth
  layer to forward a caller's identity through, so `CreateTimeCard`/
  `UpdateTimeCard`/`DeleteTimeCard` resolve the caller's user id from
  `x-user-id-token` the same way `caseService.CreateCaseComment` does,
  rather than trusting a submitter id in the request body. `UpdateTimeCard`
  enforces "only editable while `submitted`" and `DeleteTimeCard` enforces
  "only the submitter, only while `submitted`" itself, in the repository's
  `WHERE` clause (`state = 'submitted'` / `user_id = $2 AND state =
  'submitted'`) — the ServiceNow-backed implementation instead trusts SN to
  enforce both, since it just forwards the caller's token.
  `TransitionTimeCardState` (approve/reject) similarly requires the actor to
  be an eligible approver (a `time_card_approver` row for this specific
  card) **or** a holder of the global `admin` role (`role.name = 'admin'`,
  the same role `recompute_user_type` — migration 0011 — already treats as
  a distinct global grant), and in either case not the card's own submitter,
  AND the card to currently be `submitted` — all checked under one
  `SELECT ... FOR UPDATE` so a concurrent approver-list/role edit or a
  second transition attempt can't slip through between the check and the
  write. The `admin` branch is a deliberate "approve by exception" escape
  hatch, added at explicit product request: unlike every other eligibility
  check in this file, it is not scoped to any particular card at all —
  holding `admin` lets a caller decide *any* submitted card, regardless of
  whether `time_card_approver` lists them for it. Self-approval is still
  blocked unconditionally, admin included. The CSM Portal webapp's own
  `useTimecardRole` hook mirrors this exactly (`isApprover || isAdmin`) for
  which cards it shows Approve/Reject controls on — see that repo's own
  `CLAUDE.md`. That guard only fires at decide-time, though — until now nothing
  stopped the same submitter/approver pairing from being written in the
  first place. `validateApproverIDsExcludeSubmitter` (`time_card_service.go`)
  closes that at create/edit time instead: `CreateTimeCard`/`UpdateTimeCard`
  both reject a request naming the submitting user among `ApproverIDs`,
  compared against `submitterID` directly rather than re-reading the card's
  own stored `user_id` (cheap and correct for both call sites — see that
  function's own doc comment). The webapp's own approver picker
  (`LogTimeCardDialog.tsx`) already filters itself out of both the live
  search and the "Recently selected" list for the same reason, but that was
  always a UI convenience only, never an enforced rule — a direct API call
  (or a stale client) could still persist it before this. `CreateTimeCard`
  validates a supplied `projectId` against the
  case's own `work_item.project_id` (`case.id` and `work_item.id` are the
  same value) rather than trusting an unrelated existing project id;
  omitting it leaves `customer_project_id` `NULL`, unchanged from before
  this check existed. Approvers (`time_card_approver`) are replaced
  wholesale, never diffed, whenever `ApproverIDs` is provided on an edit.
  `SearchCaseTimeCards`' rollup (`CaseTimeCardSummary`) is computed with
  `GROUP BY`/`SUM`/`COUNT FILTER` in one query per page, not aggregated in
  Go — its returned project comes from the case's own
  `work_item.project_id`, not any individual time card's
  `customer_project_id`, so one case can never fragment into multiple
  summary rows.
  `SearchTimeCards`/`SearchCaseTimeCards` require a valid `x-user-id-token`
  (the same minimum bar as every write here) but do not yet scope results
  to what the caller specifically owns, approves, or manages — there is no
  authorization model to build that against today. `callerEmail` is
  threaded to the repository layer for that future decision, unused for
  filtering, the same deliberate posture as `AccountContactRepository`/
  `ProjectContactRepository`'s own `callerEmail` parameter below.

## POST /time-cards/aggregate: time card counts and summed minutes for dashboard charts

Counts the time cards `POST /time-cards/search` matches for the same `filters`, and sums
the minutes logged on them, per `groupBy`: `state`, `user`, `project`, `day` or `team`. It reuses
`timeCardWhereClause` and `timeCardFromJoins`, and sums `timeCardMinutesExpr` (shared with
`project_stats_repo.go`), so the aggregate can never count a different set of cards from
the search, or a different total from the search's `totalTime`; keep it that way.

- **Response:** the shared `AggregateResponse`, plus `groups[].totalMinutes`,
  `othersMinutes` and `totalMinutes`. Those three are pointers with `omitempty`, set only
  here: every other aggregate leaves them nil and its JSON is unchanged
  (`aggregate_response_json_test.go` pins both shapes). A zero is sent as `0`, not dropped.
- **Ranking:** `measure` (`count`, the default, or `minutes`) decides which buckets survive
  `maxGroups` (default 10); the rest fold into `othersCount` / `othersMinutes`. The top 10
  users by cards and by hours are different people, so a widget showing hours must send
  `minutes`.
- **Keys and labels:** a `state` key is lower-cased (what the `states` filter accepts).
  `user` and `project` keys are ids. Their labels never come back empty or NULL: a user with
  no name falls back to their email, then their user name; a project with no name falls back
  to its key. A NULL `p.name` used to fail the scan. A card with no project has no
  `project` bucket: it is counted in `othersCount` / `othersMinutes`, so every grouping's
  totals match the search's.
- **`day`:** groups by `work_date` and needs both `startDate` and `endDate`, at most
  `MaxTimeCardAggregateDays` (31) days inclusive, checked in `validateTimeCardAggregate`.
  The query runs `generate_series` over the window, so every day comes back in date order,
  days without cards at 0. `maxGroups` and `measure` do not apply.
- **`teamIds` (search and aggregate):** the cards of the people on any of the teams **today**:
  `EXISTS` over `team_member` (the Team Schedule's roster, the list `GET /teams/{id}/members`
  shows; it can hold a person twice and includes engineers moved onto a team), so a card is
  matched once however many of the teams, or rows of one team, list its engineer. A team id is
  the Team Schedule's `team.id`, which is a CRE team's CRE group id or an SRE team's SRE group
  id. There is no membership
  history: someone who moved teams counts in the new one, for old cards too.
- **`team`:** needs `filters.teamIds` and returns one bucket per one of those teams (key the
  team id, label its name), a team without cards at 0 and an id with no team left out
  (`aggregateTimeCardsByTeam`). A card counts in every one of the teams its engineer is on, so
  unlike the other groupings the buckets may overlap: `totalRecords` and `totalMinutes` are the
  buckets' sums, not the search's total. `measure` and `maxGroups` apply as for `user`.
- **`DATA_SOURCE=servicenow`:** refused with 400, because the ServiceNow integration has no
  time card aggregate. Its time card search refuses `teamIds` (400) too.
- **Access:** the route is not `internalOnly`, the same as the search. `time_card` RLS
  (migration 0144) scopes both. The CSM backend decides who may call it (see the backend's
  `CLAUDE.md`).

Tests: `time_card_aggregate_service_test.go` (validation, the default cap, the caller
check, the ServiceNow refusal, `teamIds` and `team`), `time_card_aggregate_integration_test.go`
and `time_card_team_filter_integration_test.go` (both `CASE_STATS_TEST_DSN`; the latter seeds
teams with a duplicated member, a shared member and no members). The integration fixture is built so that ranking by count and
ranking by minutes disagree, it has a card with all five minute columns NULL, and the
search-parity test compares both counts and minutes with `SearchTimeCards`.

## Linking a case to its originating conversation, and the activity feed's work-note count

Reported live: a case created from a Novera chat ("create case" from an
active conversation) showed no chat history at all on its Activity tab — on the Postgres and
dual-write data sources only, not ServiceNow. `work_item.conversation_id` (migration 0021) is a
real, already-indexed self-reference into `work_item` — exactly the mechanism needed — but
nothing on this data source ever wrote or read it: `CreateCaseRequest.ConversationID` reached
`caseService.CreateCase`/`createCaseSNFirst` and the shared `CreateCaseRequest` struct, but
neither `case_repo.go`'s `create*PortalQuery` (plain Postgres) nor its `create*FromServiceNowQuery`
(dual-write mirror insert) ever included `conversation_id` in their INSERT, and `GetCaseByID`
never selected or joined it back into `CaseView.Conversation`. The ServiceNow data source has
always worked, because `snCaseService.CreateCase`/`GetCaseByID` round-trip this through
ServiceNow's own API instead — this gap was Postgres-only. The webapp's own Activity tab
(`CaseDetailsActivityPanel.tsx`) already merges in `GET /conversations/{id}/messages` whenever
it sees a non-null `conversation.id` on the case detail — it needed no changes at all once
entity-service started actually populating the field.

**Fix, no migration needed (the column already existed):** `createCaseTx`/`CreateCaseFromServiceNow`
now bind `req.ConversationID` into every create query's `conversation_id` column, and
`GetCaseByID` resolves it back via a `LEFT JOIN work_item conv ON conv.id = wi.conversation_id`,
populating `CaseView.Conversation` with the conversation's own `subject` as its display name —
exactly the shape `snCaseService.GetCaseByID` already produces. Only applies going forward: a
case created before this shipped has no stored link and cannot get one retroactively.

**A CodeRabbit-equivalent security review caught a real gap in the first version of this fix**:
`req.ConversationID` was only validated as a well-formed UUID, with no check that it was a
conversation the caller actually had any business linking to — a caller could set it to any
other `work_item` id, including a real conversation belonging to a different project entirely,
and `GetCaseByID`'s join would then surface that other project's chat subject back through
their own case, a genuine cross-tenant disclosure. Fixed with the same discipline this file
already uses elsewhere for a caller-supplied cross-table reference (see `caseLikeWorkItemTypes`
existence checks, and the IDOR fix on `SearchCaseActivities`/`SearchIncidentActivities`
documented above):

- **Write side, plain Postgres (`createCaseTx`)**: before anything is inserted, one
  `SELECT EXISTS (... WHERE id = $1 AND type = 'CONVERSATION'::work_item_type_enum AND
  project_id = $2::uuid)` requires the conversation to belong to the *same project* the case is
  being created under — a real conversation's `project_id` always matches the project it was
  created under (`POST /projects/{id}/conversations`), so this never rejects a legitimate
  caller. A mismatch is a `ValidationError` ("conversationId must reference an existing
  conversation in this project") — one message for "doesn't exist" and "exists but wrong
  project" alike, so the error itself can't be used to probe for other projects' conversation
  ids.
- **Write side, dual-write mirror (`CreateCaseFromServiceNow`)**: the new
  `conversationRefOrNil` applies the identical type+project check but resolves a mismatch to
  `nil` (silently skips the link, logs a warning) rather than failing the create outright —
  consistent with this method's own established posture for `deployment`/`deployed_product`
  (see `existingRefOrNil`'s doc comment): ServiceNow has already committed the case by the time
  this runs, so refusing the Postgres insert over a bad conversation reference would orphan it
  the same way an unmirrored deployment id would.
- **Read side, defense in depth (`GetCaseByID`)**: the `conv` join itself now also requires
  `conv.type = 'CONVERSATION'::work_item_type_enum AND conv.project_id = wi.project_id`, so even
  a row that somehow ended up with a mismatched link (a legacy row, a future bug elsewhere)
  can never surface a foreign-project subject through this endpoint — the read side doesn't
  rely on the write side alone having gotten this right.

**A second, unrelated bug surfaced in the same report**: the customer portal's Activity tab
also showed `totalRecords` higher than the number of activities actually rendered. Root cause:
`SearchCaseActivities`'s `total` (comment + attachment [+ field-change] counts) never
discriminated by `comment.type`, so a `WORK_NOTE`-type comment (an internal WSO2 annotation)
counted toward `total` the same as a public one, while the customer-portal BFF's own
`MapSearchCaseActivities` correctly filtered work notes out of the *array* but forwarded this
repository's unfiltered `total` unchanged. `SearchCaseActivitiesRequest` gained
`ExcludeWorkNotes *bool` (same optional-pointer convention as `IncludeFieldChanges` right next
to it): nil/false — every existing caller, including the CSM portal, which must still see work
notes and their correct count — preserves the exact original behavior; `true` adds
`type IS DISTINCT FROM 'WORK_NOTE'::comment_type_enum` to both the count query and the comment
branch of the data query (`IS DISTINCT FROM`, not `<>`, so a comment with no type at all still
counts/shows — a plain `<>` against NULL is neither true nor false in a `WHERE` clause and would
silently exclude it too). Only `apps/customer-portal/backend-v2`'s handler sets it, and always
forces it server-side rather than trusting the request body — see that repo's own CLAUDE.md.

## Case tags, case watch list, account/project contacts, and user roles

A second round of wiring previously-ServiceNow-only routes up to Postgres,
following the same "SN branch vs. Postgres branch, same service interface"
pattern as the section above — no route path, request, or response shape
changed.

- **Case tags** (`tag`/`work_item_tag`, migration 0026): `CaseService.
  AddCaseTag`/`RemoveCaseTag`/`SearchTags` in `case_service.go` were a
  detection-only stub that always returned 503 — now actually persist.
  `AddCaseTag` finds-or-creates a tag by name (case-insensitively;
  `tag.name` has no `UNIQUE` constraint, so a race between two first-uses
  of the same never-before-seen label can produce a cosmetic duplicate row,
  not a correctness bug) and attaches it to the case's underlying
  `work_item`, idempotently. A `"patch"` label on a case currently at
  LOW/S4 severity also flips the case's time cards non-billable, inside the
  same transaction as the attach — see "Event Hub publishing" above
  (`recomputeTimeCardsBillable`) for the full design and the race it fixes.
- **Watch list by delta** (`AddWatchers` / `RemoveWatchers` on `PATCH /cases/{id}`,
  `updateCaseWatchDelta`, `CaseRepository.ChangeCaseWatchers`): `WatchList` replaces the
  whole list (`SetCaseWatchList` deletes every row, then inserts), so a caller holding a stale
  copy silently drops a watcher added meanwhile. The delta fields run in one transaction against
  what is stored then: `DELETE ... user_id = ANY(...)`, then `INSERT ... ON CONFLICT DO NOTHING`
  (re-adding and removing a non-watcher are no-ops). One exclusive field, so not combinable with
  `watchList` or anything else; the same user in both lists, or a non-UUID, is a 400. Only
  newly added users get the project-contact check, as in the replace branch. The ServiceNow data
  source refuses them (its API only replaces the list; emulating a delta would bring the race back),
  and a dual-write mirror sends every stored watcher id (`CaseWatcherUserIDs`, read when the write runs, so
  concurrent changes cannot land out of order; not the response list, which hides some stored rows). Both portals use
  these for add/remove; `watchList` stays for create-time and bulk replace.
  **Incidents have the same fields** on `PATCH /incidents/{id}` (`UpdateIncidentRequest.AddWatchers` /
  `RemoveWatchers`, `changeIncidentWatchers`): there they are record fields of the update's own
  transaction, so they combine with the other fields and with each other but not with `watchList`.
  The add side checks every id is a user (400 otherwise) and inserts with `ON CONFLICT DO NOTHING`;
  the remove side is a `DELETE ... user_id = ANY(...)`. The ServiceNow data source refuses them, and a
  dual-write mirror sends the resulting persisted list as `watchList`, since ServiceNow only replaces.
- **Case watch list** (`work_item_watcher`, migration 0042):
  `UpdateCase`'s `WatchList` field, previously rejected outright on this
  data source, now has its own branch (`updateCaseWatchList`) — split out
  with an early return specifically so it can't disturb the pre-existing
  `state`/`severity`/`workState` branch (including its billable-status side
  effect). Mutually exclusive with `State`/`Severity`/`WorkState` per
  request, same as ServiceNow — and, same as ServiceNow, with every other
  `UpdateCaseRequest` field that's ServiceNow-only regardless of `WatchList`
  (`AssigneeEmail`, `EngagementPaymentType`, `IssueType`, `ResolutionCode`,
  `Cause`, `CloseNotes`, `AddPublicComment`, `Product`, `PublicTicket`,
  `Acknowledge`, `WorkaroundProvided`, and the rest of the existing
  unconditional rejection list) — a caller can no longer combine, say,
  `resolutionCode` with a Postgres `UpdateCase` call and have it silently
  ignored. `GetCaseByID` also now populates `WatchList` via the same
  `fetchCaseWatchers` helper `SetCaseWatchList` uses to read back its own
  result; both build each `WatchListUser.User` with an empty id
  (`domain.NewUserReference("", ...)`), never the watcher's own resolved id
  — `WatchListUser.User`'s own doc comment requires that field to stay null
  regardless of whether this data source happens to know it.

  **A new case always gets no watchers at all on the SN-first create
  path.** `CreateCaseFromServiceNow`'s insert only ever writes `work_item`/
  the type-specific extension table — never `work_item_watcher` — so every
  Postgres-sourced read of a freshly created case (`GetCaseByID`,
  `SearchCases`) showed no watchers, and `publishCaseCreatedEvent`'s own
  `Recipients` (built from a `GetCaseByID` call) went out to nobody. An
  earlier revision of this fix mirrored `req.WatchList` (whatever the
  caller sent, forwarded to ServiceNow via `s.snMirror.CreateCase`) into
  `work_item_watcher` — deliberately replaced: that design still routed the
  default watch list through ServiceNow-shaped concepts (email vs. UUID
  resolution, `userRepo.GetUserByEmail` lookups) for something this schema
  can answer directly. `createCaseSNFirst` calls `addRequestedWatchers`
  right after `CreateCaseFromServiceNow` succeeds and before
  `publishCaseCreatedEvent`: it persists `req.WatchList` (whatever the
  caller explicitly asked for) via `CaseRepository.SetCaseWatchList`,
  nothing more — `req.WatchList` itself is unaffected by any of this; it's
  still forwarded to ServiceNow as part of the create request the normal
  way, this addition is purely about what the Postgres mirror also
  guarantees.

  **The case's own creator is always added as a watcher on create, on
  every data source and every case-like type** (`subscribeCreatorToWatchList`,
  called from both `CreateCase`'s plain-Postgres branch and
  `createCaseSNFirst`, right alongside `addRequestedWatchers`) — via
  `CaseRepository.AddCaseWatcherByEmailIfAbsent`, a single insert statement
  that matches `"user"` by EITHER id (as text) or email, whichever
  `c.CreatedBy` turns out to hold. It can't be assumed to already be a
  resolved platform id the way `subscribeCommenterToWatchList`'s own
  `AddCaseWatcherIfAbsent` call can (that one always has a real id, from its
  own `userRepo.GetUserByEmail` call): on `createCaseSNFirst`, `c.CreatedBy`
  is ServiceNow's own raw actor string, forwarded as-is into the VARCHAR
  `work_item.created_by` column with no lookup; on the plain-Postgres path it
  is normally `req.CreatedBy` resolved from the caller's token, but a real
  staging case showed the same column holding an email there too — this
  isn't reliably one shape across every create path or deployment. Matching
  either way in one statement means an identity that resolves to no platform
  user simply inserts nothing rather than guessing or failing on a type
  mismatch against the real UUID `user_id` column (caught on review, then
  found live for the plain path too, before this shipped as one robust
  method rather than two shape-specific ones). Unconditional either way: the
  creator is added whether or not they named themselves (or anyone else) in
  `watchList`, and regardless of whether they are internal or external —
  that distinction has no bearing on whether they're a watcher at all (it
  only changes which portal link csm-notification-service embeds in the
  email it already sends every watcher, not the email's content or whether
  it's sent). Because this writes a real `work_item_watcher` row, it flows
  through `fetchCaseWatchers` below like any other watcher — including that
  CTE's own `EXTERNAL`-watcher caveat:
  an external creator shows up on the case's "Watchers" list only while
  they are still a live, non-`DEACTIVATED` `project_contact` of that
  project (true at creation time, since they just acted on it, but not
  guaranteed to stay true forever).

  **The account's four named stakeholders are never persisted into
  `work_item_watcher` at all, on either the create or the update path —
  they're resolved fresh, straight from the account row, every time a
  `case.*` event is about to be emailed.** An earlier version of this
  auto-added `account.technical_owner_id`/`secondary_technical_owner_id`/
  `account_manager_id`/`renewal_account_manager_id` (migration 0012,
  `customer_success_manager_id` deliberately excluded — unlike the other
  four, the CSM is not meant to receive these default case notifications)
  as real watch-list rows on every create and merged them back in,
  unremovable, on every update (`addAccountDefaultWatchers`/
  `updateCaseWatchList`'s own "mandatory stakeholder floor"). Replaced at
  explicit product request: a stakeholder reassignment on the account (the
  account's own `technical_owner_id` etc. changing) had no effect on a
  case's already-persisted watch list, so every case created before the
  reassignment kept emailing the OLD stakeholder indefinitely — and a
  case's "Watchers" list in both portals showed four people who were never
  really watching *that* case specifically, just standing in for "whoever
  holds this account role right now." `resolveCaseDefaultWatcherEmails`
  (`sn_case_service.go`, shared by every `case.*` publisher — see
  "Recipients depends on req.Type" above) calls
  `CaseRepository.AccountDefaultWatcherEmails` (a `project JOIN account`
  straight to `"user".email`, no id-to-email round trip) and unions the
  result into that event's `Recipients`, fresh, every single send — so a
  reassignment is reflected on the very next notification with no case
  edit required, and a departed stakeholder stops being emailed the moment
  the account itself is updated. `addRequestedWatchers` (create) and
  `updateCaseWatchList` (update) now persist only what the caller
  explicitly asked for — no merge, no floor, no exemption from
  `validateWatchListProjectMembership` for a submitted id (nothing exempt
  to submit any more).

  **`customer_success_manager_id` and the project's `onboarding_owner_id`
  were later added to `AccountDefaultWatcherEmails`, by explicit product
  request, reversing the original exclusion above.** The CSM is now unioned
  into a `case.*` email's `Recipients` the same way the other four
  stakeholders are. The project's own onboarding owner (`project.
  onboarding_owner_id`, migration 0104) is unioned in too, but only while
  `project.onboarding_status` is `IN_PROGRESS` — an onboarding owner is a
  default recipient during the onboarding window itself, not before it
  starts or after it finishes, so the query gates that one column on the
  other (`CASE WHEN p.onboarding_status = 'IN_PROGRESS' THEN oo.email END`)
  rather than always including it. Resolved fresh at publish time like every
  other stakeholder here, so a project moving into or out of onboarding (or
  the CSM/onboarding owner being reassigned) is reflected on the very next
  notification, not stuck on whoever held the role earlier.

  **Superseded below: `fetchCaseWatchers` now also synthesizes the
  account's named stakeholders directly into every read, not just into the
  email audience.** The paragraph above (and `AccountDefaultWatcherEmails`)
  is still exactly how `Recipients` is resolved for a `case.*` email — that
  hasn't changed. What changed, by later explicit product request, is the
  *display* side: a case's "Watchers" list
  in both portals previously showed only real `work_item_watcher` rows, so
  the stakeholders being emailed by default were invisible on that list
  entirely — a customer or engineer looking at "who's watching this case"
  had no way to see them. `fetchCaseWatchers` (`case_repo.go`) now builds
  its result as a `WITH` CTE rather than a single `SELECT` off
  `work_item_watcher`:

  - `persisted` reads real `work_item_watcher` rows as before, but an
    `EXTERNAL` (customer) one is only included when they are currently a
    live (non-`DEACTIVATED`) `project_contact` on the case's own project —
    a customer who has since left the project stops showing up as a
    watcher. An `INTERNAL`/`SYSTEM`/`NOT_AVAILABLE` watcher is never
    subject to that check at all, which is also what keeps an engineer's
    own Follow/Unfollow self-subscribe working regardless of
    `project_contact` membership.
  - `stakeholders` resolves **five** account roles — the same five
    `AccountDefaultWatcherEmails` resolves (technical owner, secondary
    technical owner, account manager, renewal account manager, customer
    success manager) — and synthesizes one row per resolved stakeholder,
    every time, with `locked = true`. `AccountDefaultWatcherEmails` also
    unions in the project's own onboarding owner, conditionally, which is
    a project-level role rather than one of the account's named
    stakeholders and so is not one of this display's five. None of these
    five are auto-persisted into `work_item_watcher` (see above) and still
    aren't; this is a read-time join, not a write.
  - A user who is both a real persisted watcher and one of the five
    stakeholders appears exactly once, as the locked (stakeholder) copy —
    `DISTINCT ON (id)` ordered `locked DESC` after `UNION ALL`-ing the two
    CTEs together, then re-sorted by `user_name` for a stable response.

  `domain.WatchListUser.Locked` therefore does carry a real enforcement
  meaning again, just not the old "mandatory floor" one: `SetCaseWatchList`
  has no way for a caller to submit one of these five as an explicit
  watcher (there's no `work_item_watcher` row to add or remove), so a
  Locked entry can only ever come or go via the account's own stakeholder
  columns changing, never via an add/remove request. See that field's own
  doc comment in `entity.go`.

  **A case's watch list now also gains whoever comments on it, scoped to
  that one case.** `caseService.createCaseCommentAs` (the Postgres comment
  path — `work_item_watcher` has no ServiceNow equivalent, so this doesn't
  apply to the pure-ServiceNow data source) calls
  `subscribeCommenterToWatchList` right after the comment itself is
  successfully written: it resolves the commenter's own `"user"` row via
  `userRepo.GetUserByEmail` and, if that resolves, calls the new
  `CaseRepository.AddCaseWatcherIfAbsent(ctx, caseID, userID)` — a single
  `INSERT ... WHERE NOT EXISTS`, not `SetCaseWatchList`'s destructive
  delete-and-replace, so it can run on every comment without disturbing
  whatever else is already on the list. Best-effort and silent on failure,
  same posture as every other comment-creation side effect in this file
  (`completeResponseSLAOnComment`, `publishCommentAddedEvent`) — the
  comment has already been written by the time this runs, so a lookup or
  write failure here must never undo that. An `actorEmail` that doesn't
  resolve to a real user (the M2M `CreateCaseCommentAs` path deliberately
  has none — see that method's own doc comment) is skipped the same way
  `isSupportEngineerAuthor` already treats it: can't confirm, not an error.
  This needed no new eligibility check of its own:
  `validateWatchListProjectMembership`/`filterActiveWatchListUsers` already
  apply to whatever ends up in `work_item_watcher` regardless of how it got
  there, so a commenter who later leaves the project is dropped from future
  emails by that existing mechanism exactly like any other persisted
  watcher.

  **Duplicates across all of the above are impossible by construction, not
  by a separate filter.** `work_item_watcher`'s own `UNIQUE (work_item_id,
  user_id)` makes `AddCaseWatcherIfAbsent` a no-op for an existing
  watcher; `fetchCaseWatchers`' `DISTINCT ON (id)` is what collapses a user
  who is simultaneously a persisted watcher and a synthesized stakeholder
  into the one locked entry described above.

  **A persisted (explicitly-added) watcher is re-checked for live project
  membership immediately before each `case.*` email goes out, for
  everything except case creation.** `validateWatchListProjectMembership`
  only ever ran once, when a watcher was first added — someone who later
  left the project (deactivated, or never finished registering) kept being
  emailed indefinitely, since nothing re-checked. `filterActiveWatchListUsers`/
  `isActiveProjectWatcher` (`case_service.go`) re-run that same two-part
  check (INTERNAL staff, or a REGISTERED `project_contact` on the case's
  project) against `cv.WatchList`/`before.WatchList` right before each of
  `publishCommentAddedEvent`/`publishStatusChangedEvent`/
  `publishSeverityChangedEvent`/`publishCaseAssigned`'s own Postgres-path
  call sites, silently dropping (logged at INFO, not an error) anyone no
  longer eligible. Deliberately NOT applied to case creation — a watcher
  requested in the same `CreateCase` call couldn't possibly have gone stale
  within that same request — and deliberately NOT applied on the
  plain-ServiceNow data source, which has no Postgres `project_contact`
  table to check a ServiceNow-sourced watch list's (non-Postgres-UUID)
  ids against in the first place. A repository error while checking a
  given watcher keeps that watcher rather than risk silently dropping a
  real recipient over a transient failure.
- **Account contacts** (`account_contact`, migration 0026) and **project
  contacts** (`project_contact` + `project_contact_group`/`project_group`/
  `project_group_role`/`project_role`, migrations 000022-000025): new
  `AccountContactService`/`ProjectContactService` Postgres implementations.
  Neither table has its own name/email column — `account_contact.user_name`
  and, for project contacts, `account_contact` joined through
  `project_contact.account_contact_id` are matched against `"user".user_name`
  (case-insensitively) to resolve a display name/email; a row with no
  matching `"user"` row falls back to the raw `user_name` (account contacts)
  or the invited `email` (project contacts, matching
  `domain.ProjectContact.Email`'s own documented fallback). A project
  contact's `Roles` is the union of `project_role.role` across every
  `project_group` it belongs to via `project_contact_group` — which now
  includes `ADMIN`, since admin is a project role (see "Portal-driven
  membership writes" above); `AccountRoles` is the separate account-level list
  described in that same section.
  `NotificationsEnabled` has no backing column anywhere in this schema and
  is hardcoded `true` (see `projectContactRowToDomain`'s own comment) —
  flagged as a known gap, not fabricated data pretending to be real.
- **User roles** (`role`/`user_role`, migrations 0008/0010):
  `SearchUsersFilters.RoleIDs` (holds role **names**, e.g. `"admin"`,
  despite the field's name — see `domain.UserRole`'s own doc comment) was
  previously rejected outright on Postgres; `user_repo.go`'s `SearchUsers`
  now joins through `user_role`/`role` with OR semantics (matches if the
  user holds *any* of the given roles). `GetMe`'s `Roles` is still always
  empty — nothing has asked for it on that path, this only wires up the
  search filter.
- **Case activities** (`CaseRepository.SearchCaseActivities`): merges
  `comment` and `work_item_attachment` rows into one newest-first feed
  via a `UNION ALL` CTE — was previously an unconditional
  `ServiceUnavailableError` stub. There is no field-change audit table in
  this schema, so `req.IncludeFieldChanges` has no effect on this data
  source; an absent field-change history is a valid state per
  `SearchCaseActivitiesRequest`'s own doc comment, not an error.
  `CaseActivity.DownloadURL` is left empty for attachment entries — this
  service builds no portal links or absolute URLs to itself (same posture
  as the Event Hub section above); a caller resolves the actual bytes via
  `GET /attachments/{id}/content`. The comment branch's `"user"` join is by
  email (`comment.created_by` is a free-text VARCHAR, not a FK), and
  `"user".email` has no unique constraint (migration 0002 only makes
  `user_name` UNIQUE) — so that join is wrapped in its own `DISTINCT ON
  (cm.id)` subquery to guarantee one activity row per comment even if two
  user rows share an address. Without it, a shared address would fan one
  comment out into multiple feed rows while the sibling `COUNT` query (which
  never joins `"user"`) still counted it once, so the page and its `total`
  would disagree.

**Pre-existing bug fixed as a side effect, not scope creep**: `user_repo.go`
queried a `users` table with `created_at`/`updated_at`/`phone`/`timezone`
columns that do not exist anywhere in `migrations/` — the real table is
`"user"` (migration 0002) with `created_on`/`updated_on` and no
`phone`/`timezone` column at all. Every identity-resolution call this
service makes (`GetUserByEmail`, used by `CreateCaseComment`, `AddCaseTag`/
`RemoveCaseTag`/`SearchTags`, `SetCaseWatchList`, `CreateTimeCard`/
`UpdateTimeCard`/`DeleteTimeCard`/`TransitionTimeCardState`, `resolveActor`)
depended on this, so it had to be fixed here rather than deferred — see
"Fixing the plural/singular table-name mismatch" below for the five sibling
repos that had the same problem and are now fixed too.

**Threading the caller's identity to the repository layer**: several of the
methods above (`SearchAccountContacts`, `SearchProjectContacts`,
`GetProjectContact`) accept a `callerEmail string` parameter that reaches
the repository layer but is **not yet used to restrict any query** — added
at explicit request, so a future authorization decision (e.g. restricting
an `EXTERNAL` `user_type` caller to only the accounts/projects they are
themselves a contact on) has the caller's identity already available at the
SQL-query-writing layer without needing to re-plumb it through every layer
again. `resolveCallerEmail` (`account_contact_service.go`) is the shared
helper: decodes `x-user-id-token`'s `email` claim without a `"user"` table
lookup, since nothing on these paths needs the caller's platform id today,
only their claimed email.

## Case state-transition legality (`case_state_transitions.go`)

Until this was added, `caseService.UpdateCase`'s only check on a requested `state` was
`validCaseState[*req.State]` -- is the value a real enum member -- never whether moving to it from
the case's current state was a legal move for the caller's own tier. A customer-facing BFF
forwarding a caller's own `stateKey` unchecked could move any case to any state (confirmed live:
`apps/customer-portal/backend-v2` did exactly this before its own BFF-level fix landed first).
ServiceNow's real instance already enforces this natively via its own workflow business rules (the
`ALLOWED_STATE_TRANSITIONS`/`SUPERUSER_STATE_TRANSITIONS` scoped-app tables this file's
`caseStateTransitionsExternal`/`caseStateTransitionsInternal` port directly) -- so `sn_case_service.go`
needs no equivalent check of its own; this is Postgres-only enforcement of a rule ServiceNow already
applies upstream.

- **Two tables, selected by caller tier** -- `isInternalCaller` (`scope.Unrestricted ||
  scope.HasInternalAccess`, the exact same two-flag test the resolutionCode/cause/closeNotes
  requirement just below already uses, resolved once and shared between both checks rather than
  calling `ResolveScope` twice per request): `caseStateTransitionsInternal` for WSO2 staff,
  `caseStateTransitionsExternal` for everyone else. A caller's own portal (CSM vs. customer) is
  irrelevant here -- entity-service decides by access scope, not by which BFF forwarded the
  request, which is also why `apps/customer-portal/backend-v2`'s own transition guard has to carve
  staff out for itself (it applies the customer table unconditionally to every caller of its own
  endpoint, since it has no equivalent scope check) rather than relying on this being enforced
  twice consistently.
- **`reopened -> work_in_progress` (internal table) is this codebase's own addition, not in the
  legacy `SUPERUSER_STATE_TRANSITIONS` table at all** -- confirmed intentional rather than a
  porting gap: an agent treats a reopened case like a fresh open one and picks it back up into
  active work. `apps/csm-portal/backend`'s own `state.go` already carries this same addition.
- **A no-op re-PATCH (requested state equals the current one) is never treated as an illegal
  transition** -- neither table lists a state as its own legal next state, but setting a case to
  the state it's already in isn't a transition at all, just confirms the status quo; it's handled a
  few lines below as "no genuine change, don't publish or log it either."
- **A `before` fetch failure (or a case with no `State` of its own type) fails closed** -- "unable
  to verify the case's current state" rather than silently allowing an unverified transition
  through. This mirrors the conservative-on-failure posture the resolutionCode/cause/closeNotes
  requirement already established for the same kind of lookup failure.
- The refusal carries a machine-readable `case_invalid_state_transition` error code (the same
  `apierror.ValidationError.Code` convention change requests use -- see "Error types"), alongside a
  message naming both the current and requested state.

**Admin reopen of a closed case (`UpdateCaseRequest.AdminReopen`/`ReopenReason`)** is the one
caller-specific bypass of both tables above: neither table has an entry for `CaseStateClosed` (it
is otherwise terminal for every caller, same as a plain state value with no entry at all), so
`apps/csm-portal/backend`'s `CaseHandler.PatchCase` sets `AdminReopen: true` itself -- never
forwarded verbatim from a client's own request body, see `sanitizeAdminReopenAttrs` in that
component's `state.go` -- once its own `PermAdmin` check passes and the case's current state is
genuinely closed. `isValidCaseStateTransition`'s caller in `case_service.go` additionally requires
`isInternalCaller` AND that the caller's own client id is the configured CSM portal backend's
(`CaseService.csmPortalClientID`, the same identity `mayListDeletedAttachments` already trusts for
an equivalent admin-only override) -- `isInternalCaller` alone only separates WSO2 staff from an
external/customer caller, not an admin from any other internal caller, so without the client-id
check any internal user (direct M2M, or their own token resolved straight from `x-user-id-token`,
neither of which goes through the portal's `PermAdmin` gate at all) could set `AdminReopen`
themselves and reopen a closed case -- a real gap caught in review before merge. The same flag also skips
the SLA-engine (`ApplyCaseStateEffects`) and `case.status_changed` publish side effects a
reopen-from-closed must not trigger -- a closed case has no open clocks left to resume, and
watchers must not get an email for this. `ReopenReason` (optional free text, only meaningful
alongside `AdminReopen`) is persisted to `"case".reopen_reason` (migration 0292) but deliberately
never selected back by any read query -- write-only by design, not shown in any UI or API response.

## PATCH /cases/{id}: assignee, acknowledge, parent, and the combinable field bundle

Found live: assigning a case ("Assign to me") and acknowledging one both
400'd on this data source with a generic "Invalid request payload." (the
CSM/customer portal backend's own catch-all for any upstream 400) --
`AssigneeEmail` and `Acknowledge` were on `UpdateCase`'s unconditional
"only supported for the ServiceNow data source" rejection list even though
neither actually needs anything ServiceNow-specific: `work_item.
assigned_to_id` (migration 0039) and `work_item.acknowledged_by_user_id`
(migration 0021) are both real, direct columns, already read elsewhere
(`assignedUserId` search filter, `GetCaseByID`'s own `AssignedEngineer`).
Prompted by that bug report, this pass re-derived `UpdateCase`'s *entire*
field-combination contract from `sn_case_service.go`'s own UpdateCase --
the actual, currently-enforced source of truth for which fields may be
combined -- rather than re-guessing it, since the Postgres and ServiceNow
data sources must accept the same PATCH shapes.

**The exclusive/combinable split now mirrors ServiceNow's exactly**, down to
the variable names (`exclusiveCount`/`combinableCount` in both files' own
`UpdateCase`):
- **Exclusive** (at most one per request, and none may be combined with
  anything else, including each other): `state`/`severity`/`workState` (one
  of the three), `watchList`, `assigneeEmail`, `parentId`, `acknowledge`.
  `parentId` joins this group for the first time here -- it was previously
  rejected outright; `work_item.parent_id` (migration 0039) is the same
  self-reference `GetCaseByID`'s own `ParentCase` already reads the other
  direction, so `updateCaseParent`/`CaseRepository.UpdateCaseParent` wire it
  up the same way `updateCaseAssignee` does.
- **Combinable** (any subset, freely combined with each other, never with
  the exclusive group): `subject`, `description`, `deploymentId`,
  `deployedProductId`, `bestCaseFixEta`/`mostLikelyFixEta`/`worstCaseFixEta`,
  `relatedCaseId`, `autocloseHoldUntil`, `workaroundProvided` -- all newly wired up via
  `updateCaseFields`/`CaseRepository.UpdateCaseFields`, one dynamic
  `UPDATE ... SET` per table (`work_item` for most of these,
  `"case"` for `relatedCaseId` alone) built from exactly the non-nil pointers
  `req` carries. `UpdatedCase` only has an echo slot for the fix-ETA trio
  (see each field's own doc comment, "Present only when the update set X");
  every other field in this bundle follows ServiceNow's own "a plain field
  write only returns `{id, updatedOn, updatedBy}`" contract -- the caller
  re-reads via `GetCaseByID` to see the new value.
- **`resolutionCode`/`cause`/`closeNotes` are deliberately NOT in either
  group above.** `sn_case_service.go`'s own UpdateCase only allows them
  alongside a `state` transition, and only to `closed` or
  `solution_proposed` (`snResolutionStates`) -- so they ride inside the
  existing `state`/`severity`/`workState` branch's own `"case"` `UPDATE`
  (`updateCaseQuery`'s new `$5`/`$6`/`$7`), gated by the identical
  restriction, rather than living in the free-standing combinable bundle.
  `closeNotes` uses `COALESCE($7, close_notes)` rather than the other five
  columns' `''`-sentinel trick, since `""` is itself a meaningful value to
  write there (clearing existing notes), unlike an enum column where `''` is
  never valid anyway.
- **`issueType`/`engagementType`/`engagementPaymentType`/`catalogId`/
  `catalogItemId`/`variables` stay rejected**, for the mirror-image reason:
  `sn_case_service.go` only accepts them when `type` is also provided (a
  full type transfer) -- `"engagementType, engagementPaymentType, issueType,
  catalogId, catalogItemId, and variables are only allowed when type is also
  provided"`. Those companions ride only with a type transfer, which now has
  its own path (see "Case type transfer" below); sent without `type`, or to a
  build where that path is not wired, they are still refused. `addPublicComment`/`product`/
  `publicTicket` (the "Share Fix ETA" comment-posting side effect) remain
  rejected too. `autocloseHoldUntil` is **not** in this list: it was, on the
  belief that no column backed it, but every case-like extension table has
  `autoclosure_step`/`autoclosure_state_on` -- see "Auto-closure hold" below.

**A real pre-existing read-side bug found while building the write side**:
`GetCaseByID` cast `"case".resolution_code` straight into
`domain.CaseResolutionCode` with no translation at all
(`domain.CaseResolutionCode(*resolutionCode)`), but three of the sixteen
`case_resolution_code_enum` labels don't match their domain constant by
identity -- `CONSIDERED_FOR_ROADMAP_ALT`/`SOLVED_WORKAROUND_PROVIDED_ALT`
are ServiceNow's own duplicate picklist entries for a concept the Postgres
enum only has one canonical label for, and
`AbruptlyClosedDueToNonResponsiveness` is missing the enum's own
`_THROUGH_AUTO_CLOSURE` suffix. Every case resolved with that last code
rendered a `resolutionCode` value no `domain.CaseResolutionCode` constant
declares. `caseResolutionCodeToEnum`/`caseResolutionCodeFromEnum`
(`case_repo.go`, next to `caseSeverityToEnum`'s own identical-shaped fix)
hold the mapping both directions now, same "flag the mismatch explicitly
rather than guess" precedent as severity's own S0..S4 mapping.

**The SN-mirror-writeback pattern was extended to match**, so
`DATA_SOURCE=postgres-servicenow-dual-write` doesn't drift on these fields
either: `patchCaseAssignee`/`patchCaseAcknowledge`/`patchCaseParent`/
`patchCaseFieldsBundle` (`sn_case_service.go`) are bare ServiceNow PATCHes
with none of `UpdateCase`'s own enrichment reads or no-op detection --
exactly `patchCaseFields`/`patchCaseWatchList`'s own established shape,
reached through four new narrow interfaces
(`snAssigneePatcher`/`snAcknowledgePatcher`/`snParentPatcher`/
`snFieldsBundlePatcher`). The acknowledge mirror only fires when this call's
own claim actually succeeded (`!alreadyAcknowledged`) -- a repeat
`Acknowledge:true` against an already-acknowledged case changed nothing in
Postgres, so there's nothing new to mirror.

**`patchCaseFieldsBundle` mirrors only four of the nine combinable
fields.** `snUpdateCasePayload`'s own field comments say
`Title`/`Description`/`DeploymentID`/`DeployedProductID`/`RelatedCaseID`
are each "not yet available in the backing service" -- a first version of
this mirror sent them anyway (Subject onto the payload's `Title`,
`DeploymentID`/`DeployedProductID`/`RelatedCaseID` converted to sysids),
which a CodeRabbit review on PR #1986 caught: sending a field the backing
service doesn't implement either gets silently ignored or fails the whole
PATCH, neither of which leaves ServiceNow any better synced than not
mirroring it. Only `BestCaseFixEta`/`MostLikelyFixEta`/`WorstCaseFixEta`/
`WorkaroundProvided` are confirmed available (their own doc comments say
so) and actually forwarded; the function returns `nil` without a PATCH
call at all when a request sets none of those four, rather than sending an
empty no-op. All nine fields still write to Postgres via
`CaseRepository.UpdateCaseFields` regardless -- this only narrows what the
*ServiceNow mirror* attempts. The `sn_writeback_failures` payload for this
branch (`updateCaseFields`'s own `Dispatch` call) records the actual values
of those same four fields, not a fixed field-name placeholder, so a failed
mirror can actually be replayed by hand.

**`resolutionCode`/`cause`/`closeNotes`'s state-gating check runs before
the branch dispatch, not after.** The same CodeRabbit review caught that
neither `exclusiveCount` nor `combinableCount` counts these three fields at
all, so a request like `{assigneeEmail, resolutionCode}` or `{subject,
closeNotes}` used to sail past the mutual-exclusion check, get dispatched
to `updateCaseAssignee`/`updateCaseFields`, and return 200 with the
resolution fields silently ignored -- never validated, never written. The
check now runs immediately after the `exclusiveCount`/`combinableCount`
validation and before any branch (`WatchList`/`AssigneeEmail`/`ParentID`/
`Acknowledge`/the combinable bundle) gets a chance to return early.

## Case type transfer (`PATCH /cases/{id}` with `type`)

The CSM portal's "Change case type" sends `{type, ...companions}` and used to fail
on every case on the `postgres` and `postgres-servicenow-dual-write` data sources:
`caseService.UpdateCase` refused any `type` ("... are only supported for the
ServiceNow data source"), because only `snCaseService` could transfer one, and the
portal showed only its generic "Could not change the case type." Code:
`case_type_transfer_service.go` (`caseService.transferCaseType`, wired by
`service.WithCaseTypeTransfer` in `routes.go`) and
`repository/case_type_transfer_repo.go` (`TransferCaseType`). Without the wiring the
old refusal still applies; `DATA_SOURCE=servicenow` is unchanged.

- **Internal callers only** (`RequireInternalCaller`, 403 otherwise). ServiceNow decides
  this by the roles it holds; here there is no such layer, and a customer's session must
  not be able to re-type a case through whatever PATCH the customer portal forwards.
- **One transaction, ServiceNow asked inside it.** The Postgres statements run first, the
  dual-write service's remote step (`snMirror.UpdateCase`, which validates and PATCHes
  ServiceNow) runs after them and before the commit. ServiceNow refusing rolls Postgres
  back; a Postgres failure (a missing row, a constraint) is found before ServiceNow is
  asked. Only a failed COMMIT after ServiceNow succeeded leaves the two stores apart; it
  is logged at ERROR with the case id and the next sync of the case corrects Postgres.
  This is the opposite order from the Postgres-first, asynchronously mirrored updates on
  purpose: a transfer has no "stale field, retry later" form, and ServiceNow's own
  validation (catalog item, missing answers) is something the engineer must see.
  The state ServiceNow reports afterwards is written to the new row.
- **A write picks its extension table from the row that exists, not from `work_item.type`.**
  `work_item.type` and the extension row disagree on some synced rows (a `CASE` work item whose
  only row is a service request's, and the reverse -- see the data caveats under the search
  notes). Every read COALESCEs the state across all five tables and shows such a ticket, while
  `UpdateCase` used to pick its `UPDATE` target from `work_item.type` alone, update zero rows of
  the wrong table and answer 404 "case not found" for a service request the same caller had
  just read (confirmed on pre-prod). `UpdateCase`, `setAutocloseHoldTx` and `TransferCaseType`
  now resolve the type through `readCaseLikeType` (`caseLikeRowTypeColumn`: `"case"`, then the
  `caseLikeJoins` tables in the order the COALESCE reads them, falling back to `work_item.type`
  when there is no row at all, so an id with no case-like row is still a 404). A disagreement
  is logged at WARN with the work item id and never corrected: `work_item.type` is the sync's.
  For the transfer this is what makes it carry the state and delete the old row of such a
  ticket instead of leaving two rows (or dying on `service_request`'s primary key when the
  target is the type its row already has -- that is now the ordinary "already of type"
  refusal). `case_update_dispatch_integration_test.go` seeds both shapes.
- **What a transfer does to the rows.** `work_item.type` moves; the extension row of the
  old type is deleted and one of the new type inserted with what every case-like row has in
  common (state, work state, close notes, cause, resolution code, closed by/on, resolved on,
  auto-closure step/time). The four state enums share one label set and the four cause enums
  another, so the copy goes through text. What is type-specific is dropped or supplied: the
  severity and issue type of a `"case"`, the type and payment type of an engagement. The
  number, id, project, deployment, watchers, tags, comments, attachments and time cards live
  on `work_item` and stay. **Only the ticket being converted changes**: tickets that name it as
  their related case, its child cases, its change requests and the ticket it relates to are not
  converted and not touched. The related-case link needed a migration for that to hold:
  `"case".related_case_id` was a foreign key into `"case"` with `ON DELETE SET NULL` and was read
  through a `"case"` join, so replacing the converted ticket's `"case"` row would have cleared the
  link on every other ticket pointing at it (about 2.5% of cases carry one on staging) and, in
  dual-write, left ServiceNow holding a link Postgres could no longer store.
  `0211_case_related_case_references_work_item.sql` points it at `work_item(id)` (same
  `ON DELETE SET NULL`; found by what it references, `NOT VALID` then validated, idempotent), the
  two case reads (`GetCaseByID`, the list search) read the related ticket straight from
  `work_item` (so it shows as an engagement once converted), and `UpdateCaseFields` checks that a
  `relatedCaseId` is a case-like ticket (the key now accepts any work item). Until 0211 is applied
  the transfer notices the old key (`pg_constraint`) and refuses a ticket others relate to, with a
  409 naming them, before ServiceNow is asked anything; with 0211 it goes through. The converted
  ticket's OWN outgoing related link is not carried (an engagement has no column for it, as a
  native one never has; ServiceNow keeps it).
- **Incident (S0-S3) and Query (S4) are both a `"case"`.** Postgres has no separate type;
  severity decides which one ServiceNow makes. Both directions are tested for both. S4 has
  two consequences: time cards (the same LOW/S4 line `UpdateCase` applies on a severity
  change: moving an S4 case out of `"case"`, or any case into S4, re-marks them via
  `recomputeTimeCardsBillable`, in a savepoint inside the transfer) and SLA clocks (moving
  INTO `"case"` calls `ReviseCaseClocks` with the new severity, a Query only gets the
  response clock; moving OUT calls it with no severity, which cancels the CSM clocks).
- **Validation is the ServiceNow service's, restated** (`validateCaseTypeTransfer`): type
  aliases resolved first; nothing else rides along but the transfer's own companions;
  `case` needs severity AND issue type, `engagement` needs both engagement fields,
  `service_request` needs a catalog, a catalog item and at least one answer (the answers are
  not stored on plain Postgres, as on create), `security_report_analysis` takes none.
  `announcement` and the `hosting_*` types are never a source or a target; the same type is
  refused.
- **Attachments needed a migration.** `case_attachment.case_id` referenced `"case"(id)` with
  no cascade (the constraint is `case_attachment_case_id_fkey` where created by 0106 and
  `case_attachments_case_id_fkey` where renamed from the plural table), so an attachment
  pinned its `"case"` row and a case with one could not be moved: replacing the row was
  refused. Moving to Security Report Analysis needs an attachment, so every such transfer was
  affected. `0210_case_attachment_references_work_item.sql` points it at `work_item(id)`
  (found by what it references, `NOT VALID` then validated, idempotent). Until it is applied
  a transfer of a case with attachments answers a 409 and changes nothing. **Deploy the
  entity-service build first and apply the migrations after it**: the build is safe without them
  (0210: a case with attachments gets a 409; 0211: a ticket others relate to gets a 409), but 0210
  without the build leaves a window with no owner-type check, and 0211 without the build leaves
  the old build reading the link through `"case"`. The old key was
  also the only thing keeping an attachment off every other kind of work item (the announcement
  tables' row-level security relies on an announcement never owning one). That insert rule
  went with the old insert paths, which are gone (see "Attachment files held by the portal
  backends"): nothing writes `case_attachment` any more, so the rows that remain are only moved
  with their ticket.
- **A slow or failing ServiceNow call does not decide the outcome by guessing.** The call is
  bounded so about 20 s of the request's deadline remain afterwards. A refusal (400/401/403/
  404/409 from the integration service) is final and rolls back. Anything else (a deadline, a
  dropped connection, a 5xx) does not say whether ServiceNow applied the transfer, so the
  service asks ServiceNow for the case, on a context detached from the request's cancellation
  (the request may be what just ran out of time) with its own 10 s bound: if ServiceNow already
  holds the new type the transfer completes in Postgres, otherwise it rolls back and the
  original error is returned. This removes the worst outcome, a case that is one type in
  ServiceNow and another in the portal because of a timeout. The transaction (and a row lock on
  that one work item) stays open for the length of the ServiceNow call.
- **After the commit, best-effort, never undoing it:** an activity entry ("Type: Case ->
  Engagement") and the SLA clocks above. **`case.type_changed` (`publishCaseTypeChanged`) now
  also publishes here, but only when `"case"` is the previous or the new type** (`result.Type ==
  "case"` or `result.PreviousType == "case"`) — a transfer between two non-`"case"` types (e.g.
  `service_request` straight to `engagement`) still publishes nothing, so
  `csm-notification-service`'s own `Engine.ReviseClocks` never hears about those. This stayed
  undocumented here after it was added; see that repo's own `CLAUDE.md`, "SLA breach-alerting
  engine", for what it's actually for — keeping a clock's Redis-held `CaseType`/`EngagementType`
  current after a transfer (confirmed live, not hypothetical: entity-service's clock
  re-evaluation has no `case_type` gate at creation time's own `slaClockEligibleCreateTypes`
  does, so a case's clock can survive a transfer into an engagement and keep running under
  stale metadata without this). A GitHub-linked service request still gets the one "record
  created" notice its insert trigger always sends.
- **`GetCaseByID` now returns `engagementType` too** (fixed; previously a known gap, not caused
  by the transfer itself) — it used to select only the list search's own `eng.type` and leave
  the detail read's `CaseView.EngagementType` nil, so anything keyed on it from the detail read
  (the Migration reminder wording of "Request update") saw nothing for native and transferred
  Migration tickets alike, even though the stored type and payment type were always correct.
  `GetCaseByID` now joins `eng.type::TEXT` the same way `SearchCases` already did and lower-cases
  it into `CaseView.EngagementType` identically (`"migration"`, not the raw `MIGRATION` enum
  label) — `customer-portal`'s backend-v2 already maps that lowercase value through its own
  `caseEngagementTypeRef` into a human `{id: "1", label: "Migration"}`, so no change was needed
  on that side, only here.
- Tests: `case_type_transfer_service_test.go` (validation rules, internal-only, ServiceNow
  inside the transaction and its refusal leaving nothing, ambiguous ServiceNow failures, SLA per
  direction), `case_type_transfer_repo_integration_test.go` (real Postgres as a non-superuser,
  run with `CASE_STATS_TEST_DSN`; every source type to every target, Incident and Query, carried
  columns, billable flag, attachments, remote state, rollback) and
  `case_type_transfer_production_integration_test.go` (another ticket's related link, linked
  change requests / child cases / watchers / tags / comments untouched, a ticket with thousands
  of comments and time cards, a transferred Migration ticket through its normal life).

## Auto-closure hold (`autocloseHoldUntil`) on the Postgres data sources

`PATCH /cases/{id} {autocloseHoldUntil}` is the CSM portal's "Hold auto-closure"
action. It used to 400 on `postgres` and `postgres-servicenow-dual-write` ("only
supported for the ServiceNow data source", the portal showing only "Could not
hold auto-closure."), because the Postgres service listed it among fields with
"no backing column". That was wrong: `"case"`, `service_request`, `engagement`
and `security_report_analysis` all carry `autoclosure_step VARCHAR(50)` and
`autoclosure_state_on TIMESTAMPTZ` (migrations 0023/0024), the very columns
csm-sync-service fills from ServiceNow's `u_autoclosure_step` /
`u_autoclosure_state_time` (staging holds `DEFAULT`, `FIRST_COMMENT`, `ON_HOLD`,
`SECOND_COMMENT`; the `ON_HOLD` rows carry midnight-UTC dates). `announcement`
has neither column, so a hold on one is a 400, never a silent no-op.

- **Write** (`setAutocloseHoldTx`, called from `updateCaseFieldsTx`, same
  transaction as the other plain fields): `autoclosure_step = 'ON_HOLD'` and
  `autoclosure_state_on` = the UTC calendar day at midnight, on whichever
  extension table owns the row. The hold has day granularity, and midnight UTC is
  what the ServiceNow mirror sends (`formatSNDateOnly`) and what the sync reads
  back, so the two stores never disagree about the day.
- **The date contract: the day is the UTC date of `autocloseHoldUntil`, so a
  client sends the chosen day at 00:00 UTC.** The CSM portal used to send the end
  of the picked local day converted to UTC, which is the *next* UTC day for anyone
  west of UTC: 23:59 on 22 Oct in New York is 03:59 on 23 Oct UTC, so the hold
  landed on 23 Oct (a day late), on the ServiceNow data source too, since July.
  East of UTC it was harmless (23:59 on 22 Oct in Colombo is 18:29 on 22 Oct UTC).
  The portal now sends `2026-10-22T00:00:00.000Z`, and reads the stored day back
  with the UTC date. This service keeps taking the UTC date, so a deployed older
  portal behaves exactly as before: nothing here changes with deploy order.
- **It is a plain combinable field**, counted in `combinableCount`, so it obeys
  the same "never with an exclusive field" rule as `subject`.
- **Mirror (dual-write)**: `patchCaseFieldsBundle` forwards it as
  `autocloseHoldUntil` (date only) and the `sn_writeback_failures` replay payload
  records it. This is the write that decides anything: ServiceNow's own flow is
  what closes -- or doesn't close -- the case, so a hold stored only in Postgres
  would stop nothing. The next sync brings ServiceNow's own step/time back.
- **Read**: `GetCaseByID` returns `autoclosureStep` / `autoclosureStateTime` from
  `caseLikeAutoclosureStepColumn` / `caseLikeAutoclosureStateOnColumn`, as the
  ServiceNow data source always did. A case with no step omits both. **This puts
  `FIRST_COMMENT` / `SECOND_COMMENT` on about 5,800 staging cases that showed
  nothing before**; only `ON_HOLD` is a hold, and the CSM webapp's chip and dialog
  prefill key on `ON_HOLD` for that reason.
- Not done: the case *search* views carry no auto-closure fields on any data
  source, and nothing here releases a hold early or moves a case between the
  other steps (the raw step stays unsettable by design).
- Tests: `case_repo_autoclose_hold_integration_test.go` (real Postgres, run as a
  non-superuser so row-level security is in force; `CASE_STATS_TEST_DSN`),
  `TestCaseService_UpdateCase_AcceptsAutocloseHold` / `_AutocloseHoldIsMirroredToServiceNow`,
  `TestSNCaseService_PatchCaseFieldsBundle_*`, and
  `TestCaseService_UpdateCase_AutocloseHoldReachesServiceNowOverHTTP`, which runs
  the real production chain (case service, writeback dispatcher, a real
  `snCaseService` mirror) against a fake ServiceNow server and asserts the PATCH
  it receives: the case's sysid, only `autocloseHoldUntil` as a date, the caller's
  token forwarded.

## Case auto-closure (reminders and automatic closure)

Tickets that sit in **Awaiting Info** or **Solution Proposed** with no activity are reminded twice and
then closed. This is native to this service (Postgres only): nothing in it reads or writes ServiceNow,
and it replaces ServiceNow's "Auto Close Resolved Cases" flow rather than mirroring it. It is switched on by the scheduler (`AUTOCLOSURE_ENABLED`); `AUTOCLOSURE_SYSTEM_USER_EMAIL` is **optional**. It needs a Postgres data source (`postgres` or `postgres-servicenow-dual-write`, where the case writes are mirrored to ServiceNow like any other). The two routes are always registered; where the feature cannot run (`DATA_SOURCE=servicenow`) they answer an explicit `503` naming the reason, so an enabled scheduler fails with that sentence in its alert instead of a bare 404. See "Dual-write rollout" below. It is driven
by `operations/csm-scheduled-tasks`'s `case_autoclosure` task (see that component's CLAUDE.md).

| Env var | Meaning |
|---|---|
| `AUTOCLOSURE_SYSTEM_USER_EMAIL` | Optional. The `"user"` row (type `SYSTEM`) the reminder and closure comments are written as and `closed_by` is stamped with. **Empty (the normal case): the workflow acts as the system itself, shown as "System user"**: comments are authored "System user", the activity entry and the Pending Verification card's "Added by" say "System user", and `closed_by_user_id` stays empty (no user row exists to point at) |

**Who is eligible** (one SQL predicate, `autoclosureBaseCTE` + `autoclosureNoOpenChild` in
`autoclosure_repo.go`, used by both the listing and the per-ticket re-check): a `"case"` (Query and
Incident are both a `"case"`) or a `security_report_analysis` in `AWAITING_INFO` / `SOLUTION_PROPOSED`,
with `autoclose_enabled` (migration 0249, default true), **no parent** (a child never has a workflow of
its own), and **no open child** (case-like children not closed; change-request children not
closed/canceled/rolled back). Who created the ticket does not matter, only its state. Engagements,
service requests and announcements take no part.

**The workflow position** is the existing `autoclosure_step` / `autoclosure_state_on` columns
(migrations 0023/0024; the sync used to fill them, so existing `FIRST_COMMENT` / `SECOND_COMMENT` /
`ON_HOLD` values simply continue). Stages, each one ticket and one step per run:

| Stage | Due when | Does |
|---|---|---|
| `release_hold` | step `ON_HOLD` and the held day is over | step `DEFAULT`, clock = now. Nothing posted |
| `first_reminder` | step none/`DEFAULT`, interval elapsed since the reference time | comment, step `FIRST_COMMENT`, clock = now |
| `second_reminder` | step `FIRST_COMMENT`, interval since the clock | comment, step `SECOND_COMMENT`, clock = now |
| `close` | step `SECOND_COMMENT`, interval since the clock | close, then closure comment |

The interval is **7 calendar days** for each stage (`intervalDays`; the support desk runs 24/7/365, so
business days are deliberately not modelled).

**First-reminder reference time.** Solution Proposed: the later of `resolved_on` and the activity entry
for entering the state. Awaiting Info: the later of the last **customer-visible comment by an INTERNAL user**
(never a work note, never the system user's own reminders, never a customer) and entering the state. A
ticket whose step is `DEFAULT` also waits the interval from the reset, so a ticket coming back from a hold
or from the customer gets a fresh clock rather than an instant reminder. Fallback: `work_item.updated_on`.

**Hold** keeps the existing contract (`PATCH autocloseHoldUntil`, "Auto-closure hold" above): step `ON_HOLD`
with the last protected UTC day in `autoclosure_state_on`. A hold suspends **everything** (no reminders,
no closure): `ON_HOLD` matches no stage. It ends when that day is over (`state_on + 1 day <= now`); the
ticket then restarts at `DEFAULT` with a fresh clock, so a ticket that was overdue during the hold is
**not** reminded the moment the hold ends.

**Reset trigger** (`autoclosure_reset`, migration 0249, `BEFORE UPDATE OF state` on `"case"` and
`security_report_analysis`): on **any** change of state, a parent ticket restarts the workflow (step `DEFAULT`,
clock = now) when the new state is `WAITING_ON_WSO2` or `REOPENED`, or is `AWAITING_INFO` / `SOLUTION_PROPOSED`
(entering a waiting state from anywhere, Work in Progress included, is a new request to the customer and must not
inherit an old clock). **One exception: a ticket on hold keeps its hold when it enters Awaiting Info or Solution
Proposed** (the customer asked for it not to be closed; swapping between the two waiting states does not cancel
that); Waiting on WSO2 and Reopened, which a customer reply causes, still end a hold. A trigger so every writer
(portal, API, sync) restarts the workflow identically. A customer reply moves a waiting ticket to Waiting on WSO2
through the existing customer-reply rule, which fires it.

**Routes** (internal callers only, `internalOnly`): `POST /autoclosure/candidates` lists what is due, oldest
reference time first, optionally capped by `dailyLimit`; `POST /autoclosure/cases/{id}/advance` performs one
stage on one ticket.

**`Advance` is idempotent and race-safe**: it re-runs the listing predicate for that one ticket (a stale
list is harmless), then **claims** the step with a compare-and-set on `(step, state_on, state)`
(`ClaimStep`); a run that loses the claim posts nothing. Only then does it act. If the action fails the
claim is restored (`RestoreStep`) so the next run retries, rather than leaving a ticket marked reminded that
never was. Every outcome writes a `case_autoclosure_event` audit row.

**Closing.** The close goes through the ordinary `caseService.UpdateCase`, as the system user, so events,
SLA effects, the activity entry and `closed_by_user_id`/`closed_on` are exactly those of a manual close.
Awaiting Info tickets get resolution code `ABRUPTLY_CLOSED_DUE_TO_NON_RESPONSIVENESS_THROUGH_AUTO_CLOSURE` (which
keeps them out of the KB process); Solution Proposed tickets keep the resolution they were proposed with and
never get that code. `close_notes` is the closure comment. The closure comment is written **after** the
close (a comment first and a refused close would leave "this case is closed" on a case that is not); a
failure of just the comment is logged and does not undo the close. A refused close (for example an open
child appeared since the listing) is rolled back and retried next run.

**Pending Verification.** A case the workflow closes is queued for the customer's own verification (the
Pending Verification feature: `pending_verification`, reason `AUTO_CLOSED`, `previous_status` = the state it was
closed from), so a case closed for inactivity does not silently disappear from their view. `queueForVerification`
runs after the close and never fails it. It follows the rules `pendingVerificationService.CreatePendingVerification`
enforces, but writes through `PendingVerificationRepository` as the system user, because that service needs an
end-user token for "added by" and the workflow has none (this closes the "no machine-to-machine path" gap noted
for that feature):
- **Cases only**: a security report analysis is closed but never queued.
- The project must have `verification_enabled` on; otherwise nothing is queued, quietly.
- One unverified entry per case: an existing entry (`ConflictError`) counts as done.
- Wired in `routes.go` with `WithPendingVerificationQueue`; without it (no feature) the close is unchanged.
- The audit row's `detail` says "queued for customer verification" (or why not, when something failed).
- **"Added by" is the system user's display name** (the `user.name`, e.g. "Support Team (auto-closure)"), not its email: the customer portal prints the stored value as it is. It falls back to the email if the name cannot be read.
- **A short `note`** explains the close on the customer's card ("Automatically closed: no response to our request for information after two reminders." / "...to the proposed solution after two reminders.").

**The one transition exemption.** No staff table lists Awaiting Info -> Closed (staff go through Waiting on
WSO2). `UpdateCase` allows it only when the context carries `withAutoclosureActor` (`autoclosure_context.go`),
which is unexported and set only by the workflow, and only for a close out of those two waiting states; it also
attributes the close to the system user. No HTTP request can ask for it.

**Daily limit.** `dailyLimit` is per UTC day across `first_reminder`, `second_reminder` and `close` (hold
releases send nothing and are exempt). What the audit table says today's `ADVANCED` events already are is
subtracted, so the three stages share one budget and a run the engine retries the same day cannot exceed it.
Oldest-first ordering means a backlog never starves the longest-waiting ticket. The limit is applied when
listing **and again in `Advance`, right before the claim** (`AutoclosureAdvanceRequest.DailyLimit`), so two
overlapping runs cannot both spend the same remaining budget. Residual: a ticket already in flight in each
concurrent run when the budget runs out can still complete, so the overshoot is at most one ticket per concurrent run.

**Dry run.** `AutoclosureAdvanceRequest.DryRun` runs the whole decision (still due? within the limit?), records a
`DRY_RUN` audit row and answers outcome `dry_run`; it posts nothing, claims nothing, closes nothing and queues
nothing. `DRY_RUN` rows are not counted by the daily limit. The scheduled task sets it from `AUTOCLOSURE_DRY_RUN`
and forces it for a `TRYOUT_TASK` of this task. A dry run claims nothing, so it can only preview what is due *now* (first reminders for tickets at `DEFAULT`, and later stages only for tickets already carrying a step); a clean dry run on a fresh backlog is therefore **not** sign-off on the close stage.

**A ticket that keeps failing is left out for a while.** A ticket with 3 `FAILED` events for the same stage in the
last 7 days (`autoclosureMaxFailures`, `autoclosureFailureWindowDays`) is dropped from the listing and the
per-ticket re-check, so one permanently bad ticket (a refused close, for example) does not raise the same alert on
every run. `FAILED` is the default: an error nobody has classified (a constraint violation, a wrapped internal error) repeats every run and must end up quarantined. Only errors that say nothing about the ticket are `FAILED_TRANSIENT`, which the cap ignores (a cancelled request or deadline, an unavailable dependency, a network or dropped-connection error, a database connection / resource / shutdown error), so a short outage cannot hide healthy tickets for a week. The listing returns the count it left out as `quarantined` (the scheduled task reports it in its run summary) and logs it. The rows age out of the window by themselves.

**Failure and crash handling.** A step is claimed before the action. If the action fails, or the request is
cancelled or times out, the claim is restored and the audit row written on a **detached context with its own 15 s
bound** (`cleanupContext`), so a client that gave up cannot leave the ticket marked reminded with no comment. The one
window this cannot close is a hard process kill between the claim and the comment: the ticket is then marked
reminded without having been. It is rare, visible in the audit table (no `ADVANCED` row for the new step), and a
sweep that re-opens such tickets is the follow-up if it is ever seen.

**Data source and the ServiceNow mirror.** The workflow acts through the deployment's normal case service (`activeCaseSvc`), so its comments, state change and close follow the data source like every other case write: Postgres only on `DATA_SOURCE=postgres`; on `postgres-servicenow-dual-write`, Postgres first with the asynchronous, best-effort ServiceNow mirror (a failed mirror is recorded in `sn_writeback_failures` for replay and never fails or repeats a stage). Its own position (`autoclosure_step` / `autoclosure_state_on`) and the audit table are Postgres-only: ServiceNow has no field that mirror accepts for them. Verified by `TestAutoclosureIntegration_DualWrite*` (dual-write case service wired in):
- A close carries `resolutionCode`, `cause` (Unknown when the ticket has none) and `closeNotes`, which the dual-write validation requires of an internal caller; a Solution Proposed ticket with no stored resolution code is refused by it (`FAILED`, quarantined after 3).
- The mirrored close and comments reach ServiceNow as the integration's own M2M user (the scheduled task has no user token), not as the system user; the Postgres rows carry the system user.
- A failing mirror neither fails the stage nor lets it repeat: the retry is `skipped`.
- Dry run never reaches the case service, so it is honoured in this mode.
Needs a decision from the team before enabling under dual-write (not verifiable from this repository): how ServiceNow's own auto-close flow is switched off per state, so both do not act on one ticket (suggest Solution Proposed first); whether ServiceNow accepts the mirrored Awaiting Info -> Closed move (a refusal lands in `sn_writeback_failures`, Postgres stays closed); and whether csm-sync-service writes `u_autoclosure_step` / `u_autoclosure_state_time` back over a claimed step.

**Comment text** lives in `autoclosureDefaultTemplates` (`awaiting_info.` / `solution_proposed.` x
`first_reminder` / `second_reminder` / `closure`). A caller may send overrides by key in `templates`; the
scheduled task reads them from `AUTOCLOSURE_TEMPLATES`, so wording changes need no deploy of this service.
The defaults and any override are **HTML**: comments are rendered as HTML where customers read them, so plain
line breaks would collapse into one paragraph. Each default is a `<p>` per paragraph with `<br/>` inside the
sign-off, opens with `Dear Customer,`, is signed `Kind regards,<br/>Customer Success Team`, and the two closure texts end their body with "Thank you
for contacting us." No default may say "Support Team". An override is posted verbatim, never
transformed, so it must carry its own tags.
Closing keeps the case's existing close notes when it has any (as the legacy process did, which never wrote its
message there), and only when there are none does it set the plain-text form of the closure wording
(`autoclosurePlainText`: any `<br>` to a newline, the end of a list item to a newline, the end of any other block element such as `p`/`div`/`ul` to a blank line, other tags dropped, entities left as they are), because closing an
internal-caller case in dual-write requires non-empty close notes. The closure message itself is the
customer-visible HTML comment posted after the close.

**Decisions worth knowing.**
- A ticket moves at most one stage per run, and an advance changes its step and clock, so it is no candidate
  for the next stage until a full interval has passed.
- Child tickets are never reminded or closed by the workflow, even one carrying a stale step.
- A non-closed child blocks every stage, re-checked on every advance and again by `UpdateCase` itself.
- `autoclose_enabled` has no UI yet; set it in SQL to exclude a ticket.
- Migration 0249 is idempotent (re-runnable). Upstream numbering moves fast: re-check it is still the next free number against the target branch before merging.

Run the two database test packages one at a time (`go test -p 1 ./internal/repository/ ./internal/service/ -run Autoclosure`): the daily-limit audit count is database-wide and the service tests write audit rows too.

Tests: `autoclosure_repo_integration_test.go` (repository: selection matrix, claim exclusivity, reset trigger,
audit count; `CASE_STATS_TEST_DSN`), `autoclosure_integration_test.go` (service end to end over the real case
service, lifecycle through to the closed row; `ENTITY_TEST_DATABASE_URL`; run as `csm_app` so row-level
security is in force), `autoclosure_service_test.go` / `autoclosure_close_test.go` (units).

## Change requests

Tests: `entity-service/docs/specs/change-request-tests.md` maps change request scenarios to Go and Playwright tests, lists Vitest coverage, and says how to list and run them.

`change_request` (migration 0043) is a shared-PK extension of `work_item`,
same pattern as `"case"` (`change_request.id` IS `work_item.id`). `SearchChangeRequests`,
`AggregateChangeRequests`, `GetChangeRequest`, and `PatchChangeRequest` are
wired up to it (`change_request_repo.go`/`change_request_service.go`).
`changeRequestService.SearchChangeRequests` validates `req.SortBy` against
the same `validChangeRequestSortField`/`validChangeRequestSortOrder` maps
`sn_change_request_service.go` already used, so an unrecognized `sortBy`
value is a 400 on both data sources instead of silently falling back to
`created_on DESC` only on Postgres.

### Tags

A change request's tags are the case's tags, on its own work item: the same
`work_item_tag` / `tag` rows (migration 0026; `work_item_tag.sn_sys_id` from
0135), read by the same helper and written by the same functions. Nothing
change-request-specific was added beyond the field on the read model:

- **Read**: `GetChangeRequestByID` fills `ChangeRequest.Tags` through
  `fetchCaseTags` (case_repo.go, the case detail's own `work_item_tag JOIN tag
  ... ORDER BY t.name`), so the detail and the PATCH receipt carry `tags`:
  an array (empty when none) for an Unrestricted (staff) caller, best-effort
  like the case read (a lookup failure is logged and leaves it null). **For a
  restricted caller -- a customer, or staff who also hold a customer record --
  it is null**: tags are internal bookkeeping and never reach a customer. The
  line is `crViewer`'s, the same the visibility rule draws, so it holds on the
  entity read itself, not only in the customer portal's BFF (whose typed DTO
  drops the key anyway: `TestMapChangeRequestDetails_ExposesOnlyTheCustomerFields`
  pins that a `tags` key from this service never reaches the customer). The
  ServiceNow data source leaves it null (nothing reads tags there).
- **Write**: `CaseRepository.AddCaseTag` / `RemoveCaseTag` / `SearchTags`
  (`POST /cases/{id}/tags`, `DELETE /cases/{id}/tags/{tagId}`, `POST
  /tags/search`) take a work item id and accept a change request's -- they
  always did (`AddCaseTag` inserts for whatever `work_item` the id names; the
  `"patch"` severity side effect reads `"case"` and finds no row). The CSM
  portal tags a change request through exactly these routes, under the BFF's
  existing `PermWrite` / `PermView`. `rejectHiddenChangeRequest` still guards
  both writes: a customer who may not see the change request gets 404.
- **Never mirrored to the previous system.** On the dual-write data source the
  case path mirrors a tag change (`"case_tag"` add / remove writebacks, see
  "Case tags" above). That dispatch is gated on
  `CaseRepository.IsCaseLikeWorkItem` (`readCaseLikeType`: one of the five
  case-like types) by `caseService.tagMirrorApplies`: for a change request
  nothing is dispatched -- no mirror call, no `sn_writeback_failures` row, and
  `RemoveCaseTag` skips the `sn_sys_id` lookup the mirror feeds. The gate fails
  closed (a type lookup error means no mirror, logged). A case's mirror is
  unchanged. `TestCaseService_AddCaseTag_ChangeRequestIsNotMirrored` /
  `..._RemoveCaseTag_ChangeRequestIsNotMirrored`.
- **Migrated rows.** The sync writes `tag` / `work_item_tag` rows with
  sys_id-derived ids, `created_by` `sn-sync` / `system` and nothing else
  (`sn_sys_id` set or NULL); nothing here reads anything only a portal-written
  row has. `TestChangeRequestTagsIntegration_*` (CHANGE_REQUEST_TEST_DSN, run
  as a superuser and as `csm_app`) seed exactly that shape on a CHG-numbered
  change request with an unlabeled stage and UPPER_SNAKE approver states, and
  assert the detail returns those tags, a native add lands beside them, a
  migrated tag (with and without `sn_sys_id`) is removed, and customers never
  see or reach them. Note for the sync's owner: its `label_entry.yaml` mapping
  filters `table=sn_customerservice_case`, so change request labels of the
  previous system are not migrated today; widening that filter (and the
  `work_item_id` resolution) to `change_request` is what it would take.

### The approval tables are the sync layer's (state, not status)

`approval_stage` and `approval_stage_approver` mirror ServiceNow's
`sysapproval_group` / `sysapproval_approver` and are defined by csm-sync-service
(migrations 0089 and 0138, mirrored into this folder). **This service adds nothing
further to them and renames nothing.** The one column it did add to the sync-owned
`approval_stage` (`checkpoint_label`, migration 0179: the stage's name, NULL on a
synced stage, which then falls back to the stage's position) predates this rule; it
is kept as it stands until the ServiceNow table that defines approval stages /
checkpoints is reconciled with it, and nothing further is added. The approver's
standing is the column **`approval_stage_approver.state`** (renamed from `status`
by 0138), stored UPPER_SNAKE_CASE: `REQUESTED`, `APPROVED`, `REJECTED`, `NOT_REQUESTED`,
`NOT_REQUIRED`, `CANCELLED`, `NOT_ENTITLED`. Every statement below that says an
approver row is "requested" / "approved" / "rejected" / "cancelled" means that value
of `state` (the request-level decision a client sends stays lowercase,
`"approved"` / `"rejected"`; the repository writes it uppercased). The read model
(`normalizeChangeRequestApprovalStatus`) passes the stored value through and only
upper-cases a lowercase raw ServiceNow value, so it never double-converts; the BFFs
and webapps compare it case-insensitively against the same UPPER_SNAKE set.
`approval_stage.raw_status` is the raw ServiceNow `approval` passthrough and stays
lowercase.

### Approval flow by change type (current behaviour)

> **This section is the current contract and supersedes the Assess/Authorize/
> "Move to Assess" history further down wherever they differ** (that history
> is kept for the reasoning behind individual mechanisms). Code:
> `change_request_approval_flow.go` plus `patchChangeRequestTx` /
> `DecideChangeRequestApproval` in `change_request_repo.go`; migration
> `0188_change_request_approval_groups.sql`.

**A change request is created with exactly one of three types** — `standard`,
`normal`, `emergency` (ServiceNow's own "What type of change is required?":
Normal "requires one or more approvals", Standard "does not require approval",
Emergency "must be implemented as soon as possible"). `type` is **required** on
create: `repository.ValidateCreateChangeRequestType` is applied by both
Postgres creates, the ServiceNow-first (dual-write) path *before* ServiceNow is
called, the pure ServiceNow service, and the csm-portal BFF. `azure`/`infra`/…
still exist on synced legacy rows and read back fine but cannot be chosen at
create. **The type is locked by state, like the Customer Project and the two boxes** (rule 2b of
"Customer requirements lock", `checkChangeTypeEdit`): free while the change is New (a NULL state counts
as New), and from Request Approval on a PATCH naming a different type is a 400 `type can no longer be
changed: the change type decides the approval flow, which is fixed once approval has been requested
(current state: <state>). Cancel this change request and clone it to use another type.` in EVERY later
state, while resending the stored type (a whole-form PATCH) is an accepted no-op. It used to be the COUNT
of approval stages that locked it, which a Standard change never has (Request Approval writes no stage), so
a Standard change could be re-typed after Request Approval; the stage-count check stays as a second line for a REAL
change of type (`the change type cannot be changed once approval has been requested`) -- and no longer refuses a
resend of the stored type (`resendsStoredChangeType`), which a Normal or Emergency change, having a stage, used to be
punished for although the state rule accepts it.
`TestChangeRequestLockIntegration_TheTypeIsFrozenAfterNew` (every state x every type, the Standard-after-Request-Approval
case and the Normal-with-a-stage resend through the real flow, an unsupported type).

| Type | Flow |
|---|---|
| Normal | New →(**Request Approval**)→ Assess `[Peer Approval]` → Authorize `[CAB Approval]` → **Scheduled automatically on CAB approval** → Implement → Review → Closed |
| Emergency | New →(**Request Approval**)→ Authorize `[ONE stage: CAB Approval, in the existing "CAB Approval" group; no Peer, no Assess]` → **Scheduled automatically on that CAB approval** → Implement → Review → Closed |
| Standard | New →(**Request Approval**)→ **Scheduled** (no approval stages at all) → Implement → Review → Closed |

Two off-ramps/loops sit outside the table: **Roll back** (from Review / Customer
Review, final) and **Re-schedule** (a loop out of Customer Approval that asks the
customer again: the state does not move and nothing goes through CAB again; see
"A customer's proposed time" below).

The table is the flow with both creation-form checkboxes **unticked**. With
**Customer Approval** ticked, every "→ Scheduled" above becomes "→ **Customer
Approval** → (the customer's own approval) → Scheduled"; with **Customer Review**
ticked, "Review → Closed" becomes "Review → **Customer Review** → (the customer's
own review) → Closed". See "Customer Approval / Customer Review checkboxes" below.

**Compliance rule: no staff action records the customer's approval or review on
the customer's behalf.** The customer's answer is the customer's decision and
ServiceNow's record of it is audited; a decision made for the customer and stored
as theirs would be a compliance problem. A change in Customer Approval / Customer
Review therefore moves on **only through the customer's own answer**, given in the
Customer Portal (`PATCH {isCustomerApproved|isCustomerReviewed}` from a registered
contact, or the decision route on their own approver row -- "Customer answers
through PATCH" below). There is no "Bypass customer approval" / "Bypass customer
review" (they were a manual `{state: scheduled}` / `{state: closed}` that stamped
the flag): the refusal is the same whatever the project, the contacts or the
stage (see the first bullet after the table). What staff keep: **Cancel** (any
non-final state), **Re-schedule** out of Customer Approval (the customer is asked
again) and **Roll back** out of Customer Review (while nobody is being asked).
Emergency changes are acted on without the customer's consent: they do not tick
the customer boxes, and cannot (see "Emergency: one CAB stage, no customer step" below).
Same rule for every door: the PATCH, the decision route (a
caller decides only their own `REQUESTED` row), create and clone (always New), the
GitHub sync's `SetState` (refuses to leave a customer state), the dual-write mirror
(a refused PATCH is never mirrored) and the pure ServiceNow data source (its
offered states are filtered the same way).

* **The transition graph of `PATCH {state}`** (`change_request_transitions.go`; Postgres and
  dual-write -- a pure ServiceNow source forwards the PATCH and ServiceNow is the authority).
  One table, `changeRequestForwardNextStates` + `changeRequestRollbackFrom` + Cancel from every
  non-final state, is read twice: `legalChangeRequestNextStates` renders it as `legalNextStates`
  and `checkStaffStateRequest` enforces it in `patchChangeRequestTx` (right after the row lock),
  so what the portal offers is exactly what the service accepts. A staff request may name the
  state the change is already in (a resend: no move) or a move out of it:

  | from | staff may request by PATCH |
  |---|---|
  | new (or NULL) | `assess` (Request Approval), `canceled` |
  | assess | `canceled` only: the **peer approval** moves it on (Assess -> Authorize is the cascade's) |
  | authorize | `canceled` only: the **CAB approval** moves it on (to scheduled, or customer_approval -- never customer_approval for an Emergency change) |
  | customer_approval | `authorize` (Re-schedule / Propose a different time: **the state does not move**), `canceled`: the **customer's answer** moves it on -- and WSO2's **Accept proposed time** (`confirmCustomerUpdatedDate`, no state named), only while the customer's own proposal waits |
  | scheduled | `implement`, `canceled` |
  | implement | `review`, `canceled` |
  | review | `closed` (or `customer_review` when `customerReviewRequired`), `rollback`, `canceled` |
  | customer_review | `rollback` (while nobody is asked), `canceled`: the **customer's review** moves it on |
  | closed, canceled, rollback | **nothing: final** |

  Every other request is a 400 and writes nothing: from a **final** state
  `state "implement" cannot be set manually from canceled: a change request that is canceled
  cannot be moved` (likewise `closed`, and `rolled back` -- this replaces the rollback-only
  guard: a change canceled in Customer Approval used to be revivable to Implement / Review /
  Closed / Customer Review with no customer answer, and `{state: implement}` from New, Assess or
  Authorize used to skip Peer and CAB approval and the customer); a **jump** `state "implement"
  cannot be set manually from assess: it is waiting for its peer approval, which moves it on by
  itself; the moves open to staff from assess are: only canceled` (what the change waits for,
  then the open moves); out of a customer state the customer-answer refusals below
  (`refuseStaffExitFromCustomerState`); `scheduled` / `customer_approval` / `authorize` (outside
  Re-schedule) / `rollback` (outside the review states) / `assess` (not New) / `new` keep the
  refusal of their own -- **also when the change is already in that state** (a resent
  `{state: scheduled}` is still a 400: staff never name it; the other resends -- `new`, `assess`,
  `implement`, `review`, `customer_review`, `closed`, `canceled` -- are accepted no-ops). The
  requested state is **trimmed and read case-insensitively** (`" IMPLEMENT "` is `implement`);
  a value that is not a state is a 400 `state "X" is not a change request state`.
  **`legalNextStates` of Assess no longer lists `authorize`**: the PATCH always refused
  Assess -> Authorize (only the peer approval takes it), so the portal was offered an edge the
  service would not accept; `assess` offers `["canceled"]`. A NULL state is New for the PATCH
  but has no `legalNextStates` (as it never had). Tests: `TestChangeRequestStaffTargets`,
  `TestCheckStaffStateRequest_*`, `TestTransitionRefusalMessages` (unit) and
  `TestChangeRequestTransitionsIntegration_*` (every state by every request, with every box
  combination, native and migrated-shaped rows; Cancel-then-revive from every customer-state
  exit and from Closed / Rollback; no step skipped; spelling), run as a superuser and as `csm_app`.
* **"Request Approval" is the one human action out of New** and is always sent
  as `{state: "assess"}` (legalNextStates of New is `["assess","canceled"]` for
  every type — the webapp contract). The state written is chosen from the type,
  never by the caller: Assess / Authorize / Scheduled. It is only legal from New
  (a resend that matches the resulting state is an idempotent no-op; anything
  else is a 400). It still requires an assigned team.
* **There is no "Schedule" action.** `scheduled` is never in `legalNextStates`
  and a manual `{state: "scheduled"}` (or `"authorize"` / `"customer_approval"`)
  PATCH is rejected (400) **from every state, `customer_approval` included**:
  Scheduled is reached only by the CAB approval cascade, by Request Approval
  on a Standard change, or -- out of `customer_approval` -- by the customer's own
  approval. Out of `customer_approval` the 400 is `state "scheduled" cannot be set
  manually from customer_approval: the customer's approval can only be given by
  the customer in the Customer Portal; cancel the change or re-schedule it
  instead`, whatever the project (none, no contacts, only the creator), whether
  anybody was asked, whether a stage is live or already decided, and with or
  without `isCustomerApproved` in the body (`customerOutcomeRefusal`). The
  same holds for `{state: "closed"}` out of `customer_review` (`... from
  customer_review: the customer's review can only be given by the customer in the
  Customer Portal; roll the change back or cancel it instead`, or `... cancel the
  change instead` while the customer group is being asked, because a failed
  review is then theirs to give too), and for **every other destination** out of a
  customer state but Cancel, Re-schedule (`customer_approval`) and Roll back
  (`customer_review`) -- `{state: "implement"}` would skip the customer exactly as
  `scheduled` would (`refuseStaffExitFromCustomerState`, which keeps the customer's wording
  for these two states; staying where it is, e.g. a resent Request Approval on a Standard
  change, is not an exit). A refused PATCH writes nothing
  (state, flags, approver rows and `updated_on` stay). Nor can staff send the
  customer's flags: `isCustomerApproved` / `isCustomerReviewed` from anyone but
  the customer (an internal caller, staff who also hold an external record, an
  internal client credential), true or false, alone or with a state, is a 400
  `isCustomerApproved cannot be set on the customer's behalf: the customer's
  approval can only be given by the customer in the Customer Portal` (likewise
  `isCustomerReviewed`; `refuseStaffCustomerOutcomeFlags`) -- refused, not
  ignored. The CSM portal has no "Bypass customer approval" / "Bypass customer
  review" entries in its "Change state" menu any more. The ServiceNow data
  source's own offered states are filtered the same way
  (`withoutCustomerOutcomeStates`: `scheduled` from no state, `closed` not from
  `customer_review`; what ServiceNow itself returns is unchanged, and a PATCH on
  that source is forwarded to ServiceNow, which is the authority there).
  `legalNextStates` per state (the single source of truth the webapp renders): new
  `[assess, canceled]`, assess `[canceled]` (the peer approval moves it on), authorize
  `[canceled]` (the CAB approval does),
  customer_approval `[authorize, canceled]` (`authorize` = Re-schedule / Propose a different time;
  the state does not move; WSO2's Accept proposed time is not a state: it is its own request,
  `confirmCustomerUpdatedDate`, so `scheduled` is still never offered), scheduled
  `[implement, canceled]`, implement `[review, canceled]`, review
  `[closed, rollback, canceled]` -- or `[customer_review, rollback, canceled]` when
  `customerReviewRequired` --, customer_review `[rollback, canceled]`, terminal
  states none. **While a live Customer Review stage exists (the project's contacts
  are being asked, see "Customer Group" below) `customer_review` offers only
  `[canceled]`**: the manual `rollback` is withdrawn and refused too (a member's
  rejection rolls the change back). `customer_approval` is `[authorize, canceled]`
  live or not (Re-schedule stays: an internal user may re-plan, which supersedes
  the pending request -- and, with nobody to ask, is refused).
* **Re-schedule** (the process diagram's "Time Change" loop). In
  `customer_approval`, `PATCH {state: "authorize", plannedStartOn?,
  plannedEndOn?}` asks the customer about a new planned time. **`authorize` is the
  wire name of the loop, not a destination: the change STAYS in `customer_approval`
  and nothing goes through CAB again** (the change itself has not changed, only
  its time -- the user's rule; the old loop through CAB is deleted,
  `provisionReauthorizationStage`). It is the one manual way to use `authorize`; from any
  other state the PATCH is a 400 `state "authorize" cannot be set manually: it is
  reached automatically through the approval flow (Request Approval, then peer
  approval); it can only be set by hand to re-schedule a change from
  customer_approval`. **"Time Change = Yes" is enforced** when no customer proposal
  waits: the request must carry a start and/or end that differs from the stored
  instant, else 400 `re-scheduling requires a changed planned start or end: ...` (a
  bound that is not a date-time: 400 `plannedStartOn must be a valid date-time, either
  RFC 3339 ... or YYYY-MM-DD HH:MM:SS in UTC ...`, see "The planned window is parsed
  here"; an end before the start: 400 `the planned start must not be after the planned
  end`; an end equal to the start: 400 `... must not be the same as the planned end: the
  window must have a duration`). The on-hold gate applies; the whole PATCH is one
  transaction, so a re-schedule that cannot be satisfied changes nothing.
  Effects: the new window is applied; the customers' pending request is cancelled
  (the stage stays as a record, `cancelLiveCustomerStages`) and a fresh "Customer
  Approval" stage is provisioned for the project's registered contacts
  (`provisionCustomerStage`), one `REQUESTED` row each, the creator listed cancelled:
  the customer is asked again **at once**, for every change that is in Customer Approval (Normal and
  Standard reach it; an Emergency change never enters it, but one that is already there -- from before
  the rule, or migrated -- is re-scheduled and asked again like any other, and a Re-schedule nobody
  can be asked about is refused whole -- `TestChangeRequestFlowIntegration_RescheduleLegacyEmergencyInCustomerApproval`). The Review checkpoint is still provisioned later (only the FIRST
  stage of each label counts for the ordinal, `provisionApprovalStage`). Stage order
  after one loop of a Normal change: Peer, CAB, Customer Approval (cancelled),
  Customer Approval (live). **A Re-schedule writes no flag at all**: not our own
  `customer_approval_required` (it used to write true, because the CAB cascade that
  ended the loop read it; the loop no longer reaches the cascade) and never the
  sync-owned `is_customer_approval_required`. **It is refused when nobody can be asked**
  (`requireSomebodyToAsk`, the function Request Approval's refusal uses, same text:
  `customer approval is required but nobody on this project can be asked (no
  registered contact other than the requester): register a contact for the project
  first`; a change with no Customer Project at all is not judged, as there): it used to
  be accepted and leave the change waiting. The loop can be repeated.
  **Old-flow changes still in flight** (a Normal change re-scheduled
  before this loop changed: in `authorize` with a fresh CAB stage live and the
  customer's request cancelled) finish through the CAB as they always did, with no data
  fix: approval cascades to `customer_approval` and asks the customers afresh
  (`TestChangeRequestFlowIntegration_StaleApprovals_OldFlowRescheduleStillFinishesThroughTheCAB`).
  Tests: `TestChangeRequestFlowIntegration_Reschedule*`,
  `TestChangeRequestRescheduleLegacyIntegration_*` (native and migrated-shaped rows,
  Normal and Standard, a project with contacts, with none -- refused -- and with no
  project, and the customer's own proposal).
* **Roll back** (`rollback`) is the failed-review off-ramp of the process
  diagram and is offered from exactly two states, `review` (internal review
  failed) and `customer_review` (customer review failed), whether or not
  `customerReviewRequired` is set (`changeRequestRollbackFrom`). A manual
  `{state: "rollback"}` from any other state is a 400 `state "rollback" can only
  be set from review or customer_review`; from `customer_review` with a live
  customer stage it is refused like a manual `closed` (the group's members
  decide; their rejection already yields `rollback`). The on-hold gate applies.
  Rolling back stamps no `is_customer_review_required` (`isCustomerReviewed`
  alongside it is a 400, as it is from staff in any request), provisions no stage, and **cancels every still-
  `REQUESTED` approver row** of the change (all stages stay as a record; the
  customer-group rejection cascade does the same). **`rollback` is final**:
  `legalNextStates` is none and any other state PATCH out of it is a 400
  (`state "implement" cannot be set manually from rollback: a change request that is rolled
  back cannot be moved`, the same refusal as for closed and canceled; a repeated
  `{state: rollback}` keeps `state "rollback" can only be set from review or customer_review`). Cancel and
  Close do the same since "An approval is only actionable in its stage's state"
  (below): every `closed` / `canceled` / `rollback` change has no `REQUESTED` row
  left, internal stages included (this supersedes the earlier "Cancel does not
  cancel the internal stages' pending approvers"). The ServiceNow data source
  replays `stateKey` 2 like any other state and `withoutCustomerOutcomeStates` does not
  strip `rollback`. Project stats "outstanding" counting is unchanged by this.
* **An approval is only actionable in its stage's state** (bug: an internal
  reviewer kept Approve / Reject on the *Review* stage of a change that was
  already `closed`, and while it waited at `customer_review` for the customer).
  Deciding Review changes no state -- a human moves the change on -- and nothing
  used to cancel the Review stage's other approvers when it left Review, so their
  rows stayed `REQUESTED` for ever. Now every stage is tied to the one state in
  which it can be decided (`approvalStageDecidableState`,
  `change_request_approval_flow.go`; the kind comes from `classifyApprovalStage`:
  explicit `checkpoint_label` first, the legacy positional fallback second):

  | Stage kind (label) | Decidable only while the change is in |
  |---|---|
  | Peer Approval (`Assess`) | `assess` |
  | CAB Approval (`Authorize`; also the label an earlier build wrote for an Emergency change, `ECAB Approval`) | `authorize` |
  | Review | `review` |
  | Customer Approval | `customer_approval` |
  | Customer Review | `customer_review` |

  A stage of unknown kind (`stageKindOther`: a ServiceNow-synced stage past the
  first two positions, or with an unrecognised label) and a change with a NULL or
  unknown state are **never guarded** -- ServiceNow-synced data behaves as before.
  It is enforced four ways:
  * **Auto-cancel** -- `reconcileStaleApprovers`, run in the same transaction at
    the end of every path that writes `change_request.state`: `patchChangeRequestTx`
    (whenever the PATCH carries a state: forward moves, Re-schedule, Roll back,
    Cancel, Close, the customer outcomes, on-hold-off-and-advance) and
    `DecideChangeRequestApproval` (after its cascades: Peer -> Authorize, CAB
    -> Scheduled / Customer Approval, the customer stages' outcomes) and the
    GitHub sync's state writer (`githubMutationRepository.SetState`, a closed issue
    closing the change). It sets
    to `CANCELLED` (stamping `updated_on` / `updated_by`) every still-`REQUESTED`
    row of every stage whose decidable state is not the change's *current* state --
    and **every** still-`REQUESTED` row once the change is `closed`, `canceled` or
    `rollback`. It runs after the stage the new state needs was provisioned, so
    that stage (the Review stage on entering Review, a customer stage, the fresh
    CAB stage of an old-flow Re-schedule still in flight) is kept; the
    superseded customer stage of a Re-schedule stays as a cancelled record. Examples: Review -> Customer Review /
    Closed / Rollback / Canceled cancels the Review approvers; leaving Customer
    Approval cancels the customer's. Request Approval (New -> Assess provisions
    Peer for `assess`; an Emergency's New -> Authorize provisions its one CAB stage for
    `authorize`; Standard has no stage) is unaffected.
  * **Decision guard** -- `DecideChangeRequestApproval` resolves the caller's
    pending stage (their oldest `REQUESTED` row on a stage decidable in the
    current state, else their oldest one) and, when that stage's kind has a
    decidable state and the change is in another *known* state, refuses with a
    **409** `ConflictError` and changes nothing: `this approval is no longer
    pending: the change request is in <State>, but the <Stage> stage can only be
    decided while it is in <State>` (e.g. `... is in Closed, but the Review stage
    can only be decided while it is in Review`). The who-may-decide checks
    (creator, internal-only) come first. This covers rows the reconcile never saw
    (written before it existed, or by a path that does not run it -- e.g. a
    direct database write or the ServiceNow sync). The decision's UPDATE is narrowed to the
    resolved stage, so a caller holding a stale row and a live one decides only the
    live one. The BFF passes the 409 message through on the decision endpoint
    (`mapApprovalDecisionError`), as it does a 403's.
  * **`canDecide`** is `false` for a `REQUESTED` row whose stage's decidable state
    is not the change's current state (`markCanDecide`), so the webapp (which
    renders Approve / Reject from `canDecide`, never from the state) disables them.
  * **Migration 0193** (`0193_change_request_cancel_stale_approvals.sql`) is the
    data fix for rows written before this: idempotent, it cancels every `REQUESTED`
    row (a) of any change that is `CLOSED` / `CANCELED` / `ROLLBACK`, and (b) of
    a stage with an explicit `checkpoint_label` (the map above, in a SQL `CASE`,
    legacy `Assess` / `Authorize` included) whose state differs from the change's
    current state. It never touches rows of a stage with a NULL / unrecognised
    label unless (a), a change with a NULL state, rows that are not `REQUESTED`, or
    the change request itself; `updated_by` is
    `migration:0193_change_request_cancel_stale_approvals`. It flags the session
    internal (`set_config('app.is_internal', 'true', false)`, cleared at the end)
    because `approval_stage_approver` is FORCE row-level secured. Safe to re-run.

  Tests: `change_request_stale_approvals_integration_test.go`
  (`TestChangeRequestFlowIntegration_StaleApprovals_*`: the Review -> Customer
  Review -> Closed lifecycle with stages / row statuses / `canDecide` after every
  step, Review -> Closed, Roll back, Cancel from every state, the Re-schedule loop,
  Emergency (its one CAB stage) / Standard unaffected, the guard on crafted legacy rows, unguarded
  ServiceNow-style stages, the GitHub state write, the migration) and the unit tests
  `TestApprovalStageDecidableState*` / `TestApprovalStageOutOfState` /
  `TestStaleApprovalRefusal` in `change_request_repo_test.go`.
* **Approver pools are INTERNAL-only.** Every internal stage (Peer, CAB,
  Review) is decided by WSO2 staff, who see every project; an external
  (customer) user sees only the projects they are a registered contact of, so an
  approver row for one could never be found, let alone decided. A pool is
  therefore filtered, when it is resolved, to **active** (`"user".is_active`,
  NULL counting as active) users whose **`"user".user_type = 'INTERNAL'`** (the
  type `recompute_user_type()` derives from the `internal`/`admin` roles;
  `EXTERNAL`, `SYSTEM` and `NOT_AVAILABLE` users are never eligible) —
  `internalApproverIDs` / `onlyInternalApprovers` in
  `change_request_approval_flow.go`, applied to the peer pool (assigned group and
  the `Devops Approval` fallback), the CAB group and the Review pool. The
  same test is applied again at decision time (`approverDecisionBlock`, also what
  drives `canDecide`): a non-internal user holding an internal-stage row is
  refused with a 403 (`only active internal (WSO2) users can approve or reject
  the <stage> stage ...`) and gets `canDecide=false`. The customer stages
  (below) are the exception: their approvers are the project's registered
  customer contacts, external by nature. An internal stage whose group has
  members but no eligible internal one is a 400 that says so (`... has no active
  internal (WSO2) members to provision as <stage> approvers: external/customer
  users and inactive users cannot approve an internal stage`).
* **Approver pools.**
  * *Peer Approval* — Normal only. **Every active internal member of the change's
    assigned group** (`team_member.group_id`), whatever team type that group is.
    The creator is still listed, as a `CANCELLED` row, and never counts towards
    the pool. Who is experienced enough to peer-approve is decided when people
    are added to the group (membership management), **not** when the stage is
    provisioned. The pool is the **`Devops Approval`** group
    (`domain.PeerApprovalFallbackGroupName`, the ServiceNow flow's peer approval
    group, same rules) only when there is no assigned group or the assigned group
    yields nobody eligible (no active internal member other than the creator).
    Neither → 400 "no eligible peer approvers" (which, when the `Devops Approval`
    group has no members at all, also says the sync from the previous system does not mirror
    that group's membership -- see "Empty approver groups" below).
  * *CAB Approval* — the one group (`CAB Approval`) of **both** the Normal change's
    second stage, **right after** peer approval, and the Emergency change's ONLY
    stage (the previous system has no Emergency CAB: an Emergency change is approved by the
    same CAB group, and a migrated Emergency change has exactly that one stage and
    no Peer stage). For Normal it is provisioned inside the peer-approval decision's
    transaction; if it cannot be (nobody eligible) the peer decision is **rolled
    back** with a 400 rather than stranding the change in Authorize. For Emergency
    it is provisioned by Request Approval (position 0). Request
    Approval also pre-validates the CAB pool so the failure is early.
  * Standard: no stage.
  * *Review* — assigned team, provisioned on a `{state: "review"}` PATCH once
    exactly two stages exist, i.e. Normal only. Its approvers can only decide
    while the change is in `review`: moving on (Customer Review / Closed /
    Rollback / Canceled) cancels the rows nobody answered.
* **Local seed personas** (`scripts/csm-compose/seed-entity-service.sql`) — a
  separate set of people for exercising the approval and customer-approval flows
  locally, so the fixtures do not hang on jane.doe / john.smith (whose rows stay:
  cases, time cards, the customer portal and other seed data use them). All on
  `example.com`; `user_type` is *derived* from the role by
  `recompute_user_type()`, not set by hand.

  | Persona | Email | Role → `user_type` | Seats |
  |---|---|---|---|
  | Alice Perera | `alice.perera@example.com` | `internal` → INTERNAL | group "Example Corp ABT" (901, the assigned group of every fixture), "CAB Approval" (also the Emergency change's one stage), "Devops Approval"; peer approver on CHG-FIXED-003 (requested) / -004 (approved) |
  | Bob Fernando | `bob.fernando@example.com` | `internal` → INTERNAL | same groups; peer approver on -003 (requested) / -004 (cancelled) |
  | Carol Silva | `carol.silva@example.com` | `internal` → INTERNAL | same groups; peer approver on -003 (requested) / -004 (cancelled) |
  | Dave Mendis | `dave.mendis@example.com` | `customer` → EXTERNAL | registered `PORTAL_USER` contact of project 401 "Example Corp Production"; Customer Approval approver on CHG-FIXED-007, Customer Review on -008 (requested) |
  | Erin Jayawardena | `erin.jayawardena@example.com` | `customer` → EXTERNAL | same as Dave |
  | Mira Santos | `mira.santos@lumenworks.example` | `customer` → EXTERNAL | registered `PORTAL_USER` contact of the generated project **"Lumen Works Platform"** (found by name — its id is random per database; a no-op where no such project exists, picked up by the next seed run after the seed-generator created it): its Customer Group, the people asked at Customer Approval / Customer Review |
  | Noel Prasad | `noel.prasad@lumenworks.example` | `customer` → EXTERNAL | same as Mira |

  * **Who can give the customer's answer, locally**: only the customer personas -- dave and
    erin (project 401), mira and noel (Lumen Works Platform) -- in the customer portal, on
    the change requests of their own project. alice, bob and carol (internal) are the CAB /
    peer approvers and the staff in the CSM portal: on CHG-FIXED-007 / -008 (or any change in a
    customer state) their `{state: "scheduled"}` / `{state: "closed"}` and their
    `isCustomerApproved` / `isCustomerReviewed` are 400s, and `POST .../approvals/decision` is a
    403 while the stage is live (a 404 when none is); there is no bypass. They can Cancel,
    Re-schedule (`customer_approval`) and Roll back (`customer_review`, when nobody is asked).
  * jane.doe (internal) is the requester persona: still a *team* member of Example
    Corp ABT (so `/users/me` and `GET /teams/{id}/members` keep working) but
    deliberately out of the *group* (`team_member.group_id` NULL), and in no CAB /
    Devops group. john.smith (a customer) is still in the assigned group on
    purpose — the standing probe of the INTERNAL-only pools: Request Approval on
    CHG-FIXED-002 provisions alice, bob and carol, never john. Neither is a
    registered contact of project 401 any more (Other Corp's sam.other is
    unchanged).
  * The seed also removes the **old group-based Customer Group** (groups 911 / 912,
    "Example Corp Customer Approvers", with their memberships) from a database seeded
    by an earlier version: the Customer Group is now the project's registered contacts
    and nothing references those groups. Re-run the seed with
    `docker-compose up -d migrate`.
  * The **`Devops Approval`** group (the peer fallback) is seeded with the three
    internal personas — it is created only when no group of that name exists.
  * **The local stack connects as `csm_app`, not `postgres`.** A superuser skips every
    row-level-security policy, `FORCE ROW LEVEL SECURITY` or not, so with entity-service on
    `postgres` the `work_item` project-membership policies never applied: a customer could read
    another project's change request (and its approver list) by id. `migrate-and-seed.sh` creates
    `csm_app` (`NOSUPERUSER NOBYPASSRLS`) and re-grants it after every migration pass;
    `docker-compose.yml` points entity-service's `DB_USER` at it. Migrations and seeds still run as
    `postgres`. Verified as `csm_app`: dave asking for a Lumen Works change request gets 404 on the
    detail, the PATCH and the decision (200 with an empty list on `/approvals`); mira likewise for
    project 401; each customer reads and answers their own. Integration tests that use
    `CHANGE_REQUEST_TEST_DSN` still connect as `postgres` (a superuser), so they see the
    superuser behaviour.
  * **Local fixtures are dev-only, and the sync owns the schema.** Files under
    `scripts/csm-compose/fixtures/` are named for the migration they follow and run straight
    after it (recorded as `fixture:<version>` in the stack's own `schema_migrations`; safe to
    re-run). They load rows ServiceNow would supply (`0031_project_type_table.sql`, the
    `0121_timezone_table.sql` stand-in time zones) or converge an OLD local volume to the
    sync's table (`0136_change_request_deployment_table.sql`: a volume built before the sync's
    0136 was mirrored has that junction without its `id`, and the sync's `CREATE TABLE IF NOT
    EXISTS` leaves it so). They are not migrations and nothing outside the compose stack runs
    them; they never declare a table, column or type for the repo, because csm-sync-service's
    ServiceNow schema is the authority and `entity-service/migrations/` only mirrors it.
  * **Traps** (both from `seed-team-schedule.sql`): never grant the `internal`
    role to a customer (`recompute_user_type()` checks internal before external,
    so that customer becomes INTERNAL and gets unrestricted scope), and the
    personas' `user_role` rows carry **no** `created_by` — that file deletes every
    `created_by = 'seed'` internal grant of anyone outside its own roster.
  * **Self-healing.** Most seed rows are `ON CONFLICT DO NOTHING`, which would
    leave a database seeded before the personas on jane/john for ever. The
    personas and the eight `CHG-FIXED-*` fixtures are therefore upserted /
    deleted-and-reinserted: re-running the seed (`docker-compose -p <project> up
    -d migrate`, which runs it every time) removes jane/john's contact, CAB and
    approver rows (and the personas' old ECAB group seats), installs the personas' and **resets the fixtures to their
    starting state** (state, stamps, stages, approvers), so no volume wipe is
    needed. The Playwright suite re-runs the seed before it starts.
  * **Who the customer portal's real-stack specs play**
    (`apps/customer-portal/webapp/tests/e2e/specs/local/`, "State-changing local specs" in its
    README). dave and erin answer, reject, review and propose on **CHG-FIXED-007 / -008**, and on
    **CHG-FIXED-005** (the Standard change: `PATCH {state: assess}` by alice through the CSM BFF
    puts it in Customer Approval with both contacts asked). **alice** is the CAB approver who
    approves a customer's proposed window (`POST /change-requests/{id}/approvals/decision`) so the
    change returns to Customer Approval; **mira** (Lumen Works Platform) is "a customer of another
    project" and must get 404 on project 401's change requests. The specs re-seed in the stack's
    Postgres (`E2E_POSTGRES_CONTAINER`, never a guessed name) before every test and after their
    file, and read raw rows back as `postgres`, which is why the fixtures' approver rows are asserted
    exactly: after one proposal loop the history is the cancelled Customer Approval rows, the CAB
    stage, then fresh Customer Approval rows for dave and erin. Their planned dates are NULL in the
    seed, so a proposal there is a whole new window. entity-service reads the zone-less
    `YYYY-MM-DD HH:MM:SS` both portals send as UTC itself (`change_request_window.go`), not in the
    database session's `TimeZone`, so the specs hold on a database set to any zone.
  * **What the customers can see in the customer portal.** The portal's Operations
    menu (Service requests, Change requests) comes from `GET /projects/{id}/features`,
    i.e. the project's `project_type` flags `has_service_request_read_access` /
    `has_change_request_read_access` (migration 0130). The local fixture row
    "Subscription" (`…a3`, the type of projects 401 / 402) is created with every flag
    FALSE, so the seed **sets those two flags** (an `UPDATE` of that one
    `created_by = 'local-fixture'` row, so it also corrects a database seeded earlier;
    no other flag or type is touched), and moves **"Lumen Works Platform"** (random
    project type, per database) onto "Subscription" when its type does not grant change
    request read access. (`"user".timezone`, which `GET /users/me` selects, is the
    sync's: `0122_user_add_timezone.sql` adds it, so the seed no longer does.)
  * **How each caller is scoped in the compose stack** (`AccessService.ResolveScope`;
    `docker-compose.yml`'s entity-service block). A caller that is in none of
    `M2M_CLIENT_IDS` / `CSM_PORTAL_BACKEND_CLIENT_ID` / `CUSTOMER_PORTAL_BACKEND_CLIENT_ID`
    is resolved from its forwarded `x-user-id-token` alone (INTERNAL → everything,
    EXTERNAL → the projects they are a registered contact of), which is how both portal
    backends already behave here; `CUSTOMER_PORTAL_BACKEND_CLIENT_ID` makes that a
    guarantee for the customer backend (it stays scoped even if also listed in
    `M2M_CLIENT_IDS`). `CSM_PORTAL_BACKEND_CLIENT_ID` / `CSM_PORTAL_USER_DOMAIN` stay
    unset: the staff and customer personas share `example.com`. `M2M_CLIENT_IDS` lists only
    the pure machine-to-machine services (`csm-integration-service`,
    `csm-notification-service`); the old `AUTH_INTERNAL_CLIENT_IDS` is read by nothing.
  * Tests: `TestChangeRequestSeedIntegration_*` (personas, fixture approvers, the
    seeded assigned group / CAB end to end (Normal and Emergency), the Devops fallback, and the
    seed's self-healing from the old shape inside a rolled-back transaction),
    `_SeedCustomerGroupFixtures`, `_CustomerPortalEntitlements` (the project type
    flags and Lumen's type, from the old shape, twice, with nothing else touched).
* **`CAB Approval` and `ECAB Approval` groups** are created by migration 0188
  (fixed ids `00000000-0000-4000-8000-00000000ca01` / `…eca1`) only when no group
  of that name exists, idempotently; membership is NOT seeded (set by an operator;
  the local compose seed adds the three internal personas to CAB — see "Local seed
  personas"). **Only the CAB group is resolved**: the previous system has no Emergency CAB,
  so nothing resolves the ECAB group any more (no constant, no checkpoint, no pool).
  Its row is left in place -- migration 0188 is untouched, and an in-flight Emergency
  change from before this rule may still point a stage at it (see "Emergency: one CAB
  stage, no customer step" below).
  Groups are resolved **by name**; members are `team_member.group_id` (and
  `team_member.team_id` of a team with that name, which is how the CR-notice
  flow addresses them).
* **The creator may not approve at any stage** (peer, CAB) — they may
  still cancel. The creator is the user whose email is `work_item.created_by`
  or who is `change_request.requested_by_user_id`. They are provisioned
  `CANCELLED` where they are in a pool, and `DecideChangeRequestApproval`
  refuses them with a 403 even if a `REQUESTED` row exists.
* **Only active internal users may decide an internal stage** — not
  provisioned, and refused (403) at decision time even if a stale row exists
  (e.g. a customer who was a member of the team before the pools were
  INTERNAL-only). There is no endpoint in this repo that edits group membership
  (it comes from the ServiceNow sync), so provisioning + decision time are the
  enforcement points.
* **`canDecide`** on each approver in `GET /change-requests/{id}/approvals` is
  true only on the calling user's own `REQUESTED` row when they may actually
  decide it (not creator; an active internal user on an internal stage; and the
  change is in the state the row's stage belongs to -- see "An approval is only
  actionable in its stage's state"). Additive, advisory; the
  decision endpoint re-checks. Postgres data source only.
* **Rejections** of the internal stages keep the existing behaviour: siblings
  cancelled, no state change in either direction. (A *customer contact's*
  rejection does move the change — see "Customer Group" below.)
* Stage labels (`approval_stage.checkpoint_label`) written now are `Peer Approval`,
  `CAB Approval`, `Review`, plus the customer group's (project contacts') `Customer
  Approval` / `Customer Review`; pre-existing `Assess`/`Authorize`
  labels (and unlabeled positional stages) are still recognised as peer/CAB, and so is
  **`ECAB Approval`**, the label an earlier build wrote on an Emergency change's only stage:
  it is no longer written (`approvalStageLabelHistoricECAB`), only RECOGNISED, as the CAB
  stage (see "Emergency: one CAB stage, no customer step" below).

### Emergency: one CAB stage, no customer step

The previous system has **no Emergency CAB** (and no "ECAB Approval" group). An Emergency change there is
`New → Request Approval → Authorize → Scheduled`, approved by the same **`CAB Approval`** group a
Normal change's second stage is, with no Peer / Assess stage; a change migrated from the previous system has
exactly that one stage (no label, group `CAB Approval`, position 0). An earlier build of this service
invented an "ECAB Approval" stage in a group of its own; that is gone.

* **The flow.** `changeRequestFlowForModel("EMERGENCY")` → Request Approval writes `authorize` and
  provisions **one stage**, `CAB Approval`, on the CAB group (`changeRequestEmergencyCABCheckpoint`:
  the CAB checkpoint at position 0), its approvers the active internal members of that group (the
  creator listed `CANCELLED`). Approving it moves the change to `scheduled`. Nothing else is asked.
  There is no ECAB stage kind, group-name constant or checkpoint any more; `ECABApprovalGroupName`
  and `stageKindECAB` are deleted, migration 0188 is untouched and its `ECAB Approval` group row is
  left where it is (unused; its seed memberships are removed, `seed-entity-service.sql`).
* **An Emergency change is recognised by `change_request.change_model = 'EMERGENCY'`** (the
  `emergency` API type), read as text so it reads the same on every shape of the enum column
  (`isEmergencyModel`, `effectiveChangeModel` -- the type the change will have once a PATCH is written).
  Every place that routes on it: Request Approval's flow, the decision cascade, the customer gates
  (below), `runtimeApprovalStageKind` (an Emergency change in Authorize has no peer stage, so a stage
  on it is the CAB's), the approvals read's display, `provisionCustomerStage`, the GitHub sync's state
  writer and the detail's `legalNextStates`.
* **Historic `ECAB Approval` stages (an in-flight Emergency change from before this change, on a
  development database).** The label is **not written any more but is still recognised**
  (`approvalStageLabelHistoricECAB`, `classifyApprovalStage`): such a stage is **shown under the label it
  was written with**, and it is **decided as the CAB stage** -- the approvers it already asked (its
  `REQUESTED` rows, from the old ECAB group) can approve or reject it while the change is in Authorize;
  approving schedules the change. Nobody who was not asked can decide it (a decision needs the caller's
  own `REQUESTED` row; **no CAB member is added to it**), the creator rule and the internal-only rule hold,
  a resent Request Approval provisions nothing further (the stage count), and once the change has left
  Authorize the stage is stale like any CAB stage (409 on a decision, cancelled by the next state move).
  Tests: `TestChangeRequestEmergencyIntegration_AHistoricECABStageStillDecides`.
* **An Emergency change takes no customer step.** The two creation-form boxes
  (`customerApprovalRequired` / `customerReviewRequired`, our migration-0189 columns) cannot be set on
  one, and the flow ignores whatever the stored boxes say for one:
  * **Refused (400)**, every time with the reason `Emergency changes proceed without customer consent, so
    customer approval and customer review cannot be required`, followed by the field(s): a **create**
    (`ValidateCreateChangeRequestCustomerGates`, applied by the plain create, the create that calls the previous system first
    -- *before* it is called -- and both repository creates); a **PATCH that turns a box on** on a
    stored Emergency change, in every state (`checkEmergencyCustomerConsent`, rule 2c of the creation-phase
    gate, before the lock's own box rules); and a **PATCH that re-types a change INTO Emergency while a box
    stays ticked** (`... : turn off customerApprovalRequired before changing the type to emergency`; the
    boxes may be turned off in the same request; after Request Approval the type is frozen and keeps its own
    message). A write of the value a box already holds is the usual no-op: a legacy ticked box is not rewritten
    and a whole-form resend of it is accepted.
  * **Ignored by the flow** (`effectiveCustomerGates`: both read false for an Emergency change, the stored
    value left alone): CAB approval → `scheduled` (never `customer_approval`), Review → `closed` offered (never
    `customer_review`; `{state: customer_review}` is refused with the Emergency reason), Request Approval needs
    no project for a ticked box, `legalNextStates`, the GitHub sync's `SetState`, the nobody-to-ask checks.
    **Reads are untouched**: `customerApprovalRequired` / `customerReviewRequired` and the sync's
    `isCustomerApproved` / `isCustomerReviewed` show what is stored. This is what keeps a MIGRATED
    Emergency change (whose requirement flags `is_customer_*_required` are the sync's, overwritten on every
    delta and never written by this service) and a row an earlier build created with a box ticked on the
    Emergency flow.
  * **An Emergency change that is ALREADY in a customer state is not stranded.** The rule keeps a change
    from *entering* Customer Approval / Customer Review; it does not look at the type once a change is
    waiting there (a row from before the rule, or a migrated one that the previous system itself sent
    to the customer). `provisionCustomerStage` and `legacyStageWouldBeProvisioned` therefore treat it like
    any other change: `customerCanAnswer` is true for the project's contacts, the customer's first act gives
    a migrated row the stage its answer is recorded on (Customer Approval -> Scheduled, Customer Review ->
    Closed, a rejection -> Canceled / Rollback), a Re-schedule or a counter-proposal to a customer's
    proposed time supersedes the request and **asks the contacts again** (a fresh stage, nothing through
    CAB again), and one nobody can be asked about is refused whole with the customers' request untouched
    (`requireSomebodyToAskForWindow`) -- a customer's request is never cancelled without a replacement.
    `..._RescheduleLegacyEmergencyInCustomerApproval`, `..._LegacyBoxesAreIgnoredByTheGate`,
    `..._MigratedEmergencyInACustomerStateIsAnswerable`.
  * **Clone / duplicate** is the webapp prefilling the create form from a change; there is no clone
    endpoint here. An Emergency clone cannot carry a ticked box because the create refuses one.
* **A migrated Emergency change** (one unlabeled stage in the CAB group at position 0, `raw_status` and approver
  `state` in the sync's UPPER_SNAKE spelling, the sync's `is_customer_*_required` possibly set, our own columns
  false) **decides, schedules and displays as the CAB stage**: `runtimeApprovalStageKind` reads it as CAB by its
  group, `changeRequestApprovalStageLabel` names it `CAB Approval` (not the positional `Assess`),
  CAB approval → `scheduled`, the sync's flags untouched.
  `TestChangeRequestEmergencyIntegration_MigratedEmergencyDisplaysDecidesAndSchedulesAsCAB`,
  `..._AFinishedMigratedEmergencyStillReadsAsCAB`.
* **Empty approver groups -- an operations matter, stated plainly.** A group may have no members: that is
  an operations matter, and the refusal names the group. So in an environment where nobody maintains the
  membership of the `CAB Approval` or `Devops Approval` group **a new Emergency change (and a
  Normal change's CAB step) is refused at Request Approval** with `the "CAB Approval" group has no members to
  provision as CAB Approval approvers: the sync from the previous system does not mirror the membership of the "CAB Approval"
  group: it is maintained in the portal database (one team_member row per approver, with group_id set to that
  group)`; the peer pool's refusal says the same of `Devops Approval` when that fallback is empty. There is no
  admin screen and no schema for it (decided: a data / operations matter for now): somebody adds the approvers'
  `team_member` rows (`group_id` = the group's id; the local compose seed does it for its three personas).
  `TestChangeRequestFlowIntegration_NormalRequiresEligibleCABApprovers`.
* **Tests** (real Postgres, as the superuser, as `csm_app` and on a copy whose approval tables have the
  sync's enum columns): `change_request_emergency_integration_test.go` (create / PATCH / re-type refusals,
  legacy boxes ignored, migrated shape, finished migrated shape, historic ECAB), the rewritten
  `EmergencyLifecycle`, `EmergencyNeverReachesACustomerState`, `RescheduleLegacyEmergencyInCustomerApproval`,
  `CustomerGroupEmergencyNeverAsksTheCustomer`; pure: `change_request_emergency_test.go` (`legalNextStates` per
  state for an Emergency change, the gate helpers, the display, both rules' tables),
  `TestRuntimeApprovalStageKind`, `TestClassifyApprovalStage`, `TestChangeRequestFlowForModel`.

### Approval stages mirrored from ServiceNow (no `checkpoint_label`), and "nobody is eligible"

A stage this service provisions always has its `checkpoint_label`. A stage with **none** is
one csm-sync-service mirrored from ServiceNow (`sysapproval_group` / `sysapproval_approver`),
i.e. migrated data: no label, an approver whose `"user"` row may be missing, an
`assignment_group_id` that is the CAB's, some other group, or NULL (an unsynced ServiceNow
group also yields NULL, so NULL is **not** a marker of anything). `checkpoint_label` is left
exactly as it is (keeping or dropping it is decided once the ServiceNow table is reconciled);
this section is about how such a stage is *read* at runtime, using only existing columns.

It used to be read by its zero-based position alone (`classifyApprovalStage`: 0 = Peer, 1 =
CAB, anything else unknown). A position is only a guess, and a wrong guess acted on data
nobody could explain: an Emergency change in Authorize whose single synced stage sits at
position 0 had a **Peer** stage in Authorize, so its approver's decision was refused as stale
(409) and `canDecide` was false; a stale position-0 stage of a Normal change that had moved
on was **cancelled** by the next state change.

`runtimeApprovalStageKind(label, position, groupName, model, state)` is the runtime reading,
used by `reconcileStaleApprovers`, `approvalStageInfo` (so also `callerPendingApprovalStage`
and the decision itself) and `markCanDecide`. A stage with a label is read by it, as before.
A stage with none is read as the first of these that applies, **and the result counts only in
the state it is decided in** (`approvalStageDecidableState`: Peer in Assess, CAB in
Authorize), otherwise it is `stageKindOther`:

1. its own assignment group: the group named `CAB Approval` -> CAB (a migrated
   Emergency change's one stage reads this way: no label, in the CAB group, at position 0);
2. an Emergency change in Authorize has no peer stage -> CAB;
3. the positional guess (0 Peer, 1 CAB).

`stageKindOther` is not tied to any state: it is **never cancelled** by a state move
(`reconcileStaleApprovers`; a finished change -- Closed / Canceled / Rollback -- still cancels
every requested row, unchanged), **never refused as out of state**, shown decidable to its
REQUESTED approver (the creator rule still applies, and so does the internal-only rule for the
kinds that need it: nothing is loosened) and a decision on it is recorded with no state
cascade. **Customer kinds are never inferred for an unlabeled stage** (fail closed): the
customer's answer is only ever accepted on a stage this service wrote with its label, a synced
stage that names a project contact stays an ordinary stage, `customerCanAnswer` stays false for
it, and the customer portal's approvals read cuts *every* unlabeled stage down to its label and
status (`redactInternalApprovalStages` recognises the customer's stages by label alone).

Deviation from the design note this was built from, on purpose and stricter in the safe
direction: the note read the group-name rule (1) as unconditional; here it also requires the
state to match, so a CAB-group row on a change that has already been scheduled is not
cancelled by the move on. In Authorize the two readings are identical.

*Display is unchanged except for one case* (the approvals read still labels an unlabeled stage
positionally -- "Assess", "Authorize", then "Customer Approval" / `DYNAMIC_CONTACT` -- which is
how a synced Review stage at position 2 reads to staff; `changeRequestApprovalStagePosition` is
the display fallback and is not the runtime reading). The exception: an unlabeled stage in the
`CAB Approval` group on an **Emergency** change is shown as **"CAB Approval"**
(`changeRequestApprovalStageLabel`): an Emergency change has no peer stage, so "Assess" for its
one stage -- a Peer stage to the portal -- would be wrong, and the group says what it is. Every
other unlabeled stage keeps its positional name.

**Diagnosable "nobody eligible".** Approver pools stay INTERNAL-only (an active user whose
`user_type` is `INTERNAL`; `internalApproverIDs` is untouched). What changed is the refusal's
message: when Request Approval is refused because the peer pool, the CAB group or the
assigned team of the Review stage yields nobody, it now ends with counts of that group's
members and why none counted -- by `user_type` (`NOT_AVAILABLE`, `EXTERNAL`, `SYSTEM`, none),
inactive, no user record, the creator -- never names
(`describeExcludedMembers`/`noInternalMembersError`), e.g. `the "CAB Approval" group has no
active internal (WSO2) members to provision as CAB Approval approvers: external/customer users
and inactive users cannot approve an internal stage (the "CAB Approval" group: 14 members, none
eligible: 9 user_type NOT_AVAILABLE, 3 inactive, 1 external, 1 creator)`. The peer pool lists
each group it tried (the assigned group, then `Devops Approval`).

**Audit (read-only, no migration).** Run against a synced environment to see what the reading
above changes there: stages with no label, by the change's type and state, the position guess,
what they are read as now, how many have a REQUESTED approver, how many the position-only reading
would have refused and cancelled (`was_guarded_before`), and how many have an approver with no user:

```sql
WITH staged AS (
  SELECT ast.id, ast.work_item_id, g.name AS group_name,
         (SELECT COUNT(*) FROM approval_stage earlier
           WHERE earlier.work_item_id = ast.work_item_id
             AND (earlier.created_on, earlier.id) < (ast.created_on, ast.id)) AS pos,
         COALESCE(cr.change_model::text, '') AS model, COALESCE(cr.state::text, '') AS state,
         EXISTS (SELECT 1 FROM approval_stage_approver a WHERE a.stage_id = ast.id AND a.state = 'REQUESTED') AS has_requested,
         EXISTS (SELECT 1 FROM approval_stage_approver a WHERE a.stage_id = ast.id AND a.approver_user_id IS NULL) AS has_userless
  FROM approval_stage ast
  JOIN change_request cr ON cr.id = ast.work_item_id
  LEFT JOIN "group" g ON g.id = ast.assignment_group_id
  WHERE COALESCE(ast.checkpoint_label, '') = ''
), classified AS (
  SELECT s.*,
         CASE s.pos WHEN 0 THEN 'PEER' WHEN 1 THEN 'CAB' ELSE 'OTHER' END AS positional,
         CASE WHEN s.group_name = 'CAB Approval' THEN 'CAB'
              WHEN s.model = 'EMERGENCY' AND s.state = 'AUTHORIZE' THEN 'CAB'
              WHEN s.pos = 0 THEN 'PEER' WHEN s.pos = 1 THEN 'CAB' ELSE 'OTHER' END AS candidate
  FROM staged s
)
SELECT c.model, c.state, c.positional,
       CASE WHEN (c.candidate = 'PEER' AND c.state = 'ASSESS')
              OR (c.candidate = 'CAB' AND c.state = 'AUTHORIZE') THEN c.candidate
            ELSE 'OTHER' END AS kind_now,
       COUNT(*) AS stages, COUNT(DISTINCT c.work_item_id) AS changes,
       COUNT(*) FILTER (WHERE c.has_requested) AS with_requested_approver,
       COUNT(*) FILTER (WHERE c.has_requested AND c.positional <> 'OTHER'
                          AND NOT ((c.positional = 'PEER' AND c.state = 'ASSESS') OR (c.positional = 'CAB' AND c.state = 'AUTHORIZE'))
                          AND c.state NOT IN ('CLOSED', 'CANCELED', 'ROLLBACK', '')) AS was_guarded_before,
       COUNT(*) FILTER (WHERE c.has_userless) AS with_userless_approver,
       COUNT(*) FILTER (WHERE c.group_name IS NULL) AS no_group
FROM classified c
GROUP BY 1, 2, 3, 4
ORDER BY 1, 2, 3, 4;
```

On the local stack's database it returns no rows (nothing there is synced); it has not been run
against a synced environment from here.

Tests: `TestRuntimeApprovalStageKind` / `_NeverOutOfState` (the table, and that an unlabeled stage
can never read as out of state or as a customer stage), `TestExcludedMembersSummary`, and against
Postgres `TestChangeRequestSyncedStagesIntegration_*` and `TestChangeRequestEmergencyIntegration_*`
with migrated-shape rows (an Emergency change in Authorize with one stage at position 0, with and without
the CAB group; a CAB-group stage with no label after two others; a stale
position-0 stage on a change that moved on; a position-2 stage naming the customer's contact; an
approver with no user; the counts). Two older tests asserted the position-only reading and were
adapted: `TestChangeRequestIntegration_DecideApprovalDoesNotCascadeOutsideAssess` (the decision is
now recorded with no cascade instead of a 409) and the "unlabelled stage past the first two
positions" case of `StaleApprovals_UnknownStagesAreNotGuarded`.

### Opening an approval stage's assignment group (`GET /groups/{id}`)

The Approval tab's *Assignment group* is a link: it opens the group the stage was
provisioned from and lists who is in it, like ServiceNow's group form and its
"Group Members" tab. Code: `group_detail_repo.go` (`GetGroupDetail`),
`service/group_detail_service.go`, `handler/group_detail_handler.go`; route in
`routes.go`. PostgreSQL data source only (the route is not registered without a
pool, like `GET /teams/{id}/members`).

* **`GET /change-requests/{id}/approvals` gained `assignmentGroup`** on each stage:
  `{id, name}` of `approval_stage.assignment_group_id`, **`null` for the Customer
  Approval / Customer Review stages** (recorded against no group: their approvers are
  the project's registered contacts) and for any stage with no group. Additive:
  `approverName` is unchanged, and the ServiceNow data source always returns `null`.
* **`GET /groups/{id}`** (`id` is a `"group"` id -- the same id space `POST
  /groups/search` lists, since both read the `"group"` table; not a `team` id) returns `{id, name, description, email,
  manager: {id, name}|null, members: [{id, name, email, userType, role}], total}`;
  absent parts are `null`, `members` is `[]` for a group nobody is in, `total` =
  `len(members)`. Unknown id is a 404, a malformed one a 400.
* **Who is listed is the group's `group_member` rows (migration 0140) plus who the
  approval pools provision from.** The `group_member` rows are always included for the
  group's own id, so the page can list members who are not approvers and the stage
  does not provision them. The `team_member` shapes below still apply on top (apart
  from per-change exclusions such as the creator, who is provisioned cancelled but is
  still *in* the group). There are two shapes of pool and the page follows each: an **assigned group** (the Peer and Review stages) is
  `team_member.group_id = <the group's id>` and nothing else (`groupMemberIDs`) -- a
  `team` that merely shares the group's name adds nobody, because its members are not in
  the peer pool either (the seed's Jane Doe sits in the *team* "Example Corp ABT" and in no
  approval group); the **CAB Approval / Devops Approval** groups
  (`namedPoolGroups`; the unused ECAB group is not one) are resolved by name (`namedGroup`): any `team_member` whose
  `group_id` is a `"group"` of that name or whose `team_id` is a `team` of that name. A
  group row with no name matches on its own `group_id` only. **Only active INTERNAL users
  are listed** (`"user".user_type = 'INTERNAL'` and `is_active` not false, NULL counting as
  active) -- the very rule every pool applies (`internalApproverIDs`), so a customer who
  sits in a staff group, a deactivated user or a user with no derivable type is neither
  provisioned nor shown. (The group's own membership is untouched; the page just does not
  promise an approver the stage cannot have.) One row per user (the `lead` role of any of
  their rows wins), name order (case-insensitive; the name falls back to first + last
  name, then the email, so nobody is listed blank). If the pools change -- a new named pool,
  or a different eligibility rule -- change `namedPoolGroups` / `groupDetailMembersSQL`
  with them: the integration tests hold the page against `namedGroup` / `groupMemberIDs`
  narrowed by `onlyInternalApprovers`.
* **Internal callers only** (`RequireInternalCaller`, checked before the id is parsed):
  an external (customer) caller gets 403, so a customer's contacts are never
  enumerable here. The route is not RLS-scoped because `group`, `team_member` and
  `user` carry no row-level security.
* Tests: `group_detail_repo_integration_test.go` (real Postgres, `CHANGE_REQUEST_TEST_DSN`:
  members, order, inactive / customer / typeless users left out, duplicates, same-name
  team/group, unknown id, empty group, and the list held against `namedGroup` /
  `groupMemberIDs` narrowed by `onlyInternalApprovers`),
  `change_request_approvals_group_integration_test.go` (approvals carry the group;
  customer stage `null`; the CAB group page equals the stage's approvers; a customer in
  the assigned group is neither a peer approver nor on its page),
  `TestBuildChangeRequestApprovals_AssignmentGroup`, the service and handler tests.

### Customer project, deployments and deployment products

The change request form's **Customer Project**, **Deployments** (multi-select) and
**Deployment products** (read-only), plus **Category**, the read-only **Customer
Group** (see the next section), **Additional comments** (customer visible) and
**Work notes**. Code: `change_request_links.go` (all rules), `change_request_repo.go`
(create / `patchChangeRequestTx` / `GetChangeRequestByID`); migrations
`0191_change_request_project_links.sql` and
`0192_change_request_drop_environments.sql`. PostgreSQL data source only.

**There is no Environments field.** A deployment already *is* an environment
instance of a project (its role, Primary production / Staging / QA …, is
`deployment.type`, still returned as `type` by the lookup), so a separate
Environments selection only repeated the Deployments one. Migration 0191 first
added an `environment` catalogue and a `change_request_environment` join table
for it; migration **0192 drops both** (`DROP TABLE IF EXISTS`, idempotent) and
0191 itself is untouched (it may already be applied somewhere). `environmentIds`
is refused on every write path (create, PATCH, both services) with the 400
`environmentIds is no longer supported: deployments carry the environment`, and
`environments` is gone from the detail response and the lookup.

*Data model.*

| Field | Storage |
| --- | --- |
| Customer Project | `work_item.project_id` (already existed; create now writes it) |
| Deployments | `change_request_deployment (change_request_id, deployment_id)` |
| Deployment products | `change_request_deployed_product (change_request_id, deployed_product_id)` (the same rows the case form's Product picker lists), stored as a snapshot |
| Category | `change_request.category`; the enum gained `REGULAR_RELEASE_CLOUD`, `HOTFIX_RELEASE_CLOUD`, `DEVOPS`, `CLOUD_COMPUTING` so all 13 API values persist |
| Customer Group | **not stored**: derived live from the project's registered contacts (next section). `change_request.customer_group_id` (migration 0075) is kept but no longer written or read |
| Additional comments / Work notes | `comment` rows of type `COMMENT` / `WORK_NOTE`, `created_by` = the caller's email |

The join tables have FKs with `ON DELETE CASCADE`, a lookup index each and `FORCE ROW
LEVEL SECURITY` (project membership through `work_item.project_id`, like
`work_item_tag`; listed in `rlsProtectedTables`). Neither carried an UPDATE policy
(entity-service only deletes and re-inserts), but `change_request_deployment` is
also csm-sync-service's own junction (its migration 0136, the surrogate-id shape),
and the sync writes it with `INSERT … ON CONFLICT … DO UPDATE`, whose conflict
branch an RLS table with no UPDATE policy refuses for everyone. Migration
**0205** adds the internal-only UPDATE policy on it (the 0190 shape: no
project-member branch, so a customer session is refused as before; no column,
table or type changes). `change_request_deployed_product` is ours alone and stays
without one: `rlsCommandsDeniedOnPurpose` records why. The first deployment (name order)
and its first deployed product are mirrored into `work_item.deployment_id` /
`deployed_product_id` so list views keep working; `deploymentId`/`deployedProductId`
on PATCH cannot be combined with `deploymentIds`.

*Rules (identical on create, PATCH and the lookup).* Violations are 400
`ValidationError`s naming the field and id:

1. `projectId` must exist. `deploymentIds` require `projectId`; each deployment must
   exist, be active and belong to the project.
2. **Deployment products are read-only and derived**: always the active
   (`active IS NULL OR TRUE`) deployed products of the chosen deployments. A caller
   may state `deploymentProductIds`, but only as exactly that set (on PATCH also
   exactly the stored snapshot, so a re-sent value never fails because the
   deployment gained a product since); anything else is "deploymentProductIds is
   read-only: …". Without `deploymentIds` they are refused.
3. Each list holds at most 100 ids; duplicates are collapsed.
4. `customerGroupId` and `environmentIds` are refused (see above and below).

*PATCH.* Arrays replace. `deploymentIds` changed → deployments and products
(re-derived) are rewritten; `[]` clears them. Changing `projectId` while deployments
are stored requires `deploymentIds` in the same request. **Edit window:** deployments and
deployment products can change only until the change is approved (states new, assess,
authorize); from customer_approval/scheduled/implement/review/customer_review/rollback/closed/canceled a
*change* is a 400 ("<field> can no longer be changed: the change request is in state
…") while re-sending the stored value is accepted. They are resolved against the change's
project, which after New is the **frozen** stored one (the single-valued
`deploymentId` / `deployedProductId`, which skip the list rules, are held to the same
window and the same project: `checkSingularDeploymentFields`). **The Customer Project
itself moves in New only**: see "Customer requirements lock" below. Category and the
journal entries are not windowed. A refused
PATCH writes nothing (all in the PATCH transaction). `comment` / `workNote` append a
row each; blank is refused on PATCH and ignored on create. `durationInput` is still
unsupported on this data source.

*Create* runs validation, the insert, the two join tables and the two journal rows in
one transaction (all-or-nothing). The ServiceNow-first path refuses the removed
fields and validates the selection
(`ChangeRequestRepository.ValidateChangeRequestLinks`) **before** calling ServiceNow.

*Lookup.* `POST /change-requests/link-options {projectId, deploymentIds?}` →
`{deployments:[{id,name,type}], deploymentProducts:[{id,name,deployment}], customerContacts:[{id,name,email?}]}`
(`GetChangeRequestLinkOptions`): the project's active deployments, for the chosen ones
the products that follow — computed by the same derivation the writes validate against,
so what it offers is exactly what create accepts — and the project's registered
contacts (the read-only Customer Group, name order, `[]` when none). The route is **internal callers only**
(`internalOnly`, pinned by `TestChangeRequestLinkOptionsIsInternalOnly`): it takes a
project id and returns that project's deployments and customer contacts, so an
external caller must not be able to enumerate other projects through it.

*ServiceNow mirror (dual-write).* `customerGroupId` and `environmentIds` are **no
longer forwarded** (they are no longer accepted, so there is nothing to forward; the
ServiceNow-only service refuses them with the same 400 instead of sending them, and
no longer maps `customerGroup` / `environments` from a ServiceNow read). The ServiceNow
client types still carry `categoryKey`, `comment`, `workNote` (create) and `projectId`,
`comment`, `workNote` (PATCH), which keep being forwarded. They do **not** carry a
project or a deployment *list* (create has neither; PATCH has the single
`deploymentId`/`deployedProductId`), and the product ids PostgreSQL derives are not
ServiceNow records, whose field names and reference tables are not discoverable from
this repository. So `projectId` (create), `deploymentIds` and `deploymentProductIds`
are **stripped from the mirror** like the customer gate flags
(`changeRequestService.createChangeRequestSNFirst` / `PatchChangeRequest`); the
ServiceNow-only service refuses `projectId`/`deploymentIds` instead of dropping them.
Wire them once the ServiceNow field names are known. A change request created in
dual-write mode also gets its comment rows in PostgreSQL; if csm-sync-service syncs
the ServiceNow journal back it may add its own copies.

### Assignment group and assignee on create (dual-write)

`POST /change-requests` under `DATA_SOURCE=postgres-servicenow-dual-write` creates in ServiceNow
first, so every id it sends must be one ServiceNow issued. Two ids the form could offer were not
always: **a group** (the group picker used to list the hand-curated `team` registry, and a team
added by hand, such as an approval team, had no `"group"` row and no ServiceNow group; since
`POST /groups/search` reads `"group"` itself the picker only offers real groups, but a stale form
or a direct API call can still send one) and **a person** (`"user".id` is the ServiceNow sys_id only
for a row synced from there; a user created in this database, a load-test user or one added through
`POST /users`, has a random id). ServiceNow answers either with a bare 404, which the portal backend
shows as "The requested resource was not found!" with nothing naming the field. Found live (CAB
Approval as the group; a `dev-load` user as the assignee), each alone is enough to fail the create.

- **Group** (`groupId`): checked with the rest of the links (`resolveChangeRequestLinks`,
  `ChangeRequestLinkSelection.AssignmentGroupID`) in both the plain-Postgres and the
  ServiceNow-first create, ahead of the write: it must be a row of `"group"`, else a 400 worded
  for the person on the form (`unusableAssignmentGroupMessage`): `The selected assignment group
  cannot be used: it is not an assignment group in ServiceNow, and a change request is created in
  ServiceNow first, so it cannot be assigned to it. Choose another group in "Assignment group".`
  Before this the plain path surfaced the foreign key's own message, which quotes the table.
- **People** (`assignedEngineerId`, `requestedById`), dual-write only
  (`resolveServiceNowPeople`, `WithChangeRequestSNUserLookup`, wired in `routes.go`): one
  ServiceNow user search by id for the distinct ids; an id ServiceNow knows (a deactivated user
  included: an id lookup lifts the active-only default) is sent as it is, so nothing that worked
  can start failing. Any other id is looked up by the `"user"` row's email in ServiceNow (active
  users only) and that account's id is sent instead; none found is a 400 that says who, why and
  which field to change: `The change request was not created: <name> (<email>) has no ServiceNow
  account, so they cannot be assigned this change request. A change request is created in
  ServiceNow first, and ServiceNow does not know them. Choose someone else in "Assigned to".`
  (`... the requester of this change request ... "Requested by"` for `requestedById`; a `"user"` row
  that no longer exists says so). PostgreSQL keeps the caller's own ids (the foreign key is to
  `"user"`). Cost: one extra ServiceNow call per create that names a person (a second only for one
  ServiceNow does not know by id). Only a positive "ServiceNow has no such person" refuses: a lookup
  that fails or cannot answer (ServiceNow slow or down, an upstream error, the `"user"` row
  unreadable) is logged and that id goes to ServiceNow exactly as the caller sent it (not trimmed,
  not lower-cased), as before this check existed, so it cannot stop a create that used to work. A
  refusal is its own return value, not an error: the ServiceNow client reports an upstream 400 as a
  `ValidationError` too, which must not be taken for one. The lookups share a bound of their own
  (`snPeopleLookupTimeout`, 8s) so a slow user search cannot eat the request's 60s that the create
  needs. An id that is padded or not a UUID is refused up front, as the create always refused it, so
  ServiceNow never gets a clean id while PostgreSQL gets padded text.
- **Whatever ServiceNow still does not recognise**: a "not found" from ServiceNow's create cannot
  be about the change request (it does not exist yet), so `createChangeRequestSNFirst` returns it
  as a 400 (`serviceNowUnknownRecordMsg`: "ServiceNow did not recognise one of the records it refers
  to (the assignment group, the person ..., the service, the service offering or the configuration
  item) ... Change one of those fields and try again.") instead of letting the portal show "The
  requested resource was not found!". Nothing has been written to PostgreSQL at that point. Every
  other ServiceNow failure passes through unchanged.
- **Not covered**: `PATCH` `assignedEngineerId` / `assignedTeamId` is Postgres-first with an
  asynchronous ServiceNow mirror, so a person or group ServiceNow lacks is recorded as a failed
  write-back rather than shown to the user (a team without a `"group"` row is refused by the foreign
  key as `assignedTeamId does not refer to an existing record`). The incident and problem create
  and edit forms use the same group picker and are not changed here.
- Tests: `change_request_sn_people_test.go` (every branch, against a fake ServiceNow directory),
  `change_request_links_group_test.go`, and, against real Postgres (`CHANGE_REQUEST_TEST_DSN`),
  `TestChangeRequestCreateIntegration_AGroupThatIsNotAServiceNowGroupIsRefusedInWords`.

### Customer Approval / Customer Review checkboxes

Real ServiceNow's change request form has two checkboxes on creation, **Customer
Approval** and **Customer Review**. They are implemented as
`change_request.customer_approval_required` / `customer_review_required`
(migration `0189_change_request_customer_gates.sql`, `BOOLEAN NOT NULL DEFAULT
false`, idempotent) and the API fields **`customerApprovalRequired`** /
**`customerReviewRequired`** — accepted on `POST /change-requests` and
`PATCH /change-requests/{id}`, returned on the detail response (and the PATCH
receipt). Postgres data source only.

* **They are NOT `is_customer_approval_required` / `is_customer_review_required`.** Those two
  record the customer's *outcome* ("the customer has confirmed"): stamped only by
  the customer's own answer (`applyCustomerStageOutcome`, true only: never by staff,
  see "The customer's outcome flags are the customer's alone" below), and in the ServiceNow scripted API
  only writable while the change is in the matching state (`isCustomerApproved:
  false` there moves it to Cancelled, `isCustomerReviewed: false` to Rollback —
  see `EditChangeRequestDialog.tsx`'s doc comment). The new columns are the
  *requirement*. No code or comment in this repo ties the form's checkboxes to
  the existing columns (the older note that two records with both booleans
  `false` offered different branches points the other way), so they got columns
  of their own. The ServiceNow field names of the two checkboxes are **not
  discoverable from this repo** (the SN client talks to a Choreo API whose
  source is not here), so they are not mirrored: the dual-write mirror strips
  them from the PATCH it replays (and skips the mirror entirely when nothing
  else is in the PATCH); the pure ServiceNow data source ignores them.
* **Approval gate.** Wherever the flow moves a change to Scheduled — CAB
  approval in `DecideChangeRequestApproval` (`approvalGateTarget`), or Request
  Approval on a Standard change (`requestApprovalDestination`; Standard has no
  internal approval to put the gate after, so the gate sits right after Request
  Approval — an assumption) — a change with `customerApprovalRequired` goes to
  **`customer_approval`** instead (never an Emergency change, whatever its box says:
  `effectiveCustomerGates`). There `legalNextStates` is `[authorize,
  canceled]`: only the **customer's own approval** (Customer Portal) schedules the
  change and stamps `is_customer_approval_required = true`; the human PATCH
  `{state: "scheduled"}` is refused (400, from every state, with or without
  `isCustomerApproved`, with or without anybody asked). Cancel is staff's side of
  the customer declining; the customer's own rejection also cancels. The
  `isCustomerApproved: false → Cancelled` behaviour belongs to the ServiceNow
  scripted API and, on the Postgres path, to the customer's own answer.
* **Review gate.** `review` offers `[customer_review, rollback, canceled]` when
  `customerReviewRequired`, else `[closed, rollback, canceled]` (**a behaviour change for
  rows that predate the checkbox: they default to false and Review now offers
  Closed directly instead of both**). A manual `{state: "customer_review"}` is
  refused when not required ("customer review is not required …"), and
  `{state: "closed"}` from `review` is refused when required ("customer review
  is required …; move it to customer_review first"). `customer_review` offers
  `[rollback, canceled]` (`[canceled]` while the contacts are being asked): only the
  customer's own review closes the change and stamps
  `is_customer_review_required = true`; a manual `{state: "closed"}` out of it is a 400.
  No other transition is graph-checked — as before, the PATCH does not enforce a full
  transition graph -- except out of the two customer states (see "There is no
  "Schedule" action" above).
* **Free in New, add-only afterwards** (`validateCustomerGateEdits`, checked under the
  row locks; the whole rule, with its table, is "Customer requirements lock" below). In
  New either box can be ticked and unticked. From Request Approval on a ticked box
  can never be unticked (400 `customerApprovalRequired can no longer be turned off: ...`),
  and an unticked one can still be ticked until the gate it controls has been passed --
  `customerApprovalRequired` while the state is New / Assess / Authorize,
  `customerReviewRequired` up to and including Review -- and only on a change that has
  a Customer Project **with somebody who can be asked** (below: 400 `customer approval is
  required but nobody on this project can be asked ...`). Past the gate a tick is the old 400 (`customerApprovalRequired
  can no longer be changed: the change request has already passed the approval stage
  (current state: X)` / `customerReviewRequired can no longer be changed: the change
  request has already left the review stage (current state: X)`); resending the stored
  value is always accepted. The flag in the same PATCH wins over the stored one for the
  state routing (`{state: "assess", customerApprovalRequired: true}` on a Standard
  change lands in `customer_approval`; closing a required Review in the same PATCH that
  unticks it is no longer possible: the way on is Customer Review).
* **Customer Group: who gives the customer's answer.** See the next section.
* Tests: `TestChangeRequestFlowIntegration_*CustomerGate*` /
  `*CustomerApproval*` / `*CustomerReview*` / `ManualScheduledOnlyFromCustomerApproval`
  (real Postgres, `CHANGE_REQUEST_TEST_DSN`), `TestLegalChangeRequestNextStates`,
  `TestCustomerGateHelpers`, the service tests
  `TestChangeRequestService_*CustomerGate*`, and the csm-portal BFF handler tests.

### Customer requirements lock (what can still be edited once approval is requested)

Decision (the product owner's, 2026-10-06): *who the customer is* (the Customer
Project, from which the read-only Customer Group is derived) and *whether the
customer is asked* (the two creation-form boxes `customer_approval_required` /
`customer_review_required`, the **requirements** -- not the `is_customer_*_required`
outcome stamps) are fixed when the change is created; Request Approval freezes the
project and makes the boxes add-only. Code: `change_request_customer_lock.go` (the
rules, pure functions), the creation-phase gate in `patchChangeRequestTx`,
`validateCustomerGateEdits`, `lockChangeRequestForPatch`, `planChangeRequestLinks`,
`checkSingularDeploymentFields`. **No column, no table, no enum, no migration, no
"reached" marker, no backfill.**

*Creation phase = the stored state is `NEW` (or NULL, a pre-lifecycle row, which counts
as New).* A change can never return to New, so "it is in New" already says "approval has
not been requested". The rule is a pure function of (stored state, stored value,
requested value, whether the change has a Customer Project).

| State | Project change | Project resend | Box off -> on (project stored) | Box off -> on (no project) | Box on -> off | `{state: "new"}` |
|---|---|---|---|---|---|---|
| New / NULL | ok | ok | ok | ok | ok | ok (no-op) |
| Assess, Authorize | **400 frozen** | ok | ok | **400 needs a project** | **400 cannot turn off** | **400** |
| Customer Approval, Scheduled, Implement, Review | **400 frozen** | ok | approval box **400 gate passed**; review box ok | approval **400 gate passed**; review **400 needs a project** | **400** | **400** |
| Customer Review, Rollback, Closed, Canceled | **400 frozen** | ok | **400 gate passed** | **400 gate passed** | **400** | **400** (Rollback, Closed, Canceled: "... cannot be moved") |

(`approvalRequirementEditable` = New / Assess / Authorize, `reviewRequirementEditable` =
everything up to and including Review: the cut-offs are the ones that existed before
the lock. "Project stored" is the **stored** project: none can be set after New. An "ok" in
the box off -> on column of a state after New is "ok **if somebody can be asked on that
project**": otherwise **400 nobody to ask**, rule 4b below, which needs the database and so
is not a column of the pure truth table.)
The same table is `TestCustomerRequirementsLock_TruthTable` (Go, unit, row ids
`<STATE>/<column>`, outcome codes `ok / frozen / cannot-turn-off / gate-passed /
needs-project / return-to-new / final`); the CSM Edit dialog computes the same
rule client-side from the stored (state, flag, hasProject) and keeps a Vitest table with
**the same row ids and outcome codes** (no file is shared between the modules). The server
stays the authority and answers 400.

The rules, in the order they are applied (**the first failing one wins, every refusal is a
400, a refused PATCH writes nothing -- not even the rest of the same request**):

1. `{state: "new"}` on a change that has left New -> `state "new" cannot be set: a change
   request that has left New cannot return to it. Cancel it and clone it instead.` (On a
   closed, canceled or rolled-back change the refusal is the final-state one, `state "new" cannot
   be set manually from closed: a change request that is closed cannot be moved`.)
2. `projectId` that differs from the stored one (NULL -> X included) after New ->
   `projectId can no longer be changed: the Customer Project is fixed once approval has
   been requested (current state: X). Cancel this change request and clone it to use
   another project.` The stored value resent is an accepted no-op (a client that sends the
   whole form back is not punished).
3. A box ticked -> unticked after New -> `customerApprovalRequired can no longer be turned
   off: once approval has been requested a customer requirement can be added but never
   removed (current state: X). Cancel and clone to correct it.` (`customerReviewRequired`
   likewise.)
4. A box unticked -> ticked after New: the gate's own cut-off first (`customerApprovalRequired
   can no longer be changed: the change request has already passed the approval stage ...`
   / `customerReviewRequired can no longer be changed: ... already left the review stage
   ...`), then, when the change has no Customer Project, `customerApprovalRequired cannot be
   turned on: this change request has no Customer Project, and one can no longer be set
   after approval was requested. Cancel and clone it with a project.`
4b. A box turned ON after New (rule 4 let it through: its gate is ahead and the change has a
   project) when the project has **nobody who can be asked** -> `customer approval is required
   but nobody on this project can be asked (no registered contact other than the requester):
   register a contact for the project first` (`customer review is ...` for the review box,
   `customer approval and customer review are ...` when both are turned on in the one PATCH --
   only the boxes being turned on are named). The change would otherwise reach a gate nobody can
   answer. Only the turning-on is judged (`checkTickedBoxCanBeAsked`): a box already ticked, a
   resend, an unticked box, and every other edit are never re-judged, whatever the project's
   contacts have become since.
5. Deployments / deployment products keep the until-implement window and must belong to
   the (frozen) project -- also `deploymentId` / `deployedProductId`, which used to skip
   the list rules: another project's -> 400 `deploymentId does not belong to the change
   request's project: <id>`; a change with no project takes none (`deploymentId requires a
   Customer Project`); a changed value past `implement` -> `deploymentId can no longer be
   changed ...`; the stored value resent is accepted in every state.
6. **Request Approval guard.** `{state: "assess"}` (the Request Approval action) on a change
   still in New is refused when the effective approval box or review box (the request's
   value, else the stored one) is set and the effective project (the request's `projectId`,
   else the stored one) is empty -> `approval cannot be requested: the customer's approval
   and/or review is required but no Customer Project is set, so there is nobody to ask.
   Select a Customer Project first (or clear the requirement).` For every type that can carry a
   box (a Standard change would otherwise land in Customer Approval with nobody to ask; an Emergency
   change's boxes are ignored, so it is never refused for one -- see "Emergency: one CAB stage, no
   customer step"), in the same PATCH
   that clears the box or chooses the project it is accepted, and a RESEND of
   `{state: "assess"}` on a change that already left New is the idempotent no-op it always
   was, even for a legacy change that ticked a box with no project. (The CSM webapp mirrors
   the guard by disabling Request Approval with the reason "Select a Customer Project before
   requesting approval" through `TARGET_BLOCKED_REASON`; that is the CSM webapp's change, the
   server above is the authority.)
7. **Request Approval needs somebody to ask** (the product owner's decision, "Refuse Request
   Approval"). `{state: "assess"}` on a change still in New is refused when the effective approval
   box or review box (the request's value, else the stored one) is set, the effective project is
   set, and that project has **nobody who can be asked** -> `customer approval is required but
   nobody on this project can be asked (no registered contact other than the requester): register a
   contact for the project first` (`customer review is required but ...` for the review box,
   `customer approval and customer review are required but ...` when both are set). It runs AFTER
   rule 6, which keeps its own message and precedence for a change with no project. For every type
   that goes through Request Approval and can ask the customer (Normal waits in Assess, Standard lands
   in Customer Approval or Scheduled; an Emergency change never asks the customer, so it is not refused
   here whatever its stored boxes say); a refused request writes nothing, not even the rest of its fields. **Why:** with no
   staff action that answers for the customer (the Bypass is gone), a change that reaches Customer
   Approval / Customer Review with nobody to answer can only be cancelled (or rolled back from
   Review), an invitation to cancel and clone just to get past a gate.
   - **"Somebody who can be asked" is not a second definition: it is the one the stage
     provisioning uses.** `customerGroupCanBeAsked` = `customerContactUserIDs(project)` -- the
     project's `REGISTERED` portal-user contacts (`PORTAL_USER` project role) whose `"user"` row
     exists and is active (never an `INVITED` / `RE-INVITED` / `DEACTIVATED` contact, never one
     with only the `SECURITY_CONTACT` role, never one whose user is deactivated or missing) --
     and `changeRequestCreatorUserIDs` (the requester never approves their own change), judged by
     `anyContactToAsk`, which `provisionCustomerStage` and the read-only
     `legacyStageWouldBeProvisioned` call too. The refusal therefore predicts exactly the
     "nobody asked" outcome (`..._TheRefusalPredictsTheProvisioningOutcome` proves it, per
     situation, against the provisioning). The stored legacy `customer_group_id` is ignored, as it
     is by the provisioning.
   - **Reads our boxes only.** The requirement is `customer_approval_required` /
     `customer_review_required` (migration 0189), the very read rule 6 uses; the sync-owned
     `is_customer_*_required` and `customer_group_id` are neither read nor written (a migrated
     change in New -- `CHG` number, ServiceNow flags set, our columns false, an unlabeled synced stage --
     is unaffected: `..._AMigratedShapedChangeInNewIsUnaffected`). No new column, table or
     migration.
   - **What is NOT judged.** Only Request Approval (New -> Assess) and the turning-on of a box
     (rule 4b). A change already beyond New is never re-judged: a legacy row seeded in a customer
     state keeps Cancel / Roll back exactly as before and every edit that turns no
     box on goes through; **Re-schedule is the one exception: it asks the customers again, so
     with nobody to ask it is refused** (`..._ALegacyDeadEndRowIsNotRejudged`). **Residual edge, documented and not built for:** every
     registered contact deactivated AFTER Request Approval. The change then reaches the gate with
     nobody asked, which is the dead end it always was (Cancel; Roll back from Customer
     Review; a Re-schedule is refused with nobody to ask; a contact who registers is asked when the stored `projectId` is
     restated) -- `..._ResidualEdgeContactsLeaveAfterRequestApproval`. Emergency changes are out of
     scope here (their boxes are forced off by their own rule); the refusal is type-blind and simply
     never has a box to judge on one.
   - Tests: `change_request_nobody_to_ask_integration_test.go` (the matrix box x situation x action,
     as the superuser, as `csm_app` and on a copy whose approval tables have the sync's enum
     columns), `TestNobodyToAskMsg` / `TestAnyContactToAsk` / `TestBoxesTurnedOnAfterNew` (pure),
     the service row in `change_request_service_lock_test.go`.

**The Re-schedule hole, closed (and the loop no longer reaches it).** A change that reached
Customer Approval necessarily has `customer_approval_required = true`. Re-schedule used to
send a Normal / Emergency change back to Authorize, and before the lock the box could be
unticked there (it was editable until the gate), so the CAB approval that followed
went straight to Scheduled and the customer was never asked about the new plan. The box
cannot be unticked in any state after New, the project cannot be swapped and the change
cannot be sent back to New, and Re-schedule no longer goes back through CAB at all (it keeps
the change in Customer Approval and asks the same contacts again in a fresh stage, the old
one kept as a record, writing no flag).
`TestChangeRequestLockIntegration_RescheduleCannotReopenTheCustomersApproval` proves it for
Normal and Standard (an Emergency change never reaches Customer Approval); `..._CustomerProposalCannotReopenTheApproval` for the
customer's own proposal and WSO2's Accept; `..._CustomerReviewCannotBeReopened` for the review
(a required review cannot be skipped by unticking it to close from Review). Corrections after
New are a **cancel and a clone** (Clone is a create); there is no administrator override.

**Concurrency.** Request Approval and a project edit must not both read "New". The PATCH
that carries a state, a project, a box or a deployment field first locks the `work_item`
row (`SELECT ... FOR NO KEY UPDATE`) and **only then** reads the `change_request` side (state,
model, both boxes, project) in a statement of its own, then locks the `change_request` row:
the order (work_item, then change_request) every other PATCH takes. The strength matters:
a decision locks `change_request` first and then INSERTs `approval_stage` /
`approval_stage_approver` rows whose foreign keys take `FOR KEY SHARE` on the same
`work_item` row, which `FOR UPDATE` refuses -- the PATCH would wait for the decision and the
decision for the PATCH (`deadlock detected`, SQLSTATE 40P01; the lock the old
`planChangeRequestLinks` took, `FOR UPDATE OF wi`, had that hazard for the PATCHes that
carried a project or deployments). `FOR NO KEY UPDATE` is what the PATCH's own UPDATE of
`work_item` takes, excludes another PATCH and lets the decision's INSERT through
(`TestChangeRequestLockIntegration_APatchAndADecisionDoNotDeadlock`, which fails with 40P01
against `FOR UPDATE`). Reading the state in
the same statement as the lock does not work: under READ COMMITTED a join read is answered
from the statement's own snapshot, which is older than the lock's grant (the old
`planChangeRequestLinks` did exactly that). `TestChangeRequestLockIntegration_RequestApprovalRacingAProjectEdit`
stands a transaction in for the Request Approval in progress (it holds the lock and has
moved the state to Assess, uncommitted), starts the project edit, waits until it is blocked
on the lock and only then commits the first one: the edit must be refused, and the test
**fails against the one-statement lock-and-read** (verified by mutation).

**Every write path of these fields** (re-grepped for `UPDATE work_item ... project_id`,
`customer_approval_required =`, `customer_review_required =` and the state writers):

| Writer | What the lock does |
|---|---|
| `PATCH /change-requests/{id}` (`patchChangeRequestTx`) | the only code that updates `work_item.project_id` / the two requirement columns of an existing change: all the rules above (1-7, including 4b) |
| `POST /change-requests` and `CreateChangeRequestFromServiceNow` (SN-first create) | create in New: free (a ticked box with no project, or on a project nobody can be asked on, is accepted; Request Approval is what refuses it). **Clone** is a create. |
| GitHub `CreateFromIssue` | creates in New with the project the issue maps to |
| GitHub `SetState` (`github_mutation_repo.go`) | writes `state` by SQL (it could write NEW); **no caller exists** in the repository; it refuses to move a change out of Customer Approval / Customer Review (a label or an issue event must not answer for the customer), and is otherwise not guarded and not a lock concern until a caller exists |
| `DecideChangeRequestApproval` / `applyCustomerStageOutcome` | write the `is_customer_*_required` **outcome stamps** (true only) and the state moves; never the requirement columns or the project |
| `scripts/csm-compose/seed-entity-service.sql` | the dev fixtures CHG-FIXED-005..008 are upserted (`ON CONFLICT DO UPDATE`) as a reset; every ticked fixture past New has a project (`..._CreatesAreFreeInNew` asserts it) |
| `seed-generator/generate_workitems.go` | random rows: writes only the outcome stamps |
| csm-sync-service (the ServiceNow sync) | see below: not an API caller |

**The outcome flags are the customer's alone, and stay one-way** (verified, no hole):
no staff request can write them any more (`refuseStaffCustomerOutcomeFlags` refuses
`isCustomerApproved` / `isCustomerReviewed` from anyone but the customer, true or
false), the customer's own answer refuses a rejection of a flag already true, and
`applyCustomerStageOutcome` only ever sets true. No create path writes them; the only
writers of `is_customer_(approval|review)_required` are `applyCustomerStageOutcome` (the
customer's answer) and the two dev seed scripts (fixtures and random rows, not a runtime
path).
`TestChangeRequestLockIntegration_OutcomeFlagsStayOneWay`,
`TestChangeRequestNoBypassIntegration_*`.

**ServiceNow dual-write and the sync -- how these writes happen, and the decision.**

* *PATCH is PostgreSQL-first.* `changeRequestService.PatchChangeRequest` calls the repository,
  all rules above run inside its transaction, and only **after commit** is the asynchronous
  mirror dispatched (`snWriteback.Dispatch` -> `snMirror.PatchChangeRequest`) with the request
  minus the PostgreSQL-only fields (both boxes, `deploymentIds`, `deploymentProductIds`, the
  expected window). A refusal returns before the dispatch: **nothing is mirrored and no writeback
  failure is recorded** (`TestChangeRequestService_PatchChangeRequest_RefusalIsNeverMirrored`).
  `projectId` is forwarded as before; it can only arrive as a resend after New. The mirror now
  also gets `plannedStartOn` / `plannedEndOn` in the previous system's `YYYY-MM-DD HH:MM:SS` (UTC) layout
  (`repository.PlannedTimestampForServiceNow`): PostgreSQL accepts RFC 3339 too, which
  the service in front of that system refused, so an RFC 3339 PATCH used to commit and then fail every mirror write.
  **That service takes RFC 3339 itself now** (`snPlannedTimestamp`, which calls
  `repository.StrictMirrorPlannedTimestamp`, the strict sibling of that function for a value nobody has
  judged): on a PATCH (`plannedStartOn` / `plannedEndOn`) and on a create (`plannedStartDate` /
  `plannedEndDate`, and the `durationInput` cross-check) a value with a zone designator is converted to
  the zoneless UTC layout before it is forwarded (whole seconds), a `YYYY-MM-DD HH:MM:SS` value is
  forwarded as sent, and everything else is a 400 with no downstream call: `infinity`, `now`,
  `tomorrow`, a date alone, a zone name (`<field> must follow the format: YYYY-MM-DD HH:mm:ss`); a year
  outside 2000 to 2100 in EITHER layout, the range PostgreSQL holds every planned window to (`... (the
  year must be in 2000 to 2100)`; a zoneless year used to be forwarded as typed); and a ZONELESS value
  with a fractional second (`... (whole seconds only, no fractional second)`: Go's parser takes one
  although the layout has none, so `1999-01-01 00:00:00.5` used to travel as typed and fail downstream
  with an opaque pattern error; an RFC 3339 value with a fraction is an instant and is still converted
  to whole seconds). The mirror's own conversion is unchanged (it hands back what it
  cannot read, right for a window PostgreSQL already judged). The create that writes the previous
  system first hands it the window converted the same way the PATCH mirror does (what PostgreSQL
  accepted, including a zoneless fraction, reaches it as whole seconds, never refused there) and
  PostgreSQL the request as sent. So the data source that talks to the previous system directly and that
  first-writing create accept both layouts, as the PostgreSQL data source does
  (`TestSNPlannedTimestamp`, `TestStrictMirrorPlannedTimestamp`,
  `TestSNChangeRequestService_PatchChangeRequest_PlannedWindowLayouts`,
  `TestSNChangeRequestService_CreateChangeRequest_PlannedWindowLayouts`,
  `TestChangeRequestService_CreateChangeRequest_SNFirstValidatesTheWindowBeforeServiceNow`). The expected window of a
  customer's answer is still PostgreSQL's alone: the service in front of the previous system ignores the two fields.
* *The read prints the fraction the write kept.* The planned window, `customerUpdatedOn` and the work window of the detail
  and the list are printed as RFC 3339 in UTC **with the fractional seconds the stored value has** (`fmtInstantPtr`, RFC 3339 with
  nanosecond digits trimmed: `2030-03-01T09:00:00.123456Z`; a whole second prints as always, so every value the previous
  system wrote and every migrated row reads as before). The write path keeps microseconds (a browser that computes "now plus an
  hour" sends milliseconds), and every answer that names the window it was shown (a customer's approval, Accept, a different
  time, a decline, a Re-schedule: `expectedScheduleConflict`) compares at that precision. Printing whole seconds only would make
  such a window unanswerable for ever: the client echoes `...:00Z`, the stored value is `...:00.123456Z`, and every attempt is
  a 409 `change_request_schedule_changed`, however often the page is read again. Truncating on write was not chosen: it would
  silently change what a client wrote, and the proposal read model (`customerProposal.startOn`) already printed the fraction.
  `TestChangeRequestTimestampEchoIntegration_*` echoes a microsecond window through every one of those answers, on a native and
  a migrated-shaped row.
* *Create is ServiceNow-first* (`createChangeRequestSNFirst`): type, scope and (new) the planned
  window are validated before ServiceNow is called; ServiceNow gets no project / deployments / boxes;
  the PostgreSQL insert (`CreateChangeRequestFromServiceNow`, now normalising the window like the
  portal create) is in New, where nothing is locked.
* *csm-sync-service is a separate service* (its repository is not in this checkout; what is known
  is from the 0190 / 0205 migration headers and entity-service's own notes): it writes its tables
  with plain SQL as an internal caller (`app.is_internal = true`) and **never goes through
  `PatchChangeRequest`, `validateCustomerGateEdits` or any validator here**, so none of the
  refusals can break it. It can move `project_id` or `state` of a change after New (an edit made
  in ServiceNow); the lock does not and cannot stop that, and everything here that depends on the
  project reads the change's *current* one (the Customer Group is derived live; a stale
  designation fails closed). **Decision: the refusals bind API callers only, and no database
  trigger is added** (it would also fire for the sync, whose writes are the source of truth for
  migrated rows, and the user ruled out schema changes). Not verified here (the sync's source is
  not in the checkout): whether it overwrites `customer_approval_required` /
  `customer_review_required` (our 0189 columns, which it has no reason to know) and whether its
  `delete_sync` covers `approval_stage_approver`.
* *Existing rows* are not migrated: a change that is already past New keeps whatever its boxes and
  project are; the rule applies to the edits made from now on, by state. A legacy change that ticked
  a box with no project cannot be given one any more -- cancel and clone.

Tests: `change_request_customer_lock_test.go` (the truth table, rule order, case-insensitive
project resend, the Request Approval guard), `change_request_customer_lock_integration_test.go`
(everything above against Postgres, as the superuser and as `csm_app`),
`change_request_service_lock_test.go` (a refusal is never mirrored). Old tests that encoded the
earlier rule were changed, not deleted: the two "editable until the gate" tests (an untick after New
is now a 400), `CloseFromReviewHonoursTheFlagInTheSamePatch` (unticking in the closing PATCH is
refused; the way on is Customer Review), `PatchEditWindow` (the project moves in New only),
`CustomerGroupFollowsTheProject` (rewritten: the stage follows the contacts of the frozen
project), and every test that ticked a box on a change with no project (`createGated` puts it on a
project with no registered contacts: nobody to ask, and nobody who may answer for the customer --
and Request Approval now refuses that, so a test that needs the dead end uses
`requestApprovalThenContactsLeave` (a stand-in contact that leaves right after Request Approval:
the residual edge) or `legacyInCustomerState` (a row written with SQL, as an older build left it);
the rest moved to a project with contacts, `createAnswerable`).

### An approved change request is read-only (only work notes are added)

Decision (the user's, 2026-10-21): once CAB approval has been received, every field of the change
request is read-only, the implementation plan included; only work notes can still be added. Code:
`change_request_approved_lock.go` (`checkApprovedContentLock`, called in `patchChangeRequestTx` right
after `validateCreationPhaseEdits`), `CodeChangeRequestApprovedReadOnly` (`change_request_approved_read_only`).

- **When:** the stored state is one of `customer_approval`, `scheduled`, `implement`, `review`,
  `customer_review`, `closed`, `rollback` (`changeRequestApprovedStates`). Those are reached only through
  an approval: the CAB approval for Normal and Emergency changes, and Request Approval for a Standard
  change, which is pre-approved and has no CAB stage (so for a Standard change the lock starts at
  Scheduled / Customer Approval). `canceled` is NOT in the set: a change can be cancelled before anybody
  approved it. A pure function of the state, like the customer requirements lock: no column, no marker.
- **What:** a PATCH that CHANGES any field -- title, description, justification, impactDescription
  (compared through `COALESCE(impact_description, risk_impact_analysis)`), implementationPlan,
  rollbackPlan (through `COALESCE(rollback_process, backout_plan)`), testPlan, serviceOutage,
  communicationPlan, affected services / components, rollback duration, impact, priority, category,
  the planned window, assignedTeamId, assignedEngineerId, requestedById, caseId, serviceId,
  serviceOfferingId, isPlanningVisibleToCustomers and the two customer boxes -- is a 400 naming every
  changed field ("description, implementationPlan can no longer be changed: the change request has been
  approved (current state: scheduled), so its fields are read-only; only work notes can be added"), and
  nothing is written, not even the rest of the request. The comparison is one SQL statement
  (`approvedContentQuery`, `IS DISTINCT FROM` per field, ids and enum labels compared as text), so a
  field resent with its stored value is the accepted no-op it is everywhere in this PATCH. The project
  and the type keep their own (earlier, stricter) freezes; the deployments and deployment products are
  held by `changeRequestLinksLockedStates`, whose window now closes at the same point.
- **Still accepted:** `workNote` and `comment`, `state` (the lifecycle), `onHold` / `onHoldReason`,
  `requestApproval`, a Re-schedule out of Customer Approval (`{state: "authorize"}` with a new window:
  the window is exempt for a staff time response, anything else it carries is judged), WSO2's answer to
  a time the customer proposed, and the customer's own answer / proposal (external callers return before
  this). Tags and attachments are other endpoints and are not touched.
- **Order:** after the pure customer-lock rules (a type that is frozen, a box that can never be unticked,
  the Emergency consent rule keep their own words) and before the rules that ask who could be asked
  (`checkTickedBoxCanBeAsked`, `checkRequestedByLeavesSomebodyToAsk`): past the approval no contact would
  make an edit possible, so their words would mislead. **This supersedes the earlier "a customer box is
  add-only until the gate it controls"** after the approval: the review box can no longer be ticked in
  Scheduled / Implement / Review.
- **Not enforced:** the data source that talks to the previous system directly (the PATCH goes there and
  that system decides), and csm-sync-service's own SQL writes. The CSM webapp and microapp disable their
  Edit forms for these states (the webapp keeps a work-note field); the backend is the authority.
- Tests: `change_request_approved_lock_test.go` (states, fields, query, message),
  `change_request_approved_lock_integration_test.go` (every approved state read-only, resend accepted,
  work notes and on hold accepted, refused PATCH writes nothing; editable before approval, NULL and
  canceled), run as a superuser and as `csm_app`. Existing tests that edited an approved change now
  carry `onHoldReason` / a work note as "the rest of the request" (`holdReasonOf`).

### Customer Group: approving / rejecting Customer Approval and Customer Review

A change request's **Customer Group** is **not a group you pick**: it is
derived, live and read-only, from the change request's **Customer Project** — the
project's **registered contacts** (`customerContacts` on the detail response and on
`POST /change-requests/link-options`; the UI label stays "Customer Group"). It is
never stored, so it can never point at another customer's people: a contact belongs
to exactly the project it was registered on. When the change reaches
`customer_approval` / `customer_review`, **those contacts are asked**: a "Customer
Approval" / "Customer Review" stage with one `REQUESTED` row per contact appears in the
change request's approvals, and they answer it **in the customer portal** (customers do
not sign in to the CSM portal, whose Approvals tab only *shows* the stage and its
outcome). Code: `change_request_links.go`
(`customerContactsSQL`, `loadProjectCustomerContacts`, `customerContactRefs`),
`change_request_approval_flow.go` (`provisionCustomerStage`,
`applyCustomerStageOutcome`, `customerStageSpec*`).

* **Who is a customer contact.** A `project_contact` of the change request's
  `work_item.project_id` in state **`REGISTERED`** holding the **`PORTAL_USER`**
  project role (through `project_contact_group` → `project_group_role` →
  `project_role` — the very chain `callerIsRegisteredPortalContact` uses
  for "a registered contact with role X on project Y"), whose `"user"` is active.
  The name/email/user come from `account_contact.user_name` matched
  case-insensitively to `"user".user_name`, as in `ProjectContactRepository`
  (a contact with no `"user"` row is listed with its contact email but cannot
  hold an approval). `INVITED` / `RE-INVITED` / `DEACTIVATED` contacts, contacts
  holding only `SECURITY_CONTACT`, and deactivated users are not in the group.
  Empty (`[]`, never null) when the change request has no project or the project
  has no such contact. `change_request.customer_group_id` (migration 0075) is no
  longer written or read; a stored legacy value is ignored (also for approvals).
* **API.** `customerGroupId` is **no longer accepted** on create or PATCH (any
  value, `null` included): 400 `customerGroupId is no longer accepted: the customer
  group is derived from the customer project's registered contacts`
  (`RejectRemovedCreateFields` / `RejectRemovedPatchFields`: in the service before
  anything else — so before ServiceNow is called — and again in the repository).
  The detail response drops `customerGroup` for `customerContacts:
  [{id (project_contact.id), name, email?}]` (name order).
* **Eligible approvers** = the contacts' active users minus the CR's creator (listed
  `CANCELLED` like on every other stage; they can never decide). The
  INTERNAL-only rule does **not** apply to customer stages (the contacts are
  external).
* **Stages.** Entering `customer_approval` writes an `approval_stage`
  `checkpoint_label = "Customer Approval"`, **`assignment_group_id` NULL** (the
  group is not a `"group"` row), one `REQUESTED` `approval_stage_approver` per
  eligible contact; entering `customer_review` the same with `"Customer Review"`.
  Entry points (all call `provisionCustomerStage`): CAB approval cascade (Normal),
  Request Approval on a Standard change, the `{state: "customer_review"}` PATCH,
  and any PATCH that carries `state` **or `projectId`** (after New an equal `projectId`
  is the accepted no-op write that still re-derives the contacts, see below). The stage kind rides on
  `checkpoint_label` (`stageKindCustomerApproval` / `stageKindCustomerReview` in
  `classifyApprovalStage`) — **no migration**. The approvals read response shows
  them under those labels, `approverName` = `"Customer Group"` (the fixed
  `customerGroupDisplayName`), `approverType` `STATIC_GROUP`. The Customer stages
  are excluded from the internal checkpoint ordinal count in
  `provisionApprovalStage`, so the Review stage of a Normal change is still
  created after a Customer Approval stage exists.
* **Decisions** go through `DecideChangeRequestApproval` (first responder wins,
  siblings cancelled, `canDecide` true only on a member's own `REQUESTED` row).
  Outcomes, applied in the same transaction:

  | Stage | Approved | Rejected |
  |---|---|---|
  | Customer Approval | `scheduled`, `is_customer_approval_required = true` | `canceled` |
  | Customer Review | `closed`, `is_customer_review_required = true` | `rollback` |

  Rejected review -> `rollback` (which also cancels the change's still-requested
  approver rows): the same state a human reaches with the manual Roll back
  action from `review` / `customer_review` (see "Roll back" above), and
  `canceled` for a declined approval matches the ServiceNow `isCustomerApproved:
  false` semantics. **`rollback` is terminal** (`legalNextStates` none). The decision comes from the approval, so the flag is stamped by the outcome itself
  (`applyCustomerStageOutcome`; the decider is a project contact).
* **A non-contact** (or anyone without a `REQUESTED` row) deciding on a change
  waiting on its live customer stage gets a **403** `only members of the
  customer group (the registered contacts of this change request's project) can
  approve or reject the customer's approval|review of this change request` (the
  creator keeps "the creator of a change request cannot approve it"); elsewhere
  the old 404 "no pending approval found" stays. **Customer A's contacts can
  neither be asked about, nor decide, customer B's change request.**
* **Who answers: the customer, in the customer portal — never in the CSM portal.**
  `DecideChangeRequestApproval` decides as the caller's own `"user"` (resolved from the
  `x-user-id-token` email) and only on their own `REQUESTED` row, so a registered
  contact's token is accepted by the entity service. Customers do **not** sign in to the
  CSM portal (`apps/csm-portal`; its BFF routes `POST /change-requests/{id}/approvals/decision`
  as `PermWrite`, the `cs_engineer` / `admin` roles, for internal approvers), so a CSM user
  is never an approver of a customer stage and the CSM Approvals tab only displays the
  stage's rows and the outcome. The customer answers from the customer portal
  (`apps/customer-portal`: its change request page's Approve / Reject, and its backend-v2,
  which routes the same `GET /change-requests/{id}/approvals` and `POST .../approvals/decision`
  and forwards the customer's `x-user-id-token`). Do not write a test that signs a customer
  in to the CSM portal. The CSM Playwright specs apply a customer's answer server-side
  instead (`apps/csm-portal/webapp/tests/e2e/utils/customerPortalDecision.ts`: a mock-oidc
  ID token for the contact, sent to this endpoint; or `customerDecides` on the fake API) and
  assert what the CSM page then shows — the deciding contact's row Approved / Rejected, the
  others' Cancelled, the change Scheduled / Closed / Canceled / Rollback. With a live stage
  `legalNextStates` offers `authorize` (Re-schedule / Propose a different time, `customer_approval`
  only; the state does not move) and `canceled` (the manual `scheduled` / `closed` is refused, with
  or without a live stage).
  The ServiceNow workflow is the same shape (customer-side approvers answer in ServiceNow).
* **The customer's two ways to answer are one decision.** The customer portal's
  backend-v2 reaches entity-service with the customer's own `x-user-id-token` through
  either `POST /change-requests/{id}/approvals/decision` or `PATCH
  /change-requests/{id}` (`{isCustomerApproved}` / `{isCustomerReviewed}`: the portal's
  Approve / Reject buttons -- the contract it was built against ServiceNow with). Both
  end in the same code and leave the same state, flags and rows; see "Customer answers
  through PATCH" below. backend-v2 lets customer-side roles reach both routes through a
  narrow `decide` permission (`apps/customer-portal/backend-v2/CLAUDE.md`); who may
  answer *which* change is decided here, not there.
* **Nobody to ask: no stage, and no way for staff to answer for the customer.** A project with no
  eligible contact (a ticked box needs a project since the lock: Request Approval is refused without
  one, and **refused when the project has nobody who can be asked** since "Refuse Request Approval"
  -- rule 7 of the lock; a change with no project can still be met on rows that predate the lock; a
  project whose only contact is the creator; a legacy change with contacts but no stage yet; every
  contact deactivated after Request Approval, the residual edge): **no stage**.
  `customer_approval` is `[authorize, canceled]` and `customer_review`
  `[rollback, canceled]`, and a manual `{state: "scheduled"}` / `{state: "closed"}` is a **400**
  exactly as with a live stage (see "There is no "Schedule" action"): the customer's approval /
  review can only be given by the customer in the Customer Portal. Such a change waits: staff can
  Cancel it, Roll it back (`customer_review`, nobody is being asked), or have a contact
  registered (a Re-schedule is refused with nobody to ask) and restate the stored `projectId` in a PATCH, which asks
  them (`TestChangeRequestLockIntegration_NoContactsReachedTheStage`,
  `TestChangeRequestNoBypassIntegration_ANobodyToAskChangeIsAskedOnceAContactRegisters`). A legacy
  change that already waits in the state with contacts but no stage gets its stage from the
  customer's own first act ("An in-flight legacy change request" below). **Decided: Request Approval
  refuses a change whose project has no eligible contact (and so does turning a box on after it), so
  a change created through the portal cannot reach this dead end except by the residual edge or as a
  legacy row.** With a live
  stage, `legalNextStates` is `[authorize, canceled]` at `customer_approval` and `[canceled]` at
  `customer_review` (the manual `rollback` is withdrawn: `state "rollback" cannot be set manually:
  the customer's review has been requested from the customer group (the registered contacts of the
  change request's project) and is given by one of them approving or rejecting it in the change
  request's approvals (POST /change-requests/{id}/approvals/decision)`). Cancel stays available and
  cancels the pending rows.
* **Contacts changed later** (`provisionCustomerStage`, idempotent, under the
  `change_request` row lock; the stage is compared with the project's *current*
  eligible contact set). The Customer Project itself can no longer change after New
  (the lock), so what follows is about the contacts of the frozen project: a PATCH
  that carries `state` or `projectId` -- after New an equal `projectId` is an
  accepted no-op write that still re-derives the group, the way to tell a change in
  Customer Approval / Customer Review about a contact who registered or left since
  -- re-reads them. A contact registered / deregistered while a stage is live ->
  the old stage's `REQUESTED` rows are `CANCELLED` and a new stage is provisioned for
  who is registered now (never two live stages; the old stage stays as a record);
  nobody eligible -> pending rows cancelled, nobody asked; resent / unrelated
  PATCH -> nothing. A stage already approved/rejected is never re-provisioned.
  (`TestChangeRequestFlowIntegration_CustomerGroupFollowsTheProject`; it used to move
  the project around while a stage was live, which the lock refuses.)
* **ServiceNow.** Not mirrored beyond the existing decision replay
  (`approval_decision` writeback); no ServiceNow field names for customer-group
  approvals are guessed. The pure ServiceNow data source's offered states are filtered
  like PostgreSQL's (`withoutCustomerOutcomeStates` offers no `scheduled`, and no `closed`
  from `customer_review`); the rest of that source is unchanged.
* **ServiceNow impact.** The dual-write mirror used to forward `customerGroupId`;
  it no longer does (nothing to send). Pure-ServiceNow reads no longer map
  `customerGroup`.
* Seed: `scripts/csm-compose/seed-entity-service.sql` seeds two customers — Example
  Corp (project 401, registered contacts dave.mendis and erin.jayawardena) and Other Corp
  (project 402, registered contact sam.other) with the `PORTAL_USER` role /
  "General Access" project group they hold — and CHG-FIXED-007
  (`customer_approval`) / CHG-FIXED-008 (`customer_review`) on project 401 with
  their stages (no assignment group). See "Local seed personas" below.
* Tests: `TestChangeRequestFlowIntegration_CustomerGroup*`,
  `_StoredCustomerGroupIsNoLongerUsedForApprovals`, `_SeedCustomerGroupFixtures`,
  `TestChangeRequestScopeIntegration_CustomerContactsAreDerivedFromTheProject`,
  `_CreateRefusesRemovedFields`, `_PatchRefusesRemovedFields`,
  `_LinkOptions` (real Postgres), `TestRejectRemovedChangeRequestFields`,
  `TestCustomerStageSpecs`, `TestWithoutStaffRollbackWhileCustomerReviewPending`,
  `TestCustomerStageManualRefusal`, `TestRefuseStaffCustomerOutcomeFlags`,
  `TestRefuseStaffExitFromCustomerState`, `TestClassifyApprovalStage`,
  `TestChangeRequestNoBypassIntegration_*` (every situation that used to allow the
  bypass, the exact `legalNextStates` table, the exits that stay).

### Customer visibility and the cutover

**A customer sees a change request only when it was designated to them.** The rule
(`change_request_visibility.go`, the one place it is spelled) for every caller that is
not `Unrestricted` -- customers, and staff who also hold a customer record
(`HasInternalAccess` without `Unrestricted`) -- is: they are a **registered contact of
the change request's CURRENT project** AND either

1. **it was designated to them**: they hold, or ever held, an `approval_stage_approver`
   row (`REQUESTED`, `APPROVED`, `REJECTED` or `CANCELLED`; the sync's `NOT_REQUESTED` /
   `NOT_REQUIRED` / `NOT_ENTITLED` mean "not asked") on a **"Customer Approval" /
   "Customer Review"** stage of it. Designation is per person and permanent: it is made
   when the stage is provisioned (`provisionCustomerStage`), nothing in this codebase
   deletes an approver row (`reconcileStaleApprovers`, `cancelLiveCustomerStages`,
   migration 0193 only move `REQUESTED` to `CANCELLED`), so the change request stays
   visible in **every** later state -- Scheduled,
   Implement, Review, Customer Review, Closed, Rollback, Canceled (and Authorize, for an old-flow
   proposal still in flight) -- to the contact who
   answered *and* to the siblings whose row the answer Cancelled; a contact who
   registers **after** the stage was provisioned was never asked and does not see it;
   moving the change request to another project takes it from the old project's
   contacts (and gives it to nobody in the new one: nobody there was asked), moving it
   back gives it back; or
2. **it is legacy** (below): visible to the project's registered contacts in the states
   customers have always seen -- everything past Authorize (Scheduled, Customer
   Approval, Implement, Review, Customer Review, Rollback, Closed, Canceled), **never**
   New / Assess / Authorize or a NULL state.

Not visible means *absent* -- from the list, its total, the aggregate, the stat cards,
the calendar, the exports -- and **404 `change request not found`** on every by-id
read and write (detail, approvals, decision, PATCH of any field, comments, attachments),
the same answer for a change request that does not exist, so an id cannot be probed.
This supersedes the earlier interim state narrowing (backend-v2's
`restrictToCustomerVisibleStates`, the webapp's `EXCLUDED_ALLOWED`) **on the Postgres
data source**, where it must be removed with it -- left in, it would keep hiding a
designated change request in Authorize: with this rule a designated change request in
Authorize is shown and a non-designated one in Customer Approval is not. The ServiceNow
data source has no designation, so the state list stays there, applied by this service
(see "The ServiceNow data source" below), not by a BFF or a webapp.

**Where it is enforced: Go SQL, not a row-level-security policy.** The legacy test needs
the state, the creation time and a configured instant; a policy would need a new session
setting on every statement (`queueIdentity`, `setCallerIdentity`) and `CREATE POLICY`
takes `ACCESS EXCLUSIVE` on `work_item` (migration 0190's header records 0147 deadlocking
the running sync); and the integration suite connects as a superuser, so an RLS-only
guarantee could not be proven in the normal run. The fragment is **self-contained**: it
binds the viewer's email from the Go context identity (never the `app.viewer_email`
setting, which six mid-transaction `setCallerIdentity(Unrestricted)` calls blank) and
checks project membership itself, so it holds for a superuser connection and a restricted
role alike; RLS stays what it was, a second coarser line underneath. A restricted caller
with no email matches nothing (`FALSE`). `a, b` below are the `work_item` / `change_request`
aliases, `$e` the lower-cased email, `$c` the cutover instant (NULL when unset):

```sql
a.project_id IN (SELECT pc.project_id FROM project_contact pc
                  WHERE LOWER(pc.email) = LOWER($e) AND pc.state = 'REGISTERED')
AND (
  a.id IN (SELECT ast.work_item_id
             FROM approval_stage_approver asa JOIN approval_stage ast ON ast.id = asa.stage_id
            WHERE ast.checkpoint_label IN ('Customer Approval', 'Customer Review')
              AND asa.state IN ('REQUESTED', 'APPROVED', 'REJECTED', 'CANCELLED')
              AND asa.approver_user_id IN (SELECT u.id FROM "user" u WHERE LOWER(u.email) = LOWER($e)))
  OR (b.state::text IN ('SCHEDULED','CUSTOMER_APPROVAL','IMPLEMENT','REVIEW','CUSTOMER_REVIEW',
                        'ROLLBACK','CLOSED','CANCELED')
      AND ($c IS NULL OR a.created_on < $c))
)
```

Every subquery is uncorrelated, so Postgres evaluates each once (a hashed subplan);
`idx_user_email_lower` (migration 0192_user_email_lower_index) and
`idx_approval_stage_approver_approver_user_id` serve the designation lookup. The labels
and the state lists come from the Go constants and a test pins them
(`TestCRVisibility_*`).

**Per path, as implemented** (`TestChangeRequestVisibilityIntegration_*` asserts each, in
every state, for each persona):

| Path a customer can reach | Enforcement |
|---|---|
| `POST /change-requests/search` (list, total, calendar, CSV / PDF export, header search, stat-card filters) | the fragment in `SearchChangeRequests` (count and page) |
| `POST /change-requests/aggregate` (not routed by backend-v2) | the fragment in `AggregateChangeRequests` |
| `GET /change-requests/{id}`, and the PATCH receipt (the same read) | the fragment in `GetChangeRequestByID`'s single SELECT: 404 |
| `GET /change-requests/{id}/approvals` | `requireVisibleChangeRequest` first: 404 (it used to answer an empty 200, which confirmed the id existed) |
| `POST /change-requests/{id}/approvals/decision` | the guard is the first statement of `DecideChangeRequestApproval`'s transaction, before any lock |
| `PATCH /change-requests/{id}` (an answer, a proposed time, any other field) | the guard is the first statement of `PatchChangeRequest`'s transaction, **before** `classifyExternalPatch`: a hidden change request is a 404 even for a field no customer may set (it would otherwise be the 403 that confirms it exists) |
| `GET /projects/{id}/stats/change-requests`, `GET /projects/{id}/stats` (outstanding count) | the fragment in `ChangeRequestStateCounts`, `ChangeRequestResolvedBuckets` and the change request part of `OutstandingCounts`; the service counts Authorize as outstanding **for a customer only** (`crOutstandingStatesFor`), so the card matches their list |
| `/comments`, `/comments/search` with `referenceType: change_request`, and the by-comment-id operations (get, edit, delete, edit history) | `requireVisibleReference` (create, search); a `NOT EXISTS (hidden change request)` condition on the by-id statements |
| `POST /cases/{id}/comments` and the other case endpoints that act on **whatever work item an id names**: comments search, tags, watch list, `POST /attachments/search` with `referenceType: change_request`, `PATCH` parent | `rejectHiddenChangeRequest` / `requireVisibleChangeRequest` in `caseRepo` (customer portal's backend-v2 forwards `POST /cases/{id}/comments` for any id, so a change request's id could be passed); `UpdateCaseParent` is now restricted to case-like types |
| change request attachments | not reachable through the customer portal (`authorizeAttachmentAccess` forces `case` / `deployment`); the entity-level search is guarded as above |
| `POST /change-requests`, `/link-options` | `internalOnly` (route) |
| incidents, problems, SLAs | `internalOnly`; their joins only name a linked change request |
| global search, case activities | case-like types only |
| customer notice mail (approval requested, plan-date answer) | `CustomerNoticeEmails`: the **designated contacts** (registered, with a customer-stage approver row), not every contact of the project; a legacy change request nobody was asked about keeps the project audience |

`TestChangeRequestVisibilityLint_*` (an AST lint in the style of the row-level-security
bypass lint) fails the build when an exported repository function touching a change
request or its approvals neither applies the fragment / guard nor carries a
`// crvis:<reason>` comment, and when a method of the customer-facing interfaces is
unclassified.

**The ServiceNow data source (`DATA_SOURCE=servicenow`, the pure one).** Nothing is
designated to a customer there (ServiceNow runs the approvals; this service asks nobody),
so every change request is legacy by definition and the rule is only its state list:
everything past Authorize, **never New / Assess / Authorize**. ServiceNow's own search
does not apply that list: it returns every state a caller names and, for a caller that
names none, every state there is. The customer portals used to hide the three by never
asking for them (the webapp's allowed-state list), which no caller that asks differently
(the microapp's "all" tab sends no state at all, a direct API call) was held to, so
`sn_change_request_customer_view.go` applies the rule here, for every caller that is not
staff:

* a search or aggregate is sent only the visible states (`customerChangeRequestStates`):
  the requested ones that are visible, **every visible state when none is named** (never
  "no state filter"), and a request that names only hidden states is answered with an
  empty page without a request to ServiceNow; validation (a malformed state is still a
  400) runs first;
* what ServiceNow answers is checked again: a change request in a state that is not in the
  visible list (also one this service has no word for) is dropped and not counted, and the
  number dropped is logged (`dropHiddenChangeRequests`; nothing is expected to be dropped);
* `GET /projects/{id}/metadata` leaves New, Assess and Authorize out of
  `changeRequestStates` (by ServiceNow key or by label), so the state filter a BFF builds
  from it cannot name them, and `GET /projects/{id}/change-requests/stats` leaves their
  rows out of `stateCount`.

"Staff" is a request whose scope is `Unrestricted`: `callerIdentityMiddleware` already
resolves every request once (`AccessService.ResolveScope`: the CSM portal's backend for a
user of `CSM_PORTAL_USER_DOMAIN`, the `M2M_CLIENT_IDS` clients, an INTERNAL user where a
database is there to look them up) and attaches the scope to the context, and
`customerViewApplies` reads it. **Every other request, including one for which no scope
could be resolved (no identity, an unknown client, the customer portal's client with no
database to look the user up in), gets the customer view: fail closed**; the customer
portal's own client is never unrestricted, even if it is also listed as machine-to-machine
(`ResolveScope` checks it first). This is the line the Postgres rule draws (`crViewer`), so
a deployment of the data source that talks to the previous system directly shows its staff New / Assess / Authorize exactly when they resolve
as unrestricted for every other scoped endpoint; `TestServiceNowRouter_*` drive the real
router and fail if that stops being true. They run without a database, where a customer's
scope is never resolved at all, so the case of a customer whose scope *is* resolved (a
deployment of that data source that also has a database to look the user up in) is pinned
separately: `TestCallerIdentityMiddleware_*` (`identity_middleware_test.go`) fail if the
middleware hands such a scope on as anything but restricted.

Not changed on this data source, by design or for want of a source: the by-id reads and
writes (detail, approvals, decision, PATCH, comments) stay ServiceNow's own decision (a
customer needs the id, which only a list gives them; ids are not guessable); the counters
of the change request stats (`totalCount`, `outstandingCount`, `activeCount`,
`actionRequiredCount`) are computed by ServiceNow over every state and are passed through
(backend-v2 leaves the same three *rows* of `stateCount` out too, by ServiceNow key, as a
second line). Tests:
`sn_change_request_customer_view_test.go` and `server/sn_change_request_customer_view_route_test.go`
(a fake ServiceNow that answers every state whatever it was asked; the second drives the
real router), and `TestChangeRequestVisibilityIntegration_NamingAStateNeverWidens*` for the
Postgres data source (naming a state only narrows).

**Legacy and `CR_STRICT_VISIBILITY_FROM`.** Change requests migrated or synced from
ServiceNow, and the ones raised before this rule, were never asked through our flow:
they carry no customer-stage rows (and `customer_approval_required` /
`customer_review_required` are false on migrated rows), so "designated" alone would hide
every one of them from the customers who see them today. No existing column says where a
row came from (`created_by` is an email on both, `sn_sys_id` columns exist on other
tables only, number series and id shapes are unsafe) and no column may be added, so the
one deterministic marker is **time**: `work_item.created_on` against the instant in
**`CR_STRICT_VISIBILITY_FROM`** (RFC 3339 with a zone). Created **before** it = legacy;
at or after = strict. **Unset or empty = no cutover: every change request is legacy**
(today's visibility; the safe default and the rollback; a WARN is logged at startup,
because it is also how a deployment that means to be strict silently is not). The local
compose stack sets `2000-01-01T00:00:00Z`, so the seed and the specs are strict. An
unparsable value refuses to start (`Config.Validate`); `CRVisibilityFromConfig` fails
**closed** (strict from the epoch) should it ever be reached without `Validate`.

Release procedure: set it **once per environment** to that release's own instant, never
move it, and leave it unset to roll back. Known failure modes, deliberately accepted:

* A change request **raised directly in ServiceNow after the instant** counts as new but
  never passed our flow: it has no customer rows, so strict mode **hides it from
  customers** until it reaches a customer state *through us* (`provisionCustomerStage`
  designates it then). Decide per environment whether to leave the variable unset until
  ServiceNow raising stops.
* **Native change requests on dev older than the instant** count as legacy.
* **Each environment needs its own value**; **moving the instant flips existing rows
  retroactively** (earlier = more strict, later = more legacy).
* The sync rewrites `created_on` from ServiceNow: skew matters only for rows created
  within the sync's skew of the instant.
* A contact who is a **registered** contact of a legacy change request's project but was
  not asked sees it past Authorize (as before); in Authorize they do not, unless the
  customer-stage rows designate them.

**An in-flight legacy change request with no live customer stage** (the user's
`CS-PORTAL-000026 "Demo Test 1"` on Lumen Works Platform: in Customer Approval since an
older build) used to answer **409 "nobody asked"** to the customer's Approve. Now the
customer's first act -- an answer (`answerCustomerStageViaPatch`), a proposed time
(`proposeCustomerTime`) or a decision (`DecideChangeRequestApproval`) -- calls
`ensureCustomerStageForLegacy` in **its own transaction**, which provisions the stage
through the same `provisionCustomerStage` the normal path uses (every registered
`PORTAL_USER` contact of the project, one `REQUESTED` row each, the creator listed
`CANCELLED`), which also **designates** them: the change request stays visible after the
act (the answer's `SCHEDULED`; the proposal's change stays in `CUSTOMER_APPROVAL`, WSO2's
acceptance schedules it). It acts only when the caller is a customer (never
staff), the change request is legacy, it is in Customer Approval / Customer Review right
now, **no live stage** exists for that state (an existing live stage is never touched),
and the caller is a registered `PORTAL_USER` contact of its own project;
`provisionCustomerStage` re-checks under `FOR UPDATE OF cr`, so concurrent customers
provision exactly once (`..._LegacyInFlightGetsItsStage/two_customers_answering_at_once`),
never reopens a stage that was decided, and a refused act rolls its provisioning back with
it. `customerCanAnswer` is **true** for the contacts such a stage would ask, computed
read-only (`legacyStageWouldBeProvisioned`; `GET` never writes). Nothing is backfilled and
the pure ServiceNow data source never reaches this code. **Unverified:** whether
csm-sync-service's `delete_sync` covers `approval_stage_approver` (its repository is not
in this checkout): if it removes our rows, the change request reverts to legacy / hidden
(fail closed) and the next customer act provisions the stage again. All registered
contacts of the project are designated at the first touch (accepted).

**ServiceNow dual-write and the sync.** The visibility rule is a **read** filter: it adds
no write refusals, so the PostgreSQL-first PATCH and its asynchronous ServiceNow mirror
are unaffected, a 404 returns before the mirror is dispatched, and csm-sync-service
(which writes SQL as `app.is_internal = true`, never through these validators) is not
touched. The fragment reads the change request's *current* `project_id`, so a project the
sync moves a change request to strands stale designations (fail closed).

**Cost** (`EXPLAIN (ANALYZE, BUFFERS)` as the non-superuser role on a synthetic copy of
the schema: 400,000 work items, 200,000 change requests, 3,000 projects, 60,000 users,
97,000 approver rows; the viewer a registered contact of 5 projects, project 0 holding
20,086 change requests of which 516 are visible to them). The dominant cost is the
row-level security that already ran per row; the fragment adds almost nothing and, being
selective, often cuts the work the policy does:

| Count query for project 0 | Execution | Buffers |
|---|---|---|
| before this change (RLS + the project hint) | 213 ms | 141,110 |
| strict (cutover long ago: 516 visible) | 90 ms | 16,564 |
| unset (every change request legacy: 14,530 visible) | 221 ms | 167,397 |
| strict, the page query (`ORDER BY created_on DESC LIMIT 25`) | 66 ms | 16,570 |
| the by-id guard | < 1 ms | 55 |

The designation lookup is one hashed subplan over the viewer's own approver rows
(`idx_approval_stage_approver_approver_user_id`, `idx_user_email_lower`). The membership
subquery scans `project_contact` once more per statement (`setViewerProjectIDsSQL` already
scans it once per request; 432 buffers at 25,000 contacts): there is no index on
`lower(project_contact.email)`, and none is added here (no migration).

**Deliberately not done / follow-ups.** No column, table, type or policy was added; if
database-level enforcement is wanted later it needs a policy-only migration numbered after
`git pull` (0206 or later; upstream and this branch use up to 0205), a new session setting
`app.cr_strict_from` on every statement, and the same predicate as a function. The detail
still returns `createdBy` (a staff email) to a customer. Mixed-identity staff on the
customer portal see designated change requests only. The unlabeled-stage classification
hardening for migrated approval stages and the diagnosable "nobody eligible" counts are
the change request lock / dates work's (`change_request_approval_flow.go`), not this
section's.

Tests: `TestChangeRequestVisibilityIntegration_*` (real Postgres,
`CHANGE_REQUEST_TEST_DSN`, run twice -- as a superuser and as the non-superuser
`csm_app`: designated stays visible through the whole lifecycle and in Rollback /
Canceled, per person and permanent, never required the customer, the legacy rule state by
state and instant by instant incl. the cutover boundary, a legacy change request a
customer acted on, an in-flight legacy change request gets its stage (once, concurrently),
internal / BFF / mixed / no-email callers, comments by id, the notice audience, the stats,
the case endpoints), `TestChangeRequestVisibilityLint_*`, `TestCRVisibility*`,
`TestConfig_CRStrictVisibilityFrom`, `TestCRVisibilityFromConfig`,
`TestProjectChangeRequestStats_AuthorizeIsOutstandingForCustomersOnly`.

### A customer's proposed time (a mechanism the previous system already had)

The previous system already models the conversation and the synced schema carries it -- no column, table,
type, state or migration is added by this feature:

* `change_request.customer_updated_on` (migration 0043) = the customer's
  proposed plan **START**;
* `change_request.customer_updated_date_confirmation` (`change_request_confirmation_enum`)
  = **WSO2's answer** (the confirmation of the proposed date), `AGREE` | `DISAGREE`;
* the existing triggers `change_request_reset_confirmation` (0052: a moved proposal clears the
  standing answer) and `change_request_plan_date_comment` (0053: a proposal made while the change is in
  Customer Approval writes ONE customer-visible COMMENT on the change's parent record, and, when the
  parent has a linked GitHub issue, its queue row -- the previous system's own flow, accepted by the user knowingly;
  the proposal runs its write as the system once the customer's access is proven, so the comment passes
  row-level security whatever project the parent is in, `..._TriggerCommentUnderRLS`).

**Open questions, not settled by code** (the safe defaults are what is built; none of them needs a schema
change either way): (1) whether `customer_updated_on` on rows the previous system wrote is a proposed START and whether
its own Agree moves `start_on` to it (the user is checking this against the migrated data; the code
treats it as a start, and the predicate cannot read a finished conversation as a waiting one whichever way the
answer goes, because a waiting proposal needs the change to be in Customer Approval with no answer); (2) whether
the previous system's change request API accepts a manual Scheduled out of Customer Approval and has any field for the two
columns (Accept's mirror is best effort, a proposal is not mirrored: see "What is mirrored" below).

Code: `change_request_customer_proposal.go`. The user's rule: *WSO2 accepts the customer's rescheduled
time from WSO2's end; it must not go through CAB again as there is no change to the CR; accepted, the CR
goes straight to Scheduled.*

**When does a proposal "wait"?** One allowlist predicate, `pendingProposalSQL`, evaluated in SQL under the row
lock by every act and by the detail read (one definition: they cannot drift): the change is in
`CUSTOMER_APPROVAL`; `customer_updated_on` is set, finite and **differs from the planned start**; the
confirmation is NULL; and **no approval but the customer's own is still being asked** -- the only
`REQUESTED` approver rows are on a customer stage (label "Customer Approval", or the stage's group is the
change's `customer_group_id`, the previous system's own record of who the customer is); ANY other `REQUESTED` row (Peer,
CAB, Review -- and a historic "ECAB Approval" --, a stage in a group this service has no name for) blocks it. The whole predicate is
`COALESCE`d, so a NULL state reads false. It never matches a change waiting on a live CAB stage (it is in
Authorize), a closed / scheduled / cancelled one, a date equal to the plan, an answered one, a NULL state. It
does not say WHO wrote the date (the previous system lets WSO2 users write `customer_updated_on` too, and an old one looks
the same): every act that answers a waiting time asks who proposed it (**Who proposed it**, below), and the read model
says so. `TestChangeRequestProposalIntegration_PredicateMatrix` pins native and
migrated-shaped rows, history, a WSO2-written date, a stale date, every kind of blocking approval, a NULL state and
an infinite date.

**The acts** (each one transaction; lock order work_item then change_request, as every PATCH):

| act | who / wire | writes |
|---|---|---|
| customer proposes | external `PATCH {plannedStartOn, plannedEndOn?}` | `customer_updated_on = start`, answer cleared. **Nothing else**: the change stays in Customer Approval, the planned window, the customers' request, every stage / approver row untouched. A proposal is a START: the planned LENGTH is kept; an end that rides with it must be start + length |
| Accept proposed time | staff `PATCH {confirmCustomerUpdatedDate: "agree", expectedCustomerUpdatedOn, expectedPlannedStartOn, expectedPlannedEndOn}` and nothing else, **only for a time a registered contact of the project is recorded as having proposed** (else 409 `change_request_proposer_not_recorded`) | ONE UPDATE: `start_on = proposal`, `end_on = proposal + planned length`, `AGREE`, state `SCHEDULED`; the customers' still-requested rows are closed by `reconcileStaleApprovers`. No CAB, no second ask. **Not written**: `is_customer_approval_required` (no staff action records the customer's approval; the proposal is the customer's own consent), `customer_approval_required`, any stage. `{state: "scheduled"}` stays refused for every staff caller: Accept is another door whose only precondition is the customer's own recorded proposal |
| Propose a different time | staff `PATCH {state: "authorize", plannedStartOn?, plannedEndOn?, expectedCustomerUpdatedOn, expectedPlannedStartOn?, expectedPlannedEndOn?}` while a proposal waits (one a registered contact is recorded as having made) | the window as sent, `DISAGREE`; the customers' request is replaced by a fresh one (`cancelLiveCustomerStages` + `provisionCustomerStage`); the state does not move; no CAB |
| decline | the same with no window (or the planned window restated) | `DISAGREE` only: no state, no stage, no approver row; the customers keep their live request; nobody has to be found to ask |
| Re-schedule | the same with no proposal waiting -- **including a stored time nobody is recorded as having proposed**: it is not answered, so no `DISAGREE` is written against it | the window, the same re-ask, no CAB, no flag (above) |

A staff `{state: "authorize"}` that finds a proposal waiting must name it (`expectedCustomerUpdatedOn`): an old or
racing client never answers a proposal it did not see (409). One sent when none waits is a 409 too. **A stored time
nobody is recorded as having proposed is not a proposal waiting**: a Re-schedule over it needs no
`expectedCustomerUpdatedOn` (a page that showed the stored time may name it; it must then be the stored one, else 409
"the time stored on this change request changed after you opened it"), writes no answer and is refused (400) when it
carries no window ("no customer is recorded as having proposed the time stored on this change request, so there is no
proposal to decline: send the new planned window to re-schedule it") instead of declining a date nobody proposed.
The stored time stays as it was: the Re-schedule changes the planned window only.

**The contract's refusals** (status and exact text; the first failing check wins and nothing is written):

* Accept: 403 for an external caller (the field is outside the customer's four-field whitelist); 400
  `confirmCustomerUpdatedDate must be "agree": to decline a proposal, propose a different time (state "authorize" with
  the new planned window)`; 400 `confirmCustomerUpdatedDate cannot be combined with other fields; only
  expectedCustomerUpdatedOn, expectedPlannedStartOn and expectedPlannedEndOn go with it`; 400
  `expectedCustomerUpdatedOn is required with confirmCustomerUpdatedDate: it names the proposed time you are
  accepting`; 400 `expectedPlannedStartOn and expectedPlannedEndOn are required with confirmCustomerUpdatedDate: they
  name the planned time the proposal replaces`; 409 `a proposed time can only be accepted while the change request is in
  Customer Approval, but it is in <State>`; 409 `no new time proposed by the customer is waiting for a response on this
  change request`; 409 `the customer's proposed time changed after you opened this change request (it is now <RFC 3339>);
  read it again before responding`; 409 `the planned implementation time of this change request changed after you opened
  it (it is now <start> to <end>); read it again before responding`; 409 `nobody is recorded as having proposed this time
  (it may have been written by someone at WSO2 or left over from an earlier cycle), so it cannot be accepted: use "Propose
  a different time" to ask the customer to approve a time` (**`errorCode: change_request_proposer_not_recorded`**: no
  staff action stands in for the customer's consent, so a time that no registered contact of the project is recorded as
  having proposed is never accepted; see **Who proposed it**); 400 `change request is on hold; take it off hold
  (onHold: false) before changing its state`; 409 `the time the customer proposed (<RFC 3339>) has already passed, so it
  cannot be accepted: use "Propose a different time" to ask the customer to approve another time`; 409 `the planned window
  has no length, so the customer's proposed start cannot be applied to it: use "Propose a different time"`; 409 `the time
  the customer proposed (<RFC 3339>) is too far ahead to be accepted: the window would end after the year 2100 (<end>),
  so use "Propose a different time" to ask the customer to approve another time` (`customer_updated_on` is a column
  the previous system writes too; a customer's own proposal never gets there, `proposeCustomerTime` refuses it, but Accept
  writes the window it gives, which is held to the range every planned window is:
  `TestChangeRequestProposalIntegration_AnAcceptStaysInsideTheRangeOfEveryWindow`).
* Propose a different time / Re-schedule: the existing refusals plus 400 `customer approval is required but nobody on this
  project can be asked (...)` (a changed window only); 409 `the customer proposed a new time (<RFC 3339>) after you opened
  this change request; read it again to accept it or propose a different time`; 409 `the customer's proposed time is no
  longer waiting for a response; read the change request again`; 400 `the time you are proposing is the one the customer
  proposed: use "Accept proposed time" instead`; and, only over a stored time nobody is recorded as having proposed (not
  a proposal waiting): 409 `the time stored on this change request changed after you opened it (it is now <RFC 3339>);
  read it again before responding` and 400 `no customer is recorded as having proposed the time stored on this change
  request, so there is no proposal to decline: send the new planned window to re-schedule it`. While a proposal waits
  "Time Change = Yes" becomes "differs from the proposal" (the window may equal the plan: "keep our time" is a decline).
* The customer's proposal: see "Propose new implementation time" below. A customer who proposes exactly the time that is
  stored when nobody is recorded as having proposed it gets 400 `that time is already stored on this change request,
  although nobody is recorded as having proposed it: propose a different start` (not "already proposed and waiting for
  WSO2's response": it is not a proposal, and writing the same value again could not make them its proposer).
* A staff `expectedPlannedStartOn` / `expectedPlannedEndOn` / `expectedCustomerUpdatedOn` may only accompany Accept or a
  staff `{state: "authorize"}` (400 otherwise).

**The read model** (`domain.ChangeRequestCustomerProposal`, `customerProposal` on the detail and the PATCH receipt;
omitted when `customer_updated_on` is NULL or infinite): `startOn` (RFC 3339, with fractional
seconds only when there are some, so it goes back as `expectedCustomerUpdatedOn` unchanged), `answer` (`pending` |
`agreed` | `disagreed` | `unanswered`), and while pending: `endOn` (start + the planned length), `proposerRecorded`,
and, for a staff reader, `proposedByName` / `proposedByEmail` / `proposedOn` (only when `proposerRecorded`), `canAccept`
and `acceptBlockedReason` (on hold / the proposed start has passed / no length to keep / the window would end beyond the range every window is held to, in the words of the refusal); for
an external reader `proposedByViewer` and no names. **A stored time that nobody is recorded as having proposed** (a date a
WSO2 user wrote in the previous system, an old one, or -- see **Who proposed it** for when -- a proposal edited over since)
reads, for staff, `answer: pending` with `proposerRecorded: false`, `canAccept: false` and `acceptBlockedReason` the
refusal's own words ("nobody is recorded as having proposed this time ..."), and the pages say the proposer is not
recorded; **for a customer it reads `answer: "unanswered"` (history) with nothing that says a time waits** -- no customer
is told WSO2 is deciding on a time they did not propose. The planned window of a pending proposal is still what WSO2
planned: nothing shows an unaccepted time as the plan. The proposal facts are read under the system identity: the caller was already shown the change by the visibility-gated
read, and what comes out is a handful of derived facts, never a row. `legalNextStates` is unchanged for every state.

**Who proposed it** (`resolveProposer` for the acts, `readProposer` for the read;
`TestChangeRequestProposalIntegration_AcceptNeedsARecordedProposer`, `..._AStoredTimeNobodyProposedIsNoProposalToAnswer`,
`..._AStoredTimeNobodyProposedInEveryShape`, `..._AGenuineProposalAfterAnUnrelatedStaffEditReadsNotRecorded`,
`..._TheProposerIsTheLastWriterAndNothingElse`, `..._NoStatementReadsACommentToNameAProposer`, the predicate matrix rows
M1a-M10d, and the database-free `change_request_proposer_test.go`). The predicate says a time is stored and unanswered; it
cannot say who wrote it, and the previous system lets WSO2 users write the same column. A waiting time is a customer's
**proposal** -- answerable by WSO2 -- only when **the last writer of the change** (`work_item.updated_by`, read before the
act's own write) is a **registered PORTAL_USER contact of the change's project** (the test of the customer's own answer,
`callerIsRegisteredPortalContact`; a contact who has since left the project is not one). **Nothing else names a proposer**
(the user's decision, 2026-10-08): no comment, audit, outbox or other log row is read, because those rows record what the
system did and are no reference for a business rule such as whether Accept is allowed; and nothing is added to record it (no
column, table, migration or row of ours). The comment that trigger 0053 writes on a parent record for each proposal is still
written (above) and is never read; `TestProposalFile_NoSQLReadsTheCommentTable` (every SQL literal of the proposal file) and the
statement-tracing integration test fail if a query of the proposer path reads the comment table.

*Which writes replace `work_item.updated_by` on a change request:* `patchChangeRequestTx` stamps the caller on it
unconditionally, so **every PATCH** does (a work note, an additional comment, the hold, an assignee, a title: any staff edit;
and a customer's answer or proposal, through `lockWorkItemKeepingWriter`, which is also Accept's first statement), and so
does whatever else writes the work item row directly (the sync loader, as the previous system's user; its own stamp names
nobody, and neither does a blank value). The approval decision route does not touch it, and **neither does a comment**: `CreateComment` / `CreateCaseComment` stamp `updated_by` only on case-like work items (see "Adding a comment to a case stamps its `updated_on`/`updated_by`"), never on a change request, so a comment can neither erase a customer's proposal nor make its writer the recorded proposer (`TestCommentUpdatedOnIntegration_OnlyCaseLikeWorkItemsAreStamped`). The acts that ANSWER a waiting time
stamp the staff member before they look, so they read the last writer **before their own write**: `lockWorkItemKeepingWriter`
(Accept, a customer's proposal) and `lockChangeRequestForPatch` (a staff `{state: "authorize"}`,
`changeRequestGateSnapshot.priorWriter`) hand it back as a `lastWriter` (whose `read` flag tells "the column held nobody" from
"it was never looked at": the latter is a refusal of the caller's bug, never a quiet "nobody"), and the proposer is resolved
from that, never from the column afterwards (reading it afterwards would make every proposal "not recorded" the moment WSO2
answers it). The answer's own stamp is harmless to the next reader: after an Accept or a `DISAGREE` nothing waits any more, and
the next proposal is a new write by a customer.

**The cost, stated plainly.** Any other write to the change after a customer's proposal (a staff work note, putting the change
on hold and taking it off, assigning an engineer: whatever replaces `work_item.updated_by`) makes that genuine proposal read
**"not recorded"**, with or without a parent record. Accept is then unavailable (409 `change_request_proposer_not_recorded`,
`canAccept: false`), the customer who proposed it is told nothing waits on their account (`answer: unanswered`), and WSO2 can
still **Propose a different time**, which is then a plain Re-schedule (no answer is written against a time nobody is recorded
as having proposed; the customers are asked again) -- and the customer then **approves that time: one extra customer approval,
by design.** The customer can also propose a different start, which records them afresh (the stored time itself is refused to them: "that time is already stored ... although nobody is recorded as having proposed it"). The same holds for a time that someone at WSO2
wrote in the previous system, one left over from an earlier cycle, and the sync's own writes: Accept is refused (no staff action
stands in for the customer's consent), a Re-schedule over it is a plain Re-schedule that never writes `DISAGREE` against it, a
request with no window is a 400 ("there is no proposal to decline"), and a customer is never told it waits for WSO2. Why this is
accepted: the rule has to hold on data the synced schema already carries, with no column or row of ours, and the previous system is not
used in parallel after the cutover (the dual-write is a fallback), so a time a WSO2 user wrote there is migrated history, not a
daily event.

**What is mirrored / what is not** (`DATA_SOURCE=postgres-servicenow-dual-write`): the previous system's PATCH API has no field for
the two columns, so **proposals and WSO2's answers are PostgreSQL-only until the sync stops, and while the sync runs it can
rewrite `customer_updated_on`, the confirmation, `state`, `start_on` and `end_on` on its next pass** (true of every
PostgreSQL-only write in the dual run). The mirror is decided for these acts only (`mirrorOfTheTimeConversation`):
**a PATCH from an external (customer) caller never mirrors its window** (`repository.IsExternalCaller(ctx)`, the very test
the repository used to decide what the request was: a customer's window is a proposal, the plan did not move, the previous system has
no field for it). It is decided from WHO SENT the request, not from the read model the PATCH receipt carries: that read
(`GetChangeRequestByID` -> `fillCustomerProposal`) runs after the commit in another transaction, logs and swallows its errors
(`customerProposal` then stays unset) and can see a conversation WSO2 has already answered, so a mirror that depended on it
could send a customer's proposed time to the previous system as the plan (a second guard on the read model remains, for any caller,
and can only add to this). Accept mirrors `{state: scheduled, plannedStartOn, plannedEndOn}` from the committed result
(UNVERIFIED that the previous system accepts a manual Scheduled out of Customer Approval: a refusal lands in the mirror's write-back failure record,
PostgreSQL stays committed); a Re-schedule / counter mirrors the window and not the state (the previous system stays in Customer
Approval like PostgreSQL). Every other PATCH, from any staff identity, an internal client credential or no identity, mirrors
byte for byte as before (`TestChangeRequestService_PatchChangeRequest_EveryOtherPatchMirrorsAsBefore`, run under each
identity; `..._ACustomersWindowIsNeverMirrored` feeds the receipt of a failed read, of an answer WSO2 gave in between and of a
colleague's later proposal; `TestFillCustomerProposal_AFailedReadLeavesTheFieldUnset` pins that the failed read is real). The data source that talks to
the previous system directly refuses `confirmCustomerUpdatedDate` / `expectedCustomerUpdatedOn` up front (it says the customer's
proposed date is answered in that system) and forwards proposals and Re-schedules as ever. Notices (`CR_NOTICES_ENABLED`, off by
default): the existing `planDateNotice` turns apply unchanged and no notice kind or table was added -- a proposal tells
the "Devops Approval" team (a team nobody belongs to in this database has no recipient: the banner and the Awaiting chip are
the signal), Accept tells the designated customers "accepted the plan start date"; **a different time and a Decline are the
same turn**: both write `customer_updated_date_confirmation = DISAGREE`, which is the previous system's own Disagree, so both send the
designated customers the one Disagree notice ("Reject the proposed plan start date" / "WSO2 Team request to change the plan
start date"). That mail carries no time of the conversation at all: the new window of a different time is NOT in it (the
customer reads it on the change request) and a Decline's mail does not say that the plan stands (it reads as the
original's "request to change", exactly as the previous system's does); the customer finds out which on the change request, where
`customerProposal.answer` is `disagreed` and the planned window shows what it is. A plain Re-schedule (no proposal waiting,
so no answer written) sends none. Pinned by `TestPlanDate_ADeclineSendsTheSameNoticeAsADifferentTime` (the two row changes
send byte-identical notices, none carrying a date) and, on real outbox rows, by
`TestChangeRequestProposalIntegration_OutboxRowsCarryTheTurnsOfTheNotices` (its decline leg).

**No additional entries.** The only rows the feature writes are the ones above: `TestChangeRequestProposalIntegration_NoExtraRows`
counts EVERY table around each act -- a proposal adds the `event_outbox` row of any change_request update, the 0053 comment under
a parent (and its GitHub queue row when linked); Accept the outbox row (+ the queue row when linked); a different time / a
Re-schedule the outbox row and the one customer stage with one row per contact; a decline the outbox row; a refused act nothing.
On a migrated change in Customer Approval whose customer stage the previous system wrote (unlabeled, the customer group), the customer's
first act still gives it the one labelled stage plus one `REQUESTED` row per registered contact (the existing behaviour of
every customer act on such a row, `change_request_synced_stages_integration_test.go`); Accept then leaves the previous system's
`REQUESTED` rows alone (an unlabeled stage is of unknown kind and never cancelled by a guess).

**After Accept the flag stays false, and every reader says so.** A change scheduled by Accept carries
`hasCustomerApproved: false` (no staff action records the customer's approval), `confirmCustomerUpdatedDate: "agree"`
and `customerProposal.answer: "agreed"`. No gate reads the flag after Customer Approval, but every page that PRINTS it
would have shown a misleading plain "No", so each reads "Proposed time accepted" when the answer is agreed and the flag
false: the CSM webapp (Overview cell, PDF row), the CSM microapp (Approval card), the customer webapp (stepper, window
card) and the customer microapp (`ChangeDetailPage`, `ProgressTimeline`). NOT changed, on purpose: the legacy Ballerina
customer-portal backend's mapping (`apps/customer-portal/backend/utils.bal`, `hasCustomerApproved:
response.hasCustomerApproved`), which passes the flag through as the previous system keeps it and has no `customerProposal` to
read; backend-v2 is the backend this work targets.

**Decisions** (the user's, recorded): the mechanism is the previous system's own (not Authorize); the 0053 comment per customer
proposal is accepted; a proposal is a START with the planned length kept; Decline is offered; a plain Re-schedule sends no
notice and keeps the wire name `authorize`; a Re-schedule or a counter-proposal is refused when nobody can be asked; the dead CAB-
after-Re-schedule code is deleted but the cascade stays for old-flow proposals in flight; a state-less edit of the planned window
in Customer Approval stays as it is (not refused). Tests: `change_request_proposal_integration_test.go` (matrix, Accept, counter,
decline, repeated cycles, NoExtraRows, races, RLS comment, migrated shape, refusals), `change_request_service_proposal_test.go`.

### Customer answers through PATCH (customer portal)

The customer portal was built against ServiceNow, where the customer's answer is
`PATCH /change-requests/{id}` with `{isCustomerApproved: true|false}` in Customer
Approval, `{isCustomerReviewed: true|false}` in Customer Review, or
`{plannedStartOn}` to propose a new implementation time (which waits for WSO2's answer). On this data source those
requests and the Approvals-tab decisions are **one mechanism with two doors**.
Code: `change_request_customer_outcome.go` (`classifyExternalPatch`,
`answerCustomerStageViaPatch`; the proposal is `proposeCustomerTime` in
`change_request_customer_proposal.go`), hooked at the top of
`patchChangeRequestTx`; the shared implementation is
`decideChangeRequestApprovalTx` (what `DecideChangeRequestApproval` runs).

**Who is "a customer" here: an external caller** -- a resolved identity with
`SearchScope.Unrestricted == false` and `HasInternalAccess == false`
(`IsExternalCaller`). Internal staff (and the system identity, and staff who also
hold an external record) are NOT the customer: their PATCH keeps the whole contract
except the customer's answer -- `isCustomerApproved` / `isCustomerReviewed` from them
is a 400 (it used to be a bookkeeping stamp of the flag that moved nothing), and so is
the manual `{state: scheduled|closed}` out of the customer states (see "There is no
"Schedule" action"). A staff user who is also a registered contact answers through the
decision route on their own `REQUESTED` row, like anyone.

* **Whitelist.** An external caller's PATCH may carry exactly one of the customer's
  answer (`isCustomerApproved` **or** `isCustomerReviewed`, optionally with
  `expectedPlannedStartOn` / `expectedPlannedEndOn`, see "The answer is bound to the
  window the customer saw") or a proposed window
  (`plannedStartOn` and/or `plannedEndOn`), and **nothing else**: any other field
  -- title, state, project, assignee, `requestApproval`, `onHold`, comment,
  `customerApprovalRequired`, a field added later -- is a **403** `customers can
  only record the customer's approval or review ... or propose a new
  implementation time ...`, checked by clearing those fields and requiring the
  rest of the request to be empty. Row-level security lets *any* member of the
  project update the row and has no notion of fields, so this is the layer that says
  what a customer may change; the portal in front of it is not relied on. Both
  outcomes in one request, or an answer together with a window, is a 400.
* **The answer is a decision.** `{isCustomerApproved}` is the caller deciding their
  own pending approval on the Customer Approval stage, `{isCustomerReviewed}` on the
  Customer Review stage -- `answerCustomerStageViaPatch` ends in
  `decideChangeRequestApprovalTx`, so the calling contact's row becomes
  `APPROVED` / `REJECTED`, the siblings `CANCELLED`, the state moves and the flag is
  stamped by the approving outcome, once:

  | PATCH from a registered contact | State | Flag | Rows |
  |---|---|---|---|
  | `{isCustomerApproved: true}` in `customer_approval` | `scheduled` | `is_customer_approval_required = true` | caller `APPROVED`, siblings `CANCELLED` |
  | `{isCustomerApproved: false}` | `canceled` | not stamped | caller `REJECTED`, siblings `CANCELLED` |
  | `{isCustomerReviewed: true}` in `customer_review` | `closed` | `is_customer_review_required = true` | caller `APPROVED`, siblings `CANCELLED` |
  | `{isCustomerReviewed: false}` | `rollback` | not stamped | caller `REJECTED`, siblings `CANCELLED` |

  (`TestChangeRequestCustomerOutcomeIntegration_PatchEqualsDecisionRoute` drives
  each row through both doors and requires identical state, flags and rows.) What
  the old code did instead -- measured, not assumed: with a live stage a contact's
  `{isCustomerApproved: true}` stamped the flag and left the change in Customer
  Approval with every approver row still `REQUESTED`; a second contact's approve
  was a silent no-op and their reject a 400 "locked"; without a live stage it was
  the same stamp-and-stay.
* **Refusals, in order** (the first to fail wins; nothing is written until all
  pass, the whole PATCH is one transaction): change request not visible to the caller
  (not designated to them and not legacy, see above) -> 404, before the request is
  even classified; caller not a **registered `PORTAL_USER` contact of the change
  request's own project** (another project's contact, a contact with no
  `PORTAL_USER` role, an invited one, a non-contact, an unknown user) -> **403**;
  change request not in the answer's state (Customer Approval for
  `isCustomerApproved`, Customer Review for `isCustomerReviewed`) -> **409**, the
  stale-approval message (`this approval is no longer pending: the change request
  is in Scheduled, but the Customer Approval stage can only be decided while it is in
  Customer Approval`) -- which is also what the second contact gets after the first
  answered; a rejection of a flag already `true` -> 400 `locked once set to true`;
  an answer that names the window it was given for (`expectedPlannedStartOn` /
  `expectedPlannedEndOn`) while the stored window is another -> **409** `the planned
  implementation time of this change request changed after you opened it (it is now
  ... to ...)`;
  no live customer request and none could be created -> **409** `no customer approval
  is pending on this change request: it has not been requested from the project's
  registered contacts, so there is nothing to answer here` (WSO2 does not answer in the
  customer's place: the manual `{state: scheduled|closed}` is a 400 too): for a **legacy** change request waiting in
  the state the first customer act *creates* the stage instead (see "An in-flight legacy
  change request"), so the 409 is left for a project with nobody to ask but the creator,
  or a stage already decided; a strict change request nobody was asked about is not
  visible at all (404); then the decision's own rules: the
  creator -> 403 `the creator of a change request cannot approve it`, a contact who
  was not asked (registered after the request went out, inactive user) -> 403 `only
  members of the customer group ...`.
* **`customerCanAnswer` -- what the portal offers.** The change request detail
  (`GET /change-requests/{id}`, and the PATCH receipt, which is the same read:
  `GetChangeRequestByID`) carries `customerCanAnswer` for an external caller: the
  per-viewer "may I answer this now", so the customer portal shows Approve / Reject /
  Propose from the server's answer instead of guessing. `hasCustomerApproved` /
  `hasCustomerReviewed` cannot be that guess: they are the recorded OUTCOME
  (`is_customer_approval_required` / `is_customer_review_required`, NULL until the
  customer has approved), false for exactly as long as the change waits for the
  customer. `customerCanAnswer` is computed by `customerCanAnswer` (read-only, no
  locks) and is **true exactly when the answer would be accepted**: the change is in
  Customer Approval / Customer Review; the viewer is a registered `PORTAL_USER` contact
  of its project; the customer's request is live (a stage of that state with a
  `REQUESTED` row) -- or, for a **legacy** change request waiting in that state with
  no stage at all, it would be created by the viewer's own act and they would be one
  of the people asked (`legacyStageWouldBeProvisioned`, read-only); the viewer holds a `REQUESTED` row on that stage (so not a contact
  registered afterwards, not one a sibling's answer or a Re-schedule cancelled); and
  `approverDecisionBlock` lets them (the creator never). It reuses the answer path's
  helpers (`liveCustomerStageForState`, `customerApproverUserID`,
  `changeRequestCreatorsForApprover`, `callerIsRegisteredPortalContact`), the
  same ones `markCanDecide` is built on for the Approvals tab, so the three cannot
  drift. A `*bool` with `omitempty`: **present (true/false) only for an external
  caller on the PostgreSQL data source**; **absent** for staff / internal callers /
  the system identity, for the ServiceNow data source and when the check itself
  failed (logged) -- absent means unknown, which is not false, and a client then
  keeps what it did before the field existed. Never on search rows, and nothing else
  about the approvals (approver identities, stages) is added to the customer's
  detail. It flips to false in the very PATCH receipt of the caller's answer or
  proposal (it only writes `customer_updated_on`: the customers' request stays live, the
  contact can still answer the CURRENT plan), and stays true for the fresh rows a Re-schedule or
  WSO2's different time provisions at once (every type: nothing goes through CAB).
  It does not look at `onHold`: a held change refuses a *proposal* (409), not an
  answer, so a client offers Propose New Time when `customerCanAnswer && state ==
  customer_approval && !onHold`; entity-service's detail carries `onHold`, and the
  customer portal's backend-v2 passes it on as the boolean `isOnHold` (never the
  reason). `customerCanAnswer` is also the *propose* signal: the
  proposal is gated on the same pending-row test (`customerHasRequestedRow`), so a
  contact told false can neither answer nor propose. Tests:
  `TestChangeRequestCustomerCanAnswerIntegration_*` (lifecycle, after any answer
  through either door, who may answer with the PATCH as the oracle, nobody asked,
  Re-schedule / proposal / counter / decline flips, not on search rows),
  `TestCustomerCanAnswer_NeedsNoQueryOutsideTheCustomerStates`,
  `TestMarkCustomerCanAnswer_WhoIsToldWhat`,
  `TestChangeRequest_CustomerCanAnswerJSONContract`.
* **The answer is bound to the window the customer saw.** `{isCustomerApproved |
  isCustomerReviewed, expectedPlannedStartOn?, expectedPlannedEndOn?}`: each bound
  named must still equal the stored one when the answer is recorded
  (`checkExpectedSchedule`, under the change request's row lock, right after the
  stale-state check), else 409 and nothing changes. After a Re-schedule or WSO2's
  different time the change is still in Customer Approval and the contacts are asked
  again with fresh rows, so the stale-state check alone passes for a page opened before
  it -- without this a stale tab approved a window its reader never saw. A pending
  proposal does not move the plan, so an Approve given for the plan the page showed is
  recorded for THAT plan. Omitted: no check (an answer
  sent as before is recorded as before, and so is every integrator's). The fields
  belong to a customer's answer only (alone or beside a proposal is a 400); from WSO2 they
  accompany only the answer to a proposal -- Accept proposed time or a staff
  `{state: "authorize"}` -- where they are required / checked under the same lock
  (`expectedScheduleConflict`, 409 ending `read it again before responding`). They are compared as instants (any of the accepted layouts;
  not held to the year range, since they are never written). The customer portal sends
  the `startDate` / `endDate` it read.
* **Propose new implementation time = a START that waits for WSO2.** `{plannedStartOn,
  plannedEndOn?}` from a registered contact in `customer_approval` is the customer proposing
  a new START (`proposeCustomerTime`; the mechanism is "A customer's proposed time" below).
  It is checked, in order, under the row lock: the window parses (nothing but a date-time in
  range reaches SQL) and is still to come (400 `... is in the past`); the caller is a registered
  contact of the project (403) and not the creator (403); the change is in `customer_approval`
  (409); it has a live customer stage (409 when nobody was asked; a legacy change is given its
  stage here, `ensureCustomerStageForLegacy`) on which the caller holds a `REQUESTED` row (403
  `only members of the customer group ... who have been asked`); a start was sent (an end alone
  is 400 `a proposed implementation time needs a new start: send plannedStartOn`); the change is
  not on hold (409); no approval that is not the customer's is still being asked (409 `this change
  request is also waiting for an approval that is not the customer's, so a new time cannot be
  proposed for it right now`: an unactionable proposal is refused, never written); the planned
  window has a length to keep (409 `this change request has no planned window to move, so a new
  time cannot be proposed for it`); an end that rides with the start is exactly start + the planned
  length (400 `a proposed time moves the start and keeps the planned length of 2 hours:
  plannedEndOn must be <RFC 3339>, or be left out`: the portal's dialog sends the derived end so a
  server that still takes a whole window keeps working); the start is not the planned start (400
  `plannedStartOn is the planned start already: propose a different start`), nor the standing
  proposal (400 `that time is already proposed and is waiting for WSO2's response`) nor one WSO2
  already declined (400 `WSO2 asked for a different time than that one: propose another start`).
  Then ONE write: `customer_updated_on = start`, the answer cleared. The change stays in
  Customer Approval; the planned window, every stage and approver row and the state are untouched.
* **The planned window is parsed here, not by Postgres** (`change_request_window.go`,
  applied at the top of `patchChangeRequestTx` for every caller, and on create). It used
  to be bound as `$n::text::timestamptz`, which accepts `infinity`, `-infinity`, `now`,
  `tomorrow`, `epoch`, a bare date, a zone name, years up to 294276, and reads a value
  with no zone in the database *session's* `TimeZone`. Measured on the local stack, a
  customer's `{plannedEndOn: "infinity"}` was stored and the PATCH answered 500 (the
  read-back failed after the commit), after which `GET /change-requests/{id}` was a 500
  for everybody and, once the change was in Customer Approval, so was the project's
  whole change request search. Now exactly two layouts are accepted: RFC 3339 with a
  zone designator, and `YYYY-MM-DD HH:MM:SS` as **UTC**, in the years 2000 to 2100 --
  anything else is a 400 `plannedStartOn must be a valid date-time, either RFC 3339
  (2030-03-01T09:00:00Z) or YYYY-MM-DD HH:MM:SS in UTC, in the years 2000 to 2100` --
  and what reaches SQL is the parsed instant re-written as RFC 3339 UTC, so the stored
  value no longer depends on the session. `changeRequestSelectColumns` also reads
  `start_on` / `end_on` through `isfinite(...)` (and the detail read `customer_updated_on` /
  `work_start_on` / `work_end_on`), so a row that holds an infinity by some other door reads as
  having no planned time instead of failing the scan (and with it the detail or the whole list).
  `TestChangeRequestCustomerProposalIntegration_*` pins the
  proposal (start plus the end that keeps the length) for Normal / Standard, the messages for a bad window
  (unchanged, ends before it starts, empty, in the past, not a date), the hostile values,
  UTC under a Colombo / Los Angeles session and a non-finite row that still reads.
* **Lock order.** The answer and the proposal take the `work_item` row first (a
  `PATCH`'s own `updated_on` / `updated_by` bump, `lockCustomerAnswerRow`, which reads the last writer under the
  same lock before it stamps the caller: `lockWorkItemKeepingWriter`), then
  `change_request` -- the order every other PATCH takes -- so a customer's answer and
  a concurrent edit cannot deadlock. Two contacts answering at once serialise on the
  `change_request` lock: one answers, the other gets the 409
  (`TestChangeRequestCustomerOutcomeIntegration_ConcurrentAnswers`).
* **Exposure of internal states: closed.** A customer's reads and writes of a change
  request are decided by the visibility rule ("Customer visibility and the cutover"
  above): New / Assess / Authorize change requests that were never designated to them are
  absent and 404 by id, here and through backend-v2 (whose interim state narrowing is
  superseded by it and must go). `GET /change-requests/{id}/approvals` does not name WSO2's internal
  approvers to a customer -- the Customer Approval / Customer Review stages are given
  whole, every other stage (Peer, CAB, Review, and a historic ECAB) as its label and status only, no
  approver names, ids or group (`redactInternalApprovalStages`,
  `TestChangeRequestCustomerPrivacyIntegration_ApprovalsHideWhoApprovesInternally`).
* Tests: `TestChangeRequestCustomerOutcomeIntegration_*` (real Postgres,
  `CHANGE_REQUEST_TEST_DSN`: lifecycle, rejections, PATCH == decision route, out of
  state, who may answer, nobody asked, the flag lock, the whitelist, concurrency,
  the proposal that waits, then Accept / a different time), `TestChangeRequestCustomerPrivacyIntegration_*` (the
  answer bound to the window seen, the approvals a customer reads),
  `TestChangeRequestIntegration_PatchCustomerFlag*`
  (the original flag authorisation, rewritten: staff can no longer send the flags),
  `TestClassifyExternalPatch`,
  `TestIsExternalCaller`, `TestStateForMessage`, `TestNormalizePlannedTimestamp_*`,
  `TestRequireFutureWindow`, `TestRedactInternalApprovalStages`. The integration DSN connects as a
  Postgres superuser, which bypasses row-level security: what they assert is this
  repository's own checks, never RLS.

**`scanChangeRequestView`/`scanChangeRequestViewAndDetail` had a
scan-destination bug** found in production logs: `wi.created_on`/
`wi.updated_on` (`TIMESTAMPTZ`) were scanned directly into
`&v.CreatedOn`/`&v.UpdatedOn`, both `string` fields on
`SearchChangeRequestView` (RFC3339-formatted, like `PlannedStartOn`) — pgx
v5 can't scan a binary-format timestamptz into a `*string`
(`SearchChangeRequests` failed on every call with "can't scan into dest\[20\]
... cannot scan timestamptz ... in binary format"). Fixed the same way
`PlannedStartOn`/`PlannedEndOn` already were: scan into an intermediate
`time.Time`, then `.UTC().Format(time.RFC3339)` into the string field.
Both approval methods (`GetChangeRequestApprovals`, `DecideChangeRequestApproval`)
are not -- see below for why. (`CreateChangeRequest` used to be on this list
too, blocked on the same `work_item.number` gap `CaseRepository.CreateCase`
had; both are now implemented, via `next_work_item_number('CHANGE_REQUEST')` (originally
`next_portal_work_item_number()`) -- see
"CreateCase and case numbers" above and `ChangeRequestRepository.CreateChangeRequest`'s
own doc comment. Unlike case, `change_request` is excluded from
`work_item_wso2_id_required_by_type`, so no `wso2_id` generation is needed
here at all.)

- **`GetChangeRequestApprovals`/`DecideChangeRequestApproval`**: these
  model multiple approval *stages*, each with multiple *approvers* and
  per-approver status (`domain.ChangeRequestApproval`/`ChangeRequestApprover`).
  This schema has only one summary `change_request.approval` column
  (`REQUESTED`/`APPROVED`/`REJECTED`/`NOT_REQUESTED`) — no approval-stage or
  approver table at all. There's nothing to serve either method from
  without a schema change, so both always return a `ServiceUnavailableError`
  on Postgres.

**`ServiceID`/`ServiceOfferingID` are now wired up** (migration 0046 added
`change_request.service_id`/`service_offering_id`, FKs into `service`/
`service_offering`, migrations 0044/0045): readable via
`SearchChangeRequestView.Service`/`ServiceOffering` and writable via
`PatchChangeRequestRequest.ServiceID`/`ServiceOfferingID`. `service`/
`service_offering` also got their own Postgres implementations
(`it_service_repo.go`/`service_offering_repo.go`) backing `POST /services/
search` and `POST /service-offerings/search`, previously ServiceNow-only.

**`AssignedTeamID` is now read** — `work_item.assignment_group_id` (migration
0075, a FK into `group`), via `changeRequestFromJoins`' own `"group" ag`
join, back as `domain.ChangeRequest.AssignedTeam`. A real, reported bug: the
CSM Portal's own action bar at the time required `assignedTeam` to be set
before it would let a change request advance to Assess at all, and since
this was never read, *no* change request could ever be promoted past New
through the portal on this data source — confirmed live against a real
change request with a genuine ServiceNow Assignment group ("Devops"), whose
`AssignedEngineer` synced and displayed correctly while `AssignedTeam`
always showed empty. This proved `csm-sync-service` already populates
`work_item.assignment_group_id` for change requests the same way it does
for every other `work_item` type, so the fix is read-only — no create/patch
write-path changes were needed alongside it.

**That frontend gate was briefly believed stale, removed, then confirmed
real and reinstated — with real teeth this time.** It was carried over
unchanged from when New→Assess sent a ServiceNow "Request Approval" action
(which genuinely needed a team), and since that transition became a plain,
ungated `{state: "assess"}` PATCH (see "New→Assess is a plain, ungated state
change" below) it looked like a stale leftover with nothing left to gate —
removed for exactly that reason. **This was then confirmed wrong by explicit
product decision**: an assigned team is still compulsory before Assess, for
a different and still-current reason — see the approver auto-provisioning
paragraph below, which needs a team to have anyone to provision at all.
`ChangeRequestActionBar.tsx`'s `TARGET_BLOCKED_REASON` has an `assess` entry
again. This time the requirement is **also enforced server-side**, in
`PatchChangeRequest` itself — not just the frontend courtesy check — so no
direct API caller can bypass it: a `{state: "assess"}` PATCH with no
`assignedTeamId` in the same request, and none already on the record, is
rejected with a `ValidationError` before anything is written.

**Writing `AssignedTeamID` is now wired too.** `PatchChangeRequestRequest.
AssignedTeamID` sets `work_item.assignment_group_id` the same way
`AssignedEngineerID` sets `assigned_to_id` immediately above it in
`PatchChangeRequest`; a `23503` FK violation maps to the friendly field name
`assignedTeamId` via `changeRequestPatchFKField`, same convention as every
other FK column on this PATCH. Verified live against the local compose
stack: setting it to a real seeded `"group"` row round-trips correctly and
survives a reload; setting it to a well-formed but unknown id produces a
clean `assignedTeamId does not refer to an existing record` validation error
instead of a raw Postgres error. Writing it at **create** time
(`CreateChangeRequestRequest.GroupID`) remains unwired — a separate,
different field with no confirmed equivalence to this one (see this file's
own comment on `CreateChangeRequestFromServiceNow`). Filtering search
results by it (the parsed filter array's `assignmentGroupId`) is also still
unwired — see `changeRequestWhereClause`'s own comment.

**The moment a change request actually enters Assess, the assigned team's
own members are auto-provisioned as that stage's approvers.** By explicit
product decision: a real change request was found live sitting in Assess
with its own Approvals tab completely empty — "no approval stages recorded
for this change request" — with no way for anyone to ever approve it into
Authorize, because nothing anywhere writes `approval_stage`/
`approval_stage_approver` rows on this data source; those are normally only
ever populated by `csm-sync-service` mirroring ServiceNow's own
`sysapproval_group`/`sysapproval_approver` tables, and this particular
record evidently had none synced (or none in ServiceNow at all — the two
cases can't be told apart from here). `PatchChangeRequest` now closes that
gap itself: whenever a `{state: "assess"}` patch succeeds and the work item
has no `approval_stage` row yet, it creates one (`assignment_group_id` = the
effective assigned team from this same request or already on the record),
then inserts one `REQUESTED` `approval_stage_approver` row for every
`team_member` whose **`group_id`** (not `team_id` — see below) matches that
team, all inside the same transaction as the state write. `GetChangeRequestApprovals`
needed no changes at all — it already renders whatever `approval_stage`/
`approval_stage_approver` rows exist, regardless of who wrote them.

**The change request's own requester is provisioned `CANCELLED`, not
`REQUESTED`, when they are also a member of the assigned team** — mirroring
ServiceNow's own real self-approval-prevention behavior, confirmed live
against a real ServiceNow record (wso2sndev.service-now.com, CHG0039122,
inspected directly) rather than guessed: that record's own requester was
also a member of the group an approval stage was generated for, and their
`sysapproval_approver` row came back already in `Cancelled` state — the
record's own activity log shows this as the very first "Field changes"
entry at creation, not a later transition away from `Requested`. Every
other team member's row is `Requested` exactly as before. The row still
gets created, same as real ServiceNow — it's just born cancelled rather
than omitted. `requested_by_user_id` is read fresh from `change_request`
inside the same transaction (not from the request's own
`RequestedByID`, which is only set when this particular PATCH is the one
changing it) so this reflects the change request's post-PATCH value, since
the `crSets` UPDATE earlier in this same transaction may have just set it.
**Reintroduces the identical dead-end risk the empty-group check above
already guards against, in a new shape**: if excluding the requester would
leave zero `REQUESTED` approvers — the requester is the assigned team's
only member, or every member happens to be the requester via some data
anomaly — the whole `{state: "assess"}` PATCH is rejected with a
`ValidationError` ("the assigned team has no members other than the
requester to provision as Assess approvers"), checked before the
`approval_stage` row is created, same ordering discipline as the
empty-group check.

Scoped to "no `approval_stage` exists yet" so a resent `{state: "assess"}`
(a retry, or an unrelated field edit while already in Assess) can never
duplicate the stage or re-seed approvers over whatever
`DecideChangeRequestApproval` has since done to it — that method owns
everything about an existing stage from the moment this provisioning step
creates it.

**Two correctness issues caught on CodeRabbit review of this same addition,
both fixed here:**

1. **An assigned team with no members used to still create an empty stage.**
   The original ordering created `approval_stage` first, then queried
   `team_member` — if that query came back empty, the transaction still
   committed a stage with zero approvers, and since "no `approval_stage`
   exists yet" is exactly the condition this whole block gates on, a later
   `{state: "assess"}` PATCH would never retry provisioning either: the
   change request was left stuck in Assess with an approval nobody could
   ever decide. Fixed by querying and validating `team_member` **before**
   creating the stage: an empty result now rejects the whole PATCH with a
   `ValidationError` ("the assigned team has no members to provision as
   Assess approvers") and leaves no `approval_stage` row behind at all,
   rather than committing a dead-end one.
2. **`team_member` has no unique constraint on `(user_id, group_id)`.** A
   duplicated membership row would have queued one `approval_stage_approver`
   INSERT per duplicate, seeding two `REQUESTED` rows for the same person.
   The query is now `SELECT DISTINCT user_id`, not `SELECT user_id`.

**`team_member.group_id` is the real column for this, and it is distinct
from `team_member.team_id`.** `team_member` carries both: `team_id`
(`NOT NULL`) is the hand-curated internal team registry's own FK (`team`,
migration 0033 — what `GetUserGroups` reads; `POST /groups/search` now reads `"group"`), while
`group_id` (nullable) is a separate FK into the same `"group"` table
`work_item.assignment_group_id`/`approval_stage.assignment_group_id`
reference. These are two distinct tables with two distinct id spaces in
general — checked directly: `team_member.group_id` was unpopulated (0 of
160 rows) in the local compose stack's own seed data, and only one `team`
row happens to share an id with a `"group"` row at all (the local seed
script's own "Example Corp ABT" fixture, deliberately given matching ids
purely for that one fixture's convenience, not a general guarantee). Do not
substitute `team_id` for this lookup even though the one local test fixture
would appear to work either way — `group_id` is the column whose FK
actually points at the same `"group"` row the rest of this feature uses
everywhere else, and is presumably populated in real synced environments by
`csm-sync-service` mirroring ServiceNow's own `sys_user_grmember`, the same
way `assignment_group_id` itself is populated from `sys_user_group`.

**(Superseded — see "Approval flow by change type" above: the second stage is now the separate `CAB Approval` group, not the assigned team, and is only provisioned by the peer-approval cascade, never by a direct `{state: "authorize"}` PATCH.) The second approval checkpoint, Authorize ("Risk approvals" in real
ServiceNow), got the identical auto-provisioning treatment as Assess**
— the same gap, one lifecycle step later: a change request that reaches
Authorize with nothing in `approval_stage`/`approval_stage_approver` for it
is just as stuck as the original Assess-empty-Approvals-tab bug this whole
feature exists to fix. By explicit product decision this reuses the SAME
assigned team (`work_item.assignment_group_id`) Assess already uses — there
is no confirmed evidence ServiceNow uses a separate CAB-specific group for
this gate, so none is invented here — with the identical self-approval-
exclusion and dead-end-guard rules, just parameterized by which checkpoint
is being gated ("Assess"/"Authorize" in the `ValidationError` messages).

**Refactored first, rather than duplicating the ~140-line Assess block.**
`provisionApprovalStage(ctx, tx, workItemID, assignedTeamID, actorEmail,
checkpoint)` (`change_request_repo.go`) is the single implementation both
checkpoints now call: query-and-validate `team_member` before creating
anything (the CodeRabbit-fixed empty-group ordering), the self-approval
exclusion and its own dead-end guard, `DISTINCT` deduplication, one
`approval_stage` row plus one `approval_stage_approver` row per member. The
two Assess-only `ValidationError` messages ("the assigned team has no
members ... as Assess approvers", "... no members other than the requester
... as Assess approvers") are unchanged in wording for Assess itself —
`checkpoint.Label` is simply `"Assess"` there, `"Authorize"` for the new
caller.

**The design question this needed answering: how does a second checkpoint's
provisioning tell "no stage exists yet for ME" apart from "a stage already
exists for an EARLIER checkpoint"?** Migration 0089's `approval_stage` has
no column recording which lifecycle transition a given row belongs to, and
adding one was considered and rejected: every stage this repository has
ever created (Assess's, going back to the original addition) and every
stage `csm-sync-service` has ever mirrored in from ServiceNow's own
`sysapproval_group` would need a backfill to populate it, and this schema
already has an established, working answer to "which checkpoint is this"
that needs no new column and no backfill at all — a stage's zero-based
**ordinal position** among `approval_stage` rows for the same
`work_item_id`, ordered by `created_on`. `changeRequestApprovalStagePosition`
(the read path, `GetChangeRequestApprovals`) already derives a stage's
label — "Assess"/"Authorize"/"Customer Approval" — purely from this
ordinal, and `DecideChangeRequestApproval`'s own `isAssessStage` check (see
below) already gates its state cascade on the identical ordinal rather than
on `change_request.state` alone. Reusing that same convention for
provisioning, instead of inventing a second, parallel way to answer the
same question, keeps every consumer of "which checkpoint is this stage" —
old and new — in agreement with no migration required.

Concretely: `changeRequestApprovalCheckpoint{Position, Label}` carries the
expected ordinal (`changeRequestAssessCheckpoint` = 0,
`changeRequestAuthorizeCheckpoint` = 1), and `provisionApprovalStage` only
creates a stage when `COUNT(*) FROM approval_stage WHERE work_item_id = $1`
**exactly equals** `checkpoint.Position` — not merely "less than or equal",
and not "not yet exists at this checkpoint's label". Fewer existing stages
than `Position` means an earlier checkpoint's own stage hasn't been created
yet, and provisioning this one anyway would land it at the wrong ordinal
and be silently mislabeled the next time `GetChangeRequestApprovals` reads
it back (e.g. an Authorize stage created with zero prior stages would read
back as "Assess"); more existing stages means this checkpoint (or a later
one) already has its stage — the exact generalization of the original
Assess-only "no `approval_stage` exists yet" guard
(`TestChangeRequestIntegration_PatchAssessDoesNotReprovisionWhenStageExists`'s
own invariant), which this change keeps enforcing unchanged for Assess
(`Position: 0`, i.e. still exactly "no stage exists at all yet") while
extending the identical mechanism to Authorize. An Assess stage already
existing does not block Authorize's own provisioning (it's precisely the
precondition Authorize's `Position: 1` expects), and vice versa — confirmed
by `TestChangeRequestIntegration_AssessAndAuthorizeStagesCoexist`, which
runs the real Assess→decide→Authorize flow end to end and checks both
stages' approvers are independently correct and neither clobbers the other.

**Wired into both of Authorize's real entry points, with deliberately
different failure handling at each.** A change request reaches Authorize
two ways on this data source, mirroring the two ways Assess provisioning
already triggers (a direct `{state: "assess"}` PATCH, generically, and
nothing else — Assess has no cascade of its own):

1. **A direct `{state: "authorize"}` PATCH** (`patchChangeRequestTx`) — the
   generic `if req.State != nil { ... }` trigger, exactly mirroring Assess's
   own. Resolves the effective assigned team the identical way Assess does
   (`req.AssignedTeamID` from this same request, else whatever is already on
   `work_item.assignment_group_id`), then calls `provisionApprovalStage`.
   Unlike Assess, there is **no** new compulsory "assignedTeamId is
   required" gate added for this transition — by the time a change request
   reaches Authorize through its one real, normal path (Assess's own
   compulsory gate, then approval), a team is already guaranteed to be on
   the record, so inventing a second hard gate here would be redundant
   product surface for a case that shouldn't occur. A direct PATCH that
   skips Assess entirely (this data source enforces no legal-transition
   order — see this file's own "LegalNextStates" history above) with no team
   ever assigned is still caught: `provisionApprovalStage`'s own "no
   members" check treats a nil/empty team the same as an assigned-but-empty
   group, so the whole PATCH is rejected with the same `ValidationError`
   shape rather than silently leaving Authorize stageless. **This path fails
   loudly** — a `ValidationError` from `provisionApprovalStage` rolls back
   the whole PATCH, same as Assess, since a direct PATCH caller can see and
   immediately correct it.
2. **`DecideChangeRequestApproval`'s own Assess→Authorize cascade** — the
   `isAssessStage`-gated branch that already flips `change_request.state` to
   `AUTHORIZE` on a resolving approval (see that method's own doc comment
   above). This is the path a change request actually reaches Authorize
   through in production, not the direct PATCH above (there is no "Change
   state → Authorize" button; the Approvers section is the only route).
   Immediately after the state write, this reads the assigned team fresh off
   `work_item` (this method carries no `PatchChangeRequestRequest` of its
   own) and calls the identical `provisionApprovalStage`. **This path is
   deliberately best-effort** — a provisioning failure (no team, an empty
   group, a requester-only group) is logged (`slog.WarnContext`) and
   swallowed, never returned from `DecideChangeRequestApproval` itself. This
   is a considered asymmetry, not an oversight: by the time provisioning
   runs here, the approver's own decision has already been recorded and
   `change_request.state` has already genuinely advanced — rolling that
   whole transaction back because some OTHER, future checkpoint's team
   configuration has a problem would turn a real, valid approval into a
   confusing failure for the person who just approved it, over something
   entirely outside their action. This matches the same "a downstream side
   effect must never fail the primary mutation" convention this file's own
   `publishXxx` helpers already follow elsewhere in this service. The
   practical effect of this is the known, accepted gap it creates: a change
   request whose assigned team has no members (or only the requester) by
   the time the Assess→Authorize cascade fires lands in Authorize with no
   approval stage of its own — exactly the dead-end this whole feature
   exists to prevent, just for this one specific, narrow precondition
   failure on this one specific entry point, logged rather than silent.

   **Caught on review, fixed before merge**: "logged and swallowed" only
   actually held for `provisionApprovalStage`'s own `ValidationError`
   returns (empty group, requester-only group), which happen before any SQL
   write runs. A failure at the *database* level inside it instead — a
   constraint violation, a bad cast — poisons the whole surrounding
   Postgres transaction: every later statement, including this method's own
   eventual `COMMIT`, would then fail with "current transaction is
   aborted," silently rolling back the very approval decision this
   best-effort block exists to protect — defeating its entire stated
   purpose for exactly the class of failure it was least prepared for. The
   call is now wrapped in its own `SAVEPOINT` (`tx.Begin(ctx)` on an
   already-open pgx `Tx` issues one): a failure rolls back only that
   savepoint — undoing just provisioning's own half-written statements —
   and the outer transaction, decision and all, commits normally; only a
   genuine failure to open or release the savepoint itself (vanishingly
   rare — e.g. the connection dying) propagates as a real error.

**The third approval checkpoint, Review ("Internal Review" in real
ServiceNow's own workflow), gets the identical auto-provisioning treatment as
Assess and Authorize** — the same gap, two lifecycle steps later, at the
Review state of `changeRequestForwardNextStates`
(...→Implement→Review→{Closed, CustomerReview}→Closed). Same product decision
as Authorize: this reuses the SAME assigned team
(`work_item.assignment_group_id`), the identical self-approval-exclusion and
dead-end-guard rules, via `changeRequestReviewCheckpoint =
changeRequestApprovalCheckpoint{Position: 2, Label: "Review"}` — the next
ordinal after Authorize, created via the exact same `provisionApprovalStage`
every earlier checkpoint already calls; nothing about those rules is
checkpoint-specific, only the ordinal/label differs.

**Review has only ONE real entry point, not two — confirmed before writing
any code, not assumed.** Authorize's own write-up above documents two real
entry points precisely because `DecideChangeRequestApproval`'s state cascade
exists at all for Assess→Authorize. Reading that method in full (including
its own doc comment's explicit scoping) confirms it stops there: "The state
cascade is deliberately scoped to Assess→Authorize only — Authorize's own
outgoing approval gate (into Scheduled or Customer Approval) is a separate,
deferred piece of work." No cascading approval-decision mechanism exists
anywhere in this repository past Authorize, so a change request reaches
Review exclusively through a direct `{state: "review"}` PATCH, via
Authorize→Scheduled→Implement→Review (or the Customer Approval detour) —
the same generic `if req.State != nil { ... }` trigger in
`patchChangeRequestTx` every earlier checkpoint already uses, with no second
call site to wire into `DecideChangeRequestApproval` the way Authorize's own
cascade path required. Unlike Authorize, there is therefore no best-effort/
fails-loudly asymmetry to document for Review: its one entry point fails
loudly, exactly like Authorize's own direct-PATCH entry point does, for the
same reason — a direct PATCH caller can see and immediately correct a
`ValidationError`. Same "no compulsory assignedTeamId gate" reasoning as
Authorize applies too: by the time a change request reaches Review through
its only normal path, a team is already guaranteed to be on the record, so a
third hard gate would be redundant product surface for a case that shouldn't
occur; a direct PATCH that skips straight to Review with no team ever
assigned is still caught by `provisionApprovalStage`'s own "no members"
check.

**The labeling collision above is now fixed, via migration `0179`.** Adding
the Review checkpoint at position 2 collided with `changeRequestApprovalStagePosition`'s
pre-existing hardcoded "position ≥ 2 → Customer Approval" default (written
when position 2 was still purely theoretical) — a real change request that
actually took the Authorize→Customer Approval branch would land ITS stage at
the same ordinal, and `approval_stage` had no column recording which
lifecycle transition a given row was actually for, so position alone could
never tell the two apart once both were possible at the same ordinal.

Resolved with `approval_stage.checkpoint_label` (migration `0179`, nullable
`VARCHAR(50)`): `provisionApprovalStage` now writes its own `checkpoint.Label`
("Assess"/"Authorize"/"Review") directly onto every stage it creates, rather
than leaving it to be inferred later from sibling count.
`changeRequestApprovalStageLabel` (the new wrapper `buildChangeRequestApprovals`
actually calls) prefers this explicit label when present, and only falls
back to the original `changeRequestApprovalStagePosition` ordinal heuristic
when it's NULL — true for every ServiceNow-synced stage (that system has no
equivalent concept to sync) and any stage provisioned before this column
existed, so neither needs a backfill and nothing synced is reinterpreted.
Every checkpoint this codebase provisions going forward (Customer Approval,
Review again, Customer Review) must keep writing its own explicit label the
same way — the ordinal heuristic is now purely legacy-fallback plumbing, not
something new checkpoints should ever rely on again.

**Fields still with no real column anywhere, left unset rather than
guessed at** (see `ChangeRequestRepository`'s own doc comment for the full
list): `ConfigurationItemID` (no CMDB table exists in this schema at all);
`Type` (`domain.ChangeRequestType` — standard/normal/emergency/... — has
**no** relationship to `change_request.change_request_type`, whose real enum
values are `INFRA`/`GENERAL`, a completely different classification, not a
subset of the domain enum); `ApprovedBy`/`ApprovedOn` on
`domain.ChangeRequest` (no approver/date columns exist). `Duration`
(`cr.calendar_duration`, an `INTERVAL`) is also left unset — no confirmed
display format to render it in.

**`LegalNextStates` used to be on the list above too ("a ServiceNow
workflow-engine computation with nothing to derive it from here") — it no
longer is.** Its absence on this data source was reported live: a change
request could be created (`DATA_SOURCE=postgres-servicenow-dual-write` is
ServiceNow-first on create), but the CSM Portal's own lifecycle action bar
(`ChangeRequestActionBar.tsx`) renders nothing at all when
`legalNextStates` is empty — the reported symptom was "create works, but no
way to promote it," for every change request on this data source, not just
one. `changeRequestForwardNextStates`/`legalChangeRequestNextStates`
(`change_request_repo.go`) now compute it: a forward-only graph
(New→Assess→Authorize→{Scheduled, Customer Approval}→Implement→
Review→{Closed, Customer Review}→Closed). Every edge except
`CustomerApproval`'s and `CustomerReview`'s own outgoing move (see below)
was read directly off a real change request sitting in that exact state
on the live ServiceNow instance (its own `state` field's dropdown, which
ServiceNow itself only ever populates with the choices it currently
considers legal) — confirmed, not guessed. `"canceled"` is additionally
offered alongside the forward move(s) from every non-terminal state, since
the Cancel Change action was observed available on every reachable state.
`Rollback`/`Closed`/`Canceled`
return `nil` (terminal, no legal forward move), matching ServiceNow's own
answer for a record with none.

> **Historical — superseded by "Approval flow by change type" and "Customer
> Approval / Customer Review checkboxes" above.** Authorize no longer offers
> Scheduled / Customer Approval to a human, and Review's branch is now decided by
> `customerReviewRequired` instead of offering both. Kept for the reasoning.

**Authorize and Review each have two confirmed forward moves, not one —
found the hard way.** A first revision of this map picked a single "common
case" edge for each (Authorize→Scheduled, Review→Closed), reasoning that
`domain.ChangeRequest.HasCustomerApproved`/`HasCustomerReviewed`
(`change_request.customer_approval`/`customer_review`) record whether the
customer **has already** signed off, not whether a given change request
**requires** that gate, so they can't be used to decide the branch — true,
but it was resting on an unverified assumption that one branch was simply
the common case. Checking several more real records directly disproved
that: two Authorize-state records with no other visible difference in the
fields this schema exposes (same type, both approval/review booleans
false) had dropdowns offering `Scheduled` on one and `Customer Approval` on
the other — and the identical split was found for Review (`Closed` on one
record, `Customer Review` on another, again with no discriminating field
found). Whatever ServiceNow actually keys this decision on is not visible
anywhere in this schema, so both confirmed branches are now offered for
each of these two states rather than guessing which one applies to a given
record. This means an engineer can be offered an action ServiceNow's own
workflow would consider illegal for that specific record — an accepted
risk here, matching `PatchChangeRequest`'s own pre-existing lack of a
legal-transition check on this data source (any enum value is accepted and
written directly; this map doesn't change that) — the offered action still
gets ServiceNow's own real rejection reason back on the attempt
(`mapUpstreamError` surfaces it) rather than silently succeeding wrong.
Revisit if the real gating field is ever identified.

**This risk only actually reaches an engineer for the Review branch.** The
webapp's own `ChangeRequestActionBar.tsx` hardcodes `"customer_approval"`
into its `NEVER_OFFERED_TARGETS` list — reached only by ServiceNow's own
approval process, never human-enterable there, per that list's own doc
comment — and filters it out unconditionally regardless of what
`legalNextStates` returns, so Authorize's `Customer Approval` entry is
accurate data that never becomes a clickable button. `"customer_review"`
carries no such exclusion, so Review's `Customer Review` entry does render
as a real, selectable action.

`CustomerApproval`/`CustomerReview`'s own **outgoing** edges (what a change
request already sitting in one of those two states advances to) are a
separate, smaller gap: no real change request was found sitting in either
state despite specifically checking, so both are inferred by sequence
position (`CustomerApproval` precedes `Scheduled`; `CustomerReview`
precedes `Closed`) rather than confirmed live.

**Change request creation now always sets `state = 'NEW'` explicitly** —
`createChangeRequestFromServiceNowQuery` previously left `change_request.state`
unset entirely (the column has no `NOT NULL`/`DEFAULT`), reasoned at the
time as: ServiceNow's own create response carries no state field to
confirm what its workflow engine actually assigned, so writing
`req.State` straight through risked recording a value ServiceNow silently
overrode. That reasoning was sound but produced a worse bug, reported
live: a freshly created change request had `state = NULL`, and
`legalChangeRequestNextStates(nil)` returns `nil` — so a brand new change
request offered no promote action whatsoever, not even the one every
change request always starts with. The org's own Change Management
process flow resolves the original uncertainty directly: every change
request begins at New unconditionally, with no branch or caller input that
changes that — so `'NEW'` is not a guess at what ServiceNow decided, it is
the one value ServiceNow's real workflow always assigns on create.
`CreateChangeRequestRequest.State` is still accepted on the wire (it's
shared with `PatchChangeRequestRequest`) but has no effect at creation and
is intentionally ignored by this insert.

**New→Assess is a plain, ungated state change — `RequestApproval` has
nothing to do with it.** An earlier revision of this section documented the
New→Assess promote action as sending `{requestApproval: true}` (see
`ChangeRequestActionBar.tsx`/`buildTransitionPatch` on the frontend) rather
than `{state: "assess"}`, and had `PatchChangeRequest` locally force
`state = 'ASSESS'` whenever `RequestApproval` was true and `req.State`
wasn't itself separately provided — modeling New→Assess as a special
"request approval" ceremony, gated on the record actually being in New
(rejecting with a `ConflictError` otherwise). **Checked against the real
ServiceNow instance and confirmed wrong**: New→Assess is a plain, direct,
ungated state change — like picking a new value from a dropdown — with no
relationship to approval at all. The frontend now sends a plain
`{state: "assess"}` for this transition, exactly like every other one, and
`PatchChangeRequest` handles it generically via its existing
`if req.State != nil { ... }` branch, with no special casing for New→Assess.

`RequestApproval` is now a pure bookkeeping flag: `{requestApproval: true}`
still sets `change_request.approval = 'REQUESTED'` (other code/displays may
still care about that field), but has **no state-transition side effect at
all**, and is no longer gated on the caller's current state — it can be sent
against a change request in any state and only ever touches `approval`.

The one real approval-gated transition remains **Assess→Authorize**, handled
entirely by the separate `POST /change-requests/{id}/approvals/decision`
endpoint (`DecideChangeRequestApproval`) — unrelated to `RequestApproval` and
unchanged by any of this.

**That cascade did not actually exist when this section was first written.**
An earlier revision of this same fix claimed `DecideChangeRequestApproval`
"already cascades `change_request.state` forward on approval" — that claim
was false, based on a misread of an unrelated earlier test, and was never
actually verified. Live testing (after the direct "Change state -> Authorize"
button was removed, leaving the Approvers section the only path to Authorize)
showed approving did nothing at all to `change_request.state`. Fixed
properly: `DecideChangeRequestApproval` now applies the same
first-responder-wins quorum rule `buildChangeRequestApprovals` uses at read
time — a single approval, provided nobody on the same stage has rejected,
both (1) advances `change_request.state` from Assess to Authorize and (2)
cancels every other still-`REQUESTED` approver on that same stage, matching
real ServiceNow's own observed behavior on a genuine multi-approver group
(confirmed live: only the 1-2 who actually responded were left
Approved/Rejected, every other pending approver on the same group was moved
to Cancelled, not left sitting at Requested indefinitely). **A rejection
used to do neither** — see the dedicated writeup just below, which closes
that gap. The state cascade itself is still deliberately scoped to
Assess→Authorize only — a decision on an Authorize-stage approver still
cancels its own siblings, but has no state-cascade effect yet.

**A rejection now cancels its stage's other pending siblings too — exactly
like an approval does, at every checkpoint — but still never touches
`change_request.state`, in either direction.** This was a real, confirmed
gap, not a deliberate asymmetry: `decideChangeRequestApprovalQuery` only
ever flipped the acting approver's own row and returned, so a rejected
stage's other `REQUESTED` approvers were left sitting there forever, with
no way to tell "this stage was rejected" apart from "nobody has looked at
it yet" short of reading every row — exactly the same dead-end the original
cancellation fix (above) already closed for approvals, just left open on
the rejection side. `DecideChangeRequestApproval` now runs the identical
`UPDATE approval_stage_approver SET state = 'CANCELLED' ... WHERE stage_id
= $1 AND state = 'REQUESTED'` on a rejection too (factored into a shared
`cancelSiblingApprovalStageApprovers` helper both branches now call), at
Assess, Authorize, and Review alike — sibling-cancellation was never
Assess-specific to begin with, only the state cascade is.

`change_request.state` is deliberately left completely untouched by a
rejection, both before and after this fix — no forward advance (obviously:
nothing was approved) and, just as deliberately, **no backward rollback
either**. A live investigation of the real ServiceNow "Change Request -
Normal" workflow (wso2sndev.service-now.com) found a genuinely complex
reject/rollback pattern threaded through it — "Set Values — `cancelled when
reject`", "Set Values — `Rollback when reviews rejected`", and a dedicated
"Rollback To — `Rollback to Customer Approval Process`" activity that moves
`change_request.state` BACKWARD to an earlier stage — but that investigation
was ACL-blocked on the actual condition scripts before it could confirm
either which earlier state a given rejection rolls back to, or under what
precise conditions it does so. Implementing a guess at that targeted
rollback would be inventing product semantics with no confirmed basis
(the same discipline this file's own "On hold" section above and its
`CustomerApproval`/`CustomerReview` outgoing-edges writeup already apply to
similarly unconfirmed SN behavior), so this is left as a known, explicitly
flagged, accepted gap rather than a guess: a rejected change request simply
stays exactly where it already was.

**The "already-resolved stage" edge case this needed a decision on**: can a
rejection ever land on a stage some OTHER decision already resolved, and if
so, what should happen? Two sub-cases, handled differently and on purpose:

- A sibling of the SAME stage-resolving decision (the normal case this fix
  itself creates) can never reach this branch at all — every decision in
  this method runs inside a transaction that first locks the owning
  `change_request` row (`SELECT ... FOR UPDATE`), serializing every
  decision against every other one for the same change request, so the
  moment any decision (approval or rejection) cancels a stage's other
  `REQUESTED` siblings, a later decision attempt on one of those siblings
  fails at `decideChangeRequestApprovalQuery`'s own
  `state = 'REQUESTED'` WHERE clause first (`NotFoundError`, "no pending
  approval found") — it never even gets a `stageID` to act on, let alone
  reaches the cancellation code.
- Data this method did NOT itself create or resolve — a ServiceNow-synced
  stage, or one seeded before this fix shipped — has no such guarantee: an
  `APPROVED` row can legitimately coexist with other still-`REQUESTED` rows
  that were never cancelled, because whatever created them predates (or is
  outside) this method's own cancellation discipline. For exactly this
  case, the rejection branch checks `hasApproval` (mirroring the existing
  approval branch's own `hasRejection` check) before cancelling anything,
  and skips cancellation entirely when the stage already has an `APPROVED`
  row — a late/duplicate rejection on an already-resolved stage is a no-op
  on its siblings, not a destructive retroactive cancellation of approvers
  an earlier approval had every right to leave alone. Covered by
  `TestChangeRequestIntegration_DecideRejectionDoesNotDisturbAlreadyApprovedStage`,
  which seeds exactly this shape directly (bypassing
  `DecideChangeRequestApproval` for the approval, the way a sync would) and
  confirms the untouched sibling survives.

`TestChangeRequestIntegration_DecideRejectionCancelsSiblingApprovers` and
`...CancelsSiblingApproversAtEveryCheckpoint` (table-driven over Authorize
and Review, using a synthetic earlier-`approval_stage` history to push the
real stage to each ordinal — the same mechanism
`changeRequestApprovalStagePosition`/`isAssessStage` already read) are the
regression guards for the cancellation itself; the existing
`TestChangeRequestIntegration_DecideApprovalRejectionDoesNotCascade` already
covered (and still covers) the single-approver no-state-change case this
fix does not alter.

`domain.ChangeRequestApprover` also gained `CreatedOn`/`Comments` (both
`*string`, both read from `approval_stage_approver.created_on`/`.comments`
via `changeRequestApprovalApproversQuery`) to support a full UI redesign:
the CSM Portal's own Approvers list used to nest approvers under a
collapsible per-stage accordion card — reported live as confusing (an
approver looking for their own pending decision gained nothing from first
finding "their" stage card and expanding it) — and now renders as one flat
table (State/Approver/Assignment group/Comments/Created/Approved on),
matching real ServiceNow's own Approvers list layout exactly, with every
approver from every stage shown together rather than grouped. Both new
fields are always null on the ServiceNow-backed data source: the Choreo
`GET /change-requests/{id}/approvals` response has no equivalent fields to
populate them from.

**Linking** — `CaseID` (`work_item.parent_id`, the generic self-reference, migration
0039, not case-specific) and `AssignedEngineerID` are still PATCH-only. The
Customer Project / Deployments / Deployment products fields can now be set at
creation too (migration 0191, see "Customer project, deployments and deployment
products" below); `SearchChangeRequestView.Project`/`Case`
can still be empty (`EntityRef{}`)/`nil` for a change request that was created
without them and never linked — a real, valid state for this schema, not a bug.

**"On hold" is now a real, enforced concept — it had no representation
anywhere in this schema at all before.** A live investigation of the real
ServiceNow "Change Request - Normal" workflow (wso2sndev.service-now.com, all
56 activities mapped end to end) found "on hold" threaded through nearly
every stage transition: activities named "Assess and On hold" / "Authorize
and On hold" / "Internal Review and On hold", each immediately followed by
an `If — "Check if Change is \"On hold\""` branch that, when true, runs a
`Wait for condition — "Wait for On hold to be false"` before that stage's
own approval/transition logic is allowed to proceed at all. Nothing in
entity-service modeled any of this — no column, no gate, nothing — so a
change request here never stopped advancing through its lifecycle
regardless of any ServiceNow-side hold, a confirmed, real gap between this
mirror and the system it models.

- **Schema** (migration 0178): `change_request.is_on_hold BOOLEAN`,
  `on_hold_reason TEXT`. (`on_hold_started_on` was added here originally and dropped
  again in migration 0190 — ServiceNow has no equivalent field and nothing consumed it.) Shape follows two
  existing precedents in this same table rather than inventing a third: the
  boolean naming matches `is_customer_approval_required`/`is_customer_review_required`/
  `is_planning_visible_to_customers` (migration 0043), and the
  flag-plus-"since" pairing mirrors `work_item.workaround_provided_on`/
  `workaround_provided_by_user_id` (migration 0021) — a nullable TIMESTAMPTZ
  recording *when* a state began, not a second boolean. `on_hold_reason` is
  free TEXT, matching every other free-text change_request column here
  (`justification`/`impact_description`/...): there is no fixed, closed
  vocabulary of hold reasons anywhere to draw an ENUM from. All three are
  nullable with no DEFAULT, so a record that predates this migration simply
  reads as "never on hold" (`OnHold` nil on the wire) rather than `false` —
  the same "a record predating a column has no opinion on it" posture this
  file already documents for e.g. `account.deleted_on`.
- **Domain** (`internal/domain/entity.go`): `SearchChangeRequestView` (and
  therefore `ChangeRequest`, which embeds it) gained `OnHold *bool`/
  `OnHoldReason *string` on the read side.
  `PatchChangeRequestRequest` gained `OnHold *bool`/`OnHoldReason *string` on
  the write side — plain optional pointers, not the tri-state
  pointer-to-pointer convention the Group C1/C2 "field-parity additions"
  use: `OnHoldReason` has no standalone "explicit clear" wire shape of its
  own (clearing it always goes through `OnHold: false` instead — see below),
  so a second level of nil-ness would have nothing to express.
- **Combinable, not exclusive — a deliberate, documented choice.** The task
  that added this asked for a reasoned choice between the two, matching
  whichever existing pattern this endpoint already follows most
  consistently. `UpdateCaseRequest` (case's own PATCH) has a real exclusive/
  combinable split (`state`/`watchList`/`assigneeEmail`/`parentId`/
  `acknowledge` mutually exclusive; `subject`/`description`/... freely
  combinable — see "PATCH /cases/{id}" above) — but `PatchChangeRequestRequest`
  has **no such grouping at all**: every existing field on this PATCH (state,
  impact, assignedTeamId, justification, requestApproval, ...) is already
  independently settable and freely combinable with every other field, with
  only one blanket "at least one field must be provided" check. Introducing
  a new exclusive group just for `onHold` would be inventing a new pattern
  for this one endpoint rather than following its own established one, so
  `OnHold`/`OnHoldReason` are fully combinable — including with `State`
  itself, which is exactly what the simultaneous-clear-and-advance behavior
  below depends on.
- **The gate** (`patchChangeRequestTx`, immediately after `work_item`'s own
  `UPDATE ... RETURNING id` succeeds — **not** before any write runs, see
  below for why): a PATCH that sets `state` is rejected with a
  `ValidationError` when `change_request.is_on_hold` is **currently**
  `true` — read fresh inside the same transaction, locked `FOR UPDATE`,
  never from whatever this same PATCH's own `crSets` might also be setting.

  **Caught on review, fixed before merge**: an earlier revision ran this
  check first, as a plain unlocked `SELECT`, before `work_item` was ever
  touched. That left a real race — a concurrent `{onHold: true}`-only PATCH
  could commit in the window between this read and this transaction's own
  later writes, letting a state-changing PATCH land against a record that
  was actually on hold by the time it committed. The fix isn't simply
  adding `FOR UPDATE` at that same early spot, though: every PATCH,
  state-changing or not, always writes `work_item` first (`wiSets` above
  always includes at least `updated_on`/`updated_by`) and `change_request`
  second (`crSets`, whenever it's non-empty) — so locking `change_request`
  at the old, earlier position would make this one code path take the
  *opposite* lock order from every other PATCH, and two transactions taking
  the same pair of locks in opposite orders is exactly how Postgres
  deadlocks. Moving the gate to run after `work_item` is already locked
  keeps the order consistently `work_item` → `change_request` everywhere.
  **The one deliberate
  exception**: `{state: X, onHold: false}` in the same request is allowed
  straight through — "take it off hold and advance in one call" (an
  approver clearing a hold and immediately promoting the record) is a
  legitimate, common single action, not two separate PATCHes, so a request
  that is *also* turning `OnHold` off is excluded from the gate rather than
  rejected by it. Taking a record off hold with no state change at all
  (`{onHold: false}` alone) is **never** blocked by anything, regardless of
  the record's current lifecycle state, terminal states included. A PATCH
  that never touches `state` at all (editing `description`, say) is
  completely unaffected by this gate either way, on-hold or not —
  deliberately: being on hold only ever blocks *advancing the lifecycle*,
  never any other field.
- **The write semantics** (same function, in the `change_request` `UPDATE`'s
  own field-by-field block): `OnHold: true` sets `is_on_hold = true`
  and sets `on_hold_reason` to `OnHoldReason` if provided in the same
  request, else clears it to `NULL` (a fresh hold event does not inherit a
  stale reason text from whatever hold period preceded it). `OnHold: false`
  always clears `on_hold_reason` to `NULL` regardless of whether `OnHoldReason` also accompanies the same request —
  taking a record off hold wins over setting a reason in the same call.
  `OnHoldReason` sent alone (`OnHold` omitted) only updates the reason text,
  letting a caller correct or add a reason on an existing hold without
  resending `OnHold` itself; it has no effect on `is_on_hold`
  and is not validated against the record's current
  on-hold status (a reason sent while not on hold is written but harmless —
  not cross-validated, matching this PATCH's existing "don't over-engineer a
  rarely-meaningful combination" posture elsewhere in this same field set).
- **Not done here, deliberately**: no search filter on `isOnHold` and no
  `AggregateChangeRequests` grouping by it — out of scope for this pass,
  following the same "accepted, not wired" posture `changeRequestWhereClause`
  already documents for `assignmentGroupId`. The webapp's own on-hold toggle
  and a blocked-reason display on the action bar are a deliberate follow-up
  cycle once this API contract exists, not part of this change.

**The customer's outcome flags are the customer's alone.**
`PatchChangeRequestRequest.IsCustomerApproved` / `IsCustomerReviewed`
(`domain.ChangeRequest.HasCustomerApproved` / `HasCustomerReviewed` on the read side;
columns `is_customer_approval_required` / `is_customer_review_required`, migration 0043,
plain booleans, no `approval_stage` involvement of their own) used to be written
straight through in `patchChangeRequestTx` from any caller, then (a first fix) from an
internal caller or a registered `PORTAL_USER` contact, one-way-locked
(`authorizeChangeRequestCustomerFlagWrite`). **Compliance rule (the user's decision):
no staff action records the customer's approval or review on the customer's behalf**
-- the answer is the customer's decision and ServiceNow's record of it is audited --
so that function, and the internal caller's right to stamp the flags, are gone:

- **A request that carries either flag from anyone but the customer is a 400** -- the
  caller is not an external customer answering (`IsExternalCaller`, which already
  returned through `answerCustomerStageViaPatch`): internal staff, staff who also hold
  an external record, an internal client credential, a context with no identity. True
  or false, alone or with a state or other fields, whatever is stored (a no-op
  `true` -> `true` is refused too): `isCustomerApproved cannot be set on the customer's
  behalf: the customer's approval can only be given by the customer in the Customer
  Portal` (likewise `isCustomerReviewed` / "review"; `refuseStaffCustomerOutcomeFlags`,
  decided before anything is looked at or written). Refused, never silently ignored,
  so a client that still sends them (the CSM microapp's edit dialog did) learns it.
- **The flags are stamped by exactly one thing**: the customer's own answer
  (`applyCustomerStageOutcome`, true only), through `PATCH {isCustomerApproved|
  isCustomerReviewed}` from a registered contact or the decision route -- see "Customer
  answers through PATCH". The one-way lock stays there: a rejection of a flag already
  `true` is a 400 `locked once set to true`. There is no override path for anyone.
- **Who is "a registered contact"**: `callerIsRegisteredPortalContact` -- a
  `project_contact` of the change request's OWN project (`work_item.project_id`), in
  state `REGISTERED`, holding the `PORTAL_USER` project role via `project_contact_group`
  -> `project_group_role` -> `project_role` (the join chain
  `CaseRepository.ProjectContactEmailsByRole` / `ProjectContactRepository` use). It has
  no shortcut for an internal caller any more, so nothing built on it can let staff answer
  for the customer.
- **A project with no qualifying contact** simply has nobody who can answer: the change
  request waits in the customer state (cancel, re-schedule or, for a review, roll back; a
  contact registered later is asked when the stored `projectId` is restated). Request Approval
  refuses to send a change there (rule 7 of the customer requirements lock, same test as the
  provisioning), so this is a legacy row or the residual edge (every contact deactivated after
  Request Approval).
- **The ServiceNow-backed data source** is a different mechanism (its scripted API's
  dedicated `patchCustomerApproved` / `patchCustomerReviewed` handlers gate flipping either
  field on the change sitting in the matching state, and the "off" direction there drives a
  real state transition: `isCustomerApproved: false` -> Cancelled, `isCustomerReviewed: false`
  -> Rollback; see `EditChangeRequestDialog.tsx`'s doc comment). `sn_change_request_service.go`
  forwards the PATCH to ServiceNow, which is the authority there (this service cannot tell
  staff from the customer on that source without an identity lookup); the CSM BFF refuses
  the two flags from its staff callers for every data source. Only the offered states are
  filtered on that source (`withoutCustomerOutcomeStates`).
- **Tests**: `change_request_no_bypass_integration_test.go` (`TestChangeRequestNoBypassIntegration_*`),
  `change_request_repo_integration_test.go` (`TestChangeRequestIntegration_PatchCustomerFlag*`:
  staff refused whatever is stored; the registered contact, a contact of another project, a
  contact with no `PORTAL_USER` role and an invited one against the customer's own answer; the
  lock on a flag already true), `change_request_repo_test.go` (`TestRefuseStaffCustomerOutcomeFlags`,
  `TestRefuseStaffExitFromCustomerState`). **Environment quirk**: the local docker-compose
  stack's `CHANGE_REQUEST_TEST_DSN` connects as the `postgres` role, a Postgres superuser, which
  bypasses every RLS policy, so a "different project" / "invited contact" PATCH is refused by this
  code's own `ForbiddenError` instead of `work_item`'s RLS `NotFoundError`; the tests' doc comments
  say so, and the suite is also run as `csm_app` (RLS enforced).

## Fixing case enum-casing/mapping bugs and GetCaseByID's false 404s

Found in production logs after the plural/singular fix shipped: every
`case_state_enum`/`case_issue_type_enum`/`case_work_state_enum`/
`engagement_type_enum` filter and write in `case_repo.go` cast a
`domain.CaseState`/`CaseIssueType`/`CaseWorkState`/`EngagementType` value
(all lowercase, e.g. `"work_in_progress"`) straight into its Postgres enum
column (all `UPPER_SNAKE_CASE`, e.g. `'WORK_IN_PROGRESS'`), so every
`SearchCases` state/severity/issueType/workState/engagementType filter and
every `UpdateCase` state/severity/workState write failed with `invalid input
value for enum ... (SQLSTATE 22P02)`. Fixed with `strings.ToUpper(...)` at
every write/filter site and `strings.ToLower(...)` at every read site
(`GetCaseByID`, `SearchCases`, `scanUpdatedCase`) — for state, issue type,
work state, and engagement type, whose domain and real-column values match
1:1 once case-folded.

**Severity is the one exception**: `case_severity_enum`'s real labels are
`'S0'`..`'S4'`, completely unrelated to `domain.CaseSeverity`'s
catastrophic/critical/high/medium/low — case-folding alone can't bridge
that. `caseSeverityToEnum`/`caseSeverityFromEnum` (`case_repo.go`) map
between them using the standard S0=most-severe/S4=least-severe ITSM
convention, since no migration comment or other table states the intended
correspondence. Flagged in the maps' own doc comment in case that
assumption is ever wrong — but without some mapping, severity can't be
written or filtered on Postgres at all.

**`GetCaseByID` also had a separate, unrelated bug**: it inner-joined
`deployment`/`deployed_product`/`product` (all nullable FKs on `work_item`,
same as `SearchCases` already documented for the same three tables), so any
case missing one of those links came back zero rows — misreported as 404
"case not found" — while still appearing correctly in `SearchCases`'s
result list, since that query already used `LEFT JOIN` for these three.
Fixed by matching `SearchCases`'s join type; `CaseView.DeploymentDetails`/
`DeployedProductDetails` are already pointer fields, so this needed no
domain/contract change, only nil-checks in the scan.

## case search accountId filter: accepted by the parser, silently never applied by the repository

Found live, from `apps/csm-portal/backend`, while verifying a new feature that filters
`POST /cases/search` by `accountId`/`in` against this service running locally against a
real copy of the database: the filter was accepted by `case_filters.go`'s parser (no
400, a clean 200) but the result set was every case-like work item in the system
(22,361 rows) rather than the one account's own (1,585, confirmed directly by SQL) —
the filter was silently a no-op. Root cause: `caseFieldPredicates`
(`internal/repository/case_field_predicates.go`) builds a SQL predicate for every field
`case_filters.go` accepts except `accountId` — unlike the structurally identical
`ProjectIDs`, there was never an `AccountIDs` case in that function at all, so parsing
an `accountId` filter produced a `caseFieldSet` whose `AccountIDs` had nowhere to go.
Fixed by adding an `AccountIDs []string` field plus its own predicate
(`wi.account_id = ANY($N::uuid[])`, mirroring `ProjectIDs`'s exact shape) and wiring it
into `caseFieldSet{...}`'s one production construction site in `case_repo.go`.

This is a real, pre-existing data-isolation bug, not something the new feature
introduced: any caller filtering a case search by `accountId` got every account's
cases back, not just the one asked for. It was only caught because the new feature was
verified against a real, locally-run instance of this service and real data, not a
hand-rolled fake test double — a fake proves a caller's HTTP request is shaped
correctly, never that the service receiving it actually applies the filter.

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

## Fixing the plural/singular table-name mismatch

`case_repo.go`, `project_repo.go`, `product_repo.go`, `product_version_repo.go`,
`deployment_repo.go`, and `deployed_product_repo.go` used to query plural,
unquoted table names (`cases`, `projects`, `products`, `accounts`,
`deployments`, `deployed_products`, `case_comments`) that never existed in
`migrations/`, which instead define singular/quoted `"case"`, project,
product, account, deployment, deployed_product, split across
`work_item`+`"case"`. All six are now fixed **except one method** —
`case_repo.go`'s `CreateCase`, see below.

- **`product_version_repo.go`**: pure rename (`product_versions` →
  `product_version`, `created_at`/`updated_at` → `created_on`/`updated_on`).
  No other column was wrong.
- **`deployment_repo.go`**: same rename. `DeploymentView` no longer carries
  `createdBy`: `deployment.created_by` is a plain `VARCHAR` audit string (an
  email) and `"user".email` is not unique, so the old
  `LEFT JOIN "user" ON LOWER(email) = LOWER(created_by)` returned one row per
  matching user and duplicated deployments in the list. The join and the field
  were removed; no consumer read it.
- **`deployed_product_repo.go`**: rename, plus `dp.product_version_id` →
  the real column `dp.version_id`. Also newly populates `Cores`/`TPS`/
  `Category` from `core_count`/`tps_count`/`product_category` — real columns
  that existed but were never selected at all (a distinct, adjacent gap,
  fixed in the same pass since it was a one-line addition once the query
  was being rewritten anyway). `update_level_info` (JSONB) → `Updates` is
  still not populated: its actual JSON shape isn't confirmed against any
  real payload, so it's deliberately left nil rather than guessed at.
- **`product_repo.go`**: `class`/`product_class_enum` don't exist anywhere
  in the migrations. The real, unambiguous equivalent is
  `product.category` (`product_category_enum`: `SOFTWARE`/`SERVICE`) —
  `domain.Product.Class`'s own values (`"software"`/`"service"`) match it
  1:1 once case-folded; `manufacturer`/`business_unit`/`unit` are different
  classification axes on the same table, not substitutes for this one.
- **`project_repo.go`**: rename, plus two fields with **no real column at
  all** (`subscriptionType`, `closureStatus`/`account.tier` — ServiceNow
  vocabulary with values like `"managed_cloud_subscription"`/`"read_only"`
  that don't match any of `project`'s several different closure-state
  columns, and `account` has no tier-like column whatsoever) — left as
  their zero value rather than mapped to a guessed-at column, with a doc
  comment explaining why. `AgentEnabled`/`KbReferencesEnabled` *do* have a
  clear real-column match despite the name difference
  (`account.ai_gen_response_enabled`/`smart_knowledge_base_suggestions_enabled`)
  and are populated from them (both nullable `BOOLEAN`s, treated as `false`
  when `NULL`).
- **`case_repo.go`**: the largest of the six — `work_item`+`"case"` is a
  genuine two-table split (not a single mis-named table), so every method
  needed a real rewrite, not just a rename:
  - `GetCaseByID`/`SearchCases`: case-specific fields
    (severity/issue_type/state/work_state/closed_on) come from `"case"`;
    everything else (number, subject, description, created_on/updated_on,
    created_by, the project/deployment/deployed-product/account ids,
    assignee, parent) comes from `work_item`, since those are common to
    every work_item type, not case-only. `SearchCases` LEFT JOINs `"case"`
    (it can return non-case types too — `service_request`, `engagement`,
    `security_report_analysis` — and `"announcement"` rows have no
    deployment/deployed-product at all), so applying a state/severity/
    issue-type/work-state filter implicitly narrows results to case-type
    rows, since a non-case row's joined `"case"` columns are always `NULL`.
    `EngagementTypes` filters/selects from the separate `engagement` table
    (`eng.type`, migration 0024) the same way, LEFT joined. `ParentCase`
    now resolves its `Type` from the parent's own real `work_item.type`
    (via `work_item.parent_id`, migration 0039 — a generic self-reference
    across every work_item type, not case-specific) instead of always
    hardcoding `"case"`; `RelatedCase` (`"case".related_case_id`, migration
    000038) is genuinely case-specific, so hardcoding `"case"` there is
    still correct. `account_id` is read directly off `work_item.account_id`
    (a real, direct column — migration 0021) rather than derived
    transitively through the project, since work_item has its own.

    **`work_item.account_id` was never populated at create time, on any of
    the five SN-first create paths.** `CreateCaseFromServiceNow`'s five
    `create*FromServiceNowQuery` inserts (case/announcement/service_request/
    engagement/security_report_analysis) all wrote `project_id`/
    `deployment_id`/`deployed_product_id` but never `account_id` — so a case
    created on `DATA_SOURCE=postgres-servicenow-dual-write` always showed a
    blank Account on its overview card, even though its project has one.
    `CreateCaseRequest` has no `accountId` field for a caller to supply
    (ServiceNow's own create response doesn't return one either — there was
    genuinely nothing to write), so every insert now derives it with
    `(SELECT account_id FROM project WHERE id = $7)`, `$7` being the
    already-bound `project_id` parameter — no new bind parameter needed. The
    plain-Postgres-only `CreateCase` (still 503s on `work_item.number` — see
    "CreateCase and case numbers" below) got the same fix via a `LEFT JOIN
    project` for consistency, even though it can't be exercised yet.
  - `CreateCaseComment`/`SearchCaseComments`: now target the real
    generic `comment` table (migration 0040, keyed by `work_item_id`, not
    `case_id`) instead of the nonexistent `case_comments` — sharing the
    same `comment_type_enum` mapping `commentTypeToEnum` in
    `comment_service.go` uses (`caseCommentTypeEnum`/`caseCommentEnumType`
    in `case_repo.go`, kept local rather than importing the service package
    per this repo's own layering rule). `CreateCaseComment` refuses
    `CommentTypeActivity` for the same reason `commentService.CreateComment`
    does (`APPROVAL_HISTORY` is ServiceNow-audit-trail-only). This also
    required a one-line, tightly-coupled fix in `case_service.go`:
    `CreateCaseComment` used to pass the resolved user's **UUID** as
    `req.CreatedBy` (matching the old, nonexistent `case_comments` table's
    assumed UUID FK); it now passes the user's **email**, matching
    `comment.created_by`'s real `VARCHAR` shape — this was a necessary,
    coupled fix, not scope creep, since the two bugs are the same
    underlying wrong-schema assumption surfacing in two layers.
  - `UpdateCase`: now a single `WITH` CTE updating both `"case"`
    (state/severity/work_state/closed_on) and `work_item` (updated_on) in
    one round trip — the `work_item` CTE's `AND EXISTS (SELECT 1 FROM
    updated_case)` guard means a nonexistent id updates nothing in either
    table, not a partial update.
  - **`CreateCase` is still broken, deliberately** — this is the one
    method that can't be fixed with a rename. `work_item.number` and
    `work_item.wso2_id` are both `UNIQUE` with no DB default and **no
    backing sequence anywhere in `migrations/`** — despite this file's own
    "Database migrations" section documenting the intended design
    ("generated from dedicated sequences via column defaults"), no
    `CREATE SEQUENCE` for either one was ever actually added, and the
    intended number *format* isn't specified anywhere either (ServiceNow's
    own case numbers look like `"CS0023001"`, but that's not proven to be
    the intended Postgres-native format). Explicitly deferred per product
    decision rather than guessed at. Whoever picks this up next needs to
    decide: a new migration adding sequences + column defaults (fulfilling
    the already-stated design), or Go-side generation with a retry-on-
    conflict loop — either way, the exact prefix/padding/format needs a
    real answer, not an invented one.

## A freshly created case silently omitted escalationLevel/isEscalated entirely

Found the same way as the project-fields gaps above (HAR diff, this time against case-creation
traffic): `GET /cases/{id}` genuinely has real Postgres backing and working code for both fields
(`GetCaseByID` already selects `current_escalation_level`/`is_escalated` and `SearchCases`'
own escalation filter already treats a NULL row as "not escalated" -- see this file's own
"escalation (isEmpty / isNotEmpty)" note), but a brand-new case has NULL for both columns
(case creation sets neither), and the read path passed that NULL straight through as `nil` --
which `omitempty` then drops from the response entirely, rather than rendering the same
"never escalated" default ServiceNow's own case response always includes (`escalationLevel:
{id: "0", label: "EL0"}`, `isEscalated: false`) from the moment a case exists. Fixed by
defaulting NULL to that same state in `GetCaseByID`, matching the semantic the filter side
already gives NULL rather than inventing a new one.

## POST /deployments/{id}/products/search dropped product.abbreviation on Postgres

`ProductRef.Abbreviation`'s own doc comment claimed "absent on the Postgres data source, whose
products table has no equivalent column" -- checked directly against real data and this is
wrong: `product.code` (migration 0015) holds exactly this value (`"wso2am"` for `"WSO2 API
Manager"`, `"wso2is"` for `"WSO2 Identity Server"`), the same vocabulary this field's own doc
comment already describes the product-updates catalogue keying on. `SearchDeployedProducts`
simply never selected it. Fixed by adding `p.code` to the query and scanning it straight into
`Product.Abbreviation` (already the correct `*string` type for a nullable column). Doc comment
corrected to match.

## SearchDeployedProducts 500'd on a row whose update_level_info isn't a JSON array

Found while verifying a downstream caller's filters end to end against a real, locally-run
instance of this service (not a hand-rolled fake) and real staging data: `POST
/deployed-products/search` (and anything that calls `SearchDeployedProducts` transitively,
which includes the customer-health `hasEolProduct` flag and its new `product` filter in
`apps/csm-portal/backend` -- see that repo's own `CLAUDE.md`) failed outright with a 500 for
any request whose result set included one specific real, synced shape: `deployed_product.update_level_info` is JSONB with no shape constraint at the
database level, and while the overwhelming majority of real rows are either `NULL` or a JSON
array (the only shape `json.Unmarshal(..., &[]domain.ProductUpdateEntry{})` can read), a real
minority on staging are a JSON object or a plain string. `SearchDeployedProducts`'s scan
returned that unmarshal error directly, failing the whole page -- not just the one malformed
row -- for any caller unlucky enough to have one of those rows land on their page. This broke
the customer-health summary endpoint **unfiltered**, for any account whose deployments happen
to include such a row, which is exactly the failure mode a live verification pass against
staging surfaced (a plain, no-filter request 500ing).

Fixed the same way this file's own `Updates` field is already documented elsewhere ("not
populated... deliberately left nil rather than guessed at" -- `product_version.update_level_info`
history): a row that can't be decoded into `[]domain.ProductUpdateEntry` is logged
(`slog.WarnContext`, the deployed product's id and the raw error) and left with `Updates`
unset, exactly like a row with nothing recorded at all, instead of failing the entire search.
`TestSearchDeployedProductsDescriptionAndUpdates` (the existing integration test for this
column) gained a third fixture row with an object-shaped `update_level_info` pinning this.

## GET /projects/{id} and POST /projects/search were missing most of a project's own fields

Found by diffing the Postgres and ServiceNow customer-portal responses field-for-field
(HAR capture comparison) against the real customer-portal-backend-v2 traffic: `GetProjectByID`
never selected most of `ProjectDetailsView`'s own fields, even though every one of them has a
real Postgres column (migration 0014) -- `account.ownerEmail`/`technicalOwnerEmail`,
`closureState`, `onboardingStatus`, `goLivePlanDate`, `onboardingExpiryDate`, and all six
query/onboarding-hours balances (`totalQueryHours`, `consumedQueryHours`, `remainingQueryHours`,
`totalOnboardingHours`, `consumedOnboardingHours`, `remainingOnboardingHours`) all came back as
their zero value regardless of what was actually stored. Fixed by extending `GetProjectByID`'s
query and scan:
- `mgr`/`tow` are two new `LEFT JOIN "user"` aliases resolving `account.account_manager_id`/
  `technical_owner_id` to `.email` -- the same two FKs `account_repo.go`'s own
  `accountSelectColumns` already resolves for `GET /accounts/{id}`, reused here under the same
  alias names. `TechnicalOwnerEmail`'s mapping is exact (the column is literally named
  `technical_owner_id`); `OwnerEmail` is inferred as `account_manager_id` -- the account's other
  named "owner" role, and the one ServiceNow's own project payload pairs with
  `technicalOwnerEmail` the same way. Revisit if that pairing turns out to be wrong.
- `wso2_closure_state`/`onboarding_status`/`onboarding_go_live_date`/`onboarding_go_live_plan_date`/
  `onboarding_expiry_date` scan straight into `ProjectDetailsView`'s already-pointer fields --
  no local var needed, same NULL-tolerance as every other optional column here.
- The six query/onboarding-hours balances are stored as `INTERVAL`, not a plain number;
  `EXTRACT(EPOCH FROM ...) / 3600.0` converts to hours in SQL (matching
  `project_case_stats_repo.go`'s existing `EXTRACT(EPOCH ...)` convention for a duration column)
  and scans directly into the matching `*float64` field -- a NULL interval extracts to a NULL
  numeric, preserving "not tracked" instead of becoming a fabricated `0`.

`ProjectClosureFields.ClosureState`'s own doc comment used to say "(ServiceNow data source only)"
-- stale even before this fix, since `project.wso2_closure_state` was always a real column; only
the query never read it. Corrected to say it's populated on both data sources now.

`POST /projects/search` had the same gap for `closureState` specifically, but through a second,
independent bug on top of the first: `project_repo.go`'s `SearchProjects` query never selected
`wso2_closure_state` at all (so `domain.Project` had nowhere to put it), **and**
`project_service.go`'s `domain.Project` -> `domain.ProjectView` mapping didn't copy the field
across even after it was added to the repo type -- the same shape of bug this file's own
`StartDate` fix (see "SearchProjects crashed..." below) already hit once for a different field on
this exact mapping. Both had to be fixed together: `domain.Project` gained a `ClosureState *string`
field, the repo query now selects `p.wso2_closure_state::TEXT`, and the service layer's
`ProjectView` construction now sets `ProjectClosureFields: domain.ProjectClosureFields{ClosureState: p.ClosureState}`.

Two things intentionally left untouched by this same audit, not code bugs:
- `GET /projects/{id}/features`' `acceptedSeverityValues`/`has*Access` flags being empty on some
  environments is a **migration data-backfill gap, not a code bug** -- confirmed live: migration
  000085's `ADD COLUMN`s exist, but its `UPDATE ... WHERE name = '<project type>'` backfill never
  ran, because that environment's schema is owned by a separate sync tool (its own
  `csm_migration_*` tracking tables, an entirely different numbering/naming scheme) that mirrors
  column shape but has no way to replicate entity-service's own custom seed-data logic embedded in
  a migration file. Redeploying entity-service will not fix this on its own; the backfill has to be
  run directly against that environment.
- `GET /projects/{id}/filters`' `severityBasedAllocationTime` has no real Postgres source and was
  deliberately not derived from `sla_policy` (migration 0136 and its ServiceNow-synced rows) as a
  substitute -- checked directly against real data, and none of that table's `RESPONSE`-target
  durations match the actual per-severity minutes a real project's filters response returns, so
  synthesizing a value from it would risk returning a plausible-looking but wrong number. This
  stays an explicit TODO (see `project_metadata_service.go`'s own comment) rather than a fix.

## PATCH /projects/{id}: closureState is a direct admin override

`project.wso2_closure_state` was, until now, always derived — recomputed via `wso2ClosureStateRule`
from the three sub-state fields (`endDateClosureState`/`invoiceDueDateClosureState`/
`complianceViolationClosureState`) whenever a PATCH touched any of them (see `updateProjectTx`).
`domain.ProjectUpdateRequest` gained a fourth, independent field, `ClosureState *string
json:"closureState,omitempty"`, letting a caller set the overall status directly to one of
`wso2_closure_state_enum`'s five values (`OPEN`/`READ_ONLY`/`CLOSED`/`RESTRICTED`/`SUSPENDED`,
validated the same case/whitespace-tolerant way the three sub-state fields already are --
`wso2ClosureStateLabels`, `validateClosureFields`) — this is what backs the CSM Portal's "admin can
set a project's closure state directly" feature.

- **Applied in `updateProjectTx` *after* the sub-state recompute**, so a request naming both (rare,
  not rejected) leaves the caller's own explicit value in place rather than whatever the three
  sub-states would otherwise derive -- the plain `UPDATE project SET wso2_closure_state =
  $2::wso2_closure_state_enum WHERE id = $1` runs unconditionally whenever `req.ClosureState != nil`,
  independent of (and after) the existing `IF any sub-state set THEN recompute` block.
- **A deliberately simple, documented-caveat mechanism, not a tracked override** -- no new column
  records that a value was set manually rather than derived. The accepted trade-off: a LATER PATCH
  that touches any of the three sub-state fields recomputes `wso2_closure_state` from them again,
  silently overwriting the override with no memory that one was ever set. Chosen over a
  tracking-column design specifically because this endpoint has no production traffic pattern yet
  that depends on surviving a sub-state write afterward -- the same "don't build for a regression
  that doesn't exist yet" judgment call this file's own usage-metrics fix made earlier (see "Instances
  and usage tracking" above).
- **`hasStoredProjectFields` now includes `ClosureState`**, so a request naming only it is recognized
  as having something to write (previously would have hit the "at least one field must be provided"
  validation error). **`hasSNMirrorableProjectFields` is the older check, kept separate and used only
  to gate the dual-write ServiceNow mirror dispatch** -- `ClosureState` is deliberately excluded from
  it: it has no ServiceNow equivalent at all (`snProjectUpdateService`'s own payload struct doesn't
  carry it), so a `postgres-servicenow-dual-write` request naming only `closureState` must not
  dispatch a mirror write — one would only ever fail against `snProjectUpdateService`'s own "at least
  one field must be provided" check, recorded as a pointless, permanently-failing
  `sn_writeback_failures` row for a field that system was never going to support.
- **No admin-only enforcement at this layer.** Same posture as every other field on this request:
  entity-service only authorizes the caller against the project itself (`authorizeProject`); which
  *human roles* may set `closureState` specifically is enforced entirely in `apps/csm-portal/backend`
  (see that repo's own `CLAUDE.md`), the established "narrow a shared endpoint in-handler" pattern
  this codebase already uses for `PermCreateAnnouncement`/Security Center rather than re-gating the
  whole route (which other fields on this same PATCH, like `hasAgent`, still need `cs_engineer` to
  reach).

## GetProjectByID 404'd on any project with no linked account

Found in the same audit pass as the SearchProjects fix below, by explicitly
testing a project confirmed to have `account_id IS NULL` (not just spot
checking one that had an account, which the first pass over this endpoint
missed). `GetProjectByID`'s `JOIN account a ON p.account_id = a.id` was an
INNER JOIN, so a project with no linked account produced zero rows and came
back as `&apierror.NotFoundError{Msg: "project not found"}` even though the
project genuinely exists -- confirmed live against one of the 14 (of 1956)
such projects. Same class of false-404 `GetCaseByID` already had for its own
optional joins (see "Case-like work_item types" history above) before that
was fixed. Fixed the same way: `JOIN` -> `LEFT JOIN`, with `a.id`/`a.name`
scanned into nullable locals and left as `ProjectAccountRef`'s zero value
(`""`, not fabricated) when no account matched -- `Account` stays a required,
always-present object on the wire (`ProjectDetailsView.Account` has no
`omitempty` and no doc comment claiming otherwise), just with empty fields,
rather than changing the JSON contract to nullable. `ActivationDate`/`Region`
already tolerated a LEFT JOIN's NULLs without any change, since
`ProjectAccountRef` already types them as pointers.

## SearchProjects crashed on any page containing a NULL start_date/end_date/account_id

Found while auditing whether `GetProjectByID`/`SearchProjects` still work
correctly. `project.start_date`/`end_date`/`account_id` (migration 0014)
are all nullable, but `domain.Project` (the internal repository<->service
handoff type `SearchProjects` uses -- never serialized directly; `ProjectView`
is what actually reaches a caller) had non-pointer `time.Time`/`string`
fields for them, so `project_repo.go`'s scan failed with `cannot scan NULL
into *time.Time` the moment any of the 13-14 (of 1956) rows with a NULL date
reached the query -- confirmed live, and this wasn't a rare edge case: the
very first unfiltered page (most-recently-created projects first) already
contained one. Fixed by making `Project.AccountID`/`StartDate`/`EndDate`
pointers, matching `ProjectDetailsView`'s own already-pointer `StartDate`/
`EndDate` (which already carries a doc comment for exactly this "ServiceNow
may legitimately leave either unset" reality). Also fixed a second, smaller
gap found in the same pass: `project_service.go`'s mapping into `ProjectView`
never set `StartDate` at all (only `EndDate`), even though `ProjectView.
StartDate` is a real, already-documented field -- both now pass through
directly rather than being re-boxed through a local copy. `ProjectView.
Account` staying `nil` for Postgres-sourced results is unrelated and
unchanged -- that one's already documented as "(ServiceNow data source
only)", a deliberate scope boundary, not a bug. Verified by paging through
all 1956 projects (every NULL row included) with no error afterward.

## SearchProjects silently dropped GoLiveDate -- only GetProjectByID selected it

`project.onboarding_go_live_date` was selected by `GetProjectByID`'s own
query but not by `SearchProjects`'s -- the same class of "two independently-
written queries against the same table can drift in which columns they
SELECT" gap this file's own `ClosureState`/`StartDate` history already
covers. Found by a caller that needs to know whether a project has gone
live when searching by account rather than fetching one project at a time
(`apps/csm-portal/backend`'s customer-health `hasNoGoLive` risk flag -- see
that repo's own `CLAUDE.md`). Fixed across all three layers: `domain.Project` and
`domain.ProjectView` both gained a `GoLiveDate *time.Time` field,
`project_repo.go`'s `SearchProjects` query now selects
`p.onboarding_go_live_date` alongside `p.onboarding_status`, and
`project_service.go`'s `domain.Project` -> `domain.ProjectView` mapping
copies it across (`TestSearchProjects_GoLiveDateReachesResponse` pins this
last step specifically, the same way `TestSearchProjects_ClosureStateReachesResponse`
already does for `ClosureState`). On the wire, `ProjectView.GoLiveDate`
marshals as a full RFC3339 timestamp -- a different format from
`AccountView.ActivationDate`'s plain `YYYY-MM-DD` (see `dateOnlyOrNil` in
`account_service.go`), so a caller reading both needs two different
`time.Parse` layouts.

## SearchDeployments's permanent active-only filter missed real EOL product history

`SearchDeployments`'s SQL has always had a permanent, hardcoded
`d.is_active = TRUE` filter with no way to override it (see that query's own
long-standing doc comment) -- the right default for a general UI listing
(a deactivated deployment should simply stop appearing, permanently), but
wrong for a caller that needs to see every deployment's product history
regardless of its current active state. Found live: `apps/csm-portal/backend`'s
customer-health `hasEolProduct` risk flag was a false negative for a real
staging account whose only deployments carrying expired product versions
were all `is_active = false` -- confirmed directly against the database
(the account's two *active* deployments had zero deployed products at
all), not just inferred from the code.

`SearchDeploymentsRequest` gained `IncludeInactive bool
json:"includeInactive,omitempty"` -- additive, so every existing caller
(every general deployment listing, Usage Metrics included) that leaves it
unset/false gets byte-identical behavior; `deployment_repo.go`'s
`SearchDeployments` only applies the `is_active = TRUE` predicate when it's
false. `apps/csm-portal/backend`'s own `entityDeploymentsSearchRequest`
mirrors the field the same way, and only its customer-health
`projectHasEolProduct` sets it -- its project-detail view's own plain
"Deployments" list keeps a separate, `includeInactive: false` fetch, so
that list's unrelated active-only semantics are untouched. Verified both
with a real-Postgres RLS integration test
(`TestDeploymentRLSIntegration_IncludeInactive`: the flag surfaces an
inactive deployment without bypassing project-membership scoping) and
against the live staging account the bug was found on.

## CreateCase and case numbers (Postgres data source)

**Table names are fixed.** `caseRepo.CreateCase` used to `INSERT INTO cases`, a
table that does not exist (staging has no plural entity tables: it is `work_item`
plus the `"case"` extension). It now writes a `work_item` row (type `CASE`) and a
`"case"` row in one transaction; a failure on the second insert leaves no
`work_item` row. Following the synced data, `work_item.created_by` holds the
creator's **email** (6,995 of 8,066 staging cases), so it is taken from the
`"user"` row of `req.CreatedBy` (a user id, also stored as `opened_by_user_id`);
an unknown creator is a validation error. Verified against the real schema with
`PREPARE` on staging and end to end on a local database built from all
migrations.

**Update: plain-Postgres creates now use ServiceNow's number format.** `case_repo.go`'s
five `create*PortalQuery` statements (case, announcement, service request, engagement,
security report analysis) call `next_work_item_number('<TYPE>')` (`CS0000123`, one shared
`cs_number_seq`) and `next_wso2_id(project)` (`<project key>-<n>`, `project.wso2_id_counter`)
from migration `0180`, instead of the `CS-PORTAL-` / `-PORTAL-` generators below. The same
switch applies to **incident** (`INC...`), **change request** (`CHG...`), **problem**
(`PRB...`, both `problem_repo.go` and the incident report flow) and **conversation**
(`CHAT...`); incident tasks were already on the `TASK` series (migration 0201, started at
`TASK1000000`). The portal generators remain only for records already created and for
`incident_task_cascade_integration_test.go`'s raw SQL.

**Deploy preconditions, not optional.** (1) ServiceNow must have **stopped allocating** these
numbers and ids and the final sync must be done: both sides draw from the same series, so a
number issued here can otherwise be issued by ServiceNow too, and the second insert then
fails on `work_item_number_key` / `work_item_wso2_id_key`. Re-running the seed after a late
sync moves *our* counters past ServiceNow's new maximum, but it cannot undo a number that was
already issued on both sides, so it is not a substitute for stopping ServiceNow first (the
seed script's own header says the same: run it after the final sync, with the sync stopped).
If the two systems have to run side by side, this change needs disjoint ranges instead (for
example seeding the counters well above ServiceNow's range, as incident tasks do). (2) Every
counter starts at 0/1, so each database must run `scripts/cutover/seed_native_numbering.sql`
(dry run by default; `-v apply=1` to apply) right before this build is deployed to it, or a
new case's `<key>-1` collides with an existing synced id and a `CS` number does once the
sequence reaches a synced one. The dual-write create path takes ServiceNow's own number and
is unaffected. Existing `CS-PORTAL-` records are not renamed. (3) While the seed runs, stop every native
allocator -- the entity-service API **and its background workers** (for example the incident report
drainer, which creates `TASK`-numbered tasks) -- wait for in-flight work to finish, and keep them stopped
until the seed has committed: `setval()` is not atomic with the maximum it was computed from, so an
allocation in between can be overwritten and a number issued twice.

**Update (migration `0290`): `next_wso2_id` heals a stale counter.** It now checks each candidate
`<key>-<n>` against `work_item.wso2_id` (the unique index) and advances `project.wso2_id_counter`
past any existing id, never lowering it, so the counter seed is no longer required for `wso2_id`
correctness and precondition (2) no longer applies to it (`CS` numbers and the other series still
need the seed). The check runs with `app.is_internal = 'true'` set by `set_config` inside the body
around the `work_item` reads only (saved and restored before return or raise), so a
customer-initiated create also sees ids it cannot read; the caller's own visibility is unchanged. Not
a function-level `SET app.is_internal`: that needs superuser or `GRANT SET ON PARAMETER`, which the
migration role lacks.

> **Historical.** The rest of this section, down to the `CaseRepository.CreateCase` paragraph, describes
> migration `0140`'s `CS-PORTAL-` / `<key>-PORTAL-<n>` generators as they were introduced. Everything it
> says about *which functions the create queries use* is superseded by the update above (migration
> `0180`'s generators); the portal generators now remain only for records already created and for the raw
> SQL in `incident_task_cascade_integration_test.go`.

**Resolved by migration `0140_portal_created_work_item_numbering.sql`**, which
this section used to say was still an open product decision. `number` for
every work_item type comes from `next_portal_work_item_number()`
(`'CS-PORTAL-' || a zero-padded sequence value`, `portal_work_item_number_seq`)
-- a visually distinct prefix rules out any collision with ServiceNow's own
still-running `CS` + 7-digit sync, the same reasoning migrations `0113`/`0115`
already used for GitHub-sourced records (`CHG-GH-...`/`SR-GH-...`).
**Exception: `INCIDENT_TASK`** (migration `0201`) takes ServiceNow's format
from 0180's TASK series, `next_work_item_number('INCIDENT_TASK')`, started at
`TASK1000000` -- far above ServiceNow's range (TASK0084630 on staging,
2026-10-07), as outages did with `OUT0010000`. The cutover seed script only
moves sequences forward, so it is unaffected. `wso2_id`
(required, by `work_item_wso2_id_required_by_type`, only for the five
case-like types -- CASE/SERVICE_REQUEST/ENGAGEMENT/SECURITY_REPORT_ANALYSIS/
ANNOUNCEMENT) comes from `next_portal_wso2_id(project_id)`
(`'<project.key>-PORTAL-' || a per-project counter column`,
`project.portal_wso2_id_counter`) -- the real prefix stays recognizable as
belonging to the project, with a distinct marker inside the id rather than a
wholesale distinct prefix, since the counter (unlike `number`) is per-project,
not global. Both functions `RAISE EXCEPTION` on a bad input (an unknown
`project_id` for the latter), mapped by `mapCreateCaseError`'s existing
`P0001` branch to a `ValidationError`.

`CaseRepository.CreateCase` (`case_repo.go`'s `createCaseTx`) now dispatches
on `req.Type` to one of five `*PortalQuery` consts (`createCasePortalQuery`/
`createAnnouncementPortalQuery`/`createServiceRequestPortalQuery`/
`createEngagementPortalQuery`/`createSecurityReportAnalysisPortalQuery`),
each a near-identical CTE to its already-existing `*FromServiceNowQuery`
sibling (used by the dual-write mirror path, `CreateCaseFromServiceNow`) --
the only real difference is identity: `gen_random_uuid()`/
`next_work_item_number('<TYPE>')`/`next_wso2_id($N)` generate it here (before the update above:
`next_portal_work_item_number()`/`next_portal_wso2_id($N)`),
rather than taking it from a prior ServiceNow response. Every initial state
literal (`'OPEN'`) was confirmed against the live enum catalog for each of
the five state enums, not assumed from case's own convention.
`caseService.CreateCase`'s own type switch no longer treats
announcement/service_request/engagement/security_report_analysis as
dual-write-only -- all five types work identically on the plain `postgres`
data source and `postgres-servicenow-dual-write` alike now.

What the data still says, for context on the format choice:
- Real synced `number` is `CS` + 7 digits in **one series shared by every
  work-item type** (cases, service requests, engagements, security reports,
  announcements), max `CS0442200` when checked. ServiceNow allocated them and
  the sync is still running, so a locally generated number in that same
  series could collide with a synced one -- the whole reason for a visually
  distinct prefix instead. The leftover `cases_number_seq`/`cases_wso2_id_seq`
  sequences (both 63) were never attached to any column and were dropped by
  migration `0140` itself (`DROP SEQUENCE IF EXISTS`), not reused.
- Real synced `wso2_id` is `<project key>-<per-project counter>` (prefix
  equals `project.key` for 1,101 of 1,233 linked cases; the rest are renamed
  or malformed keys) and the counters have gaps.
- The migrations define a `work_item_wso2_id_required_by_type` CHECK (a case-like
  type needs a `wso2_id`) that **staging does not have** -- staging's schema is
  built by the sync service's own migration list, which differs from this
  directory (see "Staging schema drift" below).

## Staging schema drift

Staging's schema is not built from this directory. The sync service records its
own list in `csm_sync_applied_migration` (`0001_control_plane.sql` ..
`0076_add_sf_id_columns.sql`), numbered differently from `migrations/`. Diffed
column by column (a local database built from every migration here vs staging,
68 shared tables) when checked:

- **Tables only in `migrations/`, absent from staging:** `alert_incident_mapping`
  (0103), `case_attachment` (0106/0107), `announcement_requests` (0120),
  `onboarding_step` (000075). Queries on them fail in staging with "relation does
  not exist"; none of it is a naming problem, the tables were simply never created.
- **Columns renamed in staging** (the code used the old names and failed with
  "column does not exist"): `deployment_node.subscription_key` -> `project_key`,
  `deployment_node.deployment_ref` -> `deployment_number`,
  `deployment_information.number_of_cores` -> `core_count`,
  `deployment_information.reported_created_on/reported_updated_on` ->
  `payload_created_on/payload_updated_on`, `daily_usage_summary.deployment_ref` ->
  `deployment_number`. The `deployment_*` rename is a change of meaning, not just
  of spelling: the value is a deployment **number** (`DEP000002442`), never a UUID.
- **Constraints:** the `work_item_wso2_id_required_by_type` CHECK exists in the
  migrations but not in staging.

Check the live schema, not just the migrations, before assuming a table, column or
constraint exists. `sf_id` on `user`/`account_contact`/`project_contact` and
`project.number`/`license_secrets`/`primary_secret_key`/`secondary_secret_key`
used to be on the "only in staging" list above; migrations 000075-000077 added
them here too (schema only -- see the next section for why no Go code changed).

## project.number, the three sf_id columns, and project's secret fields have no Go code yet, deliberately

Migrations 000075-000077 add `project.primary_secret_key`/`secondary_secret_key`/
`license_secrets`, `sf_id` on `account_contact`/`project_contact`/`"user"`, and
`project.number` -- schema only, no repository/service/handler/route wiring, and
that gap was checked deliberately rather than left as an oversight:

- **`project.number` mirrors `account.number`'s own precedent, including the
  "never read back" part.** `account.number` is written by `UpsertFromSalesforce`
  (`account_repo.go`) but not selected by any query, not on `AccountRow`, and not
  on `AccountView`/`AccountDetail` -- it exists purely so the Salesforce upsert has
  somewhere to put the value. `project.number`'s own migration comment says it
  follows that exact precedent, so it stays unexposed the same way until something
  needs it.
- **No code in this repo writes `project`, `account_contact`, `project_contact` or
  `"user"` rows at all** (confirmed: no `INSERT`/`UPDATE` against any of the four
  outside `UpsertFromSalesforce`, which only touches `account`). The real-time
  Salesforce sync only handles `Customer`/`account` events
  (`salesforce_event_service.go`, `internal/salesentity`) -- there is no
  project/contact/user event handler to extend, so the three new `sf_id` columns
  have no producer yet. The migration's own comment says as much for `"user"`: "has
  no mapping populating it yet."
- **`AccountContact`/`ProjectContact` expose no row-level identifier at all today**
  (`ProjectContact.ID` is the linked *user's* id, not `project_contact.id`) --
  contacts are always nested search results, never fetched by their own id, so
  there is no existing shape to add `sfId` to without inventing one.
- **The three secret columns hold credential material.** Nothing in this API
  exposes a secret today, and adding one without being asked would be a real
  security decision, not a schema follow-up -- left alone entirely.
- **The `work_item_activity.updated_on`/`updated_by` columns these migrations also
  drop are not selected anywhere** (`case_repo.go`/`incident_repo.go` only read
  `id`/`created_on`/`user_email`/`field_name`/`old_value`/`new_value`), so removing
  them needed no code change either.

## GetCaseByID's CloseNotes was silently swapped with ResolutionNotes

Found via a HAR comparison against the ServiceNow data source for the same
case: `closeNotes` was always `null` in every Postgres `GetCaseByID`
response, while `resolutionNotes` held what was actually close-notes data.
`caseLikeCloseNotesColumn` (`COALESCE(c.close_notes, eng.close_notes,
sr.close_notes, sra.close_notes, ann.close_notes)`) was scanned into a
local variable named `resolutionNotes` and assigned to
`cv.ResolutionNotes` -- but this schema has no separate `resolution_notes`
column anywhere (only `close_notes`, on all five case-like tables), and the
ServiceNow-backed path (`sn_case_service.go`) treats `CloseNotes`/
`ResolutionNotes` as genuinely distinct fields from two different upstream
values. Fixed by scanning into `closeNotes` and assigning it to
`cv.CloseNotes`; `cv.ResolutionNotes` now correctly stays `nil` on this data
source (no confirmed column for it), rather than being double-filled from
`close_notes`.

## CaseView.ProjectDetails / SearchCaseView.Project are now optional

Both were required (non-pointer) `EntityRef` fields, but `work_item.project_id`
has no `NOT NULL` constraint and a meaningful fraction of real cases have no
project linked. `project` was still an `INNER JOIN` in both `GetCaseByID` and
`SearchCases`, which silently dropped/404'd those cases entirely -- the same
class of bug the deployment/deployed-product/product joins had (see the
enum-casing/false-404s section above), just for a required rather than
optional field, so fixing it required a response contract change: both
fields are now `*EntityRef`, `null` when absent, and `project` is a
`LEFT JOIN` in both queries. The ServiceNow-backed paths
(`sn_case_service.go`) always populate a value, so they only needed the
pointer wrap, not a nil-check.

## Case-like work_item types, GetMe roles/groups, and groups

**GetCaseByID/SearchCases now serve all five case-like work_item types**
(`validCaseType` in `case_service.go`: case/engagement/service_request/
security_report_analysis/announcement), not just `CASE`. Previously
`GetCaseByID` hard-filtered `wi.type = 'CASE'`, so the other four 404'd on
detail lookup even though `SearchCases` already returned them; `SearchCases`
itself defaulted to *no* type restriction when the caller passed no `types`
filter, which meant every work_item type (including change requests,
incidents...) leaked into unfiltered case search results. Both are fixed via
`caseLikeWorkItemTypes`/`caseLikeJoins`/`caseLike*Column` (`case_repo.go`):
`state`/`cause`/`close_notes`/`resolved_on`/`closed_on` are `COALESCE`d
across whichever of the five extension tables actually matches (exactly one
ever does, since each is a shared-PK extension keyed to a specific
`wi.type`) — `announcement_state_enum`'s `CLOSE` (not `CLOSED`) is
normalized to match the other four's vocabulary. `severity`/`issue_type`/
`current_escalation_level`/`is_escalated` remain `"case"`-only, since no
other extension table has those columns. `work_state`/`resolution_code` are
not: see "Work state and resolution code on non-case types" below.
`GetCaseByID` also now populates `Cause`/`ResolutionCode`/`ResolutionNotes`/
`ResolvedOn`/`EscalationLevel`/`IsEscalated` for the first time — real
columns that were simply never selected before, not previously believed
unavailable. `EscalationLevel` strips `case_escalation_level_enum`'s `EL`
prefix (`'EL2'` -> `"2"`) per `CaseView.EscalationLevel`'s own doc comment.

**`GetMe.Roles`/`GetMe.Groups`** were hardcoded to empty slices even though
the tables to back them already existed and were queried elsewhere:
`UserRepository.GetUserRoles`/`GetUserGroups` (`user_repo.go`) join
`user_role`/`role` and `team_member`/`team` respectively for the caller's
own id.

**`POST /groups/search`** is Postgres-backed (`group_repo.go`), against the
`"group"` table (migration 0074, mirrored from ServiceNow's `sys_user_group`),
so its ids are the same ones `GET /groups/{id}` and
`approval_stage.assignment_group_id` use. `Active` is `"group".is_active`
(NULL = active); `Parent` is resolved from `parent_id`. Members on
`GET /groups/{id}` come from `group_member` (migration 0140, mirrored from
`sys_user_grmember`) plus the `team_member` shapes described there. It used to
read the curated `team` registry, whose ids `GET /groups/{id}` could not resolve.

**`POST /teams/search`** (`team_repo.go` `SearchTeams`, Postgres only, registered
beside `GET /teams/{id}/members`) lists the `team` table — `{id, name, type}`,
ordered by name, with an optional case-insensitive substring `searchQuery` on the
name. The CSM portal backend calls it for its own `POST /teams/search` and enriches
rows from its configured registry. **Deliberately never includes
`chat_webhook_url`** (see the next paragraph) — a webhook URL is a bearer
credential, and this route has no caller restriction beyond `auth.Middleware`
letting any validated token through.

**`GET /teams/chat-webhooks`** (`team_repo.go` `ListChatWebhooks`, migration `0240`)
is the replacement for configuring a team's own Chat space by hand in
`integrations/csm-notification-service`'s `GOOGLE_CHAT_SPACES` env var:
`team.chat_webhook_url` (nullable TEXT, never written by the ServiceNow sync —
same "platform-owned config, not synced vocabulary" posture as `team.key`/
`group_email`) holds the team's own incoming-webhook URL, set directly by
platform operators. The endpoint returns `{teams: [{name, chatWebhookUrl, key}]}` for
every team that has one set (`key` is `team.key`, omitted when empty: an
incident's SLA alert finds its SRE team's space by key, a case's by name) — a team with none is left out, same as today's
"not in `GOOGLE_CHAT_SPACES`" case. **Internal-caller-only**
(`TeamService.ListChatWebhooks` → `RequireInternalCaller`, the same gate
`GET /sla-status` uses) — a webhook URL lets anyone holding it post
into that team's Chat space, so this is reference data for a backend service
(fetched periodically, not once at startup, since operators can add a team's
webhook while this service keeps running — see that repo's own `CLAUDE.md`),
never something a portal caller should reach. Standing audiences that aren't
teams at all ("Incident Monitor", "Onboarding", "Americas", "Evaluation") stay
config-driven on that service's own side — this table only ever holds a real
team's own space.

**`GET /teams/group-emails`** (`team_repo.go` `ListGroupEmails`, `team.group_email`,
migration `0117`) mirrors `GET /teams/chat-webhooks` exactly, for a team's own
notification mailbox instead of its Chat webhook: `{teams: [{key, groupEmail}]}`
for every team that has one set, a team with none left out. **Keyed by
`team.key` (migration `0152`), not `name`** — unlike the Chat-webhook route,
this one exists so a caller can look up one *specific* team's email by its
stable handle (e.g. `csm-notification-service`'s SLA breach engine looking up
`"americas_cre_team"` to also email that team during its overnight coverage
window — see that repo's own `CLAUDE.md`, "SLA breach-alerting engine"), and a
team's `name` is a display string with no such stability guarantee the way
`key` is designed to have. **Internal-caller-only**
(`TeamService.ListGroupEmails` → `RequireInternalCaller`), same reasoning as
`GET /teams/chat-webhooks` even though a plain email address is less
sensitive than a webhook URL — this is still routing data for an internal
notification feature, not general-purpose team data (`POST /teams/search`
deliberately never includes `group_email` either, same as it excludes
`chat_webhook_url`).

**`GET`/`PATCH /teams/{id}`** (`team_repo.go`'s `GetTeamDetail`/
`SetChatWebhookURL`, the latter against the same `team.chat_webhook_url`
column) is the single-team counterpart to the bulk `GET /teams/chat-webhooks`
above — added so `apps/csm-portal/backend` can let a team manage its own Chat
space without handing out every other team's webhook URL in the same
response. **A single generic team resource (id/name/type/chatWebhookUrl),
mirroring `GET`/`PATCH /users/{id}`, rather than a dedicated
`/teams/{id}/chat-webhook` route** — `chatWebhookUrl` is the only settable
field today, but a second one later is a new field on `UpdateTeamRequest`,
not a new route; `POST /teams/search` still never includes it (a webhook URL
is a bearer credential). **Internal-caller-only**, identical gate.
`UpdateTeam` (`team_service.go`) requires at least one field (today, only
`chatWebhookUrl`, so omitting it is a 400) and validates: a non-empty
`chatWebhookUrl` must parse as a well-formed URL whose scheme is `https`,
whose hostname (case-folded, trailing dot stripped) is exactly
`chat.googleapis.com`, and which carries no embedded userinfo
(`https://chat.googleapis.com@evil.example/...`) — a plain `strings.HasPrefix(
..., "https://")` check used to be the whole validation, which would have let
this endpoint's caller point `csm-notification-service` at an arbitrary
internal host (SSRF: that service fetches and unattendedly POSTs to whatever
URL is stored here) or a cloud metadata endpoint; empty clears the stored
value. **Fine-grained authorization — an Asgardeo admin, or that specific
team's own lead, may call the PATCH — is enforced entirely by the caller**
(`apps/csm-portal/backend`), never here: this route's only gate is "internal
service", same as every other route in this section.

**`POST /teams/{id}/lead`** (`team_repo.go`'s `AssignTeamLead`, a single
transaction: check team exists, check user exists, demote any other current
`'lead'` to `'engineer'`, then upsert the chosen user's `team_member` row to
`'lead'`) reassigns a team's one lead. **This writes the real,
paging-connected `team_member.role` column** — not a cosmetic label;
`csm-notification-service`'s incident call-escalation ladder reads this exact
column to decide who gets paged at its LEVEL_2 rung for this team, so
reassigning it changes who gets called during an incident, immediately.
Internal-caller-only here too; **fine-grained authorization (Asgardeo admin
only) is the caller's job**, same posture as the chat-webhook PATCH above. The
chosen user does not need to already be a member of the team — a user with no
existing `team_member` row is inserted with role `'lead'` directly.

**`PATCH /users/{id}`** (`user_service.go`'s `UpdateUser`, `user_repo.go`'s
`UpdateUserProfile`, reusing the same write path `PATCH /users/me` already
uses) is the admin-settable counterpart to `PATCH /users/me`: that route
always resolves the caller's own id from `x-user-id-token`, so there was
previously no way to update *someone else's* profile. Needed once a team's
lead can be reassigned through `POST /teams/{id}/lead` above: the incident
call-escalation ladder dials `"user".phone` (migration 0141) for whoever
holds `'lead'`, so a newly assigned lead with no phone on file is a silent
paging gap until this is set here. Both `timeZone` and `phone` are optional
pointers (unlike `PATCH /users/me`'s own `timeZone`, which can never be
cleared), but at least one must be present; `phone` has the identical
trim/length/clear rules as `PATCH /users/me`'s own field. Internal-caller-only;
a malformed id, neither field present, or an over-`maxPhoneLen`-character
phone is a `ValidationError`. No fine-grained authorization of its own beyond
"internal service" — `apps/csm-portal/backend` restricts this to its
`cs_engineer`/admin roles (the same two roles its own `PermWrite` holds), a
looser bar than `POST /teams/{id}/lead`'s own admin-only gate, since recording
a phone number is a lower-stakes action than reassigning who gets paged.

`POST /users/search` keeps the two id spaces apart: `filters.groupIds` are `"group"`
ids matched against `group_member`, `filters.teamIds` are `team` ids matched against
`team_member.team_id`, and `filters.groupNames` matches `team.name` through
`team_member` (the portal resolves registry team keys to those names).

**Not wired up**: `project_type` has no corresponding field anywhere on
`domain.Project`/`ProjectDetail` today, so there is nothing to populate
without first adding a new response field — left alone pending that
decision, not overlooked.

## Incident assignment group on create

`POST /incidents` decides the incident's group once, before anything is written, in
`resolveAssignmentGroup` (`internal/service/incident_assignment_group.go`), the same for
every caller and every `DATA_SOURCE`:

1. `assignmentGroupId` sent: used when it is in the **support-group set**, else 400
   `assignmentGroupId must be an active group incidents can be assigned to` with `errorCode`
   `incident_assignment_group_not_allowed`, which the CSM portal BFF passes through
   (non-UUID: 400 without a code; blank: not sent).
2. Not sent: the service's support group (`service.support_group_id`).
3. The service has none (or does not exist): the support group of `INCIDENT_DEFAULT_SERVICE_ID`, slog WARN.
4. No default group (unset, missing, groupless): unassigned, slog ERROR. Not a request failure.
5. A lookup failure returns its error; nothing is created.

The **support-group set** is `supportGroupSetSQL` (`support_group_repo.go`): active `"group"` rows
(`is_active` NULL counts as active) that are the support group of at least one service. The
**incident-assignable set** is that plus active `"group"` rows whose id is in
`INCIDENT_EXTRA_ASSIGNMENT_GROUP_IDS` (`incidentAssignableGroupSQL`, same file; groups that own no
service, matched by id never by name). The create check (`IncidentRepository.IsSupportGroup`) and
`POST /groups/search` with `filters.supportGroupsOnly` (`GroupRepository.SearchSupportGroups`, which
reads `"group"`, not the `team` registry) share the incident-assignable set, so the picker never
offers a group the create refuses. `filters.incidentExtraGroupsOnly` (`SearchIncidentExtraGroups`,
`incidentExtraGroupSQL`) narrows the search to the active allowlisted groups alone (empty allowlist:
empty result; wins over `supportGroupsOnly`; the set may include a group that is also a service's
support group, so it can overlap `supportGroupsOnly`; the ServiceNow service returns an empty result). The case-alert route options (`case_alert_settings_repo.go`) keep
reading plain `supportGroupSetSQL` and never gain the extra groups. The allowlist reaches the
repositories through `NewIncidentRepository` / `NewGroupRepository` (variadic ids). A work note records the choice ("Assignment group set from service X's
support group" / "Assignment group chosen by <actor>" / "Service X has no support group; assigned
to the default team (G)"), after the caller's own `workNotes`. Dual-write decides on Postgres before
the ServiceNow create (the mirror never looks one up), so both stores get the same group and a
refused group never reaches ServiceNow; Postgres keeps no create work notes in that mode (an older
gap), so the note lands in ServiceNow only. `DATA_SOURCE=servicenow` uses the same function over
ServiceNow's services (`scanSNServices`: only a complete scan may conclude "not there"); the service
list carries no group's active flag, so that set cannot leave out an inactive group. On that data
source the create check also accepts the allowlisted ids (no lookup, no active check possible), but
the `supportGroupsOnly` picker does NOT yet list them: the group search cannot fetch a group's name
by id, so listing them needs a design choice (open).
`GET /incidents/create-defaults` (internal only) reports the default service and its group.

## Case Alerts group routes reference the assignment group (migration 0243)

`paging_group_route` (0233) matched an incident's assignment group by its typed name only.
0243 adds a nullable `group_id` (FK `"group"`, `ON DELETE SET NULL`), a unique partial index
`(ladder, group_id)` and a backfill where exactly one `"group"` row has the route's name;
`IF NOT EXISTS` throughout, re-runnable. `SaveRoute` with a `groupId` (Alert Settings picks it from
`routeOptions.assignmentGroups`, the active support groups, `supportGroupSetSQL`) stores the
group's own name and id, 400 when the id is not one of them. `ListRoutes`/`Runtime` read the
group's current name through `group_id`, so a rename in ServiceNow keeps its route.
`CaseAlertSettings.unmappedGroups` (SRE viewers only) lists the support groups no enabled SRE route
covers, no team is named after and the running config does not route (an alias or a default group in
the notifier's last report, `running.groups.SRE`; without a report only routes and team names count):
csm-notification-service posts their incident cards to the shared SRE room. Deploy entity-service before the BFF and webapp that send `groupId` (strict decoding).

**An SRE assignment group's own chat room (migration 0244).** `paging_chat_room.group_id` (FK
`"group"`, `ON DELETE CASCADE`; a check keeps such a room SRE-only with no team, teamless flag or
channel) gives one support group a webhook of its own; the room scope index became
`paging_chat_room_scope_group_uq` on `(ladder, team_key, group_id)` (the old
`paging_chat_room_scope_uq` is dropped, so deploy this build with the migration: the old build's
`ON CONFLICT` names the old index). `SaveRoom` with `groupId` checks it against the support-group
set (`AssignmentGroupByID`) and defaults the label to the group's name; `ListRooms` returns the
group's current name; `Runtime` sends a group room only with its URL, as `groupId`/`groupName`. A
group with an enabled room that has a URL is not listed in `unmappedGroups`. `routeOptions.
assignmentGroups[].services` lists each group's services by name (one aggregate over `service`).
Only the chat space follows the group: who is called still follows its route.

**Who may see and change each family's Case Alerts settings** (`whoIsAsking`): a CSM or
portal admin and the CS head (`cs_head` on any team): all three families; the CRE rota admin and
the CRE head (`cre_head`): CRE; the SRE rota admin: SRE; the SME rota admin: SME. Seeing and changing
go together, and another family's rooms, routes, values and running report are never sent. The saved
values include each ladder's own switches (`enabled`, `channel` for CRE, SRE and SME;
`safety.maxCallsPerLadder` 1-50, `safety.callWithoutVerifiedLeads`, `safety.callHeadsWithoutLowerTiers`
for CRE and SRE), so they follow the same per-family rule.

## IT services (CMDB services)

`service` (migration 0044) is the CMDB service catalogue: `incident`,
`incident_task`, `change_request`, `outage` and `cloud_monitor` reference it
via `service_id`, `service_offering` via `parent_id`, and its five group
columns (migration 0075) reference `"group"`. `ITServiceRepository.SearchITServices`
(`it_service_repo.go`) wires `POST /services/search` up to it on Postgres;
previously this route only existed on the ServiceNow data source.
`domain.ITService.Class` is mapped from `service.category` (a free-text
`VARCHAR`) — the same choice already made for `product.category` ->
`domain.Product.Class` in `product_repo.go`, since there's no column
literally named "class". `BusinessCriticality` maps 1:1 (case-folded) via
`itServiceBusinessCriticalityFromEnum`. `ServiceClassification`
(business_service/technology_management_service/application_service on the
ServiceNow data source) has no corresponding column on `service` at all —
`category`/`subcategory` are free text, not drawn from that three-value set
— so it is always left `nil` on Postgres rather than guessed at.

**`SupportGroup` comes from `service.support_group_id`** (LEFT JOIN `"group"`).
It was never selected before, so the CSM portal's Create Incident page — which
defaults the incident's assignment group to the service's support group —
always showed it blank. Use `support_group_id`, not `service.assignment_group_id`:
support group is the ServiceNow/CSDM "team that handles this service's
incidents" field (in synced data, 98% of incidents with both a service and an
assignment group carry that service's support group), while a CI's own
`assignment_group` is a different, generic field that no synced service sets.
The incident's own group belongs on `work_item.assignment_group_id`.

### Searching services: ranked, not newest-first (the "Choreo" incident)

`POST /services/search` used to return the newest `limit` matches of a name substring
(`ORDER BY created_on DESC` on Postgres; ServiceNow's own creation order, 50 per page,
on `DATA_SOURCE=servicenow`). The CSM portal's Create Incident "Service" picker shows
20, so a service whose name is also the prefix of many newer records could not be
picked. Found on production (digiops-cs#3338): searching "Choreo" matches 55 records,
45 of them `service_offering` rows ("Choreo EU - DP ... Service Offering"), and the
plain **Choreo** service (`cmdb_ci_service`, support group Artemis SRE Group) is the
55th. An incident raised against an offering has no support group, so it was never
assigned to the SRE group and the Choreo alerts never fired.

With a non-empty query the results are now ranked: exact name, then name prefix, then a
word of the name starts with it, then anywhere (`itServiceMatchTier`); within a tier
services come before service offerings (ServiceNow data source only: on Postgres
offerings live in the separate `service_offering` table), and equal ranks keep the
source's order. Matching is case-insensitive on both data sources; the ServiceNow path also
ignores runs of whitespace (one real offering is spelled "Choreo  EU" with two spaces), the
Postgres path does not. The query is trimmed before it goes anywhere, so a whitespace-only query
is an empty one and lists everything.

- **Postgres** (`it_service_repo.go`): a `CASE` expression ahead of `created_on DESC`.
  Its four bound parameters (the query, then the prefix, word-prefix and hyphen-prefix patterns) go after the filter's and only into the data query; the
  count query binds none of them (Postgres rejects an unreferenced parameter).
- **ServiceNow** (`sn_it_service_service.go`): the upstream only does `name CONTAINS`,
  so ranking needs the matches. `fetchITServiceRankWindow` fetches page 0 (50, the
  upstream's ceiling), reads `totalRecords` and fetches the rest concurrently, up to
  `snITServiceRankPages` (5) pages = 250 matches, ranks that window and cuts the
  requested page from it. `Total` stays the upstream's count. A query with more than 250
  matches is ranked among the first 250; narrow it by typing more.
- **Passed through unranked:** an empty query (nothing to rank by) and a page whose
  `offset` is at or past the window. The window is exactly the upstream's first 250
  matches, so a caller that walks the result page by page (`sre-alert-core-service`'s
  `SearchService` resolves a label that way) continues where the window ends with nothing
  skipped or repeated (`..._WalkingPastTheRankedWindowStillReachesEveryMatch`). The one page that
  crosses the window's end is completed from the upstream rows right after it (one more call), so
  every page is full and a caller that steps by its page size, whatever it is, reaches every match
  once (`..._FixedStrideWalkReachesEveryMatchForAnyPageSize`; a short straddling page lost rows for
  page sizes that do not divide 250).
- **Cost:** a searched page is up to 5 upstream calls (2 for a query with 51-100 matches,
  1 for fewer), the later ones in parallel, instead of 1; 6 for the page that crosses the
  window's end. A caller that walks a many-match query page by page pays that per page, so a
  walk for a label with no exact match costs several times what it did (about 26 calls for
  300 matches, against 6); a label that exists is found on its first page. An upstream failure
  on any page fails the search rather than returning a partly ranked list. The pages are
  fetched at slightly different moments, so a record created in between could repeat the row at
  a seam; the window is deduplicated by id, and a page that leaves short (the window then
  holds 249 of its 250 rows) is filled from the rows right after the window like the page
  that crosses its end, never asking the upstream for more than its page ceiling of 50.

Tests: `sn_it_service_service_test.go` (a fake upstream shaped like production, with
the 55 "Choreo" matches), `it_service_repo_integration_test.go` (real Postgres in a
private schema; `IT_SERVICE_TEST_DSN`, skipped without it).

## time_card.state/issue_complexity became real enums; case_id now targets work_item

A later migration revision changed `time_card`: `state`/`issue_complexity`
went from plain `VARCHAR` to real enums (`time_card_state_enum`:
`PENDING`/`SUBMITTED`/`APPROVED`/`REJECTED`/`RECALLED`/`PROCESSED`/`UNKNOWN`;
`time_card_issue_complexity_enum`: `NOT_APPLICABLE`/`LOW`/`MEDIUM`/`HIGH`),
and `case_id`'s FK retargeted from `"case"(id)` to `work_item(id)` -- a time
card can now be logged against any case-like work_item type, not just
`CASE`. Both changes broke `time_card_repo.go` in the same ways this
codebase has hit repeatedly:

- Every write (`CreateTimeCard`'s `'submitted'` literal, `UpdateTimeCardFields`/
  `TransitionTimeCardState`/`DeleteTimeCard`'s `state = 'submitted'` checks,
  `issue_complexity` writes) used lowercase values against columns that are
  now `UPPER_SNAKE_CASE` enums -- fixed with `strings.ToUpper(...)` at every
  write site, plus `::text::time_card_issue_complexity_enum`/
  `::text::time_card_state_enum` casts on `$`-bound parameters (not literal
  SQL text, which resolves its own type from context and only needed the
  casing fix) to avoid the same pgx v5 codec issue this file's date fields
  already work around -- see `TransitionTimeCardState`'s own comment, which
  mirrors `case_repo.go`'s `updateCaseQuery` pattern exactly (one `::enum`-cast
  usage of a placeholder, one bare-text-comparison usage of the same
  placeholder, in the same statement).
- Every read (`scanTimeCardView`) needed a `::TEXT` cast plus
  `strings.ToLower(...)` back to the domain's lowercase convention, and a
  nullable-safe scan (`state`/`issue_complexity` have no `NOT NULL`
  constraint) -- both were previously scanned straight into `*string`
  response fields with no case-folding.
- `timeCardFromJoins`/`SearchCaseTimeCards`'s `JOIN "case" c ON c.id = tc.case_id`
  would now silently exclude any time card logged against a non-`CASE`
  work_item type (same "false exclusion via the wrong join" bug class as
  `GetCaseByID`'s project/deployment joins). Fixed by joining `work_item`
  directly on `tc.case_id` -- `"case"` was only ever needed for `wi.number`/
  `wi.subject`, both already on `work_item` itself, so this also simplifies
  the query.

## case_escalation/case_escalation_notification_list back EscalationService's SearchEscalations

The same migration batch added `case_escalation`/
`case_escalation_notification_list`, finally giving `EscalationService`
(and the case-scoped `CaseEscalationService` wrapper over it) something to
read on Postgres -- previously entirely ServiceNow-only.
`escalation_repo.go`/`escalation_service.go` implement `SearchEscalations`
only; `CreateEscalation` stays a `ServiceUnavailableError` on Postgres,
since neither an escalation-level-transition rule (does `ESCALATE` always
mean "current level + 1", capped at `EL5`? is there a per-case-type
override?) nor a notification-recipient rule (watchers? the assigned
engineer? an account's own escalation contacts?) exists anywhere in this
schema to derive from -- guessing either would be inventing business logic,
not reading it off a table. `domain.ChoiceListItem.Label` for an escalation
level is set to the same plain `"0".."5"` id as `ID` (`case_escalation_level_enum`'s
`EL` prefix stripped) rather than a fabricated display string this data
source has no real source for -- unlike the ServiceNow data source, which
gets both `id` and `label` directly from ServiceNow's own choice-list
payload.

`routes.go`'s `caseEscalationHandler`/`escalationHandler` are now
constructed unconditionally (Postgres or ServiceNow), since
`CaseEscalationService` is already a thin, fully generic wrapper over
whichever `EscalationService` it's given -- no changes needed there at all.

**Not yet verifiable against real data**: `case_escalation`/
`case_escalation_notification_list`'s migration hasn't actually been
applied to the staging database this was checked against (same gap as
`case_attachment`/`alert_incident_mapping`/`work_item_tag` -- see the
"Fixing wso2_id" section's own note on checking directly against the
database rather than trusting a migration file's presence in this repo).
The code matches the migration's schema definition exactly; it just
couldn't be exercised against live rows yet.

## CaseView/SearchCaseView/Case.InternalID stays a required string (fixed the panic without changing the wire type)

Found via a direct query against `work_item` grouped by `type`: `wso2_id`
(`InternalID`) is `NULL` for a handful of real `CASE`/`ENGAGEMENT`/
`SERVICE_REQUEST` rows, even though the `work_item_wso2_id_required_by_type`
`CHECK` constraint (migration 0021) requires it `NOT NULL` for those
types -- **the constraint is evidently not actually enforced against this
data** (added after these rows already existed, and never backfilled/
revalidated). Don't trust a `CHECK` constraint's claim over what a direct
query of the actual data shows.

**First attempt made `InternalID` `*string`** (rendering `null` for those
rows) but still scanned into a non-pointer `string` local, so it kept
crashing in production with `cannot scan NULL into *string` -- fixing the
wrong half of the problem. **Second attempt** made the scan itself
`*string`-safe but kept the `*string` response type -- CodeRabbit caught
that this breaks compatibility: `openapi.yaml` declares `internalId` as a
required, non-nullable `string` in every `Case`/`CaseView`/`SearchCaseView`/
`GlobalSearchCase` schema, and the customer-portal Ballerina client and
backend-v2 both declare it as plain `string` too -- a Ballerina client
deserializing `{"internalId": null}` into a non-nilable `string` field
throws at runtime (unlike Go, which silently zero-values it). Changing the
wire type to fix an internal scan panic isn't worth risking every other
consumer of this response.

**Final fix**: `InternalID` stays `string` on `Case`/`CaseView`/
`SearchCaseView` (unchanged wire contract, `""` when absent, matching the
declared OpenAPI schema and every other consumer's expectations). The panic
is fixed entirely on the scan side: `GetCaseByID`/`SearchCases`/
`scanUpdatedCase` (`case_repo.go`) scan `wso2_id` into a `*string` local,
then `stringOrEmpty(...)` converts it to `""` for the response -- crash-safe
internally, contract-identical externally. No changes needed on the
ServiceNow-backed path (`sn_case_service.go`), since its raw case struct
already carries `InternalID` as a plain string with no equivalent nil risk.

**`CaseView`/`Case`.`Severity`/`IssueType`/`State` are now optional too --
a much bigger version of the same problem.** A direct query against
`"case"` (7,681 real `CASE` rows) found `severity IS NULL` for **86%**
and `issue_type IS NULL` for **99%** of them -- not an edge case, the
common case (`state IS NULL` for only 5 rows, but still non-zero).
`Severity`/`IssueType`/`State` were required (non-pointer) fields on both
`domain.Case` and `CaseView`, so the overwhelming majority of real case
responses were rendering `"severity": ""`/`"issueType": ""` -- values that
aren't even valid `domain.CaseSeverity`/`CaseIssueType` labels, let alone
real ones. `SearchCaseView.Severity`/`IssueType` were already `*string`
(so already correct); only its `State` needed the same fix. Fixed by
making all five (`Case.Severity/IssueType/State`, `CaseView.Severity/
IssueType/State`, `SearchCaseView.State`) pointers, and
`CaseRepository.UpdateCase`'s `previousSeverity` return value too (used for
its own internal LOW-severity-boundary check — see "Event Hub publishing"
above, `recomputeTimeCardsBillable` — which treats a nil severity as "not
LOW" on either side of the comparison rather than crashing or silently
comparing against `""`).

The ServiceNow-backed path (`sn_case_service.go`) always supplies a real
value for these three, so its many read sites (map lookups keyed by
severity/state, string conversions, equality checks against
`domain.CaseSeverityLow` and friends) needed dereferencing rather than a
contract change of their own -- `derefSeverity`/`derefState`/
`ptrOfCaseSeverity`/`ptrOfCaseIssueType` (`user_service.go`) bridge that
without introducing a second parallel set of nil-handling logic on the SN
side. `domain.UpdatedCase.State`/`Severity` (the `PATCH /cases/{id}`
response) became pointers too, matching the sibling `WorkState` field's
existing pointer convention there.

## Incident, Problem, IncidentTask, and Conversation (migrations 000057-000060, 000066)

A large schema addition (10 migrations: `conversation`, `incident`, `problem`,
`change_task`, `communication_plan`, `communication_task_definition`,
`incident_alert`, `incident_alert_task`, `incident_task`, plus incident/
problem subcategory lookup tables) landed on `dev-app-csm-portal` in one
batch. None of these 11 tables exist on the staging database this was
developed against yet (checked directly) -- same recurring gap as several
other recently-merged migrations. `change_task`/`communication_plan`/
`communication_task_definition`/`incident_alert`/`incident_alert_task` have
**no existing endpoint on any data source** to wire up at all (no
`sn_*_service.go` for any of them) and are left entirely unimplemented --
nothing to back. `Incident`/`Problem`/`IncidentTask`/`Conversation` do have
existing ServiceNow-only endpoints; new `incident_repo.go`/`problem_repo.go`/
`incident_task_repo.go`/`conversation_repo.go` (+ matching `*_service.go`)
wire up the read side of all four, following the standard "SN branch vs.
Postgres branch, same service interface" pattern.

**`IncidentView`/`SearchIncidentView`/`ProblemDetail`/`SearchProblemView`/
`IncidentTaskDetail` render State/Priority/Category/Subcategory/ContactType/
ResolutionCode as plain, unvalidated strings** (per those fields' own doc
comments) -- so reads need no enum reconciliation against
`domain.IncidentState`/`IncidentPriority`/etc at all; the real Postgres enum
text is simply passed through as-is. Only the **search filter path** uses
the strict domain enums (`SearchIncidentsFilters.Priorities`, the generic
`Filters` array's `"state"` on both Incident and Problem), and reading the
migration SQL side by side with `domain.go`'s Go constants (a static,
line-by-line comparison, not something that needed live data) turned up
three real, easy-to-miss mismatches:

- `incident_state_enum`'s cancelled label is `'CANCELED'` (one L), not
  `domain.IncidentStateCancelled`'s `"CANCELLED"` (two Ls).
- `incident_priority_enum` has no `'PLANNING'` label at all (only
  `CRITICAL`/`HIGH`/`MODERATE`/`LOW`) -- `domain.IncidentPriorityPlanning`
  is rejected with a `ValidationError` on this data source rather than
  silently dropped or bound into an invalid enum cast.
- `conversation_state_enum`'s closed label is `'CLOSE'` (no D), not
  `domain.ConversationStateClosed`'s `"CLOSED"`.

`incidentStateToEnum`/`incidentPriorityToEnum` (`incident_service.go`) and
`conversationStateToEnum`/`conversationStateFromEnum` (`conversation_repo.go`)
hold these mappings, used consistently on every read/write/filter path so
none of them can drift from the others -- each has a unit test locking in
the exact mismatch. `domain.ProblemState`'s values match `problem_state_enum`
by identity (a rarer case in this codebase where no mapping was needed at
all).

**`ParseIncidentFieldFilters`/`ParseProblemFieldFilters`/
`ParseIncidentTaskFieldFilters` (the existing `incident_filters.go`/
`problem_filters.go`/`incident_task_filters.go`) are NOT reused for the
Postgres data source's "state" filter.** All three translate a caller's
`domain.IncidentState`/`ProblemState` value into ServiceNow's own raw
numeric state keys (`parsedIncidentFilters.StateKeys` and siblings) --
correct for that data source, meaningless for Postgres's own clean enum
columns. Each new `*_service.go` has its own
`parse*FieldFiltersPostgres` that reuses those files' field/op allow-lists,
`requireFilterValues`/`badFilterCombo` helpers, and (for Incident)
`parseIncidentFilterDate`/`parseIncidentFilterBool` (both fully
data-source-agnostic), but maps `"state"` through the Postgres-specific enum
functions above instead. `incident_task`'s SN state choice list has no
confirmed-complete, unambiguous enum at all (see
`parsedIncidentTaskFilters.StateKeys`'s own doc comment) -- Postgres's own
`incident_task_state_enum` has no such ambiguity, so that data source
accepts the enum's own label strings (case-insensitive) directly in the
`"state"` filter, a deliberate, documented divergence from SN's
raw-integer convention for the same field.

**Filters with no backing column are accepted, validated, and silently not
applied** (never rejected outright) -- matching `changeRequestWhereClause`'s
own established precedent for the identical class of gap (e.g.
`change_request`'s own `assignmentGroupId`): `assignmentGroupId` on all
three of Incident/Problem/IncidentTask, `configurationItemId`, and
`productName` on Incident. **`incidentStateKeys` is not one of them**: it is
ServiceNow's legacy `incident_state` field, which this schema has no column
for, but ignoring it is not harmless -- a request for the New and In Progress
incidents of a service then answers with every incident the service ever had
(a dashboard tile read 21,628 instead of 22 that way). The keys are mapped onto
`state` (`incidentStatesFromSNKeys`: 1 New, 2 In Progress, 3 On Hold, 6
Resolved, 7 Closed, 8 Canceled), ANDed with any `state` filter, and a key with
no state, or a `state` filter that shares none with the keys, is a 400 rather
than an empty list (which would read as "no filter"). Do not add another
accepted-but-ignored filter without asking whether a caller could be misled by
the wider answer. `madeSla` reads `incident.is_sla_met`, which the sync fills
with `true` for nearly every incident (no row is `false`, a few are NULL), so it
cannot find a breach; use `slaViolated` (below) for that.
`businessServiceId` on Incident IS applied,
mapped to `incident.service_id` -- "business service" is ServiceNow's own
name for what this schema calls `service`, the same identification
`service_offering_repo.go` already makes. `assignedUserId` on
Problem/Incident IS applied too, mapped to `work_item.assigned_to_id`, a
real, direct column. `madeSla`/`slaViolated` on Incident map to
`incident.is_sla_met` and an `EXISTS`/`NOT EXISTS` check against `sla.has_breached`
(migration 0048) respectively.

**`SearchIncidentActivities` reuses `scanCaseActivity`'s exact query shape**
(`case_repo.go`) -- an activity feed entry (comment or field change) is not
inherently case-specific, and `comment`/`work_item_activity` are both keyed
by the generic `work_item_id`. Unlike `SearchCaseActivities`, there is no
`case_attachment`-equivalent table for incidents, so this feed can never
have an `"attachment"` kind entry.

**`UpdateConversation` and `CreateConversation` are both implemented.**
`CreateConversation` takes its number from `next_work_item_number('CONVERSATION')`
(migration 0180; originally `next_portal_work_item_number()`, migration 0140), starts the conversation `ACTIVE`, and stores the first
message the way csm-sync-service lands ServiceNow's `u_initial_message`:
`work_item.subject` (first 100 runes) and `work_item.description` (in full).
`InitialMessage` on reads is that description, falling back to the earliest
comment. Under dual-write it is ServiceNow-first and synchronous, like
`createProblemSNFirst`, so the row carries ServiceNow's id and later comment
mirrors target a conversation ServiceNow knows. Migration 0190 replaced
0146's internal-only INSERT policy on `conversation` with `conversation_write`
(internal or project member, same as `case_write`); the work_item and
conversation rows are inserted as two statements in one transaction because
that policy's work_item lookup cannot see a sibling CTE's insert. Without
this, every Novera chat on Postgres failed at create and nothing was
persisted.

**`SearchConversations` picks the page first, and its COUNT carries no display joins.**
`conversationSearchQueries` (`conversation_repo.go`) counts over `work_item`/`conversation`
only (every filter reads just those two), and selects the page's `wi.id`s in an inner query
(WHERE, the caller's sort with the `wi.id` tie-break, LIMIT/OFFSET) before joining the
project, linked case and creator onto those rows, as `SearchCases` does. The creator is a
`LEFT JOIN LATERAL ... ORDER BY id LIMIT 1` on `LOWER(email)`, not a plain join: `"user".email`
is not unique (111 duplicated addresses on staging), so the plain join fanned a conversation out
into one row per user while the COUNT disagreed, and for some free-text terms the planner chose a
nested loop that rescanned `"user"` once per matching conversation (hundreds of milliseconds of
database time per query, two queries per request). Do not put the display joins back into the
COUNT or the inner page query. `conversation_repo_search_integration_test.go` replays the
previous SQL as an oracle against a real RLS-forced database (internal caller, project member and
stranger, every filter, both sorts, page by page) and `TestConversationSearchQueries` pins the shape.

**`CreateProblem`/`CreateIncident` are now implemented on the plain-Postgres
data source too**, via `next_work_item_number('PROBLEM')` /
`next_work_item_number('INCIDENT')` (migration 0180; originally
`next_portal_work_item_number()`, migration 0140 --
see "CreateCase and case numbers" above): `ProblemRepository.CreateProblem`/
`IncidentRepository.CreateIncident`, called from `problemService`/
`incidentService`'s own `CreateProblem`/`CreateIncident` when `s.snMirror ==
nil`, alongside the pre-existing `createProblemSNFirst`/`createIncidentSNFirst`
dual-write paths (which already worked this whole time under
`DATA_SOURCE=postgres-servicenow-dual-write`, taking id/number from
ServiceNow's own response instead of generating them -- the plain-Postgres
gap this closes was specific to a deployment with no ServiceNow mirror at
all). Neither needs `wso2_id`: both are excluded from
`work_item_wso2_id_required_by_type`. `problem.state` has no column default
of its own (unlike `incident.state`, which defaults to `'NEW'`), so
`CreateProblem`'s portal path hardcodes it to `'NEW'::problem_state_enum`
explicitly. `CreateConversation` followed later -- see above.

**`HandOffIncidentToSpecialist` is implemented on Postgres** and writes
Postgres only -- no ServiceNow call, in dual-write mode too.
`incident_handoff_service.go` ports `IncidentHandoffUtils.handOff` (the
"Escalate to Special Ops" UI action): eligibility as 409s, and one
transaction that moves `work_item.assignment_group_id`, clears the assignee,
opens a TASK-numbered `[Runbook Task]` (in the same Special Ops group --
WSO2 SRE Team no longer exists) and writes the reason JSON as a work note.
Routing is configuration, not code or tables: `SPECIALIST_HANDOFF_CONFIG`
(one line of JSON, `specialist_handoff_config.go`, validated at startup --
a bad value refuses to start) lists products, each with its service ids,
its Special Ops teams (`key` = the handoff's `escalationTeam`, `label`,
`groupId`) and an optional GitHub repo. A team with no `groupId` is the
Team Schedule team keyed `key` (`{"key":"u2"}`): at startup
`ResolveTeamGroups` (`specialist_handoff_group_repo.go`) takes the team's id
as its group id and its name as an empty `label`, `smeTeam` defaults to the
key, and a `"group"` row with that id and name is added when missing --
`work_item.assignment_group_id` references `"group"`, so the incident needs
one. ServiceNow-synced teams already share their group's id; an existing
row is never touched. A key no team holds is logged and the team refuses
handoffs (409) until the team exists and the service restarts. NewRouter
resolves its copy of the config at startup; the alert drainer's copy (main.go)
resolves on demand instead (`WithSpecialOpsAlertTeamGroups`): a group change
matching no team while a team-only team is unresolved resolves them first,
and a failed lookup is returned so the change is retried -- a handoff the
router took always raises its alert. A product with several teams
(Choreo) requires `escalationTeam`; one with a single team (Asgardeo) takes
it and records no team, as SN does. `GET /specialist-handoff-teams?serviceId=`
feeds the dialog, and `IncidentView.CanHandOffToSpecialist` (SN's
`canEscalateToSpecialOps`; false when the incident is already with any of
its product's groups) is computed in the service from the config.
The GitHub issue and the "Escalated to Special Ops team." note follow,
best effort. Each product's repo picks a token by `github.credential`
(default: its owner) from the secret `SPECIALIST_HANDOFF_GITHUB_TOKENS`
(`{"<credential>":"<token>"}`, falling back to `GITHUB_TOKEN`), one client
per credential (`WithHandoffIssueCreators`), independent of the
change-request GitHub sync. No token: the handoff still succeeds and reports
`githubIssueError`. No webhook -- SN never reads anything back from the
issue. `IncidentView.SpecialistHandoff` is derived at
read time from those notes and the task, as SN's `getHandoffSummary` does.

**`incident.special_ops_alert`** (on `SRE_EVENT_HUB_TOPIC`, for csm-notification-service's port of
ServiceNow's "Incident Special Ops Escalation Notification Flow"): published whenever an incident's
assignment group **changes to** a Special Ops group -- every team's `groupId` in
`SPECIALIST_HANDOFF_CONFIG` -- however it changed, as ServiceNow's flow triggers. Migration 0207's
`work_item` trigger records an incident's group change as an `'incident'` `event_outbox` row
(`changes.assignment_group_id`, `snapshot.updated_by/updated_on`); the incident report drainer,
which already claims those rows, publishes the alert (`WithSpecialOpsAlerts`, main.go) and
acknowledges any other group as a no-op. A failed publish is retried and parked like the report
flows. Payload: `events.IncidentSpecialOpsAlertPayload` (incident, service, product/team, both
groups, who and when), keyed by the incident id. `smeTeam` is the matched team's `smeTeam` from
`SPECIALIST_HANDOFF_CONFIG` (the Team Schedule key of the SME rota Case Paging pages), omitted when
the team names none. The team is found by the group the incident moved into; when two teams share
that group, the alert takes the one the handoff's reason note names (`escalationTeam`, written in
the same transaction as the move, read back by `SpecialOpsAlertSource.HandoffNote`), so the SME rota
of the team picked in the dialog is paged; with no note naming one of them, the first (logged).
A handoff needs an assignee: an unassigned incident is a 409 `incident_handoff_needs_assignee`
(the assignee answers for the page to the SME on duty). `incident.assigned` carries `assignedOn`,
which the SME page compares alerts against. Off without the topic; unknown to the consumer
until it adds the type (`HandleShared` skips unknown types on sre-events).

**`UpdateProblem` is also not implemented here**: `UpdateProblem.Transition` is validated
server-side by ServiceNow's own workflow engine with no fixed, confirmed
transition rule set to reimplement (see that field's own doc comment --
deliberately not a closed enum for exactly this reason).
**`UpdateIncident` is** (`incidentService.UpdateIncident`, dual-write and plain Postgres): the
state transition, work notes / comments, and the record's own fields -- everything
`snIncidentService.UpdateIncident` accepts, written in one transaction
(`IncidentRepository.UpdateIncidentLifecycle`) and mirrored to ServiceNow as sent. A change to
impact or urgency recomputes priority with ServiceNow's lookup; a new category that does not hold
the current subcategory clears it; `watchList` replaces `work_item_watcher`. A field sent as
`null` is ignored, as on the ServiceNow path; only `environment` can be cleared.

`IncidentView.WatchList` is read from `work_item_watcher` (`incidentWatchers`), the
table `UpdateIncidentLifecycle`'s `watchList` replaces. The CSM list's bulk edit adds
people to, or removes them from, the list it reads, so an empty read would replace
the stored watchers instead. `TestIncidentUpdateIntegration_DetailReadsWatchList`
holds the round trip. `LinkedServiceRequests` is still always an empty slice on this
data source (never populated) -- `work_item.parent_id` reverse lookups could back it,
matching the pattern `ProblemRepository.GetProblem`'s `LinkedIncidents` already uses
for `incident.problem_id`'s own reverse lookup -- left as a known, flagged gap.

**`SearchIncidentActivities`/`SearchCaseActivities` verify the id is
actually an incident/case-like work item before reading its activity
feed** (`EXISTS (SELECT 1 FROM incident WHERE id = $1)` and the
`caseLikeWorkItemTypes`-filtered equivalent respectively) -- found as a
real IDOR during review: `comment`/`case_attachment`/`work_item_activity`
are all keyed by the generic `work_item_id` with no type filter of their
own, so without this check a caller could pass any other work item's UUID
(a change request, a different case, ...) through either endpoint and read
that record's comments/attachments/field changes instead of a 404.
`SearchCaseActivities`'s copy of this gap pre-dated this change (inherited
from the original comment/attachment UNION ALL implementation) and was
fixed alongside the new incident one rather than left for later, since it's
the identical bug.

## change_request.change_model and work_item_activity (migrations 0056/0055)

Two small, unrelated migrations, both unverified against real data (neither
table/column exists on the staging database this was developed against
yet -- same recurring gap as several other recently-added tables in this
codebase).

**`change_model`** turned out to be `domain.ChangeRequestType`'s real
backing column -- previously undiscovered because the *other*
change-request-type-shaped column, `change_request.change_request_type`
(INFRA/GENERAL), is a completely different, unrelated classification (see
this file's own "Fixing the plural/singular table-name mismatch" section).
`change_model`'s real enum labels (`AZURE`/`CHANGE_REGISTRATION`/
`CLOUD_INFRASTRUCTURE`/`EMERGENCY`/`INFRA`/`NORMAL`/`STANDARD`/
`UNAUTHORIZED_CHANGE`) only partially overlap `domain.ChangeRequestType`'s
existing values (`standard`/`normal`/`emergency`/`azure` case-fold
directly; `model`/`site_reliability_ops` have no equivalent on this data
source, rejected with a `ValidationError` on `PatchChangeRequest` rather
than silently dropped) -- the four with no existing domain constant
(`change_registration`/`cloud_infrastructure`/`infra`/`unauthorized_change`)
were added as new values rather than dropped, since they're genuine
ServiceNow change-model choices, not noise.
`changeRequestChangeModelToType`/`changeRequestTypeToChangeModel`
(`change_request_repo.go`) hold the mapping both directions; `Type` is now
read on `SearchChangeRequestView` and writable via `PatchChangeRequestRequest.Type`.

**`work_item_activity`** is the field-change audit table this schema
previously had none of (`CaseRepository.SearchCaseActivities`'s own doc
comment used to say exactly that). `SearchCaseActivities` now adds a third
`UNION ALL` branch over it, gated on `req.IncludeFieldChanges`, following
the same "SN branch vs. Postgres branch, same service interface" pattern --
no route/request/response shape changed, this just makes an existing,
previously-inert request field actually work. Each `work_item_activity` row
is one single field mutation with no confirmed grouping key (e.g. a shared
timestamp) to bundle several simultaneous changes into one activity entry
the way a ServiceNow journal entry might, so each row becomes its own
`CaseActivity` with a single-element `Changes` slice rather than guessing
at a bundling rule. `FieldChange.FieldLabel` is a humanized rendering of
the raw `field_name` column (`caseActivityFieldChangeLabel`, the same
space-separated-title-case convention `taskSlaStageDisplay` already uses
for a raw enum label) -- there's no field-name-to-display-label mapping
anywhere else in this schema to defer to instead.

## Instances and usage tracking (deployment_node, hourly_usage_summary, daily_usage_summary, deployment_information)

Migration 000054 added a 6-table cluster mirroring ServiceNow's product usage
tracking (`deployment_node`, `deployment_information`, `hourly_usage_summary`,
`daily_usage_summary`, `monthly_usage_summary`,
`product_usage_map`) -- see that migration's own doc comment for the full
shape. `project_daily_summary` was dropped from this cluster (it never had a
consuming endpoint -- see the "not wired up" note below) to match the
identically-named table's removal from `operations/csm-sync-service`'s own
copy of this schema. This finally gives the previously ServiceNow-only "instance" concept
(`InstanceService`, `POST /instances/*`) and the two
`/deployed-products/{id}/metrics*` endpoints something to read on Postgres.
`instance_repo.go`/`instance_service.go` are new; `deployed_product_repo.go`/
`deployed_product_service.go` gained the two metrics methods (previously
unconditional `ServiceUnavailableError` stubs).

**All five read paths (`InstanceService`'s own five methods, plus
`DeployedProductService.SearchDeployedProductMetrics`/
`SearchDeployedProductUsageCounts`) are deliberately always Postgres-backed,
by explicit product decision, regardless of `DATA_SOURCE` -- including under
`postgres-servicenow-dual-write`.** A later change had both read paths fall
back to the previous system under dual-write, reasoning that `deployment_node`
rows had no real link to a deployment/deployed product anywhere in this
database -- true only because the underlying rows genuinely weren't linked
correctly yet (`deployment_node.deployment_number`/`product_version_id` and
`deployed_product.product_id` have to agree with the real `deployment`/
`deployed_product` rows for `instanceRefJoins`/`resolveDeployedProductNodes`
to resolve anything -- see those functions' own doc comments). Once linked
correctly, Postgres has the real data and must be read from directly; the
fallback is removed (`routes.go`'s `activeInstanceSvc` wiring, and both
methods on `deployedProductService` no longer check `s.snMirror`) rather
than kept as a standing workaround for what is a one-time data-linkage
problem, not a structural gap. `DATA_SOURCE=servicenow` (no Postgres pool at
all) is the one real exception for both services -- `activeInstanceSvc` and
`activeDeployedProductSvc` each still route to the previous system under
that one `DATA_SOURCE` value, same as every other entity this service backs
with it.

Also fixed in this same pass: `resolveDeployedProductNodes` (the shared node
resolution both `deployed_product_service.go` methods above call) resolved
a deployed product by its deployment and product-version references alone,
never checking that its product reference was also set -- the same "is this
a real deployed product" requirement `deployment_repo.go`'s own
`productCount` subquery already enforces to decide whether a deployment is
even offered as a choice at all. Without it, a direct request naming a
deployed product with no product reference could still resolve its nodes
and return real usage/metrics data, even though that same record is treated
everywhere else as having no product at all. The resolver's own lookup now
requires `product_id IS NOT NULL` too.

**`PRODUCT_CONSUMPTION_DATA_READ_MODE` (`postgres` default, or `legacy`) -- added because production is
not yet ready for the Postgres-only read path under dual-write.** `postgres` is the
behaviour described above. `legacy` restores the previous routing for exactly those
seven methods and only under `DATA_SOURCE=postgres-servicenow-dual-write`: the five
`InstanceService` methods are wired through `NewInstanceServiceWithSNFallback` and the
two `DeployedProductService` methods delegate to the mirror (`WithLegacyUsageReads`).
The decision is made in one place, `Config.UsageReadRoute()` (DATA_SOURCE x
PRODUCT_CONSUMPTION_DATA_READ_MODE), and `routes.go` only switches on its result. `DATA_SOURCE=postgres`
and `DATA_SOURCE=servicenow` ignore the flag. An invalid value fails startup in
`Config.Validate`. The repository-level fixes below stay in the Postgres queries and
are simply not reached under `legacy`.

Two real bugs were also found and fixed in `SearchInstanceMetricsStats`
while reconciling this against the real upstream aggregation logic it is
meant to replicate: it summed every `deployment_information` row per day
instead of only the latest snapshot per node per day (overcounting any node
that reports more than once a day), and its stats key was `CORES` instead
of the real `TOTAL_CORES`.

**"Instance" is `deployment_node`.** `Instance.Key` is `node_id`;
`Instance.Metadata` comes from that node's latest `deployment_information`
row (by `payload_updated_on`). `CoreCount` is `deployment_information.core_count`,
a real integer column (an earlier revision parsed a free-text `number_of_cores`).
`Updates` has no backing column on `deployment_information` at all
(`deployed_product.update_level_info` is a different, per-deployed-product
concept, not per-node) and is always `nil`.

**Column names follow staging, not what an older revision of this file's own
migration used to create.** Staging's schema is built by the sync service,
which renamed columns this code was written against:
`deployment_node.subscription_key` -> `project_key`, `deployment_node.deployment_ref`
-> `deployment_number`, `deployment_information.number_of_cores` -> `core_count`
and `reported_created_on/reported_updated_on` -> `payload_created_on/
payload_updated_on`, `daily_usage_summary.deployment_ref` -> `deployment_number`.
Migration `0054_usage_tracking_tables.sql` used the old names until this was
caught (checked directly against `operations/csm-sync-service`'s own copy of
the same migration and this repo's own `instance_repo.go`, which already
queried the *new* names) and fixed to match both — with the old names,
`SearchInstances`, `SearchInstanceMetrics` and `SearchInstanceUsage` failed on
staging with "column does not exist". Still worth checking the live schema
before trusting any migration file, here or elsewhere.

**Live usage telemetry and the daily table.** `InsertUsageStats` writes one
`hourly_usage_summary` row per report and recomputes that UTC day's `API_CALL` row of
`daily_usage_summary` from the day's hourly rows: the **sum** for a counter
(`TRANSACTION_COUNT`, `M2M_TOKEN`, every `AGENT_*` type -- each report is the amount since the
previous one) and the **latest report by `counted_on`** for anything else (users,
organisations, cores, MAU). It used to store the reported count as the day's value, so a
counter published every hour showed only its last hour. A `FILE_UPLOAD` row (an offline
report) for the same node, day and type is a separate row and is never touched. A report the
product re-sends after a timeout is stored once: the hourly insert skips a row that already
exists for the same node, count type and `counted_on` (the endpoint has no request id, so the
report's own timestamp is the key; `RetriedReportsAreCountedOnce`).

**Reading the daily table: one row per node, type and day.** Nothing stops a connected
customer from also uploading a report that covers days the product already published, so a
node-day can hold both an `API_CALL` and a `FILE_UPLOAD` row. The daily reads behind the
portals' usage views (`SearchDeployedProductMetrics`' CORES rows,
`SearchDeployedProductUsageCounts`, `SearchInstanceUsageStats`) used to `SUM` every row of a
node, type and day, which added the two: 8 cores showed as 16, 1,000 transactions as 2,000.
They now keep one row per node, type and day (`dailyUsageSourcePreference`: a row with a
value, then the live row, then the latest updated) -- the same choice `rollup_monthly_usage`
makes, so the daily views and the monthly table agree. An explicit `dataSource` filter still
returns that source's rows alone. `data_source` is nullable (0054), and under `DESC` a NULL
comparison sorts ahead of `TRUE`, so both test the live row with `IS TRUE`: a row with no
source ranks with the uploaded ones. Migration 0250 redefines `rollup_monthly_usage` for that
one change, since 0245 had already run on servers.

**Project/Deployment/DeployedProduct references, verified against staging.**
`deployment_node.product_version_id` is a real foreign key, so `Product` is
always reliable. `deployment_node` has no foreign key to project, deployment or
deployed_product, only two free-text columns copied from the reported payload,
and `instanceRefJoins` (`instance_repo.go`) uses them like this:
- `project_key` -> `project.key` (unique, present on every node), so a node's
  Project never depends on its deployment resolving.
- `deployment_number` -> `deployment.number` (unique) **only if that deployment
  belongs to the node's own project.** The reported value is not always a
  deployment number: staging has a sys_id-like hex string and a bare `"320"` that
  equals the number of a deployment in a *different* project, so matching the
  number alone would attach those nodes to the wrong project. Requiring the
  project to agree leaves them unresolved (Deployment/DeployedProduct nil, Project
  still set). The old code cast `deployment_ref` to a UUID, but the value is a
  deployment number, never a UUID, so that join could not match anything.
- `DeployedProduct` additionally requires `deployed_product.version_id` to match
  the node's product_version, since `deployment_id` alone doesn't uniquely
  identify one.

Checked against staging's 16 nodes: 14 resolve to a project, 11 to a deployment,
none to a deployment of another project, and filtering by project or deployment
matches independent SQL counts. The same resolution is reused by
`deployed_product_repo.go`'s `resolveDeployedProductNodes` for the two
`/deployed-products/{id}/metrics*` endpoints. **Data gap:** no
`deployment_information.node_id` matches any `deployment_node.node_id` in staging
(the former are sys_ids and `TEST2`/`TEST3`), so no instance has `Metadata` there.

**`SearchDeployedProductMetrics`/`SearchDeployedProductUsageCounts` read
`daily_usage_summary`, not `hourly_usage_summary` -- found live, via a real
HAR capture and direct queries against staging, after the CSM Portal's Usage
Metrics page showed empty/null charts for deployed products with genuine,
months-long usage history.** Both methods originally queried
`hourly_usage_summary` (bucketing its per-event `counted_on` into days in
Go); for one real deployed product's 7 resolved nodes, that table held zero
rows, while `daily_usage_summary` -- already shaped as one row per node per
day per count type, with real `summary_date`/`value` columns -- held 487
rows of genuine daily transaction counts spanning January through August.
The two tables are independent sync feeds with no foreign key or rollup
relationship to each other in this schema (see migration 0054's own doc
comment), so there's no guarantee one ever catches up to what the other
already has -- `daily_usage_summary` is simply the more complete, and more
directly-shaped, source for a per-day chart. A handful of real rows repeat
the same `(deployment_node_id, summary_date, count_type)` key (an
uncorrected correction/re-ingest on the sync's side), so both queries `SUM`
rather than assume exactly one row per key. A direct check found a small
set of `(node, day, count_type)` keys that exist only in `hourly_usage_summary`
(10, against 487 in `daily_usage_summary`) -- these two endpoints have no
production traffic yet, so there is no existing behavior built on that
narrower coverage to preserve, and the fix is a straight switch to
`daily_usage_summary` rather than a union of both tables. Revisit if either
endpoint ever needs to recover that handful of hourly-only keys once real
callers depend on it.

**Metrics vs. usage vs. usage-stats read three different tables, not one,
because only one of them carries what each endpoint needs:**

- `SearchInstanceMetrics`/`InstanceDataPoint` (CoreCount, JDKVersion, raw
  `DeploymentMetadata`) reads `deployment_information` -- the only table
  with JDK version or the raw deployment-info JSON at all.
- `SearchInstanceUsage`/`InstanceSummary` (an open `map[string]int` of count
  types per day) reads `hourly_usage_summary` -- per-node, per-day, per-count-type
  facts (`count_type` in practice holds `CORES`/`TPS`/`MTX`/`MAU`, but
  nothing enforces that set; it stays a free string, same reasoning as the
  migration's own comment on that column).
- `SearchInstanceUsageStats` reads `daily_usage_summary` instead of
  `hourly_usage_summary`, specifically because `daily_usage_summary` is the only one
  of the two with a `data_source` column (`usage_data_source_enum`:
  `API_CALL`/`FILE_UPLOAD`) -- `InstanceStatsFilters.DataSource` (an int, 1
  or 2) only has something to filter against there.
  `instanceDataSourceEnum` (`instance_service.go`) maps 1/2 to the enum
  labels; an unrecognized value is a `ValidationError`, not a silent no-op.
- `POST /deployed-products/{id}/metrics/search` (the Core Usage chart on the
  deployed-product usage pages) draws a node's cores from either source: a `CORES` row
  of `daily_usage_summary` (offline reports, products that send cores as a usage count),
  or `deployment_information.core_count` (the host snapshot every live heartbeat's info
  call carries, and what `SearchInstanceMetricsStats` already reads). A `CORES` row wins
  for its node and day; a snapshot fills the days without one, one value per node per
  day. A snapshot stands for every UTC day from its first to its last report (a repeated
  hash only moves `payload_updated_on`, and an unchanged hash means unchanged cores);
  where two overlap on a day the one first reported later wins, and if it has no
  `core_count` the node has no reading that day. It used to read only the usage rows, so telemetry
  that reports cores through the snapshot never drew a chart here although the instance
  stats showed it; the CSM portal's Core Usage panel was empty for it.
- `SearchInstanceMetricsStats` has the same `DataSource` field on its
  request type (`InstanceStatsFilters` is shared), but `deployment_information`
  has no data-source column at all -- there's nothing to filter on Postgres.
  Rather than silently ignore a caller-supplied `dataSource`, a non-nil value
  is rejected with a `ValidationError` before the repository is ever called
  (same "reject explicitly rather than silently ignore an unsupported
  filter" convention as `SearchDeployedProducts`' `ProductCategories`
  rejection). It aggregates the `CORES` reading across every matching
  instance into one total per day (the only numeric metric
  `deployment_information` carries); `Summary.Current` is the most recent
  day's total in range, `Min`/`Max`/`Avg` are computed across those daily
  totals.

**A known, accepted ambiguity**: `deployment_information.node_id` is a plain
string, not a foreign key to `deployment_node.id` -- so if the same `node_id`
text were ever reused by two different `deployment_node` rows (the
migration's own "identity not consistent upstream" warning suggests this is
possible upstream), `SearchInstances`' metadata lookup could attach the same
latest snapshot to both. Not fixable within this schema: `deployment_information`
has no other way to identify which specific node row it belongs to.

**`monthly_usage_summary` is not wired up.** No existing endpoint's response
shape has a monthly-granularity rollup concept to serve from it;
`product_usage_map` (a product-code -> display-unit lookup) has no consuming
field either. Left unused rather than exposed speculatively, same as other
tables with no current caller elsewhere in this file.

### Telemetry ingestion (the write side, for product-consumption-tracking)

`digiops-cs`'s product-consumption-tracking (PCT) no longer talks to Postgres:
it writes these tables through `POST /instances/meta`, `/instances/info`,
`/instances/usage-stats`, `/instances/daily-usages/batch` and verifies telemetry
signatures with `GET /projects/{key}/secret-key` (`instance_ingestion_*.go`).

- **Rollups run in the database** (`0245_usage_rollup_functions.sql`): `POST
  /instances/usage-rollups/daily` (`{"date"}`) and `/monthly` (`{"year","month"}`) call
  `rollup_daily_usage(date[, node_ids])` and `rollup_monthly_usage(year, month)`, set-based SQL that
  moves no usage row through the service. Daily rebuilds that UTC day's `API_CALL` rows from
  the hourly rows; monthly rebuilds the month from the daily rows. A **counter**
  (`usage_count_type_is_counter`: `TRANSACTION_COUNT`, `M2M_TOKEN`, `AGENT_*`) is summed, any other
  type takes its latest reading. Monthly counts a node-type-day once (the live row over a
  `FILE_UPLOAD` one) and includes nodes that only have uploaded days (air-gapped). Both are
  idempotent and only touch the period given. The daily function takes the same per-node
  advisory locks as ingestion, in byte order (`COLLATE "C"`, the order Go's `sort.Strings` gives
  the batch import, whatever the database collation), and the service runs it 100 nodes per
  transaction so a busy day never holds thousands of advisory locks at once; the monthly one
  serialises runs of the same month (`monthly_usage_summary` has no unique key). Keep
  `usage_count_type_is_counter` in step with the Go counter rule.
- **A retried report is stored once.** `hourly_usage_summary` has no unique key, and counters are
  summed, so `InsertUsageStats` skips a row whose node, count type and `counted_on` are already
  there (under the node lock, so it cannot race). Both sums (the live recompute and
  `rollup_daily_usage`) also count one row per `counted_on`, for duplicates already in the table.
  No unique index: synced rows may already hold duplicates, which would fail it.
- **Late uploads reach the monthly table** when `USAGE_ROLLUP_ENABLED=true` (default off, the
  switch csm-scheduled-tasks uses too): the batch import then rebuilds every month its rows fall
  in, oldest first, in its own transaction. Off, nothing writes `monthly_usage_summary` here, so it
  keeps one writer while the previous system's aggregation jobs and csm-sync still fill it.
- **Backfill, once, when the rollups are switched on.** Days ingested before the hourly-derived
  daily value hold the last report rather than the day's sum, and the scheduled daily task only
  rebuilds the last 2 days. Call `POST /instances/usage-rollups/daily` for each day since product
  consumption tracking started writing here (or run csm-scheduled-tasks once with
  `USAGE_ROLLUP_DAILY_LOOKBACK_DAYS` covering them), then `/monthly` for each of those months, and
  `/monthly` for any month an earlier upload covered. Every call is idempotent, and a day with no
  hourly rows (one the previous system filled) is left as it is. `pg_cron` is available on the server but not installed (it needs a
  platform admin); a scheduler can call these functions, today `csm-scheduled-tasks` via these
  endpoints.
- **Unresolved products are kept and listed** (migration 0247). A node's reported product and
  version are stored as `deployment_node.reported_product`/`reported_version` whenever both are
  sent; `product_version_id` is the catalogue match and is NULL when there is none (the node then
  loses any earlier version, rather than keep a stale one). A miss is logged at warn
  (`reported product is not in the product catalogue`), and `GET /instances/unresolved-products`
  (`since`, default 24 h ago; `limit`, default 500, max 5000) lists such nodes, grouped by what they
  reported. This replaces ServiceNow's email to a fixed address on every miss; the daily digest is
  a csm-scheduled-tasks job. Product and version are now length-checked (255 / 100).
  `deployment_node.unresolved_since` records when the node's reports stopped matching (kept across
  heartbeats, cleared when it matches, set afresh if it goes unresolved again) and is returned as
  `unresolvedSince`; `updated_on` moves with every heartbeat and `created_on` is the node's first
  report, so neither says that. The response says `truncated: true` when more nodes matched than
  the limit.
- **Every report import is recorded** (migration 0248, `usage_report_import`): the batch import
  writes one history row in its own transaction (uploader, project, deployment, the report's
  `exportVersion`/`exportedAt`/`exportValid`, node and row counts), so a failed import leaves none.
  `GET /instances/daily-usages/imports` (`projectKey` and/or `deploymentNumber`, `limit` default
  100, max 1000) lists them newest first. The previous system's equivalent was
  `u_product_consumption_import_history`.
- **Internal callers only** (`internalOnly`): PCT's client id must be in
  `M2M_CLIENT_IDS`. The repository has no system-identity fallback. The
  secret key is a credential (`Cache-Control: no-store`); a project with no key
  is a 404. `/projects/by-key/{key}/...` cannot be used: it overlaps
  `GET /projects/{id}/contacts/{contactId}` and the router refuses it.
- **One transaction per call, under a per-node advisory lock**
  (`deployment-node:<nodeId>`). `deployment_node.node_id` is not unique (synced,
  and ServiceNow's identity is not consistent upstream), and every write is a
  read-then-insert; without the lock two first heartbeats create two nodes. Do not
  add a unique index instead. Batches lock their nodes in id order.
- **Node meta rides on every call**: a blank project key or deployment number
  never clears a stored one; the product version moves only when both product and
  version are sent (to NULL for a pair not in the catalogue). Product resolution is
  exact code, then exact name, then the shortest name containing it, with LIKE
  wildcards escaped.
- **Parity with PCT's own SQL**: `daily_usage_summary.deployment_number` is
  written (the request's, else the node's); the latest count wins on a day's row;
  a host snapshot is stored once per (node, hash) and later reports move its
  `payload_updated_on`; rows are `created_by` `product-consumption-tracking`
  (FILE_UPLOAD rows: the uploader's email).
- **Times** are RFC 3339 or `YYYY-MM-DD HH:MM:SS` read as UTC, parsed in Go and
  bound as instants; the daily date is the count's UTC date, never the session's.
- **Batches** are validated whole (400 naming the entry) and written all or
  nothing; an entry may override `nodeId`/`deploymentNumber`, and `nodes` registers
  each node an offline report describes with its own product and version.
- **Offline usage reports** name their deployment (number) but not their project.
  PCT verifies a report's signature with the key from
  `GET /deployments/by-number/{number}/consumption-secret` (internal only; the active
  deployment wins when two share a number; a project with no key is a 404). The
  customer portal backend first checks the uploader can see that deployment with
  `POST /deployments/search` `numbers` (exact match), run as the uploader, which
  row-level security on `deployment` scopes to their projects.

Tests: `instance_ingestion_integration_test.go` (real Postgres, schema from
migration 0054, session zone Asia/Colombo; `INSTANCE_INGESTION_TEST_DSN`),
including concurrent first heartbeats (fails without the lock) and a batch that
fails part-way.

## Service offerings and task SLAs

`service_offering` (migration 0045) is now Postgres-backed
(`service_offering_repo.go`): `POST /service-offerings/search`, previously
ServiceNow-only. `parent_id` (FK into `service`, migration 0044) maps to
`ServiceOffering.Service`; `SearchServiceOfferingsFilters.ServiceIDs` filters
on it.

`sla`/`sla_policy` (migrations 0047/0048) back `TaskSlaService`
(`task_sla_repo.go`) -- previously ServiceNow-only `POST /task-slas/search`/
`GET /task-slas/{id}`. Both tables are real and populated in the staging
database (66 `sla_policy` rows, 128k+ `sla` rows at the time this was
checked) -- unlike several other recently-added tables in this codebase,
this one could be verified against live data. `sla.stage`/`sla_policy`'s
various enum columns are rendered as space-separated title case
(`"IN_PROGRESS"` -> `"In Progress"`) to match the ServiceNow-backed
implementation's own display convention (`view.Stage = t.Stage.Label`, a
human SN label, not a raw enum).

**`BusinessTimeLeft`/`BusinessElapsedTime`/`TaskSlaDefinitionDetail.Duration`
are now populated**, via `formatDurationSeconds` (`task_sla_repo.go`),
which renders an `EXTRACT(EPOCH FROM ...)` duration as a compact
human-readable string (e.g. `"9 Days 22 Hours 11 Minutes"`), dropping any
zero-value leading/trailing unit. This was previously left `nil` on the
belief that no rendering format could be confirmed -- but checking the
actual consumer (`apps/csm-portal/webapp`'s `caseSlaMapping.ts`/
`CaseSlaTable.tsx`, `apps/csm-portal/microapp`'s `SlaTab.tsx`) showed it
renders this string as a completely opaque label with no parsing at all
(`` `${value} left}` ``/`` `${value} elapsed}` ``), so any clear
human-readable rendering is safe -- unlike, say, `change_request_repo.go`'s
`calendar_duration`, which stays `nil` because nothing confirms its
consumer treats it the same way. `BusinessElapsedTime`/`BusinessTimeLeft`
map to `sla.business_duration`/`sla.remaining_business_duration`
respectively (confirmed against real rows: `business_duration` tracks
elapsed *business* time so far, matching `business_elapsed_percentage`'s
own existing semantics, and is a real, distinct value from the wall-clock
`sla.duration`/`remaining_actual_duration` columns whenever the policy's
schedule isn't 24x7); `TaskSlaDefinitionDetail.Duration` maps to
`sla_policy.duration` (the SLA policy's own target duration, e.g. `"4
Hours"`, `"15 Minutes"`) -- simply never selected before, not previously
believed unavailable.

**Still left `nil`, now confirmed rather than assumed**:
`ScheduleSource`/`Flow`/`Workflow`/`IsEnableLogging`/`DurationType` on the
definition detail have no backing column anywhere on `sla_policy` (checked
directly against the live schema's full column list, not just the
migration file); `ResetCondition` still has no matching column --
`reset_action` (already mapped to `ResetAction`) is a different concept
from a "reset condition" this field's name implies. `sla_policy` does have
its own `resume_condition` column (distinct from `pause_condition`, which
is mapped to `PauseCondition`), but `TaskSlaDefinitionDetail` has no field
for it at all -- a real, minor gap, left unselected rather than adding a
new response field speculatively.

## GET /metadata and GET /projects/{id}/metadata now have Postgres support

Both were entirely ServiceNow-only (their handlers were only wired when
`DATA_SOURCE=servicenow`), which broke `apps/customer-portal/backend-v2`'s
`/filters` and `/features` endpoints in Postgres mode -- its own CLAUDE.md
says both are built purely from `GetProjectMetadata`, with no fallback.

**`GetProjectMetadata` lives on `ProjectStatsService`, a 7-method interface
bundled with all the `/projects/{id}/stats/*` endpoints -- and only this one
method got a Postgres implementation.** Rather than stub the other 6
(`GetProjectStats`, `GetProjectCaseStats`, `GetProjectConversationStats`,
`GetProjectDeploymentStats`, `GetProjectTimeCardStats`,
`GetProjectChangeRequestStats`) with fake "not implemented" errors -- which
would have turned their routes from a clean 404 in Postgres mode into a
misleading 4xx, breaking the `TestPostgresOnlyRoutesAreAbsentWithoutAPool`-style
convention this codebase already relies on for signaling "this route doesn't
exist on this data source" -- `GetProjectMetadata` was split out into its own
narrower interface, `service.ProjectMetadataService`, and its own handler,
`ProjectMetadataHandler` (`internal/handler/project_metadata_handler.go`).
`GET /projects/{id}/metadata` is now registered unconditionally in
`routes.go`, backed by `projectMetadataService` (Postgres) or reusing the
already-constructed `snProjectStatsSvc` value (ServiceNow) -- Go interfaces
being structural, `snProjectStatsService` satisfies `ProjectMetadataService`
without any change. `ProjectStatsHandler`/`ProjectStatsService` are
unchanged and still ServiceNow-only for the remaining 6 stats methods. If a
future entity-service method needs the same treatment (real Postgres support
for one method of an otherwise-ServiceNow-only bundled interface), follow
this same split-interface-and-handler pattern rather than stubbing the rest.

**`ReferenceDataRepository`** (`internal/repository/reference_data_repo.go`)
backs both endpoints:
- `ListProjectTypes`/`GetProjectByID` read the `project_type` table
  (migration 0031) and `project.project_type_id` (migration 0032) --
  confirmed live: 1952 of 1956 `project` rows have a `project_type_id` set.
- `EnumLabels` queries `pg_catalog.pg_enum`/`pg_type` directly (`WHERE
  t.typname = ANY($1::text[])`) rather than hardcoding each enum's label
  list, so `ProjectMetadataResponse`'s choice lists (case states/severities/
  issue types, deployment types, engagement types/payment types,
  change-request states/impacts, time-card states, conversation states)
  always match whatever the migrations currently define. Each label becomes
  a `ChoiceListItem{ID: label, Label: label}` -- Postgres enums have no
  separate numeric-id/display-label pair the way ServiceNow's `sys_choice`
  records do, so the raw enum label is used as both.
- `ProjectMetadataResponse.CaseTypes` is NOT queried -- it's
  `case_service.go`'s own `validCaseType` vocabulary (`case`, `engagement`,
  `security_report_analysis`, `service_request`, `announcement`), listed
  directly as `caseTypeRefItems` in `project_metadata_service.go` since it's
  a fixed filter vocabulary, not a database table.

**Left empty with a TODO comment, not fabricated** (per this codebase's
existing convention of flagging genuine data-source gaps rather than
inventing data): `SystemMetadataResponse.FeedbackEmojis` (static
ServiceNow-side config, not project/case data); `SeverityBasedAllocationTime`
(no SLA-allocation-time table exists);
`ProjectFeatures.AcceptedSeverityValues` and every `Has*Access`/product-
category field (no per-project feature-entitlement or severity-restriction
columns exist anywhere in the Postgres schema -- checked directly against
the `project` table's full column list, not just assumed). (`CallRequestStates`
used to be on this list; `customer_call` -- migration 0073 -- has since
landed, so it's now read live from `customer_call_state_enum` like every other
choice list. See "Call requests and the service-request catalog" below.
`TimeZones` used to be on this list too; see below.)

**`SystemMetadataResponse.TimeZones` is now read from a real `timezone`
table** (`value`, `label`, `utc_offset`, `dst`; 39 rows at the time this was
wired up) via `ReferenceDataRepository.ListTimeZones`, mapped `value -> id`/
`label -> label` into the same `{id, label}` `domain.ChoiceListItem` shape
the ServiceNow-backed response already used -- no wire-contract change.
**The table is the sync's**: `0121_timezone_table.sql` (mirrored from
csm-sync-service) creates it, with the four columns above and no rows -- the rows
are ServiceNow's, so a local database gets stand-ins from
`scripts/csm-compose/fixtures/0121_timezone_table.sql`. Its column names/types
were first confirmed by querying the live staging database directly
(`information_schema.columns`), before that migration was mirrored. Deliberately
not reconciled against the ServiceNow choice list's own 54-entry version
(confirmed, by hand, against a live HAR capture of the ServiceNow-backed
`GET /metadata` response) -- the
two lists disagree in both size and some labels (e.g. ServiceNow's separate
`Asia/Shanghai`="China" and `Asia/Singapore`="Singapore / Malaysia /
Philippines" entries are one consolidated `Asia/Singapore` row here), which
is this table's own deliberate, independent curation, not a migration gap to
fix. `utc_offset`/`dst` exist on the table but have no slot in
`ChoiceListItem` -- left unread rather than widening that contract for data
nothing consumes yet.

**`GlobalService.GlobalSearch` (`POST /search`) still has no Postgres
implementation** -- cross-entity project+case search is a materially larger
feature (its own query/ranking design across two tables) than the
reference-data reads `GetSystemMetadata` serves, so it returns a
`ValidationError` explaining the gap in Postgres mode rather than 404 (the
route itself is now registered in both modes, since `GetSystemMetadata`
needed to be) or a silently-empty result.

## Token validation and caller-scoped access

entity-service used to read `x-user-id-token` without verifying it and had no
notion of "what may this caller see" -- in Phase 1 ServiceNow applied that via
the forwarded token, so moving to Postgres removed the only enforcement. This
adds it back, in entity-service (next to the data), not in each caller.

**Token validation (`internal/auth`)** mirrors `apps/csm-portal/backend`'s
validator (`golang-jwt/jwt/v5` + `keyfunc/v3`, same versions), against
**Asgardeo** (not Choreo). Two tokens can arrive on the same request:
- `x-user-id-token`: the end user's ID token. Checked for signature, issuer,
  expiry, an `aud` among `AUTH_USER_TOKEN_AUDIENCES`, and an `email` claim.
- `x-jwt-assertion`: the calling application's client-credentials assertion
  (every backend, including csm-integration-service, sends one -- it's the
  only token a pure machine-to-machine caller ever sends). **Decoded only,
  never signature/issuer/expiry-verified** (`Validator.ExtractClientID`) --
  its `client_id` (else `azp`) claim is trusted at face value as the client
  id. This mirrors `apps/csm-portal/backend`'s own `x-jwt-assertion` handling,
  which runs with signature verification off in every Choreo deployment, not
  just locally: this token is minted by the gateway in front of the service
  after it already authenticated the caller by its own means, over a path
  this service already trusts. Re-verifying it against Asgardeo's JWKS was
  tried first and caused a real outage -- a JWKS refresh rate-limit/lookup
  failure rejected every internal caller -- and added no real security either,
  since the client id is only ever checked against the deployment-controlled
  deployment-controlled `M2MClientIDs`/`CSMPortalBackendClientID`/
  `CustomerPortalBackendClientID` configs, never used as a capability grant
  derived from an unproven claim. No audience check either way.

**Always on -- there is no config flag to disable it.** `AUTH_ISSUER`/
`AUTH_JWKS_URL`/`AUTH_USER_TOKEN_AUDIENCES` are required (`config.Validate`
rejects startup without them) and govern `x-user-id-token` validation; they
play no part in reading `x-jwt-assertion`, which is never checked against
them. Only asymmetric algorithms are accepted for `x-user-id-token` (an
HS256 token "signed" with the public key is rejected -- there is a test). A
`x-user-id-token` that is **present but invalid is always a 401 on every
route**, never downgraded to "no token": that would turn a forged user token
into an anonymous request. `x-jwt-assertion` is rejected only when it can't
even be decoded, or carries neither a `client_id` nor an `azp` claim. A
request with no tokens at all passes through the middleware; whether that's
acceptable is decided per endpoint (see below).

Two things learned the hard way, both mirrored from/corrected against the CSM
backend: Asgardeo publishes JWKS `x5c` certs Go 1.23+ refuses to parse, so the
JWKS transport strips `x5c` (`x5c_transport.go`); and `keyfunc` does **not**
fail when the JWKS URL is unreachable at construction -- it logs and retries in
the background, which would leave a misconfigured deployment up rejecting every
token. `NewValidator` therefore fails unless at least one key actually loaded,
and `NewRouter` panics on that error at startup.

**Who may see what (`AccessService.ResolveScope`)**. The decision comes from
the *validated* identity, never from a list the caller sends, and applies the
same way everywhere it's wired (see "Where this is actually enforced" below):

| Request carries | Result |
|---|---|
| no verified identity (only possible if the auth middleware was left out of the chain -- a bug) | 503 -- never scope from an unverified token |
| `x-jwt-assertion` client id is `CustomerPortalBackendClientID` | **always** resolved from `x-user-id-token` (row below) -- checked first, never unconditionally trusted, no matter what else this id is also (mis)configured into |
| `x-jwt-assertion` client id is `CSMPortalBackendClientID` AND `x-user-id-token`'s email ends in `CSMPortalUserDomain` | **everything, unconditionally** |
| `x-jwt-assertion` client id is `CSMPortalBackendClientID` but the email does NOT match the domain (or there's no user token at all) | 403 -- refused outright, not resolved some other way |
| `x-jwt-assertion` client id is in `M2MClientIDs` | **everything, unconditionally** -- regardless of any `x-user-id-token` the same request also carries |
| none of the above, user token, `user_type` INTERNAL (all active rows for the email) | everything |
| none of the above, user token, EXTERNAL (customer) | only projects where their email is a `REGISTERED` `project_contact`, and the cases in them; none registered = an empty result, never "no filter" |
| none of the above, user token, inactive / SYSTEM / NOT_AVAILABLE / unknown email | 403 |
| none of the above, no user token | 401 -- no legitimate caller to resolve |

**`M2MClientIDs`/`CSMPortalBackendClientID` win outright once matched -- there
is no comparison with the user token's own scope.** A user token an M2M
caller forwards (if any) is used only for attribution elsewhere
(`created_by`/`updated_by`), never for scoping -- not even to widen or
narrow anything; `CSMPortalBackendClientID`'s path does carry the forwarded
email into `AccessScope.ViewerEmail` for the same attribution purpose, since
that path always has one (the domain check requires it). This is simpler
than an earlier revision of this design (a "rescue" that only kicked in for
an *unknown* forwarded email, deferring to the user's own scope otherwise):
once real deployments settled on which callers are genuinely internal, there
was no longer a case where an internal client legitimately forwards a real
customer's token, so the extra nuance was removed. `AccessRepository` is
never even queried on the `M2MClientIDs`/`CSMPortalBackendClientID` paths
(there is a test asserting zero DB calls).

`user.email` is **not unique** (staging shares emails across rows), so on the
non-internal-client path rows are combined conservatively: internal access
needs every active row to be INTERNAL; an email that is also an EXTERNAL
customer is scoped as a customer. `user.is_active` NULL counts as active.
`project_contact` states other than `REGISTERED` (INVITED, RE-INVITED,
DEACTIVATED) grant nothing -- **staging data caveat**: at the time of writing
only 97 REGISTERED contact rows covered 68 of ~1956 projects (260 INVITED), so
customer results are limited by how much has been synced; flip the state in
`access_repo.go` if INVITED contacts should count.

**A related, separate gap surfaced while building this, not yet fixed**:
`recompute_user_type()`'s trigger (migration 0011) classifies only the
`admin` and `internal` Asgardeo/SN roles as `user_type = INTERNAL` -- a person
whose only role is `agent` ends up `NOT_AVAILABLE` and is denied here even
though they *do* have a `user` row. Whether `agent` should count as internal
is a product decision, not something to guess at here.

**Three separate configs classify a client-credentials caller**, deliberately
not one shared allow-list -- see `AccessClientConfig`'s own doc comment:

- **`M2MClientIDs`** (`M2M_CLIENT_IDS`, config.go's `ParseInternalClientIDs`)
  is a plain comma-separated set of client ids for pure machine-to-machine
  callers -- no human in the loop at all (the GitHub webhook
  delivery/service-request handlers, the Salesforce partner ingest, and
  similar). No `clientId=role` grammar, no "delegate" role: those existed in
  an earlier revision, when a caller that always forwards a user token
  needed a role distinct from one that sometimes doesn't -- superseded by
  the two singular configs below once it became clear those callers
  (apps/csm-portal/backend, apps/customer-portal/backend-v2) needed
  fundamentally different treatment, not just a different list entry. Which
  real client ids belong in `M2MClientIDs` is a deployment decision this
  file doesn't prescribe.
- **`CSMPortalBackendClientID` + `CSMPortalUserDomain`** (`CSM_PORTAL_BACKEND_CLIENT_ID` /
  `CSM_PORTAL_USER_DOMAIN`, singular): `apps/csm-portal/backend`'s client id,
  unrestricted only with a matching-domain forwarded user email -- see the
  decision table above. Must be set together or not at all
  (`config.Validate`).
- **`CustomerPortalBackendClientID`** (`CUSTOMER_PORTAL_BACKEND_CLIENT_ID`,
  singular): `apps/customer-portal/backend-v2`'s client id, checked FIRST and
  always resolved from the forwarded user token -- this is the structural fix
  for the deployment mistake the three-config split exists to prevent: a
  customer-facing BFF's client id ending up with unconditional,
  RLS-bypassing access to every project and case for every customer. Because
  `CustomerPortalBackendClientID` is checked before `M2MClientIDs` or
  `CSMPortalBackendClientID`, even pasting this same id into `M2MClientIDs`
  by mistake has no effect -- there is no shared list it could land in that
  grants it anything. `config.Load` logs a `slog.Warn` if it finds this id
  (or `CSMPortalBackendClientID`) also present in `M2MClientIDs` anyway, as a
  hygiene signal, and `config.Validate` rejects `CSMPortalBackendClientID ==
  CustomerPortalBackendClientID` outright at startup (an unambiguous
  copy-paste mistake no ordering can resolve).

### Where this is actually enforced

`AccessService` is wired into, and enforced by:
- `POST /search` (global search) -- projects match name/key, cases match
  number/subject/WSO2 id/description (case-insensitive, LIKE metacharacters
  escaped so `%` and `_` are literal); results are limited to `project`/
  case-like work items; `sortBy` accepts `name`/`createdOn`/`updatedOn` only
  (mapped to fixed columns, never interpolated). Case `state`/`severity` use
  the raw enum labels as id and label (same vocabulary as project metadata).
  `activeChatsCount`/`actionRequiredCount`/`outstandingCount` on each project
  are the figures the project's own dashboard shows, computed for the page of
  projects returned (see "Project list counts on `POST /search`" below). They
  used to be hard-coded 0 on Postgres, so the customer portal's project list
  showed 0 in all three columns (digiops-cs#3373).
- `GET /projects/{id}` / `GET /cases/{id}` -- a project or case outside scope
  is a 404, indistinguishable from one that doesn't exist at all (never a 403
  that would reveal it exists). The scope filter is folded straight into the
  `WHERE` clause (`ProjectRepository.GetProjectByID`/`CaseRepository.
  GetCaseByID`'s new `scope SearchScope` parameter) rather than fetched-then-
  checked, so this is one query either way.
- `POST /projects/search` / `POST /cases/search` -- the scope's project list
  is ANDed into the query **independently** of whatever project filter the
  request itself carries (`SearchCasesRequest.Filters.Filters`'
  `projectId`/`in`, if present): a scoped caller explicitly asking for a
  project outside their own scope gets zero rows, never someone else's data,
  and gets the same narrowing even with no project filter of their own.

**This applies to the Postgres data source only.** In ServiceNow mode
`GetProjectByID`/`GetCaseByID` (and the search endpoints) go to ServiceNow
itself with the forwarded `x-user-id-token`, so what a caller may see there is
ServiceNow's own decision, and `AccessService` is not consulted. Note that
`snProjectService`/`snCaseService` *hold* a `pgFallback` (their constructor
doc comments say by-id reads use it), but their `GetProjectByID`/`GetCaseByID`
bodies don't call it -- do not assume this scoping reaches ServiceNow mode
because of that field. Tokens are still validated on every request in both
modes; only the per-caller project/case scoping is Postgres-only. Bringing
ServiceNow mode under the same scoping would mean routing those two reads
through the Postgres services, which changes where their data comes from --
a separate decision, not made here.

**Deploy prerequisite: machine-to-machine callers.** Any service that calls a
scoped endpoint directly with only a client-credentials token (no
`x-user-id-token`) gets a 401 unless its client id is in `M2MClientIDs`.
Before rolling this out, list every direct
service-to-service caller of `GET /projects/{id}`, `GET /cases/{id}`,
`POST /projects/search`, `POST /cases/search` and `POST /search` and add the
ones that should have unconditional access. A caller that reaches entity-service
*through* another service is identified by that other service's client id, not
its own.

The product-consumption provisioning routes (`GET`/`POST
/projects/{id}/consumption/status`, `PATCH`/`POST /projects/{id}/consumption`) are
**internal callers only** (`internalOnly`), not project-scoped: the status carries the
project's client secret and HMAC secret keys and the update replaces them, so even a
member of the project must not read or change them. Their one caller is the
subscription service (`choreo-subscription-on-project-create`), whose client id must
be in `M2M_CLIENT_IDS`; customers reach provisioning only through it (customer
portal backend → subscription service). They are registered on both data sources.

**Not yet wired**: every other project/case-adjacent read (comments,
time cards, attachments, conversations, change requests,
call requests, catalogs, instances, etc.) still does no per-caller scoping --
the auth middleware validates tokens on every route, but only the operations
above actually call `AccessService`. Extending it further is follow-up work,
not done in this pass.

**Exception, added later**: `POST /escalations` / `POST /cases/{id}/escalations`
(`EscalationService.CreateEscalation`, Postgres data source) DOES call
`AccessService.ResolveScope` and authorizes `caseId` through
`CaseRepository.GetCaseByID` before mutating anything -- an out-of-scope
case is a `NotFoundError`, same convention as the by-id reads above. This was
wired in specifically because CreateEscalation MUTATES a case (escalate/
de-escalate) and returns its details, unlike the read endpoints still listed
above as not-yet-wired. Every OTHER case mutation (`UpdateCase`, `AddCaseTag`,
`AcknowledgeCase`, `CreateCaseComment`, ...) remains unscoped -- this is a
narrow, deliberately inconsistent fix for one endpoint under active review,
not a decision that case mutations are scoped now.

## Project list counts on `POST /search`

The customer portal's project list (the table behind "View more", and the project results of its search box) shows **Action Required**, **Outstanding** and **Active Chats** for each project. On the Postgres
data source they used to be hard-coded to 0 (`activeChatsCount` / `actionRequiredCount` / `outstandingCount`
on `GlobalSearchProject`, left as a TODO), so every project read 0 in all three (digiops-cs#3373).

`globalService.fillProjectActivityCounts` now fills them for the page of projects a search returns, from
`GlobalSearchRepository.ProjectActivityCounts`: three grouped queries for the whole page (not three per
project), run concurrently, through `Scoped` with the caller's identity (the same scope the search itself
used). They are the numbers the project's own dashboard shows, from the same state groupings, so the two
cannot drift:

| Count | Made of | States (the project stats constants, passed in) |
|---|---|---|
| Outstanding | cases, service requests, engagements, security report analyses + change requests | cases: every state **but `CLOSED`**, an item with no state of its own type left out (`caseStateClosed`; the dashboard tile's rule, `projectCaseStatsService`; see "Cards count what their lists show"); change requests `crOutstandingStatesFor(scope)` (a customer's Authorize counts, and so does a staff user's on the customer portal; staff anywhere else do not) |
| Action Required | the same items waiting on the customer | `caseStatsActionRequiredStates` (Awaiting Info, Solution Proposed); change requests Customer Approval, Customer Review |
| Active Chats | conversations | `conversationActiveStates` (OPEN, ACTIVE) |

- **Outstanding is "not closed", not "in an open state".** A state added to the enum is outstanding without
  being listed anywhere. It counts only an item that has a state **of its own type** (below), the same
  definition as the dashboard's Outstanding tile (`GET /projects/{id}/stats/cases`). Until digiops-cs#3390 this
  line said the opposite (a state-less item counted, to match the tile, which then read higher than the list
  behind it); the tile, the dashboard chart, the Support card and this list now all leave it out.
- **Announcements are not counted**, as on the dashboard (its tiles combine case, service request,
  engagement and security report analysis only).
- **Change requests apply the customer visibility rule** (`CRVisibility.andClause`, see "Customer visibility
  and the cutover"): a customer's row counts only the change requests they may see, exactly as the stat
  cards do. `NewGlobalSearchRepository` therefore takes the `CRVisibility` like `NewProjectStatsRepository`
  does, wired in `routes.go`. The new query touches `change_request`, so it also has to pass
  `TestChangeRequestVisibilityLint_*`.
- **A failed count never fails the search.** The service logs a warning and leaves the three at 0: the list is
  the portal's way into a project. That makes a failure look like a real zero, so look for the
  `global search: project counts degraded to zero` warning before trusting a column of zeros.
- **Not narrowed by the caller's role.** The dashboard also drops a type the user's role cannot use
  (`hasSR`, `hasCR`, ...), which is not known per project here, so a user without access to a type still has
  its items in the list's totals.
- **Cost, and the narrowing for callers on many projects.** Only the customer portal calls `POST /search` (the
  CSM portal does not), so staff are unaffected, and the queries are over the page's projects only. Measured on
  a staging-like copy (409k work items) as the non-superuser application role: staff, a page of 50 of the
  heaviest projects ~31 ms; a customer on 3-4 projects 10-75 ms. Every row-level-security policy re-parses
  `app.viewer_project_ids` (the viewer's whole project list) into a `uuid[]` for each row it checks, so the cost
  per item grows with the length of that list: a synthetic customer registered on the 50 heaviest projects took
  ~300-360 ms for a page of 10, ~350-380 ms for 25 and ~430-470 ms for 50 when nothing was done about it.
  `ProjectActivityCounts` therefore serves a **non-staff caller registered on more than 10 projects
  (`projectActivityChunkSize`) in chunks of 10 projects, each in its own `Scoped` transaction whose
  `app.viewer_project_ids` is first narrowed to the chunk** (`narrowViewerProjectIDsSQL`). Same customer after:
  page of 10 ~115 ms, 25 ~160 ms, 50 ~240 ms. Everyone else (staff, a customer on 10 projects or fewer) takes
  the single-statement path exactly as before.
  **This does not weaken row-level security**, and the tests are built to prove it rather than assume it:
  the narrowing is an *intersection computed in the database* with the list `Scoped` established one statement
  earlier in the same transaction (from `project_contact`, `REGISTERED`), so it can only remove projects from
  what the policies let through, never add one, and nothing caller-supplied is trusted as membership
  (`scope.ProjectIDs` only decides whether narrowing is worth doing); it is `set_config(..., true)`, so it
  reverts at commit and cannot reach another statement on the connection; policies, `Scoped`, `runSearch` and
  every other repository are untouched; an internal caller's list is `{}` and is never narrowed. For the rows
  the query asks for, the result is identical to the un-narrowed one (checked against the dashboard's own
  repositories for all 50 projects: 0 mismatches). Mutation-checked: making the narrowing widen, or making it
  session-level, each fails `TestProjectActivityCountsIntegration`.
- **The list's CSV/PDF export** used to read `POST /projects/search`, whose response has no
  `actionRequiredCount` / `outstandingCount` / `activeChatsCount` (the customer portal backend maps only
  `activeCasesCount`), so every exported row said 0. `fetchAllProjectsForExport` (customer portal webapp,
  `projectsExport.ts`) now reads `POST /search` (projects only), the request the Projects tables themselves use,
  for the user's, the partner's and the Projects-page exports alike. The status column keeps its old format
  (`Open`, `Read Only`, `Pending Notified`): `POST /search` returns the raw lowercase value, the endpoint the
  export used to read title-cased it, so the export does the same. **Still on `POST /projects/search`**: the
  home page's project card grid and `ProjectListTable`, which `ProjectHub` shows only for a non-partner user with
  one project or whose projects are all suspended (everyone else gets `UserGlobalSearch` / `PartnerGlobalSearch`,
  which read `POST /search`), so they still show their placeholder / 0; a separate, rarely reached gap.
- **A request that runs out of time during the counts fails**, like the search itself would, instead of
  answering 200 with zeros (`fillProjectActivityCounts` returns the context's error; only a lookup failure that
  is not the request ending degrades to zero).
- Tests: `TestGlobalSearch_*Count*` (service: the states handed over, per caller, not asked for a cases-only
  search, a failure leaves the list intact, a request that ends during the lookup fails), `TestProjectActivityCountsIntegration` (real Postgres, run as the
  non-superuser application role and as a superuser; `CASE_STATS_TEST_DSN`: staff and customer callers,
  strict and legacy change request visibility, announcements excluded, an item with no state of its own type (none at all, or an engagement's row under a CASE) left out,
  another customer's project, the search's own ids keying the result, and a partner on 12 projects: chunked and
  narrowed gives the same numbers as un-narrowed, a project they are not a member of stays at zero even inside a
  chunk of members, and the narrowed list does not outlive the call on a reused connection). The webapp's export:
  `projectsExport.test.ts`.

## Cards count what their lists show (digiops-cs#3390)

The customer portal's dashboard and Support cards (Outstanding, Closed (Last 30d), Active Chats) each link to a
list and a customer compares the two. They are built from different code (the stats repositories for the card,
`SearchCases` / `SearchConversations` with the filters the portal sends for the list), and on a Managed Cloud
project of the dev database (Customer 3 Project) they disagreed three ways: Outstanding 602 against 578, Closed
(Last 30d) 30 against 23, Active Chats 0 against 281.

- **State of its own type: `caseLikeOwnStateColumn`.** A list filtered by state matches each type in its own
  extension table (`caseLikeStateLookupTables`), while `caseLikeStateColumn` COALESCEs the five tables. Synced data
  has work items the two read differently: 830 of 11,977 `CASE` rows have a state in no extension table at all, 63 are typed
  `CASE` with a state only in another type's table (on dev, the 24 behind the 602 / 578 gap: 21 and 3). Neither shows in
  any list filtered by state, so every count a card shows reads the state through `caseLikeOwnStateColumn`:
  `StateSeverityCounts`, `StateEngagementTypeCounts`, `ResolvedBuckets` (`projectCaseStatsRepo`), `OutstandingCounts`
  (`GET /projects/{id}/stats`' per-type counts) and `ProjectActivityCounts` (the project list). Such a row comes back
  with an empty `State`; `projectCaseStatsService` keeps it in `totalCount` and leaves it out of
  `activeCount` / `outstandingCount` (`State != "" && != CLOSED`), so the dashboard's Outstanding card, its
  Outstanding Support Cases chart (which has always skipped it: no severity) and the list agree. Not changed:
  `ClosedByCreatedWindow` (a change-rate figure with no list) and `SLAStatusInputs`.
- **`closedOn` filter reads the extension table of the item's own type.** `buildCaseSearchWhere` used to match
  `"case".closed_on` only, so the Closed (Last 30d) list never found a closed service request or engagement although
  the card (`ResolvedBuckets`) counts them. Both now use `caseLikeOwnClosedOnColumn` (the closure time of the table
  of `wi.type`, like `caseLikeOwnStateColumn`), so a CASE-typed item whose only extension row is an engagement's does
  not match on the engagement's date. `GetCaseByID` keeps `caseLikeClosedOnColumn` (it shows whatever closure time
  the item has). `resolvedOn`
  is still `"case".resolved_on` only (nothing links a card to it). Same plan cost as before on the staging-like copy
  (the extension joins were already in the query): 55-69 ms for the heaviest project's closed-in-30-days count,
  either way.
- **Change requests for staff on the customer portal.** `crOutstandingStatesFor` counts Authorize as outstanding for
  a customer only, but the customer portal's change request list shows Authorize to a staff user as well, so a staff
  account saw 7 on the Outstanding card and 16 in the list. `AccessScope.ViaCustomerPortal` (set in `ResolveScope` for
  the customer portal backend's client id, whoever the user is; the data scope is unchanged) makes the card count
  Authorize for staff on that path too. Staff on the CSM portal, and machine clients, keep the ServiceNow grouping.
  Without `CUSTOMER_PORTAL_BACKEND_CLIENT_ID` configured the flag is never set (no change). Tests:
  `TestAccessService_ResolveScope_ViaCustomerPortal`,
  `TestProjectChangeRequestStats_AuthorizeIsOutstandingForStaffOnTheCustomerPortal`.
- **Test:** `TestCardsAgreeWithTheirListsIntegration` (real Postgres, `CASE_STATS_TEST_DSN`) seeds the three kinds of
  row and asserts card = list for case, service request and engagement; against the old code it fails on all three.
  `TestGetProjectCaseStats_RowsWithoutAStateAreNotOutstanding` is the service half.
- **Active Chats** is the customer portal backend's: it read the Active count by ServiceNow's numeric id out of a
  state breakdown whose ids are raw enum labels on this data source, so the card was absent/0 (see
  `apps/customer-portal/backend-v2/CLAUDE.md`). entity-service's `activeCount` here is Open + Active; the portal
  card and its list use the Active state alone.
- **Resolved via Chat (Last 30d) is really 30 days.** A conversation has no resolved-on column, so "resolved in the
  last 30 days" is state `RESOLVED` and `work_item.updated_on` within 30 days (a resolved chat is rarely touched
  again). The card is `ProjectConversationStatsResponse.ResolvedPastThirtyDays` (`ResolvedConversationsPastThirtyDays`,
  Postgres only; a pointer, absent on ServiceNow and on older builds, where the portal backend falls back to the
  Resolved entry of `stateCount`, which has no period). The list is `SearchConversations` with
  `filters.startUpdatedDate` / `endUpdatedDate` (inclusive; an end before the start is a 400; the ServiceNow-backed
  search does not forward them). The customer portal's list sends only the start. Test:
  `TestConversationResolvedWindowIntegration`.
- **Deploy:** entity-service first (card counts, the closed-date filter, the 30-day figure and filter), then the
  customer portal backend (Active Chats, Resolved via Chat), then the webapp (the list's window). Entity-service
  rejects unknown request fields, so the backend must not go out before it. No migration.

## Call requests and the service-request catalog (migrations 000067-000072)

Six tables landed together (`customer_call`, `sr_category`, `catalog_item`,
`catalog_item_category`, `catalog_variable`, `sr_category_routing_rule`) and
each backs a previously ServiceNow-only feature. Both feature groups' routes
are now registered for **both** data sources (`callRequestRepo`/`catalogRepo`
in `routes.go`, same wiring shape as every other dual-source entity).

**Verification status**: the six tables exist in staging with exactly the
migrations' columns/types/enum labels, but are all **empty (0 rows)** -- so
the assumptions marked ASSUMPTION below could not be checked against real
synced rows. What *was* verified against staging: every read path executes
without error on real data (real cases, projects, deployed products), both
write statements `PREPARE` cleanly against the real schema (no write was made),
and the catalog matching logic was run with the real repository code on real
deployed products using session-local `TEMP` tables shadowing the empty ones.
The rest (create/update semantics, edge cases) was proven on a throwaway local
Postgres built from all 72 migrations.

**A data finding that changed the design**: `product.unit` is NULL for
**every** product in staging (17/17) and 214 deployed products have no
`product_id`, so a strict `rule.product_unit = product.unit` could never match
any rule that names a unit -- the catalog would always be empty. Unit matching
is therefore fail-open: it is only compared when both sides are known. Classification
(`deployed_product.product_category`, populated for ~88% of rows) stays strict:
a deployed product with no category only matches rules with no classification
requirement. TODO: make unit strict again once `product.unit` is populated.

### Call requests (`customer_call`) -- `call_request_repo.go`/`call_request_service.go`

**Per-caller scoping is enforced by Postgres row-level security, not by Go.**
Migration 0143 puts `FORCE ROW LEVEL SECURITY` on `customer_call`: a row is
visible to an internal caller, or to a caller who is a registered member of its
parent case's project (`is_project_member(work_item.project_id)`), so a call with
no parent case is visible to internal callers only. Both searches therefore apply
no project filter of their own, and any filter below is ANDed on top of what RLS
allows -- a filter can narrow a caller's view, never widen it. Call requests are
still not one of the operations `AccessService` is wired into (see that
section's "Not yet wired" list), and the `x-user-id-token` is read only to
attribute writes (`created_by`/`updated_by`, `opened_by_id`).

All four `CallRequestService` methods are implemented. `state` maps to
`customer_call_state_enum` by upper/lower-casing (all eight labels match
`domain.CallRequestStateType` exactly -- `CANCELED` both sides, no spelling
drift; `TestCallRequestStatesMatchMigration` diffs them against the real
migration file). Timestamps are RFC3339 UTC like the rest of the Postgres code.

- `case` ref <- `work_item` (LEFT JOIN: `customer_call.work_item_id` is
  nullable); `assignee` <- the `"user"` display name (falling back to email);
  `notes` <- `all_notes`; `meetingLink` <- `call_link`;
  `scheduleTime` <- `scheduled_on`; `durationMin` <- `duration` (INTERVAL).
- `preferredTimes` <- `final_times` (JSONB). Checked against 393 synced staging
  rows: the shape is an array of **objects**, `{"time": "...", "index": 0}`
  (sometimes with extra `state`/`datetime`/`user` keys), not strings, and the
  times come in two spellings (`MM/DD/YYYY HH:MM:SS` 324, `YYYY-MM-DD
  HH:MM:SS` 168), both UTC (`scheduled_on` equals the first time as a UTC
  instant). `decodeFinalTimes` reads objects ordered by `index` and, for rows
  this service wrote, plain strings; it returns RFC3339 UTC and **skips** any
  element that is not a time -- six synced "times" are actually ServiceNow
  script error text (`Error: Missing parameters (localTime or timezone).`).
  Note this service *writes* a plain string array, so one column holds two
  shapes; the reader handles both, but whether the sync reads written rows back
  is unknown.
- **ASSUMPTION**: `actualDurationMin` <- `actual_call_duration` (free VARCHAR),
  parsed as a whole number of minutes (what this service writes); any other
  format reads as `nil`.
- **ASSUMPTION**: create -> state `pending_on_wso2` (the customer raised it,
  WSO2 must schedule). `PATCH`'s `assignee` is interpreted as an **email**
  (resolved via `GetUserByEmail`).
- `callRequestStates` in project metadata uses the lowercase domain ids
  (`pending_on_wso2`) with display labels -- the vocabulary these endpoints
  accept -- unlike the other metadata choice lists, which still use the raw
  UPPER_SNAKE enum labels (see the metadata section above; not yet aligned
  with each list's own API vocabulary).
- Search-all's `assignedUserIds` and `assignmentTeamIds` both describe the
  **parent case**, as the csm-portal contract says, and the dashboards'
  "My Call Requests" / "Calls To Attend" widgets depend on that:
  `assignedUserIds` matches `work_item.assigned_to_id` (OR'd with the call's
  own `customer_call.assigned_to_id`, which is only set once an engineer
  schedules the call -- matching only that column left every
  `pending_on_wso2` call out of "My Call Requests", digiops-cs#3314);
  `assignmentTeamIds` matches the case's account CRE team
  (`account.cre_team_id`, the same path the case search's `creTeam` filter and
  `BeTeam.creGroupId` use). It used to be rejected with a 400 on the belief
  that nothing held a case's team, which made "Calls To Attend" fail to load
  on every dashboard. `work_item.assignment_group_id` is deliberately not
  used: it is unpopulated on synced cases (`assignedTeam` reads back null). A
  call with no parent case, or whose account has no CRE team, never matches a
  team filter.
  `call_request_search_all_integration_test.go` (real Postgres, skipped without
  `CALL_REQUEST_TEST_DSN`; needs a non-superuser, non-BYPASSRLS login, which it
  checks) pins both filters for an internal caller and for a customer
  registered on one project.
  `caseStates`/`excludeCaseStates` reuse `caseLikeStateColumn`/`caseLikeJoins`
  so they work for every case-like type.
- **Not done, deliberately (same "don't guess" rule as `CreateCase`)**:
  `number` is left NULL on create (no default, no sequence, no confirmed
  format -- returned as `""`); `cancellationReason` is **rejected with a 400**
  rather than accepted-and-dropped (no column: `reason` is the request's own
  reason -- note the customer portal passes it through, so cancelling *with* a
  reason fails on this data source until a column exists); `closed_on`/`closed_by_id`
  are never set (which states count as "closed" is unspecified); state
  transitions aren't validated against the current state, with one exception.
- **"Mark as completed" (digiops-cs#3350)** is `PATCH state: concluded` with no
  notes, one click in the CSM portal. The "notes is required when state is
  concluded" rule was dropped for it (in `callRequestService` and in
  `snCallRequestService`, whose local validation also runs for the dual-write
  mirror, so keeping it there would fail every such mirror before ServiceNow saw
  it). What replaces it, in `callRequestRepo.UpdateCallRequest`, on the Postgres
  data source:
  - **Staff only.** A conclude with no (or blank) notes from anyone but an
    internal (`Unrestricted`) caller is a `ForbiddenError` (403), answered before
    any lookup. This matters: the customer portal's backend forwards whatever
    state key it is given (key 8 is `concluded`), cannot send notes, and RLS lets
    a project member update their own project's calls, so the notes rule had been
    the only thing stopping a customer from concluding a call.
  - **Only from `scheduled` or `notes_pending`**, enforced in the UPDATE's own
    WHERE clause (atomic with the write); anything else (pending, rejected,
    canceled, already concluded, NULL) is a `ConflictError` (409) naming the
    current state. If the call became completable between the UPDATE and the
    lookup the 409 says it changed and to retry; a failed lookup is an error, not
    a 404.
  - **Blank notes are none**: never written, so completing a call cannot erase the
    notes it already has. Concluding WITH notes ("Send call notes") is not guarded.
  - **The pure ServiceNow data source has neither the staff-only rule nor the state
    guard** -- it forwards to ServiceNow, which applies its own rules. Whether
    ServiceNow accepts a notes-less conclude is its decision; under dual-write the
    Postgres change commits first and a refused mirror is only recorded in
    `sn_writeback_failures`, so check that table after rolling this out.

### Service-request catalog -- `catalog_repo.go`/`catalog_service.go`

- **ASSUMPTION**: a "catalog" is an `sr_category` row (it's the only
  catalog-level entity with a UUID and a name; ServiceNow's `sc_catalog` level
  was collapsed into the plain `sr_category.catalog` enum), its items linked
  through `catalog_item_category`.
- Availability for a deployed product: a `sr_category_routing_rule` matches when
  `rule.product_unit = product.unit` and `rule.classification =
  deployed_product.product_category` (same label sets but distinct enum types,
  hence `::TEXT` casts). **ASSUMPTION**: a NULL on the rule side is a wildcard
  ("any"). A NULL unit on the deployed-product side does not exclude a rule
  (see the data finding above); a NULL classification only matches rules that
  don't specify one. Only active categories with at least one available item are returned;
  an unknown deployed product is a 404.
- `GetCatalogItemVariables` 404s unless the item is linked to that catalog.
  `catalog_variable`'s `read_only`/`hidden`/`reference_table`/`max_length`/
  `validation_name`/`validation_regex`/`validation_message` columns and the
  sibling `catalog_variable_choice` table (migration 0125) back
  `readOnly`/`hidden`/`maxLength`/`referenceTable`/`validation`/`choices` on
  this data source now -- a NULL `read_only`/`hidden` reads as `false`, and
  `Choices` is only set when the variable has at least one `is_inactive IS NOT
  TRUE` choice row (an inactive choice is excluded entirely, not flagged). This
  data is kept current by a separate sync service, not written here. A NULL
  `is_active` counts as active. Under `postgres-servicenow-dual-write`, this
  one endpoint reads Postgres directly (unlike `SearchCatalogs`, which still
  falls back to ServiceNow -- see `catalogService.snMirror`'s own doc comment).

## Case search `stateEntered` / `stateEnteredOn`: cases that entered a state in a window

"Cases moved to Waiting on WSO2 today" is not "cases in Waiting on WSO2 now": a case that moved there
this morning may have left again, and one that has been there for a week did not move today. The
case search's `stateEntered` (`in`, case states) and `stateEnteredOn` (`gte` / `lte`, `createdOn`'s
date forms and relative placeholders) answer the first: `buildCaseSearchWhere` adds `EXISTS` over
`work_item_activity` (`field_name = 'state'`, `LOWER(new_value)` one of the states' display labels,
`created_on` in the window), so the search, count, aggregate and volume trend all see it.

- **Values:** the history records a state under its display label (`caseStateDisplayLabel`,
  "Waiting on WSO2"), so `ParseCaseFieldFilters` turns each state into its label, lower-cased, in
  `ParsedCaseFilters.EnteredStateLabels`, and the query compares lower-cased, in case a sync writes
  another letter case. An unknown state is a 400.
- **Meaning:** whatever the case's state is now, and once per case however many times it entered
  (`EXISTS`). Add `state in` for "entered today and still there".
- **Rules:** `stateEnteredOn` needs `stateEntered`; a `lte` before its `gte` is refused; both are top
  level only (`rejectUnsupportedOrGroupFields`). `snCaseService` (the legacy data source) refuses both
  (search and aggregate) before any call: it keeps no history, and dropping them would widen the result.
- **Coverage:** only what was logged, so a period reaching further back undercounts.
  - The history starts when the portal began logging (2026-10-11). Whether csm-sync-service copies
    changes made in the legacy data source into this table is not known here.
  - `caseService.UpdateCase` logs every state change made through the portal, including the automatic
    moves to Waiting on WSO2 on a customer's reply or attachment, best effort: a failed write is
    logged and dropped, and `recordFieldChangeActivity` skips the row when no actor email is resolved.
  - Case creation logs no state row, so `stateEntered in [open]` matches only cases moved back to
    Open, never one created and left there. The AI catalogue treats "moved to Open" as not expressible.
- **Cost:** `idx_work_item_activity_state_entered` (migration 0283, partial on `field_name = 'state'`,
  keyed `LOWER(new_value), created_on`) serves the predicate. Without it the planner seq-scanned the whole
  table: on 100k cases and 1.5M activity rows, "moved to Waiting on WSO2 today" went from ~100 ms to
  2-3 ms, and "this month" takes ~25 ms. There is no `updated_on` pre-filter, because it is not confirmed
  that every writer bumps `updated_on` with the state.

Tests: `service/case_state_entered_filter_test.go` (parsing, refusals, the legacy data source's
refusal) and `repository/case_state_entered_integration_test.go` (`CASE_STATS_TEST_DSN`, run locally:
no CI workflow runs the entity-service Go tests; left again, entered twice, yesterday, an upper-case
label, a non-state row and a change out of the state, created in the state with no history row, window
edges, the aggregate, and a customer caller inside and outside the case's project, since
`work_item_activity` has forced row-level security).

## Case search `countOnly`, and the projectOnboardingStatus `in` filter's exclusion-list rewrite

Reported as a dashboard-performance finding, measured against a real load test and the perf
database: the dashboard loads its widgets one at a time
(`WIDGET_FETCH_CONCURRENCY_LIMIT = 1`, `csm-portal/webapp`'s `widgetFetchConcurrency.ts`), so the
page time is the sum of every widget's own `POST /cases/search`, and a count or pie/bar widget's
request was 46.5% of the dashboard's database time in that test (51% of it the `COUNT(*)`, 49%
the page query) -- for a response whose only use is `total`.

**`countOnly`** (`SearchCasesRequest.CountOnly`, `entity.go`) is the mirror image of the existing
`SkipTotal`: `true` runs only the `COUNT(*)` query and returns `Cases` as an empty, non-nil slice
(never `nil` -- `cases: []`, not `cases: null`, on the wire) without ever building or sending the
page query at all. Rejected together with `SkipTotal` (`caseService.SearchCases`,
`&apierror.ValidationError`) -- there would be nothing left for either flag to skip. Implemented
in `caseRepo.SearchCases` as the exact mirror of the existing `if req.SkipTotal { ... } else {
eg.Go(...) }` shape, just applied to the page-query goroutine instead of the count one, and
returning before `dataQuery` is even built. Postgres data source only, cases only -- unlike
`SkipTotal`, no other search request type declares it, since no other entity's dashboard widgets
needed this (see `TestSearchCasesRequestDeclaresCountOnly`, the cases-only sibling of
`TestSearchRequestsDeclareSkipTotal`).

`apps/csm-portal/webapp`'s `useWidgetData`/`useWidgetPieData` send it for a `shape: "count"`
widget or a pie/bar slice query, through `postCountingOnly` (`api/backend/postCountingOnly.ts`,
the mirror of the existing `postSkippingTotal.ts`: sets the flag, falls back to the plain search
and latches it off for the session on a 400, so a portal deployed ahead of its entity service
doesn't strand every count/pie widget) -- gated on `config.searchEndpoint === "/cases/search" &&
!config.buildSearchRequestBody`, since `countOnly` is a case-search-only field and a resourceType
with its own diverging request shape (`case_feedback`'s flat `page`/`pageSize` contract) was
never designed against it. `apps/csm-portal/backend` needed no change at all: its case-search
handler forwards the request body as raw, untyped `[]byte` (see "Adding a new entity" above for
why that's the established shape here), so an unknown-to-it field like `countOnly` rides through
exactly as `skipTotal` always has.

**The `projectOnboardingStatus` `in` filter is rewritten as an exclusion-list id lookup**, the
same technique `caseLikeStateLookupClause` already uses for the `state` filter (see "Case search
filters on the Postgres data source" below) -- but only for `in`, and only after revisiting that
section's own earlier reasoning for why the state-filter technique wasn't applied here too. That
reasoning held a general `in` filter is usually highly selective (a couple of statuses out of the
full set), so building an id array to check membership against costs more than the simple
indexed join this already was. **Every real dashboard widget's own `in` list is the opposite
shape**: "every project except the in-progress ones" (6 of the 7 statuses), matching ~1,950 of
~1,966 measured projects -- selective in reverse. Checking that per case row via the
already-joined `p.onboarding_status` column (`caseSearchJoins`'s `LEFT JOIN project p`) keeps
that join alive for every row even in a `COUNT(*)`-only query that reads no other column of `p`;
replayed Query Store text measured the project lookup alone at ~10,200 of a widget's
21,000-55,000 total data pages. The filter is now `wi.project_id IS NOT NULL AND NOT EXISTS
(SELECT 1 FROM project excluded WHERE excluded.id = wi.project_id AND (excluded.onboarding_status
IS NULL OR excluded.onboarding_status <> ALL($n::text[]::onboarding_status_enum[])))` -- same NULL
semantics as before (a project with no status, or a case with no project, never matches `in`), but
with no WHERE-clause reference to the `p` alias left for this filter at all, which is what lets the
planner drop the dead `LEFT JOIN project` from a `COUNT(*)`-only query entirely. It was first
written as `wi.project_id <> ALL(ARRAY(SELECT id FROM project WHERE ...))`; that form compares
every case row with every excluded id (no index, no hash), which is cheap for the six-status widget
list (about a dozen excluded projects) but not when only one or two statuses are selected and the
exclusion list holds ~1,950 ids: measured on a production-size copy at 93-105 ms against 12 ms for
the `NOT EXISTS` probe on `project`'s primary key, with identical counts for every single status and
for the six-status set (where both take ~12 ms). Same problem as the state filter's `notIn`
(digiops-cs #3459). The `notIn` branch is deliberately left as the
plain join check: it already satisfies the no-project/no-status cases via its own `OR`, nothing
marks it as a measured bottleneck the way `in` was, and the equivalent rewrite would need its own
extra `OR wi.project_id IS NULL` term to keep that behaviour -- not worth the added risk without
a measured case for it. `TestSearchCasesIntegration_ProjectOnboardingStatusInMatchesLegacyJoinForm`
checks the rewrite against a raw, independently-written query using the original join form, run
directly against the live schema, rather than against the (now-rewritten) repository code.

**Confirmed directly against the perf database** (the one real environment with
production-volume data, `EXPLAIN (ANALYZE, BUFFERS)` as an internal caller, the six-status widget
filter against real `OPEN` cases): both forms return the identical total (1,774), and the
rewritten form reads 177,746 buffers in 138ms against the original join form's 382,947 buffers in
206ms for this one query -- a 54% reduction in buffers read, matching the mechanism predicted
above exactly: the rewritten plan's `project` access is a single `Seq Scan` InitPlan computing the
12-row excluded-id array once, with no further per-row access to `project` at all, where the
original plan's `Merge Join` touched it once per matching `work_item` row.

## Case search filters on the Postgres data source

`caseRepo.SearchCases` implements `tag`, `projectOnboardingStatus` (in/notIn),
`taskSLABusinessElapsedPercent` (gte/lte), `escalationLevel`, `escalation`
(isEmpty/isNotEmpty), `parentId` (eq), `product`, `creTeam`/`sreTeam` (in), and
`anyOf`. The rest of the ServiceNow-shaped filters are still rejected with a 400
by `caseService.SearchCases` (`projectType`, `slaBreached`,
`accountEscalationActive`, ...) because dropping one would silently widen the
result set.

- **`product` (in)** was rejected outright even though `SearchCases`'s own
  joins already carry `prod` (the deployed product's catalog row, used for
  every result's `ProductName`) -- found alongside `creTeam`/`sreTeam` below
  by proactively auditing `caseService.SearchCases`'s remaining rejections
  for real backing columns rather than waiting for another live report.
  Matches on `prod.name = ANY(...)`, an exact match against the same value
  already selected into each row.
- **`creTeam`/`sreTeam` (in)** were rejected the same way, but `SearchCases`
  had no `account`/`"group"` join to filter on at all -- only `GetCaseByID`
  had it (`account a` -> `"group" cre`/`"group" sre` via
  `a.cre_team_id`/`a.sre_team_id`). Added the identical joins to
  `SearchCases` and matched on `cre.id`/`sre.id = ANY(...)`. **Still blocked
  on data, not schema, the same caveat as before this fix**: staging's
  `group` table was empty as of the investigation that first found this (the
  sync has no job for the full group source), so every group FK is NULL --
  confirm `group` is actually populated in the target environment before
  expecting this filter to return anything.

- **`parentId eq`** was accepted by `ParseCaseFieldFilters` (the customer/CSM
  portals' "Linked Items" tab sends it to find a case's child cases) but
  unconditionally rejected by `caseService.SearchCases` with "not supported
  by this data source", even though nothing about it is actually
  ServiceNow-specific: `work_item.parent_id` (migration 0039) is the exact
  same generic self-reference `GetCaseByID`'s own `ParentCase` already reads
  in the other direction. Fixed with a plain `wi.parent_id = $N::uuid`
  predicate in `SearchCases`'s `WHERE` clause — not routed through the
  shared `caseFieldPredicates` (top-level + `anyOf` branches), since
  `rejectUnsupportedOrGroupFields` already refuses `parentId` inside an
  `anyOf` branch unconditionally (a pre-existing, unrelated rule, left as
  is), so it only ever needs to apply at the top level.

- **One builder for top-level fields and `anyOf` branches.** `caseFieldPredicates`
  (`case_field_predicates.go`) turns a `caseFieldSet` into SQL for type, project,
  deployment, assignee, state, severity, issue type, engagement type, work state,
  escalation level and tags. The top-level search and each `anyOf` branch both use
  it, so a fix in one cannot miss the other (the state bug below is what happens
  otherwise). Only the ServiceNow adapter used to parse `anyOf` into
  `Parsed.OrGroups`; `caseService.SearchCases` now does too and runs the same value
  validation (`validateCaseFieldValues`) on each branch. A branch is the AND of its
  fields, branches are OR'd, and the whole is ANDed with the top-level filters.
- **escalationLevel** matches `"case".current_escalation_level` ("0".."5" ->
  `EL0`..`EL5`; anything else is a 400), the value the case detail already shows.
  **escalation** matches `"case".is_escalated`. The `case_escalation` table is an
  event *history* (several rows per case) and often disagrees with the case's
  current level, so it is deliberately not used.
- **projectId notIn** filtered on `c.project_id`, but `"case"` has no such column
  (it is `work_item.project_id`), so every such search failed with "column
  c.project_id does not exist". Fixed, and a case with no project now satisfies
  notIn.
- **tag**: `EXISTS`/`NOT EXISTS` over `work_item_tag` joined to `tag`, names
  compared case-insensitively (as `AddCaseTag` looks tags up). `in` = carries any
  of the names; `notIn` = carries none (an untagged case satisfies it).

- **onboarding status**: matched against `project.onboarding_status` through the
  existing LEFT JOIN. The wire vocabulary is ServiceNow's ("Not-Applicable",
  "OnHold"), the enum's is `NOT_APPLICABLE`/`ON_HOLD`, so `onboardingStatusEnumLabels`
  normalizes (case, `-`, `_`, space ignored) and rejects unknown values -- an
  unknown value in a `notIn` would otherwise widen the result. A NULL status
  (or no project) never matches `in` but does match `notIn`.
- **SLA percent**: one `EXISTS` over `sla.business_elapsed_percentage`, so both
  bounds apply to the *same* SLA row. Any SLA row counts regardless of `stage`
  (the `domain.TaskSLAFilter` contract). Checked against staging: restricting to
  in-progress SLAs changed a 1,652-case result to 1,634, so the choice barely
  matters on real data.
- **Data caveats (staging, when checked)**: one case has `current_escalation_level`
  EL4 but `is_escalated` false, so "escalated at level 4" returns 0 although a
  level-4 case exists. Also 6,833 of 8,055 `CASE` work items
  have a NULL `project_id` (mostly 2023-2024 cases; `deployment` doesn't carry
  the project either), so project-based filters only ever see the remaining
  ~15% -- a sync gap, not a query bug. `work_item_tag` now exists in staging but
  held only 107 links (30 on cases) against 2,624 tags, so tag results are sparse
  until the label sync catches up.
- **`work_item.type` disagrees with the extension row** for some staging rows:
  41 `CASE` work items carry an `announcement` row (all `OPEN`) and 1 carries a
  `service_request` row; 156 `CASE` and 39 `SERVICE_REQUEST` work items have no
  extension row at all, so they have no state and never match a state filter.
  Search selects by `work_item.type` and reads the state from whichever extension
  row exists, so those 41 count as `case` + `open`. Writes follow the row that exists
  too (`readCaseLikeType`; see "A write picks its extension table from the row that
  exists" under the type transfer), so such a ticket can be updated, not only read.

### The state filter is a targeted id lookup, not the five-table COALESCE, for `in`/`notIn`

`caseLikeStateColumn`'s five-way `COALESCE` across every case-like extension
table can never be served by an index -- it's a runtime expression, not a
column -- and real production-volume testing confirmed it costs the most
database time of any query this service runs, by far: every row
`caseSearchJoins` admits has to be joined to all five extension tables before
the `COALESCE` can even be evaluated, for every `state` filter on every case
search. `caseLikeStateLookupClause` (`case_field_predicates.go`) replaces the
`WHERE` predicate for both the `state` (`in`) and `ExcludeStates` (`notIn`)
filters with a `wi.id = ANY(ARRAY(SELECT id FROM <type-table> WHERE state ...
UNION ALL ...))` lookup (an anti-join, `NOT EXISTS (SELECT 1 FROM (<the same
UNION ALL>) excluded WHERE excluded.id = wi.id)`, for `notIn`), scoped to exactly
the type(s) the request's own `type` filter already named -- every dashboard
widget's case search is, in practice, a `{type}` filter alongside a `{state}`
filter, so this lets the planner use that type's own existing state index
(e.g. `idx_case_state`) and skip the other four extension-table joins
entirely, instead of joining everything and filtering after. Falls back to
checking every case-like type (same coverage as the `COALESCE` it replaces)
whenever the request names no type of its own -- the `DefaultTypes` case, and
any `anyOf` branch that doesn't narrow `type` itself. The `SELECT` list's own
display column still reads `caseLikeStateColumn` as before; only the
`WHERE`-clause matching changed.

**Wrapped in `ARRAY(...)` rather than used as a bare `wi.id [NOT ]IN (...)`
subquery.** Confirmed against real production-volume data that the `ARRAY`
form evaluates the `UNION ALL` exactly once (an upfront, independent
computation) and then probes `work_item`'s own primary key per element,
while a bare `IN`/`NOT IN` subquery here is prone to being planned as a join
against the subquery's result set instead -- which, combined with this
schema's row-level-security predicates layered onto every table, measured
meaningfully slower than the `ARRAY` form for the identical result.

**The negated form (`notIn`) is a `NOT EXISTS` anti-join, not
`wi.id <> ALL(ARRAY(...))`.** `<> ALL(array)` cannot be served by an index or
a hash: PostgreSQL compares every candidate row with every element of the
array, so its cost is rows × excluded ids. For "state notIn closed" the array
holds every closed case-like id (~115,000 on production-volume data); the
case search took tens of seconds, past the 10 s request timeout, and the case
list came back empty (digiops-cs #3459). `NOT EXISTS` over the same
`UNION ALL` is planned as a hash anti-join and checks each row once: measured
on production-size data at 27–70 ms against 5.5–32.5 s, with identical
results. ids are always non-`NULL` (each branch selects a primary key), so the
anti-join is an exact negation of `= ANY` here, with no three-valued-logic
subtlety to account for.

**Each enum-typed branch compares the state column, not `state::TEXT`.**
Casting the column hides it from its index (`idx_case_state`), so
`state::TEXT = ANY($n::text[])` was a sequential scan of `"case"` on every
state-filtered search. The bound list stays `text[]` and is turned into the
table's own enum by keeping only the labels that enum has
(`caseLikeEnumStateList`: `ARRAY(SELECT s FROM unnest(enum_range(NULL::case_state_enum))
s WHERE s::TEXT = ANY($n))`), so a label the enum does not know matches nothing,
as the text comparison did, instead of failing the query the way a direct
`$n::text[]::case_state_enum[]` cast would. Measured on a production-size copy
(129,440 cases): `{OPEN}` 10.3 ms seq scan → 0.4 ms index-only scan, `{CLOSED}`
13.6 → 5.6 ms, identical counts, unknown labels included. `engagement`,
`service_request` and `security_report_analysis` use the same form (they have no
state index today, so it changes nothing for them yet). The announcement branch
keeps the text comparison, which its `CLOSE`→`CLOSED` normalization needs.
`TestCaseLikeStateLookupUsesTheColumnNotACast` pins the shape.

**The `projectOnboardingStatus` `notIn` branch deliberately keeps filtering
through the `LEFT JOIN` to `p`; the `in` branch does not.** `in` is a
`NOT EXISTS` probe on `project`'s primary key (see "Case search `countOnly`, and
the projectOnboardingStatus `in` filter's exclusion-list rewrite" above). An
`ARRAY`-wrapped id lookup like the state filter's was measured against
production-volume data for this filter and brought no benefit: widgets select
nearly every status, so the array would hold almost every project id, and
checking per-row membership against it cost more than the indexed
nested-loop join. Revisit `notIn` only with a measurement showing a selective
shape that is slow.

**Known, accepted divergence**: a work_item row whose own `type` disagrees
with which extension table actually holds its data (see the bullet above --
confirmed live, and rare) is found by the old `COALESCE` regardless of its
declared type, since that approach blindly checks all five tables for every
row. This lookup trusts `wi.type` and only checks that type's own table, so
it diverges from the `COALESCE` both ways for such a row: an `in` filter
misses it whenever the request narrows `type` to something other than the
table the row's data actually lives in (the `COALESCE` would have matched
it there), and a `notIn` filter wrongly keeps it for the mirror-image reason
-- its declared type's own table has no row to find, so the lookup can never
see the state that should have excluded it, and the row passes the `notIn`
check when the old `COALESCE` would have excluded it. Deliberately not fixed
by always checking every table regardless of the request's own type filter
-- that would reproduce the exact cost this rewrite exists to avoid, to
compensate for a handful of rows a separate sync-side data-quality issue
produced, not something every case search should pay for indefinitely.

## Case search and aggregate: products, versions and projects (AI dashboards)

The CSM portal's generated dashboards filter and group cases by product, product version and project
(the backend turns the names the user wrote into what these match; its `CLAUDE.md`, "Custom dashboards",
has that side). Everything here is new to these fields, so no request that worked before changes.

- **`product` `in` / `notIn`.** `in` matches the deployed product's catalog name exactly (`prod.name`,
  every catalog row of that name). `notIn` (`ParsedCaseFilters.ExcludeProductNames`) keeps the cases
  whose product is none of them, a case without a deployed product included, as `projectId notIn` does.
  Neither is allowed in an `anyOf` branch. The ServiceNow data source has no exclusion and refuses
  `notIn` (`refuseSNProductFilters`) rather than drop it and count every product.
- **`productVersion` `in`** matches `product_version.version` exactly ("4.3.0"). A version is shared by
  many products, so it needs a product filter naming exactly one product in the same search
  (`checkProductVersionFilters`; only `product in` counts, a `notIn` names no product); never in an
  `anyOf` branch; refused by the ServiceNow data source.
- **`groupBy`** (`POST /cases/aggregate`, `caseAggregateColumns`): `product` (key and label the name,
  as the product filter takes it), `productVersion` (needs one product, as above) and `project` (key the
  project's id, as `projectId` takes it; label its name, else its key). A case without one is in no
  bucket. The ServiceNow data source refuses all three. Each bucket's count is the matching filter's
  total: the real-database tests (`case_product_aggregate_integration_test.go`,
  `case_product_version_integration_test.go`, `case_project_aggregate_integration_test.go`) check it
  bucket by bucket.
- `projectId` and `accountId` (`in` / `notIn`) are unchanged; the dashboards use them for projects and
  customers named by the user.
- **`region` `in` / `notIn`** (`ParsedCaseFilters.Regions` / `ExcludeRegions`) matches the case's account
  `region`, compared trimmed and lower-cased (`LOWER(TRIM(a.region))`), so "APAC", " apac " and "apac"
  are one region. `notIn` keeps the cases with no region or no account. Never in an `anyOf` branch;
  refused by the other data source. **`groupBy: region`** buckets on the same key (a blank region is in
  no bucket) and labels each bucket with the spelling most of its cases' accounts have
  (`caseAggregateLabels`, `mode()`), so the label is "APAC" even when one account wrote "apac"; the other
  data source refuses it. `case_region_integration_test.go` checks each bucket against its filter total.

## Announcement requests

`announcement_requests` (migration `0042`, `internal/domain/entity.go`'s
`AnnouncementRequest`, `internal/repository/announcement_request_repo.go`,
`internal/service/announcement_request_service.go`) is durable state for an
announcement that hasn't been published yet — `draft -> pending_approval ->
approved -> published`. Like `event_publish_failures`/`scheduled_task_run`, it has no
ServiceNow equivalent and is always backed by Postgres regardless of
`DATA_SOURCE`. It exists purely to let the CSM portal remember an
announcement is mid-flight while the real approval decision happens over
email, entirely outside this service — there is no approver role, no email
sending, and no preview-rendering component here. The dry-run case the
caller's own mechanism already creates (a real case in a test project) *is*
the preview the approver reviews; this service just records that one
happened (`dryRunCaseId`/`dryRunAt`/`dryRunBy`) and refuses `Submit` until it
has (see `AnnouncementRequestService.Submit`'s own doc comment) — submitting
for approval without one would send an approval request for content nobody
has actually seen rendered.

`audienceDefinition` is an opaque JSON blob (whichever shape the caller's own
create form builds) that this service never interprets, so a draft can be
re-opened and re-edited without re-deriving anything. `resolvedProjectIds` is
a *different* field: the actual resolved project id list, frozen by the
caller (with whatever exclusions it applies — see `AnnouncementHandler`'s
`injectExcludeProjectKeys` in `csm-portal-backend`) at the moment of
`Submit`, never re-resolved later. That's a deliberate choice: the frozen
snapshot is what the dry-run link and the approval email actually describe,
so `Publish` must send to exactly that list, not to whatever "all customer
projects" happens to resolve to by the time someone gets around to
publishing.

**Editing behaves differently depending on the row's current state — this is
the one piece of real business logic here, not just CRUD.** `Update` (backing
`PATCH /announcement-requests/{id}`) branches on the row's current state,
fetched fresh immediately before deciding what to do:
- `draft` → a plain field update, no state change.
- `pending_approval` → the same field update, but reverts to `draft` as one
  atomic side effect, clearing the frozen `resolvedProjectIds` snapshot and
  the dry-run record. The content is out for real review over email at this
  point, so a silent change under the reviewer isn't safe, and the old dry
  run no longer describes whatever's about to be re-submitted.
- `approved` → subject/description/`isSecurityAnnouncement` may still be
  updated in place with **no** state change and **no** audience change (an
  audience-change attempt here is rejected outright) — a human has already
  said yes over email, so this is a deliberate, explicitly-accepted
  trade-off: a post-approval edit is not re-verified against a fresh dry run
  before `Publish` sends whatever's currently there.
- `published` → rejected outright; nothing about a published request is
  editable through this entity again.

**Every state-transition write is atomically conditioned on the state (and,
for `Submit`, the dry-run precondition) it requires, inside the `UPDATE`'s
own `WHERE` clause — not just checked beforehand in the service layer.** A
service-layer "fetch current state, validate, then write" sequence is not
atomic against two concurrent transitions on the same row (e.g. one caller's
`Submit` racing another's `RecordDryRun`-clearing `RevertToDraft`); without
the state repeated in the `WHERE` clause itself, the slower writer would
silently apply its own stale-precondition write after the faster one already
moved the row on. Every mutating repository method (`Update`, `RecordDryRun`,
`Submit`, `Approve`, `RevertToDraft`, `MarkPublished`) follows this shape;
`announcementRequestRepo.onConflictOrNotFound` is what a 0-row `UPDATE ...
RETURNING` turns into — a `ConflictError` if the row still exists (the
precondition changed underneath the caller, a real race) or the propagated
`NotFoundError` if it doesn't (checked via one extra `Get`, only on this rare
path, so the common case stays a single round trip).

**`POST /announcement-requests/search` filters by state two ways, and they are
mutually exclusive.** `state` (one value) is the original field; `states` (a
list) matches a request in *any* of the listed states and returns them as one
merged list — ordered newest-first and paginated as a whole, so `total`/`hasMore`
describe the merged result rather than one state. The repository query is
`state = ANY($4::text[])` against a nil-when-empty `text[]`, so an omitted or
empty `states` means "no state filter," never "match nothing." `Search` rejects
`state` + `states` together (judged by the field being *sent*, so an explicit
`"states": []` alongside `state` is rejected too), any state outside the four
lifecycle values, and `readyForScheduledPublish` combined with either (that flag is the
`csm-scheduled-tasks` cron's own "approved and due" query and ignores state
filters by design). `state` is deliberately kept rather than folded into
`states`: the registry's published-requests lookup and the cron both send it,
and the handler's `decodeRequest` rejects unknown JSON fields, so a client that
sends only `state` (as the CSM portal's Requests tab does for a one-state
selection) keeps working against a build that predates `states`.

This service never creates the real per-project cases itself — `MarkPublished`
only records that publishing happened, by whom, and when. The actual fan-out
(`POST /cases` per project) is, and remains, the caller's own job, unchanged
from before this entity existed; there is deliberately no persisted
per-project delivery ledger here either — that belongs to a future batch
entity, not this one.

## POST /announcements/registry/rows: the grouped registry, paged in SQL

The CSM announcement registry shows one row per published announcement request (a "batch") plus
one row per announcement case no published request lists. `POST /announcements/registry/cases`
returns every matching case so the portal backend can group them itself, which needs a row cap
(`maxAnnouncementRegistryRows`, 10,000): with no filter the default view exceeds it and the read
fails with a 400. `POST /announcements/registry/rows` does the grouping, ordering and pagination
in one SQL statement instead, so **no cap applies**, and the registry list should read it.
The cases route is unchanged and stays for callers that still want the flat case list.

Internal callers only (`internalOnly` on the route plus `RequireInternalCaller` in the service),
registered on the Postgres data source only, and read through `repository.Scoped` like the cases
route. Request: the `POST /cases/search` body; `type` is forced to announcement, `anyOf` is
rejected, `pagination` applies to the grouped rows (`normalizePagination`: default 20, max 50).
Response: `{rows, total, limit, offset, hasMore}`; `total` counts rows, not cases.

Rules the query implements (all in `announcement_registry_repo.go`):

- A case belongs to a batch when its id is in `published_case_ids` (JSONB array of id strings) of
  an `announcement_requests` row with state `published`. One batch row per request, however many
  of its cases match the filters. Elements that are not UUIDs are ignored (the cast sits inside a
  `CASE`, so one bad element never fails the query).
- A case listed by two published requests belongs to the **oldest** (`created_on`, then the
  greater `id`): the owner the previous client-side grouping ended with. It never appears twice.
- Row order equals the previous walk over cases in `updated_on DESC NULLS LAST, id` order, with a
  group placed at its first matching case: groups are keyed by owner and ordered by that first
  case's `(updated_on, id)`.
- A batch lists **all** of its request's `published_case_ids`, in that order, independent of the
  filters (filters choose which rows appear, never which members a row shows). Members are
  resolved for the returned page only; ids with no visible announcement case are skipped.
- Batch fields come from the request (creator email, else creator id; the request's timestamps;
  `resolved_project_count`, else the number of published ids; security flag from
  `announcement_type`). Case rows carry the case's own fields with the state lower-cased.
- The total comes from the same statement (a `tot` CTE left-joined to the page), so an empty page, from an offset past the end or a search with no hits, still returns one row that carries the total and no extra query runs. `hasMore` is never true for an empty page.
- The repository refuses any scope that is not `Unrestricted` with a `ForbiddenError`, in addition to the service and route checks.

Cost: the statement reads every matching case and every published request's id list once, so it
is linear in announcements plus published members and does not depend on the offset. Measured on
75,000 announcement cases and 1,200 published requests of 50 members (16,200 rows), as a role
without BYPASSRLS and `work_mem` at 4 MB, it takes about 210 ms for page 0 and for deep or past-the-end
offsets alike. The `OFFSET 0` inside the `owners` lateral subquery is a deliberate planner fence: it makes
the strict UUID check (regex plus cast) run once per published id instead of for the filter and again for
the sort key (about 310 ms before). The strict regex stays on purpose: `pg_input_is_valid` would also
accept braced and hyphen-less ids and change which cases group. No index is needed or added: what is
left is the sort over the unnested member ids, which no index on these tables avoids.

Tests: `announcement_registry_rows_integration_test.go` (needs
`ANNOUNCEMENT_VISIBILITY_TEST_DSN`, skipped without it) ports the old client-side grouping as an
oracle and requires identical rows, order, total and members across filters and pages, plus the
member rule, the two-owners rule, a 12,500-announcement volume case, an empty-page total check and the 403. Assertions are scoped to
the tests' own seeded projects, so they hold on a database that already holds other announcements
(only the pre-existing paged-search equivalence test depends on the total announcement count staying
under the old 10,000 cap).

## POST /users/search sortBy on the Postgres data source

`userService.SearchUsers` used to reject any `sortBy` on Postgres ("only supported
for the ServiceNow data source") even though the OpenAPI contract advertises
`name`/`createdOn`/`updatedOn` and the CSM users page always sends `name`/`asc`,
so that page's search 400'd. It now validates the field/order the same way the
ServiceNow adapter does (`validUserSortField`/`validUserSortOrder`) and
`userOrderBy` maps them to fixed SQL expressions (never request text). `name`
orders on `LOWER(COALESCE(NULLIF(name,''), first + last, user_name))` because
`"user".name` is empty for a few synced rows (5 of 2,937 in staging); `u.id` is
always the last tie-break so pages are stable. No `sortBy` keeps newest-first.

## POST /users/search active filter on the Postgres data source

`userService.SearchUsers` used to reject any `active` filter on Postgres
("only supported for the ServiceNow data source") even though `"user".
is_active` is a real, already-read column — found live via the case
detail page's Time Tracking tab, whose approver search sends
`{roleIds: ["timecard_approver"], active: true}` to only offer active
approvers, and 400'd outright. `userRepo.SearchUsers` now filters on it:
`active: true` matches `is_active IS NULL OR is_active = TRUE` (a NULL row
counts as active, the same convention `AccessService.ResolveScope` already
uses for this exact column), `active: false` matches `is_active = FALSE`
strictly — a row with no `is_active` recorded at all is not known to be
inactive, so it must not satisfy that filter.

## POST /users/search userIds/groupIds/groupNames filters on the Postgres data source

Same shape of gap as the `active` filter above, found by proactively auditing
`SearchUsersFilters` for other fields still rejected outright on Postgres
rather than waiting for another endpoint to hit one: `userIds`, `groupIds`
and `groupNames` were all bundled into one blanket rejection, even though
each has a real backing column/table already read elsewhere. `userRepo.
SearchUsers` now filters on them:
- `userIds` — `u.id = ANY($n::uuid[])`.
- `groupIds` — `EXISTS (SELECT 1 FROM team_member tm WHERE tm.user_id = u.id
  AND tm.team_id = ANY($n::uuid[]))` (migration 0033, the same table
  `GetUserGroups` reads).
- `groupNames` — the same `EXISTS` joined to `team` on `t.id = tm.team_id`,
  matching `t.name = ANY($n::text[])` instead of the id; kept alongside
  `groupIds` because callers' team registries are keyed by name (ids differ
  per environment and not every configured team has one).

`userService.SearchUsers` still validates `userIds`/`groupIds` as UUIDs
(`validateUUIDs`) before they reach the repository — only the "unsupported on
Postgres" rejection was removed, not the format check.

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

## POST /users/search returns each user's roles (Postgres data source)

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
- The CSM webapp used to decide "ServiceNow user or not" by whether `roles` was
  present, so adding it here flips a postgres user into the ServiceNow branch and
  blanks the name unless the webapp is updated. Ship the webapp change first or
  together (`csmUsers.ts`'s `isSnUser` no longer looks at `roles`).
- `GET /users/{id}` (the profile page) is registered only for the ServiceNow data
  source; it is not available on Postgres at all.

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

## GET /users/{id} on the Postgres data source

The route was registered only for ServiceNow, so opening a user in the CSM portal
on Postgres said "The requested resource was not found." It now returns
`domain.UserDetail`: the user (display name, `active`, type), `roles` (DISTINCT, see
above), `groups` (the teams from `team_member`, from which the BFF derives the
profile's team block) and, for customers only (`user_type` EXTERNAL, emitted as
`customer`), `projectAccess`.

- **It is a dedicated type, not `SNUserDetail`.** That type always sends `lockedOut`
  and per-project `notificationsEnabled`, neither of which this schema stores, and the
  page shows a "Locked out: No" chip whenever `lockedOut` is present, so reusing it
  would assert something unknowable. Those two fields are omitted. `timeZone` is a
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
  ServiceNow version also required the linked contact's email to match; this data source
  does not, so reporting that here would describe a rule that is not applied.
- Enrichment failures are errors, not silently partial profiles (the ServiceNow adapter
  degrades to empty blocks; a database error here is a real fault).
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

**`PATCH /users/me` didn't exist on this data source until now.**
`UserService` (the Postgres interface) had no `PatchMe` method whatsoever —
unlike `GetMe`, which has always had a real Postgres implementation
alongside the ServiceNow one, this route was registered only inside the
`snUserHandler != nil` branch in `routes.go`, so a Postgres deployment 404'd
on it outright. `UserService.PatchMe`/`UserRepository.UpdateUserTimeZone`
now exist, resolving the caller the exact same way `GetMe` does
(`x-user-id-token`'s email claim → `GetUserByEmail`, never a caller-supplied
id) and writing `"user".timezone` for that row alone — a user can only ever
update their own timezone through this endpoint, same as the ServiceNow
path's own scoping. This service does not check the value against the
`timezone` reference table, so any non-empty value passes the service; on a database
with the sync's `0122` shape (the column REFERENCES `timezone(value)`) a value that is
not in that table is refused by the foreign key (`user_timezone_fkey`, SQLSTATE 23503)
and surfaces as a 500.
`PATCH /users/me` body is `{"timeZone"?: string, "phone"?: string|null}` (Postgres source;
`UpdateUserProfile` replaced `UpdateUserTimeZone`). At least one field is required (else 400
`at least one of timeZone or phone is required`); an omitted or null field is left untouched
(absent and null are not distinguished, matching the existing `timeZone` convention, and
`timeZone` cannot be cleared). `phone` is whitespace-trimmed, no format check, over 32 characters
is a 400 (not a DB error), and an empty/blank value clears it to NULL. The 200 body is
`{"message", "user": {"id", "updatedBy", "updatedOn", "timeZone"?, "phone"?}}` with `timeZone`/`phone`
being the stored values after the write (omitted when NULL). The alternate (non-Postgres) data source applies
`timeZone` and accepts but ignores `phone` (callers update the identity provider first and then send
phone here too, so rejecting it would fail after the phone was saved and drop a combined timeZone
update); a phone-only request there is a no-op 200 with a message and empty `user` fields.

## POST /users creates a new "user" row (Postgres-only)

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
field" check now accepts any of the three.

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

## Creating a deployed product on PostgreSQL (`POST /deployed-products`)

It used to be refused on the plain PostgreSQL data source with a 400 ("not supported"); dual-write
was the only way to create one. `deployedProductService.CreateDeployedProduct` now writes it
(`DeployedProductRepository.CreateDeployedProduct`):

- **Number**: `next_series_number('IBITM')` (migration 0180), ServiceNow's own format. Synced deployed
  products already hold IBITM numbers and the sequence starts at 1 until the cutover seed has run, so
  before each create `ibitm_number_seq` is moved past the highest stored `IBITM` number, forwards only,
  as the system identity (under the caller's row-level security the maximum would be taken over what
  they can see). A number another writer took in between (a sync still running) fails the unique key;
  that one case is retried once, then answered 409.
- **Checks**: the four ids are UUIDs and the category valid (the ServiceNow path's checks), plus what
  ServiceNow enforced itself: the deployment belongs to `projectId` and the version to `productId`, both
  400. An internal caller skips row-level security, so these are checked in the repository, not left to
  the insert policy; a deployment the caller may not see reads as absent (400, so its existence is not
  revealed).
- **Who**: `created_by` is the caller's email from `x-user-id-token` (401 without it). A customer can
  create only in a project they are a registered contact of (`deployed_product_write`, migration
  100017). The insert policy's refusal is a 404; a 42501 that is not a row-level security refusal
  (the role lacks USAGE on `ibitm_number_seq`) is a 500, not "project not found"
  (`isRowSecurityRefusal`: the two share the SQLSTATE, only the message differs).

Tests: `TestDeployedProductService_CreateDeployedProduct_Postgres*`, `TestIsRowSecurityRefusal` and
`TestDeployedProductCreateIntegration` (`CASE_STATS_TEST_DSN`, a login that does not bypass row-level
security: numbering with an unseeded sequence, the refusals, a customer in and out of their project, and
the retry: a number committed by another connection between the advance and the insert is retried once
and succeeds, and taken before both attempts is a 409 that writes nothing; the test reaches in through
`SetBeforeDeployedProductInsert` in `export_test.go`, compiled into tests only).

## Air-gapped deployments (`deployment.air_gapped`)

Migration 0246 adds `deployment.air_gapped` (default false). An air-gapped deployment's products
cannot reach WSO2: the licence PCS issues for it ends its `secrets` string in the marker the
product reads as "do not publish online", and its usage arrives by uploaded report instead. This
replaces ServiceNow's hand-run licence script, which applied the marker only for one hard-coded
requester's email and recorded nothing.

- Set through `PUT /deployments/{id}/air-gapped` (`{"airGapped": true|false}`), **internal-only**,
  Postgres-only (ServiceNow has no such field; nothing is mirrored back, and the handler is not
  registered without a database). It has its own small repository/service/handler rather than going
  through `PATCH /deployments/{id}`, whose detail-vs-deactivate rules and ServiceNow write-back do not
  apply to it. `updated_by` is the x-user-id-token's email when present, else `internal-client`.
- Entity-service only knows internal vs customer callers; restricting it to a staff group is the
  portal backend's job. The CSM portal does this: its backend exposes the same
  `PUT /deployments/{id}/air-gapped` behind `PermWrite` (cs_engineer, admin), and the project's
  Deployments tab sets or clears it from a deployment's action menu.
- Read back as `airGapped` on `POST /deployments/search` results (`DeploymentView.AirGapped`, null
  under `DATA_SOURCE=servicenow`), which is where PCS reads it from.

## SearchDeployments crashed on any page containing a NULL deployment.type

Reported live: `POST /deployments/search` failing with `cannot scan NULL into
*string`. `deployment.type` (migration 0018) has no `NOT NULL` constraint —
38 of 2859 rows are NULL on staging, checked live — but `DeploymentView.Type`
is a required (non-pointer) `DeploymentType` field on the wire, and
`deployment_repo.go`'s `SearchDeployments` scanned the column straight into
it. Fixed the same way as `CaseView.InternalID` (see that section above):
the wire contract stays a required string (every consumer already expects
that), only the scan side changes — `d.type::TEXT` now scans into a `*string`
local, and `stringOrEmpty(...)` (already used elsewhere in this file for the
identical class of fix) converts a NULL to `""` instead of crashing the whole
page. Verified directly against a real project with a NULL-type deployment on
staging: the search now returns all of that project's deployments, the
NULL-type ones as `"type": ""`.

**`/cases/{id}/tasks/search` (and every other `TaskService` method) is not a
bug — it's `unavailableTaskService`'s documented, deliberate 503** ("tasks
are only supported for the ServiceNow data source"). Checked directly
against staging: **no table matching `%task%` exists anywhere in the public
schema** — there is no Postgres-backed task storage at all to have a data bug
in. Implementing this would be a genuinely new feature (a migration + a real
`task_repo.go`), not a fix to something already wired up incorrectly — same
class of gap as `GlobalService.GlobalSearch`'s own "no Postgres
implementation" note elsewhere in this file.

## SearchProjects crashed on any page containing a NULL project.sf_id

Reported live: `POST /projects/search` failing with `cannot scan NULL into
*string`. `project.sf_id` is declared `NOT NULL` (migration 0014), but that
constraint turned out not to be actually enforced against real data — the
same class of gap `CaseView.InternalID`'s own doc comment describes for
`wso2_id`, and `SearchDeployments`'s for `deployment.type` (see that section
above) — and `project_repo.go`'s `SearchProjects` scanned the column straight
into `domain.Project.SfID` (a required, non-pointer field). Fixed the same
way as those: the wire contract stays a required string, only the scan side
changes — `p.sf_id` now scans into a `*string` local, defaulted to `""` when
NULL, rather than widening `Project.SfID` to `*string` and touching every
other reader of it. `GetProjectDetails`'s own `sf_id` scan (a separate query,
a separate endpoint) was not touched -- not reported broken, so left alone
rather than fixed speculatively.

## SearchKBArticles failed on any page containing a row with a NULL body/state/author_id

Reported live: `POST /kb-articles/search` returning 500 (`cannot scan NULL into
*string`), which the staff portal's Knowledge page surfaced as "Failed to search
KB articles". `knowledge_article` (migration 0044) allows NULL in `body`, `state`,
`knowledge_base_id`, `author_id` and `latest`, and on staging 2,386 of the 7,794
`latest = true` rows have a NULL `body`, 2,403 a NULL `author_id` and 1 a NULL
`state` (`knowledge_base_id` had none). `domain.KBArticle` declares all five as
required, non-pointer fields, and `scanKBArticle` scanned the columns straight
into them, so a single such row failed the whole page.

Fixed the same way as `CaseView.InternalID` and `DeploymentView.Type` (see those
sections above): the wire contract is unchanged (`KnowledgeBaseID`/`Body`/`State`/
`AuthorID` stay required strings, `Latest` a plain bool, `""`/`false` when the
column is NULL, so `openapi.yaml` and the portal clients are unaffected), and only
the scan side changes. `scanKBArticle` scans those five columns into pointer
locals and converts them with `stringOrEmpty(...)` (`latest != nil && *latest`
for the bool). It is the only place that scans `knowledge_article` columns, and
`CreateKBArticle`, `GetKBArticleByID`, `SearchKBArticles`, `UpdateKBArticleState`
and `UpdateKBArticleContent` all go through it, so every read path and every
`RETURNING` scan is covered by the one change.

`kb_article_repo_test.go` scans rows with NULL columns through a fake row that,
like pgx, rejects a NULL into a non-pointer destination, so it fails if the scan
reverts to plain destinations. `kb_article_repo_integration_test.go` runs search,
get-by-id and edit against a real `knowledge_article` table (skipped without
`CASE_STATS_TEST_DSN`).

An article whose `state` is NULL reads as `state: ""`. The service's
`isLegalKBArticleTransition` has no transition out of an unrecognised state, so
`PATCH` on such an article returns a 400 ("invalid state transition") rather than
a 500 — it is listed and viewable, but needs its state set before it can move
through review.

### `knowledge_article_history` has its own migration (0203) and creates the table only if it is missing

Two paths use the table — `ListKBArticleHistory`, and the history insert inside
`UpdateKBArticleState`'s transaction (so a state transition rolls back entirely
where the table is absent). `UpdateKBArticleContent` does not touch it, and search
never does. The table used to be defined only by the old-style pair
`000030_knowledge_article_history.up.sql` / `.down.sql`, which this change removes.
It was never part of the numbered series, so a database built from `migrations/`
got no table, and staging had it only because someone created it by hand (before
22:26 IST on 6 October 2026; the seven rows in it are test transitions).

**`0203_knowledge_article_history.sql` is `CREATE TABLE IF NOT EXISTS` plus
`CREATE INDEX IF NOT EXISTS`, and nothing else.** It never drops, truncates,
alters or rewrites, so it is safe on a database that already has the table (hand
made, or from an earlier run), safe to re-run, and safe on a database that is
refilled from ServiceNow: an existing table and its rows are left exactly as they
are. Keep it that way. If the table ever needs another column, add a new numbered
`ALTER TABLE ... ADD COLUMN IF NOT EXISTS` migration; do not edit 0203 into a
drop-and-recreate.

**Why the legacy pair had to go, not just be joined by a new file.** `make migrate`
globs `migrations/*.sql` and runs every file not yet recorded in
`csm_migration_applied_migration`, `.down.sql` files included, in name order. The
`000030` pair was never recorded on staging, and `.down.sql` sorts before `.up.sql`,
so the next `make migrate` against it would have run the `.down.sql` first
(`DROP TABLE knowledge_article_history`, rows gone) and then the `.up.sql`
(`CREATE TABLE IF NOT EXISTS`, an empty table again). That is the repo-wide trap
described in the top-level `CLAUDE.md` ("Only `NNNN_*.sql` belongs in that
folder"), and here it would have silently emptied the history.
`kb_article_repo_integration_test.go` runs 0203 repeatedly over a table that holds
rows and asserts they survive.

The other old-style KB pairs (`000020`–`000027`) are the same trap and are **not**
touched here; `000027_replace_kb_tables_with_real_schema.down.sql` drops
`knowledge_article` and `knowledge_base`. They need their own change.

## Case feedback silently 404'd on the Postgres data source instead of a documented 503

Reported live: a case's Activity timeline always showed "Could not load Case
Feedback" — on every case, every time. Unlike tasks (previous section) and
every other ServiceNow-only entity in this codebase, `routes.go` only
constructed `feedbackHandler` when `cfg.DataSource ==
config.DataSourceServiceNow`, leaving it `nil` (and, with the surrounding
`if feedbackHandler != nil` guard, both `POST /cases/feedback/search` and
`/aggregate` entirely **unregistered**) on Postgres — a silent 404, even
though `openapi.yaml` already documents a `503` `ErrorResponse` for both
paths. No feedback table exists anywhere in `migrations/` either, so this is
genuinely ServiceNow-only, same as tasks — the bug was purely in *how* that
was expressed. Fixed by adding `unavailableFeedbackService`
(`feedback_service.go`), an exact mirror of `unavailableTaskService`: every
method returns the documented `*apierror.ServiceUnavailableError`. `routes.go`
now always constructs `feedbackHandler` (Postgres gets the unavailable
stand-in, same `if cfg.DataSource == ... else ...` shape as `activeTaskSvc`
above) and always registers both routes unconditionally — a real, documented
503 instead of an undocumented 404 callers can't distinguish from a
genuinely missing resource.

**Update:** the "no feedback table" premise above is stale. Migration `0102`
added `work_item_feedback`, and `pgFeedbackService`
(`pg_feedback_service.go`, over `feedback_repo.go`) now serves `POST
/cases/feedback/search` and `/aggregate` for both the `postgres` and
`postgres-servicenow-dual-write` data sources (dual write reads Postgres, never
the backing system). `unavailableFeedbackService` is now only the fallback for
a data source with no feedback store. The `reasons_*` aggregate buckets
(`reasons_very_dissatisfied`=rating 1 ... `reasons_very_satisfied`=5) count the
ticked reasons in `work_item_feedback_reason` (migration `0128`), grouped by
reason text over feedback of that rating (`bucketStart`=reason, `avgRating`=the
rating, most-ticked first); the older "no reason chips are stored" gap is closed.
`GET`/`POST /cases/{id}/feedback` (the emoji submission contract) now has a
real Postgres implementation too — see the dedicated section below.

## GET/POST /cases/{id}/feedback and GET /metadata's feedbackEmojies on Postgres

`GET`/`POST /cases/{id}/feedback` used to be a hardcoded 503 on this data
source ("case feedback is only supported for the [synced data source]").
Migration `0127`/`0128` (`work_item_feedback_metric`/
`work_item_feedback_metric_option`/`work_item_feedback_reason`, mirrored
from the same upstream sync that already populates `work_item_feedback`
itself) give this a real implementation:
`internal/repository/case_feedback_repo.go` (`CaseRepository.GetCaseFeedback`/
`CreateCaseFeedback`), wired into `case_service.go`'s own `GetCaseFeedback`/
`SubmitCaseFeedback`.

**The emoji catalog is five rows, resolved by name, not by a stored FK.**
`work_item_feedback` (migration `0102`) has no column saying which emoji/
metric a submission picked — only a plain `rating` (1-5) and `rating_label`
(e.g. `"Very Satisfied"`), the exact shape the upstream sync already writes.
Every `"<rating> - Reasons"` row of `work_item_feedback_metric` is, by
construction, its clean rating label plus the fixed `" - Reasons"` suffix,
so `rating_label || ' - Reasons'` always resolves back to the one metric row
a submission's `emojiId` pointed at — `caseFeedbackRatingByLabel`/
`resolveCaseFeedbackRating` hold this fixed, closed 5-value correspondence,
reused by both the per-case endpoints and
`ReferenceDataRepository.ListFeedbackEmojis` (`GET /metadata`'s
`feedbackEmojies` field) so the two can never disagree on what a "rating"
means. A reason's own `option_value`/`reason` are kept as recorded with no
FK to `work_item_feedback_metric_option` (migration `0128`'s own design), so
a since-renamed-or-removed option has no current id to report — that chip
is left out of `GetCaseFeedback`'s result entirely rather than guessed at.

**Two guards, both enforced inside `CreateCaseFeedback`'s own transaction,
in this order:**

1. **The case must already be closed.** This form is a post-closure
   satisfaction survey — the portal only ever offers it once a case has
   closed — so a submission against a case that's still open is rejected
   with a `409 ConflictError` ("feedback can only be submitted once the
   case is closed"), checked via the same `caseLikeStateColumn`/
   `caseLikeJoins` resolution `GetCaseByID`/`SearchCases` already use for
   every case-like type, so "closed" can never drift between this check and
   what the case detail page itself shows.
2. **One submission per case, ever.** `work_item_feedback.work_item_id` is
   `UNIQUE`; the insert is `ON CONFLICT (work_item_id) DO NOTHING`, and zero
   rows returned is a second `409 ConflictError` ("feedback has already
   been submitted for this case").

Every chip submitted must belong to the submitted `emojiId`'s own option
set — a chip from a different emoji's question is rejected with a
`ValidationError`, not silently accepted. `CreateCaseFeedback` validates
`emojiId` against both `work_item_feedback_metric.is_active` and
`selected_image IS NOT NULL` — the exact same definition `ListFeedbackEmojis`
uses for "a real catalog emoji", so a submission can never be accepted for
an id `GET /metadata` would never have offered as a choice in the first
place.

**`GetCaseFeedback` (the read side) is internal-caller-only — an
external/customer caller gets `403 Forbidden` before the repository is even
reached, by explicit product decision.** A case's submitted feedback (the
customer's own satisfaction rating/comment) is a one-way signal meant for
WSO2 staff, never shown back to the customer who submitted it — not even
for a case they are themselves a registered contact on. `caseService.
requireInternalCaller` delegates to the shared `RequireInternalCaller`
(`require_internal.go`), the identical "no scope short of internal is safe
to hand this out under" gate `slaStatusService`'s own `requireInternalCaller`
already uses for the same reasoning.

**`CreateCaseFeedback` (the write side) needs no equivalent explicit
check** — a caller may only submit feedback for a case they actually have
access to, but this is enforced entirely by RLS on the existence/state query
above, not by a second access check in the service layer. Every request's
identity is already stamped onto its context once, by
`callerIdentityMiddleware` (`internal/server/identity_middleware.go`),
before any handler runs; `CreateCaseFeedback` runs inside a transaction that
reads that same identity and sets it as session GUCs, so `work_item`'s own
`FORCE ROW LEVEL SECURITY` already makes a case outside the caller's scope
return zero rows on that one query — the same "exists, just not yours ->
NotFoundError" posture every by-id case read already has. An earlier
revision added an explicit `GetCaseByID` call here (mirroring
`EscalationService.CreateEscalation`'s own check-then-mutate shape) before
realizing it was pure duplication: `GetCaseByID` is the single most
expensive read in this file (~15 joins plus two extra round trips for
tags/watchers), re-proving something the one lightweight query
`CreateCaseFeedback` already runs provides for free. Removed; see
`TestCaseFeedbackIntegration_RejectsSubmissionForAnOutOfScopeCase`
(`case_feedback_repo_integration_test.go`) for the real, RLS-level
regression guard — a service-layer test with a stub repository cannot
exercise this at all, since RLS only exists in real Postgres.

**Identity, not invention.** `AssessmentID` (`CaseEmojiFeedback`/
`CaseFeedbackResult`'s own wire field) is left at its Go zero value on this
data source — there is no assessment-instance concept anywhere in this
schema to populate it from, unlike the synced path's own real id for it.
`SubmittedByUserID` comes from `resolveActor`, the same
`x-user-id-token`-derived lookup every other Postgres-native write in this
file already uses.

## closed_by_user_id was never written or read on the Postgres data source

Reported live: an externally-closed case showed "Case closed by system"
regardless of who actually closed it. `closed_by_user_id` is a real column
on all five case-like extension tables (migrations `0023`/`0024`), and the
field it backs (`CaseView.ClosedBy`) was already wired up on the synced
read path — but `case_repo.go` never selected it in `GetCaseByID`, and
`UpdateCase`'s own state-transition write never set it either. Confirmed
directly against a real case: `work_item_activity` already had the correct
closer's email recorded for its `state` field-change entry (the identity
was available at close time, it just never reached this column).

Fixed on both sides:

- **Write**: `CaseRepository.UpdateCase` gained an `actorID *string`
  parameter — the resolved caller's own `"user"` id, threaded through
  `updateCaseQuery` and the four `caseLikeExtensionUpdate` queries. It is
  stamped onto `closed_by_user_id` only on a transition **to** closed, and
  cleared back to `NULL` on a transition **away** from closed — the
  identical transition-gated shape `closed_on` itself already has.
  `caseService.UpdateCase` resolves `actorID` via the same `resolveActor`
  call its `recordFieldChangeActivity` already uses, from the caller's
  `x-user-id-token` **only** — never from the request body, and never
  guessed at for a pure machine-to-machine caller with no end-user token
  (that caller's close simply leaves `closed_by_user_id` unset, the same
  best-effort posture `actorEmail` already has there).
- **Read**: `GetCaseByID` now joins `"user" closer ON closer.id =` the new
  `caseLikeClosedByUserIDColumn` (a `COALESCE` across all five extension
  tables' own `closed_by_user_id`, mirroring `caseLikeClosedOnColumn`'s
  existing shape) and populates `CaseView.ClosedBy`.

**Forward-only, deliberately.** A case closed before this change keeps
`closed_by_user_id = NULL` forever unless backfilled separately — nothing
here retroactively derives it (e.g. from `work_item_activity`'s own
recorded email), since that would be a data migration decision, not a code
fix.

## CreateCase enforces a project type's product-category allow-list for case/SR

`project_type.default_case_product_categories`/`sr_product_categories`
(`deployed_product_category_enum[]`, migration
`0130_project_type_feature_entitlement.sql`, transcribed from ServiceNow's
own `ProjectTypeFeatureManager.FEATURE_MATRIX`) were, until now, purely
advisory: `ReferenceDataRepository.GetProjectByID` already surfaced them as
`ProjectFeatures.DefaultCaseProductCategories`/`SrProductCategories` via
`GET /projects/{id}/features`, read-only, for the frontend's own product
dropdown to filter against (and `SearchDeployedProducts`' fail-open
NULL-category handling — see that query's own doc comment — exists
specifically so an uncategorized product isn't hidden from that dropdown).
Nothing ever stopped a caller from creating a `case`/`service_request`
against a deployed product whose category didn't match the project type's
own configured requirement at all — the matrix was real configuration with
no enforcement behind it.

`caseService.validateDeployedProductCategoryForType` (`case_service.go`)
closes this at `CreateCase` time, for `type: "case"` (checked against
`DefaultCaseProductCategories`) and `type: "service_request"` (checked
against `SrProductCategories`) only — the two types the matrix actually
names; every other type is unaffected, and a project type with no entry for
the request's own type ("N/A" in the matrix, an empty/nil slice) stays
unrestricted exactly as before this check existed.

**Fail-closed on an uncategorized deployed product, by deliberate product
decision — the opposite of `SearchDeployedProducts`' own read-side
posture.** A deployed product with no `product_category` set (the majority
of real rows today) now FAILS this check once a project type restricts the
request's type, rather than being treated as a wildcard match. The whole
point of this gate is to make categorizing a deployed product matter; the
CSM Portal's own Create/Edit Deployed Product dialogs are what let staff set
one (`apps/csm-portal/webapp`'s `CreateDeployedProductDialog.tsx`/
`EditDeployedProductDialog.tsx`), closing the loop this check opens.

**One call site, nil-safe, covers both the plain-Postgres and dual-write
data sources.** `validateDeployedProductCategoryForType` is called from
`CreateCase` right after the existing `deploymentId`/`deployedProductId`
UUID validation and before the `s.snMirror != nil` branch — so it runs
identically whether `s.snMirror` is set (`DATA_SOURCE=postgres-servicenow-dual-write`,
`createCaseSNFirst`) or nil (plain `DATA_SOURCE=postgres`), with no
duplicated logic. It depends on two new, optional `caseService` fields
(`referenceDataRepo`/`deployedProductRepo`), wired via
`WithProductCategoryEnforcement(svc, referenceDataRepo, deployedProductRepo)`
— a post-construction step, not a new constructor parameter, specifically so
every existing `NewCaseService`/`NewCaseServiceWithSNWriteback` call site
(every test, and `DataSourceServiceNow`'s own `pgCaseFallbackSvc` in
`routes.go`) keeps compiling and behaving unchanged; the two constructors'
own doc comments already established this precedent for exactly this
reason. Both fields nil (the default) skips the check entirely, the same
posture as every other optional `caseService` dependency
(`publisher`/`snMirror`/...).

**`DATA_SOURCE=servicenow` does not get this check, by explicit product
decision** — `routes.go` only calls `WithProductCategoryEnforcement` for the
`DataSourcePostgresServiceNowDualWrite` and default (plain-Postgres)
branches. `snCaseService.CreateCase` never reaches `caseService`'s code at
all (it validates and builds its own ServiceNow payload directly), and its
`pgFallback` field — already used for three other Postgres-only reads — is
not wired to either new repository. Staging/production both run dual-write,
where this data is already available; a plain-ServiceNow deployment is left
as a documented, known gap, same posture as every other Postgres-only
feature in this file.

`DeployedProductRepository.GetDeployedProductCategory(ctx, id)` is the one
new repository method this needed — a single-row lookup
(`SELECT product_category::TEXT FROM deployed_product WHERE id = $1`,
lower-cased before returning), deliberately not reusing
`SearchDeployedProducts`' list/filter machinery for a one-row check.

## Skills (`/skills`, Postgres only)

`SkillService` (`internal/service/skill_service.go`) serves the skill catalogue, each internal user's own
skills profile, the manager's view of everybody's, and the admin's catalogue edits, over the tables of
migration 0079 (`skill*`, `user_skill`, `user_skill_history`). Registered only with a database pool.

- **Who.** Catalogue reads: any internal caller. `/skills/me*`: the token's own user, found by the token's
  email among active internal users; no route takes a person's id, and the identity provider's id is never
  compared with a platform id. `POST /skills/users/search`: a CSM admin (a token role in `AUTH_ADMIN_ROLES`, as
  for rota access) or a lead (`lead`, `americas_team_lead`) of a CRE or SRE team. `POST /skills` and
  `PATCH /skills/{id}`: CSM admin only.
- **No unique key on `user_skill(user_id, skill_id)`**, and migrated rows are not known to be free of repeats.
  Every profile write holds `pg_advisory_xact_lock` for the pair and reads the pair's rows `FOR UPDATE`; every
  read takes one canonical row per pair (`userSkillCanonical`: active, own before inherited, newest). An add
  over an inactive own row revives it. Adding a held skill is a 409. A unique index needs the production data
  checked for repeats first, so it is not added here. `skill.name` has no unique key either: create and rename
  hold a per-name advisory lock and compare ignoring case.
- **Levels.** A level must belong to the skill's `level_type_id` scale (checked in the service; no FK does it). The profile
  write re-checks it inside its transaction under `FOR SHARE` on the skill row, which an admin's scale change
  (`FOR UPDATE`) queues behind; a scale swapped in between is a 409. Ids are lower-cased once validated.
  Inactive skills cannot be newly added (an add re-reads `active` in that same locked query, so a deactivation
  racing the add is a 409 too; changing the level of an already-held skill is unaffected). Every set, change and removal writes a `user_skill_history` row
  (`level_from_id` null on first set, `level_to_id` null on removal; `created_by` is the actor's email); setting
  the level already held writes nothing. A removal deletes the `user_skill` row. Inherited rows are never
  changed (409). A skill's scale cannot change while any `user_skill` holds a level of it (409).
- **Manager search** lists active internal people and active skills only, one row per person-skill, every filter
  (skill, level, minimum level value, team key, name or email, user ids) applied in SQL.

## Product catalogue (products API, Postgres only)

The product and EOL data the wso2.com Support Matrix and Release Matrix publish (it used to come from the
retired wso2-product-service; `integrations/legacy-product-api` serves that old read contract from here) is
part of the products API. `Product` and `ProductVersion` carry the catalogue fields, so
`POST /products/search` and `POST /products/{id}/versions/search` return them (existing fields and behaviour
unchanged: retired rows are still returned unless `excludeRetired`). The rest is `ProductCatalogService`
(`internal/service/product_catalog_service.go`) behind `ProductCatalogHandler`: `GET/PATCH /products/{id}`,
`POST /products`, `POST /products/{id}/versions`, `POST /product-versions/search`, `GET/PATCH
/product-versions/{id}`, `POST /product-versions/{id}/retire`, `/release-lines` (+ `/{id}`, `/{id}/retire`),
`GET /carbon-platform-history`, `GET /carbon-kernel-releases`. Tables: migrations 0270-0272
(`product_version` public/EOL columns, `product_version_carbon`, `release_line`, `carbon_platform_history`,
`carbon_kernel_release`). Registered only with a database
pool and not in the ServiceNow data source (there the two searches read ServiceNow).

- **Who.** Reads: any internal caller (CSM staff tokens, allow-listed M2M clients). Writes: a token role in
  `AUTH_PRODUCT_CATALOG_MANAGER_ROLES` or `AUTH_ADMIN_ROLES`, matched exactly; the caller's email is the actor.
- **A write applies at once.** There are no drafts. A body carries only the keys being set (null clears).
  `prepareCatalogChange` validates it against a fixed field table (key → column, SQL cast, kind); the column
  names and casts come from that table, never the request. `ApplyChange` writes the rows in one transaction
  (`created_by` / `updated_by` / `retired_by` name the person); it returns the ids written and the service
  answers with the rows read back. There is no catalogue-specific audit: the platform's database-level audit
  covers these tables.
- **Wire formats.** Reads keep the existing conventions: dates are RFC 3339 timestamps, `currentSupportStatus`
  the uppercase enum text. Writes take `YYYY-MM-DD` and either case.
- **Public listings.** The feeds publish one row per version, but `product_version` has one row per
  deployment profile, so the profile rows of one listing share `public_id` (legacy ids kept; new listings take
  `product_version_public_id_seq`, from 1100). `POST /products/{id}/versions` creates every profile
  (`profiles`) of a new version in one transaction on one listing, under a row lock on the product, and refuses a
  profile the version already has (NULL profiles are distinct to the unique constraint, so it would not). A PATCH
  or retire of a live version row applies to all live rows of the version: its listing, or, without a
  `public_id`, the unpublished rows of the same product and version; on a retired row it touches only that row.
  `deploymentProfile` and `publicId` are row-only: `publicId` may only name a live listing of the same
  product and version, and a `deploymentProfile` the version already has (NULL included) is refused under the same
  product lock.
- **Error messages are in request terms.** The CSM portal shows a write's 400 reason to the user, so `changeError`
  maps each catalogue constraint to a field or rule (`catalogConstraintMessages`, `catalogColumnFields`) and never
  echoes `pgErr.Detail` or `pgErr.Message`.
- **Rules, checked in the write transaction on the rows as written** (`checkVersionRules`), so a body is always
  judged with the stored values it leaves alone: release <= earliest possible EOL <= EOL, announcement <= EOL, and
  a row on a public feed needs `public_abbreviation` or a product `code`, checked when a write publishes a row or
  sets its abbreviation (five legacy rows are published without one and stay editable); a product PATCH that
  clears the code is refused while it has published rows that rely on it. A listing's live rows must agree on the listing fields a write sets (all of
  them when a row joins a listing), so a listing split by the import on another field can still be edited.
- **Never delete a version.** Deployments, work items and change requests reference it (change requests by
  cascade). Retire sets `retired_on` on every live row of the listing; retired rows leave the feeds. A product
  cannot be retired.
- **csm-sync-service also writes `product_version`.** Every column added is nullable or defaulted, and the
  catalogue tables have no row-level security.

Tests: `product_catalog_service_test.go` (unit).

## EOL product usage report (`GET /reports/eol-product-usage`)

`EolProductUsageReportService` (`internal/service/eol_product_usage_report_service.go`) builds the monthly report
`operations/csm-scheduled-tasks` mails to account managers, technical owners and CS leadership: customers running a
product version past its EOL date in Primary Production. Internal callers only; reads under the system identity.

- **Rows** (`eol_product_usage_report_repo.go`): an active (`COALESCE(active, true)`) deployed product of an active
  `PRIMARY_PRODUCTION` deployment whose version's `support_eol_date` is before `asOf` (default today in Asia/Colombo),
  listed once per (project, product version) however many such deployments run it.
- **Only customer accounts are listed:** `account.life_cycle = 'Customer'` exactly (Salesforce's account status; the
  rule Customer Health uses). "Lost Customer", "Possibly Lost Customer", "Prospect", "Partner" and a NULL life cycle
  (e.g. internal accounts) are left out even when their deployments are still marked active, which is common for lost
  customers whose deployment records were never closed. `lost_date` and `deactivation_date` are not used: `lost_date`
  is unset on some lost accounts and some customers have a `deactivation_date`.
- **Customers who have left are not listed:** account `deleted_on` set, project `is_active = false` (NULL counts as
  active), or project `wso2_closure_state = 'CLOSED'`. Read-only, restricted and suspended projects are listed: they
  are still customers. `deployed_product.life_cycle_stage_status` is deliberately not used: every active product in
  Primary Production on an EOL version is reported, whatever the deployed product's lifecycle status says.
- **Columns:** account `name`, `region`, `cre_team_id` (the CS ABT, a `group`), `account_manager_id` and
  `technical_owner_id` (users); project `name`, `key`; product name, version, status and EOL date.
- **Shape:** grouped by region (accounts with no region last; compared ignoring case, shown with the first spelling
  met), then account, then project; versions oldest EOL first. Text a row lacks (region, CS ABT, project key) is
  `null`, never `""`; a person's missing name or email is left out (`omitempty`). The timestamp is `generatedOn`.
- **Only when deployed products are read from Postgres** (`cfg.UsageReadRoute() == UsageReadRoutePostgres`, the default):
  under `DATA_SOURCE=servicenow` or `USAGE_READ_MODE=legacy` the route is not registered, so the monthly task fails and
  alerts instead of mailing a report that silently misses customers.

Tests: `eol_product_usage_report_service_test.go` (unit), `eol_product_usage_report_integration_test.go`
(`ENTITY_TEST_DATABASE_URL`).

## Deprecated product usage report (`GET /reports/deprecated-product-usage`)

`DeprecatedProductUsageReportService` (`internal/service/deprecated_product_usage_report_service.go`) builds the
monthly report `operations/csm-scheduled-tasks` mails to account managers, technical owners and CS leadership:
customers running a product version whose support status is Deprecated in Primary Production. Internal callers
only; reads under the system identity. Same shape and rules as the EOL product usage report; only the version rule
differs.

- **Rows** (`deprecated_product_usage_report_repo.go`): an active (`COALESCE(active, true)`) deployed product of an
  active `PRIMARY_PRODUCTION` deployment whose version's `current_support_status` is `DEPRECATED`, whether its EOL
  date has passed or not, listed once per (project, product version) however many such deployments run it. A
  deprecated version whose EOL date has passed is also in the EOL product usage report, on purpose: it is both
  deprecated and past its EOL date. `asOf` (default today in
  Asia/Colombo) is only the report date shown; the status is the current one.
- **Only customer accounts are listed:** `account.life_cycle = 'Customer'` exactly (Salesforce's account status; the
  rule Customer Health uses). "Lost Customer", "Possibly Lost Customer", "Prospect", "Partner" and a NULL life cycle
  (e.g. internal accounts) are left out even when their deployments are still marked active, which is common for lost
  customers whose deployment records were never closed. `lost_date` and `deactivation_date` are not used: `lost_date`
  is unset on some lost accounts and some customers have a `deactivation_date`.
- **Customers who have left are not listed:** account `deleted_on` set, project `is_active = false` (NULL counts as
  active), or project `wso2_closure_state = 'CLOSED'`. Read-only, restricted and suspended projects are listed.
  `deployed_product.life_cycle_stage_status` is deliberately not used.
- **Columns:** account `name`, `region`, `cre_team_id` (the CS ABT, a `group`), `account_manager_id` and
  `technical_owner_id` (users); project `name`, `key`; product name, version, status and EOL date.
- **Shape:** grouped by region (accounts with no region last; compared ignoring case, shown with the first spelling
  met), then account, then project; versions by EOL date (none last). Text a row lacks (region, CS ABT, project key,
  EOL date) is `null`, never `""`; a person's missing name or email is left out (`omitempty`). The timestamp is
  `generatedOn`.
- **Only when deployed products are read from Postgres** (`cfg.UsageReadRoute() == UsageReadRoutePostgres`, the default):
  under `DATA_SOURCE=servicenow` or `USAGE_READ_MODE=legacy` the route is not registered, so the monthly task fails and
  alerts instead of mailing a report that silently misses customers.

Tests: `deprecated_product_usage_report_service_test.go` (unit),
`deprecated_product_usage_report_integration_test.go` (`ENTITY_TEST_DATABASE_URL`).

**Change the two report queries together.** `listDeprecatedUsageSQL` is the EOL report's query
(`eol_product_usage_report_repo.go`) with only the version predicate changed (`current_support_status = 'DEPRECATED'`
instead of the EOL date). The rules for customers who have left (deleted account, inactive or closed project, NULL read
as active), the Customer-only life-cycle rule, the Primary Production filter, the one-row-per-project-and-version
rule and the grouping are the same in both.
A change to any of them belongs in both repositories (and their integration tests) in the same change. The life-cycle
value is one constant, `reportAccountLifeCycleCustomer`, passed to both queries as a bind parameter.

## Saved custom dashboards: sharing by link, and dashboards whose owner is deleted

A user's saved dashboard (`custom_dashboard`, migration 0251; `/users/me/dashboards*`) can be shared view
only with people (`custom_dashboard_share`), with teams (`custom_dashboard_team_share`) and, since
migration 0275, with anyone internal who has its link. Postgres-only: no other data source holds any of it.
Saved dashboards are live in production, so a change here must leave the stored rows as they are.

**The link** (migration 0275, `custom_dashboard_link_repo.go`, `custom_dashboard_link_service.go`,
`custom_dashboard_link_handler.go`):

- `custom_dashboard.link_enabled` is the owner's switch; `link_id` is the id in the link, a new random
  UUID each time the switch is turned on (never derived from the dashboard's id), so turning it off and on
  again makes every earlier copy stop working. A CHECK keeps them in step (an id exactly when on); a partial
  unique index serves the lookup by link id.
- `GET /users/me/dashboards/{id}/link` answers `{enabled, linkId?, openedBy}`; `PUT` turns it on (no body;
  on again keeps the same id) and `DELETE` turns it off (204), which in the same transaction deletes the
  dashboard's `custom_dashboard_link_access` rows, so everyone who had it only through the link loses it.
  All three touch only the caller's own row: another user's dashboard is the same 404 as a missing one.
- `POST /users/me/shared-dashboards/link` with `{linkId}` opens a link and answers `{dashboardId, own}`.
  **The link id is a bearer secret**: it travels in the body (never the path, so it is not in access
  logs), and no error or log line quotes it (`linkId is not a UUID`, never the value; `writeServiceError`
  logs validation errors). An unknown link, a link that is off and a caller who is not internal staff all
  get the same 404, so the answer tells nobody whether a link id ever existed. The owner opening their own
  link gets `own: true` and no row.
- **Who counts as having opened it.** `custom_dashboard_link_access` holds one row per (dashboard, user)
  for every internal user but the owner who opened the link, also one it is already shared with directly
  or through one of their teams (the Shared list still shows that share, see below), and opening it again
  adds nothing. So whether the user opened the link before or after being shared the dashboard, it stays
  in their list through the link when that share goes. `openedBy` counts these rows only, never who; rows
  go with the dashboard and with the user.
- **The Shared list** (`ListSharedWithUser` / `GetSharedWithUser`) shows each dashboard once: a direct
  share wins, then a team share (`sharedViaTeam`), then the link (`sharedViaLink: true`). A link row is
  kept when a direct or team share is added later, so the dashboard comes back through the link when that
  share goes.

**Deleting the owner.** `owner_user_id` is ON DELETE SET NULL (migration 0255): a deleted user's dashboards
stay with no owner while a person or a team they are shared with can still see them, and nobody can edit,
share, unshare, delete or turn the link of an ownerless dashboard on or off (every owner route matches no
one). The rule is "kept while a person or a team share is left":

- `trg_custom_dashboard_delete_unshared_orphan` (0255, its function replaced by 0276) runs as the owner
  goes. **It turns the dashboard's link off** (link id cleared, every `custom_dashboard_link_access` row
  deleted), so offboarding a user leaves no working link to their dashboards and the people who had one
  only through the link lose it; then it deletes the dashboard when no person share and no team share is
  left. People with a direct or team share keep it.
- Migration 0277 deletes an ownerless dashboard later, once its last share goes and its link is off:
  `custom_dashboard_delete_if_orphaned(id)`, from AFTER DELETE triggers on both share tables (their rows go
  when the recipient user or the team is deleted, both cascade) and from an AFTER UPDATE OF `link_enabled`
  trigger for an ownerless dashboard whose link goes off (0276's own update fires it as the owner goes; it
  applies the same rule). A dashboard that has its owner is never touched by any of them.
- The integration tests pin each case: `custom_dashboard_team_share_repo_integration_test.go`
  (`DeletingTheOwnerKeepsOnlySharedDashboards`), `custom_dashboard_link_repo_integration_test.go`
  (`DeletingTheOwnerTurnsTheLinkOff`) and `custom_dashboard_orphan_integration_test.go` (0277).

## Adding a new entity

Follow these steps in order:

1. **Domain types** (`internal/domain/entity.go`) — add request/response structs and any enums; keep all types in this one file
2. **Repository** (`internal/repository/<entity>_repo.go`) — define the `<Entity>Repository` interface in the same file, then implement it against pgx; use parameterized queries only, never string-interpolate user-supplied values
3. **Service** (`internal/service/<entity>_service.go`) — implement the business logic (validation, pagination normalization); register the interface in `internal/service/interfaces.go`
4. **Handler** (`internal/handler/<entity>_handler.go`) — follow the handler pattern below
5. **Route** (`internal/server/routes.go`) — wire repo → svc → handler, then register routes using Go 1.22 method-prefixed patterns (e.g. `"POST /widgets/{id}/search"`)
6. **OpenAPI spec** (`openapi.yaml`) — document every new path; declare 400/404/500 responses on every endpoint

## Adding a new endpoint to an existing entity

1. Add the method to the repository interface and implement it
2. Add the method to the service interface (`interfaces.go`) and implement it in the service
3. Add the handler func
4. Register the route in `routes.go`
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
- `writeServiceError` (same file) maps `ValidationError` → 400, `NotFoundError` → 404, `ServiceUnavailableError` → 503, `context.DeadlineExceeded` → 408; everything else → 500
- Never write custom status mappings inline in a handler

## Service conventions

- Validate all input **before** hitting the repository; return `*apierror.ValidationError` for bad input
- UUID fields must be validated with `validateUUIDs()` (defined in the service package)
- Pagination: call `normalizePagination()` — it caps `limit` at 100 and sets defaults
- Use `validXxx` maps (e.g. `validCaseState`, `validCasePriority`) to validate enum fields; add a map entry whenever you add an enum constant
- Service methods must not import the `handler` or `repository` packages
- **Caller-supplied aliases for an enum field** (e.g. `caseTypeAliases` in `case_service.go`, resolving `"default_case"` to the canonical `"case"`) exist because a real, currently-in-production caller was built against a different value than this service's own canonical one — usually the raw upstream (ServiceNow) wire value, from before this service introduced its own domain-level enum. Normalize via the alias map as the FIRST thing that happens to the value, before it reaches any `validXxx` map, data-source-specific translation (e.g. `snCaseTypeMap`), or the Postgres repository/DB enum cast — every one of those must only ever see the canonical value, never the alias. Add a new alias here rather than either (a) teaching every downstream consumer about a second valid spelling, or (b) asking the caller to change, since the caller is an already-deployed frontend, not something this change can update in lockstep.

## Repository conventions

- Each entity gets one file; the `<Entity>Repository` interface lives at the top of the same file
- Use `pgx.ErrNoRows` to detect missing rows and return `*apierror.NotFoundError`
- Wrap unexpected errors with `fmt.Errorf("operation name: %w", err)` for traceability
- PostgreSQL enum casts are required for enum columns (e.g. `$1::case_state_enum`)
- For queries that need both a COUNT and a SELECT, run them concurrently with `errgroup` (see `SearchCases` and `SearchCaseComments` in `case_repo.go`)
- A search whose caller never shows a total sets `skipTotal` on its request (`domain.SearchCasesRequest`, `SearchIncidentsRequest`, `SearchChangeRequestsRequest`, `SearchProblemsRequest`, `SearchConversationsRequest`): the repository then skips the COUNT entirely and the response's `total` is `domain.TotalNotComputed` (-1), not a lower bound. Four paths ignore the flag and keep reporting a total: the ServiceNow data source, a case search with `groupBy` (bucket counts), `POST /announcements/registry/cases` (the number returned) and `POST /announcements/registry/rows` (the number of grouped rows), so a consumer treats -1 as "no total" and must not assume the reverse. Global search (the CSM portal's quick-nav palette) sends it; the COUNT costs as much as the page query and holds a second pool connection. The default is unchanged. Request bodies are decoded with `DisallowUnknownFields`, so a caller must not send `skipTotal` to a build that predates it (the portal webapp falls back to the plain search on a 400). `search_skip_total_integration_test.go` records the statements each repository sends to prove the COUNT is not run and the page is identical.

## Domain types

All shared types live in `internal/domain/entity.go`. Conventions:

- JSON field names use camelCase (`json:"fieldName"`)
- Request structs include only the fields a caller can supply; ID fields injected from path params use `json:"-"`
- Optional fields in request structs use pointer types (`*CasePriority`) so absent fields are distinguishable from zero values
- Response structs return the full entity row
- **Date/time field naming:** all timestamp fields in response structs must use the `On` suffix: `createdOn`, `updatedOn`, `closedOn`. Never use `At` (`createdAt`, `updatedAt`, `closedAt`). Domain-specific date fields that carry a business meaning (e.g. `startDate`, `endDate`, `activationDate`) keep the `Date` suffix. This applies to both Go struct field names and JSON tags.
- **Empty strings must never appear in responses where the value is absent.** Use pointer types (`*string`, `*EntityRef`, `*DeployedProductRef`, etc.) for any response field that may be absent, and leave them `nil` so they serialise as JSON `null`. Never assign an empty-string value to a non-pointer field as a stand-in for "not present". For optional sub-fields within a required struct (e.g. `UserRef.ID` when only the email is known), add `omitempty` to the JSON tag so they are omitted rather than serialised as `""`.
- **Request enum field naming:** enum fields in request structs use plain field names with no suffix — both in the Go struct field name and the JSON tag (e.g. `State \`json:"state"\``, `Priority \`json:"priority"\``, `Type \`json:"type"\``; arrays: `States \`json:"states"\``, `Priorities \`json:"priorities"\``). UUID ID fields use the `ID` / `IDs` suffix: `ProjectID \`json:"projectId"\`` / `ProjectIDs \`json:"projectIds"\`` (no `Key`). Response structs follow the same plain naming. When mapping to ServiceNow SN payload structs internally, field names in those private structs may use `Key` suffix where required by the Choreo API contract (e.g. `riskKey`, `stateKey`).
- **Enum fields in responses (search and detail):** always render enum-valued fields as plain nullable strings using `UPPER_SNAKE_CASE` domain enum values (e.g. `"priority": "HIGH"`, `"state": "IN_PROGRESS"`, `"category": "SECURITY"`). Never return raw SN labels (e.g. `"1 - High"`, `"In Progress"`) or `{id, label}` objects. Map the SN id (integer or string key) through the domain label map in the service layer. If the SN id is not present in the map, leave the field `nil` rather than falling back to the raw label.

## Error types (`internal/apierror`)

| Type                    | HTTP status | When to use                              |
|-------------------------|-------------|------------------------------------------|
| `*ValidationError`      | 400         | Invalid input supplied by the caller     |
| `*NotFoundError`        | 404         | Requested resource does not exist        |
| `*ServiceUnavailableError` | 503      | Downstream dependency temporarily down   |

`apierror.WriteJSON(w, status, msg)` writes `{"code": <status>, "message": "<msg>"}`.

**Machine-readable `errorCode`.** The `message` is wording for people and changes as it is improved, so a client must never branch on it. A refusal a client has to tell apart from the others of its status carries a stable `errorCode` string beside the message: `{"code": 409, "message": "...", "errorCode": "change_request_on_hold"}` (`apierror.ErrorResponse.ErrorCode`, written by `apierror.WriteJSONWithCode`; omitted when there is none, so an unnamed refusal's body is exactly what it always was). `*ConflictError`, `*ForbiddenError` and `*ValidationError` have a `Code` field (set where the refusal is raised, `Code: apierror.CodeChangeRequestOnHold`; `writeServiceError` writes it). Rules: **no database change** (it is attached in code, nothing is stored); the status and the message of the refusal are untouched by naming it; the constants live in `internal/apierror/codes.go`, are lower `snake_case`, are **only ever added to, never renamed or reused for another meaning** (`TestCodes_AreStableLowerSnakeCase` pins them), and the OpenAPI `ErrorResponse.errorCode` description lists them (deliberately not a closed enum, so a client treats a value it does not know as "no more specific than the status"). The customer portal's PATCH `/change-requests/{id}` (a customer's answer or proposed implementation time) and the approvals decision route name these:

| Refusal | `errorCode` | Status |
|---|---|---|
| A proposed implementation time on a change request WSO2 has on hold (the answer itself is still possible) | `change_request_on_hold` | 409 |
| An answer that names the planned window the customer was shown (`expectedPlannedStartOn` / `expectedPlannedEndOn`, or a WSO2 response's expected window) when it is no longer the change request's window; nothing recorded | `change_request_schedule_changed` | 409 |
| An answer to an approval that is no longer pending: already answered (by the caller or a sibling contact), the change request has left the state the answer belongs to (`staleApprovalRefusal`), or no request for it is open | `change_request_approval_not_pending` | 409 |
| A proposed time on a change request that is not in Customer Approval, or that nobody has been asked to approve | `change_request_not_proposable` | 409 |
| A proposed time while an approval that is not the customer's is also being asked (the customer's own answer is still possible; only the proposal is refused) | `change_request_proposal_not_now` | 409 |
| A proposed time on a change request with no planned window to move (a proposal is a new start, the planned length is kept; the customer's answer is still possible) | `change_request_no_planned_window` | 409 |
| WSO2's acceptance of a stored time that no registered contact of the project is recorded as having proposed (written by someone at WSO2, left over from an earlier cycle, or a genuine proposal that a later write to the change replaced as its last writer): no staff action stands in for the customer's consent; proposing a different time still works | `change_request_proposer_not_recorded` | 409 |
| A registered contact holding no `REQUESTED` row on the customer stage that is LIVE (registered after the request went out, or a row of theirs cancelled directly): proposing, or answering on it. A request that was withdrawn (a sibling's answer settled the stage) leaves no live stage and is a 409 instead: `change_request_approval_not_pending` for an answer, `change_request_not_proposable` for a proposal | `change_request_not_asked` | 403 |
| Not a registered PORTAL_USER contact of the change request's project, the change request's own creator, a user who may not decide an internal stage, a field a customer may not set, a caller with no user record | `change_request_forbidden` | 403 |
| `POST /incidents` with an `assignmentGroupId` that is not an active support group of any service (a non-UUID value is a plain 400 with no code); nothing created | `incident_assignment_group_not_allowed` | 400 |
| `POST /incidents/{id}/specialist-handoffs` on an incident nobody is assigned to; nothing written | `incident_handoff_needs_assignee` | 409 |

`TestWriteServiceError_CarriesTheMachineReadableCode` (handler) and `TestChangeRequestErrorCodesIntegration_*` (repository, against a real database) pin each code to its refusal. customer-portal `backend-v2` and the CSM portal BFF pass the code through with the status they give it; the customer webapp classifies a refusal by it (`describeChangeRequestActionError`), and a 409 with a code it does not know, or none (an older entity-service), is "something went wrong, refresh", never "already answered".

**Never put `pgErr.Detail` verbatim in a `ValidationError.Msg`.** `writeServiceError`'s own comment states a `ValidationError`'s message is always safe to return to the caller as-is, but a Postgres foreign-key violation's `Detail` field quotes the real table and column name (e.g. `` Key (assigned_to_id)=(...) is not present in table "user". ``) — handing an API caller schema internals. When a `23503` can be attributed to a specific request field (e.g. via `pgErr.ConstraintName`, since none of this schema's inline `REFERENCES` get an explicit `CONSTRAINT` name, so Postgres's default `<table>_<column>_fkey` naming applies), name that field instead. See `change_request_repo.go`'s `changeRequestPatchFKField` map for the pattern. Several older `23503` handlers elsewhere in `internal/repository/` (`case_repo.go`, `time_card_repo.go`) still return `pgErr.Detail` this way — a known pre-existing gap, not newly introduced, and not yet fixed.

## Database migrations

Migrations live in `migrations/` as plain SQL files, numbered `NNNN_<description>.sql` (4-digit, single file, no separate `.up`/`.down`) — matching `operations/csm-sync-service`'s own convention exactly, since that service and this one migrate against the same shared Postgres database. This replaces the older `000NNN_<description>.up.sql`/`.down.sql` convention (6-digit, up/down pairs) this file used to document; every migration under the old convention was renumbered/consolidated into the new one, not left running side by side with it.

- **Each file is a complete, forward-only migration** — there is no scripted rollback. A change that needs undoing is a new forward migration, not a `.down.sql`. `IF NOT EXISTS`/`IF EXISTS` guards (already this repo's convention) make every file safe to re-run.
- **A migration file itself carries no tracking statement.** `make migrate` (Makefile) creates `csm_migration_applied_migration` (`filename TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now()`) if absent, then for each `migrations/*.sql` file, in the three-phase order below: skips it if its name is already in that table, otherwise applies it (`psql -f`) and only then records it with a separate `INSERT INTO csm_migration_applied_migration (filename) VALUES (...)` — this exactly mirrors `operations/csm-sync-service`'s own `make migrate` loop, since both services must track migrations against the same shared database the same way. `scripts/generate_schema_bootstrap.sh` (a combined-file generator for a from-scratch DB, also ported from that service, supporting `--since`/`--from`/`--to` for a delta) is the one thing that *does* append the tracking insert per migration — necessary there because a single concatenated file has no per-statement loop to do it externally. It writes **two** files, not one — see "The RLS migration track" below — a schema file and an RLS file, with the schema file's own header saying to run it first.
- **File order is NOT a plain alphabetical glob — three phases, always in this order:**
  1. Every 4-digit `NNNN_*.sql` file (the convention above), ascending.
  2. Every 6-digit `1NNNNN_*.sql` file numbered `100000` or above — the dedicated RLS migration track, see below.
  3. The legacy 6-digit `0NNNNN_*.up.sql` stragglers numbered below `100000` (`000020`–`000105`: old-style KB tables, `cloud_status_events`, `outage_communications` — predate the `NNNN_*.sql` convention and were never renumbered into it). `*.down.sql` files are rollbacks and are never applied by anything in this repo.

  A plain `migrations/*.sql` glob sorts every 6-digit file in the `000020`–`000105` range *before* `0001` (leading zeros: `"000020..."` < `"0001..."` as strings) — this is what `make migrate` and `scripts/generate_schema_bootstrap.sh` both actually did for a long time, and it is a real, not theoretical, failure mode: on a from-scratch database the dependencies these files need don't exist yet (e.g. `000087` triggers on `outage`, created by `0083`), and on a database that already has them applied by hand with no tracking row, the whole run stops dead on the first one with no way to reach anything after it — which is exactly how `000085_announcement_visibility_rls.up.sql` (now `100001_announcement_visibility_rls.sql`) was discovered blocking a real deploy. Both tools now build their file list as three separate sorted globs concatenated in the order above, and must stay in agreement with each other — `scripts/csm-compose/migrate-and-seed.sh`'s own `apply_pending_migrations` independently arrived at the identical phase-1-then-phase-3 shape (it has no RLS track of its own) for the same reason; read its comment for the historical reasoning this repo's own tools now also follow.
- **The RLS migration track (`migrations/1NNNNN_*.sql`, starting at `100001`)** is every migration that defines or supports an RLS policy: `CREATE POLICY` / `ALTER POLICY` / `ENABLE|FORCE ROW LEVEL SECURITY`, plus the `is_project_member()`-family helper functions that exist only to serve those policies. It is a **deliberately separate number space from the 4-digit schema sequence**, not a continuation of it — picking the next free 4-digit number for a new RLS migration is wrong; the next RLS migration is `100024` (increment from the current highest `1NNNNN` file), regardless of what the 4-digit sequence is up to. This exists because an RLS migration almost always needs its protected table to already exist, which the three-phase order above guarantees (phase 2 always runs after every phase-1 file) with no interleaving — but it is still the author's job to confirm a NEW RLS migration's own dependencies (the table it protects, any function it calls) are satisfied by "every current 4-digit file has already run," same as any migration depends on what came before it.

  Moved into this track, in one pass (`scripts/renumber_rls_migrations.sh`, a one-shot script, not meant to run again): `100001`–`100023` — everything that used to be `000085`/`0141`–`0154`/`0175`–`0178`/`0190` (both of them)/`0191_comment_work_notes_internal_only.sql`/`0205`. Every cross-reference comment between these files (`"migration 0147"`, `"0141's own"`, `"see 0175"`, ...) was updated to the new number at the same time — grepped and rewritten by hand, not a blind find-and-replace, since a bare 4-digit number can coincidentally appear in unrelated prose. `100024_change_request_project_links_rls.sql` was added in a second, follow-up pass (by hand, not the script): `0191_change_request_project_links.sql` originally created `change_request_deployment`/`change_request_environment`/`change_request_deployed_product` *and* enabled/policed them in the same file — the one genuinely mixed schema+RLS migration in this codebase, and the one file the renumbering script's own comment explicitly left alone. Once it was clear every other RLS statement lived in this track, the RLS half (the three `ENABLE`/`FORCE ROW LEVEL SECURITY` pairs and their nine policies) was cut from `0191` and moved to `100024`, leaving `0191` schema-only. This is safe precisely because `CREATE POLICY` has no dependency on another policy on the same table, or on `ENABLE`/`FORCE ROW LEVEL SECURITY` having already run against it — `100024` runs after `100023` (`change_request_deployment`'s own extra `UPDATE` policy, added separately), and that ordering has no effect on the end state. **Still left out, for a different reason:** the `000020`–`000105` legacy cluster above, which is not RLS at all and — for the `000020`–`000027` KB sub-range specifically — references tables (`products`, `users`, `cases`, plural) that have never existed in this schema, so renumbering it needs its own dependency audit against real database state, not a rename.

  Every migration in this track is idempotent by construction: `DROP POLICY IF EXISTS` immediately before each `CREATE POLICY` (Postgres has no `CREATE POLICY IF NOT EXISTS` — this is the only way), `ALTER POLICY` (idempotent on its own, replaces the expression in place), or an introspection-driven `DO` block that only acts on whatever is actually still unfixed. This is what makes the rename itself safe: whether or not a given policy's effect was already live in production under the old filename (most were, applied by hand historically — see `scripts/record_manually_applied_rls_migrations.sql`'s own doc comment), re-applying it once more under the new, previously-untracked name is a harmless no-op, never a hard failure.

  `make migrate` also writes two `dist/` review bundles on every run — `dist/rls_migrations_<timestamp>.sql` (phase 2 only) and `dist/schema_migrations_<timestamp>.sql` (phases 1 and 3) — of whatever that run *actually applied*, not the full history, so a deploy has a standalone artifact of exactly what security-policy SQL shipped, separate from everything else. `scripts/generate_schema_bootstrap.sh` mirrors this with its own two output files, `schema_bootstrap_<timestamp>.sql` and `rls_bootstrap_<timestamp>.sql`, for the full-history case — the schema file's own header says to run it first. Both tools skip writing a bundle/file entirely when a run or range has nothing for that bucket, rather than producing an empty one.
- **Numbers `0001`–`0102` are a byte-for-byte, contiguous mirror of `operations/csm-sync-service`'s own `migrations/0001`–`0102`**, including its control-plane tables (`migration_job`/`migration_run`/`sync_checkpoint`/`schema_version`, renamed to the `csm_migration_` prefix at `0091`) — entity-service's own Go code never queries those tables, but the file is kept here anyway so `make migrate` produces the *identical* resulting schema whichever repo it's run from, not just an overlapping subset. A handful of these (e.g. `0025`/`0033`/`0098`) are no-ops against this repo's own already-correct `CREATE TABLE` statements (guarded by `IF EXISTS`/`IF NOT EXISTS`/an already-true condition) — kept anyway, for the same reason. Beyond `0102`, this repo has its own entity-specific migrations that only exist on this side (`0103`+ covers GitHub integration, announcement requests, onboarding steps, the Team Schedule tables, and more — none of it sync-service's concern) — **but a shared-table migration from sync-service is still pulled in verbatim under its own real filename whenever one lands, even at a number this repo has already used for something else of its own.** `0090_outage_affected_ci_table.sql` and `0103`–`0108` (`product_name_unit_unique`, `project_add_onboarding_owner`, `product_version_deployment_profile_unique`, `incident_category_add_missing_values`, `incident_resolution_code_add_resolved_by_caller`, `case_cause_add_user_mistake`) are exactly this: sync-service migrations mirrored in unchanged, coexisting at the same leading number as this repo's own unrelated files there — normal per "Duplicate migration numbers are normal here" in the top-level `cs-tools/CLAUDE.md`, since the tracking key is the full basename. **Never rename a mirrored file to avoid the collision or to fit this repo's own sequence** — the filename is what `csm_migration_applied_migration` tracks it by, so a rename makes `make migrate` treat an already-applied sync-service migration as brand new and re-run it from scratch against a database where the real, differently-named version already ran.
- **Mirroring a file means copying its SQL, never its license header.** `operations/csm-sync-service` is a proprietary repo and every file there opens with WSO2's proprietary "All Rights Reserved" copyright block; this repo is the open-source mirror (`fork-repos/OpenSource/cs-tools`) and every file here — no exception, migrations included — opens with the Apache 2.0 header instead (see any existing migration for the exact text). A plain `cp` of a new file from sync-service carries the wrong header over; this was missed across ~30 files in one pass before being caught and fixed in bulk (`592fcb844`). When adding a migration that's missing here entirely, replace the copyright block (everything up to the first blank line) with this repo's own Apache header before saving it — never copy the file as-is. A sync-service file with no header at all (some genuinely have none) still gets the Apache header added, matching every other file in this directory.
- **Whenever a new migration touches a shared table (not something entity-service-only), check `operations/csm-sync-service/migrations/` directly for the next real number before picking one here** — its migrations are the authoritative record of what actually runs against the shared database, and it has continued past whatever this file's own highest number was at any given time. Picking a number here that sync-service has already used for something else creates two same-numbered-but-different migrations across the two repos; `make migrate` from either repo would then apply both under different filenames with no conflict *detected*, silently leaving whichever repo didn't get involved missing the other's columns/tables. When sync-service adds a migration for a table entity-service also cares about (or its own control-plane numbering advances), mirror the file here at the same number, the same way `0101`/`0102` (`account_support_fields`/`work_item_feedback_table`) were pulled in.
- **The identical collision can happen entirely within this repo, with no other service involved.** Two branches cut from the same base each see the same "current highest number," each add their own next-numbered file, and both PRs merge cleanly — git sees two different filenames, so there's no merge conflict to catch it. The result is the same silent, undetected collision as the cross-repo case above: two unrelated migrations sharing one number, `make migrate` applies both under their own filenames without complaint, and the numbering no longer identifies one unambiguous point in the sequence. Rebase onto the target branch's actual latest `migrations/` state before opening a migration PR, and check for a same-number collision as part of reviewing one — this repo has no CI check enforcing unique leading numbers today.
- **`ALTER TYPE ... ADD VALUE` migrations stay the only statement in their file** — it cannot run in the same transaction as a later statement that uses the new value, and every file here is expected to be applied with plain autocommit (never wrapped in `BEGIN`/`COMMIT`, never run with `psql -1`/`--single-transaction`).

Each migration creates its PostgreSQL enums, sequences, and tables in a single transaction (aside from the `ALTER TYPE ... ADD VALUE` exception above). Apply them in ascending order before starting the service — `make migrate` does this.

Key conventions enforced at the DB level:
- Primary keys are `UUID DEFAULT gen_random_uuid()`
- Human-readable IDs (e.g. `CASE-001`, `WSO2-001`) are generated from dedicated sequences via column defaults
- Enum types (e.g. `case_state_enum`, `case_priority_enum`) enforce valid values at the DB level; Go enum validation in the service layer is an additional guard
- Triggers enforce relational constraints that foreign keys alone cannot express (e.g. deployment must belong to the same project as the case)
- **Table names are always singular** (`case`, `user`, `comment`, `product_vulnerability`, `case_attachment`, ...), never plural (`cases`, `users`, `case_attachments`). A plural name (`case_attachments`) has been introduced by mistake before and had to be renamed later — check this before adding a new `CREATE TABLE`.
- **Timestamp columns always use the `_on` suffix** (`created_on`, `updated_on`, `resolved_on`, `started_on`, `due_on`, ...), never `_at` (`created_at`, `updated_at`). This mirrors the JSON `On`-suffix convention under "Domain types" below — the DB column and the wire field should read the same way. Several migrations (`alert_incident_mapping`, `event_publish_failures`, the now-removed `sla_clocks`, `case_attachment`, `scheduled_task_run`, `sn_writeback_failures`, `announcement_requests`) used `_at` before being fixed — check this before adding a new `TIMESTAMPTZ` column.

## OpenAPI spec

`openapi.yaml` is the source of truth for the API contract.

- Error responses reference `$ref: '#/components/schemas/ErrorResponse'`
- Path parameters that accept UUIDs must declare `format: uuid`
- Every writable endpoint (POST, PATCH) needs 400 and 404 responses in addition to the success response
- Schema names should match the Go domain type names (e.g. `CreateCaseRequest`, `Case`)

## Connection pool settings

Tuned via `config.Config`, applied by `internal/db.NewPool`. Each is env-configurable (`internal/config/config.go`); the values below are what an unset deployment gets — identical to what this file used to hardcode before these existed:

| Setting             | Env var                       | Default |
|---------------------|--------------------------------|---------|
| Max connections     | `DB_POOL_MAX_CONNS`            | 20      |
| Min connections     | `DB_POOL_MIN_CONNS`            | 2       |
| Max conn lifetime   | `DB_POOL_MAX_CONN_LIFETIME`    | 30 min  |
| Max idle time       | `DB_POOL_MAX_CONN_IDLE_TIME`   | 5 min   |

`DB_POOL_MAX_CONNS` falls back to its default on an unset, non-numeric, or non-positive value (a pool that may open no connections at all can never serve a single query). `DB_POOL_MIN_CONNS` falls back the same way **except zero is accepted** — pgxpool genuinely permits a minimum of 0 (a deployment that doesn't want to retain any idle connections) — same fail-safe-to-default posture `getDurationOrDefault` already uses for every duration-shaped env var here, now shared by `getInt32OrDefault`. An invalid value for any of the four surfaces through `Config.Validate()` at startup (`loadErr`), the same mechanism `SERVER_READ_TIMEOUT`/etc. already use.

## Pagination response conventions

All search responses — regardless of data source — must use `total` (not `totalRecords`) as the JSON field name for the count of matched records. This applies to every `SearchXxxResponse` struct in `internal/domain/entity.go`.

ServiceNow integration responses from Choreo use `totalRecords` internally (in the private `snXxxResponse` structs inside the `sn_*` service files). Always map that value to the `Total` field of the domain response before returning:

```go
return domain.SearchFooResponse{
    Foos:   views,
    Total:  snResp.TotalRecords, // map SN field → domain field
    Limit:  req.Pagination.Limit,
    Offset: req.Pagination.Offset,
}, nil
```

## ServiceNow data source (`sn_*` services)

ServiceNow uses 32-character hex sysids (e.g. `abc123...`) while the rest of the platform uses standard UUIDs (`xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx`). Conversion helpers live in `internal/service/sn_id.go`.

**Rules — apply without exception:**

- **Outbound (request to SN):** convert every UUID to a sysid with `uuidToSysid()` / `uuidsToSysids()` before including it in the SN payload.
- **Inbound (response from SN):** convert every ID field back to a UUID with `sysidToUUID()` before populating the domain response struct. This includes every ID in every response type — cases, comments, projects, deployments, deployed products, etc.

Missing a `sysidToUUID()` call on a response ID means callers receive a bare sysid they cannot use to call back into the entity service.

**SN payload field types must match what the Choreo Ballerina integration service expects.** The public domain API and the `sn_*` payload structs are separate layers with different representations:

- **String enum → integer key:** ServiceNow choice-list fields use integer keys (`typeKey`, `stateKey`, etc.) in the Choreo API even when the domain exposes string enums (e.g. `"primary_production"`). Add a `xxxToKey map[domain.XxxType]int` in the SN service file (see `deploymentTypeToKey` in `sn_deployment_service.go`) and look up the integer before populating the SN payload. Never pass a string directly into a field the Choreo API defines as an integer — it will fail at runtime with a Ballerina data-binding error.
- **Before adding a new writable SN endpoint**, read the existing `sn_*` payload structs for that entity (or a similar one) to confirm which fields Choreo expects as integers vs strings. Cross-reference the Choreo API contract to identify which choice-list fields require integer keys.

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

## Work state and resolution code on non-case types (migration 0184)

PR #2289 made `UpdateCase` write the right extension table for each case-like
type, and rejected `severity`/`workState`/`resolutionCode` for every type but
`case`. ServiceNow disagrees for two of the three: every case-like record lives
in `sn_customerservice_case`, and on wso2sndev in-progress service requests,
engagements and security report analyses carry `u_work_state` (1 = Ongoing,
2 = Paused), and closed ones carry `resolution_code`. Announcements carry
neither. Severity (`priority` 9–14) is effectively case-only; service requests
use `priority` 1–4, a different scale, which this does not model.

With `workState` rejected, the portal's Start progress left a service request
in Work in Progress with an empty work state, shown as "Paused", and public
replies stayed locked, since both the BFF and the webapp require `ongoing`.

- **Migration 0184** adds `work_state case_work_state_enum` and
  `resolution_code case_resolution_code_enum` (the "case" enum types) to
  `service_request`, `engagement` and `security_report_analysis`. Applied by
  hand like 0179-0181; the sync service does not create or fill them yet.
- **`validateUpdateCaseFieldsForType`**: `severity` stays case-only;
  `workState`/`resolutionCode` are rejected only for announcements.
- **Update queries** for the three types write both columns (`$5`/`$6`) and
  return `work_state`. `caseLikeExtensionUpdate` builds the statement and
  arguments for every non-case type, shared by `UpdateCase` and the
  one-Ongoing path.
- **One Ongoing per engineer** now spans case, service request, engagement and
  security report analysis (`workStateWorkItemTypes`), matching the webapp's
  own conflict lookup, which searches every case-like type.
- **Reads** (`GetCaseByID`, `SearchCases`, the `workState` filter and
  aggregate) use `caseLikeWorkStateColumn`/`caseLikeResolutionCodeColumn`.
- **Dual write** needed no change: the ServiceNow mirror for state, work state
  and resolution fields already PATCHes the shared case record, whatever its type.

## Incident report flows (migration 0181)

Ports two ServiceNow flows, both "Incident Updated where State changes to X", one step each:

| SN flow | Trigger | Postgres effect |
|---|---|---|
| Create Incident Report Task | state → `IN_PROGRESS` | inserts `work_item` (type `INCIDENT_TASK`, number from `next_portal_work_item_number()`) + `incident_task`: subject `[Incident Report] Create the incident report for <number>`, service / assignment group / assignee copied from the incident, priority `CRITICAL`, type `INCIDENT_REPORT`, state `OPEN` |
| Incident Report Generator | state → `RESOLVED` | overwrites `incident.incident_report` with SN's HTML template: number, priority label, created time (UTC) filled; Timeline … Next Steps left as `-` |

**Postgres only, by design.** In dual-write mode ServiceNow's own flows keep writing ServiceNow;
this writes the side the portal reads. It never calls ServiceNow (the drainer has no user token,
and SN has no incident-task create endpoint).

**Mechanism.** 0181 attaches 0051's `trg_event_outbox` to `incident` (AFTER UPDATE only — like
SN, an incident *inserted* already In Progress creates no task). `IncidentReportDrainer`
(`internal/service/incident_report_service.go`) reads `entity_type = 'incident'` rows.

**Unlike the CR / cloud-status drainers, nothing is marked done at claim time.** Each row is
locked (`FOR UPDATE SKIP LOCKED`), applied, and marked published in ONE transaction; a crash or
failed write rolls all of it back and the row is retried. 0181 adds `attempts`, `last_error`,
`last_attempt_on` to `event_outbox` for this: backoff 30s doubling to a 1h cap, parked after
`IncidentReportMaxAttempts` (10, ≈3h). Re-drive a parked row with
`UPDATE event_outbox SET published_on = NULL, attempts = 0 WHERE id = …`.

The generator's own write is an incident UPDATE too, so it lands in the outbox — with only
`incident_report` in its diff, which the drainer acknowledges as a no-op. Do not "fix" that by
filtering in the trigger.

**No on/off switch, like the ServiceNow flows.** The drainer starts whenever there is a database
pool (`INCIDENT_REPORT_POLL_INTERVAL`, default 5s, is the only setting) — even with
`DATA_SOURCE=servicenow`, because a drainer that is off lets the trigger's rows pile up and replays
them as stale tasks when it comes on. Always running means there is never such a backlog, so there
is no start cutoff and no age limit: a change is applied however late, and an outage only delays.

Tests: `incident_report_service_test.go` (unit), `incident_report_integration_test.go`
(`INCIDENT_REPORT_TEST_DSN`, real DB with all migrations: both flows, rollback, backoff, retry).

### [WSO2 Cloud Ops] Post resolution tasks (migration 0188)

Runs in the same Resolved handler, after the report, in the same transaction. SN condition:
service Choreo or Asgardeo, state changes to Resolved. **Deliberate divergence:** the alert tasks
keep that service limit, but the workaround problem is created for an incident on **any** service
(product decision, 2026-10-06). Every block is an independent If on the incident as it is now:

| Condition (`resolution_code`) | Effect |
|---|---|
| `FALSE_ALARM` | incident_task `[Alert Task][Falser Alarm] <number> alert is a false alarm` (SN's spelling), `CRITICAL`, group WSO2 SRE Team |
| `DUPLICATE` or `DUPLICATE_ALERT` | `[Alert Task][Duplicate Alert] <number> alert is a duplicate`, `CRITICAL`, WSO2 SRE Team. Both spellings are SN's one "Duplicate" choice: the sync writes `DUPLICATE_ALERT`, the portal `DUPLICATE` |
| `NOT_ACTIONABLE_ALERT` | `[Alert Task][Not Actionable Alert] <number> is not an actionable alert`, `HIGH`, WSO2 SRE Team |
| `SOLVED_WORK_AROUND` and no `problem_id` | problem `Fix the root cause of <number>` with the incident's service, impact, urgency and priority (0188 adds `problem.service_id/impact/urgency`), `incident_id` = the incident, group Choreo Special Ops (Choreo), Asgardeo Operations Team (Asgardeo), otherwise the incident's own assignment group (none if it has none); then `incident.problem_id` = it |

**Dual-write (`postgres-servicenow-dual-write`): the workaround problem is written to both
stores, by the resolve request, not this flow.** A problem that exists only in Postgres gets a
CS-PORTAL number and cannot be moved through its states (every problem transition is
ServiceNow-first, by id: the PATCH 404s). The flow has no user, and the CSM API needs the caller's
`x-user-id-token`, so `UpdateIncident` creates it (`workaround_problem.go`): when the request moves
the incident to Resolved as Solved (Workaround) and it has no problem, `createProblemSNFirst`
(subject + primary incident → ServiceNow's id, PRB number and priority, stored as-is), then
`ProblemRepository.LinkWorkaroundProblem` sets the group and `incident.problem_id` in Postgres; the
stored group is mirrored to the problem and `problemId` rides the incident's own mirror (ServiceNow's
`createProblem` sets `u_incident` but never `incident.problem_id`). **Both stores hold the same
values**: the CSM API takes no service, impact or urgency (discovery script 72; `ProblemUtils`
reads only subject/description/category/subcategory/priority/originCaseId/primaryIncidentId, and the
Priority Problem Lookup overwrites priority), so neither store gets the incident's -- that needs a
`ProblemUtils` change first. A failure is logged and never undoes the resolve.
`NewDualWriteIncidentReportService` (main.go) runs this flow without the problem block. Sending
`problemId` with the Resolved state in one ServiceNow update also keeps ServiceNow's own active
copy of this flow from creating a second problem (its block 8 needs an empty `problem_id`). Reads
stay on Postgres.

The services and groups are SN sys_ids as Postgres UUIDs, constants in
`incident_report_service.go`. A group missing from the database leaves the record unassigned
rather than failing the change (the insert looks the id up). **Not ported:** the runbook block
(`u_runbook_solve_the_issue = 2` and not a workaround → `[Runbook Task] Modify the runbook`):
the field has no column and no portal input. `MissingSchema` also checks 0188's columns.

Tests: `post_resolution_tasks_test.go` (unit), `post_resolution_tasks_integration_test.go`.

## Case search `excludeFields`

`SearchCasesRequest.ExcludeFields` (`entity.go`) lets a list leave a heavy field out of every row. Only
`"description"` is supported (rich text, megabytes on some cases; a 20-row page was ~1.25 MB, almost all
of it descriptions); anything else is a 400 from `validateSearchExcludeFields`, which both the Postgres
and the ServiceNow-backed `SearchCases` call. Default (field absent) is byte-for-byte unchanged:
`SearchCaseView.Description` keeps its no-`omitempty` tag, so an excluded description serialises as
`null`, the same as a case with none. On Postgres `caseRepo.SearchCases` swaps `wi.description` for
`NULL::text` in the page query, so the column is never read, with the scan shape unchanged; the WHERE
clause is untouched. The ServiceNow service cannot ask upstream to omit it, so it drops the value in Go.
`/cases/search` only: aggregate, announcement-registry and every other search ignore it.
