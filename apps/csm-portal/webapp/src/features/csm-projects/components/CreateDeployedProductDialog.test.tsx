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
import "@testing-library/jest-dom/vitest";
import CreateDeployedProductDialog from "@features/csm-projects/components/CreateDeployedProductDialog";

vi.mock("@features/csm-projects/api/useSearchProducts", () => ({
  useSearchProducts: () => ({
    data: [
      { id: "p-sw", name: "Identity Server", class: "software" },
      { id: "p-cloud", name: "Sample Cloud Service", class: "service" },
      { id: "p-int", name: "Billing App", class: "internal_app" },
    ],
    isLoading: false,
  }),
}));
vi.mock("@features/csm-projects/api/useSearchProductVersions", () => ({
  useSearchProductVersions: () => ({ data: [], isLoading: false }),
}));

function pickProduct(name: string): void {
  fireEvent.mouseDown(screen.getAllByRole("combobox")[0]);
  fireEvent.click(within(screen.getByRole("listbox")).getByText(name));
}

function renderDialog(
  projectTypeName: string | undefined,
  extra: { takenProductIds?: string[]; onCreate?: () => void } = {},
): ReturnType<typeof render> {
  return render(
    <CreateDeployedProductDialog
      projectId="proj-1"
      projectTypeName={projectTypeName}
      takenProductIds={extra.takenProductIds}
      isSaving={false}
      onClose={vi.fn()}
      onCreate={extra.onCreate ?? vi.fn()}
    />,
  );
}

function offered(): string[] {
  fireEvent.mouseDown(screen.getAllByRole("combobox")[0]);
  return within(screen.getByRole("listbox"))
    .getAllByRole("option")
    .map((o) => o.textContent ?? "");
}

describe("CreateDeployedProductDialog", () => {
  it("asks for a version of a software product", () => {
    renderDialog("Subscription");
    pickProduct("Identity Server");
    expect(screen.getByLabelText(/version/i, { selector: "div" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add product" })).toBeDisabled();
  });

  it("offers software products only in a project of any other type", () => {
    renderDialog("Managed Cloud Subscription");
    expect(offered()).toEqual(["Identity Server"]);
  });

  it.each(["Cloud Support", "Cloud Evaluation Support"])(
    "offers cloud products only in a %s project, and adds one without a version",
    (typeName) => {
      const onCreate = vi.fn();
      renderDialog(typeName, { onCreate });
      expect(offered()).toEqual(["Sample Cloud Service"]);
      fireEvent.click(within(screen.getByRole("listbox")).getByText("Sample Cloud Service"));
      expect(screen.queryByLabelText(/version/i, { selector: "div" })).not.toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Add product" }));
      expect(onCreate).toHaveBeenCalledWith({ projectId: "proj-1", productId: "p-cloud" });
    },
  );

  it("keeps the sizing fields for a cloud product", () => {
    renderDialog("Cloud Support");
    pickProduct("Sample Cloud Service");
    expect(screen.getByLabelText("Cores")).toBeInTheDocument();
    expect(screen.getByLabelText("TPS")).toBeInTheDocument();
  });

  it("adds an internal_app product without a version", () => {
    const onCreate = vi.fn();
    renderDialog("Internal App Support", { onCreate });
    pickProduct("Billing App");
    expect(screen.queryByLabelText(/version/i, { selector: "div" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add product" }));
    expect(onCreate).toHaveBeenCalledWith({ projectId: "proj-1", productId: "p-int" });
  });

  it("lists only internal_app products for an internal project", () => {
    renderDialog("Internal App Support");
    expect(offered()).toEqual(["Billing App"]);
  });

  it("offers every product while the project type is unknown", () => {
    renderDialog(undefined);
    expect(offered()).toEqual(["Identity Server", "Sample Cloud Service", "Billing App"]);
  });

  it("lists an internal app already deployed in this deployment last, disabled", () => {
    renderDialog("Internal App Support", { takenProductIds: ["p-int"] });
    fireEvent.mouseDown(screen.getAllByRole("combobox")[0]);
    const option = within(screen.getByRole("listbox")).getByRole("option", { name: "Billing App" });
    expect(option).toHaveAttribute("aria-disabled", "true");
    expect(option.parentElement).toBe(screen.getByRole("listbox"));
  });

  it("does not select a taken product when it is clicked", () => {
    renderDialog("Internal App Support", { takenProductIds: ["p-int"] });
    fireEvent.mouseDown(screen.getAllByRole("combobox")[0]);
    fireEvent.click(within(screen.getByRole("listbox")).getByText("Billing App"));
    expect(screen.getByRole("button", { name: "Add product" })).toBeDisabled();
  });
});
