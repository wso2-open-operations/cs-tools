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
import { describe, expect, it, vi } from "vitest";
import ApprovalEmailOptions from "./ApprovalEmailOptions";
import { MAX_APPROVAL_MESSAGE_LENGTH } from "@features/csm-approvals/utils/approvalRecipients";

vi.mock("@components/rich-text-editor/Editor", () => ({ default: () => <div>editor</div> }));
vi.mock("@features/csm-approvals/components/ApprovalRecipientsField", () => ({ default: () => null }));

function renderOptions(message: string, sendEmail = true) {
  return render(
    <ApprovalEmailOptions
      sendEmail={sendEmail}
      onSendEmailChange={vi.fn()}
      recipients={[]}
      onRecipientsChange={vi.fn()}
      message={message}
      onMessageChange={vi.fn()}
    />,
  );
}

describe("ApprovalEmailOptions", () => {
  it("shows how much of the message limit is used", () => {
    renderOptions("<p>Hello</p>");
    expect(screen.getByText("12 / 20,000 characters")).toBeTruthy();
  });

  it("says when the message is too long", () => {
    renderOptions("x".repeat(MAX_APPROVAL_MESSAGE_LENGTH + 1));
    expect(screen.getByText(/20,001 \/ 20,000 characters — shorten the message to send it/)).toBeTruthy();
  });

  it("shows no counter or editor when the email is off", () => {
    renderOptions("<p>Hello</p>", false);
    expect(screen.queryByText(/characters/)).toBeNull();
    expect(screen.queryByText("editor")).toBeNull();
  });
});
