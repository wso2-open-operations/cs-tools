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

import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { CatalogProduct } from "@features/csm-products/types/productCatalog";

vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

const make = (id: string, name: string, cls: CatalogProduct["class"]): CatalogProduct => ({
  id,
  name,
  code: null,
  class: cls,
  unit: null,
  businessUnit: null,
  manufacturer: null,
  description: null,
  versionCount: 0,
  retiredVersionCount: 0,
  activeVersionCount: 0,
  createdOn: "",
  updatedOn: "",
});
let products: CatalogProduct[] = [];
vi.mock("@features/csm-products/api/useGetCatalogProducts", () => ({
  useGetCatalogProducts: () => ({ data: products, isLoading: false, isError: false, refetch: vi.fn() }),
}));

import CatalogProductNamesPage from "@features/csm-products/pages/CatalogProductNamesPage";

describe("CatalogProductNamesPage", () => {
  it("lists only the names of the products of its class", () => {
    products = [make("1", "Cloud Console", "service"), make("2", "Billing Portal", "internal_app"), make("3", "Example Server", "software")];
    const { unmount } = render(<CatalogProductNamesPage productClass="service" />);
    expect(screen.getByText("Cloud Console")).toBeInTheDocument();
    expect(screen.queryByText("Billing Portal")).not.toBeInTheDocument();
    expect(screen.queryByText("Example Server")).not.toBeInTheDocument();
    unmount();

    render(<CatalogProductNamesPage productClass="internal_app" />);
    expect(screen.getByText("Billing Portal")).toBeInTheDocument();
    expect(screen.queryByText("Cloud Console")).not.toBeInTheDocument();
  });

  it("says so when there are none", () => {
    products = [make("3", "Example Server", "software")];
    render(<CatalogProductNamesPage productClass="internal_app" />);
    expect(screen.getByText("No apps.")).toBeInTheDocument();
  });
});
