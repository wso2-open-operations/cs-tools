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

import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useProductForm } from "@features/project-details/components/deployments/useProductForm";
import { useGetProducts } from "@features/project-details/api/useGetProducts";
import { useSearchProductVersions } from "@features/project-details/api/useSearchProductVersions";
import { usePostDeploymentProduct } from "@features/project-details/api/usePostDeploymentProduct";

vi.mock("@features/project-details/api/useGetProducts");
vi.mock("@features/project-details/api/useSearchProductVersions");
vi.mock("@features/project-details/api/usePostDeploymentProduct");

const emptyPage = {
  data: { products: [], totalRecords: 0, offset: 0, limit: 10 },
  isLoading: false,
  isFetching: false,
  isError: false,
} as unknown as ReturnType<typeof useGetProducts>;

const lastQuery = () =>
  vi.mocked(useGetProducts).mock.calls.at(-1)?.[0]?.searchQuery;

describe("useProductForm search timing", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.clearAllMocks();
    vi.mocked(useGetProducts).mockReturnValue(emptyPage);
    vi.mocked(useSearchProductVersions).mockReturnValue({
      data: undefined,
      isLoading: false,
      isFetching: false,
    } as unknown as ReturnType<typeof useSearchProductVersions>);
    vi.mocked(usePostDeploymentProduct).mockReturnValue({
      mutateAsync: vi.fn(),
      isPending: false,
    } as unknown as ReturnType<typeof usePostDeploymentProduct>);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("applies a typed term only after the debounce, restarting it on each key", () => {
    const { result } = renderHook(() => useProductForm("dep-1", "proj-1"));
    act(() => result.current.handleProductSearchChange("i"));
    act(() => vi.advanceTimersByTime(200));
    act(() => result.current.handleProductSearchChange("id"));
    act(() => vi.advanceTimersByTime(200));
    expect(lastQuery()).toBe("");
    act(() => vi.advanceTimersByTime(100));
    expect(lastQuery()).toBe("id");
  });

  it("re-applies the same term when it is pasted again right after a clear", () => {
    const { result } = renderHook(() => useProductForm("dep-1", "proj-1"));
    act(() => result.current.handleProductSearchChange("ident"));
    act(() => vi.advanceTimersByTime(300));
    expect(lastQuery()).toBe("ident");

    // Clearing lifts the filter immediately, without waiting for the debounce.
    act(() => result.current.clearProductSearch());
    expect(lastQuery()).toBe("");

    // The same term again within 300 ms of the clear must filter again.
    act(() => result.current.handleProductSearchChange("ident"));
    act(() => vi.advanceTimersByTime(300));
    expect(lastQuery()).toBe("ident");
  });

  it("a clear cancels a term that is still waiting for its debounce", () => {
    const { result } = renderHook(() => useProductForm("dep-1", "proj-1"));
    act(() => result.current.handleProductSearchChange("ident"));
    act(() => vi.advanceTimersByTime(100));
    act(() => result.current.clearProductSearch());
    act(() => vi.advanceTimersByTime(1000));
    expect(lastQuery()).toBe("");
  });
});
