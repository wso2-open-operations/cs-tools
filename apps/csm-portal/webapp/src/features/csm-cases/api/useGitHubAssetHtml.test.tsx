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

const getBlobMock = vi.fn();
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ getBlob: getBlobMock }),
}));
const accessMock = vi.fn(() => ({ canDownloadAttachment: true }));
vi.mock("@context/current-user/usePortalAccess", () => ({
  usePortalAccess: () => accessMock(),
}));

// Imported after the mocks above so the module picks them up.
import { useGitHubAssetHtml } from "@features/csm-cases/api/useGitHubAssetHtml";

const UUID = "0123abcd-0123-4abc-8def-0123456789ab";
const IMG = `https://github.com/user-attachments/assets/${UUID}`;
const HTML = `<p><img src="${IMG}" alt="shot"></p>`;
const PROXY = `/product-work-items/wi-1/github-assets?url=${encodeURIComponent(IMG)}`;

function wrapper({ children }: { children: ReactNode }) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

describe("useGitHubAssetHtml", () => {
  beforeEach(() => {
    getBlobMock.mockReset();
    accessMock.mockReturnValue({ canDownloadAttachment: true });
  });

  it("returns the input and requests nothing without a work item", async () => {
    const { result } = renderHook(() => useGitHubAssetHtml(HTML, undefined), { wrapper });
    await new Promise((r) => setTimeout(r, 20));
    expect(result.current.html).toBe(HTML);
    expect(getBlobMock).not.toHaveBeenCalled();
  });

  it("loads an image through the proxy and shows it as a data URL", async () => {
    getBlobMock.mockResolvedValue(new Blob(["png-bytes"], { type: "image/png" }));
    const { result } = renderHook(() => useGitHubAssetHtml(HTML, "wi-1"), { wrapper });
    expect(result.current.html).toContain("Loading image: shot");
    await waitFor(() => expect(result.current.html).toContain('src="data:image/png;base64,'));
    expect(getBlobMock).toHaveBeenCalledWith(PROXY);
    expect(result.current.html).not.toContain(IMG);
  });

  it("shows a response that is not a displayable image as unavailable", async () => {
    getBlobMock.mockResolvedValue(new Blob(["<svg/>"], { type: "image/svg+xml" }));
    const { result } = renderHook(() => useGitHubAssetHtml(HTML, "wi-1"), { wrapper });
    // Not a client error, so it is tried once more before giving up.
    await waitFor(() => expect(result.current.html).toContain("Image unavailable"), { timeout: 4000 });
    expect(result.current.html).not.toContain("data:image/svg");
  });

  it("requests nothing and shows every image as unavailable without download permission", async () => {
    accessMock.mockReturnValue({ canDownloadAttachment: false });
    const { result } = renderHook(() => useGitHubAssetHtml(HTML, "wi-1"), { wrapper });
    expect(result.current.html).toContain("Image unavailable");
    await new Promise((r) => setTimeout(r, 20));
    expect(getBlobMock).not.toHaveBeenCalled();
  });

  it("does not retry a client error", async () => {
    getBlobMock.mockRejectedValue(Object.assign(new Error("gone"), { status: 404 }));
    const { result } = renderHook(() => useGitHubAssetHtml(HTML, "wi-1"), { wrapper });
    await waitFor(() => expect(result.current.html).toContain("Image unavailable"));
    expect(getBlobMock).toHaveBeenCalledTimes(1);
  });

  it("retries a server error once", async () => {
    getBlobMock.mockRejectedValue(Object.assign(new Error("boom"), { status: 502 }));
    const { result } = renderHook(() => useGitHubAssetHtml(HTML, "wi-1"), { wrapper });
    await waitFor(() => expect(result.current.html).toContain("Image unavailable"), { timeout: 4000 });
    expect(getBlobMock).toHaveBeenCalledTimes(2);
  });
});
