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

import type { CallAlertChain, CallAlertChainCall } from "@features/csm-operations/api/useCallAlertChains";

export type ChainChipColor = "error" | "warning" | "success" | "default";

/** The last level a call or a card went out on, or null before the first one. */
export function currentLevel(chain: CallAlertChain): string | null {
  let level: string | null = null;
  for (const l of chain.levels) {
    if (l.calls.some((c) => c.outcome === "called" || c.outcome === "posted" || c.outcome === "failed")) {
      level = l.level;
    }
  }
  return level;
}

/** The chain's status chip: for a ringing chain, the level it is on. */
export function chainStatus(chain: CallAlertChain): { label: string; color: ChainChipColor } {
  switch (chain.status) {
    case "running": {
      const level = currentLevel(chain);
      return { label: level ? `Calling · ${level}` : "Waiting for the first call", color: "error" };
    }
    case "acknowledged":
      return { label: "Acknowledged", color: "success" };
    case "stopped":
      return { label: "Stopped manually", color: "warning" };
    case "finished":
      return { label: "Nobody answered", color: "warning" };
    case "replaced":
      return { label: "Replaced by a newer chain", color: "default" };
    default:
      return { label: "Ended", color: "default" };
  }
}

/** Whether any of the chains is still ringing. */
export function chainIsRunning(chains: CallAlertChain[] | undefined): boolean {
  return !!chains?.some((c) => c.status === "running");
}

const LADDER_ORDER: CallAlertChain["ladder"][] = ["CRE", "SRE"];

/**
 * The chain to show in full for each ladder, CRE first, and the rest. A
 * ladder's running chain is the one shown, else its newest (chains come newest
 * first).
 */
export function splitChains(chains: CallAlertChain[]): { shown: CallAlertChain[]; earlier: CallAlertChain[] } {
  const shown = LADDER_ORDER.flatMap((ladder) => {
    const own = chains.filter((c) => c.ladder === ladder);
    return own.find((c) => c.status === "running") ?? own[0] ?? [];
  });
  return { shown, earlier: chains.filter((c) => !shown.includes(c)) };
}

const OUTCOME_LABELS: Record<CallAlertChainCall["outcome"], string> = {
  scheduled: "Scheduled",
  called: "Called",
  posted: "Chat card posted",
  failed: "Call failed",
  cancelled: "Not called: the chain ended",
};

/** How one planned call went. A held call only gets its card. */
export function callOutcomeLabel(call: CallAlertChainCall, channel?: string): string {
  // A log-only chain places no call and posts no card: its "called" or
  // "posted" means the step was only written to the log.
  if (channel === "log" && (call.outcome === "called" || call.outcome === "posted")) {
    return "Logged only (nobody contacted)";
  }
  if (call.held && (call.outcome === "called" || call.outcome === "posted")) {
    return "Card only (phone number not verified)";
  }
  return OUTCOME_LABELS[call.outcome] ?? call.outcome;
}

const ISSUE_LABELS: Record<string, string> = {
  NO_NUMBER: "No phone number",
  INVALID_PHONE_FORMAT: "Phone number not valid",
  NUMBER_NOT_ALLOWED: "Phone number not allowed",
  NO_RECIPIENTS: "Nobody on duty",
  RESOLVE_FAILED: "Could not look up who is on duty",
};

/** Why someone on a level cannot be called, in words. */
export function issueLabel(code: string): string {
  const known = ISSUE_LABELS[code];
  if (known) return known;
  const words = code.toLowerCase().replace(/_/g, " ");
  return words.charAt(0).toUpperCase() + words.slice(1);
}
