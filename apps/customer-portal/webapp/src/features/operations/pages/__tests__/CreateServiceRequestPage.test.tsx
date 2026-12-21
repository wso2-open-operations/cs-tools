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
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import CreateServiceRequestPage from "@features/operations/pages/CreateServiceRequestPage";

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
});

// Mutable fixture state read by the mocks below, so a single test can drive
// the page into the "project has a chosen deployment and restricts SR product
// categories" scenario without re-declaring every vi.mock factory per test.
const testState = vi.hoisted(() => ({
  projectTypeLabel: undefined as string | undefined,
  srProductCategories: undefined as string[] | undefined,
  hasDeploymentAccess: false,
  deployments: [] as Record<string, unknown>[],
  deploymentProducts: [] as Record<string, unknown>[],
  searchParams: new URLSearchParams(),
}));

const { productsSearchAllSpy, productsSearchInfiniteSpy, showErrorSpy } =
  vi.hoisted(() => ({
    productsSearchAllSpy: vi.fn(),
    productsSearchInfiniteSpy: vi.fn(),
    showErrorSpy: vi.fn(),
  }));

afterEach(() => {
  testState.projectTypeLabel = undefined;
  testState.srProductCategories = undefined;
  testState.hasDeploymentAccess = false;
  testState.deployments = [];
  testState.deploymentProducts = [];
  testState.searchParams = new URLSearchParams();
  productsSearchAllSpy.mockClear();
  productsSearchInfiniteSpy.mockClear();
  showErrorSpy.mockClear();
});

vi.mock("react-router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("react-router")>();
  return {
    ...actual,
    useParams: () => ({ projectId: "proj-1" }),
    useSearchParams: () => [testState.searchParams, vi.fn()],
    useLocation: () => ({ pathname: "/projects/proj-1/operations/service-requests/create", state: null }),
  };
});

vi.mock("@hooks/useModifierAwareNavigate", () => ({
  useModifierAwareNavigate: () => vi.fn(),
}));

vi.mock("@api/useGetProjectDetails", () => ({
  default: () => ({
    data: {
      name: "Demo",
      account: { name: "Acct" },
      type: testState.projectTypeLabel
        ? { label: testState.projectTypeLabel }
        : undefined,
    },
    isLoading: false,
  }),
}));

vi.mock("@api/useGetProjectFilters", () => ({
  default: () => ({
    data: { deployments: [{ id: "d1", label: "Prod" }], products: [] },
    isLoading: false,
  }),
}));

vi.mock("@features/operations/api/useSearchCatalogs", () => ({
  useSearchCatalogs: () => ({ data: { catalogs: [] }, isLoading: false }),
}));

vi.mock("@features/operations/api/useGetCatalogItemVariables", () => ({
  useGetCatalogItemVariables: () => ({ data: undefined, isLoading: false }),
}));

vi.mock("@features/settings/api/useGetProjectContacts", () => ({
  default: () => ({
    data: [
      { firstName: "Jane", lastName: "Doe", email: "jane@test.dev", membershipStatus: "REGISTERED", isCsAdmin: false, isPortalUser: true, isSecurityContact: false },
      { firstName: "Sam", lastName: "Sec", email: "sam@test.dev", membershipStatus: "REGISTERED", isCsAdmin: false, isPortalUser: false, isSecurityContact: true },
      { firstName: "Ian", lastName: "Invited", email: "ian@test.dev", membershipStatus: "INVITED", isCsAdmin: false, isPortalUser: true, isSecurityContact: false },
    ],
    isLoading: false,
    isError: false,
  }),
}));

vi.mock("@features/operations/api/usePostCase", () => ({
  usePostCase: () => ({ mutate: vi.fn(), mutateAsync: vi.fn(), isPending: false }),
}));

vi.mock("@api/useStoredAttachments", () => ({
  useStoredAttachmentUpload: () => ({
    upload: { mutate: vi.fn(), mutateAsync: vi.fn() },
    confirm: { mutate: vi.fn(), mutateAsync: vi.fn() },
  }),
}));

vi.mock("@context/error-banner/ErrorBannerContext", () => ({
  useErrorBanner: () => ({ showError: showErrorSpy }),
}));

vi.mock("@context/linear-loader/LoaderContext", () => ({
  useLoader: () => ({ showLoader: vi.fn(), hideLoader: vi.fn() }),
}));

vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({ error: vi.fn(), debug: vi.fn() }),
}));

vi.mock("@api/useGetProjectFeatures", () => ({
  default: () => ({
    data: {
      hasServiceRequestReadAccess: true,
      hasDeploymentReadAccess: testState.hasDeploymentAccess,
      hasDeploymentWriteAccess: testState.hasDeploymentAccess,
      acceptedSeverityValues: [],
      srProductCategories: testState.srProductCategories,
    },
    isLoading: false,
  }),
}));

vi.mock("@api/usePostProjectDeploymentsSearch", () => ({
  usePostProjectDeploymentsSearchInfinite: () => ({
    data: { pages: [{ deployments: testState.deployments }] },
    isLoading: false,
    isFetchingNextPage: false,
    hasNextPage: false,
    fetchNextPage: vi.fn(),
  }),
}));

vi.mock("@features/project-details/api/usePostDeploymentProductsSearch", () => ({
  usePostDeploymentProductsSearchInfinite: (
    id: string,
    opts: Record<string, unknown>,
  ) => {
    productsSearchInfiniteSpy(id, opts);
    return {
      data: { pages: [] },
      isLoading: false,
      isError: false,
      isFetchingNextPage: false,
      hasNextPage: false,
      fetchNextPage: vi.fn(),
    };
  },
  usePostDeploymentProductsSearchAll: (
    id: string,
    opts: Record<string, unknown>,
  ) => {
    productsSearchAllSpy(id, opts);
    return {
      data: testState.deploymentProducts,
      isLoading: false,
      isError: false,
    };
  },
  extractDeploymentProducts: () => [],
}));

vi.mock("@features/settings/api/useGetUserDetails", () => ({
  default: () => ({ data: { email: "user@test.dev" }, isLoading: false }),
}));

vi.mock("@/hooks/useAuthApiClient", () => ({
  useAuthApiClient: () => vi.fn(),
}));

vi.mock("@tanstack/react-query", async (importOriginal) => {
  const actual = (await importOriginal()) as object;
  return {
    ...actual,
    useQueryClient: () => ({ invalidateQueries: vi.fn() }),
  };
});

vi.mock("@context/success-banner/SuccessBannerContext", () => ({
  useSuccessBanner: () => ({ showSuccess: vi.fn() }),
}));

describe("CreateServiceRequestPage", () => {
  it("pre-fills the watch list with the project's eligible registered contacts", () => {
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter>
          <CreateServiceRequestPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.getByText("Jane Doe")).toBeInTheDocument();
    // A security-only contact is not pre-filled, and an invited one is not offered.
    expect(screen.queryByText("Sam Sec")).not.toBeInTheDocument();
    expect(screen.queryByText("Ian Invited")).not.toBeInTheDocument();
  });

  it("renders create service request heading", () => {
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter>
          <CreateServiceRequestPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.getByText(/Create Service Request/i)).toBeInTheDocument();
  });

  it("fetches the full product list exhaustively, instead of lazily paging it, once a project restricts SR product categories", () => {
    // Regression guard: lazy, scroll-triggered pagination can strand eligible
    // products on a later page once the client-side category filter is
    // applied (a fetched page made entirely of NULL-category products
    // filters down to an empty, unscrollable menu while more pages remain).
    // A deployment selected via the ?deploymentId= prefill (no UI
    // interaction needed) must switch the page onto the exhaustive
    // usePostDeploymentProductsSearchAll hook and disable the lazy infinite
    // one, rather than feeding it a filter it can never fully page through.
    testState.projectTypeLabel = "Managed Cloud Subscription";
    testState.srProductCategories = ["ms", "pc"];
    testState.deployments = [
      {
        id: "d1",
        name: "Prod",
        description: null,
        url: null,
        project: { id: "proj-1", label: "Demo" },
        type: { id: "t1", label: "Primary Production" },
      },
    ];
    testState.searchParams = new URLSearchParams({ deploymentId: "d1" });

    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter>
          <CreateServiceRequestPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(productsSearchAllSpy).toHaveBeenCalledWith(
      "d1",
      expect.objectContaining({
        enabled: true,
        request: { filters: { productCategories: ["ms", "pc"] } },
      }),
    );
    expect(productsSearchInfiniteSpy).toHaveBeenCalledWith(
      "d1",
      expect.objectContaining({ enabled: false }),
    );
  });

  it("uses the lazy infinite product list when the project has no category restriction", () => {
    testState.projectTypeLabel = "Managed Cloud Subscription";
    testState.srProductCategories = undefined;
    testState.deployments = [
      {
        id: "d1",
        name: "Prod",
        description: null,
        url: null,
        project: { id: "proj-1", label: "Demo" },
        type: { id: "t1", label: "Primary Production" },
      },
    ];
    testState.searchParams = new URLSearchParams({ deploymentId: "d1" });

    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter>
          <CreateServiceRequestPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(productsSearchInfiniteSpy).toHaveBeenCalledWith(
      "d1",
      expect.objectContaining({ enabled: true }),
    );
    expect(productsSearchAllSpy).toHaveBeenCalledWith(
      "d1",
      expect.objectContaining({ enabled: false }),
    );
  });

  describe("product picked on the Deployments tab", () => {
    const primaryProduction = {
      id: "d1",
      name: "Prod",
      description: null,
      url: null,
      project: { id: "proj-1", label: "Demo" },
      type: { id: "t1", label: "Primary Production" },
    };
    const leftOutProductId = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee";
    const allowedProductId = "11111111-2222-4333-8444-555555555555";

    function renderWithPrefill(productId: string): HTMLElement {
      testState.projectTypeLabel = "Managed Cloud Subscription";
      testState.srProductCategories = ["ms", "pc"];
      // With deployment access the user picks the deployment; nothing
      // auto-selects it, so only the link can fill it in.
      testState.hasDeploymentAccess = true;
      testState.deployments = [primaryProduction];
      testState.deploymentProducts = [
        {
          id: leftOutProductId,
          product: { id: "p1", label: "WSO2 Integrator: MI" },
          version: { id: "v1", label: "4.0.0" },
          category: undefined,
        },
        {
          id: allowedProductId,
          product: { id: "p2", label: "WSO2 API Manager" },
          version: { id: "v2", label: "4.3.0" },
          category: "ms",
        },
      ];
      testState.searchParams = new URLSearchParams({
        deploymentId: "d1",
        productId,
      });
      const { container } = render(
        <QueryClientProvider client={queryClient}>
          <MemoryRouter>
            <CreateServiceRequestPage />
          </MemoryRouter>
        </QueryClientProvider>,
      );
      return container;
    }

    it("never shows the id of a product the project's rules leave out", () => {
      renderWithPrefill(leftOutProductId);

      expect(screen.queryByText(leftOutProductId)).not.toBeInTheDocument();
      expect(screen.getByText("Select Product Version...")).toBeInTheDocument();
    });

    it("shows the name and version of a product the form lists", () => {
      renderWithPrefill(allowedProductId);

      expect(screen.queryByText(allowedProductId)).not.toBeInTheDocument();
      expect(screen.getByText(/WSO2 API Manager.*4\.3\.0/)).toBeInTheDocument();
    });

    it("submits with the linked deployment and product without asking for them again", () => {
      const container = renderWithPrefill(allowedProductId);

      const form = container.querySelector("form");
      expect(form).not.toBeNull();
      fireEvent.submit(form!);

      // The first check left is the request type, which the user still has to pick.
      expect(showErrorSpy).toHaveBeenCalledWith(
        "Please select a request type (catalog item).",
      );
      expect(showErrorSpy).not.toHaveBeenCalledWith(
        "Please select a deployment type.",
      );
    });
  });
});
