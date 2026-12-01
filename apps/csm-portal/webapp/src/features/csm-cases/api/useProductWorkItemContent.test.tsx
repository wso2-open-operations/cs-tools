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

import { renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiQueryKeys } from "@constants/apiConstants";

const getMock = vi.fn();
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get: getMock }),
}));

import { useProductWorkItem, commandDeliveredBetween } from "@features/csm-cases/api/useProductWorkItem";
import {
  contentErrorKind,
  productWorkItemContentKey,
  useProductWorkItemContent,
} from "@features/csm-cases/api/useProductWorkItemContent";
import type { ProductDiscussionDetail } from "@features/csm-cases/types/productWorkItems";

const CONTENT = {
  description: "d",
  descriptionEditedOn: null,
  issueInfo: null,
  conversation: [],
  conversationTotal: 0,
  conversationTruncated: false,
  fetchedOn: "2026-01-02T14:05:00Z",
  stale: false,
};
const DETAIL = {
  id: "wi-1",
  number: "PD1",
  title: "t",
  github: { owner: "o", repository: "r", issueNumber: 1, state: "OPEN" },
  linkState: "ACTIVE",
  commands: [],
  pendingComments: [],
};

function wrapperFor(qc: QueryClient) {
  return function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
  };
}

const newClient = () => new QueryClient({ defaultOptions: { queries: { retry: false } } });
const contentCalls = () => getMock.mock.calls.filter(([u]) => String(u).endsWith("/content")).length;

describe("useProductWorkItemContent", () => {
  beforeEach(() => {
    getMock.mockReset();
    getMock.mockImplementation(async (url: string) => (url.endsWith("/content") ? CONTENT : DETAIL));
  });

  it("reads /content, never polls, does not refetch on focus, and goes stale after 30 s", async () => {
    const qc = newClient();
    const { result } = renderHook(() => useProductWorkItemContent("wi-1"), { wrapper: wrapperFor(qc) });
    await waitFor(() => expect(result.current.data).toMatchObject(CONTENT));
    expect(getMock).toHaveBeenCalledWith("/product-work-items/wi-1/content");
    const options = qc.getQueryCache().find({ queryKey: productWorkItemContentKey("wi-1") })?.observers[0]?.options;
    expect(options?.refetchInterval).toBe(false);
    expect(options?.refetchOnWindowFocus).toBe(false);
    expect(options?.staleTime).toBe(30_000);
  });

  it("is disabled without an id", () => {
    renderHook(() => useProductWorkItemContent(undefined), { wrapper: wrapperFor(newClient()) });
    expect(getMock).not.toHaveBeenCalled();
  });

  it("turns a 404 (null) into an error", async () => {
    getMock.mockResolvedValue(null);
    const { result } = renderHook(() => useProductWorkItemContent("wi-1"), { wrapper: wrapperFor(newClient()) });
    await waitFor(() => expect(result.current.isError).toBe(true));
  });

  it("makes one request on a 503 even when the app default retries", async () => {
    getMock.mockRejectedValue(Object.assign(new Error("down"), { status: 503 }));
    const qc = new QueryClient({ defaultOptions: { queries: { retry: 2, retryDelay: 1 } } });
    const { result } = renderHook(() => useProductWorkItemContent("wi-1"), { wrapper: wrapperFor(qc) });
    await waitFor(() => expect(result.current.isError).toBe(true));
    await new Promise((r) => setTimeout(r, 50));
    expect(getMock).toHaveBeenCalledTimes(1);
  });

  it("is not requested while disabled (a dead link)", async () => {
    renderHook(() => useProductWorkItemContent("wi-1", false), { wrapper: wrapperFor(newClient()) });
    await new Promise((r) => setTimeout(r, 30));
    expect(getMock).not.toHaveBeenCalled();
  });

  it("stamps when the request that produced the data started", async () => {
    const before = Date.now();
    const { result } = renderHook(() => useProductWorkItemContent("wi-1"), { wrapper: wrapperFor(newClient()) });
    await waitFor(() => expect(result.current.data).toBeTruthy());
    expect(result.current.data?.clientRequestedAt).toBeGreaterThanOrEqual(before);
  });

  it("reads the error kind from errorCode, then from the status", () => {
    const e = (status: number, errorCode?: string) => ({ status, payload: errorCode ? { errorCode } : undefined });
    expect(contentErrorKind(e(409, "link_not_active"))).toBe("link_not_active");
    expect(contentErrorKind(e(404, "github_issue_not_found"))).toBe("not_found");
    expect(contentErrorKind(e(503, "github_unavailable"))).toBe("unavailable");
    expect(contentErrorKind(e(500, "other"))).toBe("unavailable");
    expect(contentErrorKind(e(409))).toBe("link_not_active");
    expect(contentErrorKind(new Error("x"))).toBe("unavailable");
  });

  it("refetches the content once when a re-open or a close is seen DELIVERED, and for a board move", async () => {
    for (const [kind, extra] of [
      ["SET_STATE", { targetState: "OPEN" }],
      ["SET_STATE", {}],
      ["SET_BOARD_STATUS", { targetStatus: "WAITING_ON_PRODUCT_TEAM" }],
    ] as const) {
      getMock.mockReset();
      let delivered = false;
      const command = (status: string) => ({ id: "c1", kind, status, attempts: 0, requestedBy: "u", createdOn: "x", ...extra });
      getMock.mockImplementation(async (url: string) =>
        url.endsWith("/content") ? CONTENT : { ...DETAIL, commands: [command(delivered ? "DELIVERED" : "PENDING")] },
      );
      const qc = newClient();
      const { result } = renderHook(
        () => ({ content: useProductWorkItemContent("wi-1"), detail: useProductWorkItem("wi-1") }),
        { wrapper: wrapperFor(qc) },
      );
      await waitFor(() => expect(result.current.detail.data?.commands?.[0]?.status).toBe("PENDING"));
      await waitFor(() => expect(result.current.content.data).toBeTruthy());
      expect(contentCalls()).toBe(1);
      delivered = true;
      await qc.invalidateQueries({ queryKey: [ApiQueryKeys.CSM_PRODUCT_WORK_ITEM, "wi-1"] });
      await waitFor(() => expect(contentCalls()).toBe(2));
      // a further detail read with nothing new does not read the content again
      await qc.invalidateQueries({ queryKey: [ApiQueryKeys.CSM_PRODUCT_WORK_ITEM, "wi-1"] });
      await new Promise((r) => setTimeout(r, 20));
      expect(contentCalls()).toBe(2);
    }
  });

  it("keeps its key outside the detail's key prefix, so the detail's invalidation does not refetch it", async () => {
    const qc = newClient();
    const { result } = renderHook(
      () => ({ content: useProductWorkItemContent("wi-1"), detail: useProductWorkItem("wi-1") }),
      { wrapper: wrapperFor(qc) },
    );
    await waitFor(() => expect(result.current.content.data).toBeTruthy());
    await waitFor(() => expect(result.current.detail.data).toBeTruthy());
    expect(contentCalls()).toBe(1);
    await qc.invalidateQueries({ queryKey: [ApiQueryKeys.CSM_PRODUCT_WORK_ITEM, "wi-1"] });
    await qc.invalidateQueries({ queryKey: [ApiQueryKeys.CSM_PRODUCT_WORK_ITEM] });
    expect(contentCalls()).toBe(1);
    expect(getMock.mock.calls.filter(([u]) => !String(u).endsWith("/content")).length).toBeGreaterThan(1);
  });
});

describe("commandDeliveredBetween", () => {
  const withCommands = (over: Partial<ProductDiscussionDetail>): ProductDiscussionDetail =>
    ({ ...DETAIL, ...over }) as ProductDiscussionDetail;
  const command = (id: string, status: string) =>
    ({ id, kind: "ADD_COMMENT", status, attempts: 0, requestedBy: "u", createdOn: "x" }) as never;

  it("is true when a command seen as pending or failed is delivered", () => {
    expect(
      commandDeliveredBetween(
        withCommands({ commands: [command("a", "PENDING")] }),
        withCommands({ commands: [command("a", "DELIVERED")] }),
      ),
    ).toBe(true);
    expect(
      commandDeliveredBetween(
        withCommands({ commands: [command("a", "FAILED")] }),
        withCommands({ commands: [command("a", "DELIVERED")] }),
      ),
    ).toBe(true);
  });

  it("is true when only a pending comment of the command was seen", () => {
    expect(
      commandDeliveredBetween(
        withCommands({ pendingComments: [{ commandId: "a", body: "b", author: "u", createdOn: "x", status: "PENDING" }] }),
        withCommands({ commands: [command("a", "DELIVERED")] }),
      ),
    ).toBe(true);
  });

  it("is false for an already delivered command, a command never seen, a still pending one, or no earlier data", () => {
    const delivered = withCommands({ commands: [command("a", "DELIVERED")] });
    expect(commandDeliveredBetween(delivered, delivered)).toBe(false);
    expect(commandDeliveredBetween(withCommands({}), delivered)).toBe(false);
    expect(
      commandDeliveredBetween(
        withCommands({ commands: [command("a", "PENDING")] }),
        withCommands({ commands: [command("a", "PENDING")] }),
      ),
    ).toBe(false);
    expect(commandDeliveredBetween(undefined, delivered)).toBe(false);
    expect(commandDeliveredBetween(delivered, null)).toBe(false);
  });
});
