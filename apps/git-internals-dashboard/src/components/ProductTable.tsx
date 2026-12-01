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

import { Box } from "@mui/material";
import { Funnel } from "@wso2/oxygen-ui-icons-react";
import type { ByProductRow, SlaBucket, SlaClock } from "@api/types";
import { productFilterValue, productLabel } from "@lib/filters";
import { useBreakpointUp } from "@lib/layout";
import { bucketLabel } from "@lib/sla";
import { acrylicSurfaceSx } from "@lib/surfaces";

const MONO = "var(--font-mono)";

const COLUMNS = "minmax(0, 1.6fr) repeat(4, 64px) minmax(120px, 0.8fr)";

const STATS: { bucket: Extract<SlaBucket, "violated" | "atRisk" | "onTrack">; color: string }[] = [
  { bucket: "violated", color: "var(--sla-violated)" },
  { bucket: "atRisk", color: "var(--sla-at-risk)" },
  { bucket: "onTrack", color: "var(--sla-ok)" },
];

interface ProductTableProps {
  products: ByProductRow[];
  /** The header's Product filter value: that row is emphasised and the others dimmed. */
  activeProduct?: string;
  /** Toggles the header Product filter. */
  onFocus: (value: string) => void;
  /** Drills to the items behind a count; no bucket means every open item of the product. */
  onDrill: (value: string, target?: { bucket: SlaBucket; clock: SlaClock }) => void;
}

/** Worst first: resolution violated, then at risk, both descending, then by name. */
function worstFirst(a: ByProductRow, b: ByProductRow): number {
  return (
    b.sla.resolution.violated - a.sla.resolution.violated ||
    b.sla.resolution.atRisk - a.sla.resolution.atRisk ||
    productLabel(a).localeCompare(productLabel(b))
  );
}

const issues = (n: number) => `${n} ${n === 1 ? "issue" : "issues"}`;

/** A drill count: always a button that opens the issue list, muted at zero. */
function DrillCount({ n, label, color, onClick }: { n: number; label: string; color?: string; onClick: () => void }) {
  return (
    <Box
      component="button"
      type="button"
      aria-label={`${label}: ${issues(n)}`}
      title={`Open ${issues(n)}`}
      onClick={onClick}
      sx={{
        background: "none",
        border: "none",
        p: "4px 0",
        textAlign: "center",
        fontFamily: MONO,
        fontSize: 14,
        fontWeight: 600,
        cursor: "pointer",
        color: n === 0 ? "var(--sla-fg3)" : (color ?? "var(--sla-fg)"),
        "&:hover, &:focus-visible": { textDecoration: "underline" },
      }}
    >
      {n}
    </Box>
  );
}

/** The product's name and repository as one button that filters the whole dashboard to it (or clears that filter). */
function NameFilter({ p, name, focused, onFocus }: { p: ByProductRow; name: string; focused: boolean; onFocus: () => void }) {
  return (
    // A native button for the name only: the row also holds the drill buttons, and a button cannot contain them.
    <Box
      component="button"
      type="button"
      onClick={onFocus}
      title={focused ? "Clear filter" : `Filter dashboard to ${name}`}
      aria-pressed={focused}
      aria-label={`Filter dashboard to ${name}`}
      sx={{ display: "flex", minWidth: 0, alignItems: "flex-start", gap: 0.75, background: "none", border: "none", p: 0, font: "inherit", color: "inherit", textAlign: "left", cursor: "pointer" }}
    >
      <Box component="span" aria-hidden sx={{ display: "inline-flex", mt: "3px", color: focused ? "var(--sla-primary)" : "var(--sla-fg3)" }}>
        <Funnel size={12} fill={focused ? "currentColor" : "none"} />
      </Box>
      <Box component="span" sx={{ minWidth: 0 }}>
        <Box sx={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", fontSize: 13.5, fontWeight: 600, letterSpacing: "-0.01em" }}>{name}</Box>
        <Box sx={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", fontSize: 11, color: "var(--sla-fg3)", fontFamily: MONO }}>
          {p.owner}/{p.repository}
        </Box>
      </Box>
    </Box>
  );
}

/** The product breakdown: one compact row per product, worst first, each count drillable. */
export function ProductTable({ products, activeProduct, onFocus, onDrill }: ProductTableProps) {
  const roomy = useBreakpointUp("sm");
  const sorted = [...products].sort(worstFirst);
  return (
    <Box component="section" aria-labelledby="product-breakdown-heading" sx={{ ...acrylicSurfaceSx, overflow: "hidden", borderRadius: "16px", border: "1px solid var(--sla-border)", boxShadow: "0 1px 2px rgba(17,24,39,.04)" }}>
      <Box sx={{ px: "22px", pb: 1.5, pt: 2.5 }}>
        <Box component="h2" id="product-breakdown-heading" sx={{ m: 0, fontSize: 15, fontWeight: 600, lineHeight: 1.2, letterSpacing: "-0.01em" }}>
          Product breakdown
        </Box>
        <Box sx={{ mt: 0.25, fontSize: 12.5, color: "var(--sla-fg3)" }}>Click a name to filter, a number to list issues.</Box>
      </Box>

      {roomy && (
        <Box
          sx={{
            display: "grid",
            gridTemplateColumns: COLUMNS,
            alignItems: "center",
            borderTop: "1px solid var(--sla-border-soft)",
            borderBottom: "1px solid var(--sla-border-soft)",
            bgcolor: "var(--sla-surface-muted)",
            px: "22px",
            py: 1.25,
            fontSize: 11,
            fontWeight: 600,
            textTransform: "uppercase",
            letterSpacing: "0.05em",
            color: "var(--sla-fg3)",
            textAlign: "center",
          }}
        >
          <Box component="span" sx={{ textAlign: "left" }}>Product</Box>
          {STATS.map((st) => (
            <span key={st.bucket}>{bucketLabel(st.bucket, "resolution")}</span>
          ))}
          <span>Open</span>
          <span />
        </Box>
      )}

      {sorted.map((p) => {
        const value = productFilterValue(p);
        const name = productLabel(p);
        const focused = activeProduct === value;
        const dim = activeProduct !== undefined && !focused;
        const ackOverdue = p.sla.acknowledgement.violated;
        const counts: { key: string; heading: string; n: number; label: string; color?: string; onClick: () => void }[] = [
          ...STATS.map((st) => ({
            key: st.bucket,
            heading: bucketLabel(st.bucket, "resolution"),
            n: p.sla.resolution[st.bucket],
            label: `${name} ${bucketLabel(st.bucket, "resolution").toLowerCase()}`,
            color: st.color,
            onClick: () => onDrill(value, { bucket: st.bucket, clock: "resolution" }),
          })),
          { key: "open", heading: "Open", n: p.open, label: `${name} open`, onClick: () => onDrill(value) },
        ];
        const ackChip = ackOverdue > 0 && (
          <Box
            component="button"
            type="button"
            aria-label={`${name} ack overdue: ${issues(ackOverdue)}`}
            title={`Open ${issues(ackOverdue)}`}
            onClick={() => onDrill(value, { bucket: "violated", clock: "acknowledgement" })}
            sx={{ background: "var(--sla-violated-tint)", border: "none", borderRadius: "6px", px: 1, py: "3px", fontSize: 11.5, fontWeight: 600, color: "var(--sla-violated)", cursor: "pointer", "&:hover, &:focus-visible": { textDecoration: "underline" } }}
          >
            {ackOverdue} ack overdue
          </Box>
        );
        return (
          <Box
            key={`${p.owner}/${p.repository}`}
            sx={{
              ...(roomy
                ? { display: "grid", gridTemplateColumns: COLUMNS, alignItems: "center", px: "22px", py: "6px" }
                : { display: "flex", flexDirection: "column", gap: 1, px: 2, py: 1.5 }),
              borderBottom: "1px solid var(--sla-border-soft)",
              "&:last-of-type": { borderBottom: "none" },
              opacity: dim ? 0.5 : 1,
              transition: "opacity 0.15s",
              bgcolor: focused ? "color-mix(in srgb, var(--sla-primary) 10%, transparent)" : "transparent",
              boxShadow: focused ? "inset 0 0 0 1px var(--sla-primary)" : "none",
            }}
          >
            <NameFilter p={p} name={name} focused={focused} onFocus={() => onFocus(value)} />
            {roomy ? (
              <>
                {counts.map((c) => (
                  <DrillCount key={c.key} n={c.n} label={c.label} color={c.color} onClick={c.onClick} />
                ))}
                <Box sx={{ textAlign: "right" }}>{ackChip}</Box>
              </>
            ) : (
              <>
                <Box sx={{ display: "grid", gridTemplateColumns: "repeat(4, minmax(0, 1fr))", gap: 0.5 }}>
                  {counts.map((c) => (
                    <Box key={c.key} sx={{ display: "flex", flexDirection: "column", alignItems: "center", minWidth: 0 }}>
                      <Box component="span" aria-hidden sx={{ fontSize: 10.5, fontWeight: 600, color: "var(--sla-fg3)", whiteSpace: "nowrap" }}>
                        {c.heading}
                      </Box>
                      <DrillCount n={c.n} label={c.label} color={c.color} onClick={c.onClick} />
                    </Box>
                  ))}
                </Box>
                {ackChip && <Box sx={{ display: "flex" }}>{ackChip}</Box>}
              </>
            )}
          </Box>
        );
      })}
    </Box>
  );
}
