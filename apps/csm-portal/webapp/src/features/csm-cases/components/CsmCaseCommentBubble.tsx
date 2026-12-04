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
  Avatar,
  Badge,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  IconButton,
  Menu,
  MenuItem,
  Paper,
  Skeleton,
  Tooltip,
  Typography,
  useTheme,
  type SxProps,
  type Theme,
} from "@wso2/oxygen-ui";
import { Bot, Lock, MoreVertical, Pencil, Trash2 } from "@wso2/oxygen-ui-icons-react";
import { useCallback, useEffect, useMemo, useRef, useState, type JSX, type ReactNode } from "react";
import TechnicalTeamBadge from "@components/TechnicalTeamBadge";
import RelativeTime from "@components/RelativeTime";
import SemanticChip from "@components/SemanticChip";
import UserRefLink from "@components/UserRefLink";
import EditorWithSourceToggle from "@components/rich-text-editor/EditorWithSourceToggle";
import { useCurrentUser } from "@context/current-user/CurrentUserContext";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import { pickAccessibleText } from "@utils/contrastText";
import {
  hasVisibleContent,
  sanitizeRichTextHtml,
  stripLightModeInlineStyles,
} from "@utils/sanitizeHtml";
import { useDarkMode } from "@utils/useDarkMode";
import { initialsOf } from "@utils/userClaims";
import { useBackendApi } from "@api/backend/client";
import { markdownToHtmlGitHub } from "@utils/renderMarkdown";
import { sanitizeGitHubHtml } from "@utils/sanitizeGitHubHtml";
import { saveBlob } from "@utils/saveBlob";
import { useGitHubAssetHtml } from "@features/csm-cases/api/useGitHubAssetHtml";
import { githubAssetProxyPath } from "@features/csm-cases/utils/githubAssets";
import { useResolvedInlineImageHtml } from "@features/csm-cases/api/useResolvedInlineImageHtml";
import { replaceCallRequestLinks } from "@features/csm-cases/utils/callRequestLinks";
import { replaceSnLinks, type SnLinkType } from "@features/csm-cases/utils/snLinkRegistry";
import {
  hasDisplayableContent,
  linkifyBareUrls,
  preprocessCommentBodyHtml,
} from "@features/csm-cases/utils/commentContent";
import type {
  CsmCaseComment,
  CsmCommentAuthorRole,
} from "@features/csm-cases/types/csmCases";

interface CsmCaseCommentBubbleProps {
  comment: CsmCaseComment;
  /** Opens the fullscreen image preview for an inline `<img>` in the comment body. */
  onImageClick?: (src: string, alt?: string) => void;
  /** Opens the call-request detail popup for a call-request link embedded in the comment body. */
  onCallRequestClick?: (sysId: string) => void;
  /** Opens the alert/smart-alert detail popup for an alert-reference marker embedded in the comment body. */
  onSnLinkClick?: (type: SnLinkType, id: string) => void;
  /** Drops the author avatar and prefixes the name with "Commented by "
   * instead — the avatar column eats a disproportionate share of a narrow
   * container's width (e.g. `CasePreviewContent`'s ~420px drawer); the full
   * Activities tab and the chat transcript dialog have room for it, so this
   * defaults to off rather than changing either of those. */
  compact?: boolean;
  /**
   * Persist an edit to this comment's content (`PATCH /comments/{id}`, via
   * whichever of `usePatchComment`'s callers owns this comment's aggregate).
   * Omit to disable editing outright — e.g. `CasePreviewContent`'s read-only
   * quick-look drawer never passes this. When supplied, the affordance is
   * still only shown to this comment's own author or a caller holding the
   * `admin` role (mirroring the backend's own author-or-admin rule) — this is
   * a UI convenience only, the backend's 403 is the real gate.
   */
  onEditComment?: (content: string) => Promise<unknown>;
  /**
   * Soft-delete this comment (`DELETE /comments/{id}`). Same
   * omit-to-disable/author-or-admin visibility rule as `onEditComment`.
   */
  onDeleteComment?: () => Promise<unknown>;
  /** Extra header content (e.g. a source chip), rendered right after the role
   * chip and before the "Internal note" chip / timestamp. Absent = nothing. */
  badge?: ReactNode;
  /** Extra content rendered inside the bubble after the body (e.g. delivery
   * status). Rendered only when provided. */
  footer?: ReactNode;
  /**
   * Body styling. "github-markdown" gives a Markdown body (`bodyFormat ===
   * "markdown"` only) GitHub-like spacing, headings, code and tables; any other
   * comment is unaffected. Used by the product discussion timeline only.
   * Default "default".
   */
  bodyStyle?: "default" | "github-markdown";
  /**
   * Enables GitHub-flavoured rendering (raw HTML kept, then sanitized with the
   * GitHub policy) and GitHub asset display (images fetched through the
   * backend proxy, file links as chips) for a `github-markdown` body. Product
   * discussion timeline only; case comments never pass it.
   */
  githubAssets?: { workItemId: string };
}

const IMAGE_EXTENSIONS: Record<string, string> = {
  "image/png": "png",
  "image/jpeg": "jpg",
  "image/gif": "gif",
  "image/webp": "webp",
};

/** `attachment-<first 8 chars of the uuid>` plus an extension when the type is a known image. */
function githubDownloadName(url: string, blobType: string): string {
  const uuid = url.match(/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}/)?.[0];
  const ext = IMAGE_EXTENSIONS[(blobType || "").split(";")[0].trim().toLowerCase()];
  return `attachment-${uuid ? uuid.slice(0, 8) : "file"}${ext ? `.${ext}` : ""}`;
}

const MONO = "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace";

/**
 * GitHub-like rules for a Markdown body, applied on the inner content box. They sit under `&&`
 * (the box's class twice), so they out-rank the outer body rules by specificity, not by
 * stylesheet order.
 */
function githubMarkdownBodySx(clickableImages: boolean, isDeleted: boolean): SxProps<Theme> {
  return { "&&": {
    whiteSpace: "normal",
    lineHeight: 1.5,
    ...(isDeleted ? {} : { fontStyle: "normal" }),
    "& p, & ul, & ol, & blockquote, & pre, & table, & .md-table-wrap, & dl": { mt: 0, mb: "12px", ml: 0 },
    "& p + p": { mt: 0 },
    "& :is(p, ul, ol, blockquote, pre, table, .md-table-wrap, dl):last-child": { mb: 0 },
    "& ul, & ol": { pl: "2em" },
    "& li + li": { mt: "4px" },
    "& li > ul, & li > ol": { mt: "4px", mb: 0 },
    "& li > p": { mb: 0 },
    "& br": { display: "inline", content: "normal", mt: 0 },
    "& h1, & h2, & h3, & h4, & h5, & h6": { mt: "24px", mb: "16px", fontWeight: 600, lineHeight: 1.25 },
    "& :is(h1, h2, h3, h4, h5, h6):first-child": { mt: 0 },
    "& h1": { fontSize: "2em", pb: "0.3em", borderBottom: 1, borderColor: "divider" },
    "& h2": { fontSize: "1.5em", pb: "0.3em", borderBottom: 1, borderColor: "divider" },
    "& h3": { fontSize: "1.25em" },
    "& h4": { fontSize: "1em" },
    "& h5": { fontSize: "0.875em" },
    "& h6": { fontSize: "0.85em", color: "text.secondary" },
    "& code": {
      bgcolor: "action.hover",
      px: "0.4em",
      py: "0.2em",
      borderRadius: "6px",
      fontFamily: MONO,
      fontSize: "85%",
    },
    "& pre": {
      bgcolor: "action.hover",
      p: 2,
      borderRadius: "6px",
      overflowX: "auto",
      maxWidth: "100%",
      fontFamily: MONO,
      fontSize: "85%",
      lineHeight: 1.45,
      whiteSpace: "pre",
    },
    "& pre code": { bgcolor: "transparent", p: 0, borderRadius: 0, fontSize: "100%", whiteSpace: "pre", overflowWrap: "normal" },
    "& blockquote": {
      mx: 0,
      px: "1em",
      borderLeft: "0.25em solid",
      borderColor: "divider",
      color: "text.secondary",
      fontStyle: "normal",
    },
    "& .md-table-wrap": { overflowX: "auto", maxWidth: "100%" },
    "& table": {
      borderCollapse: "collapse",
      display: "block",
      width: "max-content",
      minWidth: 0,
      maxWidth: "100%",
      overflowX: "auto",
    },
    "& .md-table-wrap table": { display: "table", maxWidth: "none", minWidth: 0 },
    "& th, & td": { border: 1, borderColor: "divider", px: "13px", py: "6px", textAlign: "left" },
    "& th": { fontWeight: 600 },
    "& tr:nth-of-type(2n)": { bgcolor: "action.hover" },
    "& img": {
      maxWidth: "100% !important",
      maxHeight: "none",
      height: "auto",
      cursor: clickableImages ? "zoom-in" : "default",
    },
    "& hr": { border: 0, height: "1px", bgcolor: "divider", my: 3 },
    "& a": { color: "primary.main" },
    "& .gh-asset-placeholder": {
      display: "inline-block",
      minHeight: "48px",
      p: 1.5,
      border: "1px dashed",
      borderColor: "divider",
      borderRadius: "6px",
      color: "text.secondary",
      bgcolor: "action.hover",
      fontSize: "0.85em",
    },
    "& .gh-asset-unavailable": { fontSize: "0.85em", color: "text.secondary" },
    "& .gh-attachment-chip": {
      display: "inline-flex",
      alignItems: "center",
      gap: "6px",
      border: 1,
      borderColor: "divider",
      borderRadius: "6px",
      px: "8px",
      py: "2px",
      font: "inherit",
      bgcolor: "background.paper",
      color: "text.primary",
      cursor: "pointer",
      textDecoration: "none",
      "&:hover": { bgcolor: "action.hover" },
    },
    "& .gh-attachment-chip-icon svg": { width: 14, height: 14 },
    "& details": { mb: "12px" },
    "& summary": { cursor: "pointer", mb: "4px" },
  } };
}

const SAFE_PROTOCOLS = ["http:", "https:"];

function isSafeHref(href: string | undefined): href is string {
  if (!href || typeof href !== "string") return false;
  try {
    const parsed = new URL(href, "https://invalid.invalid");
    return SAFE_PROTOCOLS.includes(parsed.protocol);
  } catch {
    return false;
  }
}

const ROLE_LABEL: Record<CsmCommentAuthorRole, string> = {
  customer: "Customer",
  wso2_engineer: "WSO2",
  system: "System",
  chatbot: "AI Agent",
};

const ROLE_COLOR: Record<
  CsmCommentAuthorRole,
  "default" | "primary" | "warning"
> = {
  customer: "default",
  wso2_engineer: "primary",
  system: "warning",
  chatbot: "default",
};

export default function CsmCaseCommentBubble({
  comment,
  onImageClick,
  onCallRequestClick,
  onSnLinkClick,
  compact = false,
  onEditComment,
  onDeleteComment,
  badge,
  footer,
  bodyStyle = "default",
  githubAssets,
}: CsmCaseCommentBubbleProps): JSX.Element | null {
  const theme = useTheme();
  const api = useBackendApi();
  const isDarkMode = useDarkMode();
  const contentRef = useRef<HTMLDivElement>(null);
  const githubMarkdown = bodyStyle === "github-markdown" && comment.bodyFormat === "markdown";
  const { user: currentUser } = useCurrentUser();
  const portalAccess = usePortalAccess();
  const [menuAnchor, setMenuAnchor] = useState<HTMLElement | null>(null);
  const [isEditing, setIsEditing] = useState(false);
  const [editValue, setEditValue] = useState(comment.bodyHtml);
  const [isSavingEdit, setIsSavingEdit] = useState(false);
  const [editError, setEditError] = useState<string | null>(null);
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const [isDeleting, setIsDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const isBot = comment.authorRole === "chatbot";
  // `authorRole` defaults to engineer even for customer authors (see
  // `uiCommentFromBe`), so the badge reads the backend's own resolution of the
  // author's user type instead -- no per-comment user lookup from here.
  const isTechnicalTeam = !isBot && !!comment.authorUser?.isInternal;
  const technicalTeamBadge = <TechnicalTeamBadge />;
  // A chatbot (Novera) message body is Markdown, and so is the description of
  // a record raised from a GitHub issue; those are rendered to HTML first.
  // Every other comment body is rich-text HTML and goes through the
  // code-wrapper/label-stripping pipeline the customer portal uses (plus the
  // laid-out-source whitespace clean-up), since Markdown bodies never carry
  // ServiceNow's [code] wrapper tags or the "Customer comment added" label.
  // The pipeline itself lives in `preprocessCommentBodyHtml`, shared with the
  // PDF export so the two cannot drift.
  const preprocessed = useMemo(() => preprocessCommentBodyHtml(comment), [comment]);
  const darkModeHtml = isDarkMode
    ? stripLightModeInlineStyles(preprocessed)
    : preprocessed;
  const githubBody = githubMarkdown && !!githubAssets;
  const safeHtml = useMemo(
    () =>
      githubBody
        ? sanitizeGitHubHtml(markdownToHtmlGitHub(comment.bodyHtml))
        : sanitizeRichTextHtml(darkModeHtml),
    [githubBody, comment.bodyHtml, darkModeHtml],
  );
  // GitHub bodies never carry case attachment references (`.iix`), so they skip
  // the case resolver: an empty input extracts no ids and issues no queries. The
  // hook stays unconditional.
  const { resolvedHtml: caseResolvedHtml, isLoading: isImagesLoading } =
    useResolvedInlineImageHtml(githubBody ? "" : safeHtml);
  const resolvedHtml = githubBody ? safeHtml : caseResolvedHtml;
  // All three run last, on the already-resolved/sanitized HTML — no
  // re-sanitize. `replaceCallRequestLinks`/`replaceSnLinks` must both run
  // before `linkifyBareUrls`: they swap their respective bare backing-store
  // URLs for our own `<span data-…>` markers, and `linkifyBareUrls` would
  // otherwise linkify those same bare URLs into plain external `<a>`s first.
  // The order between the two marker passes doesn't matter — they match
  // disjoint URL patterns. Their output is generated entirely by us from a
  // regex-validated hex sysid (never raw comment text passed through
  // unescaped), so running after sanitization is safe.
  const { html: assetHtml } = useGitHubAssetHtml(
    resolvedHtml,
    githubMarkdown ? githubAssets?.workItemId : undefined,
  );
  // The GitHub path skips the three string-regex transforms: its HTML comes from raw
  // GitHub HTML, and those regexes find tags with `<[^>]*>`, so a `>` kept inside an
  // attribute value (`alt="a>https://x/onerror=…"`) would be rewritten into live markup
  // after sanitizing. markdown-it's linkify already linked its bare URLs.
  const renderHtml = useMemo(
    () =>
      githubBody
        ? assetHtml
        : linkifyBareUrls(replaceSnLinks(replaceCallRequestLinks(assetHtml))),
    [assetHtml, githubBody],
  );

  const setImageA11yAttributes = useCallback(
    (root: HTMLDivElement) => {
      if (!onImageClick) return;
      root.querySelectorAll("img").forEach((image) => {
        image.setAttribute("tabindex", "0");
        image.setAttribute("role", "button");
        image.setAttribute("aria-label", "Open image preview");
      });
    },
    [onImageClick],
  );

  const setAnchorAttributes = useCallback((root: HTMLDivElement) => {
    root.querySelectorAll("a").forEach((anchor) => {
      const href = anchor.getAttribute("href") ?? "";
      if (!isSafeHref(href)) return;
      anchor.setAttribute("target", "_blank");
      anchor.setAttribute("rel", "noopener noreferrer");
    });
  }, []);

  const handleClick = useCallback(
    (e: MouseEvent) => {
      const target = e.target as HTMLElement;
      if (target.tagName === "IMG" && target instanceof HTMLImageElement) {
        const src = target.src || target.getAttribute("src");
        if (src && onImageClick) {
          e.preventDefault();
          onImageClick(src, target.alt || undefined);
        }
        return;
      }
      const downloadMarker = githubAssets
        ? target.closest?.("[data-gh-asset-download]")
        : null;
      if (downloadMarker && githubAssets) {
        const url = downloadMarker.getAttribute("data-gh-asset-download");
        if (url) {
          e.preventDefault();
          void api
            .getBlob(githubAssetProxyPath(githubAssets.workItemId, url))
            .then((blob) => saveBlob(blob, githubDownloadName(url, blob.type)))
            .catch(() => {
              window.open(url, "_blank", "noopener,noreferrer");
            });
        }
        return;
      }
      const callRequestMarker = target.closest?.("[data-call-request-sysid]");
      if (callRequestMarker && onCallRequestClick) {
        const sysId = callRequestMarker.getAttribute("data-call-request-sysid");
        if (sysId) {
          e.preventDefault();
          onCallRequestClick(sysId);
        }
        return;
      }
      const snLinkMarker = target.closest?.("[data-sn-link-type]");
      if (snLinkMarker && onSnLinkClick) {
        const type = snLinkMarker.getAttribute("data-sn-link-type");
        const id = snLinkMarker.getAttribute("data-sn-link-id");
        if ((type === "alert" || type === "smartAlert") && id) {
          e.preventDefault();
          onSnLinkClick(type, id);
        }
      }
    },
    [onImageClick, onCallRequestClick, onSnLinkClick, githubAssets, api],
  );

  const handleKeyDown = useCallback(
    (e: KeyboardEvent) => {
      const target = e.target as HTMLElement;
      if (
        target instanceof HTMLImageElement &&
        (e.key === "Enter" || e.key === " ")
      ) {
        const src = target.src || target.getAttribute("src");
        if (src && onImageClick) {
          e.preventDefault();
          onImageClick(src, target.alt || undefined);
        }
        return;
      }
      if (e.key === "Enter" || e.key === " ") {
        const callRequestMarker = target.closest?.("[data-call-request-sysid]");
        if (callRequestMarker && onCallRequestClick) {
          const sysId = callRequestMarker.getAttribute("data-call-request-sysid");
          if (sysId) {
            e.preventDefault();
            onCallRequestClick(sysId);
            return;
          }
        }
        const snLinkMarker = target.closest?.("[data-sn-link-type]");
        if (snLinkMarker && onSnLinkClick) {
          const type = snLinkMarker.getAttribute("data-sn-link-type");
          const id = snLinkMarker.getAttribute("data-sn-link-id");
          if ((type === "alert" || type === "smartAlert") && id) {
            e.preventDefault();
            onSnLinkClick(type, id);
          }
        }
      }
    },
    [onImageClick, onCallRequestClick, onSnLinkClick],
  );

  useEffect(() => {
    const el = contentRef.current;
    if (!el) return;
    setImageA11yAttributes(el);
    setAnchorAttributes(el);
    el.addEventListener("click", handleClick);
    el.addEventListener("keydown", handleKeyDown);
    return () => {
      el.removeEventListener("click", handleClick);
      el.removeEventListener("keydown", handleKeyDown);
    };
  }, [
    handleClick,
    handleKeyDown,
    setImageA11yAttributes,
    setAnchorAttributes,
    renderHtml,
  ]);

  const isSystem = comment.authorRole === "system";

  // Author-or-(admin/comment_updater) check — UI convenience only, the
  // backend re-enforces the exact same rule on PATCH/DELETE and is the real
  // gate (entity-service's own author-or-admin check, unaffected by the
  // comment_updater role — see canUpdateDeleteAnyComment's own doc comment).
  // Case-insensitive to match how the backend compares the author email. A
  // synthetic (client-fabricated) or system entry never has a real backend
  // comment id behind it, so neither can ever be edited/deleted regardless
  // of role.
  const isAuthor =
    !!comment.authorEmail &&
    !!currentUser?.email &&
    comment.authorEmail.toLowerCase() === currentUser.email.toLowerCase();
  const canModify =
    !comment.synthetic &&
    !isSystem &&
    (isAuthor || portalAccess.canUpdateDeleteAnyComment);
  const showEditAffordance =
    canModify && !!onEditComment && !comment.isDeleted;
  const showDeleteAffordance =
    canModify && !!onDeleteComment && !comment.isDeleted;
  const showMenu = showEditAffordance || showDeleteAffordance;

  const openEdit = (): void => {
    setMenuAnchor(null);
    setEditValue(comment.bodyHtml);
    setEditError(null);
    setIsEditing(true);
  };
  const cancelEdit = (): void => {
    setIsEditing(false);
    setEditValue(comment.bodyHtml);
    setEditError(null);
  };
  // An edit that leaves nothing to show: the backend refuses only an empty
  // string, but a cleared rich editor sends `<p><br></p>`, which would save a
  // blank comment. An inline image counts as content, as it does on display.
  const editIsEmpty = !hasVisibleContent(editValue);
  const saveEdit = async (): Promise<void> => {
    if (!onEditComment || editIsEmpty) return;
    setIsSavingEdit(true);
    setEditError(null);
    try {
      await onEditComment(editValue);
      setIsEditing(false);
    } catch (e) {
      setEditError(e instanceof Error ? e.message : "Failed to save the edit.");
    } finally {
      setIsSavingEdit(false);
    }
  };
  const confirmDelete = async (): Promise<void> => {
    if (!onDeleteComment) return;
    setIsDeleting(true);
    setDeleteError(null);
    try {
      await onDeleteComment();
      setDeleteConfirmOpen(false);
    } catch (e) {
      // Left open on failure so the engineer can retry, with an inline error
      // (same pattern as saveEdit above) — the callers (CsmCaseDetailPage,
      // CsmChangeRequestDetailPage, CsmIncidentDetailPage) pass
      // deleteComment.mutateAsync directly with no error handling of their
      // own, so this dialog has to surface the failure itself.
      setDeleteError(e instanceof Error ? e.message : "Failed to delete the comment.");
    } finally {
      setIsDeleting(false);
    }
  };

  if (!hasDisplayableContent(comment)) {
    return null;
  }

  if (isSystem) {
    return (
      <Box
        id={comment.id}
        sx={{
          display: "flex",
          alignItems: "center",
          gap: 1,
          py: 0.5,
          px: 1,
          color: "text.secondary",
          scrollMarginTop: 96,
        }}
      >
        <SemanticChip role="warning" label="System" />
        {isImagesLoading ? (
          <Skeleton variant="text" width="40%" sx={{ flex: 1 }} />
        ) : (
          <Box
            ref={contentRef}
            sx={{
              flex: 1,
              minWidth: 0,
              // A system entry is backend HTML too, so it needs the same width
              // containment as a regular comment body — see the full note on the
              // rich-text host below for why `min-width: 0` alone doesn't hold.
              maxWidth: "100%",
              contain: "inline-size",
              overflowX: "auto",
              overflowWrap: "anywhere",
              wordBreak: "break-word",
              "& p": { m: 0 },
              "& a": { color: "primary.main" },
              ...{ "& *": { fontSize: "0.875rem" } },
            }}
            dangerouslySetInnerHTML={{ __html: renderHtml }}
          />
        )}
        <Typography variant="caption" color="text.secondary">
          <RelativeTime iso={comment.createdAt} href={`#${comment.id}`} />
        </Typography>
      </Box>
    );
  }

  const isInternal = !!comment.internal;

  // The author avatar carries the brand orange for WSO2 engineers; its initials
  // must stay legible on that fill (white-on-orange ~2.4:1 fails AA). Pick the
  // text colour by the fill's luminance, and use a dark-enough grey for
  // customers (grey.500 also fails with either text colour).
  const avatarBg =
    isTechnicalTeam
      ? theme.palette.primary.main
      : theme.palette.grey[700];
  const avatarFg = pickAccessibleText(avatarBg);

  return (
    <Box
      id={comment.id}
      sx={{ display: "flex", gap: 1.5, alignItems: "flex-start", scrollMarginTop: 96 }}
    >
      {!compact && (
        <Badge
          overlap="circular"
          anchorOrigin={{ vertical: "bottom", horizontal: "right" }}
          invisible={!isTechnicalTeam}
          badgeContent={isTechnicalTeam ? technicalTeamBadge : undefined}
        >
          <Avatar
            sx={{
              bgcolor: avatarBg,
              color: avatarFg,
              width: 32,
              height: 32,
              fontSize: "0.85rem",
            }}
          >
            {isBot ? <Bot size={16} /> : initialsOf(comment.authorName)}
          </Avatar>
        </Badge>
      )}
      <Paper
        variant="outlined"
        sx={{
          p: 1.5,
          flex: 1,
          minWidth: 0,
          display: "flex",
          flexDirection: "column",
          gap: 0.75,
          // The default outlined-Paper divider is near-invisible against the
          // page background in some theme presets; an elevated surface +
          // stronger border keeps entries visually distinct in both themes.
          bgcolor: "background.paper",
          borderColor: "action.disabled",
          // Internal work notes get a distinct amber tint + left accent bar,
          // never the brand/primary colour used pervasively elsewhere (WSO2
          // engineer avatars, buttons) — that would read as "just another
          // WSO2-authored entry" rather than "this never reaches the
          // customer". `warning.50`/`warning.main` are the same tokens
          // FEEDBACK_PALETTE already uses for its warning banner in both
          // light and dark theme, so this reads correctly in both without a
          // new colour token.
          ...(isInternal && {
            bgcolor: "warning.50",
            borderColor: "warning.main",
            borderLeftWidth: "4px",
            borderLeftColor: "warning.main",
          }),
        }}
      >
        <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
          <Typography variant="subtitle2" sx={{ fontWeight: 600 }}>
            {compact && "Commented by "}
            <UserRefLink
              name={comment.authorName}
              email={comment.authorUser?.email || comment.authorEmail}
              userId={comment.authorUser?.id}
            />
          </Typography>
          {compact && isTechnicalTeam && technicalTeamBadge}
          {!comment.synthetic && comment.authorRole !== "wso2_engineer" && (
            <Chip
              size="small"
              label={ROLE_LABEL[comment.authorRole]}
              color={ROLE_COLOR[comment.authorRole]}
              variant="outlined"
            />
          )}
          {badge}
          {/* Filled + amber (not the neutral "default" role) so the marker
              still reads as "internal only" on its own, independent of the
              tinted background — e.g. if the bubble is copied out of
              context, or scanned quickly in a long trail. Paired with the
              left accent bar and background tint above for a persistent,
              always-visible signal rather than a hover-only affordance. */}
          {isInternal && (
            <Chip
              size="small"
              color="warning"
              variant="filled"
              icon={<Lock size={12} />}
              label="Internal note"
            />
          )}
          <Typography variant="caption" color="text.secondary">
            <RelativeTime iso={comment.createdAt} href={`#${comment.id}`} />
          </Typography>
          {comment.isEdited && !comment.isDeleted && (
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ fontStyle: "italic" }}
              title={
                comment.lastEditedOn
                  ? `Last edited ${comment.lastEditedOn}`
                  : undefined
              }
            >
              (edited)
            </Typography>
          )}
          {comment.isDeleted && (
            <Chip size="small" variant="outlined" label="Deleted" />
          )}
          {showMenu && !isEditing && (
            <>
              <Box sx={{ flexGrow: 1 }} />
              <Tooltip title="Comment actions">
                <IconButton
                  size="small"
                  aria-label="Comment actions"
                  aria-haspopup="menu"
                  onClick={(e) => setMenuAnchor(e.currentTarget)}
                >
                  <MoreVertical size={16} />
                </IconButton>
              </Tooltip>
              <Menu
                anchorEl={menuAnchor}
                open={!!menuAnchor}
                onClose={() => setMenuAnchor(null)}
                anchorOrigin={{ vertical: "bottom", horizontal: "right" }}
                transformOrigin={{ vertical: "top", horizontal: "right" }}
              >
                {showEditAffordance && (
                  <MenuItem onClick={openEdit}>
                    <Pencil size={14} style={{ marginRight: 8 }} />
                    Edit
                  </MenuItem>
                )}
                {showDeleteAffordance && (
                  <MenuItem
                    onClick={() => {
                      setMenuAnchor(null);
                      setDeleteError(null);
                      setDeleteConfirmOpen(true);
                    }}
                  >
                    <Trash2 size={14} style={{ marginRight: 8 }} />
                    Delete
                  </MenuItem>
                )}
              </Menu>
            </>
          )}
        </Box>
        {isEditing ? (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            <EditorWithSourceToggle
              value={editValue}
              onChange={setEditValue}
              disabled={isSavingEdit}
              minHeight={96}
              maxHeight={260}
              toolbarVariant="full"
            />
            {editError && (
              <Typography variant="caption" color="error">
                {editError}
              </Typography>
            )}
            <Box sx={{ display: "flex", justifyContent: "flex-end", gap: 1 }}>
              <Button size="small" color="inherit" onClick={cancelEdit} disabled={isSavingEdit}>
                Cancel
              </Button>
              <Button
                size="small"
                variant="contained"
                onClick={() => {
                  void saveEdit();
                }}
                disabled={isSavingEdit || editIsEmpty}
              >
                {isSavingEdit ? "Saving…" : "Save"}
              </Button>
            </Box>
          </Box>
        ) : (
        <Box
          sx={{
            minWidth: 0,
            maxWidth: "100%",
            // A soft-deleted comment reads as muted/italic — distinct from a
            // normal bubble — while still rendering whatever `content` the
            // backend actually returned for this caller (the real text for an
            // admin, the literal "[deleted]" for anyone else who can still
            // see the row at all): no client-side branching on the text.
            ...(comment.isDeleted && {
              fontStyle: "italic",
              color: "text.secondary",
            }),
            // Newly generated comments no longer carry a per-run
            // `white-space: pre-wrap` inline style (digiops-cs#2933) — this
            // container declares it once instead, so multi-space runs and
            // leading/trailing spaces the user typed still aren't collapsed.
            // Older comments still carry their own inline style and are
            // unaffected either way.
            whiteSpace: githubMarkdown ? "normal" : "pre-wrap",
            // Backend HTML can put an explicit pixel width on *any* element — a
            // Word/Excel paste arrives as `<div style="width:2400px">`, and a
            // `<pre>`/`<p>` can carry one just as easily — so the per-tag rules
            // below can never cover every case.
            //
            // `contain: inline-size` is what actually stops it: it makes this
            // box's own width independent of its contents, so an over-wide child
            // can no longer inflate the *intrinsic* min-content width that
            // otherwise propagates up the whole chain (bubble → feed → tab →
            // page root → AppShell.Main) and drags the page off-screen, cutting
            // off the header actions, the Overview grid's last column, and the
            // timeline toolbar. `min-width: 0` / `overflow` alone do NOT do this:
            // they zero a *flex item's* automatic minimum size, not the
            // min-content contribution travelling up through block ancestors —
            // verified empirically against this exact layout chain, where the
            // page still blew out to 3080px with overflow set but no containment.
            //
            // `overflowX` then makes that over-wide content reachable by
            // scrolling inside the comment, rather than being clipped away.
            contain: "inline-size",
            overflowX: "auto",
            overflowWrap: "anywhere",
            wordBreak: "break-word",
            "& p": { m: 0 },
            "& p + p": { mt: 0.75 },
            "& ul, & ol": { ml: 3, my: 0.5 },
            // The editor's wrapper item around a nested list has no marker of its own
            // (older comments carry only the class, newer ones also an inline style).
            "& li.editor-list-item-nested": { listStyleType: "none" },
            "& code": {
              bgcolor: "background.default",
              px: 0.5,
              borderRadius: 0.5,
              fontFamily: "monospace",
              fontSize: "0.85em",
              overflowWrap: "anywhere",
            },
            // `maxWidth` matters as much as `overflowX` here: a `<pre>` carrying
            // an explicit `width` would otherwise just *be* that wide, and
            // `overflow-x` would have nothing to scroll.
            "& pre": {
              bgcolor: "background.default",
              p: 1,
              borderRadius: 1,
              overflowX: "auto",
              maxWidth: "100%",
              fontFamily: "monospace",
              fontSize: "0.85em",
            },
            "& a": { color: "primary.main" },
            // Same thumbnail size as the customer portal; a click opens the full image.
            // The editor exports each image with an inline `max-width: 100%`, which
            // beats a stylesheet rule, so the cap has to be `!important`.
            "& img": {
              maxWidth: "min(100%, 360px) !important",
              maxHeight: 240,
              width: "auto",
              height: "auto",
              objectFit: "contain",
              borderRadius: 1,
              cursor: onImageClick ? "zoom-in" : "default",
            },
            "& br": { display: "block", content: '""', mt: 0.5 },
            "& blockquote": {
              borderLeft: 3,
              borderColor: "divider",
              pl: 1.5,
              ml: 0,
              my: 0.75,
              color: "text.secondary",
              fontStyle: "italic",
            },
            "& h1, & h2, & h3": { mt: 1, mb: 0.5 },
            // Novera answers arrive as Markdown tables; the markdown-it renderer
            // wraps each in `.md-table-wrap`, which scrolls horizontally while
            // the table keeps its native display (preserving a11y table roles).
            "& .md-table-wrap": { overflowX: "auto", maxWidth: "100%", my: 0.75 },
            // Raw (non-markdown) `<table>` elements from backend HTML aren't
            // wrapped in `.md-table-wrap`, so give the table itself the same
            // horizontal-scroll behavior directly.
            "& table": {
              display: "block",
              overflowX: "auto",
              maxWidth: "100%",
              width: "max-content",
              minWidth: "100%",
              borderCollapse: "collapse",
            },
            "& th, & td": {
              border: 1,
              borderColor: "divider",
              px: 1,
              py: 0.5,
              textAlign: "left",
            },
            "& th": { bgcolor: "action.hover", fontWeight: 600 },
          }}
        >
          {comment.isDeleted && (
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ fontStyle: "italic", display: "block", mb: 0.5 }}
            >
              This comment was deleted.
            </Typography>
          )}
          {isImagesLoading ? (
            <Skeleton variant="rounded" width="100%" height={120} />
          ) : (
            <Box
              ref={contentRef}
              className={githubMarkdown ? "github-markdown-body" : undefined}
              sx={githubMarkdown ? githubMarkdownBodySx(!!onImageClick, !!comment.isDeleted) : undefined}
              dangerouslySetInnerHTML={{ __html: renderHtml }}
            />
          )}
        </Box>
        )}
        {footer}
      </Paper>
      {showDeleteAffordance && (
        <Dialog
          open={deleteConfirmOpen}
          onClose={() => {
            if (!isDeleting) setDeleteConfirmOpen(false);
          }}
          maxWidth="xs"
          fullWidth
        >
          <DialogTitle>Delete comment?</DialogTitle>
          <DialogContent>
            <Typography variant="body2">
              This removes the comment from view for everyone except an
              admin, who still sees the original text. This can&apos;t be
              undone from here.
            </Typography>
            {deleteError && (
              <Typography variant="caption" color="error" sx={{ display: "block", mt: 1 }}>
                {deleteError}
              </Typography>
            )}
          </DialogContent>
          <DialogActions>
            <Button
              color="inherit"
              onClick={() => setDeleteConfirmOpen(false)}
              disabled={isDeleting}
            >
              Cancel
            </Button>
            <Button
              variant="contained"
              color="error"
              onClick={() => {
                void confirmDelete();
              }}
              disabled={isDeleting}
            >
              {isDeleting ? "Deleting…" : "Delete"}
            </Button>
          </DialogActions>
        </Dialog>
      )}
    </Box>
  );
}
