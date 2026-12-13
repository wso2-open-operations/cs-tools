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

import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { ApiQueryKeys } from "@constants/apiConstants";
import { useBackendApi } from "@api/backend/client";
import type { BeIncidentSmartIncident } from "@api/backend/types";

/**
 * The smart incident side of an incident (`GET /incidents/{id}/smart-incident`): what the AI grouped into it and
 * why, or the smart incidents its alerts were grouped into.
 */
export function useGetIncidentSmartIncident(
  incidentId: string | undefined,
): UseQueryResult<BeIncidentSmartIncident | null, Error> {
  const api = useBackendApi();
  return useQuery<BeIncidentSmartIncident | null, Error>({
    queryKey: [ApiQueryKeys.INCIDENT_SMART_INCIDENT, incidentId ?? ""],
    queryFn: () =>
      api.get<BeIncidentSmartIncident>(`/incidents/${encodeURIComponent(incidentId ?? "")}/smart-incident`),
    enabled: !!incidentId,
    staleTime: 30_000,
  });
}
