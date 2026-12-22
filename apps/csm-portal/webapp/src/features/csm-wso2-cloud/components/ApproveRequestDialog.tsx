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
  Typography,
} from "@wso2/oxygen-ui";
import type { JSX } from "react";
import { useCloudDecisionPending, usePatchCloudRequest } from "@features/csm-wso2-cloud/api/usePatchCloudRequest";
import { useLastRequest } from "@features/csm-wso2-cloud/utils/useLastRequest";
import {
  CLOUD_REQUEST_TYPE_LABELS,
  type CloudRequest,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

/** What the approver is about to apply, one line per setting. */
function changeRows(r: CloudRequest): [string, string][] {
  const rows: [string, string][] = [];
  if (r.upgrade) {
    const u = r.upgrade;
    if (u.product) rows.push(["Product", u.product]);
    rows.push(["Plan", u.previousPlanCode ? `${u.previousPlanCode} → ${u.planCode}` : u.planCode]);
    if (u.region) rows.push(["Region", u.region.toUpperCase()]);
    if (u.contractEnd) rows.push(["Contract end", u.contractEnd]);
  }
  if (r.creditLimit) {
    const c = r.creditLimit;
    rows.push([
      "AI credit allowance",
      c.previousLimit !== undefined
        ? `${c.previousLimit.toLocaleString()} → ${c.limit.toLocaleString()}`
        : c.limit.toLocaleString(),
    ]);
    rows.push(["Until", c.expiresOn]);
    if (c.region) rows.push(["Region", String(c.region).toUpperCase()]);
  }
  return rows;
}

/**
 * Confirms an approval. Approving applies the change in WSO2 Cloud at once (a plan change, an AI credit override), so
 * it is never one click from a list row: the dialog restates what will change first. `request` is null while closed.
 */
export default function ApproveRequestDialog({
  request,
  onClose,
}: {
  request: CloudRequest | null;
  onClose: () => void;
}): JSX.Element {
  const shown = useLastRequest(request);
  const resolve = usePatchCloudRequest();
  const deciding = useCloudDecisionPending();

  const handleClose = () => {
    if (resolve.isPending) return;
    resolve.reset();
    onClose();
  };

  const handleConfirm = () => {
    if (!request) return;
    resolve.mutate(
      { id: request.id, status: "approved" },
      {
        onSuccess: () => {
          resolve.reset();
          onClose();
        },
      },
    );
  };

  const rows = shown ? changeRows(shown) : [];

  return (
    <Dialog open={request !== null} onClose={handleClose} maxWidth="sm" fullWidth>
      <DialogTitle>Approve {shown?.number}?</DialogTitle>
      <DialogContent sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
        {shown && (
          <>
            <Typography variant="body2">
              {CLOUD_REQUEST_TYPE_LABELS[shown.type]}: {shown.target.label} ({shown.summary}), raised by{" "}
              {shown.requestedBy}.
            </Typography>
            {rows.length > 0 && (
              <Box
                component="dl"
                sx={{ display: "grid", gridTemplateColumns: "auto 1fr", columnGap: 2, rowGap: 0.75, m: 0 }}
              >
                {rows.map(([label, value]) => (
                  <Box key={label} sx={{ display: "contents" }}>
                    <Typography component="dt" variant="body2" color="text.secondary">
                      {label}
                    </Typography>
                    <Typography component="dd" variant="body2" sx={{ m: 0, overflowWrap: "anywhere" }}>
                      {value}
                    </Typography>
                  </Box>
                ))}
              </Box>
            )}
            {shown.reason && (
              <Typography variant="body2" color="text.secondary" sx={{ overflowWrap: "anywhere" }}>
                Reason: {shown.reason}
              </Typography>
            )}
            <Typography variant="body2" color="text.secondary">
              Approving applies this in WSO2 Cloud straight away.
            </Typography>
          </>
        )}
        {resolve.isError && <Alert severity="error">{resolve.error.message}</Alert>}
      </DialogContent>
      <DialogActions>
        <Button onClick={handleClose} disabled={resolve.isPending}>
          Go back
        </Button>
        <Button variant="contained" color="success" onClick={handleConfirm} disabled={deciding}>
          {resolve.isPending ? "Approving…" : "Approve request"}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
