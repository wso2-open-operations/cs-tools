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
import type { ProductDiscussionSummary } from "@features/csm-cases/types/productWorkItems";
import {
  followUpInitialValues,
  raiseProductDiscussionDisabledReason,
} from "@features/csm-cases/utils/raiseProductDiscussion";

function item(over: Partial<ProductDiscussionSummary> = {}): ProductDiscussionSummary {
  return {
    id: "wi-1",
    number: "PD0000001",
    title: "Login fails",
    github: {
      owner: "wso2",
      repository: "product-is",
      issueNumber: 12,
      htmlUrl: "https://github.com/wso2/product-is/issues/12",
      state: "CLOSED",
    },
    linkState: "ACTIVE",
    priority: "P1",
    ...over,
  };
}

describe("followUpInitialValues", () => {
  it("prefills a Discussion titled Follow-up with the original as a related issue", () => {
    expect(followUpInitialValues(item())).toEqual({
      issueTypeLabel: "Type/Discussion",
      title: "Follow-up: Login fails",
      priorityLevel: "Priority/High(P1)",
      relatedInternalIssues: [
        {
          owner: "wso2",
          repository: "product-is",
          issueNumber: 12,
          title: "Login fails",
          htmlUrl: "https://github.com/wso2/product-is/issues/12",
        },
      ],
    });
  });

  it.each([
    ["P0", "Priority/Immediate(P0)"],
    ["p2", "Priority/Medium(P2)"],
    [" P3 ", "Priority/Low(P3)"],
  ])("maps priority %s", (priority, expected) => {
    expect(followUpInitialValues(item({ priority })).priorityLevel).toBe(expected);
  });

  it.each([null, undefined, "", "P9", "urgent"])("leaves priority unset for %s", (priority) => {
    expect(followUpInitialValues(item({ priority })).priorityLevel).toBeUndefined();
  });

  it("omits a missing html url", () => {
    const v = followUpInitialValues(item({ github: { ...item().github, htmlUrl: null } }));
    expect(v.relatedInternalIssues?.[0].htmlUrl).toBeUndefined();
  });
});

describe("raiseProductDiscussionDisabledReason", () => {
  it("allows an open case and blocks a closed one", () => {
    expect(raiseProductDiscussionDisabledReason({ state: "open" })).toBeNull();
    expect(raiseProductDiscussionDisabledReason({ state: "closed" })).toMatch(/closed/);
    expect(raiseProductDiscussionDisabledReason({ state: "awaiting_info" })).toMatch(/can only be raised/);
  });
});
