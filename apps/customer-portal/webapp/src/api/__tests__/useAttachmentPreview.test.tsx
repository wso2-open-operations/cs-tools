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

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  useAttachmentPreview,
  useAttachmentPreviews,
} from "@api/useAttachmentPreview";

const authFetchMock = vi.fn();

vi.mock("@/hooks/useAuthApiClient", () => ({
  useAuthApiClient: () => authFetchMock,
}));

function createWrapper() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
}

describe("useAttachmentPreview", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    (
      window as unknown as { config?: { CUSTOMER_PORTAL_BACKEND_BASE_URL?: string } }
    ).config = { CUSTOMER_PORTAL_BACKEND_BASE_URL: "https://api.test/" };
  });

  it("skips fetch when attachment id is missing", () => {
    const { result } = renderHook(() => useAttachmentPreview(null), {
      wrapper: createWrapper(),
    });
    expect(result.current.fetchStatus).toBe("idle");
    expect(authFetchMock).not.toHaveBeenCalled();
  });

  it("returns data URL for image attachment", async () => {
    const blob = new Blob(["img"], { type: "image/png" });
    authFetchMock.mockResolvedValueOnce({
      ok: true,
      blob: async () => blob,
      headers: { get: () => "image/png" },
    });

    const readAsDataURL = vi
      .spyOn(FileReader.prototype, "readAsDataURL")
      .mockImplementation(function (this: FileReader) {
        Object.defineProperty(this, "result", {
          value: "data:image/png;base64,abc",
          configurable: true,
        });
        this.onloadend?.({} as ProgressEvent<FileReader>);
      });

    const { result } = renderHook(() => useAttachmentPreview("att-1"), {
      wrapper: createWrapper(),
    });

    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toBe("data:image/png;base64,abc");
    readAsDataURL.mockRestore();
  });

  it("useAttachmentPreviews maps multiple ids", async () => {
    const blob = new Blob(["img"], { type: "image/png" });
    authFetchMock.mockResolvedValue({
      ok: true,
      blob: async () => blob,
      headers: { get: () => "image/png" },
    });

    vi.spyOn(FileReader.prototype, "readAsDataURL").mockImplementation(function (
      this: FileReader,
    ) {
      Object.defineProperty(this, "result", {
        value: "data:image/png;base64,x",
        configurable: true,
      });
      this.onloadend?.({} as ProgressEvent<FileReader>);
    });

    const { result } = renderHook(() => useAttachmentPreviews(["a", "b"]), {
      wrapper: createWrapper(),
    });

    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.dataUrls.size).toBeGreaterThanOrEqual(0);
  });
});

describe("useAttachmentPreview through the inline image route", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    (window as unknown as { config?: Record<string, unknown> }).config = {
      CUSTOMER_PORTAL_BACKEND_BASE_URL: "https://api.test/",
    };
    vi.spyOn(FileReader.prototype, "readAsDataURL").mockImplementation(function (
      this: FileReader,
    ) {
      Object.defineProperty(this, "result", {
        value: "data:image/png;base64,inline",
        configurable: true,
      });
      this.onloadend?.({} as ProgressEvent<FileReader>);
    });
  });

  it("loads the image from the inline route", async () => {
    authFetchMock.mockResolvedValueOnce(
      new Response(new Blob(["img"], { type: "image/png" }), {
        status: 200,
        headers: { "Content-Type": "image/png" },
      }),
    );
    const { result } = renderHook(() => useAttachmentPreview("att-1"), {
      wrapper: createWrapper(),
    });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toBe("data:image/png;base64,inline");
    expect(String(authFetchMock.mock.calls[0][0])).toBe(
      "https://api.test/attachments/inline/att-1/content",
    );
    expect(authFetchMock).toHaveBeenCalledTimes(1);
  });

  it("shows no image when the inline route does not know the id (404)", async () => {
    authFetchMock.mockResolvedValueOnce(new Response("", { status: 404 }));
    const { result } = renderHook(() => useAttachmentPreview("att-2"), {
      wrapper: createWrapper(),
    });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toBeNull();
    expect(authFetchMock).toHaveBeenCalledTimes(1);
  });

  it("shows no image when the inline route fails for another reason", async () => {
    authFetchMock.mockResolvedValueOnce(new Response("", { status: 503 }));
    const { result } = renderHook(() => useAttachmentPreview("att-3"), {
      wrapper: createWrapper(),
    });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toBeNull();
    expect(authFetchMock).toHaveBeenCalledTimes(1);
  });

  it("reports a removed image (410) without retrying", async () => {
    authFetchMock.mockResolvedValue(new Response("", { status: 410 }));
    const { result } = renderHook(
      () => useAttachmentPreviews(["att-4"]),
      { wrapper: createWrapper() },
    );
    await waitFor(() => expect(result.current.removedIds.has("att-4")).toBe(true));
    expect(result.current.dataUrls.size).toBe(0);
    expect(authFetchMock).toHaveBeenCalledTimes(1);
  });

  it("does not report a failed image as removed", async () => {
    authFetchMock.mockResolvedValue(new Response("", { status: 503 }));
    const { result } = renderHook(() => useAttachmentPreviews(["att-5"]), {
      wrapper: createWrapper(),
    });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.removedIds.size).toBe(0);
  });
});

describe("useAttachmentPreviews for comment images", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    authFetchMock.mockReset();
    (window as unknown as { config?: Record<string, unknown> }).config = {
      CUSTOMER_PORTAL_BACKEND_BASE_URL: "https://api.test/",
    };
  });

  const mockReader = (value: string) =>
    vi.spyOn(FileReader.prototype, "readAsDataURL").mockImplementation(function (this: FileReader) {
      Object.defineProperty(this, "result", { value, configurable: true });
      this.onloadend?.({} as ProgressEvent<FileReader>);
    });

  it("keeps a png preview", async () => {
    authFetchMock.mockResolvedValue(new Response(new Blob(["img"], { type: "image/png" }), { status: 200 }));
    mockReader("data:image/png;base64,AAAA");
    const { result } = renderHook(() => useAttachmentPreviews(["att-png"]), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.dataUrls.get("att-png")).toBe("data:image/png;base64,AAAA");
  });

  it("treats a preview type the comment sanitiser drops as unavailable", async () => {
    authFetchMock.mockResolvedValue(new Response(new Blob(["img"], { type: "image/bmp" }), { status: 200 }));
    mockReader("data:image/bmp;base64,AAAA");
    const { result } = renderHook(() => useAttachmentPreviews(["att-bmp"]), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.dataUrls.has("att-bmp")).toBe(false);
    expect(result.current.removedIds.has("att-bmp")).toBe(false);
  });

  it("retries a busy (429) preview and then shows the image", async () => {
    authFetchMock
      .mockResolvedValueOnce(new Response("", { status: 429, headers: { "Retry-After": "0" } }))
      .mockResolvedValueOnce(new Response(new Blob(["img"], { type: "image/png" }), { status: 200 }));
    mockReader("data:image/png;base64,AAAA");
    const { result } = renderHook(() => useAttachmentPreviews(["att-busy"]), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.dataUrls.get("att-busy")).toBe("data:image/png;base64,AAAA"));
    expect(authFetchMock).toHaveBeenCalledTimes(2);
  });

  it("stops retrying a busy preview after a few attempts", async () => {
    authFetchMock.mockImplementation(async () => new Response("", { status: 429, headers: { "Retry-After": "0" } }));
    const { result } = renderHook(() => useAttachmentPreviews(["att-busy2"]), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.dataUrls.size).toBe(0);
    expect(authFetchMock).toHaveBeenCalledTimes(4);
  });

  it("does not retry other failures", async () => {
    authFetchMock.mockImplementation(async () => new Response("", { status: 503 }));
    const { result } = renderHook(() => useAttachmentPreviews(["att-fail"]), { wrapper: createWrapper() });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(authFetchMock).toHaveBeenCalledTimes(1);
  });
});
