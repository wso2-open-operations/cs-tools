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

import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import "@testing-library/jest-dom/vitest";
import type { ProductDiscussionStatusEvent } from "@features/csm-cases/types/productWorkItems";
import { ProductDiscussionStatusTimeline } from "@features/csm-sla/components/ProductDiscussionStatusTimeline";
import { PRODUCT_SIDE_LABEL } from "@features/csm-sla/utils/productStatusTimeline";

const HISTORY: ProductDiscussionStatusEvent[] = [
  {
    id: "h1",
    fromStatus: "OPEN",
    toStatus: "WAITING_ON_CS",
    waitsOn: "CS",
    occurredOn: "2026-01-02T10:00:00Z",
    actor: "Jane Doe",
    source: "WEBHOOK",
  },
  {
    id: "h2",
    fromStatus: "WAITING_ON_CS",
    toStatus: "WAITING_ON_PRODUCT_TEAM",
    waitsOn: "PRODUCT_TEAM",
    occurredOn: "2026-01-03T10:00:00Z",
    actor: "John Smith",
    source: "PORTAL",
  },
];

describe("ProductDiscussionStatusTimeline", () => {
  it("has no Show details / Hide details button", () => {
    render(<ProductDiscussionStatusTimeline history={HISTORY} />);
    expect(screen.queryByRole("button", { name: /show details|hide details/i })).not.toBeInTheDocument();
  });

  it("renders a marker per change named with status, side and actor", () => {
    render(<ProductDiscussionStatusTimeline history={HISTORY} />);
    const first = screen.getByRole("button", { name: /Open → Waiting on CS/ });
    expect(first).toHaveAccessibleName(new RegExp(PRODUCT_SIDE_LABEL.customer));
    expect(first).toHaveAccessibleName(/Jane Doe/);
    const second = screen.getByRole("button", { name: /Waiting on Product Team|Waiting on product team/i });
    expect(second).toHaveAccessibleName(new RegExp(PRODUCT_SIDE_LABEL.wso2));
    expect(second).toHaveAccessibleName(/John Smith/);
  });

  it("names the Closed side on a closing change", () => {
    render(
      <ProductDiscussionStatusTimeline
        history={[
          ...HISTORY,
          { id: "h3", fromStatus: "WAITING_ON_PRODUCT_TEAM", toStatus: "CLOSED", occurredOn: "2026-01-04T10:00:00Z", actor: "Ann Lee", source: "WEBHOOK" },
        ]}
      />,
    );
    const closed = screen.getByRole("button", { name: /Ann Lee/ });
    expect(closed).toHaveAccessibleName(/Closed/);
    expect(screen.queryByText("Now")).not.toBeInTheDocument();
  });

  it("shows a Now caption while the discussion is open", () => {
    render(<ProductDiscussionStatusTimeline history={HISTORY} />);
    expect(screen.getByText("Now")).toBeInTheDocument();
  });

  it("says so when there is no history", () => {
    render(<ProductDiscussionStatusTimeline history={[]} />);
    expect(screen.getByText("No status changes recorded.")).toBeInTheDocument();
  });
});
