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
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import PortalViewTabs from "@features/project-hub/components/PortalViewTabs";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import { getStoredPortalView } from "@utils/portalView";

vi.mock("@features/settings/api/useGetUserDetails");

const withViews = (portalViews?: string[]) =>
  vi.mocked(useGetUserDetails).mockReturnValue({
    data: { portalViews },
  } as ReturnType<typeof useGetUserDetails>);

const renderTabs = (client = new QueryClient()) =>
  render(
    <QueryClientProvider client={client}>
      <PortalViewTabs />
    </QueryClientProvider>,
  );

describe("PortalViewTabs", () => {
  beforeEach(() => sessionStorage.clear());

  it.each([undefined, ["my"]])("renders nothing when the views are %j", (views) => {
    withViews(views);
    const { container } = renderTabs();
    expect(container).toBeEmptyDOMElement();
  });

  it("starts on My projects", () => {
    withViews(["my", "all"]);
    renderTabs();
    expect(screen.getByRole("tab", { name: "My projects" })).toHaveAttribute("aria-selected", "true");
  });

  it("restores the view picked earlier in this browser tab", () => {
    sessionStorage.setItem("portal_view", "all");
    withViews(["my", "all"]);
    renderTabs();
    expect(screen.getByRole("tab", { name: "All projects" })).toHaveAttribute("aria-selected", "true");
  });

  it("offers Owned accounts to an account owner", () => {
    withViews(["my", "owned"]);
    renderTabs();
    fireEvent.click(screen.getByRole("tab", { name: "Owned accounts" }));
    expect(getStoredPortalView()).toBe("owned");
    expect(screen.getByRole("tab", { name: "Owned accounts" })).toHaveAttribute("aria-selected", "true");
  });

  it("stores the new view and refetches everything except the user", () => {
    withViews(["my", "all"]);
    const client = new QueryClient();
    const reset = vi.spyOn(client, "resetQueries");
    renderTabs(client);

    fireEvent.click(screen.getByRole("tab", { name: "All projects" }));

    expect(getStoredPortalView()).toBe("all");
    const { predicate } = reset.mock.calls[0][0] as unknown as { predicate: (q: { queryKey: unknown[] }) => boolean };
    expect(predicate({ queryKey: ["userDetails"] })).toBe(false);
    expect(predicate({ queryKey: ["projects", "infinite"] })).toBe(true);
  });
});
