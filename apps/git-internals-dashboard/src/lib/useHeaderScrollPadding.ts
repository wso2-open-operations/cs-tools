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

import { useLayoutEffect, type RefObject } from "react";

/**
 * Keeps the page's scroll-padding-top equal to the sticky header's height
 * (which changes when the header wraps), so a focused or anchored element is
 * scrolled clear of it instead of landing underneath. A header that is not
 * sticky scrolls away and needs no padding.
 */
export function useHeaderScrollPadding(header: RefObject<HTMLElement | null>, sticky: boolean): void {
  useLayoutEffect(() => {
    const el = header.current;
    if (!el || !sticky) return;
    const root = document.documentElement;
    const apply = () => root.style.setProperty("scroll-padding-top", `${el.offsetHeight}px`);
    apply();
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(apply);
    observer?.observe(el);
    return () => {
      observer?.disconnect();
      root.style.removeProperty("scroll-padding-top");
    };
  }, [header, sticky]);
}
