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

// Stored attachments, as the webapp handles them (webapp/src/api/storedAttachments.ts):
// a file is uploaded in three steps after its record exists (start, chunks,
// confirm), downloaded as a stream, and an image is shown through the inline route.

import axios from "axios";
import apiClient from "@src/services/apiClient";
import {
  ATTACHMENT_DOWNLOAD_ENDPOINT,
  ATTACHMENT_INLINE_IMAGE_ENDPOINT,
  ATTACHMENT_UPLOAD_CHUNK_ENDPOINT,
  ATTACHMENT_UPLOAD_CONFIRM_ENDPOINT,
  ATTACHMENT_UPLOAD_ENDPOINT,
} from "@config/endpoints";
import { toHyphenatedUuid } from "@utils/inlineImages";

/** Which attachment table a stored attachment lives in. */
export type StoredAttachmentType = "work_item" | "comment" | "deployment";

/** Response of POST /attachments/upload. */
interface StoredAttachmentUploadStart {
  attachmentId: string;
  maxBytes: number;
}

/** Response of POST /attachments/upload/{id}/confirm. */
export interface StoredAttachmentConfirmed {
  id: string;
  name: string;
  contentType?: string;
  sizeBytes: number;
  status: string;
}

/** Bytes in every upload chunk but the last. Must match the backend's chunk size. */
export const UPLOAD_CHUNK_BYTES = 8 * 1024 * 1024;

/** Tries per chunk, and per confirm. */
const UPLOAD_CHUNK_ATTEMPTS = 4;
const CONFIRM_ATTEMPTS = 2;

/** HTTP status of a failed request, or 0 when it never got an answer. */
function statusOf(error: unknown): number {
  return axios.isAxiosError(error) ? (error.response?.status ?? 0) : 0;
}

/** True for a failure worth trying again: no answer, a timeout, a rate limit or a server error. */
function isTransient(error: unknown): boolean {
  const status = statusOf(error);
  return status === 0 || status === 408 || status === 429 || status >= 500;
}

const pause = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

/** Sends one chunk, trying again with a short pause when it fails in passing. */
async function sendChunk(attachmentId: string, type: StoredAttachmentType, index: number, body: Blob): Promise<void> {
  for (let attempt = 1; ; attempt++) {
    try {
      await apiClient.put(ATTACHMENT_UPLOAD_CHUNK_ENDPOINT(attachmentId, index), body, {
        params: { type },
        headers: { "Content-Type": "application/octet-stream" },
      });
      return;
    } catch (error) {
      if (attempt >= UPLOAD_CHUNK_ATTEMPTS || !isTransient(error)) throw error;
      await pause(500 * 2 ** (attempt - 1));
    }
  }
}

/**
 * Uploads one file to a record in three steps: start (records the attachment and
 * returns its id), send it in {@link UPLOAD_CHUNK_BYTES} chunks, and confirm (the
 * backend assembles the chunks and the attachment becomes visible). The confirm
 * step is safe to repeat, so a failed confirm is tried once more before giving up.
 */
export async function uploadStoredAttachment(input: {
  type: StoredAttachmentType;
  /** The record the file belongs to, e.g. the case id. */
  parentId: string;
  file: File;
  name?: string;
}): Promise<StoredAttachmentConfirmed> {
  const { type, parentId, file } = input;
  const start = (
    await apiClient.post<StoredAttachmentUploadStart>(ATTACHMENT_UPLOAD_ENDPOINT, {
      type,
      parentId,
      name: input.name || file.name,
      ...(file.type ? { contentType: file.type } : {}),
      sizeBytes: file.size,
    })
  ).data;

  if (start.maxBytes > 0 && file.size > start.maxBytes) {
    throw new Error(`${file.name} is larger than the ${Math.floor(start.maxBytes / (1024 * 1024))}MB limit.`);
  }

  // Chunks go one at a time: a phone on a mobile network gains little from more.
  const chunks = Math.max(1, Math.ceil(file.size / UPLOAD_CHUNK_BYTES));
  for (let index = 0; index < chunks; index++) {
    const from = index * UPLOAD_CHUNK_BYTES;
    await sendChunk(start.attachmentId, type, index, file.slice(from, Math.min(from + UPLOAD_CHUNK_BYTES, file.size)));
  }

  for (let attempt = 1; ; attempt++) {
    try {
      return (
        await apiClient.post<StoredAttachmentConfirmed>(ATTACHMENT_UPLOAD_CONFIRM_ENDPOINT(start.attachmentId), {
          type,
          chunks,
        })
      ).data;
    } catch (error) {
      if (attempt >= CONFIRM_ATTEMPTS || !isTransient(error)) throw error;
      await pause(1000);
    }
  }
}

/** Downloads a stored attachment's whole file through the backend, which checks access. */
export async function downloadStoredAttachment(type: StoredAttachmentType, id: string): Promise<Blob> {
  const response = await apiClient.get<Blob>(ATTACHMENT_DOWNLOAD_ENDPOINT(toHyphenatedUuid(id)), {
    params: { type },
    responseType: "blob",
  });
  return response.data;
}

/** Outcome of loading an image through the inline route. */
export type InlineImageResult =
  | { status: "ok"; blob: Blob }
  | { status: "not-found" }
  | { status: "removed" }
  | { status: "error" };

/**
 * Fetches an image (a comment's inline image, or a case attachment that is an
 * image) through the backend. A 410 means it was removed on purpose; a 404 that
 * there is no such image.
 */
export async function fetchInlineImage(id: string): Promise<InlineImageResult> {
  try {
    const response = await apiClient.get<Blob>(ATTACHMENT_INLINE_IMAGE_ENDPOINT(toHyphenatedUuid(id)), {
      responseType: "blob",
      // As the webapp: a missing (404) or removed (410) image is an answer, not
      // a failed request, so it is not reported as one. A 401 still refreshes.
      validateStatus: (status) => (status >= 200 && status < 300) || status === 404 || status === 410,
    });
    if (response.status === 404) return { status: "not-found" };
    if (response.status === 410) return { status: "removed" };
    return { status: "ok", blob: response.data };
  } catch {
    return { status: "error" };
  }
}

/** Reads a blob as a data URL, giving it `type` when the server sent a generic one. */
export function blobToDataUrl(blob: Blob, type?: string): Promise<string> {
  const typed = type && blob.type !== type ? new Blob([blob], { type }) : blob;
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onloadend = () =>
      typeof reader.result === "string" ? resolve(reader.result) : reject(new Error("Could not read the file."));
    reader.onerror = () => reject(reader.error ?? new Error("Could not read the file."));
    reader.readAsDataURL(typed);
  });
}
