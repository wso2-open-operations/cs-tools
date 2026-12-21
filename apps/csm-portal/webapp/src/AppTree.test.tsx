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

import { render } from "@testing-library/react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";

// Stands in for the portal's pages: it only reports which query client it was given.
const seen: QueryClient[] = [];
vi.mock("./App", () => ({
  default: function AppStub() {
    seen.push(useQueryClient());
    return null;
  },
}));

import AppTree from "./AppTree";

afterEach(() => {
  seen.length = 0;
});

describe("AppTree", () => {
  it("keeps one query client for as long as it stays mounted", () => {
    const { rerender } = render(<AppTree />);
    rerender(<AppTree />);
    expect(new Set(seen).size).toBe(1);
  });

  // Inside a host the portal can be taken down and put back in the same page,
  // for a different person.
  it("starts a later mount with an empty cache of its own", () => {
    const first = render(<AppTree />);
    const firstClient = seen[0];
    firstClient.setQueryData(["users-me"], { email: "first@example.com" });
    first.unmount();

    render(<AppTree />);
    const secondClient = seen[seen.length - 1];
    expect(secondClient).not.toBe(firstClient);
    expect(secondClient.getQueryData(["users-me"])).toBeUndefined();
  });
});
