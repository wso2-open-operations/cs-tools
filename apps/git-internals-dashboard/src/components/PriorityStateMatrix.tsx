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

import { useState } from "react";
import { Box } from "@mui/material";
import type { ByPriorityRow, PriorityTier, SlaBucket, SlaCounts } from "@api/types";
import { priorityFilterValue } from "@lib/filters";
import { useBreakpointUp } from "@lib/layout";
import { TIER_TEXT_COLOR, tierLabel } from "@lib/palette";
import { bucketLabel, fmtBudget } from "@lib/sla";
import { acrylicSurfaceSx } from "@lib/surfaces";

const MONO = "var(--font-mono)";

// The matrix always shows the resolution clock. Columns with a colour are
// filled in it, deeper for a bigger count; the others (paused, resolved, no
// SLA) are muted: no fill, lighter text.
const COLS: { bucket: SlaBucket; color?: string }[] = [
  { bucket: "violated", color: "var(--sla-violated)" },
  { bucket: "atRisk", color: "var(--sla-at-risk)" },
  { bucket: "onTrack", color: "var(--sla-ok)" },
  { bucket: "paused" },
  { bucket: "finished" },
  { bucket: "none" },
];

// Below sm only the first COMPACT_COLS states show (the ones that need action)
// until "Show all states" is pressed, which reveals the rest in a region that
// scrolls sideways.
const COMPACT_COLS = 2;
const SCROLL_MIN_WIDTH = 560;

// Label | state columns | Total. Every row is its own grid with this
// template, so the columns line up without cross-row grid lines. The label
// column is wide enough for "No priority" at its own size.
const gridColumns = (states: number) => `124px repeat(${states}, minmax(0, 1fr)) 52px`;

type AckBucket = Extract<SlaBucket, "violated" | "atRisk">;

interface MatrixProps {
  tiers: PriorityTier[];
  rows: ByPriorityRow[];
  /** A tier's colour, from its position in the API's tier list. */
  colorOf: (priority: string | null) => string;
  /** The header's Priority filter value: that row is emphasised and the others dimmed. The counts are not narrowed by it. */
  activePriority?: string;
  /** No bucket drills to every open item of the row; no priority drills across all rows. */
  onDrill: (bucket?: SlaBucket, priority?: string) => void;
  /** Drills to a tier's overdue or due-soon acknowledgement, for a tier with no resolution SLA. */
  onAckDrill: (bucket: AckBucket, priority: string) => void;
}

interface MatrixRowData {
  key: string;
  priority: string | null;
  tier: PriorityTier | undefined;
  resolution: SlaCounts | undefined;
  acknowledgement: SlaCounts | undefined;
  open: number;
}

const rowBase = {
  display: "grid",
  alignItems: "center",
  gap: "6px",
  borderRadius: "10px",
  px: "6px",
  py: "3px",
  transition: "opacity 0.15s",
} as const;

/** A count: a drill button, or plain muted text at zero. Every count carries its `data-cell` name. */
function Count({
  n,
  name,
  color,
  heat,
  onClick,
  strong,
}: {
  n: number;
  name: string;
  color?: string;
  /** 0-1 share of the column's largest count, for the fill. */
  heat?: number;
  onClick: () => void;
  strong?: boolean;
}) {
  const common = {
    display: "block",
    borderRadius: "8px",
    py: "9px",
    textAlign: "center",
    lineHeight: 1,
    fontFamily: MONO,
    fontSize: 14,
    fontWeight: strong || color ? 600 : 500,
  } as const;
  if (n === 0) {
    return (
      <Box component="span" data-cell={name} sx={{ ...common, color: "var(--sla-fg3)" }}>
        0
      </Box>
    );
  }
  const filled = color != null && heat != null;
  return (
    <Box
      component="button"
      type="button"
      data-cell={name}
      aria-label={`${name}: ${n} ${n === 1 ? "issue" : "issues"}`}
      title={`Open ${n} ${n === 1 ? "issue" : "issues"}`}
      onClick={onClick}
      sx={{
        ...common,
        width: "100%",
        border: "none",
        cursor: "pointer",
        // Tinted, never solid: the count stays --sla-fg, at least 4.5:1 in light and dark.
        background: filled ? `color-mix(in srgb, ${color} ${Math.round(10 + 25 * heat)}%, transparent)` : "none",
        color: filled || strong ? "var(--sla-fg)" : "var(--sla-fg2)",
        "&:hover, &:focus-visible": { textDecoration: "underline" },
      }}
    >
      {n}
    </Box>
  );
}

/** Tier × resolution-SLA-state grid, each count drillable into its filtered item list. */
export function PriorityStateMatrix({ tiers, rows, colorOf, activePriority, onDrill, onAckDrill }: MatrixProps) {
  const roomy = useBreakpointUp("sm");
  const [showAll, setShowAll] = useState(false);
  const compact = !roomy;
  const cols = compact && !showAll ? COLS.slice(0, COMPACT_COLS) : COLS;
  const template = gridColumns(cols.length);
  const hasNoResolutionTier = tiers.some((t) => t.resolution == null);
  // One row per tier in the API's order, then any priority in the data that is
  // not a known tier, then "No priority"; a row the API returned no counts for
  // shows zeros.
  const byPriority = new Map(rows.map((r): [string | null, ByPriorityRow] => [r.priority, r]));
  const tierNames = new Set(tiers.map((t) => t.priority));
  const extraPriorities = rows.map((r) => r.priority).filter((p): p is string => p != null && !tierNames.has(p));
  const data: MatrixRowData[] = [...tiers.map((t) => t.priority), ...extraPriorities, null].map((priority) => {
    const r = byPriority.get(priority);
    return {
      key: priorityFilterValue(priority),
      priority,
      tier: tiers.find((t) => t.priority === priority),
      resolution: r?.sla.resolution,
      acknowledgement: r?.sla.acknowledgement,
      open: r?.open ?? 0,
    };
  });
  const cell = (r: MatrixRowData, bucket: SlaBucket) => r.resolution?.[bucket] ?? 0;
  // The All row sums every row, a tier without a resolution SLA included, so
  // each total is what its drill (which has no priority filter) lists.
  const totals = Object.fromEntries(COLS.map((c) => [c.bucket, data.reduce((sum, r) => sum + cell(r, c.bucket), 0)])) as Record<SlaBucket, number>;
  const grandTotal = data.reduce((sum, r) => sum + r.open, 0);
  // Per-column max across the rows that have a resolution SLA drives the fill depth.
  const colMax = Object.fromEntries(
    COLS.map((c) => [c.bucket, Math.max(1, ...data.filter((r) => r.tier?.resolution != null || r.priority == null).map((r) => cell(r, c.bucket)))]),
  ) as Record<SlaBucket, number>;

  const ackButtons = (row: MatrixRowData, label: string) =>
    ([["violated", row.acknowledgement?.violated ?? 0, "ack overdue", "var(--sla-violated)"], ["atRisk", row.acknowledgement?.atRisk ?? 0, "ack due soon", "var(--sla-at-risk)"]] as const).map(
      ([bucket, n, text, color]) =>
        n > 0 && (
          <Box
            key={bucket}
            component="button"
            type="button"
            data-cell={`${label} ${text}`}
            aria-label={`${label} ${text}: ${n} ${n === 1 ? "issue" : "issues"}`}
            title={`Open ${n} ${n === 1 ? "issue" : "issues"}`}
            onClick={() => onAckDrill(bucket, row.key)}
            sx={{ background: "none", border: "none", p: 0, font: "inherit", fontWeight: 600, color, cursor: "pointer", "&:hover, &:focus-visible": { textDecoration: "underline" } }}
          >
            {n} {text}
          </Box>
        ),
    );

  return (
    <Box sx={{ ...acrylicSurfaceSx, borderRadius: "16px", border: "1px solid var(--sla-border)", px: "22px", py: 2.5, boxShadow: "0 1px 2px rgba(17,24,39,.04)" }}>
      <Box component="h2" sx={{ m: 0, fontSize: 15, fontWeight: 600, lineHeight: 1.2, letterSpacing: "-0.01em" }}>
        Resolution SLA by priority
      </Box>
      <Box sx={{ mt: 0.25, fontSize: 12.5, color: "var(--sla-fg3)" }}>
        Where the load sits. Darker cell = more issues. Budgets are in SLA hours.
      </Box>
      <Box sx={{ mb: 1.5, fontSize: 12.5, color: "var(--sla-fg3)" }}>Click a number to list issues.</Box>

      {compact && (
        <Box
          component="button"
          type="button"
          aria-pressed={showAll}
          onClick={() => setShowAll((v) => !v)}
          sx={{ mb: 1, borderRadius: "8px", border: "1px solid var(--sla-border)", bgcolor: "var(--sla-card)", px: 1.25, py: 0.5, fontSize: 12, fontWeight: 600, color: "var(--sla-fg2)", cursor: "pointer" }}
        >
          {showAll ? "Show fewer states" : "Show all states"}
        </Box>
      )}

      {/* Wider than the viewport only when every state is shown below sm: that region scrolls sideways. From lg the grid is capped so a fill stays a compact cell. */}
      <Box sx={{ overflowX: "auto", maxWidth: { lg: 640 } }}>
        <Box sx={{ minWidth: compact && showAll ? SCROLL_MIN_WIDTH : undefined }}>
          <Box sx={{ ...rowBase, gridTemplateColumns: template, py: 0, mb: "4px", fontSize: 10.5, fontWeight: 600, lineHeight: 1.2, textAlign: "center", color: "var(--sla-fg3)" }}>
            <span />
            {cols.map((c) => (
              <Box key={c.bucket} component="span" sx={{ opacity: c.color ? 1 : 0.8 }}>
                {bucketLabel(c.bucket, "resolution")}
              </Box>
            ))}
            <Box component="span" sx={{ color: "var(--sla-fg2)" }}>Total</Box>
          </Box>

          {data.map((row) => {
            const label = tierLabel(row.priority);
            const emphasised = activePriority === row.key;
            const dim = activePriority !== undefined && !emphasised;
            const resolution = row.tier?.resolution;
            const noResolution = row.tier != null && resolution == null;
            // Below sm the note of a tier with no resolution SLA takes its own full-width line, so it fits in two.
            const noteOwnLine = compact && noResolution;
            return (
              <Box
                key={row.key}
                data-row={row.key}
                sx={{
                  ...rowBase,
                  gridTemplateColumns: template,
                  opacity: dim ? 0.45 : 1,
                  bgcolor: emphasised ? "color-mix(in srgb, var(--sla-primary) 10%, transparent)" : "transparent",
                  boxShadow: emphasised ? "inset 0 0 0 1px var(--sla-primary)" : "none",
                }}
              >
                <Box sx={{ display: "flex", minWidth: 0, alignItems: "center", gap: "6px", ...(noteOwnLine && { gridColumn: `1 / span ${cols.length + 1}`, gridRow: 1 }) }}>
                  <Box
                    component="span"
                    title={label}
                    aria-current={emphasised ? "true" : undefined}
                    sx={{
                      minWidth: 36,
                      overflowWrap: "anywhere",
                      borderRadius: "6px",
                      px: 0.75,
                      py: 0.75,
                      textAlign: "center",
                      fontSize: 12,
                      fontWeight: 700,
                      lineHeight: 1.1,
                      color: TIER_TEXT_COLOR,
                      fontFamily: MONO,
                      bgcolor: colorOf(row.priority),
                    }}
                  >
                    {label}
                  </Box>
                  {resolution && (
                    <Box component="span" sx={{ fontSize: 10.5, color: "var(--sla-fg3)", whiteSpace: "nowrap" }}>
                      {fmtBudget(resolution.budgetSeconds)}
                    </Box>
                  )}
                </Box>

                {noResolution ? (
                  <Box
                    sx={{
                      display: "flex",
                      flexWrap: "wrap",
                      alignItems: "center",
                      gap: "2px 14px",
                      fontSize: 12.5,
                      ...(noteOwnLine ? { gridColumn: "1 / -1", gridRow: 2, px: 0.75 } : { gridColumn: `2 / ${cols.length + 2}`, px: 1 }),
                    }}
                  >
                    <Box component="span" sx={{ color: "var(--sla-fg3)" }}>No resolution SLA</Box>
                    {ackButtons(row, label)}
                  </Box>
                ) : (
                  cols.map((c) => (
                    <Count
                      key={c.bucket}
                      n={cell(row, c.bucket)}
                      name={`${label} ${bucketLabel(c.bucket, "resolution").toLowerCase()}`}
                      color={c.color}
                      heat={cell(row, c.bucket) / colMax[c.bucket]}
                      onClick={() => onDrill(c.bucket, row.key)}
                    />
                  ))
                )}

                <Box sx={noteOwnLine ? { gridColumn: -2, gridRow: 1 } : undefined}>
                  <Count n={row.open} name={`${label} open`} strong onClick={() => onDrill(undefined, row.key)} />
                </Box>
              </Box>
            );
          })}

          {/* All row: no priority filter, so each count is what the list holds. */}
          <Box sx={{ ...rowBase, gridTemplateColumns: template, mt: "2px", borderTop: "1px solid var(--sla-border-soft)", borderRadius: 0, pt: "6px" }}>
            <Box component="span" sx={{ fontSize: 12, fontWeight: 600, color: "var(--sla-fg2)", pl: 0.75 }}>All</Box>
            {cols.map((c) => (
              <Count
                key={c.bucket}
                n={totals[c.bucket]}
                name={`All ${bucketLabel(c.bucket, "resolution").toLowerCase()}`}
                strong
                onClick={() => onDrill(c.bucket)}
              />
            ))}
            <Count n={grandTotal} name="All open" strong onClick={() => onDrill()} />
          </Box>
          {hasNoResolutionTier && (
            <Box sx={{ mt: 0.75, pl: 0.75, fontSize: 11.5, color: "var(--sla-fg3)" }}>Totals include tiers without a resolution SLA.</Box>
          )}
        </Box>
      </Box>
    </Box>
  );
}
