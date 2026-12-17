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
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { PlaybookRun, ProductDetail } from "@features/plg/api/types";

const detachMutate = vi.fn();
const detachReset = vi.fn();
let detachState: { isPending: boolean; error: unknown } = { isPending: false, error: null };

const idleMutation = () => ({ mutate: vi.fn(), reset: vi.fn(), isPending: false, error: null });

vi.mock("@features/plg/api/hooks", () => ({
  useAttachPlaybook: () => idleMutation(),
  usePatchRunTask: () => idleMutation(),
  useDetachRun: () => ({
    mutate: detachMutate,
    reset: detachReset,
    isPending: detachState.isPending,
    error: detachState.error,
  }),
}));

// Imported after the mock, so the component binds to it.
const { PlaybookRuns } = await import("./PlaybookRuns");

const run: PlaybookRun = {
  id: "run-1",
  orgPlatformId: "pair-1",
  playbookId: "pb-1",
  playbookName: "IAM onboarding",
  description: null,
  playbookStage: "PLG_CS_ELIGIBLE",
  playbookType: "PROGRESSIVE",
  runStatus: "ACTIVE",
  taskTotal: 5,
  taskCompleted: 2,
  nextTaskName: null,
  addedBy: null,
  createdOn: "2026-12-01T00:00:00Z",
  tasks: [],
};

const detail = {
  carriesPlaybooks: false,
  healthState: "HEALTHY",
  stageName: "PLG CS Eligible",
  availablePlaybooks: [],
  runs: [run],
} as unknown as ProductDetail;

const renderRuns = () =>
  render(<PlaybookRuns organizationId="org-1" productCode="IAM" detail={detail} />);

const removeButton = () => screen.getByRole("button", { name: "Remove IAM onboarding" });
const dialog = () => screen.getByRole("dialog");

describe("removing a playbook from a pairing", () => {
  beforeEach(() => {
    detachMutate.mockReset();
    detachReset.mockReset();
    detachState = { isPending: false, error: null };
  });

  // The whole point of the dialog: the icon used to detach on the click
  // itself, so a misread row took the recorded work off the page with nothing
  // in between.
  it("asks before removing anything", () => {
    renderRuns();
    fireEvent.click(removeButton());

    expect(detachMutate).not.toHaveBeenCalled();
    expect(within(dialog()).getByText(/cannot be undone/i)).toBeInTheDocument();
  });

  it("removes the run once confirmed", () => {
    renderRuns();
    fireEvent.click(removeButton());
    fireEvent.click(within(dialog()).getByRole("button", { name: "Remove playbook" }));

    expect(detachMutate).toHaveBeenCalledTimes(1);
    expect(detachMutate.mock.calls[0][0]).toBe("run-1");
  });

  it("removes nothing when cancelled, and forgets the last failure", async () => {
    renderRuns();
    fireEvent.click(removeButton());
    fireEvent.click(within(dialog()).getByRole("button", { name: "Cancel" }));

    expect(detachMutate).not.toHaveBeenCalled();
    // Otherwise a failed attempt is still on screen the next time it opens,
    // describing a removal nobody asked for.
    expect(detachReset).toHaveBeenCalled();
    // Awaited, not asserted outright: the dialog stays mounted for the length
    // of MUI's exit transition, so a synchronous check here still finds it.
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  // The removal was asked for in the dialog, so that is where it is answered:
  // the accordion it used to report into is collapsed most of the time.
  it("keeps the dialog open to report a failure", () => {
    detachState = { isPending: false, error: new Error("playbook run not found") };
    renderRuns();
    fireEvent.click(removeButton());

    expect(within(dialog()).getByText("playbook run not found")).toBeInTheDocument();
  });

  // A closed run carries a recorded outcome the API refuses to erase, so there
  // is nothing to confirm.
  it("offers no removal on a closed run", () => {
    const closed = {
      ...detail,
      runs: [{ ...run, runStatus: "CLOSED" as const }],
    } as unknown as ProductDetail;
    render(<PlaybookRuns organizationId="org-1" productCode="IAM" detail={closed} />);

    expect(screen.queryByRole("button", { name: "Remove IAM onboarding" })).not.toBeInTheDocument();
  });
});
