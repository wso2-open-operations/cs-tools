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
import { hashAll, md5 } from "./hash";

describe("hash", () => {
  it("computes MD5 for the standard test vectors", () => {
    expect(md5("")).toBe("d41d8cd98f00b204e9800998ecf8427e");
    expect(md5("abc")).toBe("900150983cd24fb0d6963f7d28e17f72");
    expect(md5("The quick brown fox jumps over the lazy dog")).toBe("9e107d9d372bb6826bd81d3542a419d6");
  });

  it("computes MD5 over UTF-8 bytes and across block boundaries", () => {
    expect(md5("a".repeat(1000))).toBe("cabe45dcc9ae5b66ba86600cca6b8ba8");
    expect(md5("caf\u00e9")).toBe("07117fe4a1ebd544965dc19573183da2");
  });

  it("lists MD5, SHA-1, SHA-256 and SHA-512 in that order", async () => {
    const rows = await hashAll("abc");
    expect(rows.map((r) => r.algorithm)).toEqual(["MD5", "SHA-1", "SHA-256", "SHA-512"]);
    expect(rows[0].hash).toBe("900150983cd24fb0d6963f7d28e17f72");
    expect(rows[1].hash).toBe("a9993e364706816aba3e25717850c26c9cd0d89d");
    expect(rows[2].hash).toBe("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad");
    expect(rows[3].hash).toBe(
      "ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f",
    );
  });
});
