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
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormControlLabel,
  InputLabel,
  MenuItem,
  Checkbox,
  Paper,
  Select,
  Slider,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from "@wso2/oxygen-ui";
import { useCallback, useEffect, useRef, useState, type ChangeEvent, type DragEvent, type FormEvent, type JSX, type PointerEvent } from "react";
import ColorInput from "@features/csm-tools/components/ColorInput";
import ToolPanel from "@features/csm-tools/components/ToolPanel";
import {
  arrowHead,
  clampRegion,
  EXPORT_FORMATS,
  exportExtension,
  exportQuality,
  fitWithin,
  humanSize,
  linkedDimension,
  normRect,
  parseDimensions,
  parseWholeNumber,
  pixelate,
  pushHistory,
  type Point,
  type Rect,
} from "@features/csm-tools/utils/imageEdit";

type DrawTool = "redact" | "pixelate" | "rect" | "arrow" | "pen" | "text" | "crop";

const TOOLS: ReadonlyArray<{ id: DrawTool; label: string; hint: string }> = [
  { id: "redact", label: "Redact", hint: "Solid black box" },
  { id: "pixelate", label: "Pixelate", hint: "Pixelate a region" },
  { id: "rect", label: "Box", hint: "Rectangle outline" },
  { id: "arrow", label: "Arrow", hint: "Arrow" },
  { id: "pen", label: "Pen", hint: "Freehand pen" },
  { id: "text", label: "Text", hint: "Text label" },
  { id: "crop", label: "Crop", hint: "Crop" },
];

const COLOR_TOOLS: ReadonlyArray<DrawTool> = ["rect", "arrow", "pen", "text"];

interface Pen {
  color: string;
  stroke: number;
  pixel: number;
}

function context2d(canvas: HTMLCanvasElement): CanvasRenderingContext2D {
  // Read back often (snapshots, pixelate), so keep the pixels readable by the CPU.
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  if (!ctx) throw new Error("Canvas is not supported in this browser.");
  return ctx;
}

function styleStroke(ctx: CanvasRenderingContext2D, pen: Pen): void {
  ctx.strokeStyle = pen.color;
  ctx.fillStyle = pen.color;
  ctx.lineWidth = pen.stroke;
  ctx.lineCap = "round";
  ctx.lineJoin = "round";
}

function drawPen(ctx: CanvasRenderingContext2D, pts: Point[], pen: Pen): void {
  if (pts.length < 1) return;
  styleStroke(ctx, pen);
  ctx.beginPath();
  ctx.moveTo(pts[0].x, pts[0].y);
  for (let i = 1; i < pts.length; i++) ctx.lineTo(pts[i].x, pts[i].y);
  ctx.stroke();
}

function pixelateRegion(ctx: CanvasRenderingContext2D, rect: Rect, size: { w: number; h: number }, block: number): void {
  const region = clampRegion(rect, size.w, size.h);
  if (!region) return;
  const source = ctx.getImageData(region.x, region.y, region.w, region.h);
  const pixels = pixelate(source, block);
  ctx.putImageData(new ImageData(pixels, region.w, region.h), region.x, region.y);
}

function drawShape(
  ctx: CanvasRenderingContext2D,
  tool: DrawTool,
  a: Point,
  b: Point,
  pen: Pen,
  size: { w: number; h: number },
): void {
  const r = normRect(a, b);
  if (tool === "redact") {
    ctx.fillStyle = "#000";
    ctx.fillRect(r.x, r.y, r.w, r.h);
  } else if (tool === "pixelate") {
    if (r.w > 1 && r.h > 1) pixelateRegion(ctx, r, size, pen.pixel);
  } else if (tool === "rect") {
    styleStroke(ctx, pen);
    ctx.strokeRect(r.x, r.y, r.w, r.h);
  } else if (tool === "arrow") {
    styleStroke(ctx, pen);
    const { left, right } = arrowHead(a, b, pen.stroke);
    ctx.beginPath();
    ctx.moveTo(a.x, a.y);
    ctx.lineTo(b.x, b.y);
    ctx.stroke();
    ctx.beginPath();
    ctx.moveTo(b.x, b.y);
    ctx.lineTo(left.x, left.y);
    ctx.lineTo(right.x, right.y);
    ctx.closePath();
    ctx.fill();
  }
}

function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName);
}

/**
 * Redact, annotate, crop, resize and convert an image. The picture is decoded
 * and edited on a canvas in this page: it is never uploaded or stored.
 * Redaction is baked into the pixels, so an exported file never carries what
 * was covered. Undo steps are kept in memory only, until Clear or leaving the page.
 */
export default function ImageEditorTool(): JSX.Element {
  const baseRef = useRef<HTMLCanvasElement | null>(null);
  const displayRef = useRef<HTMLCanvasElement | null>(null);
  const fileRef = useRef<HTMLInputElement | null>(null);
  const historyRef = useRef<ImageData[]>([]);
  const indexRef = useRef(-1);
  const dragRef = useRef<{ start: Point; pts: Point[]; pointerId: number } | null>(null);
  // Identity of the newest image load: Clear, a newer load or unmount makes an older one stale.
  const loadRef = useRef(0);
  const pendingUrlRef = useRef<string | null>(null);
  const estimateRef = useRef(0);

  const [hasImage, setHasImage] = useState(false);
  // True while a drag shows a preview that is not yet in the picture. Export is
  // off meanwhile: it only ever reads the committed canvas, never the preview.
  const [dragging, setDragging] = useState(false);
  const [size, setSize] = useState({ w: 0, h: 0 });
  // Bumped whenever the pixels change, to redraw and to re-estimate the file size.
  const [revision, setRevision] = useState(0);
  const [canUndo, setCanUndo] = useState(false);
  const [canRedo, setCanRedo] = useState(false);
  const [tool, setTool] = useState<DrawTool>("redact");
  const [color, setColor] = useState("#ff3b30");
  const [stroke, setStroke] = useState(6);
  const [pixel, setPixel] = useState(14);
  const [crop, setCrop] = useState<Rect | null>(null);
  const [wInput, setWInput] = useState("");
  const [hInput, setHInput] = useState("");
  const [lockRatio, setLockRatio] = useState(true);
  const [format, setFormat] = useState<string>("image/png");
  const [quality, setQuality] = useState(90);
  const [fileSize, setFileSize] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [dragOver, setDragOver] = useState(false);
  const [textAt, setTextAt] = useState<Point | null>(null);
  const [textValue, setTextValue] = useState("");

  const pen: Pen = { color, stroke, pixel };

  /** Paints the committed pixels and, for Crop, the dimmed overlay. */
  const redraw = useCallback(() => {
    const base = baseRef.current;
    const display = displayRef.current;
    if (!base || !display) return;
    const ctx = context2d(display);
    ctx.clearRect(0, 0, display.width, display.height);
    ctx.drawImage(base, 0, 0);
    if (tool === "crop" && crop) drawCropOverlay(ctx, display, crop);
  }, [tool, crop]);

  useEffect(() => {
    redraw();
  }, [redraw, revision, size]);

  const updateHistoryButtons = (): void => {
    setCanUndo(indexRef.current > 0);
    setCanRedo(indexRef.current < historyRef.current.length - 1);
  };

  const syncSize = (w: number, h: number): void => {
    setSize({ w, h });
    setWInput(String(w));
    setHInput(String(h));
  };

  /** Records the current pixels as an undo step. */
  const snapshot = (): void => {
    const base = baseRef.current;
    if (!base) return;
    const data = context2d(base).getImageData(0, 0, base.width, base.height);
    const next = pushHistory(historyRef.current, indexRef.current, data);
    historyRef.current = next.history;
    indexRef.current = next.index;
    updateHistoryButtons();
    setRevision((r) => r + 1);
  };

  const restore = (index: number): void => {
    const base = baseRef.current;
    const snap = historyRef.current[index];
    if (!base || !snap) return;
    indexRef.current = index;
    base.width = snap.width;
    base.height = snap.height;
    context2d(base).putImageData(snap, 0, 0);
    setCrop(null);
    syncSize(snap.width, snap.height);
    updateHistoryButtons();
    setRevision((r) => r + 1);
  };

  const undo = (): void => {
    if (indexRef.current > 0) restore(indexRef.current - 1);
  };
  const redo = (): void => {
    if (indexRef.current < historyRef.current.length - 1) restore(indexRef.current + 1);
  };

  const loadImage = (image: HTMLImageElement): void => {
    const fit = fitWithin(image.naturalWidth, image.naturalHeight);
    const base = document.createElement("canvas");
    base.width = fit.width;
    base.height = fit.height;
    context2d(base).drawImage(image, 0, 0, fit.width, fit.height);
    baseRef.current = base;
    historyRef.current = [];
    indexRef.current = -1;
    setCrop(null);
    setHasImage(true);
    syncSize(fit.width, fit.height);
    snapshot();
    setNotice(fit.scaled ? `Large image downscaled to ${fit.width} by ${fit.height}.` : "Image loaded.");
  };

  const ingest = (file: File | null | undefined): void => {
    if (!file || !file.type || !file.type.startsWith("image/")) {
      setError("That is not an image file.");
      return;
    }
    setError("");
    if (pendingUrlRef.current) URL.revokeObjectURL(pendingUrlRef.current);
    const request = ++loadRef.current;
    const url = URL.createObjectURL(file);
    pendingUrlRef.current = url;
    const image = new Image();
    const release = (): void => {
      URL.revokeObjectURL(url);
      if (pendingUrlRef.current === url) pendingUrlRef.current = null;
    };
    image.onload = () => {
      if (request === loadRef.current) {
        try {
          loadImage(image);
        } catch (e) {
          setError(e instanceof Error ? e.message : "Could not load that image.");
        }
      }
      release();
    };
    image.onerror = () => {
      if (request === loadRef.current) setError("Could not load that image.");
      release();
    };
    image.src = url;
  };

  // Always the newest closure, so the window listeners below never go stale.
  const ingestRef = useRef(ingest);
  const undoRef = useRef(undo);
  const redoRef = useRef(redo);
  useEffect(() => {
    ingestRef.current = ingest;
    undoRef.current = undo;
    redoRef.current = redo;
  });

  useEffect(() => {
    const onPaste = (e: ClipboardEvent): void => {
      for (const item of Array.from(e.clipboardData?.items ?? [])) {
        if (item.type.startsWith("image/")) {
          const file = item.getAsFile();
          if (file) {
            ingestRef.current(file);
            e.preventDefault();
          }
          break;
        }
      }
    };
    const onKey = (e: KeyboardEvent): void => {
      if (isTypingTarget(e.target) || !(e.ctrlKey || e.metaKey)) return;
      const key = e.key.toLowerCase();
      if (key === "z") {
        e.preventDefault();
        if (e.shiftKey) redoRef.current();
        else undoRef.current();
      } else if (key === "y") {
        e.preventDefault();
        redoRef.current();
      }
    };
    const invalidateLoads = (): void => {
      loadRef.current++;
    };
    window.addEventListener("paste", onPaste);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("paste", onPaste);
      window.removeEventListener("keydown", onKey);
      invalidateLoads();
      if (pendingUrlRef.current) URL.revokeObjectURL(pendingUrlRef.current);
    };
  }, []);

  // The estimated file size of the current pixels in the chosen format.
  useEffect(() => {
    const base = baseRef.current;
    if (!hasImage || !base) return undefined;
    const ticket = ++estimateRef.current;
    base.toBlob(
      (blob) => {
        if (ticket === estimateRef.current && blob) setFileSize(humanSize(blob.size));
      },
      format,
      exportQuality(format, quality),
    );
    return undefined;
  }, [hasImage, format, quality, revision]);

  const position = (e: PointerEvent<HTMLCanvasElement>): Point => {
    const canvas = e.currentTarget;
    const r = canvas.getBoundingClientRect();
    return {
      x: (e.clientX - r.left) * (canvas.width / (r.width || canvas.width)),
      y: (e.clientY - r.top) * (canvas.height / (r.height || canvas.height)),
    };
  };

  const onPointerDown = (e: PointerEvent<HTMLCanvasElement>): void => {
    // Only the primary button or contact draws; a second finger or the right button must not start or replace a drag.
    if (!baseRef.current || e.button !== 0 || !e.isPrimary) return;
    // A mouse and a touch contact can both be primary: a drag that is already active is never replaced.
    if (dragRef.current) return;
    const p = position(e);
    if (tool === "text") {
      setTextAt(p);
      setTextValue("");
      return;
    }
    dragRef.current = { start: p, pts: [p], pointerId: e.pointerId };
    setDragging(true);
    e.currentTarget.setPointerCapture?.(e.pointerId);
  };

  /** Abandons a drag that will never be committed, and with it the preview. */
  const cancelDrag = (e: PointerEvent<HTMLCanvasElement>): void => {
    if (!dragRef.current || dragRef.current.pointerId !== e.pointerId) return;
    dragRef.current = null;
    setDragging(false);
    redraw();
  };

  const onPointerMove = (e: PointerEvent<HTMLCanvasElement>): void => {
    const drag = dragRef.current;
    const display = displayRef.current;
    if (!drag || drag.pointerId !== e.pointerId || !display || !baseRef.current) return;
    const ctx = context2d(display);
    const p = position(e);
    ctx.clearRect(0, 0, display.width, display.height);
    ctx.drawImage(baseRef.current, 0, 0);
    if (tool === "pen") {
      drag.pts.push(p);
      drawPen(ctx, drag.pts, pen);
    } else if (tool === "crop") {
      const r = normRect(drag.start, p);
      drawCropOverlay(ctx, display, r);
    } else {
      drawShape(ctx, tool, drag.start, p, pen, size);
    }
  };

  const onPointerUp = (e: PointerEvent<HTMLCanvasElement>): void => {
    const drag = dragRef.current;
    const base = baseRef.current;
    if (!drag || drag.pointerId !== e.pointerId || !base) return;
    dragRef.current = null;
    setDragging(false);
    const p = position(e);
    const ctx = context2d(base);

    if (tool === "pen") {
      if (drag.pts.length > 1) {
        drawPen(ctx, drag.pts, pen);
        snapshot();
      } else {
        redraw();
      }
      return;
    }
    const r = normRect(drag.start, p);
    if (tool === "crop") {
      setCrop(r.w > 4 && r.h > 4 ? r : null);
      redraw();
      return;
    }
    if (r.w < 2 && r.h < 2) {
      redraw();
      return; // a stray click
    }
    drawShape(ctx, tool, drag.start, p, pen, size);
    snapshot();
  };

  const applyText = (e: FormEvent): void => {
    e.preventDefault();
    const base = baseRef.current;
    if (base && textAt && textValue) {
      const ctx = context2d(base);
      ctx.fillStyle = color;
      ctx.textBaseline = "top";
      ctx.font = `600 ${Math.max(14, stroke * 4)}px sans-serif`;
      ctx.fillText(textValue, textAt.x, textAt.y);
      snapshot();
    }
    setTextAt(null);
  };

  const selectTool = (next: DrawTool): void => {
    setTool(next);
    if (next !== "crop") setCrop(null);
  };

  const applyCrop = (): void => {
    const base = baseRef.current;
    const region = crop && clampRegion(crop, size.w, size.h);
    if (!base || !region) return;
    const next = document.createElement("canvas");
    next.width = region.w;
    next.height = region.h;
    context2d(next).drawImage(base, region.x, region.y, region.w, region.h, 0, 0, region.w, region.h);
    baseRef.current = next;
    setCrop(null);
    syncSize(region.w, region.h);
    snapshot();
  };

  const editCrop = (key: keyof Rect, value: string): void => {
    const current = crop ?? { x: 0, y: 0, w: size.w, h: size.h };
    const n = parseInt(value, 10);
    setCrop({ ...current, [key]: Number.isFinite(n) ? Math.max(0, n) : 0 });
  };

  const changeWidth = (value: string): void => {
    setWInput(value);
    if (!lockRatio) return;
    const h = linkedDimension("w", parseWholeNumber(value), size.w, size.h);
    if (h !== null) setHInput(String(h));
  };
  const changeHeight = (value: string): void => {
    setHInput(value);
    if (!lockRatio) return;
    const w = linkedDimension("h", parseWholeNumber(value), size.w, size.h);
    if (w !== null) setWInput(String(w));
  };

  const applyResize = (): void => {
    const base = baseRef.current;
    const dims = parseDimensions(wInput, hInput);
    if (!base) return;
    if (!dims.ok) {
      setError(dims.error);
      return;
    }
    setError("");
    const next = document.createElement("canvas");
    next.width = dims.value.w;
    next.height = dims.value.h;
    context2d(next).drawImage(base, 0, 0, dims.value.w, dims.value.h);
    baseRef.current = next;
    syncSize(dims.value.w, dims.value.h);
    snapshot();
  };

  const download = (): void => {
    const base = baseRef.current;
    if (!base || dragRef.current) return;
    base.toBlob(
      (blob) => {
        if (!blob) {
          setError("Export failed in this browser.");
          return;
        }
        const url = URL.createObjectURL(blob);
        const link = document.createElement("a");
        link.href = url;
        link.download = `edited.${exportExtension(format)}`;
        link.click();
        window.setTimeout(() => URL.revokeObjectURL(url), 0);
        setNotice(`Downloaded (${humanSize(blob.size)}).`);
      },
      format,
      exportQuality(format, quality),
    );
  };

  const copy = (): void => {
    const base = baseRef.current;
    if (!base || dragRef.current) return;
    if (typeof ClipboardItem === "undefined" || !navigator.clipboard?.write) {
      setNotice("Copying an image is not supported in this browser. Use Download.");
      return;
    }
    base.toBlob((blob) => {
      if (!blob) return;
      navigator.clipboard
        .write([new ClipboardItem({ "image/png": blob })])
        .then(() => setNotice("Copied to the clipboard (PNG)."))
        .catch(() => setNotice("Copy failed. Use Download."));
    }, "image/png");
  };

  const reset = (): void => {
    loadRef.current++;
    if (pendingUrlRef.current) {
      URL.revokeObjectURL(pendingUrlRef.current);
      pendingUrlRef.current = null;
    }
    baseRef.current = null;
    historyRef.current = [];
    indexRef.current = -1;
    dragRef.current = null;
    setDragging(false);
    estimateRef.current++;
    setHasImage(false);
    setCrop(null);
    setCanUndo(false);
    setCanRedo(false);
    setFileSize("");
    setError("");
    setNotice("");
    setSize({ w: 0, h: 0 });
    if (fileRef.current) fileRef.current.value = "";
  };

  const onDrop = (e: DragEvent): void => {
    e.preventDefault();
    setDragOver(false);
    ingest(e.dataTransfer?.files?.[0]);
  };

  const showColor = COLOR_TOOLS.includes(tool);

  return (
    <ToolPanel
      title="Image Editor"
      description="Redact, annotate, crop, resize and convert a screenshot. The image is edited in this browser: it is never uploaded or stored. Redaction is baked into the pixels."
    >
      <input
        ref={fileRef}
        type="file"
        accept="image/*"
        hidden
        aria-label="Choose image file"
        onChange={(e: ChangeEvent<HTMLInputElement>) => ingest(e.target.files?.[0])}
      />
      {error && (
        <Alert severity="error" role="alert">
          {error}
        </Alert>
      )}
      <Box role="status" aria-live="polite" sx={{ minHeight: notice ? undefined : 0 }}>
        {notice && (
          <Typography variant="caption" color="text.secondary">
            {notice}
          </Typography>
        )}
      </Box>

      {hasImage && (
        <Paper variant="outlined" sx={{ p: 2, display: "flex", flexDirection: "column", gap: 2 }}>
          <Box sx={{ display: "flex", gap: 2, flexWrap: "wrap", alignItems: "center" }}>
            <ToggleButtonGroup
              exclusive
              size="small"
              value={tool}
              aria-label="Editing tool"
              onChange={(_, next: DrawTool | null) => next && selectTool(next)}
              sx={{ flexWrap: "wrap" }}
            >
              {TOOLS.map((t) => (
                <ToggleButton key={t.id} value={t.id} title={t.hint}>
                  {t.label}
                </ToggleButton>
              ))}
            </ToggleButtonGroup>
            {showColor && <ColorInput label="Color" value={color} onChange={setColor} />}
            {showColor && (
              <Box sx={{ width: 160 }}>
                <Typography id="img-stroke-label" variant="caption">
                  Size: {stroke}
                </Typography>
                <Slider size="small" aria-labelledby="img-stroke-label" value={stroke} min={2} max={24} onChange={(_, v) => setStroke(v as number)} />
              </Box>
            )}
            {tool === "pixelate" && (
              <Box sx={{ width: 160 }}>
                <Typography id="img-pixel-label" variant="caption">
                  Block size: {pixel}
                </Typography>
                <Slider size="small" aria-labelledby="img-pixel-label" value={pixel} min={4} max={48} onChange={(_, v) => setPixel(v as number)} />
              </Box>
            )}
            <Box sx={{ flexGrow: 1 }} />
            <Button size="small" variant="outlined" disabled={!canUndo} onClick={undo}>
              Undo
            </Button>
            <Button size="small" variant="outlined" disabled={!canRedo} onClick={redo}>
              Redo
            </Button>
          </Box>

          {tool === "crop" && (
            <Box sx={{ display: "flex", gap: 1.5, flexWrap: "wrap", alignItems: "center" }}>
              {(["x", "y", "w", "h"] as const).map((key) => (
                <TextField
                  key={key}
                  size="small"
                  type="number"
                  label={{ x: "Crop X", y: "Crop Y", w: "Crop width", h: "Crop height" }[key]}
                  value={crop ? Math.round(crop[key]) : ""}
                  onChange={(e: ChangeEvent<HTMLInputElement>) => editCrop(key, e.target.value)}
                  slotProps={{ htmlInput: { min: 0 }, inputLabel: { shrink: true } }}
                  sx={{ width: 120 }}
                />
              ))}
              <Button variant="contained" size="small" disabled={!crop || !clampRegion(crop, size.w, size.h)} onClick={applyCrop}>
                Apply crop
              </Button>
              <Button size="small" disabled={!crop} onClick={() => setCrop(null)}>
                Cancel
              </Button>
            </Box>
          )}

          <Box sx={{ display: "flex", gap: 1.5, flexWrap: "wrap", alignItems: "center" }}>
            <TextField
              size="small"
              type="number"
              label="Width"
              value={wInput}
              onChange={(e: ChangeEvent<HTMLInputElement>) => changeWidth(e.target.value)}
              slotProps={{ htmlInput: { min: 1 }, inputLabel: { shrink: true } }}
              sx={{ width: 110 }}
            />
            <TextField
              size="small"
              type="number"
              label="Height"
              value={hInput}
              onChange={(e: ChangeEvent<HTMLInputElement>) => changeHeight(e.target.value)}
              slotProps={{ htmlInput: { min: 1 }, inputLabel: { shrink: true } }}
              sx={{ width: 110 }}
            />
            <FormControlLabel
              label="Lock ratio"
              control={<Checkbox checked={lockRatio} onChange={(e) => setLockRatio(e.target.checked)} />}
            />
            <Button size="small" variant="outlined" onClick={applyResize}>
              Resize
            </Button>
            <Typography variant="caption" color="text.secondary">
              Current size: {size.w} by {size.h}
            </Typography>
          </Box>

          <Box sx={{ display: "flex", gap: 1.5, flexWrap: "wrap", alignItems: "center" }}>
            <FormControl size="small" sx={{ minWidth: 110 }}>
              <InputLabel id="img-format-label">Format</InputLabel>
              <Select labelId="img-format-label" label="Format" value={format} onChange={(e) => setFormat(e.target.value)}>
                {EXPORT_FORMATS.map((f) => (
                  <MenuItem key={f.mime} value={f.mime}>
                    {f.label}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
            {format !== "image/png" && (
              <Box sx={{ width: 180 }}>
                <Typography id="img-quality-label" variant="caption">
                  Quality: {quality}
                </Typography>
                <Slider size="small" aria-labelledby="img-quality-label" value={quality} min={10} max={100} onChange={(_, v) => setQuality(v as number)} />
              </Box>
            )}
            {fileSize && (
              <Typography variant="caption" color="text.secondary">
                Estimated file size: {fileSize}
              </Typography>
            )}
            <Box sx={{ flexGrow: 1 }} />
            <Button variant="contained" size="small" disabled={dragging} onClick={download}>
              Download
            </Button>
            <Button variant="outlined" size="small" disabled={dragging} onClick={copy}>
              Copy
            </Button>
            <Button color="error" variant="text" size="small" onClick={reset}>
              Clear
            </Button>
          </Box>
        </Paper>
      )}

      <Box
        onDragEnter={(e: DragEvent) => {
          e.preventDefault();
          setDragOver(true);
        }}
        onDragOver={(e: DragEvent) => {
          e.preventDefault();
          setDragOver(true);
        }}
        onDragLeave={(e: DragEvent) => {
          e.preventDefault();
          setDragOver(false);
        }}
        onDrop={onDrop}
        sx={{ display: "flex", justifyContent: "center" }}
      >
        {hasImage ? (
          <Box sx={{ maxWidth: "100%", overflow: "auto", border: 1, borderColor: "divider", lineHeight: 0 }}>
            <canvas
              ref={displayRef}
              width={size.w}
              height={size.h}
              role="img"
              aria-label="Image being edited. Draw on it with a mouse, pen or touch."
              onPointerDown={onPointerDown}
              onPointerMove={onPointerMove}
              onPointerUp={onPointerUp}
              onPointerCancel={cancelDrag}
              onLostPointerCapture={cancelDrag}
              style={{ maxWidth: "100%", height: "auto", cursor: tool === "text" ? "text" : "crosshair", touchAction: "none" }}
            />
          </Box>
        ) : (
          <Paper
            variant="outlined"
            sx={{
              width: "100%",
              p: 5,
              textAlign: "center",
              borderStyle: "dashed",
              borderColor: dragOver ? "primary.main" : "divider",
              bgcolor: dragOver ? "action.hover" : undefined,
            }}
          >
            <Typography variant="body1" sx={{ mb: 0.5 }}>
              Drop an image here, or paste one with Ctrl+V
            </Typography>
            <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
              Images over {4000} pixels on the longest side are scaled down.
            </Typography>
            <Button variant="contained" onClick={() => fileRef.current?.click()}>
              Choose image
            </Button>
          </Paper>
        )}
      </Box>
      {hasImage && (
        <Typography variant="caption" color="text.secondary">
          Drawing needs a mouse, pen or touch. Crop (with its number boxes), resize, convert, undo (Ctrl+Z), download and copy work from the keyboard.
        </Typography>
      )}

      <Dialog open={textAt !== null} onClose={() => setTextAt(null)} fullWidth maxWidth="xs" aria-labelledby="img-text-title">
        <form onSubmit={applyText}>
          <DialogTitle id="img-text-title">Add a text label</DialogTitle>
          <DialogContent>
            <TextField
              autoFocus
              fullWidth
              margin="dense"
              label="Label text"
              value={textValue}
              onChange={(e: ChangeEvent<HTMLInputElement>) => setTextValue(e.target.value)}
            />
          </DialogContent>
          <DialogActions>
            <Button type="button" onClick={() => setTextAt(null)}>
              Cancel
            </Button>
            <Button type="submit" variant="contained" disabled={!textValue}>
              Add
            </Button>
          </DialogActions>
        </form>
      </Dialog>
    </ToolPanel>
  );
}

/** Dims everything outside the crop rectangle and outlines it. */
function drawCropOverlay(ctx: CanvasRenderingContext2D, canvas: HTMLCanvasElement, r: Rect): void {
  const W = canvas.width;
  const H = canvas.height;
  ctx.save();
  ctx.fillStyle = "rgba(0,0,0,0.5)";
  ctx.fillRect(0, 0, W, r.y);
  ctx.fillRect(0, r.y + r.h, W, H - (r.y + r.h));
  ctx.fillRect(0, r.y, r.x, r.h);
  ctx.fillRect(r.x + r.w, r.y, W - (r.x + r.w), r.h);
  ctx.strokeStyle = "#fff";
  ctx.lineWidth = Math.max(1, W / (canvas.getBoundingClientRect().width || W));
  ctx.strokeRect(r.x, r.y, r.w, r.h);
  ctx.restore();
}
