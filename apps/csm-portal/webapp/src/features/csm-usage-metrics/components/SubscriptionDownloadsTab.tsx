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

// "License Download Summary" tab of Usage & Metrics: which projects have had their
// subscription (licence) file generated, and when. entity-service keeps one
// timestamp per project (the last generation), not who downloaded or each
// download, so this lists projects with that date rather than a per-user log.
import { useEffect, useState, type ChangeEvent, type JSX } from "react";
import {
  AdapterDateFns,
  Alert,
  Box,
  Button,
  Checkbox,
  Chip,
  DatePickers,
  FormControl,
  InputLabel,
  ListItemText,
  MenuItem,
  Select,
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
import { BE_MAX_PAGE_LIMIT } from "@constants/apiConstants";
import { formatDateOnly, parseDateOnly } from "@utils/dateTime";
import { usePostApi } from "@features/csm-usage-metrics/api/useUsageMetricsApi";
import { formatDownloadedOn } from "@features/csm-usage-metrics/utils/formatters";

const { DesktopDatePicker: DatePicker, LocalizationProvider } = DatePickers;

const URL = "/usage-metrics/license-downloads/search";
const ROWS_PER_PAGE_OPTIONS = [10, 20, BE_MAX_PAGE_LIMIT];

// The filters compare UTC days, and a download cannot be in the future. Returned as a
// local-midnight Date (see `parseDateOnly`) so the picker shows the same calendar day.
function todayUTCDateOnly(): Date {
  const now = new Date();
  return new Date(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
}

export interface LicenseDownloadItem {
  id: string;
  name: string;
  key: string;
  downloadedOn: string | null;
}

interface LicenseDownloadsResponse {
  projects: LicenseDownloadItem[];
  totalRecords: number;
}

// "downloaded" = the subscription file has been generated; "notDownloaded" = it has not.
type DownloadStatus = "downloaded" | "notDownloaded";

const STATUS_OPTIONS: { value: DownloadStatus; label: string }[] = [
  { value: "downloaded", label: "Downloaded" },
  { value: "notDownloaded", label: "Not Downloaded" },
];

export function SubscriptionDownloadsTab(): JSX.Element {
  const { data, loading, error, postApiData } = usePostApi<LicenseDownloadsResponse>();
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  const [statuses, setStatuses] = useState<DownloadStatus[]>(["downloaded"]);
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(20);

  // A date window only matches projects that have a download date, so it implies "downloaded".
  const windowed = from !== "" || to !== "";
  // What is actually requested; `statuses` is kept so clearing the dates restores the choice.
  const effectiveStatuses: DownloadStatus[] = windowed ? ["downloaded"] : statuses;
  // Both ticked, or none ticked, means no filter; exactly one narrows the list.
  const downloadedFilter = effectiveStatuses.length === 1 ? effectiveStatuses[0] === "downloaded" : undefined;
  const today = todayUTCDateOnly();
  const fromDate = from ? parseDateOnly(from) : null;
  const toDate = to ? parseDateOnly(to) : null;

  useEffect(() => {
    const t = setTimeout(() => {
      setQuery(search.trim());
      setPage(0);
    }, 300);
    return () => clearTimeout(t);
  }, [search]);

  useEffect(() => {
    void postApiData(
      {
        filters: {
          searchQuery: query,
          ...(downloadedFilter !== undefined ? { downloaded: downloadedFilter } : {}),
          ...(from ? { from } : {}),
          ...(to ? { to } : {}),
        },
        pagination: { limit: rowsPerPage, offset: page * rowsPerPage },
      },
      URL,
    );
  }, [postApiData, query, downloadedFilter, from, to, page, rowsPerPage]);

  const total = data?.totalRecords ?? 0;
  const rows = data?.projects ?? [];
  const invalidRange = from !== "" && to !== "" && from > to;

  return (
    <Box>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
        All projects, with whether their subscription file has been downloaded and when.
      </Typography>
      <Box sx={{ display: "flex", gap: 2, flexWrap: "wrap", mb: 2, alignItems: "flex-end" }}>
        <TextField
          size="small"
          label="Search projects"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          sx={{ width: 280 }}
        />
        <FormControl size="small" sx={{ minWidth: 220 }}>
          <InputLabel id="download-status-label">Download Status</InputLabel>
          <Select
            multiple
            labelId="download-status-label"
            label="Download Status"
            value={effectiveStatuses}
            renderValue={(selected) =>
              STATUS_OPTIONS.filter((o) => selected.includes(o.value))
                .map((o) => o.label)
                .join(", ")
            }
            onChange={(event) => {
              // A date window overrides the choice; keep the saved one untouched meanwhile.
              if (windowed) return;
              const next = event.target.value;
              setStatuses((typeof next === "string" ? next.split(",") : next) as DownloadStatus[]);
              setPage(0);
            }}
          >
            {STATUS_OPTIONS.map((o) => (
              // A date window fixes the status to Downloaded (only those have a date), so
              // neither option can change until the dates are cleared.
              <MenuItem key={o.value} value={o.value} disabled={windowed}>
                <Checkbox size="small" checked={effectiveStatuses.includes(o.value)} />
                <ListItemText primary={o.label} />
              </MenuItem>
            ))}
          </Select>
        </FormControl>
        <Box>
          <Typography variant="caption" color="text.secondary" sx={{ mb: 0.75, display: "block" }}>
            Downloaded date (UTC)
          </Typography>
          <LocalizationProvider dateAdapter={AdapterDateFns}>
            <Box sx={{ display: "flex", gap: 2 }}>
              <DatePicker
                label="From"
                value={fromDate}
                maxDate={toDate && toDate < today ? toDate : today}
                onChange={(next) => {
                  if (next === null) {
                    setFrom("");
                    setPage(0);
                    return;
                  }
                  // A typed date past the bound is refused: maxDate only constrains the calendar.
                  if (!(next instanceof Date) || Number.isNaN(next.getTime()) || next > today) return;
                  setFrom(formatDateOnly(next));
                  setPage(0);
                }}
                slotProps={{ textField: { size: "small", sx: { width: 210 } }, field: { clearable: true } }}
              />
              <DatePicker
                label="To"
                value={toDate}
                minDate={fromDate ?? undefined}
                maxDate={today}
                onChange={(next) => {
                  if (next === null) {
                    setTo("");
                    setPage(0);
                    return;
                  }
                  if (!(next instanceof Date) || Number.isNaN(next.getTime()) || next > today) return;
                  setTo(formatDateOnly(next));
                  setPage(0);
                }}
                slotProps={{ textField: { size: "small", sx: { width: 210 } }, field: { clearable: true } }}
              />
            </Box>
          </LocalizationProvider>
        </Box>
        {(from || to) && (
          <Button
            size="small"
            onClick={() => {
              setFrom("");
              setTo("");
              setPage(0);
            }}
          >
            Clear dates
          </Button>
        )}
      </Box>

      {invalidRange && <Alert severity="warning" sx={{ mb: 2 }}>"From" must not be after "to".</Alert>}
      {error && <Alert severity="error" sx={{ mb: 2 }}>{error.message}</Alert>}

      <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
      <TableContainer>
      <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
        <TableHead>
          <TableRow sx={{ bgcolor: "action.hover" }}>
            <TableCell>Project name</TableCell>
            <TableCell>Key</TableCell>
            <TableCell>Download Status</TableCell>
            <TableCell>Downloaded Date & Time (UTC)</TableCell>
          </TableRow>
        </TableHead>
        <TableBody>
          {rows.map((p) => (
            <TableRow key={p.id}>
              <TableCell sx={{ maxWidth: 360 }}>
                <Tooltip title={p.name}>
                  <Typography variant="body2" noWrap>
                    {p.name}
                  </Typography>
                </Tooltip>
              </TableCell>
              <TableCell>{p.key}</TableCell>
              <TableCell>
                <Chip
                  size="small"
                  label={p.downloadedOn ? "Downloaded" : "Not Downloaded"}
                  color={p.downloadedOn ? "success" : "warning"}
                  variant="outlined"
                />
              </TableCell>
              <TableCell>{p.downloadedOn ? formatDownloadedOn(p.downloadedOn) : "—"}</TableCell>
            </TableRow>
          ))}
          {!loading && rows.length === 0 && (
            <TableRow>
              <TableCell colSpan={4}>
                <Typography color="text.secondary">No projects found.</Typography>
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
      </TableContainer>

      <TablePagination
        component="div"
        count={total}
        page={page}
        onPageChange={(_, newPage) => setPage(newPage)}
        rowsPerPage={rowsPerPage}
        onRowsPerPageChange={(event: ChangeEvent<HTMLInputElement>) => {
          setRowsPerPage(parseInt(event.target.value, 10));
          setPage(0);
        }}
        rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
        showFirstButton
        showLastButton
        // No paging while a request is pending: the count belongs to the previous filter.
        slotProps={{
          actions: {
            firstButton: { disabled: loading || page === 0 },
            previousButton: { disabled: loading || page === 0 },
            nextButton: { disabled: loading || (page + 1) * rowsPerPage >= total },
            lastButton: { disabled: loading || (page + 1) * rowsPerPage >= total },
          },
        }}
      />
      </Box>
    </Box>
  );
}
