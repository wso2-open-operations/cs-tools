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
import type { ReactNode } from "react";
import type { SmeGitIssueAlerts, SmeGitIssueTeam } from "../utils/smeGitIssueAlerts";

const put = vi.fn();
const del = vi.fn();
const putSettings = vi.fn();
const refetch = vi.fn();
const putReset = vi.fn();
const searchRefetch = vi.fn();
let data: SmeGitIssueAlerts | undefined;
let queryError: Error | null;
let putError: Error | null;
let searchError: Error | null;
let searchData: { id: string; firstName: string; lastName: string; email: string }[] | undefined;
const apiGet = vi.fn();
const apiPut = vi.fn();

vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: apiGet, put: apiPut, del: vi.fn() }),
}));
vi.mock("../api/useSmeGitIssueAlerts", async () => {
  const { useState } = await import("react");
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
    usePutSmeLead: () => ({ mutate: put, isPending: false, error: null }),
    useDeleteSmeLead: () => ({ mutate: del, isPending: false, error: null }),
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
    isFetching: false,
    isError: !!searchError,
    error: searchError,
    refetch: searchRefetch,
    data: searchError ? undefined : q.length >= 2 ? searchData : [],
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
  refetch.mockReset();
  putReset.mockReset();
  searchRefetch.mockReset();
  queryError = null;
  putError = null;
  searchError = null;
  searchData = [{ id: "u-9", firstName: "Anjana", lastName: "P", email: "anjana@example.com" }];
  apiGet.mockReset();
  apiPut.mockReset();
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
    expect(screen.getByText(/at 10, 20 and 30 min after the issue is filed or labelled P0/)).toBeInTheDocument();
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
    data = { ...data!, canEdit: false };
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

  it("says only a closed issue stops the calls, not a closed case", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/or the issue is closed\./)).toBeInTheDocument();
    expect(screen.getByText(/This needs the service's GitHub check to be set up; without it, every round is called\./)).toBeInTheDocument();
    expect(screen.queryByText(/case is closed/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Settings" }));
    expect(screen.getByText(/or the issue is closed\. GitHub is checked every minute\./)).toBeInTheDocument();
    expect(screen.getByText(/without it, every round is called\./)).toBeInTheDocument();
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

describe("SmeGitIssueAlertsPanel after a failed refresh", () => {
  it("keeps the forms and shows a small notice with Try again when a refetch fails", () => {
    queryError = new Error("network down");
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getAllByRole("button", { name: "+ Add SME lead" })).toHaveLength(2);
    expect(screen.getByRole("alert")).toHaveTextContent("Could not refresh the SME alert chain");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(refetch).toHaveBeenCalled();
  });

  it("shows the full error only when there is no data at all", () => {
    queryError = new Error("boom");
    data = undefined;
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/Could not load the SME alert chain\. boom/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "+ Add SME lead" })).not.toBeInTheDocument();
  });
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

describe("SmeGitIssueAlertsPanel person search", () => {
  it("shows a failed search with Retry", () => {
    searchError = new Error("search is down");
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getAllByRole("button", { name: "+ Add SME lead" })[1]);
    const form = screen.getByRole("group", { name: "Add a Integration SME lead" });
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "anj" } });
    expect(within(form).getByRole("alert")).toHaveTextContent("Could not search for people. search is down");
    expect(within(form).queryByText("Nobody found")).not.toBeInTheDocument();
    fireEvent.click(within(form).getByRole("button", { name: "Retry" }));
    expect(searchRefetch).toHaveBeenCalled();
  });

  it("says nobody is left when every person found is already a lead", () => {
    searchData = [{ id: "u-1", firstName: "Hasini", lastName: "", email: "hasini@example.com" }];
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getAllByRole("button", { name: "+ Add SME lead" })[1]);
    const form = screen.getByRole("group", { name: "Add a Integration SME lead" });
    fireEvent.change(within(form).getByLabelText("Person"), { target: { value: "has" } });
    expect(within(form).getByText("Nobody found who is not already a lead")).toBeInTheDocument();
    expect(within(form).queryByRole("button", { name: /Hasini/ })).not.toBeInTheDocument();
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
