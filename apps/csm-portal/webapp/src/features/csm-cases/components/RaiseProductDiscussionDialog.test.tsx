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

import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const mutateMock = vi.fn();
const addTagMock = vi.fn();
const showErrorMock = vi.fn();
let caseData: Record<string, unknown> | undefined;
let projectData: Record<string, unknown> | undefined;

type Probe = { onSubmit: (p: Record<string, unknown>) => void; onClose: () => void; [k: string]: unknown };
let dialogProps: Probe | undefined;

// main has no shared test setup for the backend URL: each test file mocks the config it loads.
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));
vi.mock("@features/csm-cases/api/useGetCsmCaseDetail", () => ({
  useGetCsmCaseDetail: () => ({ data: caseData }),
}));
vi.mock("@features/csm-projects/api/useGetProject", () => ({
  useGetProject: () => ({ data: projectData, isError: false, refetch: vi.fn() }),
}));
vi.mock("@features/csm-cases/api/useCaseProductWorkItems", () => ({
  useCaseProductWorkItems: () => ({ isSuccess: false, data: undefined }),
}));
vi.mock("@features/csm-cases/api/useCaseTags", () => ({
  useAddCaseTag: () => ({ mutateAsync: addTagMock }),
}));
vi.mock("@features/csm-cases/api/useCsmCaseGithubIssue", () => ({
  usePostCaseGithubIssue: () => ({ mutate: mutateMock, isPending: false }),
}));
vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: showErrorMock }),
}));
vi.mock("@features/csm-cases/components/CreateGithubIssueDialog", () => ({
  CreateGithubIssueDialog: (props: Probe) => {
    dialogProps = props;
    return <div data-testid="create-dialog-probe" />;
  },
}));

import { RaiseProductDiscussionDialog } from "@features/csm-cases/components/RaiseProductDiscussionDialog";
import { raiseProductDiscussionDisabledReason } from "@features/csm-cases/utils/raiseProductDiscussion";

beforeEach(() => {
  mutateMock.mockReset();
  addTagMock.mockReset();
  dialogProps = undefined;
  caseData = {
    id: "case-1",
    caseType: "case",
    product: "Alpha",
    productCatalogueName: "Alpha Catalogue",
    projectId: "proj-1",
    productContext: { updateLevel: "7.1.0.42" },
  };
  projectData = { subscriptionType: "managed_cloud_subscription", onboardingStatus: "In-Progress" };
});

afterEach(cleanup);

describe("RaiseProductDiscussionDialog", () => {
  it("renders nothing while closed", () => {
    render(<RaiseProductDiscussionDialog caseId="case-1" open={false} onClose={() => {}} />);
    expect(screen.queryByTestId("create-dialog-probe")).not.toBeInTheDocument();
  });

  it("renders nothing until the case has loaded", () => {
    caseData = undefined;
    render(<RaiseProductDiscussionDialog caseId="case-1" open onClose={() => {}} />);
    expect(screen.queryByTestId("create-dialog-probe")).not.toBeInTheDocument();
  });

  it("derives the dialog props from the case and passes initialValues through", () => {
    const initialValues = { title: "Follow-up" };
    render(<RaiseProductDiscussionDialog caseId="case-1" open onClose={() => {}} initialValues={initialValues} />);
    expect(dialogProps).toMatchObject({
      open: true,
      productName: "Alpha Catalogue",
      defaultUpdateLevel: "7.1.0.42",
      defaultMigration: false,
      onboardingInProgress: true,
      projectStatusPending: false,
      projectStatusFailed: false,
      initialValues,
    });
  });

  it("posts with the case id and an idempotency key, then calls onRaised", () => {
    const onRaised = vi.fn();
    render(<RaiseProductDiscussionDialog caseId="case-1" open onClose={() => {}} onRaised={onRaised} />);
    const payload = { title: "T", description: "D" };
    act(() => dialogProps!.onSubmit(payload));
    expect(mutateMock).toHaveBeenCalledTimes(1);
    const [vars, callbacks] = mutateMock.mock.calls[0];
    expect(vars).toMatchObject({ caseId: "case-1", ...payload });
    expect(typeof vars.idempotencyKey).toBe("string");
    expect(vars.idempotencyKey.length).toBeGreaterThan(0);
    const res = { message: "ok" };
    act(() => callbacks.onSuccess(res));
    expect(onRaised).toHaveBeenCalledWith(res);
  });
});

describe("raiseProductDiscussionDisabledReason", () => {
  it("blocks a closed case as read-only", () => {
    expect(raiseProductDiscussionDisabledReason({ state: "closed" })).toBe(
      "This case is closed — it's read-only.",
    );
  });
  it("blocks awaiting_info with the allowed-states message", () => {
    expect(raiseProductDiscussionDisabledReason({ state: "awaiting_info" })).toBe(
      "Git issues can only be raised while the case is Open, Work in progress, Waiting on WSO2, or Reopened.",
    );
  });
  it.each(["open", "work_in_progress", "waiting_on_wso2", "reopened"])("allows %s", (state) => {
    expect(raiseProductDiscussionDisabledReason({ state })).toBeNull();
  });

  describe("with git internals on", () => {
    const msg = "Product discussions can only be opened while the case is Work in progress (Ongoing).";
    const on = { gitInternals: true };
    it("still blocks a closed case as read-only", () => {
      expect(raiseProductDiscussionDisabledReason({ state: "closed" }, on)).toBe(
        "This case is closed — it's read-only.",
      );
    });
    it("allows only Work in progress with an ongoing work state", () => {
      expect(raiseProductDiscussionDisabledReason({ state: "work_in_progress", workState: "ongoing" }, on)).toBeNull();
    });
    it.each([
      ["work_in_progress", "paused"],
      ["work_in_progress", null],
      ["open", "ongoing"],
      ["waiting_on_wso2", "ongoing"],
      ["reopened", undefined],
    ])("blocks %s / %s", (state, workState) => {
      expect(raiseProductDiscussionDisabledReason({ state, workState }, on)).toBe(msg);
    });
  });
});
