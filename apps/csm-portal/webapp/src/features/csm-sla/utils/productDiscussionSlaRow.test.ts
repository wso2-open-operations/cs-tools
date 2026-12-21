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

import { describe, expect, it } from "vitest";
import type { ProductDiscussionSla } from "@features/csm-cases/types/productWorkItems";
import {
  formatBusinessDuration,
  productDiscussionSlaToRow,
} from "@features/csm-sla/utils/productDiscussionSlaRow";

function sla(over: Partial<ProductDiscussionSla> = {}): ProductDiscussionSla {
  return {
    state: "OK",
    budgetSeconds: 86400,
    consumedSeconds: 600,
    remainingSeconds: 85800,
    percentage: 0.7,
    running: true,
    ...over,
  };
}

describe("formatBusinessDuration", () => {
  it("reads like the case table's labels", () => {
    expect(formatBusinessDuration(86400)).toBe("24 Hours");
    expect(formatBusinessDuration(21 * 3600 + 55 * 60)).toBe("21 Hours 55 Minutes");
    expect(formatBusinessDuration(2 * 86400 + 21 * 3600 + 55 * 60)).toBe("69 Hours 55 Minutes");
    expect(formatBusinessDuration(600)).toBe("10 Minutes");
    expect(formatBusinessDuration(3600)).toBe("1 Hour");
    expect(formatBusinessDuration(3600 + 60)).toBe("1 Hour 1 Minute");
  });

  it("gives 0 Minutes for zero, negative and non-finite input", () => {
    expect(formatBusinessDuration(0)).toBe("0 Minutes");
    expect(formatBusinessDuration(-5)).toBe("0 Minutes");
    expect(formatBusinessDuration(Number.NaN)).toBe("0 Minutes");
  });
});

describe("productDiscussionSlaToRow", () => {
  it("gives no row for no standing or state NONE", () => {
    expect(productDiscussionSlaToRow(null)).toBeNull();
    expect(productDiscussionSlaToRow(undefined)).toBeNull();
    expect(productDiscussionSlaToRow(sla({ state: "NONE" }))).toBeNull();
  });

  it("maps a running OK clock", () => {
    expect(
      productDiscussionSlaToRow(
        sla({ policyName: "P2 resolution", startOn: "2026-01-01T00:00:00Z", endOn: null }),
      ),
    ).toEqual({
      id: "product-discussion-sla",
      definition: "P2 resolution",
      target: "24 Hours",
      stage: "in_progress",
      stageLabel: "In progress",
      hasBreached: false,
      businessTimeLeftLabel: "23 Hours 50 Minutes",
      businessElapsedLabel: "10 Minutes",
      businessElapsedPercent: 0.7,
      startTime: "2026-01-01T00:00:00Z",
      stopTime: null,
      schedule: null,
      scheduleState: null,
    });
  });

  it("names the definition Resolution without a policy and keeps dates null when absent", () => {
    const row = productDiscussionSlaToRow(sla({ policyName: null }));
    expect(row?.definition).toBe("Resolution");
    expect(row?.startTime).toBeNull();
    expect(row?.stopTime).toBeNull();
    expect(productDiscussionSlaToRow(sla({ policyName: "  " }))?.definition).toBe("Resolution");
  });

  it("gives each clock its own row id and falls back to the clock's name", () => {
    const resolution = productDiscussionSlaToRow(sla({ policyName: null }));
    const ack = productDiscussionSlaToRow(sla({ policyName: " " }), {
      kind: "response",
      name: "Acknowledgement",
    });
    const response = productDiscussionSlaToRow(sla({ policyName: null }), { kind: "response", name: "Response" });
    expect(resolution?.id).toBe("product-discussion-sla");
    expect(ack?.id).toBe("product-discussion-response-sla");
    expect(ack?.definition).toBe("Acknowledgement");
    expect(response?.definition).toBe("Response");
    expect(
      productDiscussionSlaToRow(sla({ policyName: "P1 acknowledgement" }), { kind: "response", name: "Acknowledgement" })
        ?.definition,
    ).toBe("P1 acknowledgement");
  });

  it("maps AT_RISK to the running stage", () => {
    const row = productDiscussionSlaToRow(sla({ state: "AT_RISK", percentage: 80 }));
    expect(row).toMatchObject({ stage: "in_progress", hasBreached: false, businessElapsedPercent: 80 });
  });

  it("maps PAUSED to paused", () => {
    const row = productDiscussionSlaToRow(sla({ state: "PAUSED", running: false, pausedSince: "2026-01-02T00:00:00Z" }));
    expect(row).toMatchObject({ stage: "paused", stageLabel: "Paused", hasBreached: false });
  });

  it("maps MET to completed with its stop time", () => {
    const row = productDiscussionSlaToRow(
      sla({ state: "MET", running: false, endOn: "2026-01-03T00:00:00Z" }),
    );
    expect(row).toMatchObject({ stage: "completed", stageLabel: "Completed", stopTime: "2026-01-03T00:00:00Z" });
  });

  it("gives no target for a zero budget", () => {
    expect(productDiscussionSlaToRow(sla({ budgetSeconds: 0 }))?.target).toBeNull();
  });

  it("shows the stop time of a breached clock that has stopped", () => {
    const row = productDiscussionSlaToRow(
      sla({ state: "BREACHED", running: false, percentage: 130, endOn: "2026-01-05T00:00:00Z" }),
    );
    expect(row).toMatchObject({ stage: "breached", hasBreached: true, stopTime: "2026-01-05T00:00:00Z" });
  });

  it("maps BREACHED to breached with hasBreached", () => {
    const row = productDiscussionSlaToRow(
      sla({ state: "BREACHED", consumedSeconds: 90000, remainingSeconds: 0, percentage: 104 }),
    );
    expect(row).toMatchObject({
      stage: "breached",
      stageLabel: "Breached",
      hasBreached: true,
      businessTimeLeftLabel: "0 Minutes",
      businessElapsedLabel: "25 Hours",
      businessElapsedPercent: 104,
    });
  });
});
