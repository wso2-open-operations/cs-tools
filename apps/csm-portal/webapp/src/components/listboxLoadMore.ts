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

import type { CSSProperties, UIEvent } from "react";

/** Paging state a search hook can return so its picker loads the next page on scroll. */
export interface LoadMoreState {
  hasNextPage?: boolean;
  isFetchingNextPage?: boolean;
  fetchNextPage?: () => void;
}

/** How close to the end of the listbox, in px, a scroll has to get before the next page is fetched. */
const NEAR_END_PX = 80;

/**
 * Fixed height rather than the popper's default 40vh, so the listbox is
 * scrollable as soon as the first page lands, on any screen size. A tall
 * viewport could otherwise fit the whole first page with room to spare, so
 * nothing would overflow, no scroll event would fire, and the picker would
 * look capped at one page.
 */
const LISTBOX_MAX_HEIGHT = 280;

/**
 * The Autocomplete `slotProps.listbox` that loads the next page when the user
 * scrolls near the bottom. `undefined` for a hook that does not page, so those
 * pickers keep their default listbox.
 */
export function listboxLoadMoreProps({
  hasNextPage,
  isFetchingNextPage,
  fetchNextPage,
}: LoadMoreState): { onScroll: (event: UIEvent<HTMLElement>) => void; style: CSSProperties } | undefined {
  if (!fetchNextPage) return undefined;
  return {
    onScroll: (event) => {
      const el = event.currentTarget;
      if (hasNextPage && !isFetchingNextPage && el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_END_PX) {
        fetchNextPage();
      }
    },
    style: { maxHeight: LISTBOX_MAX_HEIGHT },
  };
}
