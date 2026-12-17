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

/** The largest zip `zipStored` can write: it has no ZIP64, so every offset is 32-bit. */
export const ATTACHMENTS_ZIP_MAX_BYTES = 0xffffffff;

export const ATTACHMENTS_ZIP_TOO_LARGE_MESSAGE =
  "These attachments are too large to download as one zip. Download them one by one.";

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
 * `failed`; it does not stop the others. Throws {@link ATTACHMENTS_ZIP_TOO_LARGE_MESSAGE}
 * when the files together are too large for one zip.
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
      if (total > ATTACHMENTS_ZIP_MAX_BYTES) throw new Error(ATTACHMENTS_ZIP_TOO_LARGE_MESSAGE);
      fetched.push({ attachment, data });
    } catch (error) {
      if (error instanceof Error && error.message === ATTACHMENTS_ZIP_TOO_LARGE_MESSAGE) throw error;
      failed.push({ attachment, error });
    }
  }
  if (fetched.length === 0) return { zip: null, included: [], failed };
  const names = zipEntryNames(fetched.map((f) => f.attachment.filename));
  const bytes = zipStored(fetched.map((f, i) => ({ path: names[i], data: f.data })));
  return {
    zip: new Blob([bytes], { type: "application/zip" }),
    included: fetched.map((f) => f.attachment),
    failed,
  };
}
