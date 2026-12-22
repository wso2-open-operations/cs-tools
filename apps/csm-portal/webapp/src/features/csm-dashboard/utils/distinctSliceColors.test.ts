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
import { distinctSliceColors, type SlicePalette } from "./distinctSliceColors";

const palette: SlicePalette = {
  primary: { main: "#1111aa", dark: "#000077", light: "#5555ff" },
  warning: { main: "#ffaa00", dark: "#aa7700", light: "#ffdd77" },
  secondary: { main: "#aa00aa", dark: "#770077", light: "#ff77ff" },
  info: { main: "#0088ff", dark: "#0055aa", light: "#77ccff" },
  success: { main: "#00aa00", dark: "#007700", light: "#77ff77" },
  error: { main: "#ff0000", dark: "#aa0000", light: "#ff7777" },
};

describe("distinctSliceColors", () => {
  it("keeps configured colours that are already distinct", () => {
    expect(
      distinctSliceColors([{ color: "info" }, { color: "warning" }, { color: "error" }], palette),
    ).toEqual(["#0088ff", "#ffaa00", "#ff0000"]);
  });

  it("uses the rotation when a slice has no colour", () => {
    expect(distinctSliceColors([{}, {}, {}], palette)).toEqual(["#1111aa", "#ffaa00", "#aa00aa"]);
  });

  it("gives a repeated colour an unused one, without taking a later slice's colour", () => {
    // Escalation levels 1-5 as info, info, warning, error, error.
    const got = distinctSliceColors(
      [{ color: "info" }, { color: "info" }, { color: "warning" }, { color: "error" }, { color: "error" }],
      palette,
    );
    expect(got).toEqual(["#0088ff", "#1111aa", "#ffaa00", "#ff0000", "#aa00aa"]);
    expect(new Set(got).size).toBe(5);
  });

  it("treats two roles with the same colour as a repeat", () => {
    const shared: SlicePalette = { ...palette, info: { main: "#1111AA" } };
    const got = distinctSliceColors([{ color: "primary" }, { color: "info" }], shared);
    expect(got[0]).toBe("#1111aa");
    expect(got[1]).not.toBe("#1111AA");
  });

  it("falls back to the rotation for a colour the palette doesn't have", () => {
    const slices = [{ color: "purple" as unknown as "info" }, {}];
    expect(distinctSliceColors(slices, palette)).toEqual(["#1111aa", "#ffaa00"]);
  });

  it("moves to shades once every main colour is used", () => {
    const got = distinctSliceColors(Array.from({ length: 8 }, () => ({})), palette);
    expect(new Set(got).size).toBe(8);
    expect(got.slice(6)).toEqual(["#000077", "#aa7700"]);
  });

  it("repeats only when the palette has nothing left", () => {
    const got = distinctSliceColors(Array.from({ length: 20 }, () => ({})), palette);
    expect(new Set(got).size).toBe(18);
  });
});
