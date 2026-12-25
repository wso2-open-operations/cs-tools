/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const api = { get: vi.fn(), post: vi.fn(), patch: vi.fn(), del: vi.fn() };
vi.mock("@api/backend/client", () => ({
  useBackendApi: () => api,
  // Same (status, message) constructor as the real class, so the tests type-check
  // against it (tsc -b includes test files).
  BackendApiError: class extends Error {
    status: number;
    constructor(status: number, message: string) {
      super(message);
      this.status = status;
    }
  },
}));
vi.mock("@config/apiConfig", () => ({ apiConfig: { backendUrl: "https://example.test" } }));

import type { ABTAlertRule } from "../types";
import {
  useABTAlertRules,
  useCreateABTAlertRule,
  useDeleteABTAlertRule,
  useUpdateABTAlertRule,
} from "./useABTAlertRules";

function wrapper(qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })) {
  return ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

beforeEach(() => {
  api.get.mockReset();
  api.post.mockReset();
  api.patch.mockReset();
  api.del.mockReset();
});

const rule = (over: Partial<ABTAlertRule>): ABTAlertRule => ({
  id: "r1",
  team: { key: "draco", name: "Draco" },
  options: [{ kind: "case_new", severities: [], slaLevels: [] }],
  hasWebhook: true,
  updatedBy: "a@example.test",
  updatedOn: "2026-11-18T00:00:00Z",
  canEdit: true,
  ...over,
});

describe("changing a space", () => {
  // The list read after a change has not answered yet: Submit clears the
  // pending change and offers Edit again in that gap, so the cached list must
  // already hold the space as saved.
  async function setup() {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const before = { canView: true, rules: [rule({}), rule({ id: "r2" })], abtTeams: [], canManageEveryAbt: true };
    api.get.mockResolvedValueOnce(before).mockReturnValue(new Promise(() => {}));
    const { result } = renderHook(
      () => ({
        list: useABTAlertRules(),
        create: useCreateABTAlertRule(),
        update: useUpdateABTAlertRule(),
        remove: useDeleteABTAlertRule(),
      }),
      { wrapper: wrapper(qc) },
    );
    await waitFor(() => expect(result.current.list.isSuccess).toBe(true));
    return { qc, result };
  }
  const cached = (qc: QueryClient) =>
    (qc.getQueryData(["team-schedule", "abt-alerts", "rules"]) as { rules: ABTAlertRule[] }).rules;

  it("holds a changed space as saved once the change returns, before the list is read again", async () => {
    const { qc, result } = await setup();
    const saved = rule({ options: [{ kind: "case_wow", severities: [], slaLevels: [] }] });
    api.patch.mockResolvedValue(saved);
    await act(() => result.current.update.mutateAsync({ id: "r1", input: { options: saved.options } }));
    expect(cached(qc)).toEqual([saved, rule({ id: "r2" })]);
  });

  it("holds an added space, and drops a removed one, before the list is read again", async () => {
    const { qc, result } = await setup();
    const added = rule({ id: "r3", team: null });
    api.post.mockResolvedValue(added);
    await act(() => result.current.create.mutateAsync({ teamKey: "", options: added.options, webhookUrl: "x" }));
    expect(cached(qc).map((r) => r.id)).toEqual(["r1", "r2", "r3"]);
    api.del.mockResolvedValue(null);
    await act(() => result.current.remove.mutateAsync("r1"));
    expect(cached(qc).map((r) => r.id)).toEqual(["r2", "r3"]);
  });

  it("sends a No ABT space's scope as noAbt, and holds it as saved", async () => {
    const { qc, result } = await setup();
    const added = rule({ id: "r3", team: null, noAbt: true });
    api.post.mockResolvedValue(added);
    await act(() => result.current.create.mutateAsync({ noAbt: true, options: added.options, webhookUrl: "x" }));
    expect(api.post).toHaveBeenCalledWith("/team-schedule/abt-alerts/rules", {
      noAbt: true,
      options: added.options,
      webhookUrl: "x",
    });
    expect(cached(qc).find((r) => r.id === "r3")).toEqual(added);
    const moved = rule({ id: "r1", team: null, noAbt: true });
    api.patch.mockResolvedValue(moved);
    await act(() => result.current.update.mutateAsync({ id: "r1", input: { noAbt: true } }));
    expect(api.patch).toHaveBeenCalledWith("/team-schedule/abt-alerts/rules/r1", { noAbt: true });
    expect(cached(qc)[0]).toEqual(moved);
  });

  it("keeps a newer cached space when an older change answers late", async () => {
    const { qc, result } = await setup();
    let answer: (r: ABTAlertRule) => void = () => {};
    api.patch.mockReturnValue(new Promise((res) => (answer = res)));
    const late = rule({ options: [{ kind: "case_wow", severities: [], slaLevels: [] }], updatedOn: "2026-11-19T00:00:00Z" });
    let done: Promise<unknown> = Promise.resolve();
    act(() => {
      done = result.current.update.mutateAsync({ id: "r1", input: { options: late.options } });
    });
    // A newer copy of the space reached the cache while the change was out.
    const newer = rule({ options: [{ kind: "escalation", severities: [], slaLevels: [] }], updatedOn: "2026-11-20T00:00:00Z" });
    qc.setQueryData(["team-schedule", "abt-alerts", "rules"], (d: { rules: ABTAlertRule[] }) => ({
      ...d,
      rules: [newer, rule({ id: "r2" })],
    }));
    await act(async () => {
      answer(late);
      await done;
    });
    expect(cached(qc)[0]).toEqual(newer);
  });

  it("takes a change's answer over a cached space as old or with no time", async () => {
    const { qc, result } = await setup();
    const saved = rule({ options: [{ kind: "case_wow", severities: [], slaLevels: [] }], updatedOn: "" });
    api.patch.mockResolvedValue(saved);
    await act(() => result.current.update.mutateAsync({ id: "r1", input: { options: saved.options } }));
    expect(cached(qc)[0]).toEqual(saved);
    const later = rule({ updatedOn: "2026-11-21T00:00:00Z" });
    api.patch.mockResolvedValue(later);
    await act(() => result.current.update.mutateAsync({ id: "r1", input: { options: later.options } }));
    expect(cached(qc)[0]).toEqual(later);
  });

  it("leaves the list as it was when a change fails", async () => {
    const { qc, result } = await setup();
    api.patch.mockRejectedValue(new Error("boom"));
    await act(async () => {
      await expect(result.current.update.mutateAsync({ id: "r1", input: { webhookUrl: "x" } })).rejects.toThrow("boom");
    });
    expect(cached(qc)).toEqual([rule({}), rule({ id: "r2" })]);
    // Read again all the same: a change refused as made from an old copy (409)
    // is reopened from the latest space.
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2));
  });
});

describe("ABT space mutations", () => {
  it("drop a create's webhook URL from the mutation cache once nothing shows it", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    api.post.mockResolvedValue({ id: "r9", team: null, options: [] });
    const { result, unmount } = renderHook(() => useCreateABTAlertRule(), { wrapper: wrapper(qc) });
    await act(() =>
      result.current.mutateAsync({ teamKey: "", options: [], webhookUrl: "https://chat.googleapis.com/v1/spaces/S" }),
    );
    unmount();
    await waitFor(() => expect(qc.getMutationCache().getAll()).toHaveLength(0));
  });
});

describe("useABTAlertRules", () => {
  it("gives the spaces to a reader who may manage them", async () => {
    const data = { canView: true, rules: [], abtTeams: [{ key: "draco", name: "Draco" }], canManageEveryAbt: true };
    api.get.mockResolvedValue(data);
    const { result } = renderHook(() => useABTAlertRules(), { wrapper: wrapper() });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(api.get).toHaveBeenCalledWith("/team-schedule/abt-alerts/rules");
    expect(result.current.data).toEqual(data);
  });

  it("gives null, hiding the section, when entity-service says the reader may not view them", async () => {
    api.get.mockResolvedValue({ canView: false, rules: [], abtTeams: [], canManageEveryAbt: false });
    const { result } = renderHook(() => useABTAlertRules(), { wrapper: wrapper() });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toBeNull();
  });

  it.each([403, 404])("gives null, hiding the section, on a %i from the read", async (status) => {
    const { BackendApiError } = await import("@api/backend/client");
    api.get.mockRejectedValue(new BackendApiError(status, "refused"));
    const { result } = renderHook(() => useABTAlertRules(), { wrapper: wrapper() });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data).toBeNull();
  });

  it("fails on any other error, so the section can say it could not load", async () => {
    const { BackendApiError } = await import("@api/backend/client");
    api.get.mockRejectedValue(new BackendApiError(503, "down"));
    const { result } = renderHook(() => useABTAlertRules(), { wrapper: wrapper() });
    await waitFor(() => expect(result.current.isError).toBe(true));
  });
});
