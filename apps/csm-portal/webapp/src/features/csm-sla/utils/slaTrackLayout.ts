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

import { parseBackendTimestamp } from "@utils/dateTime";
import {
  sideOfState,
  type SlaTimelineEvent,
  type SlaTimelineSide,
} from "@features/csm-sla/utils/slaImpactTimeline";

/** Who holds the case over a stretch of the track; `closed` is nobody. */
export type SlaTrackSide = SlaTimelineSide | "closed";

export interface SlaTrackSegment {
  side: SlaTrackSide;
  /** Left edge and width, as a percentage of the plot's width. */
  leftPct: number;
  widthPct: number;
}

export interface SlaTrackMarker<E extends SlaTimelineEvent = SlaTimelineEvent> {
  event: E;
  /** Centre, as a percentage of the plot's width. */
  leftPct: number;
  /** 0 sits on the track; 1, 3, ... stack above it and 2, 4, ... below it. */
  lane: number;
}

export interface SlaTrackTick {
  leftPct: number;
  label: string;
}

export interface SlaTrackLayout<E extends SlaTimelineEvent = SlaTimelineEvent> {
  /** Plot width, in pixels, at which every gap below is guaranteed. */
  baseWidthPx: number;
  segments: SlaTrackSegment[];
  markers: SlaTrackMarker<E>[];
  ticks: SlaTrackTick[];
  /** Highest lane in use, so the caller can size the plot. */
  maxLane: number;
}

/** Smallest centre-to-centre distance between two markers in one lane, in pixels. */
export const MARKER_MIN_GAP_PX = 40;
const MIN_WIDTH_PX = 640;
const WIDTH_PER_EVENT_PX = 64;
const TICK_SPACING_PX = 120;
/** Highest lane tried before a marker is nudged sideways instead. */
const MAX_LANE = 4;
/** Share of the span reserved after a closing event, so the closed stretch shows. */
const CLOSED_TAIL = 0.05;
const MIN_SPAN_MS = 24 * 60 * 60 * 1000;

function timeOf(at: string): number | null {
  return parseBackendTimestamp(at)?.getTime() ?? null;
}

export interface SlaTrackInput<E extends SlaTimelineEvent = SlaTimelineEvent> {
  /** Oldest first, as `buildSlaImpactTimeline` returns them. */
  events: E[];
  /** When the case was opened; falls back to the first event. */
  openedAt?: string;
  /** The case's current state, used for the track colour when no state event exists. */
  currentState?: string;
  nowMs: number;
  /** Label for a tick at the given time, given the whole track's span. */
  formatTick: (ms: number, spanMs: number) => string;
  /** "time" (default): positions proportional to time. "even": markers equally spaced in event order. */
  spacing?: "time" | "even";
}

/** Width of one slot between two markers in "even" spacing: room for one date+time caption. */
export const EVEN_SLOT_PX = 136;

/**
 * Place a case's SLA events on one horizontal track from open to now (or to
 * its closure). Two modes, chosen by `input.spacing`.
 *
 * "time" (default): positions are proportional to time, then spread so no two
 * markers in a lane are closer than {@link MARKER_MIN_GAP_PX} at
 * `baseWidthPx`: a crowded stretch spills into the lanes above and below the
 * track, and only as a last resort is a marker nudged sideways. Percentages are
 * returned, so a plot wider than `baseWidthPx` only ever adds room.
 *
 * "even": see {@link layoutEvenTrack}; markers are equally spaced in event
 * order, all on lane 0.
 */
export function layoutSlaTrack<E extends SlaTimelineEvent = SlaTimelineEvent>(
  input: SlaTrackInput<E>,
): SlaTrackLayout<E> {
  if (input.spacing === "even") return layoutEvenTrack(input);
  const timed = input.events
    .map((event) => ({ event, ms: timeOf(event.at) }))
    .filter((e): e is { event: E; ms: number } => e.ms !== null);

  const opened = input.openedAt ? timeOf(input.openedAt) : null;
  const startMs = Math.min(opened ?? Infinity, timed[0]?.ms ?? Infinity, input.nowMs);
  const last = timed[timed.length - 1];
  const closedAtEnd = last?.event.kind === "closed";
  const lastMs = Math.max(last?.ms ?? startMs, startMs);
  const naturalEnd = closedAtEnd ? lastMs : Math.max(input.nowMs, lastMs);
  const spanMs = Math.max(naturalEnd - startMs, MIN_SPAN_MS);
  const endMs = closedAtEnd ? startMs + spanMs * (1 + CLOSED_TAIL) : startMs + spanMs;
  const totalMs = endMs - startMs;

  const baseWidthPx = Math.max(MIN_WIDTH_PX, timed.length * WIDTH_PER_EVENT_PX);
  const pct = (ms: number): number => ((ms - startMs) / totalMs) * 100;

  // Colour: the side before the first state event is the one that event left
  // (a case opens on the WSO2 side), or the current state when none exists.
  const isSideEvent = (e: SlaTimelineEvent): boolean =>
    e.kind === "state" || e.kind === "closed" || e.kind === "reopened";
  const firstState = timed.find((e) => isSideEvent(e.event));
  let side: SlaTrackSide =
    firstState === undefined
      ? (sideOfState(input.currentState) ?? (input.currentState ? "closed" : "wso2"))
      : firstState.event.kind === "reopened"
        ? "closed"
        : (firstState.event.previousSide ?? "wso2");
  const segments: SlaTrackSegment[] = [];
  let cursor = startMs;
  const push = (toMs: number): void => {
    if (toMs > cursor) {
      segments.push({ side, leftPct: pct(cursor), widthPct: pct(toMs) - pct(cursor) });
      cursor = toMs;
    }
  };
  for (const { event, ms } of timed) {
    if (isSideEvent(event)) {
      push(ms);
      side = event.kind === "closed" ? "closed" : (event.side ?? "wso2");
    }
  }
  push(endMs);

  // Markers: lane 0 unless it is crowded.
  const lastX: number[] = Array.from({ length: MAX_LANE + 1 }, () => -Infinity);
  const markers: SlaTrackMarker<E>[] = [];
  let maxLane = 0;
  for (const { event, ms } of timed) {
    let x = (pct(ms) / 100) * baseWidthPx;
    let lane = lastX.findIndex((edge) => edge + MARKER_MIN_GAP_PX <= x);
    if (lane === -1) {
      lane = lastX.indexOf(Math.min(...lastX));
      x = lastX[lane] + MARKER_MIN_GAP_PX;
    }
    lastX[lane] = x;
    maxLane = Math.max(maxLane, lane);
    markers.push({ event, leftPct: Math.min((x / baseWidthPx) * 100, 100), lane });
  }

  const tickCount = Math.min(8, Math.max(2, Math.floor(baseWidthPx / TICK_SPACING_PX)));
  const ticks: SlaTrackTick[] = [];
  for (let i = 0; i < tickCount; i += 1) {
    const ratio = i / (tickCount - 1);
    const label = input.formatTick(startMs + ratio * totalMs, totalMs);
    if (ticks[ticks.length - 1]?.label !== label) ticks.push({ leftPct: ratio * 100, label });
  }

  return { baseWidthPx, segments, markers, ticks, maxLane };
}

/**
 * Equal spacing in event order: marker i sits at `i / slots` of the plot. An
 * open track has one extra slot, ending at "Now"; a track that ends on a
 * closure ends on that last marker. Every marker is on lane 0 and every marker
 * gets a tick whose label is formatted with a span of 0, so the caller's
 * formatter always includes the time of day (the label is the only time cue
 * here). `openedAt` and `nowMs` are not used for positions in this mode.
 */
function layoutEvenTrack<E extends SlaTimelineEvent = SlaTimelineEvent>(
  input: SlaTrackInput<E>,
): SlaTrackLayout<E> {
  const timed = input.events
    .map((event) => ({ event, ms: timeOf(event.at) }))
    .filter((e): e is { event: E; ms: number } => e.ms !== null);
  if (timed.length === 0) {
    return { baseWidthPx: MIN_WIDTH_PX, segments: [], markers: [], ticks: [], maxLane: 0 };
  }

  const n = timed.length;
  const closedAtEnd = timed[n - 1].event.kind === "closed";
  const slots = Math.max(closedAtEnd ? n - 1 : n, 1);
  const pcts = timed.map((_, i) => (i / slots) * 100);

  const isSideEvent = (e: SlaTimelineEvent): boolean =>
    e.kind === "state" || e.kind === "closed" || e.kind === "reopened";
  const firstState = timed.find((e) => isSideEvent(e.event));
  let side: SlaTrackSide =
    firstState === undefined
      ? (sideOfState(input.currentState) ?? (input.currentState ? "closed" : "wso2"))
      : firstState.event.kind === "reopened"
        ? "closed"
        : (firstState.event.previousSide ?? "wso2");
  const segments: SlaTrackSegment[] = [];
  let cursor = 0;
  const push = (toPct: number): void => {
    if (toPct - cursor > 0) {
      segments.push({ side, leftPct: cursor, widthPct: toPct - cursor });
      cursor = toPct;
    }
  };
  timed.forEach(({ event }, i) => {
    if (isSideEvent(event)) {
      push(pcts[i]);
      side = event.kind === "closed" ? "closed" : (event.side ?? "wso2");
    }
  });
  push(100);

  const markers: SlaTrackMarker<E>[] = timed.map(({ event }, i) => ({
    event,
    leftPct: pcts[i],
    lane: 0,
  }));
  const ticks: SlaTrackTick[] = timed.map(({ ms }, i) => ({
    leftPct: pcts[i],
    label: input.formatTick(ms, 0),
  }));
  if (!closedAtEnd) ticks.push({ leftPct: 100, label: "Now" });

  return {
    baseWidthPx: Math.max(MIN_WIDTH_PX, slots * EVEN_SLOT_PX),
    segments,
    markers,
    ticks,
    maxLane: 0,
  };
}
