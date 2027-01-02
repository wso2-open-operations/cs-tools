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

import { describe, expect, it } from "vitest";
import type { BeWidgetResourceType } from "@api/backend/types";
import {
  appendWidgetTitleParam,
  buildWidgetPreviewHref,
  describeWidgetFilters,
  parseWidgetPreviewFilters,
  readWidgetTitleParam,
  resolveCurrentUserSentinels,
  widgetFilterChipLabel,
  WIDGET_TITLE_PARAM,
} from "./widgetPreviewUrl";

const CURRENT_USER_ID = "11111111-aaaa-bbbb-cccc-000000000001";

describe("widgetPreviewUrl", () => {
  it("encodes each filter field as its own readable query param, not one JSON blob", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "my_critical_open",
      displayName: "My Critical & High Cases",
      filters: { severities: ["critical", "high"], states: ["open"] },
      resourceType: "case",
    });

    expect(href.startsWith("/dashboard/preview/cases?")).toBe(true);
    const params = new URLSearchParams(href.split("?")[1]);
    expect(params.get("w")).toBe("my_critical_open");
    expect(params.get("n")).toBe("My Critical & High Cases");
    expect(params.get("severities")).toBe("critical,high");
    expect(params.get("states")).toBe("open");
    expect(params.get("f")).toBeNull();
  });

  it("encodes a plain numeric filter value, not just string/string[]", () => {
    // Regression: the rating-distribution pie's slice query is
    // `{ rating: Math.round(avgRating) }` (see useCaseFeedbackTrendData) — a
    // number, not a string. Before this branch existed, a numeric filter
    // value was silently dropped from the URL entirely, so clicking a
    // rating slice landed on the unfiltered feedback list.
    const href = buildWidgetPreviewHref({
      previewSlug: "case-feedback",
      widgetId: "feedback_rating_distribution",
      displayName: "Rating Distribution",
      filters: { rating: 5 },
      resourceType: "case_feedback",
    });

    const params = new URLSearchParams(href.split("?")[1]);
    expect(params.get("rating")).toBe("5");

    const { filters } = parseWidgetPreviewFilters(params);
    expect(filters.rating).toEqual(["5"]);
  });

  it("encodes a boolean filter value instead of dropping it", () => {
    // An account widget's `hasProject` / `active` were dropped from the URL,
    // so the preview listed accounts the tile had not counted.
    const href = buildWidgetPreviewHref({
      previewSlug: "accounts",
      widgetId: "with-projects",
      displayName: "Accounts with Projects",
      filters: { hasProject: true, active: false },
      resourceType: "account",
    });

    const params = new URLSearchParams(href.split("?")[1]);
    expect(params.get("hasProject")).toBe("true");
    expect(params.get("active")).toBe("false");
  });

  it("masks the current user's own id to @me instead of embedding it verbatim", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "my_cases",
      displayName: "My Cases",
      filters: { assignedUserIds: [CURRENT_USER_ID] },
      resourceType: "case",
      currentUserId: CURRENT_USER_ID,
    });

    expect(href).not.toContain(CURRENT_USER_ID);
    const params = new URLSearchParams(href.split("?")[1]);
    expect(params.get("assignedUserIds")).toBe("@me");
  });

  it("round-trips filters through parseWidgetPreviewFilters + resolveCurrentUserSentinels", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "my_cases",
      displayName: "My Cases",
      filters: { assignedUserIds: [CURRENT_USER_ID], severities: ["critical"] },
      resourceType: "case",
      currentUserId: CURRENT_USER_ID,
    });

    const searchParams = new URLSearchParams(href.split("?")[1]);
    const { filters, needsCurrentUser } = parseWidgetPreviewFilters(searchParams);
    expect(needsCurrentUser).toBe(true);
    expect(filters.severities).toEqual(["critical"]);
    expect(filters.assignedUserIds).toEqual(["@me"]);

    const resolved = resolveCurrentUserSentinels(filters, CURRENT_USER_ID);
    expect(resolved.assignedUserIds).toEqual([CURRENT_USER_ID]);
    expect(resolved.severities).toEqual(["critical"]);
  });

  it("leaves the @me sentinel in place when the current user id isn't known yet", () => {
    const resolved = resolveCurrentUserSentinels({ assignedUserIds: ["@me"] }, undefined);
    expect(resolved.assignedUserIds).toEqual(["@me"]);
  });

  it("ignores the reserved w/n params when parsing filters back", () => {
    const searchParams = new URLSearchParams({ w: "id", n: "Name", severities: "critical" });
    const { filters } = parseWidgetPreviewFilters(searchParams);
    expect(filters).toEqual({ severities: ["critical"] });
  });

  it("flattens a case widget's nested field/op/values filter array into readable query params", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "my_critical_open",
      displayName: "My Critical & High Cases",
      filters: {
        filters: [
          { field: "severity", op: "in", values: ["critical", "high"] },
          { field: "state", op: "in", values: ["open"] },
        ],
      },
      resourceType: "case",
    });

    const params = new URLSearchParams(href.split("?")[1]);
    expect(params.get("severity")).toBe("critical,high");
    expect(params.get("state")).toBe("open");
    // No opaque JSON blob under the literal `filters` key.
    expect(params.get("filters")).toBeNull();
  });

  it("masks the current user's own id inside a case widget's nested filter array", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "my_cases",
      displayName: "My Cases",
      filters: {
        filters: [{ field: "assignedUserId", op: "in", values: [CURRENT_USER_ID] }],
      },
      resourceType: "case",
      currentUserId: CURRENT_USER_ID,
    });

    expect(href).not.toContain(CURRENT_USER_ID);
    const params = new URLSearchParams(href.split("?")[1]);
    expect(params.get("assignedUserId")).toBe("@me");
  });

  it("round-trips a case widget's nested filter array through parse + resolveCurrentUserSentinels", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "my_cases",
      displayName: "My Cases",
      filters: {
        filters: [
          { field: "assignedUserId", op: "in", values: [CURRENT_USER_ID] },
          { field: "severity", op: "in", values: ["critical"] },
        ],
      },
      resourceType: "case",
      currentUserId: CURRENT_USER_ID,
    });

    const searchParams = new URLSearchParams(href.split("?")[1]);
    const { filters, needsCurrentUser } = parseWidgetPreviewFilters(searchParams);
    expect(needsCurrentUser).toBe(true);
    expect(filters.filters).toEqual([
      { field: "assignedUserId", op: "in", values: ["@me"] },
      { field: "severity", op: "in", values: ["critical"] },
    ]);

    const resolved = resolveCurrentUserSentinels(filters, CURRENT_USER_ID);
    expect(resolved.filters).toEqual([
      { field: "assignedUserId", op: "in", values: [CURRENT_USER_ID] },
      { field: "severity", op: "in", values: ["critical"] },
    ]);
  });
});

/**
 * Regression: the preview URL used to drop each filter entry's `op`, so every
 * entry decoded back as `in`. That INVERTED `notIn` (a tag exclusion became a
 * tag filter) and dropped value-less ops entirely, silently widening
 * "Unassigned Cases" into "all cases". Found by live click-through testing,
 * not by any unit test -- hence this one.
 */
describe("widget preview URL — filter op round-trip", () => {
  function roundTrip(filters: { field: string; op: string; values?: string[] }[]) {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "w1",
      displayName: "W",
      filters: { filters },
      resourceType: "case",
    });
    const qs = href.split("?")[1] ?? "";
    return parseWidgetPreviewFilters(new URLSearchParams(qs));
  }

  it("preserves notIn instead of inverting it to in", () => {
    const parsed = roundTrip([{ field: "tag", op: "notIn", values: ["s_dip"] }]);
    const entries = (parsed.filters as { filters: { field: string; op: string }[] }).filters;
    expect(entries).toEqual([{ field: "tag", op: "notIn", values: ["s_dip"] }]);
  });

  it("preserves value-less ops rather than dropping them", () => {
    const parsed = roundTrip([{ field: "assignedUserId", op: "isEmpty", values: [] }]);
    const entries = (parsed.filters as { filters: { field: string; op: string }[] }).filters;
    expect(entries).toEqual([{ field: "assignedUserId", op: "isEmpty", values: [] }]);
  });

  it("keeps the bare field=values form for the default in op", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "w1",
      displayName: "W",
      filters: { filters: [{ field: "state", op: "in", values: ["open"] }] },
      resourceType: "case",
    });
    expect(href).toContain("state=open");
    expect(href).not.toContain("~");
  });

  it("adds up repeated notIn entries on one field instead of keeping only the last", () => {
    // "No patch tickets" and "no dip tickets" as two entries mean "neither".
    const parsed = roundTrip([
      { field: "tag", op: "notIn", values: ["patch"] },
      { field: "tag", op: "notIn", values: ["s_dip", "patch"] },
    ]);
    const entries = (parsed.filters as { filters: unknown[] }).filters;
    expect(entries).toEqual([{ field: "tag", op: "notIn", values: ["patch", "s_dip"] }]);
  });

  it("adds up repeated notIn entries for a non-case resourceType's own filters array too", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "incidents",
      widgetId: "w1",
      displayName: "W",
      filters: {
        filters: [
          { field: "state", op: "notIn", values: ["CLOSED"] },
          { field: "state", op: "notIn", values: ["RESOLVED"] },
        ],
      },
      resourceType: "incident",
    });
    const parsed = parseWidgetPreviewFilters(new URLSearchParams(href.split("?")[1] ?? ""));
    expect((parsed.filters as { filters: unknown[] }).filters).toEqual([
      { field: "state", op: "notIn", values: ["CLOSED", "RESOLVED"] },
    ]);
  });

  it("round-trips a mixed filter set faithfully", () => {
    const input = [
      { field: "state", op: "in", values: ["open", "reopened"] },
      { field: "tag", op: "notIn", values: ["s_dip", "patch"] },
      { field: "escalation", op: "isNotEmpty", values: [] },
    ];
    const parsed = roundTrip(input);
    const entries = (parsed.filters as { filters: unknown[] }).filters;
    expect(entries).toEqual(input);
  });

  it("round-trips the states a case entered and the window it entered them in", () => {
    const input = [
      { field: "stateEntered", op: "in", values: ["waiting_on_wso2", "awaiting_info"] },
      { field: "stateEnteredOn", op: "gte", values: ["__today__"] },
      { field: "stateEnteredOn", op: "lte", values: ["2026-11-30"] },
    ];
    const entries = (roundTrip(input).filters as { filters: unknown[] }).filters;
    expect(entries).toEqual(input);
  });
});

/**
 * Regression (digiops-cs#2880): `anyOf` (cross-field OR branches) used to be
 * silently dropped entirely by this file -- neither serialized into the
 * preview URL nor read back out of it -- so a widget's "View more" click
 * (and, separately, `WIDGET_RESOURCE_CONFIG`'s own count-tile `buildHref`)
 * landed on a broader, unfiltered-by-`anyOf` result set than what the tile
 * itself had counted.
 */
describe("widget preview URL — anyOf round-trip", () => {
  const anyOf = [
    { filters: [{ field: "severity", op: "in", values: ["catastrophic", "critical"] }] },
    { filters: [{ field: "type", op: "in", values: ["security_report_analysis"] }] },
  ];

  it("round-trips anyOf branches through build + parse, alongside a flat filters object", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "w1",
      displayName: "WOW P0/P1",
      filters: { severities: ["critical"], anyOf },
      resourceType: "case",
    });

    const searchParams = new URLSearchParams(href.split("?")[1]);
    const { filters } = parseWidgetPreviewFilters(searchParams);
    expect(filters.severities).toEqual(["critical"]);
    expect(filters.anyOf).toEqual(anyOf);
  });

  it("round-trips anyOf branches alongside the nested case field/op/values filter shape", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "w1",
      displayName: "WOW P0/P1",
      filters: {
        filters: [{ field: "state", op: "in", values: ["open"] }],
        anyOf,
      },
      resourceType: "case",
    });

    const searchParams = new URLSearchParams(href.split("?")[1]);
    const { filters } = parseWidgetPreviewFilters(searchParams);
    expect(filters.filters).toEqual([{ field: "state", op: "in", values: ["open"] }]);
    expect(filters.anyOf).toEqual(anyOf);
  });

  it("masks the current user's own id inside an anyOf branch, and resolveCurrentUserSentinels restores it", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "w1",
      displayName: "My anyOf widget",
      filters: {
        anyOf: [{ filters: [{ field: "assignedUserId", op: "in", values: [CURRENT_USER_ID] }] }],
      },
      resourceType: "case",
      currentUserId: CURRENT_USER_ID,
    });

    expect(href).not.toContain(CURRENT_USER_ID);
    const searchParams = new URLSearchParams(href.split("?")[1]);
    const { filters, needsCurrentUser } = parseWidgetPreviewFilters(searchParams);
    expect(needsCurrentUser).toBe(true);
    expect(filters.anyOf).toEqual([
      { filters: [{ field: "assignedUserId", op: "in", values: ["@me"] }] },
    ]);

    const resolved = resolveCurrentUserSentinels(filters, CURRENT_USER_ID);
    expect(resolved.anyOf).toEqual([
      { filters: [{ field: "assignedUserId", op: "in", values: [CURRENT_USER_ID] }] },
    ]);
  });

  it("drops a malformed anyOf param rather than throwing", () => {
    const searchParams = new URLSearchParams({ w: "id", n: "Name", _anyOf: "not json{{{" });
    expect(() => parseWidgetPreviewFilters(searchParams)).not.toThrow();
    const { filters } = parseWidgetPreviewFilters(searchParams);
    expect(filters.anyOf).toBeUndefined();
  });
});

describe("widget preview URL — a value holding a comma", () => {
  function roundTrip(filters: Record<string, unknown>, resourceType: BeWidgetResourceType) {
    const href = buildWidgetPreviewHref({ previewSlug: "p", widgetId: "w1", displayName: "W", filters, resourceType });
    return parseWidgetPreviewFilters(new URLSearchParams(href.split("?")[1])).filters;
  }

  it("keeps a PLG country with a comma one country", () => {
    expect(
      roundTrip({ countryNames: ["Korea, Republic of", "Sri Lanka"] }, "plg_organization").countryNames,
    ).toEqual(["Korea, Republic of", "Sri Lanka"]);
  });

  it("keeps a single string value with a comma one value", () => {
    expect(roundTrip({ organizationName: "Example, Inc." }, "plg_organization").organizationName).toEqual([
      "Example, Inc.",
    ]);
  });

  it("keeps commas in a case filter's values, and still adds up repeated notIn entries", () => {
    const filters = roundTrip(
      {
        filters: [
          { field: "product", op: "notIn", values: ["Example, Gateway"] },
          { field: "product", op: "notIn", values: ["Other", "Example, Gateway"] },
          { field: "tag", op: "in", values: ["a,b", "c"] },
        ],
      },
      "case",
    );
    expect(filters.filters).toEqual([
      { field: "product", op: "notIn", values: ["Example, Gateway", "Other"] },
      { field: "tag", op: "in", values: ["a,b", "c"] },
    ]);
  });

  it("keeps commas in a non-case resourceType's own filters array", () => {
    const filters = roundTrip(
      { filters: [{ field: "assignmentGroupId", op: "in", values: ["x, y", "z"] }] },
      "change_request",
    );
    expect(filters.filters).toEqual([{ field: "assignmentGroupId", op: "in", values: ["x, y", "z"] }]);
  });

  it("keeps backslashes, including one at a value's end or before a comma", () => {
    const values = ["C:\\dir", "ends\\", "\\,", "plain"];
    expect(roundTrip({ countryNames: values }, "plg_registration").countryNames).toEqual(values);
  });

  it("reads a URL written before values were escaped as it did", () => {
    const { filters } = parseWidgetPreviewFilters(new URLSearchParams("severities=critical,high&q=a\\b,c"));
    expect(filters.severities).toEqual(["critical", "high"]);
    expect(filters.q).toEqual(["a\\b", "c"]);
  });
});

describe("widgetFilterChipLabel", () => {
  it("reads the default op as field: value and the others in words", () => {
    expect(widgetFilterChipLabel({ field: "severity", value: "critical" })).toBe("severity: critical");
    expect(widgetFilterChipLabel({ field: "createdOn", op: "gte", value: "Oct 4, 2026" })).toBe(
      "createdOn on or after Oct 4, 2026",
    );
    expect(widgetFilterChipLabel({ field: "createdOn", op: "lte", value: "Nov 3, 2026" })).toBe(
      "createdOn on or before Nov 3, 2026",
    );
    expect(widgetFilterChipLabel({ field: "tag", op: "notIn", value: "s_dip" })).toBe("tag not in s_dip");
    expect(widgetFilterChipLabel({ field: "escalation", op: "isNotEmpty", value: "(no value)" })).toBe(
      "escalation is not empty",
    );
  });

  it("keeps an op it has no words for", () => {
    expect(widgetFilterChipLabel({ field: "x", op: "contains", value: "y" })).toBe("x (contains): y");
  });
});

describe("describeWidgetFilters", () => {
  it("flattens the flat resourceType filter shape into readable field: value entries", () => {
    expect(
      describeWidgetFilters({ severities: ["critical", "high"], states: ["open"] }),
    ).toEqual([
      { field: "severities", value: "critical, high" },
      { field: "states", value: "open" },
    ]);
  });

  it("flattens the case field/op/values DSL shape, omitting the op for the default 'in'", () => {
    expect(
      describeWidgetFilters({
        filters: [
          { field: "state", op: "in", values: ["open"] },
          { field: "tag", op: "notIn", values: ["s_dip"] },
        ],
      }),
    ).toEqual([
      { field: "state", op: undefined, value: "open" },
      { field: "tag", op: "notIn", value: "s_dip" },
    ]);
  });

  it("shows a date bound as the local date it falls on, not the raw UTC instant", () => {
    // Local midnight on 4 Oct: west of UTC its instant is still 3 Oct in
    // UTC terms, east of it (Colombo) it is "2026-10-03T18:30:00.000Z".
    const start = new Date(2026, 9, 4).toISOString();
    const end = new Date(2026, 10, 3, 23, 59, 59, 999).toISOString();
    expect(
      describeWidgetFilters({
        filters: [
          { field: "createdOn", op: "gte", values: [start] },
          { field: "createdOn", op: "lte", values: [end] },
          { field: "number", op: "in", values: ["2026-10-04T00:00"] },
        ],
      }),
    ).toEqual([
      { field: "createdOn", op: "gte", value: "Oct 4, 2026" },
      { field: "createdOn", op: "lte", value: "Nov 3, 2026" },
      // Only a date-range op's values are dates.
      { field: "number", op: undefined, value: "2026-10-04T00:00" },
    ]);
  });

  it("shows a relative date placeholder in words", () => {
    expect(
      describeWidgetFilters({
        filters: [
          { field: "createdOn", op: "gte", values: ["__daysAgo:30__"] },
          { field: "createdOn", op: "lte", values: ["__today__"] },
        ],
      }),
    ).toEqual([
      { field: "createdOn", op: "gte", value: "30 days ago" },
      { field: "createdOn", op: "lte", value: "Today" },
    ]);
  });

  it("shows the states a case entered and the window in words", () => {
    expect(
      describeWidgetFilters({
        filters: [
          { field: "stateEntered", op: "in", values: ["waiting_on_wso2"] },
          { field: "stateEnteredOn", op: "gte", values: ["__today__"] },
        ],
      }).map(widgetFilterChipLabel),
    ).toEqual(["stateEntered: Waiting on Choreo Labs", "stateEnteredOn on or after Today"]);
  });

  it("still shows a value-less op (isEmpty/isNotEmpty) rather than silently dropping it", () => {
    expect(
      describeWidgetFilters({
        filters: [{ field: "escalation", op: "isNotEmpty", values: [] }],
      }),
    ).toEqual([{ field: "escalation", op: "isNotEmpty", value: "(no value)" }]);
  });

  it("shows an already-resolved team filter's real groupId value, not a placeholder", () => {
    expect(
      describeWidgetFilters({
        filters: [
          {
            field: "creTeam",
            op: "in",
            values: ["22222222-2222-2222-2222-222222222222"],
          },
        ],
      }),
    ).toEqual([
      {
        field: "creTeam",
        op: undefined,
        value: "22222222-2222-2222-2222-222222222222",
      },
    ]);
  });

  it("returns an empty list for empty/absent filters", () => {
    expect(describeWidgetFilters({})).toEqual([]);
  });

  it("lists a handful of values and summarises a long list by its count", () => {
    const ids = Array.from({ length: 50 }, (_, i) => `id-${i}`);

    expect(
      describeWidgetFilters({
        filters: [
          { field: "state", op: "in", values: ["a", "b", "c", "d", "e", "f"] },
          { field: "businessServiceId", op: "in", values: ids },
        ],
      }),
    ).toEqual([
      { field: "state", op: undefined, value: "a, b, c, d, e, f" },
      { field: "businessServiceId", op: undefined, value: "50 values" },
    ]);
    expect(describeWidgetFilters({ serviceIds: ids })).toEqual([
      { field: "serviceIds", value: "50 values" },
    ]);
  });
});

describe("appendWidgetTitleParam / readWidgetTitleParam", () => {
  it("appends the widget's displayName as WIDGET_TITLE_PARAM to a bare path", () => {
    const href = appendWidgetTitleParam("/engagements", "Total Outstanding");
    expect(href).toBe(`/engagements?${WIDGET_TITLE_PARAM}=Total+Outstanding`);
  });

  it("appends to a path that already has query params, without disturbing them", () => {
    const href = appendWidgetTitleParam(
      "/cases?states=open&severities=S1",
      "My Critical & High Cases",
    );
    const params = new URLSearchParams(href.split("?")[1]);
    expect(href.startsWith("/cases?")).toBe(true);
    expect(params.get("states")).toBe("open");
    expect(params.get("severities")).toBe("S1");
    expect(params.get(WIDGET_TITLE_PARAM)).toBe("My Critical & High Cases");
  });

  it("is a no-op when displayName is absent or empty", () => {
    expect(appendWidgetTitleParam("/engagements", undefined)).toBe("/engagements");
    expect(appendWidgetTitleParam("/engagements", "")).toBe("/engagements");
    expect(appendWidgetTitleParam("/cases?states=open", undefined)).toBe("/cases?states=open");
  });

  it("round-trips through readWidgetTitleParam", () => {
    const href = appendWidgetTitleParam("/engagements?types=engagement", "Migration Summary");
    const params = new URLSearchParams(href.split("?")[1]);
    expect(readWidgetTitleParam(params)).toBe("Migration Summary");
  });

  it("readWidgetTitleParam returns undefined when the param is absent or empty", () => {
    expect(readWidgetTitleParam(new URLSearchParams("states=open"))).toBeUndefined();
    expect(readWidgetTitleParam(new URLSearchParams(`${WIDGET_TITLE_PARAM}=`))).toBeUndefined();
  });
});

/**
 * Regression: a `change_request` groupBy-by-state pie slice's "View more"
 * link (e.g. the SRE ABT dashboard's "CRs by State" widget) merges a bucket
 * query `{ states: [key] }` under the widget's own base query, which already
 * carries `assignmentGroupId` inside a `filters` array
 * (`{ filters: [{field: "assignmentGroupId", op: "in", values: [...]}] }`).
 * That `filters` array structurally matches `isCaseFieldFilterArray`
 * (`{field, op, values}[]`) even though `change_request` isn't a case-DSL
 * resourceType, and `states` is a genuine SIBLING field, never a member of
 * that array (the entity-service's `SearchChangeRequestsFilters.States` is a
 * plural top-level field, not something `ChangeRequestFieldFilter` accepts).
 * Before this fix, `buildWidgetPreviewHref` set the whole-URL `_cf=1` marker
 * purely off that structural match, and `parseWidgetPreviewFilters` then
 * folded EVERY param (including the sibling `states`) into the reconstructed
 * `filters` array — producing `{filters: [{field: "assignmentGroupId", ...},
 * {field: "states", op: "in", values: ["scheduled"]}]}`, which the
 * entity-service rejects with a 400 ("filters: unsupported field: states").
 * Live-reproduced against the production API before this fix landed.
 */
describe("widget preview URL — non-case resourceType's own filters array (change_request)", () => {
  it("keeps a sibling top-level field (states) out of change_request's own filters array", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "change-requests",
      widgetId: "sre_breakdown_team_cr",
      displayName: "CRs by State",
      filters: {
        states: ["scheduled"],
        filters: [
          { field: "assignmentGroupId", op: "in", values: ["43a1b721-4774-07d0-5878-b2c4116d43a1"] },
        ],
      },
      resourceType: "change_request",
    });

    // Never the whole-URL case-DSL marker for a non-case resourceType.
    const params = new URLSearchParams(href.split("?")[1]);
    expect(params.get("_cf")).toBeNull();

    const { filters } = parseWidgetPreviewFilters(params);
    expect(filters.states).toEqual(["scheduled"]);
    expect(filters.filters).toEqual([
      { field: "assignmentGroupId", op: "in", values: ["43a1b721-4774-07d0-5878-b2c4116d43a1"] },
    ]);
  });

  it("still round-trips a non-'in' op inside a non-case resourceType's own filters array", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "change-requests",
      widgetId: "w1",
      displayName: "W",
      filters: {
        states: ["scheduled"],
        filters: [{ field: "approval", op: "eq", values: ["approved"] }],
      },
      resourceType: "change_request",
    });

    const { filters } = parseWidgetPreviewFilters(new URLSearchParams(href.split("?")[1]));
    expect(filters.states).toEqual(["scheduled"]);
    expect(filters.filters).toEqual([{ field: "approval", op: "eq", values: ["approved"] }]);
  });
});

describe("a case widget on one product's versions", () => {
  const filters = [
    { field: "product", op: "in", values: ["WSO2 API Manager"] },
    { field: "productVersion", op: "in", values: ["4.3.0", "4.3.1"] },
  ];

  it("round-trips the product and its versions through the preview URL", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "cases",
      widgetId: "w1",
      displayName: "W",
      filters: { filters },
      resourceType: "case",
    });

    expect(parseWidgetPreviewFilters(new URLSearchParams(href.split("?")[1])).filters).toEqual({ filters });
  });

  it("shows the product and its versions as chips", () => {
    expect(describeWidgetFilters({ filters }).map(widgetFilterChipLabel)).toEqual([
      "product: WSO2 API Manager",
      "productVersion: 4.3.0, 4.3.1",
    ]);
  });
});

describe("a case widget on account regions", () => {
  const filters = [
    { field: "region", op: "in", values: ["APAC", "EMEA"] },
    { field: "region", op: "notIn", values: ["EMEA"] },
  ];

  it("round-trips the regions, kept and left out, through the preview URL", () => {
    const href = buildWidgetPreviewHref({
      previewSlug: "security-reports",
      widgetId: "w1",
      displayName: "W",
      filters: { filters },
      resourceType: "security_report_analysis",
    });

    expect(parseWidgetPreviewFilters(new URLSearchParams(href.split("?")[1])).filters).toEqual({ filters });
  });

  it("shows the regions as chips", () => {
    expect(describeWidgetFilters({ filters }).map(widgetFilterChipLabel)).toEqual([
      "region: APAC, EMEA",
      "region not in EMEA",
    ]);
  });
});
