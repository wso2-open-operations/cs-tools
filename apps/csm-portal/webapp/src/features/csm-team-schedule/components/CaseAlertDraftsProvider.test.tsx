/**
 * Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useEffect } from "react";
import { act, render } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { BackendApiError } from "@api/backend/client";
import { useCaseAlertDrafts, type DraftsValue, type NewChange } from "../utils/caseAlertDrafts";
// vi.mock below is hoisted above this import, so the provider gets the mocks.
import CaseAlertDraftsProvider from "./CaseAlertDraftsProvider";

vi.hoisted(() => {
  // The import tree reads this at module load (apiConfig throws without it).
  // The real value comes from public/config.js, which vitest does not load.
  window.config = {
    ...window.config,
    CSM_PORTAL_BACKEND_BASE_URL: "http://localhost:9090",
  };
});

/** Every write, in the order Submit makes them. */
const calls = vi.hoisted(() => ({ order: [] as string[], fail: {} as Record<string, Error> }));

vi.mock("../api/useCaseAlertSettings", () => {
  const m = (name: string) => () => ({
    mutateAsync: async (arg: unknown) => {
      calls.order.push(name);
      if (calls.fail[name]) throw calls.fail[name];
      return name === "saveRoom" ? { id: "room-1", arg } : undefined;
    },
    isPending: false,
  });
  return {
    useSaveCaseAlertRoom: m("saveRoom"),
    useSetCaseAlertWebhook: m("setWebhook"),
    useDeleteCaseAlertRoom: m("deleteRoom"),
    useSaveCaseAlertRoute: m("saveRoute"),
    useDeleteCaseAlertRoute: m("deleteRoute"),
    useSaveCaseAlertValues: m("saveValues"),
    useDeleteCaseAlertValue: m("deleteValue"),
  };
});
vi.mock("../api/useABTAlertRules", () => {
  const m = (name: string) => () => ({
    mutateAsync: async () => {
      calls.order.push(name);
      if (calls.fail[name]) throw calls.fail[name];
    },
    isPending: false,
  });
  return {
    useCreateABTAlertRule: m("createABT"),
    useUpdateABTAlertRule: m("updateABT"),
    useDeleteABTAlertRule: m("deleteABT"),
  };
});

const HOOK = "https://chat.googleapis.com/v1/spaces/AAAA/messages?key=k&token=t";
const room: NewChange = {
  family: "CRE",
  what: "CRE space for Draco",
  kind: "room",
  input: { ladder: "CRE", teamKey: "draco", label: "Draco" },
  url: HOOK,
};
const value: NewChange = { family: "CRE", what: "CRE Channel", kind: "values", input: { ladder: "CRE", values: { channel: "chat" } } };
const route: NewChange = {
  family: "CRE",
  what: "CRE redirect for Atlas",
  kind: "route",
  input: { ladder: "CRE", groupName: "atlas", teamKey: "draco" },
};
const deleteValue: NewChange = { family: "CRE", what: "CRE Priorities reset", kind: "deleteValue", valueId: "v1" };
const abtEdit: NewChange = {
  family: "CRE",
  what: "ABT space for Draco changed",
  kind: "abtSpace",
  ruleId: "r1",
  draftKey: "r1",
  input: { webhookUrl: HOOK, expectedUpdatedOn: "2026-11-18T00:00:00Z" },
};

/** The provider's value, kept after every render. */
const latest: { current: DraftsValue | null } = { current: null };
function Probe(): null {
  const value = useCaseAlertDrafts();
  useEffect(() => {
    latest.current = value;
  });
  return null;
}
const drafts = (): DraftsValue => latest.current!;

function renderProvider(changes: NewChange[]): void {
  render(
    <CaseAlertDraftsProvider>
      <Probe />
    </CaseAlertDraftsProvider>,
  );
  act(() => changes.forEach((c) => drafts().add(c)));
}

beforeEach(() => {
  calls.order = [];
  calls.fail = {};
});

describe("CaseAlertDraftsProvider: Submit's order", () => {
  it("keeps the order changes were made in when none is an ABT space's", async () => {
    renderProvider([value, room, deleteValue, route]);
    let r: Awaited<ReturnType<DraftsValue["submit"]>> | undefined;
    await act(async () => {
      r = await drafts().submit("CRE");
    });
    expect(calls.order).toEqual(["saveValues", "saveRoom", "setWebhook", "deleteValue", "saveRoute"]);
    expect(r).toEqual({ saved: 4 });
    expect(drafts().changes).toEqual([]);
  });

  it("still stops at the first refused change when none is an ABT space's", async () => {
    calls.fail.saveRoom = new Error("label: too long");
    renderProvider([value, room, route]);
    let r: Awaited<ReturnType<DraftsValue["submit"]>> | undefined;
    await act(async () => {
      r = await drafts().submit("CRE");
    });
    expect(calls.order).toEqual(["saveValues", "saveRoom"]);
    expect(r).toEqual({ saved: 1, error: "label: too long" });
    expect(drafts().changes.map((c) => c.what)).toEqual([room.what, route.what]);
  });

  it("saves a room change queued after an ABT space edit that gets a 409, and keeps the edit", async () => {
    const msg = "This space was changed by someone else after you opened it; reopen it to see the latest and make your change again.";
    calls.fail.updateABT = new BackendApiError(409, msg);
    renderProvider([abtEdit, room]);
    let r: Awaited<ReturnType<DraftsValue["submit"]>> | undefined;
    await act(async () => {
      r = await drafts().submit("CRE");
    });
    expect(calls.order).toEqual(["saveRoom", "setWebhook", "updateABT"]);
    expect(r).toEqual({ saved: 1, error: msg });
    expect(drafts().changes.map((c) => c.what)).toEqual([abtEdit.what]);

    // Submitting again tries only the ABT edit.
    calls.order = [];
    await act(async () => {
      r = await drafts().submit("CRE");
    });
    expect(calls.order).toEqual(["updateABT"]);
    expect(r).toEqual({ saved: 0, error: msg });
  });
});
