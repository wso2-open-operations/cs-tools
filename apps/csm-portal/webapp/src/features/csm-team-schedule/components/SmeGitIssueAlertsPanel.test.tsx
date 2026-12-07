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
// The member hooks are mocked too: the panel imports the module they live in.
const addListeners = new Set<() => void>();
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
// The Chat rooms table has its own tests; here only what the panel passes it.
const chatRooms = vi.fn();
vi.mock("./SmeGitIssueChatRooms", () => ({
  default: (props: { teams: SmeGitIssueTeam[]; channel: string }) => {
    chatRooms(props);
    return null;
  },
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
import { levelTimes, SME_LEVELS } from "../utils/smeGitIssueAlerts";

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

describe("the SME levels' call times", () => {
  it("calls L1, L2 and L3 at the first wait and then one interval apart", () => {
    expect(SME_LEVELS).toBe(3);
    expect(levelTimes({ initialWaitMinutes: 10, intervalMinutes: 10 })).toEqual([10, 20, 30]);
    expect(levelTimes({ initialWaitMinutes: 0, intervalMinutes: 5 })).toEqual([0, 5, 10]);
  });
});

describe("SmeGitIssueAlertsPanel: each team's Chat room", () => {
  it("shows the Chat rooms table with the teams and the saved channel", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(chatRooms).toHaveBeenLastCalledWith({ teams: data!.teams, channel: data!.settings.channel });
  });
});

describe("SmeGitIssueAlertsPanel holds the settings only", () => {
  it("has no team list, members or leads: those are on the Rota Settings tab", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByRole("region", { name: "SME Git issue alert settings" })).toBeInTheDocument();
    expect(screen.queryByRole("tablist")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Add member|Add Product SME team|Make lead/ })).not.toBeInTheDocument();
    expect(screen.getByText(/Teams and leads are set on the Rota Settings tab/)).toBeInTheDocument();
  });

  it("offers no Number of calls: there are always three levels", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.queryByLabelText(/Number of calls/)).not.toBeInTheDocument();
    const t = screen.getByRole("list", { name: "Call timeline" });
    expect(within(t).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "T=0 · issue created",
      "T=10 min · L1",
      "T=20 min · L2",
      "T=30 min · L3",
      "then it ends",
    ]);
  });
});

describe("SmeGitIssueAlertsPanel after a failed refresh", () => {
  it("keeps the form and shows a small notice with Try again when a refetch fails", () => {
    queryError = new Error("network down");
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByLabelText(/Call again every/)).toBeInTheDocument();
    expect(screen.getAllByRole("alert")[0]).toHaveTextContent("Could not refresh the SME alert settings");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(refetch).toHaveBeenCalled();
  });

  it("shows the full error only when there is no data at all", () => {
    queryError = new Error("boom");
    data = undefined;
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/Could not load the SME alert settings\. boom/)).toBeInTheDocument();
    expect(screen.queryByLabelText(/Call again every/)).not.toBeInTheDocument();
  });
});

describe("SmeGitIssueAlertsPanel Settings", () => {
  it("offers a reader no edits to the settings", () => {
    data = { ...data!, canEdit: false };
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByLabelText(/First call after/)).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("saves the timing without rounds and refuses one out of range", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/Filed from a case, or opened on GitHub with its priority label/)).toBeInTheDocument();
    expect(screen.getByText(/P1, P2 and P3 call nobody/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "45" } });
    expect(screen.getByRole("alert")).toHaveTextContent("The gap between calls must be a whole number of minutes, 1 to 30.");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    expect(screen.getByRole("list", { name: "Call timeline" })).toHaveTextContent("T=40 min · L3");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith({
      enabled: true,
      channel: "both",
      initialWaitMinutes: 10,
      intervalMinutes: 15,
      priorities: ["P0"],
    });
  });
});

// P0 always calls; P1, P2 and P3 call only when switched on here, with the
// same timing, roster and stop rule (csm-notification-service's priorityOn).
describe("SmeGitIssueAlertsPanel: which priorities call", () => {
  const prio = (p: string) => screen.getByRole("checkbox", { name: new RegExp(`^${p}`) });

  it("keeps P0 fixed and offers P1, P2 and P3 off by default", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/Immediate → call the team's SME roster/)).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: /^P0/ })).not.toBeInTheDocument();
    for (const p of ["P1", "P2", "P3"]) expect(prio(p)).not.toBeChecked();
    expect(screen.getByText(/P1, P2 and P3 call nobody/)).toBeInTheDocument();
  });

  it("switches P2 on: an unsaved change, saved with the priorities, and only P1 and P3 call nobody", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(prio("P2"));
    expect(prio("P2")).toBeChecked();
    expect(screen.getByText("You have changes that are not saved yet.")).toBeInTheDocument();
    expect(screen.getByText(/P1 and P3 call nobody/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith(expect.objectContaining({ priorities: ["P0", "P2"] }));
  });

  it("shows the saved priorities, and switching one off saves without it", () => {
    data!.settings = saved({ priorities: ["P0", "P3"] });
    render(<SmeGitIssueAlertsPanel />);
    expect(prio("P3")).toBeChecked();
    expect(screen.getByText(/P1 and P2 call nobody/)).toBeInTheDocument();
    fireEvent.click(prio("P3"));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith(expect.objectContaining({ priorities: ["P0"] }));
  });

  it("says nothing calls nobody when every priority is on", () => {
    data!.settings = saved({ priorities: ["P0", "P1", "P2", "P3"] });
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.queryByText(/P[123][^.]* calls? nobody/)).not.toBeInTheDocument();
    expect(screen.getByText(/An issue filed from a case is always recorded on the case\./)).toBeInTheDocument();
  });

  it("offers a reader the switches disabled", () => {
    data = { ...data!, canEdit: false };
    render(<SmeGitIssueAlertsPanel />);
    for (const p of ["P1", "P2", "P3"]) expect(prio(p)).toBeDisabled();
  });
});

// The panel describes the SME calls; every sentence must be something
// csm-notification-service (internal/smegitissue) actually does.
describe("SmeGitIssueAlertsPanel says only what the calls do", () => {
  it("does not claim a lead on leave is skipped (leave is not checked)", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.queryByText(/leave/i)).not.toBeInTheDocument();
  });

  it("calls the team's SME roster, for an issue filed from a case or opened on GitHub", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/Immediate → call the team's SME roster/)).toBeInTheDocument();
    expect(screen.getByText(/Filed from a case, or opened on GitHub with its priority label/)).toBeInTheDocument();
    expect(screen.getByText("Calls for Git issues")).toBeInTheDocument();
    expect(screen.queryByText(/case Git issues/)).not.toBeInTheDocument();
  });

  it("says who is called: the level's holder in the Day or Night window, then the leads", () => {
    render(<SmeGitIssueAlertsPanel />);
    const who = screen.getByText(/Whoever holds each level \(L1, then L2, then L3\) on the team's SME roster/);
    expect(who).toHaveTextContent("An empty L1 or L2 is skipped.");
    expect(who).toHaveTextContent(
      "The team's leads are called instead if nobody is rostered, nobody holds L3, or the roster can't be read.",
    );
  });

  it("stops on assigned and In Progress, closed, or a closed or solved case; never on a comment", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/The issue is closed, or it is assigned and set to In Progress on its project board\./)).toBeInTheDocument();
    expect(screen.getByText(/The case is closed or a solution is proposed on it\./)).toBeInTheDocument();
    // Board changes come from the organization webhook; without it, closing the issue is what stops the calls.
    expect(screen.getByText(/Board changes need the organization's Projects v2 webhook; without it, close the issue/)).toBeInTheDocument();
    expect(screen.queryByText(/every level is called/)).not.toBeInTheDocument();
    expect(screen.queryByText(/comment from/)).not.toBeInTheDocument();
  });

  it("says the case gets a note when the calls start and a summary when they end", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.getByText(/A work note when the calls start and a summary when they end\./)).toBeInTheDocument();
    expect(screen.queryByText(/round/)).not.toBeInTheDocument();
  });

  it("offers Call, Call and Chat card, and Log only; shows a saved 'both' as Call and Chat card", () => {
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.queryByRole("radio", { name: "Call only" })).not.toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Call and Chat card" })).toBeChecked();
    expect(screen.getByRole("radio", { name: "Call" })).not.toBeChecked();
    expect(screen.getByRole("radio", { name: "Log only (calls nobody)" })).not.toBeChecked();
    // Clicking the already-checked choice changes nothing: nothing to save.
    fireEvent.click(screen.getByRole("radio", { name: "Call and Chat card" }));
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith(expect.objectContaining({ channel: "both" }));
  });

  it("saves 'call' when Call is chosen over Call and Chat card", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("radio", { name: "Call" }));
    expect(screen.getByText("On: Git issues call the team's SME roster.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenLastCalledWith(expect.objectContaining({ channel: "call" }));
  });

  it("saves 'call' after choosing Log only and then Call again", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("radio", { name: "Log only (calls nobody)" }));
    expect(screen.getByRole("radio", { name: "Call" })).not.toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: "Call" }));
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith(expect.objectContaining({ channel: "call" }));
  });
});

describe("SmeGitIssueAlertsPanel layout", () => {
  it("puts the on/off switch first, with a status line that follows it", () => {
    render(<SmeGitIssueAlertsPanel />);
    const region = screen.getByRole("region", { name: "SME Git issue alert settings" });
    const on = screen.getByRole("radio", { name: "On" });
    const first = within(region).getAllByRole("radio")[0];
    expect(first).toBe(on);
    expect(screen.getByText("On: Git issues call the team's SME roster and post a Chat card at each level in the team's Chat room (below).")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "Off" }));
    expect(screen.getByText("Off: new Git issues call nobody. Calls already running go on until they end.")).toBeInTheDocument();
  });

  it("says nobody is called when the calls are on but set to Log only", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.click(screen.getByRole("radio", { name: "Log only (calls nobody)" }));
    expect(screen.queryByText("On: Git issues call the team's SME roster and post a Chat card at each level in the team's Chat room (below).")).not.toBeInTheDocument();
    expect(screen.getByText("On, Log only: nobody is called. Each round is only recorded on the case.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "Off" }));
    expect(screen.getByText("Off: new Git issues call nobody. Calls already running go on until they end.")).toBeInTheDocument();
  });

  it("names the on/off and channel choices and the priority switches for assistive technology", () => {
    render(<SmeGitIssueAlertsPanel />);
    const onOff = screen.getByRole("radiogroup", { name: "Calls for Git issues" });
    expect(within(onOff).getByRole("radio", { name: "On" })).toBeChecked();
    expect(within(onOff).getByRole("radio", { name: "Off" })).not.toBeChecked();
    expect(onOff).toHaveAccessibleDescription("On: Git issues call the team's SME roster and post a Chat card at each level in the team's Chat room (below).");
    const channel = screen.getByRole("radiogroup", { name: "How people are told" });
    expect(within(channel).getByRole("radio", { name: "Call" })).toBeInTheDocument();
    const also = screen.getByRole("group", { name: "Also call for" });
    for (const p of ["P1", "P2", "P3"]) {
      expect(within(also).getByRole("checkbox", { name: new RegExp(`^${p} `) })).toBeInTheDocument();
    }
  });

  it("folds the fixed rules into a closed 'How the calls work' disclosure", () => {
    const { container } = render(<SmeGitIssueAlertsPanel />);
    const d = container.querySelector("details")!;
    expect(d).not.toHaveAttribute("open");
    expect(within(d).getByText("How the calls work").tagName).toBe("SUMMARY");
    expect(d).toHaveTextContent("Who is called");
    expect(d).toHaveTextContent("What stops the calls");
    expect(d).toHaveTextContent("On the case");
  });

  it("says each fixed rule in a few short sentences", () => {
    const { container } = render(<SmeGitIssueAlertsPanel />);
    const d = container.querySelector("details")!;
    expect(d).toHaveTextContent("Whoever holds each level (L1, then L2, then L3) on the team's SME roster at that time.");
    expect(d).toHaveTextContent("The issue is closed, or it is assigned and set to In Progress on its project board.");
    expect(d).toHaveTextContent("without it, close the issue to stop the calls.");
    expect(d).toHaveTextContent("A work note when the calls start and a summary when they end.");
    // The recording detail and the shift hours were the noise: they are gone.
    expect(d).not.toHaveTextContent(/removal is recorded|09:30-18:30|service log/);
  });
});

describe("SmeGitIssueAlertsPanel Settings draft", () => {
  it("discards an unsaved edit", () => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    expect(screen.getByText("You have changes that are not saved yet.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(screen.getByLabelText(/Call again every/)).toHaveValue(10);
  });

  it("makes an untouched draft follow refreshed settings", () => {
    data!.settings = saved();
    const { rerender } = render(<SmeGitIssueAlertsPanel />);
    data = { ...data!, settings: saved({ initialWaitMinutes: 5, updatedOn: "2026-12-01T11:00:00.5Z" }) };
    rerender(<SmeGitIssueAlertsPanel />);
    expect(screen.getByLabelText(/First call after/)).toHaveValue(5);
  });

  it("keeps an edited draft when the saved settings change underneath", () => {
    data!.settings = saved();
    const { rerender } = render(<SmeGitIssueAlertsPanel />);
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    data = { ...data!, settings: saved({ initialWaitMinutes: 5, updatedOn: "2026-12-01T11:00:00.5Z" }) };
    rerender(<SmeGitIssueAlertsPanel />);
    expect(screen.getByLabelText(/Call again every/)).toHaveValue(15);
    // the edit is still based on the row it started from
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith(
      expect.objectContaining({ intervalMinutes: 15, initialWaitMinutes: 10, expectedUpdatedOn: SAVED }),
    );
  });

  it.each([
    ["First call after", "5.5"],
    ["Call again every", "2.5"],
  ])("keeps Save disabled for a fractional %s", (label, value) => {
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.change(screen.getByLabelText(new RegExp(label)), { target: { value } });
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(screen.getByRole("alert")).toBeInTheDocument();
  });

  it("sends expectedUpdatedOn with the save, and omits it when never saved", () => {
    data!.settings = saved();
    const { unmount } = render(<SmeGitIssueAlertsPanel />);
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings).toHaveBeenCalledWith({
      enabled: true,
      channel: "both",
      initialWaitMinutes: 10,
      intervalMinutes: 15,
      priorities: ["P0"],
      expectedUpdatedOn: SAVED,
    });
    unmount();
    putSettings.mockReset();
    data!.settings = saved({ updatedOn: "" });
    render(<SmeGitIssueAlertsPanel />);
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(putSettings.mock.calls[0][0]).not.toHaveProperty("expectedUpdatedOn");
  });

  it("keeps the draft, the 409 message and Reload when the reload fails", async () => {
    putError = Object.assign(new Error("Settings were changed by Hasini at 10:05."), { status: 409 });
    refetch.mockResolvedValue({ isSuccess: false, isError: true });
    render(<SmeGitIssueAlertsPanel />);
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

  it("disables every setting and Discard while a save is in flight", () => {
    render(<SmeGitIssueAlertsPanel />);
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
    expect(putSettings).toHaveBeenCalledTimes(1);
  });

  it("offers no Reload for an ordinary save failure, and clears it on the next edit", () => {
    putError = new Error("nope");
    render(<SmeGitIssueAlertsPanel />);
    expect(screen.queryByRole("button", { name: "Reload" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    expect(putReset).toHaveBeenCalled();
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
    fireEvent.change(screen.getByLabelText(/Call again every/), { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: "to SRE" }));
    expect(screen.queryByLabelText(/Call again every/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "to SME" }));
    expect(screen.getByLabelText(/Call again every/)).toHaveValue(15);
    expect(screen.getByText("You have changes that are not saved yet.")).toBeInTheDocument();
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
    h.result.current.put.mutate({ enabled: true, channel: "both", initialWaitMinutes: 10, intervalMinutes: 15, expectedUpdatedOn: SAVED });
    await waitFor(() => expect(h.result.current.put.isSuccess).toBe(true));
    expect(h.result.current.get.data?.settings).toMatchObject({ intervalMinutes: 15, updatedOn: NEW });
    expect(h.result.current.get.data?.teams).toEqual([iam]);
  });
});
