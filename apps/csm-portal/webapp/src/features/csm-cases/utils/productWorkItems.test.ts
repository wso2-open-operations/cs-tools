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
import type { ProductBoardStatus } from "@features/csm-cases/types/productWorkItems";
import {
  isAwaitingGithubFor,
  productDiscussionStatusColor,
  productDiscussionStatusLabel,
} from "@features/csm-cases/utils/productWorkItems";

function item(boardStatus: ProductBoardStatus | null, state: "OPEN" | "CLOSED", boardStatusRaw?: string) {
  return {
    boardStatus,
    boardStatusRaw,
    github: { owner: "wso2", repository: "product-is", issueNumber: 1, state },
  };
}

describe("productDiscussionStatus", () => {
  it("a closed GitHub issue reads Closed whatever the board column says", () => {
    expect(productDiscussionStatusLabel(item("OPEN", "CLOSED"))).toBe("Closed");
    expect(productDiscussionStatusColor(item("OPEN", "CLOSED"))).toBe("success");
    expect(productDiscussionStatusLabel(item(null, "CLOSED"))).toBe("Closed");
    expect(productDiscussionStatusLabel(item("OTHER", "CLOSED", "Needs triage"))).toBe("Closed");
  });

  it("an open issue shows the board column", () => {
    expect(productDiscussionStatusLabel(item("OPEN", "OPEN"))).toBe("Open");
    expect(productDiscussionStatusColor(item("OPEN", "OPEN"))).toBe("default");
    expect(productDiscussionStatusLabel(item("OTHER", "OPEN", "Needs triage"))).toBe("Needs triage");
  });
});

describe("isAwaitingGithubFor", () => {
  const now = Date.parse("2026-01-01T00:01:00Z");
  const delivered = { status: "DELIVERED" as const, deliveredOn: "2026-01-01T00:00:30Z" };
  const open = item("OPEN", "OPEN");
  const closed = item("OPEN", "CLOSED");

  it("treats a SET_STATE without a target as a close", () => {
    expect(isAwaitingGithubFor(open, { kind: "SET_STATE", ...delivered }, now)).toBe(true);
    expect(isAwaitingGithubFor(closed, { kind: "SET_STATE", ...delivered }, now)).toBe(false);
  });

  it("waits for a close while the issue is still open", () => {
    const c = { kind: "SET_STATE" as const, targetState: "CLOSED" as const, ...delivered };
    expect(isAwaitingGithubFor(open, c, now)).toBe(true);
    expect(isAwaitingGithubFor(closed, c, now)).toBe(false);
  });

  it("waits for a re-open while the issue is still closed", () => {
    const c = { kind: "SET_STATE" as const, targetState: "OPEN" as const, ...delivered };
    expect(isAwaitingGithubFor(closed, c, now)).toBe(true);
    expect(isAwaitingGithubFor(open, c, now)).toBe(false);
  });
});
