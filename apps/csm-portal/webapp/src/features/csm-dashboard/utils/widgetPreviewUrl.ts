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

import type { BeWidgetResourceType } from "@api/backend/types";
import { usesCaseFieldFilterDsl } from "@features/csm-admin/dashboards/utils/widgetQueryConditions";
import { describeRelativeDatePlaceholder } from "@utils/resolveRelativeDatePlaceholder";
import { relabelWaitingState } from "@features/csm-dashboard/utils/abtDashboard";

/** Marker param set only when the filters object being encoded/decoded uses
 * the case-search generic field/op/values DSL (see
 * `isCaseFieldFilterArray`) — so `parseWidgetPreviewFilters` knows to
 * reconstruct `{ filters: [...] }` rather than a flat key→values record. */
const CASE_FILTER_MARKER = "_cf";

/** Carries a case widget's `anyOf` cross-field-OR branches (see
 * `isAnyOfBranchArray`) as one JSON blob, round-tripped by
 * `buildWidgetPreviewHref`/`parseWidgetPreviewFilters` below. Unlike every
 * other filter field here, an `anyOf` branch can filter on any field and
 * there can be several branches, so there's no natural one-field-one-param
 * encoding the way `severities=critical` works for a flat AND'd field —
 * this is the one deliberate exception to this file's "no opaque JSON blob"
 * approach, scoped to just this one nested construct. */
const ANY_OF_PARAM = "_anyOf";

/**
 * Param-name prefix for an entry of a NON-case resourceType's own bespoke
 * `filters` array (e.g. `change_request`'s `assignmentGroupId`/`approval`,
 * `incident`/`problem`'s own generic field filters — see
 * `GROUP_BY_FILTER_ARRAY_RESOURCE_TYPES` in `useWidgetGroupByData.ts`).
 * `isCaseFieldFilterArray` only checks the array's *shape*
 * (`{field, op, values}[]`), which these bespoke arrays share structurally
 * with the real case-search DSL despite being a completely different,
 * resourceType-specific contract — one that critically can have SIBLING
 * named fields alongside it on the same filters object (e.g.
 * `change_request`'s own top-level `states`, a plural array field that is
 * NOT part of its `filters` array at all — `ChangeRequestFieldFilter`'s own
 * allowed field set excludes `state`/`states` entirely).
 *
 * `CASE_FILTER_MARKER` is a single, whole-URL flag: once set,
 * `parseWidgetPreviewFilters` folds EVERY non-reserved param into the
 * reconstructed `filters` array, which is only correct when every one of
 * those params really did come from that array — true for an actual
 * case-family resourceType (`usesCaseFieldFilterDsl`), but not for
 * `change_request`/`incident`/`problem`, whose sibling named fields would
 * otherwise get silently swept into the array too (reported live: a
 * `change_request` groupBy-by-state pie slice's "View more" link carried
 * `assignmentGroupId=...&states=scheduled&_cf=1`, and decoding folded
 * `states` into the array as `{field: "states", op: "in", values:
 * ["scheduled"]}` — a shape the entity-service's `SearchChangeRequestsFilters`
 * rejects with a 400, since `states` is a sibling of `filters`, never a
 * member of it).
 *
 * Each entry of a non-case resourceType's own `filters` array is instead
 * tagged with this prefix (`_f.<field>` or `_f.<field>~<op>`) so it can be
 * told apart from a sibling flat field on decode without a whole-URL flag —
 * `CASE_FILTER_MARKER` is reserved for the real case-DSL resourceTypes only.
 */
const NESTED_FILTER_PARAM_PREFIX = "_f.";

/** Optional param asking the preview page to group the widget's cases by a
 * field (today only `account`) instead of listing them flat. Set only for a
 * count widget configured with `distinctBy`, so the click-through shows what
 * the tile counted: one row per distinct value. Never a filter. */
export const GROUP_BY_PARAM = "gb";

/** The only `distinctBy` field the preview page can group by. */
export const GROUPABLE_FIELD_ACCOUNT = "account";

const RESERVED_PARAMS = new Set(["w", "n", CASE_FILTER_MARKER, ANY_OF_PARAM, GROUP_BY_PARAM]);

/**
 * Query param carrying a dashboard widget's own `displayName`, appended to a
 * click-through href for the two resourceTypes (`case`, `engagement`) whose
 * `buildHref` lands on a real, permanent nav page (`/cases`, `/engagements`
 * — see `caseFamilyBuildHref`'s fallback in `widgetResourceConfig.ts`)
 * rather than the generic dashboard-widget preview page above. Those nav
 * pages otherwise render a hardcoded heading ("Cases"/"Engagements"); this
 * param lets them show the originating widget's own name instead, without
 * affecting a plain nav visit (which never sets it).
 *
 * Deliberately a *different* param than `n` above: `n` belongs to the
 * dashboard-widget preview page's own URL scheme (paired with `w`, and read
 * by `parseWidgetPreviewFilters`'s caller, not this file). `wt` ("widget
 * title") is scoped to this narrower, single-purpose use — a heading
 * override, not a full preview-page identity — and deliberately excluded
 * from `RESERVED_PARAMS`/`parseWidgetPreviewFilters`'s filter parsing since
 * it never reaches that code path (`/cases`/`/engagements` have their own
 * filter parsing in `casesFiltersUrl.ts`, which never reads this key either
 * — purely cosmetic, heading-only).
 */
export const WIDGET_TITLE_PARAM = "wt";

/** Appends `WIDGET_TITLE_PARAM` (the click-through widget's own
 * `displayName`) to an already-built `/cases`/`/engagements` href, so that
 * page's heading can show it instead of falling back to its hardcoded
 * default. A no-op (returns `href` unchanged) when `displayName` is absent
 * or empty — never emits `wt=` with nothing meaningful in it. */
export function appendWidgetTitleParam(href: string, displayName: string | undefined): string {
  if (!displayName) return href;
  const [path, query = ""] = href.split("?");
  const params = new URLSearchParams(query);
  params.set(WIDGET_TITLE_PARAM, displayName);
  return `${path}?${params.toString()}`;
}

/** Reads `WIDGET_TITLE_PARAM` back off a `/cases`/`/engagements` URL's own
 * search params — the inverse of `appendWidgetTitleParam`. `undefined` when
 * absent or empty, so a caller can cleanly fall back to that page's own
 * default heading. */
export function readWidgetTitleParam(searchParams: URLSearchParams): string | undefined {
  const v = searchParams.get(WIDGET_TITLE_PARAM);
  // Relabelled here too: an older link can carry the stored widget title.
  return v && v.length > 0 ? relabelWaitingState(v) : undefined;
}

/** Placeholder swapped in for the signed-in user's own id wherever a
 * widget's (opaque, backend-resolved) filters carry it — e.g. "My Cases"
 * resolves to `assignedUserIds: ["<real uuid>"]` — so a bookmarked/shared
 * preview URL never carries a bare internal user id. */
const CURRENT_USER_SENTINEL = "@me";

/** Separates a field from a non-default op in a preview query param, e.g.
 * `tag~notIn=s_dip`. `~` is safe: every filter field name is camelCase
 * alphanumeric, so it can never appear in one. */
const OP_SEPARATOR = "~";

/** Ops that carry no `values` — they must still survive the round trip, so
 * they are encoded with an empty value (`escalation~isNotEmpty=`) rather than
 * skipped for being value-less. */
const VALUELESS_OPS = new Set(["isEmpty", "isNotEmpty"]);

/**
 * A preview param holds a list as its values joined by ",". A value may hold
 * a comma itself (a country such as "Korea, Republic of", an organisation
 * name), so a comma inside a value is written as `\,` and a backslash as
 * `\\`, and the list is split only on a comma no backslash escapes. Any other
 * backslash is read as it is, so a URL written before this (no value escaped)
 * reads as it did, unless one of its values held a backslash right before a
 * comma or another backslash.
 */
function joinParamValues(values: readonly string[]): string {
  return values.map((v) => v.replace(/\\/g, "\\\\").replace(/,/g, "\\,")).join(",");
}

/** The inverse of {@link joinParamValues}. */
function splitParamValues(raw: string): string[] {
  const values: string[] = [];
  let current = "";
  for (let i = 0; i < raw.length; i++) {
    const c = raw[i];
    const next = raw[i + 1];
    if (c === "\\" && (next === "," || next === "\\")) {
      current += next;
      i++;
    } else if (c === ",") {
      values.push(current);
      current = "";
    } else {
      current += c;
    }
  }
  values.push(current);
  return values;
}

/** Writes one filter entry's values under `key`. Two entries with the same
 * field and op would land on the same key; for `notIn` they simply add up
 * ("none of A" and "none of B" is "none of A or B"), so the second must extend
 * the first rather than replace it. Any other repeated op (a second `in` is an
 * intersection, a second bound is a second bound) has no one-param encoding
 * and the later entry wins. */
function setFilterParam(q: URLSearchParams, key: string, op: string, values: string[]): void {
  const existing = q.get(key);
  if (op === "notIn" && existing) {
    q.set(key, joinParamValues([...new Set([...splitParamValues(existing), ...values])]));
    return;
  }
  q.set(key, joinParamValues(values));
}

function isStringArray(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((v) => typeof v === "string");
}

/**
 * One entry of the case-search generic filter DSL (`BeCaseFieldFilter`),
 * structurally typed here (not imported from `types.ts`) since this file
 * works with every resourceType's opaque `Record<string, unknown>` filters,
 * not just case's.
 */
export interface WidgetCaseFieldFilterLike {
  field: string;
  op: string;
  values?: string[];
}

/**
 * True when `value` is the `filters` array of a case widget's filters object
 * (`{ filters: BeCaseFieldFilter[] }` — see `BeCaseSearchFilters`), detected
 * structurally so this file never needs to know the resourceType. Ops other
 * than `in` are common now (`notIn` tag exclusions, `isEmpty` for unassigned,
 * `isNotEmpty` for escalated), so the op is encoded in the query param
 * (`field~op`) and round-trips faithfully. It previously did NOT: every entry
 * decoded back as `op: "in"`, which inverted `notIn` — a tag EXCLUSION became
 * a tag filter — and value-less ops were dropped entirely.
 */
export function isCaseFieldFilterArray(value: unknown): value is WidgetCaseFieldFilterLike[] {
  return (
    Array.isArray(value) &&
    value.length > 0 &&
    value.every(
      (e) =>
        e !== null &&
        typeof e === "object" &&
        typeof (e as Record<string, unknown>).field === "string" &&
        typeof (e as Record<string, unknown>).op === "string",
    )
  );
}

/** True when `entry` alone is a field/op predicate (the per-entry form of
 * {@link isCaseFieldFilterArray}). */
export function isFieldFilterEntry(entry: unknown): entry is WidgetCaseFieldFilterLike {
  return isCaseFieldFilterArray([entry]);
}

/**
 * Looser than {@link isCaseFieldFilterArray}, which needs EVERY entry to be a
 * field/op predicate: true when at least one is. A case query can hold an
 * entry of another shape alongside real predicates (e.g. an unexpanded
 * `{ preset }` reference), and the strict guard would then send the whole
 * array down the flat-record path, skipping placeholder substitution and
 * making the matching `has*Placeholder` check report false. Placeholder
 * helpers use this and pass entries that are not predicates through untouched.
 */
export function hasFieldFilterEntries(value: unknown): value is unknown[] {
  return Array.isArray(value) && value.some(isFieldFilterEntry);
}

/** One `anyOf` branch: its own predicate array, ANDed within the branch, OR'd
 * against every other branch — matches the backend's `CaseFilterBranch` and
 * `widgetFilterMerge.ts`'s own (independently duplicated, not imported here
 * to avoid a circular import — `widgetFilterMerge.ts` already imports from
 * this file) structural check of the identical shape. */
export interface WidgetAnyOfBranch {
  filters: WidgetCaseFieldFilterLike[];
}

function isAnyOfBranch(value: unknown): value is WidgetAnyOfBranch {
  return (
    typeof value === "object" &&
    value !== null &&
    Array.isArray((value as { filters?: unknown }).filters)
  );
}

/** True when `value` is a case widget's `anyOf` cross-field-OR branch array
 * (`{filters: BeCaseFieldFilter[]}[]`, at least one branch). */
export function isAnyOfBranchArray(value: unknown): value is WidgetAnyOfBranch[] {
  return Array.isArray(value) && value.length > 0 && value.every(isAnyOfBranch);
}

/**
 * Builds the URL a dashboard widget tile's "View more" link points at — a
 * real, bookmarkable/shareable/refresh-safe URL (no router state): the
 * resource type is the path segment (`previewSlug`, from
 * `WIDGET_RESOURCE_CONFIG`), the widget's own id/display name are `w`/`n`
 * query params, and each filter field is its own readable query param
 * (e.g. `severities=critical`) rather than one opaque JSON blob — and the
 * signed-in user's own id, wherever it appears, is masked to `@me` (see
 * `CURRENT_USER_SENTINEL`). Read back by `parseWidgetPreviewFilters` /
 * `resolveCurrentUserSentinels` in `DashboardWidgetPreviewPage`.
 */
export function buildWidgetPreviewHref(params: {
  previewSlug: string;
  widgetId: string;
  displayName: string;
  filters: Record<string, unknown>;
  /** Which resourceType `filters` belongs to — decides whether a nested
   * `filters` array is the real case-search DSL (`CASE_FILTER_MARKER`,
   * one flag for the whole URL) or a non-case resourceType's own bespoke
   * array that can have sibling named fields alongside it
   * (`NESTED_FILTER_PARAM_PREFIX`, tagged per entry). See
   * `NESTED_FILTER_PARAM_PREFIX`'s own doc comment for why this can't be
   * inferred from the array's shape alone. */
  resourceType: BeWidgetResourceType;
  /** The signed-in user's own id, so it can be masked rather than embedded
   * verbatim in the URL. Omit if not yet known — the filter value(s) are
   * then left as-is rather than masked. */
  currentUserId?: string;
  /** Adds `GROUP_BY_PARAM`, so the preview page groups cases by this field. */
  groupBy?: string;
}): string {
  const q = new URLSearchParams();
  q.set("w", params.widgetId);
  q.set("n", params.displayName);
  if (params.groupBy) q.set(GROUP_BY_PARAM, params.groupBy);
  const isCaseDslResourceType = usesCaseFieldFilterDsl(params.resourceType);
  let usesCaseFieldFilterShape = false;
  for (const [key, value] of Object.entries(params.filters)) {
    if (RESERVED_PARAMS.has(key)) continue;
    if (key === "filters" && isCaseFieldFilterArray(value)) {
      // Case widgets carry the generic field/op/values DSL nested under
      // `filters.filters` (see `BeCaseSearchFilters`/`isCaseFieldFilterArray`)
      // — flatten each entry to its own readable `field=values` query param
      // (e.g. `severity=critical,high`), matching the flat encoding below,
      // instead of surfacing one opaque JSON blob.
      //
      // A non-case resourceType's own bespoke `filters` array (e.g.
      // `change_request`'s `assignmentGroupId`) happens to share this exact
      // `{field, op, values}[]` shape, but is a different contract that can
      // carry sibling named fields alongside it (e.g. `change_request`'s
      // own top-level `states`) — see `NESTED_FILTER_PARAM_PREFIX`'s doc
      // comment. Only the real case-DSL resourceTypes use the bare
      // `field=values` encoding + the whole-URL `CASE_FILTER_MARKER`;
      // everything else tags each entry with that prefix instead, so decode
      // can tell an array entry apart from a sibling flat field without a
      // single all-or-nothing flag.
      for (const entry of value) {
        const values = entry.values ?? [];
        const op = entry.op || "in";
        // A value-less op (isEmpty/isNotEmpty) is the whole predicate, so it
        // must be emitted even with no values -- skipping it silently widened
        // e.g. "Unassigned Cases" into "all cases".
        if (values.length === 0 && !VALUELESS_OPS.has(op)) continue;
        const masked = values.map((v) =>
          v === params.currentUserId ? CURRENT_USER_SENTINEL : v,
        );
        if (isCaseDslResourceType) {
          usesCaseFieldFilterShape = true;
          // `in` keeps the bare `field=values` form so previously-shared
          // links still resolve; any other op is encoded as `field~op` so
          // it survives the round trip instead of silently decoding back as
          // `in` (which inverted `notIn` -- a tag EXCLUSION became a tag
          // filter).
          setFilterParam(
            q,
            op === "in" ? entry.field : `${entry.field}${OP_SEPARATOR}${op}`,
            op,
            masked,
          );
        } else {
          const taggedKey =
            op === "in"
              ? `${NESTED_FILTER_PARAM_PREFIX}${entry.field}`
              : `${NESTED_FILTER_PARAM_PREFIX}${entry.field}${OP_SEPARATOR}${op}`;
          setFilterParam(q, taggedKey, op, masked);
        }
      }
      continue;
    }
    if (key === "anyOf" && isAnyOfBranchArray(value)) {
      // No natural per-field flat encoding exists for a cross-field OR (a
      // branch can filter on any field, and there can be several branches),
      // so this round-trips as one JSON blob (see `ANY_OF_PARAM`'s doc
      // comment) rather than being silently skipped the way it was before —
      // that silent drop is exactly what let a "View more" click-through
      // land on a broader, unfiltered-by-`anyOf` result set than the tile
      // it was clicked from had counted.
      const masked = value.map((branch) => ({
        ...branch,
        filters: branch.filters.map((f) => ({
          ...f,
          values: f.values?.map((v) => (v === params.currentUserId ? CURRENT_USER_SENTINEL : v)),
        })),
      }));
      q.set(ANY_OF_PARAM, JSON.stringify(masked));
      continue;
    }
    if (isStringArray(value)) {
      if (value.length === 0) continue;
      const masked = value.map((v) =>
        v === params.currentUserId ? CURRENT_USER_SENTINEL : v,
      );
      q.set(key, joinParamValues(masked));
    } else if (typeof value === "string") {
      // Read back as a list like any flat param, so escaped the same way.
      q.set(key, value === params.currentUserId ? CURRENT_USER_SENTINEL : joinParamValues([value]));
    } else if (typeof value === "number" && Number.isFinite(value)) {
      // A slice's own `query` can carry a plain number (e.g. the rating pie's
      // `{ rating: 5 }`, from `Math.round(avgRating)` — see
      // `useCaseFeedbackTrendData`), not just the string/string[] shape every
      // other widget's filters use. Dropped silently before this branch
      // existed: a rating-pie click-through landed on the unfiltered list
      // with no `rating` param in the URL at all.
      q.set(key, String(value));
    } else if (typeof value === "boolean") {
      // A flat boolean filter (an account search's `hasProject` / `active`,
      // a user search's `active`) was dropped silently too, widening the
      // preview list past what the tile counted. It round-trips as "true" /
      // "false"; the resourceType's own `buildSearchRequestBody` turns it
      // back into a boolean (`account`, `user`).
      q.set(key, String(value));
    }
  }
  if (usesCaseFieldFilterShape) q.set(CASE_FILTER_MARKER, "1");
  // Under "/dashboard/preview/", not directly under "/dashboard/" — that
  // shape collides with the dashboard-selection route
  // (`/dashboard/:dashboardId`, see App.tsx), so this needs its own static
  // prefix rather than sharing the single-dynamic-segment shape.
  return `/dashboard/preview/${params.previewSlug}?${q.toString()}`;
}

/** One human-readable "what's actually being queried" entry — a single
 * filter field and the value(s) it's currently set to, `op` set only for a
 * non-default (non-`in`) operator so a plain `field: value` reads cleanly
 * for the common case. Field names are the raw camelCase filter key (e.g.
 * `creTeam`); no friendly-label lookup exists for every filter
 * field across every resourceType, so this deliberately stays literal
 * rather than inventing a large label-mapping table for partial coverage. */
export interface WidgetFilterSummaryEntry {
  field: string;
  op?: string;
  value: string;
}

/** More values than this are summarised by their count. A widget scoped to a
 * long list of ids (every business service of a team, say) would otherwise
 * print a chip several screens wide. */
const MAX_LISTED_FILTER_VALUES = 6;

function summariseFilterValues(values: string[]): string {
  return values.length > MAX_LISTED_FILTER_VALUES
    ? `${values.length} values`
    : values.join(", ");
}

/** The date-range ops, whose values are instants: a relative date such as
 * `__daysAgo:30__` resolves to the UTC instant of local midnight
 * (`resolveRelativeDateFilters`), e.g. `2026-10-03T18:30:00.000Z` for
 * 4 October in Sri Lanka. */
const DATE_RANGE_OPS = new Set(["gte", "lte"]);

const ISO_INSTANT = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/;

/** An ISO instant as the local calendar date it falls on ("Oct 4, 2026"),
 * never sliced from the string: west or east of UTC its date part is a
 * different day. A relative placeholder in words ("30 days ago"): a
 * case-family "View more" link keeps the widget's own placeholders. Anything
 * else is returned unchanged. */
function formatFilterDateValue(value: string): string {
  const relative = describeRelativeDatePlaceholder(value);
  if (relative !== undefined) return relative;
  if (!ISO_INSTANT.test(value)) return value;
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleDateString("en-US", { month: "short", day: "numeric", year: "numeric" });
}

/** Words for a non-default op on a filter chip. */
const FILTER_OP_WORDS: Record<string, string> = {
  eq: "is",
  notIn: "not in",
  gte: "on or after",
  lte: "on or before",
  isEmpty: "is empty",
  isNotEmpty: "is not empty",
};

/** The chip text for one summary entry: `severity: critical` for the default
 * op, `createdOn on or after Oct 4, 2026` or `escalation is not empty`
 * otherwise. An op without words keeps the old `field (op): value` form. */
export function widgetFilterChipLabel(summary: WidgetFilterSummaryEntry): string {
  const entry = /state/i.test(summary.field)
    ? { ...summary, value: relabelWaitingState(summary.value) }
    : summary;
  if (!entry.op) return `${entry.field}: ${entry.value}`;
  const words = FILTER_OP_WORDS[entry.op];
  if (!words) return `${entry.field} (${entry.op}): ${entry.value}`;
  return VALUELESS_OPS.has(entry.op) ? `${entry.field} ${words}` : `${entry.field} ${words} ${entry.value}`;
}

/**
 * Flattens a widget's (already fully-resolved — no `__current_team__`/`@me`
 * placeholders left in it) filters object into a readable list of active
 * filter criteria, for display on `DashboardWidgetPreviewPage` so a viewer
 * can see exactly what's being queried rather than trusting it silently.
 * Handles both filter shapes this app's widgets use: the case-search
 * generic field/op/values DSL (`{ filters: BeCaseFieldFilter[] }` — see
 * `isCaseFieldFilterArray`) and every other resourceType's flat
 * `{ fieldName: string[] }` record — the same two shapes
 * `buildWidgetPreviewHref` already branches on, reusing its own
 * value-less-op handling (`VALUELESS_OPS`) so an `isEmpty`/`isNotEmpty`
 * entry still shows up here instead of being silently skipped for
 * "having nothing to read".
 */
export function describeWidgetFilters(
  filters: Record<string, unknown>,
): WidgetFilterSummaryEntry[] {
  const entries: WidgetFilterSummaryEntry[] = [];
  const fieldFilters = filters.filters;

  if (isCaseFieldFilterArray(fieldFilters)) {
    for (const entry of fieldFilters) {
      const op = entry.op || "in";
      const raw = entry.values ?? [];
      if (raw.length === 0 && !VALUELESS_OPS.has(op)) continue;
      const values = DATE_RANGE_OPS.has(op) ? raw.map(formatFilterDateValue) : raw;
      entries.push({
        field: entry.field,
        op: op === "in" ? undefined : op,
        value: values.length > 0 ? summariseFilterValues(values) : "(no value)",
      });
    }
    return entries;
  }

  for (const [key, value] of Object.entries(filters)) {
    if (RESERVED_PARAMS.has(key)) continue;
    if (isStringArray(value)) {
      if (value.length === 0) continue;
      entries.push({ field: key, value: summariseFilterValues(value) });
    } else if (typeof value === "string" && value.length > 0) {
      entries.push({ field: key, value });
    }
  }
  return entries;
}

export interface ParsedWidgetPreviewFilters {
  filters: Record<string, unknown>;
  /** True if a filter value still carries the `@me` sentinel and needs
   * `resolveCurrentUserSentinels` before it's safe to query with. */
  needsCurrentUser: boolean;
}

/** Parses every non-reserved (`w`/`n`) query param back into the widget's
 * filters object — the inverse of `buildWidgetPreviewHref`. Every value is
 * decoded as a comma-split string array (matching how every current dashboard
 * widget filter field is shaped — see `widgetResourceConfig.ts`'s
 * translators), so this never throws. */
export function parseWidgetPreviewFilters(
  searchParams: URLSearchParams,
): ParsedWidgetPreviewFilters {
  let needsCurrentUser = false;

  // `anyOf` round-trips as its own single JSON param regardless of which of
  // the two shapes below applies — a case-family widget with `anyOf` branches
  // still carries the flat `filters.filters` array (or a flat field record,
  // for a non-case-family resourceType) alongside it, so this is read once,
  // up front, and merged into whichever `filters` object gets built below.
  let anyOf: WidgetAnyOfBranch[] | undefined;
  const anyOfRaw = searchParams.get(ANY_OF_PARAM);
  if (anyOfRaw) {
    try {
      const parsed: unknown = JSON.parse(anyOfRaw);
      if (isAnyOfBranchArray(parsed)) {
        anyOf = parsed;
        if (parsed.some((b) => b.filters.some((f) => f.values?.includes(CURRENT_USER_SENTINEL)))) {
          needsCurrentUser = true;
        }
      }
    } catch {
      // A malformed/hand-edited URL drops just `anyOf` rather than throwing —
      // every other filter param still parses and queries normally.
    }
  }

  if (searchParams.get(CASE_FILTER_MARKER) === "1") {
    const fieldFilters: WidgetCaseFieldFilterLike[] = [];
    for (const [key, raw] of searchParams.entries()) {
      if (RESERVED_PARAMS.has(key)) continue;
      // `field~op` carries a non-default op; a bare `field` means `in`.
      const sep = key.indexOf(OP_SEPARATOR);
      const field = sep === -1 ? key : key.slice(0, sep);
      const op = sep === -1 ? "in" : key.slice(sep + OP_SEPARATOR.length);
      const values = raw === "" ? [] : splitParamValues(raw);
      if (values.includes(CURRENT_USER_SENTINEL)) needsCurrentUser = true;
      fieldFilters.push({ field, op, values });
    }
    return {
      filters: anyOf ? { filters: fieldFilters, anyOf } : { filters: fieldFilters },
      needsCurrentUser,
    };
  }

  // A non-case resourceType's own bespoke `filters` array entries (see
  // `NESTED_FILTER_PARAM_PREFIX`'s doc comment) are tagged with this prefix
  // specifically so they can be picked out here without relying on a
  // whole-URL flag — every other param on the same URL (e.g.
  // `change_request`'s sibling `states`) is a genuine flat field and must
  // NOT be folded into this array.
  const nestedFieldFilters: WidgetCaseFieldFilterLike[] = [];
  for (const key of searchParams.keys()) {
    if (!key.startsWith(NESTED_FILTER_PARAM_PREFIX)) continue;
    const raw = searchParams.get(key) ?? "";
    const rest = key.slice(NESTED_FILTER_PARAM_PREFIX.length);
    const sep = rest.indexOf(OP_SEPARATOR);
    const field = sep === -1 ? rest : rest.slice(0, sep);
    const op = sep === -1 ? "in" : rest.slice(sep + OP_SEPARATOR.length);
    const values = raw === "" ? [] : splitParamValues(raw);
    if (values.includes(CURRENT_USER_SENTINEL)) needsCurrentUser = true;
    nestedFieldFilters.push({ field, op, values });
  }

  const filters: Record<string, unknown> = {};
  for (const [key, raw] of searchParams.entries()) {
    if (RESERVED_PARAMS.has(key) || key.startsWith(NESTED_FILTER_PARAM_PREFIX)) continue;

    const values = splitParamValues(raw);
    if (values.includes(CURRENT_USER_SENTINEL)) needsCurrentUser = true;
    filters[key] = values;
  }
  if (nestedFieldFilters.length > 0) filters.filters = nestedFieldFilters;
  if (anyOf) filters.anyOf = anyOf;

  return { filters, needsCurrentUser };
}

/** Substitutes the `@me` sentinel back to the signed-in user's own id —
 * see `buildWidgetPreviewHref`'s masking of that same id. Returns `filters`
 * unchanged if `currentUserId` isn't known yet (caller should hold off
 * querying in that case — see `needsCurrentUser`). */
export function resolveCurrentUserSentinels(
  filters: Record<string, unknown>,
  currentUserId: string | undefined,
): Record<string, unknown> {
  if (!currentUserId) return filters;
  const resolved: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(filters)) {
    if (key === "filters" && isCaseFieldFilterArray(value)) {
      resolved[key] = value.map((entry) => ({
        ...entry,
        values: entry.values?.map((v) =>
          v === CURRENT_USER_SENTINEL ? currentUserId : v,
        ),
      }));
      continue;
    }
    if (key === "anyOf" && isAnyOfBranchArray(value)) {
      // Same nested-substitution as `filters` above -- the generic
      // `Array.isArray` branch below only replaces a sentinel that is itself
      // one of the array's own elements, which would leave `@me` unresolved
      // inside a branch's own `filters` entries (branch objects, not bare
      // sentinel strings).
      resolved[key] = value.map((branch) => ({
        ...branch,
        filters: branch.filters.map((f) => ({
          ...f,
          values: f.values?.map((v) => (v === CURRENT_USER_SENTINEL ? currentUserId : v)),
        })),
      }));
      continue;
    }
    resolved[key] = Array.isArray(value)
      ? value.map((v) => (v === CURRENT_USER_SENTINEL ? currentUserId : v))
      : value === CURRENT_USER_SENTINEL
        ? currentUserId
        : value;
  }
  return resolved;
}
