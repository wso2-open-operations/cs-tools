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
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import DeploymentProductList from "@features/project-details/components/deployments/DeploymentProductList";
import { usePostDeploymentProductsSearchAll } from "@features/project-details/api/usePostDeploymentProductsSearch";
import { useGetProducts } from "@features/project-details/api/useGetProducts";
import { useSearchProductVersions } from "@features/project-details/api/useSearchProductVersions";
import { usePostDeploymentProduct } from "@features/project-details/api/usePostDeploymentProduct";
import { usePatchDeploymentProduct } from "@features/project-details/api/usePatchDeploymentProduct";
import type { DeploymentProductItem } from "@features/project-details/types/deployments";

vi.mock("@hooks/useCustomerPermissions", () => ({
  useCustomerPermissions: () => ({
    can: () => true,
    canCreateCase: true,
    isLoading: false,
  }),
}));

vi.mock("@features/project-details/api/usePostDeploymentProductsSearch");
vi.mock("@features/project-details/api/useGetProducts");
vi.mock("@features/project-details/api/useSearchProductVersions");
vi.mock("@features/project-details/api/usePostDeploymentProduct");
vi.mock("@features/project-details/api/usePatchDeploymentProduct");

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false } },
});

function renderWithProviders(ui: ReactElement) {
  return render(
    <QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>,
  );
}

const defaultSelectionProps = {
  selectedProduct: null,
  onToggleProductSelect: vi.fn(),
};

const mockProducts: DeploymentProductItem[] = [
  {
    id: "prod-1",
    createdOn: "2026-01-17",
    updatedOn: "2026-01-17",
    description: "API Gateway",
    product: { id: "p1", label: "WSO2 API Manager" },
    deployment: { id: "dep-1", label: "Staging" },
  },
  {
    id: "prod-2",
    createdOn: "2026-01-17",
    updatedOn: "2026-01-17",
    description: "IAM",
    product: { id: "p2", label: "WSO2 Identity Server" },
    deployment: { id: "dep-1", label: "Staging" },
  },
];

describe("DeploymentProductList", () => {
  beforeEach(() => {
    vi.mocked(useGetProducts).mockReturnValue({
      data: [],
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<typeof useGetProducts>);
    vi.mocked(useSearchProductVersions).mockReturnValue({
      data: [],
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<typeof useSearchProductVersions>);
    vi.mocked(usePostDeploymentProduct).mockReturnValue({
      mutateAsync: vi.fn(),
      isPending: false,
    } as unknown as ReturnType<typeof usePostDeploymentProduct>);
    vi.mocked(usePatchDeploymentProduct).mockReturnValue({
      mutateAsync: vi.fn(),
      isPending: false,
    } as unknown as ReturnType<typeof usePatchDeploymentProduct>);
  });

  it("should render products count and Add Product button", () => {
    vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
      data: mockProducts,
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);

    renderWithProviders(
      <DeploymentProductList
        deploymentId="dep-123"
        projectId="proj-1"
        {...defaultSelectionProps}
      />,
    );

    expect(screen.getByText("WSO2 Products")).toBeInTheDocument();
    expect(screen.getByText("(2)")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Add Product/i }),
    ).toBeInTheDocument();
  });

  it("names the configured company in the products heading", () => {
    const originalConfig = window.config;
    window.config = { ...originalConfig, CUSTOMER_PORTAL_COMPANY_NAME: "Acme Corp" };
    vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
      data: mockProducts,
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);
    try {
      renderWithProviders(
        <DeploymentProductList
          deploymentId="dep-123"
          projectId="proj-1"
          {...defaultSelectionProps}
        />,
      );
      expect(screen.getByText("Acme Corp Products")).toBeInTheDocument();
      expect(screen.queryByText("WSO2 Products")).not.toBeInTheDocument();
    } finally {
      window.config = originalConfig;
    }
  });

  it("should render product labels and descriptions", () => {
    vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
      data: mockProducts,
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);

    renderWithProviders(
      <DeploymentProductList
        deploymentId="dep-123"
        projectId="proj-1"
        {...defaultSelectionProps}
      />,
    );

    expect(screen.getByText("WSO2 API Manager")).toBeInTheDocument();
    expect(screen.getByText("API Gateway")).toBeInTheDocument();
    expect(screen.getByText("WSO2 Identity Server")).toBeInTheDocument();
    expect(screen.getByText("IAM")).toBeInTheDocument();
  });

  it("should display No products added yet when products array is empty", () => {
    vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
      data: [],
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);

    renderWithProviders(
      <DeploymentProductList
        deploymentId="dep-123"
        projectId="proj-1"
        {...defaultSelectionProps}
      />,
    );

    expect(screen.getByText("WSO2 Products")).toBeInTheDocument();
    expect(screen.getByText("(0)")).toBeInTheDocument();
    expect(screen.getByText("No products added yet")).toBeInTheDocument();
  });

  it("should display Not Available for null product label", () => {
    vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
      data: [
        {
          id: "p1",
          createdOn: "",
          updatedOn: "",
          description: null,
          product: { id: "p1", label: "" },
          deployment: { id: "d1", label: "" },
        },
      ],
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);

    renderWithProviders(
      <DeploymentProductList
        deploymentId="dep-123"
        projectId="proj-1"
        {...defaultSelectionProps}
      />,
    );

    expect(screen.getAllByText("Not Available").length).toBeGreaterThan(0);
  });

  it("should show loading state", () => {
    vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
      data: undefined,
      isLoading: true,
      isError: false,
    } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);

    renderWithProviders(
      <DeploymentProductList
        deploymentId="dep-123"
        projectId="proj-1"
        {...defaultSelectionProps}
      />,
    );

    const skeletons = document.querySelectorAll(".MuiSkeleton-root");
    expect(skeletons.length).toBeGreaterThan(0);
  });

  it("should show error state when products fetch fails", () => {
    vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
      data: undefined,
      isLoading: false,
      isError: true,
    } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);

    renderWithProviders(
      <DeploymentProductList
        deploymentId="dep-123"
        projectId="proj-1"
        {...defaultSelectionProps}
      />,
    );

    expect(screen.getByText("Failed to load products")).toBeInTheDocument();
  });

  it("should open Add Product modal when button is clicked", () => {
    vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
      data: mockProducts,
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);

    renderWithProviders(
      <DeploymentProductList
        deploymentId="dep-123"
        projectId="proj-1"
        {...defaultSelectionProps}
      />,
    );

    const addButton = screen.getByRole("button", { name: /Add Product/i });
    fireEvent.click(addButton);

    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("should show the deployment profile beside the version when there is one", () => {
    vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
      data: [
        {
          id: "prod-tm",
          createdOn: "2026-01-17",
          updatedOn: "2026-01-17",
          description: "TM",
          product: { id: "p1", label: "WSO2 API Manager" },
          deployment: { id: "dep-1", label: "Staging" },
          version: {
            id: "v-tm",
            label: "4.6.0",
            deploymentProfile: "Traffic Manager",
          },
        },
        {
          id: "prod-none",
          createdOn: "2026-01-17",
          updatedOn: "2026-01-17",
          description: "no profile",
          product: { id: "p1", label: "WSO2 API Manager" },
          deployment: { id: "dep-1", label: "Staging" },
          version: { id: "v-none", label: "4.5.0" },
        },
        {
          id: "prod-aio",
          createdOn: "2026-01-17",
          updatedOn: "2026-01-17",
          description: "all in one",
          product: { id: "p1", label: "WSO2 API Manager" },
          deployment: { id: "dep-1", label: "Staging" },
          version: {
            id: "v-aio",
            label: "4.4.0",
            deploymentProfile: "All In One",
          },
        },
        {
          id: "prod-std",
          createdOn: "2026-01-17",
          updatedOn: "2026-01-17",
          description: "standard",
          product: { id: "p2", label: "WSO2 Identity Server" },
          deployment: { id: "dep-1", label: "Staging" },
          version: {
            id: "v-std",
            label: "7.0.0",
            deploymentProfile: "Standard",
          },
        },
      ],
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);

    renderWithProviders(
      <DeploymentProductList
        deploymentId="dep-123"
        projectId="proj-1"
        {...defaultSelectionProps}
      />,
    );

    expect(screen.getByText("4.6.0")).toBeInTheDocument();
    expect(screen.getByText("Traffic Manager")).toBeInTheDocument();
    // The profile-less version shows its version and no profile chip.
    expect(screen.getByText("4.5.0")).toBeInTheDocument();
    expect(screen.queryByText("All In One")).not.toBeInTheDocument();
    // Default profiles are not worth a chip on every row.
    expect(screen.getByText("4.4.0")).toBeInTheDocument();
    expect(screen.getByText("7.0.0")).toBeInTheDocument();
    expect(screen.queryByText("Standard")).not.toBeInTheDocument();
  });

  describe("selection for a service request", () => {
    const categorisedProducts: DeploymentProductItem[] = [
      { ...mockProducts[0], category: "ms" },
      { ...mockProducts[1], category: undefined },
    ];

    beforeEach(() => {
      vi.mocked(usePostDeploymentProductsSearchAll).mockReturnValue({
        data: categorisedProducts,
        isLoading: false,
        isError: false,
      } as unknown as ReturnType<typeof usePostDeploymentProductsSearchAll>);
    });

    it("shows no selection box when service requests cannot be raised here", () => {
      renderWithProviders(
        <DeploymentProductList
          deploymentId="dep-123"
          projectId="proj-1"
          {...defaultSelectionProps}
        />,
      );

      expect(screen.queryAllByRole("checkbox")).toHaveLength(0);
    });

    it("lets only products in an allowed category be picked", () => {
      const onToggleProductSelect = vi.fn();
      renderWithProviders(
        <DeploymentProductList
          deploymentId="dep-123"
          projectId="proj-1"
          selectedProduct={null}
          onToggleProductSelect={onToggleProductSelect}
          serviceRequestSelection={{
            deploymentAllowed: true,
            productCategories: ["ms", "pc"],
          }}
        />,
      );

      const allowed = screen.getByRole("checkbox", {
        name: "Select WSO2 API Manager for service request",
      });
      const leftOut = screen.getByRole("checkbox", {
        name: "Select WSO2 Identity Server for service request",
      });
      expect(allowed).toBeEnabled();
      expect(leftOut).toBeDisabled();

      fireEvent.click(leftOut);
      expect(onToggleProductSelect).not.toHaveBeenCalled();
      fireEvent.click(allowed);
      expect(onToggleProductSelect).toHaveBeenCalledWith("dep-123", "prod-1");
    });

    it("lets every product be picked when no category is required", () => {
      renderWithProviders(
        <DeploymentProductList
          deploymentId="dep-123"
          projectId="proj-1"
          {...defaultSelectionProps}
          serviceRequestSelection={{ deploymentAllowed: true }}
        />,
      );

      for (const box of screen.getAllByRole("checkbox")) {
        expect(box).toBeEnabled();
      }
    });

    it("lets no product be picked in a deployment the rules leave out", () => {
      renderWithProviders(
        <DeploymentProductList
          deploymentId="dep-123"
          projectId="proj-1"
          {...defaultSelectionProps}
          serviceRequestSelection={{ deploymentAllowed: false }}
        />,
      );

      const boxes = screen.getAllByRole("checkbox");
      expect(boxes).toHaveLength(2);
      for (const box of boxes) {
        expect(box).toBeDisabled();
      }
    });
  });
});
