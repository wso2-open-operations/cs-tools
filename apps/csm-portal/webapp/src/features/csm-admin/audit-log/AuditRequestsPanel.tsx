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
  FormControl,
  InputLabel,
  MenuItem,
  Select,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TablePagination,
  TableRow,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { useState, type ChangeEvent, type JSX } from "react";
import type { BeAuditChangeRequest, BeAuditRequestStatus } from "@api/backend/types";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import AuditRequestDecisionDialog, { type AuditDecision } from "@features/csm-admin/audit-log/AuditRequestDecisionDialog";
import {
  AUDIT_ACTION_LABEL,
  AUDIT_REQUEST_STATUS_COLOR,
  AUDIT_REQUEST_STATUS_LABEL,
  isOwnRequest,
} from "@features/csm-admin/audit-log/auditRequestFormat";
import { useGetAuditChangeRequests } from "@features/csm-admin/audit-log/useAuditLog";

const ROWS_PER_PAGE_OPTIONS = [25, 50, 100];

type StatusFilter = BeAuditRequestStatus | "ALL";

interface AuditRequestsPanelProps {
  /** The signed-in person's email: their own requests are cancelled, never approved. */
  currentEmail: string | undefined;
}

function CountChip({ label, names }: { label: string; names: string[] }): JSX.Element | null {
  if (names.length === 0) return null;
  return (
    <Tooltip title={names.join(", ")}>
      <Chip size="small" variant="outlined" label={`${names.length} ${label}`} />
    </Tooltip>
  );
}

function when(value: string | null): string {
  if (!value) return "";
  return formatBackendTimestampForDisplay(value, { dateStyle: "medium", timeStyle: "short" }) ?? value;
}

/**
 * The requests to change what is audited. Nothing here is applied until an admin other
 * than the one who asked approves it: the person who asked sees Cancel, everyone else
 * Approve and Reject. A request nobody decides expires after 7 days.
 */
export default function AuditRequestsPanel({ currentEmail }: AuditRequestsPanelProps): JSX.Element {
  const [status, setStatus] = useState<StatusFilter>("PENDING");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(ROWS_PER_PAGE_OPTIONS[0]);
  const [deciding, setDeciding] = useState<{ request: BeAuditChangeRequest; decision: AuditDecision } | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const query = useGetAuditChangeRequests(status);

  const requests = query.data?.requests ?? [];
  const lastPage = Math.max(0, Math.ceil(requests.length / rowsPerPage) - 1);
  const currentPage = Math.min(page, lastPage);
  const pageRows = requests.slice(currentPage * rowsPerPage, (currentPage + 1) * rowsPerPage);

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Typography variant="body2" color="text.secondary">
        A change to what is audited only happens when an admin other than the one who asked approves it. A request nobody
        decides expires after 7 days.
      </Typography>
      {notice && (
        <Alert severity="success" onClose={() => setNotice(null)}>
          {notice}
        </Alert>
      )}
      {query.isError && <Alert severity="error">Could not load the requests.</Alert>}
      {query.data?.truncated && (
        <Alert severity="info">Showing the newest 200 requests. Choose a status to narrow the list.</Alert>
      )}
      <Box sx={{ display: "flex", gap: 1.5, flexWrap: "wrap" }}>
        <FormControl size="small" sx={{ width: 200 }}>
          <InputLabel id="audit-request-status-label" shrink>
            Status
          </InputLabel>
          <Select
            labelId="audit-request-status-label"
            label="Status"
            displayEmpty
            notched
            value={status}
            onChange={(e) => {
              setStatus(e.target.value as StatusFilter);
              setPage(0);
            }}
          >
            <MenuItem value="PENDING">Waiting for approval</MenuItem>
            <MenuItem value="ALL">All</MenuItem>
            {(["APPROVED", "REJECTED", "CANCELLED", "EXPIRED"] as const).map((s) => (
              <MenuItem key={s} value={s}>
                {AUDIT_REQUEST_STATUS_LABEL[s]}
              </MenuItem>
            ))}
          </Select>
        </FormControl>
      </Box>

      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
        <TableContainer>
          <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
            <TableHead>
              <TableRow sx={{ bgcolor: "action.hover" }}>
                <TableCell>Table</TableCell>
                <TableCell>Change</TableCell>
                <TableCell>Asked by</TableCell>
                <TableCell>Status</TableCell>
                <TableCell align="right" />
              </TableRow>
            </TableHead>
            <TableBody>
              {query.isLoading ? (
                Array.from({ length: rowsPerPage }).map((_, index) => (
                  <TableRow key={index}>
                    <TableCell colSpan={5}>
                      <Skeleton variant="text" />
                    </TableCell>
                  </TableRow>
                ))
              ) : requests.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={5}>
                    <Typography variant="body2" color="text.secondary" sx={{ py: 1 }}>
                      {status === "PENDING" ? "Nothing is waiting for approval." : "No request matches."}
                    </Typography>
                  </TableCell>
                </TableRow>
              ) : (
                pageRows.map((request) => {
                  const own = isOwnRequest(request, currentEmail);
                  return (
                    <TableRow key={request.id}>
                      <TableCell>{request.tableName}</TableCell>
                      <TableCell sx={{ maxWidth: 320 }}>
                        <Typography variant="body2">{AUDIT_ACTION_LABEL[request.action]}</Typography>
                        {(request.action === "START" || request.action === "EDIT") && (
                          <Box sx={{ display: "flex", gap: 0.5, flexWrap: "wrap", mt: 0.5 }}>
                            {request.excludedColumns.length === 0 && request.maskedColumns.length === 0 && (
                              <Chip size="small" variant="outlined" label="all columns" />
                            )}
                            <CountChip label="left out" names={request.excludedColumns} />
                            <CountChip label="hidden" names={request.maskedColumns} />
                          </Box>
                        )}
                        {request.action === "STOP" && request.reason && (
                          <Typography variant="caption" color="text.secondary" sx={{ overflowWrap: "anywhere" }}>
                            {request.reason}
                          </Typography>
                        )}
                      </TableCell>
                      <TableCell sx={{ maxWidth: 240 }}>
                        <Typography variant="body2" sx={{ overflowWrap: "anywhere" }}>
                          {request.requestedBy}
                          {own ? " (you)" : ""}
                        </Typography>
                        <Typography variant="caption" color="text.secondary">
                          {when(request.requestedOn)}
                        </Typography>
                      </TableCell>
                      <TableCell sx={{ maxWidth: 260 }}>
                        <Chip
                          size="small"
                          variant="outlined"
                          color={AUDIT_REQUEST_STATUS_COLOR[request.status]}
                          label={AUDIT_REQUEST_STATUS_LABEL[request.status]}
                        />
                        {request.status === "PENDING" ? (
                          <Typography variant="caption" color="text.secondary" display="block">
                            Expires {when(request.expiresOn)}
                          </Typography>
                        ) : (
                          request.decidedBy && (
                            <Typography variant="caption" color="text.secondary" display="block" sx={{ overflowWrap: "anywhere" }}>
                              {request.decidedBy}, {when(request.decidedOn)}
                              {request.decisionNote ? `: ${request.decisionNote}` : ""}
                            </Typography>
                          )
                        )}
                      </TableCell>
                      <TableCell align="right" sx={{ whiteSpace: "nowrap" }}>
                        {request.status === "PENDING" &&
                          (own ? (
                            <Tooltip title="Another admin has to approve your request." describeChild>
                              <Button size="small" color="inherit" onClick={() => setDeciding({ request, decision: "cancel" })}>
                                Cancel request
                              </Button>
                            </Tooltip>
                          ) : (
                            <>
                              <Button size="small" onClick={() => setDeciding({ request, decision: "approve" })}>
                                Approve
                              </Button>
                              <Button size="small" color="error" onClick={() => setDeciding({ request, decision: "reject" })}>
                                Reject
                              </Button>
                            </>
                          ))}
                      </TableCell>
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </TableContainer>
        {!query.isLoading && requests.length > 0 && (
          <TablePagination
            component="div"
            count={requests.length}
            page={currentPage}
            onPageChange={(_, next) => setPage(next)}
            rowsPerPage={rowsPerPage}
            onRowsPerPageChange={(event: ChangeEvent<HTMLInputElement>) => {
              setRowsPerPage(parseInt(event.target.value, 10));
              setPage(0);
            }}
            rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
            showFirstButton
            showLastButton
          />
        )}
      </Box>

      {deciding && (
        <AuditRequestDecisionDialog
          request={deciding.request}
          decision={deciding.decision}
          onClose={() => setDeciding(null)}
          onDecided={setNotice}
        />
      )}
    </Box>
  );
}
