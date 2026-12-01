/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { SmeGitIssueAlerts, SmeGitIssueTeam } from "../utils/smeGitIssueAlerts";

const put = vi.fn();
const del = vi.fn();
const putSettings = vi.fn();
let data: SmeGitIssueAlerts;

vi.mock("../api/useSmeGitIssueAlerts", () => {
  return {
    useGetSmeGitIssueAlerts: () => ({ isLoading: false, isError: false, data, error: null }),
    usePutSmeLead: () => ({ mutate: put, isPending: false, error: null }),
    useDeleteSmeLead: () => ({ mutate: del, isPending: false, error: null }),
    usePutSmeSettings: () => ({ mutate: putSettings, isPending: false, isSuccess: false, error: null }),
  };
});
vi.mock("@api/useSearchUsersByName", () => ({
  useSearchInternalUsersByName: (q: string) => ({
    isLoading: false,
    data: q.length >= 2 ? [{ id: "u-9", firstName: "Anjana", lastName: "P", email: "anjana@example.com" }] : [],
  }),
}));

import SmeGitIssueAlertsPanel from "./SmeGitIssueAlertsPanel";
import { callTimes, leadsFor } from "../utils/smeGitIssueAlerts";

const integration: SmeGitIssueTeam = {
  key: "integration",
  name: "Integration",
  repository: "example-org/integration-repo",
  products: ["WSO2 Enterprise Integrator", "WSO2 Integrator", "WSO2 Integrator: BI"],
  leads: [
    { userId: "u-1", name: "Hasini", email: "hasini@example.com", products: [], hasPhone: true },
    { userId: "u-2", name: "Malith", email: "malith@example.com", products: ["WSO2 Integrator: BI"], hasPhone: false },
  ],
};
const iam: SmeGitIssueTeam = {
  key: "iam",
  name: "Identity & Access Management",
  repository: "example-org/iam-repo",
  products: ["WSO2 Identity Server"],
  leads: [],
};

beforeEach(() => {
  put.mockReset();
  del.mockReset();
  putSettings.mockReset();
  data = {
    teams: [iam, integration],
    settings: { enabled: true, channel: "both", initialWaitMinutes: 10, intervalMinutes: 10, rounds: 3 },
    canEdit: true,
  };
});

describe("who a P0 Git issue calls", () => {
  it("calls the product's own lead first, then the all-products lead, else nobody", () => {
    expect(leadsFor(integration, "WSO2 Integrator: BI").leads.map((l) => l.name)).toEqual(["Malith"]);
    expect(leadsFor(integration, "wso2 enterprise integrator")).toMatchObject({ how: "all" });
    expect(leadsFor(iam, "WSO2 Identity Server")).toEqual({ leads: [], how: "none" });
  });

  it("times the calls from the issue's creation", () => {
    expect(callTimes({ initialWaitMinutes: 10, intervalMinutes: 10, rounds: 3 })).toEqual([10, 20, 30]);
    expect(callTimes({ initialWaitMinutes: 0, intervalMinutes: 5, rounds: 1 })).toEqual([0]);
  });
});

describe("SmeGitIssueAlertsPanel", () => {
  it("lists the gaps and who each product calls", () => {
    render(<SmeGitIssueAlertsPanel />);
    const gaps = screen.getByRole("list", { name: "SME P0 gaps" });
    expect(within(gaps).getByText("Identity & Access Management: no SME lead for WSO2 Identity Server.")).toBeInTheDocument();
    expect(within(gaps).getByText("Integration lead Malith has no phone number to call.")).toBeInTheDocument();
    expect(screen.getByText(/at 10, 20 and 30 min after the issue is created/)).toBeInTheDocument();
    expect(screen.getByText("nobody: no lead")).toBeInTheDocument();
  });

  it("adds a lead for chosen products", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getAllByRole("button", { name: "+ Add SME lead" })[1]);
    const form = screen.getByRole("group", { name: "Add a Integration SME lead" });
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
    fireEvent.click(within(form).getByRole("button", { name: /Anjana P/ }));
    fireEvent.click(within(form).getByLabelText(/Only/));
    const add = within(form).getByRole("button", { name: "Add lead" });
    expect(add).toBeDisabled(); // a product must be picked
    fireEvent.click(within(form).getByLabelText("WSO2 Integrator"));
    fireEvent.click(add);
    expect(put).toHaveBeenCalledWith(
      { teamKey: "integration", userId: "u-9", products: ["WSO2 Integrator"] },
      expect.anything(),
    );
  });

  it("removes a lead", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Remove Malith as an SME lead" }));
    expect(del).toHaveBeenCalledWith({ teamKey: "integration", userId: "u-2" });
  });

  it("offers no edits to a reader who may not change them", () => {
    data = { ...data, canEdit: false };
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.queryByRole("button", { name: "+ Add SME lead" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Remove/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByLabelText(/First call after/)).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("saves the timing and refuses one out of range", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByText("P1, P2 and P3 call nobody; the issue is still recorded on the case.")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "45" } });
    expect(screen.getByRole("alert")).toHaveTextContent("The gap between calls must be 1 to 30 minutes.");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    expect(screen.getByRole("list", { name: "Call timeline" })).toHaveTextContent("T=40 min · call 3");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith({
      enabled: true,
      channel: "both",
      initialWaitMinutes: 10,
      intervalMinutes: 15,
      rounds: 3,
    });
  });
});

// The panel describes the SME calls; every sentence must be something
// csm-notification-service (internal/smegitissue) actually does.
describe("SmeGitIssueAlertsPanel says only what the calls do", () => {
  it("does not claim a lead on leave is skipped (leave is not checked)", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.queryByText(/leave/i)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.queryByText(/leave/i)).not.toBeInTheDocument();
  });

  it("says only a closed issue stops the calls, not a closed case", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/or the issue is closed\./)).toBeInTheDocument();
    expect(screen.queryByText(/case is closed/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByText(/or the issue is closed\. GitHub is checked every minute\./)).toBeInTheDocument();
    expect(screen.queryByText(/case is closed/)).not.toBeInTheDocument();
  });

  it("names the issue's author, not the engineer, as the comment that does not count", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/a comment from someone other than the issue's author/)).toBeInTheDocument();
    expect(screen.queryByText(/person who opened it/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByText(/a comment from someone other than the issue's author/)).toBeInTheDocument();
    expect(screen.queryByText(/person who opened it/)).not.toBeInTheDocument();
  });

  it("does not promise a Chat card, and keeps a saved 'both' selected", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.queryByRole("radio", { name: "Call and Chat card" })).not.toBeInTheDocument();
    const both = screen.getByRole("radio", { name: "Call (Chat card not sent yet)" });
    expect(both).toBeChecked();
  });
});
