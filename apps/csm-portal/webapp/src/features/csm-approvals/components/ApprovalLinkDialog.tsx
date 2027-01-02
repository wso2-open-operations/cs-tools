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

import { Button, Dialog, DialogActions, DialogContent, DialogTitle, Typography } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import ApprovalShareLink from "@features/csm-approvals/components/ApprovalShareLink";
import type { ApprovalEntityType } from "@features/csm-approvals/types/approvalRequests";

interface ApprovalLinkDialogProps {
  open: boolean;
  entityType: ApprovalEntityType;
  entityId: string;
  onClose: () => void;
}

/** Shown after something is sent for approval with no email: the link to hand to an approver. */
export default function ApprovalLinkDialog({ open, entityType, entityId, onClose }: ApprovalLinkDialogProps): JSX.Element {
  return (
    <Dialog open={open} onClose={onClose} maxWidth="sm" fullWidth>
      <DialogTitle>Sent for approval</DialogTitle>
      <DialogContent>
        <Typography variant="body2" sx={{ mb: 2 }}>
          No email was sent. Share this link with an approver.
        </Typography>
        <ApprovalShareLink entityType={entityType} entityId={entityId} />
      </DialogContent>
      <DialogActions>
        <Button variant="contained" onClick={onClose}>
          Done
        </Button>
      </DialogActions>
    </Dialog>
  );
}
