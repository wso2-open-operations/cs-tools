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

import axios from "axios";
import apiClient from "@src/services/apiClient";
import {
  commentEntries,
  createdCommentDto,
  toCommentDto,
  type CaseActivitiesPage,
  type CreatedCommentResponse,
} from "@utils/caseComments";
import { infiniteQueryOptions, mutationOptions, queryOptions, skipToken } from "@tanstack/react-query";
import type {
  CaseSummary,
  CaseClassificationRequestDto,
  CaseClassificationResponseDto,
  CasesDto,
  CasesFiltersDto,
  CasesStatsDto,
  CreateCaseRequestDto,
  CreateCaseResponseDto,
  GetCasesRequestDto,
  Case,
  CaseDto,
  CommentDto,
  Comment,
  CreateCommentRequestDto,
  PaginatedArray,
  GetCasesStatsRequestDto,
  EditCaseResponseDto,
  EditCaseRequestDto,
  Attachment,
  AttachmentsDto,
  AttachmentDto,
  Pagination,
  CaseFeedback,
  CaseFeedbackInput,
  CaseFeedbackDto,
  CaseFeedbackResponseDto,
} from "@src/types";

import {
  CASE_ATTACHMENTS_ENDPOINT,
  CASE_CLASSIFICATION_ENDPOINT,
  CASE_COMMENTS_ENDPOINT,
  CASE_ACTIVITIES_SEARCH_ENDPOINT,
  CASE_DETAILS_ENDPOINT,
  CASE_FEEDBACK_ENDPOINT,
  CASE_STATS_ENDPOINT,
  CREATE_CASE_ENDPOINT,
  PROJECT_CASES_ENDPOINT,
  PROJECT_CASES_FILTERS_ENDPOINT,
} from "@config/endpoints";
import { stripStaffNameMarker } from "@utils/staffNameMarker";
import {
  blobToDataUrl,
  downloadStoredAttachment,
  fetchInlineImage,
  uploadStoredAttachment,
} from "@src/services/storedAttachments";

export const getAllCases = async (id: string, body: GetCasesRequestDto = {}): Promise<PaginatedArray<CaseSummary>> => {
  const response = (
    await apiClient.post<CasesDto>(PROJECT_CASES_ENDPOINT(id), {
      ...body,
      filters: {
        ...(body?.filters ?? {}),
        caseTypes: ["default_case"],
      },
    })
  ).data;
  const result = response.cases.map(toCaseSummary) as PaginatedArray<CaseSummary>;
  result.pagination = {
    totalRecords: response.totalRecords,
    offset: response.offset,
    limit: response.limit,
  };

  return result;
};

const getCase = async (id: string): Promise<Case> => {
  const response = (await apiClient.get<CaseDto>(CASE_DETAILS_ENDPOINT(id))).data;
  return toCase(response);
};

const editCase = async (id: string, body: EditCaseRequestDto): Promise<EditCaseResponseDto> => {
  const response = await apiClient.patch<EditCaseResponseDto>(CASE_DETAILS_ENDPOINT(id), body);
  return response.data;
};

const getFilters = async (id: string): Promise<CasesFiltersDto> => {
  return (await apiClient.get<CasesFiltersDto>(PROJECT_CASES_FILTERS_ENDPOINT(id))).data;
};

const createCase = async (body: CreateCaseRequestDto): Promise<CreateCaseResponseDto> => {
  return (await apiClient.post<CreateCaseResponseDto>(CREATE_CASE_ENDPOINT, body)).data;
};

const classify = async (
  props: Omit<CaseClassificationRequestDto, "region" | "tier">,
): Promise<CaseClassificationResponseDto> => {
  return (
    await apiClient.post<CaseClassificationResponseDto>(CASE_CLASSIFICATION_ENDPOINT, {
      ...props,
      region: "EU", // TODO: Remove hardcoded
      tier: "Tier 1", // TODO: Remove hardcoded
    })
  ).data;
};

const getCasesStats = async (id: string, body: Partial<GetCasesStatsRequestDto>): Promise<CasesStatsDto> => {
  // caseTypes is declared `style: form, explode: true` in the backend's OpenAPI,
  // meaning one entry per value (?caseTypes=a&caseTypes=b). It used to be sent
  // comma joined, which the backend rejected whole with
  // "caseTypes contains invalid value: a,b,c", so case statistics never loaded.
  // Built explicitly rather than left to axios, whose default array format is
  // caseTypes[]=a and is equally wrong here.
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(body)) {
    if (value === undefined || value === null) continue;
    if (Array.isArray(value)) {
      value.forEach((item) => params.append(key, String(item)));
    } else {
      params.append(key, String(value));
    }
  }

  return (await apiClient.get<CasesStatsDto>(CASE_STATS_ENDPOINT(id), { params })).data;
};

// A case's comments are read from its activity feed: backend-v2 has no GET for comments (adding one is a
// POST to /comments), and the feed is also the only place it says which authors are internal, which the
// timeline shows as a headset badge. The feed is paged and newest first; every page is read, up to a cap
// that keeps a very long case bounded (it then keeps the newest entries).
const ACTIVITY_PAGE_SIZE = 50;
const MAX_ACTIVITY_PAGES = 20;

const getComments = async (id: string): Promise<Comment[]> => {
  const pages: CaseActivitiesPage[] = [];
  for (let page = 0; page < MAX_ACTIVITY_PAGES; page++) {
    const { data } = await apiClient.post<CaseActivitiesPage>(CASE_ACTIVITIES_SEARCH_ENDPOINT(id), {
      pagination: { offset: page * ACTIVITY_PAGE_SIZE, limit: ACTIVITY_PAGE_SIZE },
      includeFieldChanges: false,
    });
    pages.push(data);
    if (!data.hasMore) break;
  }
  return commentEntries(pages)
    .map((entry) => ({ ...toComment(toCommentDto(entry)), createdByIsInternal: entry.createdByIsInternal === true }))
    .sort((a, b) => a.createdOn.getTime() - b.createdOn.getTime());
};

const createComment = async (id: string, body: CreateCommentRequestDto): Promise<Comment> => {
  const response = (await apiClient.post<CreatedCommentResponse>(CASE_COMMENTS_ENDPOINT(id), body)).data;
  return toComment(createdCommentDto(response, body.content));
};

const getAttachments = async (id: string, body: Partial<Omit<Pagination, "totalRecords">>): Promise<Attachment[]> => {
  const response = (await apiClient.get<AttachmentsDto>(CASE_ATTACHMENTS_ENDPOINT(id), { params: body })).data;
  return response.attachments.map(toAttachment);
};

/** Thrown when an inline image was removed on purpose, so the page can say so. */
export class ImageRemovedError extends Error {
  constructor() {
    super("This image was removed.");
    this.name = "ImageRemovedError";
  }
}

/**
 * A case attachment as a data URL for the preview: an image through the inline
 * route, a PDF downloaded whole (the backend sends it as octet-stream, so it is
 * retyped for the PDF viewer). Other types are not previewed.
 */
const getAttachmentPreview = async (attachment: Pick<Attachment, "id" | "type">): Promise<{ content: string }> => {
  if (attachment.type === "image") {
    const image = await fetchInlineImage(attachment.id);
    if (image.status === "removed") throw new ImageRemovedError();
    if (image.status !== "ok") throw new Error("This image is not available.");
    return { content: await blobToDataUrl(image.blob) };
  }
  const file = await downloadStoredAttachment("work_item", attachment.id);
  return { content: await blobToDataUrl(file, "application/pdf") };
};

/**
 * A comment's or description's inline image as a data URL, as the webapp's
 * fetchAttachmentDataUrl: null when it cannot be shown (kept, so it is not
 * fetched again), and ImageRemovedError when it was removed on purpose.
 */
const getInlineImage = async (id: string): Promise<string | null> => {
  const image = await fetchInlineImage(id);
  if (image.status === "removed") throw new ImageRemovedError();
  // A failed request is an error, not a cached "not available", so the image is
  // asked for again the next time it is shown. Only a 404 is a lasting answer.
  if (image.status === "error") throw new Error("The inline image could not be loaded.");
  if (image.status !== "ok") return null;
  if (!image.blob.type.startsWith("image/")) return null;
  return blobToDataUrl(image.blob);
};

/** Uploads a file to a case in chunks, after the case exists. */
const createAttachment = async (caseId: string, file: File): Promise<void> => {
  await uploadStoredAttachment({ type: "work_item", parentId: caseId, file });
};

const getFeedback = async (id: string): Promise<CaseFeedback | null> => {
  try {
    const response = (await apiClient.get<CaseFeedbackDto>(CASE_FEEDBACK_ENDPOINT(id))).data;
    return toCaseFeedback(response);
  } catch (error) {
    if (axios.isAxiosError(error) && error.response?.status === 404) return null;
    throw error;
  }
};

const submitFeedback = async (id: string, body: CaseFeedbackInput): Promise<CaseFeedbackResponseDto> => {
  const response = await apiClient.post<CaseFeedbackResponseDto>(CASE_FEEDBACK_ENDPOINT(id), {
    emojiId: body.emojiId,
    chipIds: body.chipIds,
    additionalComment: body.additionalComment,
  });
  return response.data;
};

/* Mappers */
export function toCaseSummary(dto: CasesDto["cases"][number]): CaseSummary {
  return {
    id: dto.id,
    internalId: dto.internalId,
    number: dto.number,
    createdOn: new Date(dto.createdOn.replace(" ", "T")),
    createdBy: stripStaffNameMarker(dto.createdBy),
    title: dto.title,
    description: dto.description ?? "",
    assigned: stripStaffNameMarker(dto.assignedEngineer?.label) || undefined,
    statusId: dto.status.id,
    severityId: dto.severity?.id,
    issueTypeId: dto.issueType?.id,
    deployment: dto.deployment?.label,
    engagementType: dto.engagementType?.label,
  };
}

export function toCase(dto: CaseDto): Case {
  return {
    id: dto.id,
    internalId: dto.internalId,
    number: dto.number,
    createdOn: new Date(dto.createdOn.replace(" ", "T")),
    createdBy: stripStaffNameMarker(dto.createdBy),
    updatedOn: new Date(dto.updatedOn.replace(" ", "T")),
    title: dto.title,
    description: dto.description ?? "",
    assigned: stripStaffNameMarker(dto.assignedEngineer?.label) || undefined,
    statusId: dto.status.id,
    severityId: dto.severity?.id,
    issueTypeId: dto.issueType?.id,
    product: dto.deployedProduct ? `${dto.deployedProduct?.label} ${dto.deployedProduct?.version}` : undefined,
    deployment: dto.deployment?.label ?? undefined,
    reporter: stripStaffNameMarker(dto.createdBy),
    account: dto.account?.label,
    parentCaseId: dto.parentCase?.id,
    conversationId: dto.conversation?.id,
    slaResponseTime: dto.slaResponseTime,
    projectId: dto.project?.id,
  };
}

export function toComment(dto: CommentDto): Comment {
  return {
    id: dto.id,
    content: dto.content,
    // Only the activity feed says who is internal; getComments sets this from it.
    createdByIsInternal: false,
    createdOn: new Date(dto.createdOn.replace(" ", "T")),
    createdBy: stripStaffNameMarker(dto.createdBy),
    attachments: dto.inlineAttachments.map((attachment) => ({
      id: attachment.id,
      type: "others",
      fileName: attachment.fileName,
      downloadUrl: attachment.downloadUrl,
      createdOn: new Date(attachment.createdOn.replace(" ", "T")),
      createdBy: stripStaffNameMarker(attachment.createdBy),
    })),
  };
}

export function toCaseFeedback(dto: CaseFeedbackDto): CaseFeedback {
  return {
    id: dto.id,
    emojiId: dto.emoji.id,
    emojiName: dto.emoji.name,
    emojiImage: dto.emoji.selectedImage,
    chips: dto.chips ?? undefined,
    additionalComment: dto.additionalComment ?? undefined,
    createdOn: new Date(dto.createdOn.replace(" ", "T")),
    createdBy: stripStaffNameMarker(dto.createdBy),
  };
}

export function toAttachment(dto: AttachmentDto): Attachment {
  return {
    id: dto.id,
    type: /^image\//.test(dto.type) ? "image" : dto.type === "application/pdf" ? "pdf" : "others",
    fileName: dto.name,
    downloadUrl: dto.downloadUrl ?? "",
    createdOn: new Date(dto.createdOn.replace(" ", "T")),
    createdBy: stripStaffNameMarker(dto.createdBy),
  };
}

/* Query Options */
export const cases = {
  get: (id: string) => queryOptions({ queryKey: ["case", id], queryFn: () => getCase(id) }),

  edit: (id: string) =>
    mutationOptions({
      mutationFn: (body: EditCaseRequestDto) => editCase(id, body),
    }),

  all: (id: string, body: GetCasesRequestDto = {}) =>
    queryOptions({
      queryKey: ["cases", id, body],
      queryFn: () => getAllCases(id, body),
    }),

  paginated: (id: string, body: GetCasesRequestDto = {}) =>
    infiniteQueryOptions({
      queryKey: ["cases", "paginated", id, body],
      queryFn: ({ pageParam }) => getAllCases(id, { ...body, pagination: { ...body.pagination, offset: pageParam } }),
      initialPageParam: 0,
      getNextPageParam: (lastPage) => {
        const { offset, limit, totalRecords } = lastPage.pagination;
        const nextOffset = offset + limit;
        return nextOffset >= totalRecords ? undefined : nextOffset;
      },
    }),

  filters: (id: string) =>
    queryOptions({
      queryKey: ["filters", id],
      queryFn: () => getFilters(id),
    }),

  create: mutationOptions({
    mutationFn: (body: CreateCaseRequestDto) => createCase(body),
  }),

  classify: mutationOptions({
    mutationFn: (body: Omit<CaseClassificationRequestDto, "region" | "tier">) => classify(body),
  }),

  stats: (id: string, body: Partial<GetCasesStatsRequestDto> = {}) =>
    queryOptions({
      queryKey: ["cases-stats", id, body],
      queryFn: () => getCasesStats(id, body),
    }),

  comments: (id: string) => queryOptions({ queryKey: ["comments", id], queryFn: () => getComments(id) }),

  createComment: (id: string) =>
    mutationOptions({
      mutationFn: (body: CreateCommentRequestDto) => createComment(id, body),
    }),

  attachments: (id: string, body: Partial<Omit<Pagination, "totalRecords">> = {}) =>
    queryOptions({ queryKey: ["cases", id, "attachments"], queryFn: () => getAttachments(id, body) }),

  attachment: (attachment: Pick<Attachment, "id" | "type"> | null | undefined) =>
    queryOptions<{ content: string }>({
      queryKey: ["attachment", attachment?.id],
      // Only images and PDFs are previewed; any other file is not fetched.
      queryFn: attachment && attachment.type !== "others" ? () => getAttachmentPreview(attachment) : skipToken,
      staleTime: Infinity,
      retry: (count, error) => !(error instanceof ImageRemovedError) && count < 1,
    }),

  inlineImage: (id: string) =>
    queryOptions<string | null>({
      queryKey: ["inline-image", id],
      queryFn: () => getInlineImage(id),
      staleTime: Infinity,
      // As the webapp's inline images (useAttachmentPreviews): no retry.
      retry: false,
    }),

  createAttachment: mutationOptions({
    mutationFn: ({ caseId, file }: { caseId: string; file: File }) => createAttachment(caseId, file),
  }),

  feedback: (id: string) => queryOptions({ queryKey: ["case-feedback", id], queryFn: () => getFeedback(id) }),

  submitFeedback: (id: string) =>
    mutationOptions({
      mutationFn: (body: CaseFeedbackInput) => submitFeedback(id, body),
    }),
};
