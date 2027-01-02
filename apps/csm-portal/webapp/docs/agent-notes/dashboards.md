# Dashboards: My Dashboards, sharing, and the config-driven widget system

Read when changing My Dashboards (save, rename, share by link) or anything in `features/csm-dashboard` (widget wire shape, per-resourceType config, group-by charts).

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## My Dashboards: the name on Save, and Rename

A saved dashboard's name is its definition's `displayName` (entity-service keeps it as the row's `name`:
unique per owner ignoring case, at most 255 characters). The user sets it in one dialog,
`DashboardNameDialog` (`features/csm-custom-dashboards/components`), used in three places:

- **Save on the generate page**, for a new dashboard and for "Edit with AI" alike
  (`GenerateDashboardPage.tsx`): the dialog opens with the draft's name (the one the model gave it, or
  the edited dashboard's own), so keeping it is one click, and the draft is PUT under the name
  confirmed. An edit is still saved in place, under the same id.
- **Rename in My Dashboards** (`MyDashboardsPage.tsx`, the pencil icon beside each switcher entry's
  delete icon): `useRenameCustomDashboard` reads the dashboard (`GET /dashboards/custom/{id}`), sets
  only `displayName` and PUTs it back under the same id. The row is updated in place, so its widgets,
  shares (people and teams) and creation time stay. Rename stays off until the name actually changes.
- A refusal shows **in the dialog, under the field**, never in a banner, and the dialog stays open:
  a name the user already has (409, `saveErrorMessage` / `renameErrorMessage`, one wording), another
  4xx in the backend's words (the 50-dashboard limit, a dashboard that is gone, one saved under rules
  that have since changed: its read is a 422 and it is never saved again). The name is trimmed;
  empty and over-length names never reach the backend.

Phase 1 of this feature is in production, so a change here must leave users' saved dashboards as they
are. Rename and an edit's Save send the served form back, and only the backend's round trip
(`draftToDefinition`, see `apps/csm-portal/backend`'s own `CLAUDE.md`, "Custom dashboards") turns it
into the stored definition unchanged: do not build a saved dashboard's PUT from anything other than
what `GET /dashboards/custom/{id}` returned.

## Sharing a dashboard by link (the Share dialog's Anyone tab, and the link page)

The owner shares a saved dashboard with people, teams or anyone internal who has its link, from
`ShareCustomDashboardDialog` (`features/csm-custom-dashboards/components`), whose toggle reads
**People / Teams / Anyone**. The rules are entity-service's (its `CLAUDE.md`, "Saved custom dashboards:
sharing by link"); the webapp only shows them.

- **Anyone tab**: `DashboardLinkSection` in place of the search. The switch "Anyone with CSM Portal Viewer
  access and the link can view" turns the link on (`usePutCustomDashboardLink`) or off
  (`useDeleteCustomDashboardLink`), both answering into the cached link (`useGetCustomDashboardLink`,
  key `CSM_CUSTOM_DASHBOARD_LINK`). While it is on: the link (`dashboardLinkUrl`,
  `utils/dashboardLinkUrl.ts`, `/dashboard/shared/link/<linkId>` on this origin) with a Copy button, and
  "Opened by N people" (never who). Turning it off takes the dashboard from everyone who had it only
  through the link; turning it on again makes a new link.
- **"Shared with"**, under every tab, starts with an "Anyone with CSM Portal Viewer access" row while the
  link is on. The dialog reads the same link query, so the switch changes the row at once. "Not shared
  with anyone yet." shows only when no person, no team and the link is known to be off: a link still
  loading waits, and one that could not be read says so instead.
- **The link page** (`pages/OpenDashboardLinkPage.tsx`, route `dashboard/shared/link/:linkId` in
  `App.tsx`, under the Dashboards tab strip): opens the link once (`useOpenDashboardLink`, the id in the
  POST body, never a URL the backend logs) and replaces itself with `/dashboard/my/<id>` when the caller
  owns it, else `/dashboard/shared/<id>`. A 4xx shows the backend's words ("Couldn't open the link", with
  a way to Shared Dashboards); anything else is generic; the link id is never shown. **The answer is kept
  in the page's own state from `mutateAsync`, not read from the mutation**: `main.tsx` renders under
  `StrictMode`, whose remount detaches `useMutation`'s observer, so `isSuccess` never arrived and the page
  hung on "Opening the dashboard…" (a test runs it under `StrictMode`). A ref keeps the call to one per
  link id.
- **Shared Dashboards** names one the user has only through its link "Opened from a link shared by
  <owner>" (`sharedViaLink`); a team share's wording wins when both are set. A dashboard whose owner was
  deleted names them "a former user"; it stays while somebody can still see it, its link included.

## Product discussion page: GitHub Markdown in and out

The description and comments are a separate query (`GET /product-work-items/{id}/content`, `useProductWorkItemContent`) that is enabled only for an ACTIVE link and has `retry: false`: a dead link (inaccessible, transferred, deleted) or a `link_not_active` / `github_issue_not_found` answer shows a neutral notice with Open on GitHub and no Retry, and only `github_unavailable` (or anything else) offers Retry; nothing refetches it automatically, and a caller must not `refetch()` it while the link is dead. `Retry-After` is not honoured: `BackendApiError` carries no response headers.

The product discussion page (`ProductDiscussionDetailPage.tsx`) reads and writes GitHub-flavoured Markdown. Comments
are not stored by the portal: the body and the comments are read live from GitHub through `/content` and comments are
sent to GitHub as Markdown. Bodies and comments render through `CsmCaseCommentBubble` with the `githubAssets` prop
(`markdownToHtmlGitHub`: markdown-it with `html: true`, `linkify: true`, `breaks: true`, then `sanitizeGitHubHtml`; see
the section "Product discussion bodies render raw GitHub HTML" above), not through `markdownToHtml` / `html: false`. The
composer (`MarkdownCommentInput`) uses `Editor` with `format="markdown"`: `value`/`onChange` are Markdown (converted
with `@lexical/markdown`, transformers in `markdownTransformers.ts`; tables export as GFM tables), the toolbar hides
what Markdown cannot express, and the initial value is imported once per mount, so give the editor a new `key` to
load a different value (re-importing while typing moved the caret to the start). Switching back from "Markdown
source" remounts it with `keepImportedMarkdown`, so the import (which escapes raw HTML and flattens what it does not
model) does not replace the source until the user edits. The default `format="html"` is unchanged for every other editor.

A closed discussion takes no comments (server 409 `discussion_closed`; the composer shows the blocked box with "Open
follow-up discussion"). The write-back state lives in `ProductDiscussionActionsProvider`, so the menu and the box share
it; the case tab's single-discussion card (`CaseProductDiscussionCard`) uses the same provider and hooks.
"Waiting for GitHub" judges only the newest command of a kind (commands are newest first, SET_STATE carries
`targetState`): judging every command let an older delivered close keep the page waiting after a newer confirmed
state change.
The Git issue dialog is mounted only through `RaiseProductDiscussionDialog` (case page and follow-ups), never inline.

The page's data comes from two queries. `useProductWorkItem` is the detail (database only, polled while a command is
pending); `useProductWorkItemContent` is what lives on GitHub (description, issue facts, comments), read live, never
polled, `staleTime` 30 s with `refetchOnMount: true`, and enabled only once the detail of that id has loaded. Polling or
invalidating the detail must never fetch the content, and two things guarantee it: the content key has its own root
(`CSM_PRODUCT_WORK_ITEM_CONTENT`, not under the detail's key) so no prefix invalidation of the detail reaches it, and
the only code that invalidates the content from the detail side is the one check in the detail's `queryFn`
(`commandDeliveredBetween`, skipped while a content read that is at least as new is already in flight). Do not add
another invalidation or an `onSuccess` refetch. `pendingComments` (portal comments GitHub does not have yet:
PENDING, FAILED or CANCELLED) come from the detail, not the content; `useDiscussionComments` merges them after the
content's comments and keeps a just-delivered one until the content carries its command id.

## Smart incidents (incident page and Incidents list)

entity-service raises a smart incident for a group of alerts with one root cause (`docs/specs/smart-incident-creator.md` there; naming: `smart-incidents.md`).
`useGetIncidentSmartIncident` (`api/useSmartIncidents.ts`, `GET /incidents/{id}/smart-incident`) is read by `CsmIncidentDetailPage` for two things:

- **Alerts tab:** `SmartIncidentPanel` shows a smart incident's AI analysis (summary, reasoning, root causes
  ranked with confidence and evidence alerts, an "AI generated" chip and notice) and its grouped alerts with the
  incidents they raised; for another incident, a banner naming the smart incidents its alerts were grouped into.
  Nothing otherwise.
- **The resolve warning:** resolving a smart incident resolves every open incident its alerts raised (entity-service's
  child cascade). `openSmartLinkedIncidents` (`utils/smartIncidents.ts`) lists them and `SmartIncidentCascadeWarning`
  names them in both places that can resolve: `IncidentResolutionDialog` and `EditIncidentDialog` (only when the
  target is Resolved; Closed does not cascade). A resolve invalidates the smart incident query
  (`refreshIncidentRecords`).

The Incidents list shows a "Smart" chip on `smart` rows and has a "Smart incidents only" filter (`smartOnly`, URL
`incSmartOnly=1`, sent as the flat `filters.smartOnly` only when on; the ServiceNow data source refuses it).

## Audit log (Settings > Audit log, admin only)

`features/csm-admin/audit-log/`: `CsmAuditLogPage` has two parts. **Log** (`AuditLogViewer`) is the audit log newest first with filters (table, record id,
field, action, changed by exactly as logged, a UTC day range that opens on the last 7 days and may not exceed 366). Typed filters apply on Search, not per keystroke; choosing an Action from the list searches at once. The log's **Copy link** searches the filters in the form first, so the link and the results agree. Picking a table the schema has lists its columns (and `__row__`) as the Field suggestions. The searched filters are also in the address (`table`, `record`, `field`, `action`, `by`, `from`, `to`), so the page can be shared; an unusable value falls back to the opening filter. An entry's **Copy link** adds `entry=<id>` over a one-day window of its table, record and field, so the search does not depend on the opener's filters. A record changed many times that day on one field can still push it past the first page, and then the screen says it is not in these results; a lookup by id would close that gap.
Paging is by cursor, through `TablePagination` with `count={-1}` (the log is large and growing, so there is no total): previous, next and first buttons and rows per page, no last button, the range counts only the rows on the page (`nextCursor` from the server; the page keeps
the stack of cursors it came through). A delete is one `__row__` entry holding the whole old row, or, in older rows, one DELETE entry per column; the screen shows both. A masked column's value arrives as the string `"[hidden]"`.
**Audited tables** (`AuditedTablesPanel`) lists every table of the schema as Audited, Stopped or Not audited. Nothing is changed from it directly: **Request to start / Request edit / Request stop / Request to turn on** each send `POST /audit-log/requests` (`START`, `EDIT`, `STOP`, `RESUME`) and the screen says another admin has to approve it. A table with a request waiting shows "Waiting for approval" and its buttons are off (the server allows one open request per table). The tab filters and pages in the browser instead: the server returns every table at once (a few hundred), so it uses `TablePagination` (25, 50 or 100 a page), going back to page 1 when the search, status or sort changes. The sort is newest set up first by default (`registeredOn`, the first time a table was registered), or oldest first, or by name; a table never set up has no date and comes last.
**Requests** (`AuditRequestsPanel`, the tab label carries the number waiting) lists the requests, waiting ones by default, with a status filter and the same `TablePagination`. On a request somebody else made: **Approve** (the dialog says what will happen first, then makes the change at once) and **Reject** (a note is required); on your own: **Cancel request** only (compared with `useCurrentUser().user.email`, ignoring case). That is a convenience: the server refuses the asker approving or rejecting, and anyone but the asker cancelling, and the dialog shows its reason. A request nobody decides expires after 7 days. The list is 200 at most; when older ones were left out (`truncated`) the tab says so and the status filter narrows it. If the check for waiting requests fails, the Audited tables tab says so instead of showing none waiting.

- **Choose the columns before the first request** (`AuditTableSettingsDialog`): a value that has been logged cannot be taken back. A column is left out (nothing
  recorded) or hidden (recorded as changed, value not kept), never both; a key column can be neither, and a binary column is never logged.
- Admin only in three places: the tab filter in `CsmAdminLayout`, `CsmAuditLogRouteGuard`, and `PermAdmin` on every backend route. The rows hold old and new values
  of everything audited, so nothing from them is stored in the browser or logged.
- Entity-service serves it only with `CSM_AUDIT_LOG_ENABLED=true`; without it the page shows "not available" on the tables call and an error on the log.

## The config-driven dashboard widget system

`AgentsLandingPagePilot` (rendered from `CsmDashboardPage.tsx`, alongside the older `AbtDashboardHeader` dashboard/team switcher) is a **fully backend-config-driven** widget grid — there is no frontend-side widget registry. The backend's `DASHBOARDS_CONFIG` env var (a JSON array, parsed into Go's `dashboard.Dashboard`/`dashboard.WidgetTemplate` — see `apps/csm-portal/backend/internal/dashboard/widgets.go`) is the single source of truth for which dashboards exist, which widgets each one has, and how each widget is filtered. The frontend never hardcodes a widget list; it only knows how to *render* whatever shape/resourceType combination the backend sends.

Other components in this same folder (`CaseCompositionCharts`, `CompositionDonut`, `CaseCountsMatrix`, `CustomerSummarySection`, `RecentActivitySection`, `MyAssignedCases`) are a separate, older composition-chart system that isn't currently wired into `CsmDashboardPage.tsx` — don't confuse them with the widget system below.

### The wire shape (`src/api/backend/types.ts`)

`GET /dashboards` returns `BeDashboardListItem[]` (id/displayName/isDefault/isTeamBased — enough for the dashboard switcher). `GET /dashboards/{id}` returns the full `BeDashboard`, whose `widgets: BeDashboardWidget[]` is the actual per-widget config:

```ts
interface BeDashboardWidget {
  widgetId: string;
  displayName: string;
  description?: string;        // subtitle shown under displayName; not shape-specific by design
  resourceType: BeWidgetResourceType;  // "case" | "incident" | "change_request" | "account" | "project"
                                        // | "user" | "time_card" | "problem" | "product_vulnerability"
  shape: BeWidgetShape;         // "count" | "list" | "pie" | "bar" | "line"
  gridWidth: number;            // 1-12, CSS grid columns this widget occupies
  filters: Record<string, unknown>;  // opaque; passed verbatim as the filters of that
                                      // resourceType's own POST /{resourceType}s/search
  groupBy?: string;             // present on the wire; unused today — `slices` (below) is what
                                 // actually drives pie/bar grouping
  listLimit?: number;           // shape "list" only: how many rows to show
  slices?: BeDashboardPieSlice[]; // shapes "pie"/"bar" only: see below
  section?: string;            // groups widgets under a titled sub-heading — see below
  days?: number;                // shape "line" only: size of the trailing day window; see below
  series?: BeLineSeries[];      // shape "line" only: ["opened"] or ["closed"] draws one line; absent draws both
  startDate?: string;           // shape "line" only: a fixed window's first day, instead of days; see below
  endDate?: string;             // shape "line" only: its last day (inclusive)
  bucket?: BeLineBucket;        // shape "line" only, with startDate/endDate: "day" (default), "week" or "month"
}

interface BeDashboardPieSlice {
  label: string;
  color?: BeWidgetPaletteColor;  // "primary" | "secondary" | "success" | "error" | "info" | "warning"
  filters: Record<string, unknown>;  // this slice's own criteria only — merge under the widget's
                                      // own base `filters` (slice keys win) to resolve its total
}
```

Every field beyond `widgetId`/`displayName`/`resourceType`/`shape`/`gridWidth`/`filters` is optional and `omitempty` on the wire — a widget/dashboard that doesn't set them behaves exactly as if the field didn't exist.

### How each `shape` resolves its data

Four of the five shapes do the same thing — issue that `resourceType`'s own `POST /{resourceType}s/search` and read the response — they just differ in *how many* searches and what they do with the result(s). The fifth, `"line"`, is its own fixed resolution path against a dedicated endpoint instead:

- **`count`** (`useWidgetData`, shape `"count"`): one search, `pagination.limit: 1`, reads `total`. Renders a big number, the whole tile is a link to that resource's own tab (`WIDGET_RESOURCE_CONFIG[resourceType].buildHref(filters)`).
- **`list`** (`useWidgetData`, shape `"list"`): one search, `pagination.limit: listLimit ?? 4`, reads the item array. Renders through `WIDGET_LIST_RENDERERS[resourceType]` (`widgetListConfig.tsx`) — reuses each resource's **own real tab component** where one exists (e.g. `case` renders through the identical `CasesList` the Cases tab uses, via the same `mapCaseSearchViewToRow` mapper), falling back to the generic `DashboardMiniTable` otherwise. A "View more" link (shown only once `total > (listLimit ?? 4)`) goes to a dedicated, real, bookmarkable preview route (`DashboardWidgetPreviewPage`, `/dashboard/:previewSlug`) with pagination and search — not directly to the resource's own tab.
- **`pie`** / **`bar`** (`useWidgetPieData` for a hand-authored `slices` config, `useWidgetGroupByData` for a server-side `groupBy`): one search **per `slices` entry** (or one `POST /{resourceType}/aggregate` call for `groupBy`), each with `pagination.limit: 1`, merging that slice's own `filters` under the widget's base `filters` (slice keys win). Both hooks are shape-agnostic — they just resolve N labeled totals; `DashboardPieChart`/`DashboardBarChart` (both under `components/`) render the same resolved data as wedges or bars respectively. Each wedge/bar/legend row navigates to that slice's own filtered destination the same way a `count` tile does — **unless** `groupBy.linkResourceType` is set, in which case a named bucket's click-through goes instead to that OTHER `resourceType`'s own `detailHref`, keyed by the bucket's raw `key` (e.g. `groupBy: {field: "account", linkResourceType: "account"}` on a `case`-resourceType widget sends each bar to that account's own detail page — `/customers/accounts/{id}` — rather than the Cases list filtered to it). This only applies to a named `groupBy` bucket (never a hand-authored `slices` entry, and never the synthetic "Others" bucket, which carries no id of its own); backend-enforced at config-load time to only ever accompany `groupBy.field`, never `groupBy.bucket`. A total of `0` across every slice renders an empty state (inbox icon + "Nothing to show here right now"), not an all-grey chart.
- **`line`** (`useCaseVolumeTrendData`, `resourceType: "case"`; a `plg_registration` line is under "PLG widgets" below — backend-enforced at config-load time, see `registry.go`'s own validation): one call to `POST /cases/volume-trend`, a dedicated case-volume-trend endpoint, **not** `/cases/search` — the widget's `filters` is forwarded verbatim as that request's own `filters`, alongside `days` (defaults to 30 when the widget omits it; the endpoint itself caps it at 90). The response is always exactly two named series ("Opened"/"Closed"), one point per day; the hook zips them by date into one `{date, opened, closed}` array for `DashboardLineChart` (`components/`, built on `@wso2/oxygen-ui-charts-react`'s own `LineChart`) to render as two lines, colored by this app's own semantic palette (`info` for Opened, `success` for Closed) rather than a chart-library hue rotation. A point is one day and one line, so it is a filter after all: with `linePointClickThrough` (a `DashboardWidgetGrid` prop that My Dashboards and Shared Dashboards set; system dashboards, the dashboard builder and the generate / Edit with AI preview leave it off, so a click there would not leave unsaved work) a click on a point opens that day's cases the way a pie slice opens its own: `linePointQuery` (`utils/linePointQuery.ts`) gives `createdOn` (Opened) or `closedOn` (Closed) `gte` and `lte` that `YYYY-MM-DD`, and `linePointFilters` merges them over the widget's filters, intersected with the widget's own bounds on that field (the later `gte`, the earlier `lte`; the tighter one keeps its own value, a placeholder staying a placeholder), because the trend counted the point with both and entity-service keeps only one `gte` and one `lte` per field; then the same `buildHref` and Back state. Date-only values are read by the case search as that whole UTC day, the trend's own bucket, on the same `created_on` / `closed_on` columns, so the list matches the point; it can differ when a case changed after the trend cached that day (a past day is cached for 120 days, today until UTC midnight). The point is clicked with the mouse only (the hovered dot is drawn by a function `activeDot`, the only form that knows both the row and the line). The `Card` itself stays plain, non-link chrome: the chart as a whole is not one selector. An all-zero trend (every point 0 across both series) renders the same empty state `pie`/`bar` do. A widget's `series` (`["opened"]` or `["closed"]`) draws only that line and its legend entry, and the empty state then counts only the drawn line; without `series` both lines are drawn, which is what every line widget saved before the field shows. Both lines keep the order Opened, Closed whatever the order `series` lists them in. The endpoint still returns both series either way. A widget's `startDate` / `endDate` / `bucket` replace `days` with a fixed window (a past period such as "December 2025", or "this year by month"): `DashboardWidgetGrid` passes them to the tile, and `useCaseVolumeTrendData` (its last argument) sends them instead of `days`, a relative date placeholder resolved first to a UTC calendar day (`resolveRelativeDatePlaceholderToUtcDate`: the endpoint counts by UTC day, so "this week" starts on the same Monday for every viewer and "today" is never a day the service has not reached yet, unlike a time card's bounds, which are the viewer's local days) and a plain date as it is. A week or month point carries `endDate`, its last day in the window, so `DashboardLineChart` labels it by the days it covers ("Dec 1-7", "Dec 29-Jan 4") or by month and year ("Dec 2025"), and a click passes that last day on, making `linePointQuery`'s `lte` the point's last day instead of its first. A line widget without these fields sends `days` exactly as before. A widget's `chart: "bar"` (`DashboardWidgetGrid` -> the tile -> `DashboardLineChart`) draws the same points as bars with the library's `BarChart` (`bars`, one per drawn series, Opened and Closed side by side, the lines' colors, labels, legend and empty state; an `XAxis` child thins the labels as the lines' `interval: "preserveStartEnd"` does): the same single request, so a relative window such as "this year by month" keeps moving with the date, which month slices on a `bar` widget could not. With `linePointClickThrough` a click on a bar opens its cases exactly as a click on a line's point does (the same `onPointClick`, `linePointFilters` and Back state). `"line"` or no `chart` draws lines.

`DashboardWidgetTile.tsx` is the per-widget dispatcher: it reads `shape` and picks which of the above to render, plus the shared per-widget loading/error states.

**`count`/`pie`/`bar` only ever read `total` off these searches, never the rows — so for the case-family `resourceType`s they're sent with `countOnly: true` instead of plain `api.post`.** `postCountingOnly` (`api/backend/postCountingOnly.ts`, the mirror of the pre-existing `postSkippingTotal.ts`) sets the flag, retries without it on a 400, and latches it off for the rest of the session once that happens — so a portal built against an entity service that predates the field doesn't strand every count/pie widget. Reported live, with a real load test and a perf-database replay, as a meaningful chunk of the dashboard's own database time: the backend was always running a full page query (`ORDER BY ... LIMIT n`, then discarding the one row) purely so this hook could read `total` off the same response — see entity-service's own `CLAUDE.md` for the `countOnly` field and its database-side savings. Gated on `config.searchEndpoint === "/cases/search" && !config.buildSearchRequestBody` in both `useWidgetData`'s `shape !== "list"` branch and every slice query in `useWidgetPieData` — `countOnly` is a case-search-only field, and a `resourceType` with its own diverging request shape (`case_feedback`) was never designed against it. A `shape: "list"` widget still reads real rows, so it never sends the flag.

### `section` grouping

`AgentsLandingPagePilot.tsx`'s `groupWidgetsBySection` groups a dashboard's widgets by their `section` value, preserving the order each distinct value (including the untitled default, for widgets with no `section`) first appears among the widgets array. Widgets sharing a `section` render together under one bold heading, separate from the rest — e.g. a handful of SLA-violation `count` widgets can all set `"section": "SLA Violation"` to appear grouped under that heading without needing a separate dashboard. No `section` set anywhere (the common case) renders exactly as before this field existed: one untitled group, with `pie`/`bar` widgets still visually separated from `count`/`list` ones within that group.

### Per-resourceType config (`config/widgetResourceConfig.ts`, `config/widgetListConfig.tsx`)

`WIDGET_RESOURCE_CONFIG` is the one place that knows, per `resourceType`: its search endpoint, response items key, list-row label extractors, tile icon/color, `buildHref` (translates a widget's opaque filters into that resource's **own** tab's URL filter scheme — e.g. the dashboard's lowercase `catastrophic`/`critical`/... severity values get translated to the Cases tab's own `S0`/`S1`/... codes), and `previewSlug` (the URL segment for that resourceType's `/dashboard/:previewSlug` preview page). Adding a new `resourceType` the backend can send means adding an entry here and to `WIDGET_LIST_RENDERERS` — everything else (tile rendering, preview page, pagination) is generic over any entry in these two config objects.

**A tile and the list it opens must show the same records.** The tile counts with the widget's own filters; the list is rebuilt from the URL `buildHref` writes, and a filter the URL scheme or the list has no place for used to vanish without a trace, so the list held more than the tile counted (reported live: an "SLA violations" tile reading 739 opened a list of 836). The rule now is lossless-or-preview:

- Case-family widgets: `translateCaseDashboardFiltersChecked(filters)` returns the `CasesFilters` it could build and `lossless`. `lossless` is false when any entry of the widget's `filters.filters` was not taken (a field with no `CasesFilters` home such as `accountEscalationActive` or `stateEntered` / `stateEnteredOn`, a second `in` entry on one field, a bound given twice, an unknown severity, any `projectOnboardingStatus notIn`: the backend keeps a case whose project has no onboarding status under `notIn` but drops it under `in`, so "in every other value" would list fewer cases than the tile counted), when another top-level key (an `anyOf` OR group, a flat legacy key) holds a value, or when the filters do not come back unchanged from `readCasesFiltersFromUrl(writeCasesFiltersToUrl(...))` (a state the list's URL reader does not know, a work state without the single in-progress state it needs). `caseFamilyBuildHref` then opens the generic preview page (`/dashboard/preview/...`), which sends the widget's own filters to the search endpoint verbatim, and `DashboardWidgetPreviewPage` skips the editable `CasesFilterBar` for the same widget. Never add a translation that quietly drops a predicate: add the field to the translator AND to the list (`CasesFilters`, or a row in `advancedFilters.ts`'s catalogue, which is what `slaBreached` and `resolvedOn` do) or leave it untranslated so the click goes to the preview page.
- Several `notIn` entries on one field are one exclusion (`tag notIn [patch]` plus `tag notIn [s_dip]` means neither); the translator and `buildWidgetPreviewHref` merge them. Repeated `in` entries are an intersection and cannot be merged, hence the fallback.
- A case-family `groupBy` bar opens its bucket by the field the case search takes for it: an `account` or `project` bucket's key is an id, so `bucketQuery` (`useWidgetGroupByData.ts`, `CASE_GROUP_BY_FILTER_FIELD`) filters `accountId` / `projectId`, not the groupBy field (the search has no `account` filter: such a bar used to open a list that failed to load). The translator takes `projectId in` into the list's Projects filter, so a project bar or a generated project tile opens the cases list; `projectId notIn`, `accountId` and `product notIn` have no list home and open the preview page. An announcement tile is the exception: `/announcements` holds no filters, so its `projectId` tile opens the preview page too. A `region` bucket's key is the region itself, so its bar filters `region in [key]`; the cases list has no region filter, so a region bar or tile opens the preview page, whose chips show the filter as written (`region: APAC`, `region not in EMEA`).
- `incident`, `change_request` and `problem` lists read only a few named filters from their URL (`INCIDENT_LIST_FILTER_KEYS`, `CHANGE_REQUEST_LIST_FILTER_KEYS`, none for problems); any other filter value sends the click to the preview page via `hasFiltersBeyond`. `buildHref`'s `ctx` (widget id and name) is what the preview link needs, so every caller passes it; without one the link gets a generic title instead of a dead end.
- `reopened` is a real case state (cases carried over from the previous system hold it and the tiles count them), so it is in `PRIMARY_STATES` and the URL reader, not only a `nextStates` marker.
- `widgetResourceConfig.clickThrough.test.ts` holds one fixture per widget shape of a real overview dashboard and asserts, for each, that the list sends the widget's own request or the click opens the preview page with every filter intact. Add a fixture there when a dashboard grows a new filter shape.

**`project`'s own `buildHref` used to ignore `filters` entirely and always return the bare `/customers/projects` path** — a real, reported bug, not a deliberate "no filter support" choice (unlike `problem`/`task`/`call_request`'s own entries, each of which documents why they have none): clicking a dashboard tile like "Active Onboarding" (`query: {onboardingStatus: ["In-Progress"]}`) landed on the plain, unfiltered Projects page with no way to tell which status it meant, and no URL-driven filtering existed on that page to apply one even if `buildHref` had sent it. Fixed on both ends: `project.buildHref` now encodes `filters.onboardingStatus` as a comma-joined `?onboardingStatus=` query param (the same array-as-comma-list encoding the preview page's own URL round-trip already uses), and `CsmProjectsPage.tsx` reads that param on mount into its own `onboardingStatus` filter state, keeps it synced to the URL via `useSearchParams` as the filter control changes, and sends it through to `POST /projects/search` (a field that endpoint already accepted — see `WIDGET_RESOURCE_CONFIG.project.buildSearchRequestBody`'s own comment on that request's flat shape — but `SearchProjectsRequest`/this page never had a way to set it before). Any other `resourceType` whose `buildHref` returns a bare, filter-ignoring path should be treated as a similar bug unless its own comment says otherwise. `onboardingStatus` is also the only key `PROJECT_LIST_FILTER_KEYS` lists as representable on that URL — a widget filtering by anything else `/projects/search` accepts (`accountId`, `subRegion`, ...) goes through `hasFiltersBeyond`/`widgetPreviewFallbackHref` to the preview page instead, the same lossless-or-preview shape `incident`/`change_request`/`problem` already use, rather than silently landing on a broader list than the tile counted.

Separately, `CsmProjectsPage.tsx`'s `onboardingStatus` used to be seeded from the URL **only in a `useState` initializer**, which only ever runs once on mount — so a URL change that doesn't remount the page (the route stays `/customers/projects`, only the query string differs: browser back/forward across two different dashboard-tile click-throughs, or any other same-route navigation) left the filter control and the search request showing the first click's status instead of the URL's current one. Fixed by dropping the separate state entirely: `onboardingStatus` is now derived straight from `searchParams.get("onboardingStatus")` on every render (`useMemo`, keyed on that string so the array reference stays stable across unrelated re-renders), and `handleOnboardingStatusChange` writes directly to the URL instead of to local state — one source of truth, nothing to go stale. Pagination still needs resetting whenever the param changes, including from an external navigation `handleOnboardingStatusChange` didn't cause (and so didn't already reset itself for) — a small `useEffect` keyed on the param handles that one piece, with the same `eslint-disable-next-line react-hooks/set-state-in-effect` escape hatch (and the same justification: syncing state to an external source) `QuickNav.tsx`'s own initial-`q`/`goto`-param sync already uses.

**`project` widgets by licence download and usage.** `licenseDownloaded` / `usagePublished` (JSON booleans),
`licenseDownloadedFrom` / `To`, `usagePublishedFrom` / `To` and `usageSource`. `projectSearchFilters` unwraps the
single-valued ones and turns the two flags back into booleans after the preview page's URL round trip (a flag that
reads as neither true nor false is dropped), for the search and the aggregate alike. The four date keys are flat
date keys (`FLAT_DATE_FILTER_KEYS`) resolved against the **UTC** date (`UTC_DATE_FILTER_KEYS`), since the usage rows
and the download time are kept by UTC day: "last 30 days" is `__daysAgo:29__` to `__today__` (both ends count, so 30 days) in any local timezone.
The projects list has no control for them, so a tile that sets one (`false` counts as set) opens the preview page,
which `buildHref` does through `hasFiltersBeyond`; do not add them to `PROJECT_LIST_FILTER_KEYS` without a control.
A `licenseDownloaded` / `usagePublished` bucket opens `{licenseDownloaded|usagePublished: key === "true"}`, merged
with the widget's own window and source, which the bucket's count used.

**A `project` list that is filtered by published usage has a "Usage" column** (`ProjectWidgetList`): a bar-chart
button per row that opens that project's Usage Metrics page (`/usage-metrics?projectId=&projectName=`,
`buildUsageMetricsHref`). It shows only for a role that may open that page (`canViewUsageMetrics`) and only when the
widget's filters list projects *with* usage (`projectFiltersAskForUsage`: `usagePublished` true, or a usage window or
source on its own; `usagePublished: false` has no metrics to open). The renderer learns the filters from the optional
`filters` prop of `WidgetListRendererProps`, which the tile, the drill-down panel and the preview page pass; a caller
that omits it gets the default columns. `UsageMetricsPage` reads the link once and again when it changes
(`readUsageMetricsProject`; a non-UUID id is ignored, as it goes into a search request) and keeps a hidden menu item
for the selected project until the project list loads. That page loads a project's data through its deployments and
deployed products, so a project whose nodes match no deployment shows nothing there. It has a Back button
when it was opened from a list (`readBackTarget`: the list passes `{ from, parentState }` as router state, and Back
restores `parentState`; only an in-app path counts, so a crafted state cannot send the user elsewhere).

**A `project` list filtered by license download has a "License downloaded" column** (`projectFiltersAskForLicense`:
`licenseDownloaded` true, or a download window on its own; `false` has no date): `licenseDownloadedOn` from the search
row (an internal caller's only), date and time, a dash when absent.

**PLG widgets (`plg_organization`, `plg_registration`).** Count, list, pie and bar, and a registration
line. A list row shows the company id and a masked email (`CompanyName`, `MaskedEmail`), as the PLG
pages do; the organisation page reveals them. Both searches take the same `filters` (`OrganizationSearchFilters`), so `plgSearchFilters` cleans
them in one place: the single-valued keys (`playbookTask` among them), `unowned`, `countryUnknown` and `playbookUnanswered` are unwrapped after the preview
page's URL round trip (which decodes every value as an array), View more's `searchQuery` is sent as
`query`, and a plain `registeredFrom` / `registeredTo` date is sent as `T00:00:00Z` / `T23:59:59.999999Z` of that
day, so both bounds include all of it (the searches take timestamps, entity-service compares `registeredTo`
with `<=`, and Postgres keeps microseconds). Relative tokens in those two keys are
resolved first, like any flat date key (`FLAT_DATE_FILTER_KEYS` in `resolveRelativeDateFilters.ts`), but
against the UTC date (`UTC_DATE_FILTER_KEYS`), as the registration trend's window is (`windowDate`): the
bounds are UTC days, so a local "today" east of UTC would be a day ahead of the trend before UTC midnight. And
`ownerIds: ["__current_user__"]` ("my PLG organisations") is resolved to the viewer's user id like any
flat key, the hook waiting for the user first. `ownerEmails` (named owners) is a list key and needs no
cleaning: it stays a list through the round trip, and an owner bar's click adds `ownerIds` beside it. The organisation search sorts by `sortBy: "name"` or, by
default, the registration date, with `sortOrder` beside it. The registration search takes a widget's
`unacknowledgedOnly` **beside** `filters`, not in it, and refuses an unknown field, so
`plgRegistrationSearchBody` moves it out and sends no `sortBy`. A pie or bar uses `slices` (one search
each) or `groupBy` on the server through `useWidgetGroupByData`: `groupByEndpoint` is
`/plg/organizations/aggregate` (by `owner` or `country`) or `/plg/registrations/aggregate` (by
`country`, or `playbookAnswer`: the answers to the widget's `playbookTask`), and `buildGroupByBody` sends the search's own body apart from the page (registrations:
`unacknowledgedOnly` beside `filters`, as `plgRegistrationTrendFilters` builds it for the trend).
`bucketQuery` turns a bucket into its click's filter: an owner's id into `ownerIds: [id]` and "unowned"
into `unowned: true`; a country into `countryNames: [key]` and "unknown" into `countryUnknown: true`; an
answer into `playbookAnswers: [code]` and "unanswered" into `playbookUnanswered: true` (the widget's
`playbookTask` comes with the merge). A
country with a comma in its name ("Korea, Republic of") stays one country in the preview URL: a list
param is its values joined by ",", with a comma inside a value written `\,` and a backslash `\\`
(`joinParamValues` / `splitParamValues` in `widgetPreviewUrl.ts`, for every resource type and for a
single string value too), so a URL written before, with nothing escaped, reads as it did. A registration `line` is `usePlgRegistrationTrendData` (`POST /plg/registrations/volume-trend`, the
case line's `days` or fixed window and `chart`): one series drawn as "Registered", never `series`; with
`linePointClickThrough`, a point opens that period's registrations (`plgLinePointFilters` in
`utils/plgLinePointQuery.ts` sets `registeredFrom` / `registeredTo`, keeping a tighter plain-date bound
the widget already has). A tile's click: the PLG pages read no filters from their URL, so an unfiltered
organisation tile opens `/plg/organizations`, a registration tile counting exactly the unacknowledged ones
opens `/plg/new-registrations`, and any other opens the preview page (lossless-or-preview, above). A list
row opens the organisation's PLG page (a registration row, that product's tab) with the dashboard's
return state, so its Back goes back to the dashboard. **No access:** the PLG routes are CS engineers and
admins only; a PLG count, list, grouped chart or registration line whose fetch answers 403 says "You
don't have access to PLG data." (`noAccessMessage` in `DashboardWidgetTile.tsx`; for the line,
`usePlgRegistrationTrendData`'s `isForbidden`) instead of "Could not load this widget.", and its count
links nowhere.

### Current-user placeholder

The backend resolves a `"__current_user__"` filter placeholder into the caller's real platform user id **before** it reaches the frontend (see the backend's `ResolveFilters`/`ResolveSliceFilters`) — the frontend never sees or handles that placeholder for a widget's own data-fetching. Separately, the "View more" preview page's own **URL** masks the current user's id to a `@me` sentinel (`widgetPreviewUrl.ts`'s `buildWidgetPreviewHref`/`resolveCurrentUserSentinels`) purely so a bookmarked/shared link doesn't carry a bare internal user id — that's a frontend-only, URL-display concern, unrelated to the backend's own placeholder resolution.

### `groupBy`-based bar/pie widgets (`useWidgetGroupByData`) and `DashboardBarChart`'s axis labels

A `shape: "bar"`/`"pie"` widget configured with `groupBy.field` (e.g. "Top customers by open cases",
grouped on `account`) resolves its per-bucket totals via a single server-side `POST
{resourceType}/aggregate` call (`useWidgetGroupByData`), not the per-slice `useWidgetPieData` path —
see that hook's own doc comment for the full mechanism (one call, `maxGroups` caps the named buckets,
everything past the cap rolls into a response `othersCount`).

- **`groupBy.hideOthers`** (`BeDashboardGroupByConfig`, additive, defaults to `false`): drops the
  synthetic "Others" bucket entirely instead of rendering it as an extra, non-navigable bar/wedge —
  for a widget where the long tail beyond `maxGroups` isn't itself meaningful (an "Others" column
  mixing together every account past the top N adds noise, not information). `useWidgetGroupByData`'s
  own `total` is derived from the slices it actually returns, so hiding Others also drops it from the
  widget's displayed total, not just from the chart. A widget's own JSON config sets this directly —
  there's no frontend toggle for it. **`shape: "bar"` ignores this config and always hides Others
  anyway** — `DashboardWidgetTile` forces `hideOthers: true` onto the `groupBy` it passes to
  `useWidgetGroupByData` whenever `shape === "bar"`, regardless of what a widget's own JSON config
  says (reported live on "Top customers by open cases," which had `hideOthers` unset). A bar chart's
  whole point is comparing named, labeled categories side by side; an unlabeled "everything else"
  catch-all bar sitting among them reads as confusing rather than informative, unlike a pie chart,
  where an "Others" wedge is a legitimate completeness signal — so this is a deliberate, bar-specific
  override, not something a widget's config can opt back into. `shape: "pie"` is unaffected and still
  honors `groupBy.hideOthers` as configured.
- **Time card totals (`groupBy.measure`, `time_card` only).** A `time_card` widget groups through
  `POST /time-cards/aggregate` (its `groupByEndpoint`) by `state`, `user`, `project`, `day` or `team`. With
  `groupBy.measure: "hours"`, `useWidgetGroupByData` sends `measure: "minutes"` and each slice's
  `value` is the bucket's `totalMinutes / 60`, with Others from `othersMinutes`. With `"count"` it sends
  `measure: "count"`, and with no measure it sends none; both show card counts. Every other widget's
  request carries no `measure` key at all (the backend refuses one anywhere else), so their requests
  are unchanged. A `day` grouping comes back as one bucket per day in date order, empty days at 0,
  and the slices keep that order, labelled as short local dates ("Oct 30", `formatDayLabel` in
  `utils/timeCardTotals.ts`; never `new Date("YYYY-MM-DD")`, which is UTC midnight and shows the previous
  day west of UTC). With hours, `DashboardWidgetTile` passes `formatHours` ("12.5 h", one decimal) as
  `formatValue` to `DashboardBarChart` (bar labels and tooltip) and `DashboardPieChart` (outer labels,
  legend, centre total, and the legend's accessible name in place of "N cases"), and uses it for the
  title's total badge. Without a `formatValue` both charts render exactly as before. A bucket's
  click-through (`bucketQuery`) opens the time card preview list filtered the way the time card search
  takes it: `states`, `userIds`, `projectIds` or `teamIds` as one-item lists, and a day as `startDate` =
  `endDate` = that day (it wins over the widget's own window when merged). A user bar keeps the widget's
  own `teamIds`, so it opens that engineer's cards within the teams. **Teams:** a time card widget's flat
  `teamIds` (Team Schedule team ids: a CRE team's CRE group id, an SRE team's SRE group id) is sent as
  it is; its `__current_team__` is resolved by `resolveTeamPlaceholder`
  (`resolveTimeCardTeamIdsPlaceholder`) from `selectedTeamCreGroupId`, or `selectedTeamSreGroupId` when
  that is empty (an SRE dashboard). Unlike the other team filters, "All ABTs" expands it to every team of the
  family (a `team` grouping then shows one bar per ABT) instead of dropping it; with no team at all it becomes
  `NO_TEAM_ID` (a nil UUID no team has), so the tile is empty rather than showing every engineer's
  cards as the team's (and a `team` grouping gets no bars rather than a 400). The route is CS engineer and admin
  only (`PermViewTimeCardTotals`), so for any other role (time card approver and viewer included) the
  backend answers 403, `useWidgetGroupByData` reports it as `isForbidden`, and the tile says "You don't
  have access to time card totals." in place of the chart, not the error. Any other failure is still
  the normal error.
- **`DashboardBarChart`'s x-axis category labels (account/bucket names) always render horizontally,
  word-wrapped onto up to two lines — never rotated.** Found live: recharts' own default `<XAxis>`
  tick silently drops a label it decides doesn't fit at the tile's rendered width — with several real,
  reasonably long account names on one "Top customers" bar chart, this meant *no* label rendered under
  *any* bar, not even on hover (the chart's own `tooltip` still showed the name, but only on hover,
  which was the actual reported complaint). Fixed by suppressing the library wrapper's own `<XAxis>`
  (`xAxis={{ show: false }}` on `<BarChart>`) and rendering a custom one as a plain child instead,
  with `interval={0}` (forces every tick to render, instead of recharts deciding some don't fit) and a
  custom `tick` render function (`renderAxisTick`) that calls `wrapAxisLabel` to word-wrap the label
  onto at most `MAX_X_AXIS_LABEL_LINES` (2) lines of at most `MAX_X_AXIS_LABEL_LINE_CHARS` (11)
  characters each, rendered as stacked `<tspan>`s under a centered (`textAnchor="middle"`), unrotated
  `<text>`. A first version of this rotated the label -35° instead — reported live as hard to read at
  a glance, replaced with this horizontal two-line wrap. Whatever still doesn't fit after two lines is
  dropped with an ellipsis on the second line; the chart's own hover tooltip still shows the
  untruncated name either way, so nothing is actually lost, just not all shown under every bar at
  once. This is shared by every `shape: "bar"` widget (`DashboardBarChart` has no per-widget config),
  not just "Top customers" — there's no mechanism to special-case one widget's axis rendering today.
- **Test-mocking note**: `DashboardWidgetTile.test.tsx`'s `vi.mock("@wso2/oxygen-ui-charts-react", ...)`
  must export a (no-op) `XAxis` alongside its existing `Pie`/`Bar`/`PieChart`/`BarChart`/`Cell` stand-ins
  now that `DashboardBarChart` renders one — omitting it fails every test that renders a `shape: "bar"`
  widget with an uncaught "`XAxis` export is not defined on the mock" error, not a normal assertion
  failure, so it's easy to miss if a future edit to this component imports a new named export from that
  package without checking this mock first.
