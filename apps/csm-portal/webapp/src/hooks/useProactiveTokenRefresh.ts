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

import { useEffect, useRef } from "react";
import { useAsgardeo } from "@asgardeo/react";
import { useLogger } from "@hooks/useLogger";
import { trySilentSignInOnce } from "@hooks/silentSignIn";
import {
  getTokenExpiryMs,
  isLocalClockUntrusted,
  recoverToken,
  whenRecoverySettled,
  type RecoveryDeps,
} from "@hooks/tokenRecovery";
import { useTokenSource } from "@hooks/useTokenSource";
import { useIsIdle } from "@providers/IdleStateContext";

// A token this close to its `exp` gets the light refresh.
const REFRESH_MARGIN_MS = 60_000;
// Never schedule sooner than this, so a very short-lived token cannot make the
// timer spin.
const MIN_TIMER_DELAY_MS = 5_000;
// The check after `exp` runs this long after it, so the expiry is certain.
const AFTER_EXPIRY_DELAY_MS = 1_000;
// Largest delay setTimeout honours (about 24.8 days).
const MAX_TIMER_DELAY_MS = 2_147_483_647;
// A wake-up that finds the same token still due, right after an attempt that
// did not replace it, does not try again for this long.
const RETRY_AFTER_FAILED_REFRESH_MS = 15_000;
// How many times one check starts over because the token source was replaced
// under a read. A source that keeps changing cannot hold a check in a loop:
// once these are spent the check carries on with the source that read its token.
const MAX_SOURCE_RESTARTS = 2;

// A token, and the token source that answered the read.
interface TokenRead {
  token: string | undefined;
  source: RecoveryDeps | null;
}

/**
 * Keeps the access token fresh while the user is signed in, so a tab that
 * slept or lost its network does not wake up holding a dead token and send a
 * burst of requests that are all refused.
 *
 * Two tiers, because silent sign-in loads the whole app in a hidden iframe and
 * must not run while a token still works (back-to-back attempts have left an
 * in-flight mutation stuck):
 * - LIGHT: the token is inside the refresh margin but not expired. Wait for
 *   any recovery in flight, then read the token source once with no argument,
 *   which lets the SDK or host renew on its own and otherwise does nothing.
 *   No rejected-token hint is passed, since nothing has refused the token.
 *   Never silent sign-in, and never the shared recovery promise, so a request
 *   that overlaps it is not told a recovery failed.
 * - FULL: the token's exact `exp` has already passed. This runs the shared
 *   single-flight recovery, the same one any request would start for that
 *   token anyway; it only moves it ahead of the wake-up fan-out.
 *
 * Checks run from a timer set for the margin (and, inside the margin, for just
 * after `exp`) and on a tab becoming visible, the window gaining focus and the
 * network coming back. Timers in background tabs are throttled, so the
 * wake-up check is what matters after a long sleep. Every check re-reads the
 * token. No new check is scheduled or started while signed out, while the
 * session-warning prompt says the tab is abandoned, after unmount, or once the
 * device clock proved wrong. A recovery that is already running is not
 * cancelled by that: it runs to completion, because aborting it would also cut
 * off requests that joined it, and the idle warning does not end the session.
 *
 * Only `exp` is read from the token; this is token lifecycle, not authorization.
 */
export function useProactiveTokenRefresh(): void {
  const { isSignedIn, signInSilently } = useAsgardeo();
  const { getAccessToken } = useTokenSource();
  const isIdle = useIsIdle();
  const logger = useLogger();

  // The provider recreates some of these on every render; reading them through
  // a ref keeps the effect below from tearing down its timer and listeners.
  const depsRef = useRef<RecoveryDeps | null>(null);
  useEffect(() => {
    depsRef.current = {
      getAccessToken,
      trySilentSignIn: () =>
        trySilentSignInOnce(signInSilently, (message) =>
          logger.debug("[auth] silent sign-in failed", message),
        ),
      log: (message) => logger.debug(`[auth] ${message}`),
    };
  }, [getAccessToken, signInSilently, logger]);

  const active = isSignedIn && !isIdle;
  useEffect(() => {
    if (!active) return;

    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // The last token each tier acted on, and when, so a token that does not
    // change is not retried in a tight loop by timers or repeated wake-ups.
    const last = {
      light: { token: undefined as string | undefined, at: 0 },
      full: { token: undefined as string | undefined, at: 0 },
    };

    const throttled = (tier: "light" | "full", token: string | undefined): boolean => {
      const entry = last[tier];
      if (token === entry.token && Date.now() - entry.at < RETRY_AFTER_FAILED_REFRESH_MS) {
        return true;
      }
      entry.token = token;
      entry.at = Date.now();
      return false;
    };

    // One read of the token, with the token source that answered it. The source
    // is taken before the read starts: a re-render can replace `depsRef.current`
    // while the read is pending, and the token then still belongs to the source
    // that was asked, not to the new one.
    const readToken = async (): Promise<TokenRead> => {
      const source = depsRef.current;
      try {
        return { token: (await source?.getAccessToken()) || undefined, source };
      } catch {
        return { token: undefined, source };
      }
    };

    // True when the token source was replaced while `read` was pending. The
    // source is its `getAccessToken` callback, the identity the shared recovery
    // also uses for ownership. The dependencies object around it is rebuilt on
    // every provider render, so comparing that would call a re-render a new source.
    const replacedDuring = (read: TokenRead): boolean =>
      depsRef.current?.getAccessToken !== read.source?.getAccessToken;

    // Sets the next check, from the token as it is now. An expired token gets
    // no timer: it is either replaced (and then re-armed) or left to the
    // wake-up events and to the requests themselves.
    const arm = (token: string | undefined): void => {
      if (timer !== undefined) clearTimeout(timer);
      timer = undefined;
      const expiryMs = getTokenExpiryMs(token);
      if (expiryMs === undefined || isLocalClockUntrusted()) return;
      const remaining = expiryMs - Date.now();
      if (remaining <= 0) return;
      // Healthy: check when the margin starts. Inside the margin: one check
      // just after `exp`, so the full tier runs if the light read did not
      // rotate the token.
      const delay =
        remaining > REFRESH_MARGIN_MS
          ? Math.max(remaining - REFRESH_MARGIN_MS, MIN_TIMER_DELAY_MS)
          : Math.max(remaining, 0) + AFTER_EXPIRY_DELAY_MS;
      timer = setTimeout(() => {
        timer = undefined;
        void check();
      }, Math.min(delay, MAX_TIMER_DELAY_MS));
    };

    // Runs from the timer, the wake-up events and mount. Always re-reads the
    // token and always re-arms afterwards. When the token source is replaced
    // under a read, the token in hand belongs to the previous source, so the
    // check starts over from the current one instead (at most `restartsLeft`
    // times) and that run re-arms. A token is only ever recovered with the
    // dependencies of the source that read it.
    const check = async (restartsLeft: number = MAX_SOURCE_RESTARTS): Promise<void> => {
      const first = await readToken();
      if (cancelled || isLocalClockUntrusted()) return;
      if (restartsLeft > 0 && replacedDuring(first)) {
        void check(restartsLeft - 1);
        return;
      }
      let token = first.token;
      const expiryMs = getTokenExpiryMs(token);
      if (expiryMs === undefined) return;

      const deps = first.source;
      // The exact `exp`: a token that still works must never reach silent
      // sign-in.
      if (deps && expiryMs <= Date.now()) {
        if (!throttled("full", token)) {
          await recoverToken(token, deps, { proactive: true });
        }
      } else if (deps && expiryMs - Date.now() <= REFRESH_MARGIN_MS) {
        if (!throttled("light", token)) {
          await whenRecoverySettled();
          try {
            // A plain read: the light tier has no refusal evidence, so it must
            // not oblige a host to drop the token. This only lets the SDK or
            // host renew on its own.
            await deps.getAccessToken();
          } catch {
            // The next request recovers if the token really is dead.
          }
        }
      }
      if (cancelled) return;
      const second = await readToken();
      if (cancelled) return;
      if (restartsLeft > 0 && replacedDuring(second)) {
        void check(restartsLeft - 1);
        return;
      }
      token = second.token;
      // A light read can outlast `exp`. Give the full tier its chance once
      // here, since the timer for it would otherwise never be set. The token
      // source may have changed during the awaits above, so this uses the one
      // that read this token, not the one from before the light read.
      const depsNow = second.source;
      const expiryNow = getTokenExpiryMs(token);
      if (
        depsNow &&
        expiryNow !== undefined &&
        expiryNow <= Date.now() &&
        !isLocalClockUntrusted() &&
        !throttled("full", token)
      ) {
        await recoverToken(token, depsNow, { proactive: true });
        if (cancelled) return;
        // Only for the timer: the next check reads its own token.
        token = (await readToken()).token;
        if (cancelled) return;
      }
      arm(token);
    };

    const onVisibilityChange = (): void => {
      if (document.visibilityState === "visible") void check();
    };
    const onWake = (): void => {
      void check();
    };

    document.addEventListener("visibilitychange", onVisibilityChange);
    window.addEventListener("focus", onWake);
    window.addEventListener("online", onWake);
    void check();

    return () => {
      cancelled = true;
      if (timer !== undefined) clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisibilityChange);
      window.removeEventListener("focus", onWake);
      window.removeEventListener("online", onWake);
    };
  }, [active]);
}
