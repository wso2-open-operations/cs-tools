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

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const postApiData = vi.fn();
const response = {
  projects: [
    { id: "1", key: "ACME", name: "Acme Corp" },
    { id: "2", key: "BETA", name: "Beta Inc" },
  ],
  totalRecords: 2,
  offset: 0,
};

vi.mock("@features/csm-usage-metrics/api/useUsageMetricsApi", () => ({
  usePostApi: () => ({ data: response, loading: false, error: undefined, postApiData }),
}));

import { UsageProjectSelect } from "./UsageProjectSelect";

describe("UsageProjectSelect", () => {
  beforeEach(() => postApiData.mockClear());

  it("loads the first page when opened and returns the picked project", () => {
    const onChange = vi.fn();
    render(<UsageProjectSelect value="" label="" onChange={onChange} />);
    fireEvent.mouseDown(screen.getByRole("combobox"));
    expect(postApiData).toHaveBeenCalledWith(
      { filters: {}, pagination: { offset: 0, limit: 20 } },
      "/usage-metrics/projects/search",
    );
    fireEvent.click(screen.getByText("Acme Corp"));
    expect(onChange).toHaveBeenCalledWith("1", "ACME – Acme Corp");
  });

  it("searches on the typed text once it is two characters long", async () => {
    render(<UsageProjectSelect value="" label="" onChange={vi.fn()} />);
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "be" } });
    await waitFor(() =>
      expect(postApiData).toHaveBeenCalledWith(
        { filters: { searchQuery: "be" }, pagination: { offset: 0, limit: 20 } },
        "/usage-metrics/projects/search",
      ),
    );
  });

  it("shows the given label for a project that is not in the loaded list", () => {
    render(<UsageProjectSelect value="9" label="SPT – Support Platform" onChange={vi.fn()} />);
    expect(screen.getByRole("combobox")).toHaveValue("SPT – Support Platform");
  });
});
