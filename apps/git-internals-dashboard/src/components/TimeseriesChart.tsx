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
import { LineChart, Line, XAxis, YAxis, CartesianGrid, Tooltip, ResponsiveContainer, ReferenceLine } from "recharts";
import { Box } from "@mui/material";
import { Funnel } from "@wso2/oxygen-ui-icons-react";
import { useTimeseries } from "@api/hooks";
import type { SlaClock, TimeseriesMetric } from "@api/types";
import { ErrorState } from "@components/ErrorState";
import { Segmented } from "@components/Segmented";
import { errorMessage } from "@lib/apiError";
import { SLA_CLOCK_LABEL } from "@lib/sla";
import { markerIndexes, overlapStyles } from "@lib/trend";
import { formatShortDate } from "@lib/time";
import { acrylicSurfaceSx } from "@lib/surfaces";

const MONO = "var(--font-mono)";

const METRICS: { value: TimeseriesMetric; label: string }[] = [
  { value: "violated", label: "Violated" },
  { value: "atRisk", label: "At risk" },
  { value: "open", label: "All" },
];
const WINDOWS = [30, 60, 90] as const;
const CLOCK_OPTIONS: { value: SlaClock; label: string }[] = [
  { value: "resolution", label: SLA_CLOCK_LABEL.resolution },
  { value: "acknowledgement", label: SLA_CLOCK_LABEL.acknowledgement },
];

interface TimeseriesChartProps {
  products?: string[];
  clock: SlaClock;
  onClockChange: (clock: SlaClock) => void;
  /** A series' colour by its key (a tier), from the tier's position in the API's tier list. */
  colorOf: (priority: string | null) => string;
  activePriority?: string;
  onPriorityFilter: (priority: string) => void;
}

/** Per-priority SLA metric line chart, with clock/metric/window toggles and a clickable legend. */
export function TimeseriesChart({ products, clock, onClockChange, colorOf, activePriority, onPriorityFilter }: TimeseriesChartProps) {
  const [metric, setMetric] = useState<TimeseriesMetric>("violated");
  const [days, setDays] = useState<number>(30);

  // The open count has no clock; the API takes one only for the SLA metrics.
  const { data, isLoading, isPlaceholderData, isError, error, refetch } = useTimeseries({
    products,
    metric,
    days,
    groupBy: "priority",
    clock: metric === "open" ? undefined : clock,
  });

  const chartData =
    data?.dates.map((date, i) => {
      const row: Record<string, string | number> = { date: formatShortDate(date) };
      for (const s of data.series) row[s.key] = s.points[i] ?? 0;
      return row;
    }) ?? [];

  // Series with exactly the same values would draw as one line: those get
  // markers and a dash slot each so every one stays visible.
  const overlaps = overlapStyles(data?.series ?? []);

  // Last point in the series' window, for the legend's trailing number.
  const last = (key: string) => {
    const s = data?.series.find((x) => x.key === key);
    return s ? s.points[s.points.length - 1] ?? 0 : 0;
  };

  return (
    <Box sx={{ ...acrylicSurfaceSx, display: "flex", flexDirection: "column", borderRadius: "16px", border: "1px solid var(--sla-border)", px: "22px", py: 2.5, boxShadow: "0 1px 2px rgba(17,24,39,.04)" }}>
      <Box sx={{ display: "flex", flexWrap: "wrap", alignItems: "flex-start", justifyContent: "space-between", gap: 1.5 }}>
        <Box component="h2" sx={{ m: 0, fontSize: 15, fontWeight: 600, lineHeight: 1.2, letterSpacing: "-0.01em" }}>
          Trend
        </Box>
        <Box sx={{ display: "flex", flexWrap: "wrap", gap: 1 }}>
          <Segmented
            ariaLabel="Trend SLA clock"
            options={CLOCK_OPTIONS}
            value={clock}
            onChange={onClockChange}
            disabled={metric === "open"}
            title={metric === "open" ? "Open issues are not per clock" : undefined}
          />
          <Segmented ariaLabel="Trend metric" options={METRICS} value={metric} onChange={(v) => setMetric(v)} />
          <Segmented ariaLabel="Trend window" options={WINDOWS.map((w) => ({ value: w, label: `${w}d` }))} value={days} onChange={(v) => setDays(v)} />
        </Box>
      </Box>

      {/* Dimmed while the previous selection's lines are held as placeholder data, so they are not read as current under the new title. */}
      <Box aria-busy={isPlaceholderData} sx={{ mt: 2, height: 188, opacity: isPlaceholderData ? 0.4 : 1, transition: "opacity 0.15s" }}>
        {isError && !data ? (
          <Box sx={{ display: "flex", height: "100%", alignItems: "center", justifyContent: "center" }}>
            <ErrorState compact message={errorMessage(error, "Failed to load the chart")} onRetry={() => void refetch()} />
          </Box>
        ) : isLoading ? (
          <Box sx={{ display: "flex", height: "100%", alignItems: "center", justifyContent: "center", fontSize: 12, color: "var(--sla-fg3)" }}>
            Loading…
          </Box>
        ) : (
          <ResponsiveContainer width="100%" height="100%">
            <LineChart data={chartData} margin={{ top: 6, right: 22, bottom: 0, left: -22 }}>
              <CartesianGrid horizontal vertical={false} stroke="var(--sla-border-soft)" />
              <ReferenceLine y={0} stroke="var(--sla-border)" />
              <XAxis
                dataKey="date"
                tick={{ fontSize: 10, fill: "var(--sla-no-sla)", fontFamily: MONO }}
                axisLine={false}
                tickLine={false}
                tickMargin={8}
                minTickGap={40}
                interval="preserveStartEnd"
              />
              <YAxis
                allowDecimals={false}
                tick={{ fontSize: 10, fill: "var(--sla-no-sla)", fontFamily: MONO }}
                axisLine={false}
                tickLine={false}
                width={48}
              />
              {/* Recharts' Tooltip wrapper ships its own inline default
                  (opaque white background) — contentStyle must explicitly
                  override it or that default wins. Matches Oxygen UI's own
                  MuiPopover/MuiAutocomplete overlay treatment (background.paper
                  + blur.medium), not the page-level acrylic card surface. */}
              <Tooltip
                contentStyle={{
                  fontSize: 12,
                  borderRadius: 10,
                  border: "1px solid var(--sla-border)",
                  backgroundColor: "var(--sla-overlay)",
                  backdropFilter: "var(--sla-overlay-blur)",
                  WebkitBackdropFilter: "var(--sla-overlay-blur)",
                }}
                labelStyle={{ color: "var(--sla-fg2)" }}
              />
              {data?.series.map((s) => {
                const focused = !activePriority || s.key === activePriority;
                const overlap = overlaps.get(s.key);
                const color = colorOf(s.key);
                const marked = markerIndexes(s.points);
                const radius = overlap?.markerRadius ?? 3;
                return (
                  <Line
                    key={s.key}
                    type="monotone"
                    dataKey={s.key}
                    name={s.label}
                    stroke={color}
                    strokeWidth={s.key === activePriority ? 3 : 2}
                    strokeOpacity={focused ? 1 : 0.13}
                    dot={({ key, index, cx, cy }) =>
                      marked.has(index ?? -1) && cx != null && cy != null ? (
                        <circle key={key} cx={cx} cy={cy} r={radius} fill={color} stroke={color} fillOpacity={overlap ? 0.35 : 1} />
                      ) : (
                        <g key={key} />
                      )
                    }
                    strokeDasharray={overlap?.dashArray}
                    strokeDashoffset={overlap?.dashOffset}
                    isAnimationActive={false}
                  />
                );
              })}
            </LineChart>
          </ResponsiveContainer>
        )}
      </Box>

      {data && data.series.length > 0 && (
        <Box sx={{ mt: 1.75, display: "flex", flexWrap: "wrap", gap: 2, borderTop: "1px solid var(--sla-border-soft)", pt: 1.75 }}>
          {data.series.map((s) => {
            const dim = activePriority && activePriority !== s.key;
            const pressed = activePriority === s.key;
            const color = colorOf(s.key);
            return (
              <Box
                key={s.key}
                component="button"
                type="button"
                onClick={() => onPriorityFilter(pressed ? "" : s.key)}
                title={pressed ? "Clear filter" : `Filter dashboard to ${s.label}`}
                aria-pressed={pressed}
                aria-label={`Filter dashboard to ${s.label}`}
                sx={{ display: "flex", alignItems: "center", gap: 0.75, fontSize: 12, color: "var(--sla-fg2)", transition: "opacity 0.15s", opacity: dim ? 0.4 : 1, background: "none", border: "none", cursor: "pointer", p: 0 }}
              >
                <Funnel size={11} aria-hidden fill={pressed ? "currentColor" : "none"} />
                <Box component="span" sx={{ height: 3, width: 16, borderRadius: "2px", bgcolor: color }} />
                {s.label}{" "}
                <Box component="b" sx={{ fontWeight: 600, fontFamily: MONO, color }}>
                  {last(s.key)}
                </Box>
              </Box>
            );
          })}
        </Box>
      )}
    </Box>
  );
}
