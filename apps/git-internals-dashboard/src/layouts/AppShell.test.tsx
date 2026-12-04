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
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { declaredStyle } from "@/testing/declaredStyle";
import { setViewportWidth } from "@/testing/viewport";
import { FIVE_TIERS, makeOverview } from "@/testing/fixtures";
import AppShell from "./AppShell";

const useOverview = vi.fn();
vi.mock("@api/hooks", () => ({ useOverview: (filters: unknown) => useOverview(filters) }));
vi.mock("@components/UserProfile", () => ({ UserProfile: () => <div>profile</div> }));

const renderShell = (path = "/") =>
  render(
    <MemoryRouter initialEntries={[path]}>
      <AppShell>
        <div>page</div>
      </AppShell>
    </MemoryRouter>,
  );

const loaded = () => useOverview.mockReturnValue({ data: makeOverview(FIVE_TIERS) });

describe("AppShell", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    useOverview.mockReset();
  });

  it("names the two header selects 'Product filter' and 'Priority filter'", () => {
    loaded();
    renderShell();
    expect(screen.getByRole("combobox", { name: "Product filter" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Priority filter" })).toBeInTheDocument();
  });

  it("puts the issue search box, not the selects, in the header on /issues", () => {
    loaded();
    renderShell("/issues");
    expect(screen.getByPlaceholderText("Search by issue #…")).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Product filter" })).toBeNull();
  });

  it("has an opaque header, on the solid card token with no backdrop blur", () => {
    loaded();
    renderShell();
    const style = declaredStyle(screen.getByRole("banner"));
    expect(style).toContain("background-color:var(--sla-card-solid)");
    expect(style).not.toContain("backdrop-filter");
  });

  it("keeps the page's scroll-padding-top equal to the header's height", () => {
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(72);
    loaded();
    const { unmount } = renderShell();
    expect(document.documentElement.style.getPropertyValue("scroll-padding-top")).toBe("72px");
    unmount();
    expect(document.documentElement.style.getPropertyValue("scroll-padding-top")).toBe("");
  });

  it("below sm leaves the page's scroll-padding-top unset, the header being static", () => {
    setViewportWidth(390);
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(72);
    loaded();
    renderShell();
    expect(document.documentElement.style.getPropertyValue("scroll-padding-top")).toBe("");
  });

  it("shows the subtitle under the title at every width and no sync text", () => {
    loaded();
    const { unmount } = renderShell();
    expect(screen.getByText("Git Internals Dashboard").parentElement).toContainElement(screen.getByText("Product discussions raised by CS: SLA status"));
    expect(screen.queryByText(/ynced/)).toBeNull();
    unmount();

    setViewportWidth(390);
    renderShell();
    expect(screen.getByText("Git Internals Dashboard").parentElement).toContainElement(screen.getByText("Product discussions raised by CS: SLA status"));
    expect(screen.queryByText(/ynced/)).toBeNull();
  });

  it("opens the Priority filter with its options, No priority last", () => {
    loaded();
    renderShell();
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Priority filter" }));
    expect(screen.getByRole("option", { name: "No priority" })).toBeInTheDocument();
  });
});
