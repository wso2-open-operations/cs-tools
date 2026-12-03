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
import type { BeAuditTable } from "@api/backend/types";
import { useUpdateAuditTable } from "@features/csm-admin/audit-log/useAuditLog";

const MAX_REASON = 500;

interface StopAuditingDialogProps {
  table: BeAuditTable;
  onClose: () => void;
}

/** Stops auditing a table. A reason is required, and is kept with the table. */
export default function StopAuditingDialog({ table, onClose }: StopAuditingDialogProps): JSX.Element {
  const update = useUpdateAuditTable();
  const [reason, setReason] = useState("");
  const trimmed = reason.trim();

  const submit = (): void => {
    if (!trimmed) return;
    update.mutate({ table: table.tableName, payload: { enabled: false, reason: trimmed } }, { onSuccess: onClose });
  };

  return (
    <Dialog open onClose={update.isPending ? undefined : onClose} maxWidth="xs" fullWidth>
      <DialogTitle>Stop auditing {table.tableName}?</DialogTitle>
      <DialogContent dividers sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {update.isError && <Alert severity="error">{update.error.message}</Alert>}
        <Typography variant="body2">
          Changes to this table are no longer recorded, so anything changed from now on cannot be traced. What was already
          logged stays until it is deleted after the retention period.
        </Typography>
        <TextField
          label="Reason"
          required
          multiline
          minRows={2}
          value={reason}
          onChange={(event) => setReason(event.target.value.slice(0, MAX_REASON))}
          helperText={`${reason.length}/${MAX_REASON}. Kept with the table so others can see why.`}
        />
      </DialogContent>
      <DialogActions>
        <Button color="inherit" onClick={onClose} disabled={update.isPending}>
          Cancel
        </Button>
        <Button color="error" variant="contained" onClick={submit} disabled={!trimmed || update.isPending}>
          {update.isPending ? "Stopping…" : "Stop auditing"}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
