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
import { render, screen, fireEvent } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import OrganizationsPage from "./OrganizationsPage";

const page = vi.hoisted(() => ({ requests: [] as unknown[] }));

vi.mock("react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("react-router")>()),
  useNavigate: () => vi.fn(),
}));

vi.mock("@features/plg/components/CSUserSelect", () => ({ CSUserSelect: () => <div>owner-select</div> }));
vi.mock("@features/plg/components/CompanyIdentity", () => ({
  CompanyName: () => <span>name</span>,
  MaskedEmail: () => <span>email</span>,
  RevealButton: () => <span>reveal</span>,
}));

vi.mock("@features/plg/api/hooks", () => ({
  useOrganizations: (request: unknown) => {
    page.requests.push(request);
    return { data: { organizations: [], total: 0, limit: 25, offset: 0 }, isPending: false, error: null };
  },
}));

describe("OrganizationsPage", () => {
  it("searches by organisation id, has no Platform filter and labels the column Entry Vector", () => {
    render(<OrganizationsPage />);
    expect(screen.getByLabelText("Search by organisation id")).toBeInTheDocument();
    expect(screen.queryByLabelText("Platform")).not.toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "Entry Vector" })).toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Platforms" })).not.toBeInTheDocument();
    const last = page.requests[page.requests.length - 1] as { filters: Record<string, unknown> };
    expect(last.filters.productCodes).toBeUndefined();
  });

  it("filters by lifecycle stage and Clear drops it", () => {
    render(<OrganizationsPage />);
    const lastFilters = () =>
      (page.requests[page.requests.length - 1] as { filters: { lifecycleStages?: string[] } }).filters;
    expect(lastFilters().lifecycleStages).toBeUndefined();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Lifecycle stage" }));
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([
      "All stages", "Registration", "PLG CS eligible", "First value achieved", "Activated", "Commercial", "Abandoned",
    ]);
    fireEvent.click(screen.getByRole("option", { name: "PLG CS eligible" }));
    expect(lastFilters().lifecycleStages).toEqual(["PLG_CS_ELIGIBLE"]);
    expect((page.requests[page.requests.length - 1] as { pagination: { offset: number } }).pagination.offset).toBe(0);
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(lastFilters().lifecycleStages).toBeUndefined();
  });

  it("filters by tier, offering Suspended and Enterprise, and by health; Clear drops both", () => {
    render(<OrganizationsPage />);
    const lastFilters = () =>
      (page.requests[page.requests.length - 1] as {
        filters: { subscriptionTiers?: string[]; healthStates?: string[] };
      }).filters;
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Subscription tier" }));
    const tiers = screen.getAllByRole("option").map((o) => o.textContent);
    expect(tiers).toContain("Enterprise");
    expect(tiers).toContain("Suspended");
    fireEvent.click(screen.getByRole("option", { name: "Enterprise" }));
    expect(lastFilters().subscriptionTiers).toEqual(["ENTERPRISE"]);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Health" }));
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([
      "All health states", "None", "Healthy", "At risk",
    ]);
    fireEvent.click(screen.getByRole("option", { name: "At risk" }));
    expect(lastFilters().healthStates).toEqual(["AT_RISK"]);
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(lastFilters().subscriptionTiers).toBeUndefined();
    expect(lastFilters().healthStates).toBeUndefined();
  });

  it("sends the typed organisation id and Clear drops it", () => {
    render(<OrganizationsPage />);
    const lastFilters = () =>
      (page.requests[page.requests.length - 1] as { filters: { query?: string } }).filters;
    fireEvent.change(screen.getByLabelText("Search by organisation id"), { target: { value: " 01abc " } });
    expect(lastFilters().query).toBe("01abc");
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(lastFilters().query).toBeUndefined();
    expect((page.requests[page.requests.length - 1] as { pagination: { offset: number } }).pagination.offset).toBe(0);
  });
});
