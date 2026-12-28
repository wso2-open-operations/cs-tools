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

import { useMemo, useState } from "react";
import { useSearchProjectContacts } from "@features/csm-projects/api/useSearchProjectContacts";
import {
  NO_WATCH_LIST_EDITS,
  eligibleContactWatchers,
  resolveWatchList,
  securityContactWatchers,
  type WatchListEdits,
  type WatcherCandidate,
} from "@features/csm-cases/utils/createCaseWatchList";

export interface UseCreateWatchListOptions {
  /** Selected project id ("" when none). */
  projectId: string;
  /** Edits restored from a saved draft. */
  initialEdits?: WatchListEdits;
  /**
   * Which of the project's contacts pre-fill the list. "eligible" is the case
   * form's rule; "security" is every registered security contact, used by the
   * security report form.
   */
  prefill?: "eligible" | "security";
}

/**
 * Create-form watch list: pre-filled from the project's registered contacts,
 * then edited. Only the engineer's edits are state; the list is derived, so
 * contacts that load late still pre-fill and nothing the engineer removed or
 * added is overwritten. Shared by the case, service request, engagement and
 * security report create pages.
 */
export function useCreateWatchList({
  projectId,
  initialEdits,
  prefill = "eligible",
}: UseCreateWatchListOptions) {
  const contacts = useSearchProjectContacts(projectId || undefined);
  const [edits, setEdits] = useState<WatchListEdits>(initialEdits ?? NO_WATCH_LIST_EDITS);
  const prefilled = useMemo<WatcherCandidate[]>(
    () =>
      prefill === "security"
        ? securityContactWatchers(contacts.data)
        : eligibleContactWatchers(contacts.data),
    [contacts.data, prefill],
  );
  const watchers = useMemo(() => resolveWatchList(prefilled, edits), [prefilled, edits]);
  return {
    contacts,
    edits,
    setEdits,
    watchers,
    /** Emails for the create request's `watchList`; omit the key when empty. */
    watchListPayload: watchers.length > 0 ? { watchList: watchers.map((w) => w.email) } : {},
    noEligibleContacts: contacts.isSuccess && prefilled.length === 0,
    /** Hold submit until contacts load so pre-filled watchers are not silently dropped; a failed load does not block. */
    contactsLoading: contacts.isLoading,
    reset: () => setEdits(NO_WATCH_LIST_EDITS),
  };
}
