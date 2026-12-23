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

import {
  Alert,
  Box,
  Button,
  Checkbox,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormControlLabel,
  InputLabel,
  MenuItem,
  Paper,
  Select,
  Slider,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from "@wso2/oxygen-ui";
import { useRef, useState, type ChangeEvent, type JSX } from "react";
import ColorInput from "@features/csm-tools/components/ColorInput";
import ChartView, { type ChartAppearance } from "@features/csm-tools/components/ChartView";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import ToolTextField from "@features/csm-tools/components/ToolTextField";
import {
  CHART_EXAMPLES,
  CHART_HINTS,
  CHART_PALETTE_NAMES,
  CHART_PALETTES,
  CHART_TYPES,
  chartFileName,
  colorCount,
  defaultChartColors,
  distinctColors,
  isSingleSeries,
  legendEntries,
  parseBound,
  parseChartData,
  type ChartPaletteName,
  type ChartType,
  type ParsedChart,
} from "@features/csm-tools/utils/chartData";
import { LEGEND_POSITIONS, renderChartPng, type LegendPosition } from "@features/csm-tools/utils/chartExport";
import { useDarkMode } from "@utils/useDarkMode";

const INLINE_HEIGHT_PX = 360;
const FULL_HEIGHT_PX = 520;

/** The chart that was last generated: its data and type are fixed until Generate is used again. */
interface Generated {
  type: ChartType;
  parsed: ParsedChart;
}

export default function ChartDesignerTool(): JSX.Element {
  const dark = useDarkMode();
  const [type, setType] = useState<ChartType>("bar");
  const [data, setData] = useState("");
  const [error, setError] = useState("");
  const [generated, setGenerated] = useState<Generated | null>(null);
  const [fullSize, setFullSize] = useState(false);
  const [exportError, setExportError] = useState("");

  const [title, setTitle] = useState("");
  const [showLegend, setShowLegend] = useState(true);
  const [showGrid, setShowGrid] = useState(true);
  const [smooth, setSmooth] = useState(false);
  const [legendPos, setLegendPos] = useState<LegendPosition>("top");
  const [fontSize, setFontSize] = useState(12);
  // Until the user picks a colour, the chart follows the page's light or dark scheme.
  const [bgOverride, setBgOverride] = useState<string | null>(null);
  const [textOverride, setTextOverride] = useState<string | null>(null);
  const [xLabel, setXLabel] = useState("");
  const [yLabel, setYLabel] = useState("");
  const [yMin, setYMin] = useState("");
  const [yMax, setYMax] = useState("");
  const [palette, setPalette] = useState<ChartPaletteName>("Default");
  const [custom, setCustom] = useState<string[]>([...CHART_PALETTES.Custom]);

  const inlineHost = useRef<HTMLDivElement | null>(null);
  const fullHost = useRef<HTMLDivElement | null>(null);

  const defaults = defaultChartColors(dark);
  const colors = palette === "Custom" ? custom : CHART_PALETTES[palette];
  const resolvedColors = generated ? distinctColors(colors, colorCount(generated.parsed)) : colors;
  const appearance: ChartAppearance = {
    title,
    showLegend,
    showGrid,
    smooth,
    legendPos,
    fontSize,
    bg: bgOverride ?? defaults.bg,
    text: textOverride ?? defaults.text,
    xLabel: xLabel.trim(),
    yLabel: yLabel.trim(),
    yMin: parseBound(yMin),
    yMax: parseBound(yMax),
    // One colour per series or slice, all different, shared by the preview and the exported legend.
    colors: resolvedColors,
  };

  const single = isSingleSeries(type);

  const selectType = (next: ChartType): void => {
    setType(next);
    setError("");
  };

  const generate = (): void => {
    if (!data.trim()) {
      setError('Please enter data or select "Load example" first.');
      return;
    }
    const result = parseChartData(data, type);
    if (!result.ok) {
      setError(`Parse error: ${result.error}`);
      return;
    }
    setError("");
    setExportError("");
    setGenerated({ type, parsed: result.value });
  };

  const clear = (): void => {
    setData("");
    setTitle("");
    setXLabel("");
    setYLabel("");
    setError("");
    setExportError("");
    setGenerated(null);
    setFullSize(false);
  };

  const download = async (host: HTMLDivElement | null): Promise<void> => {
    const svg = host?.querySelector("svg");
    if (!svg || !generated) return;
    try {
      const blob = await renderChartPng({
        svg,
        title: appearance.title,
        legend: legendEntries(generated.parsed, appearance.colors),
        legendPosition: legendPos,
        showLegend,
        background: appearance.bg,
        textColor: appearance.text,
        fontSize,
      });
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = chartFileName(appearance.title);
      link.click();
      window.setTimeout(() => URL.revokeObjectURL(url), 0);
      setExportError("");
    } catch (e) {
      setExportError(e instanceof Error ? e.message : "Export failed in this browser.");
    }
  };

  return (
    <ToolPanel
      title="Chart Designer"
      description="Paste comma-separated data, style the chart and download it as a PNG. Your data stays in this browser: nothing is uploaded, stored or logged."
    >
      <Box>
        <Typography id="chart-type-label" variant="body2" sx={{ mb: 0.5 }}>
          Chart type
        </Typography>
        <ToggleButtonGroup
          exclusive
          size="small"
          value={type}
          aria-labelledby="chart-type-label"
          onChange={(_, next: ChartType | null) => next && selectType(next)}
          sx={{ flexWrap: "wrap" }}
        >
          {CHART_TYPES.map((t) => (
            <ToggleButton key={t.id} value={t.id}>
              {t.label}
            </ToggleButton>
          ))}
        </ToggleButtonGroup>
      </Box>

      <Box>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1, mb: 1, flexWrap: "wrap" }}>
          <Typography variant="body2" color="text.secondary" sx={{ flexGrow: 1 }} id="chart-data-hint">
            {CHART_HINTS[type]}
          </Typography>
          <Button
            size="small"
            variant="outlined"
            onClick={() => {
              setData(CHART_EXAMPLES[type]);
              setError("");
            }}
          >
            Load example
          </Button>
        </Box>
        <ToolTextField label="Data (comma-separated)" value={data} onChange={setData} error={!!error} minRows={6} maxRows={14} />
        {error && (
          <Alert severity="error" role="alert" sx={{ mt: 1 }}>
            {error}
          </Alert>
        )}
      </Box>

      <Paper variant="outlined" sx={{ p: 2 }}>
        <Typography variant="subtitle2" component="h3" sx={{ mb: 1.5 }}>
          Options
        </Typography>
        <Box sx={{ display: "grid", gap: 2, gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr", lg: "repeat(3, 1fr)" }, alignItems: "start" }}>
          <TextField label="Title" value={title} onChange={(e: ChangeEvent<HTMLInputElement>) => setTitle(e.target.value)} size="small" />
          {!single && (
            <TextField label="X axis label" value={xLabel} onChange={(e: ChangeEvent<HTMLInputElement>) => setXLabel(e.target.value)} size="small" />
          )}
          {!single && (
            <TextField label="Y axis label" value={yLabel} onChange={(e: ChangeEvent<HTMLInputElement>) => setYLabel(e.target.value)} size="small" />
          )}
          {!single && (
            <TextField
              label="Y min"
              type="number"
              value={yMin}
              onChange={(e: ChangeEvent<HTMLInputElement>) => setYMin(e.target.value)}
              size="small"
              placeholder="Auto"
              slotProps={{ inputLabel: { shrink: true } }}
            />
          )}
          {!single && (
            <TextField
              label="Y max"
              type="number"
              value={yMax}
              onChange={(e: ChangeEvent<HTMLInputElement>) => setYMax(e.target.value)}
              size="small"
              placeholder="Auto"
              slotProps={{ inputLabel: { shrink: true } }}
            />
          )}
          <Box>
            <Typography id="chart-font-label" variant="body2">
              Font size: {fontSize}px
            </Typography>
            <Slider aria-labelledby="chart-font-label" value={fontSize} min={8} max={24} onChange={(_, v) => setFontSize(v as number)} />
          </Box>
          <Box>
            <Typography id="chart-legend-pos-label" variant="body2" sx={{ mb: 0.5 }}>
              Legend position
            </Typography>
            <ToggleButtonGroup
              exclusive
              size="small"
              value={legendPos}
              aria-labelledby="chart-legend-pos-label"
              onChange={(_, next: LegendPosition | null) => next && setLegendPos(next)}
              disabled={!showLegend}
            >
              {LEGEND_POSITIONS.map((p) => (
                <ToggleButton key={p} value={p} sx={{ textTransform: "capitalize" }}>
                  {p}
                </ToggleButton>
              ))}
            </ToggleButtonGroup>
          </Box>
          <Box sx={{ display: "flex", flexWrap: "wrap", columnGap: 2 }}>
            <FormControlLabel
              label="Show legend"
              control={<Checkbox checked={showLegend} onChange={(e) => setShowLegend(e.target.checked)} />}
            />
            {!single && (
              <FormControlLabel
                label="Show gridlines"
                control={<Checkbox checked={showGrid} onChange={(e) => setShowGrid(e.target.checked)} />}
              />
            )}
            {(type === "line" || type === "area") && (
              <FormControlLabel
                label="Smooth lines"
                control={<Checkbox checked={smooth} onChange={(e) => setSmooth(e.target.checked)} />}
              />
            )}
          </Box>
          <Box sx={{ display: "flex", alignItems: "center", gap: 2, flexWrap: "wrap" }}>
            <ColorInput label="Background" value={appearance.bg} onChange={setBgOverride} />
            <ColorInput label="Text" value={appearance.text} onChange={setTextOverride} />
            <Button
              size="small"
              variant="text"
              disabled={bgOverride === null && textOverride === null}
              onClick={() => {
                setBgOverride(null);
                setTextOverride(null);
              }}
            >
              Reset colors
            </Button>
          </Box>
          <Box sx={{ gridColumn: { sm: "1 / -1" } }}>
            <FormControl size="small" sx={{ minWidth: 200 }}>
              <InputLabel id="chart-palette-label">Palette</InputLabel>
              <Select
                labelId="chart-palette-label"
                label="Palette"
                value={palette}
                onChange={(e) => setPalette(e.target.value as ChartPaletteName)}
              >
                {CHART_PALETTE_NAMES.map((name) => (
                  <MenuItem key={name} value={name}>
                    {name}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
            <Box sx={{ display: "flex", gap: 1.5, flexWrap: "wrap", mt: 1.5 }} aria-label="Palette colors" role="group">
              {palette === "Custom"
                ? custom.map((c, i) => (
                    <ColorInput
                      key={i}
                      label={`Color ${i + 1}`}
                      value={c}
                      onChange={(v) => setCustom((prev) => prev.map((old, k) => (k === i ? v : old)))}
                    />
                  ))
                : colors.map((c, i) => (
                    <Box
                      key={i}
                      title={c}
                      role="img"
                      aria-label={`Color ${i + 1}: ${c}`}
                      sx={{ width: 22, height: 22, borderRadius: "50%", bgcolor: c, border: 1, borderColor: "divider" }}
                    />
                  ))}
            </Box>
          </Box>
        </Box>
      </Paper>

      <Box sx={{ display: "flex", gap: 1, flexWrap: "wrap" }}>
        <Button variant="contained" onClick={generate}>
          Generate chart
        </Button>
        <Button variant="outlined" disabled={!generated} onClick={() => void download(inlineHost.current)}>
          Download PNG
        </Button>
        <Button variant="outlined" disabled={!generated} onClick={() => setFullSize(true)}>
          Full size
        </Button>
        <Box sx={{ flexGrow: 1 }} />
        <Button size="small" color="error" variant="text" disabled={!data && !generated && !title} onClick={clear}>
          Clear
        </Button>
      </Box>
      {exportError && (
        <Alert severity="error" role="alert">
          {exportError}
        </Alert>
      )}

      {generated ? (
        <ChartView
          type={generated.type}
          parsed={generated.parsed}
          appearance={appearance}
          height={INLINE_HEIGHT_PX}
          hostRef={inlineHost}
        />
      ) : (
        <Paper variant="outlined" sx={{ p: 4, textAlign: "center", color: "text.secondary" }}>
          <Typography variant="body2">Enter data and select Generate chart.</Typography>
        </Paper>
      )}

      {generated && (
        <Dialog open={fullSize} onClose={() => setFullSize(false)} fullWidth maxWidth="lg" aria-labelledby="chart-full-title">
          <DialogTitle id="chart-full-title">{title ? `${title} (full size)` : "Chart preview"}</DialogTitle>
          <DialogContent>
            <ChartView
              type={generated.type}
              parsed={generated.parsed}
              appearance={appearance}
              height={FULL_HEIGHT_PX}
              hostRef={fullHost}
            />
          </DialogContent>
          <DialogActions>
            <Button onClick={() => void download(fullHost.current)}>Download PNG</Button>
            <Button variant="contained" onClick={() => setFullSize(false)}>
              Close
            </Button>
          </DialogActions>
        </Dialog>
      )}
    </ToolPanel>
  );
}
