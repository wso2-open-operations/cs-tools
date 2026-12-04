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

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Link, RouterProvider, createMemoryRouter } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import { BackButton } from "./BackButton";

function renderFrom(entries: string[], index?: number) {
  const router = createMemoryRouter(
    [
      { path: "/", element: <Link to="/issues?products=Alpha&statuses=OPEN">to issues</Link> },
      { path: "/issues", element: <BackButton /> },
    ],
    { initialEntries: entries, initialIndex: index },
  );
  render(<RouterProvider router={router} />);
  return router;
}

/** The index the browser's history state carries, as react-router's browser history writes it. */
const setHistoryIndex = (idx: number) => window.history.replaceState({ idx }, "");

describe("BackButton", () => {
  afterEach(() => window.history.replaceState(null, ""));

  describe("on a page opened directly (a pasted or bookmarked link)", () => {
    it("links to the dashboard carrying a single-valued products and priorities from the URL, and nothing list-scoped", () => {
      renderFrom(["/issues?products=Alpha&priorities=P1&statuses=OPEN&bucket=attention&q=12"]);
      expect(screen.getByRole("link", { name: /Back to Dashboard/ })).toHaveAttribute("href", "/?products=Alpha&priorities=P1");
    });

    it("drops a key that is narrowed to several values, and links to / when none carry", () => {
      renderFrom(["/issues?products=Alpha&products=Beta&statuses=OPEN"]);
      expect(screen.getByRole("link", { name: /Back to Dashboard/ })).toHaveAttribute("href", "/");
    });
  });

  it("stays a link on a deep-linked page after several replace-navigations, the history index staying 0", async () => {
    setHistoryIndex(0);
    const router = renderFrom(["/issues?products=Alpha&priorities=P1"]);
    await router.navigate("/issues?products=Alpha&priorities=P1&statuses=OPEN", { replace: true });
    await router.navigate("/issues?products=Alpha&priorities=P1&statuses=OPEN&page=2", { replace: true });
    await waitFor(() => expect(router.state.location.search).toContain("page=2"));
    expect(screen.getByRole("link", { name: /Back to Dashboard/ })).toHaveAttribute("href", "/?products=Alpha&priorities=P1");
  });

  describe("on a page reached from inside the app", () => {
    it("goes back in history, so the dashboard returns exactly as it was, filters included", async () => {
      const router = renderFrom(["/?products=Beta&priorities=P2&clock=acknowledgement"]);
      setHistoryIndex(1);
      fireEvent.click(screen.getByRole("link", { name: "to issues" }));
      await waitFor(() => expect(router.state.location.pathname).toBe("/issues"));

      const back = screen.getByRole("button", { name: /Back to Dashboard/ });
      expect(screen.queryByRole("link", { name: /Back to Dashboard/ })).toBeNull();
      fireEvent.click(back);

      await waitFor(() => expect(router.state.location.pathname).toBe("/"));
      expect(router.state.location.search).toBe("?products=Beta&priorities=P2&clock=acknowledgement");
    });
  });
});
