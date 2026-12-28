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

import { Alert, Box, Button, Card, MenuItem, TextField, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import { Link as RouterLink, useSearchParams } from "react-router";
import {
  CALL_ALERT_REASON_MAX,
  DEFAULT_CALL_ALERT_STOP_REASON,
  callAlertReasonError,
  callAlertReasonLength,
  stopCallAlertsErrorMessage,
  useCallAlertStopPermission,
  useStopCallAlerts,
  type CallAlertTargetType,
} from "@features/csm-operations/api/useCallAlertStops";
import CallAlertsPermissionError from "@features/csm-operations/components/CallAlertsPermissionError";

const TYPE_OPTIONS: { value: CallAlertTargetType; label: string; hint: string }[] = [
  { value: "case", label: "Case", hint: "The case's id (UUID)." },
  { value: "incident", label: "Incident", hint: "The incident's id (UUID)." },
  { value: "git_issue", label: "SME Git issue", hint: "owner/repo#number, e.g. example-org/repo#42." },
  { value: "mail_alert", label: "Alert email rule", hint: "The alert email rule's name." },
];

function parseType(raw: string | null): CallAlertTargetType {
  return TYPE_OPTIONS.find((o) => o.value === raw)?.value ?? "case";
}

/** Where to open the record a stop was asked for, if it has a page. */
function recordPath(type: CallAlertTargetType, id: string): string | null {
  if (type === "case") return `/cases/${encodeURIComponent(id)}`;
  if (type === "incident") return `/operations/incidents/${encodeURIComponent(id)}`;
  return null;
}

/**
 * Landing page for the "Stop calls" links in Google Chat cards:
 * `/operations/call-alerts/stop?type=case&id=<id>`. Not in any menu.
 */
export default function StopCallAlertsPage(): JSX.Element {
  const [params] = useSearchParams();
  const stop = useStopCallAlerts();
  const [type, setType] = useState<CallAlertTargetType>(parseType(params.get("type")));
  // Asked per kind: a CRE rota admin may stop a case's calls, not an incident's.
  const permission = useCallAlertStopPermission(type);
  // useSearchParams already decodes %2F / %23 once.
  const [targetId, setTargetId] = useState(params.get("id") ?? "");
  const [reason, setReason] = useState(DEFAULT_CALL_ALERT_STOP_REASON);
  const [touched, setTouched] = useState(false);

  const option = TYPE_OPTIONS.find((o) => o.value === type) ?? TYPE_OPTIONS[0];
  const problem = callAlertReasonError(reason);
  const id = targetId.trim();
  const open = recordPath(type, id);

  const checking = permission.isLoading;
  const checkFailed = permission.isError;
  const denied = !checking && !checkFailed && !permission.data;

  let body: JSX.Element;
  if (stop.isSuccess) {
    body = (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
        <Alert severity="success">Stop request sent.</Alert>
        {open && (
          <Button component={RouterLink} to={open} size="small" sx={{ alignSelf: "flex-start" }}>
            Open the {type}
          </Button>
        )}
      </Box>
    );
  } else {
    body = (
      <Box
        component="form"
        sx={{ display: "flex", flexDirection: "column", gap: 2 }}
        onSubmit={(e) => {
          e.preventDefault();
          setTouched(true);
          if (problem || !id || stop.isPending || !permission.data) return;
          stop.mutate({ targetType: type, targetId: id, reason: reason.trim() });
        }}
      >
        {stop.isError && <Alert severity="error">{stopCallAlertsErrorMessage(stop.error)}</Alert>}
        {checking && <Typography variant="body2">Checking your access...</Typography>}
        {checkFailed && (
          <CallAlertsPermissionError
            message="We couldn't check whether you may stop call alerts."
            onRetry={() => void permission.refetch()}
          />
        )}
        {denied && (
          <Alert severity="info">
            Only CRE, SRE and SME rota admins, the portal admin, the CRE and CS heads and, for a case, the
            Americas Team Lead can stop call alerts.
          </Alert>
        )}
        <Typography variant="body2">
          Stops the calls that are ringing now. Later events start new calls as usual.
        </Typography>
        <TextField
          select
          label="Type"
          size="small"
          fullWidth
          value={type}
          disabled={stop.isPending}
          onChange={(e) => {
            setType(parseType(e.target.value));
            if (stop.isError) stop.reset();
          }}
        >
          {TYPE_OPTIONS.map((o) => (
            <MenuItem key={o.value} value={o.value}>
              {o.label}
            </MenuItem>
          ))}
        </TextField>
        <TextField
          label="Target"
          required
          size="small"
          fullWidth
          value={targetId}
          disabled={stop.isPending}
          onChange={(e) => {
            setTargetId(e.target.value);
            if (stop.isError) stop.reset();
          }}
          helperText={option.hint}
        />
        {open && (
          <Button component={RouterLink} to={open} size="small" sx={{ alignSelf: "flex-start" }}>
            Open the {type}
          </Button>
        )}
        <TextField
          label="Reason"
          required
          multiline
          minRows={3}
          fullWidth
          size="small"
          value={reason}
          disabled={stop.isPending}
          onChange={(e) => {
            setReason(e.target.value);
            if (stop.isError) stop.reset();
          }}
          onBlur={() => setTouched((t) => t || callAlertReasonLength(reason) > 0)}
          error={touched && problem !== null}
          helperText={`${touched && problem ? `${problem} ` : ""}${callAlertReasonLength(reason)}/${CALL_ALERT_REASON_MAX}`}
        />
        <Button
          type="submit"
          variant="contained"
          color="error"
          disabled={problem !== null || !id || stop.isPending || !permission.data}
          loading={stop.isPending}
          sx={{ alignSelf: "flex-start" }}
        >
          Stop calls
        </Button>
      </Box>
    );
  }

  return (
    <Box sx={{ maxWidth: 560 }}>
      <Typography variant="h5" sx={{ mb: 2 }}>
        Stop call alerts
      </Typography>
      <Card sx={{ p: 2.5 }}>{body}</Card>
    </Box>
  );
}
