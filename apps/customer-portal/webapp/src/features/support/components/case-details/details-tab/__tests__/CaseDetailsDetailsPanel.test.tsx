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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import CaseDetailsDetailsPanel from "@case-details-details/CaseDetailsDetailsPanel";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import type { CaseDetails } from "@features/support/types/cases";
import { formatDateOnly } from "@features/support/utils/support";
import LoggerProvider from "@context/logger/LoggerProvider";
import { ErrorBannerProvider } from "@context/error-banner/ErrorBannerContext";
import { SuccessBannerProvider } from "@context/success-banner/SuccessBannerContext";

const patchCase = vi.fn();
vi.mock("@features/support/api/usePatchCase", () => ({
  usePatchCase: () => ({ mutate: patchCase, isPending: false }),
}));
vi.mock("@features/settings/api/useGetProjectContacts", () => ({
  default: () => ({ data: [
    { firstName: "Amy", lastName: "Customer", email: "amy@example.com", isPortalUser: true, membershipStatus: "REGISTERED" },
    { firstName: "Amy", lastName: "Two", email: "a-customer@example.com", isPortalUser: true, membershipStatus: "REGISTERED" },
    { firstName: "Zoe", lastName: "Two", email: "z-customer@example.com", isPortalUser: true, membershipStatus: "REGISTERED" },
    { firstName: "Ivy", lastName: "Invited", email: "ivy@example.com", isPortalUser: true, membershipStatus: "INVITED" },
  ], isLoading: false, isError: false }),
}));

const mockCaseDetails: Partial<CaseDetails> = {
  id: "case-001",
  internalId: "INT-1",
  number: "CS0001001",
  createdOn: "2026-01-31 10:45:12",
  updatedOn: "2026-02-10 23:47:57",
  title: "Test case",
  description: "Desc",
  slaResponseTime: "129671000",
  product: null,
  account: { type: null, id: "acc-1", label: "Account" },
  csManager: null,
  assignedEngineer: null,
  project: { id: "p1", label: "Project" },
  type: { id: "1", label: "Incident" },
  deployment: { id: "d1", label: "Production" },
  deployedProduct: null,
  relatedCase: null,
  conversation: null,
  issueType: null,
  severity: { id: "60", label: "S0" },
  status: { id: "1", label: "Open" },
  closedOn: null,
  closedBy: null,
  hasAutoClosed: null,
};

vi.mock("@features/dashboard/utils/casesTable", () => ({
  getStatusColor: () => "warning.main",
  getSeverityColor: () => "#fa7b3f",
}));

function renderDetailsPanel(
  props: {
    data?: Partial<CaseDetails>;
    isError?: boolean;
    isServiceRequest?: boolean;
    caseId?: string;
  } = {},
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <MemoryRouter initialEntries={["/projects/p1/support/cases/case-001"]}>
      <Routes>
        <Route
          path="/projects/:projectId/support/cases/:caseId"
          element={
            <QueryClientProvider client={queryClient}>
              <ThemeProvider theme={createTheme()}>
                <LoggerProvider>
                  <ErrorBannerProvider>
                    <SuccessBannerProvider>
                      <CaseDetailsDetailsPanel
                        data={(props.data ?? mockCaseDetails) as CaseDetails}
                        caseId={props.caseId}
                        isError={props.isError ?? false}
                        isServiceRequest={props.isServiceRequest ?? false}
                      />
                    </SuccessBannerProvider>
                  </ErrorBannerProvider>
                </LoggerProvider>
              </ThemeProvider>
            </QueryClientProvider>
          }
        />
      </Routes>
    </MemoryRouter>,
  );
}

describe("CaseDetailsDetailsPanel", () => {
  it("preserves mandatory stakeholders when removing other watchers", () => {
    patchCase.mockClear();
    renderDetailsPanel({ caseId: "case-001", data: {
      ...mockCaseDetails,
      watchList: [
        { name: "Mandatory Staff Ⓦ", email: "staff@example.com", isInternal: true, locked: true },
        { name: "Amy Customer", email: "amy@example.com", isInternal: false },
      ],
    } });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    const lockedChip = screen.getByText("Mandatory Staff").closest(".MuiChip-root")!;
    expect(lockedChip.querySelector(".MuiChip-deleteIcon")).toBeNull();
    const customerChip = screen.getByText("Amy Customer").closest(".MuiChip-root")!;
    fireEvent.click(customerChip.querySelector(".MuiChip-deleteIcon")!);
    expect(screen.getByText("Mandatory Staff")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    // Only the removal is sent. The locked stakeholder is not named at all, so
    // it can't be dropped, and anyone a colleague added meanwhile is untouched.
    expect(patchCase).toHaveBeenCalledWith(
      { removeWatchers: ["amy@example.com"] }, expect.anything(),
    );
  });

  it("sends only the added watcher, never the whole list", () => {
    patchCase.mockClear();
    renderDetailsPanel({ caseId: "case-001", data: {
      ...mockCaseDetails,
      watchList: [{ name: "Staff Ⓦ", email: "staff@example.com", isInternal: true }],
    } });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Watch List" }));
    fireEvent.click(screen.getByRole("option", { name: /Amy Customer/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(patchCase).toHaveBeenCalledWith(
      { addWatchers: ["amy@example.com"] }, expect.anything(),
    );
  });

  it("uses one editor, lets a project contact be removed and re-added, and keeps internal watchers from being removed", () => {
    patchCase.mockClear();
    renderDetailsPanel({ caseId: "case-001", data: {
      ...mockCaseDetails,
      watchList: [
        { name: "Staff Ⓦ", email: "staff@example.com", isInternal: true },
        { name: "Amy Customer", email: "amy@example.com", isInternal: false },
      ],
    } });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    const staffChip = screen.getByText("Staff").closest(".MuiChip-root")!;
    expect(within(staffChip as HTMLElement).getByRole("img", { name: "Technical Team" })).toBeInTheDocument();
    expect(staffChip.querySelector(".MuiChip-deleteIcon")).toBeNull();
    const amyChip = screen.getByText("Amy Customer").closest(".MuiChip-root")!;
    fireEvent.click(amyChip.querySelector(".MuiChip-deleteIcon")!);
    const input = screen.getByRole("combobox", { name: "Watch List" });
    fireEvent.mouseDown(input);
    fireEvent.click(screen.getByRole("option", { name: /Amy Customer/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    // Removed and re-added is no change at all: nothing is sent.
    expect(patchCase).not.toHaveBeenCalled();
  });

  it("disables an internal watcher in the list and says they cannot be removed", async () => {
    patchCase.mockClear();
    renderDetailsPanel({ caseId: "case-001", data: {
      ...mockCaseDetails,
      watchList: [{ name: "Staff Ⓦ", email: "staff@example.com", isInternal: true }],
    } });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Watch List" }));
    const staff = screen.getByRole("option", { name: /Staff/ });
    expect(staff).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(staff);
    fireEvent.mouseOver(within(staff).getByText(/Staff/));
    expect(await screen.findByText(/Support engineers cannot be removed from the watch list/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(patchCase).not.toHaveBeenCalled();
  });

  it.each([true, false])("cleans the creator name and badges only backend-confirmed internal creators (%s)", (createdByIsInternal) => {
    renderDetailsPanel({ data: {
      ...mockCaseDetails,
      createdBy: "Jane Ⓦ Doe",
      createdByIsInternal,
    } });
    expect(screen.getByText("Jane Doe")).toBeInTheDocument();
    expect(screen.queryByText(/[Ⓦⓦ]/u)).not.toBeInTheDocument();
    expect(screen.queryAllByRole("img", { name: "Technical Team" })).toHaveLength(createdByIsInternal ? 1 : 0);
  });

  it.each([true, false])("omits the divider when all watchers have the same user type (%s)", (isInternal) => {
    renderDetailsPanel({ data: {
      ...mockCaseDetails,
      watchList: [{ name: "Amy", email: "amy@example.com", isInternal }],
    } });
    expect(within(screen.getByLabelText("Watch list")).queryByRole("separator")).not.toBeInTheDocument();
  });

  it("shows customers first, then a divider and internal users, sorting each group alphabetically", () => {
    renderDetailsPanel({ data: {
      ...mockCaseDetails,
      watchList: [
        { email: "z-staff@example.com", name: "Zara ⓦ", isInternal: true },
        { email: "z-customer@example.com", name: "Zoe" },
        { email: "a-staff@example.com", name: "alice Ⓦ", isInternal: true },
        { email: "a-customer@example.com", name: "Amy", isInternal: false },
      ],
    } });
    const list = screen.getByLabelText("Watch list");
    expect(list.textContent).toBe("AmyZoealiceZara");
    expect(within(list).getByRole("separator")).toBeInTheDocument();
    expect(within(list).getAllByRole("img", { name: "Technical Team" })).toHaveLength(2);
    expect(screen.queryByText("External Users")).not.toBeInTheDocument();
    expect(screen.queryByText(/ⓦ|Ⓦ/)).not.toBeInTheDocument();
  });

  it("groups a project contact with the customers whatever their user type, and everyone else with the internal team", () => {
    renderDetailsPanel({ data: {
      ...mockCaseDetails,
      watchList: [
        { email: "amy@example.com", name: "Amy Customer", isInternal: true },
        { email: "staff@example.com", name: "Sam Staff", isInternal: false },
      ],
    } });
    const list = screen.getByLabelText("Watch list");
    expect(list.textContent).toBe("Amy CustomerSam Staff");
    const amy = screen.getByText("Amy Customer").closest(".MuiChip-root") as HTMLElement;
    const sam = screen.getByText("Sam Staff").closest(".MuiChip-root") as HTMLElement;
    expect(within(amy).queryByRole("img", { name: "Technical Team" })).not.toBeInTheDocument();
    expect(within(sam).getByRole("img", { name: "Technical Team" })).toBeInTheDocument();
    expect(within(list).getByRole("separator")).toBeInTheDocument();
  });

  it("does not let an invited contact be added, and says they must register first", async () => {
    patchCase.mockClear();
    renderDetailsPanel({ caseId: "case-001", data: { ...mockCaseDetails, watchList: [] } });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Watch List" }));
    const ivy = screen.getByRole("option", { name: /Ivy Invited/ });
    expect(ivy).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(ivy);
    expect(screen.queryByRole("button", { name: /Ivy Invited/ })).not.toBeInTheDocument();
    fireEvent.mouseOver(within(ivy).getByText(/Ivy Invited/));
    expect(await screen.findByText(/Invitation pending/)).toBeInTheDocument();
    expect(screen.getByRole("option", { name: /Amy Customer/ })).not.toHaveAttribute("aria-disabled", "true");
  });

  it("lets an invited contact already on the watch list be unchecked, but not checked again", () => {
    patchCase.mockClear();
    renderDetailsPanel({ caseId: "case-001", data: {
      ...mockCaseDetails,
      watchList: [{ email: "ivy@example.com", name: "Ivy Invited", isInternal: false }],
    } });
    fireEvent.click(screen.getByRole("button", { name: "Edit" }));
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Watch List" }));
    const checked = screen.getByRole("option", { name: /Ivy Invited/ });
    expect(checked).not.toHaveAttribute("aria-disabled", "true");
    fireEvent.click(checked);
    expect(screen.getByRole("option", { name: /Ivy Invited/ })).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(patchCase).toHaveBeenCalledWith(
      { removeWatchers: ["ivy@example.com"] }, expect.anything(),
    );
  });

  it("should render Case Overview card as first section with title", () => {
    renderDetailsPanel();
    expect(screen.getByText("Case Overview")).toBeInTheDocument();
  });

  it("should show the related case number as a link in Case Overview", () => {
    renderDetailsPanel({
      data: {
        ...mockCaseDetails,
        relatedCase: { id: "case-closed", label: "CS0378824" },
      },
    });

    expect(screen.getByText("Related Case")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "CS0378824" })).toHaveAttribute(
      "href",
      "/projects/p1/support/cases/case-closed",
    );
  });

  it("should omit Related Case from Case Overview when the case has none", () => {
    renderDetailsPanel();
    expect(screen.queryByText("Related Case")).not.toBeInTheDocument();
  });

  it("should render case overview section with API data", () => {
    renderDetailsPanel();
    expect(screen.getByText("Case ID")).toBeInTheDocument();
    expect(screen.getByText("CS0001001")).toBeInTheDocument();
    expect(screen.getByText("Status")).toBeInTheDocument();
    expect(screen.getByText("Open")).toBeInTheDocument();
    expect(screen.getByText("Severity")).toBeInTheDocument();
    expect(screen.getByText("S0")).toBeInTheDocument();
    expect(screen.getByText("Category")).toBeInTheDocument();
    expect(screen.getAllByText("--").length).toBeGreaterThan(0);
  });

  it("should render case overview dates and SLA", () => {
    renderDetailsPanel();
    expect(screen.getByText("Created Date")).toBeInTheDocument();
    expect(
      screen.getByText(formatDateOnly(mockCaseDetails.createdOn)),
    ).toBeInTheDocument();
    expect(screen.getByText("Last Updated")).toBeInTheDocument();
    expect(
      screen.getByText(formatDateOnly(mockCaseDetails.updatedOn)),
    ).toBeInTheDocument();
    expect(screen.getAllByText("--").length).toBeGreaterThan(0);
  });

  it("should render Product & Environment card with API data", () => {
    renderDetailsPanel();
    expect(screen.getByText("Product & Environment")).toBeInTheDocument();
    expect(screen.getByText("Product Name")).toBeInTheDocument();
    expect(screen.getByText("Environment Type")).toBeInTheDocument();
    expect(screen.getByText("Production")).toBeInTheDocument();
  });

  it("should render Customer Information card with API data", () => {
    renderDetailsPanel({
      data: {
        ...mockCaseDetails,
        csManager: "Jane Doe",
      },
    });
    expect(screen.getByText("Customer Information")).toBeInTheDocument();
    expect(screen.getByText("Organization")).toBeInTheDocument();
    expect(screen.getByText("Account")).toBeInTheDocument();
    expect(screen.getByText("Account Type")).toBeInTheDocument();
    expect(screen.queryByText("CS Manager")).not.toBeInTheDocument();
    expect(screen.getAllByText("Project").length).toBeGreaterThan(0);
  });

  it("should render Closed Case Details section when case is closed", () => {
    renderDetailsPanel({
      data: {
        ...mockCaseDetails,
        status: { id: "3", label: "Closed" },
        closedOn: "2026-02-20 01:34:44",
        closedBy: { id: "bcc4881f", name: "Anuradha Basnayake" },
      },
    });
    expect(screen.getByText("Closed Case Details")).toBeInTheDocument();
    expect(screen.getByText("Closed On")).toBeInTheDocument();
    expect(screen.getByText("Closed By")).toBeInTheDocument();
    expect(screen.queryByText("Close Notes")).not.toBeInTheDocument();
    expect(screen.getByText("Anuradha Basnayake")).toBeInTheDocument();
  });

  it("should not render Closed Case Details when case is not closed", () => {
    renderDetailsPanel();
    expect(screen.queryByText("Closed Case Details")).not.toBeInTheDocument();
  });

  it("should display -- for null or undefined values and hide Assigned Engineer when null", () => {
    renderDetailsPanel({
      data: {
        ...mockCaseDetails,
        product: null,
        deployedProduct: null,
        assignedEngineer: null,
        csManager: null,
        issueType: null,
      },
    });
    const dashes = screen.getAllByText("--");
    expect(dashes.length).toBeGreaterThan(0);
    expect(screen.queryByText("Assigned Engineer")).not.toBeInTheDocument();
  });

  it("should show Error500Page and error message when isError is true", () => {
    renderDetailsPanel({ data: undefined, isError: true });
    expect(
      screen.getByText("Something went wrong while loading case details."),
    ).toBeInTheDocument();
    const img = document.querySelector("img");
    expect(img).toBeInTheDocument();
  });

  it("should render service request overview without a description card when isServiceRequest", () => {
    renderDetailsPanel({
      isServiceRequest: true,
      data: {
        ...mockCaseDetails,
        description: "<p>deploy jar</p>",
        severity: null,
        issueType: null,
        changeRequests: [{ id: "cr-1", label: "JAR Deployment" }],
        assignedTeam: { id: "team-1", label: "L2 Team" },
        duration: "2h",
      },
    });
    expect(screen.getByText("Service Request Overview")).toBeInTheDocument();
    expect(screen.getByText("Request number")).toBeInTheDocument();
    expect(screen.getByText("Sequence ID")).toBeInTheDocument();
    expect(screen.getByText("Duration")).toBeInTheDocument();
    expect(screen.getAllByText("Assigned team").length).toBeGreaterThan(0);
    expect(screen.queryByText("Description")).not.toBeInTheDocument();
    expect(screen.queryByText("deploy jar")).not.toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "View related change request" }),
    ).toHaveAttribute("href", "/projects/p1/support/change-requests/cr-1");
  });

  it("hides the marker of the nested-list wrapper li in a service request description but keeps normal bullets", () => {
    const { container } = renderDetailsPanel({
      isServiceRequest: true,
      data: {
        ...mockCaseDetails,
        description:
          '<ul><li value="1">Parent</li><li value="2" class="editor-list-item-nested"><ul><li value="1">Child</li></ul></li></ul>',
      },
    });
      const wrapper = container.querySelector("li.editor-list-item-nested");
      const normal = container.querySelector("li:not(.editor-list-item-nested)");
      expect(wrapper).not.toBeNull();
      expect(normal).not.toBeNull();
      expect(getComputedStyle(wrapper as Element).listStyleType).toBe("none");
      expect(getComputedStyle(normal as Element).listStyleType).not.toBe("none");
  });
});
