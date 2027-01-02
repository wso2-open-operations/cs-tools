# Case search

Agent notes for `entity-service`, moved verbatim from `entity-service/CLAUDE.md`. Paths are relative to `entity-service/` unless stated; a path that starts with `entity-service/`, `scripts/csm-compose/`, `apps/`, `integrations/` or `operations/` is relative to the repository root. A short form such as `repository/x.go`, `service/x.go` or `handler/x.go` means that package under `internal/`, and a history passage can name a file that has since been removed or that belongs to the component named beside it. Words such as "above" and "below" predate the split and can point to a section that now lives in another file: [README.md](README.md) lists where every section is.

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
  level only (`rejectUnsupportedOrGroupFields`).
- **Coverage:** only what was logged, so a period reaching further back undercounts.
  - The history starts when the portal began logging (2026-10-11).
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

Tests: `service/case_state_entered_filter_test.go` (parsing, refusals) and `repository/case_state_entered_integration_test.go` (`CASE_STATS_TEST_DSN`, run locally:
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

**`countOnly`** (`SearchCasesRequest.CountOnly`, `case_search.go`) is the mirror image of the existing
`SkipTotal`: `true` runs only the `COUNT(*)` query and returns `Cases` as an empty, non-nil slice
(never `nil` -- `cases: []`, not `cases: null`, on the wire) without ever building or sending the
page query at all. Rejected together with `SkipTotal` (`caseService.SearchCases`,
`&apierror.ValidationError`) -- there would be nothing left for either flag to skip. Implemented
in `caseRepo.SearchCases` as the exact mirror of the existing `if req.SkipTotal { ... } else {
eg.Go(...) }` shape, just applied to the page-query goroutine instead of the count one, and
returning before `dataQuery` is even built. Cases only -- unlike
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
filters" below) -- but only for `in`, and only after revisiting that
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
for the six-status set (where both take ~12 ms). Same problem as the state filter's `notIn`. The `notIn` branch is deliberately left as the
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

## Case search filters

`caseRepo.SearchCases` implements `tag`, `projectOnboardingStatus` (in/notIn),
`taskSLABusinessElapsedPercent` (gte/lte), `escalationLevel`, `escalation`
(isEmpty/isNotEmpty), `parentId` (eq), `product`, `creTeam`/`sreTeam` (in), and
`anyOf`. The rest of the filters in the old ServiceNow vocabulary are rejected with a 400
by `caseService.SearchCases` (`projectType`, `slaBreached`,
`accountEscalationActive`, ...) because dropping one would silently widen the
result set.

- **`product` (in)** matches on `prod.name = ANY(...)`, an exact match against the same value
  already selected into each row.
- **`creTeam`/`sreTeam` (in)** join `account a` -> `"group" cre`/`"group" sre` via
  `a.cre_team_id`/`a.sre_team_id` and match on `cre.id`/`sre.id = ANY(...)`. **Blocked
  on data, not schema**: staging's
  `group` table was empty as of the investigation that first found this (the
  sync has no job for the full group source), so every group FK is NULL --
  confirm `group` is actually populated in the target environment before
  expecting this filter to return anything.

- **`parentId eq`** is sent by the customer/CSM portals' "Linked Items" tab to find a case's
  child cases. `work_item.parent_id` (migration 0039) is the same self-reference
  `GetCaseByID`'s own `ParentCase` reads in the other direction. It is a plain `wi.parent_id = $N::uuid`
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
  otherwise). `caseService.SearchCases` parses `anyOf` into
  `Parsed.OrGroups` and runs the same value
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
filter, so this reads just that type's table once and skips the other four
extension-table joins entirely, instead of joining everything and filtering
after. Falls back to
checking every case-like type (same coverage as the `COALESCE` it replaces)
whenever the request names no type of its own -- the `DefaultTypes` case, and
any `anyOf` branch that doesn't narrow `type` itself. The `SELECT` list's own
display column still reads `caseLikeStateColumn` as before; only the
`WHERE`-clause matching changed.

**Only an internal caller gets the lookup; a scoped one filters on the joined
rows.** `caseLikeStatePredicate` picks the form from `SearchScope.Unrestricted`,
for `in`, `notIn` and the `anyOf` branches. The lookup reads a whole extension
table through its row-level security policy. For an internal caller the policy is
decided once; for a customer it probes `work_item` for every row of the table,
whatever their own projects hold. `viewerProjectHint` has already narrowed `wi` to
those projects, so `caseLikeStateJoinedClause` reads the state of the extension
rows `caseSearchJoins` joined for them. The two forms select the same rows,
including an item with no state (`notIn` keeps it) and an item whose extension row
belongs to another type (it checks the requested types' tables, as the lookup
does, not `caseLikeOwnStateColumn`). Every query that uses `buildCaseSearchWhere`
must therefore carry `caseSearchJoins`, counts included.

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
list came back empty. `NOT EXISTS` over the same
`UNION ALL` is planned as a hash anti-join and checks each row once: measured
on production-size data at 27–70 ms against 5.5–32.5 s, with identical
results. ids are always non-`NULL` (each branch selects a primary key), so the
anti-join is an exact negation of `= ANY` here, with no three-valued-logic
subtlety to account for.

**Each enum-typed branch compares the state column, not `state::TEXT`.**
That saves a cast per row. It does not get the service an index condition on
`idx_case_state`: `"case"` is under row-level security and enum equality is not
leakproof, so for the service's role the state is checked after the policy. Only a
role that bypasses row-level security (a superuser running `EXPLAIN`) gets that
plan, which is what the index-only figures below show. The bound list stays `text[]` and is turned into the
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
  Neither is allowed in an `anyOf` branch.
- **`productVersion` `in`** matches `product_version.version` exactly ("4.3.0"). A version is shared by
  many products, so it needs a product filter naming exactly one product in the same search
  (`checkProductVersionFilters`; only `product in` counts, a `notIn` names no product); never in an
  `anyOf` branch.
- **`groupBy`** (`POST /cases/aggregate`, `caseAggregateColumns`): `product` (key and label the name,
  as the product filter takes it), `productVersion` (needs one product, as above) and `project` (key the
  project's id, as `projectId` takes it; label its name, else its key). A case without one is in no
  bucket. Each bucket's count is the matching filter's
  total: the real-database tests (`case_product_aggregate_integration_test.go`,
  `case_product_version_integration_test.go`, `case_project_aggregate_integration_test.go`) check it
  bucket by bucket.
- `projectId` and `accountId` (`in` / `notIn`) are unchanged; the dashboards use them for projects and
  customers named by the user.
- **`region` `in` / `notIn`** (`ParsedCaseFilters.Regions` / `ExcludeRegions`) matches the case's account
  `region`, compared trimmed and lower-cased (`LOWER(TRIM(a.region))`), so "APAC", " apac " and "apac"
  are one region. `notIn` keeps the cases with no region or no account. Never in an `anyOf` branch.
  **`groupBy: region`** buckets on the same key (a blank region is in
  no bucket) and labels each bucket with the spelling most of its cases' accounts have
  (`caseAggregateLabels`, `mode()`), so the label is "APAC" even when one account wrote "apac". `case_region_integration_test.go` checks each bucket against its filter total.

## Case search `excludeFields`

## WSO2 Cloud orgs' monthly active users (migration 0323)

`wso2_cloud_org_mau` holds, per WSO2 Cloud org (Moesif's company id, lower-cased) and month (its first day, UTC),
how many different people used the WSO2 Cloud console; `wso2_cloud_mau_month` records each month computed, so an org
with no row for a computed month reads 0, and a month never computed is not listed. A month is read only once
`complete` (migration 0391): the job's last batch of a computation sends `final: true`, which sets it; it is never
cleared, so a month already read keeps being read while a later computation is part way through, and a month whose
first computation stopped part way stays unknown rather than 0. The final batch also deletes the month's counts
from older computations, so an org a newer computation left out reads 0 rather than its old count. csm-scheduled-tasks'
`wso2_cloud_mau` job counts them from Moesif once a day and posts them in batches of at most 500 to
`POST /wso2-cloud/monthly-active-users` (`serviceOnly`); a later computation replaces a count, an older one finishing
late never does: a batch whose `computedAt` is before the month's latest one writes nothing (`recorded: 0`), and the
batches of one computation share their `computedAt`, so all of them write. `items` and each `activeUsers` are required (an
empty `items` is a computed month with no activity; a missing or null one is refused). `GET /wso2-cloud/organizations/{orgId}/monthly-active-users?months=12` (`internalOnly`,
1 to 24) serves the CSM portal's org page. Counts only: no user id, name or email is stored. **Not audited:** both
tables are excluded from the audit log (`exclude_from_audit`, called before the tables are created, so the new-table
warning stays quiet): the rows are counts the job recomputes, not anyone's edits.

## WSO2 Cloud requests: the Salesforce side of an upgrade (migration 0312)

**Audited (migration 0325).** Every change to a request, and a cancellation (which deletes the row), is in the
field-level audit log under the person who made it: each write method of the service passes the caller's email to
`repository.WithAuditActor`, and the repository's `writeAsActor` sets `app.audit_actor` in the write's own transaction.
The claim columns are left out, and the two free-text columns (`reason`, the note; `remark`, the approver's comment)
are masked: logged as changed, by whom and when, with the value `[hidden]`, because free text can hold personal data
and the audit log cannot be corrected or erased row by row. Both stay on the row (decided requests are never deleted),
so only a cancelled request's note is lost. A new write must name the person too, or its change is logged under the
database role.

`wso2_cloud_request` (migration 0311) stores the CSM portal's WSO2 Cloud tab requests; the CSM backend applies an
approved change in WSO2 Cloud. An `upgrade_organization` request now carries `upgradeKind` (required on create):

- Both kinds name `region` (`us`/`eu`, the Organization__c picklist): WSO2 Cloud runs a billing API per region and
  the CSM backend applies the upgrade through that one. The database check only forbids it outside upgrades.
- **`internal`** never touches Salesforce: no account, no check, no link.
- **`customer`** names `salesforceAccountId` and `salesforceProjectId` too. `Create` reads
  the Account through Sales Entity and refuses one with no active opportunity (409 `wso2_cloud_no_subscription`;
  "active" is Sales Entity's `isOnlyActiveOpportunities`); the project must be one of the account's (400) with no
  other org linked to it (409 `wso2_cloud_project_taken`; read from the org records under the account), no other
  org's customer upgrade here naming it that is pending or approved and not linked yet (409, same code; migration 0390
  also makes a second pending one on the same project a unique-index conflict), and the org's own Organization__c
  record must not be linked to another project, nor under another account that has an active subscription (409: the
  link would be refused). `checkCustomerUpgradeLinkable` runs these on `Create` and again on `Claim`, so a link that
  would fail is caught before WSO2 Cloud changes. Both Ids are
  stored as Salesforce spells them (18 characters, `sf_account_id`, `sf_project_id`). A customer upgrade raised before
  projects were recorded has no project and its link names the account only.
- Upgrades raised before 0312 have a NULL kind and are treated as internal.
- **No names are stored** (migration 0314 drops `target_label`): WSO2 Cloud's Directory API terms say not to store
  an org's handle or a user's email, so a request keeps only `targetId` and the CSM portal looks the rest up when it
  shows the request.
- An upgrade may name `contractEnd` (`contract_end DATE`, migration 0312, upgrades only): the last day of the
  customer's contract, after today and at most ten years ahead. The CSM backend sends it to WSO2 Cloud as the
  upgrade's `contract_end`.
- **`raise_ai_credit_limit`** (migration 0313) raises an org's monthly allowance of console agent AI credits: it
  names `region`, `creditLimit` (the full new allowance, 1 to 100,000,000), `creditLimitExpiresOn` (today to a year
  ahead) and a `reason`, plus, for the approver, the `previousCreditLimit` and `creditPlanCode` the requester saw.
  Someone else approves it (no customer path); the CSM backend then creates a "replace" entitlement override in
  WSO2 Cloud's billing. One pending raise per org, like every other type.
- A customer upgrade needs no approval, so `Resolve` lets its requester **approve** it (the CSM backend does so as
  soon as it is raised); rejecting your own request, and approving your own internal upgrade or any other request,
  stay refused. "Your own" is `sameWSO2CloudPerson`: the same email, or the same name before the @ on another
  domain (staff can hold accounts on more than one company domain), so a requester cannot approve from their other
  address. A claim's holder is matched the same way.
- **Only the CSM backend may decide, claim, apply or cancel** (`requireCSMPortalBackend`: `Resolve`, `Claim`,
  `ReleaseClaim`, `SetBillingAccount`, `LinkSalesforce`, `Delete` need the caller's client id to be
  `CSM_PORTAL_BACKEND_CLIENT_ID`, as banners and de-escalation do). The approver role (`wso2_cloud_approver` or
  admin) and the cancel rule are checked there only; this service has no role list. Unset refuses them all, so set
  it locally too.
- **A claim holds a request while its approval is applied** (`apply_claimed_by` / `apply_claimed_until`, migration
  0311): `POST /wso2-cloud-requests/{id}/claim` sets it for 5 minutes (refused, 409, when anyone, the caller
  included, holds one that has not lapsed), `Resolve` drops it. **An approval needs the approver's own live
  claim** (the change was applied under it; a lapsed claim may have let someone else claim and apply it again, so
  that approver is refused with a 409 and approves again), and `Resolve` re-runs the date check below as of when the claim was taken (so a change applied just before UTC
  midnight is still recorded after it); a rejection
  needs no live claim, so it is refused for everyone, the holder too, while one holds,
  `Delete` is refused while it holds, `DELETE .../claim` releases the caller's own. So an approval being applied
  in WSO2 Cloud cannot be rejected or cancelled half-way. A claim is also refused (409) when the request's dates
  have passed since it was raised (`checkWSO2CloudDatesStillAhead`: contract end no longer after today, AI credit
  allowance ending before today, UTC), checked before the Salesforce reads and again as of when the claim was granted
  (released if midnight passed in between), so nothing already over is sent to WSO2 Cloud.
- **The link call** gets at most 20s and always leaves 5s of the request's deadline; its outcome is stored on a
  detached context, so a slow Salesforce or a caller that gave up is recorded as a failed link (safe to retry), and
  a late failure never overwrites a recorded `linked`.

`internal/service/wso2_cloud_request_salesforce.go` holds the rest, all `internalOnly`:
`GET /wso2-cloud/organizations/{orgId}/salesforce` (the org's record and account), `GET
/wso2-cloud/salesforce-accounts/{accountId}` (check an id before raising; the account comes with its `projects`, at most
100, each with the org already linked to it), `GET
/wso2-cloud-requests/{id}/salesforce-account` (the CSM backend re-checks the subscription before applying an approval)
and `PUT /wso2-cloud-requests/{id}/salesforce-link` (after approval: Sales Entity's `PUT /organizations/{organizationId}/link` with the
org's UUID, handle, region, the account and the project, so the org goes under the account and is linked to the project,
diagram steps ② and ③). The handle comes in the PUT's body (`{"handle"}`), read by the CSM backend from WSO2 Cloud's
Directory API just before; a blank one records a failed link without calling Salesforce. `allowMove` is sent only when the org's record sits under another account with no active
subscription (`moveAllowed`: an org is created under a default account while the customer may pay through another);
a record under an account that has one is left there and the link fails with `ORG_OTHER_ACCOUNT`, as a wrong account id
is more likely than a default account, and a failed read moves nothing. The link's outcome is stored
(`sf_link_status` linked/failed, `sf_link_error`), and a refusal or an unreachable Salesforce is a failed link with a
reason, not an error, so the same PUT retries it. The Sales Entity client is optional (`SALES_ENTITY_*`): without it
customer upgrades are a 503 and internal ones still work. The link path is built in one function
(`salesentity.organizationLinkPath`).

## Product discussions (internal GitHub issues raised from a case)

Work item type `PRODUCT_DISCUSSION` (number series `PD`, migrations 0311, 0312 and 100030): an
issue in a product team's internal repository, raised from a support case. **Thin mirror: no GitHub content is stored** (no
issue body, no comment; the title and metadata only). Tables:
`product_discussion` (extension), `github_issue_link` (the GitHub side, one row per GitHub-backed
work item), `work_item_link` (kind `AFFECTS`: product discussion → case; one active per (issue, case) pair since 0312, so an issue can affect many cases),
`work_item_status_event` (status history, `dedupe_key` unique),
`work_item_creation_request` (idempotency of the create endpoint).

- **Internal only.** Every new table is internal-only under RLS. Product discussions copy the
  case's `project_id`, so `work_item` has a RESTRICTIVE policy, `work_item_internal_only_types`,
  that hides the types listed in `work_item_type_is_internal_only()` from non-internal
  sessions; child tables follow through their own `work_item` subqueries. A later
  internal-only type is added to that one function. `sla`, `work_item_feedback` and
  `case_autoclosure_event` have no RLS at all: never write product-discussion rows there without
  checking every customer-facing reader.
- **Never set `work_item.github_*`** on a product discussion or its case: the comment trigger
  (0206) would send the case's comments to that repository. The GitHub side lives in
  `github_issue_link` only.
- **GitHub assets** `GET /product-work-items/{id}/github-assets?url=` (same gate and `internalOnly`):
  streams an image or attachment shown in a discussion. The URL must pass `ParseGitHubAssetURL`
  (https, exact hosts and paths, `/files/` refused) and be in the discussion's content, asked of a `discussionContentSource`
  (`ContainsAssetURL`; `routes.go` wires the live content service, so a URL is allowed when it occurs, as GitHub holds it and also in its `&amp;` form, in the issue body or a comment; content that cannot be loaded at all is 503 `github_unavailable`; owner, repository and issue number
  come from the discussion's link, never the URL (a repo-asset of another repository is 400). 60 per minute per
  caller, 25 MB cap (413 from Content-Length before any body; a body sent without a length that runs past the cap is
  cut at the cap and the connection aborted, `http.ErrAbortHandler`, which `Recovery` re-raises), `nosniff`, `Cache-Control: private, no-store`.
  Never log the `url` or a signed URL. `engineeringentity.Client.GetIssueAsset` uses a separate
  `streamClient` with no overall Timeout (only a 30s header timeout), so a streamed body is not cut.
- **Live content** `GET /product-work-items/{id}/content` (same gate, `internalOnly`; `service/product_discussion_content.go`):
  CSM stores no GitHub content. The route reads the issue body and the newest 100 comments live through
  `engineeringentity.Client.GetIssueContent` (20 s budget) and answers `{description, descriptionEditedOn, issueInfo,
  conversation[], conversationTotal, conversationTruncated, fetchedOn, stale}`. The link must be ACTIVE (else 409
  `link_not_active`). A comment is `origin: PORTAL` when its id is the `github_comment_id` of an ADD_COMMENT command of the item
  (then `author` = the command's requester e-mail, `commandId` set, and the `**name** (CS) wrote:` line is removed by shape,
  `stripPortalAttribution`, because the display name is not stored); else `GITHUB`. An in-memory cache per process (never persisted)
  holds 500 entries, LRU, keyed by work item id, and at most 64 MiB of body text (least recently used go first; a read over 4 MiB is
  served but never cached, so it has no stale copy). An entry is served while younger than `GIT_INTERNALS_CONTENT_CACHE_TTL`
  (app monotonic clock) and read after the link's `content_changed_on`: both compared on the database's clock, the entry carrying the
  `clock_timestamp()` returned with the link read that preceded its upstream call (also its `fetchedOn`); a stamp is `NOW()`, the start of
  the stamping transaction, so stamping transactions must start after the GitHub change. The link is read on every request, so a webhook
  or delivered portal command on any replica evicts it. One upstream call per id at a time (also with TTL 0, which stores nothing); a
  request whose stamp is newer than the running call shares one follow-up call; a panic in the call is an error for its waiters. When
  GitHub fails and an entry younger than 24 hours exists it is served with `stale: true` (older entries are removed); with none the
  answer is 503 `github_unavailable`, with `Retry-After` (1..3600 s) only on a rate limit; a read over the client's 8 MB limit is that
  503 too, with a WARN "content larger than the read limit"; only GitHub's own 404 (the engineering entity's 404 with `X-GitHub-Status: 404`) drops the entry and answers 404 `github_issue_not_found`, any other 404 (unknown organisation or token, a missing route) is an upstream failure.
  Page views must not multiply GitHub calls, so a failed read is remembered in memory per id (at most 1000, LRU) for 15 s, or for the upstream Retry-After (1..300 s) on a rate limit, and further requests in that time get the stale entry or the same 503 (with the seconds left) without an upstream call, and a rate limit also pauses every id's reads until its Retry-After has passed. At most 8 upstream reads run at once per process: a request that would start a ninth waits up to 2 s for a slot, then gets the stale entry or 503 `github_unavailable` with `Retry-After: 2`; the asset route applies its per-user limit before any content read. The constants are in one block in `product_discussion_content.go`.
  The cache keeps the bodies as GitHub sent them (the asset check needs the originals, and matches a URL only as a whole: followed by
  end of text, white space or one of `) ] > < " ' \``); bodies are never logged.
- `product_repo_mapping.board_project_number` / `is_internal` say which board tracks a
  product's issues and whether its repository is internal; rows are maintained by hand.
- **Create endpoint** `POST /cases/{id}/product-work-items` (`GIT_INTERNALS_ENABLED=true`, an
  `ENGINEERING_ENTITY_*` base URL and a Postgres pool, else not registered; `internalOnly`). Files
  the issue through `internal/engineeringentity` (Choreo OAuth2 client credentials; no token
  settings = no `Authorization` header, for a local engineering entity) in the repository mapped
  to the case's product, then registers the product discussion, link and case link in one
  transaction. `Type/Patch` registers no work item (kind `UNTRACKED_PATCH`). After that commit
  the `patch` case tag (patch only) and the creation work note ("Product discussion opened: <PD number> - <portal link>",
  link from `CSM_PORTAL_BASE_URL` and left out when it is unset; "GitHub issue filed: <url>" for an untracked patch) are written through
  the case service (`AddCaseTagAs`, `CreateCaseCommentAs`), so its follow-ups run as for any
  note (comment event, ServiceNow mirror in dual-write); the request stays GITHUB_CREATED until
  both succeed, and a retry redoes them (a duplicate note is possible only if the final
  COMPLETED write fails after the note). Idempotent on `(case, idempotencyKey)` in
  `work_item_creation_request`: PENDING → GITHUB_CREATED (recorded straight after the create) →
  COMPLETED; an ambiguous failure (timeout, 5xx, 408/409/425/429, a failed GITHUB_CREATED write;
  only 400/401/403/404/422 are definite, `engineeringentity.Error.Definite`) leaves PENDING with a
  note and the retry searches the repository's recent `Origin/CS` issues for the earlier attempt's
  (same title, footer lines `WSO2 case id` and `Opened by`) before creating again. A row
  that is in flight (no note) is leased 2 minutes, an ambiguous one 60 seconds since its last write
  (`productRequestLease`, `productAmbiguousLease`; 409 `request_in_progress` meanwhile). Only a
  row this attempt inserted or retried after FAILED is ever marked FAILED; a refusal on an
  inherited PENDING row keeps it PENDING. **Twins (a lost answer and a new key):** an unfinished row keeps only the kind and
  the title (`creationSnapshot`: `{"kind","title"}`) in its `response` column, never the description or any other issue text; only the
  reconcile's recovery reads it (to search by title). The answer replaces it at COMPLETED, an abandoned row has it removed, a claim of
  a FAILED row puts it back. A **twin** is another row of the same case, requester (`created_by`) and `request_hash` (so the same text,
  type, priority) created within 15 minutes of this one (`productTwinWindow`, either side; a changed request, or one 16 minutes later,
  is a new issue). Before a PENDING row goes to GitHub (`twinsOf`): a COMPLETED twin answers it (the row is stored COMPLETED with the
  twin's answer and `work_item_id`, `error` says `served by creation request <id>`, `created` is false); a twin another attempt runs
  is 409 `request_in_progress` (this row is marked FAILED, or PENDING with a note when it is not its own, so its replay is not held and
  asks again); otherwise the row runs its own flow, and the earlier-issue search is run even for a fresh key, from the EARLIEST of the
  row and its twins minus a minute (never a later row's time). An issue recorded by a twin is not adopted: a COMPLETED twin serves the
  row, a GITHUB_CREATED twin nobody runs is finished here under its own key (`serveHeldByTwin`; nothing is filed) and serves it.
  One GitHub issue belongs to one row (`RecordGitHubCreated` locks the issue and refuses a second row, `ErrIssueClaimed`). A GITHUB_CREATED
  row is claimed like a PENDING one (`CreationInFlight`: fresh and no note = a runner holds it for 2 minutes; the user's retry and the
  reconcile cannot both run its tail), and a failed tail writes a note that frees it at once. A search that stops at `adoptionMaxPages`
  with a full page is `Truncated`: the user's flow still creates (it can duplicate an issue beyond the limit), the reconcile keeps the row.
  **Orphans:** the reconcile's last phase `creations` (`ProductCreationRecovery`, implemented by this service) takes unfinished rows
  written over 10 minutes ago and created under 24 hours ago, 20 per call: an issue found is registered through `finishCreation`
  (the create path's own tail) or the row is served by its twin; a complete search that finds none marks the row FAILED and drops its
  snapshot (`AbandonCreation`); a truncated or failed search (5xx, 429, timeout) leaves it for the next run (counted in `failed`); a
  definite error (case or mapping gone, issue linked elsewhere, no stored title) abandons it at once with the reason in `error` (there
  is no attempt counter column); it never creates. A recovered
  row has only a title, so its priority, labels and public issue URL come from the issue itself. Counters
  `creationsRecovered` (a row served by its twin counts), `creationsAbandoned`. Footer and labels are in
  `service/product_discussion_github_body.go` (the footer is parsed by workflows in the product
  repositories: keep its seven lines; O19 labels `Type/Patch` only, `Affected/Onboarding`).
  Labels and body match the CSM backend's engineering path byte for byte (priority labels
  `Priority/Immediate(P0)`..`Priority/Low(P3)`; `Type/Feature` gets no priority label; body
  sections Reproducing Steps, Business Use Case, Priority Justification (P0-P2), Hotfix,
  Related Internal / Git Issue(s); fields of the other type ignored): both modules' tests read
  `internal/service/testdata/github_issue_parity.json`, so change both together. A Feature
  Request is a tracked discussion with no priority (no clock). `productDiscussionPriority`
  takes a `(Pn)` in the label before any name (`Priority/Medium(P2)` is P2).
- **Internal-only types on the case routes.** `repository.InternalOnlyWorkItemTypes` (a denylist,
  kept in step with `work_item_type_is_internal_only()`; an integration test compares them) is
  refused with the route's normal 404 on `PATCH /cases/{id}`, `POST /cases/{id}/comments`,
  `POST /cases/{id}/comments/search`, `POST /cases/{id}/tags`, `DELETE /cases/{id}/tags/{tagId}`,
  `GET /cases/{id}/escalations`, `POST /cases/{id}/escalations`, `POST /cases/{id}/activities/search`,
  `GET|POST /cases/{id}/feedback`, `POST /cases/{id}/github-issues`, `POST /cases/{id}/tasks[/search]` and
  `POST /cases/{id}/sla/recalculate`; `GET /cases/{id}` is not wrapped, `GetCaseByID` answers only case-like types
  (`guardCaseID` / `refuseInternalOnlyWorkItem` in `internal/server`, one lookup per request).
  The guard is wired **only when git internals is active** (`GIT_INTERNALS_ENABLED`, base URL, a
  pool, not the ServiceNow data source): with the flag off these routes are not wrapped. It
  **fails open**: a database error in the lookup logs a WARN with the work item id and passes the
  request on to the route. The other id-addressed case routes already refuse a product discussion by
  their own SQL (case-like type filter or a join to `"case"`). `POST /attachments/search`
  for a case (`SearchCaseAttachments`) and the stored-attachment parent lookup.
- **Inbound webhook branch** (`service/product_discussion_webhook.go`, `repository/product_discussion_sync_repo.go`,
  wired by `server/github_delivery_wiring.go`). `POST /github/deliveries` is registered when the customer
  sync is on **or** git internals is active (`newGithubDeliveryService`; the service-request routes still need
  the customer sync). With git internals off nothing is wrapped: the route and the code are as before.
  With it on, `productDiscussionFrontDoor` offers each `issues` / `issue_comment` / `projects_v2_item` delivery to
  `ProductDiscussionDeliveries` first (the handler passes the body as `Delivery.Raw`; a richer struct is decoded
  from it). A delivery is the branch's when its issue (owner/repository/number, case-insensitive) or its board
  item's `content_node_id` has a `github_issue_link`; otherwise it goes to the customer path unchanged (and is
  skipped when that sync is off). Only a delivery that will write is claimed (`ClaimDelivery`; released on
  failure, so GitHub's retry runs; ignored ones leave no claim). Each delivery is one transaction under the
  system identity. Per event: `issues` opened/edited/labeled/unlabeled/closed/reopened apply the whole issue
  (subject cut to 255, `labels`, state, reason, closed date, priority and category from the labels), skipped as
  stale when older than `github_updated_on`; closed/reopened also write a status event (`CLOSED` / `REOPENED`,
  keyed by the delivery id); the body is **not** stored (an `edited` delivery sets `github_issue_link.content_changed_on`, in the snapshot's transaction); `deleted` -> link `DELETED`;
  `transferred` -> link `TRANSFERRED` + WARN (no fixture of the payload, so no re-pointing). A non-ACTIVE link
  ignores later events. `issue_comment` created/edited/deleted store **nothing**: in one transaction (the delivery claim, the link lock) every
  action sets `content_changed_on` (a bot sender's comment is skipped as before and counts for nothing, but still stamps it; a bot's `created` one is also adopted when it echoes a command), and a `created` comment that
  is a **qualifying reply** sets `first_response_on = LEAST(existing, comment created_at)` (and `first_response_by`, the comment's
  login) and, when that moved it, runs the recalculate follow-up. Qualifying = neither sender nor author is a bot login and the
  comment is not a **portal echo**: a `github_command` of the work item already carries its id (`github_comment_id`), or its body
  equals a PENDING/FAILED ADD_COMMENT command's `payload->>'body'` (line endings compared as LF; the oldest wins and is marked
  DELIVERED with the id: `AdoptPendingPortalCommand`). edited/deleted never move `first_response_on` (a deleted reply still counts).
  A database error while looking the link up is returned (500, a failed delivery), no longer "not linked". `projects_v2_item` edited with `field_name == "Status"` is applied only when
  `changes.field_value.project_number` (the payload carries it) is the `board_project_number` of a
  `product_repo_mapping` row for the link's repository (and the payload's organisation is the link's owner):
  raw name -> the board status map, a constant in code (`repository.boardStatusMap`, `ResolveBoardStatus`; a column not in it is OTHER, and adding a column is a code change), `board_status_*` and `board_item_id` (the numeric item id)
  on the link, and an event (source WEBHOOK, dedupe key = delivery id, `occurred_on` = the item's `updated_at`,
  from = the link's previous board status); an older move is kept as history without moving the link. Item
  `created` carries no project number, so it records the item only for a project node id a Status edit already
  taught this process (in-memory cache); the Status edit records the item id anyway. `InsertStatusEvent`
  and `ResolveBoardStatus` take a transaction for reconciliation and backfill to reuse.
- **Issue body: not stored.** `work_item.description` stays NULL for a product discussion on every inbound path (webhook, reconcile,
  backfill, manual link, portal create). The footer fields (`opened_by_email`, `abt_team`, `public_issue_url`) are still parsed
  from the body in memory at manual link and backfill (`ParseProductDiscussionFooter`) or taken from the request at create, and
  stored in `product_discussion`. `GET /product-work-items/{id}` no longer returns `description`/`issueInfo`.
- **Read and link routes** (same gate and `internalOnly`; `service/product_discussion_service.go`, all reads under the
  system identity, database only, no GitHub call on read). `GET /cases/{id}/product-work-items` lists the issues
  with an active `AFFECTS` link to a case-like work item (an untracked patch has no work item, so it is not
  listed); `GET /product-work-items/{id}` is one issue (404 for any other type) with its status events, its
  commands (`commands[].githubCommentId` once an ADD_COMMENT is delivered) and `pendingComments` (the ADD_COMMENT commands that are PENDING,
  FAILED or CANCELLED within 7 days, oldest first, `{commandId, body (payload text), author (requestedBy), createdOn, status}`; always an
  array); it carries no issue body and no conversation (not stored); `POST /product-work-items/search` filters on case, GitHub state, board statuses, owner/repository,
  `unmatched` (no active link, P-37) and `query` (PD number or title, `%`/`_` literal; digits also match the
  issue number), newest first. `POST /cases/{id}/product-work-items/links` takes `workItemId` or
  `owner/repository/issueNumber`: a closed case is 409 `case_closed`; a known issue is linked with source MANUAL (already linked
  to this case: 200, nothing written; to other cases: fine, one link per case; a resolved or closed issue is 409
  `issue_resolved`, an inactive GitHub link 409 `link_inactive`, patch labels 422); an unknown one must be in `product_repo_mapping` (any row),
  is read once through `GetIssueDetail` (patch labels and pull requests refused) and registered in one transaction
  through the same insert as create (priority/category from labels, opener/ABT team/public URL from the body footer
  via `ParseProductDiscussionFooter`, last line wins; the footer email is stored in `opened_by_email` but
  never resolved to `opened_by_user_id`, since the body is user-editable), a unique-index violation being
  re-read, not a 500. An issue that a case's create request (PENDING or GITHUB_CREATED) already claims is
  409 `request_in_progress` ("being registered from a case"), so a manual link cannot steal it. A new link (201)
  writes a case work note ("Linked to product discussion <PD number> by <name>: <portal link>") and queues one GitHub comment ("Also affects WSO2 case
  <number> (linked by <name>).", idempotency key `case-link:<linkID>`) through the write-back queue, then runs the
  s_dip rule; both effects are best effort. `DELETE /cases/{id}/product-work-items/{workItemId}/link` sets the
  active link inactive (404 if none, 204 otherwise; 409 `originating_link` for the CREATION link), writes a case work
  note and runs the s_dip rule; nothing goes to GitHub, and the issue is unmatched only when no active link remains.
  `case`/`linkSource`/`linkedOn` of a summary are the originating link (CREATION, else the earliest active); `linkedCases`
  lists all.
- **Reconciliation and backfill** (`service/product_discussion_reconcile.go`, `repository/product_discussion_reconcile_repo.go`;
  same gate, `serviceOnly`: an internal service credential, a user token is refused). Both reuse the webhook branch's
  repository functions with the sources `RECONCILE` / `BACKFILL`, work against the request's deadline less a reserve of min(15 s, a quarter of the time left at the start; a 30 s budget with the full 15 s when there is no deadline) (a
  call always does at least one unit, then returns `nextCursor` + `more`), and stop at once on an engineering 429
  with `retryAfterSeconds`. The cursor is opaque base64 JSON; call again with it until `more` is false.
  - `POST /product-work-items/reconcile` `{cursor?, limit?}` (default 200, max 500 units a call; the scheduled task
    `product_discussion_reconcile` calls it hourly). Per distinct `(owner, board_project_number)` of `product_repo_mapping` it
    pages `items-with-content` and, for each item with an ACTIVE link (content node id, else owner/repo/number; the
    repository must map to that board), refreshes title/labels/priority/category/state (not if the item is older than
    what is stored: the engineering entity may serve a minute-old read) and, when the Status differs from the stored
    raw status, reads `GetProjectStatusHistory` and records the board's changes as events (key = the timeline event
    node id; an existing event for the same column within a minute is the same move, so a webhook's is not doubled),
    then sets the link's board columns from the history's current status; if no recorded event ends in that column it
    writes one stamped now with key `reconcile:<work item>:<to status>:<UTC date>`. A link on another board of a shared
    repository keeps that board's status. ACTIVE links of the board's repositories that the listing did not show
    (archived off the board, never on it) are refreshed with `GetIssueDetail` (only GitHub's own 404 or 410, the `X-GitHub-Status` header the engineering entity forwards, -> `INACCESSIBLE`; a 404 without it leaves the link as it is and counts in `failed`) and counted in
    `notOnBoard`; "seen" is `last_synced_on >= run start` (the run start is read from the database clock and carried
    in the cursor), so **a pass with nothing to change still writes `last_synced_on`**, nothing else. A CLOSED
    unlisted link is only rechecked when last synced over 7 days before the run, an OPEN one every run. No CLOSED /
    REOPENED events are written here (the webhook writes those). Whether `items-with-content` returns archived items is not
    in the engineering code (it calls GitHub's REST project-items list with only `per_page`, `fields`, `after`, `q`), hence the
    not-seen pass. A webhook board move that arrives after a reconciliation already recorded a synthetic event for the
    same column (source `RECONCILE`, key `reconcile:...`, stamped later than the move and within 24 h) corrects that event's
    time (and `from_status`) instead of adding a second one.
  - **First-response phase** (third per-board phase, after items and missing). Reads ACTIVE links of the board's repositories (same
    board scoping as the missing phase) with `first_response_on IS NULL` that are OPEN or were closed within 7 days of the run
    start (`COALESCE(github_closed_on, github_updated_on)`; a link with a value drops out, so a resumed cursor stays idempotent;
    this is not the missing phase's `last_synced_on` rule) **and** whose watermark allows it: `first_response_checked_on IS NULL`, or
    `content_changed_on > first_response_checked_on`, or checked over 24 h ago. `ListIssueComments` 100 a page, no `since`, capped at
    200 pages. **All pages are read** and the earliest qualifying comment (creation time, then id) is picked: the engineering
    entity's route passes no sort or direction to GitHub, so the order is not pinned (its doc says "oldest first", which is only
    GitHub's default). Echoes are told in memory (`LoadCommentCommands` once per link: comment ids, body hashes, bodies of
    PENDING/FAILED commands; `CommentCommands.Match`), and ONE transaction per link (`FinishFirstResponseRead`, under the link
    lock) adopts the echoes of waiting commands, applies the reply (re-checked in the transaction with the webhook's
    `recordFirstResponseInTx`) and stamps `first_response_checked_on` with the database time taken before the first page was
    requested; a reply found to be an echo then (a worker delivered meanwhile) stamps nothing. Not a first reply: a configured bot
    login, a login ending in `[bot]` (any case; also `github-project-automation[bot]`; in the webhook path too, in
    `recordFirstResponseInTx`) and a portal echo. The SLA facts read `first_response_on`, so the issue is converged when it is set. A
    read that cannot reach the end within one call's whole budget, or hits the page cap, is skipped and counted in `failed` once
    (WARN with the work item id), writing nothing but `first_response_checked_on`, so it falls back to the 24 h / content rule
    instead of being read every run. The echo match comes before the bot skip (the portal's own comment is posted by the bot
    account): a bot-authored echo of a PENDING command is adopted, never a reply. An adoption stamps `content_changed_on`, so
    the watermark is `GREATEST(read start, that)`: no re-read for it. A link with no qualifying reply stays NULL and is read again once its watermark is old or its content changed.
    Counters `commentsChecked` (comments read) and `firstResponsesSet`. **Run lock:** a call holds a session advisory lock for its
    whole run; a second call gets 409 `reconcile_in_progress` (data safety does not depend on it; it saves GitHub budget).
  - **Phases after the last board** (cursor `phase` `boardless`, `recover`, `history`, then the run ends):
    - `boardless`: ACTIVE links of repositories that have `product_repo_mapping` rows but none with a board (`ListBoards` never
      returns them) go through the same refresh as the missing phase (`ListBoardlessLinksNotSeen`: `last_synced_on` NULL or over 23 h before the run start, so daily;
      CLOSED weekly). A repository with a board is never listed here, so a link seen on a board is not read twice. No first-response
      read for them.
    - `recover` (R1): INACCESSIBLE links with `last_synced_on` NULL or over 23 h old are read with `GetIssueDetail`. Readable AND the
      same issue (`detail.number` = the link's, and the node id when the link stored one): the link is set ACTIVE, the snapshot
      applied and converged, counted in `linksRecovered` (and `linksUpdated`). Readable but another issue (a transfer redirect, a
      reused number): TRANSFERRED, nothing applied. GitHub's 404 or 410 only: `last_synced_on` is stamped, so the next look is a day
      away. Anything else (403, 401, 5xx, timeout): untouched, retried next run, counted in `failed`; a 429 stops the call. Every state
      change is a compare-and-set on INACCESSIBLE (`SetLinkStateIf`): a link a webhook changed meanwhile is skipped.
    - `history` (R2): ACTIVE OPEN links of repositories with a board and `status_history_checked_on` NULL or over 23 h old get
      `GetProjectStatusHistory`; `ApplyStatusHistory` records the missing events with `applyBoardSync` (same event-node-id and
      column-and-time dedupe as the board-difference path), writes no synthetic event, moves the current column only if the link has
      none, and stamps `status_history_checked_on`. Counters `statusHistoriesChecked`, `statusEventsRecovered`; the issue is
      converged when events were inserted or the current column moved. A link that sits on a board
      (`board_project_number`) reads only that board's entry of the history; with none, today's choice among the repository's
      boards (and `BoardCurrentIfUnset` never moves a link onto another board). A failed read leaves the link unstamped (`failed`).
  - **Alert counts** (call that ends the run, else 0), against durable markers in `product_discussion_sync_state`
    (`key`, `reported_on`): `command_alerts` M (absent: now - 65 min; never over 24 h back) to T (database now): `commandsFailed` =
    FAILED commands with `updated_on` in (M, T], `commandsStuck` = PENDING commands whose two-hour mark (`created_on + 2 h`) fell
    in (M, T]; M moves to T in the same transaction, so a late, skipped or repeated run reports each command once.
    `linksNeedingAttention` (INACCESSIBLE plus TRANSFERRED, when above 0) only when the `link_attention` marker is absent or over
    23 h old, then the marker moves. A failing marker transaction is logged, reports zeros and does not fail the run (the marker did
    not move, the next run reports).
  - **Known limits.** A board item whose history read failed is counted in `failed` and its link is rechecked in the
    missing phase, where it counts as not on the board for that run. Items added to or removed from a board between
    two calls can shift the page offset, so a status correction may wait for the next hourly run. The REST board
    listing does not return archived items (checked live: also not with `q=is:archived`), so an archived item is covered
    only by the missing phase, which refreshes its issue fields, not its board status.
  - `POST /product-work-items/webhook-redeliveries` (service credential only, no body; `service/product_discussion_webhook_redelivery.go`)
    asks GitHub to deliver again the webhook deliveries that failed, since GitHub never retries one by itself. For each
    `GIT_INTERNALS_WEBHOOK_HOOKS` hook it lists the last 24 hours of deliveries through the engineering entity, groups the
    attempts by `guid` and redelivers the newest attempt of each event whose newest attempt is outside 200-299, for the events
    `issues`, `issue_comment` and `projects_v2_item` and only for a product repository (a distinct `product_repo_mapping` repository
    under the hook's organisation, its id resolved up front through the engineering entity's `GET /orgs/{org}/repos/{owner}/{repo}`
    and kept in memory for 24 hours; a repository that cannot be resolved (an unknown one included) is logged, left out of that call and counted once in `failed`, failures are not
    remembered) or a `projects_v2_item`; the customer-repository sync's deliveries are untouched. An event already redelivered 3 times is
    left alone (`givenUp`, informational, one summary log line); at most 200 redeliveries per call; the whole call has 50 seconds
    (under the 60 s request timeout) and answers the counts so far when they run out. Answers
    `{checked, redelivered, skipped, failed, givenUp}` or `{"skipped":"not_configured"}` (`failed` = redelivery calls that errored,
    listings that failed and product repositories that could not be resolved: a scheduler treats `failed > 0` as a failed run); a 429 stops with the counts so far; a second
    concurrent call gets 409 `redelivery_in_progress` (session advisory lock). Nothing is persisted. The engineering entity's
    GitHub token needs the `admin:org_hook` scope. Driven hourly by csm-scheduled-tasks' `product_discussion_webhook_redelivery`.
  - `POST /product-work-items/backfill` `{owner, repository, dryRun, cursor?, maxIssues?, sinceDays?}` is an operator's
    tool (no scheduled task): call it with `dryRun: true` first, then without, repeating with the answer's `nextCursor`
    while `more` is true (default 25 issues a call, max 100; `sinceDays` default 180, fixed by the first call). The
    repository must be in `product_repo_mapping` (400 otherwise). Considered: `Origin/CS` issues, every open one and
    closed ones closed within `sinceDays` (the cursor is `open` then `closed` phase, page, offset; the listing leaves pull
    requests out, so only an empty page ends a phase). `Type/Patch` / `patch` issues and pull requests are skipped and
    counted. An issue with a link only has its missing board events filled in; the
    link's board status is set only while it has none. No comment or body is imported; a newly registered issue gets the
    first-response read for that one link (the same rule as the reconcile phase; a 429 stops the call). A new one is matched by the footer: `WSO2 case id` = a case-like
    work item's `wso2_id`, `Case number` = its `number`; both lines must be present, each resolve to exactly one case,
    and name the same case; anything else leaves it unmatched (registered with `Unmatched`, no account, project or
    AFFECTS link: the unmatched list; the create path and manual registration refuse an empty case id). A known issue
    gets its footer case attached (source `BACKFILL`) unless it already has a link row to that case, active or not;
    it never removes or replaces links. The case's account and project are copied onto the work item only when the
    issue had no active link.
- **Write-back** (migration 0312 `github_command`, RLS 100030; `service/product_discussion_write.go`,
  `service/product_discussion_commands.go`, `repository/github_command_repo.go`; routes in the same gate, `internalOnly`):
  `POST /product-work-items/{id}/comments` (`{body}`, 1-60000 chars), `/board-status` (`{status: WAITING_ON_PRODUCT_TEAM}`),
  `/close` and `/commands/{commandId}/retry` queue the portal's actions on an issue (comment, board move
  WOC to WOW, close as completed) and answer 202 (200 for an `Idempotency-Key` repeat on the same item; a key reused for
  another kind, by another user, or with another comment text or target column is 409 `idempotency_key_reused`;
  a delivered comment keeps only its body hash, so its replay is compared by the body the caller would send now). Refusals are 409 `{message, errorCode}` (`link_inactive`,
  `not_waiting_on_cs`, `command_pending`, `no_tracking_board`, `already_closed`, `not_closed`, `discussion_closed`, `not_failed`) or 400 `unsupported_status`.
  There is no re-open route any more; a SET_STATE `open`/`reopened` command queued earlier is still delivered by the worker
  (`InsertReopen` stays in the repository for that). Comments are refused with 409 `discussion_closed` while the stored GitHub state is CLOSED (replays of an
  earlier key and retries of comments queued before the close are not). A pending close blocks a re-open and the reverse
  (409 `command_pending`); the worker reads a SET_STATE payload's state, empty or missing meaning closed.
  A portal comment is **only a command** (no `comment` row): an ADD_COMMENT whose payload is `{body, text, bodySha256}` (body = the text sent
  to GitHub, text = the user's own text, bodySha256 = hex SHA-256 of the body with CRLF read as LF). The add-comment 202 returns
  `{pendingComment, command}`. When it is DELIVERED (the worker, or an echo's adoption) ONE update sets the status and
  `github_comment_id` and removes `body` and `text` from the payload (the hash stays), and `github_issue_link.content_changed_on` is
  stamped in the same transaction; SET_STATE and SET_BOARD_STATUS stamp it on DELIVERED too. PENDING, FAILED and CANCELLED keep body and
  text. An ADD_COMMENT is never DELIVERED without a `github_comment_id` (`MarkCommentDelivered`; `MarkDelivered` refuses it). GitHub gets
  `**<name>** (CS) wrote:` + blank line + text (name from `"user"`, else the email). **Stored `board_status` and `github_state`
  are never changed by these routes or the worker**: they change only when GitHub confirms, through the webhook or
  reconciliation (which run SLA and s_dip). The worker (`ProductDiscussionCommandWorker`, started in `cmd/api/main.go` under
  `Config.GitInternalsServed`, the predicate `routes.go` uses; `GIT_INTERNALS_COMMAND_INTERVAL`, default 10s) claims due
  PENDING rows with a 5-minute lease (`next_attempt_on` and `leased_until`, both cleared or moved by every completion or reschedule) and writes the attempt count before the first call (so a crash
  mid-call leaves `attempts > 0`, which makes an ADD_COMMENT first look for its own body among the issue's comments since
  `created_on` instead of posting twice). **Order and leases:** one command per discussion is in flight, oldest first. A command is claimable when it is due and (1) no OLDER
  command of its work item (`(created_on, id)`; `id` is a uuidv7, so a re-open's two commands are ordered state first) is PENDING **and
  fresh** (never attempted **and due** (`next_attempt_on <= NOW()`; one parked in the future, like a re-open's reason comment waiting for its re-open, does not hold the younger ones back, apart from its first 15 minutes), or `window_started_on` less than 15 minutes ago, `commandOrderingGrace`): ordering protects against short
  transient failures, a long failure must not freeze a discussion, so a stuck command keeps retrying on its own schedule without blocking;
  (2) no OTHER PENDING command of it has `leased_until > NOW()` (a Retry or a late insert cannot overtake one mid-delivery). `ClaimDue`
  is one transaction of three statements: candidates (one per work item, `DISTINCT ON`), `pg_try_advisory_xact_lock` per candidate
  work item (a held lock skips the item for the tick), then the claiming `UPDATE ... FOR UPDATE SKIP LOCKED` re-evaluating the
  conditions in a fresh snapshot (a single statement cannot see a claim that committed after it began). Claiming a never-attempted
  command starts its 24 h window (`window_started_on = NOW()`). Other discussions are unaffected.
  **Re-open:** its reason comment carries `payload.after` = the SET_STATE id: while that command is PENDING the comment is rescheduled 30 s
  ahead (no attempt, window untouched); FAILED or CANCELLED cancels the comment ("The discussion was not re-opened, so this note was not
  posted."); `Retry` of the re-open puts such a CANCELLED comment back to PENDING in the same transaction.
  **Locks:** every worker transaction that touches the command and the link (`markDelivered`) locks the link row first, like the
  webhook paths (link, then command); a single-row command update (`MarkFailed`, `MarkCancelled`, `Reschedule`, `BeginAttempt`) takes no link lock, and neither does the `ClaimDue` transaction (it only try-locks and updates rows it already holds, so it cannot deadlock with them).
  **One GitHub comment, one command:** a unique violation on `github_comment_id` makes the delivery FAILED ("the GitHub comment was
  already recorded for another portal comment"; ids only in the log) and makes an echo adoption (in a savepoint) a non-echo.
  Re-checks before calling: a close, re-open or comment needs an ACTIVE link (else CANCELLED; a move too, "issue left WOC before delivery").
  A move, close and re-open store `expected = {githubState, boardStatusRaw, boardProjectNumber}` (the link's values at queue time) and, at delivery
  and after the attempt is counted, read **GitHub's live state** (`GetIssueDetail`; `GetProjectStatusHistory`, the entry of the link's
  `BoardProjectNumber`) instead of the stored copy: a close or re-open already in its target state, or a move already in the target
  column, is DELIVERED without a write; a move whose live column differs from `expected.boardStatusRaw` (trimmed, case-insensitive) is CANCELLED
  with `The card was moved on GitHub to "<column>" after this action was requested.` (the text is `lastError`; no reason code exists),
  but only when the board resolved at delivery is the one in `expected.boardProjectNumber` (absent in older rows: compared). Where
  there is no live comparison (NULL `expected`, another board, or no entry for the board in the live history) the stored
  `board_status` must still be WAITING_ON_CS, else CANCELLED "issue left WOC before delivery" (DELIVERED when this command had been
  attempted and the stored status is its target). A failed live read is handled like a failed write (classified, backed off, counts as an
  attempt), except that the issue not being found (404, either read; 422 on the status history) is FAILED for good: "The issue no longer
  exists on GitHub or cannot be read." A close that finds the issue already closed is DELIVERED (INFO log, ids only).
  The WOW option is found by name (trimmed, case-insensitive, HTML-unescaped) in the board's Status field, cached per
  (org, board) and re-read once on a miss; the item id is `github_issue_link.board_item_id`, else found by paging
  items-with-content for the link's node id (its `itemId`; 0 or absent = "not on the tracking board") and stored.
  Permanent (FAILED): GitHub status (`X-GitHub-Status`, else the engineering entity's own) 404, 410, 422, 403 without
  Retry-After, or an engineering entity 400; anything else retries at min(30s*2^(n-1), 1h), at least Retry-After, and gives
  up (FAILED "gave up after 24 h") once `window_started_on` is 24 h old; Retry puts FAILED back with a fresh window.
  **Echo:** the webhook's created comment and the first-response read call `AdoptPendingPortalCommand`: the oldest ADD_COMMENT command
  of the work item whose payload body equals the GitHub body (line endings compared as LF) becomes DELIVERED (a PENDING one wins over a FAILED one; FAILED only when no PENDING matches) and
  takes the GitHub id (`github_command.github_comment_id`), loses body and text from its payload and stamps `content_changed_on`; the comment is not a
  first response. A third rule recognises a **second copy** (a retry posted the text twice): the SHA-256 of the comment's body equals
  `payload->>'bodySha256'` of any ADD_COMMENT command of the item, whatever its status (no state change). A bot sender's `created` comment
  (webhook) is claimed and only run through the adoption (no first-response write), so a lost POST answer is not retried into a duplicate. The old `github_outbound_queue` is not involved (trigger 0206 acts on
  type COMMENT only; these are WORK_NOTE with no `github_*` columns).
    Created in one transaction with source `BACKFILL` for the link, all comments (origin GITHUB) and the history on
    the repository's board (the unarchived board entry with the lowest number when a shared repository has several);
    the footer email is stored, never resolved to a user. A failed read of one issue is counted in `failed` /
    `failedIssueNumbers` and the issue is retried by the next run; a 429 stops the call with the cursor on that issue.
- **SLA clocks and tag follow-ups** (`service/product_discussion_effects.go`; optional, wired with git internals only through
  `ProductDiscussionDeliveries.WithWorkItemSLA` and `service.WithWorkItemSLA`). After a repository write has committed, the
  webhook branch calls the product-discussion SLA engine and the `s_dip` rule: a close/reopen event applies at its own time
  (`SnapshotOutcome.EventNewest` = nothing later is stored, else rebuild); a board move applies inline when in order
  (`Inserted && Applied`) and rebuilds when late or when it corrected a reconcile's synthetic event
  (`BoardStatusOutcome.Adopted`); a changed priority (`PriorityChanged`) revises the clocks; a `github_state` flip with no
  event of its own rebuilds. **On the webhook path they run asynchronously** (a goroutine over `WithoutCancel`, one 30 s
  timeout for all steps of a delivery, SLA step then tag rule, at most 8 at once, a delivery waits 1 s for a slot and then
  drops its follow-up with a warning; a panic in one is recovered and logged; at shutdown `closePublishers` waits up to 10 s for the running ones first). They are best effort, an error is logged and
  never fails the delivery, and a dropped or failed one is **repaired by the hourly reconcile**, which for every ACTIVE
  linked issue it visits (board items and the missing-link refresh), changed or not, rebuilds the clocks, revises them
  (old-priority clock cancelled, missing one registered back-dated) and runs the tag rule; `RewriteClock` skips a row whose values are unchanged (`sla` is audited per column, so an unchanged hourly rewrite would log churn). Backfill registers the clocks
  of a created issue and converges a known one it fills; both run synchronously inside their own time budget. A duplicate
  delivery is refused before any of this. The read model: summaries and the detail carry `sla` (state, consumed,
  remaining, budget, running, paused-since, from the newest started, not cancelled RESOLUTION clock; the budget is the
  policy's duration) and `nonStandardColumn`; search takes `mine`, `boardStatuses` and `sort` (`created`, `pausedSince`,
  `slaPercentage`; the percentage sorts on the stored column, as of the last engine write). `POST /slas/search` and
  `GET /slas/{id}` never return a clock of an internal-only work item (a product discussion).
- **Product discussion SLA, two clocks (migration 0312, `docs/sla.md`).** Per priority an Acknowledgement/Response clock and a
  Resolution clock (P0: Response only; no priority: none). `acknowledged` is a
  `slacondition` field (known to the grammar, never matches case or incident facts): "TRUE" once `github_issue_link.first_response_on`
  is set (see the `issue_comment` rule above; deleted comments still count; the bot list is applied when it is written, not by the facts
  query). A last-activity time is `GREATEST(github_updated_on, newest status event)`. The replay inserts it as a
  pseudo-event, so the RESPONSE clock completes at the comment's time; `identityFacts` clears it so an acknowledged issue's
  RESPONSE policy stays relevant. The RESPONSE start condition ends in `acknowledgedISEMPTY` (registration is blocked only by
  an OPEN clock of the policy). A webhook comment `created` that moved `first_response_on` runs a recalculate follow-up.
  **Closed discussions keep their old results:** `rebuildRelevantClocks` does not create missing clocks for a RESOLVED/CLOSED
  issue that already has any clock of a `PRODUCT_DISCUSSION` policy (`HasAnyProductDiscussionClock`). **`ReviseWorkItemClocks`
  keeps** applicable policies' clocks plus those relevant by identity, so a just-acknowledged RESPONSE clock is completed, not
  cancelled; a clock of another priority or of a retired policy is still cancelled. The whole decision (applicable and relevant lists, the keep set, the cancellations, then the retire, register and rebuild) is made inside the per-issue lock from the facts read there; only the candidate policies are loaded before the transaction (`runLocked` with a `pdRevise`), so a follow-up of an older priority change cannot cancel the newer priority's clock.
- **A new product discussion's SLA clock is registered at creation** (`WithProductWorkItemSLA`, after the request is
  COMPLETED and before the s_dip rule; best effort, logged), back-dated to the issue's GitHub creation, so a board
  that does not auto-add new issues still has a clock before the first status event or reconciliation.
- **Dashboard and report routes (phase 4, same gate, `internalOnly`):** `GET /product-work-items/dashboard`,
  `GET /reports/product-discussions` (same answer, `ProductDiscussionDashboard`, over one week or month) and
  `GET /reports/product-discussions/recipients`. Every definition (open, resolved on, waits on, WOC since, SLA outcome,
  blocked case, product of an issue) is in one pure function, `BuildProductDiscussionDashboard`
  (`service/product_discussion_dashboard.go`), fed by `repository/product_discussion_dashboard_repo.go` (one row per issue
  with a non-DELETED link, newest clock via `loadProductDiscussionClocks`); calendar is Asia/Kolkata. An issue's product
  is the `product_repo_mapping` row of its owner/repository, preferring board number, then label, then active, then
  name; none is "Unmapped". `product_repo_mapping.lead_emails` (migration 0311, set by SQL) feeds only the
  recipients route; it is deliberately not in `domain.ProductRepoMapping` or `GET /products/github-repo`, which has
  no access check (it leaves out `isInternal` and `boardProjectNumber` for a caller that is not internal). Test: `product_discussion_dashboard_test.go`, `..._integration_test.go`, `server/product_discussion_dashboard_routes_test.go`.
- **Product-lead dashboard routes (same gate):** `GET /product-work-items/lead-dashboard`, `.../timeseries` and `.../items`
  (`internalOnly`) and `POST /product-work-items/sla-snapshots` (`serviceOnly`; csm-scheduled-tasks, once a day).
  Every definition is in `service/product_lead_dashboard.go` (`leadModel`, pure: `now` is passed in), fed by the phase 4
  loader plus the RESPONSE clock, `github_updated_on` and `board_status_raw`, and by `repository/product_lead_dashboard_repo.go`
  (tier policies, the board status map constant `repository.boardStatusMap`, the snapshot table). Two clocks always: acknowledgement (RESPONSE) and resolution; a
  discussion's bucket per clock is violated, atRisk, onTrack, paused, finished or none, and the six partition the open set.
  **No priority is named in Go:** the tiers are the `priority=X` equality terms of the active `PRODUCT_DISCUSSION`
  `sla_policy.start_condition` rows (read with `internal/slacondition`), natural order; a stored priority that is not a tier
  reads as null. A new tier is new policy rows, nothing else. `products` filters all but `byProduct`/`volume`/`options`,
  `priorities` all but `byPriority`/`options`; a count on the overview equals `total` of the matching `/items` call.
  `product_discussion_sla_snapshot` (migration 0312, RLS 100030, not audited) holds one row per open discussion per
  Asia/Kolkata day (`status` is the effective state: reopen applied, OPEN when off the board); the write replaces the day
  (`?date=` today or yesterday only, so a run just after midnight can still label its own day; the state is always live) and
  prunes rows older than 400 days from today. `options.statuses` is built in code (OPEN, REOPENED, the non-terminal map
  statuses once each, states present in the open set, OTHER) and is what the items `statuses` filter validates against; the product is resolved at read time
  from the current rows (a snapshot row whose discussion is gone has none, so a `products` filter drops it). The loaded rows
  are cached `GIT_INTERNALS_LEAD_DASHBOARD_CACHE_TTL`; standing never is. Test: `product_lead_dashboard_test.go`,
  `..._service_test.go`, `..._integration_test.go`, `repository/product_lead_dashboard_repo_integration_test.go`,
  `server/product_lead_dashboard_routes_test.go`.
- **`s_dip` is maintained by entity-service** (`service/product_discussion_case_tags.go`,
  `repository/product_discussion_case_tag_repo.go`; wired only with git internals active). A case that has at least one
  AFFECTS link from a product discussion carries `s_dip` exactly while one of its actively linked product discussions is open
  (not RESOLVED, not CLOSED; CLOSED when the GitHub issue is closed; a GitHub reopen newer than the latest board move
  makes a card still on RESOLVED/CLOSED open again, as the SLA engine reads it; not on a board = open). The rule runs
  after a create (once the request is COMPLETED), a link and an unlink, a webhook state change, deleted or transferred
  delivery, and every reconcile visit, under a per-case advisory lock, and never fails the
  request. **It only removes an `s_dip` when every attachment of the tag on the case was created by the rule's own actor**
  (`work_item_tag.created_by` = `product-discussion-case-tags`); a tag a person attached, or re-attached after removing it, is manual and is never removed.
  A case with no product-discussion link is never touched; `patch` is never removed. Each automatic change writes a work
  note. Tags go through `CaseService.AddCaseTagAs` / `RemoveCaseTagAs` (the latter is `RemoveCaseTag` with an explicit
  actor, for callers with no user token). The lock is taken with `pg_try_advisory_xact_lock` in a short transaction, retried with a jittered backoff (50 ms doubling to 1 s) until the caller's deadline, so waiting holds no connection. Known limits: the lock holder's transaction holds a pooled connection while the tag
  and note calls take another (two per holder); a person removing and re-adding `s_dip` in the instant between the rule's read and its
  delete can lose the re-add until the next run.

`SearchCasesRequest.ExcludeFields` (`case_search.go`) lets a list leave a heavy field out of every row. Only
`"description"` is supported (rich text, megabytes on some cases; a 20-row page was ~1.25 MB, almost all
of it descriptions); anything else is a 400 from `validateSearchExcludeFields`, from `validateSearchExcludeFields`. Default (field absent) is byte-for-byte unchanged:
`SearchCaseView.Description` keeps its no-`omitempty` tag, so an excluded description serialises as
`null`, the same as a case with none. On Postgres `caseRepo.SearchCases` swaps `wi.description` for
`NULL::text` in the page query, so the column is never read, with the scan shape unchanged; the WHERE
clause is untouched.
`/cases/search` only: aggregate, announcement-registry and every other search ignore it.
