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
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { CatalogProduct, CatalogVersion } from "@features/csm-products/types/productCatalog";

vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

let canManage = false;
vi.mock("@context/current-user/usePortalAccess", () => ({ usePortalAccess: () => ({ canManageProductCatalog: canManage }) }));
vi.mock("@context/success-banner/SuccessBannerContext", () => ({ useSuccessBanner: () => ({ showSuccess: vi.fn() }) }));

const product: CatalogProduct = {
  id: "p1",
  name: "Example Server",
  code: "exs",
  class: "software",
  unit: "integration",
  businessUnit: "integration_software",
  manufacturer: "wso2",
  description: null,
  versionCount: 1,
  retiredVersionCount: 0,
  activeVersionCount: 1,
  createdOn: "",
  updatedOn: "",
};
const version: CatalogVersion = {
  id: "v1",
  productId: "p1",
  productName: "Example Server",
  productCode: "exs",
  version: "1.0.0",
  deploymentProfile: "All In One",
  serialNumber: null,
  currentSupportStatus: "available",
  releaseDate: "2024-01-15",
  earliestPossibleSupportEolDate: null,
  supportEolDate: null,
  supportEolAnnouncementDate: null,
  publicId: 1001,
  publicName: null,
  publicAbbreviation: "exs",
  description: null,
  isPublic: true,
  showInSupportMatrix: true,
  tags: [],
  releaseLinks: null,
  legacyStatus: true,
  releaseLineId: null,
  releaseLineName: null,
  carbon: null,
  retiredOn: null,
  createdOn: "",
  updatedOn: "",
};
vi.mock("@features/csm-products/api/useGetCatalogProducts", () => ({
  useGetCatalogProducts: () => ({ data: [product], isLoading: false, isError: false, refetch: vi.fn() }),
}));
vi.mock("@features/csm-products/api/useGetCatalogVersions", () => ({
  useGetAllCatalogVersions: () => ({ data: [version], isLoading: false, isError: false, refetch: vi.fn() }),
}));
vi.mock("@features/csm-products/components/AddProductDialog", () => ({ default: () => null }));
vi.mock("@features/csm-products/components/AddVersionDialog", () => ({ default: () => null }));
vi.mock("@features/csm-products/components/VersionEditDialog", () => ({ default: () => <div>edit dialog</div> }));

import ProductCatalogPage from "@features/csm-products/pages/ProductCatalogPage";

describe("ProductCatalogPage read-only view", () => {
  beforeEach(() => {
    canManage = false;
  });

  // The product name is a real button, so the view opens from the keyboard
  // too (a native button takes focus and answers Enter and Space).
  it("opens the read-only view from the product name button", () => {
    render(<ProductCatalogPage />);
    const open = screen.getByRole("button", { name: "View Example Server 1.0.0" });
    expect(open.tagName).toBe("BUTTON");
    fireEvent.click(open);
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("Example Server 1.0.0")).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();
  });

  it("opens filtered on Available and Support Matrix, and Reset clears every filter", () => {
    render(<ProductCatalogPage />);
    expect(screen.getByRole("combobox", { name: "Published on" })).toHaveTextContent("Support Matrix");
    expect(screen.getByRole("combobox", { name: "Status" })).toHaveTextContent("Available");

    // The default view opens filtered, so Reset is offered at once.
    fireEvent.click(screen.getByRole("button", { name: "Reset" }));
    expect(screen.getByRole("combobox", { name: "Published on" })).toHaveTextContent("Any");
    expect(screen.getByRole("combobox", { name: "Status" })).not.toHaveTextContent("Available");
    expect(screen.queryByRole("button", { name: "Reset" })).not.toBeInTheDocument();
  });

  it("offers Edit in the read-only view to a catalogue manager", () => {
    canManage = true;
    render(<ProductCatalogPage />);
    fireEvent.click(screen.getByRole("button", { name: "View Example Server 1.0.0" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Edit" }));
    expect(screen.getByText("edit dialog")).toBeInTheDocument();
  });
});
