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
import { SparkLine } from "@components/SparkLine";
import { useBreakpointUp } from "@lib/layout";
import { acrylicSurfaceSx } from "@lib/surfaces";

const MONO = "var(--font-mono)";

interface HeroCardProps {
  label: string; // e.g. "Resolution SLA violated"
  /** Tooltip of the clickable tile, e.g. "View violated resolution issues". */
  drillTitle?: string;
  /** A count where up is not bad (e.g. on Product Team side): the delta takes a neutral colour. */
  neutralDelta?: boolean;
  n: number;
  delta: number; // today - yesterday
  spark: number[];
  accent: string; // CSS color when non-zero
  onClick?: () => void;
}

// Delta semantics: more violations/at-risk than yesterday is bad (red up); fewer is good (green down). A neutral delta has no good or bad direction.
function Delta({ delta, neutral }: { delta: number; neutral?: boolean }) {
  if (delta === 0) {
    return (
      <Box component="span" sx={{ fontWeight: 600, color: "var(--sla-fg3)" }}>
        • 0
      </Box>
    );
  }
  const up = delta > 0;
  return (
    <Box component="span" sx={{ fontWeight: 600, color: neutral ? "var(--sla-fg2)" : up ? "var(--sla-violated)" : "var(--sla-ok)" }}>
      {up ? "▲" : "▼"} {up ? "+" : ""}
      {delta}
    </Box>
  );
}

/** One hero-bar stat tile: a big number, its spark line, and yesterday's delta. With onClick the whole tile is the button. */
export function HeroCard({ label, drillTitle, neutralDelta, n, delta, spark, accent, onClick }: HeroCardProps) {
  // Below sm the tile is a compact column: the label and the number only.
  const roomy = useBreakpointUp("sm");
  const isZero = n === 0;
  const numColor = isZero ? "var(--sla-ok)" : accent;
  const topBorder = isZero ? "var(--sla-ok)" : accent;

  return (
    <Box
      component={onClick ? "button" : "div"}
      type={onClick ? "button" : undefined}
      onClick={onClick}
      title={onClick ? (drillTitle ?? `View ${label.toLowerCase()} issues`) : undefined}
      sx={{
        ...acrylicSurfaceSx,
        display: "flex",
        flexDirection: "column",
        width: "100%",
        font: "inherit",
        color: "inherit",
        textAlign: "left",
        borderRadius: "16px",
        border: "1px solid var(--sla-border)",
        p: roomy ? "12px 16px" : "10px 10px",
        boxShadow: "0 1px 2px rgba(17,24,39,.04)",
        borderTopWidth: 3,
        borderTopColor: topBorder,
        borderTopStyle: "solid",
        ...(onClick && {
          cursor: "pointer",
          transition: "box-shadow 0.15s",
          "&:hover": { boxShadow: "0 2px 8px rgba(17,24,39,.12)" },
        }),
      }}
    >
      <Box component="span" sx={{ display: "block", ...(roomy ? { whiteSpace: "nowrap", fontSize: 13 } : { fontSize: 11.5, lineHeight: 1.2 }), fontWeight: 600, color: "var(--sla-fg2)" }}>
        {label}
      </Box>

      <Box component="span" sx={{ mt: "auto", pt: 0.5, display: "flex", alignItems: "flex-end", justifyContent: "space-between" }}>
        <Box component="span" sx={{ display: "flex", alignItems: "baseline", gap: "10px" }}>
          <Box component="span" sx={{ lineHeight: 0.9, letterSpacing: "-0.02em", fontFamily: MONO, fontSize: roomy ? 40 : 28, fontWeight: 600, color: numColor }}>
            {n}
          </Box>
          {isZero && roomy && (
            <Box
              component="span"
              sx={{ display: "inline-flex", alignItems: "center", gap: 0.5, fontSize: 12, fontWeight: 600, color: "var(--sla-ok)" }}
            >
              ✓ at target
            </Box>
          )}
        </Box>
        {roomy && <SparkLine points={spark} color={numColor} />}
      </Box>

      {roomy && (
        <Box component="span" sx={{ mt: 0.75, display: "flex", alignItems: "center", gap: 0.75, fontSize: 12, color: "var(--sla-fg3)" }}>
          <Delta delta={delta} neutral={neutralDelta} />
          <span>vs. yesterday</span>
        </Box>
      )}
    </Box>
  );
}
