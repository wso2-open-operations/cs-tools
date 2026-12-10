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
import { Pencil, Play, Plus, Square } from "@wso2/oxygen-ui-icons-react";
import { useMemo, useState, type ChangeEvent, type JSX } from "react";
import type { BeAuditChangeRequest, BeAuditTable, BeAuditTableStatus } from "@api/backend/types";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import AuditIconAction from "@features/csm-admin/audit-log/AuditIconAction";
import AuditTableSettingsDialog from "@features/csm-admin/audit-log/AuditTableSettingsDialog";
import StopAuditingDialog from "@features/csm-admin/audit-log/StopAuditingDialog";
import { useCreateAuditChangeRequest } from "@features/csm-admin/audit-log/useAuditLog";

const ROWS_PER_PAGE_OPTIONS = [25, 50, 100];

type TableSort = "newest" | "oldest" | "name";

/** When a table was first set up, newest or oldest first; a table never set up has no date, so it comes after the others, by name. */
function compareTables(sort: TableSort, a: BeAuditTable, b: BeAuditTable): number {
  const byName = a.tableName.localeCompare(b.tableName);
  if (sort === "name") return byName;
  const at = a.registeredOn ? Date.parse(a.registeredOn) : NaN;
  const bt = b.registeredOn ? Date.parse(b.registeredOn) : NaN;
  if (Number.isNaN(at) && Number.isNaN(bt)) return byName;
  if (Number.isNaN(at)) return 1;
  if (Number.isNaN(bt)) return -1;
  return (sort === "newest" ? bt - at : at - bt) || byName;
}

interface AuditedTablesPanelProps {
  tables: BeAuditTable[];
  /** Requests waiting for approval: a table with one cannot be asked about again. */
  pendingRequests: BeAuditChangeRequest[];
  isLoading: boolean;
  isError: boolean;
}

const STATUS_LABEL: Record<BeAuditTableStatus, string> = {
  AUDITED: "Audited",
  NOT_AUDITED: "Stopped",
  UNREGISTERED: "Not audited",
};

const STATUS_COLOR: Record<BeAuditTableStatus, "success" | "warning" | "default"> = {
  AUDITED: "success",
  NOT_AUDITED: "warning",
  UNREGISTERED: "default",
};

function CountChip({ label, names }: { label: string; names: string[] }): JSX.Element | null {
  if (names.length === 0) return null;
  return (
    <Tooltip title={names.join(", ")}>
      <Chip size="small" variant="outlined" label={`${names.length} ${label}`} />
    </Tooltip>
  );
}

/**
 * Which tables are audited. A table the schema has but nobody registered shows as
 * "Not audited", so a new table can be turned on from here without a migration.
 * None of it happens directly: starting or editing opens the column choices, stopping
 * asks for a reason, turning a stopped table back on keeps the choices it had, and each
 * sends a request that another admin approves (the Requests tab).
 */
export default function AuditedTablesPanel({ tables, pendingRequests, isLoading, isError }: AuditedTablesPanelProps): JSX.Element {
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState<"" | BeAuditTableStatus>("");
  const [sort, setSort] = useState<TableSort>("newest");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(ROWS_PER_PAGE_OPTIONS[0]);
  const [settings, setSettings] = useState<BeAuditTable | null>(null);
  const [stopping, setStopping] = useState<BeAuditTable | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const turnOn = useCreateAuditChangeRequest();
  const pendingByTable = useMemo(() => new Map(pendingRequests.map((r) => [r.tableName, r])), [pendingRequests]);

  const visible = useMemo(() => {
    const needle = search.trim().toLowerCase();
    return tables
      .filter((t) => (!status || t.status === status) && (!needle || t.tableName.toLowerCase().includes(needle)))
      .sort((a, b) => compareTables(sort, a, b));
  }, [tables, search, status, sort]);

  // Every table is loaded at once, so paging is over the filtered list. A list that
  // got shorter (a filter, a refetch) never leaves the page past its end.
  const lastPage = Math.max(0, Math.ceil(visible.length / rowsPerPage) - 1);
  const currentPage = Math.min(page, lastPage);
  const pageRows = useMemo(
    () => visible.slice(currentPage * rowsPerPage, (currentPage + 1) * rowsPerPage),
    [visible, currentPage, rowsPerPage],
  );

  const counts = useMemo(() => {
    const result: Record<BeAuditTableStatus, number> = { AUDITED: 0, NOT_AUDITED: 0, UNREGISTERED: 0 };
    for (const t of tables) result[t.status] += 1;
    return result;
  }, [tables]);

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Typography variant="body2" color="text.secondary">
        {counts.AUDITED} audited, {counts.NOT_AUDITED} stopped, {counts.UNREGISTERED} not audited. Only updates and deletes are
        logged, from the moment a table is turned on.
      </Typography>
      {notice && (
        <Alert severity="success" onClose={() => setNotice(null)}>
          {notice}
        </Alert>
      )}
      {turnOn.isError && <Alert severity="error">{turnOn.error.message}</Alert>}
      {isError && <Alert severity="error">Could not load the tables.</Alert>}
      <Box sx={{ display: "flex", gap: 1.5, flexWrap: "wrap" }}>
        <TextField size="small" label="Search tables" sx={{ width: 260 }} value={search} onChange={(e) => {
            setSearch(e.target.value);
            setPage(0);
          }}
        />
        <FormControl size="small" sx={{ width: 180 }}>
          <InputLabel id="audit-status-label" shrink>
            Status
          </InputLabel>
          <Select
            labelId="audit-status-label"
            label="Status"
            displayEmpty
            notched
            value={status}
            onChange={(e) => {
              setStatus(e.target.value as "" | BeAuditTableStatus);
              setPage(0);
            }}
          >
            <MenuItem value="">All</MenuItem>
            <MenuItem value="AUDITED">Audited</MenuItem>
            <MenuItem value="NOT_AUDITED">Stopped</MenuItem>
            <MenuItem value="UNREGISTERED">Not audited</MenuItem>
          </Select>
        </FormControl>
        <FormControl size="small" sx={{ width: 180 }}>
          <InputLabel id="audit-sort-label" shrink>
            Sort by
          </InputLabel>
          <Select
            labelId="audit-sort-label"
            label="Sort by"
            displayEmpty
            notched
            value={sort}
            onChange={(e) => {
              setSort(e.target.value as TableSort);
              setPage(0);
            }}
          >
            <MenuItem value="newest">Newest first</MenuItem>
            <MenuItem value="oldest">Oldest first</MenuItem>
            <MenuItem value="name">Name A–Z</MenuItem>
          </Select>
        </FormControl>
      </Box>

      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
        <TableContainer>
          <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
            <TableHead>
              <TableRow sx={{ bgcolor: "action.hover" }}>
                <TableCell>Table</TableCell>
                <TableCell>Status</TableCell>
                <TableCell>What is logged</TableCell>
                <TableCell>Set up</TableCell>
                <TableCell align="right">Actions</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {isLoading ? (
                Array.from({ length: rowsPerPage }).map((_, index) => (
                  <TableRow key={index}>
                    <TableCell colSpan={5}>
                      <Skeleton variant="text" />
                    </TableCell>
                  </TableRow>
                ))
              ) : visible.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={5}>
                    <Typography variant="body2" color="text.secondary" sx={{ py: 1 }}>
                      No table matches.
                    </Typography>
                  </TableCell>
                </TableRow>
              ) : (
                pageRows.map((table) => (
                  <TableRow key={table.tableName}>
                    <TableCell>{table.tableName}</TableCell>
                    <TableCell>
                      <Chip size="small" variant="outlined" color={STATUS_COLOR[table.status]} label={STATUS_LABEL[table.status]} />{" "}
                      {pendingByTable.has(table.tableName) && (
                        <Tooltip title="A request for this table is waiting for another admin to approve it. See the Requests tab.">
                          <Chip size="small" color="warning" variant="outlined" label="Waiting for approval" />
                        </Tooltip>
                      )}{" "}
                      {table.status === "AUDITED" && !table.triggerPresent && (
                        <Tooltip title="The audit trigger is missing or disabled, so changes are not being recorded. The weekly upkeep puts it back.">
                          <Chip size="small" color="error" variant="outlined" label="Trigger missing" />
                        </Tooltip>
                      )}
                    </TableCell>
                    <TableCell sx={{ maxWidth: 360 }}>
                      {table.status === "AUDITED" && (
                        <Box sx={{ display: "flex", gap: 0.5, flexWrap: "wrap" }}>
                          {table.excludedColumns.length === 0 && table.maskedColumns.length === 0 && (
                            <Chip size="small" variant="outlined" label="all columns" />
                          )}
                          <CountChip label="left out" names={table.excludedColumns} />
                          <CountChip label="hidden" names={table.maskedColumns} />
                        </Box>
                      )}
                      {table.status === "NOT_AUDITED" && (
                        <Typography variant="body2" color="text.secondary" sx={{ overflowWrap: "anywhere" }}>
                          Stopped: {table.reason}
                        </Typography>
                      )}
                    </TableCell>
                    <TableCell sx={{ whiteSpace: "nowrap" }}>
                      {table.registeredOn ? (
                        formatBackendTimestampForDisplay(table.registeredOn, { dateStyle: "medium" }) ?? table.registeredOn
                      ) : (
                        <Typography variant="body2" color="text.disabled">
                          —
                        </Typography>
                      )}
                    </TableCell>
                    <TableCell align="right" sx={{ whiteSpace: "nowrap" }}>
                      {(() => {
                        const waiting = pendingByTable.has(table.tableName);
                        return (
                          <>
                            {table.status === "UNREGISTERED" && (
                              <AuditIconAction
                                label="Request to start"
                                icon={<Plus size={16} />}
                                disabled={waiting}
                                onClick={() => setSettings(table)}
                              />
                            )}
                            {table.status === "AUDITED" && (
                              <>
                                <AuditIconAction
                                  label="Request edit"
                                  icon={<Pencil size={16} />}
                                  disabled={waiting}
                                  onClick={() => setSettings(table)}
                                />
                                <AuditIconAction
                                  label="Request stop"
                                  color="error"
                                  icon={<Square size={16} />}
                                  disabled={waiting}
                                  onClick={() => setStopping(table)}
                                />
                              </>
                            )}
                            {table.status === "NOT_AUDITED" && (
                              <AuditIconAction
                                label="Request to turn on"
                                icon={<Play size={16} />}
                                disabled={waiting || turnOn.isPending}
                                onClick={() =>
                                  turnOn.mutate(
                                    { tableName: table.tableName, action: "RESUME" },
                                    {
                                      onSuccess: () =>
                                        setNotice(
                                          `Your request to turn auditing back on for ${table.tableName} was sent. Another admin has to approve it before anything changes.`,
                                        ),
                                    },
                                  )
                                }
                              />
                            )}
                          </>
                        );
                      })()}
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </TableContainer>
        {!isLoading && visible.length > 0 && (
          <TablePagination
            component="div"
            count={visible.length}
            page={currentPage}
            onPageChange={(_, nextPage) => setPage(nextPage)}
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

      {settings && <AuditTableSettingsDialog table={settings} onClose={() => setSettings(null)} onRequested={setNotice} />}
      {stopping && <StopAuditingDialog table={stopping} onClose={() => setStopping(null)} onRequested={setNotice} />}
    </Box>
  );
}
