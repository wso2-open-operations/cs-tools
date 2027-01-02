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

import { Alert, Box, Checkbox, FormControlLabel, Stack, Typography } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import Editor from "@components/rich-text-editor/Editor";
import ApprovalRecipientsField from "@features/csm-approvals/components/ApprovalRecipientsField";
import {
  approvalMessageLength,
  MAX_APPROVAL_MESSAGE_LENGTH,
} from "@features/csm-approvals/utils/approvalRecipients";

interface ApprovalEmailOptionsProps {
  /** Whether the approvers are emailed. On by default in every caller. */
  sendEmail: boolean;
  onSendEmailChange: (next: boolean) => void;
  /** People added to the email (Cc), beyond the approvers (To). */
  recipients: string[];
  onRecipientsChange: (next: string[]) => void;
  /** The requester's note to the approvers, as HTML. */
  message: string;
  onMessageChange: (html: string) => void;
  disabled?: boolean;
}

/**
 * What the requester chooses when sending something for approval: email the
 * approvers (the default) with an optional note and more people in Cc, or send
 * no email and share the approval link themselves. The note is not shown when
 * the email is off, and is dropped by the backend if it is sent anyway.
 */
export default function ApprovalEmailOptions({
  sendEmail,
  onSendEmailChange,
  recipients,
  onRecipientsChange,
  message,
  onMessageChange,
  disabled,
}: ApprovalEmailOptionsProps): JSX.Element {
  // Counts the HTML the editor produces, which is what the backend limits.
  const length = approvalMessageLength(message);
  const tooLong = length > MAX_APPROVAL_MESSAGE_LENGTH;
  return (
    <Stack spacing={1.5}>
      <FormControlLabel
        control={
          <Checkbox
            checked={sendEmail}
            onChange={(event) => onSendEmailChange(event.target.checked)}
            disabled={disabled}
          />
        }
        label="Email the approvers"
      />
      {sendEmail ? (
        <>
          <Box sx={{ maxWidth: 560 }}>
            <ApprovalRecipientsField value={recipients} onChange={onRecipientsChange} disabled={disabled} />
          </Box>
          <Box>
            <Typography variant="body2" sx={{ mb: 0.5 }}>
              Message to the approvers (optional)
            </Typography>
            <Editor
              id="approval-message"
              value={message}
              onChange={onMessageChange}
              toolbarVariant="describeIssue"
              allowLinkNewTab
              minHeight={96}
              maxHeight={220}
              placeholder="Add anything the approvers should know"
              showKeyboardHint={false}
              disabled={disabled}
            />
            <Typography
              variant="caption"
              color={tooLong ? "error" : "text.secondary"}
              sx={{ display: "block", mt: 0.5, textAlign: "right" }}
              aria-live="polite"
            >
              {length.toLocaleString("en-US")} / {MAX_APPROVAL_MESSAGE_LENGTH.toLocaleString("en-US")} characters
              {tooLong ? " — shorten the message to send it" : ""}
            </Typography>
          </Box>
        </>
      ) : (
        <Alert severity="info">
          No email is sent. After you send it for approval you get a link to share: the approver opens it to approve or
          ask for changes.
        </Alert>
      )}
    </Stack>
  );
}
