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

import { Alert, Button, Dialog, DialogActions, DialogContent, DialogTitle, TextField, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import type { BeAuditChangeRequest } from "@api/backend/types";
import { AUDIT_ACTION_LABEL, describeApproval } from "@features/csm-admin/audit-log/auditRequestFormat";
import { useDecideAuditChangeRequest } from "@features/csm-admin/audit-log/useAuditLog";

const MAX_NOTE = 500;

export type AuditDecision = "approve" | "reject" | "cancel";

interface AuditRequestDecisionDialogProps {
  request: BeAuditChangeRequest;
  decision: AuditDecision;
  onClose: () => void;
  /** Called once the decision is recorded. */
  onDecided: (message: string) => void;
}

const COPY: Record<AuditDecision, { title: string; button: string; busy: string; done: string; color: "primary" | "error" | "inherit" }> = {
  approve: { title: "Approve the request", button: "Approve", busy: "Approving…", done: "Approved: the change was made.", color: "primary" },
  reject: { title: "Reject the request", button: "Reject", busy: "Rejecting…", done: "Rejected: nothing was changed.", color: "error" },
  cancel: { title: "Cancel your request", button: "Cancel the request", busy: "Cancelling…", done: "Your request was cancelled.", color: "primary" },
};

/**
 * Approves, rejects or cancels a request. An approval makes the change at once, so it
 * says what will happen first; a rejection needs a note, so the person who asked knows
 * why. The server decides who may: not the person who asked for an approval or rejection,
 * only that person for a cancel.
 */
export default function AuditRequestDecisionDialog({ request, decision, onClose, onDecided }: AuditRequestDecisionDialogProps): JSX.Element {
  const decide = useDecideAuditChangeRequest();
  const [note, setNote] = useState("");
  const trimmed = note.trim();
  const copy = COPY[decision];
  const needsNote = decision === "reject";

  const submit = (): void => {
    if (needsNote && !trimmed) return;
    decide.mutate(
      { id: request.id, decision, note: trimmed || undefined },
      {
        onSuccess: () => {
          onDecided(`${request.tableName}: ${copy.done}`);
          onClose();
        },
      },
    );
  };

  return (
    <Dialog open onClose={decide.isPending ? undefined : onClose} maxWidth="xs" fullWidth>
      <DialogTitle>
        {copy.title}: {request.tableName}
      </DialogTitle>
      <DialogContent dividers sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {decide.isError && <Alert severity="error">{decide.error.message}</Alert>}
        <Typography variant="body2">
          {AUDIT_ACTION_LABEL[request.action]}, asked by {request.requestedBy}.
        </Typography>
        {decision === "approve" && <Alert severity="warning">{describeApproval(request)}</Alert>}
        {request.reason && (
          <Typography variant="body2" sx={{ overflowWrap: "anywhere" }}>
            Reason: {request.reason}
          </Typography>
        )}
        <TextField
          label={needsNote ? "Why" : "Note (optional)"}
          required={needsNote}
          multiline
          minRows={2}
          value={note}
          onChange={(event) => setNote(event.target.value.slice(0, MAX_NOTE))}
          helperText={`${note.length}/${MAX_NOTE}.${needsNote ? " Shown to the person who asked." : ""}`}
        />
      </DialogContent>
      <DialogActions>
        <Button color="inherit" onClick={onClose} disabled={decide.isPending}>
          Back
        </Button>
        <Button color={copy.color} variant="contained" onClick={submit} disabled={decide.isPending || (needsNote && !trimmed)}>
          {decide.isPending ? copy.busy : copy.button}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
