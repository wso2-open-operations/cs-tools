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

/**
 * Whether two Salesforce Ids name the same record: a 15-character Id is the
 * first 15 characters of its 18-character form.
 */
export function sameSalesforceId(a: string | undefined, b: string | undefined): boolean {
  if (!a || !b) return false;
  if (a.toLowerCase() === b.toLowerCase()) return true;
  const [shorter, longer] = a.length < b.length ? [a, b] : [b, a];
  return shorter.length === 15 && longer.length === 18 && longer.slice(0, 15).toLowerCase() === shorter.toLowerCase();
}

/**
 * The handle (or id) of the other organisation a project is linked to, or
 * undefined when the project is free for this one. A project has at most one
 * organisation, so one linked elsewhere cannot be chosen.
 */
export function projectTakenBy(project: CloudSalesforceProject, organizationId: string): string | undefined {
  const linked = project.organization;
  if (!linked || linked.organizationId.toLowerCase() === organizationId.toLowerCase()) return undefined;
  return linked.handle ?? linked.organizationId;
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
}

/**
 * Which of an account's projects a customer upgrade links the organisation to.
 * The project the organisation's record already has wins and is fixed; else
 * the person's choice, while it is still one of the account's free projects;
 * else the only free project there is.
 */
export function pickUpgradeProject(args: {
  projects: CloudSalesforceProject[];
  organizationId: string;
  choice?: string;
  /** The project on the organisation's Salesforce record, when it is under this account. */
  recordProjectId?: string;
}): UpgradeProjectPick {
  const free = args.projects.filter((p) => !projectTakenBy(p, args.organizationId));
  const recorded = args.recordProjectId ? free.find((p) => sameSalesforceId(p.id, args.recordProjectId)) : undefined;
  if (recorded) return { projectId: recorded.id, fixed: true };
  const chosen = args.choice ? free.find((p) => p.id === args.choice) : undefined;
  if (chosen) return { projectId: chosen.id, fixed: false };
  if (free.length === 1) return { projectId: free[0].id, fixed: false };
  return { fixed: false };
}

/** The account a customer upgrade would use: the one the organisation is under, when its subscription is active. */
export function customerUpgradeAccount(status: CloudSalesforceStatus | undefined): CloudSalesforceAccount | undefined {
  return status?.account?.hasActiveSubscription ? status.account : undefined;
}
