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
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  InputLabel,
  MenuItem,
  Select,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import { incidentStateLabel } from "@features/csm-operations/utils/incidents";
import {
  INCIDENT_RESOLUTION_CODES,
  INCIDENT_RESOLUTION_CODE_LABELS,
} from "@features/csm-operations/utils/incidentResolution";
import SmartIncidentResolveWarning from "@features/csm-operations/components/SmartIncidentResolveWarning";
import type { SmartLinkedIncident } from "@features/csm-operations/utils/smartIncidents";
import type { BeIncidentResolutionCode, BeIncidentState } from "@api/backend/types";

interface IncidentResolutionDialogProps {
  /** The transition this dialog is confirming — always RESOLVED or CLOSED. */
  target: Extract<BeIncidentState, "RESOLVED" | "CLOSED">;
  isSubmitting: boolean;
  /** Open child incidents (not Resolved, Closed or Cancelled) of this one.
   * Resolving it resolves them too, so the dialog says so. */
  openChildCount?: number;
  /** For a smart incident: the open incidents its alerts raised. Resolving it resolves them too, so the dialog
   * warns first and names them. */
  smartLinkedIncidents?: SmartLinkedIncident[];
  onClose: () => void;
  onSubmit: (fields: {
    resolutionCode: BeIncidentResolutionCode;
    resolutionNotes: string;
  }) => void;
}

/**
 * Collects the resolution code + notes required before an incident can move
 * to `RESOLVED`/`CLOSED` (see `BeUpdateIncidentPayload`'s doc comment).
 * Doubles as the confirmation step for these two transitions, same role
 * `ResolutionDialog` plays for a case's close/propose-solution — there is no
 * separate plain confirm dialog for them.
 */
export default function IncidentResolutionDialog({
  target,
  isSubmitting,
  openChildCount = 0,
  smartLinkedIncidents = [],
  onClose,
  onSubmit,
}: IncidentResolutionDialogProps): JSX.Element {
  const [resolutionCode, setResolutionCode] = useState<BeIncidentResolutionCode | "">("");
  const [resolutionNotes, setResolutionNotes] = useState("");
  const [touched, setTouched] = useState(false);

  const hasCode = resolutionCode !== "";
  const hasNotes = resolutionNotes.trim().length > 0;
  const canSubmit = hasCode && hasNotes && !isSubmitting;

  return (
    <Dialog open onClose={onClose} maxWidth="xs" fullWidth>
      <DialogTitle>Move to {incidentStateLabel(target)}</DialogTitle>
      <DialogContent dividers sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        <Typography variant="body2" color="text.secondary">
          A resolution is required to move this incident to{" "}
          {incidentStateLabel(target)}.
        </Typography>
        {/* Only Resolved cascades: closing or cancelling a parent leaves its
            children as they are. */}
        {target === "RESOLVED" && openChildCount > 0 && (
          <Alert severity="info">
            This will also resolve {openChildCount} open child{" "}
            {openChildCount === 1 ? "incident" : "incidents"} (and their own open
            children). Children without a resolution of their own get this one.
          </Alert>
        )}
        {target === "RESOLVED" && <SmartIncidentResolveWarning linked={smartLinkedIncidents} />}
        <FormControl fullWidth size="small" required error={touched && !hasCode}>
          <InputLabel
            id="incident-resolution-code-label"
            shrink={resolutionCode !== ""}
            sx={{ top: "0px !important" }}
          >
            Resolution code
          </InputLabel>
          <Select
            labelId="incident-resolution-code-label"
            label="Resolution code"
            value={resolutionCode}
            notched={resolutionCode !== ""}
            disabled={isSubmitting}
            onChange={(e) =>
              setResolutionCode(e.target.value as BeIncidentResolutionCode)
            }
            onBlur={() => setTouched(true)}
          >
            {INCIDENT_RESOLUTION_CODES.map((code) => (
              <MenuItem key={code} value={code}>
                {INCIDENT_RESOLUTION_CODE_LABELS[code]}
              </MenuItem>
            ))}
          </Select>
        </FormControl>
        <TextField
          label="Resolution notes"
          required
          fullWidth
          multiline
          minRows={3}
          value={resolutionNotes}
          onChange={(e) => setResolutionNotes(e.target.value)}
          onBlur={() => setTouched(true)}
          error={touched && !hasNotes}
          helperText={
            touched && !hasNotes
              ? "Resolution notes are required."
              : "Describe the resolution…"
          }
          disabled={isSubmitting}
        />
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={isSubmitting}>
          Cancel
        </Button>
        <Button
          variant="contained"
          color="success"
          disabled={!canSubmit}
          onClick={() => {
            if (resolutionCode === "" || !hasNotes) {
              setTouched(true);
              return;
            }
            onSubmit({
              resolutionCode,
              resolutionNotes: resolutionNotes.trim(),
            });
          }}
        >
          {isSubmitting ? "Saving…" : `Move to ${incidentStateLabel(target)}`}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
