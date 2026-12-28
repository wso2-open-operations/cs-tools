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
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import AddProductModal from "@features/project-details/components/deployments/AddProductModal";
import { useGetProducts } from "@features/project-details/api/useGetProducts";
import { useSearchProductVersions } from "@features/project-details/api/useSearchProductVersions";
import { usePostDeploymentProduct } from "@features/project-details/api/usePostDeploymentProduct";

vi.mock("@features/project-details/api/useGetProducts");
vi.mock("@features/project-details/api/useSearchProductVersions");
vi.mock("@features/project-details/api/usePostDeploymentProduct");

const CATALOGUE = [
  { id: "p-apim", name: "WSO2 API Manager" },
  { id: "p-is", name: "WSO2 Identity Server" },
  { id: "p-mi", name: "WSO2 Micro Integrator" },
];

const served = new Map<string, ReturnType<typeof useGetProducts>>();

/**
 * Stands in for the server: filters by name, then pages. The result is cached
 * per request so the same request returns the same object, as react-query
 * does; a fresh object per render would re-run the hook's page effect forever.
 */
function serve(params?: {
  offset?: number;
  limit?: number;
  searchQuery?: string;
}) {
  const key = JSON.stringify(params ?? {});
  const hit = served.get(key);
  if (hit) return hit;
  const q = (params?.searchQuery ?? "").toLowerCase();
  const matched = CATALOGUE.filter((p) => p.name.toLowerCase().includes(q));
  const offset = params?.offset ?? 0;
  const limit = params?.limit ?? 10;
  const result = {
    data: {
      // Fresh objects per response, as a real fetch returns, so a lookup by id
      // in a new response yields a different object than the picked one.
      products: matched.slice(offset, offset + limit).map((p) => ({ ...p })),
      totalRecords: matched.length,
      offset,
      limit,
    },
    isLoading: false,
    isFetching: false,
    isError: false,
  } as unknown as ReturnType<typeof useGetProducts>;
  served.set(key, result);
  return result;
}

function renderModal() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <AddProductModal
        open
        deploymentId="dep-1"
        projectId="proj-1"
        onClose={vi.fn()}
      />
    </QueryClientProvider>,
  );
}

const productInput = () => screen.getByRole("combobox", { name: /Product Name/ });
/** Focus first, as a user does: an unfocused Autocomplete re-syncs its text on every render. */
const openProducts = () => {
  productInput().focus();
  fireEvent.mouseDown(productInput());
};
const optionNames = () =>
  screen.queryAllByRole("option", { hidden: true }).map((o) => o.textContent);
const searchCalls = () =>
  vi.mocked(useGetProducts).mock.calls.map((c) => c[0]?.searchQuery ?? "");

describe("Product Name search", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    served.clear();
    vi.mocked(useGetProducts).mockImplementation((params) => serve(params));
    // Stable objects, as react-query returns: a new one per render would
    // re-run the hook's page effects forever.
    const versionsResult = {
      data: {
        versions: [{ id: "v1", version: "1.0.0" }],
        totalRecords: 1,
        offset: 0,
        limit: 10,
      },
      isLoading: false,
      isFetching: false,
      isError: false,
    } as unknown as ReturnType<typeof useSearchProductVersions>;
    const noVersionsResult = {
      data: undefined,
      isLoading: false,
      isFetching: false,
      isError: false,
    } as unknown as ReturnType<typeof useSearchProductVersions>;
    vi.mocked(useSearchProductVersions).mockImplementation(
      (productId: string) => (productId ? versionsResult : noVersionsResult),
    );
    vi.mocked(usePostDeploymentProduct).mockReturnValue({
      mutateAsync: vi.fn(),
      isPending: false,
    } as unknown as ReturnType<typeof usePostDeploymentProduct>);
  });

  it("debounces typing, asks the server, and shows only the matches", async () => {
    renderModal();
    openProducts();
    expect(optionNames()).toHaveLength(3);

    fireEvent.change(productInput(), { target: { value: "  ident " } });
    // Nothing is sent before the debounce elapses.
    expect(searchCalls()).not.toContain("ident");

    await waitFor(() => expect(searchCalls()).toContain("ident"), {
      timeout: 2000,
    });
    await waitFor(() =>
      expect(optionNames()).toEqual(["WSO2 Identity Server"]),
    );
  });

  it("keeps the input enabled, focused and open while a search is in flight", async () => {
    // Real-browser regression: a new term has no cached page, so react-query
    // reports isLoading with no data. The field used to be disabled then,
    // which blurred it, closed the popup and wiped the typed text.
    vi.mocked(useGetProducts).mockImplementation((params) =>
      params?.searchQuery
        ? ({
            data: undefined,
            isLoading: true,
            isFetching: true,
            isError: false,
          } as unknown as ReturnType<typeof useGetProducts>)
        : serve(params),
    );
    renderModal();
    openProducts();
    expect(optionNames()).toHaveLength(3);

    fireEvent.change(productInput(), { target: { value: "gat" } });
    await waitFor(() => expect(searchCalls()).toContain("gat"), {
      timeout: 2000,
    });
    // Let any blur or reset caused by the in-flight state surface.
    await new Promise((r) => setTimeout(r, 100));

    const input = productInput() as HTMLInputElement;
    expect(input).not.toBeDisabled();
    expect(input).toHaveFocus();
    expect(input).toHaveValue("gat");
    expect(input).toHaveAttribute("aria-expanded", "true");
    // The previous rows stay until the new page arrives.
    expect(optionNames()).toHaveLength(3);
  });

  it("restores the full list when the search is cleared", async () => {
    renderModal();
    openProducts();
    fireEvent.change(productInput(), { target: { value: "ident" } });
    await waitFor(() => expect(optionNames()).toHaveLength(1), {
      timeout: 2000,
    });

    // Emptying the box drops the term at once.
    fireEvent.change(productInput(), { target: { value: "" } });
    await waitFor(() => expect(searchCalls().at(-1)).toBe(""), {
      timeout: 2000,
    });
    await waitFor(() => expect(optionNames()).toHaveLength(3));
  });

  it("selecting an option sets the product and enables Version", async () => {
    renderModal();
    expect(screen.getByLabelText(/Version/)).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    openProducts();
    fireEvent.click(
      await screen.findByRole("option", { name: "WSO2 API Manager", hidden: true }),
    );

    expect(productInput()).toHaveValue("WSO2 API Manager");
    await waitFor(() =>
      expect(screen.getByLabelText(/Version/)).not.toHaveAttribute(
        "aria-disabled",
        "true",
      ),
    );
    expect(vi.mocked(useSearchProductVersions)).toHaveBeenCalledWith(
      "p-apim",
      expect.anything(),
    );
  });

  it("keeps the chosen product selectable while a search hides it", async () => {
    renderModal();
    openProducts();
    fireEvent.click(
      await screen.findByRole("option", { name: "WSO2 API Manager", hidden: true }),
    );

    openProducts();
    fireEvent.change(productInput(), { target: { value: "ident" } });
    await waitFor(() => expect(searchCalls()).toContain("ident"), {
      timeout: 2000,
    });
    await waitFor(() =>
      expect(optionNames()).toEqual([
        "WSO2 API Manager",
        "WSO2 Identity Server",
      ]),
    );
  });

  it("shows a no-results message when nothing matches", async () => {
    renderModal();
    openProducts();
    fireEvent.change(productInput(), { target: { value: "zzz" } });
    expect(
      await screen.findByText("No products found", {}, { timeout: 2000 }),
    ).toBeInTheDocument();
  });

  it("keeps the typed text when a response brings a fresh object for the picked product", async () => {
    renderModal();
    openProducts();
    fireEvent.click(
      await screen.findByRole("option", { name: "WSO2 API Manager", hidden: true }),
    );
    expect(productInput()).toHaveValue("WSO2 API Manager");

    productInput().focus();
    fireEvent.change(productInput(), { target: { value: "api" } });
    await waitFor(() => expect(searchCalls()).toContain("api"), {
      timeout: 2000,
    });
    // The "api" response holds a new object for the same product id.
    await new Promise((r) => setTimeout(r, 100));
    expect(productInput()).toHaveValue("api");
    expect(productInput()).toHaveAttribute("aria-expanded", "true");

    // Picking a different product still updates the label.
    fireEvent.change(productInput(), { target: { value: "ident" } });
    fireEvent.click(
      await screen.findByRole(
        "option",
        { name: "WSO2 Identity Server", hidden: true },
        { timeout: 2000 },
      ),
    );
    expect(productInput()).toHaveValue("WSO2 Identity Server");
  });

  it("keeps the search when the popup closes with Escape", async () => {
    renderModal();
    openProducts();
    fireEvent.change(productInput(), { target: { value: "ident" } });
    await waitFor(() => expect(optionNames()).toEqual(["WSO2 Identity Server"]), {
      timeout: 2000,
    });

    fireEvent.keyDown(productInput(), { key: "Escape" });
    await waitFor(() => expect(optionNames()).toHaveLength(0));
    expect(productInput()).toHaveValue("ident");
    expect(searchCalls().at(-1)).toBe("ident");

    // Reopening shows the list for the text that is still in the box.
    fireEvent.keyDown(productInput(), { key: "ArrowDown" });
    await waitFor(() =>
      expect(optionNames()).toEqual(["WSO2 Identity Server"]),
    );
  });

  it("does not present older rows as matches when a search fails", async () => {
    vi.mocked(useGetProducts).mockImplementation((params) =>
      params?.searchQuery === "api"
        ? ({
            data: undefined,
            isLoading: false,
            isFetching: false,
            isError: true,
          } as unknown as ReturnType<typeof useGetProducts>)
        : serve(params),
    );
    renderModal();
    openProducts();
    fireEvent.change(productInput(), { target: { value: "ident" } });
    await waitFor(() => expect(optionNames()).toEqual(["WSO2 Identity Server"]), {
      timeout: 2000,
    });

    fireEvent.change(productInput(), { target: { value: "api" } });
    expect(
      await screen.findByText(
        "Could not search products. Try again.",
        {},
        { timeout: 2000 },
      ),
    ).toBeInTheDocument();
    expect(optionNames()).toHaveLength(0);

    // A later successful search replaces the list.
    fireEvent.change(productInput(), { target: { value: "micro" } });
    await waitFor(() => expect(optionNames()).toEqual(["WSO2 Micro Integrator"]), {
      timeout: 2000,
    });
  });
});
