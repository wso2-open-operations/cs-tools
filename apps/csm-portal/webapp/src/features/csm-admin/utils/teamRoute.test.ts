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
  directoryPathSegment,
  isSnakeCaseTeamSegment,
  teamKeyToSegment,
} from "@features/csm-admin/utils/teamRoute";

const UUID = "0f6b1c52-3a4e-4c1d-9a55-2d7f0e8b9c10";

describe("teamKeyToSegment", () => {
  it("turns a snake-case key into kebab case", () => {
    expect(teamKeyToSegment("americas_cre_team")).toBe("americas-cre-team");
  });

  it("leaves a key that is already kebab case, a plain key and a UUID alone", () => {
    expect(teamKeyToSegment("choreo-cloud-core")).toBe("choreo-cloud-core");
    expect(teamKeyToSegment("alpha")).toBe("alpha");
    expect(teamKeyToSegment(UUID)).toBe(UUID);
  });
});

describe("isSnakeCaseTeamSegment", () => {
  it("is true only for a non-UUID segment with an underscore", () => {
    expect(isSnakeCaseTeamSegment("americas_cre_team")).toBe(true);
    expect(isSnakeCaseTeamSegment("americas-cre-team")).toBe(false);
    expect(isSnakeCaseTeamSegment(UUID)).toBe(false);
  });
});

describe("directoryPathSegment", () => {
  it("kebab-cases a team id only", () => {
    expect(directoryPathSegment("/admin/teams", "americas_cre_team")).toBe("americas-cre-team");
    expect(directoryPathSegment("/admin/roles", "customer_admin")).toBe("customer_admin");
    expect(directoryPathSegment("/admin/groups", "some_group")).toBe("some_group");
  });
});
