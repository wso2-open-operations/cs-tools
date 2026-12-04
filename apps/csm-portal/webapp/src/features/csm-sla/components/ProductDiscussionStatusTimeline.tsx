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

import { Box, Card, Chip, Tooltip, Typography } from "@wso2/oxygen-ui";
import { CircleCheck, GitBranch, Headset, History } from "@wso2/oxygen-ui-icons-react";
import { useState, type JSX } from "react";
import type { ProductDiscussionStatusEvent } from "@features/csm-cases/types/productWorkItems";
import { productHistorySourceLabel } from "@features/csm-cases/utils/productWorkItems";
import { formatAbsoluteForUser, formatBackendTimestampForDisplay } from "@utils/dateTime";
import {
  buildProductStatusTimeline,
  PRODUCT_SIDE_LABEL,
  type ProductTimelineEvent,
} from "@features/csm-sla/utils/productStatusTimeline";
import {
  layoutSlaTrack,
  type SlaTrackMarker,
  type SlaTrackSide,
} from "@features/csm-sla/utils/slaTrackLayout";

// Same geometry and look as `SlaImpactTimeline`'s track (marker size, lane
// step, palette roles), which that component keeps private. The track layout
// itself (`layoutSlaTrack`) is shared.
const MARKER_PX = 32;
const LANE_STEP_PX = 44;
const TRACK_PX = 10;
const PLOT_INSET_PX = 24;

const TRACK_COLOR: Record<SlaTrackSide, string> = {
  wso2: "info.main",
  customer: "warning.main",
  closed: "text.secondary",
};

const SIDE_LABEL: Record<SlaTrackSide, string> = {
  wso2: PRODUCT_SIDE_LABEL.wso2,
  customer: PRODUCT_SIDE_LABEL.customer,
  closed: "Closed",
};

const LEGEND: SlaTrackSide[] = ["wso2", "customer", "closed"];

type Tone = "info" | "warning" | "success";

function toneOf(event: ProductTimelineEvent): Tone {
  if (event.kind === "closed") return "success";
  return event.side === "customer" ? "warning" : "info";
}

function iconOf(event: ProductTimelineEvent): JSX.Element {
  if (event.kind === "closed") return <CircleCheck size={16} />;
  return event.side === "customer" ? <Headset size={16} /> : <GitBranch size={16} />;
}

function tickLabel(ms: number, spanMs: number): string {
  const iso = new Date(ms).toISOString();
  const options: Intl.DateTimeFormatOptions =
    spanMs < 2 * 24 * 60 * 60 * 1000
      ? { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" }
      : spanMs > 300 * 24 * 60 * 60 * 1000
        ? { month: "short", day: "numeric", year: "numeric" }
        : { month: "short", day: "numeric" };
  return formatBackendTimestampForDisplay(iso, options) ?? "";
}

function sideOfEvent(event: ProductTimelineEvent): SlaTrackSide {
  return event.kind === "closed" ? "closed" : (event.side ?? "wso2");
}

function MarkerTooltip({ event }: { event: ProductTimelineEvent }): JSX.Element {
  const when = formatAbsoluteForUser(event.at);
  const side = sideOfEvent(event);
  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 0.5, py: 0.25 }}>
      <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
        <Typography variant="body2" sx={{ fontWeight: 600 }} color="inherit">
          {event.title}
        </Typography>
        <Chip
          size="small"
          color={side === "closed" ? "success" : side === "customer" ? "warning" : "info"}
          label={SIDE_LABEL[side]}
        />
      </Box>
      <Typography variant="caption" color="inherit">
        {when ?? "Unknown time"}
      </Typography>
      <Typography variant="caption" color="inherit">
        {[productHistorySourceLabel(event.source.source), event.actor].filter(Boolean).join(" · ")}
      </Typography>
    </Box>
  );
}

function Marker({ marker, trackY }: { marker: SlaTrackMarker<ProductTimelineEvent>; trackY: number }): JSX.Element {
  const { event, lane, leftPct } = marker;
  const tone = toneOf(event);
  const above = lane % 2 === 1;
  const offset = lane === 0 ? 0 : (above ? -1 : 1) * Math.ceil(lane / 2) * LANE_STEP_PX;
  const centerY = trackY + offset;
  const label = [
    event.title,
    SIDE_LABEL[sideOfEvent(event)],
    formatAbsoluteForUser(event.at),
    productHistorySourceLabel(event.source.source),
    event.actor,
  ]
    .filter(Boolean)
    .join(", ");
  return (
    <>
      {lane > 0 ? (
        <Box
          aria-hidden
          sx={{
            position: "absolute",
            left: `${leftPct}%`,
            width: 2,
            ml: "-1px",
            top: Math.min(centerY, trackY),
            height: Math.abs(offset),
            bgcolor: "divider",
          }}
        />
      ) : null}
      <Tooltip title={<MarkerTooltip event={event} />} arrow enterTouchDelay={0} leaveTouchDelay={5000}>
        <Box
          component="button"
          type="button"
          aria-label={label}
          sx={{
            position: "absolute",
            left: `${leftPct}%`,
            top: centerY - MARKER_PX / 2,
            ml: `${-MARKER_PX / 2}px`,
            width: MARKER_PX,
            height: MARKER_PX,
            p: 0,
            borderRadius: "50%",
            cursor: "pointer",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            border: 2,
            borderColor: "background.paper",
            bgcolor: `${tone}.main`,
            color: `${tone}.contrastText`,
            "&:focus-visible": { outline: "2px solid", outlineColor: "text.primary", outlineOffset: 2 },
          }}
        >
          {iconOf(event)}
        </Box>
      </Tooltip>
    </>
  );
}

function Track({
  events,
  openedAt,
}: {
  events: ProductTimelineEvent[];
  openedAt?: string;
}): JSX.Element {
  // Fixed per mount: the track's right edge is "now" as of when the tab opened.
  const [nowMs] = useState(() => Date.now());
  const layout = layoutSlaTrack({
    events,
    openedAt,
    nowMs,
    formatTick: tickLabel,
    spacing: "even",
  });
  const aboveLevels = Math.ceil(layout.maxLane / 2);
  const belowLevels = Math.floor(layout.maxLane / 2);
  const trackY = aboveLevels * LANE_STEP_PX + MARKER_PX / 2 + 4;
  const tickY = trackY + belowLevels * LANE_STEP_PX + MARKER_PX / 2 + 8;

  return (
    <Box sx={{ overflowX: "auto", maxWidth: "100%", pb: 0.5 }}>
      <Box sx={{ minWidth: layout.baseWidthPx + 2 * PLOT_INSET_PX, px: `${PLOT_INSET_PX}px` }}>
        <Box
          role="group"
          aria-label="Status changes, oldest to newest"
          sx={{ position: "relative", height: tickY + 28 }}
        >
          <Box
            aria-hidden
            sx={{
              position: "absolute",
              left: 0,
              right: 0,
              top: trackY - TRACK_PX / 2,
              height: TRACK_PX,
              borderRadius: TRACK_PX,
              overflow: "hidden",
              bgcolor: "divider",
            }}
          >
            {layout.segments.map((seg, i) => (
              <Box
                key={i}
                sx={{
                  position: "absolute",
                  top: 0,
                  bottom: 0,
                  left: `${seg.leftPct}%`,
                  width: `${seg.widthPct}%`,
                  bgcolor: TRACK_COLOR[seg.side],
                }}
              />
            ))}
          </Box>
          {layout.ticks.map((t) => (
            <Box
              key={`${t.leftPct}-${t.label}`}
              aria-hidden
              sx={{ position: "absolute", left: `${t.leftPct}%`, top: tickY, width: 0 }}
            >
              <Box sx={{ width: 1, height: 6, bgcolor: "text.secondary", mx: "auto" }} />
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{
                  display: "block",
                  // The tick box is 0 wide, so without this the caption is 0 wide too and
                  // translateX(-50% / -100%) moves nothing: the last label ran past the plot
                  // and was clipped ("Now" showed as "No").
                  width: "max-content",
                  whiteSpace: "nowrap",
                  transform: "translateX(-50%)",
                  ...(t.leftPct === 0 && { transform: "translateX(-8px)" }),
                  ...(t.leftPct === 100 && { transform: "translateX(calc(-100% + 8px))" }),
                }}
              >
                {t.label}
              </Typography>
            </Box>
          ))}
          {layout.markers.map((m) => (
            <Marker key={m.event.id} marker={m} trackY={trackY} />
          ))}
        </Box>
      </Box>
    </Box>
  );
}

interface ProductDiscussionStatusTimelineProps {
  history: readonly ProductDiscussionStatusEvent[];
  /** When the issue was opened; the track starts here (else at its first event). */
  openedAt?: string;
}

/**
 * Horizontal track, open to now (or closure), of a product discussion's status
 * changes, coloured by whose side holds the issue (product team, CS, closed)
 * with a marker per change. Looks like the case's `SlaImpactTimeline` and uses
 * the same track layout. Markers are equally spaced in event order, each
 * labelled with its date and time; the open track ends at "Now". Each marker's
 * tooltip and accessible name give the status, side, source, actor and time.
 */
export function ProductDiscussionStatusTimeline({
  history,
  openedAt,
}: ProductDiscussionStatusTimelineProps): JSX.Element {
  const events = buildProductStatusTimeline(history);

  return (
    <Card
      component="section"
      aria-label="Status timeline"
      sx={{ p: 2.5, mt: 2, display: "flex", flexDirection: "column", gap: 2, minWidth: 0, maxWidth: "100%" }}
    >
      <Box sx={{ display: "flex", alignItems: "center", gap: 0.75, flexWrap: "wrap" }}>
        <History size={16} />
        <Typography variant="subtitle2">Status timeline</Typography>
        <Chip size="small" variant="outlined" label={`${events.length} events`} />
      </Box>
      {events.length === 0 ? (
        <Typography variant="body2" color="text.secondary" sx={{ py: 1 }}>
          No status changes recorded.
        </Typography>
      ) : (
        <>
          <Box sx={{ display: "flex", gap: 2, flexWrap: "wrap" }}>
            {LEGEND.map((side) => (
              <Box key={side} sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
                <Box
                  aria-hidden
                  sx={{ width: 20, height: TRACK_PX, borderRadius: TRACK_PX, bgcolor: TRACK_COLOR[side] }}
                />
                <Typography variant="caption">{SIDE_LABEL[side]}</Typography>
              </Box>
            ))}
          </Box>
          <Track events={events} openedAt={openedAt} />
        </>
      )}
    </Card>
  );
}
