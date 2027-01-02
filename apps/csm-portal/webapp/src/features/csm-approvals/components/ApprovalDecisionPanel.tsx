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

import { Alert, Box, Button, Stack, TextField, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import { useIdTokenClaims } from "@hooks/useIdTokenClaims";
import {
  useApproveApprovalRequest,
  useCancelApprovalRequest,
  useRejectApprovalRequest,
} from "@features/csm-approvals/api/useApprovalMutations";
import type { ApprovalRequest } from "@features/csm-approvals/types/approvalRequests";
import { sameEmail } from "@features/csm-approvals/utils/approvalStatus";

interface ApprovalDecisionPanelProps {
  request: ApprovalRequest;
}

/**
 * Approve / Request changes for an approver (admin or the approver role) who is not the
 * requester, and Cancel for the requester. Shown only for a pending request.
 * The backend enforces the same rules; this only keeps offering what would 403.
 */
export default function ApprovalDecisionPanel({ request }: ApprovalDecisionPanelProps): JSX.Element | null {
  const { canApproveRequests } = usePortalAccess();
  const claims = useIdTokenClaims();
  const approve = useApproveApprovalRequest();
  const reject = useRejectApprovalRequest();
  const cancel = useCancelApprovalRequest();
  const [note, setNote] = useState("");
  const [rejecting, setRejecting] = useState(false);

  if (request.status !== "pending") return null;
  const isRequester = sameEmail(claims?.email, request.requestedBy);
  const busy = approve.isPending || reject.isPending || cancel.isPending;
  const error = [approve, reject, cancel].find((m) => m.isError)?.error;

  return (
    <Stack spacing={1.5} data-testid="approval-decision-panel">
      {isRequester && canApproveRequests && (
        <Alert severity="info">You requested this, so someone else has to approve it.</Alert>
      )}
      {canApproveRequests && !isRequester && (
        <>
          <TextField
            size="small"
            multiline
            minRows={2}
            label={rejecting ? "What needs to change (required)" : "Note (optional)"}
            value={note}
            onChange={(event) => setNote(event.target.value)}
            disabled={busy}
          />
          <Box sx={{ display: "flex", gap: 1 }}>
            <Button
              variant="contained"
              color="primary"
              disabled={busy}
              onClick={() => approve.mutate({ id: request.id, note })}
            >
              {approve.isPending ? "Approving…" : "Approve"}
            </Button>
            <Button
              variant="outlined"
              color="primary"
              disabled={busy || (rejecting && !note.trim())}
              onClick={() => {
                if (!rejecting) {
                  setRejecting(true);
                  return;
                }
                reject.mutate({ id: request.id, note });
              }}
            >
              {reject.isPending ? "Sending…" : "Request changes"}
            </Button>
          </Box>
          {rejecting && !note.trim() && (
            <Typography variant="caption" color="text.secondary">
              Say what needs to change in the note, then press Request changes again. It goes back to the creator to edit and send for approval again.
            </Typography>
          )}
        </>
      )}
      {isRequester && (
        <Box>
          <Button variant="text" size="small" disabled={busy} onClick={() => cancel.mutate({ id: request.id })}>
            {cancel.isPending ? "Cancelling…" : "Cancel request"}
          </Button>
        </Box>
      )}
      {!canApproveRequests && !isRequester && (
        <Typography variant="body2" color="text.secondary">
          Waiting for an approver.
        </Typography>
      )}
      {error && <Alert severity="error">{error.message || "Could not save the decision."}</Alert>}
    </Stack>
  );
}
