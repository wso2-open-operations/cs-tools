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
  TextField,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Check, Link as LinkIcon, Undo2, X } from "@wso2/oxygen-ui-icons-react";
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
import AuditIconAction from "@features/csm-admin/audit-log/AuditIconAction";
import { auditShareUrl, useCopyLink } from "@features/csm-admin/audit-log/useCopyLink";
import { useGetAuditChangeRequests } from "@features/csm-admin/audit-log/useAuditLog";

const ROWS_PER_PAGE_OPTIONS = [25, 50, 100];

type StatusFilter = BeAuditRequestStatus | "ALL";

interface AuditRequestsPanelProps {
  /** The signed-in person's email: their own requests are cancelled, never approved. */
  currentEmail: string | undefined;
  /** A request named by a shared link: it is shown whatever its status and scrolled into view. */
  focusRequestId?: string;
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

interface RequestRowProps {
  request: BeAuditChangeRequest;
  own: boolean;
  highlighted: boolean;
  onDecide: (request: BeAuditChangeRequest, decision: AuditDecision) => void;
}

function RequestRow({ request, own, highlighted, onDecide }: RequestRowProps): JSX.Element {
  const link = useCopyLink();
  const shareUrl = auditShareUrl(new URLSearchParams({ view: "requests", request: request.id }));
  return (
    <TableRow
      selected={highlighted}
      aria-current={highlighted ? "true" : undefined}
      ref={(row: HTMLTableRowElement | null) => {
        if (highlighted) row?.scrollIntoView?.({ block: "center" });
      }}
    >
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
        <AuditIconAction
          label={link.state === "copied" ? "Link copied" : "Copy link"}
          hint={link.state === "copied" ? "Link copied" : "Copy a link to this request to send to another admin"}
          icon={link.state === "copied" ? <Check size={16} /> : <LinkIcon size={16} />}
          onClick={() => void link.copy(shareUrl)}
        />
        {request.status === "PENDING" &&
          (own ? (
            <AuditIconAction
              label="Cancel request"
              hint="Cancel request. Another admin has to approve your request."
              icon={<Undo2 size={16} />}
              onClick={() => onDecide(request, "cancel")}
            />
          ) : (
            <>
              <AuditIconAction
                label="Approve"
                color="success"
                icon={<Check size={16} />}
                onClick={() => onDecide(request, "approve")}
              />
              <AuditIconAction
                label="Reject"
                color="error"
                icon={<X size={16} />}
                onClick={() => onDecide(request, "reject")}
              />
            </>
          ))}
        {link.state === "failed" && (
          <Box sx={{ mt: 0.5, textAlign: "left" }}>
            <Typography variant="caption" color="error" display="block">
              The link could not be copied. Select it below and copy it instead.
            </Typography>
            <TextField
              size="small"
              fullWidth
              value={shareUrl}
              onFocus={(event) => event.target.select()}
              slotProps={{ htmlInput: { readOnly: true, "aria-label": "Link to this request" } }}
            />
          </Box>
        )}
      </TableCell>
    </TableRow>
  );
}

/**
 * The requests to change what is audited. Nothing here is applied until an admin other
 * than the one who asked approves it: the person who asked sees Cancel, everyone else
 * Approve and Reject. A request nobody decides expires after 7 days.
 */
export default function AuditRequestsPanel({ currentEmail, focusRequestId }: AuditRequestsPanelProps): JSX.Element {
  // A shared link may name a request that is already decided or expired, so it opens on All.
  const [status, setStatus] = useState<StatusFilter>(focusRequestId ? "ALL" : "PENDING");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(ROWS_PER_PAGE_OPTIONS[0]);
  const [deciding, setDeciding] = useState<{ request: BeAuditChangeRequest; decision: AuditDecision } | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const query = useGetAuditChangeRequests(status);

  // A link opened while this tab is showing: look for that request among all of them.
  const [seenFocus, setSeenFocus] = useState(focusRequestId);
  // Where the page last jumped to, and whether the admin has paged since; both are forgotten when the link changes.
  const [jumped, setJumped] = useState<{ id: string; index: number } | null>(null);
  const [pagedAway, setPagedAway] = useState(false);
  if (focusRequestId !== seenFocus) {
    setSeenFocus(focusRequestId);
    setJumped(null);
    setPagedAway(false);
    if (focusRequestId) {
      setStatus("ALL");
      setPage(0);
    }
  }

  const requests = query.data?.requests ?? [];
  const focusIndex = focusRequestId ? requests.findIndex((r) => r.id === focusRequestId) : -1;
  // Go to the page that holds the linked request when it first shows up, and follow it if a refresh moves it,
  // until the admin pages by hand, so paging away stays possible.
  if (
    status === "ALL" &&
    focusRequestId &&
    focusIndex >= 0 &&
    !pagedAway &&
    (jumped?.id !== focusRequestId || jumped.index !== focusIndex)
  ) {
    setJumped({ id: focusRequestId, index: focusIndex });
    setPage(Math.floor(focusIndex / rowsPerPage));
  }
  const lastPage = Math.max(0, Math.ceil(requests.length / rowsPerPage) - 1);
  const currentPage = Math.min(page, lastPage);
  const pageRows = requests.slice(currentPage * rowsPerPage, (currentPage + 1) * rowsPerPage);

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Typography variant="body2" color="text.secondary">
        Another admin must approve each request before it takes effect. Requests expire after 7 days.
      </Typography>
      {notice && (
        <Alert severity="success" onClose={() => setNotice(null)}>
          {notice}
        </Alert>
      )}
      {query.isError && <Alert severity="error">Could not load the requests.</Alert>}
      {focusRequestId && status === "ALL" && query.data && focusIndex < 0 && (
        <Alert severity="info">
          The request in this link was not found. It may be older than the newest 200 requests, or the link may be wrong.
        </Alert>
      )}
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
                <TableCell align="right">Actions</TableCell>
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
                pageRows.map((request) => (
                  <RequestRow
                    key={request.id}
                    request={request}
                    own={isOwnRequest(request, currentEmail)}
                    highlighted={request.id === focusRequestId}
                    onDecide={(target, decision) => setDeciding({ request: target, decision })}
                  />
                ))
              )}
            </TableBody>
          </Table>
        </TableContainer>
        {!query.isLoading && requests.length > 0 && (
          <TablePagination
            component="div"
            count={requests.length}
            page={currentPage}
            onPageChange={(_, next) => {
              setPage(next);
              setPagedAway(true);
            }}
            rowsPerPage={rowsPerPage}
            onRowsPerPageChange={(event: ChangeEvent<HTMLInputElement>) => {
              setRowsPerPage(parseInt(event.target.value, 10));
              setPage(0);
              setPagedAway(true);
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
