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

import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { useBackendApi } from "@api/backend/client";

export type CallAlertChainStatus = "running" | "acknowledged" | "stopped" | "ended" | "finished" | "replaced";
export type CallAlertCallOutcome = "scheduled" | "called" | "posted" | "failed" | "cancelled";

export interface CallAlertChainCall {
  /** A name only ("Unnamed" when none is known), never an email. */
  name: string;
  attempt: number;
  at: string;
  outcome: CallAlertCallOutcome;
  /** The call is kept off (phone number not verified yet); the card still goes. */
  held?: boolean;
}

export interface CallAlertChainLevel {
  /** As the ladder names it: L0.. on the CRE ladder, L1.. on the SRE one. */
  level: string;
  role: string;
  at: string;
  calls: CallAlertChainCall[];
  /** Why someone on the level cannot be called (NO_NUMBER, ...). */
  issues?: string[];
}

/** One call chain, as csm-notification-service last reported it. */
export interface CallAlertChain {
  chainId: string;
  targetType: "case" | "incident";
  targetId: string;
  ladder: "CRE" | "SRE";
  reference?: string;
  priority?: string;
  channel?: string;
  status: CallAlertChainStatus;
  endReason?: string;
  startedAt: string;
  endedAt?: string;
  nextAt?: string;
  reportedAt: string;
  levels: CallAlertChainLevel[];
}

/** How often the tab re-reads while a chain is ringing. */
export const CALL_ALERT_CHAINS_POLL_MS = 15_000;

export const callAlertChainsKey = (targetType: string, targetId: string) =>
  ["call-alert-chains", targetType, targetId] as const;

/**
 * A case's or an incident's call chains, newest first (at most 10). Re-read
 * every 15 seconds while one is ringing, so the level and the outcomes follow
 * the calls. Only the people who may stop calls can read them.
 */
export function useCallAlertChains(
  targetType: "case" | "incident",
  targetId: string | null | undefined,
): UseQueryResult<CallAlertChain[], Error> {
  const api = useBackendApi();
  return useQuery<CallAlertChain[], Error>({
    queryKey: callAlertChainsKey(targetType, targetId ?? ""),
    enabled: !!targetId,
    queryFn: async () => {
      const q = new URLSearchParams({ targetType, targetId: targetId ?? "" });
      const res = await api.get<{ chains: CallAlertChain[] | null }>(`/call-alert-chains?${q.toString()}`);
      return res?.chains ?? [];
    },
    refetchInterval: (query) =>
      query.state.data?.some((c) => c.status === "running") ? CALL_ALERT_CHAINS_POLL_MS : false,
  });
}
