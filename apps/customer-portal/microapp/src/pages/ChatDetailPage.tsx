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

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  alpha,
  Backdrop,
  Box,
  Button,
  CircularProgress,
  colors,
  Grid,
  Skeleton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { FileText } from "@wso2/oxygen-ui-icons-react";
import { StatusChip } from "@components/features/support";
import { InfoField, OverlineSlot, StickyCommentBar } from "@components/features/detail";
import {
  ConversationFeedback,
  MessageBubble,
  MessageBubbleSkeleton,
  type ChatMessage,
} from "@components/features/chat";
import { useLayout } from "@context/layout";
import { useProject } from "@context/project";
import { useNotify } from "@context/snackbar";
import { SectionCard } from "@components/shared";
import { useNavigate, useParams } from "react-router-dom";
import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { chats, ChatHistoryTooLongError } from "@src/services/chats";
import { cases } from "@src/services/cases";
import { projects } from "@src/services/projects";
import { useDateTime } from "../utils/useDateTime";
import { isConversationResumable } from "@utils/conversations";
import { chatHistoryText } from "@utils/chatHistory";
import { envProductsOf } from "@utils/products";
import type { CaseClassificationRequestDto } from "@src/types";
import type { ChatComment } from "@src/types/chat.model";

export default function ChatDetailPage() {
  const layout = useLayout();
  const notify = useNotify();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { projectId, projectTypeId } = useProject();
  const [messages, setMessages] = useState<(ChatMessage & { id: string })[]>([]);
  const [comment, setComment] = useState("");

  const { format } = useDateTime();
  const { id } = useParams();
  const { data, isSuccess: isChatLoaded, isError: isChatError, isFetching: isChatFetching } = useQuery(chats.get(id!));
  const {
    data: comments,
    isLoading: isCommentsLoading,
    isSuccess: isCommentsLoaded,
    isError: isCommentsError,
    error: commentsError,
    isFetching: isCommentsFetching,
  } = useQuery(chats.comments(id!));

  // As the webapp: only an open or active chat is resumed (messages and Create Case);
  // any other state, and a chat still loading, is view-only.
  const isReadOnly = !isConversationResumable(data?.statusLabel);

  const mutation = useMutation({
    mutationFn: (body: { message: string; envProducts: Record<string, string[]> }) => {
      if (!projectId) {
        return Promise.reject(new Error("Project ID is not available"));
      }
      if (!id) {
        return Promise.reject(new Error("Conversation ID is not available"));
      }
      return chats.send(projectId, id).mutationFn!(body, { client: queryClient, meta: undefined });
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: chats.comments(id!).queryKey });
      // A reply can resolve the chat, so its state is read again too.
      queryClient.invalidateQueries({ queryKey: chats.get(id!).queryKey });
      setComment("");
    },
    onError: () => notify.error("Failed to send message. Please try again."),
  });

  const handleSend = () => {
    const trimmed = comment.trim();
    if (!trimmed || !projectId || !id || isReadOnly) return;
    mutation.mutate({ message: trimmed, envProducts: {} });
  };

  const bottomRef = useRef<HTMLDivElement>(null);

  const toChatMessages = (list: ChatComment[] | undefined): (ChatMessage & { id: string })[] =>
    list?.map((comment) => ({
      id: comment.id,
      author: comment.isBot ? "assistant" : "you",
      blocks: [{ type: "text", value: comment.content }],
      timestamp: format(comment.createdOn),
    })) || [];

  useEffect(() => {
    setMessages(toChatMessages(comments));

    bottomRef.current?.scrollIntoView({ behavior: "smooth" });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [comments, format]);

  // Create Case, as on the webapp's resumed chat: the conversation so far is
  // classified, then the create form opens with it (the microapp's new chat does the same).
  const [isAwaitingCreateCase, setIsAwaitingCreateCase] = useState(false);
  const { data: deployments = [], isLoading: deploymentsLoading } = useQuery({
    ...projects.deployments(projectId!),
    enabled: !!projectId && !isReadOnly,
  });
  const productQueries = useQueries({
    queries: deployments.map((deployment) => ({
      ...projects.products(deployment.id),
      enabled: !!deployment.id && !isReadOnly,
    })),
  });
  const productsLoading = productQueries.some((query) => query.isLoading);

  // The whole conversation is loaded, not being refetched, and no message is being
  // sent, and the chat's state was read successfully, is settled and is still
  // resumable (a reply can resolve it): only then is the history complete enough to classify.
  const isHistoryReady =
    isCommentsLoaded && !isCommentsFetching && !mutation.isPending && isChatLoaded && !isChatFetching && !isReadOnly;

  // The history is taken once, when classification starts, and the same snapshot
  // goes to the form, so a message arriving meanwhile cannot make them differ.
  // The result, and the end of the wait, are handled by the callbacks given to
  // mutate(): they belong to this run, so a run that the page left or stopped (reset)
  // neither opens the form nor ends a newer preparation's wait.
  const classify = useMutation({
    mutationFn: (body: Omit<CaseClassificationRequestDto, "region" | "tier">) =>
      cases.classify.mutationFn!(body, { client: queryClient, meta: undefined }),
  });

  // Stops a Create Case preparation: the wait ends and a classification in flight is discarded.
  const stopCreateCase = () => {
    setIsAwaitingCreateCase(false);
    classify.reset();
  };

  // A preparation belongs to the chat it was started on: another chat drops it.
  useEffect(() => {
    stopCreateCase();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  // A preparation stops, rather than staying on the loading backdrop, if the history
  // or the chat's state cannot be read again, or the chat stops being resumable.
  useEffect(() => {
    if (!isAwaitingCreateCase && !classify.isPending) return;
    if ((isCommentsError && !isCommentsFetching) || (isChatError && !isChatFetching)) {
      stopCreateCase();
      notify.error("Failed to load the conversation. Please try again.");
    } else if (isReadOnly && !isChatFetching) {
      stopCreateCase();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    isAwaitingCreateCase,
    classify.isPending,
    isCommentsError,
    isCommentsFetching,
    isChatError,
    isChatFetching,
    isReadOnly,
  ]);

  useEffect(() => {
    if (!isAwaitingCreateCase || !isHistoryReady || deploymentsLoading || productsLoading || classify.isPending) return;
    const history = toChatMessages(comments);
    classify.mutate(
      {
        projectTypeId,
        chatHistory: chatHistoryText(history),
        envProducts: envProductsOf(
          deployments,
          productQueries.map((query) => query.data),
        ),
      },
      {
        // As the webapp: the form gets the chat's id, so the case is linked to it
        // and the backend marks the chat converted.
        onSuccess: (response) =>
          navigate("/create", { state: { messages: history, classifications: response, conversationId: id } }),
        onError: () => notify.error("Failed to prepare the case. Please try again."),
        onSettled: () => setIsAwaitingCreateCase(false),
      },
    );
    // Runs when one of the readiness values changes; classify.isPending guards a second start.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isAwaitingCreateCase, isHistoryReady, deploymentsLoading, productsLoading]);

  const isCreateCaseLoading = isAwaitingCreateCase || classify.isPending;

  const ref = useRef<HTMLSpanElement>(null);
  const [overlineSlotVariant, setOverlineSlotVariant] = useState<"normal" | "shrunk">("normal");

  useEffect(() => {
    const element = ref.current;
    if (!element) return;

    const observer = new IntersectionObserver(
      ([entry]) => {
        const next = entry.isIntersecting ? "normal" : "shrunk";
        setOverlineSlotVariant(next);
      },
      {
        root: null,
        rootMargin: "-80px 0px 0px 0px",
        threshold: 1.0,
      },
    );

    observer.observe(element);

    return () => observer.unobserve(element);
  }, []);

  const { setTitleOverride } = layout;

  useLayoutEffect(() => {
    setTitleOverride(
      <OverlineSlot variant={overlineSlotVariant} type="chat" id={data?.number} title={data?.description} />,
    );

    return () => {
      setTitleOverride(undefined);
    };
  }, [data, overlineSlotVariant, setTitleOverride]);

  return (
    <>
      <Stack gap={2} mb={isReadOnly ? 2 : 10}>
        <Typography ref={ref} variant="h5" fontWeight="medium">
          {data?.description}
        </Typography>
        <SectionCard>
          <Grid spacing={1.5} container>
            <Grid size={6}>
              <InfoField label="Started" value={data?.createdOn ? format(data.createdOn) : undefined} />
            </Grid>
            <Grid size={6}>
              <InfoField
                label="Status"
                value={
                  data?.statusId ? (
                    <StatusChip type="chat" id={data.statusId} size="small" />
                  ) : (
                    <Skeleton variant="text" width={50} height={30} />
                  )
                }
              />
            </Grid>
            <Grid size={6}>
              <InfoField label="Messages Exchanged" value={`${data?.count} messages`} />
            </Grid>
            <Grid size={6}>
              <InfoField label="Available KBs" value="0 KB articles" />
            </Grid>
          </Grid>
        </SectionCard>

        <SectionCard title="Conversation">
          {isCommentsLoading ? (
            <MessagesListContentSkeleton />
          ) : isCommentsError && !comments ? (
            // Never a part of the conversation: say why none of it is shown.
            <Typography variant="body2" color="text.secondary" mt={1}>
              {commentsError instanceof ChatHistoryTooLongError
                ? "This conversation is too long to show here."
                : "The conversation could not be loaded. Please try again later."}
            </Typography>
          ) : (
            <Stack gap={2} mt={1}>
              {messages.map(({ id, ...message }) => (
                <MessageBubble key={id} {...message} thinking={false} animated={false} />
              ))}
            </Stack>
          )}
        </SectionCard>
        <ConversationFeedback />
      </Stack>
      <div ref={bottomRef} />

      {!isReadOnly && (
        <StickyCommentBar
          value={comment}
          placeholder="Type your message"
          submitOnEnter={false}
          multiline
          loading={mutation.isPending}
          disabled={!projectId}
          onChange={setComment}
          onSend={handleSend}
          topSlot={
            // The webapp's Create Case banner above the chat input.
            <Box
              sx={{
                px: 2,
                py: 1.5,
                bgcolor: alpha(colors.yellow[800], 0.05),
                display: "flex",
                alignItems: "center",
                justifyContent: "flex-end",
              }}
            >
              <Button
                onClick={() => setIsAwaitingCreateCase(true)}
                // Not while the history is incomplete (loading, refetching, a message being sent).
                disabled={isCreateCaseLoading || !isHistoryReady}
                variant="outlined"
                size="small"
                color="warning"
                startIcon={
                  isCreateCaseLoading ? <CircularProgress size={14} color="inherit" /> : <FileText size={14} />
                }
                sx={{ textTransform: "none", fontWeight: 500, backgroundColor: "background.paper" }}
              >
                {isCreateCaseLoading ? "Loading..." : "Create Case"}
              </Button>
            </Box>
          }
        />
      )}

      <Backdrop
        sx={{ color: "primary.contrastText", zIndex: (theme) => theme.zIndex.drawer + 1 }}
        open={isCreateCaseLoading}
      >
        <CircularProgress color="inherit" />
      </Backdrop>
    </>
  );
}

function MessagesListContentSkeleton({ count = 6 }: { count?: number }) {
  return (
    <Stack gap={2} p={2} width="100%">
      {Array.from({ length: count }).map((_, index) => {
        const author = index % 2 === 0 ? "assistant" : "you";

        return <MessageBubbleSkeleton key={index} author={author} />;
      })}
    </Stack>
  );
}
