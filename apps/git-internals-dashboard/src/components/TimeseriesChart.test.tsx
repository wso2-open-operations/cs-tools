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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { declaredStyle } from "@/testing/declaredStyle";
import { TimeseriesChart } from "./TimeseriesChart";

const useTimeseries = vi.fn();
vi.mock("@api/hooks", () => ({ useTimeseries: (params: unknown) => useTimeseries(params) }));

const data = {
  days: 30,
  metric: "violated",
  groupBy: "priority",
  clock: "resolution",
  dates: ["2026-01-01", "2026-01-02"],
  series: [
    { key: "P1", label: "P1", points: [1, 2] },
    { key: "P2", label: "P2", points: [0, 3] },
  ],
};

function renderChart(props: Partial<Parameters<typeof TimeseriesChart>[0]> = {}) {
  const onClockChange = vi.fn();
  const onPriorityFilter = vi.fn();
  render(
    <TimeseriesChart clock="resolution" onClockChange={onClockChange} colorOf={() => "var(--sla-p1)"} onPriorityFilter={onPriorityFilter} {...props} />,
  );
  return { onClockChange, onPriorityFilter };
}

const metric = (name: string) => within(screen.getByRole("group", { name: "Trend metric" })).getByRole("button", { name });

describe("TimeseriesChart", () => {
  beforeEach(() => {
    useTimeseries.mockReturnValue({ data, isLoading: false, isPlaceholderData: false, isError: false, error: null, refetch: vi.fn() });
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    useTimeseries.mockReset();
  });

  it("is titled just 'Trend', the metric and clock being conveyed by the toggles", () => {
    renderChart();
    expect(screen.getByRole("heading", { level: 2, name: "Trend" })).toBeInTheDocument();
    expect(metric("Violated")).toHaveAttribute("aria-pressed", "true");
    expect(within(screen.getByRole("group", { name: "Trend SLA clock" })).getByRole("button", { name: "Resolution" })).toHaveAttribute("aria-pressed", "true");
  });

  it("asks for the clock for the violated and at risk metrics", () => {
    renderChart({ clock: "acknowledgement" });
    expect(useTimeseries).toHaveBeenLastCalledWith(expect.objectContaining({ metric: "violated", clock: "acknowledgement" }));
    fireEvent.click(metric("At risk"));
    expect(useTimeseries).toHaveBeenLastCalledWith(expect.objectContaining({ metric: "atRisk", clock: "acknowledgement" }));
  });

  it("for All (open issues, which has no clock) disables the clock toggle, says why, and sends no clock", () => {
    const { onClockChange } = renderChart();
    const clock = screen.getByRole("group", { name: "Trend SLA clock" });
    expect(clock).not.toHaveAttribute("title");
    fireEvent.click(metric("All"));

    expect(useTimeseries).toHaveBeenLastCalledWith(expect.objectContaining({ metric: "open", clock: undefined }));
    expect(clock).toHaveAttribute("title", "Open issues are not per clock");
    for (const button of within(clock).getAllByRole("button")) {
      expect(button).toBeDisabled();
      fireEvent.click(button);
    }
    expect(onClockChange).not.toHaveBeenCalled();
    expect(screen.getByRole("heading", { name: "Trend" })).toBeInTheDocument();
  });

  it("styles the clock toggle the same as the metric toggle: a solid primary fill on the active option", () => {
    renderChart();
    const clockActive = within(screen.getByRole("group", { name: "Trend SLA clock" })).getByRole("button", { name: "Resolution" });
    expect(declaredStyle(clockActive)).toContain("background-color:var(--sla-primary)");
    expect(declaredStyle(metric("Violated"))).toContain("background-color:var(--sla-primary)");
  });

  it("has a legend button per series that filters the dashboard, is pressed while active, and clears itself", () => {
    const { onPriorityFilter } = renderChart({ activePriority: "P2" });
    const p1 = screen.getByRole("button", { name: "Filter dashboard to P1" });
    const p2 = screen.getByRole("button", { name: "Filter dashboard to P2" });
    expect(p1).toHaveAttribute("aria-pressed", "false");
    expect(p1).toHaveAttribute("title", "Filter dashboard to P1");
    expect(p2).toHaveAttribute("aria-pressed", "true");
    expect(p2).toHaveAttribute("title", "Clear filter");
    expect(p1.querySelector("svg")).not.toBeNull();

    fireEvent.click(p1);
    expect(onPriorityFilter).toHaveBeenLastCalledWith("P1");
    fireEvent.click(p2);
    expect(onPriorityFilter).toHaveBeenLastCalledWith("");
  });
});
