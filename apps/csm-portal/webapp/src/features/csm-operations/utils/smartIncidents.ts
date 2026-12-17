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

import type { BeIncidentSmartIncident } from "@api/backend/types";
import { isIncidentOpen } from "@features/csm-operations/utils/incidents";
import { sreAlertIncidentState } from "@features/csm-operations/utils/sreAlerts";

/** An incident a smart incident's alerts raised. */
export interface SmartLinkedIncident {
  id: string;
  number: string;
}

/**
 * The open incidents a smart incident's alerts raised, each once, in the order of their first alert: the ones
 * entity-service resolves with the smart incident (the same rule as an open child incident). Never the smart incident
 * itself. Empty when the incident is not a smart incident.
 */
export function openSmartLinkedIncidents(
  data: BeIncidentSmartIncident | null | undefined,
  selfId: string,
): SmartLinkedIncident[] {
  const members = data?.smartIncident?.members ?? [];
  const seen = new Set<string>([selfId]);
  const out: SmartLinkedIncident[] = [];
  for (const m of members) {
    if (!m.incidentId || seen.has(m.incidentId)) continue;
    seen.add(m.incidentId);
    if (!isIncidentOpen(sreAlertIncidentState(m.incidentState))) continue;
    out.push({ id: m.incidentId, number: m.incidentNumber || m.incidentId });
  }
  return out;
}

/** A 0-100 confidence as shown: "80%". */
export function smartConfidenceLabel(score: number): string {
  const n = Math.max(0, Math.min(100, Math.round(score)));
  return `${n}%`;
}
