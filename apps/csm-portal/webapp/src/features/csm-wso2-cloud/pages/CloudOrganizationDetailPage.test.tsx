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
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { JSX } from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fakeCloudBackend, SF_ACTIVE, SF_LAPSED } from "@features/csm-wso2-cloud/test/fakeCloudRequestsBackend";
import CloudOrganizationDetailPage from "./CloudOrganizationDetailPage";

vi.mock("@api/backend/client", async () => {
  const { fakeCloudBackend } = await import("@features/csm-wso2-cloud/test/fakeCloudRequestsBackend");
  return { useBackendApi: () => fakeCloudBackend.api };
});

/** A sample organisation (the organisation pages still read sample data). */
const ORG_ID = "0f6c1a52-5b1e-4c39-9a51-2d7e1f3b8a01";

/** Stands in for the upgrade page: shows the kind the Upgrade button passed. */
function UpgradeProbe(): JSX.Element {
  const state = useLocation().state as { upgradeKind?: string } | undefined;
  return <p>upgrade kind {state?.upgradeKind ?? "none"}</p>;
}

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/wso2-cloud/organizations/${ORG_ID}`]}>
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
