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

import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import type { SmeGitIssueAlerts, SmeGitIssueTeam } from "../utils/smeGitIssueAlerts";

const put = vi.fn();
const del = vi.fn();
const putSettings = vi.fn();
const refetch = vi.fn();
const putReset = vi.fn();
const postTeam = vi.fn();
const patchTeam = vi.fn();
const addMember = vi.fn();
const addReset = vi.fn();
const postReset = vi.fn();
const patchReset = vi.fn();
const leadReset = vi.fn();
let addError: Error | null;
let addPending = false;
// A change of the pending flag reaches a mounted form (as a real mutation's state does).
const addListeners = new Set<() => void>();
const setAddPending = (v: boolean) => act(() => { addPending = v; addListeners.forEach((f) => f()); });
let leadError: Error | null;
let leadPending = false;
let postPending = false;
let patchPending = false;
// When set, useAddSmeMember is the real hook (over the mocked low-level client).
let realAddMember = false;
const delMember = vi.fn();
let postError: Error | null;
let patchError: Error | null;
let delMemberError: Error | null;
const searchRefetch = vi.fn();
let data: SmeGitIssueAlerts | undefined;
let queryError: Error | null;
let putError: Error | null;
let searchError: Error | null;
let searchData: { id: string; firstName: string; lastName: string; email: string }[] | undefined;
// The previous query's results, held while the current query runs.
let searchPlaceholder = false;
const apiGet = vi.fn();
const apiPut = vi.fn();

vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: apiGet, put: apiPut, del: vi.fn() }),
}));
vi.mock("../api/useSmeGitIssueAlerts", async () => {
  const { useState, useEffect } = await import("react");
  const actual = await vi.importActual<typeof import("../api/useSmeGitIssueAlerts")>("../api/useSmeGitIssueAlerts");
  return {
    realUseGet: actual.useGetSmeGitIssueAlerts,
    realUsePutSettings: actual.usePutSmeSettings,
    useGetSmeGitIssueAlerts: () => ({
      isLoading: false,
      isFetching: false,
      isError: !!queryError,
      data,
      error: queryError,
      refetch,
    }),
    useAddSmeMember: (opts?: Parameters<typeof actual.useAddSmeMember>[0]) => {
      // Fixed for the whole of a test, so the hook order never changes.
      if (realAddMember) return actual.useAddSmeMember(opts);
      // eslint-disable-next-line react-hooks/rules-of-hooks
      const [, bump] = useState(0);
      // eslint-disable-next-line react-hooks/rules-of-hooks
      useEffect(() => {
        const f = () => bump((n) => n + 1);
        addListeners.add(f);
        return () => void addListeners.delete(f);
      }, []);
      return { mutate: addMember, reset: addReset, isPending: addPending, error: addError };
    },
    usePutSmeLead: () => ({ mutate: put, reset: leadReset, isPending: leadPending, error: leadError }),
    useDeleteSmeLead: () => ({ mutate: del, isPending: false, error: null }),
    usePostSmeTeam: () => ({ mutate: postTeam, reset: postReset, isPending: postPending, error: postError }),
    usePatchSmeTeam: () => ({ mutate: patchTeam, reset: patchReset, isPending: patchPending, error: patchError }),
    useDeleteSmeMember: () => ({ mutate: delMember, isPending: false, error: delMemberError }),
    // Per-instance pending state, as the real mutation has: a save stays pending
    // for the instance that made it.
    usePutSmeSettings: () => {
      const [pending, setPending] = useState(false);
      return {
        mutate: (body: unknown) => {
          putSettings(body);
          setPending(true);
        },
        reset: putReset,
        isPending: pending,
        isSuccess: false,
        error: putError,
      };
    },
  };
});
vi.mock("@api/useSearchUsersByName", () => ({
  useSearchInternalUsersByName: (q: string) => ({
    isLoading: false,
    isFetching: searchPlaceholder,
    isPlaceholderData: searchPlaceholder,
    isError: !!searchError,
    error: searchError,
    refetch: searchRefetch,
    data: searchError ? undefined : q.length >= 2 ? searchData : [],
  }),
}));

import SmeGitIssueAlertsPanel, { useSmeSettingsState } from "./SmeGitIssueAlertsPanel";
import { callTimes, consequenceText, leadsFor, removalConsequences, smeGaps, smeReadiness } from "../utils/smeGitIssueAlerts";

const integration: SmeGitIssueTeam = {
  key: "integration",
  name: "Integration",
  repository: "example-org/integration-repo",
  products: ["WSO2 Enterprise Integrator", "WSO2 Integrator", "WSO2 Integrator: BI"],
  leads: [
    { userId: "u-1", name: "Hasini", email: "hasini@example.com", products: [], hasPhone: true },
    { userId: "u-2", name: "Malith", email: "malith@example.com", products: ["WSO2 Integrator: BI"], hasPhone: false },
  ],
  members: [
    { userId: "u-1", name: "Hasini", email: "hasini@example.com", hasPhone: true },
    { userId: "u-2", name: "Malith", email: "malith@example.com", hasPhone: false },
    { userId: "u-3", name: "Dilan", email: "dilan@example.com", hasPhone: true },
  ],
};
const iam: SmeGitIssueTeam = {
  key: "iam",
  name: "Identity & Access Management",
  repository: "example-org/iam-repo",
  products: ["WSO2 Identity Server"],
  leads: [],
  members: [],
};

beforeEach(() => {
  put.mockReset();
  del.mockReset();
  putSettings.mockReset();
  refetch.mockReset();
  putReset.mockReset();
  searchRefetch.mockReset();
  postTeam.mockReset();
  patchTeam.mockReset();
  addMember.mockReset();
  addReset.mockReset();
  postReset.mockReset();
  patchReset.mockReset();
  leadReset.mockReset();
  addError = null;
  addPending = false;
  leadError = null;
  leadPending = false;
  postPending = false;
  patchPending = false;
  realAddMember = false;
  delMember.mockReset();
  postError = null;
  patchError = null;
  delMemberError = null;
  queryError = null;
  putError = null;
  searchError = null;
  searchPlaceholder = false;
  searchData = [{ id: "u-9", firstName: "Anjana", lastName: "P", email: "anjana@example.com" }];
  apiGet.mockReset();
  apiPut.mockReset();
  data = {
    teams: [integration, iam],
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

describe("who a P0 Git issue calls, as the readiness counts it", () => {
  it("counts a product as callable only when someone who would be called has a phone", () => {
    expect(smeReadiness([integration, iam])).toEqual({ total: 4, uncallable: 2 });
  });

  it("says which products get worse when a lead is removed", () => {
    expect(removalConsequences(integration, "u-1")).toEqual({
      nobody: ["WSO2 Enterprise Integrator", "WSO2 Integrator"],
      noPhone: [],
    });
    expect(removalConsequences(integration, "u-2")).toEqual({ nobody: [], noPhone: [] });
    const t: SmeGitIssueTeam = {
      ...iam,
      products: ["P1", "P2"],
      leads: [
        { userId: "a", name: "A", email: "", products: [], hasPhone: true },
        { userId: "b", name: "B", email: "", products: [], hasPhone: false },
      ],
    };
    expect(removalConsequences(t, "a")).toEqual({ nobody: [], noPhone: ["P1", "P2"] });
    expect(consequenceText(removalConsequences(t, "a"))).toBe("After this, P1 and P2 call nobody with a phone.");
    expect(consequenceText({ nobody: [], noPhone: [] })).toBe("");
  });

  it("names the repository when removing its last callable all-products lead and no product is mapped", () => {
    const t: SmeGitIssueTeam = {
      ...iam,
      products: [],
      leads: [{ userId: "a", name: "A", email: "a@example.com", products: [], hasPhone: true }],
    };
    expect(removalConsequences(t, "a")).toEqual({ nobody: ["example-org/iam-repo"], noPhone: [] });
    expect(consequenceText(removalConsequences(t, "a"))).toBe("After this, example-org/iam-repo calls nobody.");
  });

  it("gives every gap a stable id, unique across the teams", () => {
    const ids = smeGaps([integration, iam, { ...iam, key: "empty", name: "Empty", products: [] }]).map((g) => g.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids).toContain("integration|leadphone|u-2");
    expect(smeGaps([integration]).map((g) => g.id)).toEqual(smeGaps([integration]).map((g) => g.id));
  });
});

const tabList = () => screen.getByRole("tablist", { name: "SME teams" });
const teamTab = (name: RegExp | string) => within(tabList()).getByRole("tab", { name });
const panel = () => screen.getByRole("tabpanel");
const rowOf = (who: string): HTMLElement =>
  within(panel())
    .getAllByRole("rowheader")
    .find((h) => h.textContent?.startsWith(who))!
    .closest("tr") as HTMLElement;

describe("SME readiness strip", () => {
  it("counts the products that would call nobody with a phone and lists each gap in words", () => {
    render(<SmeGitIssueAlertsPanel />);
    const strip = screen.getByRole("region", { name: "SME P0 alert readiness" });
    expect(strip).toHaveTextContent("⚠ 2 of 4 products would call nobody with a phone");
    const gaps = within(strip).getByRole("list", { name: "SME P0 gaps" });
    // Malith is the only named lead for BI and has no phone: not callable, though a lead exists
    expect(
      within(gaps).getByRole("button", { name: /Integration: WSO2 Integrator: BI has leads, but none with a phone/ }),
    ).toBeInTheDocument();
    expect(
      within(gaps).getByRole("button", { name: /Identity & Access Management: WSO2 Identity Server calls nobody/ }),
    ).toBeInTheDocument();
    expect(within(gaps).getByRole("button", { name: /Integration lead Malith has no phone number/ })).toBeInTheDocument();
  });

  it("does not claim every product is reached when no product is mapped", () => {
    data = { ...data!, teams: [{ ...iam, products: [] }] };
    render(<SmeGitIssueAlertsPanel />);
    const strip = screen.getByRole("region", { name: "SME P0 alert readiness" });
    expect(strip).toHaveTextContent("No products are mapped to the teams' repositories");
    expect(strip).not.toHaveTextContent("every product reaches");
  });

  it("says all is well when every product reaches someone with a phone", () => {
    data = { ...data!, teams: [{ ...integration, leads: [integration.leads[0]] }] };
    render(<SmeGitIssueAlertsPanel />);
    const strip = screen.getByRole("region", { name: "SME P0 alert readiness" });
    expect(strip).toHaveTextContent("✓ every product reaches someone with a phone");
    expect(within(strip).queryByRole("list", { name: "SME P0 gaps" })).not.toBeInTheDocument();
  });

  it("selects the gap's team when the gap is clicked", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(teamTab(/^Integration/)).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("button", { name: /Identity & Access Management: WSO2 Identity Server calls nobody/ }));
    expect(teamTab(/^Identity/)).toHaveAttribute("aria-selected", "true");
    expect(within(panel()).getByRole("heading", { name: "Identity & Access Management" })).toBeInTheDocument();
  });

  it("keeps the rules callout and the switched-off notice", () => {
    data = { ...data!, settings: { ...data!.settings, enabled: false } };
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/at 10, 20 and 30 min after the issue is filed or labelled P0/)).toBeInTheDocument();
    expect(screen.getByText("Calls for P0 Git issues are switched off in Settings.")).toBeInTheDocument();
    expect(
      screen.getByText(/Members and leads are set here\. A lead is picked from the team's members; their phone numbers come from\s+their profiles\./),
    ).toBeInTheDocument();
  });
});

describe("SME team list", () => {
  it("shows each team's text status and lead count, and selects the first team", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(tabList()).toHaveAttribute("aria-orientation", "vertical");
    expect(teamTab(/^Integration/)).toHaveTextContent("2 gaps · 2 leads");
    expect(teamTab(/^Identity/)).toHaveTextContent("1 gap · 0 leads");
    expect(teamTab(/^Integration/)).toHaveAttribute("aria-selected", "true");
  });

  it("says OK for a team with no gaps", () => {
    data = { ...data!, teams: [{ ...integration, leads: [integration.leads[0]] }] };
    render(<SmeGitIssueAlertsPanel />);
    expect(teamTab(/^Integration/)).toHaveTextContent("OK · 1 lead");
  });

  it("moves between teams with the arrow keys", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.keyDown(teamTab(/^Integration/), { key: "ArrowDown" });
    expect(teamTab(/^Identity/)).toHaveAttribute("aria-selected", "true");
    expect(teamTab(/^Identity/)).toHaveFocus();
    fireEvent.keyDown(teamTab(/^Identity/), { key: "ArrowDown" }); // wraps
    expect(teamTab(/^Integration/)).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(teamTab(/^Integration/), { key: "ArrowUp" }); // wraps back
    expect(teamTab(/^Identity/)).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(teamTab(/^Identity/), { key: "Home" });
    expect(teamTab(/^Integration/)).toHaveFocus();
  });

  it("keeps the selected team, by key, when new data arrives", () => {
    const { rerender } = render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(teamTab(/^Identity/));
    data = { ...data!, teams: [{ ...integration, name: "Integration (renamed)" }, { ...iam, name: "IAM renamed" }] };
    rerender(<SmeGitIssueAlertsPanel />);
    expect(teamTab(/^IAM renamed/)).toHaveAttribute("aria-selected", "true");
    // a team that is gone falls back to the first
    data = { ...data!, teams: [integration] };
    rerender(<SmeGitIssueAlertsPanel />);
    expect(teamTab(/^Integration/)).toHaveAttribute("aria-selected", "true");
  });
});

describe("SME team panel", () => {
  it("shows who is called for each product, with the source and a No phone token", () => {
    render(<SmeGitIssueAlertsPanel />);
    const list = within(panel()).getByRole("list", { name: "Who is called for each Integration product" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(3);
    expect(items[0]).toHaveTextContent("WSO2 Enterprise Integrator");
    expect(items[0]).toHaveTextContent("Hasini");
    expect(items[0]).toHaveTextContent("(all-products lead)");
    expect(items[0]).not.toHaveTextContent("No phone");
    expect(items[2]).toHaveTextContent("Nobody with a phone is called");
    expect(items[2]).toHaveTextContent("Malith");
    expect(items[2]).toHaveTextContent("No phone");
    expect(items[2]).toHaveTextContent("(product lead)");
  });

  it("marks a product with nobody to call", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(teamTab(/^Identity/));
    expect(within(panel()).getByText("Nobody is called")).toBeInTheDocument();
    expect(within(panel()).getByText("No members yet. Add the first member.")).toBeInTheDocument();
  });

  it("shows the repository, the mapped products and where they come from", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(within(panel()).getByText("example-org/integration-repo")).toBeInTheDocument();
    expect(within(panel()).getByText("From the product-to-repository mapping")).toBeInTheDocument();
  });

  it("lists the people with role, called for, and phone as text", () => {
    render(<SmeGitIssueAlertsPanel />);
    const table = within(panel()).getByRole("table", { name: "People" });
    expect(within(table).getAllByRole("columnheader").map((h) => h.textContent)).toEqual([
      "Person",
      "Role",
      "Called for",
      "Phone",
      "Actions",
    ]);
    const hasini = within(rowOf("Hasini"));
    expect(hasini.getByText("Lead")).toBeInTheDocument();
    expect(hasini.getByText("All products")).toBeInTheDocument();
    expect(hasini.getByText(/Phone/)).toHaveTextContent("✓ Phone");
    const malith = within(rowOf("Malith"));
    expect(malith.getByText("WSO2 Integrator: BI")).toBeInTheDocument();
    expect(malith.getByText("No phone")).toBeInTheDocument();
    const dilan = within(rowOf("Dilan"));
    expect(dilan.getByText("Member")).toBeInTheDocument();
    expect(dilan.getByText("—")).toBeInTheDocument();
  });

  it("offers a viewer the same layout with no controls and no Actions column", () => {
    data = { ...data!, canEdit: false };
    render(<SmeGitIssueAlertsPanel />);
    expect(within(panel()).getAllByRole("columnheader").map((h) => h.textContent)).toEqual([
      "Person",
      "Role",
      "Called for",
      "Phone",
    ]);
    expect(within(panel()).getByText("Nobody with a phone is called")).toBeInTheDocument();
    for (const name of [/Add SME team/, /Edit team/, /Add member/, /Make lead/, /Edit products/, /Remove/]) {
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
    }
  });

  it("says so when there are no teams, and offers Add SME team to an editor only", () => {
    data = { ...data!, teams: [] };
    const { unmount } = render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText("No SME teams yet. A P0 issue in a repository with no team calls nobody.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "+ Add SME team" })).toBeInTheDocument();
    unmount();
    data = { ...data!, canEdit: false };
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/No SME teams yet/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "+ Add SME team" })).not.toBeInTheDocument();
  });
});

describe("SME leads", () => {
  it("makes a member a lead for all products", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Make lead/ }));
    const editor = screen.getByRole("group", { name: "Make Dilan a lead" });
    expect(within(editor).getByLabelText("All products")).toHaveFocus();
    fireEvent.click(within(editor).getByRole("button", { name: "Save" }));
    expect(put).toHaveBeenCalledWith({ teamKey: "integration", userId: "u-3", products: [] }, expect.anything());
  });

  it("makes a member a lead for chosen products only, needing at least one", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Make lead/ }));
    const editor = screen.getByRole("group", { name: "Make Dilan a lead" });
    fireEvent.click(within(editor).getByLabelText(/Only these/));
    const save = within(editor).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    expect(within(editor).getByText("Pick at least one product.")).toBeInTheDocument();
    fireEvent.click(within(editor).getByLabelText("WSO2 Integrator"));
    fireEvent.click(save);
    expect(put).toHaveBeenCalledWith(
      { teamKey: "integration", userId: "u-3", products: ["WSO2 Integrator"] },
      expect.anything(),
    );
  });

  it("edits a lead's products in place, without removing the lead first", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(within(rowOf("Malith")).getByRole("button", { name: /Edit products/ }));
    const editor = screen.getByRole("group", { name: "Edit products for Malith" });
    expect(within(editor).getByLabelText(/Only these/)).toBeChecked();
    expect(within(editor).getByLabelText("WSO2 Integrator: BI")).toBeChecked();
    fireEvent.click(within(editor).getByLabelText("WSO2 Integrator: BI"));
    fireEvent.click(within(editor).getByLabelText("WSO2 Enterprise Integrator"));
    fireEvent.click(within(editor).getByRole("button", { name: "Save" }));
    expect(put).toHaveBeenCalledWith(
      { teamKey: "integration", userId: "u-2", products: ["WSO2 Enterprise Integrator"] },
      expect.anything(),
    );
    expect(del).not.toHaveBeenCalled();
    expect(delMember).not.toHaveBeenCalled();
  });

  it("cancels an inline editor with Esc and returns focus to the button that opened it", () => {
    render(<SmeGitIssueAlertsPanel />);
    const opener = within(rowOf("Dilan")).getByRole("button", { name: /Make lead/ });
    fireEvent.click(opener);
    const editor = screen.getByRole("group", { name: "Make Dilan a lead" });
    fireEvent.keyDown(editor, { key: "Escape" });
    expect(screen.queryByRole("group", { name: "Make Dilan a lead" })).not.toBeInTheDocument();
    expect(opener).toHaveFocus();
    expect(put).not.toHaveBeenCalled();
  });
});

describe("SME removals", () => {
  it("names the products that would call nobody before removing a lead, and removes on confirm", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(within(rowOf("Hasini")).getByRole("button", { name: /Remove as lead/ }));
    const confirm = screen.getByRole("group", { name: "Confirm removing Hasini" });
    expect(confirm).toHaveTextContent("Remove Hasini as a lead of Integration?");
    expect(confirm).toHaveTextContent("After this, WSO2 Enterprise Integrator and WSO2 Integrator call nobody.");
    expect(within(confirm).getByRole("button", { name: "Remove" })).toHaveFocus();
    fireEvent.click(within(confirm).getByRole("button", { name: "Remove" }));
    expect(del).toHaveBeenCalledWith({ teamKey: "integration", userId: "u-1" }, expect.anything());
  });

  it("asks plainly when nothing gets worse", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Remove from team/ }));
    expect(screen.getByRole("group", { name: "Confirm removing Dilan" })).toHaveTextContent(
      /^Remove Dilan from Integration\?/,
    );
    expect(screen.getByRole("group", { name: "Confirm removing Dilan" })).not.toHaveTextContent("After this");
    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(delMember).toHaveBeenCalledWith({ teamKey: "integration", userId: "u-3" }, expect.anything());
  });

  it("calls nothing when the confirm is cancelled, and focus goes back to the opener", () => {
    render(<SmeGitIssueAlertsPanel />);
    const opener = within(rowOf("Hasini")).getByRole("button", { name: /Remove as lead/ });
    fireEvent.click(opener);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(del).not.toHaveBeenCalled();
    expect(delMember).not.toHaveBeenCalled();
    expect(screen.queryByRole("group", { name: /Confirm removing/ })).not.toBeInTheDocument();
    expect(opener).toHaveFocus();
  });

  it("moves focus to the People heading after a removal", () => {
    delMember.mockImplementation((_v: unknown, o: { onSuccess: () => void }) => o.onSuccess());
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Remove from team/ }));
    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(screen.getByRole("heading", { name: "People" })).toHaveFocus();
  });

  it("does not remove a lead from the team: the button is aria-disabled with the reason in view", () => {
    render(<SmeGitIssueAlertsPanel />);
    const row = within(rowOf("Hasini"));
    const btn = row.getByRole("button", { name: /Remove from team/ });
    expect(btn).toHaveAttribute("aria-disabled", "true");
    expect(row.getByText("Remove as lead first")).toBeInTheDocument();
    fireEvent.click(btn);
    expect(screen.queryByRole("group", { name: /Confirm removing/ })).not.toBeInTheDocument();
    expect(delMember).not.toHaveBeenCalled();
  });

  it("shows a refused removal in the confirm", () => {
    delMemberError = Object.assign(new Error("Dilan is in use."), { status: 409 });
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Remove from team/ }));
    expect(screen.getByRole("alert")).toHaveTextContent("Dilan is in use.");
  });
});

describe("SME members", () => {
  const openAdd = () => {
    fireEvent.click(screen.getByRole("button", { name: "+ Add member" }));
    return screen.getByRole("group", { name: "Add a Integration SME team member" });
  };
  const pickAnjana = (form: HTMLElement) => {
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
    fireEvent.click(within(form).getByRole("button", { name: /Anjana P/ }));
  };

  it("adds a member found by search", () => {
    render(<SmeGitIssueAlertsPanel />);
    const form = openAdd();
    expect(within(form).getByLabelText("Person")).toHaveFocus();
    pickAnjana(form);
    fireEvent.click(within(form).getByRole("button", { name: "Add member" }));
    expect(addMember).toHaveBeenCalledWith({ teamKey: "integration", userId: "u-9" }, expect.anything());
    expect(put).not.toHaveBeenCalled();
  });

  it("with 'Also make them a lead', sends the chosen products with the member in one mutation", () => {
    render(<SmeGitIssueAlertsPanel />);
    const form = openAdd();
    pickAnjana(form);
    fireEvent.click(within(form).getByLabelText("Also make them a lead"));
    fireEvent.click(within(form).getByLabelText(/Only these/));
    expect(within(form).getByRole("button", { name: "Add member" })).toBeDisabled();
    fireEvent.click(within(form).getByLabelText("WSO2 Integrator"));
    fireEvent.click(within(form).getByRole("button", { name: "Add member" }));
    // One mutation carries both writes (see the regression test below for their order).
    expect(addMember).toHaveBeenCalledWith(
      { teamKey: "integration", userId: "u-9", lead: { products: ["WSO2 Integrator"] } },
      expect.anything(),
    );
    expect(put).not.toHaveBeenCalled();
  });

  it("does not offer a person who is already a member", () => {
    integration.members.push({ userId: "u-9", name: "Anjana P", email: "anjana@example.com", hasPhone: true });
    try {
      render(<SmeGitIssueAlertsPanel />);
      const form = openAdd();
      fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
      expect(within(form).queryByRole("button", { name: /Anjana P/ })).not.toBeInTheDocument();
      expect(within(form).getByText("Everyone found is already on the team")).toBeInTheDocument();
    } finally {
      integration.members.pop();
    }
  });

  it("does not offer the previous search's results while the new search runs", () => {
    searchPlaceholder = true;
    render(<SmeGitIssueAlertsPanel />);
    const form = openAdd();
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "dil" } });
    expect(within(form).queryByRole("button", { name: /Anjana P/ })).not.toBeInTheDocument();
    expect(within(form).getByText("Searching…")).toBeInTheDocument();
    expect(within(form).queryByText(/Nobody found|already on the team/)).not.toBeInTheDocument();
  });

  it("shows a failed search with Retry", () => {
    searchError = new Error("search is down");
    render(<SmeGitIssueAlertsPanel />);
    const form = openAdd();
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
    expect(within(form).getByRole("alert")).toHaveTextContent("Could not search for people. search is down");
    expect(within(form).queryByText("Nobody found")).not.toBeInTheDocument();
    fireEvent.click(within(form).getByRole("button", { name: "Retry" }));
    expect(searchRefetch).toHaveBeenCalled();
  });

  it("cancels with Esc and returns focus to + Add member", () => {
    render(<SmeGitIssueAlertsPanel />);
    const form = openAdd();
    fireEvent.keyDown(form, { key: "Escape" });
    expect(screen.queryByRole("group", { name: "Add a Integration SME team member" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "+ Add member" })).toHaveFocus();
  });
});

describe("SME team dialogs", () => {
  it("adds a team: suggests the key, refuses a bad repository with a reason, posts, shows the 409", () => {
    postError = Object.assign(new Error("The repository is already used by the Integration team."), { status: 409 });
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add an SME team" });
    fireEvent.change(within(dlg).getByLabelText("Name"), { target: { value: " API  Management & Gateway" } });
    expect(within(dlg).getByLabelText("Key")).toHaveValue("api-management-gateway");
    const save = within(dlg).getByRole("button", { name: "Save" });
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "not a repo" } });
    expect(save).toBeDisabled();
    expect(within(dlg).getByText("The repository must be written as owner/repo.")).toBeInTheDocument();
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "example-org/apim-repo" } });
    expect(save).toBeEnabled();
    fireEvent.click(save);
    expect(postTeam).toHaveBeenCalledWith(
      { name: "API  Management & Gateway", key: "api-management-gateway", repository: "example-org/apim-repo" },
      expect.anything(),
    );
    expect(within(dlg).getByRole("alert")).toHaveTextContent("The repository is already used by the Integration team.");
  });

  it("states why Save is disabled before anything is typed", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add an SME team" });
    expect(within(dlg).getByRole("button", { name: "Save" })).toBeDisabled();
    expect(within(dlg).getByText("Fill in the name and the repository to save.")).toBeInTheDocument();
  });

  it("stops suggesting the key once the user edits it", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add an SME team" });
    fireEvent.change(within(dlg).getByLabelText("Key"), { target: { value: "mine" } });
    fireEvent.change(within(dlg).getByLabelText("Name"), { target: { value: "Something Else" } });
    expect(within(dlg).getByLabelText("Key")).toHaveValue("mine");
  });

  it("selects the new team once it is created", () => {
    const apim: SmeGitIssueTeam = {
      key: "apim",
      name: "API Management",
      repository: "example-org/apim-repo",
      products: ["WSO2 API Manager"],
      leads: [],
      members: [],
    };
    const { rerender } = render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add an SME team" });
    fireEvent.change(within(dlg).getByLabelText("Name"), { target: { value: "API Management" } });
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "example-org/apim-repo" } });
    fireEvent.click(within(dlg).getByRole("button", { name: "Save" }));
    act(() => postTeam.mock.calls[0][1].onSuccess(apim));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    data = { ...data!, teams: [...data!.teams, apim] };
    rerender(<SmeGitIssueAlertsPanel />);
    expect(teamTab(/^API Management/)).toHaveAttribute("aria-selected", "true");
  });

  it("edits a team and sends only what changed; the key is read-only", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Edit team" }));
    const dlg = screen.getByRole("dialog", { name: "Edit Integration" });
    expect(within(dlg).getByLabelText("Key")).toHaveAttribute("readonly");
    expect(within(dlg).getByText("The key can't be changed")).toBeInTheDocument();
    const save = within(dlg).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "example-org/new-repo" } });
    expect(save).toBeEnabled();
    fireEvent.click(save);
    expect(patchTeam).toHaveBeenCalledWith({ teamKey: "integration", repository: "example-org/new-repo" }, expect.anything());
    patchTeam.mockReset();
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "example-org/integration-repo" } });
    fireEvent.change(within(dlg).getByLabelText("Name"), { target: { value: "Integration team" } });
    fireEvent.click(save);
    expect(patchTeam).toHaveBeenCalledWith({ teamKey: "integration", name: "Integration team" }, expect.anything());
  });

  it("sends only the name after a refresh changed the repository while the dialog was open", () => {
    const { rerender } = render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Edit team" }));
    data = { ...data!, teams: [{ ...integration, repository: "example-org/moved-repo" }, iam] };
    rerender(<SmeGitIssueAlertsPanel />);
    const dlg = screen.getByRole("dialog", { name: "Edit Integration" });
    fireEvent.change(within(dlg).getByLabelText("Name"), { target: { value: "Integration team" } });
    fireEvent.click(within(dlg).getByRole("button", { name: "Save" }));
    expect(patchTeam).toHaveBeenCalledWith({ teamKey: "integration", name: "Integration team" }, expect.anything());
  });

  it("shows the server's refusal inside the Edit dialog", () => {
    patchError = new Error("The repository is already used by the IAM team.");
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Edit team" }));
    expect(within(screen.getByRole("dialog")).getByRole("alert")).toHaveTextContent("already used by the IAM team");
  });
});

describe("SmeGitIssueAlertsPanel after a failed refresh", () => {
  it("keeps the forms and shows a small notice with Try again when a refetch fails", () => {
    queryError = new Error("network down");
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByRole("button", { name: "+ Add member" })).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Could not refresh the SME alert chain");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(refetch).toHaveBeenCalled();
  });

  it("shows the full error only when there is no data at all", () => {
    queryError = new Error("boom");
    data = undefined;
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/Could not load the SME alert chain\. boom/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "+ Add member" })).not.toBeInTheDocument();
  });
});

describe("SmeGitIssueAlertsPanel Settings", () => {
  it("offers a reader no edits to the settings", () => {
    data = { ...data!, canEdit: false };
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByLabelText(/First call after/)).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("saves the timing and refuses one out of range", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByText(/Filed from a case, or opened on GitHub with the P0 label/)).toBeInTheDocument();
    expect(screen.getByText(/P1, P2\s+and P3 call nobody/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "45" } });
    expect(screen.getByRole("alert")).toHaveTextContent("The gap between calls must be a whole number of minutes, 1 to 30.");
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

  it("says a P0 issue opened on GitHub calls too, not only one filed from a case", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByRole("heading", { name: "SME P0 Git issue alert chain" })).toBeInTheDocument();
    expect(screen.getByText(/is filed from a case, or opened on GitHub with the P0 label/)).toBeInTheDocument();
    expect(screen.getByText(/after the issue is filed or labelled P0, then it ends\./)).toBeInTheDocument();
    expect(screen.queryByText(/CRE cases|case Git issues|opens a P0 Git issue from a case/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByText("Calls for P0 Git issues")).toBeInTheDocument();
    expect(screen.queryByText(/case Git issues/)).not.toBeInTheDocument();
  });

  it("says only a closed issue stops the calls, not a closed case, and that GitHub's webhooks are needed", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/or the issue is closed\./)).toBeInTheDocument();
    expect(screen.getByText(/This needs GitHub's webhooks to be set up; without them, every round is called\./)).toBeInTheDocument();
    expect(screen.queryByText(/case is closed/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByText(/or the issue is closed\. Checked every minute, from what GitHub's webhooks report/)).toBeInTheDocument();
    expect(screen.getByText(/without the repository's, every round is called\./)).toBeInTheDocument();
    expect(screen.getByText(/Without the organization's, only closing the issue stops the calls/)).toBeInTheDocument();
    expect(screen.queryByText(/case is closed/)).not.toBeInTheDocument();
  });

  // csm-notification-service's flow stops on allOf [issueAssigned,
  // issueInProgress] or issueClosed, read from entity-service's record of the
  // webhooks: a comment no longer counts, and there is no token-based check.
  it("names an assignee and the board's In Progress Status, not a comment, as what stops the calls", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/the issue is assigned and its Status is In Progress on a project board/)).toBeInTheDocument();
    expect(screen.queryByText(/comment/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/GitHub check/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    // "and" is bold in Settings, so the sentence spans elements: match the halves.
    expect(screen.getByText(/The issue is assigned/)).toHaveTextContent(
      "The issue is assigned and its Status is In Progress on a project board, or the issue is closed.",
    );
    expect(screen.queryByText(/comment from someone other than/)).not.toBeInTheDocument();
    expect(screen.queryByText(/GitHub check/)).not.toBeInTheDocument();
  });

  it("does not promise a Chat card, and keeps a saved 'both' selected", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.queryByRole("radio", { name: "Call and Chat card" })).not.toBeInTheDocument();
    const both = screen.getByRole("radio", { name: "Call (Chat card not sent yet)" });
    expect(both).toBeChecked();
  });
});


const settingsTab = () => fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
const chainTab = () => fireEvent.click(screen.getByRole("tab", { name: "Who gets alerts" }));
const SAVED = "2026-12-01T10:00:00.123456Z";
const saved = (over: Partial<SmeGitIssueAlerts["settings"]> = {}) => ({
  enabled: true,
  channel: "both" as const,
  initialWaitMinutes: 10,
  intervalMinutes: 10,
  rounds: 3,
  updatedOn: SAVED,
  ...over,
});


describe("SmeGitIssueAlertsPanel Settings draft", () => {
  it("keeps an unsaved edit when switching to Who gets alerts and back", () => {
    render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    chainTab();
    settingsTab();
    expect(screen.getByLabelText(/Call again every/)).toHaveValue(15);
    expect(screen.getByText("You have changes that are not saved yet.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(screen.getByLabelText(/Call again every/)).toHaveValue(10);
  });

  it("makes an untouched draft follow refreshed settings", () => {
    data!.settings = saved();
    const { rerender } = render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    data = { ...data!, settings: saved({ rounds: 5, updatedOn: "2026-12-01T11:00:00.5Z" }) };
    rerender(<SmeGitIssueAlertsPanel />);
    expect(screen.getByLabelText(/Number of calls/)).toHaveValue(5);
  });

  it("keeps an edited draft when the saved settings change underneath", () => {
    data!.settings = saved();
    const { rerender } = render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    data = { ...data!, settings: saved({ rounds: 5, updatedOn: "2026-12-01T11:00:00.5Z" }) };
    rerender(<SmeGitIssueAlertsPanel />);
    expect(screen.getByLabelText(/Call again every/)).toHaveValue(15);
    // the edit is still based on the row it started from
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith(
      expect.objectContaining({ intervalMinutes: 15, rounds: 3, expectedUpdatedOn: SAVED }),
    );
  });

  it.each([
    ["First call after", "5.5"],
    ["Call again every", "2.5"],
    ["Number of calls", "2.5"],
  ])("keeps Save disabled for a fractional %s", (label, value) => {
    render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    fireEvent.change(screen.getByLabelText(new RegExp(label)), { target: { value } });
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(screen.getByRole("alert")).toBeInTheDocument();
  });

  it("sends expectedUpdatedOn with the save, and omits it when never saved", () => {
    data!.settings = saved();
    const { unmount } = render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith({
      enabled: true,
      channel: "both",
      initialWaitMinutes: 10,
      intervalMinutes: 15,
      rounds: 3,
      expectedUpdatedOn: SAVED,
    });
    unmount();
    putSettings.mockReset();
    data!.settings = saved({ updatedOn: "" });
    render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings.mock.calls[0][0]).not.toHaveProperty("expectedUpdatedOn");
  });

  it("keeps the draft, the 409 message and Reload when the reload fails", async () => {
    putError = Object.assign(new Error("Settings were changed by Hasini at 10:05."), { status: 409 });
    refetch.mockResolvedValue({ isSuccess: false, isError: true });
    render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    expect(screen.getByRole("alert")).toHaveTextContent("Settings were changed by Hasini at 10:05.");
    expect(putReset).not.toHaveBeenCalled(); // an edit does not hide a conflict
    expect(screen.getByLabelText(/Call again every/)).toHaveValue(15);
    fireEvent.click(screen.getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(refetch).toHaveBeenCalled());
    await Promise.resolve();
    expect(screen.getByLabelText(/Call again every/)).toHaveValue(15);
    expect(screen.getByRole("alert")).toHaveTextContent("Settings were changed by Hasini at 10:05.");
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
    expect(putReset).not.toHaveBeenCalled();
  });

  it("resets the draft and the conflict once a reload succeeds", async () => {
    putError = Object.assign(new Error("Settings were changed by Hasini at 10:05."), { status: 409 });
    refetch.mockImplementation(async () => {
      data = { ...data!, settings: saved({ intervalMinutes: 20, updatedOn: "2026-12-01T11:00:00.5Z" }) };
      return { isSuccess: true, isError: false };
    });
    render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(screen.getByLabelText(/Call again every/)).toHaveValue(20));
    expect(putReset).toHaveBeenCalled();
  });

  it("locks the form while a Reload is in flight, so an edit can't be dropped when it lands", async () => {
    putError = Object.assign(new Error("Settings were changed by Hasini at 10:05."), { status: 409 });
    let finish: (r: { isSuccess: boolean; isError: boolean }) => void = () => {};
    refetch.mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = (r) => {
            data = { ...data!, settings: saved({ intervalMinutes: 20, updatedOn: "2026-12-01T11:00:00.5Z" }) };
            resolve(r);
          };
        }),
    );
    render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Reloading…" })).toBeDisabled());
    for (const r of screen.getAllByRole("radio")) expect(r).toBeDisabled();
    for (const n of screen.getAllByRole("spinbutton")) expect(n).toBeDisabled();
    expect(screen.getByRole("button", { name: "Discard" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await act(async () => finish({ isSuccess: true, isError: false }));
    await waitFor(() => expect(screen.getByLabelText(/Call again every/)).toHaveValue(20));
    expect(screen.getByLabelText(/Call again every/)).not.toBeDisabled();
  });

  it("disables every setting and Discard while a save is in flight, and keeps Save off after switching views", () => {
    render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledTimes(1);
    const locked = () => {
      for (const r of screen.getAllByRole("radio")) expect(r).toBeDisabled();
      for (const n of screen.getAllByRole("spinbutton")) expect(n).toBeDisabled();
      expect(screen.getByRole("button", { name: "Discard" })).toBeDisabled();
      expect(screen.getByRole("button", { name: "Saving…" })).toBeDisabled();
    };
    locked();
    chainTab();
    settingsTab();
    locked(); // the pending save belongs to the panel, not to the Settings view
    expect(putSettings).toHaveBeenCalledTimes(1);
  });

  it("offers no Reload for an ordinary save failure, and clears it on the next edit", () => {
    putError = new Error("nope");
    render(<SmeGitIssueAlertsPanel />);
    settingsTab();
    expect(screen.queryByRole("button", { name: "Reload" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    expect(putReset).toHaveBeenCalled();
  });
});

describe("review findings: add member with a lead", () => {
  const openAdd = () => {
    fireEvent.click(screen.getByRole("button", { name: "+ Add member" }));
    return screen.getByRole("group", { name: "Add a Integration SME team member" });
  };
  const pickAnjana = (form: HTMLElement) => {
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
    fireEvent.click(within(form).getByRole("button", { name: /Anjana P/ }));
  };
  const withClient = (ui: ReactNode) => (
    <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}>{ui}</QueryClientProvider>
  );

  it("still writes the lead when the editor switches teams before the member request lands", async () => {
    realAddMember = true;
    let resolveMember: (v: unknown) => void = () => {};
    apiPut.mockImplementationOnce(() => new Promise((r) => (resolveMember = r)));
    apiPut.mockResolvedValue({});
    render(withClient(<SmeGitIssueAlertsPanel />));
    const form = openAdd();
    pickAnjana(form);
    fireEvent.click(within(form).getByLabelText("Also make them a lead"));
    fireEvent.click(within(form).getByRole("button", { name: "Add member" }));
    await waitFor(() => expect(apiPut).toHaveBeenCalledTimes(1));
    expect(apiPut.mock.calls[0][0]).toBe("/team-schedule/sme-git-issue-alerts/teams/integration/members/u-9");
    // The form is gone with the team it belonged to.
    fireEvent.click(teamTab(/^Identity/));
    expect(screen.queryByRole("group", { name: "Add a Integration SME team member" })).not.toBeInTheDocument();
    await act(async () => resolveMember({}));
    await waitFor(() => expect(apiPut).toHaveBeenCalledTimes(2));
    expect(apiPut.mock.calls[1]).toEqual([
      "/team-schedule/sme-git-issue-alerts/teams/integration/leads/u-9",
      { products: [] },
    ]);
  });

  it("reports a lead write that fails after the editor switched teams, naming the team and person", async () => {
    realAddMember = true;
    let resolveMember: (v: unknown) => void = () => {};
    apiPut.mockImplementationOnce(() => new Promise((r) => (resolveMember = r)));
    apiPut.mockRejectedValueOnce(new Error("lead refused"));
    render(withClient(<SmeGitIssueAlertsPanel />));
    const form = openAdd();
    pickAnjana(form);
    fireEvent.click(within(form).getByLabelText("Also make them a lead"));
    fireEvent.click(within(form).getByRole("button", { name: "Add member" }));
    await waitFor(() => expect(apiPut).toHaveBeenCalledTimes(1));
    fireEvent.click(teamTab(/^Identity/));
    await act(async () => resolveMember({}));
    expect(await screen.findByText(/as a member, but could not make them a lead\. lead refused/)).toHaveTextContent(
      "Added the person to Integration as a member, but could not make them a lead. lead refused",
    );
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByText(/could not make them a lead/)).not.toBeInTheDocument();
  });

  it("says the member was added when only the lead write fails, and keeps that through unrelated edits", async () => {
    realAddMember = true;
    apiPut.mockResolvedValueOnce({});
    apiPut.mockRejectedValueOnce(new Error("lead refused"));
    render(withClient(<SmeGitIssueAlertsPanel />));
    const form = openAdd();
    pickAnjana(form);
    fireEvent.click(within(form).getByLabelText("Also make them a lead"));
    fireEvent.click(within(form).getByRole("button", { name: "Add member" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(
      "Added as a member, but could not make them a lead. lead refused",
    );
    fireEvent.click(within(form).getByLabelText(/Only these/));
    expect(within(form).getByRole("alert")).toHaveTextContent("Added as a member, but could not make them a lead.");
  });
});

describe("review findings: refusals clear when the input changes", () => {
  it("clears the Add team refusal when a field is edited", () => {
    postError = Object.assign(new Error("The repository is already used."), { status: 409 });
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add an SME team" });
    expect(postReset).not.toHaveBeenCalled();
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "example-org/other" } });
    expect(postReset).toHaveBeenCalledTimes(1);
  });

  it("clears the Edit team refusal when a field is edited", () => {
    patchError = new Error("The repository is already used by the IAM team.");
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Edit team" }));
    fireEvent.change(within(screen.getByRole("dialog")).getByLabelText("Name"), { target: { value: "Integration 2" } });
    expect(patchReset).toHaveBeenCalledTimes(1);
  });

  it("clears the lead editor's refusal when the scope is changed", () => {
    leadError = new Error("refused");
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Make lead/ }));
    fireEvent.click(screen.getByLabelText(/Only these/));
    expect(leadReset).toHaveBeenCalled();
  });

  it("clears an ordinary Add member refusal on an edit, but not the partial-success message", () => {
    addError = new Error("nope");
    const { unmount } = render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add member" }));
    fireEvent.click(screen.getByLabelText("Also make them a lead"));
    expect(addReset).toHaveBeenCalledTimes(1);
    unmount();
    addReset.mockReset();
    addError = Object.assign(new Error("lead refused"), { memberAdded: true });
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add member" }));
    fireEvent.click(screen.getByLabelText("Also make them a lead"));
    expect(addReset).not.toHaveBeenCalled();
    expect(screen.getByRole("alert")).toHaveTextContent("Added as a member, but could not make them a lead. lead refused");
  });
});

describe("review findings: SME settings draft above the family switch", () => {
  it("keeps an unsaved SME edit when switching to another family and back", () => {
    // What CasePagingTab does: the state is held above the conditional panel.
    function Tabs() {
      const state = useSmeSettingsState(true);
      const [family, setFamily] = useState<"SME" | "SRE">("SME");
      return (
        <>
          <button onClick={() => setFamily("SRE")}>to SRE</button>
          <button onClick={() => setFamily("SME")}>to SME</button>
          {family === "SME" ? <SmeGitIssueAlertsPanel settingsState={state} /> : <div>SRE tab</div>}
        </>
      );
    }
    render(<Tabs />);
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "to SRE" }));
    expect(screen.queryByLabelText(/Call again every/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "to SME" }));
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByLabelText(/Call again every/)).toHaveValue(15);
    expect(screen.getByText("You have changes that are not saved yet.")).toBeInTheDocument();
  });
});

describe("review findings: required team fields", () => {
  it("marks Name, Key and Repository required in Add team, and Name and Repository in Edit team", () => {
    const { unmount } = render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add an SME team" });
    for (const l of ["Name", "Key", "Repository"]) expect(within(dlg).getByLabelText(l)).toBeRequired();
    // The custom reason is still the one shown, not the browser's.
    expect(within(dlg).getByText("Fill in the name and the repository to save.")).toBeInTheDocument();
    unmount();
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Edit team" }));
    const edit = screen.getByRole("dialog");
    expect(within(edit).getByLabelText("Name")).toBeRequired();
    expect(within(edit).getByLabelText("Repository")).toBeRequired();
    expect(within(edit).getByLabelText("Key")).not.toBeRequired();
  });
});

describe("review findings: fields lock while their request is pending", () => {
  it("locks the lead scope editor while its save is pending", () => {
    leadPending = true;
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Make lead/ }));
    const group = screen.getByRole("group", { name: /Make Dilan a lead/ });
    for (const r of within(group).getAllByRole("radio")) expect(r).toBeDisabled();
    for (const c of within(group).getAllByRole("checkbox")) expect(c).toBeDisabled();
  });

  it("locks the Add member form while the add is pending", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add member" }));
    const form = screen.getByRole("group", { name: "Add a Integration SME team member" });
    fireEvent.click(within(form).getByLabelText("Also make them a lead"));
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
    fireEvent.click(within(form).getByRole("button", { name: /Anjana P/ }));
    expect(within(form).getByLabelText(/Only these/)).toBeEnabled();
    setAddPending(true);
    expect(within(form).getByLabelText("Also make them a lead")).toBeDisabled();
    expect(within(form).getByRole("button", { name: "Change" })).toBeDisabled();
    for (const r of within(form).getAllByRole("radio")) expect(r).toBeDisabled();
    for (const c of within(form).getAllByRole("checkbox")) expect(c).toBeDisabled();
    // Before a person is picked, the search box locks too.
    setAddPending(false);
    fireEvent.click(within(form).getByRole("button", { name: "Change" }));
    setAddPending(true);
    expect(within(form).getByLabelText("Person")).toBeDisabled();
  });

  it("locks the Add team and Edit team dialogs while their save is pending", () => {
    postPending = true;
    patchPending = true;
    const { unmount } = render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "+ Add SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add an SME team" });
    for (const l of ["Name", "Key", "Repository"]) expect(within(dlg).getByLabelText(l)).toBeDisabled();
    unmount();
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Edit team" }));
    const edit = screen.getByRole("dialog");
    expect(within(edit).getByLabelText("Name")).toBeDisabled();
    expect(within(edit).getByLabelText("Repository")).toBeDisabled();
  });
});

describe("review findings: People table and the all-products leads", () => {
  it("caps the Person column so a long email cannot push the other columns out", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(within(panel()).getByRole("columnheader", { name: "Person" })).toHaveClass("sme-who");
    for (const h of within(panel()).getAllByRole("rowheader")) expect(h).toHaveClass("sme-who");
  });

  it("says the all-products leads are still called when no product is mapped, and nobody only when there are none", () => {
    const unmapped: SmeGitIssueTeam = { ...integration, products: [] };
    data!.teams = [unmapped, { ...iam, products: [] }];
    const { unmount } = render(<SmeGitIssueAlertsPanel />);
    expect(within(panel()).getByText(/calls the team's all-products leads: Hasini\./)).toBeInTheDocument();
    expect(within(panel()).queryByText(/calls nobody/)).not.toBeInTheDocument();
    unmount();
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(teamTab(/^Identity/));
    expect(within(panel()).getByText(/No product is mapped to example-org\/iam-repo, so a P0 issue there calls nobody\./)).toBeInTheDocument();
  });
});

describe("useSmeGitIssueAlerts hooks", () => {
  const wrapper = (qc: QueryClient) =>
    function W({ children }: { children: ReactNode }) {
      return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
    };
  const client = () => new QueryClient({ defaultOptions: { queries: { retry: false } } });

  it("treats a null response (a 404) as a load error, and an empty team list as valid", async () => {
    const { realUseGet } = (await import("../api/useSmeGitIssueAlerts")) as unknown as {
      realUseGet: typeof import("../api/useSmeGitIssueAlerts").useGetSmeGitIssueAlerts;
    };
    apiGet.mockResolvedValueOnce(null);
    const bad = renderHook(() => realUseGet(), { wrapper: wrapper(client()) });
    await waitFor(() => expect(bad.result.current.isError).toBe(true));
    expect(bad.result.current.data).toBeUndefined();

    apiGet.mockResolvedValueOnce({ teams: [], settings: saved(), canEdit: true });
    const ok = renderHook(() => realUseGet(), { wrapper: wrapper(client()) });
    await waitFor(() => expect(ok.result.current.isSuccess).toBe(true));
    expect(ok.result.current.data?.teams).toEqual([]);
  });

  it("writes the saved settings into the cache even when the refetch fails", async () => {
    const { realUseGet, realUsePutSettings } = (await import("../api/useSmeGitIssueAlerts")) as unknown as {
      realUseGet: typeof import("../api/useSmeGitIssueAlerts").useGetSmeGitIssueAlerts;
      realUsePutSettings: typeof import("../api/useSmeGitIssueAlerts").usePutSmeSettings;
    };
    const NEW = "2026-12-01T12:00:00.9Z";
    apiGet.mockResolvedValueOnce({ teams: [iam], settings: saved(), canEdit: true });
    apiGet.mockRejectedValue(new Error("refetch failed"));
    apiPut.mockResolvedValueOnce(saved({ intervalMinutes: 15, updatedOn: NEW }));
    const h = renderHook(() => ({ get: realUseGet(), put: realUsePutSettings() }), { wrapper: wrapper(client()) });
    await waitFor(() => expect(h.result.current.get.isSuccess).toBe(true));
    h.result.current.put.mutate({ enabled: true, channel: "both", initialWaitMinutes: 10, intervalMinutes: 15, rounds: 3, expectedUpdatedOn: SAVED });
    await waitFor(() => expect(h.result.current.put.isSuccess).toBe(true));
    expect(h.result.current.get.data?.settings).toMatchObject({ intervalMinutes: 15, updatedOn: NEW });
    expect(h.result.current.get.data?.teams).toEqual([iam]);
  });
});
