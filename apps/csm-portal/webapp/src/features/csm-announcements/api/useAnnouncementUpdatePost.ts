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

import { useMemo } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";
import { ApiQueryKeys } from "@constants/apiConstants";
import type { AnnouncementRequestUpdate } from "@features/csm-announcements/types/announcementRequests";

export interface AnnouncementUpdatePost {
  /** Rejects (409) when someone else is posting this follow-up, or it is not approved. */
  claim: (requestId: string, updateId: string) => Promise<AnnouncementRequestUpdate>;
  /** Best effort: a claim nobody releases lapses on its own after a while. */
  release: (requestId: string, updateId: string) => Promise<void>;
  /** Records one case the comment was just posted to, so a later poster skips it. */
  recordDelivery: (requestId: string, updateId: string, caseId: string) => Promise<void>;
  /** Records that the comments went out; the follow-up becomes `posted`. */
  markPosted: (requestId: string, updateId: string) => Promise<AnnouncementRequestUpdate>;
}

const updatePath = (requestId: string, updateId: string): string =>
  `/announcement-requests/${encodeURIComponent(requestId)}/updates/${encodeURIComponent(updateId)}`;

/**
 * The server side of posting an approved follow-up: the claim taken before the
 * browser posts any comment (so two people cannot post it at once), and the
 * record that it was posted.
 */
export function useAnnouncementUpdatePost(): AnnouncementUpdatePost {
  const api = useBackendApi();
  const queryClient = useQueryClient();
  return useMemo(
    () => ({
      claim: (requestId, updateId) =>
        api.post<Record<string, never>, AnnouncementRequestUpdate>(`${updatePath(requestId, updateId)}/post-claim`, {}),
      release: async (requestId, updateId) => {
        try {
          await api.delete(`${updatePath(requestId, updateId)}/post-claim`);
        } catch {
          // The claim lapses by itself; a failed release must not fail the post.
        }
      },
      recordDelivery: async (requestId, updateId, caseId) => {
        await api.post<{ caseIds: string[] }, AnnouncementRequestUpdate>(`${updatePath(requestId, updateId)}/deliveries`, {
          caseIds: [caseId],
        });
      },
      markPosted: async (requestId, updateId) => {
        const posted = await api.post<Record<string, never>, AnnouncementRequestUpdate>(`${updatePath(requestId, updateId)}/posted`, {});
        void queryClient.invalidateQueries({ queryKey: [ApiQueryKeys.ANNOUNCEMENT_REQUEST_UPDATES, requestId] });
        return posted;
      },
    }),
    [api, queryClient],
  );
}
