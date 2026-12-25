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

import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi, beforeEach } from "vitest";
import "@testing-library/jest-dom/vitest";
import { WorkItemSlaTable } from "@features/csm-sla/components/WorkItemSlaTable";
import type { WorkItemSla, WorkItemSlaList } from "@features/csm-sla/types/workItemSla";
import { clearUserPreferredTimeZone, setUserPreferredTimeZone } from "@utils/dateTime";
import { useGetWorkItemSlas } from "@features/csm-sla/api/useGetWorkItemSlas";

vi.mock("@features/csm-sla/api/useGetWorkItemSlas", () => ({
  useGetWorkItemSlas: vi.fn(),
}));

const mockedUseGetWorkItemSlas = vi.mocked(useGetWorkItemSlas);

const SLA_ROW: WorkItemSla = {
  id: "sla-1",
  definition: "S1 - Response",
  target: "1 Business Hour",
  stage: "in_progress",
  stageLabel: "In progress",
  hasBreached: false,
  businessTimeLeftLabel: "30 minutes",
  businessElapsedLabel: "30 minutes",
  businessElapsedPercent: 50,
  startTime: "2026-07-01T10:00:00Z",
  stopTime: null,
  schedule: null,
  scheduleState: null,
};

function mockResult(overrides: Partial<ReturnType<typeof useGetWorkItemSlas>>): void {
  mockedUseGetWorkItemSlas.mockReturnValue({
    data: null,
    isLoading: false,
    isError: false,
    isFetching: false,
    dataUpdatedAt: 0,
    refetch: vi.fn(),
    ...overrides,
  } as unknown as ReturnType<typeof useGetWorkItemSlas>);
}

describe("WorkItemSlaTable", () => {
  beforeEach(() => {
    mockedUseGetWorkItemSlas.mockReset();
  });

  it("renders a loading skeleton while the query is in flight", () => {
    mockResult({ isLoading: true });
    render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
    expect(screen.getByText("SLAs")).toBeInTheDocument();
  });

  it("renders an empty state when there are no SLAs", () => {
    const empty: WorkItemSlaList = { count: 0, slas: [] };
    mockResult({ data: empty });
    render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
    expect(screen.getByText("No SLAs on this case.")).toBeInTheDocument();
  });

  it("renders SLA rows with definition, stage, and time labels", () => {
    const list: WorkItemSlaList = { count: 1, slas: [SLA_ROW] };
    mockResult({ data: list });
    render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
    expect(screen.getByText("S1 - Response")).toBeInTheDocument();
    expect(screen.getByText("In progress")).toBeInTheDocument();
    expect(screen.getAllByText("30 minutes").length).toBeGreaterThan(0);
    expect(screen.getByText("50%")).toBeInTheDocument();
    // Stop time is null → rendered as an em dash.
    expect(screen.getByText("—")).toBeInTheDocument();
  });

  it("renders an error state with a retry action that refetches", () => {
    const refetch = vi.fn();
    mockResult({ isError: true, refetch });
    render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
    expect(screen.getByText("Could not load SLAs for this case.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /retry/i }));
    expect(refetch).toHaveBeenCalled();
  });

  it("calls refetch when the header refresh button is clicked", () => {
    const refetch = vi.fn();
    const list: WorkItemSlaList = { count: 1, slas: [SLA_ROW] };
    mockResult({ data: list, refetch });
    render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
    fireEvent.click(screen.getByRole("button", { name: /refresh slas/i }));
    expect(refetch).toHaveBeenCalled();
  });

  it("shows the 'Last refreshed' hint only after a manual refresh click, not on initial load", () => {
    const refetch = vi.fn();
    const list: WorkItemSlaList = { count: 1, slas: [SLA_ROW] };
    mockResult({ data: list, refetch, dataUpdatedAt: Date.now() });
    render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);

    // Initial load already set `dataUpdatedAt`, but the hint must stay hidden.
    expect(screen.queryByText(/last refreshed/i)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /refresh slas/i }));

    expect(refetch).toHaveBeenCalled();
    expect(screen.getByText(/last refreshed/i)).toBeInTheDocument();
  });

  it("shows a truncation notice when fewer rows are rendered than the total count", () => {
    const list: WorkItemSlaList = { count: 51, slas: [SLA_ROW] };
    mockResult({ data: list });
    render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
    expect(screen.getByText("Showing first 1 of 51")).toBeInTheDocument();
  });

  it("uses the work item label in the empty and error copy, so it reads right for an incident", () => {
    mockResult({ data: { count: 0, slas: [] } });
    const { unmount } = render(
      <WorkItemSlaTable workItemId="inc-1" workItemLabel="incident" />,
    );
    expect(screen.getByText("No SLAs on this incident.")).toBeInTheDocument();
    expect(mockedUseGetWorkItemSlas).toHaveBeenCalledWith("inc-1");
    unmount();

    mockResult({ isError: true });
    render(<WorkItemSlaTable workItemId="inc-1" workItemLabel="incident" />);
    expect(screen.getByText("Could not load SLAs for this incident.")).toBeInTheDocument();
  });

  it("renders a breached row for an incident in error styling with its elapsed percent", () => {
    mockResult({
      data: {
        count: 1,
        slas: [{ ...SLA_ROW, hasBreached: true, stage: "breached", stageLabel: "Breached", businessElapsedPercent: 120 }],
      },
    });
    render(<WorkItemSlaTable workItemId="inc-1" workItemLabel="incident" />);
    expect(screen.getByText("Breached")).toBeInTheDocument();
    expect(screen.getByText("120%")).toBeInTheDocument();
    expect(
      screen.getByRole("row", { name: "S1 - Response 100% elapsed" }),
    ).toBeInTheDocument();
  });

  describe("schedule state note", () => {
    // 2026-12-19T05:00:00Z is Saturday 12:00 AM in New York (EST) and 10:30 AM in Kolkata.
    const BOUNDARY = "2026-12-19T05:00:00Z";
    const COUNTING_ROW: WorkItemSla = {
      ...SLA_ROW,
      scheduleState: { timezone: "America/New_York", counting: true, nextChangeOn: BOUNDARY },
    };
    const PAUSED_ROW: WorkItemSla = {
      ...SLA_ROW,
      scheduleState: {
        timezone: "America/New_York",
        counting: false,
        nextChangeOn: "2026-12-21T05:00:00Z",
      },
    };

    function renderRow(row: WorkItemSla, now: string): void {
      // Tests here are synchronous, so faking timers too is safe and lets the
      // boundary timer be advanced.
      vi.useFakeTimers();
      vi.setSystemTime(new Date(now));
      mockResult({ data: { count: 1, slas: [row] } });
      render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
    }

    beforeEach(() => {
      setUserPreferredTimeZone("Asia/Kolkata");
    });

    afterEach(() => {
      vi.useRealTimers();
      clearUserPreferredTimeZone();
    });

    it("shows when counting, with the boundary in the schedule zone and the viewer zone", () => {
      renderRow(COUNTING_ROW, "2026-12-18T20:00:00Z");
      expect(
        screen.getByText(
          "Counting until Sat 12:00 AM New York time (Sat 10:30 AM GMT+5:30)",
        ),
      ).toBeInTheDocument();
    });

    it("shows the weekend rule and resume time when not counting", () => {
      renderRow(PAUSED_ROW, "2026-12-19T17:00:00Z");
      expect(
        screen.getByText(
          "Weekend in New York, resumes Mon 12:00 AM New York time (Mon 10:30 AM GMT+5:30)",
        ),
      ).toBeInTheDocument();
    });

    it("shows nothing when the row has no schedule state", () => {
      renderRow(SLA_ROW, "2026-12-19T17:00:00Z");
      expect(screen.queryByText(/counting until|resumes/i)).not.toBeInTheDocument();
    });

    it("hides a mounted note when time crosses the boundary, with no refetch", () => {
      renderRow(COUNTING_ROW, "2026-12-19T04:59:55Z");
      expect(screen.getByText(/counting until/i)).toBeInTheDocument();
      act(() => {
        vi.advanceTimersByTime(4_000);
      });
      expect(screen.getByText(/counting until/i)).toBeInTheDocument();
      act(() => {
        vi.advanceTimersByTime(1_000);
      });
      expect(screen.queryByText(/counting until|resumes/i)).not.toBeInTheDocument();
    });

    it("hides the note when a boundary passes before the effect runs, with no timer firing", () => {
      vi.useFakeTimers();
      vi.setSystemTime(new Date("2026-12-19T04:59:55Z"));
      mockResult({ data: { count: 1, slas: [COUNTING_ROW] } });
      const { rerender } = render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
      expect(screen.getByText(/counting until/i)).toBeInTheDocument();
      // The clock moves past the boundary without any timer firing (a throttled
      // background tab), then the rows change to a new array with the same data.
      vi.setSystemTime(new Date("2026-12-19T05:00:05Z"));
      mockResult({ data: { count: 1, slas: [{ ...COUNTING_ROW }] } });
      act(() => {
        rerender(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
      });
      expect(screen.queryByText(/counting until|resumes/i)).not.toBeInTheDocument();
    });

    it("clears the boundary timer on unmount", () => {
      vi.useFakeTimers();
      vi.setSystemTime(new Date("2026-12-19T04:59:55Z"));
      mockResult({ data: { count: 1, slas: [COUNTING_ROW] } });
      const { unmount } = render(<WorkItemSlaTable workItemId="case-1" workItemLabel="case" />);
      expect(vi.getTimerCount()).toBeGreaterThan(0);
      unmount();
      expect(vi.getTimerCount()).toBe(0);
    });

    it("hides the note once now is past the boundary, until the next refetch", () => {
      renderRow(COUNTING_ROW, BOUNDARY);
      expect(screen.queryByText(/counting until|resumes/i)).not.toBeInTheDocument();
    });
  });
});
