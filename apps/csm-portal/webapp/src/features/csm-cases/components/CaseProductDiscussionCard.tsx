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

import { Alert, Box, Button, Card, Chip, Skeleton, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX, type ReactNode } from "react";
import { useLocation } from "react-router";
import SemanticChip from "@components/SemanticChip";
import { useCaseRouteOverride } from "@context/case-tabs/CaseRouteOverrideContext";
import { useReportCaseTabDraft } from "@features/case-tabs/hooks/useReportCaseTabDraft";
import { useNavTransition } from "@hooks/useNavTransition";
import { useRetryProductDiscussionCommand } from "@features/csm-cases/api/useProductDiscussionActions";
import { useProductWorkItem } from "@features/csm-cases/api/useProductWorkItem";
import { useProductWorkItemContent } from "@features/csm-cases/api/useProductWorkItemContent";
import { useDiscussionComments } from "@features/csm-cases/components/useDiscussionComments";
import { UnlinkProductDiscussionDialog } from "@features/csm-cases/components/ProductDiscussionsWidget";
import OriginatingCaseIcon from "@features/csm-cases/components/OriginatingCaseIcon";
import ProductDiscussionOverview from "@features/csm-cases/components/ProductDiscussionOverview";
import {
  ProductDiscussionTimelineCard,
  type DiscussionContentQuery,
} from "@features/csm-cases/components/ProductDiscussionTimeline";
import {
  ProductDiscussionActionsProvider,
  ProductDiscussionActionStatus,
  ProductDiscussionComposer,
  ProductDiscussionStateMenu,
} from "@features/csm-cases/components/ProductDiscussionWriteBack";
import {
  useComposedKey,
  type ProductDiscussionActionContext,
} from "@features/csm-cases/components/productDiscussionActionState";
import type {
  ProductDiscussionComment,
  ProductDiscussionDetail,
  ProductDiscussionSummary,
} from "@features/csm-cases/types/productWorkItems";
import {
  productPriorityLabel,
  productPriorityRole,
} from "@features/csm-cases/utils/productDiscussionInfo";
import {
  isOriginatingHere,
  productDiscussionStatusColor,
  productDiscussionStatusLabel,
} from "@features/csm-cases/utils/productWorkItems";

/** How many of the newest timeline entries the card shows. */
const LATEST_ACTIVITY_LIMIT = 3;

export interface CaseProductDiscussionCardProps {
  /** The one discussion linked to the case (from the list; the detail is fetched here). */
  summary: ProductDiscussionSummary;
  caseId: string;
  /** Write permission and an open case: unlink is offered only then. */
  canWrite?: boolean;
  /** Why raising a follow-up is not possible on this case, or null. */
  raiseDisabledReason?: string | null;
  /** Set when the case is read-only for this user (closed case, read-only access). */
  readOnlyReason?: string | null;
  /**
   * Opens the follow-up raise dialog for this discussion. The dialog is hosted by the
   * caller, not this card: a successful raise adds a second discussion to the case, the
   * tab then shows the table instead of this card, and a dialog inside the card would
   * unmount before its "opened" result is seen.
   */
  onRaiseFollowUp: (item: ProductDiscussionDetail) => void;
}

function TitleRow({
  item,
  originatingHere,
  stateMenu,
}: {
  item: ProductDiscussionSummary;
  originatingHere: boolean;
  /** The "Change state" menu, once the detail (and its action provider) has loaded. */
  stateMenu?: ReactNode;
}): JSX.Element {
  const { repository, issueNumber } = item.github;
  const priority = productPriorityLabel(item.priority);
  return (
    // Same shape as the discussion page's header: the identifier, subject and chips in one
    // column, the Change state menu beside the whole column (so the taller button does not
    // push the subject down).
    <Box
      data-testid="product-discussion-card-header"
      sx={{ display: "flex", justifyContent: "space-between", alignItems: "flex-start", gap: 2, flexWrap: "wrap" }}
    >
      <Box sx={{ display: "flex", flexDirection: "column", gap: 1, flex: 1, minWidth: 0 }}>
        <Typography
          variant="h6"
          sx={{ fontFamily: "monospace", fontWeight: 700, letterSpacing: 0.2, lineHeight: 1.2, minWidth: 0 }}
        >
          <Box component="span" sx={{ color: "text.secondary" }}>
            {item.number}
          </Box>
          <Box component="span" sx={{ color: "text.disabled", mx: 0.25 }}>
            /
          </Box>
          <Box component="span" sx={{ color: "text.primary" }}>
            {repository}#{issueNumber}
          </Box>
        </Typography>
        <Typography variant="h5" component="h2" sx={{ overflowWrap: "anywhere" }}>
          {item.title}
        </Typography>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
          <Chip
            size="small"
            variant="outlined"
            color={productDiscussionStatusColor(item)}
            label={productDiscussionStatusLabel(item)}
          />
          {priority && <SemanticChip role={productPriorityRole(item.priority)} label={priority} />}
          {item.category && <Chip size="small" variant="outlined" label={item.category} />}
          {originatingHere && <OriginatingCaseIcon />}
        </Box>
      </Box>
      {stateMenu && <Box sx={{ flexShrink: 0 }}>{stateMenu}</Box>}
    </Box>
  );
}

/** The card's body once the detail has loaded; owns the composer. */
function LoadedBody({
  item,
  caseId,
  canWrite,
  raiseDisabledReason,
  readOnlyReason,
  originatingHere,
  content,
  comments,
  isFetching,
  onRefresh,
  caseLinkState,
  onViewFull,
  onRaiseFollowUp,
}: {
  item: ProductDiscussionDetail;
  caseId: string;
  canWrite: boolean;
  raiseDisabledReason: string | null;
  readOnlyReason: string | null;
  originatingHere: boolean;
  content: DiscussionContentQuery;
  comments: ProductDiscussionComment[];
  isFetching: boolean;
  onRefresh: () => void;
  caseLinkState: unknown;
  onViewFull: () => void;
  onRaiseFollowUp: (item: ProductDiscussionDetail) => void;
}): JSX.Element {
  const retry = useRetryProductDiscussionCommand(item.id);
  const [actionError, setActionError] = useState<string | null>(null);
  const [unlinkOpen, setUnlinkOpen] = useState(false);
  const [composerOpen, setComposerOpen] = useState(false);
  const [draft, setDraft] = useState("");
  const [draftSourceMode, setDraftSourceMode] = useState(false);
  // An unsent comment asks for confirmation when the case tab is closed.
  useReportCaseTabDraft(caseId, composerOpen || draft.trim().length > 0);
  const composedKey = useComposedKey();
  const ctx: ProductDiscussionActionContext = {
    setActionError,
    retrying: retry.isPending,
    retry: (commandId) => {
      setActionError(null);
      retry.mutate({ commandId }, { onError: (e) => setActionError(e.message) });
    },
    followUp: {
      onRaise: () => onRaiseFollowUp(item),
      disabledReason: readOnlyReason ?? raiseDisabledReason,
    },
  };

  return (
    <ProductDiscussionActionsProvider item={item} ctx={ctx}>
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        <TitleRow
          item={item}
          originatingHere={originatingHere}
          stateMenu={
            <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap", justifyContent: "flex-end" }}>
              {canWrite && !originatingHere && (
                <Button
                  size="small"
                  variant="outlined"
                  color="error"
                  onClick={() => setUnlinkOpen(true)}
                  sx={{ textTransform: "none" }}
                >
                  Unlink from this case
                </Button>
              )}
              <ProductDiscussionStateMenu item={item} />
            </Box>
          }
        />
        <ProductDiscussionOverview
          item={item}
          caseLinkState={caseLinkState}
          content={content.data}
          contentLoading={content.isPending}
        />
        <ProductDiscussionActionStatus />
        {actionError && (
          <Alert severity="error" role="alert">
            {actionError}
          </Alert>
        )}

        <ProductDiscussionComposer
          item={item}
          open={composerOpen}
          onOpenChange={setComposerOpen}
          draft={draft}
          onDraftChange={setDraft}
          sourceMode={draftSourceMode}
          onSourceModeChange={setDraftSourceMode}
          composedKey={composedKey}
        />

        <ProductDiscussionTimelineCard
          item={item}
          content={content}
          comments={comments}
          isFetching={isFetching}
          onRefresh={onRefresh}
          limit={LATEST_ACTIVITY_LIMIT}
        />
        <Box sx={{ display: "flex", justifyContent: "flex-end" }}>
          <Button size="small" variant="outlined" onClick={onViewFull} sx={{ textTransform: "none" }}>
            View full discussion
          </Button>
        </Box>
      </Box>

      {unlinkOpen && (
        <UnlinkProductDiscussionDialog caseId={caseId} item={item} onClose={() => setUnlinkOpen(false)} />
      )}
    </ProductDiscussionActionsProvider>
  );
}

/**
 * The single product discussion linked to a case, in one card: identifier, title and chips,
 * key facts, the three newest activity entries, the write-back
 * controls (same gating as the discussion's own page) and a link to the full page.
 */
export function CaseProductDiscussionCard({
  summary,
  caseId,
  canWrite = false,
  raiseDisabledReason = null,
  readOnlyReason = null,
  onRaiseFollowUp,
}: CaseProductDiscussionCardProps): JSX.Element {
  const { data: detail, isError, isFetching, refetch } = useProductWorkItem(summary.id);
  // The latest activity shows the GitHub content, so it is read here (not for the title and chips).
  const content = useProductWorkItemContent(summary.id, detail?.linkState === "ACTIVE");
  const comments = useDiscussionComments(detail, content.data);
  // Always the REAL router for the navigation (a case tab's override navigate
  // only opens a tab); the override is read only for where this card is "now".
  const navigate = useNavTransition();
  const routedLocation = useLocation();
  const routeOverride = useCaseRouteOverride();
  const from = `${routeOverride?.pathname ?? routedLocation.pathname}${routeOverride?.search ?? routedLocation.search}`;
  const parentState = (routeOverride ? routeOverride.state : routedLocation.state) ?? null;
  const caseLinkState = { from, parentState };
  const originatingHere = isOriginatingHere(summary, caseId);

  return (
    <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }}>
      {!detail && <TitleRow item={summary} originatingHere={originatingHere} />}
      {detail ? (
        <LoadedBody
          item={detail}
          caseId={caseId}
          canWrite={canWrite}
          raiseDisabledReason={raiseDisabledReason}
          readOnlyReason={readOnlyReason}
          originatingHere={originatingHere}
          content={content}
          comments={comments}
          isFetching={isFetching || content.isFetching}
          onRefresh={() => {
            void refetch();
            if (detail?.linkState === "ACTIVE") void content.refetch();
          }}
          caseLinkState={caseLinkState}
          onRaiseFollowUp={onRaiseFollowUp}
          onViewFull={() =>
            navigate(`/product-discussions/${encodeURIComponent(summary.id)}`, { state: caseLinkState })
          }
        />
      ) : detail === null ? (
        <Typography variant="body2" color="text.secondary">
          This product discussion was not found.
        </Typography>
      ) : isError ? (
        <Alert
          severity="error"
          action={
            <Button color="inherit" size="small" onClick={() => void refetch()} sx={{ textTransform: "none" }}>
              Retry
            </Button>
          }
        >
          Could not load this product discussion.
        </Alert>
      ) : (
        <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }} aria-busy="true">
          <Skeleton variant="rounded" height={72} />
          <Skeleton variant="text" width="40%" />
          <Skeleton variant="rounded" height={96} />
        </Box>
      )}
    </Card>
  );
}

export default CaseProductDiscussionCard;
