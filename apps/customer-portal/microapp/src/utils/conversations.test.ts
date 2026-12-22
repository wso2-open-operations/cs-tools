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
import { isConversationBot, isConversationResumable } from "./conversations";

describe("isConversationResumable", () => {
  it("resumes only open and active conversations", () => {
    expect(isConversationResumable("ACTIVE")).toBe(true);
    expect(isConversationResumable(" Open ")).toBe(true);
    expect(isConversationResumable("Inactive")).toBe(false);
    expect(isConversationResumable("Reopened")).toBe(false);
    expect(isConversationResumable("Converted")).toBe(false);
    expect(isConversationResumable(undefined)).toBe(false);
  });
});

describe("isConversationBot", () => {
  it("knows Novera's messages", () => {
    expect(isConversationBot({ createdBy: "Novera" })).toBe(true);
    expect(isConversationBot({ type: "bot", createdBy: "someone@example.com" })).toBe(true);
    expect(isConversationBot({ createdBy: "" })).toBe(true);
  });

  it("knows a person's messages", () => {
    expect(isConversationBot({ createdBy: "someone@example.com" })).toBe(false);
    expect(isConversationBot({ createdBy: "system", createdByFirstName: "Ann" })).toBe(false);
  });
});
