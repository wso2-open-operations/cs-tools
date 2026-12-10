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
import { assignToMePlan, incidentFromLaunchData, isIncidentEditor } from "./incidentAssign";

const ME = "11111111-1111-4111-8111-111111111111";
const OTHER = "22222222-2222-4222-8222-222222222222";
const INCIDENT_UUID = "3f2b8c1e-9a4d-4c7b-8e2f-1a2b3c4d5e6f";

describe("incidentFromLaunchData", () => {
  it("reads an incident UUID from an object", () => {
    expect(incidentFromLaunchData({ incidentId: INCIDENT_UUID })).toEqual({ kind: "id", id: INCIDENT_UUID });
  });

  it("reads an incident UUID from a JSON string", () => {
    expect(incidentFromLaunchData(JSON.stringify({ incidentId: INCIDENT_UUID }))).toEqual({
      kind: "id",
      id: INCIDENT_UUID,
    });
  });

  it("reads an incident number, normalised to upper case", () => {
    expect(incidentFromLaunchData({ incidentId: " inc0012345 " })).toEqual({ kind: "number", number: "INC0012345" });
  });

  it.each([null, undefined, "", "not json", 42, [], {}, { incidentId: 7 }, { incidentId: "../cases/1" }])(
    "ignores %j",
    (data) => {
      expect(incidentFromLaunchData(data)).toBeNull();
    },
  );
});

describe("isIncidentEditor", () => {
  it.each([["cs_engineer"], ["admin"], ["CS_ENGINEER", "viewer"]])("allows %j", (...roles) => {
    expect(isIncidentEditor(roles)).toBe(true);
  });

  it.each([[[]], [["viewer"]], [["security_team"]]])("rejects %j", (roles) => {
    expect(isIncidentEditor(roles)).toBe(false);
  });
});

describe("assignToMePlan", () => {
  it("assigns a NEW unassigned incident and starts it", () => {
    expect(assignToMePlan({ state: "NEW", assignedTo: null }, ME)).toEqual({
      kind: "assign",
      payload: { assignedEngineerId: ME, state: "IN_PROGRESS" },
    });
  });

  it.each(["IN_PROGRESS", "ON_HOLD", null] as const)(
    "assigns an unassigned %s incident without a state change",
    (state) => {
      expect(assignToMePlan({ state, assignedTo: null }, ME)).toEqual({
        kind: "assign",
        payload: { assignedEngineerId: ME },
      });
    },
  );

  it("reports an incident already assigned to the caller", () => {
    expect(assignToMePlan({ state: "IN_PROGRESS", assignedTo: { id: ME } }, ME)).toEqual({ kind: "mine" });
  });

  it("does not take over someone else's incident", () => {
    expect(assignToMePlan({ state: "NEW", assignedTo: { id: OTHER, name: "Jane" } }, ME)).toEqual({
      kind: "taken",
      assigneeName: "Jane",
    });
  });

  it.each(["RESOLVED", "CLOSED", "CANCELLED"] as const)("does nothing for a %s incident", (state) => {
    expect(assignToMePlan({ state, assignedTo: null }, ME)).toEqual({ kind: "finished" });
  });
});
