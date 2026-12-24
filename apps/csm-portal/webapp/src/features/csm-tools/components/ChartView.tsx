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

import { Box, Typography } from "@wso2/oxygen-ui";
import { useEffect, useState, type JSX, type RefObject } from "react";
import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  Cell,
  Line,
  LineChart,
  Pie,
  PieChart,
  Scatter,
  ScatterChart,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import {
  baselineMax,
  baselineMin,
  categoryRows,
  gridColor,
  hexToRgba,
  legendEntries,
  seriesKey,
  type ChartType,
  type ParsedChart,
} from "@features/csm-tools/utils/chartData";
import type { LegendPosition } from "@features/csm-tools/utils/chartExport";

/** How a chart looks. Every colour is a literal hex so the same chart can be drawn to a PNG. */
export interface ChartAppearance {
  title: string;
  showLegend: boolean;
  showGrid: boolean;
  smooth: boolean;
  legendPos: LegendPosition;
  fontSize: number;
  bg: string;
  text: string;
  xLabel: string;
  yLabel: string;
  yMin: number | null;
  yMax: number | null;
  colors: readonly string[];
}

interface ChartViewProps {
  type: ChartType;
  parsed: ParsedChart;
  appearance: ChartAppearance;
  /** Height of the plot, in pixels. */
  height: number;
  /** Receives the element that holds the chart's SVG, for export. */
  hostRef: RefObject<HTMLDivElement | null>;
}

const LEGEND_FLEX = { top: "column", bottom: "column-reverse", left: "row", right: "row-reverse" } as const;

/** Used when the box has no measured width yet (before layout, or without a browser). */
const FALLBACK_WIDTH_PX = 640;

function useElementWidth(ref: RefObject<HTMLElement | null>): number {
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return undefined;
    const observer = new ResizeObserver(([entry]) => setWidth(Math.floor(entry.contentRect.width)));
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref]);
  return width;
}

function describeChart(type: ChartType, parsed: ParsedChart, title: string): string {
  const what = parsed.kind === "category" ? `${parsed.labels.length} categories, ${parsed.series.length} series`
    : parsed.kind === "single" ? `${parsed.labels.length} slices`
    : `${parsed.points.length} points`;
  const name = CHART_TYPE_NAMES[type];
  return `${name} chart${title ? `: ${title}` : ""}. ${what}.`;
}

const CHART_TYPE_NAMES: Record<ChartType, string> = {
  bar: "Bar",
  horizontalBar: "Horizontal bar",
  line: "Line",
  area: "Area",
  pie: "Pie",
  doughnut: "Doughnut",
  scatter: "Scatter",
};

/**
 * One chart on its own background with a title and a legend, drawn with
 * Recharts. The legend and title are page elements here; the PNG export draws
 * them itself (see `renderChartPng`).
 */
export default function ChartView({ type, parsed, appearance, height, hostRef }: ChartViewProps): JSX.Element {
  const { title, showLegend, legendPos, fontSize, bg, text, colors } = appearance;
  const width = useElementWidth(hostRef) || FALLBACK_WIDTH_PX;
  const entries = legendEntries(parsed, colors);
  const sideLegend = legendPos === "left" || legendPos === "right";
  const legend = showLegend ? (
    <Box
      component="ul"
      aria-label="Legend"
      sx={{
        listStyle: "none",
        m: 0,
        p: 1.5,
        display: "flex",
        flexDirection: sideLegend ? "column" : "row",
        flexWrap: "wrap",
        justifyContent: "center",
        gap: sideLegend ? 0.75 : 2,
        color: text,
        fontSize,
      }}
    >
      {entries.map((entry, i) => (
        <Box component="li" key={`${i}-${entry.label}`} sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
          <Box aria-hidden sx={{ width: 10, height: 10, flexShrink: 0, bgcolor: entry.color }} />
          {entry.label}
        </Box>
      ))}
    </Box>
  ) : null;

  return (
    <Box sx={{ bgcolor: bg, color: text, borderRadius: 1, border: 1, borderColor: "divider", p: 1 }}>
      {title && (
        <Typography
          variant="subtitle1"
          component="h3"
          sx={{ textAlign: "center", fontWeight: 600, color: text, fontSize: fontSize + 4, pt: 1 }}
        >
          {title}
        </Typography>
      )}
      <Box
        sx={{
          display: "flex",
          flexDirection: LEGEND_FLEX[legendPos],
          alignItems: sideLegend ? "center" : "stretch",
        }}
      >
        {legend}
        <Box sx={{ flex: 1, minWidth: 0 }}>
          <Box
            ref={hostRef}
            role="img"
            aria-label={describeChart(type, parsed, title)}
            sx={{ width: "100%", height, overflow: "hidden" }}
          >
            <Plot type={type} parsed={parsed} appearance={appearance} width={width} height={height} />
          </Box>
        </Box>
      </Box>
    </Box>
  );
}

interface PlotProps {
  type: ChartType;
  parsed: ParsedChart;
  appearance: ChartAppearance;
  width: number;
  height: number;
}

function Plot({ type, parsed, appearance, width, height }: PlotProps): JSX.Element {
  const { showGrid, smooth, fontSize, bg, text, xLabel, yLabel, yMin, yMax, colors } = appearance;
  const color = (i: number): string => colors[i % colors.length];
  const grid = gridColor(bg, text);
  const tick = { fill: text, fontSize };
  const margin = { top: 8, right: 16, bottom: 4, left: 4 };
  const tooltip = (
    <Tooltip
      isAnimationActive={false}
      contentStyle={{ backgroundColor: bg, borderColor: grid, color: text, fontSize }}
      labelStyle={{ color: text }}
      itemStyle={{ color: text }}
    />
  );
  const axisLabel = (value: string, vertical: boolean) =>
    value
      ? vertical
        ? { value, angle: -90, position: "insideLeft" as const, style: { textAnchor: "middle" as const, fill: text, fontSize } }
        : { value, position: "insideBottom" as const, offset: 0, style: { fill: text, fontSize } }
      : undefined;
  const valueDomain: [number | "auto", number | "auto"] = [yMin ?? baselineMin(type, parsed), yMax ?? baselineMax(type, parsed)];
  const xAxisHeight = xLabel ? fontSize * 3.4 : undefined;
  const valueAxisWidth = yLabel ? 40 + fontSize * 2 : undefined;

  if (parsed.kind === "single") {
    const data = parsed.labels.map((name, i) => ({ name, value: parsed.values[i] }));
    return (
      <PieChart width={width} height={height} margin={margin}>
        {tooltip}
        <Pie
          data={data}
          dataKey="value"
          nameKey="name"
          innerRadius={type === "doughnut" ? "55%" : 0}
          outerRadius="80%"
          stroke={bg}
          strokeWidth={2}
          isAnimationActive={false}
        >
          {data.map((d, i) => (
            <Cell key={`${i}-${d.name}`} fill={color(i)} />
          ))}
        </Pie>
      </PieChart>
    );
  }

  if (parsed.kind === "scatter") {
    return (
      <ScatterChart width={width} height={height} margin={margin}>
        {showGrid && <CartesianGrid stroke={grid} />}
        <XAxis type="number" dataKey="x" name="X" tick={tick} stroke={text} height={xAxisHeight} label={axisLabel(xLabel, false)} />
        <YAxis type="number" dataKey="y" name="Y" tick={tick} stroke={text} domain={valueDomain} width={valueAxisWidth} label={axisLabel(yLabel, true)} />
        {tooltip}
        <Scatter
          data={parsed.points}
          fill={hexToRgba(color(0), 0.75)}
          stroke={color(0)}
          isAnimationActive={false}
        />
      </ScatterChart>
    );
  }

  const rows = categoryRows(parsed);
  const horizontal = type === "horizontalBar";
  const longestLabel = parsed.labels.reduce((longest, l) => Math.max(longest, l.length), 1);
  const categoryWidth = Math.min(180, longestLabel * fontSize * 0.6 + 24) + (xLabel ? fontSize * 1.6 : 0);
  const xAxis = horizontal ? (
    <XAxis type="number" tick={tick} stroke={text} domain={valueDomain} height={yLabel ? fontSize * 3.4 : undefined} label={axisLabel(yLabel, false)} />
  ) : (
    <XAxis dataKey="label" tick={tick} stroke={text} height={xAxisHeight} label={axisLabel(xLabel, false)} />
  );
  const yAxis = horizontal ? (
    <YAxis type="category" dataKey="label" tick={tick} stroke={text} width={categoryWidth} label={axisLabel(xLabel, true)} />
  ) : (
    <YAxis tick={tick} stroke={text} domain={valueDomain} width={valueAxisWidth} label={axisLabel(yLabel, true)} />
  );
  const chartProps = { width, height, data: rows, margin };
  const lineType = smooth ? "monotone" : "linear";

  if (type === "line") {
    return (
      <LineChart {...chartProps}>
        {showGrid && <CartesianGrid stroke={grid} />}
        {xAxis}
        {yAxis}
        {tooltip}
        {parsed.series.map((s, i) => (
          <Line key={seriesKey(i)} name={s.name} dataKey={seriesKey(i)} type={lineType} stroke={color(i)} strokeWidth={2} dot={{ r: 4, fill: color(i) }} isAnimationActive={false} />
        ))}
      </LineChart>
    );
  }

  if (type === "area") {
    return (
      <AreaChart {...chartProps}>
        {showGrid && <CartesianGrid stroke={grid} />}
        {xAxis}
        {yAxis}
        {tooltip}
        {parsed.series.map((s, i) => (
          <Area key={seriesKey(i)} name={s.name} dataKey={seriesKey(i)} type={lineType} stroke={color(i)} strokeWidth={2} fill={color(i)} fillOpacity={0.15} dot={{ r: 4, fill: color(i) }} isAnimationActive={false} />
        ))}
      </AreaChart>
    );
  }

  return (
    <BarChart {...chartProps} layout={horizontal ? "vertical" : "horizontal"}>
      {showGrid && <CartesianGrid stroke={grid} />}
      {xAxis}
      {yAxis}
      {tooltip}
      {parsed.series.map((s, i) => (
        <Bar
          key={seriesKey(i)}
          name={s.name}
          dataKey={seriesKey(i)}
          fill={hexToRgba(color(i), 0.85)}
          stroke={color(i)}
          radius={horizontal ? [0, 4, 4, 0] : [4, 4, 0, 0]}
          isAnimationActive={false}
        />
      ))}
    </BarChart>
  );
}
