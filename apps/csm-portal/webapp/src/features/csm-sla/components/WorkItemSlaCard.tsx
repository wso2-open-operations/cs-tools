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
  alpha,
  Box,
  Button,
  Card,
  Chip,
  IconButton,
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
import { Clock, RefreshCw } from "@wso2/oxygen-ui-icons-react";
import type { JSX } from "react";
import { useEffect, useState } from "react";
import { formatAbsoluteForUser } from "@utils/dateTime";
import { formatRelativeTime } from "@features/csm-dashboard/utils/abtDashboard";
import { useRelativeTimeTick } from "@components/RelativeTime";
import type { WorkItemSla } from "@features/csm-sla/types/workItemSla";
import { buildScheduleStateNote } from "@features/csm-sla/utils/scheduleStateNote";

/** The known, closed set of SLA stages that map to a curated chip color. */
type KnownSlaStage = "in_progress" | "paused" | "completed" | "cancelled" | "breached";

const SLA_STAGE_COLOR: Record<
  KnownSlaStage,
  "info" | "warning" | "success" | "default" | "error"
> = {
  in_progress: "info",
  paused: "warning",
  completed: "success",
  cancelled: "default",
  breached: "error",
};

const SLA_TABLE_COLUMNS = [
  "SLA definition",
  "Stage",
  "Business time left",
  "Business elapsed time",
  "Business elapsed %",
  "Start time",
  "Stop time",
];

/** Formats a backend UTC timestamp for the SLA table's start/stop columns. */
function formatSlaDateTime(iso: string | null): string {
  if (!iso) return "—";
  return formatAbsoluteForUser(iso) ?? "—";
}

/** Chip color for a row: a breached SLA is always shown in error styling. */
function stageColor(sla: WorkItemSla): "info" | "warning" | "success" | "default" | "error" {
  return sla.hasBreached
    ? "error"
    : (SLA_STAGE_COLOR[sla.stage as KnownSlaStage] ?? "default");
}

/** Progress bar color for a row: redder as more of the SLA target is consumed. */
function slaProgressColor(sla: WorkItemSla): "error" | "warning" | "success" {
  if (sla.hasBreached || sla.businessElapsedPercent >= 100) return "error";
  if (sla.businessElapsedPercent >= 75) return "warning";
  return "success";
}

/** setTimeout overflows (fires immediately) above 2^31-1 ms, about 24.8 days. */
const MAX_TIMER_DELAY_MS = 2_147_483_647;

/**
 * A clock that advances exactly when the earliest pending schedule boundary
 * (`scheduleState.nextChangeOn`) is reached, independent of the relative-time
 * tick, which only fires at fetch-age minute/hour/day marks. One timer at a
 * time: re-armed for the next pending boundary after each fire and whenever
 * the rows change, cleared on cleanup. The delay is capped, so a boundary
 * further out than the cap is simply re-checked after the cap.
 */
function useScheduleBoundaryClock(slas: WorkItemSla[]): number {
  const [clock, setClock] = useState(() => Date.now());

  useEffect(() => {
    const nowMs = Date.now();
    let earliest = Infinity;
    let passedSinceSample = false;
    for (const sla of slas) {
      const boundary = sla.scheduleState
        ? new Date(sla.scheduleState.nextChangeOn).getTime()
        : NaN;
      if (boundary > nowMs && boundary < earliest) earliest = boundary;
      // A boundary that fell between the last clock sample and this effect run
      // would otherwise leave an expired note on screen until the next tick.
      if (boundary > clock && boundary <= nowMs) passedSinceSample = true;
    }
    if (passedSinceSample) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setClock(nowMs);
      return undefined;
    }
    if (earliest === Infinity) return undefined;
    const timer = setTimeout(
      () => setClock(Date.now()),
      Math.min(earliest - nowMs, MAX_TIMER_DELAY_MS),
    );
    return () => clearTimeout(timer);
    // `clock` re-arms the timer for the next pending boundary after a fire.
  }, [slas, clock]);

  return clock;
}

export interface WorkItemSlaCardProps {
  slas: WorkItemSla[];
  /** The backend's true total, which may exceed the rows given. */
  count: number;
  isLoading: boolean;
  isError: boolean;
  isFetching: boolean;
  /** `Date.now()`-style time of the last successful fetch; 0 when none. */
  dataUpdatedAt: number;
  onRefresh: () => void;
  /** Noun used in the empty and error copy, e.g. "case" or "incident". */
  workItemLabel: string;
}

/**
 * The SLA card of a work item's SLA tab: header with the total, refresh
 * button, the table, and its empty and error states. Presentational: the
 * caller owns the data (a case or incident through `WorkItemSlaTable`, a
 * product discussion from its own detail).
 */
export function WorkItemSlaCard({
  slas,
  count,
  isLoading,
  isError,
  isFetching,
  dataUpdatedAt,
  onRefresh,
  workItemLabel,
}: WorkItemSlaCardProps): JSX.Element {
  // Re-render exactly when "Last refreshed …" text would next change
  // (adaptive shared scheduler — see RelativeTime.tsx), without requiring
  // another fetch or unrelated state change. `now` is passed explicitly
  // into `formatRelativeTime` below (rather than relying on its internal
  // `Date.now()` default) so the React Compiler's auto-memoization sees it
  // as a dependency and recomputes the label.
  const tickNow = useRelativeTimeTick(dataUpdatedAt);
  const boundaryNow = useScheduleBoundaryClock(slas);
  // Never let the displayed clock go backwards: the later of the two wins.
  const now = Math.max(tickNow, boundaryNow);

  // The "Last refreshed" hint only appears after the user has manually
  // clicked refresh at least once — not from the tab's initial data load,
  // which also sets `dataUpdatedAt`.
  const [hasManuallyRefreshed, setHasManuallyRefreshed] = useState(false);

  const handleRefreshClick = (): void => {
    setHasManuallyRefreshed(true);
    onRefresh();
  };

  const isTruncated = !isLoading && !isError && slas.length < count;

  return (
    <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }}>
      {/* Header */}
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 1,
          flexWrap: "wrap",
        }}
      >
        <Box sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
          <Clock size={16} />
          <Typography variant="subtitle2">SLAs</Typography>
          {!isLoading && !isError && (
            <Chip size="small" variant="outlined" label={`${count} total`} />
          )}
        </Box>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
          {hasManuallyRefreshed && dataUpdatedAt ? (
            <Typography variant="caption" color="text.secondary">
              Last refreshed{" "}
              {formatRelativeTime(new Date(dataUpdatedAt).toISOString(), now)}
            </Typography>
          ) : null}
          <IconButton
            size="small"
            onClick={handleRefreshClick}
            disabled={isFetching}
            aria-label="Refresh SLAs"
          >
            <RefreshCw size={14} />
          </IconButton>
        </Box>
      </Box>

      {isTruncated ? (
        <Typography variant="caption" color="text.secondary">
          {`Showing first ${slas.length} of ${count}`}
        </Typography>
      ) : null}

      {/* Content */}
      {isError ? (
        <Box
          sx={{
            display: "flex",
            flexDirection: "column",
            alignItems: "center",
            gap: 1,
            py: 3,
          }}
        >
          <Typography variant="body2" color="error">
            {`Could not load SLAs for this ${workItemLabel}.`}
          </Typography>
          <Button
            size="small"
            variant="outlined"
            startIcon={<RefreshCw size={14} />}
            onClick={handleRefreshClick}
            sx={{ textTransform: "none" }}
          >
            Retry
          </Button>
        </Box>
      ) : (
        <TableContainer>
          <Table size="small">
            <TableHead>
              <TableRow>
                {SLA_TABLE_COLUMNS.map((col) => (
                  <TableCell key={col}>{col}</TableCell>
                ))}
              </TableRow>
            </TableHead>
            <TableBody>
              {isLoading ? (
                [0, 1, 2].map((i) => (
                  <TableRow key={i}>
                    {SLA_TABLE_COLUMNS.map((col) => (
                      <TableCell key={col}>
                        <Skeleton variant="text" />
                      </TableCell>
                    ))}
                  </TableRow>
                ))
              ) : slas.length === 0 ? (
                <TableRow>
                  <TableCell
                    colSpan={SLA_TABLE_COLUMNS.length}
                    align="center"
                    sx={{ py: 4 }}
                  >
                    <Typography variant="body2" color="text.secondary">
                      {`No SLAs on this ${workItemLabel}.`}
                    </Typography>
                  </TableCell>
                </TableRow>
              ) : (
                slas.map((sla) => {
                  const elapsedPct = Math.min(Math.max(sla.businessElapsedPercent, 0), 100);
                  const scheduleNote = buildScheduleStateNote(sla.scheduleState, new Date(now));
                  return (
                    <TableRow
                      key={sla.id}
                      hover
                      aria-label={`${sla.definition} ${Math.round(elapsedPct)}% elapsed`}
                      sx={(theme) => ({
                        background: `linear-gradient(to right, ${alpha(
                          theme.palette[slaProgressColor(sla)].main,
                          0.14,
                        )} ${elapsedPct}%, transparent ${elapsedPct}%)`,
                      })}
                    >
                      <TableCell>{sla.definition}</TableCell>
                      <TableCell>
                        <Chip
                          size="small"
                          variant="outlined"
                          color={stageColor(sla)}
                          label={sla.stageLabel}
                        />
                        {scheduleNote && (
                          <Tooltip title={scheduleNote.tooltip}>
                            <Typography
                              component="span"
                              variant="caption"
                              color="text.secondary"
                              sx={{ ml: 1 }}
                            >
                              {scheduleNote.text}
                            </Typography>
                          </Tooltip>
                        )}
                      </TableCell>
                      <TableCell>{sla.businessTimeLeftLabel}</TableCell>
                      <TableCell>{sla.businessElapsedLabel}</TableCell>
                      <TableCell>{`${Math.round(sla.businessElapsedPercent)}%`}</TableCell>
                      <TableCell>{formatSlaDateTime(sla.startTime)}</TableCell>
                      <TableCell>{formatSlaDateTime(sla.stopTime)}</TableCell>
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </TableContainer>
      )}
    </Card>
  );
}

export default WorkItemSlaCard;
