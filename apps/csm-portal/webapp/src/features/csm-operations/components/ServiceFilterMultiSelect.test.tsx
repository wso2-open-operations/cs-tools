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

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import ServiceFilterMultiSelect from "@features/csm-operations/components/ServiceFilterMultiSelect";

const post = vi.fn();
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ post }),
}));
vi.mock("@api/useSearchItServices", () => ({
  useSearchItServices: () => ({ data: [], isFetching: false, isError: false }),
}));

const ID = "00000000-0000-0000-0000-00000000000a";

function renderPicker(values: string[]) {
  const client = new QueryClient();
  return render(
    <QueryClientProvider client={client}>
      <ServiceFilterMultiSelect
        id="svc"
        label="Service"
        placeholder="Search services…"
        values={values}
        onChange={vi.fn()}
      />
    </QueryClientProvider>,
  );
}

describe("ServiceFilterMultiSelect", () => {
  beforeEach(() => {
    post.mockReset();
  });

  it("replaces a restored id with the service name once the lookup resolves", async () => {
    post.mockResolvedValue({ services: [{ id: ID, name: "Acme Service" }], total: 1, offset: 0, limit: 1 });
    renderPicker([ID]);
    await waitFor(() => expect(screen.getByText("Acme Service")).toBeInTheDocument());
    expect(screen.queryByText(ID)).not.toBeInTheDocument();
    expect(post).toHaveBeenCalledWith("/services/search", {
      filters: { ids: [ID] },
      pagination: { offset: 0, limit: 1 },
    });
  });

  it("keeps showing the id when the lookup fails", async () => {
    post.mockRejectedValue(new Error("boom"));
    renderPicker([ID]);
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
    await new Promise((r) => setTimeout(r, 30));
    expect(screen.getByText(ID)).toBeInTheDocument();
  });

  it("keeps showing the id when the lookup does not name the service", async () => {
    post.mockResolvedValue({ services: [], total: 0, offset: 0, limit: 1 });
    renderPicker([ID]);
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
    await new Promise((r) => setTimeout(r, 30));
    expect(screen.getByText(ID)).toBeInTheDocument();
  });

  it("makes no lookup when nothing is selected", async () => {
    renderPicker([]);
    await new Promise((r) => setTimeout(r, 30));
    expect(post).not.toHaveBeenCalled();
  });
});
