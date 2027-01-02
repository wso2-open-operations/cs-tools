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

import type { BackendApi } from "@api/backend/client";
import {
  fetchEntityAttachmentBlob,
  WORK_ITEM_ATTACHMENT_TYPE,
} from "@features/csm-cases/api/entityAttachments";
import type { CaseAttachment } from "@features/csm-cases/types/csmCases";
import { zipStored } from "@utils/xlsxWriter";

/** The largest offset or size `zipStored` can write: it has no ZIP64, so each is 32-bit. */
export const ATTACHMENTS_ZIP_MAX_BYTES = 0xffffffff;

/** The most entries `zipStored` can write: the count is 16-bit. */
export const ATTACHMENTS_ZIP_MAX_ENTRIES = 0xffff;

export const ATTACHMENTS_ZIP_TOO_LARGE_MESSAGE =
  "These attachments are too large to download as one zip. Download them one by one.";

/** The files do not fit in one zip; its message says what to do instead. */
export class AttachmentsZipTooLargeError extends Error {
  constructor() {
    super(ATTACHMENTS_ZIP_TOO_LARGE_MESSAGE);
    this.name = "AttachmentsZipTooLargeError";
  }
}

const encoder = new TextEncoder();

/**
 * Whether `zipStored` can write these entries without ZIP64: the central
 * directory starts after every local header (30 bytes plus the UTF-8 name) and
 * its data, and that offset, the directory's own size (46 bytes plus the name
 * per entry) and the entry count must each fit the zip's 32-bit or 16-bit field.
 */
export function fitsStoredZip(entries: Array<{ path: string; size: number }>): boolean {
  if (entries.length > ATTACHMENTS_ZIP_MAX_ENTRIES) return false;
  let local = 0;
  let central = 0;
  for (const entry of entries) {
    const nameBytes = encoder.encode(entry.path).length;
    local += 30 + nameBytes + entry.size;
    central += 46 + nameBytes;
  }
  return local <= ATTACHMENTS_ZIP_MAX_BYTES && central <= ATTACHMENTS_ZIP_MAX_BYTES;
}

/** The name "Download all" saves the zip under: `<case-number>_attachments.zip`. */
export function attachmentsZipName(caseNumber: string): string {
  // eslint-disable-next-line no-control-regex
  const safe = caseNumber.trim().replace(/[\\/:*?"<>|\u0000-\u001f]+/g, "_");
  return `${safe || "case"}_attachments.zip`;
}

/**
 * The names the files take inside the zip, in the order given. A name is never a
 * path: slashes, backslashes and control characters become "_", and an empty
 * name, "." or ".." becomes "attachment". A name already used (ignoring case,
 * as Windows and macOS do when the zip is extracted) gets " (2)", " (3)", ...
 * before its extension, so no file overwrites another.
 */
export function zipEntryNames(filenames: string[]): string[] {
  const used = new Set<string>();
  return filenames.map((raw) => {
    // eslint-disable-next-line no-control-regex
    let base = raw.replace(/[\\/\u0000-\u001f]+/g, "_").trim();
    if (base === "" || base === "." || base === "..") base = "attachment";
    const dot = base.lastIndexOf(".");
    const stem = dot > 0 ? base.slice(0, dot) : base;
    const ext = dot > 0 ? base.slice(dot) : "";
    let name = base;
    for (let n = 2; used.has(name.toLowerCase()); n += 1) name = `${stem} (${n})${ext}`;
    used.add(name.toLowerCase());
    return name;
  });
}

export interface AttachmentsZipResult {
  /** The zip, or null when not one file could be fetched. */
  zip: Blob | null;
  /** The attachments in the zip. */
  included: CaseAttachment[];
  /** The attachments that could not be fetched, with why. */
  failed: Array<{ attachment: CaseAttachment; error: unknown }>;
}

/**
 * Fetches each attachment through the portal backend (which checks access), one
 * after another rather than in a parallel burst, and packs the ones that arrive
 * into one zip. A file that cannot be fetched is left out and reported in
 * `failed`; it does not stop the others. Throws {@link AttachmentsZipTooLargeError}
 * when the files together are too large for one zip ({@link fitsStoredZip}).
 */
export async function buildAttachmentsZip(
  api: BackendApi,
  attachments: CaseAttachment[],
): Promise<AttachmentsZipResult> {
  const fetched: Array<{ attachment: CaseAttachment; data: Uint8Array }> = [];
  const failed: AttachmentsZipResult["failed"] = [];
  let total = 0;
  for (const attachment of attachments) {
    try {
      const blob = await fetchEntityAttachmentBlob(api, {
        type: WORK_ITEM_ATTACHMENT_TYPE,
        id: attachment.id,
      });
      const data = new Uint8Array(await blob.arrayBuffer());
      total += data.length;
      // Stop early, before holding much more in memory; the exact check is below.
      if (total > ATTACHMENTS_ZIP_MAX_BYTES) throw new AttachmentsZipTooLargeError();
      fetched.push({ attachment, data });
    } catch (error) {
      if (error instanceof AttachmentsZipTooLargeError) throw error;
      failed.push({ attachment, error });
    }
  }
  if (fetched.length === 0) return { zip: null, included: [], failed };
  const names = zipEntryNames(fetched.map((f) => f.attachment.filename));
  if (!fitsStoredZip(fetched.map((f, i) => ({ path: names[i], size: f.data.length })))) {
    throw new AttachmentsZipTooLargeError();
  }
  const bytes = zipStored(fetched.map((f, i) => ({ path: names[i], data: f.data })));
  return {
    zip: new Blob([bytes], { type: "application/zip" }),
    included: fetched.map((f) => f.attachment),
    failed,
  };
}
