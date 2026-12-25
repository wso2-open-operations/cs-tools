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

import { renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const POLL_INTERVAL_MS = 700;
const POLL_BUDGET_MS = 8_000;
const N = 6;
const URL_BASE = "https://backend.example.test/api";

const getAccessTokenMock = vi.fn();
const getIdTokenMock = vi.fn();
const signInMock = vi.fn();
const signInSilentlyMock = vi.fn();
const getTokensMock = vi.fn();
let hostValue: { getTokens: typeof getTokensMock } | null = null;

vi.mock("@asgardeo/react", () => ({
  useAsgardeo: () => ({
    isSignedIn: true,
    getAccessToken: getAccessTokenMock,
    getIdToken: getIdTokenMock,
    signIn: signInMock,
    signInSilently: signInSilentlyMock,
  }),
}));

vi.mock("@context/host/HostContext", () => ({
  useHost: () => hostValue,
}));

vi.mock("@config/apiConfig", () => ({
  apiConfig: { backendUrl: "https://backend.example.test" },
}));

vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({
    debug: vi.fn(),
    info: vi.fn(),
    warn: vi.fn(),
    error: vi.fn(),
  }),
}));

import { useAuthApiClient } from "@hooks/useAuthApiClient";
import { useProactiveTokenRefresh } from "@hooks/useProactiveTokenRefresh";
import { __resetTokenRecoveryForTests } from "@hooks/tokenRecovery";

function b64url(value: unknown): string {
  return btoa(JSON.stringify(value))
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replace(/=+$/, "");
}

/** A fake three-part JWT carrying only an `exp` (seconds since epoch). */
function fakeJwt(exp: number, tag = "a"): string {
  return `${b64url({ alg: "none", typ: "JWT" })}.${b64url({ exp, tag })}.signature`;
}

function nowSeconds(): number {
  return Math.floor(Date.now() / 1000);
}

function jsonResponse(status: number, body: unknown = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function bearerOf(call: unknown[]): string {
  const init = call[1] as RequestInit;
  return new Headers(init.headers).get("Authorization") ?? "";
}

describe("useAuthApiClient single-flight token recovery", () => {
  const fetchMock = vi.fn();
  let currentToken = "stale-token";
  // What the token source yields once a refresh (silent sign-in) has run.
  let tokenAfterRefresh = "fresh-token";
  // Tokens the fake backend accepts.
  let acceptedTokens = new Set<string>(["fresh-token"]);

  beforeEach(() => {
    vi.useFakeTimers();
    __resetTokenRecoveryForTests();
    hostValue = null;
    currentToken = "stale-token";
    tokenAfterRefresh = "fresh-token";
    acceptedTokens = new Set(["fresh-token"]);
    vi.stubGlobal("fetch", fetchMock);
    fetchMock.mockReset().mockImplementation(async (_input, init: RequestInit) => {
      const bearer = new Headers(init.headers).get("Authorization") ?? "";
      return acceptedTokens.has(bearer.replace("Bearer ", ""))
        ? jsonResponse(200, { ok: true })
        : jsonResponse(401);
    });
    getAccessTokenMock.mockReset().mockImplementation(async () => currentToken);
    getIdTokenMock.mockReset().mockResolvedValue("id-token");
    getTokensMock.mockReset();
    signInMock.mockReset().mockResolvedValue(undefined);
    signInSilentlyMock.mockReset().mockImplementation(async () => {
      currentToken = tokenAfterRefresh;
      return true;
    });
    sessionStorage.clear();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("recovers N concurrent requests holding a stale token with one refresh and one retry each", async () => {
    const { result } = renderHook(() => useAuthApiClient());
    const promises = Array.from({ length: N }, (_, i) =>
      result.current(`${URL_BASE}/thing/${i}`),
    );
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    const responses = await Promise.all(promises);

    expect(responses.map((r) => r.status)).toEqual(Array(N).fill(200));
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
    expect(signInMock).not.toHaveBeenCalled();
    expect(fetchMock).toHaveBeenCalledTimes(2 * N);
    const bearers = fetchMock.mock.calls.map(bearerOf);
    expect(bearers.filter((b) => b === "Bearer stale-token")).toHaveLength(N);
    expect(bearers.filter((b) => b === "Bearer fresh-token")).toHaveLength(N);
  });

  it("refreshes through the token source alone in a host, once, without silent sign-in", async () => {
    let hostToken = "stale-token";
    let exchanges = 0;
    getTokensMock.mockImplementation(
      async ({ rejectedToken }: { rejectedToken?: string }) => {
        if (rejectedToken !== undefined && rejectedToken === hostToken) {
          hostToken = "fresh-token";
          exchanges += 1;
        }
        return { accessToken: hostToken, idToken: "id-token" };
      },
    );
    hostValue = { getTokens: getTokensMock };

    const { result } = renderHook(() => useAuthApiClient());
    const promises = Array.from({ length: N }, (_, i) =>
      result.current(`${URL_BASE}/thing/${i}`),
    );
    await vi.advanceTimersByTimeAsync(0);
    const responses = await Promise.all(promises);

    expect(responses.map((r) => r.status)).toEqual(Array(N).fill(200));
    // Each joiner reads its own source naming its rejected token; the host
    // only re-exchanges for the one that is still current.
    expect(exchanges).toBe(1);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
    expect(fetchMock).toHaveBeenCalledTimes(2 * N);
  });

  it("sends a request started while a recovery is in flight exactly once, with the new token", async () => {
    let finishSilentSignIn: (() => void) | undefined;
    signInSilentlyMock.mockImplementation(
      () =>
        new Promise<boolean>((resolve) => {
          finishSilentSignIn = () => {
            currentToken = "fresh-token";
            resolve(true);
          };
        }),
    );

    const { result } = renderHook(() => useAuthApiClient());
    const first = result.current(`${URL_BASE}/first`);
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    const late = result.current(`${URL_BASE}/late`);
    await vi.advanceTimersByTimeAsync(0);
    // Held: nothing new went out with the stale token.
    expect(fetchMock).toHaveBeenCalledTimes(1);

    finishSilentSignIn?.();
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    const [a, b] = await Promise.all([first, late]);

    expect(a.status).toBe(200);
    expect(b.status).toBe(200);
    expect(fetchMock).toHaveBeenCalledTimes(3);
    const lateCalls = fetchMock.mock.calls.filter(
      ([input]) => String(input) === `${URL_BASE}/late`,
    );
    expect(lateCalls).toHaveLength(1);
    expect(bearerOf(lateCalls[0])).toBe("Bearer fresh-token");
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it("does not start a second recovery for a late 401 on a token another request already replaced", async () => {
    const pending: Array<(r: Response) => void> = [];
    fetchMock.mockImplementation(async (_input, init: RequestInit) => {
      const bearer = new Headers(init.headers).get("Authorization") ?? "";
      if (bearer === "Bearer stale-token") {
        return new Promise<Response>((resolve) => pending.push(resolve));
      }
      return jsonResponse(200, { ok: true });
    });

    const { result } = renderHook(() => useAuthApiClient());
    const a = result.current(`${URL_BASE}/a`);
    const b = result.current(`${URL_BASE}/b`);
    await vi.advanceTimersByTimeAsync(0);
    expect(pending).toHaveLength(2);

    pending[0](jsonResponse(401));
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    expect((await a).status).toBe(200);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);

    // The token source has moved on again by the time the late 401 lands.
    currentToken = "newer-token";
    acceptedTokens.add("newer-token");
    pending[1](jsonResponse(401));
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    expect((await b).status).toBe(200);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
    const bCalls = fetchMock.mock.calls.filter(([i]) => String(i) === `${URL_BASE}/b`);
    expect(bCalls).toHaveLength(2);
    // The retry uses what the token source holds now, not an older recovery's result.
    expect(bearerOf(bCalls[1])).toBe("Bearer newer-token");
  });

  it("never hands out an old recovery's token after the token source moved on by itself", async () => {
    acceptedTokens = new Set(["tok-b", "tok-e"]);
    tokenAfterRefresh = "tok-b";

    const { result } = renderHook(() => useAuthApiClient());
    const first = result.current(`${URL_BASE}/first`);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    expect((await first).status).toBe(200);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);

    // The SDK rotates tokens on its own: C, then D.
    currentToken = "tok-c";
    currentToken = "tok-d";
    // A request goes out on D, which the server rejects; by the time recovery
    // reads the token source it already holds E.
    fetchMock.mockImplementation(async (_input, init: RequestInit) => {
      const bearer = (new Headers(init.headers).get("Authorization") ?? "").replace(
        "Bearer ",
        "",
      );
      if (bearer === "tok-d") currentToken = "tok-e";
      return acceptedTokens.has(bearer) ? jsonResponse(200) : jsonResponse(401);
    });
    fetchMock.mockClear();
    const second = result.current(`${URL_BASE}/second`);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    expect((await second).status).toBe(200);

    expect(fetchMock.mock.calls.map(bearerOf)).toEqual(["Bearer tok-d", "Bearer tok-e"]);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it("a device clock that is wrong is detected once: the retry is sent, and the next request goes out with no recovery", async () => {
    // Both the token source's token and its replacement look expired locally.
    const expired1 = fakeJwt(nowSeconds() - 3600, "e1");
    const expired2 = fakeJwt(nowSeconds() - 1800, "e2");
    currentToken = expired1;
    tokenAfterRefresh = expired2;
    acceptedTokens = new Set([expired2]);

    const { result } = renderHook(() => useAuthApiClient());
    const first = result.current(`${URL_BASE}/first`);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    expect((await first).status).toBe(200);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    const second = await result.current(`${URL_BASE}/second`);
    expect(second.status).toBe(200);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it("a request arriving during a light proactive refresh is sent and not failed by it", async () => {
    const nearExpiry = fakeJwt(nowSeconds() + 30, "near");
    acceptedTokens = new Set([nearExpiry]);
    let releaseLightRead: (() => void) | undefined;
    let tokenCalls = 0;
    getTokensMock.mockImplementation(async () => {
      tokenCalls += 1;
      // Call 1 is the hook's own check read, call 2 is its light refresh.
      if (tokenCalls === 2) {
        await new Promise<void>((resolve) => {
          releaseLightRead = resolve;
        });
      }
      return { accessToken: nearExpiry, idToken: "id-token" };
    });
    hostValue = { getTokens: getTokensMock };

    const { result } = renderHook(() => {
      useProactiveTokenRefresh();
      return useAuthApiClient();
    });
    await vi.advanceTimersByTimeAsync(0);
    expect(releaseLightRead).toBeDefined();

    const response = await result.current(`${URL_BASE}/during`);
    expect(response.status).toBe(200);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
    releaseLightRead?.();
    await vi.advanceTimersByTimeAsync(0);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("failed recovery: nobody retries and exactly one sign-in redirect happens", async () => {
    signInSilentlyMock.mockResolvedValue(false);

    const { result } = renderHook(() => useAuthApiClient());
    const settled: number[] = [];
    for (let i = 0; i < N; i++) {
      void result.current(`${URL_BASE}/thing/${i}`).then((r) => settled.push(r.status));
    }
    await vi.advanceTimersByTimeAsync(POLL_BUDGET_MS + POLL_INTERVAL_MS);
    await vi.advanceTimersByTimeAsync(60_000);

    expect(fetchMock).toHaveBeenCalledTimes(N);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
    expect(signInMock).toHaveBeenCalledTimes(1);
  });

  it("failed recovery with skipSignInRedirect: returns the failure to every caller and never redirects", async () => {
    signInSilentlyMock.mockResolvedValue(false);

    const { result } = renderHook(() => useAuthApiClient());
    const promises = Array.from({ length: N }, (_, i) =>
      result.current(`${URL_BASE}/thing/${i}`, undefined, { skipSignInRedirect: true }),
    );
    await vi.advanceTimersByTimeAsync(POLL_BUDGET_MS + POLL_INTERVAL_MS);
    const responses = await Promise.all(promises);

    expect(responses.map((r) => r.status)).toEqual(Array(N).fill(401));
    expect(fetchMock).toHaveBeenCalledTimes(N);
    expect(signInMock).not.toHaveBeenCalled();
  });

  it("a 401 on the single retry after a successful recovery does not recover again", async () => {
    // The refreshed token is not accepted either (e.g. an account-level 401).
    acceptedTokens = new Set();

    const { result } = renderHook(() => useAuthApiClient());
    void result.current(`${URL_BASE}/thing`);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    await vi.advanceTimersByTimeAsync(60_000);

    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
    expect(signInMock).toHaveBeenCalledTimes(1);
  });

  it("a 401 on the retry with skipSignInRedirect returns that 401 without further fetches or redirect", async () => {
    acceptedTokens = new Set();

    const { result } = renderHook(() => useAuthApiClient());
    const promise = result.current(`${URL_BASE}/thing`, undefined, {
      skipSignInRedirect: true,
    });
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    const response = await promise;
    await vi.advanceTimersByTimeAsync(60_000);

    expect(response.status).toBe(401);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
    expect(signInMock).not.toHaveBeenCalled();
  });

  it("a known-expired JWT is never sent: one recovery, then one fetch with the fresh token", async () => {
    const expired = fakeJwt(nowSeconds() - 600, "expired");
    const fresh = fakeJwt(nowSeconds() + 3600, "fresh");
    currentToken = expired;
    tokenAfterRefresh = fresh;
    acceptedTokens = new Set([fresh]);

    const { result } = renderHook(() => useAuthApiClient());
    const promise = result.current(`${URL_BASE}/thing`);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    const response = await promise;

    expect(response.status).toBe(200);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(bearerOf(fetchMock.mock.calls[0])).toBe(`Bearer ${fresh}`);
    expect(
      fetchMock.mock.calls.some((c) => bearerOf(c) === `Bearer ${expired}`),
    ).toBe(false);
  });

  it("an opaque token with unknown expiry is sent normally", async () => {
    currentToken = "opaque-token-without-dots";
    acceptedTokens = new Set([currentToken]);

    const { result } = renderHook(() => useAuthApiClient());
    const response = await result.current(`${URL_BASE}/thing`);

    expect(response.status).toBe(200);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("a JWT-shaped token without a numeric exp is sent normally", async () => {
    currentToken = `${b64url({ alg: "none" })}.${b64url({ exp: "soon" })}.sig`;
    acceptedTokens = new Set([currentToken]);

    const { result } = renderHook(() => useAuthApiClient());
    const response = await result.current(`${URL_BASE}/thing`);

    expect(response.status).toBe(200);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("after a failed recovery a new request makes zero fetches during the cool-down, and sends again once the token changes", async () => {
    signInSilentlyMock.mockResolvedValue(false);

    const { result } = renderHook(() => useAuthApiClient());
    const first = result.current(`${URL_BASE}/first`, undefined, {
      skipSignInRedirect: true,
    });
    await vi.advanceTimersByTimeAsync(POLL_BUDGET_MS + POLL_INTERVAL_MS);
    expect((await first).status).toBe(401);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // A normal call goes to the terminal handling without touching the network;
    // the loop guard keeps it from redirecting again.
    sessionStorage.setItem("csm.auth.lastForcedSignInAt", String(Date.now()));
    const during = await result.current(`${URL_BASE}/second`);
    expect(during.status).toBe(401);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);

    // A different token appears (e.g. the user signed in elsewhere): sent again.
    currentToken = "fresh-token";
    const after = await result.current(`${URL_BASE}/third`);
    expect(after.status).toBe(200);
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("skipSignInRedirect: a call during the failed-recovery cool-down is still sent, and gets the real 401 without another recovery", async () => {
    signInSilentlyMock.mockResolvedValue(false);

    const { result } = renderHook(() => useAuthApiClient());
    const first = result.current(`${URL_BASE}/first`, undefined, {
      skipSignInRedirect: true,
    });
    await vi.advanceTimersByTimeAsync(POLL_BUDGET_MS + POLL_INTERVAL_MS);
    expect((await first).status).toBe(401);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    const during = await result.current(`${URL_BASE}/profile`, undefined, {
      skipSignInRedirect: true,
    });
    expect(during.status).toBe(401);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it("a token 3 s from its exp is sent as it is: no local 401, no recovery", async () => {
    const closing = fakeJwt(nowSeconds() + 3, "closing");
    currentToken = closing;
    acceptedTokens = new Set([closing]);

    const { result } = renderHook(() => useAuthApiClient());
    const response = await result.current(`${URL_BASE}/thing`);

    expect(response.status).toBe(200);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("skipSignInRedirect: a token just before its exp is sent, not refused locally", async () => {
    const nearExpiry = fakeJwt(nowSeconds() + 3, "near");
    currentToken = nearExpiry;
    acceptedTokens = new Set([nearExpiry]);

    const { result } = renderHook(() => useAuthApiClient());
    const response = await result.current(`${URL_BASE}/profile`, undefined, {
      skipSignInRedirect: true,
    });

    expect(response.status).toBe(200);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("an already-aborted signal makes zero fetches and rejects with the abort reason", async () => {
    const controller = new AbortController();
    controller.abort();

    const { result } = renderHook(() => useAuthApiClient());
    await expect(
      result.current(`${URL_BASE}/thing`, { signal: controller.signal }),
    ).rejects.toMatchObject({ name: "AbortError" });
    // The same through a Request's own signal.
    await expect(
      result.current(new Request(`${URL_BASE}/thing`, { signal: controller.signal })),
    ).rejects.toMatchObject({ name: "AbortError" });

    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("an explicit signal: null in the options disables the Request's own aborted signal, as fetch does", async () => {
    const controller = new AbortController();
    controller.abort();
    acceptedTokens = new Set(["stale-token"]);

    const { result } = renderHook(() => useAuthApiClient());
    const response = await result.current(
      new Request(`${URL_BASE}/thing`, { signal: controller.signal }),
      { signal: null },
    );

    expect(response.status).toBe(200);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    // The same null reaches fetch, so the aborted signal is not re-applied there.
    expect((fetchMock.mock.calls[0][1] as RequestInit).signal).toBeNull();
  });

  it("an aborted Request signal with no signal option still rejects with zero fetches", async () => {
    const controller = new AbortController();
    controller.abort();

    const { result } = renderHook(() => useAuthApiClient());
    await expect(
      result.current(new Request(`${URL_BASE}/thing`, { signal: controller.signal }), {}),
    ).rejects.toMatchObject({ name: "AbortError" });
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("an explicit aborted AbortSignal in the options still rejects with zero fetches", async () => {
    const controller = new AbortController();
    controller.abort();

    const { result } = renderHook(() => useAuthApiClient());
    await expect(
      result.current(new Request(`${URL_BASE}/thing`), { signal: controller.signal }),
    ).rejects.toMatchObject({ name: "AbortError" });
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("aborting while a recovery is in flight rejects that caller promptly and leaves the recovery to the others", async () => {
    let finishSilentSignIn: (() => void) | undefined;
    signInSilentlyMock.mockImplementation(
      () =>
        new Promise<boolean>((resolve) => {
          finishSilentSignIn = () => {
            currentToken = "fresh-token";
            resolve(true);
          };
        }),
    );

    const { result } = renderHook(() => useAuthApiClient());
    const kept = result.current(`${URL_BASE}/kept`);
    const controller = new AbortController();
    const joined = result.current(`${URL_BASE}/joined`, { signal: controller.signal });
    const joinedOutcome = joined.then(
      () => "resolved",
      (error: Error) => error.name,
    );
    await vi.advanceTimersByTimeAsync(0);
    // A caller that only arrives during the recovery is held on the wait.
    const controllerHeld = new AbortController();
    const held = result.current(`${URL_BASE}/held`, { signal: controllerHeld.signal });
    const heldOutcome = held.then(
      () => "resolved",
      (error: Error) => error.name,
    );
    await vi.advanceTimersByTimeAsync(0);

    controller.abort();
    controllerHeld.abort();
    await vi.advanceTimersByTimeAsync(0);
    expect(await joinedOutcome).toBe("AbortError");
    expect(await heldOutcome).toBe("AbortError");
    // Recovery is still running for everyone else.
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);

    finishSilentSignIn?.();
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    expect((await kept).status).toBe(200);
    const keptCalls = fetchMock.mock.calls.filter(([i]) => String(i) === `${URL_BASE}/kept`);
    expect(keptCalls).toHaveLength(2);
    expect(
      fetchMock.mock.calls.filter(([i]) => String(i) === `${URL_BASE}/held`),
    ).toHaveLength(0);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it("a token source that never answers fails the recovery within its budget, releases waiters and then applies the cool-down", async () => {
    // The request's own first read answers; every read after that hangs until
    // 7 s in, so recovery's reads are stuck but a later request's read is not.
    const startedAt = Date.now();
    let reads = 0;
    getAccessTokenMock.mockImplementation(async () => {
      reads += 1;
      return reads > 1 && Date.now() - startedAt < 7_000
        ? new Promise<string>(() => {})
        : "stale-token";
    });
    signInSilentlyMock.mockReturnValue(new Promise<boolean>(() => {}));

    const { result } = renderHook(() => useAuthApiClient());
    const first = result.current(`${URL_BASE}/first`, undefined, {
      skipSignInRedirect: true,
    });
    await vi.advanceTimersByTimeAsync(0);
    const second = result.current(`${URL_BASE}/second`, undefined, {
      skipSignInRedirect: true,
    });
    let secondDone = false;
    void second.then(() => {
      secondDone = true;
    });
    await vi.advanceTimersByTimeAsync(1_000);
    expect(secondDone).toBe(false);

    await vi.advanceTimersByTimeAsync(POLL_BUDGET_MS + 10_000);
    expect((await first).status).toBe(401);

    // The waiter was released once the recovery gave up.
    expect((await second).status).toBe(401);
    expect(secondDone).toBe(true);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);

    // The failed-recovery cool-down now applies to a normal call: no network.
    const fetchesSoFar = fetchMock.mock.calls.length;
    sessionStorage.setItem("csm.auth.lastForcedSignInAt", String(Date.now()));
    expect((await result.current(`${URL_BASE}/third`)).status).toBe(401);
    expect(fetchMock.mock.calls.length).toBe(fetchesSoFar);
  });
});
