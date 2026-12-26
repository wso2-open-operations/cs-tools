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

import {
  Activity,
  CheckCircle,
  CircleAlert,
  CircleCheck,
  CircleQuestionMark,
  CircleX,
  Clock,
  MessageCircle,
  PlayCircle,
  RotateCcw,
  XCircle,
} from "@wso2/oxygen-ui-icons-react";
import {
  ChatAction,
  ChatStatus,
  ConversationStatus,
  CaseStatus,
  CallRequestStatus,
  CaseType,
  type CaseTypeInput,
  WAITING_ON_WSO2_STATE_KEY,
} from "@features/support/constants/supportConstants";
import { CaseReportType } from "@features/security/types/security";
import { SEVERITY_LABEL_TO_DISPLAY } from "@/features/dashboard/constants/dashboard";
import { isS0SeverityLabel } from "@features/dashboard/utils/dashboard";
import type { CaseComment } from "@features/support/types/cases";
import type { InlineAttachment } from "@features/support/types/supportInlineAttachment";
import type { MetadataItem } from "@/types/common";
import { stripStaffNameMarker } from "@utils/staffNameMarker";
import { alpha, colors, type Theme } from "@wso2/oxygen-ui";
import DOMPurify from "dompurify";
import { createElement, type ComponentType, type ReactNode } from "react";
import { CASE_STATUS } from "@features/project-details/constants/projectDetailsConstants";
import {
  formatBackendTimestampForDisplay,
  parseBackendTimestamp,
  normalizeUserTimeZone,
  resolveDisplayTimeZone,
} from "@utils/dateTime";

/**
 * Extracts Incident and Query case type IDs from caseTypes metadata.
 * Used for default caseTypeIds filter in Support overview and All Cases.
 *
 * @param caseTypes - Case types from useGetProjectFilters response.
 * @returns {string[]} IDs for Incident and Query types.
 */
export function getIncidentAndQueryCaseTypeIds(
  caseTypes?: MetadataItem[],
): string[] {
  if (!caseTypes?.length) return [];
  const normalized = (label: string) => label.trim().toLowerCase();
  return caseTypes
    .filter((ct) => /^incident$|^icident$|^query$/i.test(normalized(ct.label)))
    .map((ct) => ct.id);
}

/**
 * Extracts Incident and Query case type IDs separately for stats API.
 * API expects caseTypes=queryId&caseTypes=incidentId.
 *
 * @param caseTypes - Case types from useGetProjectFilters response.
 * @returns {{ incidentId?: string; queryId?: string }} Incident and Query IDs.
 */
export function getIncidentAndQueryIds(caseTypes?: MetadataItem[]): {
  incidentId?: string;
  queryId?: string;
} {
  if (!caseTypes?.length) return {};
  const normalized = (label: string) => label.trim().toLowerCase();
  let incidentId: string | undefined;
  let queryId: string | undefined;
  for (const ct of caseTypes) {
    const n = normalized(ct.label);
    if (/^incident$|^icident$/i.test(n) && incidentId === undefined)
      incidentId = ct.id;
    else if (/^query$/i.test(n) && queryId === undefined) queryId = ct.id;
  }
  return { incidentId, queryId };
}

/**
 * Detects whether a case type represents Security Report Analysis.
 * Prefers stable id matching and falls back to normalized label matching.
 */
export function isSecurityReportAnalysisType(type: CaseTypeInput): boolean {
  if (!type) return false;

  const target = CaseType.SECURITY_REPORT_ANALYSIS.toLowerCase().replace(
    /_/g,
    "",
  );

  // Helper to normalize any string (id, label, or raw string)
  const normalize = (val: string) =>
    val
      .toLowerCase()
      .replace(/[\s_-]+/g, "")
      .trim();

  switch (typeof type) {
    case "string":
      return normalize(type) === target;

    case "object":
      switch (true) {
        case type.id === CaseType.SECURITY_REPORT_ANALYSIS:
          return true;
        case !!type.label:
          return normalize(type.label!) === target;
        default:
          return false;
      }

    default:
      return false;
  }
}

/**
 * Detects whether a case type represents an Announcement.
 * Prefers stable id matching and falls back to normalized label matching.
 */
export function isAnnouncementType(type: CaseTypeInput): boolean {
  if (!type) return false;

  const target = CaseType.ANNOUNCEMENT.toLowerCase().replace(/_/g, "");

  const normalize = (val: string) =>
    val
      .toLowerCase()
      .replace(/[\s_-]+/g, "")
      .trim();

  switch (typeof type) {
    case "string":
      return normalize(type) === target;

    case "object":
      switch (true) {
        case type.id === CaseType.ANNOUNCEMENT:
          return true;
        case !!type.label:
          return normalize(type.label!) === target;
        default:
          return false;
      }

    default:
      return false;
  }
}

/**
 * Detects whether a case type represents an Engagement.
 * Prefers stable id matching and falls back to normalized label matching.
 */
export function isEngagementType(type: CaseTypeInput): boolean {
  if (!type) return false;

  const target = CaseType.ENGAGEMENT.toLowerCase().replace(/_/g, "");

  const normalize = (val: string) =>
    val
      .toLowerCase()
      .replace(/[\s_-]+/g, "")
      .trim();

  switch (typeof type) {
    case "string":
      return normalize(type) === target;

    case "object":
      switch (true) {
        case type.id === CaseType.ENGAGEMENT:
          return true;
        case !!type.label:
          return normalize(type.label!) === target;
        default:
          return false;
      }

    default:
      return false;
  }
}

/**
 * Detects whether a case type represents a Service Request.
 * Prefers stable id matching and falls back to normalized label matching.
 */
export function isServiceRequestType(type: CaseTypeInput): boolean {
  if (!type) return false;

  const target = CaseType.SERVICE_REQUEST.toLowerCase().replace(/_/g, "");

  const normalize = (val: string) =>
    val
      .toLowerCase()
      .replace(/[\s_-]+/g, "")
      .trim();

  switch (typeof type) {
    case "string":
      return normalize(type) === target;

    case "object":
      switch (true) {
        case type.id === CaseType.SERVICE_REQUEST:
          return true;
        case !!type.label:
          return normalize(type.label!) === target;
        default:
          return false;
      }

    default:
      return false;
  }
}

/**
 * Comprehensive check to determine if a created case is a security report.
 * Consolidates multiple possible indicators into a single check.
 *
 * @param {object} caseData - The case data object returned from the API
 * @param {boolean} isInitialSecurityReport - Whether the case was initially created as a security report
 * @returns {boolean} True if the case is a security report
 */
export function isCreatedCaseSecurityReport(
  caseData: {
    isSecurityReport?: boolean;
    reportType?: string;
    type?: CaseTypeInput | { id?: string | null; label?: string | null } | null;
  },
  isInitialSecurityReport: boolean,
): boolean {
  // Check multiple indicators using a switch-based approach
  switch (true) {
    case isInitialSecurityReport:
      return true;
    case caseData.isSecurityReport === true:
      return true;
    case caseData.reportType === CaseReportType.SECURITY:
      return true;
    case typeof caseData.type === "string":
      return caseData.type === CaseType.SECURITY_REPORT_ANALYSIS;
    case caseData.type !== null && caseData.type !== undefined:
      // Type is object - use the existing type checker
      if (typeof caseData.type === "object") {
        const typeObj = caseData.type as {
          id?: string | null;
          label?: string | null;
        };
        if (typeObj.id != null || typeObj.label != null) {
          return isSecurityReportAnalysisType({
            id: typeObj.id ?? "",
            label: typeObj.label ?? "",
          });
        }
      }
      return false;
    default:
      return false;
  }
}

/**
 * Normalizes UTC date string from API (YYYY-MM-DD HH:mm:ss or MM/DD/YYYY HH:mm:ss) to ISO for parsing.
 * Treats input as UTC; output is suitable for display in browser local time.
 *
 * @param {string} dateStr - Raw UTC date string.
 * @returns {string} Normalized ISO string for Date constructor.
 */
export function normalizeUtcDateString(dateStr: string): string {
  const trimmed = dateStr.trim();
  if (/T\d{2}:\d{2}:\d{2}/.test(trimmed) || /Z$/i.test(trimmed)) return trimmed;

  // Match YYYY-MM-DD HH:mm:ss format
  const yyyymmdd =
    /^(\d{4})-(\d{1,2})-(\d{1,2})\s+(\d{1,2}):(\d{2}):(\d{2})$/.exec(trimmed);
  if (yyyymmdd) {
    const [, yyyy, mm, dd, hh, mi, ss] = yyyymmdd;
    return `${yyyy}-${mm!.padStart(2, "0")}-${dd!.padStart(2, "0")}T${hh!.padStart(2, "0")}:${mi}:${ss}Z`;
  }

  // Match MM/DD/YYYY HH:mm:ss format
  const mmddyyyy =
    /^(\d{1,2})\/(\d{1,2})\/(\d{4})\s+(\d{2}):(\d{2}):(\d{2})$/.exec(trimmed);
  if (mmddyyyy) {
    const [, mm, dd, yyyy, hh, mi, ss] = mmddyyyy;
    return `${yyyy}-${mm!.padStart(2, "0")}-${dd!.padStart(2, "0")}T${hh}:${mi}:${ss}Z`;
  }
  return trimmed;
}

/**
 * Converts a UTC date string to datetime-local input value (YYYY-MM-DDTHH:mm).
 *
 * @param {string} utcStr - UTC date string (ISO or YYYY-MM-DD HH:mm:ss).
 * @returns {string} Local datetime-local value for input.
 */
export function utcToDatetimeLocal(utcStr: string | null | undefined): string {
  if (!utcStr) return "";
  const normalized = normalizeUtcDateString(utcStr.trim());
  const d = new Date(normalized);
  if (Number.isNaN(d.getTime())) return "";
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  const h = String(d.getHours()).padStart(2, "0");
  const min = String(d.getMinutes()).padStart(2, "0");
  return `${y}-${m}-${day}T${h}:${min}`;
}

/**
 * Builds a datetime-local input value from API strings: unzoned `YYYY-MM-DD HH:mm:ss` or
 * `YYYY-MM-DDTHH:mm:ss` as local wall time; zoned/ISO uses {@link utcToDatetimeLocal}.
 *
 * @param dateStr - Raw timestamp from API.
 * @returns {string} `YYYY-MM-DDTHH:mm` or empty if invalid.
 */
export function toDatetimeLocalInputFromApiString(
  dateStr: string | null | undefined,
): string {
  if (!dateStr?.trim()) return "";
  const t = dateStr.trim();
  const ms = parseApiLocalDateTimeMs(t);
  if (!Number.isNaN(ms)) {
    const d = new Date(ms);
    const pad = (x: number) => String(x).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }
  return utcToDatetimeLocal(t);
}

/**
 * Parses `createdOn` for chat/comments: local wall `YYYY-MM-DD HH:mm:ss`, else UTC-normalized parse.
 *
 * @param createdOn - API timestamp.
 * @returns {Date} Parsed date or current date if unparseable.
 */
export function dateFromApiCreatedOn(
  createdOn: string | null | undefined,
): Date {
  if (!createdOn?.trim()) return new Date();
  const localMs = parseApiLocalDateTimeMs(createdOn);
  if (!Number.isNaN(localMs)) return new Date(localMs);
  const normalized = normalizeUtcDateString(createdOn.trim());
  const d = new Date(normalized);
  return Number.isNaN(d.getTime()) ? new Date() : d;
}

/**
 * Strips "[Customer]" or "[CUSTOMER]" prefix from call request reason for display in edit form.
 *
 * @param {string} reason - Raw reason from API.
 * @returns {string} Reason without the prefix.
 */
export function stripCustomerPrefixFromReason(reason: string): string {
  return reason.replace(/^\[Customer\]\s*/i, "").trim();
}

/**
 * Formats call-request timestamps for display in user/browser timezone.
 * Supports `YYYY-MM-DDTHH:mm:ss.sssZ`, `YYYY-MM-DD HH:mm:ss`, and `MM/DD/YYYY HH:mm:ss`.
 *
 * @param dateStr - Raw string from the backend.
 * @returns Short English date/time or "--" if unparseable.
 */
export function formatCallRequestBackendDateTimeShort(
  dateStr: string | null | undefined,
): string {
  if (!dateStr?.trim()) return "--";
  const formatted = formatBackendTimestampForDisplay(dateStr, {
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
    hour12: true,
  });
  return formatted ?? "--";
}

/**
 * Time string for cancel/reject copy: matches the card (first preferred time), not `scheduleTime`
 * when the API sends a different value there.
 *
 * @param preferredTimes - From call request.
 * @param scheduleTime - Fallback when no preferred times.
 * @returns Short wall-clock string or "--" if nothing parseable.
 */
export function formatCallRequestPromptScheduledTime(
  preferredTimes: string[] | undefined,
  scheduleTime: string | null | undefined,
): string {
  const firstPreferred = preferredTimes?.find((t) => t?.trim());
  const raw = (firstPreferred ?? scheduleTime ?? "").trim();
  if (!raw) return "--";
  return formatCallRequestBackendDateTimeShort(raw);
}

/**
 * Returns whether the "Open Related Case" button should be shown (within 60 days of closedOn).
 *
 * @param {string | null | undefined} closedOn - Closed date from API (UTC string).
 * @returns {boolean} True if closedOn is missing/invalid (show for backward compat) or within 60 days.
 */
export function isWithinOpenRelatedCaseWindow(
  closedOn: string | null | undefined,
): boolean {
  if (!closedOn) return true;
  const normalized = normalizeUtcDateString(closedOn.trim());
  const closed = new Date(normalized);
  if (Number.isNaN(closed.getTime())) return true;
  const sixtyDaysLater = new Date(closed);
  sixtyDaysLater.setDate(sixtyDaysLater.getDate() + 60);
  return new Date() <= sixtyDaysLater;
}

/**
 * Formats a UTC date string for display in the specified (or browser-local) timezone.
 *
 * @param {string} dateStr - UTC date string (YYYY-MM-DD HH:mm:ss or MM/DD/YYYY HH:mm:ss).
 * @param {"short" | "long"} [formatStr="long"] - The format style.
 * @param {boolean} [includeTimeZoneName=true] - Include timezone suffix (e.g. +GMT).
 * @param {string} [userTimeZone] - IANA timezone string (e.g. "America/New_York"). Falls back to browser local timezone when omitted.
 * @returns {string} Formatted date/time in the specified timezone.
 */
export function formatUtcToLocal(
  dateStr: string | null | undefined,
  formatStr: "short" | "long" = "long",
  includeTimeZoneName = true,
  userTimeZone?: string,
): string {
  if (!dateStr) return "--";
  const tzOption = includeTimeZoneName
    ? { timeZoneName: "short" as const }
    : {};
  const timeZone = resolveDisplayTimeZone(userTimeZone);
  const options: Intl.DateTimeFormatOptions =
    formatStr === "short"
      ? {
          month: "short",
          day: "numeric",
          hour: "numeric",
          minute: "numeric",
          hour12: true,
          ...tzOption,
        }
      : {
          month: "short",
          day: "numeric",
          year: "numeric",
          hour: "numeric",
          minute: "numeric",
          hour12: true,
          ...tzOption,
        };

  const formatted = formatBackendTimestampForDisplay(
    dateStr,
    options,
    timeZone,
  );
  if (!formatted) return "--";

  if (formatStr === "short") {
    return formatted;
  }
  return formatted;
}

/**
 * Formats a UTC date string for display (no timezone suffix like +GMT).
 *
 * @param {string} dateStr - UTC date string (YYYY-MM-DD HH:mm:ss or MM/DD/YYYY HH:mm:ss).
 * @param {"short" | "long"} [formatStr="long"] - The format style.
 * @returns {string} Formatted date/time in local time.
 */
export function formatUtcToLocalNoTimezone(
  dateStr: string | null | undefined,
  formatStr: "short" | "long" = "long",
): string {
  return formatUtcToLocal(dateStr, formatStr, false);
}

/**
 * Formats a date string into a user-friendly date and time format.
 *
 * @param {string} dateStr - The date string to format.
 * @param {"short" | "long"} [formatStr="long"] - The format style.
 * @returns {string} The formatted date and time.
 */
export function formatDateTime(
  dateStr: string | null | undefined,
  formatStr: "short" | "long" = "long",
): string {
  if (!dateStr) return "Not Available";
  const options: Intl.DateTimeFormatOptions =
    formatStr === "short"
      ? {
          month: "short",
          day: "numeric",
          hour: "numeric",
          minute: "numeric",
          hour12: true,
        }
      : {
          month: "short",
          day: "numeric",
          year: "numeric",
          hour: "numeric",
          minute: "numeric",
          hour12: true,
        };
  const formatted = formatBackendTimestampForDisplay(dateStr, options);
  return formatted ?? "Not Available";
}

/**
 * Formats a UTC date string to display only the date (no time) in the user's local timezone.
 *
 * @param {string} dateStr - UTC date string (YYYY-MM-DD HH:mm:ss format from API or ISO format).
 * @returns {string} Formatted date without time (e.g., "Feb 25, 2026").
 */
export function formatDateOnly(dateStr: string | null | undefined): string {
  if (!dateStr) return "Not Available";
  const formatted = formatBackendTimestampForDisplay(dateStr, {
    month: "short",
    day: "numeric",
    year: "numeric",
  });
  return formatted ?? "Not Available";
}

export type ChatActionState =
  | "primary"
  | "info"
  | "success"
  | "warning"
  | "error";

/** Assigned engineer from API: string or { id, label?, name? } object. */
export type AssignedEngineerValue =
  | string
  | { id: string; label?: string; name?: string | null }
  | null
  | undefined;

/** Extracts display string from assigned engineer object (label or name). */
function getAssignedEngineerDisplayValue(obj: {
  id: string;
  label?: string;
  name?: string | null;
}): string {
  return stripStaffNameMarker(obj.label ?? obj.name ?? "");
}

/**
 * Extracts display label from assigned engineer (string or { id, label?, name? } object).
 *
 * @param value - Assigned engineer from API.
 * @returns {string} Display label or empty string if null/undefined.
 */
export function getAssignedEngineerLabel(value: AssignedEngineerValue): string {
  if (value == null || value === "") return "";
  if (typeof value === "object") return getAssignedEngineerDisplayValue(value);
  return typeof value === "string" ? stripStaffNameMarker(value) : "";
}

/**
 * Formats a value for display in case details; null/undefined/empty become "--".
 * Handles assigned engineer object: { id, label? } or { id, name? } -> display value.
 *
 * @param value - Raw value from API or state.
 * @returns {string} Display string.
 */
export function formatValue(
  value:
    | string
    | number
    | { id: string; label?: string; name?: string | null }
    | null
    | undefined,
): string {
  if (value == null || value === "") return "--";
  if (typeof value === "object")
    return getAssignedEngineerDisplayValue(value) || "--";
  return String(value);
}

/**
 * Derives initials from a name string or assigned engineer object (e.g. "John Doe" -> "JD").
 *
 * @param name - Full name string or { id, label?, name? } object from API.
 * @returns {string} Up to 2 uppercase initials, or "--" if empty/invalid.
 */
export function getInitials(
  name:
    | string
    | { id: string; label?: string; name?: string | null }
    | null
    | undefined,
): string {
  const rawLabel =
    typeof name === "object" && name
      ? getAssignedEngineerDisplayValue(name)
      : name;
  const label = typeof rawLabel === "string" ? stripStaffNameMarker(rawLabel) : rawLabel;
  if (!label || typeof label !== "string") return "--";
  // Only ever the first two words -- first name, last name -- never
  // whatever comes after. More defensive than stripStaffNameMarker alone:
  // it keeps the avatar clean against any OTHER trailing marker/icon this
  // codebase doesn't yet know to recognize too, since a third (or later)
  // word is never looked at at all.
  const initials = label
    .trim()
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((n) => n[0])
    .join("")
    .toUpperCase();
  return initials || "--";
}

/**
 * Formats SLA response time from milliseconds (string or number) to human-readable (e.g. "4 hours", "2 days").
 *
 * @param ms - Milliseconds as string or number from API.
 * @returns {string} Formatted string or "--" if invalid.
 */
export function formatSlaResponseTime(
  ms: string | number | null | undefined,
): string {
  const n = typeof ms === "string" ? parseInt(ms, 10) : ms;
  if (n == null || Number.isNaN(n) || n < 0) return "--";
  if (n < 60_000) {
    const seconds = Math.floor(n / 1000);
    return `${seconds} second${seconds === 1 ? "" : "s"}`;
  }
  if (n < 3600_000) {
    const minutes = Math.floor(n / 60_000);
    return `${minutes} minute${minutes === 1 ? "" : "s"}`;
  }
  if (n < 86400_000) {
    const hours = Math.floor(n / 3600_000);
    return `${hours} hour${hours === 1 ? "" : "s"}`;
  }
  const days = Math.floor(n / 86400_000);
  return `${days} day${days === 1 ? "" : "s"}`;
}

/**
 * Formats byte count for display (e.g. 1024 -> "1 KB", 245760 -> "240 KB").
 *
 * @param bytes - Size in bytes (number or string from API).
 * @returns {string} Formatted string like "1.2 MB" or "18 KB".
 */
export function formatFileSize(
  bytes: number | string | null | undefined,
): string {
  const n = typeof bytes === "string" ? parseInt(bytes, 10) : bytes;
  if (n == null || Number.isNaN(n)) return "--";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1).replace(/\.0$/, "")} KB`;
  return `${(n / (1024 * 1024)).toFixed(1).replace(/\.0$/, "")} MB`;
}

/**
 * The size of a file as a number of bytes for a download, or undefined when it is
 * not known. A download of a known small file goes through the browser's own
 * download (so it shows in its download list); only an unknown or large size opens
 * the save dialog.
 */
export function downloadSizeOf(
  bytes: number | string | null | undefined,
): number | undefined {
  const n = typeof bytes === "string" ? parseInt(bytes, 10) : bytes;
  return n != null && Number.isFinite(n) && n > 0 ? n : undefined;
}

/**
 * Returns whether to show View or Resume for a chat status.
 *
 * @param status - Chat status string (e.g. Resolved, Still Open, Abandoned).
 * @returns {ChatAction} "view" or "resume".
 */
export function getChatStatusAction(status: string): ChatAction {
  const normalized = status?.toLowerCase() || "";

  switch (true) {
    case normalized.includes("open"):
    case normalized.includes("active"):
    case normalized.includes("abandoned"):
      return ChatAction.RESUME;
    default:
      return ChatAction.VIEW;
  }
}

/**
 * Returns the color for a chat action button.
 *
 * @param action - The action type ("view" or "resume").
 * @returns {ChatActionState} Palette color path.
 */
export function getChatActionColor(action: ChatAction): ChatActionState {
  switch (action) {
    case ChatAction.RESUME:
      return "warning";
    case ChatAction.VIEW:
      return "info";
    default:
      return "primary";
  }
}

/**
 * Returns the color path for a chat status.
 *
 * @param status - Chat status string.
 * @returns {string} Palette color path.
 */
export function getChatStatusColor(status: string): string {
  const normalized = status?.toLowerCase() || "";

  switch (true) {
    case normalized.includes(ChatStatus.RESOLVED.toLowerCase()):
      return "success.main";
    case normalized.includes(ChatStatus.OPEN.toLowerCase()):
      return "info.main";
    case normalized.includes(ChatStatus.ABANDONED.toLowerCase()):
      return "error.main";
    default:
      return "secondary.main";
  }
}

/**
 * Returns the color path for a conversation status.
 *
 * @param status - Conversation status string.
 * @returns {string} Palette color path.
 */
export function getConversationStatusColor(status: string): string {
  const normalized = status?.toLowerCase() || "";

  switch (true) {
    case normalized.includes(ConversationStatus.ABANDONED.toLowerCase()):
      return colors.grey[500];
    case normalized.includes(ConversationStatus.CLOSE.toLowerCase()):
      return colors.grey[600];
    case normalized.includes(ConversationStatus.ACTIVE.toLowerCase()):
      return colors.green[500];
    case normalized.includes(ConversationStatus.CONVERTED.toLowerCase()):
      return colors.orange[500];
    case normalized.includes(ConversationStatus.OPEN.toLowerCase()):
      return colors.lightBlue[500];
    case normalized.includes(ConversationStatus.RESOLVED.toLowerCase()):
      return colors.purple[300];
    default:
      return colors.grey[500];
  }
}

/**
 * Returns the icon component for a conversation status.
 *
 * @param status - Conversation status string.
 * @returns {ComponentType} Icon component.
 */
export function getConversationStatusIcon(status?: string): ComponentType<{
  size?: number;
  color?: string;
}> {
  const normalized = status?.toLowerCase() || "";

  switch (true) {
    case normalized.includes(ConversationStatus.ABANDONED.toLowerCase()):
      return XCircle;
    case normalized.includes(ConversationStatus.CLOSE.toLowerCase()):
      return XCircle;
    case normalized.includes(ConversationStatus.ACTIVE.toLowerCase()):
      return Activity;
    case normalized.includes(ConversationStatus.CONVERTED.toLowerCase()):
      return CheckCircle;
    case normalized.includes(ConversationStatus.OPEN.toLowerCase()):
      return PlayCircle;
    case normalized.includes(ConversationStatus.RESOLVED.toLowerCase()):
      return CircleCheck;
    default:
      return CircleAlert;
  }
}

/**
 * Returns sx object for SupportOverviewCard-style colored chips.
 *
 * @param {string} colorPath - Theme palette path (e.g. "success.main", "info.main").
 * @param {Theme} theme - Oxygen UI theme.
 * @returns {object} MUI sx object for Chip.
 */
export function getSupportOverviewChipSx(
  colorPath: string,
  theme: Theme,
): Record<string, unknown> {
  const resolvedColor = resolveColorFromTheme(colorPath, theme);
  return {
    bgcolor: alpha(resolvedColor, 0.1),
    color: resolvedColor,
    height: 20,
    fontSize: "0.75rem",
  };
}

/**
 * Returns sx object for plain (non-colored) chips.
 *
 * @returns {object} MUI sx object for Chip.
 */
export function getPlainChipSx(): Record<string, unknown> {
  return {
    height: 20,
    fontSize: "0.75rem",
  };
}

/**
 * Resolves a color from the theme palette for the alpha() utility.
 *
 * @param path - Color path.
 * @param theme - Oxygen UI theme.
 * @returns {string} The resolved color string.
 */
export function resolveColorFromTheme(path: string, theme: Theme): string {
  return (
    (path
      .split(".")
      .reduce<unknown>(
        (acc, part) =>
          (acc as Record<string, unknown> | null | undefined)?.[part],
        theme.palette as unknown,
      ) as string) || path
  );
}

/**
 * Formats a date string or Date object into a relative time (e.g., "2 days ago", "1 hour ago").
 *
 * @param date - Date string or Date object.
 * @returns {string} Human readable relative time.
 */
export function formatRelativeTime(date: string | Date | undefined): string {
  if (!date) return "--";

  const d = typeof date === "string" ? parseBackendTimestamp(date) : date;
  if (!d) return "--";
  if (isNaN(d.getTime())) return "--";

  const now = new Date();
  const diffInSeconds = Math.floor((now.getTime() - d.getTime()) / 1000);

  if (diffInSeconds < 60) return "just now";

  const diffInMinutes = Math.floor(diffInSeconds / 60);
  if (diffInMinutes < 60) {
    return `${diffInMinutes} minute${diffInMinutes === 1 ? "" : "s"} ago`;
  }

  const diffInHours = Math.floor(diffInMinutes / 60);
  if (diffInHours < 24) {
    return `${diffInHours} hour${diffInHours === 1 ? "" : "s"} ago`;
  }

  const diffInDays = Math.floor(diffInHours / 24);
  if (diffInDays < 30) {
    return `${diffInDays} day${diffInDays === 1 ? "" : "s"} ago`;
  }

  const diffInMonths = Math.floor(diffInDays / 30);
  if (diffInMonths < 12) {
    return `${diffInMonths} month${diffInMonths === 1 ? "" : "s"} ago`;
  }

  const diffInYears = Math.floor(diffInMonths / 12);
  return `${diffInYears} year${diffInYears === 1 ? "" : "s"} ago`;
}

/**
 * Derives the label and pluralized "all" label from a filter ID.
 *
 * `caseType`, `createdBy` and `state` have fixed wording (`state` reads as
 * "Status" so every list page matches); any other ID is capitalised and
 * pluralized.
 *
 * @param id - The filter ID (e.g., "status").
 * @returns { label: string; allLabel: string } The derived labels.
 */
export function deriveFilterLabels(id: string): {
  label: string;
  allLabel: string;
} {
  if (id === "caseType") {
    return { label: "Case Type", allLabel: "All Case Types" };
  }
  if (id === "createdBy") {
    return { label: "Created By", allLabel: "All Users" };
  }
  // Change requests and chat history key their filter as "state", but every
  // list page words it "Status" (cases, announcements, security).
  if (id === "state") {
    return { label: "Status", allLabel: "All Statuses" };
  }
  const label = id.charAt(0).toUpperCase() + id.slice(1);
  const allLabel = `All ${
    label.endsWith("s")
      ? `${label}es`
      : label.endsWith("y")
        ? `${label.slice(0, -1)}ies`
        : `${label}s`
  }`;

  return { allLabel, label };
}

/** Attachment file category for icon selection. TODO: Replace with enum in a later PR. */
export type AttachmentFileCategory =
  | "image"
  | "pdf"
  | "archive"
  | "text"
  | "file";

/**
 * Returns the file category for attachment icon/display (image, pdf, archive, text, file).
 *
 * @param fileName - File name.
 * @param type - MIME type.
 * @returns {AttachmentFileCategory} The category.
 */
export function getAttachmentFileCategory(
  fileName: string,
  type: string,
): AttachmentFileCategory {
  const n = fileName.toLowerCase();
  const t = type.toLowerCase();
  if (
    /\.(png|jpe?g|gif|webp|svg|bmp|ico)$/i.test(n) ||
    t.startsWith("image/")
  ) {
    return "image";
  }
  if (/\.pdf$/i.test(n) || t.includes("pdf")) return "pdf";
  if (
    /\.(zip|rar|7z|tar|gz)$/i.test(n) ||
    t.includes("zip") ||
    t.includes("archive")
  ) {
    return "archive";
  }
  if (/\.(log|txt)$/i.test(n) || t.startsWith("text/")) return "text";
  return "file";
}

/**
 * Returns the icon component for a given case status label.
 *
 * @param statusLabel - The case status label.
 * @returns {ComponentType<{ size?: number }>} The icon component.
 */
export function getStatusIcon(
  statusLabel?: string,
): ComponentType<{ size?: number }> {
  const normalized = statusLabel?.toLowerCase() || "";

  switch (true) {
    case normalized === CaseStatus.OPEN.toLowerCase():
      return CircleAlert;
    case normalized === CaseStatus.WORK_IN_PROGRESS.toLowerCase():
    case normalized === LEGACY_WORK_IN_PROGRESS_LABEL.toLowerCase():
      return Clock;
    case normalized === CaseStatus.AWAITING_INFO.toLowerCase():
      return MessageCircle;
    case normalized === CaseStatus.WAITING_ON_WSO2.toLowerCase():
      return CircleQuestionMark;
    case normalized === CaseStatus.SOLUTION_PROPOSED.toLowerCase():
      return CircleCheck;
    case normalized === CaseStatus.CLOSED.toLowerCase():
      return CircleX;
    case normalized === CaseStatus.REOPENED.toLowerCase():
      return RotateCcw;
    default:
      return CircleAlert;
  }
}

/**
 * Returns the Oxygen UI color path for a given call request status label.
 *
 * @param status - The call request status (e.g., "SCHEDULED", "PENDING").
 * @returns {string} The Oxygen UI color path.
 */
export function getCallRequestStatusColor(status?: string): string {
  const normalized = status?.toLowerCase() || "";

  switch (true) {
    case normalized.includes(CallRequestStatus.SCHEDULED.toLowerCase()):
      return "info.main";
    case normalized.includes(CallRequestStatus.PENDING.toLowerCase()):
    case normalized.includes(CallRequestStatus.IN_PROGRESS.toLowerCase()):
      return "warning.main";
    case normalized.includes(CallRequestStatus.COMPLETED.toLowerCase()):
      return "success.main";
    case normalized.includes(CallRequestStatus.CANCELED.toLowerCase()):
    case normalized.includes(CallRequestStatus.REJECTED.toLowerCase()):
      return "error.main";
    default:
      return "text.secondary";
  }
}

/**
 * Maps severity API label (e.g. "Critical (P1)") to display name (S0-S4).
 *
 * @param {string} label - The severity label from API.
 * @returns {string} Mapped display name (S0, S1, S2, S3, S4) or original if no match.
 */
export function mapSeverityToDisplay(label?: string): string {
  if (!label) return "—";
  const trimmed = label.trim();
  const direct = SEVERITY_LABEL_TO_DISPLAY[trimmed];
  if (direct) return direct;
  const lower = trimmed.toLowerCase();
  const entry = Object.entries(SEVERITY_LABEL_TO_DISPLAY).find(
    ([k]) => k.toLowerCase() === lower,
  );
  return entry?.[1] ?? label;
}

/**
 * Whether a severity chip should be shown (hide when API has no severity to avoid "—" chips).
 *
 * @param label - Raw severity label from API.
 * @returns {boolean} True when severity is present and maps to a display value.
 */
export function hasSeverityLabelForChip(label?: string | null): boolean {
  if (label == null || String(label).trim() === "") {
    return false;
  }
  const display = mapSeverityToDisplay(label).trim();
  return display !== "—" && display !== "";
}

/**
 * Returns true if the case has S0 (Catastrophic) severity.
 * Used to filter out S0 cases when project type is not Managed Cloud Subscription.
 *
 * @param caseItem - Case with optional severity.
 * @returns {boolean}
 */
export function isS0Case(caseItem: {
  severity?: { label?: string } | null;
}): boolean {
  return isS0SeverityLabel(caseItem?.severity?.label);
}

/**
 * Returns the Oxygen UI color path for a given severity label.
 *
 * @param {string} label - The severity label.
 * @returns {string} The Oxygen UI color path.
 */
export function getSeverityColor(label?: string): string {
  const normalized = mapSeverityToDisplay(label);
  // Strip any parenthetical suffix (e.g. "S4(Query)" → "S4") before comparing.
  const token = normalized.replace(/\s*\(.*$/, "").toUpperCase();
  switch (token) {
    case "S0":
      return "error.main";
    case "S1":
      return "warning.main";
    case "S2":
      return "info.main";
    case "S3":
      return "secondary.main";
    case "S4":
      return "success.main";
    default:
      return "text.primary";
  }
}

/**
 * Returns the color for a given case status label: a hex color, or a theme
 * palette path for callers to pass through {@link resolveColorFromTheme}.
 *
 * @param {string} label - The case status label.
 * @returns {string} Hex color string (e.g. colors.blue[500]) or palette path.
 */
export function getStatusColor(label?: string): string {
  switch (label) {
    case CaseStatus.OPEN:
      return colors.lightBlue[500];
    case CaseStatus.WORK_IN_PROGRESS:
    case LEGACY_WORK_IN_PROGRESS_LABEL:
      // The same orange the dashboard's cases table gives In Progress.
      return "warning.main";
    case CaseStatus.AWAITING_INFO:
      return colors.orange[900];
    case CaseStatus.WAITING_ON_WSO2:
      return colors.yellow[800];
    case CaseStatus.SOLUTION_PROPOSED:
      return colors.purple[300];
    case CaseStatus.CLOSED:
      return colors.grey[500];
    case CaseStatus.REOPENED:
      return colors.pink[500];
    default:
      return colors.grey[500];
  }
}

/**
 * Returns the icon element for a given case status label (avoids creating a component during render).
 *
 * @param statusLabel - The case status label.
 * @param size - Icon size in pixels.
 * @returns {ReactNode} The icon element.
 */
export function getStatusIconElement(
  statusLabel: string | null | undefined,
  size = 12,
): ReactNode {
  const Icon = getStatusIcon(statusLabel ?? undefined);
  return createElement(Icon, { size });
}

/**
 * Converts [code]...[/code] tags to HTML <code> elements for proper display.
 * Handles inline usage like "Case Task [code]CSTASK0010746[/code] has been created".
 *
 * @param content - Raw content string.
 * @returns {string} Content with [code] tags replaced by <code> elements.
 */
export function convertCodeTagsToHtml(content: string): string {
  if (!content || typeof content !== "string") return "";
  const normalized = content
    .replace(/\[\\\/code\]/gi, "[/code]")
    .replace(/\[\\\/CODE\]/g, "[/code]")
    .replace(/\[\\code\]/gi, "[code]")
    .replace(/\[\\CODE\]/g, "[code]")
    .replace(/\[\/code\]\s*\[code\]/gi, "[/code]\n[code]");
  return normalized
    .replace(/\[code\]([\s\S]*?)\[\/code\]/gi, "<code>$1</code>")
    .replace(/\[\/?code\]/gi, "\n");
}

/**
 * Strips all [code]...[/code] blocks and returns concatenated inner HTML.
 * Used for multi-block content to avoid grey <code> background on structured sections.
 *
 * @param content - Raw content with one or more [code]...[/code] blocks.
 * @returns {string} Inner HTML without code wrappers.
 */
export function stripAllCodeBlocks(content: string): string {
  if (!content || typeof content !== "string") return "";
  const normalized = content
    .replace(/\[\\\/code\]/gi, "[/code]")
    .replace(/\[\\\/CODE\]/g, "[/code]")
    .replace(/\[\\code\]/gi, "[code]")
    .replace(/\[\\CODE\]/g, "[code]")
    .replace(/\[\/code\]\s*\[code\]/gi, "[/code]\n[code]");
  return normalized
    .replace(/\[code\]([\s\S]*?)\[\/code\]/gi, "$1\n")
    .replace(/\[\/?code\]/gi, "\n");
}

// Block-level and line-break elements. Whitespace next to one of these is never
// content: a block starts its own line whatever surrounds it.
const BLOCK_TAGS =
  "p|div|ul|ol|li|dl|dt|dd|table|thead|tbody|tfoot|tr|th|td|caption|h[1-6]|blockquote|pre|br|hr";
const HTML_STRUCTURE_TAG = new RegExp(`<(?:${BLOCK_TAGS})\\b[^<>]*>`, "i");
// A newline with the indentation and blank space around it.
const NEWLINE_WHITESPACE = "[ \\t]*[\\r\\n][ \\t\\r\\n]*";
// `<pre>`/`<code>` content is whitespace-sensitive by design (a snippet's own
// line breaks and indentation), so it is matched whole and left untouched.
const PRESERVED_ELEMENT = "(?<kept><(?<tag>pre|code)\\b[\\s\\S]*?<\\/\\k<tag>\\s*>)";
const NEWLINE_AROUND_BLOCK = new RegExp(
  `${PRESERVED_ELEMENT}|${NEWLINE_WHITESPACE}(?=<\\/?(?:${BLOCK_TAGS})\\b)|(?<=<\\/?(?:${BLOCK_TAGS})\\b[^<>]*>)${NEWLINE_WHITESPACE}`,
  "gi",
);
const NEWLINE_IN_TEXT = new RegExp(`${PRESERVED_ELEMENT}|${NEWLINE_WHITESPACE}`, "gi");

/**
 * Removes the whitespace that only exists because HTML *source* was laid out
 * for reading: the newlines and indentation between `<ul>`, `<li>`, `<p>` and
 * `<br>`, and the line wraps inside a paragraph, so it is not printed.
 *
 * Paragraphs are `white-space: pre-wrap` in the comment card (editor-authored
 * text relies on it), which prints a newline inside a hand-wrapped `<p>` as a
 * line break plus its indentation. A browser, and ServiceNow, treat a newline
 * in HTML source as an ordinary space.
 *
 * Deliberately narrow, so nothing else changes:
 * - Only content with real block/`<br>` markup is touched; plain text is left alone.
 * - Only whitespace that contains a newline is touched; runs of spaces typed in
 *   the editor are kept.
 * - `<pre>` and `<code>` content is never touched, so code snippets keep their
 *   line breaks and indentation.
 * - A newline inside text becomes a space only when the source also has a
 *   newline next to a block tag (the sign of laid-out source), so a note that
 *   mixes a stray `<br>` with intentional line breaks keeps them.
 *
 * @param html - HTML string.
 * @returns {string} HTML without the layout newlines and indentation.
 */
export function collapseHtmlSourceWhitespace(html: string): string {
  if (!html || !HTML_STRUCTURE_TAG.test(html)) return html;
  let sawLaidOutSource = false;
  const withoutEdgeNewlines = html
    .replace(/^[ \t]*[\r\n][ \t\r\n]*/, "")
    .replace(/[ \t\r\n]*[\r\n][ \t]*$/, "")
    .replace(NEWLINE_AROUND_BLOCK, (match, ...args) => {
      const groups = args[args.length - 1] as { kept?: string };
      if (groups.kept !== undefined) return match;
      sawLaidOutSource = true;
      return "";
    });
  if (!sawLaidOutSource) return withoutEdgeNewlines;
  return withoutEdgeNewlines.replace(NEWLINE_IN_TEXT, (match, ...args) => {
    const groups = args[args.length - 1] as { kept?: string };
    return groups.kept !== undefined ? match : " ";
  });
}

/**
 * {@link collapseHtmlSourceWhitespace} applied to the inside of each
 * `[code]...[/code]` block and, separately, to the text around the blocks. ServiceNow's
 * `[code]` marks a stretch as raw HTML; text outside it is normally plain, and
 * plain text is left alone by the helper (its newlines are line breaks), but HTML
 * source laid out outside a block is cleaned the same way as inside one. The
 * markers themselves are kept exactly as written, legacy escaped ones
 * (`[\code]`, `[\/code]`) included, so the unwrapping functions see the same
 * input they always did.
 *
 * @param content - Raw content with `[code]...[/code]` blocks.
 * @returns {string} Content with each block's HTML source whitespace removed.
 */
export function collapseCodeBlockWhitespace(content: string): string {
  const codeBlock = /(\[\\?code\])([\s\S]*?)(\[\\?\/code\])/gi;
  const collapseBlock = (_match: string, open: string, inner: string, close: string): string =>
    `${open}${collapseHtmlSourceWhitespace(inner)}${close}`;
  // Each block is swapped for a placeholder so the text around it is cleaned in
  // one pass with the right context (a newline on either side of a block is
  // judged against its neighbours, not cut off at the marker) and so markup
  // inside a block never decides whether the outside is laid-out HTML.
  if (/[\uE000\uE001]/.test(content)) return content.replace(codeBlock, collapseBlock);
  const blocks: string[] = [];
  const masked = content.replace(codeBlock, (...args) => {
    blocks.push(collapseBlock(...(args as [string, string, string, string])));
    return `\uE000${blocks.length - 1}\uE001`;
  });
  return collapseHtmlSourceWhitespace(masked).replace(
    /\uE000(\d+)\uE001/g,
    (_match, index: string) => blocks[Number(index)],
  );
}

/**
 * Cleans the layout whitespace out of a raw comment body before its `[code]`
 * markers are unwrapped: inside each `[code]` block when the body has any, else
 * across the whole body. See {@link collapseHtmlSourceWhitespace}.
 *
 * @param content - Raw comment content.
 * @returns {string} Content ready for the `[code]` unwrapping functions.
 */
export function collapseCommentSourceWhitespace(content: string): string {
  if (!content || typeof content !== "string") return "";
  return /\[\\?\/?code\]/i.test(content)
    ? collapseCodeBlockWhitespace(content)
    : collapseHtmlSourceWhitespace(content);
}

// A tag-shaped substring anywhere in the content -- a far looser test than
// HTML_STRUCTURE_TAG (block tags only), deliberately: a comment carrying
// *any* real markup (inline tags like <b>/<span> included) must go through
// the existing HTML-handling pipeline unchanged, not have its genuine tags
// escaped into visible text.
const ANY_HTML_TAG = /<[a-z][\s\S]*>/i;

/**
 * Converts a plain-text comment body -- one with no HTML markup at all, such
 * as a ServiceNow system-generated notice ("Please note that this case has
 * been closed due to inactivity...") -- into safe HTML that actually
 * preserves its line breaks when rendered.
 *
 * {@link collapseHtmlSourceWhitespace}'s own tests document that plain text's
 * real newlines are deliberately left untouched ("leaves plain text and
 * editor output alone"), on the assumption they still read as real line
 * breaks -- true in a `<textarea>` or a `white-space: pre` context, but not
 * once the string reaches `dangerouslySetInnerHTML`: a bare `\n` inside HTML
 * source renders as an ordinary space (or nothing), the same fact that
 * function's own doc comment explains for *laid-out* HTML source, so a
 * purely plain-text comment collapsed into a single run-on line with no
 * paragraph breaks at all -- reported live.
 *
 * HTML-escapes the whole string first (so a literal `<`/`&` the author typed
 * — e.g. quoting a tag by hand — shows as text, not markup) and only then
 * replaces each real newline with `<br>`, after escaping has already turned
 * any structural character inert.
 *
 * A no-op for anything that already looks like real HTML (any tag at all,
 * not just the block tags collapseHtmlSourceWhitespace cares about) or
 * carries a ServiceNow `[code]`/`[/code]` marker -- both already go through
 * the existing HTML/code-block pipeline, which must not be double-processed
 * here.
 *
 * @param content - Raw comment content, already run through
 *   {@link collapseCommentSourceWhitespace}.
 * @returns {string} HTML with real line breaks preserved as `<br>`, or the
 *   input unchanged if it already contains markup.
 */
// Matches a bare "Hello,"/"Hi Team," opening greeting only -- `[^,]*` (no
// comma allowed before the trailing one) keeps this from also matching a
// sentence that merely starts with a greeting word and has its own comma,
// e.g. "Hi, I checked the configuration,".
const GREETING_OPENING_LINE = /^(?:hello|hi|hey|dear)\b[^,]*,\s*$/i;
// Matches a bare sign-off line only (e.g. "Thanks,", "Thanks and Regards,",
// "Best regards") -- not a sentence that merely starts with one of these
// words (e.g. "Thanks for your patience"). Matched against the already
// HTML-escaped line, so "&" must also match its escaped form "&amp;".
const SIGN_OFF_LINE =
  /^(?:thanks(?:\s+(?:and|&(?:amp;)?)\s+regards)?|thank you|regards|kind regards|best regards)\s*[,.]?\s*$/i;

export function plainTextCommentToHtml(content: string): string {
  if (!content || typeof content !== "string") return "";
  if (ANY_HTML_TAG.test(content) || /\[\\?\/?code\]/i.test(content)) {
    return content;
  }
  const escaped = content
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");

  // A single Enter between an opening "Hello,"-style greeting and the body,
  // or between the body and a "Thanks,"-style sign-off, renders as a bare
  // <br> with no visual gap -- reported live as a cramped-looking email
  // when the author didn't leave a blank line themselves. Insert one
  // automatically at those two boundaries (and only those, and only when
  // the author hasn't already left a blank line there) so the common
  // greeting/body/sign-off shape always reads as separate paragraphs.
  const lines = escaped.split(/\r\n|\r|\n/);
  const withSpacing: string[] = [];
  lines.forEach((line, i) => {
    withSpacing.push(line);
    const next = lines[i + 1];
    if (next === undefined) return;
    const alreadyBlank = line.trim() === "" || next.trim() === "";
    const isGreetingBoundary = i === 0 && GREETING_OPENING_LINE.test(line.trim());
    const isSignOffBoundary = SIGN_OFF_LINE.test(next.trim());
    if (!alreadyBlank && (isGreetingBoundary || isSignOffBoundary)) {
      withSpacing.push("");
    }
  });
  return withSpacing.join("<br>");
}

/**
 * Removes leading <br>, <br/>, <br /> and whitespace from HTML.
 * Fixes extra blank first line from content like "[code]<br><b>...</b>[/code]".
 *
 * @param html - HTML string.
 * @returns {string} HTML with leading br/whitespace removed.
 */
export function trimLeadingBr(html: string): string {
  if (!html || typeof html !== "string") return "";
  return html.replace(/^(\s*<br\s*\/?>\s*)+/i, "").trimStart();
}

/**
 * Returns true if content has exactly one top-level [code]...[/code] wrapper
 * (no multiple [code] blocks). Used to decide between stripCodeWrapper and convertCodeTagsToHtml.
 *
 * @param content - Raw content string.
 * @returns {boolean} True when single wrapper.
 */
export function hasSingleCodeWrapper(content: string): boolean {
  if (!content || typeof content !== "string") return false;
  const trimmed = content.trim();
  if (!trimmed.startsWith("[code]") || !trimmed.endsWith("[/code]")) {
    return false;
  }
  const codeOpen = trimmed.match(/\[code\]/gi);
  const codeClose = trimmed.match(/\[\/code\]/gi);
  return (codeOpen?.length ?? 0) === 1 && (codeClose?.length ?? 0) === 1;
}

/**
 * Strips the [code]...[/code] wrapper from comment content.
 * Only strips when there is exactly one wrapper (use hasSingleCodeWrapper first).
 *
 * @param content - Raw content string.
 * @returns {string} Content without the code wrapper.
 */
export function stripCodeWrapper(content: string): string {
  if (!content || typeof content !== "string") return "";
  const trimmed = content.trim();
  if (!hasSingleCodeWrapper(content)) return content;
  return trimmed.slice(6, -7).trim();
}

/**
 * Strips "Customer comment added" label from comment content.
 * The backend may append this; we hide it from the activity timeline.
 *
 * @param html - HTML content string.
 * @returns {string} Content without the label.
 */
export function stripCustomerCommentAddedLabel(html: string): string {
  if (!html || typeof html !== "string") return "";
  return html
    .replace(/<p>\s*Customer comment added\s*<\/p>/gi, "")
    .replace(/Customer comment added/gi, "")
    .trim();
}

/**
 * Returns true if the comment has content worth displaying (after stripping code wrapper and
 * "Customer comment added" label). Used to hide backend entries that render as empty bubbles.
 *
 * @param comment - Case comment from API.
 * @returns {boolean} True when comment has non-empty displayable content.
 */
export function hasDisplayableContent(comment: CaseComment): boolean {
  const raw = comment.content ?? "";
  const stripped = stripCodeWrapper(raw);
  const withoutLabel = stripCustomerCommentAddedLabel(stripped);
  const textOnly = withoutLabel.replace(/<[^>]+>/g, "").trim();
  if (textOnly.length > 0) return true;
  return /<img\b/i.test(withoutLabel);
}

export type { InlineAttachment };

/** Tags a comment body may carry: a formatting set, nothing that takes input or restyles the page. */
const STRICT_ALLOWED_TAGS = [
  "p", "br", "b", "strong", "i", "em", "u", "s", "span", "div", "a", "ul", "ol", "li",
  "blockquote", "code", "pre", "h1", "h2", "h3", "h4", "h5", "h6", "img",
  "table", "thead", "tbody", "tr", "td", "th",
];

/**
 * Attributes a comment body may carry. Event handlers are not listed and `style`
 * is not listed: the only styles in the output are the ones
 * {@link tightenCommentFragment} rebuilds (see {@link textAlignDeclaration} and
 * {@link NESTED_LIST_ITEM_STYLE}). `class` is listed only so that {@link NESTED_LIST_ITEM_CLASS}
 * reaches {@link tightenCommentFragment}, which removes every other class.
 */
const STRICT_ALLOWED_ATTR = [
  "href", "title", "target", "rel", "src", "alt", "width", "height", "colspan", "rowspan", "align", "class",
];

/**
 * The class the rich text editor puts on the wrapper item around a nested list,
 * and the style it writes beside it so that views without the editor's own CSS
 * show no bullet for it. This one marker is kept, on an `li` only, and the style
 * is the fixed value below: it is written here, never copied from the input.
 */
const NESTED_LIST_ITEM_CLASS = "editor-list-item-nested";
const NESTED_LIST_ITEM_STYLE = "list-style-type: none; counter-increment: list-item 0";

/**
 * Block elements whose text alignment is kept: those the rich text editor can
 * align (paragraph, heading, quote, list item), plus `div`.
 */
const ALIGNABLE_TAGS = new Set(["P", "H1", "H2", "H3", "H4", "H5", "H6", "LI", "BLOCKQUOTE", "DIV"]);
const TEXT_ALIGN_VALUES = new Set(["left", "center", "right", "justify", "start", "end"]);

/**
 * The only part of an incoming `style` attribute that survives: a rebuilt
 * `text-align` declaration with a value from {@link TEXT_ALIGN_VALUES}, or null.
 * The input string is never returned. As in CSS, the last valid declaration wins.
 */
function textAlignDeclaration(style: string | null): string | null {
  let alignment: string | null = null;
  for (const declaration of (style ?? "").split(";")) {
    const colon = declaration.indexOf(":");
    if (colon < 0 || declaration.slice(0, colon).trim().toLowerCase() !== "text-align") continue;
    const value = declaration.slice(colon + 1).trim().toLowerCase();
    if (TEXT_ALIGN_VALUES.has(value)) alignment = value;
  }
  return alignment ? `text-align: ${alignment}` : null;
}

const STRICT_FORBID_TAGS = [
  "style", "form", "input", "button", "select", "textarea", "svg", "math", "iframe", "object", "embed", "script",
];

/** An anchor may only point at http(s) or mailto. */
const STRICT_HREF_PATTERN = /^(?:https?|mailto):/i;

/**
 * An inline image is an attachment reference (see {@link BARE_ATTACHMENT_SRC})
 * or an inline raster base64 `data:` image (see {@link DATA_IMAGE_SRC}). Any
 * other image source (remote http(s), `blob:`, protocol-relative) is refused.
 * The only exceptions are the exact, already-resolved attachment URLs the
 * caller passes in (`allowedImageSrcs`).
 */
// A legacy absolute `https://<host>[/<path>]/<32 hex>.iix` URL, optionally with a query or
// fragment. Only the id is kept; the host and path are never loaded.
const LEGACY_ABSOLUTE_IIX_SRC = /^https?:\/\/[^/?#\s]+(?:\/[^?#\s]*)?\/([a-f0-9]{32})\.iix(?:[?#]\S*)?$/i;
/**
 * An inline raster image: `data:image/(png|jpeg|jpg|gif|webp);base64,` followed
 * only by base64 characters and at most two trailing `=`, with a payload length
 * that is a multiple of four. No whitespace, no other MIME type (not svg+xml,
 * not text/html) and no non-base64 form.
 */
const DATA_IMAGE_SRC = /^data:image\/(?:png|jpe?g|gif|webp);base64,([a-z0-9+/]+={0,2})$/i;

export function isInlineDataImageSrc(src: string): boolean {
  const match = DATA_IMAGE_SRC.exec(src);
  return match !== null && match[1].length % 4 === 0;
}

/** What DOMPurify itself lets through for `href`/`src` before {@link tightenCommentFragment} narrows it per element. */
const STRICT_URI_SOURCE =
  String.raw`(?:https?|mailto):|data:image\/(?:png|jpe?g|gif|webp);base64,|\/?(?:[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}|[a-f0-9]{32})(?:\.iix)?$`;
const STRICT_URI_PATTERN = new RegExp(`^(?:${STRICT_URI_SOURCE})`, "i");

/**
 * DOMPurify config for the strict comment profile. DOMPurify checks every kept
 * attribute value against `ALLOWED_URI_REGEXP` unless the attribute is
 * URI-safe, so the non-URL attributes are declared URI-safe; only `href` and
 * `src` are held to the URI pattern (narrowed per element by
 * `tightenCommentFragment` below).
 */
export const INLINE_COMMENT_HTML_PURIFY = {
  ALLOWED_TAGS: STRICT_ALLOWED_TAGS,
  ALLOWED_ATTR: STRICT_ALLOWED_ATTR,
  FORBID_TAGS: STRICT_FORBID_TAGS,
  FORBID_ATTR: ["style"],
  ALLOW_DATA_ATTR: false,
  ADD_URI_SAFE_ATTR: ["title", "target", "rel", "alt", "width", "height", "colspan", "rowspan", "align"],
  ALLOWED_URI_REGEXP: STRICT_URI_PATTERN,
};

/** Extra image sources a caller has itself produced and so may keep. */
export interface CommentSanitizeOptions {
  /** Exact resolved attachment URLs (see {@link inlineAttachmentImageSrcs}). */
  allowedImageSrcs?: ReadonlySet<string>;
  /**
   * Retained for existing callers. Inline raster base64 `data:` images are kept
   * by default (except under `onlyResolvedImages`), so this no longer changes the result.
   */
  allowDataImages?: boolean;
  /**
   * For a view that renders the sanitised HTML directly, with no attachment
   * resolver after it: keep only the images in `allowedImageSrcs` and drop every
   * other image, so nothing is requested from the portal's own origin.
   */
  onlyResolvedImages?: boolean;
}

const escapeRegExp = (value: string): string => value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/**
 * The exact display URLs an inline-attachment list resolves to, for passing to
 * {@link sanitizeCommentHtml} as `allowedImageSrcs`.
 */
export function inlineAttachmentImageSrcs(
  inlineAttachments?: InlineAttachment[] | null,
): Set<string> {
  const srcs = new Set<string>();
  for (const a of inlineAttachments ?? []) {
    for (const url of [a.previewUrl, a.downloadUrl, a.url]) {
      if (url) srcs.add(url);
    }
  }
  return srcs;
}

/**
 * Applies the element-specific URL rules, style and class filtering and link
 * hardening to an already sanitised fragment. Only ever removes or tightens
 * markup. This runs
 * on the fragment rather than in a DOMPurify hook so the rules do not depend on
 * hook registration (and apply to this policy only).
 */
function tightenCommentFragment(
  fragment: DocumentFragment,
  { allowedImageSrcs, onlyResolvedImages }: CommentSanitizeOptions,
): void {
  for (const node of Array.from(fragment.querySelectorAll("*"))) {
    const alignment = ALIGNABLE_TAGS.has(node.tagName)
      ? textAlignDeclaration(node.getAttribute("style"))
      : null;
    node.removeAttribute("style");
    const styles: string[] = [];
    if (node.hasAttribute("class")) {
      if (node.tagName === "LI" && node.classList.contains(NESTED_LIST_ITEM_CLASS)) {
        node.setAttribute("class", NESTED_LIST_ITEM_CLASS);
        styles.push(NESTED_LIST_ITEM_STYLE);
      } else {
        node.removeAttribute("class");
      }
    }
    if (alignment) styles.push(alignment);
    if (styles.length > 0) node.setAttribute("style", styles.join("; "));
    if (node.tagName === "A") {
      const href = node.getAttribute("href");
      if (href !== null && !STRICT_HREF_PATTERN.test(href.trim())) node.removeAttribute("href");
      if (node.getAttribute("target") === "_blank") {
        node.setAttribute("rel", "noopener noreferrer");
      } else {
        node.removeAttribute("target");
      }
    } else if (node.tagName === "IMG") {
      const src = (node.getAttribute("src") ?? "").trim();
      const legacy = LEGACY_ABSOLUTE_IIX_SRC.exec(src);
      if (allowedImageSrcs?.has(src)) {
        continue;
      } else if (onlyResolvedImages) {
        node.remove();
      } else if (BARE_ATTACHMENT_SRC.test(src)) {
        continue;
      } else if (legacy) {
        // The host is never loaded: the reference is resolved by id.
        node.setAttribute("src", `/${legacy[1]}.iix`);
      } else if (!isInlineDataImageSrc(src)) {
        node.remove();
      }
    } else if (node.hasAttribute("target")) {
      node.removeAttribute("target");
    }
  }
}

/**
 * Sanitizes comment/chat HTML with the strict comment profile
 * ({@link INLINE_COMMENT_HTML_PURIFY}). Applied on display. It must be the LAST
 * transformation before `dangerouslySetInnerHTML`.
 */
export function sanitizeCommentHtml(html: string, options: CommentSanitizeOptions = {}): string {
  const extra = [...(options.allowedImageSrcs ?? [])].map(escapeRegExp);
  const fragment = DOMPurify.sanitize(html, {
    ...INLINE_COMMENT_HTML_PURIFY,
    // `style` is let through this first pass only so the alignment can be read:
    // tightenCommentFragment removes every `style` and rebuilds what is kept.
    ALLOWED_ATTR: [...STRICT_ALLOWED_ATTR, "style"],
    FORBID_ATTR: [],
    ALLOWED_URI_REGEXP: extra.length
      ? new RegExp(`^(?:${STRICT_URI_SOURCE}|${extra.join("|")}$)`, "i")
      : STRICT_URI_PATTERN,
    RETURN_DOM_FRAGMENT: true,
  });
  tightenCommentFragment(fragment, options);
  const holder = document.createElement("div");
  holder.appendChild(fragment);
  return holder.innerHTML;
}

/**
 * Matches a `src` that is exactly an attachment id: an optional single leading
 * slash, a canonical hyphenated UUID or 32 hex chars (case-insensitive), and an
 * optional `.iix` suffix, and nothing else (no query string, extra path
 * segments, scheme or `//` prefix). Content migrated from the legacy data
 * source carries inline images in this shape (`<img src="/<uuid>">`, with the
 * `.iix` suffix dropped). Kept deliberately exact so ordinary image URLs are
 * never mistaken for attachment references.
 */
const BARE_ATTACHMENT_SRC =
  /^\/?([a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}|[a-f0-9]{32})(?:\.iix)?$/i;

/**
 * Whether an inline `<img>` `src` is an attachment reference that must be
 * resolved through the backend: either a `.iix` reference or a bare attachment
 * id as found in migrated content (see {@link BARE_ATTACHMENT_SRC}).
 *
 * @param src - Raw src attribute.
 * @returns {boolean} True when the src should be resolved as an attachment.
 */
export function isInlineImageRefSrc(src: string): boolean {
  return src.includes(".iix") || BARE_ATTACHMENT_SRC.test(src.trim());
}

/**
 * Extracts ServiceNow-style attachment id from img src (relative /id.iix or absolute https://host/id.iix).
 * A bare hyphenated UUID (`/<uuid>`, migrated content) is normalized to the
 * 32-char lowercase form so it dedupes with the `.iix` form of the same
 * attachment and reaches the existing fetch path in the shape it expects.
 *
 * @param src - Raw src attribute.
 * @returns {string} Suspected attachment id/sys_id or empty string.
 */
export function extractInlineImageRefId(src: string): string {
  const s = src.trim();
  const fromPath = s.match(/\/([a-f0-9]{32})\.iix(?:\?|#|$)/i);
  if (fromPath) {
    return fromPath[1];
  }
  const bare = s.match(BARE_ATTACHMENT_SRC);
  if (bare && bare[1].includes("-")) {
    return bare[1].replace(/-/g, "").toLowerCase();
  }
  const tail =
    s
      .replace(/\.iix$/i, "")
      .split("/")
      .pop()
      ?.trim() ?? "";
  if (/^[a-f0-9]{32}$/i.test(tail)) {
    return tail;
  }
  return s
    .replace(/^\//, "")
    .replace(/\.iix$/i, "")
    .trim();
}

function resolveInlineImageDisplaySrc(
  attachment: InlineAttachment,
  originalSrc: string,
): string {
  if (attachment.previewUrl) {
    return attachment.previewUrl;
  }
  return attachment.downloadUrl ?? attachment.url ?? originalSrc;
}

/**
 * Replaces inline image sources in HTML (e.g. /sys_id.iix or /id.iix) with URLs from attachments.
 * Prefers same-origin `https://host/<id>.iix` when the HTML already used that host (matches ServiceNow inline images).
 * Sanitizes the result with DOMPurify to prevent XSS.
 *
 * @param html - HTML string with img tags.
 * @param inlineAttachments - Optional list of attachments (id/downloadUrl or sys_id/url).
 * @returns {string} Sanitized HTML with img src replaced where matching.
 */
export function replaceInlineImageSources(
  html: string,
  inlineAttachments?: InlineAttachment[] | null,
): string {
  if (!html || typeof html !== "string") return "";

  const normalizedHtml = html.replace(/\\\//g, "/");

  if (!inlineAttachments?.length) {
    return sanitizeCommentHtml(normalizedHtml, {
      allowedImageSrcs: inlineAttachmentImageSrcs(inlineAttachments),
    });
  }

  const replaced = normalizedHtml.replace(
    /<img([^>]*?)\s+src\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))([^>]*)>/gi,
    (_match, before, doubleSrc, singleSrc, bareSrc, after) => {
      const src = (doubleSrc ?? singleSrc ?? bareSrc ?? "") as string;
      const refId = extractInlineImageRefId(src);
      // extractInlineImageRefId always returns the dashless, lowercase
      // sys_id form, but comment.inlineAttachments[].id is a dashed UUID
      // (entity-service converts it before sending) -- compare both sides
      // in the same dashless form, or a dashed refId can never match and
      // every inline image falls through to a raw, unconverted fetch that
      // 404s (see support.ts's own history for the HAR that caught this).
      const normalizedRefId = refId.replace(/-/g, "").toLowerCase();
      const attachment = inlineAttachments.find((a) => {
        const normalizedID = a.id?.replace(/-/g, "").toLowerCase();
        const normalizedSysID = a.sys_id?.replace(/-/g, "").toLowerCase();
        return (
          (normalizedID &&
            (normalizedID === normalizedRefId || src.includes(a.id!))) ||
          (normalizedSysID &&
            (normalizedSysID === normalizedRefId || src.includes(a.sys_id!)))
        );
      });
      const quote =
        doubleSrc !== undefined ? '"' : singleSrc !== undefined ? "'" : '"';

      if (!attachment) {
        return `<img${before} src=${quote}${src}${quote}${after}>`;
      }

      const newSrc = resolveInlineImageDisplaySrc(attachment, src);

      return `<img${before} src=${quote}${newSrc}${quote}${after}>`;
    },
  );
  return sanitizeCommentHtml(replaced, {
    allowedImageSrcs: inlineAttachmentImageSrcs(inlineAttachments),
  });
}

/**
 * Normalizes ServiceNow-style timestamp "YYYY-MM-DD HH:MM:SS" to ISO UTC for parsing.
 *
 * @param dateStr - Raw date string (ISO, ServiceNow, or parseable).
 * @returns {string} Normalized string for Date constructor.
 */
function normalizeCommentDateString(dateStr: string): string {
  return dateStr.trim();
}

/**
 * Formats a comment date string for display (e.g. "Feb 13, 2026 3:45 PM").
 *
 * @param date - Date string from API (ISO or ServiceNow "YYYY-MM-DD HH:MM:SS").
 * @returns {string} Formatted date string.
 */
export function formatCommentDate(date: string | null | undefined): string {
  if (!date) return "--";
  const normalized = normalizeCommentDateString(date);
  const localMs = parseApiLocalDateTimeMs(normalized);
  const d = !Number.isNaN(localMs)
    ? new Date(localMs)
    : (() => {
        const fallback = new Date(normalizeUtcDateString(normalized));
        return Number.isNaN(fallback.getTime()) ? null : fallback;
      })();
  if (!d) return "--";
  return new Intl.DateTimeFormat(undefined, {
    month: "short",
    day: "numeric",
    year: "numeric",
    hour: "numeric",
    minute: "2-digit",
    hour12: true,
    timeZone: resolveDisplayTimeZone(),
  }).format(d);
}

/**
 * Strips HTML tags from a string.
 *
 * @param html - HTML content string.
 * @returns {string} Plain text without HTML tags.
 */
export function stripHtml(html: string | null | undefined): string {
  if (!html || typeof html !== "string") return "";
  return html.replace(/<[^>]+>/g, "").trim();
}

/**
 * Returns whether rich editor HTML has submit-worthy content.
 * Treats plain text, inline images, and figure-wrapped images as content.
 *
 * @param html - Raw editor HTML.
 * @returns {boolean} True when content can be submitted.
 */
export function hasSubmittableEditorContent(
  html: string | null | undefined,
): boolean {
  const plainText = stripHtml(html).trim();
  if (plainText.length > 0) return true;
  return /<img\b|<figure\b/i.test(html ?? "");
}

/**
 * Maps action labels to present tense for display (e.g., "Closed" -> "Close").
 *
 * @param label - Action label (e.g., "Closed", "Reopened").
 * @returns {string} Present tense label.
 */
export function toPresentTenseActionLabel(label: string): string {
  const map: Record<string, string> = {
    Closed: "Close",
    Reopened: "Reopen",
    "Waiting on WSO2": "Wait on WSO2",
    "Waiting On WSO2": "Wait on WSO2",
  };
  return map[label] ?? label;
}

/**
 * Maps action labels to present continuous for loading state (e.g., "Closed" -> "Closing...").
 *
 * @param label - Action label (e.g., "Closed", "Accept Solution").
 * @returns {string} Present continuous label with ellipsis.
 */
export function toPresentContinuousActionLabel(label: string): string {
  const map: Record<string, string> = {
    Closed: "Closing...",
    Reopened: "Reopening...",
    "Waiting on WSO2": "Waiting on WSO2...",
    "Waiting On WSO2": "Waiting on WSO2...",
    "Accept Solution": "Accepting...",
    "Reject Solution": "Rejecting...",
  };
  return map[label] ?? `${label}...`;
}

/**
 * The label a state carried before Work In Progress and Waiting On WSO2 were
 * shown as one In Progress. Still matched so a response that bypasses the merge
 * does not fall back to the default colour and icon.
 */
const LEGACY_WORK_IN_PROGRESS_LABEL = "Work In Progress";

/**
 * Resolves the state key an action button sends. Looks the label up in the
 * project's case states; "Waiting On WSO2" is not listed there any more (it is
 * folded into In Progress), so its key is supplied directly.
 *
 * @param actionLabel - Action button label (e.g. "Waiting on WSO2").
 * @param caseStates - Case states from the project filters.
 * @returns {number | undefined} The state key, or undefined when none applies.
 */
export function resolveActionStateKey(
  actionLabel: string,
  caseStates?: { id: string; label: string }[],
): number | undefined {
  const stateLabel = ACTION_TO_CASE_STATE_LABEL[actionLabel];
  if (!stateLabel) return undefined;
  const entry = caseStates?.find(
    (s) => s.label.toLowerCase() === stateLabel.toLowerCase(),
  );
  const num = entry?.id ? Number(entry.id) : NaN;
  if (!Number.isNaN(num)) return num;
  if (stateLabel === CaseStatus.WAITING_ON_WSO2) {
    return WAITING_ON_WSO2_STATE_KEY;
  }
  return undefined;
}

/** Maps action labels (from getAvailableCaseActions) to caseState labels for lookup. */
export const ACTION_TO_CASE_STATE_LABEL: Record<string, string> = {
  Closed: "Closed",
  "Waiting on WSO2": "Waiting On WSO2",
  "Accept Solution": "Closed",
  "Reject Solution": "Waiting On WSO2",
};

/**
 * Returns the list of available action button labels based on the case status.
 *
 * @param status - Current status of the case.
 * @param isInternalUser - True for WSO2 staff, who alone get "Waiting on WSO2".
 * @returns {string[]} Array of action button labels to display.
 */
export function getAvailableCaseActions(
  status: string | null | undefined,
  isInternalUser = false,
): string[] {
  const normalized = status?.toLowerCase() || "";

  switch (normalized) {
    case CaseStatus.CLOSED.toLowerCase():
      return ["Open Related Case"];

    case CaseStatus.SOLUTION_PROPOSED.toLowerCase():
      return ["Accept Solution", "Reject Solution"];

    case CaseStatus.AWAITING_INFO.toLowerCase():
      // Handing the case back to WSO2 is a staff action; customers only close.
      return isInternalUser ? ["Closed", "Waiting on WSO2"] : ["Closed"];

    default:
      // Covers Open, Work in Progress, Waiting on WSO2, Reopened.
      return ["Closed"];
  }
}

/**
 * Returns the Announcement case type ID from the case types metadata.
 * Used to fetch announcements (cases with type Announcement) from the cases API.
 *
 * @param caseTypes - Array of case types from useGetProjectFilters.
 * @returns {string | undefined} The Announcement type ID or undefined.
 */
export function getAnnouncementCaseTypeId(
  caseTypes?: MetadataItem[] | null,
): string | undefined {
  if (!caseTypes?.length) return undefined;
  return caseTypes.find((c) => c.label.toLowerCase() === "announcement")?.id;
}

/**
 * Normalizes case type options for display in a selector/filter.
 *
 * - Merges "Query" and "Incident" types into a single "Case" option
 *   (with their IDs joined by comma as the value)
 * - Removes "Announcement" types entirely
 * - Keeps all other case types as-is
 */
export const normalizeCaseTypeOptions = (
  caseTypes: { id: string; label: string }[],
) => {
  // Collect IDs of "Query" and "Incident" (including backend typo "icident") to merge into one "Case" option
  const caseIds = caseTypes
    .filter((c) =>
      ["query", "incident", "icident"].includes(c.label.toLowerCase()),
    )
    .map((c) => c.id);

  // Keep all types except Query, Incident, Icident, and Announcement
  const others = caseTypes.filter(
    (c) =>
      !["query", "incident", "icident", "announcement"].includes(
        c.label.toLowerCase(),
      ),
  );

  return [
    ...others.map((c) => ({ label: c.label, value: c.id })),
    ...(caseIds.length ? [{ label: "Case", value: caseIds.join(",") }] : []),
  ];
};

/**
 * Estimates the number of display lines for given HTML content.
 * Counts only non-empty content lines, ignoring empty lines and whitespace.
 *
 * @param {string} html - HTML content to analyze.
 * @returns {number} Estimated line count.
 */
export function estimateLineCount(html: string): number {
  const processed = html
    .replace(/<br\s*\/?>/gi, "\n")
    .replace(/<\/(p|div|h[1-6]|li|blockquote|pre|ul|ol)>/gi, "\n");

  // Then strip remaining HTML tags
  const plainText = processed.replace(/<[^>]+>/g, "");

  // Split by newlines and filter out empty lines
  const lines = plainText
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line.length > 0);

  if (lines.length === 0) {
    return 0;
  }

  // Count lines with content, and estimate long lines that wrap
  let totalLines = 0;
  const CHARS_PER_LINE = 80;

  for (const line of lines) {
    // Each content line takes at least 1 line, more if it's long
    totalLines += Math.max(1, Math.ceil(line.length / CHARS_PER_LINE));
  }

  return totalLines;
}

/**
 * Parses API timestamps for ordering and display normalization.
 * Unzoned backend timestamps are treated as UTC instants.
 *
 * @param dateStr - Raw timestamp from API.
 * @returns {number} Epoch ms or NaN if invalid.
 */
export function parseApiLocalDateTimeMs(
  dateStr: string | null | undefined,
): number {
  if (!dateStr?.trim()) return Number.NaN;
  const trimmed = dateStr.trim();

  if (/Z$/i.test(trimmed) || /[+-]\d{2}:?\d{2}(?::?\d{2})?$/.test(trimmed)) {
    const t = Date.parse(trimmed);
    return Number.isNaN(t) ? Number.NaN : t;
  }

  const utcLike =
    /^(\d{4})-(\d{2})-(\d{2})[\sT](\d{1,2}):(\d{2}):(\d{2})(?:\.\d+)?$/.exec(
      trimmed,
    );
  if (utcLike) {
    const y = Number(utcLike[1]);
    const mo = Number(utcLike[2]);
    const d = Number(utcLike[3]);
    const h = Number(utcLike[4]);
    const mi = Number(utcLike[5]);
    const s = Number(utcLike[6]);
    if (
      mo < 1 ||
      mo > 12 ||
      d < 1 ||
      d > 31 ||
      h < 0 ||
      h > 23 ||
      mi > 59 ||
      s > 59
    ) {
      return Number.NaN;
    }
    return Date.UTC(y, mo - 1, d, h, mi, s);
  }

  const t = Date.parse(trimmed);
  return Number.isNaN(t) ? Number.NaN : t;
}

/**
 * True for Novera / bot automation rows (conversation + case comments).
 *
 * @param createdBy - Comment author.
 * @param type - Optional message type (e.g. "bot").
 * @returns {boolean} Whether this row is treated as assistant/bot for ordering.
 */
export function isNoveraOrBotSender(
  createdBy?: string | null,
  type?: string | null,
): boolean {
  const by = (createdBy ?? "").trim().toLowerCase();
  const ty = (type ?? "").trim().toLowerCase();
  // The conversations/{id}/messages API sends an empty createdBy for a
  // Novera reply rather than the literal name "Novera" -- every real
  // comment/message in this feed has a non-empty author, so an empty one
  // is itself the bot signal. Without this, a bot reply that shares its
  // triggering user message's timestamp (common -- the transcript only
  // stores whole-second precision) had no tiebreak to fall back on and
  // could render above the question that caused it.
  return ty === "bot" || by === "novera" || by === "agent" || by === "";
}

/** Author label shown for a case comment/activity that has no author. */
export const SYSTEM_AUTHOR_LABEL = "System";

/**
 * Display-only: gives a case comment with no author the "System" label so it
 * never renders blank/"Unknown" or gets treated as a real user. Bot/Novera rows
 * (see {@link isNoveraOrBotSender}) keep their own labelling and are untouched.
 *
 * @param comment - Comment or activity entry from the API.
 * @returns {T} The same entry, or a copy with `createdBy` set to "System".
 */
export function withSystemAuthor<
  T extends {
    createdBy?: string | null;
    createdByFullName?: string | null;
    type?: string | null;
  },
>(comment: T): T {
  if (comment.createdBy?.trim() || comment.createdByFullName?.trim()) {
    return comment;
  }
  if ((comment.type ?? "").trim().toLowerCase() === "bot") return comment;
  return { ...comment, createdBy: SYSTEM_AUTHOR_LABEL };
}

/** Shape accepted by {@link compareByCreatedOnThenId}. */
export type CreatedOnSortable = {
  createdOn?: string | null;
  id?: string | null;
  createdBy?: string | null;
  type?: string | null;
};

/**
 * Stable sort: time ascending, then human before Novera/bot when timestamps tie, then id.
 */
export function compareByCreatedOnThenId(
  a: CreatedOnSortable,
  b: CreatedOnSortable,
): number {
  const aT = parseApiLocalDateTimeMs(a.createdOn ?? undefined);
  const bT = parseApiLocalDateTimeMs(b.createdOn ?? undefined);
  const aOk = !Number.isNaN(aT);
  const bOk = !Number.isNaN(bT);
  if (aOk && bOk && aT !== bT) return aT - bT;
  if (aOk && !bOk) return -1;
  if (!aOk && bOk) return 1;
  if (aOk && bOk && aT === bT) {
    const aBot = isNoveraOrBotSender(a.createdBy, a.type);
    const bBot = isNoveraOrBotSender(b.createdBy, b.type);
    if (aBot !== bBot) {
      return aBot ? 1 : -1;
    }
  }
  const idA = a.id ?? "";
  const idB = b.id ?? "";
  return idA.localeCompare(idB);
}

/** Shape accepted by {@link dedupeAdjacentDuplicateMessages}. */
export type DedupableMessage = CreatedOnSortable & {
  content?: string | null;
};

/**
 * Only the conversation's own opening exchange -- the first kept message and
 * the first reply to it -- is ever eligible for collapsing. See
 * {@link dedupeAdjacentDuplicateMessages}'s own doc comment for why this
 * scope is deliberately narrow, not a tunable "how many messages" knob.
 */
const DEDUPE_ELIGIBLE_KEPT_MESSAGE_COUNT = 2;

/**
 * Drops an exact back-to-back duplicate of the message immediately before it
 * -- same content, same author and the same createdOn timestamp -- but ONLY
 * within the conversation's own opening exchange (the first kept message and
 * the first reply to it). Defends the chat history view against a
 * conversation whose underlying comment rows were written twice for the same
 * turn (digiops-cs#3424: both the question and the answer appeared twice,
 * with identical timestamps, only for the very first exchange of a
 * brand-new chat). This collapses the duplicate wherever it comes from,
 * rather than guessing at why the extra row exists.
 *
 * Deliberately requires an EXACT match on all three fields, not just
 * content: two genuinely distinct messages that happen to read the same
 * (e.g. a user saying "ok" twice, minutes apart) are never affected, since
 * their createdOn timestamps differ in the common case.
 *
 * Why this is scoped to the opening exchange, and not applied throughout a
 * whole conversation (a CodeRabbit review finding on an earlier version of
 * this function, verified before acting on it): this API's createdOn is
 * whole-second resolution (no sub-second component), and no field here
 * carries a backend-assigned identity that could tell two genuinely
 * independent messages apart from a true duplicate row -- `id` itself
 * always differs for a real duplicate (each row gets its own generated
 * id), confirmed against AuditMetadata's actual field list
 * (createdOn/updatedOn/createdBy/updatedBy only), so it can never be that
 * signal. Implementing the finding's literal suggestion -- dedupe only
 * when a backend-provided duplicate identity confirms it -- would need a
 * new field on this API's response, a backend contract change out of
 * scope for this display-layer fix. Rather than accept that risk across an
 * entire, potentially long conversation, this narrows where the exact-match
 * check is even consulted to the one place there is confirmed evidence of
 * the bug: the opening exchange. Once two distinct messages have been kept,
 * every later message is always kept as-is, however closely it resembles
 * an earlier one -- a real repeat elsewhere in a long conversation (two
 * different turns that happen to read the same) is never at risk of being
 * silently dropped.
 *
 * Input must already be sorted (see {@link compareByCreatedOnThenId}), since
 * this only ever compares a message against the one immediately before it.
 */
export function dedupeAdjacentDuplicateMessages<T extends DedupableMessage>(
  sorted: T[],
): T[] {
  const result: T[] = [];
  for (const msg of sorted) {
    const prev = result[result.length - 1];
    const withinOpeningExchange =
      result.length <= DEDUPE_ELIGIBLE_KEPT_MESSAGE_COUNT;
    const isDuplicate =
      withinOpeningExchange &&
      prev != null &&
      (msg.content ?? "") === (prev.content ?? "") &&
      (msg.createdBy ?? "").toLowerCase() ===
        (prev.createdBy ?? "").toLowerCase() &&
      (msg.createdOn ?? "") === (prev.createdOn ?? "");
    if (!isDuplicate) result.push(msg);
  }
  return result;
}

/**
 * Earliest datetime-local value for scheduling a call: now + severity allocation minutes,
 * rounded up to the next 5-minute boundary (e.g. 9:23 + 30m → 9:55).
 *
 * @param allocationMinutes - Minutes from filter metadata for this severity id.
 * @returns {string} Value for input type="datetime-local" min attribute.
 */
export function computeMinScheduleDatetimeLocal(
  allocationMinutes?: number | null,
): string {
  const pad = (x: number) => String(x).padStart(2, "0");
  const toLocalStr = (d: Date) =>
    `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;

  const nowPlusOne = new Date(Date.now() + 60 * 1000);
  const floorStr = toLocalStr(nowPlusOne);

  if (
    allocationMinutes == null ||
    Number.isNaN(allocationMinutes) ||
    allocationMinutes < 0
  ) {
    return floorStr;
  }

  const target = new Date(Date.now() + allocationMinutes * 60 * 1000);
  const rem = target.getMinutes() % 5;
  if (rem !== 0) {
    target.setMinutes(target.getMinutes() + (5 - rem));
  }
  target.setSeconds(0, 0);
  const severityStr = toLocalStr(target);
  return severityStr > floorStr ? severityStr : floorStr;
}

/**
 * Returns an ID accepted by `Intl.DateTimeFormat` `{ timeZone }`, or null if unknown/invalid.
 *
 * @param apiTimeZone - Value from profile or filters metadata.
 */
function normalizeApiTimeZoneToIntlTimeZone(
  apiTimeZone: string | null | undefined,
): string | null {
  return normalizeUserTimeZone(apiTimeZone);
}

/**
 * Zone for call scheduling: normalized profile/filter value, or the browser's time zone.
 *
 * @param profileOrApiTimeZone - User profile `timeZone` (may be API-specific id).
 */
export function resolveCallSchedulingTimeZone(
  profileOrApiTimeZone: string | null | undefined,
): string {
  const normalized = normalizeApiTimeZoneToIntlTimeZone(profileOrApiTimeZone);
  if (normalized) return normalized;
  try {
    const fromBrowser = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (fromBrowser && typeof fromBrowser === "string") return fromBrowser;
  } catch {
    /* ignore */
  }
  return "UTC";
}

const DATETIME_LOCAL_VALUE_RE =
  /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/;

/**
 * Normalizes a datetime-local string to `YYYY-MM-DDTHH:mm` for ordering (lexicographic compare).
 *
 * @param localValue - Value from input type="datetime-local".
 * @returns Normalized string or null if unparseable.
 */
export function normalizeDatetimeLocalForCompare(
  localValue: string | null | undefined,
): string | null {
  const m = DATETIME_LOCAL_VALUE_RE.exec(localValue?.trim() ?? "");
  if (!m) return null;
  return `${m[1]}-${m[2]}-${m[3]}T${m[4]}:${m[5]}`;
}

/**
 * Converts datetime-local wall-clock value to a real UTC ISO string using the given profile/browser timezone.
 *
 * @param localValue - Value from input type="datetime-local" (profile-zone civil time).
 * @returns ISO string e.g. `2026-04-01T16:55:00.000Z`, or "" if invalid.
 */
export function callRequestPreferredTimeFromDatetimeLocal(
  localValue: string,
  profileTimeZone?: string | null,
): string {
  const trimmed = localValue.trim();
  const m = DATETIME_LOCAL_VALUE_RE.exec(trimmed);
  if (!m) return "";
  const utcMs = datetimeLocalWallTimeToUtcMs(trimmed, profileTimeZone);
  if (utcMs == null) return "";
  return new Date(utcMs).toISOString();
}

/**
 * Maps API preferred/schedule UTC strings to `datetime-local` in a given profile/browser timezone.
 *
 * @param apiStr - Raw string from preferredTimes or scheduleTime.
 * @returns `YYYY-MM-DDTHH:mm` or empty if unparseable.
 */
export function callRequestApiPreferredTimeToDatetimeLocal(
  apiStr: string | null | undefined,
  profileTimeZone?: string | null,
): string {
  return toDatetimeLocalInTimeZoneFromApiString(apiStr, profileTimeZone);
}

/**
 * Sort preferred time strings (ISO or API) ascending for stable reschedule/approve display.
 *
 * @param times - Raw API strings.
 * @returns Sorted copy.
 */
export function sortCallRequestPreferredTimeStringsAsc(
  times: string[],
): string[] {
  return [...times].sort((a, b) => {
    const ta = parseBackendTimestamp(a.trim())?.getTime();
    const tb = parseBackendTimestamp(b.trim())?.getTime();
    const aOk = ta != null;
    const bOk = tb != null;
    if (aOk && bOk && ta !== tb) return ta - tb;
    if (aOk && !bOk) return -1;
    if (!aOk && bOk) return 1;
    return a.trim().localeCompare(b.trim());
  });
}

/**
 * Formats an instant as YYYY-MM-DDTHH:mm in a given IANA time zone (civil time).
 *
 * @param instantMs - UTC epoch milliseconds.
 * @param timeZone - IANA zone (e.g. Asia/Colombo).
 * @returns {string} datetime-local compatible string.
 */
export function instantToDatetimeLocalStringInZone(
  instantMs: number,
  timeZone: string,
): string {
  const fmt = new Intl.DateTimeFormat("en-CA", {
    timeZone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
  const parts = fmt.formatToParts(new Date(instantMs));
  const g = (t: Intl.DateTimeFormatPartTypes) =>
    parts.find((p) => p.type === t)?.value ?? "";
  return `${g("year")}-${g("month")}-${g("day")}T${g("hour")}:${g("minute")}`;
}

function readZonedCalendarParts(ms: number, timeZone: string) {
  const fmt = new Intl.DateTimeFormat("en-CA", {
    timeZone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
  const parts = fmt.formatToParts(new Date(ms));
  const g = (t: Intl.DateTimeFormatPartTypes) =>
    Number(parts.find((p) => p.type === t)?.value ?? NaN);
  return {
    y: g("year"),
    mo: g("month"),
    d: g("day"),
    ho: g("hour"),
    mi: g("minute"),
  };
}

/**
 * Resolves UTC epoch ms for a civil wall-clock time in an IANA time zone.
 *
 * @param year - Calendar year.
 * @param month - 1–12.
 * @param day - Day of month.
 * @param hour - 0–23.
 * @param minute - 0–59.
 * @param timeZone - IANA zone.
 * @returns UTC ms, or null if no match (invalid local time).
 */
export function wallClockToUtcMilliseconds(
  year: number,
  month: number,
  day: number,
  hour: number,
  minute: number,
  timeZone: string,
): number | null {
  if (
    month < 1 ||
    month > 12 ||
    day < 1 ||
    day > 31 ||
    hour < 0 ||
    hour > 23 ||
    minute < 0 ||
    minute > 59
  ) {
    return null;
  }

  const anchor = Date.UTC(year, month - 1, day, 12, 0, 0);
  const windowMs = 72 * 3600 * 1000;
  for (let ms = anchor - windowMs; ms <= anchor + windowMs; ms += 60 * 1000) {
    const p = readZonedCalendarParts(ms, timeZone);
    if (
      p.y === year &&
      p.mo === month &&
      p.d === day &&
      p.ho === hour &&
      p.mi === minute
    ) {
      return ms;
    }
  }
  return null;
}

/**
 * Parses a datetime-local value (YYYY-MM-DDTHH:mm) to UTC ms using the user's profile zone
 * (filter API ids like WSO2/Colombo are normalized). If profile zone is missing or invalid,
 * uses the browser's time zone. For POST/PATCH `utcTimes`, use
 * {@link callRequestPreferredTimeFromDatetimeLocal} instead (backend expects modal wall clock + Z).
 *
 * @param localValue - Value from input type="datetime-local".
 * @param profileTimeZone - Profile/filter time zone id (optional).
 * @returns UTC ms or null if unparseable.
 */
export function datetimeLocalWallTimeToUtcMs(
  localValue: string | null | undefined,
  profileTimeZone?: string | null,
): number | null {
  const trimmed = localValue?.trim() ?? "";
  if (!trimmed) return null;
  const m = DATETIME_LOCAL_VALUE_RE.exec(trimmed);
  if (!m) return null;
  const y = Number(m[1]);
  const mo = Number(m[2]);
  const d = Number(m[3]);
  const h = Number(m[4]);
  const mi = Number(m[5]);
  const tz = resolveCallSchedulingTimeZone(profileTimeZone);
  return wallClockToUtcMilliseconds(y, mo, d, h, mi, tz);
}

/**
 * Same as {@link toDatetimeLocalInputFromApiString} but expresses the instant in a given IANA zone.
 *
 * @param apiStr - API date/time string.
 * @param profileTimeZone - Profile/filter zone; if missing/invalid, uses browser zone.
 * @returns {string} YYYY-MM-DDTHH:mm for datetime-local.
 */
export function toDatetimeLocalInTimeZoneFromApiString(
  apiStr: string | null | undefined,
  profileTimeZone?: string | null,
): string {
  if (!apiStr?.trim()) return "";
  const normalizedApi = normalizeUtcDateString(apiStr.trim());
  const ms = Date.parse(normalizedApi);
  if (Number.isNaN(ms)) return toDatetimeLocalInputFromApiString(apiStr);
  const tz = resolveCallSchedulingTimeZone(profileTimeZone);
  return instantToDatetimeLocalStringInZone(ms, tz);
}

function roundUpToNextFiveMinuteMarkInTimeZone(
  instantMs: number,
  timeZone: string,
): number {
  const fmt = new Intl.DateTimeFormat("en-CA", {
    timeZone,
    minute: "2-digit",
    second: "2-digit",
    hourCycle: "h23",
  });
  let t = instantMs;
  for (let i = 0; i < 200; i++) {
    const parts = fmt.formatToParts(new Date(t));
    const s = Number(parts.find((p) => p.type === "second")?.value ?? 0);
    const mi = Number(parts.find((p) => p.type === "minute")?.value ?? 0);
    if (s === 0 && mi % 5 === 0) return t;
    if (s !== 0) {
      t += (60 - s) * 1000;
    } else {
      t += ((5 - (mi % 5)) % 5 || 5) * 60 * 1000;
    }
  }
  return t;
}

/**
 * The backend's own fallback lead time (minutes) when it has no per-priority
 * offset to apply (ServiceNow's CallRequestUtils._DEFAULT_TIME_OFFSET). Used
 * here as the floor's fallback too: entity-service's own
 * severityBasedAllocationTime is currently always empty (no per-severity
 * SLA-allocation-time table exists yet), so allocationMinutes is undefined
 * for every case today, not just an edge case. Falling back to "now + 1
 * minute" in that situation let the picker accept a time the backend then
 * rejected for a Catastrophic/P0 case, which actually needs 15 minutes
 * (CallRequestUtils._PRIORITY_TIME_OFFSETS[14]) -- the picker must never be
 * MORE permissive than the strictest real rule when it doesn't know which
 * rule applies, so this uses the backend's own safe upper bound instead.
 */
const DEFAULT_CALL_SCHEDULE_LEAD_MINUTES = 300;

/**
 * Like {@link computeMinScheduleDatetimeLocal} but uses the user's IANA zone for civil date/time strings.
 * Ensures datetime-local values align with profile timezone when converting to UTC for the API.
 *
 * @param allocationMinutes - Minutes after now before first slot; null/undefined/invalid uses the backend's own safe default (DEFAULT_CALL_SCHEDULE_LEAD_MINUTES), not just now+1m.
 * @param profileTimeZone - Profile/filter zone; falls back to browser when omitted/invalid.
 */
export function computeMinScheduleDatetimeLocalForTimeZone(
  allocationMinutes?: number | null,
  profileTimeZone?: string | null,
): string {
  const tz = resolveCallSchedulingTimeZone(profileTimeZone);

  const floorMs = Date.now() + 60 * 1000;
  const floorStr = instantToDatetimeLocalStringInZone(floorMs, tz);

  const effectiveMinutes =
    allocationMinutes == null ||
    Number.isNaN(allocationMinutes) ||
    allocationMinutes < 0
      ? DEFAULT_CALL_SCHEDULE_LEAD_MINUTES
      : allocationMinutes;

  let targetMs = Date.now() + effectiveMinutes * 60 * 1000;
  targetMs = roundUpToNextFiveMinuteMarkInTimeZone(targetMs, tz);
  const severityStr = instantToDatetimeLocalStringInZone(targetMs, tz);
  return severityStr > floorStr ? severityStr : floorStr;
}

export {
  countListSearchAndFilters,
  hasListSearchOrFilters,
  isValidNumericIdFilters,
  normalizeCaseSearchIssueIds,
} from "@features/support/utils/listView";

/** Hide terminal states from the Outstanding Cases overview list only. */
export function isClosedLikeCaseStatus(statusLabel?: string | null): boolean {
  const normalized = statusLabel?.trim().toLowerCase() ?? "";
  return normalized === CASE_STATUS.CLOSED.toLowerCase();
}

/**
 * Returns the UTC ISO string for the start of the selected calendar date.
 * Uses the local calendar date with UTC midnight so the filter aligns with
 * what the user sees in the date picker regardless of their timezone offset.
 */
export function toUtcStartOfDay(date: Date): string {
  if (!(date instanceof Date) || isNaN(date.getTime())) {
    throw new TypeError(`toUtcStartOfDay: invalid Date argument — ${String(date)}`);
  }
  const pad = (n: number) => String(n).padStart(2, "0");
  // The year is zero-padded too, not just month/day: getFullYear() can
  // legitimately return fewer than 4 digits (e.g. a Date constructed from a
  // partially-typed year), and an un-padded short year here previously
  // serialized straight into a malformed RFC3339 string (e.g.
  // "2-01-10T00:00:00Z") that entity-service's own filter parser rejects.
  return `${String(date.getFullYear()).padStart(4, "0")}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T00:00:00Z`;
}

export function toUtcEndOfDay(date: Date): string {
  if (!(date instanceof Date) || isNaN(date.getTime())) {
    throw new TypeError(`toUtcEndOfDay: invalid Date argument — ${String(date)}`);
  }
  const pad = (n: number) => String(n).padStart(2, "0");
  // Send start of next UTC day as the exclusive upper bound.
  // ServiceNow applies a strict < comparison on the date portion, so
  // "2026-06-10T23:59:59Z" becomes < 2026-06-10 (excludes Jun 10).
  // Sending "2026-06-11T00:00:00Z" becomes < 2026-06-11 (includes Jun 10).
  // Built with setDate on a copy, not `new Date(year, month, day+1)` --
  // that 3-arg form re-triggers the Date constructor's year special-casing
  // (a year argument 0-99 becomes 1900+year), which would silently corrupt
  // an already-short year a second time.
  const next = new Date(date.getTime());
  next.setDate(next.getDate() + 1);
  // Year zero-padded too -- see toUtcStartOfDay's identical comment above.
  return `${String(next.getFullYear()).padStart(4, "0")}-${pad(next.getMonth() + 1)}-${pad(next.getDate())}T00:00:00Z`;
}

/**
 * Returns the UTC ISO date range covering the last 30 days,
 * for use with closedStartDate / closedEndDate filter fields.
 */
export function getLast30DaysUtcRange(): {
  closedStartDate: string;
  closedEndDate: string;
} {
  const pad = (n: number) => String(n).padStart(2, "0");
  const fmt = (d: Date) =>
    `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}T${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}:${pad(d.getUTCSeconds())}Z`;
  const now = new Date();
  const thirtyDaysAgo = new Date(now.getTime() - 30 * 24 * 60 * 60 * 1000);
  return { closedStartDate: fmt(thirtyDaysAgo), closedEndDate: fmt(now) };
}

/**
 * Replaces bare URLs in the text of an HTML string with clickable anchor tags
 * that open in a new tab. Only text between tags is touched: a URL inside a tag
 * (an `<img src="https://...">`, an `href`) is an attribute value, and wrapping
 * it in an anchor would break the tag and spill its markup into the page as
 * text. Text already inside an `<a>` is left alone too.
 */
export function linkifyBareUrls(html: string): string {
  let anchorDepth = 0;
  return html
    .split(/(<[^>]*>)/)
    .map((part) => {
      if (part.startsWith("<")) {
        if (/^<a[\s>]/i.test(part)) anchorDepth++;
        else if (/^<\/a\s*>/i.test(part) && anchorDepth > 0) anchorDepth--;
        return part;
      }
      if (anchorDepth > 0) return part;
      return part.replace(
        /(https?:\/\/[^\s<>"']+)/g,
        '<a href="$1" target="_blank" rel="noopener noreferrer">$1</a>',
      );
    })
    .join("");
}

/**
 * Linkifies bare URLs in comment HTML, then sanitizes the result. Linkify first
 * and sanitise last, so what reaches `dangerouslySetInnerHTML` is always
 * sanitiser output.
 */
export function linkifyAndSanitizeComment(
  html: string,
  options: CommentSanitizeOptions = {},
): string {
  return sanitizeCommentHtml(linkifyBareUrls(html), options);
}
