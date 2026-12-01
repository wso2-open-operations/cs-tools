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
  ProductDiscussionDetail,
  ProductGitHubCommand,
  ProductDiscussionSla,
  ProductDiscussionSlaState,
  ProductDiscussionSummary,
  ProductLinkState,
} from "@features/csm-cases/types/productWorkItems";

export type ProductStatusColor = "default" | "info" | "warning" | "success" | "error";

const BOARD_STATUS_LABELS: Record<string, string> = {
  OPEN: "Open",
  IN_PROGRESS: "In progress",
  WAITING_ON_PRODUCT_TEAM: "Waiting on product team",
  WAITING_ON_CS: "Waiting on CS",
  REOPENED: "Reopened",
  RESOLVED: "Resolved",
  CLOSED: "Closed",
};

/** Readable status of a product discussion: "Closed" when the GitHub issue is
 * closed (it wins over the board column), otherwise the board status when there
 * is one (`OTHER` shows the raw column name), otherwise "Open". */
export function productDiscussionStatusLabel(
  item: Pick<ProductDiscussionSummary, "boardStatus" | "boardStatusRaw" | "github">,
): string {
  if (item.github.state === "CLOSED") return "Closed";
  const board = item.boardStatus;
  if (board === "OTHER") return item.boardStatusRaw?.trim() || "Other";
  if (board && BOARD_STATUS_LABELS[board]) return BOARD_STATUS_LABELS[board];
  return "Open";
}

/** Chip colour for the status; a closed GitHub issue wins over the board column. */
export function productDiscussionStatusColor(
  item: Pick<ProductDiscussionSummary, "boardStatus" | "github">,
): ProductStatusColor {
  if (item.github.state === "CLOSED") return "success";
  switch (item.boardStatus) {
    case "IN_PROGRESS":
      return "info";
    case "WAITING_ON_PRODUCT_TEAM":
    case "WAITING_ON_CS":
    case "REOPENED":
      return "warning";
    case "RESOLVED":
    case "CLOSED":
      return "success";
    case "OPEN":
    case "OTHER":
      return "default";
    default:
      return "default";
  }
}

const LINK_STATE_LABELS: Record<string, string> = {
  INACCESSIBLE: "No longer accessible",
  DELETED: "Deleted on GitHub",
  TRANSFERRED: "Transferred to another repository",
};

/** Label for a link that is not ACTIVE; null for an active link. */
export function productLinkStateLabel(state: ProductLinkState | undefined): string | null {
  if (!state || state === "ACTIVE") return null;
  return LINK_STATE_LABELS[state] ?? state;
}

/** Display name of a status-history value (board status key or raw column). */
export function productHistoryStatusLabel(value: string | null | undefined): string {
  if (!value) return "—";
  return BOARD_STATUS_LABELS[value] ?? value;
}

const SOURCE_LABELS: Record<string, string> = {
  WEBHOOK: "GitHub webhook",
  RECONCILE: "Reconciliation",
  BACKFILL: "Backfill",
  PORTAL: "Portal",
};

export function productHistorySourceLabel(source: string): string {
  return SOURCE_LABELS[source] ?? source;
}

const SLA_STATE_LABELS: Record<ProductDiscussionSlaState, string> = {
  NONE: "No SLA",
  OK: "OK",
  AT_RISK: "At risk",
  PAUSED: "Paused (waiting on CS)",
  MET: "Met",
  BREACHED: "Breached",
};

// Same colours the case page's SLA table uses: running info, paused warning,
// completed success, breached error; at risk (>= 75% consumed) is warning there too.
const SLA_STATE_ROLES: Record<ProductDiscussionSlaState, ProductStatusColor> = {
  NONE: "default",
  OK: "info",
  AT_RISK: "warning",
  PAUSED: "warning",
  MET: "success",
  BREACHED: "error",
};

export function productSlaLabel(state: ProductDiscussionSlaState | undefined): string {
  return (state && SLA_STATE_LABELS[state]) || SLA_STATE_LABELS.NONE;
}

export function productSlaRole(state: ProductDiscussionSlaState | undefined): ProductStatusColor {
  return (state && SLA_STATE_ROLES[state]) || "default";
}

/** Whole seconds as "10h", "1h 30m", "45m"; under a minute is "0m". */
export function formatSlaDuration(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  if (h > 0 && m > 0) return `${h}h ${m}m`;
  if (h > 0) return `${h}h`;
  return `${m}m`;
}

/** "10h of 24h", plus ", business hours, IST" for the 12x5 schedule. Null for NONE. */
export function productSlaConsumedText(sla: ProductDiscussionSla | null | undefined): string | null {
  if (!sla || sla.state === "NONE") return null;
  const base = `${formatSlaDuration(sla.consumedSeconds)} of ${formatSlaDuration(sla.budgetSeconds)}`;
  return sla.schedule === "CS 12x5 IST" ? `${base} (business hours, IST)` : base;
}

/** How long after GitHub accepted a move/close we still wait for its webhook to
 * change the stored state before offering the action again. */
export const AWAITING_GITHUB_GRACE_MS = 2 * 60 * 1000;

/** A move/close delivered to GitHub whose confirmation has not come back yet. */
export function isAwaitingGithub(
  command: Pick<ProductGitHubCommand, "kind" | "status" | "deliveredOn">,
  now: number,
): boolean {
  if (command.status !== "DELIVERED" || !command.deliveredOn) return false;
  if (command.kind !== "SET_BOARD_STATUS" && command.kind !== "SET_STATE") return false;
  const at = Date.parse(command.deliveredOn);
  return !Number.isNaN(at) && now - at < AWAITING_GITHUB_GRACE_MS;
}

/** True while the item does not yet show the result of a delivered move/close. */
export function isAwaitingGithubFor(
  item: Pick<ProductDiscussionDetail, "github" | "boardStatus">,
  command: Pick<ProductGitHubCommand, "kind" | "status" | "deliveredOn" | "targetState">,
  now: number,
): boolean {
  if (!isAwaitingGithub(command, now)) return false;
  if (command.kind === "SET_STATE") {
    return command.targetState === "OPEN" ? item.github.state === "CLOSED" : item.github.state === "OPEN";
  }
  return item.boardStatus === "WAITING_ON_CS";
}

/** A request id that also works outside a secure context, where
 * `crypto.randomUUID` is missing. */
export function newRequestId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    try {
      return crypto.randomUUID();
    } catch {
      /* fall through */
    }
  }
  const bytes = new Uint8Array(16);
  if (typeof crypto !== "undefined" && typeof crypto.getRandomValues === "function") {
    crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

/** True when the server definitely refused the request (4xx other than 408/429).
 * False for a network failure and for 5xx/408/429, where the outcome is unknown
 * and the same idempotency key must be kept so a retry dedupes. */
export function requestWasRefused(error: unknown): boolean {
  const status = (error as { status?: unknown } | null)?.status;
  return typeof status === "number" && status >= 400 && status < 500 && status !== 408 && status !== 429;
}

const SLA_STATE_SEVERITY: Record<ProductDiscussionSlaState, number> = {
  BREACHED: 5,
  AT_RISK: 4,
  OK: 3,
  PAUSED: 2,
  MET: 1,
  NONE: 0,
};

/**
 * The clock that needs attention most: breached, then at risk, then running,
 * then paused, then met; a clock with no standing (NONE) or none at all loses
 * to any other. On a tie the response clock wins. Null when neither exists.
 */
export function worstProductDiscussionSla(
  responseSla: ProductDiscussionSla | null | undefined,
  sla: ProductDiscussionSla | null | undefined,
): ProductDiscussionSla | null {
  if (!responseSla && !sla) return null;
  if (!responseSla) return sla ?? null;
  if (!sla) return responseSla;
  return SLA_STATE_SEVERITY[sla.state] > SLA_STATE_SEVERITY[responseSla.state] ? sla : responseSla;
}

/** Whether this case is the issue's originating case (older backends send no `linkedCases`). */
export function isOriginatingHere(item: ProductDiscussionSummary, caseId: string): boolean {
  if (item.linkedCases) return item.linkedCases.some((c) => c.id === caseId && c.originating);
  return item.case?.id === caseId && item.linkSource === "CREATION";
}

function isOpenDiscussion(item: ProductDiscussionSummary): boolean {
  return item.github.state === "OPEN" && !item.resolvedOrClosed;
}

function activityTime(item: ProductDiscussionSummary): number | null {
  if (!item.lastActivityOn) return null;
  const t = Date.parse(item.lastActivityOn);
  return Number.isNaN(t) ? null : t;
}

/** Open discussions first, then the most recent activity first; no activity sorts last. */
export function sortProductDiscussions(items: ProductDiscussionSummary[]): ProductDiscussionSummary[] {
  return [...items].sort((a, b) => {
    const openDiff = Number(isOpenDiscussion(b)) - Number(isOpenDiscussion(a));
    if (openDiff !== 0) return openDiff;
    const ta = activityTime(a);
    const tb = activityTime(b);
    if (ta === null && tb === null) return 0;
    if (ta === null) return 1;
    if (tb === null) return -1;
    return tb - ta;
  });
}

/** The clock's elapsed budget as "NN%" (rounded; can exceed 100 when breached); null when there is no clock. */
export function productDiscussionSlaPercentText(
  sla: ProductDiscussionSla | null | undefined,
): string | null {
  if (!sla || sla.state === "NONE") return null;
  return `${Math.round(sla.percentage)}%`;
}
