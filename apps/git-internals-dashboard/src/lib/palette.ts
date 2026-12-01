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

// Priority tiers are data, so their colours cannot be keyed by name: a tier's
// colour is its position in the API's ordered tier list, indexed into this
// palette. A position past the end, and "no priority", get the neutral colour.
import type { PriorityTier } from "@api/types";

// CSS-variable references (theme-following); see --sla-p1.. in theme/global.css.
export const TIER_PALETTE = [
  "var(--sla-p1)",
  "var(--sla-p2)",
  "var(--sla-p3)",
  "var(--sla-p4)",
  "var(--sla-p5)",
  "var(--sla-p6)",
  "var(--sla-p7)",
  "var(--sla-p8)",
];

export const NEUTRAL_TIER_COLOR = "var(--sla-no-sla)";

/** Text colour on a tier-coloured chip; each theme sets it to reach 4.5:1 on every palette entry. */
export const TIER_TEXT_COLOR = "var(--sla-tier-text)";

/** Label of "no priority" wherever a tier name is expected. */
export const NO_PRIORITY_LABEL = "No priority";

/** Colour for the tier at `position` in the ordered tier list; neutral when there is none. */
export function colorAt(position: number): string {
  return TIER_PALETTE[position] ?? NEUTRAL_TIER_COLOR;
}

/** Builds the priority -> colour lookup for the API's ordered tier list; null and unknown tiers are neutral. */
export function makeTierColorOf(tiers: PriorityTier[] | undefined): (priority: string | null) => string {
  const positions = new Map((tiers ?? []).map((t, i): [string, number] => [t.priority, i]));
  return (priority) => (priority == null ? NEUTRAL_TIER_COLOR : colorAt(positions.get(priority) ?? -1));
}

/** A tier's label is its key; null is "No priority". */
export function tierLabel(priority: string | null): string {
  return priority ?? NO_PRIORITY_LABEL;
}
