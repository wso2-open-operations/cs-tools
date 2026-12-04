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

import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { FIVE_TIERS, makeOverview, tiersOf } from "@/testing/fixtures";
import { VolumePanel } from "./VolumePanel";

const overview = makeOverview(FIVE_TIERS);
const item = overview.volume[0];
const name = item.productName ?? `${item.owner}/${item.repository}`;

function renderPanel(active?: boolean) {
  const onFilter = vi.fn();
  render(<VolumePanel item={item} tiers={tiersOf(FIVE_TIERS)} colorOf={() => "var(--sla-p1)"} maxWeek={5} active={active} onFilter={onFilter} />);
  return onFilter;
}

describe("VolumePanel", () => {
  it("has a header button, with a funnel, that filters the dashboard to the product", () => {
    const onFilter = renderPanel();
    const button = screen.getByRole("button", { name: `Filter dashboard to ${name}` });
    expect(button).toHaveAttribute("title", `Filter dashboard to ${name}`);
    expect(button).toHaveAttribute("aria-pressed", "false");
    expect(button.querySelector("svg")).not.toBeNull();
    fireEvent.click(button);
    expect(onFilter).toHaveBeenCalledTimes(1);
  });

  it("is pressed and offers to clear the filter while the dashboard is filtered to the product", () => {
    renderPanel(true);
    const button = screen.getByRole("button", { name: `Filter dashboard to ${name}` });
    expect(button).toHaveAttribute("aria-pressed", "true");
    expect(button).toHaveAttribute("title", "Clear filter");
  });
});
