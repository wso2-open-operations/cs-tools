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

// "Subscription downloads" tab of Usage & Metrics: which projects have had their
// subscription (licence) file generated, and when. entity-service keeps one
// timestamp per project (the last generation), not who downloaded or each
// download, so this lists projects with that date rather than a per-user log.
import { useEffect, useState, type JSX } from "react";
import {
  Alert,
  Box,
  Button,
  Chip,
  CircularProgress,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
  TextField,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { usePostApi } from "@features/csm-usage-metrics/api/useUsageMetricsApi";
import { formatDownloadedOn } from "@features/csm-usage-metrics/utils/formatters";

const URL = "/usage-metrics/license-downloads/search";
const PAGE_SIZE = 25;

// The filters compare UTC days, and a download cannot be in the future.
function todayUTC(): string {
  return new Date().toISOString().slice(0, 10);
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

type Status = "all" | "downloaded" | "not_downloaded";

const STATUS_CHIPS: { value: Status; label: string }[] = [
  { value: "all", label: "All" },
  { value: "downloaded", label: "Downloaded" },
  { value: "not_downloaded", label: "Not downloaded" },
];

export function SubscriptionDownloadsTab(): JSX.Element {
  const { data, loading, error, postApiData } = usePostApi<LicenseDownloadsResponse>();
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  const [status, setStatus] = useState<Status>("all");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [page, setPage] = useState(0);

  // A date window only matches projects that have a download date, so it implies "downloaded".
  const windowed = from !== "" || to !== "";
  // The chip that matches what is actually requested; `status` is kept so clearing the dates restores it.
  const effectiveStatus: Status = windowed ? "downloaded" : status;
  const today = todayUTC();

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
          ...(windowed ? { downloaded: true } : status !== "all" ? { downloaded: status === "downloaded" } : {}),
          ...(from ? { from } : {}),
          ...(to ? { to } : {}),
        },
        pagination: { limit: PAGE_SIZE, offset: page * PAGE_SIZE },
      },
      URL,
    );
  }, [postApiData, query, status, from, to, windowed, page]);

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
        <Box sx={{ display: "flex", gap: 1 }} role="group" aria-label="Download status">
          {STATUS_CHIPS.map((c) => (
            <Chip
              key={c.value}
              label={c.label}
              size="small"
              clickable
              // "Not downloaded" has no date, so it cannot sit inside a date window.
              disabled={windowed && c.value === "not_downloaded"}
              color={effectiveStatus === c.value ? "primary" : "default"}
              variant={effectiveStatus === c.value ? "filled" : "outlined"}
              onClick={() => {
                setStatus(c.value);
                setPage(0);
              }}
            />
          ))}
        </Box>
        <TextField
          size="small"
          type="date"
          label="Downloaded from (UTC)"
          value={from}
          onChange={(e) => {
            // The picker's max is not enforced for typed or programmatic values.
            const v = e.target.value;
            setFrom(v > today ? today : v);
            setPage(0);
          }}
          slotProps={{ inputLabel: { shrink: true }, htmlInput: { max: to && to < today ? to : today } }}
        />
        <TextField
          size="small"
          type="date"
          label="Downloaded to (UTC)"
          value={to}
          onChange={(e) => {
            const v = e.target.value;
            setTo(v > today ? today : v);
            setPage(0);
          }}
          slotProps={{ inputLabel: { shrink: true }, htmlInput: { min: from || undefined, max: today } }}
        />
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

      <Table size="small">
        <TableHead>
          <TableRow>
            <TableCell>Project name</TableCell>
            <TableCell>Key</TableCell>
            <TableCell>Status</TableCell>
            <TableCell>Downloaded on (UTC)</TableCell>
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
                  label={p.downloadedOn ? "Downloaded" : "Not downloaded"}
                  color={p.downloadedOn ? "success" : "default"}
                  variant={p.downloadedOn ? "filled" : "outlined"}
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

      <Box sx={{ display: "flex", alignItems: "center", gap: 2, mt: 2 }}>
        {loading && <CircularProgress size={16} />}
        <Typography variant="body2" color="text.secondary">
          {total === 0 ? "0 projects" : `${page * PAGE_SIZE + 1}–${Math.min((page + 1) * PAGE_SIZE, total)} of ${total}`}
        </Typography>
        <Button size="small" disabled={page === 0 || loading} onClick={() => setPage((p) => p - 1)}>
          Previous
        </Button>
        <Button size="small" disabled={(page + 1) * PAGE_SIZE >= total || loading} onClick={() => setPage((p) => p + 1)}>
          Next
        </Button>
      </Box>
    </Box>
  );
}
