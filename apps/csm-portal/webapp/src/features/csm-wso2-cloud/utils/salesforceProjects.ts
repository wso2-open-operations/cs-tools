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
import type {
  CloudSalesforceAccount,
  CloudSalesforceProject,
  CloudSalesforceStatus,
} from "@features/csm-wso2-cloud/types/wso2Cloud";

/** The alphabet of an 18-character Id's last 3 characters: each records, in 5 bits, which letters of 5 of the first 15 are upper case. */
const SALESFORCE_ID_SUFFIX_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZ012345";

/**
 * A Salesforce Id's 15 characters in the case its record has: a 15-character
 * Id as it is, an 18-character Id with the case of its letters restored from
 * its last 3 characters (so an 18-character Id still names its record when its
 * case has been changed). Undefined for anything else.
 */
export function canonicalSalesforceId(id: string): string | undefined {
  if (id.length === 15) return id;
  if (id.length !== 18) return undefined;
  const chars = id.slice(0, 15).split("");
  for (let chunk = 0; chunk < 3; chunk++) {
    const bits = SALESFORCE_ID_SUFFIX_ALPHABET.indexOf(id[15 + chunk].toUpperCase());
    if (bits < 0) return undefined;
    for (let i = 0; i < 5; i++) {
      const at = chunk * 5 + i;
      chars[at] = bits & (1 << i) ? chars[at].toUpperCase() : chars[at].toLowerCase();
    }
  }
  return chars.join("");
}

/**
 * Whether two Salesforce Ids name the same record. A 15-character Id is
 * case-sensitive; an 18-character Id is the same 15 characters plus 3 that
 * record which of their letters are upper case. Both are reduced to the
 * record's 15 characters in their real case and compared exactly; a value that
 * is not a well-formed Id is compared exactly as it is.
 */
export function sameSalesforceId(a: string | undefined, b: string | undefined): boolean {
  if (!a || !b) return false;
  const ca = canonicalSalesforceId(a);
  const cb = canonicalSalesforceId(b);
  return ca !== undefined && cb !== undefined ? ca === cb : a === b;
}

/**
 * The handle (or id) of the other organisation a project is linked to, or
 * undefined when the project is free for this one. A project has at most one
 * organisation, so one linked elsewhere cannot be chosen.
 */
export function projectTakenBy(project: CloudSalesforceProject, organizationId: string): string | undefined {
  const linked = project.organization;
  if (!linked || linked.organizationId.toLowerCase() === organizationId.toLowerCase()) return undefined;
  // Never an empty string: callers read "" as free, so a blank handle falls back to the id.
  return linked.handle?.trim() || linked.organizationId.trim() || "another organization";
}

/** A project's label: its name and key, else its id. */
export function projectLabel(project: CloudSalesforceProject): string {
  const name = project.name ?? project.id;
  return project.key ? `${name} (${project.key})` : name;
}

export interface UpgradeProjectPick {
  /** The project the upgrade links to, as Salesforce spells its id; undefined until one is chosen. */
  projectId?: string;
  /**
   * True when the organisation's Salesforce record is already linked to that
   * project: it cannot be changed here (Sales Entity refuses another one).
   */
  fixed: boolean;
  /**
   * The project on the organisation's record when it cannot be offered: not
   * among the account's projects read here (past the read cap, or another
   * account's) or linked to another organisation. No other project may be
   * linked instead, so the upgrade waits; `projectId` is then undefined.
   */
  recordProjectUnavailable?: string;
}

/**
 * Which of an account's projects a customer upgrade links the organisation to.
 * The project the organisation's record already has wins and is fixed (and
 * when it cannot be offered, no project is picked at all); else the person's
 * choice, while it is still one of the account's free projects; else the only
 * free project there is.
 */
export function pickUpgradeProject(args: {
  projects: CloudSalesforceProject[];
  organizationId: string;
  choice?: string;
  /** The project on the organisation's Salesforce record, when it is under this account. */
  recordProjectId?: string;
}): UpgradeProjectPick {
  const free = args.projects.filter((p) => !projectTakenBy(p, args.organizationId));
  if (args.recordProjectId) {
    const recorded = free.find((p) => sameSalesforceId(p.id, args.recordProjectId));
    if (recorded) return { projectId: recorded.id, fixed: true };
    return { fixed: true, recordProjectUnavailable: args.recordProjectId };
  }
  const chosen = args.choice ? free.find((p) => p.id === args.choice) : undefined;
  if (chosen) return { projectId: chosen.id, fixed: false };
  if (free.length === 1) return { projectId: free[0].id, fixed: false };
  return { fixed: false };
}

/** The account a customer upgrade would use: the one the organisation is under, when its subscription is active. */
export function customerUpgradeAccount(status: CloudSalesforceStatus | undefined): CloudSalesforceAccount | undefined {
  return status?.account?.hasActiveSubscription ? status.account : undefined;
}
