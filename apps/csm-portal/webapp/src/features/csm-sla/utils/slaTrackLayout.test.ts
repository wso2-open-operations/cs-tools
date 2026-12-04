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

import { describe, expect, it } from "vitest";
import { buildSlaImpactTimeline } from "./slaImpactTimeline";
import { EVEN_SLOT_PX, layoutSlaTrack, MARKER_MIN_GAP_PX } from "./slaTrackLayout";
import type { CaseAuditEntry } from "@features/csm-cases/types/csmCases";

function entry(id: string, createdAt: string, field: string, from: string, to: string): CaseAuditEntry {
  return {
    id,
    kind: "field_change",
    actor: "Jane Doe",
    createdAt,
    changes: [{ field, fieldLabel: field, previousValue: from, newValue: to }],
  };
}

const NOW = Date.parse("2026-07-10T00:00:00Z");
const formatTick = (ms: number): string => new Date(ms).toISOString().slice(5, 10);

function layout(entries: CaseAuditEntry[], extra: Partial<Parameters<typeof layoutSlaTrack>[0]> = {}) {
  return layoutSlaTrack({ events: buildSlaImpactTimeline(entries), nowMs: NOW, formatTick, ...extra });
}

describe("layoutSlaTrack", () => {
  it("colours the track by side and covers it without gaps", () => {
    const l = layout(
      [
        entry("a", "2026-07-02T00:00:00Z", "state", "Open", "Awaiting Info"),
        entry("b", "2026-07-06T00:00:00Z", "state", "Awaiting Info", "Work In Progress"),
      ],
      { openedAt: "2026-07-01T00:00:00Z" },
    );
    expect(l.segments.map((s) => s.side)).toEqual(["wso2", "customer", "wso2"]);
    expect(l.segments[0].leftPct).toBeCloseTo(0);
    const end = l.segments.reduce((sum, s) => sum + s.widthPct, 0);
    expect(end).toBeCloseTo(100);
  });

  it("uses the current state for the colour when there is no state event", () => {
    expect(layout([], { currentState: "awaiting_info" }).segments.map((s) => s.side)).toEqual(["customer"]);
    expect(layout([]).segments.map((s) => s.side)).toEqual(["wso2"]);
  });

  it("ends a closed case at its closure and shows a neutral closed stretch", () => {
    const l = layout([entry("a", "2026-07-03T00:00:00Z", "state", "Open", "Closed")], {
      openedAt: "2026-07-01T00:00:00Z",
    });
    expect(l.segments.map((s) => s.side)).toEqual(["wso2", "closed"]);
    expect(l.markers[0].leftPct).toBeLessThan(100);
  });

  it("positions markers by time", () => {
    const l = layout(
      [
        entry("a", "2026-07-02T00:00:00Z", "severity", "S3", "S2"),
        entry("b", "2026-07-06T00:00:00Z", "severity", "S2", "S1"),
      ],
      { openedAt: "2026-07-01T00:00:00Z" },
    );
    expect(l.markers.map((m) => m.lane)).toEqual([0, 0]);
    expect(l.markers[1].leftPct).toBeGreaterThan(l.markers[0].leftPct);
  });

  it("keeps markers in one lane at least the minimum gap apart, spilling a same-moment cluster into lanes", () => {
    const entries = Array.from({ length: 8 }, (_, i) =>
      entry(`e${i}`, "2026-07-05T00:00:00Z", "severity", `S${i}`, `S${i + 1}`),
    );
    const l = layout(entries, { openedAt: "2026-07-01T00:00:00Z" });
    expect(l.maxLane).toBeGreaterThan(0);
    const byLane = new Map<number, number[]>();
    for (const m of l.markers) {
      byLane.set(m.lane, [...(byLane.get(m.lane) ?? []), (m.leftPct / 100) * l.baseWidthPx]);
    }
    for (const xs of byLane.values()) {
      for (let i = 1; i < xs.length; i += 1) {
        expect(xs[i] - xs[i - 1]).toBeGreaterThanOrEqual(MARKER_MIN_GAP_PX - 1e-6);
      }
    }
  });

  it("produces date ticks from start to end without repeating a label", () => {
    const l = layout([], { openedAt: "2026-07-01T00:00:00Z" });
    expect(l.ticks.length).toBeGreaterThanOrEqual(2);
    expect(l.ticks[0].leftPct).toBe(0);
    expect(new Set(l.ticks.map((t) => t.label)).size).toBe(l.ticks.length);
  });

  it("copes with no events, a single event and an unparseable time", () => {
    expect(layout([]).markers).toEqual([]);
    const one = layout([entry("a", "2026-07-02T00:00:00Z", "severity", "S3", "S2")]);
    expect(one.markers).toHaveLength(1);
    expect(Number.isFinite(one.markers[0].leftPct)).toBe(true);
    expect(layout([entry("a", "not a date", "severity", "S3", "S2")]).markers).toEqual([]);
  });
});

describe("even spacing", () => {
  const even = (entries: CaseAuditEntry[], extra: Partial<Parameters<typeof layoutSlaTrack>[0]> = {}) =>
    layout(entries, { spacing: "even", ...extra });

  const threeOpen = [
    entry("a", "2026-07-02T10:00:00Z", "state", "Open", "Awaiting Info"),
    entry("b", "2026-07-02T10:05:00Z", "state", "Awaiting Info", "Work In Progress"),
    entry("c", "2026-07-02T10:09:00Z", "severity", "S3", "S2"),
  ];

  it("spaces open events equally and ends the track at Now", () => {
    const l = even(threeOpen);
    expect(l.markers.map((m) => m.leftPct)).toEqual([0, (1 / 3) * 100, (2 / 3) * 100]);
    expect(l.markers.every((m) => m.lane === 0)).toBe(true);
    expect(l.maxLane).toBe(0);
    expect(l.ticks).toHaveLength(4);
    expect(l.ticks[3]).toEqual({ leftPct: 100, label: "Now" });
    expect(l.ticks.slice(0, 3).map((t) => t.leftPct)).toEqual(l.markers.map((m) => m.leftPct));
  });

  it("covers 0..100 with contiguous segments of the right sides", () => {
    const l = even(threeOpen);
    expect(l.segments.map((s) => s.side)).toEqual(["customer", "wso2"]);
    expect(l.segments[0].leftPct).toBe(0);
    for (let i = 1; i < l.segments.length; i += 1) {
      expect(l.segments[i].leftPct).toBeCloseTo(l.segments[i - 1].leftPct + l.segments[i - 1].widthPct);
    }
    const last = l.segments[l.segments.length - 1];
    expect(last.leftPct + last.widthPct).toBeCloseTo(100);
  });

  it("puts the closure at 100 with no Now tick when the track ends closed", () => {
    const l = even([
      entry("a", "2026-07-02T10:00:00Z", "state", "Open", "Awaiting Info"),
      entry("b", "2026-07-02T10:05:00Z", "severity", "S3", "S2"),
      entry("c", "2026-07-02T10:09:00Z", "state", "Awaiting Info", "Closed"),
    ]);
    expect(l.markers.map((m) => m.leftPct)).toEqual([0, 50, 100]);
    expect(l.ticks).toHaveLength(3);
    expect(l.ticks.some((t) => t.label === "Now")).toBe(false);
  });

  it("handles a single open event", () => {
    const l = even([entry("a", "2026-07-02T10:00:00Z", "severity", "S3", "S2")]);
    expect(l.markers.map((m) => m.leftPct)).toEqual([0]);
    expect(l.ticks.map((t) => t.leftPct)).toEqual([0, 100]);
    expect(l.ticks[1].label).toBe("Now");
  });

  it("handles a single closed event without NaN", () => {
    const l = even([entry("a", "2026-07-02T10:00:00Z", "state", "Open", "Closed")]);
    expect(l.markers.map((m) => m.leftPct)).toEqual([0]);
    expect(l.ticks).toHaveLength(1);
    expect(l.ticks[0].leftPct).toBe(0);
    const numbers = [
      l.baseWidthPx,
      ...l.markers.map((m) => m.leftPct),
      ...l.ticks.map((t) => t.leftPct),
      ...l.segments.flatMap((s) => [s.leftPct, s.widthPct]),
    ];
    expect(numbers.every((n) => Number.isFinite(n))).toBe(true);
  });

  it("returns an empty layout for no timed events", () => {
    const l = even([entry("a", "not a date", "severity", "S3", "S2")]);
    expect(l.markers).toEqual([]);
    expect(l.ticks).toEqual([]);
    expect(l.segments).toEqual([]);
  });

  it("formats every tick with a span of 0", () => {
    const spans: number[] = [];
    even(threeOpen, {
      formatTick: (ms: number, span: number) => {
        spans.push(span);
        return String(ms);
      },
    });
    expect(spans).toEqual([0, 0, 0]);
  });

  it("grows the base width with the number of slots", () => {
    const entries = Array.from({ length: 10 }, (_, i) =>
      entry(`e${i}`, `2026-07-02T10:${String(i).padStart(2, "0")}:00Z`, "severity", `S${i}`, `S${i + 1}`),
    );
    expect(even(entries).baseWidthPx).toBe(10 * EVEN_SLOT_PX);
  });

  it("matches time mode when spacing is omitted or set to time", () => {
    const entries = [
      entry("a", "2026-07-02T00:00:00Z", "state", "Open", "Awaiting Info"),
      entry("b", "2026-07-06T00:00:00Z", "state", "Awaiting Info", "Work In Progress"),
    ];
    const base = layout(entries, { openedAt: "2026-07-01T00:00:00Z" });
    const explicit = layout(entries, { openedAt: "2026-07-01T00:00:00Z", spacing: "time" });
    expect(explicit).toEqual(base);
  });
});
