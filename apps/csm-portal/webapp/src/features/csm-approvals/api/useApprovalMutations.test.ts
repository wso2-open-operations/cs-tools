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

import { describe, expect, it, vi } from "vitest";

vi.mock("@api/backend/client", () => ({ useBackendApi: () => ({}) }));
import { approvalEmailBody } from "./useApprovalMutations";

describe("approvalEmailBody", () => {
  it("sends nothing extra for the default: email on, nobody added, no note", () => {
    expect(approvalEmailBody({})).toEqual({});
    expect(approvalEmailBody({ sendEmail: true, extraRecipients: [], message: "<p><br></p>" })).toEqual({});
  });

  it("sends the added people and the note", () => {
    expect(approvalEmailBody({ extraRecipients: ["a@wso2.com"], message: "<p>Look at the dates</p>" })).toEqual({
      extraRecipients: ["a@wso2.com"],
      message: "<p>Look at the dates</p>",
    });
  });

  it("sends only sendEmail false when the email is off, dropping the people and the note", () => {
    expect(approvalEmailBody({ sendEmail: false, extraRecipients: ["a@wso2.com"], message: "<p>x</p>" })).toEqual({ sendEmail: false });
  });
});
