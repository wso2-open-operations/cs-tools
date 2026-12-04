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

import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { ClockStanding, Sla, SlaBucket } from "@api/types";
import { SlaBadge } from "./SlaBadge";

const sla = (extra: Partial<Sla> = {}): Sla => ({
  state: "OK",
  budgetSeconds: 24 * 3600,
  consumedSeconds: 59 * 3600,
  remainingSeconds: 0,
  percentage: 246,
  running: true,
  priority: null,
  policyName: null,
  schedule: "business",
  startOn: null,
  endOn: null,
  pausedSince: null,
  ...extra,
});

const standing = (bucket: SlaBucket, extra: Partial<Sla> = {}): ClockStanding => ({ bucket, sla: sla(extra) });

describe("SlaBadge", () => {
  it("renders the label and the overdue time of a violated clock, never its percentage", () => {
    render(<SlaBadge standing={standing("violated")} clock="resolution" />);
    expect(screen.getByText("Violated")).toBeInTheDocument();
    expect(screen.getByText("Overdue by 35h")).toBeInTheDocument();
    expect(screen.queryByText(/%/)).toBeNull();
  });

  it("keeps the percentage, budget and schedule in a tooltip", () => {
    render(<SlaBadge standing={standing("violated")} clock="resolution" />);
    expect(screen.getByTitle("246% of 24h budget · SLA hours on business")).toBeInTheDocument();
  });

  it("renders an em dash without a standing", () => {
    render(<SlaBadge standing={null} clock="resolution" />);
    expect(screen.getByText("—")).toBeInTheDocument();
  });

  it("shows time left for at risk and on track, and since when for paused", () => {
    const { rerender } = render(<SlaBadge standing={standing("atRisk", { remainingSeconds: 6 * 3600 })} clock="resolution" />);
    expect(screen.getByText("6h left")).toBeInTheDocument();
    rerender(<SlaBadge standing={standing("paused", { pausedSince: "2026-11-26T09:00:00Z" })} clock="resolution" />);
    expect(screen.getByText("Paused")).toBeInTheDocument();
    expect(screen.getByText("since Nov 26")).toBeInTheDocument();
  });

  it.each([
    ["finished", "acknowledgement", "Acknowledged"],
    ["finished", "resolution", "Resolved"],
    ["none", "resolution", "No SLA"],
  ] as const)("shows %s on the %s clock as %s with no time text", (bucket, clock, label) => {
    const { container } = render(<SlaBadge standing={standing(bucket)} clock={clock} />);
    expect(screen.getByText(label)).toBeInTheDocument();
    expect(container.textContent).toBe(label);
  });
});
