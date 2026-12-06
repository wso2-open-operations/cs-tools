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


// The SME Git issue teams section of the Rota Settings tab: teams, members and
// leads. A lead is called for the whole team (no product scope).

import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import type { SmeGitIssueTeam } from "../utils/smeGitIssueAlerts";

const put = vi.fn();
const del = vi.fn();
const postTeam = vi.fn();
const patchTeam = vi.fn();
const addMember = vi.fn();
const addReset = vi.fn();
const postReset = vi.fn();
const patchReset = vi.fn();
const leadReset = vi.fn();
const delMember = vi.fn();
const searchRefetch = vi.fn();
let addError: Error | null;
let addPending = false;
const addListeners = new Set<() => void>();
const setAddPending = (v: boolean) =>
  act(() => {
    addPending = v;
    addListeners.forEach((f) => f());
  });
let leadError: Error | null;
let leadPending = false;
let postPending = false;
let patchPending = false;
let realAddMember = false;
let postError: Error | null;
let patchError: Error | null;
let delMemberError: Error | null;
let searchError: Error | null;
let searchData: { id: string; firstName: string; lastName: string; email: string }[] | undefined;
let searchPlaceholder = false;
const apiPut = vi.fn();

vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: vi.fn(), put: apiPut, del: vi.fn() }),
}));
vi.mock("../api/useSmeGitIssueAlerts", async () => {
  const { useState, useEffect } = await import("react");
  const actual = await vi.importActual<typeof import("../api/useSmeGitIssueAlerts")>("../api/useSmeGitIssueAlerts");
  return {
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

import SmeTeamsView from "./SmeTeamsView";

const integration: SmeGitIssueTeam = {
  key: "integration",
  name: "Integration",
  repository: "example-org/integration-repo",
  products: ["WSO2 Integrator"],
  leads: [
    { userId: "u-1", name: "Hasini", email: "hasini@example.com", products: [], hasPhone: true },
    { userId: "u-2", name: "Malith", email: "malith@example.com", products: [], hasPhone: false },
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

let teams: SmeGitIssueTeam[];
let canEdit: boolean;
const view = () => <SmeTeamsView teams={teams} canEdit={canEdit} />;

beforeEach(() => {
  for (const f of [put, del, postTeam, patchTeam, addMember, addReset, postReset, patchReset, leadReset, delMember, searchRefetch, apiPut]) {
    f.mockReset();
  }
  addError = null;
  addPending = false;
  leadError = null;
  leadPending = false;
  postPending = false;
  patchPending = false;
  realAddMember = false;
  postError = null;
  patchError = null;
  delMemberError = null;
  searchError = null;
  searchPlaceholder = false;
  searchData = [{ id: "u-9", firstName: "Anjana", lastName: "P", email: "anjana@example.com" }];
  teams = [integration, iam];
  canEdit = true;
});

const tabList = () => screen.getByRole("tablist", { name: "SME teams" });
const teamTab = (name: RegExp | string) => within(tabList()).getByRole("tab", { name });
const panel = () => screen.getByRole("tabpanel");
const rowOf = (who: string): HTMLElement =>
  within(panel())
    .getAllByRole("rowheader")
    .find((h) => h.textContent?.startsWith(who))!
    .closest("tr") as HTMLElement;

describe("Product SMEs section", () => {
  it("is named Product SMEs, says what calls them, and explains who is called", () => {
    render(view());
    const sec = screen.getByRole("region", { name: "Product SMEs" });
    // A sub-section of Team members, beside the Cloud SMEs.
    expect(within(sec).getByRole("heading", { level: 4, name: "Product SMEs" })).toBeInTheDocument();
    expect(sec).toHaveTextContent("CRE cases");
    expect(sec).not.toHaveTextContent("P0 Git issues");
    expect(sec).toHaveTextContent("calls the team's SME roster: L1 at the first call, then L2, then L3");
    expect(sec).toHaveTextContent("The team's leads are called when nobody is rostered, or nobody holds L3.");
    // Leads are for the whole team: nothing is scoped to some products.
    expect(sec).not.toHaveTextContent(/for (some|all) products|products? scope/i);
  });
});

describe("SME team list", () => {
  it("shows each team's member and lead counts, and selects the first team", () => {
    render(view());
    expect(tabList()).toHaveAttribute("aria-orientation", "vertical");
    expect(teamTab(/^Integration/)).toHaveTextContent("3 members · 2 leads");
    expect(teamTab(/^Identity/)).toHaveTextContent("0 members · no lead");
    expect(teamTab(/^Integration/)).toHaveAttribute("aria-selected", "true");
  });

  it("moves between teams with the arrow keys", () => {
    render(view());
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
    const { rerender } = render(view());
    fireEvent.click(teamTab(/^Identity/));
    teams = [{ ...integration, name: "Integration (renamed)" }, { ...iam, name: "IAM renamed" }];
    rerender(view());
    expect(teamTab(/^IAM renamed/)).toHaveAttribute("aria-selected", "true");
    teams = [integration];
    rerender(view());
    expect(teamTab(/^Integration/)).toHaveAttribute("aria-selected", "true");
  });
});

describe("SME team panel", () => {
  it("shows the repository and Edit team, and no product mapping", () => {
    render(view());
    expect(within(panel()).getByRole("heading", { name: "Integration" })).toBeInTheDocument();
    expect(within(panel()).getByText("example-org/integration-repo")).toBeInTheDocument();
    expect(within(panel()).getByRole("button", { name: "Edit team" })).toBeInTheDocument();
    expect(within(panel()).queryByText(/WSO2 Integrator/)).not.toBeInTheDocument();
  });

  it("warns that a team with no lead calls nobody when nobody is rostered or nobody holds L3", () => {
    render(view());
    fireEvent.click(teamTab(/^Identity/));
    expect(
      within(panel()).getByText(
        "No lead: when nobody is rostered, or nobody holds L3, a P0 issue in example-org/iam-repo calls nobody.",
      ),
    ).toBeInTheDocument();
    expect(within(panel()).getByText("No members yet. Add the first member.")).toBeInTheDocument();
  });

  it("lists the people with role and phone as text", () => {
    render(view());
    const table = within(panel()).getByRole("table", { name: "People" });
    expect(within(table).getAllByRole("columnheader").map((h) => h.textContent)).toEqual([
      "Person",
      "Role",
      "Phone",
      "Actions",
    ]);
    expect(within(rowOf("Hasini")).getByText("Lead")).toBeInTheDocument();
    expect(within(rowOf("Hasini")).getByText(/Phone/)).toHaveTextContent("✓ Phone");
    expect(within(rowOf("Malith")).getByText("No phone")).toBeInTheDocument();
    expect(within(rowOf("Dilan")).getByText("Member")).toBeInTheDocument();
  });

  it("warns above the table how many people can't be called, only when someone has no phone", () => {
    const { unmount } = render(view());
    expect(within(panel()).getByText("1 of 3 can't be called")).toBeInTheDocument();
    unmount();
    teams = [
      {
        ...integration,
        leads: integration.leads.map((l) => ({ ...l, hasPhone: true })),
        members: integration.members.map((m) => ({ ...m, hasPhone: true })),
      },
    ];
    render(view());
    expect(within(panel()).queryByText(/can't be called/)).not.toBeInTheDocument();
  });

  it("caps the Person column so a long email cannot push the other columns out", () => {
    render(view());
    expect(within(panel()).getByRole("columnheader", { name: "Person" })).toHaveClass("sme-who");
    for (const h of within(panel()).getAllByRole("rowheader")) expect(h).toHaveClass("sme-who");
  });

  it("offers a viewer the same layout with no controls and no Actions column", () => {
    canEdit = false;
    render(view());
    expect(within(panel()).getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["Person", "Role", "Phone"]);
    for (const name of [/Add Product SME team/, /Edit team/, /Add member/, /Make lead/, /Remove/]) {
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
    }
  });

  it("says so when there are no teams, and offers Add Product SME team to an editor only", () => {
    teams = [];
    const { unmount } = render(view());
    expect(screen.getByText("No SME teams yet. A P0 issue in a repository with no team calls nobody.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "+ Add Product SME team" })).toBeInTheDocument();
    unmount();
    canEdit = false;
    render(view());
    expect(screen.getByText(/No SME teams yet/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "+ Add Product SME team" })).not.toBeInTheDocument();
  });
});

describe("SME leads", () => {
  it("makes a member a lead of the whole team in one click", () => {
    render(view());
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Make lead/ }));
    expect(put).toHaveBeenCalledWith({ teamKey: "integration", userId: "u-3", products: [] });
    expect(screen.queryByRole("group", { name: /Make Dilan a lead/ })).not.toBeInTheDocument();
  });

  it("locks Make lead while it saves, and shows a refusal on the row", () => {
    render(view());
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Make lead/ }));
    expect(leadReset).toHaveBeenCalled();
    leadError = new Error("refused");
    fireEvent.click(teamTab(/^Identity/));
    fireEvent.click(teamTab(/^Integration/));
    // A new panel: no error is pinned to a row until Make lead is pressed there.
    expect(within(panel()).queryByRole("alert")).not.toBeInTheDocument();
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Make lead/ }));
    expect(within(rowOf("Dilan")).getByRole("alert")).toHaveTextContent("Could not make Dilan a lead. refused");
  });

  it("shows Saving… on the row while the lead write is pending", () => {
    leadPending = true;
    render(view());
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Make lead/ }));
    expect(within(rowOf("Dilan")).getByRole("button", { name: /Saving…/ })).toBeDisabled();
  });
});

describe("SME removals", () => {
  it("warns before removing the last lead, and removes on confirm", () => {
    teams = [{ ...integration, leads: [integration.leads[0]] }, iam];
    render(view());
    fireEvent.click(within(rowOf("Hasini")).getByRole("button", { name: /Remove as lead/ }));
    const confirm = screen.getByRole("group", { name: "Confirm removing Hasini" });
    expect(confirm).toHaveTextContent("Remove Hasini as a lead of Integration?");
    expect(confirm).toHaveTextContent(
      "Integration then has no lead: when nobody is rostered, or nobody holds L3, nobody is called.",
    );
    expect(within(confirm).getByRole("button", { name: "Remove" })).toHaveFocus();
    fireEvent.click(within(confirm).getByRole("button", { name: "Remove" }));
    expect(del).toHaveBeenCalledWith({ teamKey: "integration", userId: "u-1" }, expect.anything());
  });

  it("asks plainly when another lead remains", () => {
    render(view());
    fireEvent.click(within(rowOf("Hasini")).getByRole("button", { name: /Remove as lead/ }));
    expect(screen.getByRole("group", { name: "Confirm removing Hasini" })).not.toHaveTextContent("no lead");
  });

  it("says a removed member's upcoming roster turns go with them", () => {
    render(view());
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Remove from team/ }));
    const confirm = screen.getByRole("group", { name: "Confirm removing Dilan" });
    expect(confirm).toHaveTextContent(/^Remove Dilan from Integration\?/);
    expect(confirm).toHaveTextContent("Their upcoming turns on the team's roster are removed with them.");
    fireEvent.click(within(confirm).getByRole("button", { name: "Remove" }));
    expect(delMember).toHaveBeenCalledWith({ teamKey: "integration", userId: "u-3" }, expect.anything());
  });

  it("calls nothing when the confirm is cancelled, and focus goes back to the opener", () => {
    render(view());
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
    render(view());
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Remove from team/ }));
    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(screen.getByRole("heading", { name: "People" })).toHaveFocus();
  });

  it("does not remove a lead from the team: the button is aria-disabled with the reason as its description", () => {
    render(view());
    const row = within(rowOf("Hasini"));
    const btn = row.getByRole("button", { name: /Remove from team/ });
    expect(btn).toHaveAttribute("aria-disabled", "true");
    expect(btn).toHaveAccessibleDescription("Remove as lead first");
    expect(btn).toHaveAttribute("title", "Remove as lead first");
    // The reason is a visually hidden description, not a visible hint.
    expect(row.getByText("Remove as lead first")).toHaveClass("cp-vh");
    fireEvent.click(btn);
    expect(screen.queryByRole("group", { name: /Confirm removing/ })).not.toBeInTheDocument();
    expect(delMember).not.toHaveBeenCalled();
  });

  it("shows a refused removal in the confirm", () => {
    delMemberError = Object.assign(new Error("Dilan is in use."), { status: 409 });
    render(view());
    fireEvent.click(within(rowOf("Dilan")).getByRole("button", { name: /Remove from team/ }));
    expect(screen.getByRole("alert")).toHaveTextContent("Dilan is in use.");
  });
});

const openAdd = () => {
  fireEvent.click(screen.getByRole("button", { name: "+ Add member" }));
  return screen.getByRole("group", { name: "Add a Integration SME team member" });
};
const pickAnjana = (form: HTMLElement) => {
  fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
  fireEvent.click(within(form).getByRole("button", { name: /Anjana P/ }));
};

describe("SME members", () => {
  it("adds a member found by search", () => {
    render(view());
    const form = openAdd();
    expect(within(form).getByLabelText("Person")).toHaveFocus();
    pickAnjana(form);
    fireEvent.click(within(form).getByRole("button", { name: "Add member" }));
    expect(addMember).toHaveBeenCalledWith({ teamKey: "integration", userId: "u-9" }, expect.anything());
    expect(put).not.toHaveBeenCalled();
  });

  it("with 'Also make them a lead', makes them a lead of the whole team in the same mutation", () => {
    render(view());
    const form = openAdd();
    pickAnjana(form);
    fireEvent.click(within(form).getByLabelText("Also make them a lead"));
    expect(within(form).queryByRole("radio")).not.toBeInTheDocument();
    fireEvent.click(within(form).getByRole("button", { name: "Add member" }));
    expect(addMember).toHaveBeenCalledWith(
      { teamKey: "integration", userId: "u-9", lead: { products: [] } },
      expect.anything(),
    );
    expect(put).not.toHaveBeenCalled();
  });

  it("does not offer a person who is already a member", () => {
    teams = [{ ...integration, members: [...integration.members, { userId: "u-9", name: "Anjana P", email: "anjana@example.com", hasPhone: true }] }];
    render(view());
    const form = openAdd();
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
    expect(within(form).queryByRole("button", { name: /Anjana P/ })).not.toBeInTheDocument();
    expect(within(form).getByText("Everyone found is already on the team")).toBeInTheDocument();
  });

  it("does not offer the previous search's results while the new search runs", () => {
    searchPlaceholder = true;
    render(view());
    const form = openAdd();
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "dil" } });
    expect(within(form).queryByRole("button", { name: /Anjana P/ })).not.toBeInTheDocument();
    expect(within(form).getByText("Searching…")).toBeInTheDocument();
  });

  it("shows a failed search with Retry", () => {
    searchError = new Error("search is down");
    render(view());
    const form = openAdd();
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
    expect(within(form).getByRole("alert")).toHaveTextContent("Could not search for people. search is down");
    fireEvent.click(within(form).getByRole("button", { name: "Retry" }));
    expect(searchRefetch).toHaveBeenCalled();
  });

  it("cancels with Esc and returns focus to + Add member", () => {
    render(view());
    const form = openAdd();
    fireEvent.keyDown(form, { key: "Escape" });
    expect(screen.queryByRole("group", { name: "Add a Integration SME team member" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "+ Add member" })).toHaveFocus();
  });

  it("locks the form while the add is pending", () => {
    render(view());
    const form = openAdd();
    pickAnjana(form);
    setAddPending(true);
    expect(within(form).getByLabelText("Also make them a lead")).toBeDisabled();
    expect(within(form).getByRole("button", { name: "Change" })).toBeDisabled();
    setAddPending(false);
    fireEvent.click(within(form).getByRole("button", { name: "Change" }));
    setAddPending(true);
    expect(within(form).getByLabelText("Person")).toBeDisabled();
  });

  it("clears an ordinary refusal on an edit, but not the partial-success message", () => {
    addError = new Error("nope");
    const { unmount } = render(view());
    fireEvent.click(within(openAdd()).getByLabelText("Also make them a lead"));
    expect(addReset).toHaveBeenCalledTimes(1);
    unmount();
    addReset.mockReset();
    addError = Object.assign(new Error("lead refused"), { memberAdded: true });
    render(view());
    fireEvent.click(within(openAdd()).getByLabelText("Also make them a lead"));
    expect(addReset).not.toHaveBeenCalled();
    expect(screen.getByRole("alert")).toHaveTextContent("Added as a member, but could not make them a lead. lead refused");
  });
});

describe("adding a member with a lead, over the real hook", () => {
  const withClient = (ui: ReactNode) => (
    <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}>{ui}</QueryClientProvider>
  );

  it("still writes the lead when the editor switches teams before the member request lands", async () => {
    realAddMember = true;
    let resolveMember: (v: unknown) => void = () => {};
    apiPut.mockImplementationOnce(() => new Promise((r) => (resolveMember = r)));
    apiPut.mockResolvedValue({});
    render(withClient(view()));
    const form = openAdd();
    pickAnjana(form);
    fireEvent.click(within(form).getByLabelText("Also make them a lead"));
    fireEvent.click(within(form).getByRole("button", { name: "Add member" }));
    await waitFor(() => expect(apiPut).toHaveBeenCalledTimes(1));
    expect(apiPut.mock.calls[0][0]).toBe("/team-schedule/sme-git-issue-alerts/teams/integration/members/u-9");
    fireEvent.click(teamTab(/^Identity/));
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
    render(withClient(view()));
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
});

describe("SME team dialogs", () => {
  it("adds a team: suggests the key, refuses a bad repository with a reason, posts, shows the 409", () => {
    postError = Object.assign(new Error("The repository is already used by the Integration team."), { status: 409 });
    render(view());
    fireEvent.click(screen.getByRole("button", { name: "+ Add Product SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add a Product SME team" });
    fireEvent.change(within(dlg).getByLabelText("Name"), { target: { value: " API  Management & Gateway" } });
    expect(within(dlg).getByLabelText("Key")).toHaveValue("api-management-gateway");
    const save = within(dlg).getByRole("button", { name: "Save" });
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "not a repo" } });
    expect(save).toBeDisabled();
    expect(within(dlg).getByText("The repository must be written as owner/repo.")).toBeInTheDocument();
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "example-org/apim-repo" } });
    fireEvent.click(save);
    expect(postTeam).toHaveBeenCalledWith(
      { name: "API  Management & Gateway", key: "api-management-gateway", repository: "example-org/apim-repo" },
      expect.anything(),
    );
    expect(within(dlg).getByRole("alert")).toHaveTextContent("The repository is already used by the Integration team.");
  });

  it("marks the fields required and states why Save is disabled before anything is typed", () => {
    render(view());
    fireEvent.click(screen.getByRole("button", { name: "+ Add Product SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add a Product SME team" });
    for (const l of ["Name", "Key", "Repository"]) expect(within(dlg).getByLabelText(l)).toBeRequired();
    expect(within(dlg).getByRole("button", { name: "Save" })).toBeDisabled();
    expect(within(dlg).getByText("Fill in the name and the repository to save.")).toBeInTheDocument();
  });

  it("stops suggesting the key once the user edits it, and clears a refusal on an edit", () => {
    postError = Object.assign(new Error("taken"), { status: 409 });
    render(view());
    fireEvent.click(screen.getByRole("button", { name: "+ Add Product SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add a Product SME team" });
    fireEvent.change(within(dlg).getByLabelText("Key"), { target: { value: "mine" } });
    fireEvent.change(within(dlg).getByLabelText("Name"), { target: { value: "Something Else" } });
    expect(within(dlg).getByLabelText("Key")).toHaveValue("mine");
    expect(postReset).toHaveBeenCalled();
  });

  it("selects the new team once it is created", () => {
    const apim: SmeGitIssueTeam = { key: "apim", name: "API Management", repository: "example-org/apim-repo", products: [], leads: [], members: [] };
    const { rerender } = render(view());
    fireEvent.click(screen.getByRole("button", { name: "+ Add Product SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add a Product SME team" });
    fireEvent.change(within(dlg).getByLabelText("Name"), { target: { value: "API Management" } });
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "example-org/apim-repo" } });
    fireEvent.click(within(dlg).getByRole("button", { name: "Save" }));
    act(() => postTeam.mock.calls[0][1].onSuccess(apim));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    teams = [...teams, apim];
    rerender(view());
    expect(teamTab(/^API Management/)).toHaveAttribute("aria-selected", "true");
  });

  it("edits a team and sends only what changed; the key is read-only", () => {
    render(view());
    fireEvent.click(screen.getByRole("button", { name: "Edit team" }));
    const dlg = screen.getByRole("dialog", { name: "Edit Integration" });
    expect(within(dlg).getByLabelText("Key")).toHaveAttribute("readonly");
    expect(within(dlg).getByLabelText("Key")).not.toBeRequired();
    const save = within(dlg).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    fireEvent.change(within(dlg).getByLabelText("Repository"), { target: { value: "example-org/new-repo" } });
    fireEvent.click(save);
    expect(patchTeam).toHaveBeenCalledWith({ teamKey: "integration", repository: "example-org/new-repo" }, expect.anything());
  });

  it("shows the server's refusal inside the Edit dialog and clears it on an edit", () => {
    patchError = new Error("The repository is already used by the IAM team.");
    render(view());
    fireEvent.click(screen.getByRole("button", { name: "Edit team" }));
    const dlg = screen.getByRole("dialog");
    expect(within(dlg).getByRole("alert")).toHaveTextContent("already used by the IAM team");
    fireEvent.change(within(dlg).getByLabelText("Name"), { target: { value: "Integration 2" } });
    expect(patchReset).toHaveBeenCalledTimes(1);
  });

  it("locks the dialogs while their save is pending", () => {
    postPending = true;
    patchPending = true;
    const { unmount } = render(view());
    fireEvent.click(screen.getByRole("button", { name: "+ Add Product SME team" }));
    const dlg = screen.getByRole("dialog", { name: "Add a Product SME team" });
    for (const l of ["Name", "Key", "Repository"]) expect(within(dlg).getByLabelText(l)).toBeDisabled();
    unmount();
    render(view());
    fireEvent.click(screen.getByRole("button", { name: "Edit team" }));
    expect(within(screen.getByRole("dialog")).getByLabelText("Name")).toBeDisabled();
  });
});
