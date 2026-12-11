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

import { renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { UIEvent } from "react";
import { useListboxLoadMore, type LoadMoreState } from "@components/listboxLoadMore";

function scrollEvent(scrollTop: number, scrollHeight = 1000, clientHeight = 280): UIEvent<HTMLElement> {
  return { currentTarget: { scrollTop, scrollHeight, clientHeight } } as unknown as UIEvent<HTMLElement>;
}

const props = (state: LoadMoreState) => renderHook(() => useListboxLoadMore(state, 20, "")).result.current;

describe("useListboxLoadMore", () => {
  it("is undefined for a search hook that does not page, so its listbox is unchanged", () => {
    expect(props({})).toBeUndefined();
  });

  it("fetches the next page once the list is scrolled to its end", () => {
    const fetchNextPage = vi.fn();
    const listbox = props({ hasNextPage: true, isFetchingNextPage: false, fetchNextPage });

    listbox?.onScroll(scrollEvent(0)); // far from the end
    expect(fetchNextPage).not.toHaveBeenCalled();

    listbox?.onScroll(scrollEvent(700)); // 1000 - 700 - 280 = 20px left
    expect(fetchNextPage).toHaveBeenCalledTimes(1);
  });

  it("does not fetch when there is no next page, or one is already loading", () => {
    const fetchNextPage = vi.fn();
    props({ hasNextPage: false, isFetchingNextPage: false, fetchNextPage })?.onScroll(scrollEvent(720));
    props({ hasNextPage: true, isFetchingNextPage: true, fetchNextPage })?.onScroll(scrollEvent(720));
    expect(fetchNextPage).not.toHaveBeenCalled();
  });

  it("gives the listbox a fixed height so the first page always overflows and can be scrolled", () => {
    expect(props({ fetchNextPage: vi.fn() })?.style).toEqual({ maxHeight: 280 });
  });
});
