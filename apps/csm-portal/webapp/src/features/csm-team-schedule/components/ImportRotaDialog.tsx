/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import {
  Alert,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Link,
  Typography,
} from "@wso2/oxygen-ui";
import { useMemo, useRef, useState, type ChangeEvent, type JSX } from "react";
import { useImportRota, type ImportRotaResult, type RotaImportLeaveCut } from "../api/useImportRota";
import { RotaTurnsTable } from "./GeneratedRotaPreview";
import {
  alignRotaImportWeekends,
  buildRotaImportTemplate,
  parseRotaImportFile,
  rotaImportTurns,
  skippedByFileEntry,
  toFileIndices,
  type AlignedRotaImport,
  type ParsedRotaImport,
} from "../utils/rotaImport";
import type { RotaImportFile } from "../api/useImportRota";
import type { ScheduleCatalogue } from "../types";

/** The largest file read; the server takes at most 1 MiB. */
const MAX_FILE_BYTES = 1 << 20;

/** How many leave cuts are listed before the rest are counted. */
const SHOWN_CUTS = 20;

/** How many assignments with skipped days are listed before the rest are counted. */
const SHOWN_SKIPS = 6;

/** How many weekend entries put on today's weekend windows are listed before the rest are counted. */
const SHOWN_REWRITES = 6;

function readText(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? ""));
    reader.onerror = () => reject(reader.error ?? new Error("The file could not be read."));
    reader.readAsText(file);
  });
}

function downloadTemplate(rotaCode: string, catalogue: ScheduleCatalogue | undefined): void {
  if (typeof URL.createObjectURL !== "function") return;
  const template = buildRotaImportTemplate(rotaCode, catalogue);
  const blob = new Blob([JSON.stringify(template, null, 2)], { type: "application/json" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `${rotaCode.toLowerCase()}-import-template.json`;
  a.click();
  URL.revokeObjectURL(url);
}

function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

function absenceNote(r: ImportRotaResult): string {
  const parts = [plural(r.absencesCreated, "absence")];
  if (r.absencesRemoved > 0) parts.push(`${plural(r.absencesRemoved, "earlier absence")} covered`);
  if (r.absencesTrimmed > 0) parts.push(`${plural(r.absencesTrimmed, "earlier absence")} shortened`);
  return parts.join(", ");
}

function days(from: string, to: string): string {
  return from === to ? from : `${from} to ${to}`;
}

function cutLine(c: RotaImportLeaveCut): string {
  const span = c.endsOn ? days(c.startsOn, c.endsOn) : `${c.startsOn} onwards`;
  const what = c.action === "removed" ? "removed" : c.action === "split" ? "split around" : "shortened by";
  const kind = c.kindLabel || c.kindCode;
  if (c.action === "removed") return `${c.name || c.email} (${c.teamKey}): ${kind} ${span} removed`;
  return `${c.name || c.email} (${c.teamKey}): ${kind} ${span} ${what} ${days(c.cutFrom, c.cutTo)}`;
}

function summary(r: ImportRotaResult): string {
  const replaced = r.cleared > 0 ? `, ${plural(r.cleared, "earlier assignment")} replaced` : "";
  const leave = (r.leaveWrittenOver ?? 0) > 0 ? `, ${plural(r.leaveWrittenOver ?? 0, "earlier leave span")} cut` : "";
  return `${plural(r.applied, "day")} on the rota from ${r.from} to ${r.to}${replaced}${leave}, ${absenceNote(r)}.`;
}

export interface ImportRotaDialogProps {
  open: boolean;
  onClose: () => void;
  /** The rota the roster shows; the file must be for it. */
  rotaCode: string;
  /** What the template is built from; without it a fixed example is offered. */
  catalogue?: ScheduleCatalogue;
}

/**
 * Imports a whole rota for a period from one JSON file, all or nothing. Choosing the file previews it (a dry run): who
 * works each day and what it would replace. Nothing is written until Save, which is offered only once that preview is
 * on screen. Weekend entries are sent on the weekend windows the roster serves (Day/Night, or TZ1+2 / TZ3), whichever
 * of them the file names, and the dialog lists each one it moved.
 */
export default function ImportRotaDialog({ open, onClose, rotaCode, catalogue }: ImportRotaDialogProps): JSX.Element {
  const inputRef = useRef<HTMLInputElement>(null);
  // Advances on every file chosen and on reset: a read that finishes under an older number is stale and is dropped,
  // so a slow read of an earlier file can never take the place of the file on screen, nor be saved.
  const selectionRef = useRef(0);
  const [fileName, setFileName] = useState<string | null>(null);
  const [parsed, setParsed] = useState<ParsedRotaImport | null>(null);
  const [preview, setPreview] = useState<ImportRotaResult | null>(null);
  // What was sent for the preview, weekends on today's windows; Save sends exactly this.
  const [sent, setSent] = useState<AlignedRotaImport | null>(null);
  const [written, setWritten] = useState<ImportRotaResult | null>(null);
  const [allCuts, setAllCuts] = useState(false);
  const importRota = useImportRota();
  // A real write cannot be called back, so the dialog stays open until it lands; a preview writes nothing.
  const writing = importRota.isPending && importRota.variables?.dryRun !== true;
  const previewing = importRota.isPending && importRota.variables?.dryRun === true;

  const reset = (): void => {
    selectionRef.current += 1;
    setFileName(null);
    setParsed(null);
    setPreview(null);
    setSent(null);
    setWritten(null);
    setAllCuts(false);
    importRota.reset();
    if (inputRef.current) inputRef.current.value = "";
  };
  const close = (): void => {
    if (writing) return;
    reset();
    onClose();
  };

  const runPreview = (f: RotaImportFile): void => {
    const aligned = alignRotaImportWeekends(f, catalogue);
    setSent(aligned);
    importRota.mutate({ rotaCode, file: aligned.file, dryRun: true }, { onSuccess: (res) => setPreview(res) });
  };
  const onFile = async (e: ChangeEvent<HTMLInputElement>): Promise<void> => {
    const chosen = e.target.files?.[0];
    const selection = ++selectionRef.current;
    setParsed(null);
    setPreview(null);
    setSent(null);
    setWritten(null);
    importRota.reset();
    if (!chosen) return;
    setFileName(chosen.name);
    if (chosen.size > MAX_FILE_BYTES) {
      setParsed({ error: "The file is larger than 1 MB." });
      return;
    }
    let next: ParsedRotaImport;
    try {
      next = parseRotaImportFile(await readText(chosen), rotaCode);
    } catch {
      next = { error: "The file could not be read." };
    }
    if (selection !== selectionRef.current) return;
    setParsed(next);
    // A file that reads well is previewed straight away; it is written only on Save.
    if (next.file) runPreview(next.file);
  };

  const file = parsed?.file;
  const save = (): void => {
    if (!sent || !preview) return;
    importRota.mutate({ rotaCode, file: sent.file, dryRun: false }, { onSuccess: (res) => setWritten(res) });
  };

  const shown = written ?? preview;
  const origin = sent?.origin ?? [];
  const rewrites = sent?.rewrites ?? [];
  const turns = useMemo(
    () => (sent && shown ? rotaImportTurns(sent.file, catalogue, shown.skippedDays) : []),
    [sent, shown, catalogue],
  );
  const skipped = useMemo(
    () => (shown && sent ? skippedByFileEntry(shown.skippedDays, sent.origin) : []),
    [shown, sent],
  );
  const teamNames = useMemo(
    () => Object.fromEntries((catalogue?.teams ?? []).map((t) => [t.key, t.name])),
    [catalogue],
  );

  return (
    <Dialog
      open={open}
      onClose={close}
      disableEscapeKeyDown={writing}
      maxWidth="sm"
      fullWidth
      aria-labelledby="import-rota-title"
    >
      <DialogTitle id="import-rota-title">Import rota</DialogTitle>
      <DialogContent>
        <Typography variant="body2" sx={{ mb: 1.5 }}>
          Writes a whole {rotaCode} rota for a period from one JSON file: turns and time away, people by email. The
          file lands whole or not at all, through the same rules as editing the roster. Choosing a file previews it;
          nothing is written until you Save.
        </Typography>
        <Typography variant="caption" color="text.secondary" component="p" sx={{ mb: 2 }}>
          Not sure of the format?{" "}
          <Link component="button" type="button" variant="caption" onClick={() => downloadTemplate(rotaCode, catalogue)}>
            Download a template
          </Link>
          .
        </Typography>

        <input
          ref={inputRef}
          type="file"
          accept="application/json,.json"
          hidden
          aria-label="Rota file"
          onChange={(e) => void onFile(e)}
        />
        <Box sx={{ display: "flex", alignItems: "center", gap: 1.5 }}>
          <Button
            variant="outlined"
            size="small"
            onClick={() => inputRef.current?.click()}
            disabled={importRota.isPending || written !== null}
          >
            Choose file
          </Button>
          <Typography variant="body2" color={fileName ? "text.primary" : "text.secondary"} noWrap>
            {fileName ?? "No file chosen"}
          </Typography>
        </Box>

        {parsed?.error ? (
          <Alert severity="error" sx={{ mt: 2 }}>
            {parsed.error}
          </Alert>
        ) : null}

        {file && !written ? (
          <Box sx={{ mt: 2 }}>
            <Typography variant="body2">
              {file.rotaCode}, {file.period.from} to {file.period.to}:{" "}
              {plural(file.assignments?.length ?? 0, "assignment")} and {plural(file.absences?.length ?? 0, "absence")}.
            </Typography>
            {rewrites.length > 0 ? (
              <Alert severity="info" sx={{ mt: 1 }}>
                <Typography variant="body2" sx={{ fontWeight: 600 }}>
                  {plural(rewrites.length, "weekend span")} put on the weekend windows the roster uses now
                </Typography>
                <Box component="ul" sx={{ m: 0, pl: 2 }}>
                  {rewrites.slice(0, SHOWN_REWRITES).map((r, i) => (
                    <li key={`${r.index}-${i}`}>
                      assignments[{r.index}]: {r.shiftCode} as {r.sentAs}, {days(r.from, r.to)}
                    </li>
                  ))}
                </Box>
                {rewrites.length > SHOWN_REWRITES ? (
                  <Typography variant="caption">and {rewrites.length - SHOWN_REWRITES} more</Typography>
                ) : null}
              </Alert>
            ) : null}
            {file.mode === "replace" ? (
              <Alert severity="warning" sx={{ mt: 1 }}>
                Replace removes every assignment of the rota&rsquo;s teams from {file.period.from} to {file.period.to}{" "}
                before writing the file, and the time away of each person in the file on the days they are put on the
                rota. A move such as the Night cover, and the shifts it gives, are kept. Preview shows how many.
              </Alert>
            ) : (
              <Alert severity="info" sx={{ mt: 1 }}>
                Merge keeps what is on the roster and writes the file&rsquo;s entries over it; a clash with a row it
                does not replace is refused.
              </Alert>
            )}
          </Box>
        ) : null}

        {importRota.isError ? (
          <Alert severity="error" sx={{ mt: 2 }}>
            {toFileIndices(importRota.error.message, origin) || "The rota could not be imported."}
          </Alert>
        ) : null}

        {previewing ? (
          <Typography variant="body2" color="text.secondary" role="status" sx={{ mt: 2 }}>
            Previewing the file&hellip;
          </Typography>
        ) : null}

        {shown ? (
          <Box sx={{ mt: 2 }} role="status">
            {written ? (
              <Alert severity="success">
                {written.rotaCode} imported: {summary(written)}
              </Alert>
            ) : (
              <>
                <Typography variant="body2">Preview: {summary(shown)}</Typography>
                <Typography variant="caption" color="text.secondary" component="p">
                  Nothing has been written yet. Save writes it to the roster.
                </Typography>
              </>
            )}
            {turns.length > 0 ? (
              <Box sx={{ mt: 1 }}>
                <RotaTurnsTable turns={turns} teamNames={teamNames} />
              </Box>
            ) : null}
            {(shown.leaveCuts?.length ?? 0) > 0 ? (
              <Alert severity="warning" sx={{ mt: 1 }}>
                <Typography variant="body2" sx={{ fontWeight: 600 }}>
                  Time away {written ? "cut" : "this would cut"}: these people are on the rota on those days
                </Typography>
                <Box component="ul" sx={{ m: 0, pl: 2 }}>
                  {(shown.leaveCuts ?? []).slice(0, allCuts ? undefined : SHOWN_CUTS).map((c, i) => (
                    <li key={`${c.index}-${i}`}>{cutLine(c)}</li>
                  ))}
                </Box>
                {(shown.leaveCuts?.length ?? 0) > SHOWN_CUTS ? (
                  <Link component="button" type="button" variant="caption" onClick={() => setAllCuts((v) => !v)}>
                    {allCuts ? "Show fewer" : `Show all ${shown.leaveCuts?.length ?? 0}`}
                  </Link>
                ) : null}
              </Alert>
            ) : null}
            {skipped.length > 0 ? (
              <Alert severity="info" sx={{ mt: 1 }}>
                <Typography variant="body2" sx={{ fontWeight: 600 }}>
                  {plural(shown.skipped, "day")} skipped: the window is not worked then
                </Typography>
                <Box component="ul" sx={{ m: 0, pl: 2 }}>
                  {skipped.slice(0, SHOWN_SKIPS).map((s) => (
                    <li key={s.index}>
                      assignments[{s.index}]: {s.dates.join(", ")}
                    </li>
                  ))}
                </Box>
                {skipped.length > SHOWN_SKIPS ? (
                  <Typography variant="caption">and {skipped.length - SHOWN_SKIPS} more</Typography>
                ) : null}
              </Alert>
            ) : null}
          </Box>
        ) : null}
      </DialogContent>
      <DialogActions>
        {writing ? (
          <Typography variant="body2" color="text.secondary" role="status" sx={{ mr: "auto", pl: 1 }}>
            Importing the rota&hellip;
          </Typography>
        ) : null}
        <Button onClick={close} disabled={writing}>
          {written ? "Done" : "Cancel"}
        </Button>
        {file && !preview && importRota.isError ? (
          <Button onClick={() => runPreview(file)}>Preview again</Button>
        ) : null}
        {written ? null : (
          <Button variant="contained" onClick={save} disabled={!preview || importRota.isPending}>
            Save
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}
