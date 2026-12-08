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

import { describe, expect, it } from "vitest";
import type { BeIncidentSmartIncident, BeSmartIncidentMember } from "@api/backend/types";
import { openSmartLinkedIncidents, smartConfidenceLabel } from "@features/csm-operations/utils/smartIncidents";

const SELF = "11111111-1111-4111-8111-111111111111";

function member(n: number, incidentId?: string, incidentState?: string): BeSmartIncidentMember {
  return {
    alertId: `a-${n}`,
    alertNumber: `ALT00000000${n}`,
    source: "Grafana",
    metricName: "cpu",
    severity: "critical",
    receivedOn: "2026-12-01T10:00:00Z",
    incidentId,
    incidentNumber: incidentId ? `INC00${n}` : undefined,
    incidentState,
  };
}

function smart(members: BeSmartIncidentMember[]): BeIncidentSmartIncident {
  return {
    incidentId: SELF,
    partOf: [],
    smartIncident: {
      title: "t",
      summary: "s",
      reasoning: "r",
      aiGenerated: true,
      leftover: false,
      mode: "on",
      analysisStatus: "SUCCEEDED",
      service: "checkout",
      environment: "prod",
      windowStart: "2026-12-01T10:00:00Z",
      windowEnd: "2026-12-01T10:02:00Z",
      rootCauses: [],
      members,
    },
  };
}

describe("openSmartLinkedIncidents", () => {
  it("lists each open incident once, in the order of its first alert", () => {
    const data = smart([member(1, "inc-b", "NEW"), member(2, "inc-a", "IN_PROGRESS"), member(3, "inc-b", "NEW")]);
    expect(openSmartLinkedIncidents(data, SELF)).toEqual([
      { id: "inc-b", number: "INC001" },
      { id: "inc-a", number: "INC002" },
    ]);
  });

  it("keeps New and On Hold, leaves out Resolved, Closed and Cancelled (either spelling)", () => {
    const data = smart([
      member(1, "i1", "ON_HOLD"),
      member(2, "i2", "RESOLVED"),
      member(3, "i3", "CLOSED"),
      member(4, "i4", "CANCELLED"),
      member(5, "i5", "CANCELED"),
      member(6, "i6", "NEW"),
    ]);
    expect(openSmartLinkedIncidents(data, SELF).map((i) => i.id)).toEqual(["i1", "i6"]);
  });

  it("never names the smart incident itself, nor an alert with no incident", () => {
    const data = smart([member(1, SELF, "NEW"), member(2)]);
    expect(openSmartLinkedIncidents(data, SELF)).toEqual([]);
  });

  it("is empty for an incident that is not a smart incident, or no data", () => {
    expect(openSmartLinkedIncidents({ incidentId: SELF, smartIncident: null, partOf: [] }, SELF)).toEqual([]);
    expect(openSmartLinkedIncidents(undefined, SELF)).toEqual([]);
    expect(openSmartLinkedIncidents(null, SELF)).toEqual([]);
  });
});

describe("smartConfidenceLabel", () => {
  it("rounds and clamps to 0-100", () => {
    expect(smartConfidenceLabel(79.6)).toBe("80%");
    expect(smartConfidenceLabel(-3)).toBe("0%");
    expect(smartConfidenceLabel(140)).toBe("100%");
  });
});
