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

import { Alert, Box, Button, Chip, Skeleton, Tab, Tabs, Typography } from "@wso2/oxygen-ui";
import { Activity, ArrowLeft, Clock, RefreshCw } from "@wso2/oxygen-ui-icons-react";
import { useEffect, useRef, useState, type JSX } from "react";
import { useLocation } from "react-router";
import type {
  ProductGitHubCommand,
  ProductDiscussionComment,
} from "@features/csm-cases/types/productWorkItems";
import { NonStandardColumnHint } from "@features/csm-cases/components/ProductDiscussionSlaStanding";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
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
import {
  ProductDiscussionTimelineCard,
  discussionTimelineCount,
} from "@features/csm-cases/components/ProductDiscussionTimeline";
import ProductDiscussionOverview from "@features/csm-cases/components/ProductDiscussionOverview";
import SemanticChip from "@components/SemanticChip";
import { WorkItemSlaCard } from "@features/csm-sla/components/WorkItemSlaCard";
import { productDiscussionSlaToRow } from "@features/csm-sla/utils/productDiscussionSlaRow";
import { ProductDiscussionStatusTimeline } from "@features/csm-sla/components/ProductDiscussionStatusTimeline";
import { useQueryParamTabs } from "@hooks/useSectionTabs";
import {
  productPriorityLabel,
  productPriorityRole,
  productResponseSlaName,
} from "@features/csm-cases/utils/productDiscussionInfo";
import { useProductWorkItem } from "@features/csm-cases/api/useProductWorkItem";
import { useProductWorkItemContent } from "@features/csm-cases/api/useProductWorkItemContent";
import { useDiscussionComments } from "@features/csm-cases/components/useDiscussionComments";
import { useGetCsmCaseDetail } from "@features/csm-cases/api/useGetCsmCaseDetail";
import { RaiseProductDiscussionDialog } from "@features/csm-cases/components/RaiseProductDiscussionDialog";
import {
  followUpInitialValues,
  raiseProductDiscussionDisabledReason,
} from "@features/csm-cases/utils/raiseProductDiscussion";
import { useRetryProductDiscussionCommand } from "@features/csm-cases/api/useProductDiscussionActions";
import {
  productDiscussionStatusColor,
  productDiscussionStatusLabel,
  productLinkStateLabel,
} from "@features/csm-cases/utils/productWorkItems";
import { scrollToFragmentWithRetry } from "@features/csm-cases/utils/permalinkScroll";
import { useCaseRouteOverride } from "@context/case-tabs/CaseRouteOverrideContext";
import { useReportCaseTabMeta } from "@features/case-tabs/hooks/useReportCaseTabMeta";
import { useReportCaseTabDraft } from "@features/case-tabs/hooks/useReportCaseTabDraft";
import { useNavTransition } from "@hooks/useNavTransition";
import { useNormalizedIdParam } from "@hooks/useNormalizedIdParam";

const DEFAULT_BACK_PATH = "/cases";

const UUID_IN_PATH = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i;

/** The case a follow-up discussion is raised on: the case the user came from when it is linked
 * to this discussion (or is its originating case), else the originating case. */
function followUpTargetCaseId(
  item: { case?: { id: string } | null; linkedCases?: { id: string }[] },
  from: string | undefined,
): string | undefined {
  const origin = item.case?.id;
  const pathname = (from ?? "").split(/[?#]/)[0];
  const fromCaseId = UUID_IN_PATH.exec(pathname)?.[0];
  if (fromCaseId) {
    const linked = (item.linkedCases ?? []).some((c) => c.id.toLowerCase() === fromCaseId.toLowerCase());
    if (linked || origin?.toLowerCase() === fromCaseId.toLowerCase()) {
      return (item.linkedCases ?? []).find((c) => c.id.toLowerCase() === fromCaseId.toLowerCase())?.id ?? origin;
    }
  }
  return origin;
}

type ProductDiscussionTabId = "activities" | "sla";
const TAB_DEFS: Array<{ id: ProductDiscussionTabId; label: string; icon: JSX.Element }> = [
  { id: "activities", label: "Activities", icon: <Activity size={16} /> },
  { id: "sla", label: "SLAs", icon: <Clock size={16} /> },
];
const TAB_IDS: readonly ProductDiscussionTabId[] = TAB_DEFS.map((t) => t.id);

/**
 * One product discussion as a page (and as an in-app tab, see `CaseDetailRouteSync`),
 * laid out like the support case page: header, Overview card, then Activities
 * (the comment composer, the description and the activity timeline) and SLAs
 * (the SLA table and the status timeline) tabs kept in `?tab=`. The description
 * and comment bodies are untrusted GitHub markdown, rendered as sanitized
 * GitHub-flavoured Markdown by the timeline components.
 */
export default function ProductDiscussionDetailPage(): JSX.Element {
  // Real router hooks are called unconditionally; their values are used only
  // when this instance is not part of an open tab (same pattern as
  // `CsmChangeRequestDetailPage`).
  const routedId = useNormalizedIdParam("id");
  const routedNavigate = useNavTransition();
  const routedLocation = useLocation();
  const routedLocationState = routedLocation.state;
  const routeOverride = useCaseRouteOverride();
  const id = routeOverride?.caseId ?? routedId;
  // Back always uses the REAL router: through the override, a Back to
  // `/cases/X` would only call `openTab` and never change the URL. Handing
  // `parentState` back also keeps the case's own stored Back target intact.
  const backState = (routeOverride ? routeOverride.state : routedLocationState) as
    | { from?: string; parentState?: unknown }
    | undefined;
  const backTarget = backState?.from ?? DEFAULT_BACK_PATH;

  const { data: item, isLoading, isError, isFetching, dataUpdatedAt, refetch } = useProductWorkItem(id);
  // The GitHub content (description, issue facts, comments) is its own query: the detail's
  // polling never requests it. It is read on mount, on the refresh buttons, and when a queued
  // write is seen delivered (`useProductWorkItem`).
  // A link that is not ACTIVE has no reachable issue: its content is never requested.
  const linkActive = item?.linkState === "ACTIVE";
  const contentQuery = useProductWorkItemContent(id, linkActive);
  const comments = useDiscussionComments(item, contentQuery.data);
  const refreshAll = (): void => {
    void refetch();
    if (linkActive) void contentQuery.refetch();
  };
  useReportCaseTabMeta(id, {
    label: item ? `${item.github.repository}#${item.github.issueNumber}` : undefined,
    internalId: item?.number,
    subject: item?.title,
  });
  const [composerOpen, setComposerOpen] = useState(false);
  const [draft, setDraft] = useState("");
  const [draftSourceMode, setDraftSourceMode] = useState(false);
  const composedKey = useComposedKey();
  const { activeTab, setActiveTab } = useQueryParamTabs<ProductDiscussionTabId>(TAB_IDS, "activities");

  const linkNote = item ? productLinkStateLabel(item.linkState) : null;
  const { canWrite } = usePortalAccess();
  // The composer is offered only to a writer on an ACTIVE link; once it is
  // replaced by the reason its draft is not sendable, so it must not keep the
  // tab's close-confirm armed.
  const canComment = canWrite && item?.linkState === "ACTIVE" && item?.github.state !== "CLOSED";
  useReportCaseTabDraft(id, canComment && (composerOpen || draft.trim().length > 0));
  const retry = useRetryProductDiscussionCommand(id ?? "");
  const [actionError, setActionError] = useState<string | null>(null);
  // A closed discussion offers "Open follow-up discussion": on the case the user came from
  // when it is linked to this discussion, else on the originating case.
  const [followUpOpen, setFollowUpOpen] = useState(false);
  const followUpCaseId =
    item && item.github.state === "CLOSED" ? followUpTargetCaseId(item, backState?.from) : undefined;
  const { data: followUpCase, isPending: followUpCasePending } = useGetCsmCaseDetail(followUpCaseId);
  const followUpDisabledReason = !canWrite
    ? "You have read-only access."
    : followUpCase
      ? raiseProductDiscussionDisabledReason(followUpCase, { gitInternals: true })
      : followUpCasePending
        ? "Loading the case…"
        : "The case could not be loaded.";
  const ctx: ProductDiscussionActionContext = {
    setActionError,
    retrying: retry.isPending,
    retry: (commandId) => {
      setActionError(null);
      retry.mutate({ commandId }, { onError: (e) => setActionError(e.message) });
    },
    followUp: followUpCaseId
      ? { onRaise: () => setFollowUpOpen(true), disabledReason: followUpDisabledReason }
      : undefined,
  };
  const commands = item?.commands ?? [];

  // Permalinks (same behaviour as the case page): a `#<commentId>` fragment on the location this
  // page renders under opens the Activities tab once per (id, fragment), then scrolls to the entry.
  // The routed tab switch (`setSearchParams`) drops the URL's hash, so the fragment is remembered
  // (per item id) once seen; otherwise forcing the tab would erase the very link being followed.
  const urlFragment = (routeOverride ? routeOverride.hash : routedLocation.hash)?.replace(/^#/, "") ?? "";
  const [linked, setLinked] = useState({ id, fragment: urlFragment });
  if (linked.id !== id || (urlFragment && linked.fragment !== urlFragment)) {
    setLinked({ id, fragment: urlFragment });
  }
  const permalinkFragment = linked.id === id ? linked.fragment : urlFragment;
  const permalinkForceRef = useRef<{ id: string | undefined; fragment: string } | undefined>(undefined);
  useEffect(() => {
    const prev = permalinkForceRef.current;
    const changed = !prev || prev.id !== id || prev.fragment !== permalinkFragment;
    permalinkForceRef.current = { id, fragment: permalinkFragment };
    if (changed && permalinkFragment) setActiveTab("activities");
  }, [id, permalinkFragment, setActiveTab]);
  const itemLoaded = !!item;
  useEffect(() => {
    if (!permalinkFragment || !itemLoaded) return;
    return scrollToFragmentWithRetry(permalinkFragment, {
      onNotFound: () =>
        setActionError(
          "Could not find the linked entry — it may have been removed, or you may not have permission to view it.",
        ),
    });
  }, [permalinkFragment, itemLoaded]);

  /** Delivery of a portal comment: the command's live status wins over the
   * comment's own flag, which only refreshes with the next detail fetch. */
  const deliveryOf = (
    comment: ProductDiscussionComment,
  ): { status: "PENDING" | "FAILED" | "CANCELLED" | null; command?: ProductGitHubCommand } => {
    const command = commands.find((c) => c.id === comment.commandId);
    // A comment the content already carries is on GitHub, whatever a lagging command list says.
    if (comment.delivery === "DELIVERED") return { status: null };
    const status = command?.status ?? comment.delivery;
    return status === "PENDING" || status === "FAILED" || status === "CANCELLED" ? { status, command } : { status: null };
  };

  const BackButton = (
    <Button
      variant="text"
      size="small"
      startIcon={<ArrowLeft size={16} />}
      onClick={() => routedNavigate(backTarget, { state: backState?.parentState ?? undefined })}
      sx={{ alignSelf: "flex-start" }}
    >
      Back
    </Button>
  );

  if (isLoading) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 3 }}>
        {BackButton}
        <Skeleton variant="rounded" height={32} width={240} />
        <Skeleton variant="rounded" height={160} />
      </Box>
    );
  }

  if (isError && !item) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {BackButton}
        <Box sx={{ display: "flex", flexDirection: "column", alignItems: "flex-start", gap: 1 }}>
          <Typography variant="body2" color="error">
            Could not load this product discussion.
          </Typography>
          <Button
            size="small"
            variant="outlined"
            startIcon={<RefreshCw size={14} />}
            onClick={() => void refetch()}
            sx={{ textTransform: "none" }}
          >
            Retry
          </Button>
        </Box>
      </Box>
    );
  }

  if (!item) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {BackButton}
        <Typography variant="h5">Product discussion not found</Typography>
        <Typography variant="body2" color="text.secondary">
          This product discussion was not found.
        </Typography>
      </Box>
    );
  }

  // Back from the linked case returns to this page, with this page's own Back
  // target kept as the parent state (the same `{ from, parentState }` shape).
  const caseLinkState = {
    from: `${routeOverride ? routeOverride.pathname : routedLocation.pathname}${routeOverride ? routeOverride.search : routedLocation.search}`,
    parentState: backState,
  };
  const responseName = productResponseSlaName(item.priority);
  const priorityText = item.priority?.trim() ?? "";
  const hasKnownPriority = /^P[0-3]$/i.test(priorityText);
  const noSlaText =
    priorityText === ""
      ? "No SLA (no priority)"
      : `No SLA (unrecognised priority: ${priorityText})`;
  const slaRows = (hasKnownPriority ? [
    productDiscussionSlaToRow(item.responseSla, { kind: "response", name: responseName }),
    productDiscussionSlaToRow(item.sla, { kind: "resolution", name: "Resolution" }),
  ] : []).filter((row): row is NonNullable<typeof row> => row !== null);

  /** Delivery state of a portal comment, shown under it in the timeline. */
  const deliveryFooter = (comment: ProductDiscussionComment): JSX.Element | null => {
    const delivery = deliveryOf(comment);
    if (!delivery.status) return null;
    return (
      <>
        {delivery.status === "PENDING" && (
          <Chip size="small" variant="outlined" label="Pending" sx={{ alignSelf: "flex-start" }} />
        )}
        {delivery.status === "CANCELLED" && (
          <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
            <Chip size="small" variant="outlined" color="warning" label="Not sent" />
            {delivery.command?.lastError && (
              <Typography variant="caption" color="text.secondary">
                {delivery.command.lastError}
              </Typography>
            )}
          </Box>
        )}
        {delivery.status === "FAILED" && (
          <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
            <Chip size="small" variant="outlined" color="error" label="Failed" />
            {delivery.command?.lastError && (
              <Typography variant="caption" color="error">
                {delivery.command.lastError}
              </Typography>
            )}
            {canWrite && delivery.command && (
              <Button
                size="small"
                variant="outlined"
                disabled={retry.isPending}
                onClick={() => ctx.retry((delivery.command as ProductGitHubCommand).id)}
                sx={{ textTransform: "none" }}
              >
                Retry
              </Button>
            )}
          </Box>
        )}
      </>
    );
  };

  return (
    <ProductDiscussionActionsProvider item={item} ctx={ctx}>
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2.5 }}>
        {BackButton}

        <Box
          sx={{
            display: "flex",
            gap: 2,
            alignItems: "flex-start",
            flexWrap: { xs: "wrap", md: "nowrap" },
            justifyContent: "space-between",
          }}
        >
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1, flex: 1, minWidth: 0 }}>
            <Typography
              variant="h6"
              sx={{ fontFamily: "monospace", fontWeight: 700, letterSpacing: 0.2, lineHeight: 1.2 }}
            >
              <Box component="span" sx={{ color: "text.secondary" }}>
                {item.number}
              </Box>
              <Box component="span" sx={{ color: "text.disabled", mx: 0.25 }}>
                /
              </Box>
              <Box component="span" sx={{ color: "text.primary" }}>
                {item.github.repository}#{item.github.issueNumber}
              </Box>
            </Typography>
            <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
              <Chip size="small" variant="outlined" label="Product Discussion" sx={{ fontWeight: 600 }} />
              {item.priority && productPriorityLabel(item.priority) && (
                <SemanticChip role={productPriorityRole(item.priority)} label={productPriorityLabel(item.priority) as string} bold />
              )}
              <SemanticChip role={productDiscussionStatusColor(item)} label={productDiscussionStatusLabel(item)} />
              {item.category && <Chip size="small" variant="outlined" label={item.category} />}
              {linkNote && (
                <Typography variant="caption" color="text.secondary">
                  {linkNote}
                </Typography>
              )}
            </Box>
            <NonStandardColumnHint item={item} />
            <Typography variant="h5" component="h1" sx={{ overflowWrap: "anywhere" }}>
              {item.title}
            </Typography>
          </Box>
          <Box sx={{ flexShrink: 0, alignSelf: { xs: "stretch", md: "flex-start" } }}>
            <ProductDiscussionStateMenu item={item} />
          </Box>
        </Box>

        <ProductDiscussionActionStatus />
        {/* Outside the tab panels: Change state works from every tab. */}
        {actionError && (
          <Alert severity="error" role="alert">
            {actionError}
          </Alert>
        )}
        {isError && (
          <Alert
            severity="warning"
            action={
              <Button color="inherit" size="small" onClick={() => void refetch()} sx={{ textTransform: "none" }}>
                Retry
              </Button>
            }
          >
            Could not refresh this product discussion. Showing the last loaded data.
          </Alert>
        )}

        <ProductDiscussionOverview
          item={item}
          caseLinkState={caseLinkState}
          content={contentQuery.data}
          contentLoading={contentQuery.isPending && linkActive}
        />

        <Box sx={{ borderBottom: 1, borderColor: "divider" }}>
          <Tabs
            value={activeTab}
            onChange={(_, v) => setActiveTab(v as ProductDiscussionTabId)}
            variant="scrollable"
            scrollButtons="auto"
          >
            {TAB_DEFS.map((t) => {
              const count = t.id === "activities" ? discussionTimelineCount(item, contentQuery.data, comments) : slaRows.length;
              return (
              <Tab
                key={t.id}
                value={t.id}
                icon={t.icon}
                iconPosition="start"
                label={count ? `${t.label} (${count})` : t.label}
                sx={{ minHeight: 44, textTransform: "none" }}
              />
              );
            })}
          </Tabs>
        </Box>

        {/* Kept mounted while another tab shows, so a half-written comment
            survives a tab switch (and the tab's draft flag stays true). */}
        <Box
          role="tabpanel"
          hidden={activeTab !== "activities"}
          sx={{ display: activeTab === "activities" ? "flex" : "none", flexDirection: "column", gap: 1.5 }}
        >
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
            content={contentQuery}
            comments={comments}
            isFetching={isFetching || contentQuery.isFetching}
            onRefresh={refreshAll}
            commentFooter={deliveryFooter}
          />
        </Box>

        {activeTab === "sla" && (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
            {/* The work item SLA search never returns a product discussion's clock, so
                the rows come from the detail's own standings: the response clock
                (Response for P0, Acknowledgement for P1-P3) and the resolution clock
                (none for P0, so its table has only the Response row). A Feature
                Request has no priority and so no SLA. */}
            {hasKnownPriority ? (
              <WorkItemSlaCard
                slas={slaRows}
                count={slaRows.length}
                isLoading={false}
                isError={false}
                isFetching={isFetching}
                dataUpdatedAt={dataUpdatedAt}
                onRefresh={refreshAll}
                workItemLabel="product discussion"
              />
            ) : (
              <Typography variant="body2" color="text.secondary">
                {noSlaText}
              </Typography>
            )}
            <ProductDiscussionStatusTimeline history={item.statusHistory ?? []} openedAt={item.createdOn} />
          </Box>
        )}
      </Box>
      {followUpCaseId && (
        <RaiseProductDiscussionDialog
          caseId={followUpCaseId}
          open={followUpOpen}
          onClose={() => setFollowUpOpen(false)}
          initialValues={followUpInitialValues(item)}
        />
      )}
    </ProductDiscussionActionsProvider>
  );
}
