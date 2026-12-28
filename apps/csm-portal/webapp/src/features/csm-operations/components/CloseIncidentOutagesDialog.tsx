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
  AdapterDateFns,
  Alert,
  Box,
  Button,
  Checkbox,
  DatePickers,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  Typography,
} from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import { incidentStateLabel } from "@features/csm-operations/utils/incidents";
import {
  formatAbsoluteForUser,
  formatDateTimeLocal,
  parseBackendTimestamp,
  parseDateTimeLocal,
  utcMsToZonedInputValue,
  zonedInputToBackendUtc,
} from "@utils/dateTime";
import type { BeIncidentState, BeOutage } from "@api/backend/types";

const { DateTimePicker, LocalizationProvider } = DatePickers;

export interface IncidentOutageClose {
  outageId: string;
  /** Backend `YYYY-MM-DD HH:mm:ss` UTC. */
  end: string;
}

interface CloseIncidentOutagesDialogProps {
  incidentNumber?: string | null;
  /** The state being entered: RESOLVED, CLOSED or CANCELLED. */
  target: BeIncidentState;
  /** The incident's outages that are still open. */
  outages: BeOutage[];
  isSubmitting: boolean;
  onClose: () => void;
  onConfirm: (closing: IncidentOutageClose[]) => void;
}

interface Row {
  checked: boolean;
  /** The user's wall-clock, like the date picker's own value. */
  end: string;
}

const VERB: Partial<Record<BeIncidentState, string>> = {
  RESOLVED: "resolving",
  CLOSED: "closing",
  CANCELLED: "cancelling",
};

/**
 * An incident can't be ended while one of its outages is open. Shown when the
 * engineer resolves, closes or cancels an incident that has any: each open
 * outage gets an unticked "Close this outage too" and an end time (now, but
 * editable: an outage ends when service recovered, which is often a while
 * before anyone says so). The move goes ahead only once every one is ticked;
 * entity-service enforces the same rule for bulk edit and the API.
 */
export default function CloseIncidentOutagesDialog({
  incidentNumber,
  target,
  outages,
  isSubmitting,
  onClose,
  onConfirm,
}: CloseIncidentOutagesDialogProps): JSX.Element {
  const [rows, setRows] = useState<Record<string, Row>>(() => {
    const now = utcMsToZonedInputValue(Date.now());
    return Object.fromEntries(outages.map((o) => [o.id, { checked: false, end: now }]));
  });

  const update = (id: string, patch: Partial<Row>): void =>
    setRows((prev) => ({ ...prev, [id]: { ...prev[id], ...patch } }));

  const endUtcOf = (o: BeOutage): string | null => zonedInputToBackendUtc(rows[o.id]?.end ?? "");
  const endBeforeBegin = (o: BeOutage): boolean => {
    const begin = parseBackendTimestamp(o.begin);
    const end = endUtcOf(o);
    const endInstant = end ? parseBackendTimestamp(end) : null;
    return !!begin && !!endInstant && endInstant.getTime() < begin.getTime();
  };

  const unticked = outages.filter((o) => !rows[o.id]?.checked);
  const invalid = outages.some((o) => rows[o.id]?.checked && (!endUtcOf(o) || endBeforeBegin(o)));
  const canConfirm = unticked.length === 0 && !invalid && !isSubmitting;
  const verb = VERB[target] ?? "ending";
  const noun = unticked.length > 1 ? "outages" : "outage";

  const confirm = (): void => {
    const closing: IncidentOutageClose[] = [];
    for (const o of outages) {
      const end = endUtcOf(o);
      if (!end) return;
      closing.push({ outageId: o.id, end });
    }
    onConfirm(closing);
  };

  return (
    <Dialog open onClose={() => !isSubmitting && onClose()} maxWidth="sm" fullWidth>
      <DialogTitle>
        {outages.length > 1 ? "Close these outages too?" : "Close this outage too?"}
      </DialogTitle>
      <DialogContent dividers>
        <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
          <Typography variant="body2" color="text.secondary">
            {incidentNumber ? `${incidentNumber} has` : "This incident has"} an outage that is still
            open. An outage can&apos;t stay open under an incident that is over, so it is closed
            together with the incident.
          </Typography>
          {unticked.length > 0 && (
            <Alert severity="info">
              Close {noun} {unticked.map((o) => o.number).join(", ")} before {verb} this incident.
            </Alert>
          )}
          <LocalizationProvider dateAdapter={AdapterDateFns}>
            {outages.map((o) => {
              const row = rows[o.id];
              const tooEarly = row?.checked && endBeforeBegin(o);
              return (
                <Box
                  key={o.id}
                  sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 1.5, display: "flex", flexDirection: "column", gap: 1 }}
                >
                  <FormControlLabel
                    control={
                      <Checkbox
                        checked={!!row?.checked}
                        disabled={isSubmitting}
                        onChange={(e) => update(o.id, { checked: e.target.checked })}
                      />
                    }
                    label={
                      <Box>
                        <Typography variant="body2" sx={{ fontWeight: 600 }}>
                          Close this outage too: {o.number}
                        </Typography>
                        <Typography variant="caption" color="text.secondary">
                          {o.shortDescription} · began {formatAbsoluteForUser(o.begin) ?? o.begin}
                        </Typography>
                      </Box>
                    }
                  />
                  {row?.checked && (
                    <DateTimePicker
                      label="Outage end"
                      value={parseDateTimeLocal(row.end)}
                      disabled={isSubmitting}
                      onChange={(next) =>
                        update(o.id, {
                          end:
                            next instanceof Date && !Number.isNaN(next.getTime())
                              ? formatDateTimeLocal(next)
                              : "",
                        })
                      }
                      slotProps={{
                        textField: {
                          size: "small",
                          fullWidth: true,
                          error: tooEarly,
                          helperText: tooEarly ? "End must not be before the outage's begin time." : undefined,
                        },
                      }}
                    />
                  )}
                </Box>
              );
            })}
          </LocalizationProvider>
        </Box>
      </DialogContent>
      <DialogActions>
        <Button color="inherit" onClick={onClose} disabled={isSubmitting}>
          Go back
        </Button>
        <Button variant="contained" color="success" onClick={confirm} disabled={!canConfirm}>
          {isSubmitting ? "Saving…" : `Move to ${incidentStateLabel(target)}`}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
