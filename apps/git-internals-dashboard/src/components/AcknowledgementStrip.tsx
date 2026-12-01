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
import type { SlaBucket } from "@api/types";
import { acrylicSurfaceSx } from "@lib/surfaces";

const MONO = "var(--font-mono)";

interface AcknowledgementStripProps {
  overdue: number;
  dueSoon: number;
  onTrack: number;
  paused: number;
  onDrill: (bucket: Extract<SlaBucket, "violated" | "atRisk" | "onTrack" | "paused">) => void;
}

/** One count of the strip: a drill button, or plain muted text at zero. */
function StripCount({ n, label, color, onClick }: { n: number; label: string; color: string; onClick: () => void }) {
  if (n === 0) {
    return (
      <Box component="span" sx={{ fontSize: 13, color: "var(--sla-fg3)" }}>
        0 {label}
      </Box>
    );
  }
  return (
    <Box
      component="button"
      type="button"
      title={`Open ${n} ${n === 1 ? "issue" : "issues"}`}
      onClick={onClick}
      sx={{ background: "none", border: "none", p: 0, font: "inherit", fontSize: 13, fontWeight: 600, color, cursor: "pointer", "&:hover, &:focus-visible": { textDecoration: "underline" } }}
    >
      <Box component="span" sx={{ fontFamily: MONO }}>{n}</Box> {label}
    </Box>
  );
}

/**
 * The secondary acknowledgement signal under the hero: every issue still
 * awaiting acknowledgement, split into overdue, due soon, on track and (only
 * when there are any) paused. Prominent only when something is overdue or about
 * to be; quiet when nothing is awaiting acknowledgement.
 */
export function AcknowledgementStrip({ overdue, dueSoon, onTrack, paused, onDrill }: AcknowledgementStripProps) {
  const quiet = overdue + dueSoon + onTrack + paused === 0;
  const accent = overdue > 0 ? "var(--sla-violated)" : dueSoon > 0 ? "var(--sla-at-risk)" : null;
  return (
    <Box
      component="section"
      aria-label="Acknowledgement"
      sx={{
        ...acrylicSurfaceSx,
        display: "flex",
        flexWrap: "wrap",
        alignItems: "center",
        columnGap: "14px",
        rowGap: "2px",
        borderRadius: "12px",
        px: "18px",
        py: "9px",
        fontSize: 13,
        border: `1px solid ${accent ? `color-mix(in srgb, ${accent} 35%, transparent)` : "var(--sla-border)"}`,
        ...(accent && { bgcolor: overdue > 0 ? "var(--sla-violated-tint)" : "var(--sla-at-risk-tint)" }),
      }}
    >
      {quiet ? (
        <Box component="span" sx={{ color: "var(--sla-fg3)" }}>No open issues awaiting acknowledgement</Box>
      ) : (
        <>
          <Box component="span" sx={{ fontWeight: 600, color: "var(--sla-fg2)" }}>Awaiting acknowledgement:</Box>
          <Box component="span" sx={{ display: "inline-flex", flexWrap: "wrap", columnGap: "14px", rowGap: "2px" }}>
            <StripCount n={overdue} label="overdue" color="var(--sla-violated)" onClick={() => onDrill("violated")} />
            <StripCount n={dueSoon} label="due soon" color="var(--sla-at-risk)" onClick={() => onDrill("atRisk")} />
            <StripCount n={onTrack} label="on track" color="var(--sla-fg2)" onClick={() => onDrill("onTrack")} />
            {paused > 0 && <StripCount n={paused} label="paused" color="var(--sla-fg2)" onClick={() => onDrill("paused")} />}
          </Box>
        </>
      )}
    </Box>
  );
}
