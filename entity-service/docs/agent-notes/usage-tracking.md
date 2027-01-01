# Instances and usage tracking

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

## Instances and usage tracking (deployment_node, hourly_usage_summary, daily_usage_summary, deployment_information)

Migration 000054 added a 6-table cluster mirroring ServiceNow's product usage
tracking (`deployment_node`, `deployment_information`, `hourly_usage_summary`,
`daily_usage_summary`, `monthly_usage_summary`,
`product_usage_map`) -- see that migration's own doc comment for the full
shape. `project_daily_summary` was dropped from this cluster (it never had a
consuming endpoint -- see the "not wired up" note below) to match the
identically-named table's removal from `operations/csm-sync-service`'s own
copy of this schema. It backs the "instance" concept
(`InstanceService`, `POST /instances/*`) and the two
`/deployed-products/{id}/metrics*` endpoints (`instance_repo.go`/`instance_service.go`;
`deployed_product_repo.go`/`deployed_product_service.go`).

**All five read paths (`InstanceService`'s own five methods, plus
`DeployedProductService.SearchDeployedProductMetrics`/
`SearchDeployedProductUsageCounts`) are always Postgres-backed**, by explicit product decision.
They need `deployment_node.deployment_number`/`product_version_id` and `deployed_product.product_id`
to agree with the real `deployment`/`deployed_product` rows for `instanceRefJoins`/
`resolveDeployedProductNodes` to resolve anything -- see those functions' own doc comments.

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

The product-consumption-tracking service (PCT) no longer talks to Postgres:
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
- **Projects can be searched and counted by licence download and published usage** (for the CSM
  portal's dashboards, `projects.md` PRJ-106/107). `POST /projects/search` and `/projects/aggregate`
  take `licenseDownloaded` (`project.consumption_tracking_file_generated_on` set or not),
  `licenseDownloadedFrom`/`To`, `usagePublished`, `usagePublishedFrom`/`To` and `usageSource`; the
  aggregate also groups by `licenseDownloaded` and `usagePublished` (one or two buckets, keys `true` /
  `false`, only those that have projects, and `maxGroups` folds the smaller into `othersCount`). A grouping
  refuses the filters it already splits the projects by (400: `licenseDownloaded` takes no `licenseDownloaded`
  or download window, `usagePublished` no `usagePublished`), because a dropped filter would draw both groups
  for a tile meant to show one, and "not downloaded" inside a window (never, or outside it) is not
  reproducible by a search. The usage grouping's window and source define its groups and are taken out of the
  WHERE clause (`projectGroupingFilters`), or a window would hide the `false` bucket. Usage is an `EXISTS` over `daily_usage_summary` joined to `deployment_node` **by
  `project_key = project.key`**, never through `deployment` or `deployed_product` (a node that
  matches a project but no deployment still counts, which is most of them on staging); it is
  `daily_usage_summary`, not hourly, because only the daily table holds uploaded (`FILE_UPLOAD`)
  days. All of it is days in UTC (the usage day, `summary_date`, not the upload day: a file uploaded today can
  hold earlier days). The key match is exact: the ingest trims `project_key` but keeps its case, so a node
  reporting a key in another case, or one that is not a project's, is not found and its project reads as "No
  usage published" with nothing marking a data problem (the instance listing matches the same way;
  `projectUsageExistsSQL` has the query that lists such nodes). Internal callers only (403 otherwise, checked in the service
  before the repository). The filters return nothing new about a project's secrets or an uploader's email. The one
  row field is `licenseDownloadedOn` on `POST /projects/search` (`project.consumption_tracking_file_generated_on`,
  selected beside the owner columns): `SearchProjects` sets it on the view only when `scope.Unrestricted`, and it is
  `omitempty`, so a customer's response has no such key at all.
  `sortBy: "licenseDownloadedOn"` orders by that column (never-downloaded projects last; internal callers only, 403 otherwise, like the filters), so the portal's License Download Status list can show the latest download first.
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
