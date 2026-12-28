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
import {
  customerWatcherEmails,
  diffWatchList,
  isCustomerWatcher,
  isEligibleWatcher,
  isRegisteredContact,
} from "@features/support/utils/watchList";

const base = {
  isCsAdmin: false,
  isCsIntegrationUser: false,
  isPortalUser: true,
  isSecurityContact: false,
  membershipStatus: "REGISTERED",
};

describe("isEligibleWatcher", () => {
  it("accepts a registered contact with an eligible role", () => {
    expect(isEligibleWatcher(base)).toBe(true);
  });

  it.each(["INVITED", "RE-INVITED", "DEACTIVATED", "", "unknown"])(
    "rejects membership status %j",
    (membershipStatus) => {
      expect(isEligibleWatcher({ ...base, membershipStatus })).toBe(false);
    },
  );

  it("rejects a missing membership status", () => {
    expect(
      isEligibleWatcher({
        ...base,
        membershipStatus: undefined as unknown as string,
      }),
    ).toBe(false);
  });

  it("compares the status trimmed and case-insensitively", () => {
    expect(isEligibleWatcher({ ...base, membershipStatus: " registered " })).toBe(
      true,
    );
  });

  it("rejects a registered security-only contact", () => {
    expect(
      isEligibleWatcher({
        ...base,
        isPortalUser: false,
        isSecurityContact: true,
      }),
    ).toBe(false);
  });

  it.each([{ isCsAdmin: true }, { isCsIntegrationUser: true }])(
    "accepts a registered security contact with role %j",
    (role) => {
      expect(
        isEligibleWatcher({
          ...base,
          isPortalUser: false,
          isSecurityContact: true,
          ...role,
        }),
      ).toBe(true);
    },
  );
});

describe("isRegisteredContact", () => {
  it.each(["REGISTERED", "registered", "  Registered "])("accepts %j", (membershipStatus) => {
    expect(isRegisteredContact({ membershipStatus })).toBe(true);
  });

  it.each(["INVITED", "RE-INVITED", "DEACTIVATED", "", undefined])(
    "rejects %j",
    (membershipStatus) => {
      expect(
        isRegisteredContact({ membershipStatus: membershipStatus as string }),
      ).toBe(false);
    },
  );
});

describe("diffWatchList", () => {
  it("returns only what was added and what was removed", () => {
    expect(diffWatchList(["a@x.com", "b@x.com"], ["b@x.com", "c@x.com"])).toEqual({
      addWatchers: ["c@x.com"],
      removeWatchers: ["a@x.com"],
    });
  });

  it("is empty when nothing changed, so nothing needs to be sent", () => {
    expect(diffWatchList(["a@x.com"], ["a@x.com"])).toEqual({ addWatchers: [], removeWatchers: [] });
  });

  it("never names someone who was left alone, so a watcher a colleague added meanwhile is untouched", () => {
    const { addWatchers, removeWatchers } = diffWatchList(["a@x.com"], ["a@x.com", "new@x.com"]);
    expect(addWatchers).toEqual(["new@x.com"]);
    expect(removeWatchers).toEqual([]);
  });

  it("compares emails ignoring case and surrounding spaces", () => {
    expect(diffWatchList(["Alice@X.com"], [" alice@x.com "])).toEqual({
      addWatchers: [],
      removeWatchers: [],
    });
  });

  it("can remove the last watcher", () => {
    expect(diffWatchList(["a@x.com"], [])).toEqual({ addWatchers: [], removeWatchers: ["a@x.com"] });
  });

  it("does not repeat an email listed twice", () => {
    expect(diffWatchList([], ["a@x.com", "A@x.com"]).addWatchers).toEqual(["a@x.com"]);
  });
});

describe("customerWatcherEmails", () => {
  it("keeps registered, invited and re-invited contacts, lower-cased and trimmed", () => {
    const emails = customerWatcherEmails([
      { email: " Ann@Example.com ", membershipStatus: "REGISTERED" },
      { email: "bob@example.com", membershipStatus: "invited" },
      { email: "cy@example.com", membershipStatus: "RE-INVITED" },
      { email: "dee@example.com", membershipStatus: "DEACTIVATED" },
      { email: "eli@example.com", membershipStatus: "" },
      { email: "", membershipStatus: "REGISTERED" },
    ]);
    expect([...emails].sort()).toEqual(["ann@example.com", "bob@example.com", "cy@example.com"]);
  });
});

describe("isCustomerWatcher", () => {
  const customers = new Set(["ann@example.com"]);

  it("groups a project contact with the customers even when their user type is internal", () => {
    expect(isCustomerWatcher("Ann@Example.com", true, customers)).toBe(true);
  });

  it("groups anyone who is not a project contact with the internal team", () => {
    expect(isCustomerWatcher("staff@example.com", false, customers)).toBe(false);
    expect(isCustomerWatcher(undefined, false, customers)).toBe(false);
  });

  it("falls back to the internal flag until the contacts load", () => {
    expect(isCustomerWatcher("ann@example.com", true, null)).toBe(false);
    expect(isCustomerWatcher("ann@example.com", false, null)).toBe(true);
  });
});
