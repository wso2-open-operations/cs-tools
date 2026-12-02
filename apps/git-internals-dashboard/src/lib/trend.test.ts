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
import { markerIndexes, overlapStyles } from "./trend";

describe("overlapStyles", () => {
  it("gives a series that shares its values with others a dash slot and a marker ring of its own", () => {
    const styles = overlapStyles([
      { key: "A", points: [0, 0, 1] },
      { key: "B", points: [0, 0, 1] },
      { key: "C", points: [0, 0, 1] },
      { key: "D", points: [2, 2, 2] },
    ]);
    expect([...styles.keys()]).toEqual(["A", "B", "C"]);
    expect(new Set([...styles.values()].map((s) => s.dashOffset)).size).toBe(3);
    expect(new Set([...styles.values()].map((s) => s.markerRadius)).size).toBe(3);
    expect(new Set([...styles.values()].map((s) => s.dashArray)).size).toBe(1);
  });

  it("leaves series with their own values unstyled", () => {
    expect(overlapStyles([{ key: "A", points: [1] }, { key: "B", points: [2] }]).size).toBe(0);
  });
});

describe("markerIndexes", () => {
  it("marks only the last point of a flat series", () => {
    expect([...markerIndexes([2, 2, 2, 2])]).toEqual([3]);
  });

  it("marks a step and the last point", () => {
    expect([...markerIndexes([0, 0, 1, 1, 1])].sort()).toEqual([2, 4]);
  });

  it("marks every point of a series that changes each time, and nothing for an empty one", () => {
    expect([...markerIndexes([1, 2, 3])].sort()).toEqual([1, 2]);
    expect(markerIndexes([]).size).toBe(0);
  });
});
