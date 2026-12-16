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

import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

let canManage = true;
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => ({ canManageProductCatalog: canManage }),
}));
vi.mock("@context/success-banner/SuccessBannerContext", () => ({ useSuccessBanner: () => ({ showSuccess: vi.fn() }) }));
vi.mock("@hooks/useSectionTabs", () => ({
  useRouteTabs: () => ({ tabs: [], activeKey: "", onChange: vi.fn() }),
}));
vi.mock("@components/section-tabs/SectionTabs", () => ({ default: () => <div>tabs</div> }));
vi.mock("@features/csm-products/api/useGetCatalogProducts", () => ({
  useGetCatalogProducts: () => ({ data: [], isLoading: false, isError: false }),
}));
vi.mock("@features/csm-products/components/AddProductDialog", () => ({
  default: ({ initialClass }: { initialClass?: string }) => <div>add product dialog {initialClass ?? "default"}</div>,
}));
vi.mock("@features/csm-products/components/AddVersionDialog", () => ({ default: () => <div>add version dialog</div> }));

import ProductsLayout from "@features/csm-products/pages/ProductsLayout";

const renderAt = (path: string) =>
  render(
    <MemoryRouter initialEntries={[path]}>
      <ProductsLayout />
    </MemoryRouter>,
  );

describe("ProductsLayout actions", () => {
  beforeEach(() => {
    canManage = true;
  });

  it("shows Add product and Add product version above the tabs to a catalogue manager", () => {
    renderAt("/admin/product-catalog/products");
    const add = screen.getByRole("button", { name: "Add product" });
    expect(add.compareDocumentPosition(screen.getByText("tabs")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    fireEvent.click(add);
    expect(screen.getByText("add product dialog default")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add product version" }));
    expect(screen.getByText("add version dialog")).toBeInTheDocument();
  });

  it("opens Add product on the class of the Services and Apps tabs", () => {
    renderAt("/admin/product-catalog/services");
    fireEvent.click(screen.getByRole("button", { name: "Add product" }));
    expect(screen.getByText("add product dialog service")).toBeInTheDocument();
  });

  it("opens Add product on Internal App from the Apps tab", () => {
    renderAt("/admin/product-catalog/apps");
    fireEvent.click(screen.getByRole("button", { name: "Add product" }));
    expect(screen.getByText("add product dialog internal_app")).toBeInTheDocument();
  });

  it("shows no add buttons to anyone else", () => {
    canManage = false;
    renderAt("/admin/product-catalog/products");
    expect(screen.queryByRole("button", { name: "Add product" })).not.toBeInTheDocument();
  });
});
