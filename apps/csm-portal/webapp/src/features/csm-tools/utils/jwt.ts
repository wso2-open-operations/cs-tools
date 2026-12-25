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

import { fromBase64Url } from "./base64";
import { layoutJson } from "./json";
import { fail, ok, type ToolResult } from "./result";

/** Where the token's `exp` claim puts it relative to a given moment. */
export type JwtExpiry =
  | { kind: "none" }
  | { kind: "invalid" }
  | { kind: "expired"; at: Date }
  | { kind: "active"; at: Date };

export interface DecodedJwt {
  header: unknown;
  payload: unknown;
  /** The header as pretty-printed JSON with every number exactly as in the token. */
  headerText: string;
  /** The payload as pretty-printed JSON with every number exactly as in the token. */
  payloadText: string;
  /** The third segment exactly as pasted. It is never checked. */
  signature: string;
  expiry: JwtExpiry;
}

function expiryOf(payload: unknown, now: Date): JwtExpiry {
  if (typeof payload !== "object" || payload === null || !("exp" in payload)) {
    return { kind: "none" };
  }
  const exp = (payload as { exp: unknown }).exp;
  if (typeof exp !== "number" || !Number.isFinite(exp)) return { kind: "invalid" };
  const at = new Date(exp * 1000);
  if (Number.isNaN(at.getTime())) return { kind: "invalid" };
  return now.getTime() >= at.getTime() ? { kind: "expired", at } : { kind: "active", at };
}

/**
 * Reads a JWT's header and payload and works out where its `exp` claim
 * stands (a token is expired from the instant `exp` is reached). The signature is not verified and nothing here says the token is
 * genuine: an unexpired token is only one whose `exp` is in the future.
 */
export function decodeJwt(input: string, now: Date): ToolResult<DecodedJwt> {
  const token = input.trim();
  if (!token) return fail("Please paste a JWT token.");

  const parts = token.split(".");
  if (parts.length !== 3) return fail("Invalid JWT: expected 3 parts separated by dots.");

  let header: unknown;
  let headerText: string;
  try {
    const raw = fromBase64Url(parts[0]);
    header = JSON.parse(raw);
    headerText = layoutJson(raw.trim(), 2);
  } catch (e) {
    return fail(`Failed to decode JWT header: ${e instanceof Error ? e.message : "parse error"}`);
  }
  let payload: unknown;
  let payloadText: string;
  try {
    const raw = fromBase64Url(parts[1]);
    payload = JSON.parse(raw);
    payloadText = layoutJson(raw.trim(), 2);
  } catch (e) {
    return fail(`Failed to decode JWT payload: ${e instanceof Error ? e.message : "parse error"}`);
  }

  return ok({ header, payload, headerText, payloadText, signature: parts[2], expiry: expiryOf(payload, now) });
}
