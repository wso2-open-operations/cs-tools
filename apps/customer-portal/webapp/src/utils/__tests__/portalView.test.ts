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

import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  discardDisallowedPortalView,
  getStoredPortalView,
  setStoredPortalView,
} from "@utils/portalView";

describe("portalView storage", () => {
  beforeEach(() => sessionStorage.clear());

  it("returns null until a view is picked", () => {
    expect(getStoredPortalView()).toBeNull();
  });

  it("ignores a stored value that is not a known view", () => {
    sessionStorage.setItem("portal_view", "everything");
    expect(getStoredPortalView()).toBeNull();
  });

  it("keeps a stored view the user is still allowed", () => {
    setStoredPortalView("all");
    expect(discardDisallowedPortalView(["my", "all"])).toBe(false);
    expect(getStoredPortalView()).toBe("all");
  });

  it("drops a stored view the user lost, or when none is allowed", () => {
    setStoredPortalView("all");
    expect(discardDisallowedPortalView(["my"])).toBe(true);
    expect(getStoredPortalView()).toBeNull();

    setStoredPortalView("all");
    discardDisallowedPortalView(undefined);
    expect(getStoredPortalView()).toBeNull();
  });

  it("starts on the first offered view when My projects is not one of them", () => {
    discardDisallowedPortalView(["all"]);
    expect(getStoredPortalView()).toBe("all");

    setStoredPortalView("my");
    discardDisallowedPortalView(["owned"]);
    expect(getStoredPortalView()).toBe("owned");
  });

  it("keeps the picked view in memory when storage refuses the write", () => {
    const spy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    try {
      setStoredPortalView("owned");
      expect(getStoredPortalView()).toBe("owned");
    } finally {
      spy.mockRestore();
    }
  });
});
