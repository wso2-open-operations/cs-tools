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

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError, qs, request } from "./client";

describe("qs", () => {
  it("emits an array value as one repeated key per element", () => {
    expect(qs({ statuses: ["OPEN", "WAITING_ON_CS"] })).toBe("?statuses=OPEN&statuses=WAITING_ON_CS");
  });

  it("drops an empty array entirely, without emitting the bare key", () => {
    expect(qs({ statuses: [], q: "42" })).toBe("?q=42");
  });

  it("mixes scalar and array params in one query string", () => {
    const s = qs({ q: "42", statuses: ["OPEN", "OTHER"], limit: 20 });
    expect(s).toBe("?q=42&statuses=OPEN&statuses=OTHER&limit=20");
  });

  it("drops undefined and empty-string entries, scalar or array element", () => {
    expect(qs({ bucket: undefined, priorities: ["", "none"] })).toBe("?priorities=none");
  });
});

describe("request", () => {
  beforeEach(() => {
    // @ts-expect-error -- partial config is fine for these tests
    window.config = { GID_BACKEND_BASE_URL: "https://backend.example.test" };
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    // @ts-expect-error -- test-only cleanup of the global window.config
    delete window.config;
  });

  it("does not set Content-Type on a bodyless GET", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response("{}", { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);

    await request("/product-dashboard/overview");

    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(new Headers(init.headers).has("Content-Type")).toBe(false);
  });

  it("sets Content-Type: application/json on a request with a body", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response("{}", { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);

    // Body content is irrelevant here; this only checks the Content-Type header.
    await request("/anything", { method: "POST", body: JSON.stringify({}) });

    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(new Headers(init.headers).get("Content-Type")).toBe("application/json");
  });

  it("throws an ApiError carrying the status and the error body's message", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(new Response(JSON.stringify({ message: "invalid priority filter" }), { status: 400 })),
    );

    const error = await request("/product-dashboard/items").catch((e: unknown) => e);

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(400);
    expect((error as ApiError).message).toBe("invalid priority filter");
  });

  it("falls back to a generic message when the error body has none", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("not json", { status: 503 })));

    const error = await request("/product-dashboard/items").catch((e: unknown) => e);

    expect((error as ApiError).message).toBe("API 503 on /product-dashboard/items");
  });

  it("refuses a non-https, non-loopback base URL before requesting anything", async () => {
    // @ts-expect-error -- partial config is fine for these tests
    window.config = { GID_BACKEND_BASE_URL: "http://backend.example.test" };
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);

    await expect(request("/product-dashboard/overview")).rejects.toThrow(/must use https/);
    expect(fetchMock).not.toHaveBeenCalled();
  });
});
