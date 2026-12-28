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
  Alert,
  Box,
  Button,
  Card,
  Chip,
  LinearProgress,
  MenuItem,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TablePagination,
  TableRow,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from "@wso2/oxygen-ui";
import { RefreshCw } from "@wso2/oxygen-ui-icons-react";
import { useState, type JSX } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { WSO2_CLOUD_QUERY_KEY } from "@features/csm-wso2-cloud/api/queryKeys";
import { useGetAICredits, useGetAICreditStats } from "@features/csm-wso2-cloud/api/useGetAICredits";
import { useGetCloudOrganization } from "@features/csm-wso2-cloud/api/useGetCloudOrganization";
import { useGetCloudRegions } from "@features/csm-wso2-cloud/api/useGetCloudRegions";
import RaiseCreditLimitDialog from "@features/csm-wso2-cloud/components/RaiseCreditLimitDialog";
import {
  creditsToUsd,
  formatCredits,
  percentUsed,
  usageBand,
  type UsageBand,
} from "@features/csm-wso2-cloud/utils/aiCredits";
import { errorStatus } from "@features/csm-wso2-cloud/utils/errorStatus";
import { formatDate } from "@features/csm-wso2-cloud/utils/format";
import {
  CLOUD_REGION_LABELS,
  type AICreditOverride,
  type AICreditPeriod,
  type AICreditUsage,
  type CloudRegion,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

const PAGE_SIZE = 25;

const BAND_COLOR: Record<UsageBand, "success" | "warning" | "error"> = { ok: "success", high: "warning", usedUp: "error" };

/**
 * The console agent's AI credit usage per organisation: what WSO2 Cloud spends
 * on model calls for each org this month (or last), against its monthly
 * allowance, with a request to raise an allowance. One credit is USD 0.001 of
 * model cost. Billing totals the usage every 5 minutes; every read is written
 * to its audit log, so the page reads once and has a Refresh button rather
 * than reading again on its own.
 */
export default function CloudAICreditsPage(): JSX.Element {
  const regions = useGetCloudRegions();
  const queryClient = useQueryClient();
  const [regionChoice, setRegionChoice] = useState<CloudRegion>();
  const [period, setPeriod] = useState<AICreditPeriod>("current");
  const [page, setPage] = useState(0);
  const [raising, setRaising] = useState<AICreditUsage | null>(null);

  const available = regions.data ?? [];
  const region = regionChoice ?? (available.length === 1 ? available[0] : undefined);
  // With no regions WSO2 Cloud is not connected: the reads say so.
  const ready = regions.isSuccess && (available.length === 0 || !!region);
  const stats = useGetAICreditStats({ region, period }, ready);
  const list = useGetAICredits({ region, period, limit: PAGE_SIZE, offset: page * PAGE_SIZE }, ready);

  // A refresh can leave fewer organizations than the page shown: go to the last page there is. Not on rows kept from
  // the previous list, whose total may be another region's or month's.
  const lastPage = Math.max(0, Math.ceil((list.data?.total ?? 0) / PAGE_SIZE) - 1);
  if (list.data && !list.isPlaceholderData && page > lastPage) setPage(lastPage);

  const failure = list.error ?? stats.error;
  const status = errorStatus(failure);
  const rows = list.data?.organizations ?? [];
  // The override column shows only when billing returns overrides with the list.
  const showOverride = rows.some((r) => r.override);

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: [WSO2_CLOUD_QUERY_KEY, "ai-credits"] });
    void queryClient.invalidateQueries({ queryKey: [WSO2_CLOUD_QUERY_KEY, "ai-credit-stats"] });
  };

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2.5 }}>
      <Box>
        <Typography variant="h5">AI credits</Typography>
        <Typography variant="body2" color="text.secondary">
          What the WSO2 Cloud console agent spends on model calls for each organization, against its monthly allowance.
          1 credit = USD 0.001. The allowance resets on the 1st of each month (UTC).
        </Typography>
      </Box>

      <Box sx={{ display: "flex", flexWrap: "wrap", gap: 2, alignItems: "center" }}>
        {available.length > 1 && (
          <TextField
            select
            size="small"
            label="Region"
            value={region ?? ""}
            onChange={(e) => {
              setRegionChoice(e.target.value as CloudRegion);
              setPage(0);
            }}
            sx={{ minWidth: 200 }}
          >
            {available.map((r) => (
              <MenuItem key={r} value={r}>
                {CLOUD_REGION_LABELS[r]} ({r})
              </MenuItem>
            ))}
          </TextField>
        )}
        <ToggleButtonGroup
          size="small"
          exclusive
          value={period}
          onChange={(_, value: AICreditPeriod | null) => {
            if (!value) return;
            setPeriod(value);
            setPage(0);
          }}
          aria-label="Period"
        >
          <ToggleButton value="current">This month</ToggleButton>
          <ToggleButton value="previous">Last month</ToggleButton>
        </ToggleButtonGroup>
        <Button size="small" startIcon={<RefreshCw size={16} />} onClick={refresh} disabled={!ready} sx={{ ml: "auto" }}>
          Refresh
        </Button>
      </Box>

      {regions.isLoading ? (
        <Skeleton variant="rounded" height={120} />
      ) : regions.isError ? (
        <Alert severity="error">Could not load this environment&apos;s WSO2 Cloud regions. Try again later.</Alert>
      ) : available.length > 1 && !region ? (
        <Alert severity="info" variant="outlined">
          Choose a WSO2 Cloud region to see its organizations&apos; AI credit usage.
        </Alert>
      ) : status === 503 || status === 429 ? (
        <Alert severity="info" variant="outlined">
          {failure?.message}
        </Alert>
      ) : status === 404 ? (
        <Alert severity="warning">{failure?.message}</Alert>
      ) : failure ? (
        <Alert severity="error">Could not load AI credit usage. Try again later.</Alert>
      ) : (
        <>
          <Box
            sx={{
              display: "grid",
              gap: 2,
              gridTemplateColumns: { xs: "repeat(2, minmax(0, 1fr))", md: "repeat(4, minmax(0, 1fr))" },
            }}
          >
            <Tile
              loading={stats.isLoading}
              value={stats.data ? formatCredits(stats.data.totalUsage) : ""}
              label={`Credits ${period === "current" ? "this" : "last"} month${stats.data ? ` (${creditsToUsd(stats.data.totalUsage)})` : ""}`}
            />
            <Tile loading={stats.isLoading} value={formatCredits(stats.data?.organizationsTracked ?? 0)} label="Organizations that used the agent" />
            <Tile loading={stats.isLoading} value={formatCredits(stats.data?.atSoftLimit ?? 0)} label="At 80 % or more" />
            <Tile loading={stats.isLoading} value={formatCredits(stats.data?.atHardLimit ?? 0)} label="Allowance used up" />
          </Box>

          <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, overflow: "hidden" }}>
            <TableContainer>
              <Table size="small" sx={{ "& .MuiTableCell-root": { borderColor: "divider" } }}>
                <TableHead>
                  <TableRow sx={{ bgcolor: "action.hover" }}>
                    <TableCell>Organization</TableCell>
                    <TableCell>Handle</TableCell>
                    <TableCell>Plan</TableCell>
                    <TableCell align="right">Used</TableCell>
                    <TableCell align="right">Allowance</TableCell>
                    <TableCell>Used of allowance</TableCell>
                    {showOverride && <TableCell>Override</TableCell>}
                    <TableCell align="right">USD</TableCell>
                    {period === "current" && <TableCell />}
                  </TableRow>
                </TableHead>
                <TableBody>
                  {list.isLoading ? (
                    <TableRow>
                      <TableCell colSpan={9}>
                        <Skeleton variant="rounded" height={32} />
                      </TableCell>
                    </TableRow>
                  ) : rows.length === 0 ? (
                    <TableRow>
                      <TableCell colSpan={9}>
                        <Typography variant="body2" color="text.secondary">
                          No organization used the agent {period === "current" ? "this" : "last"} month.
                        </Typography>
                      </TableCell>
                    </TableRow>
                  ) : (
                    rows.map((row) => (
                      <UsageRow
                        // The region is in the key, so a region change starts each row's handle lookup afresh
                        // instead of asking the new region about an organisation listed for the old one.
                        key={`${region ?? ""}:${row.organizationId}`}
                        row={row}
                        region={region}
                        stale={list.isPlaceholderData}
                        showOverride={showOverride}
                        // Rows kept from the previous region or period while the new ones load have no Raise:
                        // the dialog would raise for this row's org with the newly chosen region.
                        onRaise={period === "current" && !list.isPlaceholderData ? () => setRaising(row) : undefined}
                      />
                    ))
                  )}
                </TableBody>
              </Table>
            </TableContainer>
            <TablePagination
              component="div"
              count={list.data?.total ?? 0}
              page={Math.min(page, lastPage)}
              rowsPerPage={PAGE_SIZE}
              rowsPerPageOptions={[PAGE_SIZE]}
              onPageChange={(_, p) => setPage(p)}
            />
          </Box>
          <Typography variant="caption" color="text.secondary">
            Sorted by the share of the allowance used. Totals update every 5 minutes.
          </Typography>
        </>
      )}

      <RaiseCreditLimitDialog usage={raising} region={region} onClose={() => setRaising(null)} />
    </Box>
  );
}

function Tile({ value, label, loading }: { value: string; label: string; loading: boolean }): JSX.Element {
  return (
    <Card sx={{ p: 2, display: "flex", flexDirection: "column", gap: 0.5 }}>
      {loading ? <Skeleton width="60%" height={36} /> : <Typography variant="h5">{value}</Typography>}
      <Typography variant="body2" color="text.secondary">
        {label}
      </Typography>
    </Card>
  );
}

function UsageRow({
  row,
  region,
  stale,
  showOverride,
  onRaise,
}: {
  row: AICreditUsage;
  region?: string;
  /** A row kept from the previous region or period while the new list loads. */
  stale: boolean;
  showOverride: boolean;
  onRaise?: () => void;
}): JSX.Element {
  const band = usageBand(row.used, row.limit, row.exceeded);
  const percent = percentUsed(row.used, row.limit);
  return (
    <TableRow>
      <TableCell sx={{ maxWidth: 260 }}>
        {row.organizationName ? (
          <>
            <Typography variant="body2">{row.organizationName}</Typography>
            <Typography variant="caption" color="text.secondary" sx={{ fontFamily: "monospace" }}>
              {row.organizationId}
            </Typography>
          </>
        ) : (
          <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>
            {row.organizationId}
          </Typography>
        )}
      </TableCell>
      <TableCell sx={{ maxWidth: 200 }}>
        <HandleCell organizationId={row.organizationId} region={region} stale={stale} />
      </TableCell>
      <TableCell sx={{ textTransform: "capitalize" }}>{row.planCode ?? "—"}</TableCell>
      <TableCell align="right">{formatCredits(row.used)}</TableCell>
      <TableCell align="right">{formatCredits(row.limit)}</TableCell>
      <TableCell sx={{ minWidth: 140 }}>
        <LinearProgress
          variant="determinate"
          color={BAND_COLOR[band]}
          value={Math.min(percent, 100)}
          aria-label={`${percent} % of the allowance used`}
        />
        <Chip
          size="small"
          color={BAND_COLOR[band]}
          variant="outlined"
          label={band === "usedUp" ? "Used up" : `${percent} %`}
          sx={{ mt: 0.75 }}
        />
      </TableCell>
      {showOverride && <TableCell>{row.override ? overrideLabel(row.override) : "None"}</TableCell>}
      <TableCell align="right">{creditsToUsd(row.used)}</TableCell>
      {onRaise && (
        <TableCell align="right">
          <Button size="small" variant="outlined" onClick={onRaise}>
            Raise
          </Button>
        </TableCell>
      )}
    </TableRow>
  );
}

/**
 * An org's handle, read from WSO2 Cloud's Directory API only when asked for. Handles may not
 * be stored, and reading one for every row would spend most of a user's lookup limit (and the
 * Directory API's shared one) each time a page opens, so each row has a Show button: one
 * lookup per click, kept for that row while the page is open (the query's 5-minute cache).
 */
function HandleCell({
  organizationId,
  region,
  stale,
}: {
  organizationId: string;
  region?: string;
  stale: boolean;
}): JSX.Element {
  const [shown, setShown] = useState(false);
  const org = useGetCloudOrganization(shown ? organizationId : undefined, region);
  if (!shown) {
    return (
      <Button
        size="small"
        variant="text"
        // Not for a row kept from the previous list: it may not be in the region now chosen.
        disabled={stale}
        onClick={() => setShown(true)}
        aria-label={`Show the handle of ${organizationId}`}
      >
        Show
      </Button>
    );
  }
  if (org.isLoading) return <Skeleton width={80} height={20} />;
  if (org.isError) {
    // The backend's own words: not connected, busy, or over the lookup limit ("Try again in N seconds").
    return (
      <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
        <Typography variant="caption" color="error" title={org.error.message} noWrap>
          {errorStatus(org.error) === 429 ? "Too many lookups" : "Not available"}
        </Typography>
        <Button size="small" variant="text" onClick={() => void org.refetch()} aria-label={`Try the handle of ${organizationId} again`}>
          Retry
        </Button>
      </Box>
    );
  }
  if (!org.data) {
    return (
      <Typography variant="caption" color="text.secondary">
        Not found
      </Typography>
    );
  }
  return (
    <Typography variant="body2" noWrap title={org.data.handle}>
      {org.data.handle}
    </Typography>
  );
}

/** "40,000 until Nov 30, 2026", or the limit alone when it has no end. */
function overrideLabel(o: AICreditOverride): string {
  return o.expiresAt ? `${formatCredits(o.limit)} until ${formatDate(o.expiresAt)}` : formatCredits(o.limit);
}
