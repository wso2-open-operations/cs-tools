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

/**
 * Regression coverage for the empty-array filter guard: a DSL entry with
 * `values: []` must leave the corresponding `CasesFilters` field unset
 * rather than setting an explicit empty filter (which the cases list would
 * treat as "match nothing" instead of "no constraint") — see the
 * CodeRabbit finding this closes.
 */

import { describe, expect, it } from "vitest";
import {
  callRequestWidgetFiltersToQuery,
  DEFAULT_CALL_REQUEST_WIDGET_FILTERS,
  translateCallRequestDashboardFilters,
  WIDGET_RESOURCE_CONFIG,
} from "@features/csm-dashboard/config/widgetResourceConfig";
import {
  projectFiltersToRequest,
  readProjectFilters,
} from "@features/csm-projects/utils/projectFilters";
import { readCasesFiltersFromUrl } from "@features/csm-cases/utils/casesFiltersUrl";
import { WIDGET_TITLE_PARAM, parseWidgetPreviewFilters } from "@features/csm-dashboard/utils/widgetPreviewUrl";

function hrefParams(href: string): URLSearchParams {
  const [, qs] = href.split("?");
  return new URLSearchParams(qs ?? "");
}

describe("WIDGET_RESOURCE_CONFIG.case.buildHref", () => {
  it("omits states/severities/types/products from the href when the DSL entry's values are empty", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "state", op: "in", values: [] },
        { field: "severity", op: "in", values: [] },
        { field: "type", op: "in", values: [] },
        { field: "product", op: "in", values: [] },
      ],
    });

    const params = hrefParams(href);
    expect(params.has("states")).toBe(false);
    expect(params.has("severities")).toBe(false);
    expect(params.has("types")).toBe(false);
    expect(params.has("products")).toBe(false);
  });

  it("still sets each field when the DSL entry carries real values", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "state", op: "in", values: ["open"] },
        { field: "severity", op: "in", values: ["critical"] },
        { field: "type", op: "in", values: ["case"] },
        { field: "product", op: "in", values: ["API Manager"] },
      ],
    });

    const params = hrefParams(href);
    expect(params.get("states")).toBe("open");
    expect(params.get("types")).toBe("case");
    expect(params.get("products")).toBe("API Manager");
    // Severity is remapped from the dashboard label to the case-list's own
    // S-code, so just assert it was set at all (severity-mapping specifics
    // aren't this fix's concern).
    expect(params.has("severities")).toBe(true);
  });

  it("carries engagementType and workState through to the cases list (previously dropped)", () => {
    // Regression: a case widget filtering by engagementType (e.g. "Engagements
    // In Progress") clicked through to an unfiltered cases list, because this
    // mapping didn't exist at all -- not a translation bug, a missing one.
    // The list only applies a work state next to the single in-progress state,
    // so a widget that means one carries both.
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "engagementType", op: "in", values: ["migration", "onboarding"] },
        { field: "state", op: "in", values: ["work_in_progress"] },
        { field: "workState", op: "in", values: ["paused"] },
      ],
    });

    const params = hrefParams(href);
    expect(params.get("engagementTypes")).toBe("migration,onboarding");
    expect(params.get("workStates")).toBe("paused");
  });

  it("opens the preview page instead when a work state has no single in-progress state beside it, which the list would drop", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref(
      { filters: [{ field: "workState", op: "in", values: ["paused"] }] },
      { widgetId: "w-1", displayName: "Paused work" },
    );

    expect(href.startsWith("/dashboard/preview/cases?")).toBe(true);
  });

  it("omits engagementTypes/workStates when the DSL entry's values are empty", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "engagementType", op: "in", values: [] },
        { field: "workState", op: "in", values: [] },
      ],
    });

    const params = hrefParams(href);
    expect(params.has("engagementTypes")).toBe(false);
    expect(params.has("workStates")).toBe(false);
  });
});

/**
 * Regression: the motivating bug for this whole feature. A widget filtering
 * `creTeam in [<team>]` + `tag notIn [s_dip]` + `state in [...]`
 * clicked through to `/cases?states=...` with the team and tag conditions
 * silently dropped — a tile reading 2 landed on a list of 30 (the org-wide
 * figure). Confirmed live three times before this fix. This suite proves the
 * full round trip end to end: `translateCaseDashboardFilters` ->
 * `casesHref` -> `readCasesFiltersFromUrl` — not just that the href contains
 * the right substring.
 */
describe("WIDGET_RESOURCE_CONFIG.case — previously-dropped fields", () => {
  it("carries creTeam, tag notIn, projectOnboardingStatus, escalation, escalationLevel, projectType, and SLA%/date ranges through to the href", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "creTeam", op: "in", values: ["team-abt"] },
        { field: "tag", op: "notIn", values: ["s_dip"] },
        { field: "projectOnboardingStatus", op: "in", values: ["in_progress"] },
        { field: "escalation", op: "isNotEmpty" },
        { field: "escalationLevel", op: "in", values: ["L1"] },
        { field: "projectType", op: "in", values: ["enterprise"] },
        { field: "taskSLABusinessElapsedPercent", op: "gte", values: ["80"] },
        { field: "createdOn", op: "gte", values: ["2026-01-01"] },
      ],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    expect(parsed.csTeams).toEqual(["team-abt"]);
    expect(parsed.excludeTags).toEqual(["s_dip"]);
    expect(parsed.tags).toEqual([]); // must NOT be inverted into an inclusion
    expect(parsed.onboardingStatuses).toEqual(["in_progress"]);
    expect(parsed.hasEscalation).toBe(true);
    expect(parsed.escalationLevels).toEqual(["L1"]);
    expect(parsed.projectTypes).toEqual(["enterprise"]);
    expect(parsed.slaElapsedPctGte).toBe(80);
    expect(parsed.createdOnGte).toBe("2026-01-01");
  });

  it("carries sreTeam through to the href the same way creTeam does (CodeRabbit #3801153841/#3801153843)", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [{ field: "sreTeam", op: "in", values: ["team-sre-abt"] }],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    expect(parsed.sreTeams).toEqual(["team-sre-abt"]);
  });

  it("creTeam and sreTeam survive together on the same widget, independently", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "creTeam", op: "in", values: ["team-abt"] },
        { field: "sreTeam", op: "in", values: ["team-sre-abt"] },
      ],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    expect(parsed.csTeams).toEqual(["team-abt"]);
    expect(parsed.sreTeams).toEqual(["team-sre-abt"]);
  });

  it("the org-wide-figure regression: team + tag-exclusion + state survive together, unchanged, end to end", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "creTeam", op: "in", values: ["team-abt"] },
        { field: "tag", op: "notIn", values: ["s_dip"] },
        { field: "state", op: "in", values: ["open", "work_in_progress"] },
      ],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    expect(parsed.csTeams).toEqual(["team-abt"]);
    expect(parsed.excludeTags).toEqual(["s_dip"]);
    expect(parsed.states).toEqual(["open", "work_in_progress"]);
  });

  // Regression: reported live against `abt_overall_open_incident`'s
  // `projectOnboardingStatus notIn ["In-Progress"]` -- the click-through
  // landed on the Cases list with an "Onboarding: In-progress" INCLUDE chip
  // (the exact opposite of the widget's own filter), because the values were
  // read op-blind and dumped into the same field an `in` filter would use.
  // `state` has the identical backend-supported notIn and was audited to
  // have the same latent bug, fixed alongside onboarding status.
  //
  // Unlike `state`/`tag`, `projectOnboardingStatus` doesn't get its own
  // second `exclude...` field: its domain is the 7 real values in
  // `onboardingStatus.ts` (ALL_ONBOARDING_STATUSES, matching entity-service's
  // own onboarding_status_enum), so `notIn(X)` decodes to `onboardingStatuses`
  // holding `in`(every other known value) — the complement — rather than a
  // separate field that could collide with (or be conflated with) the plain
  // `onboardingStatuses` one the bar's own control edits.
  it("projectOnboardingStatus notIn decodes to onboardingStatuses' complement, never an inclusion of the excluded value", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "projectOnboardingStatus", op: "notIn", values: ["In-Progress"] },
      ],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    expect(parsed.onboardingStatuses.sort()).toEqual(
      ["Not-Started", "Completed", "Not-Applicable", "On-Hold", "Expired", "Cancelled"].sort(),
    );
  });

  it("state notIn decodes to excludeStates, never states", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [{ field: "state", op: "notIn", values: ["closed"] }],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    expect(parsed.excludeStates).toEqual(["closed"]);
    expect(parsed.states).toEqual([]);
  });

  it("state in and state notIn survive together, independently, on the same widget", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "state", op: "in", values: ["open", "work_in_progress"] },
        { field: "state", op: "notIn", values: ["closed"] },
      ],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    expect(parsed.states).toEqual(["open", "work_in_progress"]);
    expect(parsed.excludeStates).toEqual(["closed"]);
  });

  it("projectOnboardingStatus in and notIn on the same widget intersect into onboardingStatuses' complement", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "projectOnboardingStatus", op: "in", values: ["Completed"] },
        { field: "projectOnboardingStatus", op: "notIn", values: ["In-Progress"] },
      ],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    // "Completed" is in the `in` list and isn't excluded, so it survives the
    // intersection with the notIn complement.
    expect(parsed.onboardingStatuses).toEqual(["Completed"]);
  });

  // Regression (CodeRabbit): a `notIn` excluding every one of the 7 known
  // values leaves the complement genuinely empty. The naive fix (`if
  // (onboardingStatuses.length > 0) out.onboardingStatuses = ...`) would
  // then leave the field unset entirely -- which this app's convention
  // reads as "unfiltered" -- silently showing every case instead of the
  // zero the widget's own filter actually calls for. The exact same
  // sign-flip failure mode this field's whole design exists to prevent, just
  // reached via the one degenerate input the complement conversion itself
  // introduced.
  it("projectOnboardingStatus notIn excluding all 7 known values resolves to a no-match filter, never an unfiltered one", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        {
          field: "projectOnboardingStatus",
          op: "notIn",
          values: [
            "In-Progress",
            "Not-Started",
            "Completed",
            "Not-Applicable",
            "On-Hold",
            "Expired",
            "Cancelled",
          ],
        },
      ],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    // Whatever the exact sentinel is, the field must be actively filtered
    // (non-empty) and must not equal any real onboarding-status choice.
    expect(parsed.onboardingStatuses.length).toBeGreaterThan(0);
    expect(parsed.onboardingStatuses).not.toEqual(
      expect.arrayContaining([
        "In-Progress",
        "Not-Started",
        "Completed",
        "Not-Applicable",
        "On-Hold",
        "Expired",
        "Cancelled",
      ]),
    );
  });

  it("a disjoint projectOnboardingStatus in/notIn pair (in minus notIn's complement is empty) also resolves to a no-match filter", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "projectOnboardingStatus", op: "in", values: ["Completed"] },
        { field: "projectOnboardingStatus", op: "notIn", values: ["Completed"] },
      ],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));

    expect(parsed.onboardingStatuses.length).toBeGreaterThan(0);
    expect(parsed.onboardingStatuses).not.toContain("Completed");
  });

  it("hasEscalation:false (isEmpty) round-trips distinctly from isNotEmpty", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [{ field: "escalation", op: "isEmpty" }],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));
    expect(parsed.hasEscalation).toBe(false);
  });

  it("gte and lte on the same date field both survive independently", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        { field: "updatedOn", op: "gte", values: ["2026-01-01"] },
        { field: "updatedOn", op: "lte", values: ["2026-06-30"] },
      ],
    });
    const parsed = readCasesFiltersFromUrl(hrefParams(href));
    expect(parsed.updatedOnGte).toBe("2026-01-01");
    expect(parsed.updatedOnLte).toBe("2026-06-30");
  });

  it("`abt_sla_at_risk` (>=80% elapsed) and `abt_sla_violations` (>=100% elapsed) now produce distinct hrefs, each carrying its own threshold", () => {
    // Mirrors the two real widgets' `filters` verbatim (reference/dashboard-config.json,
    // team placeholder already resolved to a concrete groupId — the same
    // shape `DashboardWidgetTile` passes to `buildHref` after
    // `resolveTeamPlaceholder`). Before the data-layer commit these two
    // hrefs were byte-identical because `taskSLABusinessElapsedPercent` was
    // dropped entirely — see the cases-list-advanced-filters task record.
    const teamFilters = [
      { field: "creTeam", op: "in", values: ["22222222-2222-2222-2222-222222222222"] },
      { field: "state", op: "in", values: ["open", "work_in_progress", "waiting_on_wso2"] },
    ];
    const atRiskHref = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        ...teamFilters,
        { field: "taskSLABusinessElapsedPercent", op: "gte", values: ["80"] },
      ],
    });
    const violationsHref = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [
        ...teamFilters,
        { field: "taskSLABusinessElapsedPercent", op: "gte", values: ["100"] },
      ],
    });

    expect(atRiskHref).not.toBe(violationsHref);

    const atRiskParsed = readCasesFiltersFromUrl(hrefParams(atRiskHref));
    const violationsParsed = readCasesFiltersFromUrl(hrefParams(violationsHref));
    expect(atRiskParsed.slaElapsedPctGte).toBe(80);
    expect(violationsParsed.slaElapsedPctGte).toBe(100);
    // Both still carry the shared team/state constraints — only the
    // threshold differs.
    expect(atRiskParsed.csTeams).toEqual(violationsParsed.csTeams);
    expect(atRiskParsed.states).toEqual(violationsParsed.states);
  });
});

/**
 * service_request / security_report_analysis / announcement / engagement:
 * additional case-table resourceTypes (see `BeWidgetResourceType`), all
 * routing to the same /cases/search endpoint and response shape as `case`
 * (only the click-through destination differs per type).
 */
describe("WIDGET_RESOURCE_CONFIG — case-table resourceTypes beyond `case`", () => {
  it("all route to /cases/search and read the cases[] items key, same as case", () => {
    for (const type of [
      "service_request",
      "security_report_analysis",
      "announcement",
      "engagement",
    ] as const) {
      expect(WIDGET_RESOURCE_CONFIG[type].searchEndpoint).toBe("/cases/search");
      expect(WIDGET_RESOURCE_CONFIG[type].itemsKey).toBe("cases");
    }
  });

  it("service_request's buildHref lands on the operations service-requests tab with translated filters", () => {
    const href = WIDGET_RESOURCE_CONFIG.service_request.buildHref({
      filters: [{ field: "state", op: "in", values: ["open"] }],
    });
    expect(href.startsWith("/operations?")).toBe(true);
    const params = hrefParams(href);
    expect(params.get("tab")).toBe("service_requests");
    expect(params.get("states")).toBe("open");
  });

  it("security_report_analysis's buildHref lands on the security center security-reports tab with translated filters", () => {
    const href = WIDGET_RESOURCE_CONFIG.security_report_analysis.buildHref({
      filters: [{ field: "state", op: "in", values: ["open"] }],
    });
    expect(href.startsWith("/security-center?")).toBe(true);
    const params = hrefParams(href);
    expect(params.get("tab")).toBe("security_reports");
    expect(params.get("states")).toBe("open");
  });

  it("engagement's buildHref lands on /engagements with translated filters", () => {
    const href = WIDGET_RESOURCE_CONFIG.engagement.buildHref({
      filters: [{ field: "state", op: "in", values: ["open"] }],
    });
    expect(href.startsWith("/engagements?")).toBe(true);
    const params = hrefParams(href);
    expect(params.get("states")).toBe("open");
  });

  // digiops-cs#2914: case/engagement click-throughs land on real, permanent
  // nav pages (/cases, /engagements) with a hardcoded heading — the widget's
  // own displayName must be carried through as WIDGET_TITLE_PARAM so that
  // page can show it instead, since several widgets all drill through to the
  // same page.
  it("case's buildHref carries the widget's displayName as WIDGET_TITLE_PARAM", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref(
      { filters: [{ field: "state", op: "in", values: ["open"] }] },
      { widgetId: "outstanding_cases", displayName: "Total Outstanding" },
    );
    const params = hrefParams(href);
    expect(params.get(WIDGET_TITLE_PARAM)).toBe("Total Outstanding");
    // The rest of the translated filter is unaffected by the addition.
    expect(params.get("states")).toBe("open");
  });

  it("case's buildHref omits WIDGET_TITLE_PARAM when no ctx/displayName is given", () => {
    const href = WIDGET_RESOURCE_CONFIG.case.buildHref({
      filters: [{ field: "state", op: "in", values: ["open"] }],
    });
    expect(hrefParams(href).has(WIDGET_TITLE_PARAM)).toBe(false);
  });

  it("engagement's buildHref carries the widget's displayName as WIDGET_TITLE_PARAM", () => {
    const href = WIDGET_RESOURCE_CONFIG.engagement.buildHref(
      { filters: [{ field: "state", op: "in", values: ["open"] }] },
      { widgetId: "migration_summary_outstanding", displayName: "Total Outstanding" },
    );
    expect(href.startsWith("/engagements?")).toBe(true);
    const params = hrefParams(href);
    expect(params.get(WIDGET_TITLE_PARAM)).toBe("Total Outstanding");
    expect(params.get("states")).toBe("open");
  });

  it("engagement's buildHref omits WIDGET_TITLE_PARAM when no ctx/displayName is given", () => {
    const href = WIDGET_RESOURCE_CONFIG.engagement.buildHref({
      filters: [{ field: "state", op: "in", values: ["open"] }],
    });
    expect(hrefParams(href).has(WIDGET_TITLE_PARAM)).toBe(false);
  });

  it("announcement's buildHref is the unfiltered /announcements page (no URL filter scheme exists there yet)", () => {
    expect(
      WIDGET_RESOURCE_CONFIG.announcement.buildHref({
        filters: [{ field: "state", op: "in", values: ["open"] }],
      }),
    ).toBe("/announcements");
  });

  it("announcement's buildHref opens the preview page for a project filter, which /announcements would drop", () => {
    const href = WIDGET_RESOURCE_CONFIG.announcement.buildHref(
      { filters: [{ field: "projectId", op: "in", values: ["p-1"] }] },
      { widgetId: "widget-7", displayName: "Project Announcements" },
    );
    expect(href.startsWith("/dashboard/preview/announcements?")).toBe(true);
    expect(hrefParams(href).get("w")).toBe("widget-7");
  });

  // Regression test: incident_task has no dedicated list route of its own
  // (only ever viewed as part of its parent incident), so its buildHref used
  // to fall back to the plain, unfiltered incidents tab -- silently dropping
  // this widget's own filters and landing the user on an unrelated result
  // set. It must route through the generic dashboard-widget preview page
  // instead, which is filter-aware, using the widgetId/displayName context
  // DashboardWidgetTile passes at call time.
  it("incident_task's buildHref routes to the widget preview page with widget context, not the unfiltered incidents tab", () => {
    const href = WIDGET_RESOURCE_CONFIG.incident_task.buildHref(
      { assignmentGroupIds: ["grp-1"] },
      { widgetId: "widget-42", displayName: "My Incident Tasks" },
    );
    expect(href.startsWith("/dashboard/preview/incident-tasks?")).toBe(true);
    const params = hrefParams(href);
    expect(params.get("w")).toBe("widget-42");
    expect(params.get("n")).toBe("My Incident Tasks");
  });

  // Regression (digiops-cs#2880): a widget's `anyOf` cross-field OR branches
  // have no representation in `CasesFilters` (an AND-only model), so
  // `translateCaseDashboardFilters` used to silently drop them -- a tile
  // reading a count restricted by `anyOf` landed its "View all" click on a
  // broader, unfiltered-by-`anyOf` cases list than what it actually counted.
  // Each case-family type must route to the widget preview page instead
  // (mirroring `incident_task` above) whenever `anyOf` is present, carrying
  // the widget context and round-tripping the OR branches through the URL
  // rather than dropping them.
  describe("anyOf routes to the widget preview page instead of a lossy CasesFilters translation", () => {
    const anyOfFilters = {
      filters: [{ field: "state", op: "in", values: ["open"] }],
      anyOf: [
        { filters: [{ field: "severity", op: "in", values: ["catastrophic", "critical"] }] },
        { filters: [{ field: "type", op: "in", values: ["security_report_analysis"] }] },
      ],
    };
    const ctx = { widgetId: "widget-99", displayName: "WOW P0/P1" };

    it("case", () => {
      const href = WIDGET_RESOURCE_CONFIG.case.buildHref(anyOfFilters, ctx);
      expect(href.startsWith("/dashboard/preview/cases?")).toBe(true);
      const params = hrefParams(href);
      expect(params.get("w")).toBe("widget-99");
      expect(params.get("n")).toBe("WOW P0/P1");
      expect(params.has("_anyOf")).toBe(true);
    });

    it("service_request", () => {
      const href = WIDGET_RESOURCE_CONFIG.service_request.buildHref(anyOfFilters, ctx);
      expect(href.startsWith("/dashboard/preview/service-requests?")).toBe(true);
    });

    it("security_report_analysis", () => {
      const href = WIDGET_RESOURCE_CONFIG.security_report_analysis.buildHref(anyOfFilters, ctx);
      expect(href.startsWith("/dashboard/preview/security-reports?")).toBe(true);
    });

    it("engagement", () => {
      const href = WIDGET_RESOURCE_CONFIG.engagement.buildHref(anyOfFilters, ctx);
      expect(href.startsWith("/dashboard/preview/engagements?")).toBe(true);
    });

    it("a case-family widget with no anyOf still lands on its own list page, unaffected", () => {
      const href = WIDGET_RESOURCE_CONFIG.case.buildHref(
        { filters: [{ field: "state", op: "in", values: ["open"] }] },
        ctx,
      );
      expect(href.startsWith("/cases?")).toBe(true);
    });
  });

  it("each of the four has its own distinct icon from `case` and from each other", () => {
    const icons = [
      WIDGET_RESOURCE_CONFIG.case.icon,
      WIDGET_RESOURCE_CONFIG.service_request.icon,
      WIDGET_RESOURCE_CONFIG.security_report_analysis.icon,
      WIDGET_RESOURCE_CONFIG.announcement.icon,
      WIDGET_RESOURCE_CONFIG.engagement.icon,
    ];
    expect(new Set(icons).size).toBe(icons.length);
  });
});

describe("WIDGET_RESOURCE_CONFIG.case_feedback.buildSearchRequestBody", () => {
  // The dashboard-widget preview page's URL round-trip (parseWidgetPreviewFilters)
  // decodes every query param as a comma-split string array — the shape every
  // other resourceType's filters use, but not case_feedback's own flat scalar
  // contract (dateFrom/dateTo/caseId/rating). A trend-bar or rating-pie slice's
  // click-through arrives here exactly as that parser produces it.
  const build = WIDGET_RESOURCE_CONFIG.case_feedback.buildSearchRequestBody!;

  it("unwraps array-wrapped dateFrom/dateTo/rating back to scalars", () => {
    const body = build({
      filters: { dateFrom: ["2026-08-01"], dateTo: ["2026-08-31"], rating: ["5"] },
      offset: 0,
      limit: 10,
    }) as { filters: Record<string, unknown> };

    expect(body.filters).toEqual({ dateFrom: "2026-08-01", dateTo: "2026-08-31", rating: 5 });
  });

  it("leaves already-scalar filters untouched (a tile-level fetch, no URL round trip)", () => {
    const body = build({
      filters: { dateFrom: "2026-08-01", rating: 5 },
      offset: 0,
      limit: 10,
    }) as { filters: Record<string, unknown> };

    expect(body.filters).toEqual({ dateFrom: "2026-08-01", rating: 5 });
  });
});

describe("WIDGET_RESOURCE_CONFIG.user.buildSearchRequestBody", () => {
  // `/users/search` takes `active` as a boolean; the preview page's URL round
  // trip hands it back as a string array.
  const build = WIDGET_RESOURCE_CONFIG.user.buildSearchRequestBody!;

  it("turns a round-tripped active filter back into a boolean", () => {
    for (const [raw, want] of [[["true"], true], [["false"], false], ["true", true]] as const) {
      const body = build({ filters: { active: raw, roleIds: ["agent"] }, offset: 0, limit: 10 }) as {
        filters: Record<string, unknown>;
      };
      expect(body.filters).toEqual({ active: want, roleIds: ["agent"] });
    }
  });

  it("is otherwise the default body: filters, pagination and sortBy when set", () => {
    expect(build({ filters: { active: true }, offset: 20, limit: 10 })).toEqual({
      filters: { active: true },
      pagination: { offset: 20, limit: 10 },
    });
    expect(build({ filters: {}, offset: 0, limit: 5, sortBy: { field: "name", order: "asc" } })).toEqual({
      filters: {},
      pagination: { offset: 0, limit: 5 },
      sortBy: { field: "name", order: "asc" },
    });
  });
});

describe("WIDGET_RESOURCE_CONFIG.project.buildSearchRequestBody", () => {
  // `POST /projects/search` decodes a flat body and rejects unknown top-level
  // fields, so a `filters` wrapper (even empty) is a 400.
  const build = WIDGET_RESOURCE_CONFIG.project.buildSearchRequestBody!;

  it("spreads filters flat next to pagination, with no `filters` key", () => {
    const body = build({
      filters: { onboardingStatus: ["In-Progress"] },
      offset: 0,
      limit: 1,
    });

    expect(body).toEqual({
      onboardingStatus: ["In-Progress"],
      pagination: { offset: 0, limit: 1 },
    });
    expect(body).not.toHaveProperty("filters");
  });

  it("sends only pagination for empty filters, still with no `filters` key", () => {
    const body = build({ filters: {}, offset: 20, limit: 10 });

    expect(body).toEqual({ pagination: { offset: 20, limit: 10 } });
    expect(body).not.toHaveProperty("filters");
  });

  it("flattens a widget's {field, order} endDate sort to plain sortBy/sortOrder strings", () => {
    const body = build({
      filters: { onboardingStatus: ["In-Progress"] },
      offset: 0,
      limit: 10,
      sortBy: { field: "endDate", order: "desc" },
    });

    expect(body).toEqual({
      onboardingStatus: ["In-Progress"],
      sortBy: "endDate",
      sortOrder: "desc",
      pagination: { offset: 0, limit: 10 },
    });
    expect(body).not.toHaveProperty("filters");
  });

  it("drops a sortBy field the endpoint does not accept, and an invalid order", () => {
    expect(
      build({ filters: {}, offset: 0, limit: 10, sortBy: { field: "name", order: "asc" } }),
    ).toEqual({ pagination: { offset: 0, limit: 10 } });
    expect(
      build({ filters: {}, offset: 0, limit: 10, sortBy: { field: "endDate", order: "up" } }),
    ).toEqual({ sortBy: "endDate", pagination: { offset: 0, limit: 10 } });
  });

  it("unwraps array-wrapped single-valued filters from the preview URL round trip, keeping list filters as arrays", () => {
    const body = build({
      filters: { accountId: ["acc-1"], subRegion: ["APAC"], onboardingStatus: ["In-Progress"] },
      offset: 0,
      limit: 10,
    });

    expect(body).toEqual({
      accountId: "acc-1",
      subRegion: "APAC",
      onboardingStatus: ["In-Progress"],
      pagination: { offset: 0, limit: 10 },
    });
  });

  it("accepts each of the five project sort fields and flattens them to plain strings", () => {
    for (const field of [
      "endDate",
      "goLivePlanDate",
      "goLiveDate",
      "onboardingExpiryDate",
      "productionReadinessCompletionDate",
    ]) {
      expect(build({ filters: {}, offset: 0, limit: 10, sortBy: { field, order: "asc" } })).toEqual({
        sortBy: field,
        sortOrder: "asc",
        pagination: { offset: 0, limit: 10 },
      });
    }
  });

  it("unwraps array-wrapped onboarding date bounds from the preview round trip, keeping closureStates as an array", () => {
    const body = build({
      filters: {
        goLiveDateFrom: ["2026-01-01"],
        goLiveDateTo: ["2026-01-31"],
        productionReadinessCompletionDateFrom: ["2026-02-01"],
        closureStates: ["Open", "Restricted"],
        closureStatus: ["Open"],
      },
      offset: 0,
      limit: 10,
    });

    expect(body).toEqual({
      goLiveDateFrom: "2026-01-01",
      goLiveDateTo: "2026-01-31",
      productionReadinessCompletionDateFrom: "2026-02-01",
      closureStates: ["Open", "Restricted"],
      closureStatus: "Open",
      pagination: { offset: 0, limit: 10 },
    });
  });

  it("never lets a stray filter key override pagination", () => {
    const body = build({ filters: { pagination: { offset: 99, limit: 99 } }, offset: 0, limit: 5 });

    expect(body.pagination).toEqual({ offset: 0, limit: 5 });
  });
});

describe("WIDGET_RESOURCE_CONFIG.project.buildHref", () => {
  // Used to unconditionally return the bare path and ignore `filters`
  // entirely — reported live: clicking a tile like "Active Onboarding"
  // (`query: {onboardingStatus: ["In-Progress"]}`) landed on the plain,
  // unfiltered Projects page with no way to tell which status it meant.
  const buildHref = WIDGET_RESOURCE_CONFIG.project.buildHref;

  it("opens the list (not the preview page) for a region and onboarding owner filter", () => {
    expect(
      buildHref({
        onboardingStatus: ["In-Progress"],
        regions: ["APAC"],
        onboardingOwnerIds: ["11111111-1111-1111-1111-111111111111"],
        onboardingOwnerEmails: ["owner@example.com"],
      }),
    ).toBe(
      "/customers/projects?onboardingStatus=In-Progress&regions=APAC&onboardingOwnerIds=11111111-1111-1111-1111-111111111111&onboardingOwnerEmails=owner%40example.com",
    );
  });

  it("sends a scalar region, or a still-unresolved current user, to the preview page", () => {
    for (const filters of [
      { regions: "APAC" },
      { onboardingOwnerIds: ["__current_user__"] },
      { onboardingOwnerEmails: [42] },
    ]) {
      const href = buildHref(filters as Record<string, unknown>);
      expect(href.startsWith("/customers/projects")).toBe(false);
    }
  });

  it("carries a single onboardingStatus value as a URL query param", () => {
    expect(buildHref({ onboardingStatus: ["In-Progress"] })).toBe(
      "/customers/projects?onboardingStatus=In-Progress",
    );
  });

  it("joins multiple onboardingStatus values with a comma, matching the preview page's own array encoding", () => {
    expect(buildHref({ onboardingStatus: ["In-Progress", "OnHold"] })).toBe(
      "/customers/projects?onboardingStatus=In-Progress%2COnHold",
    );
  });

  it("falls back to the bare path when onboardingStatus is absent or empty", () => {
    expect(buildHref({})).toBe("/customers/projects");
    expect(buildHref({ onboardingStatus: [] })).toBe("/customers/projects");
  });

  it("ignores a malformed (non-string-array) onboardingStatus rather than crashing", () => {
    expect(buildHref({ onboardingStatus: "In-Progress" })).toBe("/customers/projects");
  });

  // The Projects page only reads `onboardingStatus` back out of its URL
  // (see buildSearchRequestBody's comment above for the full set of fields
  // `/projects/search` accepts -- accountId, subRegion, ...). A widget
  // filtering by one of those too would otherwise land this click on every
  // project matching the status, not just the ones the tile's other filter
  // also scoped to -- the same lossy-link bug `incident_task`/`problem`'s
  // own `hasFiltersBeyond` fallback above exists to avoid.
  describe("click-through for the onboarding date and state filters", () => {
    it("carries closureStates and every date range into the list's own URL format", () => {
      const href = buildHref({
        onboardingStatus: ["In-Progress"],
        closureStates: ["Open", "Restricted"],
        onboardingStartDateFrom: "2026-01-01",
        onboardingStartDateTo: "2026-01-31",
        goLivePlanDateFrom: "2026-02-01",
        goLivePlanDateTo: "2026-02-28",
        goLiveDateFrom: "2026-03-01",
        goLiveDateTo: "2026-03-31",
        onboardingExpiryDateFrom: "2026-04-01",
        onboardingExpiryDateTo: "2026-04-30",
        productionReadinessCompletionDateFrom: "2026-05-01",
        productionReadinessCompletionDateTo: "2026-05-31",
        endDateFrom: "2026-06-01",
        endDateTo: "2026-06-30",
      });
      expect(href.startsWith("/customers/projects?")).toBe(true);
      const params = hrefParams(href);
      expect(params.get("onboardingStatus")).toBe("In-Progress");
      expect(params.get("closureStates")).toBe("Open,Restricted");
      expect(params.get("onboardingStartDateFrom")).toBe("2026-01-01");
      expect(params.get("goLivePlanDateTo")).toBe("2026-02-28");
      expect(params.get("goLiveDateFrom")).toBe("2026-03-01");
      expect(params.get("onboardingExpiryDateTo")).toBe("2026-04-30");
      expect(params.get("productionReadinessCompletionDateFrom")).toBe("2026-05-01");
      expect(params.get("endDateTo")).toBe("2026-06-30");
    });

    it("round-trips through the projects list's own URL reader", () => {
      const filters = {
        closureStates: ["Suspended"],
        closureStatus: "Open",
        excludeClosureStates: ["Restricted"],
        goLiveDateFrom: "2026-03-01",
        productionReadinessCompletionDateTo: "2026-05-31",
      };
      const read = readProjectFilters(hrefParams(buildHref(filters)));
      expect(projectFiltersToRequest(read)).toEqual(filters);
    });

    it("sends a widget with an unresolved date placeholder to the preview page rather than a broader list", () => {
      const href = buildHref(
        { goLiveDateFrom: "__daysAgo:30__" },
        { widgetId: "widget-8", displayName: "Recent go-lives" },
      );
      expect(href.startsWith("/dashboard/preview/projects?")).toBe(true);
    });

    it("sends a widget with a state outside the enum to the preview page", () => {
      const href = buildHref({ closureStates: ["Closed"] }, { widgetId: "widget-9", displayName: "x" });
      expect(href.startsWith("/dashboard/preview/projects?")).toBe(true);
    });

    it("still sends a widget with a filter the list cannot read (subRegion) to the preview page", () => {
      const href = buildHref(
        { goLiveDateFrom: "2026-03-01", subRegion: "APAC" },
        { widgetId: "widget-10", displayName: "x" },
      );
      expect(href.startsWith("/dashboard/preview/projects?")).toBe(true);
    });
  });

  it("routes to the widget preview page when a filter beyond onboardingStatus is present", () => {
    const href = buildHref(
      { onboardingStatus: ["In-Progress"], accountId: "acc-1" },
      { widgetId: "widget-7", displayName: "Active Onboarding" },
    );
    expect(href.startsWith("/dashboard/preview/projects?")).toBe(true);
    const params = hrefParams(href);
    expect(params.get("w")).toBe("widget-7");
    expect(params.get("n")).toBe("Active Onboarding");
  });
});

/**
 * `translateCallRequestDashboardFilters`/`callRequestWidgetFiltersToQuery` —
 * the call-requests "View more" landing's own seed/query pair, mirroring
 * `translateCaseDashboardFilters` for the much smaller (4-field, no op
 * choice except caseStates/excludeCaseStates) `/call-requests/search`
 * contract confirmed against `apps/csm-portal/backend/openapi.yaml`'s
 * `SearchAllCallRequestsPayload`.
 */
describe("translateCallRequestDashboardFilters", () => {
  it("passes every field of a widget's flat call-request filters through unchanged", () => {
    const out = translateCallRequestDashboardFilters({
      assignedUserIds: ["11111111-1111-1111-1111-111111111111"],
      states: ["scheduled", "pending_on_wso2"],
      caseStates: ["open", "work_in_progress"],
      excludeCaseStates: ["closed"],
      assignmentTeamIds: ["22222222-2222-2222-2222-222222222222"],
    });

    expect(out).toEqual({
      assignedUserIds: ["11111111-1111-1111-1111-111111111111"],
      states: ["scheduled", "pending_on_wso2"],
      caseStates: ["open", "work_in_progress"],
      excludeCaseStates: ["closed"],
      assignmentTeamIds: ["22222222-2222-2222-2222-222222222222"],
    });
  });

  it("omits a field entirely when its widget value is an empty array, rather than seeding an explicit empty filter", () => {
    const out = translateCallRequestDashboardFilters({
      assignedUserIds: [],
      states: ["scheduled"],
    });

    expect(out).toEqual({ states: ["scheduled"] });
    expect(out.assignedUserIds).toBeUndefined();
  });

  it("returns an empty object for a widget with no call-request filters at all", () => {
    expect(translateCallRequestDashboardFilters({})).toEqual({});
  });

  it("ignores a non-array/non-string value for a field rather than throwing", () => {
    expect(translateCallRequestDashboardFilters({ states: "scheduled" })).toEqual({});
  });
});

describe("callRequestWidgetFiltersToQuery", () => {
  it("omits every empty-array field so an untouched control means 'unfiltered', not 'match nothing'", () => {
    expect(callRequestWidgetFiltersToQuery(DEFAULT_CALL_REQUEST_WIDGET_FILTERS)).toEqual({});
  });

  it("includes only the fields that carry a value", () => {
    const query = callRequestWidgetFiltersToQuery({
      ...DEFAULT_CALL_REQUEST_WIDGET_FILTERS,
      states: ["concluded"],
      excludeCaseStates: ["closed"],
    });

    expect(query).toEqual({ states: ["concluded"], excludeCaseStates: ["closed"] });
  });

  it("round-trips a full filter set through translate -> toQuery unchanged", () => {
    const widgetFilters = {
      assignedUserIds: ["11111111-1111-1111-1111-111111111111"],
      states: ["scheduled"],
      caseStates: ["open"],
      excludeCaseStates: ["closed"],
      assignmentTeamIds: ["22222222-2222-2222-2222-222222222222"],
    };
    const seeded = {
      ...DEFAULT_CALL_REQUEST_WIDGET_FILTERS,
      ...translateCallRequestDashboardFilters(widgetFilters),
    };

    expect(callRequestWidgetFiltersToQuery(seeded)).toEqual(widgetFilters);
  });
});

describe("WIDGET_RESOURCE_CONFIG.plg_organization", () => {
  const config = WIDGET_RESOURCE_CONFIG.plg_organization;
  const build = config.buildSearchRequestBody!;

  it("searches the PLG organisation list and reads its organizations page", () => {
    expect(config.searchEndpoint).toBe("/plg/organizations/search");
    expect(config.itemsKey).toBe("organizations");
  });

  it("sends the filters under `filters`, with the page as offset and limit", () => {
    expect(
      build({ filters: { productCodes: ["IAM"], lifecycleStages: ["TRIAL"] }, offset: 10, limit: 5 }),
    ).toEqual({
      filters: { productCodes: ["IAM"], lifecycleStages: ["TRIAL"] },
      pagination: { offset: 10, limit: 5 },
    });
  });

  it("unwraps single-valued filters and `unowned` from the preview URL round trip, keeping list filters as arrays", () => {
    expect(
      build({
        filters: { query: ["acme"], unowned: ["true"], subscriptionTiers: ["PAID", "TRIAL"] },
        offset: 0,
        limit: 5,
      }).filters,
    ).toEqual({ query: "acme", unowned: true, subscriptionTiers: ["PAID", "TRIAL"] });
    expect(build({ filters: { unowned: false }, offset: 0, limit: 5 }).filters).toEqual({
      unowned: false,
    });
  });

  it("turns `countryUnknown` back into a boolean and keeps `countryNames` a list", () => {
    expect(
      build({ filters: { countryUnknown: ["true"], productCodes: ["IAM"] }, offset: 0, limit: 5 }).filters,
    ).toEqual({ countryUnknown: true, productCodes: ["IAM"] });
    expect(
      build({ filters: { countryNames: ["Sri Lanka", "India"] }, offset: 0, limit: 5 }).filters,
    ).toEqual({ countryNames: ["Sri Lanka", "India"] });
    expect(build({ filters: { countryUnknown: ["maybe"] }, offset: 0, limit: 5 }).filters).toEqual({});
  });

  it("keeps `ownerEmails` a list through View more's URL round trip", () => {
    const ownerEmails = ["bob@example.com", "Alice.Perera@example.com"];
    const href = config.buildHref({ ownerEmails, productCodes: ["IAM"] }, { widgetId: "w", displayName: "W" });
    expect(href.startsWith("/dashboard/preview/plg-organizations?")).toBe(true);
    const { filters } = parseWidgetPreviewFilters(new URLSearchParams(href.split("?")[1]));
    expect(build({ filters, offset: 0, limit: 5 }).filters).toEqual({ ownerEmails, productCodes: ["IAM"] });
    expect(build({ filters: { ownerEmails: ["bob@example.com"] }, offset: 0, limit: 5 }).filters).toEqual({
      ownerEmails: ["bob@example.com"],
    });
  });

  it("unwraps `playbookTask`, turns `playbookUnanswered` back into a boolean and keeps `playbookAnswers` a list", () => {
    expect(
      build({
        filters: { playbookTask: ["ELIGIBILITY_ASSESSMENT_OUTCOME"], playbookUnanswered: ["true"] },
        offset: 0,
        limit: 5,
      }).filters,
    ).toEqual({ playbookTask: "ELIGIBILITY_ASSESSMENT_OUTCOME", playbookUnanswered: true });
    expect(
      build({
        filters: { playbookTask: "ELIGIBILITY_ASSESSMENT_OUTCOME", playbookAnswers: ["MONITOR", "EXCLUDED"] },
        offset: 0,
        limit: 5,
      }).filters,
    ).toEqual({ playbookTask: "ELIGIBILITY_ASSESSMENT_OUTCOME", playbookAnswers: ["MONITOR", "EXCLUDED"] });
    expect(build({ filters: { playbookUnanswered: ["maybe"] }, offset: 0, limit: 5 }).filters).toEqual({});
  });

  it("sends the View more search box's searchQuery as the search's query", () => {
    expect(
      build({ filters: { productCodes: ["IAM"], searchQuery: " acme " }, offset: 0, limit: 5 }).filters,
    ).toEqual({ productCodes: ["IAM"], query: "acme" });
    expect(build({ filters: { searchQuery: "" }, offset: 0, limit: 5 }).filters).toEqual({});
  });

  it("sends a plain registration date as a timestamp that includes the whole day", () => {
    expect(
      build({
        filters: { registeredFrom: ["2026-01-01"], registeredTo: "2026-03-31" },
        offset: 0,
        limit: 5,
      }).filters,
    ).toEqual({ registeredFrom: "2026-01-01T00:00:00Z", registeredTo: "2026-03-31T23:59:59.999999Z" });
  });

  it("passes a registration timestamp through unchanged", () => {
    expect(
      build({ filters: { registeredFrom: "2026-01-01T05:30:00Z" }, offset: 0, limit: 5 }).filters,
    ).toEqual({ registeredFrom: "2026-01-01T05:30:00Z" });
  });

  it("sorts by name or, by default, registration date, with the order beside it", () => {
    expect(
      build({ filters: {}, offset: 0, limit: 5, sortBy: { field: "name", order: "asc" } }),
    ).toMatchObject({ sortBy: "name", sortOrder: "asc" });
    const byDate = build({
      filters: {},
      offset: 0,
      limit: 5,
      sortBy: { field: "registeredOn", order: "desc" },
    });
    expect(byDate).not.toHaveProperty("sortBy");
    expect(byDate.sortOrder).toBe("desc");
    expect(build({ filters: {}, offset: 0, limit: 5 })).toEqual({
      filters: {},
      pagination: { offset: 0, limit: 5 },
    });
  });

  it("opens the Organizations page unfiltered, and the preview page once the widget filters", () => {
    expect(config.buildHref({})).toBe("/plg/organizations");
    const href = config.buildHref(
      { productCodes: ["IAM"] },
      { widgetId: "iam-orgs", displayName: "IAM organisations" },
    );
    expect(href).toBe("/dashboard/preview/plg-organizations?w=iam-orgs&n=IAM+organisations&productCodes=IAM");
  });

  it("labels a row with its name and email, and links it to the organisation's page", () => {
    const item = { id: "org-1", organizationName: "Acme", registeredEmail: "a@acme.test" };
    expect(config.primaryLabel(item)).toBe("Acme");
    expect(config.secondaryLabel?.(item)).toBe("a@acme.test");
    expect(config.detailHref?.(item)).toBe("/plg/organizations/org-1");
    expect(config.detailHref?.({})).toBeUndefined();
  });
});

describe("WIDGET_RESOURCE_CONFIG.plg_registration", () => {
  const config = WIDGET_RESOURCE_CONFIG.plg_registration;
  const build = config.buildSearchRequestBody!;

  it("searches the PLG registration list and reads its registrations page", () => {
    expect(config.searchEndpoint).toBe("/plg/registrations/search");
    expect(config.itemsKey).toBe("registrations");
  });

  it("moves unacknowledgedOnly out of the filters, beside them", () => {
    expect(
      build({ filters: { unacknowledgedOnly: true, productCodes: ["IAM"] }, offset: 0, limit: 5 }),
    ).toEqual({
      unacknowledgedOnly: true,
      filters: { productCodes: ["IAM"] },
      pagination: { offset: 0, limit: 5 },
    });
    expect(build({ filters: { unacknowledgedOnly: ["true"] }, offset: 0, limit: 5 })).toEqual({
      unacknowledgedOnly: true,
      filters: {},
      pagination: { offset: 0, limit: 5 },
    });
    expect(build({ filters: { unacknowledgedOnly: false }, offset: 0, limit: 5 })).toEqual({
      filters: {},
      pagination: { offset: 0, limit: 5 },
    });
  });

  it("cleans its filters the way the organisation search does", () => {
    expect(
      build({
        filters: { searchQuery: "acme", unowned: ["true"], registeredFrom: ["2026-07-01"] },
        offset: 0,
        limit: 5,
      }).filters,
    ).toEqual({ query: "acme", unowned: true, registeredFrom: "2026-07-01T00:00:00Z" });
  });

  it("keeps `ownerEmails` a list through View more's URL round trip", () => {
    const ownerEmails = ["bob@example.com", "alice@example.com"];
    const href = config.buildHref({ ownerEmails, unacknowledgedOnly: true }, { widgetId: "w", displayName: "W" });
    const { filters } = parseWidgetPreviewFilters(new URLSearchParams(href.split("?")[1]));
    expect(build({ filters, offset: 0, limit: 5 })).toEqual({
      unacknowledgedOnly: true,
      filters: { ownerEmails },
      pagination: { offset: 0, limit: 5 },
    });
  });

  it("never sends a sort, which the registration search does not take", () => {
    expect(
      build({ filters: {}, offset: 0, limit: 5, sortBy: { field: "name", order: "asc" } }),
    ).toEqual({ filters: {}, pagination: { offset: 0, limit: 5 } });
  });

  it("opens New Registrations only for exactly the new registrations, and the preview page otherwise", () => {
    expect(config.buildHref({ unacknowledgedOnly: true })).toBe("/plg/new-registrations");
    const ctx = { widgetId: "w", displayName: "W" };
    expect(config.buildHref({ unacknowledgedOnly: true, productCodes: ["IAM"] }, ctx)).toBe(
      "/dashboard/preview/plg-registrations?w=w&n=W&unacknowledgedOnly=true&productCodes=IAM",
    );
    // The page opens on its "new only" view, so all registrations go to the preview.
    expect(config.buildHref({}, ctx)).toBe("/dashboard/preview/plg-registrations?w=w&n=W");
  });

  it("labels a row with its organisation and product, and links it to that product's tab", () => {
    const item = {
      orgPlatformId: "op-1",
      organizationId: "org-1",
      organizationName: "Acme",
      product: { id: "p-1", code: "IAM", name: "Identity" },
    };
    expect(config.primaryLabel(item)).toBe("Acme");
    expect(config.secondaryLabel?.(item)).toBe("Identity");
    expect(config.detailHref?.(item)).toBe("/plg/organizations/org-1/IAM");
    expect(config.detailHref?.({ organizationId: "org-1" })).toBe("/plg/organizations/org-1");
    expect(config.detailHref?.({})).toBeUndefined();
  });
});

describe("WIDGET_RESOURCE_CONFIG.product_discussion", () => {
  const config = WIDGET_RESOURCE_CONFIG.product_discussion;
  const build = config.buildSearchRequestBody!;

  it("searches the product discussion list, which has no aggregate route", () => {
    expect(config.searchEndpoint).toBe("/product-work-items/search");
    expect(config.itemsKey).toBe("items");
    expect(config.groupByEndpoint).toBeUndefined();
    expect(config.previewSlug).toBe("product-discussions");
  });

  it("sends {filters, pagination} with only the filters the search knows", () => {
    expect(
      build({
        filters: { boardStatuses: ["WAITING_ON_CS"], mine: true, sort: "pausedSince", states: ["open"] },
        offset: 10,
        limit: 5,
      }),
    ).toEqual({
      filters: { boardStatuses: ["WAITING_ON_CS"], mine: true, sort: "pausedSince" },
      pagination: { limit: 5, offset: 10 },
    });
  });

  it("reads filters back from View more's URL round trip, and sends no sortBy", () => {
    const href = config.buildHref(
      { boardStatuses: ["WAITING_ON_CS", "REOPENED"], sort: "slaPercentage" },
      { widgetId: "w", displayName: "W" },
    );
    const { filters } = parseWidgetPreviewFilters(new URLSearchParams(href.split("?")[1]));
    expect(
      build({ filters, offset: 0, limit: 5, sortBy: { field: "name", order: "asc" } }),
    ).toEqual({
      filters: { boardStatuses: ["WAITING_ON_CS", "REOPENED"], sort: "slaPercentage" },
      pagination: { limit: 5, offset: 0 },
    });
    expect(build({ filters: { mine: ["true"] }, offset: 0, limit: 5 }).filters).toEqual({ mine: true });
    expect(build({ filters: {}, offset: 0, limit: 5 })).toEqual({
      filters: {},
      pagination: { limit: 5, offset: 0 },
    });
  });

  it("forwards every filter the search accepts and drops the rest", () => {
    const all = {
      caseId: "c-1",
      githubState: "OPEN",
      boardStatuses: ["OPEN", "REOPENED"],
      owner: "wso2",
      repository: "product-is",
      unmatched: true,
      query: "login",
      mine: false,
      sort: "created",
    };
    expect(build({ filters: { ...all, states: ["x"], bogus: 1 }, offset: 0, limit: 5 }).filters).toEqual(all);
  });

  it.each([
    ["caseId", ["c-1"], "c-1"],
    ["githubState", ["CLOSED"], "CLOSED"],
    ["owner", ["wso2"], "wso2"],
    ["repository", ["product-is"], "product-is"],
    ["sort", ["pausedSince"], "pausedSince"],
    ["query", ["a", " b"], "a, b"],
  ])("unwraps %s from the URL round trip", (key, wire, expected) => {
    expect(build({ filters: { [key]: wire }, offset: 0, limit: 5 }).filters).toEqual({ [key]: expected });
  });

  it("reads unmatched and mine back as booleans, and ignores junk", () => {
    expect(build({ filters: { unmatched: ["true"], mine: "false" }, offset: 0, limit: 5 }).filters).toEqual({
      unmatched: true,
      mine: false,
    });
    expect(build({ filters: { unmatched: "maybe", owner: "", boardStatuses: [] }, offset: 0, limit: 5 }).filters).toEqual({});
  });

  it("turns the preview page's searchQuery into query", () => {
    expect(build({ filters: { searchQuery: " token " }, offset: 0, limit: 5 }).filters).toEqual({ query: "token" });
  });

  it("opens the preview page, there being no product discussion list page", () => {
    expect(config.buildHref({ boardStatuses: ["OPEN"] }, { widgetId: "w", displayName: "W" })).toContain(
      "/dashboard/preview/product-discussions",
    );
  });

  it("labels a row and links it to its case when it has one", () => {
    const item = {
      id: "wi-1",
      number: "PD0000001",
      title: "Login fails",
      github: { owner: "wso2", repository: "product-is", issueNumber: 12 },
      case: { id: "case-9", number: "CS0001" },
    };
    expect(config.primaryLabel(item)).toBe("PD0000001 Login fails");
    expect(config.secondaryLabel?.(item)).toBe("wso2/product-is#12");
    expect(config.detailHref?.(item)).toBe("/cases/case-9");
    expect(config.detailHref?.({ ...item, case: null })).toBeUndefined();
  });
});
