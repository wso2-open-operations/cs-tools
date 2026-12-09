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

import type { BeAuditLogEntry, BeAuditLogSearchRequest } from "@api/backend/types";

/** The field name entity-service gives the one row a delete is logged as. */
export const AUDIT_ROW_FIELD = "__row__";

/** The longest period one search may cover; entity-service refuses more. */
export const AUDIT_MAX_WINDOW_DAYS = 366;

/** How many days the log screen shows when it opens. */
export const AUDIT_DEFAULT_WINDOW_DAYS = 7;

export type AuditActionFilter = "" | "UPDATE" | "DELETE";

/** What the filter form holds. The dates are UTC calendar days (`YYYY-MM-DD`), both ends included. */
export interface AuditFilterState {
  tableName: string;
  recordId: string;
  fieldName: string;
  action: AuditActionFilter;
  createdBy: string;
  fromDate: string;
  toDate: string;
}

const DAY_MS = 24 * 60 * 60 * 1000;

/** A UTC calendar day as `YYYY-MM-DD`. */
export function utcDay(date: Date): string {
  return date.toISOString().slice(0, 10);
}

/** The filters the screen opens with: the last week, nothing else. */
export function defaultAuditFilters(now: Date = new Date()): AuditFilterState {
  const to = utcDay(now);
  const from = utcDay(new Date(now.getTime() - (AUDIT_DEFAULT_WINDOW_DAYS - 1) * DAY_MS));
  return { tableName: "", recordId: "", fieldName: "", action: "", createdBy: "", fromDate: from, toDate: to };
}

/** How many UTC days the two dates cover, both included; null when either is not a date. */
export function auditWindowDays(fromDate: string, toDate: string): number | null {
  const from = Date.parse(`${fromDate}T00:00:00Z`);
  const to = Date.parse(`${toDate}T00:00:00Z`);
  if (Number.isNaN(from) || Number.isNaN(to)) return null;
  return Math.round((to - from) / DAY_MS) + 1;
}

/** Why the dates cannot be searched, or null when they can. */
export function auditWindowProblem(fromDate: string, toDate: string): string | null {
  const days = auditWindowDays(fromDate, toDate);
  if (days === null) return "Choose both dates.";
  if (days < 1) return "The start date must not be after the end date.";
  if (days > AUDIT_MAX_WINDOW_DAYS) return `Search at most ${AUDIT_MAX_WINDOW_DAYS} days at a time.`;
  return null;
}

/**
 * The request for one page. The end date is the whole of that UTC day, so the
 * `to` instant is the start of the next one (it is exclusive server-side). An
 * empty filter is left out rather than sent as an empty string.
 */
export function buildAuditSearchRequest(
  filters: AuditFilterState,
  limit: number,
  cursor: string,
): BeAuditLogSearchRequest {
  const request: BeAuditLogSearchRequest = {
    filters: {
      from: `${filters.fromDate}T00:00:00.000Z`,
      to: new Date(Date.parse(`${filters.toDate}T00:00:00Z`) + DAY_MS).toISOString(),
    },
    pagination: { limit },
  };
  const text = (value: string): string | undefined => value.trim() || undefined;
  if (text(filters.tableName)) request.filters.tableName = text(filters.tableName);
  if (text(filters.recordId)) request.filters.recordId = text(filters.recordId);
  if (text(filters.fieldName)) request.filters.fieldName = text(filters.fieldName);
  if (text(filters.createdBy)) request.filters.createdBy = text(filters.createdBy);
  if (filters.action) request.filters.action = filters.action;
  if (cursor) request.pagination.cursor = cursor;
  return request;
}

/** A delete is logged as one row holding the whole old row. */
export function isWholeRowDelete(entry: BeAuditLogEntry): boolean {
  return entry.fieldName === AUDIT_ROW_FIELD;
}

export type AuditValueKind = "empty" | "hidden" | "text";

/** A logged value as text for a table cell: strings as they are, anything else as JSON. */
export function describeAuditValue(value: unknown): { kind: AuditValueKind; text: string } {
  if (value === null || value === undefined) return { kind: "empty", text: "" };
  if (value === "[hidden]") return { kind: "hidden", text: "hidden" };
  if (typeof value === "string") return { kind: "text", text: value };
  return { kind: "text", text: JSON.stringify(value) };
}

/** A logged value as indented JSON, for the detail dialog. */
export function prettyAuditValue(value: unknown): string {
  return value === undefined ? "null" : JSON.stringify(value, null, 2);
}

export function truncateAuditText(text: string, max = 80): string {
  return text.length > max ? `${text.slice(0, max - 1)}…` : text;
}

const FILTER_PARAMS: Array<[keyof AuditFilterState, string]> = [
  ["tableName", "table"],
  ["recordId", "record"],
  ["fieldName", "field"],
  ["action", "action"],
  ["createdBy", "by"],
  ["fromDate", "from"],
  ["toDate", "to"],
];

/** The filters as URL query parameters, so a search can be shared as a link. Empty ones are left out. */
export function auditFiltersToParams(filters: AuditFilterState): URLSearchParams {
  const params = new URLSearchParams();
  for (const [key, name] of FILTER_PARAMS) {
    const value = filters[key].trim();
    if (value) params.set(name, value);
  }
  return params;
}

/**
 * The filters a link carries. Anything missing or not usable (an unknown action,
 * a date that is not a day, a day in the future, a period the server would refuse)
 * falls back to what the screen opens with, so a hand-edited link still opens.
 */
export function auditFiltersFromParams(params: URLSearchParams, now: Date = new Date()): AuditFilterState {
  const filters = defaultAuditFilters(now);
  const text = (name: string): string => (params.get(name) ?? "").trim();
  filters.tableName = text("table");
  filters.recordId = text("record");
  filters.fieldName = text("field");
  filters.createdBy = text("by");
  const action = text("action");
  if (action === "UPDATE" || action === "DELETE") filters.action = action;

  const from = text("from");
  const to = text("to");
  // A real calendar day: Date.parse rolls 2026-02-31 over to March, so the day must read back as typed.
  const isDay = (value: string): boolean => {
    if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return false;
    const at = Date.parse(`${value}T00:00:00Z`);
    return !Number.isNaN(at) && utcDay(new Date(at)) === value;
  };
  if (isDay(from) && isDay(to) && to <= utcDay(now) && auditWindowProblem(from, to) === null) {
    filters.fromDate = from;
    filters.toDate = to;
  }
  return filters;
}

/**
 * The query parameters of a link to one entry: its table, record, field and action
 * over the day it was written, plus its id. Narrow on purpose, so the search does not
 * depend on the filters whoever opens it had. A record changed many times in that day
 * can still push the entry past the first page, so it is looked for on the page the
 * link opens on only.
 */
export function auditEntryLinkParams(entry: BeAuditLogEntry): URLSearchParams {
  const day = utcDay(new Date(entry.createdOn));
  const params = auditFiltersToParams({
    tableName: entry.tableName,
    recordId: entry.recordId,
    fieldName: entry.fieldName,
    action: entry.action === "DELETE" ? "DELETE" : "UPDATE",
    createdBy: "",
    fromDate: day,
    toDate: day,
  });
  params.set("entry", entry.id);
  return params;
}
