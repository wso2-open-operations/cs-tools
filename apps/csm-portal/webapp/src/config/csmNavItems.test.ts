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

import { afterEach, describe, expect, it } from "vitest";
import {
  CSM_NAV_ITEMS,
  flattenNavNodes,
  navNodeById,
  navNodeForPath,
  navNodeHref,
  navNodeMatchForPath,
  navNodePath,
  navNodeRoutes,
  navSectionForPath,
  navTabForSearch,
  navViewForSearch,
  withSubTabs,
} from "@config/csmNavItems";
import {
  enabledNavChildren,
  isFeatureVisible,
  resetFeatureStatesForTests,
  visibleNavSections,
} from "@config/featureFlags";
import { getPortalAccess } from "@context/current-user/portalAccess";

describe("nav tree invariants", () => {
  it("gives every node a unique id", () => {
    const ids = flattenNavNodes().map((node) => node.id);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it("prefixes every tab id with its section id", () => {
    for (const section of CSM_NAV_ITEMS) {
      for (const child of section.children ?? []) {
        expect(child.id.startsWith(`${section.id}.`)).toBe(true);
      }
    }
  });

  it("keeps a query-param tab from claiming its section's landing route", () => {
    const incidents = navNodeById("operations.incidents");
    expect(navNodeRoutes(incidents!)).toEqual(["/operations/incidents", "/operations/incident-tasks"]);
    expect(navNodePath(incidents!)).toBe("/operations");
  });
});

describe("top-level nav order", () => {
  const ids = CSM_NAV_ITEMS.map((section) => section.id);
  const below = (upper: string, lower: string): void => {
    expect(ids.indexOf(lower)).toBe(ids.indexOf(upper) + 1);
  };

  it("puts Allocations directly below Engagements, and Announcements directly below Allocations", () => {
    below("engagements", "allocations");
    below("allocations", "announcements");
  });

  it("puts Customers directly below Security Center, and Knowledge directly below Customers", () => {
    below("security-center", "customers");
    below("customers", "kb-articles");
  });

  it("puts Team Schedule directly below Time cards", () => {
    below("time-cards", "team-schedule");
  });

  it("puts Skills directly below Team Schedule", () => {
    below("team-schedule", "skills");
  });

  it("keeps the remaining sections in their existing relative order", () => {
    expect(ids).toEqual([
      "dashboard",
      "support",
      "operations",
      "engagements",
      "allocations",
      "announcements",
      "approvals",
      "security-center",
      "customers",
      "kb-articles",
      "plg",
      "wso2-cloud",
      "updates",
      "time-cards",
      "team-schedule",
      "skills",
      "tools",
      "customer-health",
      "usage-metrics",
      "admin",
      "help",
    ]);
  });
});

describe("Tools", () => {
  it("is a top-level section with no access requirement, just above Customer Health", () => {
    const tools = navNodeById("tools");
    expect(tools).toMatchObject({ label: "Tools", href: "/tools" });
    expect(tools?.requires).toBeUndefined();
    const ids = CSM_NAV_ITEMS.map((section) => section.id);
    expect(ids.indexOf("customer-health")).toBe(ids.indexOf("tools") + 1);
  });
});

describe("product catalogue in Settings", () => {
  it("is not a top-level section any more", () => {
    expect(CSM_NAV_ITEMS.map((section) => section.id)).not.toContain("products");
  });

  it("is the last Settings tab, after the existing ones (ids unchanged)", () => {
    expect(navNodeById("admin")?.children?.map((tab) => tab.id)).toEqual([
      "admin.user-management",
      "admin.dashboards",
      "admin.banners",
      "admin.sla-engine",
      "admin.audit-log",
      "admin.internal-accounts",
      "admin.product-catalog",
    ]);
  });

  it("has the Products, Services, Apps and Release lines tabs", () => {
    expect(navNodeById("admin.product-catalog")?.children?.map((tab) => [tab.id, tab.label])).toEqual([
      ["admin.product-catalog.products", "Products"],
      ["admin.product-catalog.services", "Services"],
      ["admin.product-catalog.apps", "Apps"],
      ["admin.product-catalog.release-lines", "Release Lines"],
    ]);
  });

  it("is shown, with its help topic, to catalogue managers only", () => {
    expect(navNodeById("admin.product-catalog")?.requires).toBe("canManageProductCatalog");
    expect(navNodeById("help.products")?.requires).toBe("canManageProductCatalog");
    const sees = (roles: string[]): boolean => getPortalAccess(roles).canManageProductCatalog;
    expect(sees(["cs_engineer"])).toBe(false);
    expect(sees(["cs_engineer", "product_catalog_manager"])).toBe(true);
    expect(sees(["admin"])).toBe(true);
  });

  it("shows Settings, with the catalogue as its only tab, to a manager who is not a CS engineer", () => {
    const access = getPortalAccess(["viewer", "product_catalog_manager"]);
    expect(visibleNavSections(access).map((section) => section.id)).toContain("admin");
    const settings = navNodeById("admin");
    expect(settings && enabledNavChildren(settings, access).map((tab) => tab.id)).toEqual(["admin.product-catalog"]);
    expect(isFeatureVisible("admin.user-management", access)).toBe(false);
    expect(isFeatureVisible("admin.user-management.users", access)).toBe(false);
    expect(isFeatureVisible("admin.dashboards", access)).toBe(false);
  });

  it("keeps Settings' other tabs, and hides the catalogue, for a CS engineer who is not a manager", () => {
    const access = getPortalAccess(["cs_engineer"]);
    expect(visibleNavSections(access).map((section) => section.id)).toContain("admin");
    expect(isFeatureVisible("admin.user-management", access)).toBe(true);
    expect(isFeatureVisible("admin.product-catalog", access)).toBe(false);
  });

  it("hides Settings from staff who hold neither role", () => {
    const access = getPortalAccess(["viewer", "escalator"]);
    expect(visibleNavSections(access).map((section) => section.id)).not.toContain("admin");
  });

  it("resolves each tab's route, and the catalogue's own path to it", () => {
    expect(navNodeMatchForPath("/admin/product-catalog/release-lines")).toMatchObject({
      node: { id: "admin.product-catalog.release-lines" },
    });
    expect(navNodeMatchForPath("/admin/product-catalog")).toMatchObject({
      node: { id: "admin.product-catalog" },
    });
  });
});

describe("Updates vs Time cards gating", () => {
  it("gates Updates (nav and help) on canViewUpdates", () => {
    expect(navNodeById("updates")?.requires).toBe("canViewUpdates");
    expect(navNodeById("help.updates")?.requires).toBe("canViewUpdates");
  });

  it("keeps Time cards (nav and help) on canUseTimeCardsAndUpdates", () => {
    expect(navNodeById("time-cards")?.requires).toBe("canUseTimeCardsAndUpdates");
    expect(navNodeById("help.time-cards")?.requires).toBe("canUseTimeCardsAndUpdates");
  });

  it("shows a viewer Updates but not Time cards, and leaves other roles unchanged", () => {
    const visible = (roles: string[], id: string): boolean => {
      const key = navNodeById(id)?.requires;
      return key ? getPortalAccess(roles)[key] : true;
    };
    expect(visible(["viewer"], "updates")).toBe(true);
    expect(visible(["viewer"], "help.updates")).toBe(true);
    expect(visible(["viewer"], "time-cards")).toBe(false);
    expect(visible(["viewer"], "help.time-cards")).toBe(false);
    for (const role of ["cs_engineer", "admin", "timecard_approver"]) {
      expect(visible([role], "updates")).toBe(true);
      expect(visible([role], "time-cards")).toBe(true);
    }
    expect(visible(["escalator"], "updates")).toBe(false);
  });
});

describe("help section", () => {
  it("sits immediately after Settings in the top-level nav order", () => {
    const ids = CSM_NAV_ITEMS.map((section) => section.id);
    const adminIndex = ids.indexOf("admin");
    expect(ids[adminIndex + 1]).toBe("help");
  });

  it("gives every topic an in-page anchor href on the single /help route", () => {
    const help = navNodeById("help");
    for (const topic of help?.children ?? []) {
      expect(topic.href.startsWith("/help#")).toBe(true);
      expect(topic.id.startsWith("help.")).toBe(true);
    }
  });

  it("resolves the whole /help route (and any of its topic anchors) to the help section, not a topic", () => {
    expect(navNodeMatchForPath("/help")).toMatchObject({
      node: { id: "help" },
      prefix: "/help",
    });
    // A topic anchor's own pathname is "/help" too — it must not out-compete
    // the section for that prefix (see navNodeRoutes's anchor-href handling).
    expect(navNodeRoutes(navNodeById("help.operations")!)).toEqual([]);
  });
});

describe("navNodeMatchForPath", () => {
  it("prefers the most specific node and reports the matched prefix", () => {
    expect(navNodeMatchForPath("/operations/incidents/INC0001")).toMatchObject({
      node: { id: "operations.incidents" },
      prefix: "/operations/incidents",
    });
  });

  it("falls back to the section for its own landing route", () => {
    expect(navNodeMatchForPath("/operations")).toMatchObject({
      node: { id: "operations" },
      prefix: "/operations",
    });
  });

  it("matches a route-backed tab on its own path", () => {
    expect(navNodeMatchForPath("/customers/accounts")).toMatchObject({
      node: { id: "customers.accounts" },
      prefix: "/customers/accounts",
    });
  });

  it("nests Alerts under Incidents as a sub-tab of Operations", () => {
    const alerts = navNodeById("operations.incidents.alerts")!;
    expect(navNodeById("operations.incidents")!.children).toContain(alerts);
    expect(navNodeById("operations")!.children).not.toContain(alerts);
    expect(navNodeHref(alerts)).toBe("/operations/alerts");
    expect(navNodeMatchForPath("/operations/alerts/ALT000000042")).toMatchObject({
      node: { id: "operations.incidents.alerts" },
      prefix: "/operations/alerts",
    });
    // Incidents keeps its own pages.
    expect(navNodeForPath("/operations/incidents/INC0001")?.id).toBe("operations.incidents");
    expect(navTabForSearch(navNodeById("operations")!, "?tab=alerts")).toBe(alerts);
    expect(withSubTabs(navNodeById("operations")!.children!).map((n) => n.id)).toEqual(
      expect.arrayContaining(["operations.incidents", "operations.incidents.alerts"]),
    );
    const ids = withSubTabs(navNodeById("operations")!.children!).map((n) => n.id);
    expect(ids.indexOf("operations.incidents.alerts")).toBe(ids.indexOf("operations.incidents") + 1);
  });

  it("puts standard changes under Change requests, not in a tab of their own", () => {
    // Standard changes are templated change requests: their catalogue and
    // proposals are sub-views of the Change requests tab, and the template and
    // proposal pages highlight it.
    expect(navNodeById("operations.standard-changes")).toBeUndefined();
    expect(
      navNodeById("operations")!.children!.map((child) => child.label),
    ).not.toContain("Standard changes");
    const changeRequests = navNodeById("operations.change-requests")!;
    expect(navNodeRoutes(changeRequests)).toEqual([
      "/operations/change-requests",
      "/operations/standard-changes",
      "/operations/standard-change-proposals",
    ]);
    // Its own destination is still the change request list.
    expect(navNodeHref(changeRequests)).toBe("/operations/change-requests");
    expect(navNodeMatchForPath("/operations/standard-changes/tpl-1")).toMatchObject({
      node: { id: "operations.change-requests" },
      prefix: "/operations/standard-changes",
    });
    expect(navNodeMatchForPath("/operations/standard-change-proposals/scp-1")).toMatchObject({
      node: { id: "operations.change-requests" },
      prefix: "/operations/standard-change-proposals",
    });
    expect(navNodeMatchForPath("/operations/change-requests/chg-1")?.node.id).toBe(
      "operations.change-requests",
    );
  });

  it("does not match a path that merely shares a prefix string", () => {
    expect(navNodeMatchForPath("/operations-archive")).toBeUndefined();
  });

  it("matches case-insensitively and reports the canonical prefix", () => {
    expect(navNodeMatchForPath("/OPERATIONS/Incidents/INC0001")).toMatchObject({
      node: { id: "operations.incidents" },
      prefix: "/operations/incidents",
    });
    expect(navNodeForPath("/Operations/INCIDENTS")?.id).toBe(
      "operations.incidents",
    );
  });

  it("ignores the case of a dynamic segment and leaves it untouched", () => {
    const upper = "/operations/incidents/INC0001";
    const lower = "/operations/incidents/inc0001";
    expect(navNodeMatchForPath(upper)?.node.id).toBe("operations.incidents");
    expect(navNodeMatchForPath(lower)?.node.id).toBe("operations.incidents");
    expect(upper).toBe("/operations/incidents/INC0001");
  });

  it("keeps the segment boundary for a differently-cased lookalike", () => {
    expect(navNodeMatchForPath("/OPERATIONS-archive")).toBeUndefined();
    expect(navNodeMatchForPath("/OPERATIONS-archive/x")).toBeUndefined();
  });

  it("returns undefined for an unknown route", () => {
    expect(navNodeMatchForPath("/nothing-here")).toBeUndefined();
  });

  it("prefers a child over its parent on an equal-length prefix tie (plg's href aliases plg.overview's)", () => {
    expect(navNodeMatchForPath("/plg/overview")).toMatchObject({
      node: { id: "plg.overview" },
      prefix: "/plg/overview",
    });
  });
});

describe("navViewForSearch", () => {
  const changeRequests = navNodeById("operations.change-requests")!;

  it("names Standard changes inside Change requests, and its proposals inside it", () => {
    expect(navViewForSearch(changeRequests, "?view=standard")).toEqual({
      params: [["view", "standard"]],
      label: "Standard changes",
      ignoreParamPrefix: "cr",
    });
    expect(navViewForSearch(changeRequests, "?view=standard&show=proposals&scope=awaiting")).toEqual({
      params: [
        ["view", "standard"],
        ["show", "proposals"],
      ],
      label: "Standard change proposals",
      ignoreParamPrefix: "cr",
    });
  });

  it("is not changed by the list's own cr* filters kept in the URL", () => {
    expect(navViewForSearch(changeRequests, "?view=standard&crQ=gateway&crStates=new")).toEqual(
      navViewForSearch(changeRequests, "?view=standard"),
    );
  });

  it("still names the two old sub-view values, which land in the same places", () => {
    expect(navViewForSearch(changeRequests, "?view=catalogue")?.label).toBe("Standard changes");
    expect(navViewForSearch(changeRequests, "?crQ=x&view=proposals")?.label).toBe(
      "Standard change proposals",
    );
  });

  it("is the outer place when the inner parameter is absent, unknown, or under another value", () => {
    expect(navViewForSearch(changeRequests, "?view=standard&show=nonsense")).toEqual({
      params: [["view", "standard"]],
      label: "Standard changes",
      ignoreParamPrefix: "cr",
    });
    // `show` narrows only Standard changes, not the old catalogue value.
    expect(navViewForSearch(changeRequests, "?view=catalogue&show=proposals")).toEqual({
      params: [["view", "catalogue"]],
      label: "Standard changes",
      ignoreParamPrefix: "cr",
    });
  });

  it("is undefined without the parameter, for a value it does not name, and on a node with no views", () => {
    expect(navViewForSearch(changeRequests, "")).toBeUndefined();
    expect(navViewForSearch(changeRequests, "?show=proposals")).toBeUndefined();
    expect(navViewForSearch(changeRequests, "?view=nonsense")).toBeUndefined();
    expect(navViewForSearch(changeRequests, "?view=toString")).toBeUndefined();
    expect(navViewForSearch(navNodeById("operations.incidents")!, "?view=standard")).toBeUndefined();
  });
});

describe("navSectionForPath", () => {
  it("resolves a tab's deep link up to its owning section", () => {
    expect(navSectionForPath("/operations/incidents/INC0001")?.id).toBe(
      "operations",
    );
    expect(navSectionForPath("/customers/accounts/abc")?.id).toBe("customers");
  });

  it("resolves a mixed-case path to its section", () => {
    expect(navSectionForPath("/OPERATIONS/Incidents/INC0001")?.id).toBe(
      "operations",
    );
    expect(navSectionForPath("/Customers/ACCOUNTS/acct-1")?.id).toBe(
      "customers",
    );
  });
});

describe("rendersOwnWipPage", () => {
  it("is set exactly on the admin tabs that route to their own placeholder", () => {
    const flagged = flattenNavNodes()
      .filter((node) => node.rendersOwnWipPage)
      .map((node) => node.id);
    expect(flagged).toEqual(["admin.user-management.permissions"]);
  });
});

describe("Product discussions lead dashboard", () => {
  it("is a Dashboards tab at /dashboard/product-discussions, for the lead capability only", () => {
    const node = navNodeById("dashboard.product-discussions");
    expect(node).toMatchObject({
      label: "Product discussions",
      href: "/dashboard/product-discussions",
      requires: "canViewProductDiscussionDashboard",
    });
    expect(navNodeById("dashboard")?.children?.map((tab) => tab.id)).toEqual([
      "dashboard.system",
      "dashboard.my",
      "dashboard.shared",
      "dashboard.product-discussions",
    ]);
  });

  it("resolves its own path to the tab, not to a system dashboard", () => {
    expect(navNodeMatchForPath("/dashboard/product-discussions")).toMatchObject({
      node: { id: "dashboard.product-discussions" },
    });
  });

  afterEach(() => {
    window.config = { ...window.config, CSM_GIT_INTERNALS_ENABLED: undefined } as Window["config"];
    resetFeatureStatesForTests();
  });

  it("is hidden for everyone while git internals is off (the default)", () => {
    resetFeatureStatesForTests();
    expect(isFeatureVisible("dashboard.product-discussions", getPortalAccess(["admin"]))).toBe(false);
  });

  it("is visible to cs_lead and admin, not to cs_engineer or viewer, when git internals is on", () => {
    window.config = { ...window.config, CSM_GIT_INTERNALS_ENABLED: true } as Window["config"];
    resetFeatureStatesForTests();
    const sees = (roles: string[]): boolean =>
      isFeatureVisible("dashboard.product-discussions", getPortalAccess(roles));
    expect(sees(["cs_lead"])).toBe(true);
    expect(sees(["cs_engineer", "cs_lead"])).toBe(true);
    expect(sees(["admin"])).toBe(true);
    expect(sees(["cs_engineer"])).toBe(false);
    expect(sees(["viewer"])).toBe(false);
    expect(sees([])).toBe(false);
  });
});
