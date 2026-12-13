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
import type { CallAlertChain } from "@features/csm-operations/api/useCallAlertChains";
import {
  callOutcomeLabel,
  chainIsRunning,
  chainStatus,
  currentLevel,
  issueLabel,
} from "./callAlertChains";

const base: CallAlertChain = {
  chainId: "CRE:case:11111111-1111-1111-1111-111111111111:1765267200",
  targetType: "case",
  targetId: "11111111-1111-1111-1111-111111111111",
  ladder: "CRE",
  status: "running",
  startedAt: "2026-12-09T08:00:00Z",
  reportedAt: "2026-12-09T08:07:00Z",
  levels: [],
};

function chain(over: Partial<CallAlertChain>): CallAlertChain {
  return { ...base, ...over };
}

describe("currentLevel", () => {
  it("is the last level a call went out on", () => {
    const c = chain({
      levels: [
        { level: "L0", role: "First responders", at: "2026-12-09T08:06:00Z", calls: [{ name: "Ann", attempt: 1, at: "2026-12-09T08:06:00Z", outcome: "called" }] },
        { level: "L1", role: "Team lead", at: "2026-12-09T08:21:00Z", calls: [{ name: "Ben", attempt: 1, at: "2026-12-09T08:21:00Z", outcome: "failed" }] },
        { level: "L2", role: "Team leads", at: "2026-12-09T08:36:00Z", calls: [{ name: "Cy", attempt: 1, at: "2026-12-09T08:36:00Z", outcome: "scheduled" }] },
      ],
    });
    expect(currentLevel(c)).toBe("L1");
  });

  it("counts a chat card as reached", () => {
    const c = chain({
      levels: [{ level: "L1", role: "L2 Support", at: "2026-12-09T08:00:00Z", calls: [{ name: "Di", attempt: 1, at: "2026-12-09T08:00:00Z", outcome: "posted" }] }],
    });
    expect(currentLevel(c)).toBe("L1");
  });

  it("is null before the first call", () => {
    const c = chain({
      levels: [{ level: "L0", role: "First responders", at: "2026-12-09T08:06:00Z", calls: [{ name: "Ann", attempt: 1, at: "2026-12-09T08:06:00Z", outcome: "scheduled" }] }],
    });
    expect(currentLevel(c)).toBeNull();
  });
});

describe("chainStatus", () => {
  it("names the level a running chain is on", () => {
    const c = chain({
      levels: [{ level: "L0", role: "First responders", at: "2026-12-09T08:06:00Z", calls: [{ name: "Ann", attempt: 1, at: "2026-12-09T08:06:00Z", outcome: "called" }] }],
    });
    expect(chainStatus(c)).toEqual({ label: "Calling · L0", color: "error" });
  });

  it("says a running chain is waiting before its first call", () => {
    expect(chainStatus(chain({})).label).toBe("Waiting for the first call");
  });

  it.each([
    ["acknowledged", "Acknowledged", "success"],
    ["stopped", "Stopped manually", "warning"],
    ["ended", "Ended", "default"],
    ["finished", "Nobody answered", "warning"],
    ["replaced", "Replaced by a newer chain", "default"],
  ] as const)("labels %s", (status, label, color) => {
    expect(chainStatus(chain({ status }))).toEqual({ label, color });
  });
});

describe("chainIsRunning", () => {
  it("is true only for a running chain", () => {
    expect(chainIsRunning([chain({ status: "ended" }), chain({})])).toBe(true);
    expect(chainIsRunning([chain({ status: "ended" })])).toBe(false);
    expect(chainIsRunning(undefined)).toBe(false);
  });
});

describe("callOutcomeLabel", () => {
  it.each([
    ["scheduled", "Scheduled"],
    ["called", "Called"],
    ["posted", "Chat card posted"],
    ["failed", "Call failed"],
    ["cancelled", "Not called: the chain ended"],
  ] as const)("labels %s", (outcome, label) => {
    expect(callOutcomeLabel({ name: "A", attempt: 1, at: base.startedAt, outcome })).toBe(label);
  });

  it("says a held call only got its card", () => {
    expect(callOutcomeLabel({ name: "A", attempt: 1, at: base.startedAt, outcome: "called", held: true })).toBe(
      "Card only (phone number not verified)",
    );
  });

  it.each(["called", "posted"] as const)("says a %s call on a log-only chain reached nobody", (outcome) => {
    expect(callOutcomeLabel({ name: "A", attempt: 1, at: base.startedAt, outcome }, "log")).toBe(
      "Logged only (nobody contacted)",
    );
  });

  it("keeps the other outcomes of a log-only chain", () => {
    expect(callOutcomeLabel({ name: "A", attempt: 1, at: base.startedAt, outcome: "scheduled" }, "log")).toBe(
      "Scheduled",
    );
  });
});

describe("issueLabel", () => {
  it.each([
    ["NO_NUMBER", "No phone number"],
    ["INVALID_PHONE_FORMAT", "Phone number not valid"],
    ["NUMBER_NOT_ALLOWED", "Phone number not allowed"],
    ["NO_RECIPIENTS", "Nobody on duty"],
    ["RESOLVE_FAILED", "Could not look up who is on duty"],
    ["SOMETHING_NEW", "Something new"],
  ])("labels %s", (code, label) => {
    expect(issueLabel(code)).toBe(label);
  });
});
