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

import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  __resetTokenRecoveryForTests,
  recoverToken,
  type RecoveryDeps,
} from "@hooks/tokenRecovery";

const POLL_INTERVAL_MS = 700;

// A token source whose current token can be moved, with an optional hook for
// answering a read that names a rejected token.
function makeSource(
  initial: string,
  onNamedRead?: (rejected: string, current: string) => string | undefined,
): {
  deps: RecoveryDeps;
  setCurrent: (token: string) => void;
  silent: ReturnType<typeof vi.fn>;
} {
  let current = initial;
  const silent = vi.fn(async () => true);
  const deps: RecoveryDeps = {
    getAccessToken: async (rejected?: string) =>
      (rejected !== undefined ? onNamedRead?.(rejected, current) : undefined) ?? current,
    trySilentSignIn: () => silent() as Promise<boolean>,
  };
  return { deps, setCurrent: (token) => (current = token), silent };
}

describe("recoverToken joiners", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    __resetTokenRecoveryForTests();
  });

  it("a joiner rejected on the shared result reads its own source naming it and uses the replacement", async () => {
    const source = makeSource("token-a", (rejected) =>
      rejected === "token-b" ? "token-c" : undefined,
    );
    // The owner's silent sign-in rotates the source from A to B.
    source.silent.mockImplementation(async () => {
      source.setCurrent("token-b");
      return true;
    });

    const owner = recoverToken("token-a", source.deps);
    const joiner = recoverToken("token-b", source.deps);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(await owner).toEqual({ ok: true, token: "token-b" });
    expect(await joiner).toEqual({ ok: true, token: "token-c" });
    expect(source.silent).toHaveBeenCalledTimes(1);
  });

  it("a joiner whose source cannot replace the token it was refused gets a failure, never that token", async () => {
    const source = makeSource("token-a");
    source.silent.mockImplementation(async () => {
      source.setCurrent("token-b");
      return true;
    });

    const owner = recoverToken("token-a", source.deps);
    const joiner = recoverToken("token-b", source.deps);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(await owner).toEqual({ ok: true, token: "token-b" });
    expect(await joiner).toEqual({ ok: false });
    // Genuinely stuck on the same source: no extra recovery is started for it.
    expect(source.silent).toHaveBeenCalledTimes(1);
  });

  it("a joiner on a different token source never receives the owner's token, and runs its own recovery once", async () => {
    const first = makeSource("first-stale");
    first.silent.mockImplementation(async () => {
      first.setCurrent("first-fresh");
      return true;
    });
    // A remount for someone else: its own source holds an unrelated token it cannot replace.
    const second = makeSource("second-stale");

    const owner = recoverToken("first-stale", first.deps);
    const joiner = recoverToken("second-stale", second.deps);
    await vi.advanceTimersByTimeAsync(20_000);

    expect(await owner).toEqual({ ok: true, token: "first-fresh" });
    expect(await joiner).toEqual({ ok: false });
    expect(second.silent).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["a request", "a request", false, false],
    ["a request", "the proactive refresh", false, true],
    ["the proactive refresh", "a request", true, false],
    ["the proactive refresh", "the proactive refresh", true, true],
  ])(
    "a joiner refused the same token as a failed owner starts no second silent sign-in (owner: %s, joiner: %s)",
    async (_ownerName, _joinerName, ownerProactive, joinerProactive) => {
      // Two hook instances over one dead session: separate source callbacks, one token.
      const first = makeSource("token-dead");
      const second = makeSource("token-dead");
      first.silent.mockResolvedValue(false);
      second.silent.mockResolvedValue(false);

      const owner = recoverToken("token-dead", first.deps, { proactive: ownerProactive });
      const joiner = recoverToken("token-dead", second.deps, { proactive: joinerProactive });
      await vi.advanceTimersByTimeAsync(20_000);

      expect(await owner).toEqual({ ok: false });
      expect(await joiner).toEqual({ ok: false });
      expect(first.silent).toHaveBeenCalledTimes(1);
      expect(second.silent).not.toHaveBeenCalled();
    },
  );

  it("a joiner on another instance over the same session takes the new token from its own read", async () => {
    const first = makeSource("token-old");
    const second = makeSource("token-old");
    // One session: when the owner's silent sign-in rotates it, both instances see it.
    first.silent.mockImplementation(async () => {
      first.setCurrent("token-new");
      second.setCurrent("token-new");
      return true;
    });

    const owner = recoverToken("token-old", first.deps);
    const joiner = recoverToken("token-old", second.deps);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(await owner).toEqual({ ok: true, token: "token-new" });
    expect(await joiner).toEqual({ ok: true, token: "token-new" });
    expect(second.silent).not.toHaveBeenCalled();
  });

  it("a successor on a different source whose own read times out recovers through its own recovery", async () => {
    const first = makeSource("first-stale");
    first.silent.mockImplementation(async () => {
      first.setCurrent("first-fresh");
      return true;
    });
    // The first read of the second source never answers; later ones do.
    let reads = 0;
    const secondSilent = vi.fn(async () => true);
    const second: RecoveryDeps = {
      getAccessToken: async (rejected?: string) => {
        reads += 1;
        if (reads === 1) return new Promise<string>(() => {});
        return rejected === "second-stale" ? "second-fresh" : "second-stale";
      },
      trySilentSignIn: () => secondSilent() as Promise<boolean>,
    };

    const owner = recoverToken("first-stale", first.deps);
    const joiner = recoverToken("second-stale", second);
    await vi.advanceTimersByTimeAsync(10_000);

    expect(await owner).toEqual({ ok: true, token: "first-fresh" });
    expect(await joiner).toEqual({ ok: true, token: "second-fresh" });
    expect(first.silent).toHaveBeenCalledTimes(1);
    expect(secondSilent).not.toHaveBeenCalled();
  });

  it("a joiner on a different token source gets what its own source can supply", async () => {
    const first = makeSource("first-stale");
    first.silent.mockImplementation(async () => {
      first.setCurrent("first-fresh");
      return true;
    });
    const second = makeSource("second-stale", (rejected) =>
      rejected === "second-stale" ? "second-fresh" : undefined,
    );

    const owner = recoverToken("first-stale", first.deps);
    const joiner = recoverToken("second-stale", second.deps);
    await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS);

    expect(await owner).toEqual({ ok: true, token: "first-fresh" });
    expect(await joiner).toEqual({ ok: true, token: "second-fresh" });
  });
});
