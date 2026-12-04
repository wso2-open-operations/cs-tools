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

import type { BeAuditChangeAction, BeAuditChangeRequest, BeAuditRequestStatus } from "@api/backend/types";

export const AUDIT_ACTION_LABEL: Record<BeAuditChangeAction, string> = {
  START: "Start auditing",
  EDIT: "Change what is logged",
  STOP: "Stop auditing",
  RESUME: "Turn auditing back on",
};

export const AUDIT_REQUEST_STATUS_LABEL: Record<BeAuditRequestStatus, string> = {
  PENDING: "Waiting for approval",
  APPROVED: "Approved",
  REJECTED: "Rejected",
  CANCELLED: "Cancelled",
  EXPIRED: "Expired",
};

export const AUDIT_REQUEST_STATUS_COLOR: Record<BeAuditRequestStatus, "warning" | "success" | "error" | "default"> = {
  PENDING: "warning",
  APPROVED: "success",
  REJECTED: "error",
  CANCELLED: "default",
  EXPIRED: "default",
};

/** Whether this request was made by the signed-in person: emails are compared ignoring case, as the server does. */
export function isOwnRequest(request: BeAuditChangeRequest, email: string | undefined): boolean {
  return !!email && request.requestedBy.trim().toLowerCase() === email.trim().toLowerCase();
}

/** What approving the request will do, in a sentence, for the confirmation. */
export function describeApproval(request: BeAuditChangeRequest): string {
  const left = request.excludedColumns.length;
  const hidden = request.maskedColumns.length;
  const settings = left === 0 && hidden === 0 ? "every column is logged" : `${left} column(s) left out and ${hidden} hidden`;
  switch (request.action) {
    case "START":
      return `${request.tableName} will start being audited from now on: ${settings}. Changes made before then are not recorded, and a value that is logged cannot be taken back.`;
    case "EDIT":
      return `The audit settings of ${request.tableName} will change from now on: ${settings}. A value that was already logged stays.`;
    case "STOP":
      return `${request.tableName} will stop being audited, so changes made from now on cannot be traced. What was already logged stays until the retention period ends.`;
    default:
      return `${request.tableName} will be audited again with the settings it had.`;
  }
}
