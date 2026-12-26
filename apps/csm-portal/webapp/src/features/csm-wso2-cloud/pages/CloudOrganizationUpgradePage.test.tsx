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
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { JSX } from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DIRECTORY_DOWN, fakeCloudBackend, SF_ACTIVE, SF_LAPSED, SF_PROJECT } from "@features/csm-wso2-cloud/test/fakeCloudRequestsBackend";
import { subscriptionBlockedReason } from "@features/csm-wso2-cloud/utils/subscriptions";
import { addYears, toDateInput } from "@features/csm-wso2-cloud/utils/contractEnd";
import CloudOrganizationUpgradePage from "./CloudOrganizationUpgradePage";

// The fixtures' contract ends (2027-06-30, 2028-03-31) must stay ahead of "today", so the clock is fixed for every
// test here. Only Date is faked: the queries' timers run as usual.
beforeEach(() => {
  access.canApproveWso2CloudRequests = true;
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-12-03T12:00:00Z"));
});
afterEach(() => {
  vi.useRealTimers();
});

// QueryErrorState reaches the real API config, which reads window.config at load.
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
vi.mock("@api/backend/client", async (importOriginal) => {
  const { fakeCloudBackend } = await import("@features/csm-wso2-cloud/test/fakeCloudRequestsBackend");
  return { ...(await importOriginal<object>()), useBackendApi: () => fakeCloudBackend.api };
});

const access = vi.hoisted(() => ({ canApproveWso2CloudRequests: true }));
vi.mock("@context/current-user/usePortalAccess", () => ({ usePortalAccess: () => access }));

/** The fake directory's Acme organisation. */
const ORG_ID = "0f6c1a52-5b1e-4c39-9a51-2d7e1f3b8a01";

function LocationProbe(): JSX.Element {
  const location = useLocation();
  return <p>at {`${location.pathname}${location.search}`}</p>;
}

/** Opens the upgrade page, with the navigation state the org page's Upgrade button passes, if any. */
function renderPage(state?: { upgradeKind: "customer" | "internal" }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[{ pathname: `/wso2-cloud/organizations/${ORG_ID}/upgrade`, state }]}>
        <Routes>
          <Route path="/wso2-cloud/organizations/:organizationId/upgrade" element={<CloudOrganizationUpgradePage />} />
          <Route path="/wso2-cloud/requests" element={<LocationProbe />} />
          <Route path="/wso2-cloud/requests/:requestId" element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function choose(label: string, option: string | RegExp) {
  fireEvent.mouseDown(await screen.findByRole("combobox", { name: label }));
  fireEvent.click(await within(await screen.findByRole("listbox")).findByRole("option", { name: option }));
}

/** Picks a subscription and its Enterprise plan, the rest of the form left as it is. */
async function choosePlan() {
  await choose("Subscription", /identity: identity-payg/);
  await choose("Enterprise plan", "Enterprise (identity-enterprise)");
}


async function chooseKind(kind: "Customer" | "Internal") {
  fireEvent.click(await screen.findByRole("radio", { name: new RegExp(`^${kind} upgrade`) }));
}

/**
 * Upgrades from the form: an approver's customer upgrade is applied at once, so "Upgrade now" opens a dialog
 * that restates the change, and its own "Upgrade now" confirms.
 */
async function upgradeNow() {
  fireEvent.click(screen.getByRole("button", { name: "Upgrade now" }));
  const dialog = await screen.findByRole("dialog");
  fireEvent.click(within(dialog).getByRole("button", { name: "Upgrade now" }));
}

describe("CloudOrganizationUpgradePage", () => {
  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  it("raises an upgrade of one subscription to an Enterprise plan", async () => {
    fakeCloudBackend.regions = ["us", "eu"];
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "eu" };
    renderPage({ upgradeKind: "customer" });
    await choose("Region", "Europe (eu)");
    await choose("Subscription", /identity: identity-payg/);
    // Only the product's own plans, without the one it is already on.
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Enterprise plan" }));
    const listbox = await screen.findByRole("listbox");
    expect(within(listbox).queryByRole("option", { name: /identity-payg/ })).not.toBeInTheDocument();
    fireEvent.click(within(listbox).getByRole("option", { name: "Enterprise (identity-enterprise)" }));
    // No billing period, customer email or reason to fill in.
    expect(screen.queryByRole("combobox", { name: "Billing period" })).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: /Email the customer/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Reason" })).not.toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Note" })).toBeInTheDocument();
    expect(await screen.findByText(/has an active subscription/)).toBeInTheDocument();
    expect(screen.getByText(/Acme support 2027, ends 2027-06-30/)).toBeInTheDocument();

    // Raised by an approver: it is applied at once and the page opens it.
    await upgradeNow();

    const raised = await waitFor(() => {
      const r = fakeCloudBackend.requests.find((x) => x.targetId === ORG_ID);
      if (!r) throw new Error("not raised yet");
      return r;
    });
    expect(await screen.findByText(`at /wso2-cloud/requests/${raised.id}`)).toBeInTheDocument();
    expect(raised).toMatchObject({
      type: "upgrade_organization",
      targetId: ORG_ID,
      product: "identity",
      subscriptionId: "sub-identity",
      planCode: "identity-enterprise",
      previousPlanCode: "identity-payg",
      reason: null,
      status: "approved",
      resolvedBy: fakeCloudBackend.me,
      salesforceLinkStatus: "linked",
      upgradeKind: "customer",
      salesforceAccountId: SF_ACTIVE.id,
      region: "eu",
    });
  });

  it("will not upgrade a suspended subscription", async () => {
    renderPage();
    await choose("Subscription", /integration: integration-free/);
    expect(screen.getByText(/does not change the plan of a subscription in this state/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeDisabled();
  });

  it("says when no Enterprise plan is configured for the product", async () => {
    fakeCloudBackend.plans = {};
    renderPage();
    await choose("Subscription", /identity: identity-payg/);
    expect(await screen.findByText("No Enterprise plans are configured for identity.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeDisabled();
  });

  it("says the plans could not be read, not that none are configured, and reads them again on Try again", async () => {
    fakeCloudBackend.plansFailure = 500;
    renderPage();
    await choose("Subscription", /identity: identity-payg/);
    expect(await screen.findByText(/Couldn't load the Enterprise plans/)).toBeInTheDocument();
    expect(screen.queryByText(/No Enterprise plans are configured/)).not.toBeInTheDocument();

    fakeCloudBackend.plansFailure = null;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await choose("Enterprise plan", "Enterprise (identity-enterprise)");
  });

  it("says the organization could not be read, not that it does not exist", async () => {
    fakeCloudBackend.directoryDown = true;
    renderPage();
    expect(await screen.findByText(DIRECTORY_DOWN)).toBeInTheDocument();
    expect(screen.queryByText("Organization not found")).not.toBeInTheDocument();
  });

  it("says when WSO2 Cloud is not connected, and offers nothing to submit", async () => {
    fakeCloudBackend.subscriptions = null;
    renderPage();
    expect(await screen.findByText(/WSO2 Cloud is not connected yet/)).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Subscription" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeDisabled();
  });

  it("shows the backend's refusal and stays on the form", async () => {
    // A plan the form offers but the backend does not know (its config changed).
    fakeCloudBackend.plans = { identity: [{ code: "identity-gold", label: "Gold" }] };
    renderPage();
    await choose("Subscription", /identity: identity-payg/);
    await choose("Enterprise plan", "Gold (identity-gold)");
    await screen.findByText(/has no Salesforce record yet\. For a customer upgrade, enter/);
    await chooseKind("Internal");
    fakeCloudBackend.plans = {};
    fireEvent.click(screen.getByRole("button", { name: "Submit for approval" }));
    expect(await screen.findByText("planCode is not one of the Enterprise plans configured for this product.")).toBeInTheDocument();
    await waitFor(() => expect(fakeCloudBackend.requests.every((r) => r.planCode !== "identity-gold")).toBe(true));
  });
});

describe("CloudOrganizationUpgradePage: Salesforce", () => {
  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  it("asks for the kind when the organisation has no Salesforce record", async () => {
    renderPage({ upgradeKind: "internal" });
    expect(await screen.findByText(/has no Salesforce record yet\. For a customer upgrade, enter/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /^Customer upgrade/ })).not.toBeChecked();
    expect(screen.getByRole("radio", { name: /^Internal upgrade/ })).not.toBeChecked();
    expect(screen.queryByRole("textbox", { name: "Salesforce account ID" })).not.toBeInTheDocument();
    await choosePlan();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeDisabled();
    await chooseKind("Internal");
    expect(screen.queryByRole("combobox", { name: "Salesforce project" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeEnabled();
  });

  it("asks for no account when the organisation's own account has a subscription", async () => {
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "us" };
    renderPage({ upgradeKind: "customer" });
    await screen.findByText(/In Salesforce under Acme Corp/);
    expect(screen.queryByRole("textbox", { name: "Salesforce account ID" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Check" })).not.toBeInTheDocument();
  });

  it("raises an internal upgrade without an account", async () => {
    renderPage({ upgradeKind: "internal" });
    await chooseKind("Internal");
    await choosePlan();
    fireEvent.click(screen.getByRole("button", { name: "Submit for approval" }));
    expect(await screen.findByText("at /wso2-cloud/requests?tab=mine")).toBeInTheDocument();
    // An internal upgrade names its region too: the billing API of that region applies it.
    expect(fakeCloudBackend.requests[0]).toMatchObject({ upgradeKind: "internal", region: "us" });
    expect(fakeCloudBackend.requests[0].salesforceAccountId).toBeUndefined();
  });

  it("sends the optional note as the request's reason", async () => {
    renderPage({ upgradeKind: "internal" });
    await chooseKind("Internal");
    await choosePlan();
    fireEvent.change(screen.getByRole("textbox", { name: "Note" }), { target: { value: " Customer email of 1 Dec " } });
    fireEvent.click(screen.getByRole("button", { name: "Submit for approval" }));
    expect(await screen.findByText("at /wso2-cloud/requests?tab=mine")).toBeInTheDocument();
    expect(fakeCloudBackend.requests[0]).toMatchObject({ reason: "Customer email of 1 Dec" });
  });

  it("opens as a customer upgrade with the account and region the organisation is under", async () => {
    fakeCloudBackend.regions = ["us", "eu"];
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "eu" };
    renderPage({ upgradeKind: "customer" });
    expect(await screen.findByText(/In Salesforce under Acme Corp/)).toBeInTheDocument();
    expect(screen.getByText(/Acme support 2027, ends 2027-06-30/)).toBeInTheDocument();
    expect(screen.getByText(/active subscription, so this is a customer upgrade/)).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Region" })).toHaveTextContent("Europe (eu)");
    expect(screen.getByText(/From the organization's Salesforce record/)).toBeInTheDocument();
    await choosePlan();
    await upgradeNow();
    expect(await screen.findByText(/^at \/wso2-cloud\/requests\/[0-9a-f-]+$/)).toBeInTheDocument();
    expect(fakeCloudBackend.requests[0]).toMatchObject({
      upgradeKind: "customer",
      salesforceAccountId: SF_ACTIVE.id,
      salesforceProjectId: SF_PROJECT.id,
      region: "eu",
      status: "approved",
    });
  });

  it("warns, without blocking, when the region is changed away from the Salesforce record's", async () => {
    fakeCloudBackend.regions = ["us", "eu"];
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "eu" };
    renderPage({ upgradeKind: "customer" });
    await screen.findByText(/In Salesforce under Acme Corp/);
    expect(screen.queryByText(/Salesforce record says/)).not.toBeInTheDocument();

    await choose("Region", "United States (us)");
    expect(await screen.findByText(/Salesforce record says Europe \(eu\)/)).toBeInTheDocument();
    expect(screen.getByText(/only goes ahead if the organization is really\s+there/)).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Region" })).toHaveTextContent("United States (us)");

    await choose("Region", "Europe (eu)");
    await waitFor(() => expect(screen.queryByText(/Salesforce record says/)).not.toBeInTheDocument());
  });

  it("offers no choice of kind", async () => {
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "us" };
    renderPage({ upgradeKind: "customer" });
    await screen.findByText(/In Salesforce under Acme Corp/);
    expect(screen.queryByRole("radio")).not.toBeInTheDocument();
    expect(screen.queryByText("Upgrade kind")).not.toBeInTheDocument();
  });

  it("is an internal upgrade when the organisation's account has no active subscription", async () => {
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_LAPSED.id, region: "us" };
    renderPage({ upgradeKind: "internal" });
    expect(
      await screen.findByText(/under Initech \(001000000000002AAA\), which has no active subscription\. For a customer upgrade, enter/),
    ).toBeInTheDocument();
    await chooseKind("Internal");
    await choosePlan();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeEnabled();
  });

  it("raises a customer upgrade with another account that has an active subscription", async () => {
    // The organisation sits under a default account; the customer pays through another.
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_LAPSED.id, region: "us" };
    renderPage({ upgradeKind: "internal" });
    await screen.findByText(/which has no active subscription\. For a customer upgrade, enter/);
    await chooseKind("Customer");
    fireEvent.change(screen.getByRole("textbox", { name: "Salesforce account ID" }), { target: { value: SF_ACTIVE.id } });
    fireEvent.click(screen.getByRole("button", { name: "Check" }));
    expect(await screen.findByText("Acme Corp (001000000000001AAA) has an active subscription.")).toBeInTheDocument();
    expect(screen.getByText(/Acme support 2027, ends 2027-06-30/)).toBeInTheDocument();
    await choosePlan();
    await upgradeNow();
    expect(await screen.findByText(/^at \/wso2-cloud\/requests\/[0-9a-f-]+$/)).toBeInTheDocument();
    expect(fakeCloudBackend.requests[0]).toMatchObject({
      upgradeKind: "customer",
      salesforceAccountId: SF_ACTIVE.id,
      salesforceProjectId: SF_PROJECT.id,
    });
  });

  it("cannot raise a customer upgrade with an account that has no active subscription", async () => {
    renderPage({ upgradeKind: "internal" });
    await screen.findByText(/has no Salesforce record yet/);
    await chooseKind("Customer");
    fireEvent.change(screen.getByRole("textbox", { name: "Salesforce account ID" }), { target: { value: SF_LAPSED.id } });
    fireEvent.click(screen.getByRole("button", { name: "Check" }));
    expect(await screen.findByText(/Initech \(001000000000002AAA\) has no active subscription\. A customer upgrade needs one/)).toBeInTheDocument();
    await choosePlan();
    expect(screen.getByRole("button", { name: "Upgrade now" })).toBeDisabled();
    await chooseKind("Internal");
    expect(screen.queryByRole("textbox", { name: "Salesforce account ID" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeEnabled();
  });

  it("says when Salesforce has no account with the ID", async () => {
    renderPage({ upgradeKind: "internal" });
    await screen.findByText(/has no Salesforce record yet/);
    await chooseKind("Customer");
    fireEvent.change(screen.getByRole("textbox", { name: "Salesforce account ID" }), { target: { value: "001000000000009AAA" } });
    fireEvent.click(screen.getByRole("button", { name: "Check" }));
    expect(await screen.findByText("Salesforce has no account with this ID.")).toBeInTheDocument();
  });

  it("retries a failed check when Check is pressed again with the same ID", async () => {
    renderPage({ upgradeKind: "internal" });
    await screen.findByText(/has no Salesforce record yet/);
    await chooseKind("Customer");
    fakeCloudBackend.salesforceAccountFailures = 1;
    fireEvent.change(screen.getByRole("textbox", { name: "Salesforce account ID" }), { target: { value: SF_ACTIVE.id } });
    fireEvent.click(screen.getByRole("button", { name: "Check" }));
    await waitFor(() => expect(fakeCloudBackend.salesforceAccountFailures).toBe(0));
    await waitFor(() => expect(screen.getByRole("button", { name: "Check" })).toBeEnabled());
    expect(screen.queryByText(/has an active subscription\./)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Check" }));
    expect(await screen.findByText(/has an active subscription\./)).toBeInTheDocument();
  });

  it("does not submit an internal upgrade before the Salesforce record is read", async () => {
    let release!: () => void;
    fakeCloudBackend.organizationSalesforceGate = new Promise<void>((resolve) => {
      release = resolve;
    });
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "us" };
    // The Upgrade button's check said internal (say the read failed there); the page's own read is still out.
    renderPage({ upgradeKind: "internal" });
    await choosePlan();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeDisabled();
    release();
    // The record shows an active subscription: it is a customer upgrade after all.
    expect(await screen.findByRole("button", { name: "Upgrade now" })).toBeEnabled();
  });

  it("drops the check when the checked ID is edited", async () => {
    renderPage({ upgradeKind: "internal" });
    await screen.findByText(/has no Salesforce record yet/);
    await chooseKind("Customer");
    const field = screen.getByRole("textbox", { name: "Salesforce account ID" });
    fireEvent.change(field, { target: { value: SF_ACTIVE.id } });
    fireEvent.click(screen.getByRole("button", { name: "Check" }));
    await screen.findByText(/has an active subscription\./);
    fireEvent.change(field, { target: { value: SF_ACTIVE.id.slice(0, 15) } });
    expect(screen.queryByText(/has an active subscription\./)).not.toBeInTheDocument();
    await choosePlan();
    expect(screen.getByRole("button", { name: "Upgrade now" })).toBeDisabled();
  });

  it("asks for the kind when the subscription lapsed after the Upgrade button's check", async () => {
    // The button found a customer, but the subscription lapsed before the page read the record.
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_LAPSED.id, region: "us" };
    renderPage({ upgradeKind: "customer" });
    await screen.findByText(/which has no active subscription\. For a customer upgrade, enter/);
    await choosePlan();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeDisabled();
    await chooseKind("Internal");
    fireEvent.click(screen.getByRole("button", { name: "Submit for approval" }));
    expect(await screen.findByText("at /wso2-cloud/requests?tab=mine")).toBeInTheDocument();
    expect(fakeCloudBackend.requests[0]).toMatchObject({ upgradeKind: "internal" });
    expect(fakeCloudBackend.requests[0].salesforceAccountId).toBeUndefined();
  });

  it("decides the kind from the record when the page is opened directly", async () => {
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "us" };
    renderPage();
    await screen.findByText(/active subscription, so this is a customer upgrade/);
    await choosePlan();
    expect(screen.getByRole("button", { name: "Upgrade now" })).toBeEnabled();
  });

  it("keeps a customer upgrade that cannot be applied pending, and says why", async () => {
    fakeCloudBackend.applyError = "WSO2 Cloud is not connected yet, so the change cannot be applied. The request stays pending.";
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "eu" };
    renderPage({ upgradeKind: "customer" });
    await screen.findByText(/In Salesforce under Acme Corp/);
    await choosePlan();
    await upgradeNow();
    expect(await screen.findByText(/The request stays pending/)).toBeInTheDocument();
    expect(fakeCloudBackend.requests[0]).toMatchObject({ targetId: ORG_ID, status: "pending" });
    // The form points to the request now pending, and does not let the same upgrade be raised again.
    const pending = fakeCloudBackend.requests[0];
    expect(await screen.findByRole("link", { name: pending.number })).toHaveAttribute("href", `/wso2-cloud/requests/${pending.id}`);
    expect(screen.getByRole("button", { name: "Upgrade now" })).toBeDisabled();
  });

  it("sends a customer upgrade raised by someone who may not approve to an approver", async () => {
    access.canApproveWso2CloudRequests = false;
    fakeCloudBackend.canApprove = false;
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "eu" };
    renderPage({ upgradeKind: "customer" });
    await screen.findByText(/In Salesforce under Acme Corp/);
    await choosePlan();
    expect(screen.getByText(/It is applied once an approver approves it/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Upgrade now" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Submit for approval" }));

    await waitFor(() => expect(fakeCloudBackend.requests[0]).toMatchObject({ targetId: ORG_ID, status: "pending" }));
    expect(await screen.findByText(`at /wso2-cloud/requests/${fakeCloudBackend.requests[0].id}`)).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("restates the customer upgrade before applying it, and applies nothing on Go back", async () => {
    fakeCloudBackend.regions = ["us", "eu"];
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "eu" };
    renderPage({ upgradeKind: "customer" });
    await screen.findByText(/In Salesforce under Acme Corp/);
    await choosePlan();
    fireEvent.click(screen.getByRole("button", { name: "Upgrade now" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(new RegExp(SF_ACTIVE.id))).toBeInTheDocument();
    expect(within(dialog).getByText(new RegExp(SF_PROJECT.id))).toBeInTheDocument();
    expect(within(dialog).getByText("Europe (eu)")).toBeInTheDocument();
    expect(within(dialog).getByText(/no second approver/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Go back" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(fakeCloudBackend.requests.some((r) => r.targetId === ORG_ID)).toBe(false);
  });

  it("preselects the only region this environment has", async () => {
    renderPage();
    const region = await screen.findByRole("combobox", { name: "Region" });
    expect(region).toHaveTextContent("United States (us)");
    expect(region).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByText("This environment has one WSO2 Cloud region.")).toBeInTheDocument();
    expect(await screen.findByRole("combobox", { name: "Subscription" })).toBeInTheDocument();
  });

  it("asks for the region before loading subscriptions when there is more than one", async () => {
    fakeCloudBackend.regions = ["us", "eu"];
    renderPage();
    expect(await screen.findByText(/Choose the organization's WSO2 Cloud region to load its subscriptions/)).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Subscription" })).not.toBeInTheDocument();
    await choose("Region", "United States (us)");
    expect(await screen.findByRole("combobox", { name: "Subscription" })).toBeInTheDocument();
  });

  it("says when the organisation is not in the chosen region", async () => {
    fakeCloudBackend.regions = ["us", "eu"];
    fakeCloudBackend.orgRegions[ORG_ID] = "us";
    renderPage();
    await choose("Region", "Europe (eu)");
    expect(await screen.findByText("This organization was not found in the EU region. Check the region.")).toBeInTheDocument();
    await choose("Region", "United States (us)");
    expect(await screen.findByRole("combobox", { name: "Subscription" })).toBeInTheDocument();
  });

  it("starts the subscription again when the region changes", async () => {
    fakeCloudBackend.regions = ["us", "eu"];
    renderPage({ upgradeKind: "internal" });
    await choose("Region", "United States (us)");
    await chooseKind("Internal");
    await choosePlan();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeEnabled();
    await choose("Region", "Europe (eu)");
    expect(await screen.findByRole("combobox", { name: "Subscription" })).not.toHaveTextContent(/identity/);
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeDisabled();
  });

  it("offers only an internal upgrade when Salesforce is not connected", async () => {
    fakeCloudBackend.salesforceConnected = false;
    renderPage({ upgradeKind: "internal" });
    expect(await screen.findByText(/Salesforce is not connected yet/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /^Customer upgrade/ })).toBeDisabled();
    await chooseKind("Internal");
    await choosePlan();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeEnabled();
  });
});

describe("subscriptionBlockedReason", () => {
  it("blocks the states WSO2 Cloud refuses a plan change for", () => {
    for (const status of ["suspended", "Cancelled", "canceled", "pending_cancellation"]) {
      expect(subscriptionBlockedReason({ id: "s", product: "p", planCode: "c", status })).not.toBeNull();
    }
    for (const status of ["active", "trial"]) {
      expect(subscriptionBlockedReason({ id: "s", product: "p", planCode: "c", status })).toBeNull();
    }
  });
});

describe("CloudOrganizationUpgradePage: the Salesforce project", () => {
  const SECOND = { id: "a0P000000000002EAA", name: "Acme Platform", key: "ACMEPLAT" };
  const OTHER_ORG = "11111111-2222-4333-8444-555555555555";

  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  /** An organisation under SF_ACTIVE, opened as the Upgrade button opens it. */
  async function customerWithAccount() {
    fakeCloudBackend.salesforceOrgs[ORG_ID] ??= { accountId: SF_ACTIVE.id, region: "us" };
    renderPage({ upgradeKind: "customer" });
    await screen.findByText(/has an active subscription/);
    await choosePlan();
  }

  it("preselects the account's only project and sends it", async () => {
    await customerWithAccount();
    expect(screen.getByRole("combobox", { name: "Salesforce project" })).toHaveTextContent("Acme Cloud Support (ACMECLOUD)");
    await upgradeNow();
    await screen.findByText(/^at \/wso2-cloud\/requests\//);
    expect(fakeCloudBackend.requests[0]).toMatchObject({ salesforceProjectId: SF_PROJECT.id, status: "approved" });
  });

  it("waits for a choice when the account has several free projects", async () => {
    fakeCloudBackend.salesforceAccounts[SF_ACTIVE.id] = { ...SF_ACTIVE, projects: [SF_PROJECT, SECOND] };
    await customerWithAccount();
    expect(screen.getByRole("button", { name: "Upgrade now" })).toBeDisabled();
    await choose("Salesforce project", "Acme Platform (ACMEPLAT)");
    await upgradeNow();
    await screen.findByText(/^at \/wso2-cloud\/requests\//);
    expect(fakeCloudBackend.requests[0]).toMatchObject({ salesforceProjectId: SECOND.id });
  });

  it("lists a project linked to another organisation but does not offer it", async () => {
    fakeCloudBackend.salesforceAccounts[SF_ACTIVE.id] = { ...SF_ACTIVE, projects: [SF_PROJECT, SECOND] };
    fakeCloudBackend.salesforceOrgs[OTHER_ORG] = { accountId: SF_ACTIVE.id, region: "us", projectId: SF_PROJECT.id, handle: "acme-prod" };
    await customerWithAccount();
    // The only free project is preselected.
    const picker = screen.getByRole("combobox", { name: "Salesforce project" });
    expect(picker).toHaveTextContent("Acme Platform (ACMEPLAT)");
    fireEvent.mouseDown(picker);
    const taken = await within(await screen.findByRole("listbox")).findByRole("option", { name: /Acme Cloud Support .*linked to acme-prod/ });
    expect(taken).toHaveAttribute("aria-disabled", "true");
  });

  it("says so, and cannot be submitted, when no project is free", async () => {
    fakeCloudBackend.salesforceOrgs[OTHER_ORG] = { accountId: SF_ACTIVE.id, region: "us", projectId: SF_PROJECT.id, handle: "acme-prod" };
    await customerWithAccount();
    const note = screen.getByText(/Every project of Acme Corp .* is already linked to another organization/);
    // Its own account has an active subscription, so only a customer upgrade is offered: no internal way out.
    expect(note).toHaveTextContent(/can only have a customer upgrade/);
    expect(note).not.toHaveTextContent(/raise an internal upgrade/);
    expect(screen.queryByRole("combobox", { name: "Salesforce project" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upgrade now" })).toBeDisabled();
  });

  it("still points to an internal upgrade when the kind can be chosen", async () => {
    fakeCloudBackend.salesforceAccounts[SF_ACTIVE.id] = { ...SF_ACTIVE, projects: [] };
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_LAPSED.id, region: "us" };
    renderPage({ upgradeKind: "internal" });
    await screen.findByText(/which has no active subscription\. For a customer upgrade, enter/);
    await chooseKind("Customer");
    fireEvent.change(screen.getByRole("textbox", { name: "Salesforce account ID" }), { target: { value: SF_ACTIVE.id } });
    fireEvent.click(screen.getByRole("button", { name: "Check" }));
    expect(await screen.findByText(/has no projects in Salesforce/)).toHaveTextContent(/or raise an internal upgrade/);
  });

  it("says so when the account has no projects", async () => {
    fakeCloudBackend.salesforceAccounts[SF_ACTIVE.id] = { ...SF_ACTIVE, projects: [] };
    await customerWithAccount();
    expect(screen.getByText(/Acme Corp .* has no projects in Salesforce/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upgrade now" })).toBeDisabled();
  });

  it("links no other project when the organisation's project is not one of the account's", async () => {
    fakeCloudBackend.salesforceAccounts[SF_ACTIVE.id] = { ...SF_ACTIVE, projects: [SECOND] };
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "us", projectId: "a0P000000000009EAA" };
    await customerWithAccount();
    expect(
      screen.getByText(/already linked to project a0P000000000009EAA, which cannot be chosen from Acme Corp .*'s projects here/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Salesforce project" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upgrade now" })).toBeDisabled();
  });

  it("keeps the project the organisation is already linked to", async () => {
    fakeCloudBackend.salesforceAccounts[SF_ACTIVE.id] = { ...SF_ACTIVE, projects: [SF_PROJECT, SECOND] };
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "us", projectId: SECOND.id };
    await customerWithAccount();
    const picker = await screen.findByRole("combobox", { name: "Salesforce project" });
    expect(picker).toHaveTextContent("Acme Platform (ACMEPLAT)");
    expect(picker).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByText("This organization is already linked to this project in Salesforce.")).toBeInTheDocument();
  });
});

describe("CloudOrganizationUpgradePage: contract end", () => {
  beforeEach(() => {
    fakeCloudBackend.reset();
  });

  const contractEndInput = () => screen.getByLabelText(/^Contract end/) as HTMLInputElement;

  it("starts a customer upgrade at the active opportunity's end date and sends it", async () => {
    fakeCloudBackend.salesforceOrgs[ORG_ID] = { accountId: SF_ACTIVE.id, region: "us" };
    renderPage({ upgradeKind: "customer" });
    await screen.findByText(/In Salesforce under Acme Corp/);
    expect(contractEndInput().value).toBe("2027-06-30");
    expect(screen.getByText(/From the customer's active Salesforce opportunity/)).toBeInTheDocument();
    await choosePlan();
    await upgradeNow();
    expect(await screen.findByText(/^at \/wso2-cloud\/requests\/[0-9a-f-]+$/)).toBeInTheDocument();
    expect(fakeCloudBackend.requests[0]).toMatchObject({ contractEnd: "2027-06-30" });
  });

  it("starts an internal upgrade one year ahead, and sends the day chosen", async () => {
    renderPage({ upgradeKind: "internal" });
    await chooseKind("Internal");
    await choosePlan();
    expect(contractEndInput().value).toBe(toDateInput(addYears(new Date(), 1)));
    expect(screen.getByText(/One year from today/)).toBeInTheDocument();
    fireEvent.change(contractEndInput(), { target: { value: "2028-03-31" } });
    fireEvent.click(screen.getByRole("button", { name: "Submit for approval" }));
    expect(await screen.findByText("at /wso2-cloud/requests?tab=mine")).toBeInTheDocument();
    expect(fakeCloudBackend.requests[0]).toMatchObject({ contractEnd: "2028-03-31" });
  });

  it("will not submit a contract end that is not ahead", async () => {
    renderPage({ upgradeKind: "internal" });
    await chooseKind("Internal");
    await choosePlan();
    fireEvent.change(contractEndInput(), { target: { value: "2020-01-01" } });
    expect(screen.getByText("The contract end must be after today.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Submit for approval" })).toBeDisabled();
  });
});
