# Reports and dashboards

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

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
`internalOnly`-gated at the route, like `/reports/long-open-cases`. It reads the Postgres case/`work_item_activity` tables only.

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

Tests: `eol_product_usage_report_service_test.go` (unit), `eol_product_usage_report_integration_test.go`
(`ENTITY_TEST_DATABASE_URL`).

## Alert mute rules (`/alert-mute-rules`)

An alert mute rule mutes SRE alerts matching every condition for one window (like a CloudWatch mute rule): alert-core still
records a muted alert but raises no incident, page or chat post. `AlertMuteRuleService` (`internal/service/alert_mute_rule_service.go`)
over `alert_mute_rule` (migration 0369, RLS internal-only in 100035; the repository goes through `Scoped`). Every route is `internalOnly`; the actor
(`createdBy`/`updatedBy`/`endedBy`) is `actorOf` (the token's email).

- **Routes.** `POST /alert-mute-rules/search`, `GET|PATCH|DELETE /alert-mute-rules/{id}`, `POST /alert-mute-rules`,
  `POST /alert-mute-rules/{id}/extend`, `POST /alert-mute-rules/{id}/end`, and `GET /alert-mute-rules/active` (alert-core polls it
  through csm-integration-service; the CSM portal BFF does not expose it).
- **State is derived, never stored** (`domain.AlertMuteRule.StateAt`): `ended` if `ended_on` is set, else `scheduled` before
  `start_on`, `active` until `end_on`, then `expired`. The search's `expired` filter also returns rules ended early.
- **Writes are state-guarded in their own `WHERE`** (edit and delete: scheduled; extend: scheduled or active; end:
  active), with the service's clock passed as `$1`, so the check and the write are one statement. No row back means
  missing (404) or wrong state (409); the service re-reads to tell which.
- **Validation** (400): name 1-255, description <= 1024, an IANA `timeZone`, RFC 3339 times, end after start, at most
  72 hours long (also a table CHECK), end in the future, start no earlier than 60 s ago. Conditions name one of
  `service`, `environment`, `source`, `metric_name`, `severity`, `category`, `unique_identifier`, each at most once,
  values trimmed, non-empty, <= 255; `service` and `environment` are required. Extend: later than the current end and
  within 72 hours of the start.
- **Numbers** come from the `AMR` series of `number_series` (AMR0000001).

Tests: `alert_mute_rule_service_test.go`, `domain/alert_mute_rule_test.go` (unit), `alert_mute_rule_repo_integration_test.go`
(`ALERT_MUTE_RULE_TEST_DSN`, PostgreSQL 18; applies 0369 and 100035 twice in a private schema).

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

Tests: `deprecated_product_usage_report_service_test.go` (unit),
`deprecated_product_usage_report_integration_test.go` (`ENTITY_TEST_DATABASE_URL`).

**Change the two report queries together.** `listDeprecatedUsageSQL` is the EOL report's query
(`eol_product_usage_report_repo.go`) with only the version predicate changed (`current_support_status = 'DEPRECATED'`
instead of the EOL date). The rules for customers who have left (deleted account, inactive or closed project, NULL read
as active), the Customer-only life-cycle rule, the Primary Production filter, the one-row-per-project-and-version
rule and the grouping are the same in both.
A change to any of them belongs in both repositories (and their integration tests) in the same change. The life-cycle
value is one constant, `reportAccountLifeCycleCustomer`, passed to both queries as a bind parameter.

## Salesforce resync (`POST /salesforce/resync/preview`, `/apply`)

An admin compares one account's or one project's Salesforce data with the database, sees a field-level diff per
component, then overwrites chosen components from Salesforce. Code: `internal/service/salesforce_resync_*.go`
(service, pure comparison in `_compare.go`/`_diff.go`, apply in `_apply.go`), `internal/repository/salesforce_resync_read_repo.go`
(read-only), the list searches in `internal/salesentity/resync_search.go`. Wired in `routes.go` over the same
ingest service as `POST /salesforce/events`, with no flag of its own: a component whose ingest flag is off or whose
ingest is not built is reported `skipped` with a reason, by both endpoints.

- **Who.** Internal caller with a user token whose roles hold one of `AUTH_ADMIN_ROLES` (the check the skill catalogue
  uses). One resync per target at a time, per process: a second request for the same account/project is a 409.
- **Components.** Account scope: `account`, `partners`, `projects`, `opportunities` (line items embedded),
  `linkedOpportunities`, `invoices`, `contacts`, `memberships`. Project scope: `project`, `opportunities` (via the
  project's links), `linkedOpportunities`, `invoices`, `memberships`. Apply runs the requested ones in that order.
- **Preview writes nothing**, not even the `salesforce_ingest_state` ledger. It diffs the ingest's own mapper output
  (`mapSalesEntity*`, `buildContactUpsert`, `buildMembershipUpsert`) against the stored columns of the same names, so a
  CSM-only column cannot appear. `wouldTruncate` is set when the length guard (`truncateSfColumn`, account column limits)
  still cuts the Salesforce value; `sfValue` is then the full Salesforce value. A row only CSM holds is `only_in_csm`:
  informational, never makes a component differ. An account's person references (owner, technical owner, ...) are not
  compared: resolving them can create a user.
- **Apply never deletes a row**, and skips what the event path does after a write. It runs the per-record ingest
  functions (`ingestOpportunityRecord`, `upsertProjectRecord`, ...) with the list it already read (no per-record
  re-read) on a context marked by `withResyncApply`: the duplicate-event guard does not skip (`shouldSkipIngest`, the
  membership step guard), stale line items, partner links (`AddPartners` instead of `ReplacePartners`) and project
  groups are kept, no `project_contact.invited`/`registered` event is published, and no partner refresh starts behind a
  membership. The event path never sets that mark and behaves as before.
- **Call cap.** At most `resyncMaxSalesforceCalls` (200) sales-entity calls per request; opportunities are read 50 per
  call (they carry line items), lists use keyset paging (`minLastModifiedDate` + `minId`). A component the cap (or the
  request deadline, `resyncTimeMargin`) stops is `skipped` as a whole and `capped` is set; apply reads a component
  completely before writing any of it. The server's `REQUEST_TIMEOUT` still bounds a request.

## Saved custom dashboards: sharing by link, and dashboards whose owner is deleted

A user's saved dashboard (`custom_dashboard`, migration 0251; `/users/me/dashboards*`) can be shared view
only with people (`custom_dashboard_share`), with teams (`custom_dashboard_team_share`) and, since
migration 0275, with anyone internal who has its link. Postgres-only.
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
