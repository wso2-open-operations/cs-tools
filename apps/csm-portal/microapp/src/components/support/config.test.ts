// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

import { describe, expect, it, vi } from "vitest";
import { relabelWaitingState, STATE_LABELS } from "./config";

// config.ts only needs color tokens and icon references from the UI kit.
vi.mock("@wso2/oxygen-ui", () => ({ colors: new Proxy({}, { get: () => ({}) }) }));
vi.mock("@wso2/oxygen-ui-icons-react", () => ({
  Briefcase: null,
  Megaphone: null,
  OctagonAlert: null,
  Settings: null,
  Shield: null,
}));

describe("waiting_on_wso2 display name", () => {
  it("is used for the state label", () => {
    expect(STATE_LABELS.waiting_on_wso2).toBe("Waiting on Choreo Labs");
  });

  it.each(["waiting_on_wso2", "WAITING_ON_WSO2", "Waiting on WSO2"])("relabels the history value %s", (raw) => {
    expect(relabelWaitingState(raw)).toBe("Waiting on Choreo Labs");
  });

  it("leaves other values alone", () => {
    expect(relabelWaitingState("Awaiting info")).toBe("Awaiting info");
  });
});
