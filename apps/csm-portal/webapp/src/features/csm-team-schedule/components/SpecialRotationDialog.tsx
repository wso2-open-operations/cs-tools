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
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { useEffect, useState, type JSX } from "react";
import { useSetSpecialRotation } from "../api/useGenerateRota";
import type { ScheduleRota, ScheduleShift } from "../types";
import { saasWeekendCrews } from "../utils/rota";

export interface SpecialRotationDialogProps {
  open: boolean;
  onClose: () => void;
  rota: ScheduleRota | undefined;
  /** The catalogue's windows, to name the weekend crews a special day runs and their hours. */
  shifts?: ScheduleShift[];
}

/** Switches the SaaS rota between TZ1/TZ2/TZ3 and Day/Night every day. */
export default function SpecialRotationDialog({ open, onClose, rota, shifts }: SpecialRotationDialogProps): JSX.Element {
  const [startsOn, setStartsOn] = useState("");
  const [endsOn, setEndsOn] = useState("");
  const save = useSetSpecialRotation();
  const on = Boolean(rota?.specialStartsOn);
  const crews = shifts ? saasWeekendCrews(shifts) : undefined;

  // Seeded once per opening: a catalogue refetch while the dialog is open
  // must not replace what the lead has typed. The fields are controlled, so
  // what is shown is always what Save sends.
  useEffect(() => {
    if (!open) return;
    setStartsOn(rota?.specialStartsOn ?? "");
    setEndsOn(rota?.specialEndsOn ?? "");
    save.reset();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const badRange = startsOn !== "" && endsOn !== "" && endsOn < startsOn;
  const submit = (payload: { startsOn: string | null; endsOn: string | null }): void => {
    save.mutate(payload, { onSuccess: onClose });
  };

  return (
    <Dialog open={open} onClose={save.isPending ? undefined : onClose} maxWidth="sm" fullWidth aria-labelledby="special-rotation-title">
      <DialogTitle id="special-rotation-title">Special rotation</DialogTitle>
      <DialogContent>
        <Typography variant="body2" sx={{ mb: 2 }}>
          While on, every day runs like a weekend:{" "}
          {crews
            ? `${crews.day.name} (${crews.day.from}–${crews.day.to}) and ${crews.night.name} (${crews.night.from}–${crews.night.to})`
            : "the weekend's Day and Night crews"}{" "}
          instead of TZ1, TZ2 and TZ3. Turns already on the roster are not changed: afterwards, regenerate every
          coming month the old span or the new one covers.
        </Typography>
        <Alert severity={on ? "warning" : "info"} sx={{ mb: 2 }}>
          {on
            ? `On from ${rota?.specialStartsOn}${rota?.specialEndsOn ? ` to ${rota.specialEndsOn}` : " until switched off"}.`
            : "Off: the normal TZ1, TZ2 and TZ3 rotation."}
        </Alert>
        <TextField
          label="From"
          type="date"
          value={startsOn}
          onChange={(e) => setStartsOn(e.target.value)}
          InputLabelProps={{ shrink: true }}
          sx={{ mr: 2 }}
        />
        <TextField
          label="To (optional)"
          type="date"
          value={endsOn}
          onChange={(e) => setEndsOn(e.target.value)}
          InputLabelProps={{ shrink: true }}
          error={badRange}
          helperText={badRange ? "Ends before it starts" : "Blank: until switched off"}
        />
        {save.error ? (
          <Alert severity="error" sx={{ mt: 2 }}>
            {save.error.message}
          </Alert>
        ) : null}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={save.isPending}>
          Cancel
        </Button>
        {on ? (
          <Button color="error" onClick={() => submit({ startsOn: null, endsOn: null })} disabled={save.isPending}>
            Switch off
          </Button>
        ) : null}
        <Button
          variant="contained"
          onClick={() => submit({ startsOn, endsOn: endsOn || null })}
          disabled={save.isPending || startsOn === "" || badRange}
        >
          {on ? "Save" : "Switch on"}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
