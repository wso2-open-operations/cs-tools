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

import type { BackendApi } from "@api/backend/client";
import type {
  BeOutage,
  BeSearchOutagesPayload,
  BeSearchOutagesResponse,
} from "@api/backend/types";

/** Most open outages one incident is expected to have; the search is paged at the backend's cap. */
const OPEN_OUTAGES_PAGE_LIMIT = 50;

/**
 * The incident's outages that are still open (no end time), read fresh.
 *
 * `beginFrom` is set far back on purpose: the search otherwise looks back six
 * months only, and an outage left open for longer than that is exactly the one
 * that must not be missed when the incident is ended.
 */
export async function fetchOpenIncidentOutages(
  api: Pick<BackendApi, "post">,
  incidentId: string,
): Promise<BeOutage[]> {
  const response = await api.post<BeSearchOutagesPayload, BeSearchOutagesResponse>("/outages/search", {
    filters: { incidentIds: [incidentId], statuses: ["in_progress"], beginFrom: "2000-01-01 00:00:00" },
    sortBy: { field: "begin", order: "asc" },
    pagination: { offset: 0, limit: OPEN_OUTAGES_PAGE_LIMIT },
  });
  return response.outages ?? [];
}
