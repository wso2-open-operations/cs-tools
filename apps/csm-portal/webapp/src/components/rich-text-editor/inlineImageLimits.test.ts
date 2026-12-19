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
import { base64DecodedBytes, dataImageBytes, inlineImageSize } from "@components/rich-text-editor/inlineImageLimits";

describe("dataImageBytes", () => {
  const payload = btoa("x".repeat(1000)); // 1000 bytes, 1336 base64 characters with padding

  it("is the decoded size of a data: image", () => {
    expect(dataImageBytes(`data:image/png;base64,${payload}`)).toBe(1000);
    expect(dataImageBytes(`DATA:image/png;base64,${btoa("ab")}`)).toBe(2);
    expect(dataImageBytes("/0b8a3c1e-0000-4000-8000-000000000000")).toBe(0);
  });

  it("does not count the whitespace of a line-wrapped payload (a restored draft)", () => {
    const wrapped = payload.replace(/(.{76})/g, "$1\r\n");
    expect(wrapped).not.toBe(payload);
    expect(dataImageBytes(`data:image/png;base64,${wrapped}`)).toBe(1000);
    expect(dataImageBytes(`data:image/png;base64,${btoa("a")}\n`)).toBe(1);
    expect(inlineImageSize(`data:image/png;base64,${wrapped}`)).toBe(1000);
  });

  it("shares its count with the paste path's helper", () => {
    expect(base64DecodedBytes(" YW Jj\nZA== ")).toBe(4);
  });
});
