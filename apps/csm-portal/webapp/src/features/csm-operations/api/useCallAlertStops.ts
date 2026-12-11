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

import { useMutation, useQuery, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";
import { BackendApiError, useBackendApi } from "@api/backend/client";

export type CallAlertTargetType = "case" | "incident" | "git_issue" | "mail_alert";

export interface StopCallAlertsRequest {
  targetType: CallAlertTargetType;
  targetId: string;
  reason: string;
}

export interface StopCallAlertsResponse {
  id: string;
  targetType: CallAlertTargetType;
  targetId: string;
  reason: string;
  requestedOn: string;
  status: "sent";
}

export const CALL_ALERT_REASON_MIN = 3;
export const CALL_ALERT_REASON_MAX = 500;

/** The reason a stop starts with: most stops are for calls that were not needed. It can be edited. */
export const DEFAULT_CALL_ALERT_STOP_REASON = "False alarm";

/** The query key of the "may this caller stop call alerts" answer. */
export const callAlertStopPermissionKey = ["call-alert-stops", "permission"] as const;

/**
 * Whether the caller may stop the call alerts of `targetType` (any target when
 * left out). The backend decides per kind: a case's calls are CRE's (a CRE rota
 * admin or the Americas Team Lead), an incident's SRE's (an SRE rota admin), and
 * the portal admin and the CRE and CS heads may stop any. A 2xx answer gives its `canStop`; a 401/403 is
 * a definite `false`, and so is a 404: the backend or entity-service has no
 * stop endpoint yet (this webapp reached users first in a deploy, or one of
 * them was rolled back), so nobody can stop calls and the Call alerts tab
 * stays hidden rather than showing an error on every case and incident. Any
 * other failure (500, network) throws, so the query retries once and an
 * outage is never cached as a "no"; callers show a retryable error for
 * `isError`.
 */
export function useCallAlertStopPermission(targetType?: CallAlertTargetType): UseQueryResult<boolean, Error> {
  const api = useBackendApi();
  return useQuery<boolean, Error>({
    queryKey: [...callAlertStopPermissionKey, targetType ?? "any"],
    queryFn: async () => {
      try {
        const path = targetType
          ? `/call-alert-stops/permission?targetType=${encodeURIComponent(targetType)}`
          : "/call-alert-stops/permission";
        const res = await api.get<{ canStop: boolean }>(path);
        return res?.canStop === true;
      } catch (err) {
        if (err instanceof BackendApiError && (err.status === 401 || err.status === 403 || err.status === 404)) return false;
        throw err;
      }
    },
    retry: 1,
    staleTime: 5 * 60 * 1000,
  });
}

/** Ask the system to end the calls that are ringing now for a case, incident, Git issue or alert email rule. */
export function useStopCallAlerts(): UseMutationResult<StopCallAlertsResponse, Error, StopCallAlertsRequest> {
  const api = useBackendApi();
  return useMutation<StopCallAlertsResponse, Error, StopCallAlertsRequest>({
    mutationFn: (body) => api.post<StopCallAlertsRequest, StopCallAlertsResponse>("/call-alert-stops", body),
  });
}

/** The message to show for a failed stop: the backend's own, or a plain one for a 503. */
export function stopCallAlertsErrorMessage(err: unknown): string {
  if (err instanceof BackendApiError && err.status === 503) {
    return "The request could not be sent. Please try again in a moment.";
  }
  if (err instanceof Error && err.message) return err.message;
  return "Could not stop the call alerts. Please try again.";
}

/**
 * The reason as the service stores it: runs of control characters become one
 * space, then trimmed (Go: strings.FieldsFunc(reason, unicode.IsControl) joined
 * by " ", TrimSpace).
 */
export function normaliseCallAlertReason(reason: string): string {
  return reason
    .split(/\p{Cc}+/u)
    .filter((part) => part !== "")
    .join(" ")
    .trim();
}

/** The length the service counts: Unicode code points of the normalised reason. */
export function callAlertReasonLength(reason: string): number {
  return [...normaliseCallAlertReason(reason)].length;
}

/** Null when the reason is acceptable, else what is wrong with it. */
export function callAlertReasonError(reason: string): string | null {
  const n = callAlertReasonLength(reason);
  if (n < CALL_ALERT_REASON_MIN) return `Reason must be at least ${CALL_ALERT_REASON_MIN} characters.`;
  if (n > CALL_ALERT_REASON_MAX) return `Reason must be at most ${CALL_ALERT_REASON_MAX} characters.`;
  return null;
}
