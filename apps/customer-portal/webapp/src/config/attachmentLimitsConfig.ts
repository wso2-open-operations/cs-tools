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


const MIB = 1024 * 1024;

/** Entity-service's own defaults (`ATTACHMENT_MAX_MB`, `INLINE_IMAGES_TOTAL_MAX_MB`). */
export const DEFAULT_ENTITY_ATTACHMENT_MAX_MB = 10;
/** Ceilings: a configured value above one is ignored and the default is used. */
export const MAX_ENTITY_ATTACHMENT_MAX_MB = 100;
export const MAX_INLINE_IMAGES_TOTAL_MAX_MB = 25;
/** Total size of the inline images in one comment or description. */
export const DEFAULT_INLINE_IMAGES_TOTAL_MAX_MB = 1;
/** @deprecated Kept for imports; the limit is now a total per comment or description. */
export const DEFAULT_INLINE_IMAGE_MAX_MB = DEFAULT_INLINE_IMAGES_TOTAL_MAX_MB;

/**
 * A size in MB from `window.config`. Platform config injection often turns
 * numbers into strings, so both are accepted; anything that is not a positive
 * finite number, or is above `max`, falls back to the default.
 */
function configuredMb(value: unknown, fallback: number, max: number): number {
  const parsed = parsedMb(value);
  return Number.isFinite(parsed) && parsed > 0 && parsed <= max ? parsed : fallback;
}

/** A configured MB value as a number, NaN when it is not one. */
function parsedMb(value: unknown): number {
  return typeof value === "number"
    ? value
    : typeof value === "string" && value.trim() !== ""
      ? Number(value)
      : NaN;
}

/**
 * Largest work item or deployment file the portal offers to upload, in bytes
 * (`CUSTOMER_PORTAL_ENTITY_ATTACHMENT_MAX_MB`, default 100). Read at call time.
 * Entity-service enforces its own limit; this only refuses early.
 */
export function entityAttachmentMaxBytes(): number {
  return Math.floor(
    configuredMb(
      window.config?.CUSTOMER_PORTAL_ENTITY_ATTACHMENT_MAX_MB,
      DEFAULT_ENTITY_ATTACHMENT_MAX_MB,
      MAX_ENTITY_ATTACHMENT_MAX_MB,
    ) * MIB,
  );
}

/**
 * Most the inline images of one comment or description may add up to, in bytes
 * (`CUSTOMER_PORTAL_INLINE_IMAGES_TOTAL_MAX_MB`, default 1, at most 25). The older
 * `CUSTOMER_PORTAL_INLINE_IMAGE_MAX_MB` is read when the new key is not set.
 * Read at call time.
 */
export function inlineImagesTotalMaxBytes(): number {
  const config = window.config;
  const primary = parsedMb(config?.CUSTOMER_PORTAL_INLINE_IMAGES_TOTAL_MAX_MB);
  // A usable number that is over the ceiling is a mistake in the new key: it gets
  // the default, not the older key's value. The older key is read only when the
  // new one is unset or not a number.
  const mb =
    Number.isFinite(primary) && primary > MAX_INLINE_IMAGES_TOTAL_MAX_MB
      ? DEFAULT_INLINE_IMAGES_TOTAL_MAX_MB
      : configuredMb(
          config?.CUSTOMER_PORTAL_INLINE_IMAGES_TOTAL_MAX_MB,
          configuredMb(
            config?.CUSTOMER_PORTAL_INLINE_IMAGE_MAX_MB,
            DEFAULT_INLINE_IMAGES_TOTAL_MAX_MB,
            MAX_INLINE_IMAGES_TOTAL_MAX_MB,
          ),
          MAX_INLINE_IMAGES_TOTAL_MAX_MB,
        );
  return Math.floor(mb * MIB);
}

/**
 * Largest single inline image, in bytes. One image cannot be bigger than the
 * total allowed per comment or description, so this is that same limit.
 */
export function inlineImageMaxBytes(): number {
  return inlineImagesTotalMaxBytes();
}

/** Ranges of one download fetched at once when nothing is configured. */
export const DEFAULT_DOWNLOAD_PARALLELISM = 4;

/** The most ranges of one download that may be fetched at once. */
export const MAX_DOWNLOAD_PARALLELISM = 8;

/**
 * How many 8 MiB ranges of one attachment download are fetched at the same
 * time (`CUSTOMER_PORTAL_DOWNLOAD_PARALLELISM`, default 4; 1 fetches one at a
 * time). A number or numeric string; a whole number is kept between 1 and 8 and
 * anything unparseable gives the default. Read at call time.
 */
export function downloadParallelism(): number {
  const raw: unknown = window.config?.CUSTOMER_PORTAL_DOWNLOAD_PARALLELISM;
  const parsed =
    typeof raw === "number"
      ? raw
      : typeof raw === "string" && raw.trim() !== ""
        ? Number(raw)
        : NaN;
  if (!Number.isFinite(parsed)) return DEFAULT_DOWNLOAD_PARALLELISM;
  return Math.min(MAX_DOWNLOAD_PARALLELISM, Math.max(1, Math.floor(parsed)));
}

/** A byte limit as the number of MB shown to the user ("25", "2.5"). */
export function formatLimitMb(bytes: number): string {
  const mb = bytes / MIB;
  return Number.isInteger(mb) ? String(mb) : mb.toFixed(1);
}

/**
 * A byte limit as text for messages: whole or one-decimal GB from 1024 MB up
 * ("10 GB", "1.5 GB"), otherwise MB ("10 MB").
 */
export function formatLimit(bytes: number): string {
  if (bytes >= 1024 * MIB) {
    const gb = bytes / (1024 * MIB);
    return `${Number.isInteger(gb) ? String(gb) : gb.toFixed(1)} GB`;
  }
  return `${formatLimitMb(bytes)} MB`;
}

/**
 * Whether a download is saved straight to a file the person picks, where the
 * browser can (Chrome, Edge), from `CUSTOMER_PORTAL_DOWNLOAD_TO_DISK` (a boolean
 * or the string "true"/"false"). On unless it is `false`. Read at call time.
 */
export function downloadToDiskEnabled(): boolean {
  const raw = window.config?.CUSTOMER_PORTAL_DOWNLOAD_TO_DISK;
  if (typeof raw === "string") return raw.trim().toLowerCase() !== "false";
  return raw !== false;
}

/** How many attachments a create form (case, service request, security report) takes. */
export const CREATE_FORM_MAX_ATTACHMENTS = 1;

/** How many attachments one comment takes. */
export const COMMENT_MAX_ATTACHMENTS = 1;

/** Shown when a create form or a comment already has its one attachment. */
export const CREATE_FORM_ATTACHMENT_LIMIT_MESSAGE =
  "Only one file allowed.";

/** Shown when a chosen file has no content: the backend refuses a size of 0. */
export const EMPTY_FILE_MESSAGE =
  "This file is empty and cannot be uploaded. Please choose a different file.";

/** Whether a file has no content (0 bytes). */
export function isEmptyFile(file: { size: number }): boolean {
  return file.size <= 0;
}

/** Whether a create form holding `count` attachments takes no more. */
export function createFormAttachmentsFull(count: number): boolean {
  return count >= CREATE_FORM_MAX_ATTACHMENTS;
}
