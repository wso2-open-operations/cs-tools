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

import type { QueryClient } from "@tanstack/react-query";

/**
 * Which projects an internal user is looking at: only the ones they are a
 * contact of ("my"), every project as staff ("all"), or, read only, the projects
 * of the accounts they own ("owned").
 */
export type PortalView = "my" | "all" | "owned";

export const PORTAL_VIEW_HEADER = "x-portal-view";

// sessionStorage keeps the choice per browser tab and across a refresh, and
// project pages read it too, which a ?view= query on the hub URL could not.
const PORTAL_VIEW_KEY = "portal_view";

// Storage is best effort (it can be blocked or full). The choice is also kept in
// memory so a failed write never loses it; storage is read first, so a value
// written by another page load of this tab still wins.
let memoryView: PortalView | null = null;

function toPortalView(value: string | null): PortalView | null {
  return value === "my" || value === "all" || value === "owned" ? value : null;
}

/**
 * Reads the view picked in this browser tab.
 *
 * @returns {PortalView | null} The stored view, or null when none was picked.
 */
export function getStoredPortalView(): PortalView | null {
  try {
    return toPortalView(sessionStorage.getItem(PORTAL_VIEW_KEY)) ?? memoryView;
  } catch {
    return memoryView;
  }
}

/**
 * Remembers the view picked in this browser tab.
 *
 * @param {PortalView} view - The view to remember.
 */
export function setStoredPortalView(view: PortalView): void {
  memoryView = view;
  try {
    sessionStorage.setItem(PORTAL_VIEW_KEY, view);
  } catch {
    // Kept in memory above.
  }
  listeners.forEach((listener) => listener());
}

// Lets components re-render when the view changes (see usePortalView).
const listeners = new Set<() => void>();

/**
 * Subscribes to changes of the stored view; returns the unsubscribe function.
 *
 * @param {() => void} listener - Called after the view is set.
 * @returns {() => void} Unsubscribes the listener.
 */
export function subscribeToPortalView(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/**
 * Keeps the stored view to one the user is entitled to (the backend refuses
 * "all" for someone without it). When "My projects" is not offered, because
 * the user is no contact on any project, the first offered view is used.
 *
 * @param {string[] | undefined} allowedViews - The views from /users/me.
 * @returns {boolean} True when the stored view was removed or replaced.
 */
export function discardDisallowedPortalView(allowedViews?: string[]): boolean {
  const stored = getStoredPortalView();
  if (stored && allowedViews?.includes(stored)) return false;
  const first = allowedViews?.[0];
  const fallback = first && !allowedViews.includes("my") ? (toPortalView(first) ?? null) : null;
  if (!fallback && !stored) return false;
  memoryView = fallback;
  try {
    if (fallback) sessionStorage.setItem(PORTAL_VIEW_KEY, fallback);
    else sessionStorage.removeItem(PORTAL_VIEW_KEY);
  } catch {
    // Kept in memory above.
  }
  listeners.forEach((listener) => listener());
  return true;
}

/**
 * Refetches everything but the user: cached data belongs to the view that was left.
 *
 * @param {QueryClient} queryClient - The app's query client.
 */
export function resetViewQueries(queryClient: QueryClient): void {
  void queryClient.resetQueries({
    predicate: (query) => query.queryKey[0] !== "userDetails",
  });
}
