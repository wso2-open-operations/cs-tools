# Configuration and operations

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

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
| `UPSTREAM_CLIENT_TIMEOUT` | no | `60s` | Still parsed and validated (must be > 0), but nothing reads it since the ServiceNow HTTP client was removed |
| `EVENT_HUB_BROKER` | no | — | Kafka-compatible bootstrap address; feature-gates `EventPublisherService` (see "Event Hub publishing" below) |
| `EVENT_HUB_CONNECTION_STRING` | no* | — | Event Hub namespace Shared Access Policy connection string. *Required once `EVENT_HUB_BROKER` is set |
| `EVENT_HUB_TOPIC` | no* | — | Event Hub (Kafka topic) name. *Required once `EVENT_HUB_BROKER` is set |
| `EVENT_PUBLISHING_ENABLED` | no | `false` | Must be `"true"` for `EventPublisherService` to actually get constructed, even with `EVENT_HUB_BROKER` fully configured — a separate safe-by-default kill switch |
| `SALES_ENTITY_BASE_URL` | no* | — | REST `sales/sales-entity-service` base URL (not GraphQL `sales/entity-graphql-service`). *Required once any `SALES_ENTITY_*` var is set |
| `SALES_ENTITY_TOKEN_URL` | no* | — | OAuth2 token endpoint (client_credentials grant) |
| `SALES_ENTITY_CLIENT_ID` | no* | — | Choreo connection client id |
| `SALES_ENTITY_CLIENT_SECRET` | no* | — | Choreo connection client secret |
| `SALES_ENTITY_SCOPES` | no | — | Optional space-separated OAuth2 scopes for REST `sales/sales-entity-service` |
| `GIT_INTERNALS_ENABLED` | no | `false` | Must be `"true"` to register the git-internals routes (`POST /cases/{id}/product-work-items`, internal only). Also needs a pool and `ENGINEERING_ENTITY_BASE_URL`. Off means the routes are **not registered at all** |
| `GIT_INTERNALS_BOT_LOGINS` | no | — | Comma-separated GitHub logins of the portal's own accounts. A comment they post on a linked product discussion never counts as its first response (comments only; their issue and board events are applied). Echoes of portal comments are also recognised through `github_command`, so the list is a second guard; **set it to the bot account(s) the engineering entity writes as** (startup logs a WARN while it is empty and git internals is active). `github-project-automation[bot]` is never ignored even if listed. Entries with spaces or `<>"'@/\` refuse to start |
| `GIT_INTERNALS_WEBHOOK_HOOKS` | no | — | Comma-separated `org/hookId` pairs (for example `wso2-enterprise/123456789`) of the GitHub organisation webhooks whose failed deliveries `POST /product-work-items/webhook-redeliveries` asks GitHub to deliver again. Empty = not configured (that route answers `{"skipped":"not_configured"}`). Blank entries are ignored; an entry with no slash, a non-numeric or non-positive id, an empty org, or characters outside `[A-Za-z0-9._-]` in the org refuses to start when `GIT_INTERNALS_ENABLED=true`; with it off the value is ignored (startup WARN) |
| `GIT_INTERNALS_COMMAND_INTERVAL` | no | `10s` | How often the git-internals write-back worker delivers queued portal actions (comment, move to WOW, close) to GitHub. Runs only where the git-internals routes are registered |
| `GIT_INTERNALS_CONTENT_CACHE_TTL` | no | `15m` | How long `GET /product-work-items/{id}/content` keeps a discussion's live GitHub content (issue body, comments) in memory, per process. `0` turns the cache off (every read goes to GitHub, no stale fallback). Negative or unparseable gives the default with a startup WARN. Delivery and webhooks evict an entry early through `github_issue_link.content_changed_on` |
| `GIT_INTERNALS_LEAD_DASHBOARD_CACHE_TTL` | no | `30s` | How long the product-lead dashboard reads (`GET /product-work-items/lead-dashboard` and its `/timeseries` and `/items`) reuse the product discussion rows, mappings, SLA policies and status map they loaded, per process. `0` turns the cache off. Negative or unparseable gives the default with a startup WARN. The SLA standing is computed per request and never cached; `POST /product-work-items/sla-snapshots` never reads the cache |
| `ENGINEERING_ENTITY_BASE_URL` | no* | — | WSO2 engineering entity service base URL. *Required when the gate is on or any `ENGINEERING_ENTITY_*` var is set |
| `ENGINEERING_ENTITY_TOKEN_URL` | no* | — | OAuth2 token endpoint. Token URL, client id and client secret are all-or-none; with none set the client sends no `Authorization` header (local use) and startup logs a WARN |
| `ENGINEERING_ENTITY_CLIENT_ID` | no* | — | OAuth2 client id |
| `ENGINEERING_ENTITY_CLIENT_SECRET` | no* | — | OAuth2 client secret. Secret |
| `ENGINEERING_ENTITY_SCOPES` | no | — | Optional space-separated OAuth2 scopes |
| `ATTACHMENT_VIA_PORTAL_MAX_MB` | no | 16 | Largest file sent through the portal backend, in megabytes (named `ATTACHMENT_MAX_MB` before, which still works) (1 MB = 1 MiB; a decimal is allowed). Provisional. An unparseable, non-positive or above-100 value falls back to the default (hard ceiling 100 MB). The older `ATTACHMENT_MAX_BYTES` (bytes) still works when the MB one is unset |
| `INLINE_IMAGES_TOTAL_MAX_MB` | no | 1 | Total size of all images in ONE comment or description, in megabytes (at most 5 images, `service.MaxInlineImagesPerContent`); one image can be at most that big too, there is no separate per-image setting. Same fallback rule, hard ceiling 25 MB; the older `INLINE_IMAGES_TOTAL_MAX_BYTES` still works |
| `CSM_MIGRATION_MEMBERSHIP_REGISTRATION_ENABLED` | no | `true` | On unless `"false"`. Needed for `POST /users/me/memberships/register` to be registered at all (see "Membership registration" below). Off = the route 404s and nothing on that path can write to Salesforce |
| `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED` | no | `true` | On unless `"false"`. Needed for `POST /salesforce/events` to act on `Project_Contact__c`/`Contact` envelopes, the Contact writer included (see "Salesforce membership ingest" and "The Contact writer" below). The Account branch is unaffected |
| `CSM_MIGRATION_SALESFORCE_ACCOUNT_INGEST_ENABLED` | no | `true` | On unless `"false"`. Needed for `POST /salesforce/events` to act on `Account` envelopes; off, they are acknowledged and ignored. Set `"false"` while the legacy sync still writes `account`. The upsert resolves the row by `sf_id` (not unique since migration 0095), then links a same-`number` row with no `sf_id`, then inserts; a value Salesforce sends empty clears its column; see "Salesforce Account ingest" for the full column set |
| `CSM_MIGRATION_SALESFORCE_OPPORTUNITY_INGEST_ENABLED` | no | `true` | On unless `"false"`. Needed for `POST /salesforce/events` to act on `Opportunity` envelopes (`sf_opportunity` plus its `sf_opportunity_product` line items, see "Salesforce Opportunity ingest" below) and `Linked_Opportunity__c`, `Invoice__c` and standalone `OpportunityLineItem` envelopes (`sf_opportunity_link`, `sf_invoice`, `sf_opportunity_product`); off, they are acknowledged and ignored. Set `"false"` while csm-sync-service still copies these tables from the legacy source: the two writers use different row ids and `sf_id` is not unique, so both on means duplicate rows |
| `CSM_MIGRATION_SALESFORCE_PROJECT_INGEST_ENABLED` | no | `true` | On unless `"false"`. Needed for `POST /salesforce/events` to act on `Project__c` envelopes (see "Salesforce Project ingest" below); off, they are acknowledged and ignored. Update-only unless the insert switch is on too |
| `CSM_MIGRATION_SALESFORCE_PROJECT_INSERT_ENABLED` | no | `true` | On unless `"false"`. With the project flag on, lets the Project ingest and `EnsureProject` insert projects CSM does not have. Set `"false"` while csm-sync-service still inserts `project` rows (different id schemes and a UNIQUE `key`: its insert would fail forever) |
| `CSM_MIGRATION_SALESFORCE_PARTNER_INGEST_ENABLED` | no | `true` | On unless `"false"`. Needed for the partner-link refresh (`account_relationship` "Is Partner Of" / "Is Customer Of") to run after Account events and partner-contact membership events, and for `POST /salesforce/accounts/{sfId}/refresh-partners` to be registered (see "Salesforce partner relationships" below). Set `"false"` while csm-sync-service still copies `account_relationship` from the legacy source |
| `CSM_ACP_REOPEN_ENABLED` | no | `false` | Must be `"true"` for the ACP reopen check to run after `Project__c` / `Invoice__c` events (see "ACP reopen" below). Also needs a pool and the `SALES_ENTITY_*` client. Independent of the ingest flags |
| `CSM_ACP_REOPEN_DRY_RUN` | no | `true` | The reopen check decides and logs `acp reopen: dry run, would reopen`, and writes nothing. Only an explicit `false` turns it off; an unparseable value keeps it on |
| `CSM_ACP_REOPEN_TEST_PROJECT_SF_ID` | no | — | When set, the reopen check acts on this one Salesforce project only (15- or 18-character id). For staging tests |
| `ACP_INTERNAL_EMAIL_DOMAINS` | no | `@wso2.com` | Comma-separated domains the "Back to Open state" notice may go to. Each must start with `@` (it is matched as a suffix, so `wso2.com` would admit `someone@notwso2.com`); `Validate` refuses anything else. Add a domain here, not in code, when internal addresses move to another one |
| `ACP_REACTIVATION_POLL_INTERVAL` | no | `5s` | How often `ProjectReactivationDrainer` looks for queued "Back to Open state" notices. Its own setting, so tuning `INCIDENT_REPORT_POLL_INTERVAL` never changes it |
| `CSM_AUDIT_LOG_ENABLED` | no | `false` | Registers `POST /audit-log/maintenance`, the audit log's upkeep, and the CSM portal's audit log screen API (`/audit-log/search`, `/audit-log/tables...`); see "Audit log maintenance" below. Off = the routes are not registered and answer 404, and nothing runs. Parsed as a boolean; an unparseable value keeps it off, with a warning. Turn it on only once migration `0295` is applied and the database role has `EXECUTE` on the audit functions, then turn on csm-scheduled-tasks' `AUDIT_LOG_MAINTENANCE_ENABLED` |
| `CSM_AUDIT_LOG_MONTHS_AHEAD` | no | `3` | Months past the current one that get an audit log partition when `POST /audit-log/maintenance` runs (see "Audit log maintenance" below). Must be 2 to 24: below 2 the log's own health check reports a problem every day. Any other value falls back to 3, with a warning naming it |
| `CSM_AUDIT_LOG_RETENTION_MONTHS` | no | `18` | How long audit rows are kept. Each weekly `POST /audit-log/maintenance` run deletes (detaches and drops) the monthly partitions that ended at least this many months ago; nothing is archived. Must be 12 to 120: the floor stops a typo from deleting recent history. Any other value falls back to 18, with a warning naming it |
| `SALESFORCE_INGEST_RETRY_INTERVAL` | no | `5m` | How often the Salesforce ingest retry worker re-runs memberships whose DATABASE step FAILED because their project or account was not in CSM yet, and how old such a failure must be before it is re-run (see "Salesforce ingest ledger and the delayed-retry job" below). `0` disables the job, and so does an unparseable or negative value (logged as a warning; it fails closed rather than falling back to `5m`). Only runs when `CSM_MIGRATION_SALESFORCE_MEMBERSHIP_INGEST_ENABLED=true` |
| `CSM_MIGRATION_PORTAL_WRITES_ENABLED` | no | `true` | On unless `"false"`. Registers the four portal-driven membership write routes under `/projects/{id}/contacts` (see "Portal-driven membership writes" below). Also needs a pool and the full `SALES_ENTITY_*` set (`Config.HasPortalMembershipWrites`). Off means the routes are **not registered at all**, not 403 |
| `SALESFORCE_DEFERRED_WRITES_ENABLED` | no | `false` | Must be `"true"` to let a portal invitation survive a sales-entity-service outage: the rows commit with NULL `sf_id`, a `salesforce_write_request` row is recorded, and `salesforce.membership_write.requested` is published for this service's own consumer to finish (see "Deferred Salesforce writes" under "Portal-driven membership writes"). Also needs `HasPortalMembershipWrites` and `EVENT_HUB_BROKER` + `EVENT_PUBLISHING_ENABLED=true`; without them it is logged and stays off. Off = an outage fails the invitation with 503 as before |
| `SALESFORCE_WRITE_EVENT_HUB_TOPIC` | no | `salesforce-writes` | Topic the deferred-write **commands** are published to, consumed by sales-entity-service (`membershipwrite`). The Event Hub must exist or every deferred invitation's publish fails (recorded in `event_publish_failures`, the request stays unpublished) |
| `SALESFORCE_WRITE_RESULTS_TOPIC` / `SALESFORCE_WRITE_RESULTS_DLQ_TOPIC` | no | `salesforce-write-results` / `…-dlq` | Topics sales-entity-service **answers** on (`salesforce.membership_write.completed` / `.failed`) and this service's dead-letter copy of them. Both must exist |
| `SALESFORCE_WRITE_RESULTS_CONSUMER_GROUP` / `…_DLQ_CONSUMER_GROUP` | no | `entity-service-salesforce-write-results` / `…-dlq` | This service's consumer groups on the two results topics. Never shared with another component |
| `SALESFORCE_WRITE_RESULTS_RETRY_ATTEMPTS` / `…_RETRY_DELAY` | no | `3` / `2s` | Main results tier: attempts and fixed pause, then dead-letter. A result's handling waits on Sales Entity's REST reads and this database only; the **Salesforce** retry policy lives in sales-entity-service |
| `SALESFORCE_WRITE_RESULTS_DLQ_RETRY_ATTEMPTS` / `…_DLQ_RETRY_DELAY` / `…_DLQ_RETRY_MAX_DELAY` | no | `10` / `30s` / `15m` | Dead-letter results tier: exponential, capped. On its last attempt the request is marked FAILED naming the Salesforce ids it could not stamp (the Salesforce echo still stamps them) |
| `CSM_MIGRATION_CUSTOMER_ENGAGEMENT_INGEST_ENABLED` | no | `true` | On unless `"false"`. Registers `POST /customer-engagements/allocation-events` (Postgres-authoritative only); see "Allocation events" below |
| `CUSTOMER_ENGAGEMENT_FIREFIGHTING_TYPE_ID` | no | — | ServiceNow sys_id written as `engagement_type_id` on firefighting engagements created by allocation events. Unset skips creating them |
| `REDIS_URL` | no | — | `rediss://:<key>@<host>:<port>` (TLS, Azure Managed Redis); wins over `REDIS_ADDR`. Turns on the user cache (see "User cache (Redis)" below). `Validate` requires a `redis`/`rediss` scheme and a host, and never echoes the URL |
| `REDIS_ADDR` / `REDIS_PASSWORD` | no | — | Plain, non-TLS Redis for local runs. Either this or `REDIS_URL` makes `Config.HasRedis` true |
| `USER_CACHE_TTL` | no | `10m` | Backstop lifetime of a cached user; an unparseable or non-positive value falls back to `10m` |
| `PRODUCT_VULNERABILITY_META_CACHE_TTL` | no | `24h` | Backstop lifetime of the cached product/version options of `GET /products/vulnerabilities/meta`; deleted on a successful vulnerability sync; unparseable or non-positive falls back to `24h` |
| `INCIDENT_EXTRA_ASSIGNMENT_GROUP_IDS` | no | — | Comma-separated `"group"` UUIDs an incident may be created in although they support no service (e.g. the security operations group). Trimmed, empty entries ignored; a non-UUID entry refuses to start. Joins the incident-assignable set (create check + `supportGroupsOnly` picker); never case-alert route options. See "Incident assignment group on create" |
| `SERVICE_REQUEST_DEFAULT_SEVERITY` | no | `S4` | Internal severity (`S1`..`S4`, case-insensitive) a service request gets when created without one; unset = `S4`; any other value (`S0` included) refuses to start. Internal-only field (customers neither set nor see it), Postgres only, never sent to the backing data source, no SLA or event effect. A customer's or customer-portal-routed caller's explicit severity on create is dropped, on update it is a 403. Set via `PATCH /cases/{id}` `{severity}` by internal users and integration clients only; a case moved to a service request keeps it (`S0` is stored as `S1` with a `SEVERITY_DOWNGRADED` entry in the response's `warnings`; none becomes `S4`) |
| `INCIDENT_DEFAULT_SERVICE_ID` | no | — | UUID of the service whose support group a new incident gets when no `assignmentGroupId` is sent and its own service has no support group (logged WARN each time). Unset / missing / groupless: such incidents are created unassigned (logged ERROR). A non-UUID refuses to start; checked at startup, log only. See "Incident assignment group on create" |
| `ALERTING_VERSION` | no | `v1` | The SRE alert pipeline: `v1` off (the v1 alert services only); `hybrid` stores and decides every alert and logs the decision ("alert shadowed"), raising nothing; `v2` raises incidents. `hybrid` and `v2` need the database, `INCIDENT_DEFAULT_SERVICE_ID` and at least one cloud below (no Event Hub: the consumer calls the processor directly); `v2` also `ALERT_PROCESSOR_CALLER_ID`. Any other value refuses to start. See "SRE alert pipeline (v2)". Under `v1` with alert queues configured, startup logs `alert pipeline off`: the queues are not read |
| `ALERT_SERVICEBUS_CONNECTION_STRING` | no | none | A shared access policy's connection string (Listen) for the Azure gateway's Service Bus namespace; never logged. Unset leaves Azure out |
| `ALERT_SERVICEBUS_PRIORITY_QUEUES` / `ALERT_SERVICEBUS_STANDARD_QUEUES` | with Service Bus | none | Comma-separated queue names per tier; at least one each, no name twice (names ignore case) |
| `ALERT_SQS_PRIORITY_QUEUE_URLS` / `ALERT_SQS_STANDARD_QUEUE_URLS` | with SQS | none | Comma-separated SQS standard queue URLs per tier; at least one each, all in one region. None leaves AWS out |
| `ALERT_SQS_REGION` | no | from the first URL | The queues' region, for URLs that name none (a local stand-in) |
| `ALERT_SQS_ACCESS_KEY_ID` / `ALERT_SQS_SECRET_ACCESS_KEY` | no | default chain | An IAM user's keys, set together, with `sqs:ReceiveMessage`, `DeleteMessage`, `ChangeMessageVisibility`, and `SendMessage` on the dead-letter queue |
| `ALERT_SQS_DEAD_LETTER_QUEUE_URL` | with SQS | none | Where a message that cannot be read or stored goes, with its reason; nothing else keeps such a message, so SQS queues refuse to start without it. Not one of the alert queues |
| `ALERT_CONSUMER_CONCURRENCY` | no | `8` | Queue messages stored and decided at once (1-64); twice this must stay below `DB_POOL_MAX_CONNS` |
| `ALERT_PROCESSOR_CALLER_ID` | v2 | none | The `"user"` UUID alert-born incidents are raised by (alert-core's `CALLER_ID`) |
| `ALERT_PROCESSOR_MAX_INCIDENT_AGE` | no | `10m` | One incident per fingerprint for this window: an open incident created within it takes new alerts of its fingerprint; after it a firing alert raises a new incident; a resolving alert reaches the open incident whatever its age; `0` is no limit |
| `ALERT_RELATED_INCIDENT_WINDOW` | no | `2m` | How long after an incident of a fingerprint is resolved (or closed) a firing alert of it opens a new incident linked to it as its parent; it pages like any other. `0` links nothing; at most 7 days; a value that does not parse keeps the default |
| `ALERT_SMART_GROUP_WINDOW` | no | `2m` | How far either side of an incident's first alert its deployment panel (`GET /incidents/{id}/deployment-alerts`) looks for other alerts of the same service and environment. At most 1h; a value that does not parse keeps the default. Read only, so it applies under every `ALERTING_VERSION`. See "Smart incidents, slice 1" in `docs/specs/sre-alerts-v2.md` |
| `ALERT_SMART_INCIDENT_MODE` | no | `off` | Smart incidents: `off`; `shadow` (needs `hybrid` or `v2`) analyses and records each window's grouping, raising nothing; `on` (needs `v2`) raises one incident per group of two or more alert types with one root cause. Any other value refuses to start. See "Smart incidents, phase 2 part 1" in `docs/specs/sre-alerts-v2.md` |
| `ALERT_SMART_INCIDENT_POLL_INTERVAL` | no | `15s` | How often the worker windows new alerts and closes due windows; 1s to 5m |
| `ALERT_SMART_INCIDENT_BY_CALL` | no | `off` | Let a smart incident place calls: `on` or `off` (`true`/`false` accepted, anything else refuses to start). Off, its `incident.created` carries `suppressPaging` (Chat card and SLA clocks, no call, no ladder). Replaces `ALERT_SMART_INCIDENT_PAGE`, which is no longer read. Deploy csm-notification-service first |
| `ALERT_SMART_INCIDENT_AI_URL` | shadow/on | — | csm-ai-integration-service base URL, an http(s) URL with a host; https when the credentials below are set. Only cleaned alert fields are sent |
| `ALERT_SMART_INCIDENT_AI_TOKEN_URL` / `_CLIENT_ID` / `_CLIENT_SECRET` | no | — | OAuth2 client credentials for it; all or none; the token URL must be https |
| `<SOURCE>_ALERT_CONFIG` | no | per source | Each source transform's own settings, read as alert-ingestion reads them (`internal/alertsource`, `utils.AlertConfigRaw`) |
| `CR_STRICT_VISIBILITY_FROM` | no | — | RFC 3339 instant **with a zone**: change requests created at or after it are visible to a customer only when designated to them; earlier ones are "legacy" and keep today's visibility. Unset/empty = no cutover, every change request is legacy (the safe default and the rollback; a WARN is logged at startup). An unparsable value refuses to start. Set once per environment at release and never move it — see "Customer visibility and the cutover" |
| `MIGRATION_CASE_REPORT_HOLD_TAG` | no | `s_mig_hold` | Tag (ignoring case) for the weekly migration scan's "customer requested to hold" table |
| `MIGRATION_CASE_REPORT_ACCOUNTS_TAG` | no | `s_acc` | Tag (ignoring case) for its "waiting on accounts team" table |
| `MIGRATION_CASE_REPORT_TEAM_KEYS` | no | none | Team keys whose `group_email` the scan returns as recipients |
| `LONG_OPEN_CASES_REPORT_PROJECT_TYPES` | no | `Subscription,Managed Cloud Subscription,Cloud Support,Development Support,Professional Services` | Project type names (exact match) a case's project must have to be listed by `GET /reports/long-open-cases`. Blank falls back to the default |
| `OPEN_BEFORE_YESTERDAY_REPORT_PROJECT_TYPES` | no | `Subscription,Managed Cloud Subscription` | Project type names (exact match) that list a case, service request or security report analysis (each row carries `type`) in `GET /reports/long-open-cases?variant=open-before-yesterday` whatever its product. Blank falls back to the default |
| `OPEN_BEFORE_YESTERDAY_REPORT_PRODUCT_PROJECT_TYPES` | no | `Cloud Support` | Project type names that list a case in that variant only when the case has a product set. Blank falls back to the default |
| `LONG_OPEN_CASES_REPORT_EXCLUDED_TAGS` | no | `migrartion,migration-assistance` | Tag names (ignoring case) that remove a case from the long-open cases report. Blank falls back to the default |
| `HOLIDAY_CALENDAR_BASE_URL` / `HOLIDAY_CALENDAR_TOKEN_URL` / `HOLIDAY_CALENDAR_CLIENT_ID` / `HOLIDAY_CALENDAR_CLIENT_SECRET` | no* | — | Choreo connection to the calendar-events service the leave app reads holidays from (`GET /holidays`). All four or none (`Validate`). Unset: no holidays are fetched; the roster shows what is stored. See "Team Schedule public holidays" |
| `HR_ENTITY_BASE_URL` / `HR_ENTITY_TOKEN_URL` / `HR_ENTITY_CLIENT_ID` / `HR_ENTITY_CLIENT_SECRET` | no* | — | Choreo connection to the HR entity GraphQL service (the GraphQL endpoint URL), for each member's location. All four or none. Unset: every member falls back to their team's country |

\* `DB_USER`/`DB_PASSWORD`/`DB_NAME` are all required: `Config.Validate` fails
startup without them. (`NewRouter still tolerates a nil pool, which tests rely on.)

`CSM_TEAM_REGISTRY` and `CSM_USER_ROLES` are **not read here**. The team registry
and the assignable-role allow-list are organisation vocabulary and live in the CSM
portal backend (`apps/csm-portal/backend`), resolved once at startup. This service
holds no organisation vocabulary at all — do not reintroduce it.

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
  *PostgreSQL* outage; a no-pool deployment (tests only; `DB_*` are mandatory) has no PostgreSQL to be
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

Keys (all under `entity:v2:user:`; bump `v2` when a cached shape changes):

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

## Scheduled task runs

`scheduled_task_run` (migration `0108`, `internal/domain/scheduled_task_run.go`'s
`ScheduledTaskRun`, `internal/repository/scheduled_task_run_repo.go`,
`internal/service/scheduled_task_run_service.go`) is durable claim/retry
state for `operations/csm-scheduled-tasks` — a single Choreo Scheduled Task
that internally fans out to any number of independently-scheduled sub-crons
on one shared driver cadence. Like `event_publish_failures`, it has no
ServiceNow equivalent.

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

## Connection pool settings

Tuned via `config.Config`, applied by `internal/db.NewPool`. Each is env-configurable (`internal/config/config.go`); the values below are what an unset deployment gets — identical to what this file used to hardcode before these existed:

| Setting             | Env var                       | Default |
|---------------------|--------------------------------|---------|
| Max connections     | `DB_POOL_MAX_CONNS`            | 20      |
| Min connections     | `DB_POOL_MIN_CONNS`            | 2       |
| Max conn lifetime   | `DB_POOL_MAX_CONN_LIFETIME`    | 30 min  |
| Max idle time       | `DB_POOL_MAX_CONN_IDLE_TIME`   | 5 min   |

`DB_POOL_MAX_CONNS` falls back to its default on an unset, non-numeric, or non-positive value (a pool that may open no connections at all can never serve a single query). `DB_POOL_MIN_CONNS` falls back the same way **except zero is accepted** — pgxpool genuinely permits a minimum of 0 (a deployment that doesn't want to retain any idle connections) — same fail-safe-to-default posture `getDurationOrDefault` already uses for every duration-shaped env var here, now shared by `getInt32OrDefault`. An invalid value for any of the four surfaces through `Config.Validate()` at startup (`loadErr`), the same mechanism `SERVER_READ_TIMEOUT`/etc. already use.
