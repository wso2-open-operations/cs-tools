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
import { deployedProductProjectKind } from "@features/csm-projects/utils/deployments";

describe("deployedProductProjectKind", () => {
  it.each([
    ["Internal App Support", "internal"],
    ["Cloud Support", "cloud"],
    ["Cloud Evaluation Support", "cloud"],
    ["Subscription", "software"],
    ["Managed Cloud Subscription", "software"],
    ["Cloud Support - Platformer", "software"],
    [undefined, undefined],
    [null, undefined],
    ["", undefined],
  ])("%s -> %s", (name, kind) => {
    expect(deployedProductProjectKind(name)).toBe(kind);
  });
});
