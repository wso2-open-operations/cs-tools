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

import type { ReactElement } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import LoggerProvider from "@context/logger/LoggerProvider";
import { ErrorBannerProvider } from "@context/error-banner/ErrorBannerContext";
import DeploymentCard from "@features/project-details/components/deployments/DeploymentCard";
import type { SelectedDeploymentProduct } from "@features/project-details/types/deployments";
import type { ProjectDeploymentItem } from "@features/project-details/types/deployments";

const mockDeployment: ProjectDeploymentItem = {
  id: "dep-1",
  name: "Production",
  createdOn: "2026-01-17",
  updatedOn: "2026-01-17",
  description: "Primary production environment",
  url: "https://api.example.com",
  project: { id: "proj-1", label: "Test Project" },
  type: { id: "3", label: "Staging" },
};

// Stable results: the product form reacts to changes in these hook results, so a
// mock that returns a fresh object each render would re-render it forever once
// the card is expanded.
const emptyQueryResult = vi.hoisted(() => ({
  data: [] as never[],
  isLoading: false,
  isError: false,
}));

vi.mock(
  "@features/project-details/api/usePostDeploymentProductsSearch",
  () => ({
    usePostDeploymentProductsSearchAll: () => emptyQueryResult,
  }),
);

vi.mock("@features/project-details/api/useGetProducts", () => ({
  useGetProducts: () => emptyQueryResult,
}));
vi.mock("@features/project-details/api/useSearchProductVersions", () => ({
  useSearchProductVersions: () => emptyQueryResult,
}));
vi.mock("@features/project-details/api/usePostDeploymentProduct", () => ({
  usePostDeploymentProduct: () => ({
    mutateAsync: vi.fn(),
    isPending: false,
  }),
}));
vi.mock("@features/project-details/api/usePatchDeploymentProduct", () => ({
  usePatchDeploymentProduct: () => ({
    mutateAsync: vi.fn(),
    isPending: false,
  }),
}));

vi.mock("@features/project-details/api/useInfiniteDeploymentDocuments", () => ({
  useInfiniteDeploymentDocuments: () => ({
    data: { pages: [{ attachments: [], totalRecords: 0 }], pageParams: [0] },
    isLoading: false,
    isError: false,
    fetchNextPage: vi.fn(),
    hasNextPage: false,
    isFetchingNextPage: false,
  }),
  flattenDeploymentDocuments: () => [],
}));

// The product list asks what the caller may do with products.
vi.mock("@hooks/useCustomerPermissions", () => ({
  useCustomerPermissions: () => ({
    can: () => true,
    isLoading: false,
    isError: false,
  }),
}));

vi.mock("@case-details-attachments/UploadAttachmentModal", () => ({
  default: () => null,
}));

vi.mock("@features/project-details/api/usePatchDeployment", () => ({
  usePatchDeployment: () => ({
    mutate: vi.fn(),
    isPending: false,
  }),
}));

vi.mock(
  "@features/project-details/components/deployments/EditDeploymentModal",
  () => ({
    default: () => null,
  }),
);

vi.mock(
  "@features/project-details/components/deployments/DeleteDeploymentModal",
  () => ({
    default: () => null,
  }),
);

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false } },
});

function renderWithProviders(ui: ReactElement) {
  return render(
    <QueryClientProvider client={queryClient}>
      <LoggerProvider config={{ level: "ERROR", prefix: "Test" }}>
        <ErrorBannerProvider>{ui}</ErrorBannerProvider>
      </LoggerProvider>
    </QueryClientProvider>,
  );
}

const defaultProductSelection = {
  selectedProduct: null as SelectedDeploymentProduct | null,
  onToggleProductSelect: vi.fn(),
};

// The card is an accordion that starts collapsed and unmounts its details, so
// the products and documents sections only exist once it is expanded.
function expandCard() {
  fireEvent.click(screen.getByRole("heading", { name: "Production" }));
}

describe("DeploymentCard", () => {
  // The URL line was dropped from the card in 759c61d8d; the summary now shows
  // the name, the type and the description.
  it("should render deployment name and url", () => {
    renderWithProviders(
      <DeploymentCard
        deployment={mockDeployment}
        {...defaultProductSelection}
      />,
    );

    expect(
      screen.getByRole("heading", { name: "Production" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("https://api.example.com")).not.toBeInTheDocument();
    expect(screen.getByText("Staging")).toBeInTheDocument();
    expect(
      screen.getByText("Primary production environment"),
    ).toBeInTheDocument();
  });

  it("should render products section", () => {
    renderWithProviders(
      <DeploymentCard
        deployment={mockDeployment}
        {...defaultProductSelection}
      />,
    );

    expandCard();

    expect(screen.getByText("WSO2 Products")).toBeInTheDocument();
    expect(screen.getAllByText("(0)").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText("No products added yet")).toBeInTheDocument();
  });

  it("should render documents section with Upload button", () => {
    renderWithProviders(
      <DeploymentCard
        deployment={mockDeployment}
        {...defaultProductSelection}
      />,
    );

    expandCard();

    expect(screen.getByRole("button", { name: /Upload/ })).toBeInTheDocument();
  });

  it("should render documents section", () => {
    renderWithProviders(
      <DeploymentCard
        deployment={mockDeployment}
        {...defaultProductSelection}
      />,
    );

    expandCard();

    expect(screen.getByText("Documents")).toBeInTheDocument();
    expect(screen.getAllByText("(0)").length).toBeGreaterThanOrEqual(1);
  });

  it("should display Not Available for null description", () => {
    const deploymentNoDesc: ProjectDeploymentItem = {
      ...mockDeployment,
      description: null,
    };

    renderWithProviders(
      <DeploymentCard
        deployment={deploymentNoDesc}
        {...defaultProductSelection}
      />,
    );

    expect(screen.getByText("Not Available")).toBeInTheDocument();
  });

  it("should display Edit and Delete icon buttons", () => {
    renderWithProviders(
      <DeploymentCard
        deployment={mockDeployment}
        {...defaultProductSelection}
      />,
    );

    expect(
      screen.getByRole("button", { name: "Edit deployment" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Delete deployment" }),
    ).toBeInTheDocument();
  });
});
