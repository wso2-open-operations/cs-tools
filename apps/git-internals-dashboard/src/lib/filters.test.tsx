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
import { render, screen, fireEvent } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { describe, expect, it } from "vitest";
import { priorityFilterValue, priorityOptionsFrom, productFilterValue, productLabel, productOptionsFrom, useClock, useGlobalFilters, useIssueListFilters } from "./filters";

// A minimal harness so a click can drive setFilter and the resulting URL can
// be read back off the router, mirroring IssuesPage.test.tsx's router setup.
function Harness() {
  const { setFilter } = useGlobalFilters();
  return (
    <button type="button" onClick={() => setFilter("products", "Alpha")}>
      set product
    </button>
  );
}

function ClockHarness() {
  const [clock, setClock] = useClock();
  return (
    <>
      <span>clock:{clock}</span>
      <button type="button" onClick={() => setClock("acknowledgement")}>
        ack
      </button>
      <button type="button" onClick={() => setClock("resolution")}>
        res
      </button>
    </>
  );
}

function ListHarness() {
  const { acknowledgementBuckets } = useIssueListFilters();
  return <span>buckets:{acknowledgementBuckets.join(",")}</span>;
}

function renderAt(element: ReactElement, initialEntries: string[]) {
  const router = createMemoryRouter([{ path: "/issues", element }], { initialEntries });
  render(<RouterProvider router={router} />);
  return router;
}

describe("useGlobalFilters", () => {
  it("setFilter deletes any existing page search param", () => {
    const router = renderAt(<Harness />, ["/issues?page=3&priorities=P1"]);

    fireEvent.click(screen.getByText("set product"));

    const search = router.state.location.search;
    expect(search).not.toContain("page=");
    expect(search).toContain("products=Alpha");
    expect(search).toContain("priorities=P1");
  });
});

describe("useClock", () => {
  it("defaults to resolution when the URL has no clock", () => {
    renderAt(<ClockHarness />, ["/issues"]);
    expect(screen.getByText("clock:resolution")).toBeTruthy();
  });

  it("reads the clock from the URL", () => {
    renderAt(<ClockHarness />, ["/issues?clock=acknowledgement"]);
    expect(screen.getByText("clock:acknowledgement")).toBeTruthy();
  });

  it("falls back to resolution for an unknown clock value", () => {
    renderAt(<ClockHarness />, ["/issues?clock=bogus"]);
    expect(screen.getByText("clock:resolution")).toBeTruthy();
  });

  it("stores a non-default clock in the URL and drops the parameter for the default", () => {
    const router = renderAt(<ClockHarness />, ["/issues?products=Alpha"]);

    fireEvent.click(screen.getByText("ack"));
    expect(router.state.location.search).toContain("clock=acknowledgement");
    expect(router.state.location.search).toContain("products=Alpha");

    fireEvent.click(screen.getByText("res"));
    expect(router.state.location.search).not.toContain("clock=");
  });
});

describe("useIssueListFilters", () => {
  it("keeps only valid SLA bucket names from the URL", () => {
    renderAt(<ListHarness />, ["/issues?acknowledgementBuckets=violated&acknowledgementBuckets=bogus&acknowledgementBuckets=finished"]);
    expect(screen.getByText("buckets:violated,finished")).toBeTruthy();
  });
});

describe("filter value helpers", () => {
  const mapped = { productName: "Alpha", owner: "org", repository: "alpha" };
  const unmapped = { productName: null, owner: "org", repository: "gamma" };

  it("builds a product filter value from the name, or Unmapped:<owner>/<repository> when it has none", () => {
    expect(productFilterValue(mapped)).toBe("Alpha");
    expect(productFilterValue(unmapped)).toBe("Unmapped:org/gamma");
  });

  it("labels an unmapped product by owner/repository", () => {
    expect(productLabel(mapped)).toBe("Alpha");
    expect(productLabel(unmapped)).toBe("org/gamma");
  });

  it("maps no priority to the none filter value and keeps a tier as is", () => {
    expect(priorityFilterValue(null)).toBe("none");
    expect(priorityFilterValue("T9")).toBe("T9");
  });

  it("derives option lists from the API's own lists, in order", () => {
    expect(productOptionsFrom([mapped, unmapped])).toEqual([
      { value: "Alpha", label: "Alpha" },
      { value: "Unmapped:org/gamma", label: "org/gamma" },
    ]);
    expect(
      priorityOptionsFrom([
        { priority: "T1", acknowledgement: null, resolution: null },
        { priority: "T2", acknowledgement: null, resolution: null },
      ]),
    ).toEqual([
      { value: "T1", label: "T1" },
      { value: "T2", label: "T2" },
    ]);
  });
});
