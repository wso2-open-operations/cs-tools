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

import { useMemo } from "react";
import { useQueries } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import { ApiQueryKeys } from "@constants/apiConstants";
import { usePortalAccess } from "@context/current-user/usePortalAccess";
import {
  collectGitHubImageUrls,
  githubAssetProxyPath,
  rewriteGitHubAssetHtml,
  type GitHubAssetState,
} from "@features/csm-cases/utils/githubAssets";

const IMAGE_TYPES = new Set(["image/png", "image/jpeg", "image/gif", "image/webp"]);

function blobToDataUrl(blob: Blob): Promise<string | null> {
  return new Promise((resolve) => {
    const reader = new FileReader();
    reader.onloadend = () => {
      const result = reader.result;
      resolve(typeof result === "string" ? result : null);
    };
    reader.onerror = () => resolve(null);
    reader.readAsDataURL(blob);
  });
}

function isClientError(err: unknown): boolean {
  const status = (err as { status?: unknown } | null)?.status;
  return typeof status === "number" && status >= 400 && status < 500;
}

/**
 * Fetches the GitHub-hosted images referenced in a product discussion body
 * through the authenticated backend proxy and rewrites the HTML so each shows
 * the image, a per-image placeholder while loading, or an "Image unavailable"
 * note. File attachments become chips linking to GitHub.
 *
 * Decision: results are cached by react-query as data URLs (as
 * `useResolvedInlineImageHtml` does), not object URLs, so no URL can be
 * revoked while another bubble still shows it.
 *
 * With no `workItemId` the input is returned unchanged and nothing is
 * requested. Without `canDownloadAttachment` no request is made and every
 * image shows as unavailable.
 */
export function useGitHubAssetHtml(
  html: string,
  workItemId: string | undefined,
): { html: string } {
  const api = useBackendApi();
  const { canDownloadAttachment } = usePortalAccess();
  const urls = useMemo(() => (workItemId ? collectGitHubImageUrls(html) : []), [html, workItemId]);

  const queries = useQueries({
    queries: urls.map((url) => ({
      queryKey: [ApiQueryKeys.CSM_PRODUCT_WORK_ITEM_ASSET, workItemId, url],
      queryFn: async (): Promise<string> => {
        const blob = await api.getBlob(githubAssetProxyPath(workItemId as string, url));
        const type = (blob.type || "").split(";")[0].trim().toLowerCase();
        if (!IMAGE_TYPES.has(type)) throw new Error("Not a displayable image");
        const dataUrl = await blobToDataUrl(blob);
        if (!dataUrl) throw new Error("Could not read image");
        return dataUrl;
      },
      enabled: !!workItemId && canDownloadAttachment,
      // Equal: a longer staleTime than gcTime is never reached (an unobserved image
      // is dropped first), and 10 minutes bounds how long the base64 data sits in memory.
      staleTime: 10 * 60_000,
      gcTime: 10 * 60_000,
      retry: (failureCount: number, err: unknown) => failureCount < 1 && !isClientError(err),
    })),
  });

  const states = new Map<string, GitHubAssetState>();
  urls.forEach((url, i) => {
    const q = queries[i];
    if (!canDownloadAttachment || q?.isError) states.set(url, "error");
    else if (q?.data) states.set(url, q.data);
    else states.set(url, "loading");
  });
  // A cheap key for the memo: never the data URLs themselves (megabytes per render).
  const stateKey = urls
    .map((url, i) => {
      const q = queries[i];
      return `${url}=${canDownloadAttachment ? `${q?.status}:${q?.dataUpdatedAt}` : "off"}`;
    })
    .join("|");

  const out = useMemo(
    () => (workItemId ? rewriteGitHubAssetHtml(html, states) : html),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [html, workItemId, stateKey],
  );
  return { html: out };
}
