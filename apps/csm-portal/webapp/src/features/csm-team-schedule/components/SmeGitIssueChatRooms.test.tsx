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

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { CaseAlertChatRoom, CaseAlertSettings } from "../types";
import type { SmeGitIssueTeam } from "../utils/smeGitIssueAlerts";
import SmeGitIssueChatRooms from "./SmeGitIssueChatRooms";

const saveRoom = vi.fn();
const setWebhook = vi.fn();
const deleteRoom = vi.fn();
const testRoom = vi.fn();
let settings: CaseAlertSettings | undefined;
let testPending = false;

vi.mock("../api/useCaseAlertSettings", () => ({
  useCaseAlertSettings: () => ({ data: settings, isLoading: false }),
  useSaveCaseAlertRoom: () => ({ mutateAsync: saveRoom, isPending: false }),
  useSetCaseAlertWebhook: () => ({ mutateAsync: setWebhook, isPending: false }),
  useDeleteCaseAlertRoom: () => ({ mutateAsync: deleteRoom, isPending: false }),
  useTestCaseAlertRoom: () => ({ mutateAsync: testRoom, isPending: testPending }),
}));

const team = (key: string, name: string): SmeGitIssueTeam => ({
  key,
  name,
  repository: `org/${key}`,
  products: [],
  leads: [],
  members: [],
});
const TEAMS = [team("iam", "IAM"), team("integration", "Integration")];

const room = (over: Partial<CaseAlertChatRoom> = {}): CaseAlertChatRoom => ({
  id: "room-int",
  ladder: "SME",
  teamKey: "integration",
  label: "Integration SME",
  enabled: true,
  teamless: false,
  hasWebhook: true,
  webhookHint: "…/spaces/AAA",
  updatedBy: "admin@example.com",
  updatedOn: "2026-12-07T08:00:00Z",
  ...over,
});

function settingsWith(rooms: CaseAlertChatRoom[], roomLadders: CaseAlertSettings["canManage"]["roomLadders"] = ["SME"]): CaseAlertSettings {
  return {
    canManage: { view: true, roomLadders, routeLadders: [] },
    environment: "",
    webhooksEnabled: true,
    revision: { saved: 1 },
    rooms,
    routes: [],
    values: [],
  } as CaseAlertSettings;
}

const URL_OK = "https://chat.googleapis.com/v1/spaces/BBB/messages?key=k&token=t";

function rowOf(name: string): HTMLElement {
  return screen.getByRole("row", { name: new RegExp(`^${name}\\b`) });
}

beforeEach(() => {
  vi.clearAllMocks();
  testPending = false;
  settings = settingsWith([room()]);
  saveRoom.mockResolvedValue(room({ id: "room-new", teamKey: "iam", label: "IAM SME", hasWebhook: false }));
  setWebhook.mockResolvedValue(room());
  deleteRoom.mockResolvedValue(undefined);
  testRoom.mockResolvedValue({ lastTestStatus: "delivered", lastTestAt: "2026-12-07T08:05:00Z" });
});

describe("SmeGitIssueChatRooms: each Product SME team's Chat room", () => {
  it("lists every team, with its saved room's hint or Not set", () => {
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    expect(within(rowOf("Integration")).getByText("…/spaces/AAA")).toBeInTheDocument();
    expect(within(rowOf("IAM")).getByText(/Not set/)).toBeInTheDocument();
  });

  it("says a team with no room gets no card, with no other space to fall back on", () => {
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    const notSet = within(rowOf("IAM")).getByText(/Not set/);
    expect(notSet).toHaveTextContent("Not set · no Chat card is posted for this team (its calls still go out)");
    expect(notSet.textContent).not.toMatch(/space of its own|unless/);
  });

  it("adds a room for a team with none: saves the SME room for the team key, then its URL", async () => {
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    fireEvent.click(within(rowOf("IAM")).getByRole("button", { name: "Add a Chat room URL for IAM" }));
    fireEvent.change(screen.getByLabelText("Google Chat webhook URL for IAM"), { target: { value: URL_OK } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(setWebhook).toHaveBeenCalledWith({ roomId: "room-new", url: URL_OK }));
    expect(saveRoom).toHaveBeenCalledWith({ ladder: "SME", teamKey: "iam", label: "IAM SME", enabled: true });
    expect(saveRoom.mock.invocationCallOrder[0]).toBeLessThan(setWebhook.mock.invocationCallOrder[0]);
    expect(await screen.findByText("IAM Chat room saved.")).toBeInTheDocument();
  });

  it("changes a saved room's URL without saving the room again", async () => {
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    fireEvent.click(within(rowOf("Integration")).getByRole("button", { name: "Change the Chat room URL of Integration" }));
    fireEvent.change(screen.getByLabelText("Google Chat webhook URL for Integration"), { target: { value: URL_OK } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(setWebhook).toHaveBeenCalledWith({ roomId: "room-int", url: URL_OK }));
    expect(saveRoom).not.toHaveBeenCalled();
  });

  it("refuses a URL that is not a Google Chat webhook, and saves nothing", () => {
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    fireEvent.click(within(rowOf("IAM")).getByRole("button", { name: "Add a Chat room URL for IAM" }));
    fireEvent.change(screen.getByLabelText("Google Chat webhook URL for IAM"), {
      target: { value: "https://example.com/hook" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByRole("alert")).toHaveTextContent("isn't a Google Chat webhook URL");
    expect(saveRoom).not.toHaveBeenCalled();
    expect(setWebhook).not.toHaveBeenCalled();
  });

  it("shows the server's refusal and keeps the form", async () => {
    setWebhook.mockRejectedValue(new Error("the webhook URL was refused"));
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    fireEvent.click(within(rowOf("Integration")).getByRole("button", { name: "Change the Chat room URL of Integration" }));
    fireEvent.change(screen.getByLabelText("Google Chat webhook URL for Integration"), { target: { value: URL_OK } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("the webhook URL was refused")).toBeInTheDocument();
    expect(screen.getByLabelText("Google Chat webhook URL for Integration")).toBeInTheDocument();
  });

  it("sends a test card to a saved room", async () => {
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    fireEvent.click(within(rowOf("Integration")).getByRole("button", { name: "Send a test card to Integration's Chat room" }));
    await waitFor(() => expect(testRoom).toHaveBeenCalledWith("room-int"));
  });

  it("removes a room only after a confirmation that says what follows", async () => {
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    fireEvent.click(within(rowOf("Integration")).getByRole("button", { name: "Remove Integration's Chat room" }));
    expect(deleteRoom).not.toHaveBeenCalled();
    expect(within(rowOf("Integration")).getByText(/no Chat card/)).toBeInTheDocument();
    fireEvent.click(within(rowOf("Integration")).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(deleteRoom).toHaveBeenCalledWith("room-int"));
  });

  it("offers a reader who may not change SME rooms no actions", () => {
    settings = settingsWith([room()], ["CRE"]);
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    expect(screen.queryByRole("button", { name: /Chat room/ })).not.toBeInTheDocument();
    expect(screen.getByText(/Only an SME rota admin/)).toBeInTheDocument();
  });

  it("says the rooms get cards only with Call and Chat card, and after the alert service restarts", () => {
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="call" />);
    expect(screen.getByText(/only when How people are told is Call and Chat card/)).toBeInTheDocument();
    expect(screen.getByText(/next time the alert service restarts/)).toBeInTheDocument();
  });

  it("ignores rooms of other ladders and other teams", () => {
    settings = settingsWith([room({ ladder: "SRE", teamKey: "iam" }), room({ teamKey: "asgardeo" })]);
    render(<SmeGitIssueChatRooms teams={TEAMS} channel="both" />);
    expect(within(rowOf("IAM")).getByText(/Not set/)).toBeInTheDocument();
    expect(within(rowOf("Integration")).getByText(/Not set/)).toBeInTheDocument();
  });

  it("says there is no team yet when the list is empty", () => {
    render(<SmeGitIssueChatRooms teams={[]} channel="both" />);
    expect(screen.getByText(/No Product SME team yet/)).toBeInTheDocument();
  });
});
