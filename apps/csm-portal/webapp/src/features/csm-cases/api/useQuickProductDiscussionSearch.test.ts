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

// The hook module imports the backend client; only the pure classifier is
// exercised here, so stub the client out.
import { vi } from "vitest";
vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({}) }));

const { classifyQuickProductDiscussionQuery } = await import(
  "./useQuickProductDiscussionSearch"
);

describe("classifyQuickProductDiscussionQuery", () => {
  it.each(["PD0000003", "pd0000003", "Pd1234567"])("treats %s as a PD number", (q) => {
    expect(classifyQuickProductDiscussionQuery(q)).toBe("number");
  });

  it.each(["PD000003", "PD00000033", "PD", "xPD0000003", "PD0000003x", "login bug", "42"])(
    "treats %s as free text",
    (q) => {
      expect(classifyQuickProductDiscussionQuery(q)).toBe("text");
    },
  );
});
