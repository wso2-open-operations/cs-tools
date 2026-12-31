// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

import type { BeLineBucket, BeLineChart, BeLineSeries } from "./reports";

// ---------------------------------------------------------------------------
// Dashboards
// ---------------------------------------------------------------------------

/**
 * Which resource a widget's filters search against — the widget resolves its
 * own data by issuing a `POST /{resourceType}s/search`-shaped request (see
 * `widgetResourceConfig.ts` for the real endpoint per type) with `filters`
 * forwarded verbatim.
 *
 * `service_request`, `security_report_analysis`, `announcement`, and
 * `engagement` are additional values of the case-search `type` field (see
 * `BeCaseType`/`ALL_CASE_TYPES` in `caseType.ts`) exposed as their own widget
 * resourceType alongside `case` itself — all five route to the same `POST
 * /cases/search`, the backend auto-injecting the implied `type` filter for
 * each at dashboard-load time when a widget doesn't already carry one
 * explicitly.
 */
export type BeWidgetResourceType =
  | "case"
  | "incident"
  | "change_request"
  | "account"
  | "project"
  | "user"
  | "time_card"
  | "problem"
  | "product_vulnerability"
  | "task"
  | "call_request"
  | "service_request"
  | "security_report_analysis"
  | "announcement"
  | "engagement"
  | "incident_task"
  | "case_feedback"
  | "plg_organization"
  | "plg_registration"
  | "product_discussion"
  | "mttr";

/**
 * How a widget's resolved data should be rendered. `pie` and `bar` both
 * resolve the same way `count` does, just once per slice — see
 * {@link BeDashboardWidget.slices} — differing only in how the frontend
 * renders the resolved data (wedges vs. bars), not in how it's fetched.
 * `line` is its own fixed resolution path — see {@link BeDashboardWidget.days}
 * and `useCaseVolumeTrendData` — always two named series (Opened/Closed),
 * never slice/groupBy configured.
 */
export type BeWidgetShape = "count" | "list" | "pie" | "bar" | "line";

/** Palette key a dashboard config can use to color a pie slice — the same
 * vocabulary `WidgetResourceConfig.iconColor` already uses elsewhere in this
 * system, so one dashboard has one consistent color language. */
export type BeWidgetPaletteColor =
  | "primary"
  | "secondary"
  | "success"
  | "error"
  | "info"
  | "warning";

/** One wedge of a `shape: "pie"` widget. Resolved by issuing this
 * resourceType's own `POST /{resourceType}s/search` with this slice's
 * `query` merged under the widget's own base `query` (this slice's keys win
 * on conflict) and `pagination: { limit: 1 }`, reading `total` — the exact
 * same mechanism `shape: "count"` uses, just once per slice. */
export interface BeDashboardPieSlice {
  label: string;
  /** Falls back to a fixed rotation over the same palette if omitted. */
  color?: BeWidgetPaletteColor;
  /** `null` when a hand-authored dashboard config's slice omits its own
   * `query` entirely — the backend's `PieSlice.Query` (a bare
   * `map[string]any`) has no load-time requirement that a slice carry one,
   * so it marshals to JSON `null` rather than `{}` when absent. Treat the
   * same as an empty object: this slice contributes only the widget's own
   * base `query` (see {@link BeDashboardWidget.query}). */
  query: Record<string, unknown> | null;
}

/** Aggregation granularity for a `case_feedback` trend/distribution widget's
 * `groupBy.bucket` and the matching `POST /cases/feedback/aggregate`
 * `bucket` request field. `"day"`/`"week"`/`"month"` bucket by submission
 * date; `"rating"` groups by rating value instead of time (each bucket's
 * `bucketStart` then carries the rating's own label, e.g. "Very Satisfied",
 * rather than a date); each `"reasons_*"` value groups by which free-text
 * reason was selected for that specific rating level (each bucket's
 * `bucketStart` then carries the reason's own label, e.g. "Unhelpful
 * support"). */
export type BeCaseFeedbackBucket =
  | "day"
  | "week"
  | "month"
  | "rating"
  | "reasons_very_dissatisfied"
  | "reasons_dissatisfied"
  | "reasons_neutral"
  | "reasons_satisfied"
  | "reasons_very_satisfied";

/** Only for shape "count" on resourceType "case": show the number of distinct
 * values of `field` among the widget's matching records instead of the record
 * total. Resolved by `useWidgetData` via one `POST /cases/aggregate` call whose
 * returned group count is the displayed number. Mutually exclusive with
 * `groupBy`/`slices` (backend-enforced at config-load time). */
export interface BeDashboardDistinctByConfig {
  /** What to count distinct values of (`account`, `state`, `severity` or
   * `type`) — forwarded as the aggregate request's `groupBy`. */
  field: string;
  /** Forwarded as the aggregate request's `maxGroups`. Always present on a
   * dashboard response (the backend fills in its default at load time). */
  maxGroups: number;
}

/** Alternative to {@link BeDashboardPieSlice}[] for shapes "pie"/"bar":
 * one server-side `POST /{resourceType}/aggregate` call instead of one
 * `search` per hand-authored slice. Mutually exclusive with `slices` —
 * the backend enforces exactly one of the two at config-load time. */
export interface BeDashboardGroupByConfig {
  /** The field to aggregate on — forwarded verbatim as that request's
   * `groupBy` key. Mutually exclusive with `bucket` (backend-enforced at
   * config-load time): a widget sets exactly one. Optional (rather than
   * required) only because of that mutual exclusivity — a `bucket`-configured
   * widget carries no `field` at all. */
  field?: string;
  /** Date-bucketed grouping instead of field-value grouping — the shape a
   * `case_feedback` trend/distribution widget uses (`shape: "bar"` or
   * `"pie"`). Mutually exclusive with `field`. Resolved by
   * `useCaseFeedbackTrendData`, a dedicated hook (not `useWidgetGroupByData`,
   * whose `POST {resourceType}/aggregate` request/response shape this
   * doesn't match) that calls `POST /cases/feedback/aggregate` with this
   * value and maps its bucketed response into the same per-slice
   * `PieSliceResult[]` shape every other pie/bar widget already renders. See
   * {@link BeCaseFeedbackBucket} for what each value means.
   *
   * `"severity"` is the parallel case for `resourceType: "mttr"` — its one
   * fixed bucket, resolved by `useMttrReportData` (`GET /reports/mttr`), not
   * `useCaseFeedbackTrendData`. */
  bucket?: BeCaseFeedbackBucket | "severity";
  /** Caps the number of returned buckets; anything beyond that rolls up
   * into the response's `othersCount`. Meaningless when `bucket` is set — a
   * date-bucketed aggregation has no "Others" folding. */
  maxGroups?: number;
  /** Label for the synthetic "everything else" bucket built from
   * `othersCount`. Defaults to `"Others"` when omitted. Meaningless when
   * `bucket` is set, same as `maxGroups`. */
  othersLabel?: string;
  /** Opts this widget into sending each bucket's click-through to THIS
   * other resourceType's own detail page (by the bucket's own `key` — e.g.
   * an account UUID for `field: "account"`) instead of the widget's own
   * `resourceType`'s list page filtered to that bucket. The one case this
   * exists for today: "cases grouped by account" linking each bar to that
   * account's own page rather than a cases list filtered by it. Backend-
   * enforced at config-load time to only ever accompany `field`, never
   * `bucket` (a case-feedback date/rating bucket has no detail page to link
   * to). Omitted is a no-op — every existing groupBy widget keeps its
   * original list-page click-through unchanged. */
  linkResourceType?: BeWidgetResourceType;
  /** Drops the synthetic "everything else" bucket entirely instead of
   * rendering it as an extra, non-navigable bar/wedge — for a widget where
   * the long tail beyond `maxGroups` isn't meaningful on its own (e.g. "Top
   * customers by open cases", where an "Others" column mixing together every
   * account past the top N adds noise rather than information). Defaults to
   * `false` (the pre-existing behavior: show it) when omitted, so every
   * existing widget config is unaffected. Meaningless when `bucket` is set,
   * same as `maxGroups`/`othersLabel`. */
  hideOthers?: boolean;
  /** What a `time_card` widget's slices show: `"count"` (the default, the
   * number of cards) or `"hours"` (the time logged on them). Sent to
   * `POST /time-cards/aggregate` as `"count"` / `"minutes"`, which also
   * decides which buckets survive `maxGroups`. Backend-enforced to appear
   * only on a field-grouped `time_card` widget; absent everywhere else. */
  measure?: BeTimeCardMeasure;
}

/** `BeDashboardGroupByConfig.measure`'s values. */
export type BeTimeCardMeasure = "count" | "hours";

/** One bucket of a `POST /{resourceType}/aggregate` response. */
export interface BeGroupByBucket {
  key: string;
  label: string;
  count: number;
  /** Time logged on this bucket's cards, in minutes. Only
   * `POST /time-cards/aggregate` sets it. */
  totalMinutes?: number;
}

/** Response shape of `POST /{resourceType}/aggregate`. `othersCount` covers
 * every record outside the returned `groups` (capped by `maxGroups`);
 * `totalRecords` is the grand total across `groups` plus `othersCount`. */
export interface BeGroupByResponse {
  groups: BeGroupByBucket[];
  othersCount: number;
  totalRecords: number;
  /** The minutes counterparts of `othersCount` / `totalRecords`. Only
   * `POST /time-cards/aggregate` sets them. */
  othersMinutes?: number;
  totalMinutes?: number;
}

/** Rendering hint for a {@link BeDashboardWidgetColumn}'s resolved value.
 * Omitted (or `"text"`) renders plain text; `"date"` formats a date/
 * date-time string the same way the app's existing hardcoded list renderers
 * already format one (see `formatDate` in `widgetListConfig.tsx`). */
export type BeDashboardWidgetColumnFormat = "text" | "date";

/** One column of a `shape: "list"` widget's generic column renderer (see
 * {@link BeDashboardWidget.columns}). Opaque config: the BE never resolves
 * `path` or interprets `format`, it only forwards this object. */
export interface BeDashboardWidgetColumn {
  /**
   * Dot-separated path into one item of that widget's own resourceType
   * search response, reaching into nested objects to arbitrary depth (e.g.
   * `"project.key"`, `"project.account.tier"`) — every resource's search
   * response embeds related entities as nested JSON objects, not flat
   * records. A path that resolves to nothing on a given row renders that
   * cell empty rather than erroring the whole widget.
   */
  path: string;
  /** Column header text. */
  label: string;
  format?: BeDashboardWidgetColumnFormat;
}

/**
 * A single widget template, embedded in {@link BeDashboard}: display metadata
 * plus its already-resolved search criteria. The caller resolves the
 * widget's own data by issuing its own `POST /{resourceType}s/search`,
 * posting `query` as that request's `filters` and reading `total` (or the
 * item list) off the response.
 */
export interface BeDashboardWidget {
  widgetId: string;
  displayName: string;
  /** Explanatory subtitle shown under `displayName` — config-owned text,
   * not hardcoded per resourceType/shape on the frontend. */
  description?: string;
  resourceType: BeWidgetResourceType;
  shape: BeWidgetShape;
  /** CSS grid columns out of 12 this widget should occupy. */
  gridWidth: number;
  /**
   * Opaque search criteria, with any current-user placeholder already
   * substituted. Pass this directly as the `filters` of that
   * `resourceType`'s own `POST /{resourceType}s/search` request — the
   * request-body key stays `filters`; only this widget-config key is
   * `query`. For shapes "pie"/"bar" this is a shared base merged under
   * every slice's own `query` (see {@link BeDashboardPieSlice}), rather
   * than queried on its own.
   *
   * `null` for a shape "pie"/"bar" widget that carries no top-level
   * criteria of its own — a legitimate, backend-accepted config where every
   * slice supplies its own complete `query` (the backend's own
   * `WidgetTemplate.Query` requirement is only "slices OR groupBy OR
   * query", never "query" unconditionally — see
   * `apps/csm-portal/backend/internal/dashboard/registry.go`). Treat the
   * same as an empty object.
   */
  query: Record<string, unknown> | null;
  /** Only meaningful for shapes "pie"/"bar": one server-side
   * `POST /{resourceType}/aggregate` call instead of one `search` per
   * slice. Mutually exclusive with `slices` — the backend enforces
   * exactly one of the two for those shapes (never both, never neither). */
  groupBy?: BeDashboardGroupByConfig;
  /** Only meaningful for shape "count" (resourceType "case"): the widget
   * shows the number of distinct values of `distinctBy.field` instead of the
   * record total. Absent when unset — see {@link BeDashboardDistinctByConfig}. */
  distinctBy?: BeDashboardDistinctByConfig;
  /** Only meaningful for shapes "pie"/"bar": one search per slice, each
   * read via its own `total`. Mutually exclusive with `groupBy`. */
  slices?: BeDashboardPieSlice[];
  /** Only meaningful for shape list; how many records to show. */
  listLimit?: number;
  /** Groups widgets sharing the same (non-empty) value under a titled
   * sub-section within the dashboard, in the order that value first
   * appears among the dashboard's widgets. Widgets with no `section` (the
   * common case) render in one untitled group, same as before this field
   * existed. */
  section?: string;
  /** Only meaningful for shape "list": an ordered set of columns to render
   * instead of that resourceType's own hardcoded list renderer (see
   * `WIDGET_LIST_RENDERERS` in `widgetListConfig.tsx`). Absent/empty is a
   * no-op — the existing hardcoded per-resourceType renderer applies
   * exactly as before this field existed. */
  columns?: BeDashboardWidgetColumn[];
  /** Only meaningful for shape "list": opaque sort criteria, forwarded
   * verbatim as the `sortBy` of that resourceType's own
   * `POST /{resourceType}s/search` request — same passthrough philosophy
   * as `query`/`filters`. The caller is responsible for using a field name
   * valid for that resourceType's own search contract; an invalid one is
   * rejected by that search endpoint, not caught here. */
  sortBy?: Record<string, unknown>;
  /** Only meaningful for shapes "pie"/"bar": opts this widget into rendering
   * a clicked slice's filtered list inline, below the chart, on the same
   * tile — instead of navigating away to that resourceType's own list page
   * (the existing, still-default behavior for every widget that omits
   * this). See `DashboardWidgetTile`'s own `inlineDrilldown` prop. Absent/
   * `false` is a no-op — every existing pie/bar widget's navigate-away
   * click-through is unchanged. */
  inlineDrilldown?: boolean;
  /** Only meaningful for shape "pie": opts this widget into rendering each
   * slice's own "{label} {value}" outside the ring, connected to its wedge
   * by a leader line, instead of the default donut + separate legend list
   * below it (no percentage shown in these outer labels). Absent/`false` is
   * a no-op — every existing pie widget's donut+legend rendering is
   * unchanged. See `DashboardPieChart`'s own `inlineLabels` prop. */
  inlineLabels?: boolean;
  /** Only meaningful for shape "line": how many trailing days (ending
   * today, UTC) the two-series Opened/Closed trend covers. Defaults to 30
   * on the backend when omitted; the backend's own `/cases/volume-trend`
   * endpoint caps this at 90 — a widget configured above that cap fails
   * dashboard-config validation at load time, not at render time. */
  days?: number;
  /** Only meaningful for shape "line": which of the two lines to draw.
   * Absent draws both, as every line widget did before this field. The
   * backend refuses an empty list and an unknown or repeated value. */
  series?: BeLineSeries[];
  /** Only meaningful for shape "line": the first and last day (inclusive)
   * of a fixed window instead of `days`'s trailing one, e.g. "2025-12-01"
   * to "2025-12-31" for December 2025. Two plain `YYYY-MM-DD` dates or two
   * relative date placeholders; the backend refuses one without the other,
   * and either with `days`. */
  startDate?: string;
  endDate?: string;
  /** Only meaningful for shape "line" with `startDate`/`endDate`: one point
   * per day (the default), per week (Monday to Sunday) or per month. */
  bucket?: BeLineBucket;
  /** Only meaningful for shape "line": "bar" draws its points as bars (two
   * side by side when both series are shown); "line" or absent draws lines,
   * as every line widget did before this field. Same data and window either
   * way. */
  chart?: BeLineChart;
}

/**
 * One entry from `GET /dashboards`: every dashboard registered in the
 * config-driven pilot, without its widgets. A small static registry, not
 * user-configurable — drives the dashboard switcher and the initial
 * dashboard selection (the `isDefault` entry).
 */
export interface BeDashboardListItem {
  id: string;
  displayName: string;
  /** Who the dashboard is built for. Drives which team `family` the team
   * picker requests (see `abtFamilyForDashboardType` in `useTeams.ts`) —
   * `cre` teams see only `cre-abt` teams, `sre` only `sre-abt`. Omitted only
   * for a definition that predates the field (the deprecated single-variable
   * configuration path). */
  type?: "cre" | "sre" | "cs";
  isDefault: boolean;
  /** Whether this dashboard should show a team selector (from
   * `POST /teams/search`) alongside the dashboard switcher when selected —
   * and default that selector to the signed-in user's own team, once
   * resolved. The selected team scopes widget data client-side via the
   * `__current_team__` filter placeholder (see `teamFilterPlaceholder.ts`
   * in the webapp). */
  isTeamBased: boolean;
  /** Team keys (the signed-in user's own `team.teamKey`) that should land
   * on this dashboard outright as their default, regardless of this
   * dashboard's own `isDefault`/`isTeamBased`/`type` — for specialist,
   * non-team-based dashboards the `isDefault`+`isTeamBased`+`type` default
   * mechanism can't reach (e.g. `onboarding-engineer` for
   * `customer_onboarding`). Omitted where unused; see `CsmDashboardPage`'s
   * module doc comment for how this tier fits into default selection. */
  defaultForTeamKeys?: string[];
}

/**
 * Response of `GET /dashboards/{dashboardId}`: a dashboard's display
 * metadata plus every widget template registered for it. `widgets` is
 * always an array; every dashboard in the registry has at least one.
 */
/**
 * One entry of the deployment's shared filter-preset catalogue
 * (`GET /dashboards/filter-presets`).
 *
 * A dashboard definition may reference a preset by name in place of a filter
 * predicate, and the backend expands every reference when it loads the
 * definition. A dashboard returned by `GET /dashboards/{id}` therefore never
 * contains a preset reference — which is exactly why this endpoint exists:
 * the dashboard builder cannot otherwise know a preset exists, or what it
 * means.
 */
export interface BeDashboardFilterPreset {
  /** The name a definition references this preset by; unique in the catalogue. */
  name: string;
  /** The single filter predicate this preset stands for, verbatim as
   * authored — the same field/op/values shape a widget's own `query.filters`
   * entries use (see {@link BeCaseFieldFilter}). Typed loosely because the
   * backend forwards it without interpreting it. */
  filter: Record<string, unknown>;
}

/**
 * One entry of the deployment's shared reusable-section catalogue
 * (`GET /dashboards/sections`).
 *
 * ⚠️ `widgets` here is the AUTHORED form, not the resolved form every other
 * widget in this app carries: filter-preset references are NOT expanded and
 * no implied `type` filter has been injected, because a section is never put
 * through a dashboard's own load pipeline on its own. That is what the
 * builder wants — it edits the authored form — but it means these `query`
 * objects must never be handed to a `/search` endpoint as criteria.
 */
export interface BeDashboardSharedSection {
  /** The name a definition includes this section by; unique in the catalogue. */
  name: string;
  /** The heading the section's widgets are grouped under, unless the
   * including definition overrides it. */
  displayName: string;
  /** The section's widget run, as authored — see this type's own warning. */
  widgets: BeDashboardWidget[];
}

export interface BeDashboard {
  id: string;
  displayName: string;
  isDefault: boolean;
  /** Descriptive metadata for which team this dashboard targets; not
   * enforced — every dashboard is returned to every caller. */
  targetTeam?: string;
  /** See {@link BeDashboardListItem.isTeamBased}. */
  isTeamBased: boolean;
  widgets: BeDashboardWidget[];
}
