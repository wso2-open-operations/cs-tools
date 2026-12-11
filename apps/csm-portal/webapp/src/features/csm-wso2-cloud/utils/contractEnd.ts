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

import type { CloudSalesforceAccount } from "@features/csm-wso2-cloud/types/wso2Cloud";

/** How far ahead a contract end may be (the backend refuses more, to catch a mistyped year). */
export const MAX_CONTRACT_YEARS = 10;

/**
 * A date as YYYY-MM-DD in the UTC calendar: the calendar the backend checks contract ends and allowance ends
 * against, so a browser west of UTC does not offer a day the backend already counts as today.
 */
export function toDateInput(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getUTCFullYear()}-${pad(date.getUTCMonth() + 1)}-${pad(date.getUTCDate())}`;
}

/** `date` moved `years` years on, in the UTC calendar. */
export function addYears(date: Date, years: number): Date {
  const next = new Date(date);
  next.setUTCFullYear(date.getUTCFullYear() + years);
  return next;
}

/**
 * The contract end the form starts with: the latest end date among the customer's active
 * opportunities that is still to come, else one year from today (what WSO2 Cloud would use).
 */
export function suggestContractEnd(
  account: CloudSalesforceAccount | undefined,
  today: Date,
): { value: string; fromSalesforce: boolean } {
  // Only end dates the backend would accept, so one too far ahead does not hide a valid one.
  const ends = (account?.activeOpportunities ?? [])
    .map((o) => o.endDate?.slice(0, 10))
    .filter((d): d is string => !!d && !contractEndProblem(d, today))
    .sort();
  const latest = ends[ends.length - 1];
  if (latest) return { value: latest, fromSalesforce: true };
  return { value: toDateInput(addYears(today, 1)), fromSalesforce: false };
}

/** Why a contract end cannot be sent, or undefined when it can. */
export function contractEndProblem(value: string, today: Date): string | undefined {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value) || Number.isNaN(Date.parse(`${value}T00:00:00Z`))) {
    return "Enter the contract's last day.";
  }
  if (value <= toDateInput(today)) return "The contract end must be after today.";
  if (value > toDateInput(addYears(today, MAX_CONTRACT_YEARS))) {
    return `The contract end must be within ${MAX_CONTRACT_YEARS} years.`;
  }
  return undefined;
}
