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
import "@testing-library/jest-dom/vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import type { JSX } from "react";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  DIRECTORY_DOWN,
  fakeCloudBackend,
  ORGS,
  SF_ACTIVE,
  SF_LAPSED,
} from "@features/csm-wso2-cloud/test/fakeCloudRequestsBackend";
import { monthLabel, monthName, previousMonthKey, utcMonthKey } from "@features/csm-wso2-cloud/utils/mau";
import CloudOrganizationDetailPage from "./CloudOrganizationDetailPage";

vi.mock("@api/backend/client", async () => {
  const { fakeCloudBackend } = await import("@features/csm-wso2-cloud/test/fakeCloudRequestsBackend");
  return { useBackendApi: () => fakeCloudBackend.api };
});

/** An organisation WSO2 Cloud's (fake) Directory API knows. */
const ORG_ID = ORGS.acme.id;

/** Stands in for the upgrade page: shows the kind the Upgrade button passed. */
function UpgradeProbe(): JSX.Element {
  const state = useLocation().state as { upgradeKind?: string } | undefined;
  return <p>upgrade kind {state?.upgradeKind ?? "none"}</p>;
}

function renderPage(id: string = ORG_ID) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/wso2-cloud/organizations/${id}`]}>
        <Routes>
          <Route path="/wso2-cloud/organizations/:organizationId" element={<CloudOrganizationDetailPage />} />
          <Route path="/wso2-cloud/organizations/:organizationId/upgrade" element={<UpgradeProbe />} />
          <Route path="/wso2-cloud/organizations" element={<p>organizations list</p>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function pressUpgrade() {
  fireEvent.click(await screen.findByRole("button", { name: "Upgrade" }));
}

describe("CloudOrganizationDetailPage: the Upgrade button checks the subscription", () => {
  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  it("opens a customer upgrade for an organisation under an account with an active subscription", async () => {
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "us" };
    renderPage();
    await pressUpgrade();
    expect(await screen.findByText("upgrade kind customer")).toBeInTheDocument();
  });

  it("opens an internal upgrade when the account has no active subscription", async () => {
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_LAPSED.id, region: "us" };
    renderPage();
    await pressUpgrade();
    expect(await screen.findByText("upgrade kind internal")).toBeInTheDocument();
  });

  it("opens an internal upgrade when the organisation has no Salesforce record", async () => {
    renderPage();
    await pressUpgrade();
    expect(await screen.findByText("upgrade kind internal")).toBeInTheDocument();
  });

  it("opens nothing when the user goes Back while the check is still running", async () => {
    let release!: () => void;
    fakeCloudBackend.organizationSalesforceGate = new Promise<void>((resolve) => {
      release = resolve;
    });
    renderPage();
    await pressUpgrade();
    expect(await screen.findByRole("button", { name: "Checking…" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(await screen.findByText("organizations list")).toBeInTheDocument();
    await act(async () => {
      release();
      await Promise.resolve();
    });
    expect(screen.getByText("organizations list")).toBeInTheDocument();
    expect(screen.queryByText(/^upgrade kind/)).not.toBeInTheDocument();
  });

  it("opens an internal upgrade when Salesforce is not connected", async () => {
    fakeCloudBackend.salesforceConnected = false;
    renderPage();
    await pressUpgrade();
    expect(await screen.findByText("upgrade kind internal")).toBeInTheDocument();
  });
});

describe("CloudOrganizationDetailPage: what WSO2 Cloud gives", () => {
  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  it("shows the organisation from the Directory API, its plans from billing, and marks what WSO2 Cloud does not give yet", async () => {
    renderPage(ORGS.globex.id);

    expect(await screen.findByRole("heading", { name: "Globex" })).toBeInTheDocument();
    expect(screen.getByText("Globex Corporation")).toBeInTheDocument();
    expect(screen.getByText("EU")).toBeInTheDocument();
    expect(await screen.findByText(/identity: /)).toBeInTheDocument();
    // Owner, Created and four of the limits the Ops portal showed; monthly active users come from Moesif.
    expect(screen.getAllByText("Not available from WSO2 Cloud yet")).toHaveLength(6);
  });

  it("says when no region knows the organisation", async () => {
    renderPage("11111111-2222-4333-8444-555555555555");
    expect(await screen.findByText("Organization not found")).toBeInTheDocument();
  });

  it("says when the Directory API cannot be reached, rather than that the organisation is missing", async () => {
    fakeCloudBackend.directoryDown = true;
    renderPage();
    expect(await screen.findByText("Organization could not be loaded")).toBeInTheDocument();
    expect(screen.getByText(DIRECTORY_DOWN)).toBeInTheDocument();
  });

  it("says when the plans cannot be read, and still offers Upgrade", async () => {
    fakeCloudBackend.subscriptions = null;
    renderPage();
    expect(await screen.findByText(/WSO2 Cloud is not connected yet/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upgrade" })).toBeEnabled();
  });
});

describe("CloudOrganizationDetailPage: monthly active users", () => {
  const thisMonth = utcMonthKey(new Date());
  const lastMonth = previousMonthKey(thisMonth);
  const older = previousMonthKey(lastMonth);

  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  const hoursAgo = (h: number) => new Date(Date.now() - h * 3_600_000).toISOString();

  it("shows this month so far and last month, and the months before", async () => {
    fakeCloudBackend.mau[ORG_ID] = [
      { month: thisMonth, activeUsers: 12, computedAt: hoursAgo(8) },
      { month: lastMonth, activeUsers: 1250, computedAt: hoursAgo(8) },
      { month: older, activeUsers: 0, computedAt: "2026-11-01T02:00:00Z" },
    ];
    renderPage();

    expect(await screen.findByText(`12 this month so far, 1,250 in ${monthName(lastMonth)}`)).toBeInTheDocument();
    const table = screen.getByRole("table", { name: "Monthly active users by month" });
    const rows = within(table).getAllByRole("row");
    expect(rows).toHaveLength(4);
    expect(rows[1]).toHaveTextContent(`${monthLabel(thisMonth)} (so far)12`);
    expect(rows[2]).toHaveTextContent(`${monthLabel(lastMonth)}1,250`);
    // A computed month with no activity reads 0, not blank.
    expect(rows[3]).toHaveTextContent(`${monthLabel(older)}0`);
  });

  it("says how long ago the counts were updated when the nightly job has stopped", async () => {
    fakeCloudBackend.mau[ORG_ID] = [
      { month: thisMonth, activeUsers: 12, computedAt: hoursAgo(80) },
      { month: lastMonth, activeUsers: 30, computedAt: hoursAgo(80) },
    ];
    renderPage();
    expect(await screen.findByText(/^Updated 3 days ago \(/)).toBeInTheDocument();
  });

  it("gives only the date while the counts are current", async () => {
    fakeCloudBackend.mau[ORG_ID] = [{ month: thisMonth, activeUsers: 12, computedAt: hoursAgo(8) }];
    renderPage();
    expect(await screen.findByText(/^Updated /)).toBeInTheDocument();
    expect(screen.queryByText(/days ago/)).not.toBeInTheDocument();
  });

  it("says when no month has been counted yet", async () => {
    renderPage();
    expect(await screen.findAllByText("No MAU recorded yet.")).toHaveLength(2);
  });

  it("shows the latest month there is when neither this month nor last month was counted", async () => {
    fakeCloudBackend.mau[ORG_ID] = [{ month: "2025-01", activeUsers: 3, computedAt: "2025-02-01T02:00:00Z" }];
    renderPage();
    expect(await screen.findByText("3 in January 2025")).toBeInTheDocument();
  });

  it("says when the counts cannot be loaded, and the rest of the page still works", async () => {
    fakeCloudBackend.mauFailure = 500;
    renderPage();
    expect(await screen.findAllByText("Failed to load the organization's monthly active users.")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "Upgrade" })).toBeEnabled();
  });
});

describe("CloudOrganizationDetailPage: moving to another organisation", () => {
  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  /** A link outside the page, as the header's QuickNav or a request page would be. */
  function GoTo({ id }: { id: string }): JSX.Element {
    const navigate = useNavigate();
    return <button onClick={() => navigate(`/wso2-cloud/organizations/${id}`)}>go to other org</button>;
  }

  it("does not keep the first organisation's delete dialog open for the second", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[`/wso2-cloud/organizations/${ORGS.acme.id}`]}>
          <GoTo id={ORGS.globex.id} />
          <Routes>
            <Route path="/wso2-cloud/organizations/:organizationId" element={<CloudOrganizationDetailPage />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    fireEvent.click(await screen.findByRole("button", { name: "Delete" }));
    expect(await screen.findByRole("dialog")).toHaveTextContent(`Delete ${ORGS.acme.handle}?`);

    fireEvent.click(screen.getByRole("button", { name: "go to other org", hidden: true }));
    expect(await screen.findByRole("heading", { name: ORGS.globex.handle })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});
