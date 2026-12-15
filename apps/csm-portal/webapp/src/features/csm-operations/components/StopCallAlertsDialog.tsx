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

import { Alert, Box, Button, Dialog, DialogActions, DialogContent, DialogContentText, DialogTitle, TextField } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import { useSuccessBanner } from "@context/success-banner/SuccessBannerContext";
import {
  CALL_ALERT_REASON_MAX,
  DEFAULT_CALL_ALERT_STOP_REASON,
  callAlertReasonError,
  callAlertReasonLength,
  stopCallAlertsErrorMessage,
  useStopCallAlerts,
  type CallAlertTargetType,
} from "@features/csm-operations/api/useCallAlertStops";

interface StopCallAlertsDialogProps {
  targetType: CallAlertTargetType;
  targetId: string;
  /** What the target is called in the sentence, e.g. "case" or "incident". */
  noun: string;
  onClose: () => void;
}

/** Collects a reason and asks for the ringing calls on one target to stop. */
export default function StopCallAlertsDialog({
  targetType,
  targetId,
  noun,
  onClose,
}: StopCallAlertsDialogProps): JSX.Element {
  const [reason, setReason] = useState(DEFAULT_CALL_ALERT_STOP_REASON);
  const [touched, setTouched] = useState(false);
  const stop = useStopCallAlerts();
  const { showSuccess } = useSuccessBanner();
  const problem = callAlertReasonError(reason);
  const busy = stop.isPending;

  const submit = (): void => {
    setTouched(true);
    if (problem || busy) return;
    stop.mutate(
      { targetType, targetId, reason: reason.trim() },
      {
        onSuccess: () => {
          showSuccess("Stop request sent.");
          onClose();
        },
      },
    );
  };

  return (
    <Dialog
      open
      onClose={() => {
        if (!busy) onClose();
      }}
      maxWidth="xs"
      fullWidth
      aria-labelledby="stop-call-alerts-title"
      aria-describedby="stop-call-alerts-body"
    >
      <DialogTitle id="stop-call-alerts-title">Stop call alerts</DialogTitle>
      <DialogContent dividers>
        <Box sx={{ display: "flex", flexDirection: "column", gap: 2, pt: 0.5 }}>
          {stop.isError && <Alert severity="error">{stopCallAlertsErrorMessage(stop.error)}</Alert>}
          <DialogContentText id="stop-call-alerts-body" variant="body2">
            {`Stops the calls that are ringing now for this ${noun}. Later events start new calls as usual.`}
          </DialogContentText>
          <TextField
            label="Reason"
            required
            multiline
            minRows={3}
            fullWidth
            size="small"
            autoFocus
            value={reason}
            disabled={busy}
            onChange={(e) => {
              setReason(e.target.value);
              if (stop.isError) stop.reset();
            }}
            onBlur={() => setTouched((t) => t || callAlertReasonLength(reason) > 0)}
            error={touched && problem !== null}
            helperText={`${touched && problem ? `${problem} ` : ""}${callAlertReasonLength(reason)}/${CALL_ALERT_REASON_MAX}`}
          />
        </Box>
      </DialogContent>
      <DialogActions>
        <Button color="inherit" onClick={onClose} disabled={busy}>
          Cancel
        </Button>
        <Button variant="contained" color="error" onClick={submit} disabled={problem !== null || busy} loading={busy}>
          Stop calls
        </Button>
      </DialogActions>
    </Dialog>
  );
}
