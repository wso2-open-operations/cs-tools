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

import { Box, Button, Divider, Link, Paper, Skeleton, Stack, Typography } from "@wso2/oxygen-ui";
import { ArrowLeft } from "@wso2/oxygen-ui-icons-react";
import type { JSX } from "react";
import { Link as RouterLink, useLocation, useNavigate, useParams } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import SemanticChip from "@components/SemanticChip";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import { sanitizeAnnouncementHtml, sanitizeBannerHtml } from "@utils/sanitizeHtml";
import { useGetApprovalRequest } from "@features/csm-approvals/api/useGetApprovalRequest";
import ApprovalDecisionPanel from "@features/csm-approvals/components/ApprovalDecisionPanel";
import type { ApprovalRequest } from "@features/csm-approvals/types/approvalRequests";
import { APPROVAL_ENTITY_LABEL, approvalChip } from "@features/csm-approvals/utils/approvalStatus";

const DATE_FORMAT: Intl.DateTimeFormatOptions = { dateStyle: "medium", timeStyle: "short" };
const FALLBACK_BACK = "/approvals";

function when(value: string | null): string {
  return value ? (formatBackendTimestampForDisplay(value, DATE_FORMAT) ?? value) : "";
}

function Field({ label, children }: { label: string; children: string | JSX.Element }): JSX.Element {
  return (
    <Box>
      <Typography variant="caption" color="text.secondary">
        {label}
      </Typography>
      <Typography variant="body2" component="div">
        {children}
      </Typography>
    </Box>
  );
}

/** The banner as the portal will draw it, or the announcement's subject and description. */
function EntityPreview({ request }: { request: ApprovalRequest }): JSX.Element | null {
  // A project page needs a viewing role, which an approver on their own does not
  // hold, so for them a key is shown as text rather than a link that would 403.
  const { canViewPlgOverview: canOpenProjects } = usePortalAccess();
  const banner = request.banner;
  const announcement = request.announcement;
  if (banner) {
    const shown = [banner.visibleInCustomerPortal && "Customer portal", banner.visibleInCsmPortal && "CSM portal"]
      .filter(Boolean)
      .join(", ");
    return (
      <Stack spacing={1} data-testid="approval-banner-preview">
        <Typography variant="subtitle2">Preview</Typography>
        <Box
          sx={{
            borderRadius: 1,
            overflow: "hidden",
            contain: "paint",
            border: 1,
            borderColor: "divider",
            "& [data-banner='1']": { height: "3rem !important", minHeight: "3rem !important", maxHeight: "3rem !important" },
          }}
          dangerouslySetInnerHTML={{ __html: sanitizeBannerHtml(banner.html) }}
        />
        <Typography variant="body2" color="text.secondary">
          Shown on: {shown || "no portal"}
          {banner.startsAt ? ` · starts ${when(banner.startsAt)}` : ""}
          {banner.expiresAt ? ` · ends ${when(banner.expiresAt)}` : ""}
        </Typography>
      </Stack>
    );
  }
  if (announcement) {
    return (
      <Stack spacing={1} data-testid="approval-announcement-preview">
        {announcement.updateContent && (
          <Stack spacing={0.5} data-testid="approval-update-content">
            <Typography variant="subtitle2">Follow-up to post</Typography>
            <Box
              sx={{ "& p": { mt: 0 } }}
              dangerouslySetInnerHTML={{ __html: sanitizeAnnouncementHtml(announcement.updateContent) }}
            />
            <Typography variant="caption" color="text.secondary">
              Once approved, it is posted as a comment on every case this announcement created.
            </Typography>
          </Stack>
        )}
        <Typography variant="subtitle2">{announcement.updateContent ? "The announcement it follows" : "Announcement"}</Typography>
        <Typography variant="body1" sx={{ fontWeight: 600 }}>
          {announcement.subject}
        </Typography>
        {announcement.audience && <Field label="Sent to">{announcement.audience}</Field>}
        {announcement.projects && announcement.projects.length > 0 && (
          <Box data-testid="approval-projects">
            <Typography variant="caption" color="text.secondary">
              Projects
            </Typography>
            <Typography variant="body2" component="div">
              {announcement.projects.map((project, index) => (
                <span key={project.id}>
                  {index > 0 && ", "}
                  {canOpenProjects ? (
                    <Link
                      component={RouterLink}
                      to={`/customers/projects/${encodeURIComponent(project.id)}`}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      {project.key}
                    </Link>
                  ) : (
                    project.key
                  )}
                </span>
              ))}
              {announcement.projectsMore ? ` and ${announcement.projectsMore} more` : ""}
            </Typography>
          </Box>
        )}
        {announcement.dryRunCaseId && (
          <Typography variant="body2">
            <Link
              component={RouterLink}
              to={`/cases/${encodeURIComponent(announcement.dryRunCaseId)}`}
              target="_blank"
              rel="noopener noreferrer"
              data-testid="approval-sample-link"
            >
              Open the sample announcement
            </Link>{" "}
            to see how it will look.
          </Typography>
        )}
        <Box
          sx={{ "& p": { mt: 0 } }}
          // The sanitiser the announcement dialogs use for this field, so the
          // approver reviews what is published.
          dangerouslySetInnerHTML={{ __html: sanitizeAnnouncementHtml(announcement.description) }}
        />
      </Stack>
    );
  }
  return null;
}

/** One approval request: what it is for, who asked, the decision so far, and Approve / Request changes. */
export default function CsmApprovalDetailPage(): JSX.Element {
  const { approvalId } = useParams();
  const navigate = useNavigate();
  const location = useLocation();
  const query = useGetApprovalRequest(approvalId);
  const request = query.data;
  const from = (location.state as { from?: string } | undefined)?.from ?? FALLBACK_BACK;

  const back = (
    <Button
      variant="text"
      size="small"
      startIcon={<ArrowLeft size={16} />}
      onClick={() => navigate(from)}
      sx={{ alignSelf: "flex-start" }}
    >
      Back
    </Button>
  );

  if (query.isPending) {
    return (
      <Stack spacing={2}>
        {back}
        <Skeleton variant="rectangular" height={160} />
      </Stack>
    );
  }
  if (query.isError) {
    return (
      <Stack spacing={2}>
        {back}
        <QueryErrorState message="Failed to load the approval request." error={query.error} onRetry={() => void query.refetch()} />
      </Stack>
    );
  }
  if (!request) {
    return (
      <Stack spacing={2}>
        {back}
        <Typography color="text.secondary">This approval request does not exist.</Typography>
      </Stack>
    );
  }

  const chip = approvalChip(request.status, request.stale);
  const decidedBy = request.status === "approved" ? request.approvedBy : request.status === "rejected" ? request.rejectedBy : null;
  const decidedOn = request.status === "approved" ? request.approvedOn : request.status === "rejected" ? request.rejectedOn : null;

  return (
    <Stack spacing={2}>
      {back}
      <Box sx={{ display: "flex", alignItems: "center", gap: 1.5, flexWrap: "wrap" }}>
        <Typography variant="h5">{request.title}</Typography>
        <SemanticChip role={chip.role} label={chip.label} variant="outlined" />
        <SemanticChip role="default" label={APPROVAL_ENTITY_LABEL[request.entityType] ?? request.entityType} variant="outlined" />
      </Box>
      {request.stale && (
        <Typography variant="body2" color="warning.main">
          The content changed after it was approved, so it needs approval again before it can be published.
        </Typography>
      )}
      <Paper variant="outlined" sx={{ p: 2 }}>
        <Stack spacing={2}>
          <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", md: "repeat(3, 1fr)" }, gap: 2 }}>
            <Field label="Requested by">{request.requestedByName || request.requestedBy}</Field>
            <Field label="Requested">{when(request.requestedOn)}</Field>
            {decidedBy && (
              <Field label={request.status === "approved" ? "Approved by" : "Changes requested by"}>
                {`${decidedBy}${decidedOn ? ` · ${when(decidedOn)}` : ""}`}
              </Field>
            )}
            {request.cancelledOn && <Field label="Cancelled">{when(request.cancelledOn)}</Field>}
          </Box>
          {request.message && (
            <Field label="Message from the requester">
              <Box
                sx={{ "& p": { m: 0, mb: 1 }, "& p:last-child": { mb: 0 }, wordBreak: "break-word" }}
                dangerouslySetInnerHTML={{ __html: sanitizeAnnouncementHtml(request.message) }}
              />
            </Field>
          )}
          {request.decisionNote && <Field label={request.status === "approved" ? "Note" : "What needs to change"}>{request.decisionNote}</Field>}
          <Divider />
          <EntityPreview request={request} />
        </Stack>
      </Paper>
      <ApprovalDecisionPanel request={request} />
    </Stack>
  );
}
