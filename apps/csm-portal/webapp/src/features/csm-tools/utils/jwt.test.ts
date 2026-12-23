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
import { encodeBase64UrlText } from "./base64";
import { decodeJwt } from "./jwt";

function segment(value: unknown): string {
  const r = encodeBase64UrlText(typeof value === "string" ? value : JSON.stringify(value));
  if (!r.ok) throw new Error(r.error);
  return r.value;
}

// A made-up token: the signature segment is arbitrary text and is never checked.
function makeToken(payload: unknown): string {
  return `${segment({ alg: "none", typ: "JWT" })}.${segment(payload)}.c2lnbmF0dXJl`;
}

const NOW = new Date("2030-01-01T00:00:00Z");

describe("decodeJwt", () => {
  it("decodes header and payload and keeps the signature as pasted", () => {
    const r = decodeJwt(makeToken({ sub: "jane.doe@example.com", exp: 1893456000 }), NOW);
    expect(r).toMatchObject({
      ok: true,
      value: {
        header: { alg: "none", typ: "JWT" },
        payload: { sub: "jane.doe@example.com", exp: 1893456000 },
        signature: "c2lnbmF0dXJl",
      },
    });
  });

  it("reports a token whose exp has passed as expired", () => {
    const r = decodeJwt(makeToken({ exp: 1000000000 }), NOW);
    expect(r.ok && r.value.expiry).toEqual({ kind: "expired", at: new Date(1000000000 * 1000) });
  });

  it("reports a token whose exp is ahead as active", () => {
    const r = decodeJwt(makeToken({ exp: 4102444800 }), NOW);
    expect(r.ok && r.value.expiry).toEqual({ kind: "active", at: new Date(4102444800 * 1000) });
  });

  it("reports no expiry when there is no exp claim", () => {
    const r = decodeJwt(makeToken({ sub: "x" }), NOW);
    expect(r.ok && r.value.expiry).toEqual({ kind: "none" });
  });

  it("does not trust an exp that is not a number", () => {
    const r = decodeJwt(makeToken({ exp: "soon" }), NOW);
    expect(r.ok && r.value.expiry).toEqual({ kind: "invalid" });
  });

  it("copes with a payload that is not an object", () => {
    expect(decodeJwt(makeToken(null), NOW)).toMatchObject({ ok: true, value: { expiry: { kind: "none" } } });
    expect(decodeJwt(makeToken(5), NOW)).toMatchObject({ ok: true, value: { expiry: { kind: "none" } } });
  });

  it("trims surrounding whitespace", () => {
    expect(decodeJwt(`  ${makeToken({ a: 1 })}\n`, NOW).ok).toBe(true);
  });

  it("asks for input when blank", () => {
    expect(decodeJwt("", NOW)).toEqual({ ok: false, error: "Please paste a JWT token." });
  });

  it("requires three parts", () => {
    expect(decodeJwt("a.b", NOW)).toEqual({
      ok: false,
      error: "Invalid JWT: expected 3 parts separated by dots.",
    });
  });

  it("reports an undecodable header and payload separately", () => {
    const badHeader = decodeJwt(`!!.${segment({})}.x`, NOW);
    expect(!badHeader.ok && badHeader.error.startsWith("Failed to decode JWT header")).toBe(true);
    const badPayload = decodeJwt(`${segment({})}.${segment("not json")}.x`, NOW);
    expect(!badPayload.ok && badPayload.error.startsWith("Failed to decode JWT payload")).toBe(true);
  });
});

describe("decodeJwt expiry boundary and numbers", () => {
  it("treats the instant of exp as expired (exclusive)", () => {
    const r = decodeJwt(makeToken({ exp: 1893456000 }), NOW);
    expect(r.ok && r.value.expiry).toEqual({ kind: "expired", at: new Date(1893456000 * 1000) });
  });

  it("is still active one millisecond before exp", () => {
    const r = decodeJwt(makeToken({ exp: 1893456000 }), new Date(NOW.getTime() - 1));
    expect(r.ok && r.value.expiry).toEqual({ kind: "active", at: new Date(1893456000 * 1000) });
  });

  it("shows header and payload numbers exactly as in the token", () => {
    const token = `${segment('{"alg":"none","big":1.50}')}.${segment('{"id":9007199254740993,"x":1e400}')}.c2ln`;
    const r = decodeJwt(token, NOW);
    expect(r.ok && r.value.payloadText).toBe('{\n  "id": 9007199254740993,\n  "x": 1e400\n}');
    expect(r.ok && r.value.headerText).toBe('{\n  "alg": "none",\n  "big": 1.50\n}');
  });
});
