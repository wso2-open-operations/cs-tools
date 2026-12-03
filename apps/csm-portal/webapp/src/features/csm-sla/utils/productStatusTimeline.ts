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

import { parseBackendTimestamp } from "@utils/dateTime";
import type { ProductDiscussionStatusEvent } from "@features/csm-cases/types/productWorkItems";
import { productHistoryStatusLabel } from "@features/csm-cases/utils/productWorkItems";
import type { SlaTimelineEvent, SlaTimelineSide } from "@features/csm-sla/utils/slaImpactTimeline";

/**
 * A product discussion's status history shaped for `layoutSlaTrack`, the track
 * layout the case SLA timeline uses. The track's two sides map to the product
 * discussion's: `wso2` (blue) is the product team's side, `customer` (orange) is
 * the CS side; `closed` is nobody's move.
 */
export const PRODUCT_SIDE_LABEL: Record<SlaTimelineSide, string> = {
  wso2: "Product team side",
  customer: "CS side",
};

/** A track event plus the status event it came from (for the tooltip). */
export interface ProductTimelineEvent extends SlaTimelineEvent {
  source: ProductDiscussionStatusEvent;
  fromLabel: string;
  toLabel: string;
}

const CLOSING_STATUSES = new Set(["CLOSED", "RESOLVED"]);

/** Side a status event leaves the issue on; `null` when it closes the issue. */
function sideOf(
  event: ProductDiscussionStatusEvent,
  previous: SlaTimelineSide | null,
): SlaTimelineSide | null {
  if (CLOSING_STATUSES.has(event.toStatus) || event.waitsOn === "NOBODY") return null;
  if (event.waitsOn === "PRODUCT_TEAM") return "wso2";
  if (event.waitsOn === "CS" || event.waitsOn === "CUSTOMER") return "customer";
  // No `waitsOn` on the event: the issue stays where it was; a new issue
  // starts on the product team's side.
  return previous ?? "wso2";
}

/** Oldest-first track events for a status history. An event whose time cannot
 * be read is left out before sides are worked out, so it cannot change which
 * side the events after it inherit. */
export function buildProductStatusTimeline(
  history: readonly ProductDiscussionStatusEvent[],
): ProductTimelineEvent[] {
  const ordered = history
    .map((ev, index) => ({ ev, index, ms: parseBackendTimestamp(ev.occurredOn)?.getTime() ?? null }))
    .filter((e): e is { ev: ProductDiscussionStatusEvent; index: number; ms: number } => e.ms !== null)
    .sort((a, b) => a.ms - b.ms || a.index - b.index);
  const out: ProductTimelineEvent[] = [];
  let previous: SlaTimelineSide | null = null;
  for (const { ev } of ordered) {
    const side = sideOf(ev, previous);
    const fromLabel = productHistoryStatusLabel(ev.fromStatus);
    const toLabel = productHistoryStatusLabel(ev.toStatus);
    out.push({
      id: ev.id,
      at: ev.occurredOn,
      kind: side === null ? "closed" : "state",
      title: `${fromLabel} → ${toLabel}`,
      actor: ev.actor ?? "",
      side,
      previousSide: previous,
      changes: [],
      source: ev,
      fromLabel,
      toLabel,
    });
    previous = side;
  }
  return out;
}
