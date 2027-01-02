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
import {
  approvalMessageLength,
  approvalMessageTooLong,
  extraRecipientProblem,
  isCompanyEmail,
  MAX_APPROVAL_MESSAGE_LENGTH,
  MAX_EXTRA_RECIPIENTS,
} from "./approvalRecipients";

describe("approval recipients", () => {
  it("accepts plain company addresses only", () => {
    expect(isCompanyEmail("a@wso2.com")).toBe(true);
    expect(isCompanyEmail(" B@ChoreoLabs.com ")).toBe(true);
    expect(isCompanyEmail("first.last@wso2.com")).toBe(true);
    for (const bad of ["a@gmail.com", "a@notwso2.com", "not-an-email", "Name <a@wso2.com>", "a@wso2.com, b@wso2.com", "a..b@wso2.com", ".a@wso2.com", "a.@wso2.com"]) {
      expect(isCompanyEmail(bad)).toBe(false);
    }
  });

  it("explains why an address cannot be added", () => {
    expect(extraRecipientProblem("", [])).toMatch(/Type an email/);
    expect(extraRecipientProblem("a@gmail.com", [])).toMatch(/Only @wso2.com/);
    expect(extraRecipientProblem("A@wso2.com", ["a@wso2.com"])).toMatch(/already added/);
    expect(extraRecipientProblem("b@wso2.com", Array.from({ length: MAX_EXTRA_RECIPIENTS }, (_, i) => `u${i}@wso2.com`))).toMatch(/at most/);
    expect(extraRecipientProblem("b@wso2.com", ["a@wso2.com"])).toBe("");
  });
});

describe("approvalMessageTooLong", () => {
  it("counts characters, not UTF-16 units, and ignores the message when the email is off", () => {
    const atLimit = "😀".repeat(MAX_APPROVAL_MESSAGE_LENGTH);
    expect(approvalMessageLength(atLimit)).toBe(MAX_APPROVAL_MESSAGE_LENGTH);
    expect(approvalMessageTooLong(true, atLimit)).toBe(false);
    expect(approvalMessageTooLong(true, atLimit + "x")).toBe(true);
    expect(approvalMessageTooLong(false, atLimit + "x")).toBe(false);
  });
});
