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

import type { CsmCaseRow } from "@features/csm-cases/types/csmCases";
import {
  CASE_OPTIONAL_COLUMNS,
  type CaseOptionalColumnId,
} from "@features/csm-cases/utils/caseListColumns";
import { ISSUE_TYPE_LABEL } from "@features/csm-cases/utils/caseIssueType";
import {
  CASE_TYPE_LABEL,
  caseTypeHasSeverity,
} from "@features/csm-cases/utils/caseType";
import { escalationLevelLabel } from "@features/csm-cases/utils/escalationLevel";
import { withoutStaffNameMarker } from "@utils/staffNameMarker";

/**
 * The CSV export of the cases list mirrors the list: the same optional columns,
 * in the same order, as `CasesList` shows them (the user's column layout, or
 * the list's default when the view has no column picker). Case ID, Subject and
 * Project come first and State and Updated follow, as in the list; Created
 * (when it is not already a chosen column), Resolved and Closed are always
 * appended, since the list does not show them but an export is read offline.
 */

/** Plain-text value of one optional column, as the list shows it (no chips; blank, not a dash, when there is none). */
export function caseOptionalCsvCell(
  id: CaseOptionalColumnId,
  c: CsmCaseRow,
  formatTimestamp: (ts: string | undefined) => string,
): string {
  switch (id) {
    case "product":
      return c.product;
    case "type":
      return c.caseType ? CASE_TYPE_LABEL[c.caseType] : "";
    case "severity":
      return caseTypeHasSeverity(c.caseType) ? c.severity : "";
    case "issueType":
      return c.issueType ? ISSUE_TYPE_LABEL[c.issueType] : "";
    case "assignee":
      return withoutStaffNameMarker(c.assignee);
    case "createdBy":
      return withoutStaffNameMarker(c.createdBy);
    case "customer":
      return c.customer;
    case "createdAt":
      return formatTimestamp(c.createdAt);
    case "escalationLevel":
      return c.escalationLevel && c.escalationLevel !== "0"
        ? escalationLevelLabel(c.escalationLevel, true)
        : "";
  }
}

/** Header row for the export of a list showing `optionalColumns`. */
export function caseCsvHeader(optionalColumns: CaseOptionalColumnId[]): string[] {
  return [
    "Case ID",
    "Subject",
    "Project",
    ...optionalColumns.map((id) => CASE_OPTIONAL_COLUMNS[id].label),
    "State",
    "Updated",
    ...(optionalColumns.includes("createdAt") ? [] : ["Created"]),
    "Resolved",
    "Closed",
  ];
}

/** One export row, in the column order {@link caseCsvHeader} gives for the same `optionalColumns`. */
export function caseCsvRow(
  c: CsmCaseRow,
  optionalColumns: CaseOptionalColumnId[],
  stateText: string,
  formatTimestamp: (ts: string | undefined) => string,
): string[] {
  const caseId =
    c.wso2CaseId && c.caseNumber
      ? `${c.wso2CaseId}/${c.caseNumber}`
      : c.wso2CaseId || c.caseNumber || "";
  return [
    caseId,
    c.subject,
    c.projectName,
    ...optionalColumns.map((id) => caseOptionalCsvCell(id, c, formatTimestamp)),
    stateText,
    formatTimestamp(c.updatedAt),
    ...(optionalColumns.includes("createdAt") ? [] : [formatTimestamp(c.createdAt)]),
    formatTimestamp(c.resolvedAt),
    formatTimestamp(c.closedAt),
  ];
}
