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

import {
  Alert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import type { JSX } from "react";
import type { BeAuditLogEntry } from "@api/backend/types";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import { auditEntryLinkParams, isWholeRowDelete, prettyAuditValue } from "@features/csm-admin/audit-log/auditLogFormat";
import { auditShareUrl, useCopyLink } from "@features/csm-admin/audit-log/useCopyLink";

interface AuditEntryDialogProps {
  entry: BeAuditLogEntry;
  onClose: () => void;
}

function JsonBlock({ label, value }: { label: string; value: unknown }): JSX.Element {
  return (
    <Box>
      <Typography variant="caption" color="text.secondary">
        {label}
      </Typography>
      <Box
        component="pre"
        sx={{
          m: 0,
          mt: 0.5,
          p: 1.5,
          border: 1,
          borderColor: "divider",
          borderRadius: 1,
          bgcolor: "action.hover",
          fontFamily: "monospace",
          fontSize: 12,
          whiteSpace: "pre-wrap",
          wordBreak: "break-word",
          maxHeight: 320,
          overflow: "auto",
        }}
      >
        {prettyAuditValue(value)}
      </Box>
    </Box>
  );
}

/** One audit row in full: who, when, which record and field, and the whole old and new value. */
export default function AuditEntryDialog({ entry, onClose }: AuditEntryDialogProps): JSX.Element {
  const wholeRow = isWholeRowDelete(entry);
  const link = useCopyLink();
  // The same address the button copies, shown when the browser refuses so it can be copied by hand.
  const shareUrl = auditShareUrl(auditEntryLinkParams(entry));
  const when =
    formatBackendTimestampForDisplay(entry.createdOn, {
      dateStyle: "medium",
      timeStyle: "medium",
    }) ?? entry.createdOn;
  return (
    <Dialog open onClose={onClose} maxWidth="sm" fullWidth>
      <DialogTitle>
        {wholeRow ? "Row deleted" : entry.action === "DELETE" ? "Deleted column value" : "Changed field"}: {entry.tableName}
      </DialogTitle>
      <DialogContent dividers sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        <Box sx={{ display: "grid", gridTemplateColumns: "auto 1fr", columnGap: 2, rowGap: 0.5 }}>
          <Typography variant="body2" color="text.secondary">When</Typography>
          <Typography variant="body2">{when}</Typography>
          <Typography variant="body2" color="text.secondary">Changed by</Typography>
          <Typography variant="body2">{entry.createdBy}</Typography>
          <Typography variant="body2" color="text.secondary">Record</Typography>
          <Typography variant="body2" sx={{ wordBreak: "break-all" }}>{entry.recordId}</Typography>
          <Typography variant="body2" color="text.secondary">Field</Typography>
          <Typography variant="body2">{wholeRow ? "The whole row" : entry.fieldName}</Typography>
          <Typography variant="body2" color="text.secondary">Action</Typography>
          <Box>
            <Chip size="small" variant="outlined" label={entry.action} color={entry.action === "DELETE" ? "error" : "default"} />
          </Box>
          <Typography variant="body2" color="text.secondary">Transaction</Typography>
          <Typography variant="body2">
            {entry.transactionId}
            {" "}
            <Typography component="span" variant="caption" color="text.secondary">
              (fields changed together share it)
            </Typography>
          </Typography>
          {entry.requestId && (
            <>
              <Typography variant="body2" color="text.secondary">Request</Typography>
              <Typography variant="body2" sx={{ wordBreak: "break-all" }}>{entry.requestId}</Typography>
            </>
          )}
        </Box>
        <JsonBlock label={wholeRow ? "The row before it was deleted" : entry.action === "DELETE" ? "The value before the row was deleted" : "Before"} value={entry.oldValue} />
        {!wholeRow && entry.action === "UPDATE" && <JsonBlock label="After" value={entry.newValue} />}
        {link.state === "failed" && (
          <Alert severity="error" sx={{ "& .MuiAlert-message": { width: "100%" } }}>
            The link could not be copied. Select it below and copy it instead.
            <TextField
              size="small"
              fullWidth
              value={shareUrl}
              onFocus={(event) => event.target.select()}
              slotProps={{ htmlInput: { readOnly: true, "aria-label": "Link to this change" } }}
              sx={{ mt: 1 }}
            />
          </Alert>
        )}
        <Typography variant="caption" color="text.secondary">
          Masked columns show as &quot;hidden&quot;, and a value over 8 KB is not kept.
        </Typography>
      </DialogContent>
      <DialogActions>
        <Button onClick={() => void link.copy(shareUrl)}>
          {link.state === "copied" ? "Link copied" : "Copy link"}
        </Button>
        <Button onClick={onClose}>Close</Button>
      </DialogActions>
    </Dialog>
  );
}
