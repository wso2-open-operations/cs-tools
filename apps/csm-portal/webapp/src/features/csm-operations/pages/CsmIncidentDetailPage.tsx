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

import { sendCommentWithAttachments } from "@features/csm-cases/utils/sendCommentWithAttachments";
import CallAlertsTab from "@features/csm-operations/components/CallAlertsTab";
import CallAlertsPermissionError from "@features/csm-operations/components/CallAlertsPermissionError";
import { useCallAlertStopPermission } from "@features/csm-operations/api/useCallAlertStops";
import { Box, Button, Card, Chip, Skeleton, Tab, Tabs, Tooltip, Typography } from "@wso2/oxygen-ui";
import {
  Activity,
  ArrowLeft,
  BellRing,
  Clock,
  Eye,
  FileText,
  GitBranch,
  GitPullRequest,
  Link as LinkIcon,
  Megaphone,
  MessageSquarePlus,
  Paperclip,
  Pencil,
  UserCog,
  Wrench,
} from "@wso2/oxygen-ui-icons-react";
import {
  type JSX,
  type ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useState,
} from "react";
import { useLocation } from "react-router";
import { incidentPriorityBadge } from "@features/csm-operations/utils/incidentPriorityMatrix";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import { BackendApiError } from "@api/backend/client";
import ExportPdfButton from "@components/ExportPdfButton";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import { useCurrentUser } from "@context/current-user/CurrentUserContext";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import { useEngineerDisplayName } from "@hooks/useEngineerDisplayName";
import { useIdTokenClaims } from "@hooks/useIdTokenClaims";
import { useRecordRecentView } from "@features/csm-recent/hooks/useRecentViews";
import { useGetIncident } from "@features/csm-operations/api/useGetIncident";
import { usePatchIncident } from "@features/csm-operations/api/usePatchIncident";
import { fetchOpenIncidentOutages } from "@features/csm-operations/api/fetchOpenIncidentOutages";
import CloseIncidentOutagesDialog, {
  type IncidentOutageClose,
} from "@features/csm-operations/components/CloseIncidentOutagesDialog";
import { useBackendApi } from "@api/backend/client";
import {
  useGetCsmIncidentComments,
  usePostCsmIncidentComment,
} from "@features/csm-operations/api/useCsmIncidentComments";
import {
  useDeleteComment,
  usePatchComment,
} from "@features/csm-cases/api/useCsmCaseComments";
import { useGetCsmIncidentActivities } from "@features/csm-operations/api/useCsmIncidentActivities";
import EditIncidentDialog from "@features/csm-operations/components/EditIncidentDialog";
import EntityRefLink from "@features/csm-operations/components/EntityRefLink";
import { WorkItemSlaTable } from "@features/csm-sla/components/WorkItemSlaTable";
import IncidentTasksWidget from "@features/csm-operations/components/IncidentTasksWidget";
import ChildIncidentsWidget from "@features/csm-operations/components/ChildIncidentsWidget";
import IncidentDeploymentAlertsPanel from "@features/csm-operations/components/IncidentDeploymentAlertsPanel";
import SmartIncidentPanel from "@features/csm-operations/components/SmartIncidentPanel";
import { useGetIncidentSmartIncident } from "@features/csm-operations/api/useSmartIncidents";
import { openSmartLinkedIncidents } from "@features/csm-operations/utils/smartIncidents";
import IncidentSreAlertsWidget from "@features/csm-operations/components/IncidentSreAlertsWidget";
import { useSearchChildIncidents } from "@features/csm-operations/api/useSearchChildIncidents";
import { INCIDENT_RESOLUTION_CODE_LABELS } from "@features/csm-operations/utils/incidentResolution";
import IncidentRunbookSection from "@features/csm-operations/components/IncidentRunbookSection";
import IncidentActionBar from "@features/csm-operations/components/IncidentActionBar";
import IncidentCreateMenu from "@features/csm-operations/components/IncidentCreateMenu";
import IncidentResolutionDialog from "@features/csm-operations/components/IncidentResolutionDialog";
import CancelIncidentDialog from "@features/csm-operations/components/CancelIncidentDialog";
import HandoffToSpecialistDialog from "@features/csm-operations/components/HandoffToSpecialistDialog";
import { useSpecialistHandoffTeams } from "@features/csm-operations/api/useSpecialistHandoffTeams";
import SpecialistHandoffBadge from "@features/csm-operations/components/SpecialistHandoffBadge";
import { useHandOffIncident } from "@features/csm-operations/api/useHandOffIncident";
import {
  incidentCommentGateReason,
  incidentPriorityColor,
  incidentPriorityLabel,
  incidentStateColor,
  incidentStateLabel,
  isIncidentOpen,
  isIncidentOver,
  isIncidentTerminal,
} from "@features/csm-operations/utils/incidents";
import CaseActivitiesFeed from "@features/csm-cases/components/CaseActivitiesFeed";
import CsmCaseCommentInput from "@features/csm-cases/components/CsmCaseCommentInput";
import { commentUploadProgress } from "@features/csm-cases/utils/commentUploadProgress";
import {
  AttachmentsWidget,
  WatchersWidget,
} from "@features/csm-cases/components/CaseDetailWidgets";
import {
  useGetCsmCaseAttachments,
  usePostCsmCaseAttachment,
  useDownloadCsmCaseAttachment,
  useGetCsmCaseAttachmentPreviewSource,
} from "@features/csm-cases/api/useCsmCaseAttachments";
import { useAttachmentDeletion } from "@features/csm-cases/hooks/useAttachmentDeletion";
import { useDeletedAttachmentsTab } from "@features/csm-cases/api/useDeletedAttachmentsTab";
import type { CaseAttachment } from "@features/csm-cases/types/csmCases";
import type {
  BeEntityRef,
  BeHandoffEscalationTeam,
  BeHandoffReasonCode,
  BeIncidentDetail,
  BeIncidentHandoffResult,
  BeIncidentResolutionCode,
  BeIncidentState,
  BeOutage,
  BeUpdateIncidentPayload,
} from "@api/backend/types";
import { useNavTransition } from "@hooks/useNavTransition";
import { useNormalizedIdParam } from "@hooks/useNormalizedIdParam";
import { useQueryParamTabs } from "@hooks/useSectionTabs";
import { useCaseRouteOverride } from "@context/case-tabs/CaseRouteOverrideContext";
import { useReportCaseTabMeta } from "@features/case-tabs/hooks/useReportCaseTabMeta";
import { useReportCaseTabDraft } from "@features/case-tabs/hooks/useReportCaseTabDraft";
import type { CreateChangeRequestFromIncidentNavState } from "@features/csm-operations/utils/changeRequests";
import type { CreateIncidentFromIncidentNavState } from "@features/csm-operations/utils/incidents";
import type { CreateProblemFromIncidentNavState } from "@features/csm-operations/utils/problems";
import { looksLikeHtml, sanitizeStructuredHtml } from "@utils/sanitizeHtml";
import { hasCommentContent, linkifyBareUrls } from "@features/csm-cases/utils/commentContent";
import { withRenderedIncidentNotes } from "@features/csm-operations/utils/incidentNoteHtml";
import { RICH_TEXT_CONTAINMENT_SX } from "@utils/richTextContainment";

const OPERATIONS_INCIDENTS_PATH = "/operations/incidents";

/**
 * An incident's description: an incident raised by a monitoring webhook (an
 * Azure Monitor alert arrives as nested tables of its payload) or from a case
 * carries HTML, anything else is plain text (typed in the create form, synced
 * from the previous system). HTML goes through the restricted structured
 * policy (tables kept; styles, images and form elements dropped; links open in
 * a new tab) and bare URLs are linkified as in comments. Plain text is shown
 * as-is with its line breaks.
 */
function IncidentDescription({ text }: { text: string }): JSX.Element {
  const html = useMemo(
    () => (looksLikeHtml(text) ? linkifyBareUrls(sanitizeStructuredHtml(text)) : null),
    [text],
  );
  if (html === null) {
    return (
      <Typography variant="body2" sx={{ whiteSpace: "pre-wrap" }}>
        {text}
      </Typography>
    );
  }
  return (
    <Box
      data-testid="incident-description-html"
      sx={{
        ...RICH_TEXT_CONTAINMENT_SX,
        typography: "body2",
        overflowWrap: "anywhere",
        "& p:first-of-type": { mt: 0 },
        "& p:last-child": { mb: 0 },
        "& ul, & ol": { my: 0.5, pl: 3 },
        "& a": { color: "primary.main" },
        "& table": { borderCollapse: "collapse", width: "100%", my: 0.5 },
        "& th, & td": {
          border: 1,
          borderColor: "divider",
          px: 1,
          py: 0.5,
          textAlign: "left",
          verticalAlign: "top",
        },
      }}
      dangerouslySetInnerHTML={{ __html: html }}
    />
  );
}

type PatchOptions = Parameters<ReturnType<typeof usePatchIncident>["mutate"]>[1];

/**
 * What to show when a write to this incident fails: the backend's own words for
 * a 4xx (a caller-actionable refusal, e.g. an illegal transition or a bad id),
 * else `fallback` (a 5xx message is not for people).
 */
function patchErrorMessage(err: unknown, fallback: string): string {
  return err instanceof BackendApiError && err.status < 500 && err.message ? err.message : fallback;
}

/**
 * A single confirmed-live upstream limitation of `PATCH /incidents/{id}`
 * (entity-service/ServiceNow, not this BFF or the FE): `state: RESOLVED`/
 * `CLOSED` 500s without a resolution, fixed by having
 * `EditIncidentDialog`/`IncidentResolutionDialog` collect
 * `resolutionCode`/`resolutionNotes` (see `BeUpdateIncidentPayload`) once the
 * target state is one of those two.
 * `additionalComments` (and, defensively, `workNotes` — same ServiceNow
 * journal-field shape, not independently confirmed) is the dangerous one:
 * the PATCH returns 200, but the response's own echoed value comes back
 * `null` even though we just set it — a silent no-op dressed as success.
 * `checkSilentlyDroppedNotes` exists so this doesn't slip through: it
 * catches a 200 that didn't actually persist what it claims to and treats
 * it like the failure it is, rather than closing the dialog on a false
 * positive. The Edit dialog no longer has UI to set either field (that's
 * the Activities tab's job now), so this only matters if a future patch
 * path resends them.
 */
function checkSilentlyDroppedNotes(patch: BeUpdateIncidentPayload, saved: BeIncidentDetail): string[] {
  const dropped: string[] = [];
  if ("additionalComments" in patch && (saved.additionalComments ?? null) !== patch.additionalComments) {
    dropped.push("Additional comments");
  }
  if ("workNotes" in patch && (saved.workNotes ?? null) !== patch.workNotes) {
    dropped.push("Internal work note");
  }
  return dropped;
}

function formatDateTime(value?: string | null): string {
  return (
    formatBackendTimestampForDisplay(value, {
      dateStyle: "medium",
      timeStyle: "short",
    }) ?? "—"
  );
}

function MetaCell({ label, children }: { label: string; children: ReactNode }): JSX.Element {
  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 0.25, minWidth: 0 }}>
      <Typography
        variant="caption"
        color="text.secondary"
        sx={{ textTransform: "uppercase", letterSpacing: 0.4 }}
      >
        {label}
      </Typography>
      <Box sx={{ minWidth: 0 }}>{children}</Box>
    </Box>
  );
}

function RefText({ value }: { value?: BeEntityRef | null }): JSX.Element {
  return <Typography variant="body2">{value?.name || "—"}</Typography>;
}

function incidentDetailPath(incidentId: string): string {
  return `${OPERATIONS_INCIDENTS_PATH}/${encodeURIComponent(incidentId)}`;
}

/** Display text for a stored resolution code; an unmapped one shows as-is. */
function resolutionCodeLabel(code: string): string {
  return INCIDENT_RESOLUTION_CODE_LABELS[code as BeIncidentResolutionCode] ?? code;
}

/**
 * The resolution of a Resolved or Closed incident: code, notes, who and when,
 * and whether it was resolved by its parent incident's resolution. Not shown
 * once the incident is re-opened, which keeps the stored values.
 */
function IncidentResolutionCard({ incident }: { incident: BeIncidentDetail }): JSX.Element | null {
  const isResolved = incident.state === "RESOLVED" || incident.state === "CLOSED";
  const hasResolution = !!(incident.resolutionCode || incident.resolvedOn || incident.resolutionNotes);
  if (!isResolved || !hasResolution) return null;
  const self = incident.id ? incidentDetailPath(incident.id) : undefined;
  return (
    <Card
      data-testid="incident-resolution"
      sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }}
    >
      <Typography variant="subtitle2">Resolution</Typography>
      <Box
        sx={{
          display: "grid",
          gap: 2,
          gridTemplateColumns: {
            xs: "1fr",
            sm: "repeat(2, minmax(0, 1fr))",
            md: "repeat(3, minmax(0, 1fr))",
          },
        }}
      >
        <MetaCell label="Resolution code">
          <Typography variant="body2">
            {incident.resolutionCode ? resolutionCodeLabel(incident.resolutionCode) : "—"}
          </Typography>
        </MetaCell>
        <MetaCell label="Resolved by">
          <Typography variant="body2">{incident.resolvedBy || "—"}</Typography>
        </MetaCell>
        <MetaCell label="Resolved on">
          <Typography variant="body2">{formatDateTime(incident.resolvedOn)}</Typography>
        </MetaCell>
        {incident.resolvedWithParent && (
          <MetaCell label="Resolved with parent incident">
            {incident.parentIncident ? (
              <EntityRefLink value={incident.parentIncident} routeBase={OPERATIONS_INCIDENTS_PATH} from={self} />
            ) : (
              <Typography variant="body2">Yes</Typography>
            )}
          </MetaCell>
        )}
      </Box>
      <MetaCell label="Resolution notes">
        <Typography variant="body2" sx={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
          {incident.resolutionNotes || "—"}
        </Typography>
      </MetaCell>
    </Card>
  );
}

type IncidentTabId =
  | "activities"
  | "details"
  | "related"
  | "alerts"
  | "sla"
  | "watchers"
  | "attachments"
  | "call-alerts";

const TAB_DEFS: Array<{ id: IncidentTabId; label: string; icon: JSX.Element }> = [
  { id: "activities", label: "Activities", icon: <Activity size={16} /> },
  { id: "details", label: "Details", icon: <FileText size={16} /> },
  { id: "related", label: "Related", icon: <LinkIcon size={16} /> },
  // The SRE alerts linked to this incident (each alert's incident_id).
  { id: "alerts", label: "Alerts", icon: <BellRing size={16} /> },
  { id: "sla", label: "SLA", icon: <Clock size={16} /> },
  { id: "watchers", label: "Watchers", icon: <Eye size={16} /> },
  { id: "attachments", label: "Attachments", icon: <Paperclip size={16} /> },
  // Shown only to the people who may stop calls (`canStop`), the same people
  // the backend lets read the call chains.
  { id: "call-alerts", label: "Call alerts", icon: <BellRing size={16} /> },
];
const INCIDENT_TAB_IDS: readonly IncidentTabId[] = TAB_DEFS.map((t) => t.id);

/**
 * Detail for a single incident (`GET /incidents/{id}`), tabbed to match
 * `CsmCaseDetailPage`'s structural pattern — Activities / Details / Related /
 * Watchers / Attachments. Incidents have no call-requests, time-tracking, or
 * tasks concept in this platform, so those case tabs are intentionally not
 * carried over. State transitions (`PATCH /incidents/{id} { state }`) via
 * `IncidentActionBar`; `RESOLVED`/`CLOSED` route through
 * `IncidentResolutionDialog` first, since ServiceNow requires a resolution
 * code/notes for those two (see `checkSilentlyDroppedNotes`'s doc comment
 * for the related, already-handled `additionalComments`/`workNotes` quirk).
 */
/** Why "Escalate to specialist team" is disabled on an incident nobody is
 * assigned to. The assignee is responsible for the page to the SME on duty,
 * so the escalation needs one; the backend refuses it too (409
 * incident_handoff_needs_assignee). */
export const HANDOFF_NEEDS_ASSIGNEE_REASON =
  "Assign the incident to an engineer first: the assignee is responsible for the page to the SME on duty.";

/**
 * The incident detail page, mounted on its own route or in an open case tab.
 * Back goes to `state.from` with `state.parentState` (the list the incident
 * was opened from, with that list's own state), else to the Operations
 * Incidents tab.
 */
export default function CsmIncidentDetailPage(): JSX.Element {
  // Real router hooks — called unconditionally regardless of `routeOverride`
  // below (rules of hooks), but their VALUES are only actually used when
  // this instance isn't part of an open in-app tab. See the identical
  // pattern (and its own longer doc comment) at the top of
  // `CsmCaseDetailPage`, which this mirrors: this page can be mounted
  // several times at once (one per open tab, kept alive in the background —
  // see `CaseTabIsolatedRouter`), while there is only ever one real matched
  // route/location for the app as a whole.
  const routedId = useNormalizedIdParam("id");
  const routedNavigate = useNavTransition();
  const routedLocationState = useLocation().state;
  const routeOverride = useCaseRouteOverride();
  const id = routeOverride?.caseId ?? routedId;
  const navigate = routeOverride?.navigate ?? routedNavigate;
  // Prefer the list URL the row link captured (if any) so "back" returns to
  // the exact view the engineer came from, falling back to the bare tab path
  // for a bookmarked or directly-linked incident.
  // `parentState` is the state that list was itself carrying (e.g.
  // `{ from: <dashboard> }`), handed back on Back so it keeps its own Back.
  const backState = (routeOverride ? routeOverride.state : routedLocationState) as
    | { from?: string; parentState?: unknown }
    | undefined;
  const backTarget = backState?.from ?? OPERATIONS_INCIDENTS_PATH;
  const { data, isLoading, isError } = useGetIncident(id);
  // Shared (same query key) with the Related tab's ChildIncidentsWidget;
  // read here for the resolve dialog's count of children it will resolve.
  const { data: childIncidents } = useSearchChildIncidents(id);
  const openChildCount = useMemo(
    () => (childIncidents?.incidents ?? []).filter((c) => isIncidentOpen(c.state)).length,
    [childIncidents],
  );
  // The smart incident side: its panel on the Alerts tab, and the incidents resolving it resolves, which both
  // resolve dialogs name before the save.
  const smartIncident = useGetIncidentSmartIncident(id);
  const smartLinkedIncidents = useMemo(
    () => openSmartLinkedIncidents(smartIncident.data, id ?? ""),
    [smartIncident.data, id],
  );
  // The incident number as the short chip label (matching `CsmCaseDetailPage`'s
  // own `caseNumber`-only report); incidents have no separate project-scoped
  // id the way cases do, so the tooltip's `internalId` reuses the same
  // number, with the subject alongside it.
  useReportCaseTabMeta(id, {
    label: data?.number ?? undefined,
    internalId: data?.number ?? undefined,
    subject: data?.subject ?? undefined,
  });
  const { showError } = useErrorBanner();
  const patchIncident = usePatchIncident();
  const handOffIncident = useHandOffIncident();
  const [editOpen, setEditOpen] = useState(false);
  const [handoffOpen, setHandoffOpen] = useState(false);
  const handoffTeams = useSpecialistHandoffTeams(data?.service?.id, handoffOpen);
  // Kept for the dialog's inline success/warning result, cleared whenever the
  // dialog is reopened for a fresh attempt.
  const [handoffResult, setHandoffResult] = useState<BeIncidentHandoffResult | null>(null);
  // Kept in the URL (`?tab=`), not local state, so a shared/bookmarked link
  // to a specific tab (e.g. Watchers) survives a refresh.
  const { activeTab, setActiveTab } = useQueryParamTabs<IncidentTabId>(
    INCIDENT_TAB_IDS,
    "activities",
  );
  // The Call alerts tab is for the people who may stop calls. While the answer
  // loads a `?tab=call-alerts` link selects nothing; once it is "no"
  // the page falls back to Activities.
  const callAlertPermission = useCallAlertStopPermission("incident");
  const canSeeCallAlerts = callAlertPermission.data === true;
  // A failed check (after its retries) is not a "no": the tab stays, with a retry.
  const callAlertsCheckFailed = callAlertPermission.isError;
  const callAlertsRefused = !callAlertsCheckFailed && callAlertPermission.isSuccess && !canSeeCallAlerts;
  useEffect(() => {
    if (activeTab === "call-alerts" && callAlertsRefused) setActiveTab("activities");
  }, [activeTab, callAlertsRefused, setActiveTab]);
  const [resolutionTarget, setResolutionTarget] = useState<
    Extract<BeIncidentState, "RESOLVED" | "CLOSED"> | null
  >(null);
  // Cancelled is terminal, so every path to it (the "Change state" menu and
  // the Edit dialog's State select) opens a confirmation first. Holds the
  // patch to send on confirm: `{ state: CANCELLED }` from the action bar, or
  // the whole Edit dialog patch (its other edits go in the same request).
  // Bound to the incident that raised it: with case tabs off this page stays
  // mounted across an id change, and a request must never reach another one.
  const [cancelRequest, setCancelRequest] = useState<{
    incidentId: string;
    patch: BeUpdateIncidentPayload;
    fromEdit: boolean;
  } | null>(null);
  const activeCancelRequest = cancelRequest && cancelRequest.incidentId === id ? cancelRequest : null;
  // An ending move (Resolved, Closed, Cancelled) that found open outages waits
  // here for the engineer to close them with it. Bound to the incident that
  // raised it, like the cancel request above.
  const api = useBackendApi();
  const [outagePrompt, setOutagePrompt] = useState<{
    incidentId: string;
    patch: BeUpdateIncidentPayload;
    outages: BeOutage[];
    options?: PatchOptions;
  } | null>(null);
  const activeOutagePrompt = outagePrompt && outagePrompt.incidentId === id ? outagePrompt : null;
  // True while the open outages are being read for an ending move. The move is
  // in flight from then on: the dialogs behind it stay locked, so one dismissed
  // meanwhile can't still send its patch when the read comes back.
  const [checkingOutages, setCheckingOutages] = useState(false);
  const engineerName = useEngineerDisplayName();
  // Signed-in engineer's platform UUID (self-subscribe writes) and email
  // (matching a watch-list entry to "me"), same pair the case detail page
  // uses for its own watch list.
  const { user: currentUser } = useCurrentUser();
  const currentUserEmail = useIdTokenClaims()?.email;
  // UX only — the backend 403s attachment downloads the same regardless of
  // this flag, so hiding the control here is never the enforcement.
  const { canDownloadAttachment, isAdmin, canWrite, canAssignIncidentToSelf } = usePortalAccess();

  const {
    data: comments,
    isLoading: isCommentsLoading,
    isError: isCommentsError,
  } = useGetCsmIncidentComments(id);
  const renderedComments = useMemo(() => withRenderedIncidentNotes(comments ?? []), [comments]);
  const patchComment = usePatchComment();
  const deleteComment = useDeleteComment();
  const onEditComment = useCallback(
    (commentId: string, content: string) =>
      patchComment.mutateAsync({
        commentId,
        content,
        invalidateQueryKey: [ApiQueryKeys.INCIDENT_COMMENTS, id],
      }),
    [patchComment, id],
  );
  const onDeleteComment = useCallback(
    (commentId: string) =>
      deleteComment.mutateAsync({
        commentId,
        invalidateQueryKey: [ApiQueryKeys.INCIDENT_COMMENTS, id],
      }),
    [deleteComment, id],
  );
  const {
    data: activityAudit,
    isLoading: isActivityLoading,
    isError: isActivityError,
  } = useGetCsmIncidentActivities(id);
  const postComment = usePostCsmIncidentComment();
  const {
    data: attachments,
    isLoading: isAttachmentsLoading,
    isError: isAttachmentsError,
  } = useGetCsmCaseAttachments(id, "incident");
  const postAttachment = usePostCsmCaseAttachment();
  const attachmentDeletion = useAttachmentDeletion({
    ownerId: id,
    referenceType: "incident",
    closed: isIncidentTerminal(data?.state),
  });
  const downloadAttachment = useDownloadCsmCaseAttachment();
  const getAttachmentPreviewContent = useGetCsmCaseAttachmentPreviewSource();
  const [composerOpen, setComposerOpen] = useState(false);
  // Reports composerOpen up to the in-app case-tabs layer, purely so closing
  // this incident's tab from the tab strip can confirm first — see
  // CsmCaseDetailPage's identical call, and the hook's own doc comment for
  // what this signal does and doesn't guarantee. Missing here was itself a
  // bug: this tab's `hasDraft` never became true, so its close-confirm
  // never fired for an unsent reply.
  useReportCaseTabDraft(id, composerOpen);
  // Shared between the Activities feed and the Attachments tab, same as
  // CsmCaseDetailPage — one attachment previewed at a time regardless of
  // which surface opened it.
  const [previewTarget, setPreviewTarget] = useState<CaseAttachment | null>(null);

  const attachmentList = useMemo(() => attachments ?? [], [attachments]);
  // An admin's "Deleted" tab: its own query, fetched once the tab is opened.
  const deletedAttachmentsTab = useDeletedAttachmentsTab(id, "incident", isAdmin);
  // The read model's entries already carry the platform user UUID the write
  // side is keyed by, so the widget can compute a replacement list straight
  // from what is on screen.
  const watchList = useMemo(() => {
    const myEmail = currentUserEmail?.toLowerCase();
    return (data?.watchList ?? []).map((w) => {
      const email = w.email || undefined;
      return {
        id: w.id,
        name: w.name || w.email,
        email,
        isMe: !!email && !!myEmail && email.toLowerCase() === myEmail,
      };
    });
  }, [data?.watchList, currentUserEmail]);

  const recordView = useRecordRecentView();
  useEffect(() => {
    if (!data?.id) return;
    recordView({
      kind: "incident",
      id: data.id,
      title:
        [data.number, data.subject].filter((s): s is string => !!s?.trim()).join(" · ") ||
        "(no subject)",
      subtitle: data.assignedTo?.name,
      href: `/operations/incidents/${data.id}`,
    });
  }, [data, recordView]);

  const onUploadAttachment = useCallback(
    (file: File) => {
      if (!id) return;
      postAttachment.mutate({
        caseId: id,
        file,
        uploadedBy: engineerName,
        referenceType: "incident",
      });
    },
    [id, engineerName, postAttachment],
  );

  const onDownloadAttachment = useCallback(
    (attachment: (typeof attachmentList)[number]) => {
      void downloadAttachment(attachment).catch((err) =>
        showError(`Could not download ${attachment.filename}.`, err),
      );
    },
    [downloadAttachment, showError],
  );

  /**
   * Persist one watcher added or removed. Sent as `addWatchers` /
   * `removeWatchers`, which the backend applies against the list stored at that
   * moment: sending the whole `watchList` instead would overwrite a watcher
   * another engineer added after this page loaded. An incident's last watcher
   * can be removed.
   */
  const onChangeWatchers = useCallback(
    ({ userId, action }: { userId: string; action: "add" | "remove" }) => {
      if (!id) return;
      patchIncident.mutate(
        { id, patch: action === "add" ? { addWatchers: [userId] } : { removeWatchers: [userId] } },
        {
          onError: (err) => {
            // The watch-list 400s name the offending value (an unknown or
            // malformed user id), which is worth surfacing verbatim.
            showError(patchErrorMessage(err, "Could not update the watch list. Please try again."), err);
          },
        },
      );
    },
    [id, patchIncident, showError],
  );

  /**
   * Dispatch a state transition from `IncidentActionBar`. `RESOLVED`/`CLOSED`
   * need the resolution dialog first (ServiceNow requires those fields — see
   * the file-level doc comment), `CANCELLED` needs a confirmation (it is
   * terminal); every other target PATCHes directly, same
   * split of responsibility as `CaseActionBar` + `CsmCaseDetailPage.onAction`.
   */
  const onIncidentAction = useCallback(
    (target: BeIncidentState) => {
      if (!id) return;
      if (target === "RESOLVED" || target === "CLOSED") {
        setResolutionTarget(target);
        return;
      }
      if (target === "CANCELLED") {
        setCancelRequest({ incidentId: id, patch: { state: "CANCELLED" }, fromEdit: false });
        return;
      }
      // Starting work on an unassigned incident implicitly claims it, same
      // as the case detail page's "assign to me" flow — otherwise moving an
      // alert-generated incident to IN_PROGRESS leaves it with no assignee
      // at all, since nothing else in this flow ever sets one. Combined into
      // the single state PATCH (unlike cases, the entity service doesn't
      // treat `state` and `assignedEngineerId` as mutually exclusive here),
      // and only when nobody's already assigned, so a plain state change on
      // an already-assigned incident never reassigns it to whoever clicked.
      const claim =
        target === "IN_PROGRESS" && !data?.assignedTo && currentUser?.id
          ? { assignedEngineerId: currentUser.id }
          : {};
      patchIncident.mutate(
        { id, patch: { state: target, ...claim } },
        {
          onError: (err) => {
            showError(patchErrorMessage(err, "Could not update the incident's state. Please try again."), err);
          },
        },
      );
    },
    [id, data?.assignedTo, currentUser?.id, patchIncident, showError],
  );

  /**
   * Send a patch, first asking for the outages to be closed when it ends the
   * incident and one is still open: an open outage can't stay under an incident
   * that is over. Every way of ending an incident on this page goes through it.
   * The read is advisory (the backend refuses the move itself), so a failed read
   * just sends the patch.
   */
  const sendPatch = useCallback(
    async (patch: BeUpdateIncidentPayload, options?: PatchOptions) => {
      if (!id) return;
      if (isIncidentOver(patch.state)) {
        setCheckingOutages(true);
        try {
          const outages = await fetchOpenIncidentOutages(api, id);
          if (outages.length > 0) {
            setOutagePrompt({ incidentId: id, patch, outages, options });
            return;
          }
        } catch {
          // fall through: the backend is the authority
        } finally {
          setCheckingOutages(false);
        }
      }
      patchIncident.mutate({ id, patch }, options);
    },
    [api, id, patchIncident],
  );

  const onOutagesConfirm = useCallback(
    (closing: IncidentOutageClose[]) => {
      if (!id || !activeOutagePrompt) return;
      const { patch, options } = activeOutagePrompt;
      patchIncident.mutate(
        { id, patch: { ...patch, closeOutages: closing } },
        {
          ...options,
          onSuccess: (...args) => {
            setOutagePrompt(null);
            options?.onSuccess?.(...args);
          },
          onError: (...args) => {
            // The open outages may have changed behind the dialog: close it and
            // let the next attempt read them again.
            setOutagePrompt(null);
            options?.onError?.(...args);
          },
        },
      );
    },
    [id, activeOutagePrompt, patchIncident],
  );

  const onResolutionSubmit = useCallback(
    (fields: { resolutionCode: BeIncidentResolutionCode; resolutionNotes: string }) => {
      if (!id || !resolutionTarget) return;
      void sendPatch(
        { state: resolutionTarget, ...fields },
        {
          onSuccess: () => setResolutionTarget(null),
          onError: (err) => {
            showError(patchErrorMessage(err, "Could not update the incident's state. Please try again."), err);
          },
        },
      );
    },
    [id, sendPatch, resolutionTarget, showError],
  );

  /**
   * Send the Edit dialog's patch; closes the dialog once it has saved. A
   * dropped note keeps it open for a retry, unless the save made the incident
   * terminal (Cancelled from Edit): there is nothing left to edit then.
   */
  const sendEdit = useCallback(
    (patch: BeUpdateIncidentPayload, onSaved?: () => void) => {
      if (!id) return;
      void sendPatch(
        patch,
        {
          onSuccess: (saved) => {
            onSaved?.();
            const droppedFields = checkSilentlyDroppedNotes(patch, saved.incident);
            if (droppedFields.length > 0) {
              showError(
                `${droppedFields.join(" and ")} didn't save — the request was accepted but that ` +
                  "change wasn't actually persisted. Any other fields in this edit were saved; please retry the note separately.",
              );
              if (!isIncidentTerminal(saved.incident.state)) return;
            }
            setEditOpen(false);
          },
          onError: (err) => {
            // Real validation messages (e.g. an invalid UUID in one of the
            // linking fields) are worth surfacing, same as CreateIncidentPage.
            showError(patchErrorMessage(err, "Could not update the incident. Please try again."), err);
          },
        },
      );
    },
    [id, sendPatch, showError],
  );

  /** An edit that moves the incident to Cancelled waits for the confirmation. */
  const onEditSave = useCallback(
    (patch: BeUpdateIncidentPayload) => {
      if (patch.state === "CANCELLED") {
        if (id) setCancelRequest({ incidentId: id, patch, fromEdit: true });
        return;
      }
      sendEdit(patch);
    },
    [id, sendEdit],
  );

  const onCancelConfirm = useCallback(() => {
    if (!id || !activeCancelRequest) return;
    if (activeCancelRequest.fromEdit) {
      sendEdit(activeCancelRequest.patch, () => setCancelRequest(null));
      return;
    }
    void sendPatch(activeCancelRequest.patch, {
      onSuccess: () => setCancelRequest(null),
      onError: (err) => {
        showError(patchErrorMessage(err, "Could not update the incident's state. Please try again."), err);
      },
    });
  }, [id, activeCancelRequest, sendPatch, sendEdit, showError]);

  /**
   * Submit the handoff. Deliberately not gated on the incident's service or
   * state here — the action is shown unconditionally (see the doc comment on
   * `useHandOffIncident`) and any ineligibility comes back as a real `409`
   * from the backend, surfaced through the page's error banner same as any
   * other rejected write.
   */
  const onHandoffSubmit = useCallback(
    (fields: { reasonCode: BeHandoffReasonCode; escalationTeam?: BeHandoffEscalationTeam }) => {
      if (!id) return;
      handOffIncident.mutate(
        { incidentId: id, payload: fields },
        {
          onSuccess: (response) => setHandoffResult(response.handoff),
          onError: (err) => {
            showError(patchErrorMessage(err, "Could not hand off the incident. Please try again."), err);
          },
        },
      );
    },
    [id, handOffIncident, showError],
  );

  const back = (): void => {
    navigate(backTarget, { state: backState?.parentState ?? undefined });
  };

  const BackButton = (
    <Button
      variant="text"
      size="small"
      className="csm-print-hide"
      startIcon={<ArrowLeft size={16} />}
      onClick={back}
      sx={{ alignSelf: "flex-start" }}
    >
      Back
    </Button>
  );

  if (isLoading) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 3 }}>
        <Skeleton variant="rounded" height={32} width={240} />
        <Skeleton variant="rounded" height={260} />
      </Box>
    );
  }

  if (isError) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {BackButton}
        <Typography variant="body1" color="error">
          Could not load incident {id}.
        </Typography>
      </Box>
    );
  }

  if (!data) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {BackButton}
        <Typography variant="h5">Incident not found</Typography>
        <Typography variant="body2" color="text.secondary">
          No incident with id <code>{id}</code>.
        </Typography>
      </Box>
    );
  }

  const incident = data;
  // The escalation-team select only ever has an effect for a Choreo-family
  // incident (see `CHANGES-incident-handoff.md` §1.1: `escalationTeam` is
  // read by the backend only when routing to the Choreo branch). There is no
  // structured "business service family" field on the incident read model,
  // so this goes off the service name the same way the rest of this page's
  // Choreo/Asgardeo-specific copy would have to — a heuristic, not a gate:
  // the select is purely a convenience, and submitting it for a non-Choreo
  // incident is harmless (the backend just ignores it).
  const hasLinks = !!(
    incident.parentIncident ||
    incident.parent ||
    incident.changeRequest ||
    incident.problem ||
    incident.causedBy
  );
  // Back on a record opened from here returns to this incident.
  const selfPath = incidentDetailPath(incident.id as string);
  const hasLinkedServiceRequests =
    !!incident.linkedServiceRequests && incident.linkedServiceRequests.length > 0;

  const handleExportIncidentPdf = async (): Promise<void> => {
    try {
      const { generateIncidentReportPdf } = await import(
        "@features/csm-operations/utils/incidentReportPdf"
      );
      generateIncidentReportPdf(incident, renderedComments, activityAudit ?? [], attachmentList);
    } catch (err) {
      showError("Could not export this incident as a PDF. Please try again.", err);
    }
  };

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2.5 }}>
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
        }}
      >
        {BackButton}
        <ExportPdfButton
          onExport={handleExportIncidentPdf}
          disabled={
            isCommentsLoading ||
            isActivityLoading ||
            isAttachmentsLoading ||
            isCommentsError ||
            isActivityError ||
            isAttachmentsError
          }
        />
      </Box>

      {/* The action bar to the right is five controls wide and deliberately
          never shrinks, so anything sharing a flex row with it only gets
          whatever narrow remainder is left over. Only the short, naturally
          compact identity block (number + state/priority chips) shares that
          row; the free-text subject sits on its own full-width row underneath,
          where it can use the entire header width instead of wrapping over
          several lines against a mostly-empty header — which is exactly how it
          rendered, and was reported, while it was still inside that column. */}
      <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
        <Box
          sx={{
            display: "flex",
            gap: 2,
            alignItems: "flex-start",
            flexWrap: { xs: "wrap", md: "nowrap" },
            justifyContent: "space-between",
          }}
        >
          <Box
            sx={{
              display: "flex",
              flexDirection: "column",
              gap: 1,
              minWidth: 0,
            }}
          >
            <Typography
              variant="h6"
              sx={{
                fontFamily: "monospace",
                fontWeight: 700,
                letterSpacing: 0.2,
                lineHeight: 1.2,
              }}
            >
              {incident.number || incident.id}
            </Typography>
            <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
              {incident.state && (
                <Chip
                  size="small"
                  color={incidentStateColor(incident.state)}
                  label={incidentStateLabel(incident.state)}
                />
              )}
              {incident.priority &&
                (() => {
                  const badge = incidentPriorityBadge(incident.priority);
                  return badge ? (
                    <Chip
                      size="small"
                      label={`${badge.label} (${badge.code})`}
                      sx={{ bgcolor: badge.bg, color: badge.fg, fontWeight: 600 }}
                    />
                  ) : (
                    <Chip
                      size="small"
                      variant="outlined"
                      color={incidentPriorityColor(incident.priority)}
                      label={incidentPriorityLabel(incident.priority)}
                    />
                  );
                })()}
            </Box>
          </Box>
          <Box sx={{ flexShrink: 0, alignSelf: { xs: "stretch", md: "flex-start" } }}>
            <Box className="csm-print-hide" sx={{ display: "flex", alignItems: "center", gap: 1 }}>
              {/* A caller without full write access (product_team) gets the same
                  lifecycle actions (Change state) on an incident that is theirs:
                  unassigned (In Progress claims it in the same patch) or assigned
                  to them. The backend allows exactly that and refuses the rest. */}
              {!canWrite &&
                canAssignIncidentToSelf &&
                (!incident.assignedTo || incident.assignedTo.id === currentUser?.id) && (
                  <IncidentActionBar
                    incident={incident}
                    isPending={patchIncident.isPending || checkingOutages}
                    onAction={onIncidentAction}
                  />
                )}
              {canWrite && (
                <>
              <IncidentActionBar
                incident={incident}
                isPending={patchIncident.isPending || checkingOutages}
                onAction={onIncidentAction}
              />
              {/* Shown when the incident can be handed off now, as
                  ServiceNow shows "Escalate to Special Ops" only when
                  canEscalateToSpecialOps holds. An absent flag (ServiceNow
                  data source) keeps the button. */}
              {incident.canHandOffToSpecialist !== false &&
                (incident.assignedTo ? (
                  <Button
                    variant="outlined"
                    size="small"
                    startIcon={<UserCog size={14} />}
                    onClick={() => {
                      setHandoffResult(null);
                      setHandoffOpen(true);
                    }}
                  >
                    Escalate to specialist team
                  </Button>
                ) : (
                  <Tooltip title={HANDOFF_NEEDS_ASSIGNEE_REASON}>
                    {/* A disabled button is not focusable, so this labelled
                        wrapper is what exposes the reason to the keyboard
                        and to assistive tech. */}
                    <Box
                      component="span"
                      tabIndex={0}
                      aria-label={`Escalate to specialist team: ${HANDOFF_NEEDS_ASSIGNEE_REASON}`}
                      sx={{ flexShrink: 0 }}
                    >
                      <Button
                        variant="outlined"
                        size="small"
                        startIcon={<UserCog size={14} />}
                        disabled
                      >
                        Escalate to specialist team
                      </Button>
                    </Box>
                  </Tooltip>
                ))}
              <IncidentCreateMenu
                items={[
                  {
                    key: "outage",
                    label: "Create outage",
                    icon: <Megaphone size={16} />,
                    onSelect: () =>
                      navigate("/operations/outages/new", {
                        state: {
                          from: `/operations/incidents/${incident.id}`,
                          incidentId: incident.id,
                          configurationItemId: incident.configurationItem?.id,
                        },
                      }),
                  },
                  {
                    key: "change_request",
                    label: "Create change request",
                    icon: <GitPullRequest size={16} />,
                    // Pre-selects this incident as the intended parent on the
                    // change-request create form — mirrors the service
                    // request's own "Create change request…" action
                    // (`CsmCaseDetailPage`'s `create_change_request`
                    // handler). Unlike that entry point, submitting with this
                    // pre-fill in place is gated on the create form itself
                    // (`isIncidentParentSelected`) until the backend accepts
                    // a change request linked directly to an incident — see
                    // `CreateChangeRequestFromIncidentNavState`'s doc
                    // comment. Offered unconditionally (no state gate) so the
                    // form is reachable regardless of the incident's own
                    // state; the gate lives entirely on the submit side.
                    onSelect: () =>
                      navigate("/operations/change-requests/new", {
                        // `incident.id` is only nullable in the shared
                        // BeIncident type for a bare search-result row; this
                        // is a loaded detail record, always carrying a real
                        // id.
                        state: {
                          incidentId: incident.id as string,
                          incidentNumber: incident.number ?? undefined,
                          incidentSubject: incident.subject ?? undefined,
                        } satisfies CreateChangeRequestFromIncidentNavState,
                      }),
                  },
                  {
                    key: "problem",
                    label: "Create problem",
                    icon: <Wrench size={16} />,
                    // Pre-selects this incident as the new problem's primary
                    // incident — see `CreateProblemFromIncidentNavState`'s
                    // doc comment. Unlike change request, this link is fully
                    // supported on create (`primaryIncidentId`), no gate.
                    onSelect: () =>
                      navigate("/operations/problems/new", {
                        state: {
                          from: `/operations/incidents/${incident.id}`,
                          incidentId: incident.id as string,
                          incidentNumber: incident.number ?? undefined,
                          incidentSubject: incident.subject ?? undefined,
                        } satisfies CreateProblemFromIncidentNavState,
                      }),
                  },
                  {
                    key: "child_incident",
                    label: "Create child incident",
                    icon: <GitBranch size={16} />,
                    // Pre-selects this incident as the new incident's parent
                    // incident (`parentIncidentId`) — see
                    // `CreateIncidentFromIncidentNavState`'s doc comment.
                    onSelect: () =>
                      navigate("/operations/incidents/new", {
                        state: {
                          from: `/operations/incidents/${incident.id}`,
                          incidentId: incident.id as string,
                          incidentNumber: incident.number ?? undefined,
                          subject: incident.subject ?? undefined,
                        } satisfies CreateIncidentFromIncidentNavState,
                      }),
                  },
                ]}
              />
              <Button
                variant="outlined"
                size="small"
                startIcon={<Pencil size={14} />}
                onClick={() => setEditOpen(true)}
              >
                Edit
              </Button>
                </>
              )}
            </Box>
          </Box>
        </Box>
        <Typography variant="h5">{incident.subject || "Incident"}</Typography>
      </Box>

      {incident.description && (
        <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1 }}>
          <Typography variant="subtitle2">Description</Typography>
          <IncidentDescription text={incident.description} />
        </Card>
      )}

      {incident.specialistHandoff && (
        <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
          <Typography variant="subtitle2">Specialist handoff</Typography>
          <SpecialistHandoffBadge handoff={incident.specialistHandoff} />
        </Card>
      )}

      <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }}>
        <Typography variant="subtitle2">Overview</Typography>
        <Box
          sx={{
            display: "grid",
            gap: 2,
            gridTemplateColumns: {
              xs: "1fr",
              sm: "repeat(2, minmax(0, 1fr))",
              md: "repeat(3, minmax(0, 1fr))",
            },
          }}
        >
          {(
            [
              // A child shows its parent first: resolving the parent
              // resolves it.
              ...(incident.parentIncident
                ? [
                    {
                      label: "Parent incident",
                      render: () => (
                        <EntityRefLink
                          value={incident.parentIncident}
                          routeBase={OPERATIONS_INCIDENTS_PATH}
                          from={selfPath}
                        />
                      ),
                    },
                  ]
                : []),
              { label: "Caller", render: () => <RefText value={incident.caller} /> },
              { label: "Assignment group", render: () => <RefText value={incident.assignmentGroup} /> },
              { label: "Assigned to", render: () => <RefText value={incident.assignedTo} /> },
              { label: "Opened", render: () => <Typography variant="body2">{formatDateTime(incident.openedOn)}</Typography> },
              { label: "Created by", render: () => <Typography variant="body2">{incident.createdBy || "—"}</Typography> },
              { label: "Last updated", render: () => <Typography variant="body2">{formatDateTime(incident.updatedOn)}</Typography> },
            ] satisfies Array<{ label: string; render: () => JSX.Element }>
          ).map((field) => (
            <MetaCell key={field.label} label={field.label}>
              {field.render()}
            </MetaCell>
          ))}
        </Box>
        <IncidentRunbookSection subject={incident.subject ?? ""} />
      </Card>

      <IncidentResolutionCard incident={incident} />

      <Box className="csm-print-hide" sx={{ borderBottom: 1, borderColor: "divider" }}>
        <Tabs
          value={activeTab === "call-alerts" && !canSeeCallAlerts && !callAlertsCheckFailed ? false : activeTab}
          onChange={(_, v) => setActiveTab(v as IncidentTabId)}
          variant="scrollable"
          scrollButtons="auto"
        >
          {TAB_DEFS.filter((t) => t.id !== "call-alerts" || canSeeCallAlerts || callAlertsCheckFailed).map((t) => {
            const count =
              t.id === "watchers"
                ? watchList.length
                : t.id === "attachments"
                  ? attachmentList.length
                  : undefined;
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

      {activeTab === "activities" && (
        <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }}>
          {composerOpen ? (
            <Box className="csm-print-hide" sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
              <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                <Typography variant="subtitle2">Reply</Typography>
                <Button
                  size="small"
                  variant="text"
                  color="inherit"
                  onClick={() => setComposerOpen(false)}
                >
                  Cancel
                </Button>
              </Box>
              <CsmCaseCommentInput
                disabled={!id}
                uploadProgress={commentUploadProgress(postAttachment)}
                publicCommentDisabledReason={incidentCommentGateReason(incident.state)}
                autoFocus
                onSubmit={async (bodyHtml, internal, commentAttachments, controls) => {
                  if (!id) return;
                  // Comment and files are separate requests, sent together.
                  await sendCommentWithAttachments({
                    hasComment: hasCommentContent(bodyHtml),
                    postComment: () =>
                      postComment.mutateAsync({ incidentId: id, bodyHtml, internal }),
                    attachments: commentAttachments,
                    onCommentSettled: controls.commentSettled,
                    onWaiting: controls.waiting,
                    uploadAttachment: ({ file, name }) =>
                      postAttachment.mutateAsync({
                        caseId: id,
                        file,
                        name,
                        uploadedBy: engineerName,
                        referenceType: "incident",
                      }),
                  });
                  setComposerOpen(false);
                }}
              />
            </Box>
          ) : (
            <Button
              fullWidth
              variant="outlined"
              color="inherit"
              className="csm-print-hide"
              startIcon={<MessageSquarePlus size={18} />}
              onClick={() => setComposerOpen(true)}
              sx={{ justifyContent: "flex-start", textTransform: "none", py: 1.5, px: 2 }}
            >
              Add a comment…
            </Button>
          )}
          <CaseActivitiesFeed
            comments={renderedComments}
            audit={activityAudit ?? []}
            attachments={attachmentList}
            onDownloadAttachment={
              canDownloadAttachment ? onDownloadAttachment : undefined
            }
            preview={
              canDownloadAttachment
                ? {
                    onGetPreviewContent: getAttachmentPreviewContent,
                    previewTarget,
                    onPreviewTargetChange: setPreviewTarget,
                  }
                : undefined
            }
            onEditComment={onEditComment}
            onDeleteComment={onDeleteComment}
          />
        </Card>
      )}

      {activeTab === "details" && (
        <Box
          sx={{
            display: "grid",
            gap: 2,
            gridTemplateColumns: {
              xs: "1fr",
              md: "repeat(2, minmax(0, 1fr))",
            },
            alignItems: "start",
          }}
        >
          <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
            <Typography variant="subtitle2">Classification</Typography>
            <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 2 }}>
              <MetaCell label="Category">
                <Typography variant="body2">{incident.category || "—"}</Typography>
              </MetaCell>
              <MetaCell label="Subcategory">
                <Typography variant="body2">{incident.subcategory || "—"}</Typography>
              </MetaCell>
              <MetaCell label="Channel">
                <Typography variant="body2">{incident.contactType || "—"}</Typography>
              </MetaCell>
              <MetaCell label="Impact">
                <Typography variant="body2">{incident.impact || "—"}</Typography>
              </MetaCell>
              <MetaCell label="Environment">
                <Typography variant="body2">{incident.environment || "—"}</Typography>
              </MetaCell>
              <MetaCell label="Urgency">
                <Typography variant="body2">{incident.urgency || "—"}</Typography>
              </MetaCell>
              <MetaCell label="Created">
                <Typography variant="body2">{formatDateTime(incident.createdOn)}</Typography>
              </MetaCell>
            </Box>
          </Card>

          <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
            <Typography variant="subtitle2">Service &amp; configuration</Typography>
            <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 2 }}>
              <MetaCell label="Service"><RefText value={incident.service} /></MetaCell>
              <MetaCell label="Service offering"><RefText value={incident.serviceOffering} /></MetaCell>
              <MetaCell label="Configuration item"><RefText value={incident.configurationItem} /></MetaCell>
            </Box>
          </Card>
        </Box>
      )}

      {activeTab === "related" && (
        <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
          {/* Tasks first and full width: the table needs the room, and it
              is the part of this tab people act on. */}
          <IncidentTasksWidget incidentId={incident.id as string} />
          <ChildIncidentsWidget parentIncidentId={incident.id as string} />

          <Box
            sx={{
              display: "grid",
              gap: 2,
              gridTemplateColumns: {
                xs: "1fr",
                md: hasLinkedServiceRequests ? "repeat(2, minmax(0, 1fr))" : "1fr",
              },
              alignItems: "start",
            }}
          >
            {hasLinks ? (
              <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }}>
                <Typography variant="subtitle2">Linked records</Typography>
                <Box
                  sx={{
                    display: "grid",
                    gap: 2,
                    gridTemplateColumns: "repeat(2, minmax(0, 1fr))",
                  }}
                >
                  <MetaCell label="Parent incident">
                    <EntityRefLink
                      value={incident.parentIncident}
                      routeBase={OPERATIONS_INCIDENTS_PATH}
                      from={selfPath}
                    />
                  </MetaCell>
                  {/* The generic parent can be a case, change request, problem
                      or incident, and the ref does not say which, so it is
                      shown as text rather than guessing a route. */}
                  <MetaCell label="Parent record"><RefText value={incident.parent} /></MetaCell>
                  <MetaCell label="Change request">
                    <EntityRefLink value={incident.changeRequest} routeBase="/operations/change-requests" />
                  </MetaCell>
                  <MetaCell label="Problem">
                    <EntityRefLink value={incident.problem} routeBase="/operations/problems" />
                  </MetaCell>
                  {/* "Caused by" has no confirmed target record type (could be a
                      change request, a problem, or something else) — same caveat
                      as Problem.originCase — so it's left as plain text rather
                      than guessing a route. */}
                  <MetaCell label="Caused by"><RefText value={incident.causedBy} /></MetaCell>
                </Box>
              </Card>
            ) : (
              <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
                <Typography variant="subtitle2">Linked records</Typography>
                <Typography variant="body2" color="text.secondary">
                  No linked records for this incident.
                </Typography>
              </Card>
            )}

            {hasLinkedServiceRequests && (
              <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 1.5 }}>
                <Typography variant="subtitle2">Linked service requests</Typography>
                <Box sx={{ display: "flex", flexWrap: "wrap", gap: 1 }}>
                  {incident.linkedServiceRequests?.map((sr) => (
                    <Chip
                      key={sr.id}
                      size="small"
                      variant="outlined"
                      clickable
                      label={`${sr.number} — ${sr.name}`}
                      onClick={() => navigate(`/cases/${encodeURIComponent(sr.id)}`)}
                      sx={{ fontWeight: 600 }}
                    />
                  ))}
                </Box>
              </Card>
            )}
          </Box>
        </Box>
      )}

      {activeTab === "alerts" && (
        // Mounted only while this tab is active, so the alert search and the deployment panel are lazy.
        <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
          <SmartIncidentPanel
            data={smartIncident.data}
            isFetching={smartIncident.isFetching}
            dataUpdatedAt={smartIncident.dataUpdatedAt}
            onRefresh={() => void smartIncident.refetch()}
          />
          <IncidentSreAlertsWidget incidentId={incident.id as string} />
          <IncidentDeploymentAlertsPanel incidentId={incident.id as string} />
        </Box>
      )}

      {activeTab === "sla" && (
        // Mounted only while this tab is active, so the SLA fetch is lazy.
        // Not gated by role: the backend decides, and a refusal shows in the
        // table's own error state.
        <WorkItemSlaTable workItemId={incident.id as string} workItemLabel="incident" />
      )}

      {activeTab === "call-alerts" && canSeeCallAlerts && incident.id && (
        <CallAlertsTab key={incident.id} targetType="incident" targetId={incident.id} noun="incident" />
      )}
      {activeTab === "call-alerts" && callAlertsCheckFailed && !canSeeCallAlerts && (
        <CallAlertsPermissionError onRetry={() => void callAlertPermission.refetch()} />
      )}

      {activeTab === "watchers" && (
        <WatchersWidget
          entityKind="incident"
          watchers={watchList}
          onChange={onChangeWatchers}
          isSaving={patchIncident.isPending}
          currentUserId={currentUser?.id}
          // No `autoWatchingReason`: the incident read model's `assignedTo`
          // carries only id/name (no email), so — unlike the case page —
          // there's no reliable signal here for "watching only because
          // auto-assigned" without a new fetch. Unfollow stays available.
        />
      )}

      {activeTab === "attachments" && (
        <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }}>
          <AttachmentsWidget
            attachments={attachmentList}
            deletedAttachments={deletedAttachmentsTab}
            uploading={postAttachment.isPending}
            uploadProgress={postAttachment.isPending ? postAttachment.uploadProgress : null}
            onCancelUpload={postAttachment.isPending ? postAttachment.cancelUpload : undefined}
            uploadError={
              postAttachment.isError
                ? (postAttachment.error?.message ?? "Could not upload the attachment.")
                : null
            }
            onUpload={onUploadAttachment}
            onDownload={
              canDownloadAttachment ? onDownloadAttachment : undefined
            }
            onDelete={attachmentDeletion.onDelete}
            canDeleteAttachment={attachmentDeletion.canDeleteAttachment}
            deletingId={attachmentDeletion.deletingId}
            preview={
              canDownloadAttachment
                ? {
                    onGetPreviewContent: getAttachmentPreviewContent,
                    previewTarget,
                    onPreviewTargetChange: setPreviewTarget,
                  }
                : undefined
            }
          />
        </Card>
      )}

      {attachmentDeletion.dialog}

      {canWrite && editOpen && (
        <EditIncidentDialog
          incident={incident}
          isSaving={patchIncident.isPending || checkingOutages}
          onClose={() => {
            if (!patchIncident.isPending && !checkingOutages) setEditOpen(false);
          }}
          onSave={onEditSave}
          smartLinkedIncidents={smartLinkedIncidents}
        />
      )}

      {resolutionTarget && (
        <IncidentResolutionDialog
          target={resolutionTarget}
          isSubmitting={patchIncident.isPending || checkingOutages}
          openChildCount={openChildCount}
          smartLinkedIncidents={smartLinkedIncidents}
          onClose={() => {
            if (!patchIncident.isPending && !checkingOutages) setResolutionTarget(null);
          }}
          onSubmit={onResolutionSubmit}
        />
      )}

      {/* Go back keeps the Edit dialog (and its edits) open underneath. */}
      {activeCancelRequest && (
        <CancelIncidentDialog
          incidentNumber={data?.number}
          isSubmitting={patchIncident.isPending || checkingOutages}
          onClose={() => {
            if (!patchIncident.isPending && !checkingOutages) setCancelRequest(null);
          }}
          onConfirm={onCancelConfirm}
        />
      )}

      {activeOutagePrompt && activeOutagePrompt.patch.state && (
        <CloseIncidentOutagesDialog
          incidentNumber={data?.number}
          target={activeOutagePrompt.patch.state}
          outages={activeOutagePrompt.outages}
          isSubmitting={patchIncident.isPending}
          onClose={() => {
            if (!patchIncident.isPending) setOutagePrompt(null);
          }}
          onConfirm={onOutagesConfirm}
        />
      )}

      {handoffOpen && (
        <HandoffToSpecialistDialog
          teamOptions={handoffTeams.data ?? []}
          isLoadingTeams={handoffTeams.isLoading}
          isSubmitting={handOffIncident.isPending}
          result={handoffResult}
          onClose={() => {
            if (!handOffIncident.isPending) setHandoffOpen(false);
          }}
          onSubmit={onHandoffSubmit}
        />
      )}
    </Box>
  );
}
