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

import { fireEvent, render, screen, within } from "@testing-library/react";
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

  const URL = "/usage-metrics/license-downloads/search";

  // The picker's typed value lives on a hidden input inside its labelled group.
  function pickerInput(label: string): HTMLInputElement {
    return screen.getByRole("group", { name: label, hidden: true }).querySelector("input") as HTMLInputElement;
  }

  // The multi-select stays open after a click, so each call toggles one option.
  function toggleStatus(label: string) {
    const box = screen.getByRole("combobox", { name: "Download Status", hidden: true });
    if (box.getAttribute("aria-expanded") !== "true") fireEvent.mouseDown(box);
    fireEvent.click(screen.getByRole("option", { name: label, hidden: true }));
  }

  it("lists projects with a status chip per row", () => {
    render(<SubscriptionDownloadsTab />);
    expect(screen.getByText("ACME")).toBeInTheDocument();
    expect(screen.getByText("Not Downloaded", { selector: "tbody *" })).toBeInTheDocument();
    expect(screen.getByText("Downloaded", { selector: "tbody *" })).toBeInTheDocument();
    expect(screen.getByText("1–2 of 2")).toBeInTheDocument();
  });

  it("defaults the Download Status to Downloaded", () => {
    render(<SubscriptionDownloadsTab />);
    expect(screen.getByRole("combobox", { name: "Download Status", hidden: true })).toHaveTextContent("Downloaded");
    expect(postApiData).toHaveBeenLastCalledWith(
      { filters: { searchQuery: "", downloaded: true }, pagination: { limit: 20, offset: 0 } },
      URL,
    );
  });

  it("opens with Downloaded ticked and Not Downloaded unticked", () => {
    render(<SubscriptionDownloadsTab />);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Download Status" }));
    const tick = (name: string) =>
      within(screen.getByRole("option", { name })).getByRole("checkbox") as HTMLInputElement;
    expect(tick("Downloaded")).toBeChecked();
    expect(tick("Not Downloaded")).not.toBeChecked();
  });

  it("asks for projects not downloaded when only Not Downloaded is ticked", () => {
    render(<SubscriptionDownloadsTab />);
    toggleStatus("Not Downloaded");
    toggleStatus("Downloaded");
    expect(postApiData).toHaveBeenLastCalledWith(
      { filters: { searchQuery: "", downloaded: false }, pagination: { limit: 20, offset: 0 } },
      URL,
    );
  });

  it("sends no download filter when both statuses are ticked", () => {
    render(<SubscriptionDownloadsTab />);
    toggleStatus("Not Downloaded");
    expect(postApiData).toHaveBeenLastCalledWith(
      { filters: { searchQuery: "" }, pagination: { limit: 20, offset: 0 } },
      URL,
    );
  });

  it("uses the shared pagination footer and changes the page size", () => {
    render(<SubscriptionDownloadsTab />);
    expect(screen.getByText("Rows per page:")).toBeInTheDocument();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: /rows per page/i }));
    fireEvent.click(screen.getByRole("option", { name: "10" }));
    expect(postApiData).toHaveBeenLastCalledWith(
      { filters: { searchQuery: "", downloaded: true }, pagination: { limit: 10, offset: 0 } },
      URL,
    );
  });

  it("sends the date window and keeps Downloaded while one is set", () => {
    render(<SubscriptionDownloadsTab />);
    toggleStatus("Not Downloaded");
    fireEvent.change(pickerInput("From"), { target: { value: "12/01/2025" } });
    expect(postApiData).toHaveBeenLastCalledWith(
      { filters: { searchQuery: "", downloaded: true, from: "2025-12-01" }, pagination: { limit: 20, offset: 0 } },
      URL,
    );
    expect(screen.getByRole("combobox", { name: "Download Status", hidden: true })).toHaveTextContent("Downloaded");
  });

  it("keeps the saved statuses untouched while a date window is set", () => {
    render(<SubscriptionDownloadsTab />);
    toggleStatus("Not Downloaded"); // saved: both ticked
    fireEvent.change(pickerInput("From"), { target: { value: "12/01/2025" } });
    expect(screen.getByRole("option", { name: "Downloaded", hidden: true })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("option", { name: "Not Downloaded", hidden: true })).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(screen.getByRole("button", { name: "Clear dates", hidden: true }));
    // Both are still ticked once the window is gone: no downloaded filter.
    expect(postApiData).toHaveBeenLastCalledWith(
      { filters: { searchQuery: "" }, pagination: { limit: 20, offset: 0 } },
      URL,
    );
  });

  it("refuses a date typed after today", () => {
    render(<SubscriptionDownloadsTab />);
    fireEvent.change(pickerInput("To"), { target: { value: "01/01/2999" } });
    expect(postApiData).not.toHaveBeenCalledWith(
      expect.objectContaining({ filters: expect.objectContaining({ to: expect.anything() }) }),
      URL,
    );
  });

  it("formats a missing date as not downloaded", () => {
    expect(formatDownloadedOn(null)).toBe("Not downloaded");
  });
});
