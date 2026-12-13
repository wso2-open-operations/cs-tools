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

import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";

const postApiData = vi.fn();
let data: unknown;

vi.mock("@features/csm-usage-metrics/api/useUsageMetricsApi", () => ({
  usePostApi: () => ({ data, loading: false, error: undefined, postApiData }),
}));

import { SubscriptionDownloadsTab } from "./SubscriptionDownloadsTab";
import { formatDownloadedOn } from "@features/csm-usage-metrics/utils/formatters";

describe("SubscriptionDownloadsTab", () => {
  beforeEach(() => {
    postApiData.mockClear();
    data = {
      projects: [
        { id: "1", key: "ACME", name: "Acme", downloadedOn: "2026-12-01T10:00:00Z" },
        { id: "2", key: "BETA", name: "Beta", downloadedOn: null },
      ],
      totalRecords: 2,
    };
  });

  it("lists projects and marks one never downloaded", () => {
    render(<SubscriptionDownloadsTab />);
    expect(screen.getByText("ACME")).toBeInTheDocument();
    expect(screen.getAllByText("Not downloaded").length).toBeGreaterThan(1); // filter chip + row chip
    expect(screen.getByText("Downloaded", { selector: "tbody *" })).toBeInTheDocument();
    expect(screen.getByText("1–2 of 2")).toBeInTheDocument();
  });

  it("asks for the first page with no status filter by default", () => {
    render(<SubscriptionDownloadsTab />);
    expect(postApiData).toHaveBeenLastCalledWith(
      { filters: { searchQuery: "" }, pagination: { limit: 25, offset: 0 } },
      "/usage-metrics/license-downloads/search",
    );
  });

  it("sends the date window as from/to", () => {
    render(<SubscriptionDownloadsTab />);
    fireEvent.change(screen.getByLabelText("Downloaded from (UTC)"), { target: { value: "2026-12-01" } });
    expect(postApiData).toHaveBeenLastCalledWith(
      { filters: { searchQuery: "", downloaded: true, from: "2026-12-01" }, pagination: { limit: 25, offset: 0 } },
      "/usage-metrics/license-downloads/search",
    );
  });

  it("filters by the Not downloaded chip", () => {
    render(<SubscriptionDownloadsTab />);
    fireEvent.click(screen.getAllByText("Not downloaded")[0]);
    expect(postApiData).toHaveBeenLastCalledWith(
      { filters: { searchQuery: "", downloaded: false }, pagination: { limit: 25, offset: 0 } },
      "/usage-metrics/license-downloads/search",
    );
  });

  it("caps a date typed after today at today", () => {
    render(<SubscriptionDownloadsTab />);
    const today = new Date().toISOString().slice(0, 10);
    fireEvent.change(screen.getByLabelText("Downloaded to (UTC)"), { target: { value: "2999-01-01" } });
    expect(screen.getByLabelText("Downloaded to (UTC)")).toHaveValue(today);
  });

  it("marks the Downloaded chip as selected while a date window is set", () => {
    render(<SubscriptionDownloadsTab />);
    fireEvent.change(screen.getByLabelText("Downloaded from (UTC)"), { target: { value: "2026-12-01" } });
    const group = screen.getByRole("group", { name: "Download status" });
    expect(group.querySelector(".MuiChip-colorPrimary")).toHaveTextContent("Downloaded");
  });

  it("formats a missing date as not downloaded", () => {
    expect(formatDownloadedOn(null)).toBe("Not downloaded");
  });
});
