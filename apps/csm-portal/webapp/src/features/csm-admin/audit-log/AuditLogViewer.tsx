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
  AdapterDateFns,
  Autocomplete,
  Box,
  Button,
  Chip,
  DatePickers,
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
import { Eye } from "@wso2/oxygen-ui-icons-react";
import { useMemo, useState, type ChangeEvent, type JSX, type KeyboardEvent } from "react";
import { useSearchParams } from "react-router";
import type { BeAuditLogEntry } from "@api/backend/types";
import { formatBackendTimestampForDisplay, formatDateOnly, parseDateOnly } from "@utils/dateTime";
import AuditEntryDialog from "@features/csm-admin/audit-log/AuditEntryDialog";
import {
  auditFiltersFromParams,
  auditFiltersToParams,
  auditWindowProblem,
  buildAuditSearchRequest,
  defaultAuditFilters,
  describeAuditValue,
  isWholeRowDelete,
  truncateAuditText,
  type AuditActionFilter,
  type AuditFilterState,
} from "@features/csm-admin/audit-log/auditLogFormat";
import { useGetAuditTableColumns, useSearchAuditLog } from "@features/csm-admin/audit-log/useAuditLog";
import AuditIconAction from "@features/csm-admin/audit-log/AuditIconAction";
import { auditShareUrl, useCopyLink } from "@features/csm-admin/audit-log/useCopyLink";

const { DesktopDatePicker: DatePicker, LocalizationProvider } = DatePickers;

const PAGE_SIZES = [25, 50, 100];

/** The filters an address carries, as the address would spell them: two addresses with the same key search the same thing. */
function filtersKeyOf(params: URLSearchParams): string {
  return auditFiltersToParams(auditFiltersFromParams(params)).toString();
}

/** Today's UTC calendar date, as a local-midnight Date (see `parseDateOnly`): nothing
 * is logged in the future, so it is the upper bound of both dates. */
function todayUTCDateOnly(): Date {
  const now = new Date();
  return new Date(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
}

interface AuditLogViewerProps {
  /** Table names for the Table filter's suggestions. */
  tableNames: string[];
}

function ValueCell({ value }: { value: unknown }): JSX.Element {
  const { kind, text } = describeAuditValue(value);
  if (kind === "empty") {
    return (
      <Typography variant="body2" color="text.disabled">
        —
      </Typography>
    );
  }
  if (kind === "hidden") {
    return <Chip size="small" variant="outlined" label="hidden" />;
  }
  return (
    <Tooltip title={text.length > 80 ? truncateAuditText(text, 600) : ""} placement="top-start">
      <Typography variant="body2" sx={{ maxWidth: 240, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
        {text}
      </Typography>
    </Tooltip>
  );
}

/**
 * The audit log, newest first, with filters (table, record, field, action, who,
 * period). The filters are applied with Search, not on every keystroke, so a
 * half-typed record id never runs a query. Pages are cursor-based: the log is
 * large and keeps growing, so "Older" starts after the last row shown and a
 * page never repeats or skips a row, and there is no total to count.
 */
export default function AuditLogViewer({ tableNames }: AuditLogViewerProps): JSX.Element {
  // The searched filters live in the address too, so the page can be shared as a link;
  // `entry` is the row to open once it is on the page.
  const [params, setParams] = useSearchParams();
  const [draft, setDraft] = useState<AuditFilterState>(() => auditFiltersFromParams(params));
  const [applied, setApplied] = useState<AuditFilterState>(draft);
  const [pageSize, setPageSize] = useState(PAGE_SIZES[0]);
  // The cursor that opens each page; the first page has none.
  const [cursors, setCursors] = useState<string[]>([""]);
  const [selected, setSelected] = useState<BeAuditLogEntry | null>(null);

  // A link opened while this page is showing changes the address without remounting it, so
  // the filters follow the address. The filter part of the address is compared, not `entry`,
  // and Search and Reset record theirs, so only an address someone else set gets here.
  const filtersKey = filtersKeyOf(params);
  const [seenKey, setSeenKey] = useState(filtersKey);
  if (filtersKey !== seenKey) {
    const fromAddress = auditFiltersFromParams(params);
    setSeenKey(filtersKey);
    setDraft(fromAddress);
    setApplied(fromAddress);
    setCursors([""]);
    setSelected(null);
  }
  const filtersLink = useCopyLink();
  const linkedEntryId = params.get("entry");

  const page = cursors.length - 1;

  // Once the table typed is one the schema has, its columns are offered as the field.
  const knownTable = tableNames.includes(draft.tableName.trim()) ? draft.tableName.trim() : null;
  const columns = useGetAuditTableColumns(knownTable);
  const fieldOptions = useMemo(
    // A whole-row delete is logged as `__row__`. Binary columns are never logged.
    () => (knownTable ? ["__row__", ...(columns.data ?? []).filter((c) => !c.isBinary).map((c) => c.columnName)] : []),
    [knownTable, columns.data],
  );
  const query = useSearchAuditLog(buildAuditSearchRequest(applied, pageSize, cursors[page]));

  // Recomputed every render (not memoized): a `useMemo(..., [])` would freeze
  // "today" at the mount date for a session left open across a UTC midnight.
  const today = todayUTCDateOnly();
  const draftFrom = parseDateOnly(draft.fromDate);
  const draftTo = parseDateOnly(draft.toDate);
  const fromMaxDate = draftTo && draftTo < today ? draftTo : today;
  const windowProblem = auditWindowProblem(draft.fromDate, draft.toDate);

  const change = <K extends keyof AuditFilterState>(key: K, value: AuditFilterState[K]): void =>
    setDraft((current) => ({ ...current, [key]: value }));

  const search = (next: AuditFilterState = draft): void => {
    if (auditWindowProblem(next.fromDate, next.toDate)) return;
    // The same filters on the first page are the same request, so state alone changes
    // nothing and nothing would be fetched: Search then reads the log again.
    const sameRequest =
      page === 0 &&
      JSON.stringify(buildAuditSearchRequest(next, pageSize, "")) ===
        JSON.stringify(buildAuditSearchRequest(applied, pageSize, ""));
    setApplied(next);
    setCursors([""]);
    setSeenKey(filtersKeyOf(auditFiltersToParams(next)));
    setParams(auditFiltersToParams(next), { replace: true });
    if (sameRequest) void query.refetch();
  };

  // The link is for what is in the form, so it is searched first and the two agree.
  const copyLink = (): void => {
    search();
    void filtersLink.copy(auditShareUrl(auditFiltersToParams(draft)));
  };

  const reset = (): void => {
    const fresh = defaultAuditFilters();
    setDraft(fresh);
    setApplied(fresh);
    setCursors([""]);
    setSeenKey(filtersKeyOf(new URLSearchParams()));
    setParams(new URLSearchParams(), { replace: true });
  };

  const closeEntry = (): void => {
    setSelected(null);
    if (linkedEntryId) {
      const next = new URLSearchParams(params);
      next.delete("entry");
      setParams(next, { replace: true });
    }
  };

  const searchOnEnter = (event: KeyboardEvent): void => {
    if (event.key !== "Enter") return;
    // Enter on a highlighted suggestion picks it (the input names it in aria-activedescendant);
    // it is not also a request to search.
    if ((event.target as HTMLElement).getAttribute?.("aria-activedescendant")) return;
    search();
  };

  const entries = query.data?.entries ?? [];
  const nextCursor = query.data?.nextCursor ?? "";
  // A link names a row to open: shown once it is among the results.
  const linkedEntry = linkedEntryId ? entries.find((e) => e.id === linkedEntryId) ?? null : null;
  const shown = selected ?? linkedEntry;

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Box
        sx={{ display: "flex", flexWrap: "wrap", gap: 1.5, alignItems: "flex-start" }}
        onKeyDown={searchOnEnter}
      >
        <Autocomplete
          freeSolo
          size="small"
          sx={{ width: 220 }}
          options={tableNames}
          inputValue={draft.tableName}
          onInputChange={(_, value) => change("tableName", value)}
          renderInput={(params) => <TextField {...params} label="Table" />}
        />
        <TextField
          size="small"
          label="Record id"
          sx={{ width: 220 }}
          value={draft.recordId}
          onChange={(event) => change("recordId", event.target.value)}
        />
        <Autocomplete
          freeSolo
          size="small"
          sx={{ width: 200 }}
          options={fieldOptions}
          loading={columns.isLoading}
          inputValue={draft.fieldName}
          onInputChange={(_, value) => change("fieldName", value)}
          renderInput={(params) => (
            <TextField {...params} label="Field" />
          )}
        />
        <FormControl size="small" sx={{ width: 140 }}>
          <InputLabel id="audit-action-label" shrink>
            Action
          </InputLabel>
          <Select
            labelId="audit-action-label"
            label="Action"
            displayEmpty
            notched
            value={draft.action}
            // A choice from a list is not typed, so it is searched at once instead of waiting for Search.
            onChange={(event) => {
              const next = { ...draft, action: event.target.value as AuditActionFilter };
              setDraft(next);
              search(next);
            }}
          >
            <MenuItem value="">All</MenuItem>
            <MenuItem value="UPDATE">Update</MenuItem>
            <MenuItem value="DELETE">Delete</MenuItem>
          </Select>
        </FormControl>
        <TextField
          size="small"
          label="Changed by"
          sx={{ width: 240 }}
          value={draft.createdBy}
          onChange={(event) => change("createdBy", event.target.value)}
        />
        <LocalizationProvider dateAdapter={AdapterDateFns}>
          <DatePicker
            label="From (UTC)"
            value={draftFrom}
            maxDate={fromMaxDate}
            onChange={(next) => {
              if (!(next instanceof Date) || Number.isNaN(next.getTime())) return;
              // A date typed past the bound is refused here too: the picker's own
              // maxDate only constrains its calendar.
              if (next > fromMaxDate) return;
              change("fromDate", formatDateOnly(next));
            }}
            slotProps={{ textField: { size: "small", sx: { width: 170 } } }}
          />
          <DatePicker
            label="To (UTC)"
            value={draftTo}
            minDate={draftFrom ?? undefined}
            maxDate={today}
            onChange={(next) => {
              if (!(next instanceof Date) || Number.isNaN(next.getTime())) return;
              if (next > today) return;
              change("toDate", formatDateOnly(next));
            }}
            slotProps={{ textField: { size: "small", sx: { width: 170 } } }}
          />
        </LocalizationProvider>
        <Button variant="contained" onClick={() => search()} disabled={windowProblem !== null} sx={{ mt: 0.25 }}>
          Search
        </Button>
        <Button color="inherit" onClick={reset} sx={{ mt: 0.25 }}>
          Reset
        </Button>
        <Button color="inherit" onClick={copyLink} disabled={windowProblem !== null} sx={{ mt: 0.25 }}>
          {filtersLink.state === "copied" ? "Link copied" : "Copy link"}
        </Button>
      </Box>
      {windowProblem && <Alert severity="warning">{windowProblem}</Alert>}
      {filtersLink.state === "failed" && <Alert severity="error">The link could not be copied. Copy it from the address bar instead.</Alert>}
      {linkedEntryId && !selected && !linkedEntry && !query.isFetching && !query.isError && (
        <Alert severity="info">
          The change in this link is not in these results. It may be older than the period shown, or already deleted at the end of the retention period.
        </Alert>
      )}

      {query.isError && <Alert severity="error">Could not load the audit log. {query.error.message}</Alert>}

      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
        <TableContainer>
          <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
            <TableHead>
              <TableRow sx={{ bgcolor: "action.hover" }}>
                <TableCell>When</TableCell>
                <TableCell>Table</TableCell>
                <TableCell>Record</TableCell>
                <TableCell>Field</TableCell>
                <TableCell>Action</TableCell>
                <TableCell>Before</TableCell>
                <TableCell>After</TableCell>
                <TableCell>Changed by</TableCell>
                <TableCell align="right">Actions</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {query.isLoading ? (
                Array.from({ length: pageSize }).map((_, index) => (
                  <TableRow key={index}>
                    <TableCell colSpan={9}>
                      <Skeleton variant="text" />
                    </TableCell>
                  </TableRow>
                ))
              ) : entries.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={9}>
                    <Typography variant="body2" color="text.secondary" sx={{ py: 1 }}>
                      Nothing was changed in this period with these filters. Only updates and deletes of audited tables are
                      logged, and only from the moment a table was set up.
                    </Typography>
                  </TableCell>
                </TableRow>
              ) : (
                entries.map((entry) => {
                  const wholeRow = isWholeRowDelete(entry);
                  return (
                    <TableRow key={entry.id} hover sx={{ cursor: "pointer" }} onClick={() => setSelected(entry)}>
                      <TableCell sx={{ whiteSpace: "nowrap" }}>
                        {formatBackendTimestampForDisplay(entry.createdOn, {
                          dateStyle: "medium",
                          timeStyle: "medium",
                        }) ?? entry.createdOn}
                      </TableCell>
                      <TableCell>{entry.tableName}</TableCell>
                      <TableCell sx={{ maxWidth: 200, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                        {entry.recordId}
                      </TableCell>
                      <TableCell>{wholeRow ? <em>whole row</em> : entry.fieldName}</TableCell>
                      <TableCell>
                        <Chip
                          size="small"
                          variant="outlined"
                          label={entry.action}
                          color={entry.action === "DELETE" ? "error" : "default"}
                        />
                      </TableCell>
                      <TableCell>
                        {wholeRow ? (
                          <Typography variant="body2" color="primary">
                            View the deleted row
                          </Typography>
                        ) : (
                          <ValueCell value={entry.oldValue} />
                        )}
                      </TableCell>
                      <TableCell>{wholeRow ? <ValueCell value={null} /> : <ValueCell value={entry.newValue} />}</TableCell>
                      <TableCell sx={{ maxWidth: 240, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                        <Tooltip title={entry.createdBy}>
                          <span>{entry.createdBy}</span>
                        </Tooltip>
                      </TableCell>
                      <TableCell align="right">
                        {/* The row also opens on a click, for a pointer; this is the way in from the keyboard. */}
                        <AuditIconAction
                          label="View"
                          ariaLabel={`View the change to ${wholeRow ? "the whole row" : entry.fieldName} of ${entry.tableName} record ${entry.recordId}`}
                          icon={<Eye size={16} />}
                          color="primary"
                          onClick={() => setSelected(entry)}
                        />
                      </TableCell>
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </TableContainer>
        <TablePagination
          component="div"
          // The log has no total, so only the rows on this page are counted; Next is
          // on while the server gave a cursor.
          count={-1}
          page={page}
          onPageChange={(_, next) => {
            if (next === 0) setCursors([""]);
            else if (next > page) setCursors((current) => [...current, nextCursor]);
            else setCursors((current) => current.slice(0, next + 1));
          }}
          rowsPerPage={pageSize}
          onRowsPerPageChange={(event: ChangeEvent<HTMLInputElement>) => {
            setPageSize(parseInt(event.target.value, 10));
            setCursors([""]);
          }}
          rowsPerPageOptions={PAGE_SIZES}
          labelDisplayedRows={() =>
            entries.length === 0 ? "0" : `${page * pageSize + 1}\u2013${page * pageSize + entries.length}`
          }
          slotProps={{ actions: { nextButton: { disabled: nextCursor === "" || query.isFetching } } }}
          showFirstButton
        />
      </Box>

      {shown && <AuditEntryDialog entry={shown} onClose={closeEntry} />}
    </Box>
  );
}
