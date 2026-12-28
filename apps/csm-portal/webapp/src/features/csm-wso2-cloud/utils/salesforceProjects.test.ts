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
import {
  pickUpgradeProject,
  projectLabel,
  projectTakenBy,
  sameSalesforceId,
} from "@features/csm-wso2-cloud/utils/salesforceProjects";
import type { CloudSalesforceProject } from "@features/csm-wso2-cloud/types/wso2Cloud";

const ORG = "6b1f0c2e-8f6b-4f0a-9d5c-5b1f2a3c4d5e";
const free: CloudSalesforceProject = { id: "a0P000000000001EAA", name: "Cloud Support", key: "ACMECLOUD" };
const second: CloudSalesforceProject = { id: "a0P000000000002EAA", name: "Second" };
const taken: CloudSalesforceProject = {
  id: "a0P000000000003EAA",
  name: "Taken",
  organization: { organizationId: "11111111-2222-4333-8444-555555555555", handle: "acme-prod" },
};
const mine: CloudSalesforceProject = {
  id: "a0P000000000004EAA",
  name: "Mine",
  organization: { organizationId: ORG.toUpperCase() },
};

describe("salesforce projects", () => {
  it("compares 15- and 18-character ids", () => {
    expect(sameSalesforceId("a0P000000000001", "a0P000000000001EAA")).toBe(true);
    expect(sameSalesforceId("a0P000000000001EAA", "a0P000000000002EAA")).toBe(false);
    expect(sameSalesforceId(undefined, "x")).toBe(false);
  });

  it("compares Ids as Salesforce does", () => {
    // a0P0000000000abEAA is a0P0000000000ab's 18-character form, a0P0000000000AbEAI another record's.
    expect(sameSalesforceId("a0P0000000000ab", "a0P0000000000abEAA")).toBe(true);
    expect(sameSalesforceId("a0P0000000000abEAA", "a0p0000000000abeaa")).toBe(true);
    expect(sameSalesforceId("a0P0000000000abEAA", "A0P0000000000ABEAA")).toBe(true);
    expect(sameSalesforceId("a0P0000000000ab", "a0p0000000000abeaa")).toBe(true);
    expect(sameSalesforceId("a0P0000000000ab", "a0P0000000000AB")).toBe(false);
    expect(sameSalesforceId("a0P0000000000ab", "a0P0000000000AbEAI")).toBe(false);
    expect(sameSalesforceId("a0P0000000000abEAA", "a0P0000000000AbEAI")).toBe(false);
    expect(sameSalesforceId("short", "SHORT")).toBe(false);
  });

  it("names the other organisation a project is linked to", () => {
    expect(projectTakenBy(taken, ORG)).toBe("acme-prod");
    expect(projectTakenBy(mine, ORG)).toBeUndefined();
    expect(projectTakenBy(free, ORG)).toBeUndefined();
  });

  it("never reads a project linked elsewhere with a blank handle as free", () => {
    const blank = { ...taken, organization: { ...taken.organization!, handle: "" } };
    expect(projectTakenBy(blank, ORG)).toBe(taken.organization!.organizationId);
    expect(pickUpgradeProject({ projects: [blank], organizationId: ORG })).toEqual({ fixed: false });
  });

  it("labels a project by name and key", () => {
    expect(projectLabel(free)).toBe("Cloud Support (ACMECLOUD)");
    expect(projectLabel({ id: "a0P1" })).toBe("a0P1");
  });

  it("the organisation's own project wins and is fixed", () => {
    expect(
      pickUpgradeProject({ projects: [free, second], organizationId: ORG, choice: second.id, recordProjectId: "a0P000000000001" }),
    ).toEqual({ projectId: free.id, fixed: true });
  });

  it("never picks another project when the record's project cannot be offered", () => {
    // Not among the account's projects read here (past the read cap, or another account's).
    expect(
      pickUpgradeProject({ projects: [second], organizationId: ORG, choice: second.id, recordProjectId: "a0P000000000009" }),
    ).toEqual({ fixed: true, recordProjectUnavailable: "a0P000000000009" });
    // Linked to another organisation.
    expect(pickUpgradeProject({ projects: [taken, second], organizationId: ORG, recordProjectId: taken.id })).toEqual({
      fixed: true,
      recordProjectUnavailable: taken.id,
    });
    // A different project whose Id differs only in case is not the record's.
    expect(
      pickUpgradeProject({
        projects: [{ id: "a0P0000000000AbEAI", name: "Other" }],
        organizationId: ORG,
        recordProjectId: "a0P0000000000ab",
      }),
    ).toEqual({ fixed: true, recordProjectUnavailable: "a0P0000000000ab" });
  });

  it("takes the choice while it is still a free project", () => {
    expect(pickUpgradeProject({ projects: [free, second], organizationId: ORG, choice: second.id })).toEqual({
      projectId: second.id,
      fixed: false,
    });
    expect(pickUpgradeProject({ projects: [free, second, taken], organizationId: ORG, choice: taken.id })).toEqual({
      fixed: false,
    });
  });

  it("preselects the only free project, else waits for a choice", () => {
    expect(pickUpgradeProject({ projects: [free, taken], organizationId: ORG })).toEqual({ projectId: free.id, fixed: false });
    expect(pickUpgradeProject({ projects: [mine, taken], organizationId: ORG })).toEqual({ projectId: mine.id, fixed: false });
    expect(pickUpgradeProject({ projects: [free, second], organizationId: ORG })).toEqual({ fixed: false });
    expect(pickUpgradeProject({ projects: [taken], organizationId: ORG })).toEqual({ fixed: false });
  });
});
