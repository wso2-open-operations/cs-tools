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
import { useBackendApi } from "@api/backend/client";
import type { AnnouncementRequest } from "@features/csm-announcements/types/announcementRequests";

export interface PublishClaim {
  /** Rejects (409) when someone else is already sending this announcement. Resolves with the request as it is now. */
  claim: (id: string) => Promise<AnnouncementRequest>;
  /** Best effort: a claim nobody releases lapses on its own after a while. */
  release: (id: string) => Promise<void>;
}

/**
 * `POST` / `DELETE /announcement-requests/{id}/publish-claim` — the server-side
 * claim taken before the browser creates any cases for an announcement. It is
 * the same claim the scheduled publish takes, so a person's send and the
 * scheduled one exclude each other too. Without it two people who open the
 * publish dialog at once would each create a case for every project.
 */
export function usePublishClaim(): PublishClaim {
  const api = useBackendApi();
  return useMemo(
    () => ({
      claim: (id: string): Promise<AnnouncementRequest> =>
        api.post<Record<string, never>, AnnouncementRequest>(`/announcement-requests/${encodeURIComponent(id)}/publish-claim`, {}),
      release: async (id: string): Promise<void> => {
        try {
          await api.delete(`/announcement-requests/${encodeURIComponent(id)}/publish-claim`);
        } catch {
          // The claim lapses by itself; a failed release must not fail the send.
        }
      },
    }),
    [api],
  );
}
