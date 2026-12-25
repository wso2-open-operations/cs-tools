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
import { shouldRetryQuery } from "@utils/shouldRetryQuery";

function errorWithStatus(status: number): Error {
  return Object.assign(new Error("failed"), { status });
}

describe("shouldRetryQuery", () => {
  it("never retries an authentication failure", () => {
    expect(shouldRetryQuery(0, errorWithStatus(401))).toBe(false);
    expect(
      shouldRetryQuery(0, Object.assign(new Error("x"), { response: { status: 401 } })),
    ).toBe(false);
  });

  it("does not retry other client errors", () => {
    expect(shouldRetryQuery(0, errorWithStatus(403))).toBe(false);
    expect(shouldRetryQuery(0, errorWithStatus(404))).toBe(false);
  });

  it("retries 502 and 503, at most twice", () => {
    expect(shouldRetryQuery(0, errorWithStatus(502))).toBe(true);
    expect(shouldRetryQuery(1, errorWithStatus(503))).toBe(true);
    expect(shouldRetryQuery(2, errorWithStatus(503))).toBe(false);
  });
});
