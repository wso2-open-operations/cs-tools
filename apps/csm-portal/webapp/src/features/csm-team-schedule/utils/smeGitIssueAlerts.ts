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

/** How a product's P0 call would go: who is called, and whether any of them has a phone. */
export interface ProductReach {
  product: string;
  how: "product" | "all" | "none";
  /** Everyone who would be called, with or without a phone. */
  leads: SmeGitIssueLead[];
  /** "ok": someone with a phone; "nophone": leads, none with a phone; "nobody": no lead. */
  state: "ok" | "nophone" | "nobody";
}

export function productReach(team: SmeGitIssueTeam, product: string): ProductReach {
  const { leads, how } = leadsFor(team, product);
  const state = leads.length === 0 ? "nobody" : leads.some((l) => l.hasPhone) ? "ok" : "nophone";
  return { product, how, leads, state };
}

export interface SmeGap {
  /** Stable and unique across the teams' gaps: team, kind, and the product or lead. */
  id: string;
  severity: "error" | "warning";
  message: string;
  teamKey: string;
}

/** What is wrong with one team's P0 chain. */
export function teamGaps(t: SmeGitIssueTeam): SmeGap[] {
  const out: SmeGap[] = [];
  if (t.products.length === 0) {
    out.push({
      id: `${t.key}|unmapped`,
      severity: "warning",
      message: `${t.name}: no product is mapped to ${t.repository}.`,
      teamKey: t.key,
    });
  }
  for (const p of t.products) {
    const r = productReach(t, p);
    if (r.state === "nobody") {
      out.push({ id: `${t.key}|nobody|${p}`, severity: "error", message: `${t.name}: ${p} calls nobody`, teamKey: t.key });
    } else if (r.state === "nophone") {
      out.push({
        id: `${t.key}|nophone|${p}`,
        severity: "error",
        message: `${t.name}: ${p} has leads, but none with a phone`,
        teamKey: t.key,
      });
    }
  }
  for (const l of t.leads.filter((x) => !x.hasPhone)) {
    out.push({
      id: `${t.key}|leadphone|${l.userId}`,
      severity: "warning",
      message: `${t.name} lead ${l.name || l.email} has no phone number`,
      teamKey: t.key,
    });
  }
  return out;
}

export function smeGaps(teams: SmeGitIssueTeam[]): SmeGap[] {
  return teams.flatMap(teamGaps);
}

/** How many products across the teams, and how many would not reach anyone with a phone. */
export function smeReadiness(teams: SmeGitIssueTeam[]): { total: number; uncallable: number } {
  let total = 0;
  let uncallable = 0;
  for (const t of teams) {
    for (const p of t.products) {
      total++;
      if (productReach(t, p).state !== "ok") uncallable++;
    }
  }
  return { total, uncallable };
}

/** How the team's all-products leads would go: the calls for a repository with no mapped product. */
function fallbackState(team: SmeGitIssueTeam): ProductReach["state"] {
  const all = team.leads.filter((l) => l.products.length === 0);
  return all.length === 0 ? "nobody" : all.some((l) => l.hasPhone) ? "ok" : "nophone";
}

/**
 * The products that would get worse if `userId` stopped being a lead of the
 * team: nobody to call, or nobody with a phone. Products that were already
 * that bad are not listed. A team whose repository has no mapped product
 * calls its all-products leads; if that gets worse, the repository is listed.
 */
export function removalConsequences(
  team: SmeGitIssueTeam,
  userId: string,
): { nobody: string[]; noPhone: string[] } {
  const after: SmeGitIssueTeam = { ...team, leads: team.leads.filter((l) => l.userId !== userId) };
  const out = { nobody: [] as string[], noPhone: [] as string[] };
  const worse = (name: string, was: ProductReach["state"], now: ProductReach["state"]): void => {
    if (now === was || now === "ok") return;
    (now === "nobody" ? out.nobody : out.noPhone).push(name);
  };
  for (const p of team.products) worse(p, productReach(team, p).state, productReach(after, p).state);
  if (team.products.length === 0) worse(team.repository, fallbackState(team), fallbackState(after));
  return out;
}

function joinNames(xs: string[]): string {
  return xs.length <= 1 ? (xs[0] ?? "") : `${xs.slice(0, -1).join(", ")} and ${xs[xs.length - 1]}`;
}

/** "After this, A and B call nobody." or "" when nothing gets worse. */
export function consequenceText(c: { nobody: string[]; noPhone: string[] }): string {
  const parts: string[] = [];
  if (c.nobody.length) parts.push(`${joinNames(c.nobody)} ${c.nobody.length === 1 ? "calls" : "call"} nobody`);
  if (c.noPhone.length) {
    parts.push(`${joinNames(c.noPhone)} ${c.noPhone.length === 1 ? "calls" : "call"} nobody with a phone`);
  }
  return parts.length ? `After this, ${parts.join("; ")}.` : "";
}

/** The times, in minutes after the issue is created, each call round goes out. */
export function callTimes(s: Pick<SmeGitIssueSettings, "initialWaitMinutes" | "intervalMinutes" | "rounds">): number[] {
  return Array.from({ length: Math.max(0, s.rounds) }, (_, i) => s.initialWaitMinutes + i * s.intervalMinutes);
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
