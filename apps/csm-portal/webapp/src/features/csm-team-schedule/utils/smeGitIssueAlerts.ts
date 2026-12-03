/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

/** An SME lead; `products` empty means all of the team's products. */
export interface SmeGitIssueLead {
  userId: string;
  name: string;
  email: string;
  products: string[];
  hasPhone: boolean;
}

/** A product SME team and the repository a P0 Git issue is filed in. */
export interface SmeGitIssueTeam {
  key: string;
  name: string;
  repository: string;
  products: string[];
  leads: SmeGitIssueLead[];
}

export type SmeGitIssueChannel = "call" | "both" | "log";

export interface SmeGitIssueSettings {
  enabled: boolean;
  channel: SmeGitIssueChannel;
  initialWaitMinutes: number;
  intervalMinutes: number;
  rounds: number;
  updatedOn?: string;
  updatedBy?: string;
}

export interface SmeGitIssueAlerts {
  teams: SmeGitIssueTeam[];
  settings: SmeGitIssueSettings;
  canEdit: boolean;
}

/**
 * Who a P0 Git issue for `product` calls: the leads set for that product,
 * else the team's all-products leads, else nobody.
 */
export function leadsFor(team: SmeGitIssueTeam, product: string): {
  leads: SmeGitIssueLead[];
  how: "product" | "all" | "none";
} {
  const p = product.toLowerCase();
  const own = team.leads.filter((l) => l.products.some((x) => x.toLowerCase() === p));
  if (own.length > 0) return { leads: own, how: "product" };
  const all = team.leads.filter((l) => l.products.length === 0);
  if (all.length > 0) return { leads: all, how: "all" };
  return { leads: [], how: "none" };
}

/** The times, in minutes after the issue is created, each call round goes out. */
export function callTimes(s: Pick<SmeGitIssueSettings, "initialWaitMinutes" | "intervalMinutes" | "rounds">): number[] {
  return Array.from({ length: Math.max(0, s.rounds) }, (_, i) => s.initialWaitMinutes + i * s.intervalMinutes);
}
