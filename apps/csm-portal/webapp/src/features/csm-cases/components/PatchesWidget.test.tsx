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

import { render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const getMock = vi.fn();

vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: getMock }),
}));

import { PatchesWidget } from "@features/csm-cases/components/PatchesWidget";

function renderWidget() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <PatchesWidget caseId="case-1" />
    </QueryClientProvider>,
  );
}

describe("PatchesWidget", () => {
  beforeEach(() => {
    getMock.mockReset();
  });

  it("renders nothing when git internals are off (404 yields null)", async () => {
    getMock.mockResolvedValue(null);
    const { container } = renderWidget();
    await waitFor(() => expect(getMock).toHaveBeenCalledWith("/cases/case-1/product-work-items"));
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });

  it("renders nothing on a 403", async () => {
    getMock.mockRejectedValue(Object.assign(new Error("forbidden"), { status: 403 }));
    const { container } = renderWidget();
    await waitFor(() => expect(getMock).toHaveBeenCalled());
    await waitFor(() => expect(container).toBeEmptyDOMElement());
  });

  it("shows the placeholder when product discussions exist", async () => {
    getMock.mockResolvedValue({ items: [{ id: "wi-1" }] });
    renderWidget();
    expect(await screen.findByText("Patches")).toBeInTheDocument();
    expect(screen.getByText("Patches are not available yet.")).toBeInTheDocument();
  });

  it("shows the placeholder when the list is empty", async () => {
    getMock.mockResolvedValue({ items: [] });
    renderWidget();
    expect(await screen.findByText("Patches are not available yet.")).toBeInTheDocument();
  });

  it("renders nothing while the query is pending", () => {
    getMock.mockReturnValue(new Promise(() => {}));
    const { container } = renderWidget();
    expect(container).toBeEmptyDOMElement();
  });

  it("keeps showing on a non-403 error", async () => {
    getMock.mockRejectedValue(Object.assign(new Error("boom"), { status: 500 }));
    renderWidget();
    await waitFor(() => expect(getMock).toHaveBeenCalled());
    expect(await screen.findByText("Patches are not available yet.")).toBeInTheDocument();
  });
});
