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
  Checkbox,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import type { BeAuditTable } from "@api/backend/types";
import { useCreateAuditChangeRequest, useGetAuditTableColumns } from "@features/csm-admin/audit-log/useAuditLog";

interface AuditTableSettingsDialogProps {
  table: BeAuditTable;
  onClose: () => void;
  /** Called once the request is sent, so the page can say another admin has to approve it. */
  onRequested: (message: string) => void;
}

/**
 * Chooses what is logged for one table and asks for auditing to be turned on (or for
 * new choices to be applied). Nothing changes until another admin approves the
 * request. A logged value cannot be taken back, so leaving a column out or hiding
 * its value is chosen here, before the request. A key column identifies the row in
 * the log and so can be neither; a binary column is never logged.
 */
export default function AuditTableSettingsDialog({ table, onClose, onRequested }: AuditTableSettingsDialogProps): JSX.Element {
  const columns = useGetAuditTableColumns(table.tableName);
  const save = useCreateAuditChangeRequest();
  const [excluded, setExcluded] = useState<string[]>(table.excludedColumns);
  const [masked, setMasked] = useState<string[]>(table.maskedColumns);

  const editing = table.status === "AUDITED";

  // A column is left out, or has its value hidden, or neither: choosing one clears the other.
  const toggle = (name: string, kind: "exclude" | "mask"): void => {
    const [list, setList, other, setOther] =
      kind === "exclude" ? [excluded, setExcluded, masked, setMasked] : [masked, setMasked, excluded, setExcluded];
    setList(list.includes(name) ? list.filter((c) => c !== name) : [...list, name]);
    setOther(other.filter((c) => c !== name));
  };

  const submit = (): void => {
    // A setting for a column the table no longer has would be refused, so it is dropped here.
    const existing = new Set((columns.data ?? []).map((c) => c.columnName));
    const stillThere = (list: string[]): string[] => list.filter((c) => existing.has(c));
    save.mutate(
      {
        tableName: table.tableName,
        action: editing ? "EDIT" : "START",
        // An edit keeps the keys the table was registered with; a start takes its primary key.
        ...(editing ? { keyColumns: table.keyColumns } : {}),
        excludedColumns: stillThere(excluded),
        maskedColumns: stillThere(masked),
      },
      {
        onSuccess: () => {
          onRequested(`Your request for ${table.tableName} was sent. Another admin has to approve it before anything changes.`);
          onClose();
        },
      },
    );
  };

  return (
    <Dialog open onClose={save.isPending ? undefined : onClose} maxWidth="md" fullWidth>
      <DialogTitle>
        {editing ? "Request a change to the audit settings" : "Request to start auditing"}: {table.tableName}
      </DialogTitle>
      <DialogContent dividers sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        <Alert severity="warning">
          Nothing changes until another admin approves this request.{" "}
          {editing
            ? "Until then, what is logged now stays as it is, and the new choices apply from the approval on."
            : "From then on, every update and delete of this table is recorded. Changes made before then are not."}{" "}
          A value that has been logged cannot be taken back, so leave out or hide sensitive columns first. A table that
          changes a lot (for example one a sync writes) makes the log grow quickly.
        </Alert>
        {save.isError && <Alert severity="error">{save.error.message}</Alert>}
        {columns.isLoading ? (
          <Skeleton variant="rounded" height={160} />
        ) : columns.isError ? (
          <Alert severity="error">Could not load the table&apos;s columns.</Alert>
        ) : (
          <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
            <TableContainer sx={{ maxHeight: 360 }}>
              <Table size="small" stickyHeader sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
                <TableHead>
                  <TableRow sx={{ bgcolor: "action.hover" }}>
                    <TableCell>Column</TableCell>
                    <TableCell>Type</TableCell>
                    <TableCell align="center">Leave out</TableCell>
                    <TableCell align="center">Hide value</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {(columns.data ?? []).map((column) => {
                    const fixed = column.isKey || column.isBinary;
                    return (
                      <TableRow key={column.columnName}>
                        <TableCell>
                          {column.columnName}{" "}
                          {column.isKey && <Chip size="small" variant="outlined" label="identifies the row" />}
                          {column.isBinary && <Chip size="small" variant="outlined" label="never logged" />}
                        </TableCell>
                        <TableCell>{column.dataType}</TableCell>
                        <TableCell align="center">
                          <Tooltip title={fixed ? "This column cannot be left out." : ""}>
                            <span>
                              <Checkbox
                                size="small"
                                disabled={fixed || save.isPending}
                                checked={column.isBinary || excluded.includes(column.columnName)}
                                onChange={() => toggle(column.columnName, "exclude")}
                                inputProps={{ "aria-label": `Leave out ${column.columnName}` }}
                              />
                            </span>
                          </Tooltip>
                        </TableCell>
                        <TableCell align="center">
                          <Tooltip title={fixed ? "This column cannot be hidden." : ""}>
                            <span>
                              <Checkbox
                                size="small"
                                disabled={fixed || save.isPending}
                                checked={masked.includes(column.columnName)}
                                onChange={() => toggle(column.columnName, "mask")}
                                inputProps={{ "aria-label": `Hide the value of ${column.columnName}` }}
                              />
                            </span>
                          </Tooltip>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </TableContainer>
          </Box>
        )}
        <Typography variant="caption" color="text.secondary">
          &quot;Leave out&quot; records nothing for the column. &quot;Hide value&quot; records that it changed, but not what it
          was or became.
        </Typography>
      </DialogContent>
      <DialogActions>
        <Button color="inherit" onClick={onClose} disabled={save.isPending}>
          Cancel
        </Button>
        <Button variant="contained" onClick={submit} disabled={save.isPending || columns.isLoading || columns.isError}>
          {save.isPending ? "Sending…" : "Send request"}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
