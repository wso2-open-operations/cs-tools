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

export type LegendPosition = "top" | "bottom" | "left" | "right";

export const LEGEND_POSITIONS: ReadonlyArray<LegendPosition> = ["top", "bottom", "left", "right"];

const LEGEND_MARKER_PX = 10;
const LEGEND_GAP_PX = 16;
const LEGEND_PAD_PX = 12;

export interface LegendItemSize {
  /** Width of the label text at the legend font. */
  textWidth: number;
}

export interface LegendLayout {
  /** Where each item's marker starts, relative to the legend's top-left corner. */
  positions: Array<{ x: number; y: number }>;
  width: number;
  height: number;
}

/**
 * Places legend entries for the exported image. Top and bottom flow left to
 * right and wrap at `availableWidth`; left and right are one column.
 */
export function legendLayout(
  items: LegendItemSize[],
  position: LegendPosition,
  availableWidth: number,
  fontSize: number,
): LegendLayout {
  const rowHeight = Math.round(fontSize * 1.6);
  const itemWidth = (item: LegendItemSize): number => LEGEND_MARKER_PX + 6 + item.textWidth;
  if (items.length === 0) return { positions: [], width: 0, height: 0 };

  if (position === "left" || position === "right") {
    const widest = Math.max(...items.map(itemWidth));
    return {
      positions: items.map((_, i) => ({ x: LEGEND_PAD_PX, y: LEGEND_PAD_PX + i * rowHeight })),
      width: widest + LEGEND_PAD_PX * 2,
      height: items.length * rowHeight + LEGEND_PAD_PX * 2,
    };
  }

  const positions: Array<{ x: number; y: number }> = [];
  let x = LEGEND_PAD_PX;
  let row = 0;
  for (const item of items) {
    const w = itemWidth(item);
    if (x > LEGEND_PAD_PX && x + w + LEGEND_PAD_PX > availableWidth) {
      x = LEGEND_PAD_PX;
      row++;
    }
    positions.push({ x, y: LEGEND_PAD_PX / 2 + row * rowHeight });
    x += w + LEGEND_GAP_PX;
  }
  return { positions, width: availableWidth, height: (row + 1) * rowHeight + LEGEND_PAD_PX };
}

/** The chart's SVG as a standalone document, sized from its own width and height. */
export function serializeSvg(svg: SVGSVGElement): { markup: string; width: number; height: number } {
  const width = parseFloat(svg.getAttribute("width") ?? "") || svg.getBoundingClientRect().width;
  const height = parseFloat(svg.getAttribute("height") ?? "") || svg.getBoundingClientRect().height;
  const clone = svg.cloneNode(true) as SVGSVGElement;
  clone.setAttribute("xmlns", "http://www.w3.org/2000/svg");
  clone.setAttribute("width", String(width));
  clone.setAttribute("height", String(height));
  clone.setAttribute("font-family", "sans-serif");
  return { markup: new XMLSerializer().serializeToString(clone), width, height };
}

export interface ChartImageOptions {
  svg: SVGSVGElement;
  title: string;
  legend: Array<{ label: string; color: string }>;
  legendPosition: LegendPosition;
  showLegend: boolean;
  background: string;
  textColor: string;
  fontSize: number;
}

const EXPORT_SCALE = 2;

function loadSvg(markup: string): Promise<HTMLImageElement> {
  const url = URL.createObjectURL(new Blob([markup], { type: "image/svg+xml;charset=utf-8" }));
  return new Promise((resolve, reject) => {
    const image = new Image();
    image.onload = () => {
      URL.revokeObjectURL(url);
      resolve(image);
    };
    image.onerror = () => {
      URL.revokeObjectURL(url);
      reject(new Error("Could not draw the chart."));
    };
    image.src = url;
  });
}

/**
 * A PNG of the chart as shown: background, title, the SVG and the legend
 * (which the chart library draws as page elements, not inside the SVG, so it
 * is drawn here). Everything is drawn from data already in the page.
 */
export async function renderChartPng(options: ChartImageOptions): Promise<Blob> {
  const { svg, title, legend, legendPosition, showLegend, background, textColor, fontSize } = options;
  const { markup, width: chartW, height: chartH } = serializeSvg(svg);
  const image = await loadSvg(markup);

  const canvas = document.createElement("canvas");
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error("Export is not supported in this browser.");

  ctx.font = `${fontSize}px sans-serif`;
  const items = showLegend ? legend : [];
  const layout = legendLayout(
    items.map((item) => ({ textWidth: ctx.measureText(item.label).width })),
    legendPosition,
    chartW,
    fontSize,
  );
  const titleBand = title ? Math.round((fontSize + 4) * 1.8) : 0;
  const sideLegend = legendPosition === "left" || legendPosition === "right";
  const totalW = chartW + (sideLegend ? layout.width : 0);
  // A side legend sits beside the plot, so it may be taller than the plot; top and bottom ones add to it.
  const totalH = titleBand + (sideLegend ? Math.max(chartH, layout.height) : chartH + layout.height);

  canvas.width = totalW * EXPORT_SCALE;
  canvas.height = totalH * EXPORT_SCALE;
  ctx.scale(EXPORT_SCALE, EXPORT_SCALE);
  ctx.fillStyle = background;
  ctx.fillRect(0, 0, totalW, totalH);

  if (title) {
    ctx.fillStyle = textColor;
    ctx.font = `600 ${fontSize + 4}px sans-serif`;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillText(title, totalW / 2, titleBand / 2, totalW - 16);
  }

  const chartX = showLegend && legendPosition === "left" ? layout.width : 0;
  const chartY = titleBand + (showLegend && legendPosition === "top" ? layout.height : 0);
  ctx.drawImage(image, chartX, chartY, chartW, chartH);

  if (items.length > 0) {
    const originX = legendPosition === "right" ? chartW : 0;
    const originY = legendPosition === "bottom" ? titleBand + chartH : titleBand;
    ctx.font = `${fontSize}px sans-serif`;
    ctx.textAlign = "left";
    ctx.textBaseline = "middle";
    items.forEach((item, i) => {
      const at = layout.positions[i];
      const rowHeight = Math.round(fontSize * 1.6);
      const cy = originY + at.y + rowHeight / 2;
      ctx.fillStyle = item.color;
      ctx.fillRect(originX + at.x, cy - LEGEND_MARKER_PX / 2, LEGEND_MARKER_PX, LEGEND_MARKER_PX);
      ctx.fillStyle = textColor;
      ctx.fillText(item.label, originX + at.x + LEGEND_MARKER_PX + 6, cy);
    });
  }

  return new Promise((resolve, reject) => {
    canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error("Export failed in this browser."))), "image/png");
  });
}
