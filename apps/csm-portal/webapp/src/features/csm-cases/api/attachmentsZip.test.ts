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

// jsdom's Blob has no arrayBuffer(); browsers and Node do.
// @vitest-environment node

import { describe, expect, it, vi } from "vitest";

// The real client reads required env config at import; only its types are used here.
vi.mock("@api/backend/client", () => {
  class BackendApiError extends Error {}
  return { BackendApiError, useBackendApi: vi.fn() };
});

import type { BackendApi } from "@api/backend/client";
import type { CaseAttachment } from "@features/csm-cases/types/csmCases";
import {
  ATTACHMENTS_ZIP_MAX_BYTES,
  ATTACHMENTS_ZIP_MAX_ENTRIES,
  attachmentsZipName,
  buildAttachmentsZip,
  fitsStoredZip,
  zipEntryNames,
} from "@features/csm-cases/api/attachmentsZip";

const decoder = new TextDecoder();

/** Reads a stored zip back through its central directory: entry name to text. */
function readZipNames(bytes: Uint8Array): Map<string, string> {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const eocd = bytes.length - 22;
  expect(view.getUint32(eocd, true)).toBe(0x06054b50);
  const count = view.getUint16(eocd + 10, true);
  let at = view.getUint32(eocd + 16, true);
  const files = new Map<string, string>();
  for (let i = 0; i < count; i++) {
    const size = view.getUint32(at + 20, true);
    const nameLength = view.getUint16(at + 28, true);
    const localOffset = view.getUint32(at + 42, true);
    const name = decoder.decode(bytes.subarray(at + 46, at + 46 + nameLength));
    const dataStart = localOffset + 30 + view.getUint16(localOffset + 26, true);
    files.set(name, decoder.decode(bytes.subarray(dataStart, dataStart + size)));
    at += 46 + nameLength;
  }
  return files;
}

function att(id: string, filename: string): CaseAttachment {
  return {
    id,
    filename,
    size: 1,
    contentType: "text/plain",
    uploadedBy: "Jane",
    uploadedAt: "2026-01-01T00:00:00Z",
  };
}

describe("attachmentsZipName", () => {
  it("names the zip after the case number", () => {
    expect(attachmentsZipName("CS0001234")).toBe("CS0001234_attachments.zip");
    expect(attachmentsZipName("a/b")).toBe("a_b_attachments.zip");
    expect(attachmentsZipName("  ")).toBe("case_attachments.zip");
  });
});

describe("zipEntryNames", () => {
  it("keeps names flat and unique", () => {
    expect(zipEntryNames(["a.txt", "A.txt", "a.txt", "../x", "", "noext", "noext"])).toEqual([
      "a.txt",
      "A (2).txt",
      "a (3).txt",
      ".._x",
      "attachment",
      "noext",
      "noext (2)",
    ]);
  });
});

describe("fitsStoredZip", () => {
  it("counts each local header and name, not only the file bytes", () => {
    // 30-byte header + 1-byte name + data ends exactly at the 32-bit limit.
    expect(fitsStoredZip([{ path: "a", size: ATTACHMENTS_ZIP_MAX_BYTES - 31 }])).toBe(true);
    expect(fitsStoredZip([{ path: "a", size: ATTACHMENTS_ZIP_MAX_BYTES - 30 }])).toBe(false);
  });

  it("counts a name by its UTF-8 bytes", () => {
    // "é" is 2 bytes in UTF-8.
    expect(fitsStoredZip([{ path: "é", size: ATTACHMENTS_ZIP_MAX_BYTES - 32 }])).toBe(true);
    expect(fitsStoredZip([{ path: "é", size: ATTACHMENTS_ZIP_MAX_BYTES - 31 }])).toBe(false);
  });

  it("refuses more entries than the 16-bit count holds", () => {
    const entry = { path: "x", size: 0 };
    expect(fitsStoredZip(Array(ATTACHMENTS_ZIP_MAX_ENTRIES).fill(entry))).toBe(true);
    expect(fitsStoredZip(Array(ATTACHMENTS_ZIP_MAX_ENTRIES + 1).fill(entry))).toBe(false);
  });
});

describe("buildAttachmentsZip", () => {
  it("fetches one file at a time, in order", async () => {
    let pending = 0;
    let maxPending = 0;
    const order: string[] = [];
    const getBlob = vi.fn(async (path: string) => {
      pending += 1;
      maxPending = Math.max(maxPending, pending);
      order.push(path);
      await Promise.resolve();
      pending -= 1;
      return new Blob([path.includes("/a1/") ? "one" : "two"]);
    });
    const api = { getBlob } as unknown as BackendApi;
    const result = await buildAttachmentsZip(api, [att("a1", "one.txt"), att("a2", "two.txt")]);
    expect(maxPending).toBe(1);
    expect(order[0]).toContain("/a1/");
    expect(order[1]).toContain("/a2/");
    expect(readZipNames(new Uint8Array(await result.zip!.arrayBuffer()))).toEqual(
      new Map([
        ["one.txt", "one"],
        ["two.txt", "two"],
      ]),
    );
    expect(result.failed).toEqual([]);
  });

  it("leaves out a file that fails and keeps the others", async () => {
    const boom = new Error("boom");
    const api = {
      getBlob: vi.fn(async (path: string) => {
        if (path.includes("/bad/")) throw boom;
        return new Blob(["ok"]);
      }),
    } as unknown as BackendApi;
    const bad = att("bad", "bad.txt");
    const result = await buildAttachmentsZip(api, [att("g1", "g.txt"), bad]);
    expect(result.failed).toEqual([{ attachment: bad, error: boom }]);
    expect(result.included.map((a) => a.id)).toEqual(["g1"]);
    expect([...readZipNames(new Uint8Array(await result.zip!.arrayBuffer())).keys()]).toEqual(["g.txt"]);
  });

  it("returns no zip when every file fails", async () => {
    const api = { getBlob: vi.fn().mockRejectedValue(new Error("x")) } as unknown as BackendApi;
    const result = await buildAttachmentsZip(api, [att("1", "a"), att("2", "b")]);
    expect(result.zip).toBeNull();
    expect(result.failed).toHaveLength(2);
  });

  it("keeps both files that share a name", async () => {
    const api = { getBlob: vi.fn(async () => new Blob(["x"])) } as unknown as BackendApi;
    const result = await buildAttachmentsZip(api, [att("1", "same.txt"), att("2", "same.txt")]);
    expect([...readZipNames(new Uint8Array(await result.zip!.arrayBuffer())).keys()]).toEqual([
      "same.txt",
      "same (2).txt",
    ]);
  });
});
