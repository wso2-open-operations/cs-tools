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


import { addYears, toDateInput } from "@features/csm-wso2-cloud/utils/contractEnd";

/**
 * The plans' monthly AI credit allowances, as WSO2 Cloud's billing catalog sets them. Only used to cap a raise at ten
 * times the plan's allowance (billing's own rule for support); the allowance shown comes from billing.
 */
export const AI_CREDIT_PLAN_ALLOWANCES: Record<string, number> = {
  free: 20_000,
  growth: 100_000,
  enterprise: 500_000,
};

/** How much a raise may give at most, as a multiple of the plan's allowance. */
export const MAX_RAISE_MULTIPLE = 10;

/** The most an allowance may be, whatever the plan: the backend refuses more. */
export const MAX_CREDIT_LIMIT = 100_000_000;

/** One credit is USD 0.001 of model cost at list price. */
export function creditsToUsd(credits: number): string {
  return (credits / 1000).toLocaleString("en-US", { style: "currency", currency: "USD" });
}

export function formatCredits(credits: number): string {
  return credits.toLocaleString("en-US");
}

/** Whole percent of the allowance used; 0 when there is no allowance to compare with. */
export function percentUsed(used: number, limit: number): number {
  if (limit <= 0) return 0;
  // Multiply first: (11600 / 20000) * 100 is 57.99999… in floating point, which floors to 57.
  return Math.floor((used * 100) / limit);
}

export type UsageBand = "ok" | "high" | "usedUp";

/** Green below 80 %, amber from 80 %, red once it is used up. */
export function usageBand(used: number, limit: number, exceeded: boolean): UsageBand {
  if (exceeded || (limit > 0 && used >= limit)) return "usedUp";
  return percentUsed(used, limit) >= 80 ? "high" : "ok";
}

/**
 * The most a raise may set: ten times the plan's allowance, or ten times the current one for a plan not known here,
 * and never more than MAX_CREDIT_LIMIT.
 */
export function maxRaise(planCode: string | undefined, currentLimit: number): number {
  const base = (planCode && AI_CREDIT_PLAN_ALLOWANCES[planCode.toLowerCase()]) || currentLimit;
  return Math.min(Math.max(base, 1) * MAX_RAISE_MULTIPLE, MAX_CREDIT_LIMIT);
}

/** The last day (UTC) of the month `today` is in: a raise lasts to the end of the month by default. */
export function endOfMonth(today: Date): string {
  return toDateInput(new Date(Date.UTC(today.getUTCFullYear(), today.getUTCMonth() + 1, 0)));
}

/** Why a raise cannot be requested, or undefined when it can. */
export function raiseProblem(
  values: { limit: string; expiresOn: string; ticketUrl: string; reason: string },
  max: number,
  today: Date,
): string | undefined {
  const limit = Number(values.limit);
  if (!/^\d+$/.test(values.limit.trim()) || !Number.isSafeInteger(limit) || limit < 1) {
    return "Enter the new allowance as a whole number of credits.";
  }
  if (limit > max) {
    const why = max < MAX_CREDIT_LIMIT ? " (ten times the plan's)" : "";
    return `The new allowance can be at most ${formatCredits(max)} credits${why}.`;
  }
  const todayValue = toDateInput(today);
  const yearAhead = addYears(today, 1);
  if (!/^\d{4}-\d{2}-\d{2}$/.test(values.expiresOn) || values.expiresOn < todayValue) {
    return "Choose the last day the new allowance applies (today or later).";
  }
  if (values.expiresOn > toDateInput(yearAhead)) return "The new allowance can last at most a year.";
  if (!isTicketUrl(values.ticketUrl)) return "Enter the ticket link (https://...).";
  if (!values.reason.trim()) return "Say why the customer needs more.";
  return undefined;
}

// A real host name: dot-separated labels ending in a letters-only top-level domain, so a
// placeholder such as "https://..." or "https://x" is refused.
const TICKET_HOST = /^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$/i;

export function isTicketUrl(value: string): boolean {
  try {
    const url = new URL(value.trim());
    return url.protocol === "https:" && TICKET_HOST.test(url.hostname);
  } catch {
    return false;
  }
}

/** The request's reason: the ticket link first, so the approver sees it, then why. */
export function raiseReason(ticketUrl: string, reason: string): string {
  return `${ticketUrl.trim()}\n${reason.trim()}`;
}
