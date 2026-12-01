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


import { Alert, Box, Button, Card, Chip, Link, Skeleton, Typography } from "@wso2/oxygen-ui";
import { Activity, ArrowDown, ArrowUp } from "@wso2/oxygen-ui-icons-react";
import { useState, type JSX, type ReactNode } from "react";
import type { UseQueryResult } from "@tanstack/react-query";
import RefreshButton from "@components/RefreshButton";
import RelativeTime from "@components/RelativeTime";
import { useGetUserById } from "@features/csm-users/api/useGetUserById";
import { useResolvedUserId } from "@features/csm-users/api/useResolvedUserId";
import ImageFullscreenModal from "@features/csm-cases/components/ImageFullscreenModal";
import CsmCaseCommentBubble from "@features/csm-cases/components/CsmCaseCommentBubble";
import type {
  ProductDiscussionComment,
  ProductDiscussionContent,
  ProductDiscussionDetail,
  ProductDiscussionStatusEvent,
} from "@features/csm-cases/types/productWorkItems";
import { creatorOf, gitIssueUrl, hasText } from "@features/csm-cases/utils/productDiscussionInfo";
import {
  buildDiscussionTimeline,
  descriptionToCaseComment,
  discussionCommentToCaseComment,
} from "@features/csm-cases/utils/productDiscussionTimeline";
import { formatBackendTimestampForDisplay } from "@utils/dateTime";
import { contentErrorKind } from "@features/csm-cases/api/useProductWorkItemContent";
import {
  productHistorySourceLabel,
  productHistoryStatusLabel,
} from "@features/csm-cases/utils/productWorkItems";

/** The resolved display name of a portal author given as an email, else `raw`. */
function useResolvedPersonName(raw: string | null | undefined): string | null {
  const email = typeof raw === "string" && raw.includes("@") ? raw : undefined;
  const userId = useResolvedUserId(email);
  const { data: user } = useGetUserById(userId);
  const name = user?.name?.trim();
  if (email && name) return name;
  return raw ?? null;
}

/**
 * Name shown for a discussion comment's author: the GitHub login for a GitHub
 * comment; for a portal comment whose author is an email, that user's full
 * name when it can be resolved, else the author as stored.
 */
// eslint-disable-next-line react-refresh/only-export-components -- hook/helper colocated with the timeline components it serves (fast-refresh DX only)
export function useDiscussionAuthorName(c: ProductDiscussionComment): string {
  const isGitHub = c.origin === "GITHUB";
  const resolved = useResolvedPersonName(isGitHub ? undefined : c.author);
  if (isGitHub) return c.authorLogin ?? c.author;
  return resolved ?? c.author;
}

/** The slice of the content query the timeline needs. */
export type DiscussionContentQuery = Pick<
  UseQueryResult<ProductDiscussionContent, Error>,
  "data" | "isPending" | "isError" | "isFetching" | "refetch"
> &
  Partial<Pick<UseQueryResult<ProductDiscussionContent, Error>, "error">>;

const LINK_STATE_WORDS: Record<string, string> = {
  INACCESSIBLE: "inaccessible",
  TRANSFERRED: "transferred",
  DELETED: "deleted",
};

/** The content is not requested for a link that is not ACTIVE. */
function isDeadLink(item: ProductDiscussionDetail): boolean {
  return item.linkState !== "ACTIVE";
}

/** Entries in the timeline: comments (`comments` as composed by `useDiscussionComments`), status changes and the description (when it has text). */
// eslint-disable-next-line react-refresh/only-export-components -- hook/helper colocated with the timeline components it serves (fast-refresh DX only)
export function discussionTimelineCount(
  item: ProductDiscussionDetail,
  content: ProductDiscussionContent | undefined,
  comments: ProductDiscussionComment[],
): number {
  return comments.length + (item.statusHistory?.length ?? 0) + (hasText(content?.description) ? 1 : 0);
}

/** Notices about the GitHub content in the conversation area: it could not be loaded, it is an
 * older copy, or only the newest comments are shown. */
function DiscussionContentNotices({
  item,
  content,
}: {
  item: ProductDiscussionDetail;
  content: DiscussionContentQuery;
}): JSX.Element | null {
  const data = content.data;
  const issueUrl = gitIssueUrl(item.github);
  const issueLink = (label: string): JSX.Element | null =>
    issueUrl ? (
      <Link href={issueUrl} target="_blank" rel="noopener noreferrer" variant="inherit">
        {label}
      </Link>
    ) : null;
  const fetchedAt = data?.stale
    ? formatBackendTimestampForDisplay(data.fetchedOn, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
    : null;
  const dead = isDeadLink(item);
  const kind = dead ? "link_not_active" : content.isError ? contentErrorKind(content.error) : null;
  if (!kind && !data?.stale && !data?.conversationTruncated) return null;
  const openOnGitHub = issueUrl ? (
    <Button
      color="inherit"
      size="small"
      component="a"
      href={issueUrl}
      target="_blank"
      rel="noopener noreferrer"
      sx={{ textTransform: "none" }}
    >
      Open on GitHub
    </Button>
  ) : undefined;
  return (
    <>
      {kind === "unavailable" && (
        <Alert
          severity="warning"
          action={
            <Box sx={{ display: "flex", gap: 1, alignItems: "center" }}>
              <Button
                color="inherit"
                size="small"
                disabled={content.isFetching}
                onClick={() => void content.refetch()}
                sx={{ textTransform: "none" }}
              >
                Retry
              </Button>
              {openOnGitHub}
            </Box>
          }
        >
          GitHub content could not be loaded.
        </Alert>
      )}
      {kind === "link_not_active" && (
        <Alert severity="info" action={openOnGitHub}>
          {`This discussion's GitHub issue is no longer reachable (${LINK_STATE_WORDS[item.linkState] ?? "inaccessible"}). Its description and comments cannot be shown.`}
        </Alert>
      )}
      {kind === "not_found" && (
        <Alert severity="warning" action={openOnGitHub}>
          The issue was not found on GitHub.
        </Alert>
      )}
      {data?.stale && (
        <Typography variant="caption" color="text.secondary">
          {`Showing content from ${fetchedAt ?? "an earlier time"} — GitHub could not be reached.`}
        </Typography>
      )}
      {data?.conversationTruncated && (
        <Typography variant="caption" color="text.secondary">
          {`Showing the latest ${data.conversation.length} of ${data.conversationTotal} comments. `}
          {issueLink("View all on GitHub.")}
        </Typography>
      )}
    </>
  );
}

/** The issue description as a timeline entry, rendered as sanitized Markdown in a comment bubble. */
function DiscussionDescriptionEntry({
  item,
  description,
  issueInfo,
  onImageClick,
}: {
  item: ProductDiscussionDetail;
  description: string | null | undefined;
  issueInfo: ProductDiscussionContent["issueInfo"] | undefined;
  onImageClick: (src: string, alt?: string) => void;
}): JSX.Element | null {
  const resolved = useResolvedPersonName(creatorOf({ openedByEmail: item.openedByEmail, issueInfo }));
  const comment = descriptionToCaseComment(item, description, resolved ?? "Discussion description");
  if (!comment) return null;
  return (
    <CsmCaseCommentBubble
      comment={comment}
      badge={<Chip size="small" variant="outlined" label="Discussion description" />}
      bodyStyle="github-markdown"
      githubAssets={{ workItemId: item.id }}
      onImageClick={onImageClick}
    />
  );
}

function DiscussionCommentEntry({
  comment,
  workItemId,
  footer,
  onImageClick,
}: {
  comment: ProductDiscussionComment;
  workItemId: string;
  footer?: ReactNode;
  onImageClick: (src: string, alt?: string) => void;
}): JSX.Element {
  const authorName = useDiscussionAuthorName(comment);
  return (
    <CsmCaseCommentBubble
      comment={discussionCommentToCaseComment(comment, { workItemId, authorName })}
      badge={
        comment.origin === "GITHUB" ? <Chip size="small" variant="outlined" label="GitHub" /> : undefined
      }
      footer={footer}
      bodyStyle="github-markdown"
      githubAssets={{ workItemId }}
      onImageClick={onImageClick}
    />
  );
}

function DiscussionStatusRow({ event }: { event: ProductDiscussionStatusEvent }): JSX.Element {
  const to = productHistoryStatusLabel(event.toStatus);
  const status = event.fromStatus
    ? `Status: ${productHistoryStatusLabel(event.fromStatus)} → ${to}`
    : `Status: ${to}`;
  return (
    <Box
      data-testid="discussion-status-row"
      sx={{ display: "flex", alignItems: "center", gap: 1, py: 0.5, px: 1, color: "text.secondary" }}
    >
      <Activity size={14} aria-hidden />
      <Typography variant="caption" color="text.secondary">
        {status}
        {` · ${productHistorySourceLabel(event.source)}`}
        {hasText(event.actor) ? ` · ${event.actor}` : ""}
      </Typography>
      <Typography variant="caption" color="text.secondary">
        <RelativeTime iso={event.occurredOn} />
      </Typography>
    </Box>
  );
}

interface ProductDiscussionTimelineCardProps {
  item: ProductDiscussionDetail;
  /** The GitHub content query: description and delivered comments come from it. */
  content: DiscussionContentQuery;
  /** The comments to show, from `useDiscussionComments(item, content.data)`. */
  comments: ProductDiscussionComment[];
  isFetching: boolean;
  onRefresh: () => void;
  /** Extra content under a comment (the page passes delivery chips / Retry for portal comments). */
  commentFooter?: (comment: ProductDiscussionComment) => ReactNode;
  /** Show only the newest N entries (the entry count in the header stays the total). Default: all. */
  limit?: number;
}

/** The discussion's conversation and status changes as one Activity-style timeline. */
export function ProductDiscussionTimelineCard({
  item,
  content,
  comments,
  isFetching,
  onRefresh,
  commentFooter,
  limit,
}: ProductDiscussionTimelineCardProps): JSX.Element {
  const [newestFirst, setNewestFirst] = useState(true);
  const [fullscreenImageSrc, setFullscreenImageSrc] = useState<string | null>(null);
  const [fullscreenImageAlt, setFullscreenImageAlt] = useState<string | undefined>(undefined);
  const openImage = (src: string, alt?: string): void => {
    setFullscreenImageSrc(src);
    setFullscreenImageAlt(alt);
  };
  const description = content.data?.description;
  const count = discussionTimelineCount(item, content.data, comments);
  const descriptionOption = hasText(description) ? { descriptionAt: item.createdOn ?? null } : undefined;
  const entries =
    limit === undefined
      ? buildDiscussionTimeline(
          comments,
          item.statusHistory,
          newestFirst ? "newest" : "oldest",
          descriptionOption,
        )
      : (() => {
          // The newest N, shown in the chosen order.
          const newest = buildDiscussionTimeline(
            comments,
            item.statusHistory,
            "newest",
            descriptionOption,
          ).slice(0, Math.max(0, limit));
          return newestFirst ? newest : newest.reverse();
        })();

  return (
    <Card sx={{ p: 2.5, display: "flex", flexDirection: "column", gap: 2 }}>
      <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
        <Typography variant="subtitle2">Activity timeline</Typography>
        <Chip size="small" variant="outlined" label={`${count} entries`} />
        <Box sx={{ flexGrow: 1 }} />
        <Chip
          size="small"
          variant="outlined"
          icon={newestFirst ? <ArrowDown size={14} /> : <ArrowUp size={14} />}
          label={newestFirst ? "Newest first" : "Oldest first"}
          onClick={() => setNewestFirst((v) => !v)}
          aria-label={`Sort: ${newestFirst ? "newest first" : "oldest first"} (click to reverse)`}
        />
        <RefreshButton onRefresh={onRefresh} isFetching={isFetching} label="Refresh activity timeline" />
      </Box>
      <DiscussionContentNotices item={item} content={content} />
      {content.isPending && !isDeadLink(item) && (
        <Box aria-busy="true" data-testid="discussion-content-loading" sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
          <Skeleton variant="rounded" height={72} />
          <Skeleton variant="rounded" height={48} />
        </Box>
      )}
      {count === 0 ? ((content.isPending && !isDeadLink(item)) || content.isError || isDeadLink(item) ? null : (
        <Typography variant="body2" color="text.secondary">
          No comments yet.
        </Typography>
      )) : (
        <Box sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
          {entries.map((e) =>
            e.kind === "description" ? (
              <DiscussionDescriptionEntry
                key="description"
                item={item}
                description={description}
                issueInfo={content.data?.issueInfo}
                onImageClick={openImage}
              />
            ) : e.kind === "comment" ? (
              <DiscussionCommentEntry
                key={`c-${e.comment.id}`}
                comment={e.comment}
                workItemId={item.id}
                footer={commentFooter?.(e.comment)}
                onImageClick={openImage}
              />
            ) : (
              <DiscussionStatusRow key={`s-${e.event.id}`} event={e.event} />
            ),
          )}
        </Box>
      )}
      <ImageFullscreenModal
        open={!!fullscreenImageSrc}
        imageSrc={fullscreenImageSrc}
        imageAlt={fullscreenImageAlt}
        onClose={() => {
          setFullscreenImageSrc(null);
          setFullscreenImageAlt(undefined);
        }}
      />
    </Card>
  );
}
