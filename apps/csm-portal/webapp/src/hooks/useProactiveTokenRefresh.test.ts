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
import { createElement, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const POLL_INTERVAL_MS = 700;

const getAccessTokenMock = vi.fn();
const signInSilentlyMock = vi.fn();
let isSignedIn = true;
// Lets a test swap the token source the hook sees on a re-render.
let tokenSourceOverride: typeof getAccessTokenMock | undefined;

vi.mock("@asgardeo/react", () => ({
  useAsgardeo: () => ({
    isSignedIn,
    signInSilently: signInSilentlyMock,
  }),
}));

vi.mock("@hooks/useTokenSource", () => ({
  useTokenSource: () => ({ getAccessToken: tokenSourceOverride ?? getAccessTokenMock }),
}));

vi.mock("@hooks/useLogger", () => ({
  useLogger: () => ({
    debug: vi.fn(),
    info: vi.fn(),
    warn: vi.fn(),
    error: vi.fn(),
  }),
}));

import { useProactiveTokenRefresh } from "@hooks/useProactiveTokenRefresh";
import { __resetTokenRecoveryForTests } from "@hooks/tokenRecovery";
import { IdleStateContext } from "@providers/IdleStateContext";

function b64url(value: unknown): string {
  return btoa(JSON.stringify(value))
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replace(/=+$/, "");
}

function fakeJwt(expSeconds: number, tag: string): string {
  return `${b64url({ alg: "none" })}.${b64url({ exp: expSeconds, tag })}.signature`;
}

function inSeconds(offset: number): number {
  return Math.floor(Date.now() / 1000) + offset;
}

describe("useProactiveTokenRefresh", () => {
  let currentToken = "";

  beforeEach(() => {
    vi.useFakeTimers();
    __resetTokenRecoveryForTests();
    isSignedIn = true;
    tokenSourceOverride = undefined;
    currentToken = fakeJwt(inSeconds(3600), "initial");
    getAccessTokenMock.mockReset().mockImplementation(async () => currentToken);
    // A successful refresh rotates the token to one with a long lifetime.
    signInSilentlyMock.mockReset().mockImplementation(async () => {
      currentToken = fakeJwt(inSeconds(3600), `refreshed-${Math.random()}`);
      return true;
    });
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "visible",
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  // Reads that name a rejected token belong to the full recovery only.
  const namedReads = (): unknown[][] =>
    getAccessTokenMock.mock.calls.filter((args) => args.length > 0);

  it("timer with a healthy token the SDK already rotated triggers nothing", async () => {
    currentToken = fakeJwt(inSeconds(120), "short");
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);

    currentToken = fakeJwt(inSeconds(3600), "rotated");
    await vi.advanceTimersByTimeAsync(61_000);

    expect(namedReads()).toHaveLength(0);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("inside the margin, the light tier does one plain token-source read with no rejected-token hint and never runs silent sign-in", async () => {
    currentToken = fakeJwt(inSeconds(120), "short");
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(55_000);
    const before = getAccessTokenMock.mock.calls.length;

    await vi.advanceTimersByTimeAsync(10_000);
    // The check's own read, the light read and the re-arm read.
    expect(getAccessTokenMock.mock.calls.length - before).toBe(3);
    expect(namedReads()).toHaveLength(0);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("a wake-up 3 s before exp runs the light tier only and arms the after-expiry check; at exp one full recovery runs", async () => {
    currentToken = fakeJwt(inSeconds(3), "closing");
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(0);

    expect(signInSilentlyMock).not.toHaveBeenCalled();
    expect(namedReads()).toHaveLength(0);
    expect(vi.getTimerCount()).toBe(1);

    await vi.advanceTimersByTimeAsync(4_000 + POLL_INTERVAL_MS);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it("a token that outlives the light read gets one full recovery just after exp", async () => {
    // The mocked token source never rotates by itself, as a standalone SDK may not.
    currentToken = fakeJwt(inSeconds(120), "short");
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);

    await vi.advanceTimersByTimeAsync(65_000);
    expect(signInSilentlyMock).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(60_000 + POLL_INTERVAL_MS);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);

    // The refreshed token lasts an hour: nothing else fires soon after.
    await vi.advanceTimersByTimeAsync(600_000);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it("an expired token nobody could refresh does not schedule a spinning timer", async () => {
    signInSilentlyMock.mockResolvedValue(false);
    currentToken = fakeJwt(inSeconds(-30), "expired");
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(20_000);

    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("a wake-up inside the margin does the light read only", async () => {
    const token = fakeJwt(inSeconds(30), "short");
    currentToken = token;
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    // The mount check already did the light read; wait out the throttle.
    await vi.advanceTimersByTimeAsync(16_000);
    const before = getAccessTokenMock.mock.calls.length;

    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(0);

    // The check's own read, the light read and the re-arm read, none naming a token.
    expect(getAccessTokenMock.mock.calls.length - before).toBe(3);
    expect(namedReads()).toHaveLength(0);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("a light read that outlasts exp and returns the same token still gets the full tier once, then re-arms", async () => {
    const closing = fakeJwt(inSeconds(3), "closing");
    currentToken = closing;
    let reads = 0;
    let releaseLightRead: (() => void) | undefined;
    getAccessTokenMock.mockImplementation(async () => {
      reads += 1;
      // Read 1 is the check's own, read 2 is the light read.
      if (reads === 2) {
        await new Promise<void>((resolve) => {
          releaseLightRead = resolve;
        });
      }
      return currentToken;
    });
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    expect(releaseLightRead).toBeDefined();

    // The read stays pending past exp, then answers with the same token.
    await vi.advanceTimersByTimeAsync(4_000);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
    releaseLightRead?.();
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
    // The refreshed token lasts an hour, so the hook armed a timer for it.
    expect(vi.getTimerCount()).toBe(1);
  });

  it("the full tier after a light read is not repeated for a token it already tried", async () => {
    signInSilentlyMock.mockResolvedValue(false);
    currentToken = fakeJwt(inSeconds(3), "closing");
    let reads = 0;
    let releaseLightRead: (() => void) | undefined;
    getAccessTokenMock.mockImplementation(async () => {
      reads += 1;
      if (reads === 2) {
        await new Promise<void>((resolve) => {
          releaseLightRead = resolve;
        });
      }
      return currentToken;
    });
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(4_000);
    releaseLightRead?.();
    await vi.advanceTimersByTimeAsync(2_000);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);

    // Within the throttle window a wake-up does not start it again.
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it("the full tier after a light read uses the token source as it is then, not the one captured before", async () => {
    const closing = fakeJwt(inSeconds(3), "closing");
    currentToken = closing;
    let reads = 0;
    let releaseLightRead: (() => void) | undefined;
    getAccessTokenMock.mockImplementation(async () => {
      reads += 1;
      if (reads === 2) {
        await new Promise<void>((resolve) => {
          releaseLightRead = resolve;
        });
      }
      return currentToken;
    });
    const newSource = vi.fn(async (rejected?: string) =>
      rejected === closing ? "token-from-new-source" : closing,
    );

    const { rerender } = renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    expect(releaseLightRead).toBeDefined();

    // The token source changes while the light read is held, past exp.
    tokenSourceOverride = newSource;
    rerender();
    await vi.advanceTimersByTimeAsync(4_000);
    releaseLightRead?.();
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(newSource).toHaveBeenCalledWith(closing);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("does nothing once a recovery showed the device clock is wrong", async () => {
    const { recoverToken } = await import("@hooks/tokenRecovery");
    // Both the rejected and the replacement token look expired locally.
    const rejected = fakeJwt(inSeconds(-600), "e1");
    const replacement = fakeJwt(inSeconds(-300), "e2");
    signInSilentlyMock.mockImplementation(async () => {
      currentToken = replacement;
      return true;
    });
    currentToken = rejected;
    const deps = {
      getAccessToken: getAccessTokenMock,
      trySilentSignIn: () => signInSilentlyMock() as Promise<boolean>,
    };
    const pending = recoverToken(rejected, deps);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);
    await pending;
    signInSilentlyMock.mockClear();

    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(signInSilentlyMock).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });

  it.each([
    ["visibilitychange", () => document.dispatchEvent(new Event("visibilitychange"))],
    ["focus", () => window.dispatchEvent(new Event("focus"))],
    ["online", () => window.dispatchEvent(new Event("online"))],
  ])("%s with an expired token triggers one recovery", async (_name, fire) => {
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    currentToken = fakeJwt(inSeconds(-30), "expired");

    fire();
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["visibilitychange", () => document.dispatchEvent(new Event("visibilitychange"))],
    ["focus", () => window.dispatchEvent(new Event("focus"))],
    ["online", () => window.dispatchEvent(new Event("online"))],
  ])("%s with a healthy token triggers no recovery", async (_name, fire) => {
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);

    fire();
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(signInSilentlyMock).not.toHaveBeenCalled();
    expect(namedReads()).toHaveLength(0);
  });

  it("several wake-up events at once share one recovery", async () => {
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    currentToken = fakeJwt(inSeconds(-30), "expired");

    document.dispatchEvent(new Event("visibilitychange"));
    window.dispatchEvent(new Event("focus"));
    window.dispatchEvent(new Event("online"));
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(signInSilentlyMock).toHaveBeenCalledTimes(1);
  });

  it("ignores a visibilitychange to hidden", async () => {
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    currentToken = fakeJwt(inSeconds(-30), "expired");
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "hidden",
    });

    document.dispatchEvent(new Event("visibilitychange"));
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("does nothing for an opaque token with unknown expiry", async () => {
    currentToken = "opaque-token";
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);

    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(3_600_000);

    expect(signInSilentlyMock).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });

  it("does nothing while signed out", async () => {
    isSignedIn = false;
    currentToken = fakeJwt(inSeconds(-30), "expired");
    const addSpy = vi.spyOn(window, "addEventListener");
    renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);

    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(signInSilentlyMock).not.toHaveBeenCalled();
    expect(addSpy.mock.calls.filter(([type]) => type === "focus")).toHaveLength(0);
  });

  it("does nothing while the session-warning state says the tab is idle", async () => {
    currentToken = fakeJwt(inSeconds(-30), "expired");
    const wrapper = ({ children }: { children: ReactNode }) =>
      createElement(IdleStateContext.Provider, { value: true }, children);
    renderHook(() => useProactiveTokenRefresh(), { wrapper });
    await vi.advanceTimersByTimeAsync(0);

    window.dispatchEvent(new Event("focus"));
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });

  it("removes its listeners and timers on unmount", async () => {
    currentToken = fakeJwt(inSeconds(120), "short");
    const removeWindow = vi.spyOn(window, "removeEventListener");
    const removeDocument = vi.spyOn(document, "removeEventListener");
    const { unmount } = renderHook(() => useProactiveTokenRefresh());
    await vi.advanceTimersByTimeAsync(0);
    expect(vi.getTimerCount()).toBeGreaterThan(0);

    unmount();

    expect(removeDocument.mock.calls.map(([t]) => t)).toContain("visibilitychange");
    expect(removeWindow.mock.calls.map(([t]) => t)).toEqual(
      expect.arrayContaining(["focus", "online"]),
    );
    expect(vi.getTimerCount()).toBe(0);

    currentToken = fakeJwt(inSeconds(-30), "expired");
    window.dispatchEvent(new Event("focus"));
    document.dispatchEvent(new Event("visibilitychange"));
    await vi.advanceTimersByTimeAsync(120_000);
    expect(signInSilentlyMock).not.toHaveBeenCalled();
  });
});
