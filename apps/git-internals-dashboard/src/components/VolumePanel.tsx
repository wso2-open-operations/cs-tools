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
import type { PriorityTier, VolumeEntry } from "@api/types";
import { productLabel } from "@lib/filters";
import { tierLabel } from "@lib/palette";
import { formatShortDate } from "@lib/time";

const MONO = "var(--font-mono)";

interface VolumePanelProps {
  item: VolumeEntry;
  /** The API's ordered tier list; bars stack in this order, then "no priority". */
  tiers: PriorityTier[];
  colorOf: (priority: string | null) => string;
  maxWeek: number; // shared across panels for a comparable y-scale
  /** The dashboard is filtered to this panel's product; the header button then clears that filter. */
  active?: boolean;
  onFilter: () => void;
}

/** One product's 12-week new-issue volume bar chart, by priority. */
export function VolumePanel({ item, tiers, colorOf, maxWeek, active = false, onFilter }: VolumePanelProps) {
  const stack: (string | null)[] = [...tiers.map((t) => t.priority), null];
  const max = Math.max(1, maxWeek);
  const name = productLabel(item);
  const yTicks = [max, Math.round(max / 2), 0];

  return (
    <Box sx={{ borderRadius: "12px", border: "1px solid var(--sla-border-soft)", bgcolor: "color-mix(in srgb, var(--sla-fg) 3%, transparent)", px: 2, py: 1.75 }}>
      <Box sx={{ mb: 1.5, display: "flex", alignItems: "baseline", justifyContent: "space-between" }}>
        <Box
          component="button"
          type="button"
          onClick={onFilter}
          title={active ? "Clear filter" : `Filter dashboard to ${name}`}
          aria-pressed={active}
          aria-label={`Filter dashboard to ${name}`}
          sx={{ display: "inline-flex", alignItems: "center", gap: 0.75, fontSize: 13, fontWeight: 600, color: active ? "var(--sla-primary)" : "inherit", transition: "color 0.15s", background: "none", border: "none", cursor: "pointer", p: 0, "&:hover": { color: "var(--sla-primary)" } }}
        >
          <Funnel size={12} aria-hidden fill={active ? "currentColor" : "none"} />
          {name}
        </Box>
        <Box component="span" sx={{ fontSize: 11.5, color: "var(--sla-fg3)", fontFamily: MONO }}>
          {item.total} total
        </Box>
      </Box>

      <Box sx={{ display: "flex", gap: 1 }}>
        <Box sx={{ display: "flex", height: 96, flexDirection: "column", justifyContent: "space-between", textAlign: "right", fontSize: 9.5, color: "var(--sla-no-sla)", fontFamily: MONO }}>
          {yTicks.map((t, i) => (
            <span key={i}>{t}</span>
          ))}
        </Box>

        <Box sx={{ minWidth: 0, flex: 1 }}>
          <Box sx={{ display: "flex", height: 96, alignItems: "flex-end", gap: 0.5, borderBottom: "1px solid var(--sla-border)" }}>
            {item.weeks.map((w, i) => (
              <Box
                key={i}
                title={`Week of ${formatShortDate(w.weekStart)} · ${w.total} created`}
                sx={{ display: "flex", height: "100%", flex: 1, flexDirection: "column-reverse", overflow: "hidden", borderTopLeftRadius: "3px", borderTopRightRadius: "3px" }}
              >
                {stack.map((priority) => {
                  const n = w.byPriority.find((b) => b.priority === priority)?.n ?? 0;
                  if (n <= 0) return null;
                  return (
                    <Box
                      key={priority ?? "none"}
                      title={`${tierLabel(priority)} · ${n} created`}
                      sx={{ height: `${(n / max) * 100}%`, bgcolor: colorOf(priority) }}
                    />
                  );
                })}
              </Box>
            ))}
          </Box>

          <Box sx={{ mt: 0.75, display: "flex", gap: 0.5 }}>
            {item.weeks.map((w, i) => (
              <Box key={i} component="span" sx={{ flex: 1, textAlign: "center", fontSize: 9, lineHeight: 1.2, color: "var(--sla-no-sla)", fontFamily: MONO }}>
                {i % 3 === 0 || i === item.weeks.length - 1 ? formatShortDate(w.weekStart) : ""}
              </Box>
            ))}
          </Box>
          <Box sx={{ mt: 0.5, textAlign: "center", fontSize: 10, letterSpacing: "0.05em", color: "var(--sla-no-sla)" }}>Week beginning →</Box>
        </Box>
      </Box>
    </Box>
  );
}
