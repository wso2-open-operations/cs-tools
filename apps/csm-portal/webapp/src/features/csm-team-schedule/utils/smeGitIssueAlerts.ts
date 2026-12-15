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

/** An SME lead; `products` empty means all of the team's products (the Rota Settings tab only makes those). */
export interface SmeGitIssueLead {
  userId: string;
  name: string;
  email: string;
  products: string[];
  hasPhone: boolean;
}

/** A member of an SME team; every lead is also a member. */
export interface SmeGitIssueMember {
  userId: string;
  name: string;
  email: string;
  hasPhone: boolean;
}

/** A product SME team and the repository a P0 Git issue is filed in. */
export interface SmeGitIssueTeam {
  key: string;
  name: string;
  repository: string;
  products: string[];
  leads: SmeGitIssueLead[];
  members: SmeGitIssueMember[];
}

export type SmeGitIssueChannel = "call" | "both" | "log";

/** A Git issue priority that can call the SME roster. */
export type SmeGitIssuePriority = "P0" | "P1" | "P2" | "P3";

/** The priorities P0 can be joined by, with their GitHub label names. */
export const OPTIONAL_SME_PRIORITIES: { value: SmeGitIssuePriority; label: string }[] = [
  { value: "P1", label: "High" },
  { value: "P2", label: "Medium" },
  { value: "P3", label: "Low" },
];

/** The priorities that call, in order and each once, P0 always among them. */
export function smePriorities(on: readonly string[] | undefined): SmeGitIssuePriority[] {
  const set = new Set((on ?? []).map((p) => p.trim().toUpperCase()));
  return (["P0", "P1", "P2", "P3"] as const).filter((p) => p === "P0" || set.has(p));
}

/** "P1, P2 and P3 call nobody", "P3 calls nobody", or "" when every priority calls. */
export function offPrioritiesText(on: readonly string[] | undefined): string {
  const calling = new Set(smePriorities(on));
  const off = OPTIONAL_SME_PRIORITIES.map((o) => o.value).filter((p) => !calling.has(p));
  if (off.length === 0) return "";
  const names = off.length === 1 ? off[0] : `${off.slice(0, -1).join(", ")} and ${off[off.length - 1]}`;
  return `${names} ${off.length === 1 ? "calls" : "call"} nobody`;
}

export interface SmeGitIssueSettings {
  enabled: boolean;
  channel: SmeGitIssueChannel;
  initialWaitMinutes: number;
  intervalMinutes: number;
  /** Always 3 (L1-L3); the entity service ignores a sent value. */
  rounds: number;
  /**
   * The Git issue priorities that call: P0 always, P1-P3 when switched on.
   * Absent from an older entity service, which calls P0 only.
   */
  priorities?: SmeGitIssuePriority[];
  updatedOn?: string;
  updatedBy?: string;
}

export interface SmeGitIssueAlerts {
  teams: SmeGitIssueTeam[];
  settings: SmeGitIssueSettings;
  canEdit: boolean;
}

/** The levels a P0 Git issue call goes through: L1, L2, L3 (the SME roster's tiers). */
export const SME_LEVELS = 3;

/** The times, in minutes after the issue is created, L1, L2 and L3 are called. */
export function levelTimes(s: Pick<SmeGitIssueSettings, "initialWaitMinutes" | "intervalMinutes">): number[] {
  return Array.from({ length: SME_LEVELS }, (_, i) => s.initialWaitMinutes + i * s.intervalMinutes);
}

export const TEAM_KEY_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/;
export const TEAM_REPO_RE = /^[A-Za-z0-9_.-]{1,100}\/[A-Za-z0-9_.-]{1,100}$/;

/** A key suggested from a team name: lower case, other characters to "-", repeats collapsed, no leading "-", 64 at most. */
export function suggestTeamKey(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/-{2,}/g, "-")
    .replace(/^[-_]+/, "")
    .slice(0, 64);
}

/** What is wrong with a team's fields, or "" when all are fine. `key` is checked only when given. */
export function teamFieldProblem(f: { name: string; key?: string; repository: string }): string {
  const n = f.name.trim();
  if (n.length < 1 || n.length > 255) return "The name must be 1 to 255 characters.";
  if (f.key !== undefined && !TEAM_KEY_RE.test(f.key)) {
    return "The key must be lower case letters, digits, - or _, starting with a letter or digit, up to 64 characters.";
  }
  if (!TEAM_REPO_RE.test(f.repository.trim())) return "The repository must be written as owner/repo.";
  return "";
}
