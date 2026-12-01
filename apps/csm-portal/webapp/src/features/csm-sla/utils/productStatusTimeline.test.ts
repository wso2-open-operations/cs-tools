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

import { describe, expect, it } from "vitest";
import type { ProductDiscussionStatusEvent } from "@features/csm-cases/types/productWorkItems";
import { buildProductStatusTimeline } from "@features/csm-sla/utils/productStatusTimeline";
import { layoutSlaTrack } from "@features/csm-sla/utils/slaTrackLayout";

function ev(over: Partial<ProductDiscussionStatusEvent>): ProductDiscussionStatusEvent {
  return {
    id: "e",
    toStatus: "OPEN",
    occurredOn: "2026-01-01T00:00:00Z",
    source: "WEBHOOK",
    ...over,
  };
}

describe("buildProductStatusTimeline", () => {
  it("orders oldest first and maps waitsOn to sides", () => {
    const events = buildProductStatusTimeline([
      ev({ id: "b", fromStatus: "WAITING_ON_CS", toStatus: "WAITING_ON_PRODUCT_TEAM", waitsOn: "PRODUCT_TEAM", occurredOn: "2026-01-03T00:00:00Z" }),
      ev({ id: "a", fromStatus: "OPEN", toStatus: "WAITING_ON_CS", waitsOn: "CS", occurredOn: "2026-01-02T00:00:00Z" }),
      ev({ id: "c", fromStatus: "WAITING_ON_PRODUCT_TEAM", toStatus: "IN_PROGRESS", waitsOn: "CUSTOMER", occurredOn: "2026-01-04T00:00:00Z" }),
    ]);
    expect(events.map((e) => e.id)).toEqual(["a", "b", "c"]);
    expect(events.map((e) => e.side)).toEqual(["customer", "wso2", "customer"]);
    expect(events.map((e) => e.previousSide)).toEqual([null, "customer", "wso2"]);
    expect(events[0].title).toBe("Open → Waiting on CS");
  });

  it("treats CLOSED, RESOLVED and waitsOn NOBODY as closed", () => {
    const events = buildProductStatusTimeline([
      ev({ id: "a", toStatus: "CLOSED", occurredOn: "2026-01-02T00:00:00Z" }),
      ev({ id: "b", toStatus: "RESOLVED", occurredOn: "2026-01-03T00:00:00Z" }),
      ev({ id: "c", toStatus: "OTHER", waitsOn: "NOBODY", occurredOn: "2026-01-04T00:00:00Z" }),
    ]);
    expect(events.map((e) => [e.kind, e.side])).toEqual([
      ["closed", null],
      ["closed", null],
      ["closed", null],
    ]);
  });

  it("keeps the previous side when waitsOn is missing, starting on the product team's", () => {
    const events = buildProductStatusTimeline([
      ev({ id: "a", toStatus: "OPEN", occurredOn: "2026-01-02T00:00:00Z" }),
      ev({ id: "b", toStatus: "WAITING_ON_CS", waitsOn: "CS", occurredOn: "2026-01-03T00:00:00Z" }),
      ev({ id: "c", toStatus: "OTHER", occurredOn: "2026-01-04T00:00:00Z" }),
    ]);
    expect(events.map((e) => e.side)).toEqual(["wso2", "customer", "customer"]);
  });

  it("ignores events with no readable time, so they cannot change the side later events inherit", () => {
    const events = buildProductStatusTimeline([
      ev({ id: "a", toStatus: "WAITING_ON_CS", waitsOn: "CS", occurredOn: "2026-01-02T00:00:00Z" }),
      ev({ id: "bad", toStatus: "CLOSED", waitsOn: "NOBODY", occurredOn: "not a time" }),
      ev({ id: "c", toStatus: "OTHER", occurredOn: "2026-01-04T00:00:00Z" }),
    ]);
    expect(events.map((e) => e.id)).toEqual(["a", "c"]);
    // c has no waitsOn: it inherits CS from a, not "closed" from the unreadable event
    expect(events[1].side).toBe("customer");
    expect(events[1].previousSide).toBe("customer");
  });

  it("produces events the shared track layout accepts, one marker each", () => {
    const events = buildProductStatusTimeline([
      ev({ id: "a", toStatus: "WAITING_ON_CS", waitsOn: "CS", occurredOn: "2026-01-02T00:00:00Z" }),
      ev({ id: "b", toStatus: "CLOSED", occurredOn: "2026-01-05T00:00:00Z" }),
    ]);
    const layout = layoutSlaTrack({
      events,
      openedAt: "2026-01-01T00:00:00Z",
      nowMs: Date.parse("2026-02-01T00:00:00Z"),
      formatTick: (ms) => String(ms),
    });
    expect(layout.markers).toHaveLength(2);
    expect(layout.segments.map((s) => s.side)).toEqual(["wso2", "customer", "closed"]);
  });
});
