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

import { useSyncExternalStore } from "react";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";

export type ProjectsView = "mine" | "all";

const STORAGE_KEY = "projects-view";
const listeners = new Set<() => void>();

// Storage is best effort (it can be blocked or full). The pick is also kept in
// memory so a failed write never loses it. Storage is read first, so a value
// written by another page load of this tab still wins, except the value that was
// already there when a write failed: that one is stale, and the pick in memory
// is newer.
let memoryView: ProjectsView | null = null;
let staleStored: string | null | undefined; // undefined: the last write succeeded

/** The staff choice between "My projects" and "All projects"; null until they pick. */
function readView(): ProjectsView | null {
  try {
    const stored = sessionStorage.getItem(STORAGE_KEY);
    if (staleStored !== undefined && stored === staleStored) return memoryView;
    return stored === "mine" || stored === "all" ? stored : memoryView;
  } catch {
    return memoryView;
  }
}

export function setProjectsView(view: ProjectsView): void {
  memoryView = view;
  try {
    sessionStorage.setItem(STORAGE_KEY, view);
    staleStored = undefined;
  } catch {
    // Kept in memory above, so the choice lasts until reload. Remember what
    // storage held, so that value does not override this pick.
    try {
      staleStored = sessionStorage.getItem(STORAGE_KEY);
    } catch {
      staleStored = null;
    }
  }
  listeners.forEach((l) => l());
}

/** Forgets the pick, so the next read falls back to the default view. */
export function clearProjectsView(): void {
  memoryView = null;
  staleStored = undefined;
  try {
    sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    // nothing stored to remove
  }
  listeners.forEach((l) => l());
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/**
 * The view staff have picked, and whether they get the choice at all. Only an
 * internal user in the staff groups can see every project, so only they do.
 * Everyone else always sees what the server allows and gets "all". Until staff
 * pick, they start on "mine" when they are a contact of any project, else on
 * "all" so the list is not empty.
 */
export function useProjectsView(): { view: ProjectsView; canChoose: boolean; scope: "mine" | undefined } {
  const { data } = useGetUserDetails();
  const stored = useSyncExternalStore(subscribe, readView, () => null);
  const canChoose = data?.canViewAllProjects === true;
  const fallback: ProjectsView = (data?.contactProjectIds?.length ?? 0) > 0 ? "mine" : "all";
  const view = canChoose ? (stored ?? fallback) : "all";
  return { view, canChoose, scope: view === "mine" ? "mine" : undefined };
}
