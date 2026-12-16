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
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { RegistrationItem, RegistrationPlatform } from "@features/plg/api/types";
import NewRegistrationsPage from "./NewRegistrationsPage";

const platform = (id: string, code: string, name: string, isNew = true): RegistrationPlatform => ({
  orgPlatformId: id,
  product: { id: `prod-${code}`, code, name },
  registeredOn: "2026-11-12T10:00:00Z",
  lifecycleStage: "REGISTRATION",
  stageName: "Registration",
  isNew,
});

const item = (orgId: string, companyId: string, platforms: RegistrationPlatform[]): RegistrationItem => ({
  ...platforms[0],
  organizationId: orgId,
  organizationName: null,
  moesifCompanyId: companyId,
  registeredEmail: null,
  registeredName: null,
  owner: null,
  platforms,
});

const page = vi.hoisted(() => ({
  navigate: vi.fn(),
  acknowledge: vi.fn(),
  registrations: [] as RegistrationItem[],
  requests: [] as unknown[],
}));

vi.mock("react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("react-router")>()),
  useNavigate: () => page.navigate,
}));

vi.mock("@features/plg/api/hooks", () => ({
  useProducts: () => ({ data: [] }),
  useRegistrations: (request: unknown) => {
    page.requests.push(request);
    return {
    data: { registrations: page.registrations, total: page.registrations.length, limit: 25, offset: 0 },
    isPending: false,
    error: null,
    };
  },
  useAcknowledge: () => ({ mutateAsync: page.acknowledge, isPending: false, error: null }),
  useCompanyReveal: () => ({
    identity: undefined,
    notFound: false,
    isFetching: false,
    error: null,
    reveal: () => {},
    hide: () => {},
  }),
}));

beforeEach(() => {
  page.navigate.mockReset();
  page.acknowledge.mockReset().mockResolvedValue({});
  page.registrations = [
    item("o1", "cloud-1", [
      platform("p1", "AGENT_PLATFORM", "Agent Platform"),
      platform("p2", "IAM", "Identity & Access Management"),
      platform("p3", "API_PLATFORM", "API Platform", false),
    ]),
    item("o2", "cloud-2", [platform("p4", "IAM", "Identity & Access Management", false)]),
  ];
});

describe("NewRegistrationsPage", () => {
  it("searches by organisation id, has no Platform filter and labels the column Entry Vector", () => {
    render(<NewRegistrationsPage />);
    expect(screen.getByLabelText("Search by organisation id")).toBeInTheDocument();
    expect(screen.queryByLabelText("Platform")).not.toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "Entry Vector" })).toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Platforms" })).not.toBeInTheDocument();
    const last = page.requests[page.requests.length - 1] as { filters: Record<string, unknown> };
    expect(last.filters.productCodes).toBeUndefined();
  });

  it("filters by lifecycle stage", () => {
    render(<NewRegistrationsPage />);
    const lastFilters = () =>
      (page.requests[page.requests.length - 1] as { filters: { lifecycleStages?: string[] } }).filters;
    expect(lastFilters().lifecycleStages).toBeUndefined();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Lifecycle stage" }));
    fireEvent.click(screen.getByRole("option", { name: "Registration" }));
    expect(lastFilters().lifecycleStages).toEqual(["REGISTRATION"]);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Lifecycle stage" }));
    fireEvent.click(screen.getByRole("option", { name: "All stages" }));
    expect(lastFilters().lifecycleStages).toBeUndefined();
  });

  it("filters by tier and by health, offering Enterprise and Suspended", () => {
    render(<NewRegistrationsPage />);
    const lastFilters = () =>
      (page.requests[page.requests.length - 1] as {
        filters: { subscriptionTiers?: string[]; healthStates?: string[] };
      }).filters;
    expect(lastFilters().subscriptionTiers).toBeUndefined();
    expect(lastFilters().healthStates).toBeUndefined();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Subscription tier" }));
    fireEvent.click(screen.getByRole("option", { name: "Enterprise" }));
    expect(lastFilters().subscriptionTiers).toEqual(["ENTERPRISE"]);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Health" }));
    fireEvent.click(screen.getByRole("option", { name: "Suspended" }));
    expect(lastFilters().healthStates).toEqual(["SUSPENDED"]);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Health" }));
    fireEvent.click(screen.getByRole("option", { name: "All health states" }));
    expect(lastFilters().healthStates).toBeUndefined();
  });

  it("shows each organisation once, with a chip per platform", () => {
    render(<NewRegistrationsPage />);
    expect(screen.getAllByText("cloud-1")).toHaveLength(1);
    expect(screen.getByText("Agent Platform")).toBeInTheDocument();
    expect(screen.getByText("API Platform")).toBeInTheDocument();
    expect(screen.getAllByText("Identity & Access Management")).toHaveLength(2);
  });

  it("acknowledges each of the organisation's unacknowledged registrations", async () => {
    render(<NewRegistrationsPage />);
    fireEvent.click(screen.getAllByRole("button", { name: "Acknowledge" })[0]);
    await waitFor(() => expect(page.acknowledge).toHaveBeenCalledTimes(2));
    expect(page.acknowledge.mock.calls.map(([arg]) => arg.orgPlatformId)).toEqual(["p1", "p2"]);
  });

  it("attempts every platform when one fails and names the failures in one message", async () => {
    page.registrations = [
      item("o1", "cloud-1", [
        platform("p1", "AGENT_PLATFORM", "Agent Platform"),
        platform("p2", "IAM", "Identity & Access Management"),
        platform("p3", "API_PLATFORM", "API Platform"),
      ]),
    ];
    page.acknowledge.mockImplementation(async ({ orgPlatformId }: { orgPlatformId: string }) => {
      if (orgPlatformId !== "p3") throw new Error("boom");
      return {};
    });
    render(<NewRegistrationsPage />);
    fireEvent.click(screen.getByRole("button", { name: "Acknowledge" }));
    const alert = await screen.findByRole("alert");
    expect(page.acknowledge).toHaveBeenCalledTimes(3);
    expect(alert).toHaveTextContent("Agent Platform, Identity & Access Management");
    expect(alert).not.toHaveTextContent("API Platform");
    expect(alert).toHaveTextContent("boom");
  });

  it("shows the backend's reason for the refusal", async () => {
    page.registrations = [item("o1", "cloud-1", [platform("p1", "AGENT_PLATFORM", "Agent Platform")])];
    page.acknowledge.mockRejectedValue(new Error("Already acknowledged by someone else"));
    render(<NewRegistrationsPage />);
    fireEvent.click(screen.getByRole("button", { name: "Acknowledge" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Could not acknowledge Agent Platform: Already acknowledged by someone else",
    );
  });

  it("falls back to 'unknown error' when the failure carries no message", async () => {
    page.registrations = [item("o1", "cloud-1", [platform("p1", "AGENT_PLATFORM", "Agent Platform")])];
    page.acknowledge.mockRejectedValue("nope");
    render(<NewRegistrationsPage />);
    fireEvent.click(screen.getByRole("button", { name: "Acknowledge" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not acknowledge Agent Platform: unknown error");
  });

  it("disables Acknowledge when nothing is left to acknowledge", () => {
    render(<NewRegistrationsPage />);
    expect(screen.getAllByRole("button", { name: "Acknowledge" })[1]).toBeDisabled();
  });

  it("opens the organisation by its Cloud id", () => {
    render(<NewRegistrationsPage />);
    fireEvent.click(screen.getAllByRole("button", { name: "Open" })[0]);
    expect(page.navigate).toHaveBeenCalledWith("/plg/organizations/cloud-1");
  });
});
