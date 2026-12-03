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

import { Alert, Box, Button, Card, Skeleton, Tooltip, Typography } from "@wso2/oxygen-ui";
import { GitBranch, RefreshCw } from "@wso2/oxygen-ui-icons-react";
import { useState, type JSX } from "react";
import RefreshButton from "@components/RefreshButton";
import { useCaseProductWorkItems } from "@features/csm-cases/api/useCaseProductWorkItems";
import { CaseProductDiscussionCard } from "@features/csm-cases/components/CaseProductDiscussionCard";
import LinkProductDiscussionDialog from "@features/csm-cases/components/LinkProductDiscussionDialog";
import { RaiseProductDiscussionDialog } from "@features/csm-cases/components/RaiseProductDiscussionDialog";
import {
  LinkExistingButton,
  ProductDiscussionsTable,
} from "@features/csm-cases/components/ProductDiscussionsWidget";
import type { ProductDiscussionDetail } from "@features/csm-cases/types/productWorkItems";
import { followUpInitialValues } from "@features/csm-cases/utils/raiseProductDiscussion";

export interface CaseProductDiscussionsTabProps {
  caseId: string;
  caseNumber?: string;
  productName?: string;
  /** Write permission and an open case. */
  canWrite: boolean;
  /** Why the case is read-only for this user (shown instead of the buttons), or null. */
  readOnlyReason: string | null;
  /** Why raising a product discussion is not possible on this case, or null. */
  raiseDisabledReason: string | null;
  /** Opens the raise dialog (the same one the action bar's "Open product discussion" opens). */
  onRaise: () => void;
}

/**
 * The case page's Discussions tab: an empty state with the two ways to
 * get one, a single discussion as a full card, or several as a table. The tab
 * is shown only when the list is available (the page hides it on 404 / 403).
 */
export function CaseProductDiscussionsTab({
  caseId,
  caseNumber,
  productName,
  canWrite,
  readOnlyReason,
  raiseDisabledReason,
  onRaise,
}: CaseProductDiscussionsTabProps): JSX.Element {
  const { data, isPending, isError, refetch, isFetching, dataUpdatedAt } = useCaseProductWorkItems(caseId);
  const [linkOpen, setLinkOpen] = useState(false);
  // The follow-up dialog lives here, not in the single-discussion card: a raise that
  // succeeds adds a second discussion, the card gives way to the table, and the dialog
  // has to stay open to show its result.
  const [followUpFrom, setFollowUpFrom] = useState<ProductDiscussionDetail | null>(null);
  const items = data ?? [];

  const linkDialog = linkOpen && (
    <LinkProductDiscussionDialog
      caseId={caseId}
      caseNumber={caseNumber}
      productName={productName}
      onClose={() => setLinkOpen(false)}
    />
  );

  const followUpDialog = followUpFrom && (
    <RaiseProductDiscussionDialog
      caseId={caseId}
      open
      onClose={() => setFollowUpFrom(null)}
      initialValues={followUpInitialValues(followUpFrom)}
    />
  );

  if (isPending) {
    return (
      <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }} aria-busy="true">
        <Box sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
          <GitBranch size={16} />
          <Typography variant="subtitle2">Discussions</Typography>
        </Box>
        <Skeleton variant="text" width="60%" />
        <Skeleton variant="rounded" height={48} />
      </Card>
    );
  }

  if (isError && data == null) {
    return (
      <Alert
        severity="error"
        action={
          <Button
            color="inherit"
            size="small"
            startIcon={<RefreshCw size={14} />}
            onClick={() => void refetch()}
            sx={{ textTransform: "none" }}
          >
            Retry
          </Button>
        }
      >
        Could not load product discussions.
      </Alert>
    );
  }

  if (items.length === 0) {
    return (
      <Card sx={{ p: 4, display: "flex", flexDirection: "column", alignItems: "center", gap: 2, textAlign: "center" }}>
        <Typography variant="body2" color="text.secondary">
          No product discussion is linked to this case yet.
        </Typography>
        {readOnlyReason ? (
          <Typography variant="caption" color="text.secondary">
            {readOnlyReason}
          </Typography>
        ) : (
          <Box sx={{ display: "flex", gap: 1, flexWrap: "wrap", justifyContent: "center" }}>
            <Tooltip title={raiseDisabledReason ?? ""}>
              <Box component="span">
                <Button
                  size="small"
                  variant="contained"
                  disabled={!!raiseDisabledReason}
                  onClick={onRaise}
                  sx={{ textTransform: "none" }}
                >
                  Open product discussion
                </Button>
              </Box>
            </Tooltip>
            <LinkExistingButton onClick={() => setLinkOpen(true)} />
          </Box>
        )}
        {linkDialog}
        {followUpDialog}
      </Card>
    );
  }

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
      <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 1, flexWrap: "wrap" }}>
        <Typography variant="subtitle2">{`Discussions (${items.length})`}</Typography>
        {/* No Link button here: the empty state offers Open and Link together, and with
            discussions present both stay in the case's More menu (Link alone would be
            inconsistent). */}
        <RefreshButton
          onRefresh={() => void refetch()}
          isFetching={isFetching}
          updatedAt={dataUpdatedAt}
          label="Refresh discussions"
        />
      </Box>
      {items.length === 1 ? (
        <CaseProductDiscussionCard
          key={items[0].id}
          summary={items[0]}
          caseId={caseId}
          canWrite={canWrite}
          raiseDisabledReason={raiseDisabledReason}
          readOnlyReason={readOnlyReason}
          onRaiseFollowUp={setFollowUpFrom}
        />
      ) : (
        <ProductDiscussionsTable items={items} caseId={caseId} canWrite={canWrite} />
      )}
      {linkDialog}
      {followUpDialog}
    </Box>
  );
}

export default CaseProductDiscussionsTab;
