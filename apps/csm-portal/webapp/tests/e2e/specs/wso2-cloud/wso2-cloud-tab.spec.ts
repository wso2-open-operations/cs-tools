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

// The WSO2 Cloud tab in a real browser, against a mocked backend
// (utils/fakeWso2CloudApi.ts, which answers with the tab's own Vitest fake), so
// nothing reaches WSO2 Cloud, Salesforce or a database. Covers what the page
// tests cannot: real routing, the browser's own fetches (CORS, the 429's
// Retry-After) and moving between the tab's pages.
import { test, expect, withRole } from "../../fixtures/test";
import {
  FAKE_ORGS,
  FAKE_REQUESTER,
  FAKE_REQUESTS,
  installFakeWso2CloudApi,
  overDirectoryLimit,
  type FakeCloudBackendLike,
} from "../../utils/fakeWso2CloudApi";

withRole(test, "approver");

let fake: FakeCloudBackendLike;
test.beforeEach(async ({ page }) => {
  fake = await installFakeWso2CloudApi(page);
});

const searchBox = (page: import("@playwright/test").Page) => page.getByRole("textbox", { name: "Find an organization" });

test.describe("WSO2 Cloud: find an organization (mocked backend)", () => {
  test("the page starts empty and says what it can search by", async ({ page }) => {
    await page.goto("/wso2-cloud/organizations");
    await expect(page.getByRole("heading", { name: "Organizations" })).toBeVisible();
    await expect(page.getByText("Enter an organization's exact handle or ID to find it.")).toBeVisible();
    await expect(page.getByText(/does not offer search by part of a handle, name or email/)).toBeVisible();
  });

  test("an email is refused in the page, before anything is sent", async ({ page }) => {
    await page.goto("/wso2-cloud/organizations");
    await searchBox(page).fill("jane@acme.com");
    await page.getByRole("button", { name: "Search" }).click();
    await expect(page.getByText("WSO2 Cloud cannot find an organization by email. Enter its handle or ID.")).toBeVisible();
    expect(fake.handleLookups).toEqual([]);
  });

  test("an exact handle, in any case, opens the organization", async ({ page }) => {
    await page.goto("/wso2-cloud/organizations");
    await searchBox(page).fill("  ACME ");
    await page.getByRole("button", { name: "Search" }).click();
    await expect(page).toHaveURL(new RegExp(`/wso2-cloud/organizations/${FAKE_ORGS.acme.id}$`));
    await expect(page.getByText(FAKE_ORGS.acme.name).first()).toBeVisible();
    expect(fake.handleLookups).toEqual(["acme"]);
  });

  test("a handle nobody has says so", async ({ page }) => {
    await page.goto("/wso2-cloud/organizations");
    await searchBox(page).fill("nobody-here");
    await page.getByRole("button", { name: "Search" }).click();
    await expect(page.getByText('No WSO2 Cloud organization has the handle "nobody-here".')).toBeVisible();
  });

  test("over the per-user lookup limit, the page shows when to try again", async ({ page }) => {
    await overDirectoryLimit(page, 12);
    await page.goto("/wso2-cloud/organizations");
    await searchBox(page).fill("acme");
    await page.getByRole("button", { name: "Search" }).click();
    await expect(page.getByText(/Try again in 12 seconds\./)).toBeVisible();
    // The handle stays out of the URL (it is kept in the history entry's state).
    await expect(page).toHaveURL(/\/wso2-cloud\/organizations$/);
  });
});

test.describe("WSO2 Cloud: monthly active users (mocked backend)", () => {
  // Months relative to today (UTC), as the nightly job stores them.
  const monthKey = (monthsAgo: number): string => {
    const d = new Date();
    const m = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() - monthsAgo, 1));
    return `${m.getUTCFullYear()}-${String(m.getUTCMonth() + 1).padStart(2, "0")}`;
  };
  const monthName = (key: string): string =>
    new Date(`${key}-01T00:00:00Z`).toLocaleDateString("en-US", { month: "long", timeZone: "UTC" });

  test("the org page shows this month so far, last month and a table of months", async ({ page }) => {
    const computedAt = new Date().toISOString();
    fake.mau[FAKE_ORGS.acme.id] = [
      { month: monthKey(0), activeUsers: 12, computedAt },
      { month: monthKey(1), activeUsers: 1250, computedAt },
      { month: monthKey(2), activeUsers: 0, computedAt },
    ];
    await page.goto(`/wso2-cloud/organizations/${FAKE_ORGS.acme.id}`);
    await expect(page.getByText(`12 this month so far, 1,250 in ${monthName(monthKey(1))}`)).toBeVisible();

    const table = page.getByRole("table", { name: "Monthly active users by month" });
    await expect(table).toBeVisible();
    await expect(table.getByRole("row")).toHaveCount(4); // header + three months
    await expect(table.getByText("(so far)")).toHaveCount(1);
    await expect(table.getByRole("cell", { name: "1,250" })).toBeVisible();
    await expect(table.getByRole("cell", { name: "0", exact: true })).toBeVisible();
  });

  test("an org with no counted month says so", async ({ page }) => {
    await page.goto(`/wso2-cloud/organizations/${FAKE_ORGS.acme.id}`);
    await expect(page.getByText("No MAU recorded yet.").first()).toBeVisible();
  });
});

test.describe("WSO2 Cloud: approving a request (mocked backend)", () => {
  test("someone else's pending upgrade can be approved", async ({ page }) => {
    await page.goto(`/wso2-cloud/requests/${FAKE_REQUESTS.pendingUpgrade}`);
    await page.getByRole("button", { name: "Approve" }).click();
    // Approving applies the change at once, so a dialog restates it first.
    await page.getByRole("dialog").getByRole("button", { name: "Approve request" }).click();
    await expect(page.getByText("Approved", { exact: true }).first()).toBeVisible();
    await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);
  });

  test("the person who raised a request cannot approve it, and it stays pending", async ({ page }) => {
    // The backend decides who the caller is; here it is the request's own requester.
    fake.me = FAKE_REQUESTER;
    await page.goto(`/wso2-cloud/requests/${FAKE_REQUESTS.pendingUpgrade}`);
    await page.getByRole("button", { name: "Approve" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Approve request" }).click();
    await expect(page.getByText("You cannot approve a request you raised.")).toBeVisible();
    await expect(page.getByText("Pending", { exact: true }).first()).toBeVisible();
  });
});

test.describe("WSO2 Cloud: AI credits (mocked backend)", () => {
  test("the page shows the month's totals and each organization's usage", async ({ page }) => {
    await page.goto("/wso2-cloud/ai-credits");
    await expect(page.getByRole("heading", { name: "AI credits" })).toBeVisible();
    await expect(page.getByText("Organizations that used the agent")).toBeVisible();
    await expect(page.getByText("Blue Harbor")).toBeVisible();
  });

  test("a handle is read only when its row's Show is clicked", async ({ page }) => {
    fake.directory["org-northwind"] = "northwind";
    const orgReads: string[] = [];
    page.on("request", (r) => {
      if (/\/wso2-cloud\/organizations\/[^/]+(\?|$)/.test(new URL(r.url()).pathname + new URL(r.url()).search) && r.method() === "GET") {
        orgReads.push(r.url());
      }
    });
    await page.goto("/wso2-cloud/ai-credits");
    const row = page.getByRole("row").filter({ hasText: "org-northwind" });
    await expect(row.getByRole("button", { name: "Show the handle of org-northwind" })).toBeVisible();
    expect(orgReads).toEqual([]);
    await row.getByRole("button", { name: "Show the handle of org-northwind" }).click();
    await expect(row.getByText("northwind", { exact: true })).toBeVisible();
    expect(orgReads).toHaveLength(1);
  });
});
