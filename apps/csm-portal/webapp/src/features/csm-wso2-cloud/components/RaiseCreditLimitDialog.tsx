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
  Skeleton,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import { useNavTransition } from "@hooks/useNavTransition";
import { useGetAICreditOverrides } from "@features/csm-wso2-cloud/api/useGetAICredits";
import { usePostCloudRequest } from "@features/csm-wso2-cloud/api/usePostCloudRequest";
import { MetaCell, MetaGrid } from "@features/csm-wso2-cloud/components/Wso2CloudCommon";
import { WSO2_CLOUD_BASE } from "@features/csm-wso2-cloud/config/wso2CloudNavItems";
import {
  endOfMonth,
  formatCredits,
  maxRaise,
  raiseProblem,
  raiseReason,
} from "@features/csm-wso2-cloud/utils/aiCredits";
import { formatDate } from "@features/csm-wso2-cloud/utils/format";
import type { AICreditOverride, AICreditUsage, CloudRegion } from "@features/csm-wso2-cloud/types/wso2Cloud";

/**
 * Requests a raise of one organisation's AI credit allowance. Nothing changes
 * until someone else approves it; then WSO2 Cloud's billing makes the new
 * amount the whole allowance until the end of the chosen day, replacing any
 * override the org has. The org's overrides are read here, once, rather than
 * for every row of the list (each billing read is audited). `usage` is null
 * while closed.
 */
export default function RaiseCreditLimitDialog({
  usage,
  region,
  onClose,
}: {
  usage: AICreditUsage | null;
  region?: CloudRegion;
  onClose: () => void;
}): JSX.Element {
  // Held here, not in the form, so the backdrop and Escape cannot close the dialog while a request is in flight.
  const post = usePostCloudRequest();
  const handleClose = () => {
    if (post.isPending) return;
    post.reset();
    onClose();
  };
  return (
    <Dialog open={!!usage} onClose={handleClose} maxWidth="sm" fullWidth>
      {/* Keyed on the organisation, so the form starts again for each one. */}
      {usage && (
        <RaiseForm
          key={usage.organizationId}
          usage={usage}
          region={region}
          post={post}
          onCancel={handleClose}
          onDone={() => {
            post.reset();
            onClose();
          }}
        />
      )}
    </Dialog>
  );
}

function RaiseForm({
  usage,
  region,
  post,
  onCancel,
  onDone,
}: {
  usage: AICreditUsage;
  region?: CloudRegion;
  post: ReturnType<typeof usePostCloudRequest>;
  /** Closes the dialog unless a request is in flight. */
  onCancel: () => void;
  /** Closes the dialog after the request was raised. */
  onDone: () => void;
}): JSX.Element {
  const navigate = useNavTransition();
  const overrides = useGetAICreditOverrides(usage.organizationId, region);
  // Refreshed on submit, so a dialog left open past midnight (UTC) is checked against the new day.
  const [today, setToday] = useState(() => new Date());
  const max = maxRaise(usage.planCode, usage.limit);
  const [limit, setLimit] = useState(String(Math.min(usage.limit * 2, max)));
  const [expiresOn, setExpiresOn] = useState(endOfMonth(today));
  const [ticketUrl, setTicketUrl] = useState("");
  const [reason, setReason] = useState("");
  const [touched, setTouched] = useState(false);

  const problem = raiseProblem({ limit, expiresOn, ticketUrl, reason }, max, today);
  const active = overrides.data?.find((o) => o.active);
  const ended = (overrides.data ?? []).filter((o) => !o.active).slice(0, 5);
  const label = usage.organizationName ?? usage.organizationId;

  const handleSubmit = () => {
    setTouched(true);
    const now = new Date();
    if (raiseProblem({ limit, expiresOn, ticketUrl, reason }, max, now)) {
      setToday(now);
      return;
    }
    post.mutate(
      {
        type: "raise_ai_credit_limit",
        target: { kind: "organization", id: usage.organizationId, label },
        reason: raiseReason(ticketUrl, reason),
        creditLimit: {
          limit: Number(limit),
          expiresOn,
          region,
          previousLimit: usage.limit,
          planCode: usage.planCode,
        },
      },
      {
        onSuccess: (created) => {
          onDone();
          navigate(`${WSO2_CLOUD_BASE}/requests/${created.id}`);
        },
      },
    );
  };

  return (
    <>
      <DialogTitle>Raise AI credits</DialogTitle>
      <DialogContent sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        <Typography variant="body2" color="text.secondary">
          This raises a request for someone else to approve. Once approved, the new amount becomes the organization&apos;s
          whole monthly allowance until the end of the chosen day (UTC), replacing any override it has.
        </Typography>
        <MetaGrid>
          <MetaCell label="Organization" mono={!usage.organizationName}>
            {label}
          </MetaCell>
          <MetaCell label="Plan">{usage.planCode ?? "—"}</MetaCell>
          <MetaCell label="Used this month">
            {formatCredits(usage.used)} of {formatCredits(usage.limit)}
          </MetaCell>
        </MetaGrid>

        {overrides.isLoading ? (
          <Skeleton variant="rounded" height={40} />
        ) : overrides.isError ? (
          <Alert severity="warning" variant="outlined">
            Could not read this organization&apos;s overrides. You can still raise the request.
          </Alert>
        ) : (
          <OverrideSummary active={active} ended={ended} />
        )}

        <TextField
          required
          size="small"
          label="New allowance (credits)"
          value={limit}
          onChange={(e) => setLimit(e.target.value)}
          helperText={`The whole monthly allowance, not an amount to add. At most ${formatCredits(max)}.`}
          slotProps={{ htmlInput: { inputMode: "numeric" } }}
        />
        <TextField
          required
          type="date"
          size="small"
          label="Until"
          value={expiresOn}
          onChange={(e) => setExpiresOn(e.target.value)}
          helperText="The last day the new allowance applies; then the plan's allowance applies again."
          slotProps={{ inputLabel: { shrink: true } }}
        />
        <TextField
          required
          size="small"
          label="Ticket link"
          value={ticketUrl}
          onChange={(e) => setTicketUrl(e.target.value)}
          placeholder="https://"
        />
        <TextField
          required
          size="small"
          label="Reason"
          value={reason}
          onChange={(e) => setReason(e.target.value)}
          multiline
          minRows={2}
          helperText="Why the customer needs more. The approver and WSO2 Cloud's billing audit log see it, so leave out personal data."
          slotProps={{ htmlInput: { maxLength: 1500 } }}
        />
        {touched && problem && <Alert severity="error">{problem}</Alert>}
        {post.isError && <Alert severity="error">{post.error.message}</Alert>}
      </DialogContent>
      <DialogActions>
        <Button onClick={onCancel} disabled={post.isPending}>
          Cancel
        </Button>
        <Button variant="contained" onClick={handleSubmit} disabled={post.isPending || (touched && !!problem)}>
          Request raise
        </Button>
      </DialogActions>
    </>
  );
}

function OverrideSummary({ active, ended }: { active?: AICreditOverride; ended: AICreditOverride[] }): JSX.Element {
  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 0.5 }}>
      <Typography variant="body2">
        {active
          ? `Active override: ${formatCredits(active.limit)}${active.expiresAt ? ` until ${formatDate(active.expiresAt)}` : ""}.`
          : "No active override: the plan's allowance applies."}
      </Typography>
      {ended.length > 0 && (
        <Typography variant="caption" color="text.secondary">
          Earlier overrides:{" "}
          {ended
            .map((o) => `${formatCredits(o.limit)}${o.expiresAt ? ` until ${formatDate(o.expiresAt)}` : ""}`)
            .join("; ")}
        </Typography>
      )}
    </Box>
  );
}
