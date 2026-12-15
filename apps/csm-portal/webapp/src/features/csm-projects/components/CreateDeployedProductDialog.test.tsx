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

describe("CreateDeployedProductDialog", () => {
  it("asks for a version of a software product", () => {
    render(
      <CreateDeployedProductDialog projectId="proj-1" internalProject={false} isSaving={false} onClose={vi.fn()} onCreate={vi.fn()} />,
    );
    pickProduct("Identity Server");
    expect(screen.getByLabelText(/version/i, { selector: "div" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add product" })).toBeDisabled();
  });

  it("adds an internal_app product without a version", () => {
    const onCreate = vi.fn();
    render(
      <CreateDeployedProductDialog projectId="proj-1" internalProject isSaving={false} onClose={vi.fn()} onCreate={onCreate} />,
    );
    pickProduct("Billing App");
    expect(screen.queryByLabelText(/version/i, { selector: "div" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add product" }));
    expect(onCreate).toHaveBeenCalledWith({ projectId: "proj-1", productId: "p-int" });
  });

  it("lists only internal_app products for an internal project, and none for another", () => {
    const { unmount } = render(
      <CreateDeployedProductDialog projectId="proj-1" internalProject isSaving={false} onClose={vi.fn()} onCreate={vi.fn()} />,
    );
    fireEvent.mouseDown(screen.getAllByRole("combobox")[0]);
    expect(within(screen.getByRole("listbox")).queryByText("Identity Server")).not.toBeInTheDocument();
    expect(within(screen.getByRole("listbox")).getByText("Billing App")).toBeInTheDocument();
    unmount();
    render(
      <CreateDeployedProductDialog projectId="proj-1" internalProject={false} isSaving={false} onClose={vi.fn()} onCreate={vi.fn()} />,
    );
    fireEvent.mouseDown(screen.getAllByRole("combobox")[0]);
    expect(within(screen.getByRole("listbox")).queryByText("Billing App")).not.toBeInTheDocument();
  });

  it("lists an internal app already deployed in this deployment last, disabled", () => {
    render(
      <CreateDeployedProductDialog projectId="proj-1" internalProject takenProductIds={["p-int"]} isSaving={false} onClose={vi.fn()} onCreate={vi.fn()} />,
    );
    fireEvent.mouseDown(screen.getAllByRole("combobox")[0]);
    const item = within(screen.getByRole("listbox")).getByText("Billing App");
    expect(item.closest("li")).toHaveAttribute("aria-disabled", "true");
  });
});
