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

import {
  Box,
  Link,
  MenuItem,
  Skeleton,
  Stack,
  Tab,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TablePagination,
  TableRow,
  Tabs,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { useState, type ChangeEvent, type JSX } from "react";
import { Link as RouterLink, useLocation } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import SemanticChip from "@components/SemanticChip";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import { useSearchApprovalRequests } from "@features/csm-approvals/api/useSearchApprovalRequests";
import type { ApprovalEntityType, ApprovalStatus } from "@features/csm-approvals/types/approvalRequests";
import { APPROVAL_ENTITY_LABEL, APPROVAL_STATUS_LABEL, approvalChip } from "@features/csm-approvals/utils/approvalStatus";

const ROWS_PER_PAGE_OPTIONS = [10, 20, 50];
const DEFAULT_ROWS_PER_PAGE = 20;
const DATE_FORMAT: Intl.DateTimeFormatOptions = { dateStyle: "medium", timeStyle: "short" };

type ApprovalTab = "pending" | "all";

/** Banner and announcement approval requests: the ones waiting on a decision, and every one. */
export default function CsmApprovalsPage(): JSX.Element {
  const location = useLocation();
  const [tab, setTab] = useState<ApprovalTab>("pending");
  const [entityType, setEntityType] = useState<ApprovalEntityType | "">("");
  const [status, setStatus] = useState<ApprovalStatus | "">("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(DEFAULT_ROWS_PER_PAGE);
  const query = useSearchApprovalRequests(
    {
      ...(tab === "pending" ? { status: "pending" as const } : status ? { status } : {}),
      ...(entityType ? { entityType } : {}),
    },
    page,
    rowsPerPage,
  );
  const rows = query.data?.requests ?? [];
  // Another approver can decide the last request on this page's last page: when
  // the total shrinks below the current page, step back to the last real one.
  const total = query.data?.total;
  if (total !== undefined && total > 0) {
    const lastPage = Math.ceil(total / rowsPerPage) - 1;
    if (page > lastPage) setPage(lastPage);
  }
  const from = `${location.pathname}${location.search}`;

  return (
    <Stack spacing={2}>
      <Typography variant="h5">Approvals</Typography>
      <Tabs
        value={tab}
        onChange={(_, next: ApprovalTab) => {
          setTab(next);
          setStatus("");
          setPage(0);
        }}
      >
        <Tab value="pending" label="Pending" />
        <Tab value="all" label="All" />
      </Tabs>
      <Box sx={{ display: "flex", gap: 2, flexWrap: "wrap" }}>
        <TextField
          select
          size="small"
          label="Type"
          value={entityType}
          onChange={(event: ChangeEvent<HTMLInputElement>) => {
            setEntityType(event.target.value as ApprovalEntityType | "");
            setPage(0);
          }}
          slotProps={{ select: { displayEmpty: true, renderValue: (v) => (v ? APPROVAL_ENTITY_LABEL[v as ApprovalEntityType] : "All") } }}
          InputLabelProps={{ shrink: true }}
          sx={{ minWidth: 180 }}
        >
          <MenuItem value="">All</MenuItem>
          <MenuItem value="banner">{APPROVAL_ENTITY_LABEL.banner}</MenuItem>
          <MenuItem value="announcement">{APPROVAL_ENTITY_LABEL.announcement}</MenuItem>
          <MenuItem value="announcement_update">{APPROVAL_ENTITY_LABEL.announcement_update}</MenuItem>
        </TextField>
        {tab === "all" && (
          <TextField
            select
            size="small"
            label="Status"
            value={status}
            onChange={(event: ChangeEvent<HTMLInputElement>) => {
              setStatus(event.target.value as ApprovalStatus | "");
              setPage(0);
            }}
            slotProps={{ select: { displayEmpty: true, renderValue: (v) => (v ? APPROVAL_STATUS_LABEL[v as ApprovalStatus] : "All") } }}
            InputLabelProps={{ shrink: true }}
            sx={{ minWidth: 180 }}
          >
            <MenuItem value="">All</MenuItem>
            {(Object.keys(APPROVAL_STATUS_LABEL) as ApprovalStatus[]).map((st) => (
              <MenuItem key={st} value={st}>
                {APPROVAL_STATUS_LABEL[st]}
              </MenuItem>
            ))}
          </TextField>
        )}
      </Box>

      {query.isError ? (
        <QueryErrorState message="Failed to load approval requests." error={query.error} onRetry={() => void query.refetch()} />
      ) : (
        <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
          <TableContainer>
            <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
              <TableHead>
                <TableRow sx={{ bgcolor: "action.hover" }}>
                  <TableCell>Type</TableCell>
                  <TableCell>Title</TableCell>
                  <TableCell>Requested by</TableCell>
                  <TableCell>Requested</TableCell>
                  <TableCell>Status</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {query.isPending &&
                  Array.from({ length: rowsPerPage }).map((_, i) => (
                    <TableRow key={i}>
                      {Array.from({ length: 5 }).map((__, j) => (
                        <TableCell key={j}>
                          <Skeleton />
                        </TableCell>
                      ))}
                    </TableRow>
                  ))}
                {!query.isPending && rows.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={5}>
                      <Typography color="text.secondary" sx={{ py: 2, textAlign: "center" }}>
                        {tab === "pending" ? "Nothing is waiting for approval." : "No approval requests."}
                      </Typography>
                    </TableCell>
                  </TableRow>
                )}
                {rows.map((row) => {
                  const chip = approvalChip(row.status, row.stale);
                  return (
                    <TableRow key={row.id} hover>
                      <TableCell>{APPROVAL_ENTITY_LABEL[row.entityType] ?? row.entityType}</TableCell>
                      <TableCell sx={{ maxWidth: 360 }}>
                        <Link
                          component={RouterLink}
                          to={`/approvals/${row.id}`}
                          state={{ from }}
                          underline="hover"
                          noWrap
                          sx={{ display: "block" }}
                        >
                          {row.title}
                        </Link>
                      </TableCell>
                      <TableCell sx={{ maxWidth: 240 }}>
                        <Typography variant="body2" noWrap>
                          {row.requestedByName || row.requestedBy}
                        </Typography>
                      </TableCell>
                      <TableCell>
                        {formatBackendTimestampForDisplay(row.requestedOn, DATE_FORMAT) ?? row.requestedOn}
                      </TableCell>
                      <TableCell>
                        <SemanticChip role={chip.role} label={chip.label} variant="outlined" />
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </TableContainer>
          <TablePagination
            component="div"
            count={query.data?.total ?? 0}
            page={page}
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
        </Box>
      )}
    </Stack>
  );
}
