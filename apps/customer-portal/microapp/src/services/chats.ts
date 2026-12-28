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

import apiClient from "@src/services/apiClient";
import { infiniteQueryOptions, mutationOptions, queryOptions } from "@tanstack/react-query";
import type {
  ChatDto,
  ChatMessageDto,
  ChatMessagesDto,
  ChatsDto,
  GetChatsRequestDto,
  MessageDispatchDto,
  MessageResponseDto,
} from "@src/types/chat.dto";
import type { Chat, ChatComment, Message } from "@src/types/chat.model";

import {
  CHAT_ADD_MESSAGE_ENDPOINT,
  CHAT_COMMENTS_ENDPOINT,
  CHAT_DETAILS_ENDPOINT,
  CHAT_INITIATE_ENDPOINT,
  PROJECT_CHATS_ENDPOINT,
} from "@config/endpoints";
import type { PaginatedArray } from "../types";
import { stripStaffNameMarker } from "@utils/staffNameMarker";
import { isConversationBot } from "@utils/conversations";

const initiate = async (id: string, data: Omit<MessageDispatchDto, "region" | "tier">): Promise<Message> => {
  const response = (
    await apiClient.post<MessageResponseDto>(CHAT_INITIATE_ENDPOINT(id), {
      ...data,
      region: "EU", // TODO: Remove hardcoded
      tier: "Tier 1", // TODO: Remove hardcoded
    })
  ).data;

  return toMessage(response, "incoming");
};

const send = async (
  id: string,
  conversationId: string,
  data: Omit<MessageDispatchDto, "region" | "tier">,
): Promise<Message> => {
  const response = (
    await apiClient.post<MessageResponseDto>(CHAT_ADD_MESSAGE_ENDPOINT(id, conversationId), {
      ...data,
      region: "EU", // TODO: Remove hardcoded
      tier: "Tier 1", // TODO: Remove hardcoded
    })
  ).data;

  return toMessage(response, "incoming");
};

const getChat = async (id: string): Promise<Chat> => {
  const response = (await apiClient.get<ChatDto>(CHAT_DETAILS_ENDPOINT(id))).data;
  return toChat(response);
};

const getAllChats = async (id: string, body: GetChatsRequestDto = {}): Promise<PaginatedArray<Chat>> => {
  const response = (await apiClient.post<ChatsDto>(PROJECT_CHATS_ENDPOINT(id), body)).data;
  const result = response.conversations.map(toChat) as PaginatedArray<Chat>;
  result.pagination = {
    totalRecords: response.totalRecords,
    offset: response.offset,
    limit: response.limit,
  };

  return result;
};

/** Messages asked for per page: the most the backend returns at once. */
const CHAT_MESSAGES_PAGE_SIZE = 100;
/** Pages read at most, so a backend that never reports the end cannot loop forever. */
const CHAT_MESSAGES_MAX_PAGES = 50;
/** Times the pages are read from the start when the message total changes meanwhile. */
const CHAT_MESSAGES_MAX_READS = 3;

/** A conversation with more messages than the page cap: it is not shown or classified in part. */
export class ChatHistoryTooLongError extends Error {
  constructor() {
    super("The conversation has more messages than can be loaded.");
    this.name = "ChatHistoryTooLongError";
  }
}

/**
 * Every message of a conversation, oldest first, as the webapp's ConversationDetailsPage
 * reads them. The backend pages them (20 by default), so all pages are read: the page
 * shows the whole conversation and Create Case classifies all of it. A chat message is
 * not a case comment (it has no inline attachments), so it has its own mapper.
 * A message repeated across pages is kept once.
 */
const getComments = async (id: string): Promise<ChatComment[]> => {
  const all = await readAllMessages(id);
  // Pages are newest first, so a message added while they are read shifts the next
  // page and repeats one already read: each message is kept once.
  const unique = [...new Map(all.map((comment) => [comment.id, comment])).values()];
  return unique
    .map(toChatComment)
    .sort((a, b) => a.createdOn.getTime() - b.createdOn.getTime() || (a.isBot === b.isBot ? 0 : a.isBot ? 1 : -1));
};

/**
 * All pages of a conversation's messages, read with one message total. If a later
 * page reports another total (a message added or removed while reading), the pages
 * shifted and one may have been missed, so the read starts again; if the total
 * keeps changing, it fails. A read stopped by the page cap with messages left fails
 * too: a partial history is an error, never the whole conversation.
 */
async function readAllMessages(id: string): Promise<ChatMessageDto[]> {
  for (let read = 0; read < CHAT_MESSAGES_MAX_READS; read++) {
    const all: ChatMessageDto[] = [];
    let total: number | undefined;
    let outcome: "complete" | "changed" | "capped" = "capped";
    for (let page = 0, offset = 0; page < CHAT_MESSAGES_MAX_PAGES; page++) {
      const response = (
        await apiClient.get<ChatMessagesDto>(CHAT_COMMENTS_ENDPOINT(id), {
          params: { limit: CHAT_MESSAGES_PAGE_SIZE, offset },
        })
      ).data;
      total ??= response.totalRecords;
      if (response.totalRecords !== total) {
        outcome = "changed";
        break;
      }
      const comments = response.comments ?? [];
      all.push(...comments);
      // As the webapp's getNextPageParam: the end is reached once offset + limit covers totalRecords.
      offset = response.offset + response.limit;
      if (comments.length === 0 || offset >= response.totalRecords) {
        outcome = "complete";
        break;
      }
    }
    if (outcome === "complete") return all;
    if (outcome === "capped") throw new ChatHistoryTooLongError();
  }
  throw new Error("The conversation kept changing while it was loaded.");
}

/* Mappers */
function toMessage(dto: MessageResponseDto, direction: "outgoing" | "incoming"): Message {
  return {
    content: dto.message,
    direction: direction,
    conversationId: dto.conversationId,
    timestamp: new Date(),
  };
}

function toChat(dto: ChatDto): Chat {
  return {
    id: dto.id,
    number: dto.number,
    description: dto.initialMessage,
    count: dto.messageCount,
    createdOn: new Date(dto.createdOn.replace(" ", "T")),
    createdBy: stripStaffNameMarker(dto.createdBy),
    statusId: dto.state?.id,
    statusLabel: dto.state?.label,
  };
}

function toChatComment(dto: ChatMessageDto): ChatComment {
  const isBot = isConversationBot(dto);
  const name = [dto.createdByFirstName, dto.createdByLastName]
    .filter((part) => Boolean(part?.trim()))
    .join(" ")
    .trim();
  return {
    id: dto.id,
    content: dto.content ?? "",
    createdOn: new Date((dto.createdOn ?? "").replace(" ", "T")),
    createdBy: isBot ? "Novera" : stripStaffNameMarker(name || dto.createdBy || "Unknown"),
    isBot,
  };
}

/* Query Options */
export const chats = {
  initiate: (id: string) =>
    mutationOptions({
      mutationFn: (body: Omit<MessageDispatchDto, "region" | "tier">) => initiate(id, body),
    }),

  send: (id: string, conversationId: string) =>
    mutationOptions({
      mutationFn: (body: Omit<MessageDispatchDto, "region" | "tier">) => send(id, conversationId, body),
    }),

  get: (id: string) =>
    queryOptions({
      queryKey: ["chat", id],
      queryFn: () => getChat(id),
    }),

  all: (id: string, body: GetChatsRequestDto = {}) =>
    queryOptions({
      queryKey: ["chats", id, body],
      queryFn: () => getAllChats(id, body),
    }),

  paginated: (id: string, body: GetChatsRequestDto = {}) =>
    infiniteQueryOptions({
      queryKey: ["chats", "paginated", id, body],
      queryFn: ({ pageParam }) => getAllChats(id, { ...body, pagination: { ...body.pagination, offset: pageParam } }),
      initialPageParam: 0,
      getNextPageParam: (lastPage) => {
        const { offset, limit, totalRecords } = lastPage.pagination;
        const nextOffset = offset + limit;
        return nextOffset >= totalRecords ? undefined : nextOffset;
      },
    }),

  comments: (id: string) => queryOptions({ queryKey: ["chat-comments", id], queryFn: () => getComments(id) }),
};
