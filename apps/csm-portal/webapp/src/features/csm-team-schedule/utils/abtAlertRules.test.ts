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

import { describe, expect, it } from "vitest";
import { spaceFor, spaceRank, spaceTeamName, theSpace } from "./abtAlertRules";

const draco = { key: "draco", name: "Draco" };

describe("a space's scope as people read it", () => {
  it("names one ABT, every ABT, or cases with no ABT", () => {
    expect(spaceTeamName(draco)).toBe("Draco");
    expect(spaceTeamName(null)).toBe("All ABT teams");
    expect(spaceTeamName(null, true)).toBe("No ABT assigned");
  });

  it("reads naturally in a sentence", () => {
    expect(theSpace(draco)).toBe("the Draco space");
    expect(theSpace(null)).toBe("the All ABT teams space");
    expect(theSpace(null, true)).toBe("the space for cases with no ABT");
    expect(spaceFor(null, true)).toBe("cases with no ABT");
    expect(spaceFor(draco)).toBe("Draco");
  });

  it("sorts every ABT's spaces first, then No ABT's, then each ABT's", () => {
    expect([spaceRank(draco), spaceRank(null, true), spaceRank(null)]).toEqual([2, 1, 0]);
  });
});
