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

import type { UpdateDescription } from "@features/updates/types/updates";

/** Theme palette keys used for severity chips. */
export type AdvisorySeverityColor = "error" | "warning" | "info" | "success";

/**
 * Known advisory severities, ordered from most to least severe.
 * Matching is case-insensitive; any other value is treated as unranked.
 */
const ADVISORY_SEVERITY_ORDER = ["critical", "high", "medium", "low"] as const;

const getAdvisorySeverityRank = (severity: string | null | undefined): number => {
  const key = (severity ?? "").trim().toLowerCase();
  const index = ADVISORY_SEVERITY_ORDER.indexOf(
    key as (typeof ADVISORY_SEVERITY_ORDER)[number],
  );
  return index === -1 ? -1 : ADVISORY_SEVERITY_ORDER.length - index;
};

/**
 * Finds the highest severity in a list of advisories.
 * Known severities win by rank. If none is known, the first non-empty value is
 * returned so unexpected values still surface (rendered neutrally).
 *
 * @param advisories - Security advisories of one or more update descriptions.
 * @returns The severity label, or null when there is none.
 */
export const getHighestSeverityOfAdvisories = (
  advisories: ReadonlyArray<{ severity?: string | null }> | null | undefined,
): string | null => {
  let best: string | null = null;
  let bestRank = -2;
  for (const advisory of advisories ?? []) {
    const label = advisory.severity?.trim();
    if (!label) continue;
    const rank = getAdvisorySeverityRank(label);
    if (rank > bestRank) {
      best = label;
      bestRank = rank;
    }
  }
  return best;
};

/**
 * Finds the highest advisory severity across the descriptions of an update level.
 *
 * @param descriptions - Update descriptions from POST /updates/levels/search.
 * @returns The severity label, or null when there are no advisories.
 */
export const getHighestSeverityOfDescriptions = (
  descriptions: ReadonlyArray<Pick<UpdateDescription, "securityAdvisories">> | null | undefined,
): string | null =>
  getHighestSeverityOfAdvisories(
    (descriptions ?? []).flatMap((d) => d.securityAdvisories ?? []),
  );

/**
 * Returns the theme palette colour for an advisory severity.
 * Unknown severities return null so the caller can render a neutral chip.
 *
 * @param severity - The raw severity string from the API.
 * @returns The palette key, or null for unknown values.
 */
export const getAdvisorySeverityColor = (
  severity: string | null | undefined,
): AdvisorySeverityColor | null => {
  switch ((severity ?? "").trim().toLowerCase()) {
    case "critical":
      return "error";
    case "high":
      return "warning";
    case "medium":
      return "info";
    case "low":
      return "success";
    default:
      return null;
  }
};
