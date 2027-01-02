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

`SearchCasesRequest.ExcludeFields` (`case_search.go`) lets a list leave a heavy field out of every row. Only
`"description"` is supported (rich text, megabytes on some cases; a 20-row page was ~1.25 MB, almost all
of it descriptions); anything else is a 400 from `validateSearchExcludeFields`, from `validateSearchExcludeFields`. Default (field absent) is byte-for-byte unchanged:
`SearchCaseView.Description` keeps its no-`omitempty` tag, so an excluded description serialises as
`null`, the same as a case with none. On Postgres `caseRepo.SearchCases` swaps `wi.description` for
`NULL::text` in the page query, so the column is never read, with the scan shape unchanged; the WHERE
clause is untouched.
`/cases/search` only: aggregate, announcement-registry and every other search ignore it.
