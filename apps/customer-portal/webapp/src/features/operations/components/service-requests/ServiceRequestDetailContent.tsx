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

import useAttachmentLimits from "@api/useAttachmentLimits";
import { useState, useMemo, useEffect, useRef, type JSX } from "react";
import {
  Box,
  Button,
  Divider,
  Paper,
  Skeleton,
  Stack,
  Typography,
  Avatar,
  alpha,
  useTheme,
  type SxProps,
  type Theme,
} from "@wso2/oxygen-ui";
import {
  ArrowLeft,
  Calendar,
  Folder,
  Globe,
  Layers,
  Loader2,
  MessageSquare,
  Package,
  Send,
  User,
} from "@wso2/oxygen-ui-icons-react";
import useGetProjectFilters from "@api/useGetProjectFilters";
import { usePatchCase } from "@features/support/api/usePatchCase";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import {
  ERROR_UNSUPPORTED_TYPE,
  imageCountExceededMessage,
  imageSizeExceededMessage,
} from "@constants/common";
import { useSuccessBanner } from "@context/success-banner/SuccessBannerContext";
import useGetCaseCommentsInfinite from "@features/support/api/useGetCaseCommentsInfinite";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import { useCustomerPermissions } from "@hooks/useCustomerPermissions";
import { usePostComment } from "@features/support/api/usePostComment";
import { useResolvedInlineImageHtml } from "@features/support/hooks/useResolvedInlineImageHtml";
import type { CaseDetails } from "@features/support/types/cases";
import type { CaseComment } from "@features/support/types/cases";
import {
  formatDateTime,
  formatRelativeTime,
  getAssignedEngineerLabel,
  getInitials,
  SYSTEM_AUTHOR_LABEL,
  getStatusColor,
  resolveColorFromTheme,
  hasSubmittableEditorContent,
  collapseCommentSourceWhitespace,
  plainTextCommentToHtml,
  hasSingleCodeWrapper,
  stripCodeWrapper,
  stripAllCodeBlocks,
  convertCodeTagsToHtml,
  trimLeadingBr,
  stripCustomerCommentAddedLabel,
  replaceInlineImageSources,
  sanitizeCommentHtml,
  inlineAttachmentImageSrcs,
  hasDisplayableContent,
  resolveActionStateKey,
  getAvailableCaseActions,
  toPresentContinuousActionLabel,
  toPresentTenseActionLabel,
} from "@features/support/utils/support";
import { CASE_STATUS_ACTIONS, CommentType } from "@features/support/constants/supportConstants";
import ErrorIndicator from "@components/error-indicator/ErrorIndicator";
import CaseDetailsAttachmentsPanel from "@case-details-attachments/CaseDetailsAttachmentsPanel";
import Editor from "@components/rich-text-editor/Editor";
import { useInlineImageUploads } from "@features/support/hooks/useInlineImageUploads";
import { CASE_STATUS } from "@features/project-details/constants/projectDetailsConstants";
import { parseBackendTimestamp } from "@utils/dateTime";
import { stripStaffNameMarker } from "@utils/staffNameMarker";
import { RICH_TEXT_CONTAINMENT_SX } from "@utils/richTextContainment";

/**
 * Renders a service request comment's HTML. Attachment image references are
 * resolved through the authenticated attachment fetch (the activity feed does
 * not carry per-comment attachment metadata), and the result is sanitised last.
 * While previews are pending a loading placeholder shows; an image that cannot
 * be resolved then shows the unavailable message, never a request to the
 * portal's own origin.
 */
function ServiceRequestCommentBody({
  content,
  inlineAttachments,
  sx,
}: {
  content: string;
  inlineAttachments: CaseComment["inlineAttachments"];
  sx: SxProps<Theme>;
}): JSX.Element {
  const allowedImageSrcs = useMemo(() => inlineAttachmentImageSrcs(inlineAttachments), [inlineAttachments]);
  const sanitizedHtml = useMemo(() => {
    const raw = plainTextCommentToHtml(collapseCommentSourceWhitespace(content));
    const isFullCodeWrap = hasSingleCodeWrapper(raw);
    const codeBlockCount = raw.match(/\[code\]/gi)?.length ?? 0;
    const afterCode = isFullCodeWrap
      ? stripCodeWrapper(raw)
      : codeBlockCount > 1
        ? stripAllCodeBlocks(raw)
        : convertCodeTagsToHtml(raw);
    const withoutLabel = stripCustomerCommentAddedLabel(trimLeadingBr(afterCode));
    return sanitizeCommentHtml(replaceInlineImageSources(withoutLabel, inlineAttachments), { allowedImageSrcs });
  }, [content, inlineAttachments, allowedImageSrcs]);
  const { resolvedHtml, isLoading: isImagesLoading } = useResolvedInlineImageHtml(sanitizedHtml);
  const html = useMemo(
    () => sanitizeCommentHtml(resolvedHtml, { allowedImageSrcs }),
    [resolvedHtml, allowedImageSrcs],
  );
  // Pending previews show a neutral placeholder; the unavailable message is for settled failures only.
  if (isImagesLoading) {
    return (
      <Box sx={sx}>
        <Skeleton variant="rectangular" width="100%" height={160} sx={{ borderRadius: 1 }} />
      </Box>
    );
  }
  // biome-ignore security/noDangerouslySetInnerHtml: sanitized with DOMPurify
  return (
    <Box
      component="div"
      sx={[RICH_TEXT_CONTAINMENT_SX, ...(Array.isArray(sx) ? sx : [sx])]}
      dangerouslySetInnerHTML={{ __html: html }}
    />
  );
}

export interface ServiceRequestDetailContentProps {
  data: CaseDetails | undefined;
  isLoading: boolean;
  isError: boolean;
  caseId: string;
  projectId: string | undefined;
  onBack: () => void;
}

function isPlainTextComment(content: string): boolean {
  const trimmed = (content ?? "").trim();
  if (!trimmed) return true;
  const hasHtmlTags = trimmed.includes("<") || trimmed.includes(">");
  const isFullCodeBlock =
    trimmed.startsWith("[code]") && trimmed.endsWith("[/code]");
  const hasInlineImageRef = /\[img:\d+\]/.test(trimmed);
  return !hasHtmlTags && !isFullCodeBlock && !hasInlineImageRef;
}

export default function ServiceRequestDetailContent({
  data,
  isLoading,
  isError,
  caseId,
  projectId,
  onBack,
}: ServiceRequestDetailContentProps): JSX.Element {
  const theme = useTheme();
  const { data: userDetails } = useGetUserDetails();
  const { isInternalUser } = useCustomerPermissions();
  const currentUserEmail = userDetails?.email?.toLowerCase() ?? "";
  const [commentText, setCommentText] = useState("");
  const [commentResetTrigger, setCommentResetTrigger] = useState(0);

  const sentinelRef = useRef<HTMLDivElement>(null);

  const {
    data: commentsData,
    isLoading: isCommentsLoading,
    isError: isCommentsError,
    hasNextPage,
    isFetchingNextPage,
    fetchNextPage,
  } = useGetCaseCommentsInfinite(projectId ?? "", caseId);

  useEffect(() => {
    const sentinel = sentinelRef.current;
    if (!sentinel || !hasNextPage || isFetchingNextPage) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting) {
          void fetchNextPage();
        }
      },
      { threshold: 0.1 },
    );
    observer.observe(sentinel);
    return () => observer.disconnect();
  }, [hasNextPage, isFetchingNextPage, fetchNextPage]);
  const postComment = usePostComment();
  // Images in a comment stay local previews until it is sent.
  const inlineImages = useInlineImageUploads({ parentId: caseId });

  const { data: filterMetadata } = useGetProjectFilters(projectId ?? "");
  const caseStates = filterMetadata?.caseStates;
  const patchCase = usePatchCase(projectId ?? "", caseId);
  const { showSuccess } = useSuccessBanner();
  const { showError } = useErrorBanner();
  const { maxInlineImagesTotalBytes } = useAttachmentLimits();
  const [pendingActionLabel, setPendingActionLabel] = useState<string | null>(
    null,
  );

  const statusLabel = data?.status?.label;
  const statusColorPath = getStatusColor(statusLabel ?? undefined);
  const resolvedStatusColor = resolveColorFromTheme(statusColorPath, theme);

  const assignedLabel = getAssignedEngineerLabel(data?.assignedEngineer);
  const environmentLabel = data?.deployment?.label ?? null;
  const productLabel = data?.deployedProduct?.label
    ? data.deployedProduct.version
      ? `${data.deployedProduct.label} ${data.deployedProduct.version}`
      : data.deployedProduct.label
    : null;

  const raw: Record<string, unknown> =
    ((data as unknown as Record<string, unknown>) ?? {}) || {};
  const srMeta =
    (raw.serviceRequestDetails as Record<string, unknown> | undefined) ??
    (raw.serviceRequest as Record<string, unknown> | undefined) ??
    raw;

  const requestedBy: string | null =
    (srMeta.requestedBy as string | undefined) ??
    (srMeta.requester as string | undefined) ??
    (srMeta.requestedFor as string | undefined) ??
    (srMeta.openedBy as string | undefined) ??
    (srMeta.createdBy as string | undefined) ??
    null;

  const commentsSorted = useMemo(() => {
    const list = commentsData?.pages?.flatMap((p) => p.comments) ?? [];
    return [...list].sort(
      (a, b) =>
        (parseBackendTimestamp(a.createdOn)?.getTime() ?? 0) -
        (parseBackendTimestamp(b.createdOn)?.getTime() ?? 0),
    );
  }, [commentsData?.pages]);

  const commentsToShow = useMemo(
    () => commentsSorted.filter(hasDisplayableContent),
    [commentsSorted],
  );

  const timelineEntries = useMemo(() => {
    const entries: {
      type: string;
      label: string;
      date: string;
      actor: string;
      desc: string;
    }[] = [];

    if (data?.createdOn) {
      entries.push({
        type: "created",
        label: "Service Request Created",
        date: data.createdOn ?? "",
        actor: requestedBy ?? data?.engineerEmail ?? "System",
        desc: "Initial service request submitted",
      });
    }

    commentsToShow.forEach((c) => {
      entries.push({
        type: "comment",
        label: "Comment Added",
        date: c.createdOn ?? "",
        actor: stripStaffNameMarker(c.createdBy) || SYSTEM_AUTHOR_LABEL,
        desc: "",
      });
    });

    if (data?.closedOn) {
      const closedByLabel = stripStaffNameMarker(
        data?.closedBy?.label ?? data?.closedBy?.name,
      ) || "System";
      entries.push({
        type: "status_changed",
        label: "Status Changed",
        date: data.closedOn ?? "",
        actor: closedByLabel,
        desc: `Status changed to ${statusLabel ?? "Closed"}`,
      });
    }

    return entries.sort(
      (a, b) =>
        (parseBackendTimestamp(a.date)?.getTime() ?? 0) -
        (parseBackendTimestamp(b.date)?.getTime() ?? 0),
    );
  }, [data, statusLabel, requestedBy, commentsToShow]);

  const handleAddComment = async () => {
    const content = commentText.trim();
    if (!hasSubmittableEditorContent(content)) return;
    if (postComment.isPending || inlineImages.isUploadingImages) return;
    const imageUpload = await inlineImages.uploadImages(content);
    if (!imageUpload.ok) {
      showError(`${imageUpload.message} The comment was not sent; try again.`);
      return;
    }
    postComment.mutate(
      {
        caseId,
        body: { content: imageUpload.html, type: CommentType.COMMENT },
      },
      {
        onSuccess: () => {
          inlineImages.release();
          setCommentText("");
          setCommentResetTrigger((prev) => prev + 1);
        },
        onError: (err) => {
          showError(err?.message ?? "Failed to add comment. Please try again.");
        },
      },
    );
  };

  if (isLoading) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        <Button
          startIcon={<ArrowLeft size={16} />}
          onClick={onBack}
          sx={{ alignSelf: "flex-start", mb: 0.5 }}
          variant="text"
        >
          Back to Service Requests
        </Button>
        <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
          <Stack spacing={1.5}>
            {/* Header: Sequence ID | Number | Status */}
            <Stack direction="row" spacing={1.5} alignItems="center" sx={{ flexWrap: "wrap" }}>
              <Skeleton variant="text" width={80} height={18} />
              <Skeleton variant="rectangular" width={1} height={14} />
              <Skeleton variant="text" width={100} height={20} />
              <Stack direction="row" spacing={0.75} alignItems="center">
                <Skeleton variant="circular" width={8} height={8} />
                <Skeleton variant="text" width={70} height={16} />
              </Stack>
            </Stack>
            {/* Title */}
            <Skeleton variant="text" width="55%" height={28} />
            {/* Meta grid: Environment / Product / Requested By / Requested On */}
            <Box
              sx={{
                mt: 1,
                display: "grid",
                gridTemplateColumns: { xs: "1fr 1fr", md: "repeat(4, minmax(0, 1fr))" },
                gap: 3,
              }}
            >
              {[1, 2, 3, 4].map((i) => (
                <Stack key={i} spacing={0.5}>
                  <Skeleton variant="text" width={80} height={14} />
                  <Skeleton variant="text" width="85%" height={20} />
                </Stack>
              ))}
            </Box>
          </Stack>
        </Paper>
        {/* Content area: Attachments + Communication / Details panel */}
        <Box
          sx={{
            display: "grid",
            gridTemplateColumns: { xs: "1fr", md: "1fr 360px" },
            gap: 3,
            alignItems: "start",
          }}
        >
          <Stack spacing={3}>
            <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
              <Skeleton variant="text" width={110} height={22} sx={{ mb: 1.5 }} />
              <Stack spacing={2}>
                {[1, 2].map((i) => (
                  <Box key={i} sx={{ display: "flex", gap: 1.5 }}>
                    <Skeleton variant="circular" width={32} height={32} sx={{ flexShrink: 0 }} />
                    <Box sx={{ flex: 1 }}>
                      <Skeleton variant="text" width="40%" height={16} sx={{ mb: 0.5 }} />
                      <Skeleton variant="rounded" width="100%" height={52} />
                    </Box>
                  </Box>
                ))}
              </Stack>
            </Paper>
            <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
              <Skeleton variant="text" width={130} height={22} sx={{ mb: 1.5 }} />
              <Skeleton variant="rounded" width="100%" height={80} />
            </Paper>
          </Stack>
          <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
            <Skeleton variant="text" width={80} height={22} sx={{ mb: 2 }} />
            <Stack spacing={2}>
              {[1, 2, 3, 4, 5].map((i) => (
                <Stack key={i} spacing={0.5}>
                  <Skeleton variant="text" width="55%" height={14} />
                  <Skeleton variant="text" width="75%" height={20} />
                </Stack>
              ))}
            </Stack>
          </Paper>
        </Box>
      </Box>
    );
  }

  if (isError) {
    return (
      <Box>
        <Button
          startIcon={<ArrowLeft size={16} />}
          onClick={onBack}
          sx={{ mb: 2 }}
          variant="text"
        >
          Back to Service Requests
        </Button>
        <ErrorIndicator entityName="service request details" size="medium" />
      </Box>
    );
  }

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      <Button
        startIcon={<ArrowLeft size={16} />}
        onClick={onBack}
        sx={{ alignSelf: "flex-start", mb: 0.5 }}
        variant="text"
      >
        Back to Service Requests
      </Button>

      <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
        <Stack spacing={1.5}>
          <Stack
            direction="row"
            spacing={1.5}
            alignItems="center"
            sx={{ flexWrap: "wrap" }}
          >
            <Typography variant="body2" color="text.secondary">
              Sequence ID: {data?.internalId ?? "--"}
            </Typography>
            <Divider orientation="vertical" flexItem />
            <Typography variant="body2" fontWeight={600} color="text.primary">
              {data?.number ?? "--"}
            </Typography>
            <Stack direction="row" spacing={0.75} alignItems="center">
              <Box
                sx={{
                  width: 8,
                  height: 8,
                  borderRadius: "50%",
                  bgcolor: resolvedStatusColor,
                  flexShrink: 0,
                }}
              />
              <Typography variant="caption" color="text.secondary">
                {statusLabel ?? "--"}
              </Typography>
            </Stack>
          </Stack>
          <Typography variant="h6" color="text.primary" fontWeight={500}>
            {data?.title ?? "--"}
          </Typography>

          <Box
            sx={{
              mt: 1.5,
              display: "grid",
              gridTemplateColumns: {
                xs: "1fr",
                md: "repeat(4, minmax(0, 1fr))",
              },
              gap: 3,
            }}
          >
            <Box>
              <Stack spacing={0.5}>
                <Stack direction="row" alignItems="center" spacing={1}>
                  <Box color="text.secondary">
                    <Layers size={16} />
                  </Box>
                  <Typography variant="caption" color="text.secondary">
                    Environment
                  </Typography>
                </Stack>
                <Typography variant="body2" color="text.primary">
                  {environmentLabel ?? "--"}
                </Typography>
              </Stack>
            </Box>
            <Box>
              <Stack spacing={0.5}>
                <Stack direction="row" alignItems="center" spacing={1}>
                  <Box color="text.secondary">
                    <Package size={16} />
                  </Box>
                  <Typography variant="caption" color="text.secondary">
                    Product
                  </Typography>
                </Stack>
                <Typography variant="body2" color="text.primary">
                  {productLabel ?? "--"}
                </Typography>
              </Stack>
            </Box>
            <Box>
              <Stack spacing={0.5}>
                <Stack direction="row" alignItems="center" spacing={1}>
                  <Box color="text.secondary">
                    <User size={16} />
                  </Box>
                  <Typography variant="caption" color="text.secondary">
                    Requested By
                  </Typography>
                </Stack>
                <Typography variant="body2" color="text.primary">
                  {requestedBy ?? "--"}
                </Typography>
              </Stack>
            </Box>
            <Box>
              <Stack spacing={0.5}>
                <Stack direction="row" alignItems="center" spacing={1}>
                  <Box color="text.secondary">
                    <Calendar size={16} />
                  </Box>
                  <Typography variant="caption" color="text.secondary">
                    Requested On
                  </Typography>
                </Stack>
                <Typography variant="body2" color="text.primary">
                  {data?.createdOn
                    ? (formatDateTime(data.createdOn, "long") ?? "--")
                    : "--"}
                </Typography>
              </Stack>
            </Box>
          </Box>
        </Stack>
      </Paper>

      <Box
        sx={{
          display: "grid",
          gridTemplateColumns: { xs: "1fr", md: "1fr 360px" },
          gap: 3,
          alignItems: "start",
        }}
      >
        <Stack spacing={3}>
          <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
            <Typography
              variant="subtitle2"
              color="text.primary"
              sx={{ mb: 1.5 }}
            >
              Attachments
            </Typography>
            <CaseDetailsAttachmentsPanel caseId={caseId} />
          </Paper>

          <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
            <Typography
              variant="subtitle2"
              color="text.primary"
              sx={{ mb: 1.5, display: "flex", alignItems: "center", gap: 0.5 }}
            >
              <MessageSquare size={18} />
              Communication
            </Typography>
            <Stack spacing={2} sx={{ mb: 2 }}>
              {isCommentsLoading ? (
                <Typography variant="body2" color="text.secondary">
                  Loading comments...
                </Typography>
              ) : isCommentsError ? (
                <Typography variant="body2" color="error.main">
                  Could not load comments. Please try again.
                </Typography>
              ) : commentsToShow.length === 0 ? (
                <Typography variant="body2" color="text.secondary">
                  No comments yet.
                </Typography>
              ) : (
                <>
                {commentsToShow.map((comment: CaseComment) => {
                  const authorLabel =
                    stripStaffNameMarker(comment.createdBy) || SYSTEM_AUTHOR_LABEL;
                  const isCurrentUser =
                    !!comment.createdBy?.trim() &&
                    comment.createdBy.toLowerCase() === currentUserEmail;
                  const avatarBg = isCurrentUser
                    ? alpha(
                        theme.palette.info?.light ?? theme.palette.info?.main,
                        0.2,
                      )
                    : alpha(
                        theme.palette.primary?.light ??
                          theme.palette.primary?.main,
                        0.2,
                      );
                  const avatarColor = isCurrentUser
                    ? (theme.palette.info?.main ?? theme.palette.info?.light)
                    : (theme.palette.primary?.main ??
                      theme.palette.primary?.light);
                  return (
                    <Stack
                      key={comment.id}
                      direction="row"
                      spacing={1.5}
                      alignItems="flex-start"
                    >
                      <Avatar
                        sx={{
                          width: 32,
                          height: 32,
                          fontSize: "0.75rem",
                          bgcolor: avatarBg,
                          color: avatarColor,
                          flexShrink: 0,
                        }}
                      >
                        {getInitials(authorLabel)}
                      </Avatar>
                      <Box sx={{ flex: 1, minWidth: 0 }}>
                        <Typography
                          variant="caption"
                          color="text.secondary"
                          sx={{ display: "block" }}
                        >
                          {authorLabel} •{" "}
                          {formatRelativeTime(comment.createdOn ?? "")}
                        </Typography>
                        {isPlainTextComment(comment.content ?? "") ? (
                          <Box
                            component="div"
                            sx={{
                              mt: 0.5,
                              whiteSpace: "pre-wrap",
                              wordBreak: "break-word",
                            }}
                          >
                            {(comment.content ?? "").trim() || ""}
                          </Box>
                        ) : (
                          <ServiceRequestCommentBody
                            content={comment.content ?? ""}
                            inlineAttachments={comment.inlineAttachments}
                            sx={{
                              mt: 0.5,
                              "& p": { mb: 0.5 },
                              "& p:last-child": { mb: 0 },
                              // Lexical exports a nested list as a wrapper <li class="editor-list-item-nested"> holding only the sub-list;
                              // its marker would be a stray empty bullet (CSM portal does the same).
                              "& li.editor-list-item-nested": { listStyleType: "none" },
                              "& code": {
                                display: "block",
                                p: 1,
                                bgcolor: "action.hover",
                                fontSize: "0.875rem",
                                whiteSpace: "pre-wrap",
                                overflowWrap: "break-word",
                              },
                            }}
                          />
                        )}
                      </Box>
                    </Stack>
                  );
                })}
                <Box ref={sentinelRef} sx={{ py: 0.5 }}>
                  {isFetchingNextPage && (
                    <Stack spacing={2}>
                      {[1, 2].map((i) => (
                        <Stack key={i} direction="row" spacing={1.5} alignItems="flex-start">
                          <Skeleton variant="circular" width={32} height={32} />
                          <Box sx={{ flex: 1 }}>
                            <Skeleton variant="text" width="40%" height={16} sx={{ mb: 0.5 }} />
                            <Skeleton variant="rounded" width="100%" height={48} />
                          </Box>
                        </Stack>
                      ))}
                    </Stack>
                  )}
                </Box>
                </>
              )}
            </Stack>
            <Stack spacing={1.5}>
              <Editor
                value={commentText}
                onChange={setCommentText}
                disabled={postComment.isPending || inlineImages.isUploadingImages}
                resetTrigger={commentResetTrigger}
                minHeight={100}
                showToolbar
                placeholder="Add a comment..."
                onSubmitKeyDown={handleAddComment}
                onImageUpload={inlineImages.onImageUpload}
                onPasteError={(reason) =>
                  showError(
                    reason === "type"
                      ? ERROR_UNSUPPORTED_TYPE
                      : reason === "count"
                        ? imageCountExceededMessage()
                        : imageSizeExceededMessage(maxInlineImagesTotalBytes),
                  )
                }
              />
              <Box sx={{ display: "flex", justifyContent: "flex-end" }}>
                <Button
                  size="small"
                  variant="contained"
                  color="primary"
                  startIcon={<Send size={16} />}
                  onClick={handleAddComment}
                  disabled={
                    !hasSubmittableEditorContent(commentText) ||
                    postComment.isPending ||
                    inlineImages.isUploadingImages
                  }
                  sx={{ textTransform: "none" }}
                >
                  Add Comment
                </Button>
              </Box>
            </Stack>
          </Paper>
        </Stack>

        <Stack spacing={3}>
          <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
            <Typography
              variant="subtitle2"
              color="text.primary"
              sx={{ mb: 1.5 }}
            >
              Assignment
            </Typography>
            <Stack spacing={2}>
              <Box sx={{ display: "flex", alignItems: "flex-start", gap: 1.5 }}>
                <Box
                  sx={{
                    width: 40,
                    height: 40,
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "center",
                    flexShrink: 0,
                    bgcolor: alpha(theme.palette.primary?.main, 0.12),
                  }}
                >
                  <User size={20} color={theme.palette.primary?.main} />
                </Box>
                <Box sx={{ minWidth: 0 }}>
                  <Typography
                    variant="caption"
                    color="text.secondary"
                    display="block"
                  >
                    Assigned To
                  </Typography>
                  <Typography
                    variant="body2"
                    fontWeight={600}
                    color="text.primary"
                  >
                    {assignedLabel ?? "--"}
                  </Typography>
                </Box>
              </Box>
              <Box sx={{ display: "flex", alignItems: "flex-start", gap: 1.5 }}>
                <Box
                  sx={{
                    width: 40,
                    height: 40,
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "center",
                    flexShrink: 0,
                    bgcolor: alpha(theme.palette.info?.main, 0.12),
                  }}
                >
                  <Folder size={20} color={theme.palette.info?.main} />
                </Box>
                <Box sx={{ minWidth: 0 }}>
                  <Typography
                    variant="caption"
                    color="text.secondary"
                    display="block"
                  >
                    Category
                  </Typography>
                  <Typography
                    variant="body2"
                    fontWeight={600}
                    color="text.primary"
                  >
                    {data?.catalog?.label ?? "--"}
                  </Typography>
                </Box>
              </Box>
            </Stack>
          </Paper>

          {(() => {
            const displayableActions = CASE_STATUS_ACTIONS.filter((action) =>
              getAvailableCaseActions(statusLabel, isInternalUser).includes(
                action.label,
              ),
            ).filter((action) => action.label !== "Open Related Case");
            const isClosed = statusLabel?.toLowerCase() === CASE_STATUS.CLOSED;
            if (isClosed || displayableActions.length === 0) return null;
            return (
              <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
                <Typography
                  variant="subtitle2"
                  color="text.primary"
                  sx={{ mb: 1.5 }}
                >
                  Manage service request status
                </Typography>
                <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                  {displayableActions.map(({ label, Icon }) => {
                    const stateKey = resolveActionStateKey(label, caseStates);
                    const canPatch = stateKey != null && !!caseId;
                    const isThisPending =
                      patchCase.isPending && pendingActionLabel === label;

                    return (
                      <Button
                        key={label}
                        variant="outlined"
                        size="small"
                        startIcon={
                          isThisPending ? (
                            <Loader2 size={12} />
                          ) : (
                            <Icon size={12} />
                          )
                        }
                        disabled={patchCase.isPending || !canPatch}
                        onClick={
                          canPatch
                            ? () => {
                                setPendingActionLabel(label);
                                patchCase.mutate(
                                  { stateKey },
                                  {
                                    onSuccess: () => {
                                      showSuccess(
                                        "Service request status updated successfully.",
                                      );
                                    },
                                    onError: (err) => {
                                      showError(
                                        err?.message ??
                                          "Failed to update service request status. Please try again.",
                                      );
                                    },
                                    onSettled: () => {
                                      setPendingActionLabel(null);
                                    },
                                  },
                                );
                              }
                            : undefined
                        }
                        sx={{
                          fontSize: "0.7rem",
                          minHeight: 0,
                          py: 0.5,
                          px: 1,
                          textTransform: "none",
                        }}
                      >
                        {isThisPending
                          ? toPresentContinuousActionLabel(label)
                          : toPresentTenseActionLabel(label)}
                      </Button>
                    );
                  })}
                </Stack>
              </Paper>
            );
          })()}

          <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
            <Typography
              variant="subtitle2"
              color="text.primary"
              sx={{ mb: 1.5 }}
            >
              Activity Timeline
            </Typography>
            <Box
              sx={{
                position: "relative",
                pl: 3,
                "&::before": {
                  content: '""',
                  position: "absolute",
                  left: 35,
                  top: 14,
                  bottom: 14,
                  width: 2,
                  bgcolor: "grey.400",
                },
              }}
            >
              {timelineEntries.map((entry, idx) => (
                <Stack
                  key={`${entry.type}-${entry.date}-${idx}`}
                  direction="row"
                  spacing={1.5}
                  alignItems="flex-start"
                  sx={{
                    position: "relative",
                    pb: idx < timelineEntries.length - 1 ? 2 : 0,
                  }}
                >
                  <Box
                    sx={{
                      width: 24,
                      height: 24,
                      borderRadius: "50%",
                      boxShadow: `0 0 0 2px ${theme.palette.primary?.main}`,
                      bgcolor: "background.paper",
                      flexShrink: 0,
                      zIndex: 1,
                      mt: 0.25,
                    }}
                  />
                  <Box sx={{ flex: 1, minWidth: 0 }}>
                    <Typography
                      variant="body2"
                      fontWeight={600}
                      color="text.primary"
                    >
                      {entry.label}
                    </Typography>
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      display="block"
                      sx={{ mt: 0.25 }}
                    >
                      {entry.actor} - {formatRelativeTime(entry.date)}
                    </Typography>
                    {entry.desc && (
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        display="block"
                        sx={{ mt: 0.25 }}
                      >
                        {entry.desc}
                      </Typography>
                    )}
                  </Box>
                </Stack>
              ))}
            </Box>
          </Paper>

          <Paper variant="outlined" sx={{ p: 2, borderRadius: 0 }}>
            <Typography
              variant="subtitle2"
              color="text.primary"
              sx={{ mb: 1.5 }}
            >
              Related Information
            </Typography>
            <Stack spacing={1.5}>
              {data?.project?.label && (
                <Box
                  sx={{ display: "flex", flexDirection: "column", gap: 0.5 }}
                >
                  <Stack direction="row" alignItems="center" spacing={1}>
                    <Box color="text.secondary">
                      <Globe size={16} />
                    </Box>
                    <Typography variant="caption" color="text.secondary">
                      Project
                    </Typography>
                  </Stack>
                  <Typography variant="body2" color="text.primary">
                    {data.project.label}
                  </Typography>
                </Box>
              )}
              <Box sx={{ display: "flex", flexDirection: "column", gap: 0.5 }}>
                <Stack direction="row" alignItems="center" spacing={1}>
                  <Box color="text.secondary">
                    <Calendar size={16} />
                  </Box>
                  <Typography variant="caption" color="text.secondary">
                    Last Updated
                  </Typography>
                </Stack>
                <Typography variant="body2" color="text.primary">
                  {data?.updatedOn
                    ? (formatDateTime(data.updatedOn, "long") ?? "--")
                    : "--"}
                </Typography>
              </Box>
            </Stack>
          </Paper>
        </Stack>
      </Box>
    </Box>
  );
}
