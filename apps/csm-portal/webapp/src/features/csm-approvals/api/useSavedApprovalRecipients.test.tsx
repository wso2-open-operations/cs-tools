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
import { useSavedApprovalRecipients } from "./useSavedApprovalRecipients";

const get = vi.fn();
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => ({ get }),
}));

const ID = "00000000-0000-0000-0000-00000000000a";

let client: QueryClient;

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

function latest(recipients: string[] | undefined) {
  return { requests: [{ id: "r1", entityType: "banner", entityId: ID, ccRecipients: recipients }], total: 1, limit: 1, offset: 0 };
}

describe("useSavedApprovalRecipients", () => {
  beforeEach(() => {
    get.mockReset();
    client = new QueryClient();
  });

  it("returns the newest request's company addresses, asking for that entity only", async () => {
    get.mockResolvedValue(latest(["a@wso2.com", "outsider@example.org", "b@choreolabs.com"]));
    const { result } = renderHook(() => useSavedApprovalRecipients("banner", ID, true), { wrapper });
    await waitFor(() => expect(result.current).toEqual(["a@wso2.com", "b@choreolabs.com"]));
    expect(get).toHaveBeenCalledWith(expect.stringContaining(`entityType=banner&entityId=${ID}&limit=1`));
  });

  it("is empty with no earlier request or no list on it", async () => {
    get.mockResolvedValue({ requests: [], total: 0, limit: 1, offset: 0 });
    const none = renderHook(() => useSavedApprovalRecipients("banner", ID, true), { wrapper });
    await waitFor(() => expect(get).toHaveBeenCalled());
    expect(none.result.current).toEqual([]);

    get.mockResolvedValue(latest(undefined));
    client = new QueryClient();
    const noList = renderHook(() => useSavedApprovalRecipients("announcement", ID, true), { wrapper });
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2));
    expect(noList.result.current).toEqual([]);
  });

  it("does not show the previous entity's people while the next one loads", async () => {
    const OTHER = "00000000-0000-0000-0000-00000000000b";
    get.mockResolvedValueOnce(latest(["a@wso2.com"]));
    const { result, rerender } = renderHook(({ id }) => useSavedApprovalRecipients("banner", id, true), {
      wrapper,
      initialProps: { id: ID },
    });
    await waitFor(() => expect(result.current).toEqual(["a@wso2.com"]));

    let finish: (v: unknown) => void = () => {};
    get.mockReturnValueOnce(new Promise((resolve) => (finish = resolve)));
    rerender({ id: OTHER });
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2));
    expect(result.current).toEqual([]);

    finish(latest(["b@wso2.com"]));
    await waitFor(() => expect(result.current).toEqual(["b@wso2.com"]));
  });

  it("makes no request while disabled or without an id", async () => {
    renderHook(() => useSavedApprovalRecipients("banner", ID, false), { wrapper });
    renderHook(() => useSavedApprovalRecipients("banner", undefined, true), { wrapper });
    await new Promise((r) => setTimeout(r, 20));
    expect(get).not.toHaveBeenCalled();
  });
});
