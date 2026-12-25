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

// Module-scope token recovery shared by every API caller (and the proactive
// refresh). Many requests tend to notice the same dead token at once; without
// coordination each one retried and polled the backend on its own, turning one
// expired token into a burst of rejected calls. Here the first caller starts a
// single recovery that only talks to the token source, every other caller
// awaits that same promise, and requests retry once afterwards.

// How long (and how often) to poll the token source after kicking off silent
// sign-in, instead of trusting only its own return value. That promise can take
// upward of 10 seconds to settle and can resolve false even though the token
// was refreshed seconds earlier, so the token source is the real signal.
// 700ms/8s matches the observed timing: a genuine refresh becomes readable
// within a few seconds, while a truly dead session exhausts the budget.
const SILENT_RECOVERY_POLL_INTERVAL_MS = 700;
const SILENT_RECOVERY_POLL_BUDGET_MS = 8_000;

// The direct token-source read at the start of a recovery (and a joiner's own
// read) gets this long; every later read is bounded by what is left of the
// poll budget. A source that never answers must not hold `inFlight`, because
// every new request waits on it.
const DIRECT_READ_TIMEOUT_MS = 3_000;

// After a failed recovery the session is presumed dead. New requests holding
// the same rejected token fail fast (no network) for this long, the same order
// as the forced sign-in loop guard, so a redirect that is pending or
// suppressed does not leave the page firing calls the server will refuse.
const FAILED_RECOVERY_COOLDOWN_MS = 15_000;

export interface RecoveryDeps {
  /** The token source. `rejectedToken` lets a host drop it and exchange again. */
  getAccessToken: (rejectedToken?: string) => Promise<string>;
  /** Shared, single-flighted silent sign-in; resolves false on failure. */
  trySilentSignIn: () => Promise<boolean>;
  /** Optional diagnostics sink. Never receives token values. */
  log?: (message: string) => void;
}

export type RecoveryResult = { ok: true; token: string } | { ok: false };

export interface RecoveryOptions {
  /** Internal: this call already followed a joined recovery with one of its own. */
  joinedOnce?: boolean;
  /** A refresh nobody asked for yet (timer, tab wake-up). A failure is not a
   * verdict on the session, so it does not start the fail-fast cool-down. */
  proactive?: boolean;
}

interface InFlightRecovery {
  promise: Promise<RecoveryResult>;
  /** The token source the recovery reads from, to tell joiners from other mounts. */
  owner: RecoveryDeps["getAccessToken"];
  /** The token the recovery is replacing. A joiner refused the same token is on the same session. */
  rejectedToken: string | undefined;
}
let inFlight: InFlightRecovery | null = null;
// Set when a recovery produced a token that the local clock already calls
// expired: the device clock is off by more than a token lifetime, so local
// expiry checks would flag every token and trigger a recovery per request.
// While set, expiry is left to the server's real 401s.
let localClockUntrusted = false;
let cooldownUntil = 0;
let cooldownToken: string | undefined;

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/**
 * The `exp` of a JWT in milliseconds since the epoch, or `undefined` when the
 * token is not a three-part JWT with a numeric `exp` (opaque tokens, anything
 * unparseable). Reads nothing but `exp`.
 */
export function getTokenExpiryMs(token: string | undefined): number | undefined {
  if (!token) return undefined;
  const parts = token.split(".");
  if (parts.length !== 3) return undefined;
  try {
    const base64 = parts[1].replace(/-/g, "+").replace(/_/g, "/");
    const padded = base64 + "=".repeat((4 - (base64.length % 4)) % 4);
    const payload: unknown = JSON.parse(atob(padded));
    if (payload === null || typeof payload !== "object") return undefined;
    const exp = (payload as { exp?: unknown }).exp;
    return typeof exp === "number" && Number.isFinite(exp) ? exp * 1000 : undefined;
  } catch {
    return undefined;
  }
}

function isPastExpiryByLocalClock(token: string | undefined): boolean {
  const expiryMs = getTokenExpiryMs(token);
  return expiryMs !== undefined && expiryMs <= Date.now();
}

/**
 * True only when the token carries a readable `exp` that has passed and the
 * local clock has not been shown to be wrong. Exact, with no margin: a token is
 * only called expired, and named as rejected without a backend answer, once its
 * own `exp` is behind us. Anything closer is sent, and a real 401 drives recovery.
 */
export function isTokenKnownExpired(token: string | undefined): boolean {
  return !localClockUntrusted && isPastExpiryByLocalClock(token);
}

/** True once a recovery showed the local clock cannot be used to judge expiry. */
export function isLocalClockUntrusted(): boolean {
  return localClockUntrusted;
}

/** Resolves once any recovery in flight has settled; immediately when none is. */
export async function whenRecoverySettled(): Promise<void> {
  // A recovery's reads are all bounded, so this always ends.
  if (inFlight) await inFlight.promise.catch(() => undefined);
}

/**
 * True while a failed recovery's cool-down is running and `token` is still the
 * token that recovery could not replace. Any different token clears it.
 */
export function isInFailedRecoveryCooldown(token: string | undefined): boolean {
  if (Date.now() >= cooldownUntil) return false;
  if (token !== cooldownToken) {
    clearCooldown();
    return false;
  }
  return true;
}

function clearCooldown(): void {
  cooldownUntil = 0;
  cooldownToken = undefined;
}

// Resolves with `undefined` when the promise does not settle within `ms`.
function withTimeout<T>(promise: Promise<T>, ms: number): Promise<T | undefined> {
  return new Promise<T | undefined>((resolve) => {
    const timer = setTimeout(() => resolve(undefined), Math.max(ms, 1));
    promise.then(
      (value) => {
        clearTimeout(timer);
        resolve(value);
      },
      () => {
        clearTimeout(timer);
        resolve(undefined);
      },
    );
  });
}

// One bounded read of the caller's own token source.
async function readToken(
  deps: RecoveryDeps,
  rejectedToken: string | undefined,
  boundMs: number,
): Promise<string | undefined> {
  let pending: Promise<string>;
  try {
    pending = Promise.resolve(deps.getAccessToken(rejectedToken));
  } catch {
    return undefined;
  }
  return (await withTimeout(pending, boundMs)) || undefined;
}

async function runRecovery(
  rejectedToken: string | undefined,
  deps: RecoveryDeps,
): Promise<RecoveryResult> {
  // First ask the token source again, naming the rejected token: in a host
  // that alone re-exchanges, and the SDK may already have renewed by itself.
  const direct = await readToken(deps, rejectedToken, DIRECT_READ_TIMEOUT_MS);
  if (direct && direct !== rejectedToken) return { ok: true, token: direct };

  let silentSettled = false;
  const silent = deps
    .trySilentSignIn()
    .catch(() => false)
    .then((ok) => {
      silentSettled = true;
      return ok;
    });

  const deadline = Date.now() + SILENT_RECOVERY_POLL_BUDGET_MS;
  while (Date.now() < deadline) {
    // Wake early when silent sign-in settles; otherwise poll on the interval.
    // Once it has settled it must not be raced again, or the loop would spin.
    const wasSettled = silentSettled;
    await (wasSettled
      ? sleep(SILENT_RECOVERY_POLL_INTERVAL_MS)
      : Promise.race([sleep(SILENT_RECOVERY_POLL_INTERVAL_MS), silent]));
    const settledBeforeRead = silentSettled;
    const token = await readToken(deps, undefined, deadline - Date.now());
    if (token && token !== rejectedToken) return { ok: true, token };
    // Silent sign-in definitively failed and the token source still yields the
    // rejected token (or nothing): the session is dead.
    if (settledBeforeRead && !(await silent)) break;
  }
  deps.log?.("token recovery failed");
  return { ok: false };
}

// What a caller that joined someone else's recovery may use. The shared result
// was minted for the owner's token source, so it is only handed over when it
// is not the token this caller was just refused and the caller reads from the
// same source. Otherwise the caller asks its own source once, locally.
async function settleForJoiner(
  shared: RecoveryResult,
  flight: InFlightRecovery,
  rejectedToken: string | undefined,
  deps: RecoveryDeps,
  options: RecoveryOptions,
): Promise<RecoveryResult> {
  const own = await readToken(deps, rejectedToken, DIRECT_READ_TIMEOUT_MS);
  if (own && own !== rejectedToken) return { ok: true, token: own };
  // `getAccessToken` is the identity: it is rebuilt when the host or the
  // sign-in session changes (a remount for another person), which is exactly
  // when the shared result must not be reused. It is also per hook instance,
  // so a joiner from another component usually skips this fallback and relies
  // on its own read above.
  if (
    shared.ok &&
    shared.token !== rejectedToken &&
    flight.owner === deps.getAccessToken
  ) {
    return shared;
  }
  // The recovery belonged to a different token source and was for a different
  // token (a remount for another person), so its outcome says nothing about this
  // caller's session. Run one of its own, once; silent sign-in is still the
  // shared single-flight helper, so it cannot overlap another hidden frame.
  // Best effort: if yet another recovery holds the slot by then, this joins it
  // and the caller goes terminal like any joiner that finds nothing of its own.
  //
  // A caller refused the same token as the owner is on the same session, even
  // through another callback (two components, or the proactive refresh next to
  // the API client). The owner's outcome already answers it, and a second
  // recovery would be a back-to-back silent sign-in for a token just given up
  // on, so that caller goes terminal. So does a same-source caller that is
  // still stuck on its rejected token: genuinely stuck.
  if (
    flight.owner !== deps.getAccessToken &&
    flight.rejectedToken !== rejectedToken &&
    !options.joinedOnce
  ) {
    return recoverToken(rejectedToken, deps, { ...options, joinedOnce: true });
  }
  return { ok: false };
}

/**
 * Obtains a replacement for `rejectedToken` without calling the backend. All
 * concurrent callers share one attempt. A caller whose rejected token was
 * already replaced by an earlier recovery is answered by the attempt's first
 * step, a direct token-source read, with no silent sign-in; nothing is cached
 * between attempts, so a stale answer can never be handed out later.
 */
export function recoverToken(
  rejectedToken: string | undefined,
  deps: RecoveryDeps,
  options: RecoveryOptions = {},
): Promise<RecoveryResult> {
  if (inFlight) {
    const flight = inFlight;
    return flight.promise.then((shared) =>
      settleForJoiner(shared, flight, rejectedToken, deps, options),
    );
  }
  if (!options.proactive) {
    if (isInFailedRecoveryCooldown(rejectedToken)) {
      return Promise.resolve({ ok: false });
    }
  }

  const attempt = runRecovery(rejectedToken, deps)
    .then((result) => {
      if (result.ok) {
        // A fresh token that already looks expired means the clock is wrong.
        if (isPastExpiryByLocalClock(result.token)) localClockUntrusted = true;
        clearCooldown();
      } else if (!options.proactive) {
        cooldownUntil = Date.now() + FAILED_RECOVERY_COOLDOWN_MS;
        cooldownToken = rejectedToken;
      }
      return result;
    })
    .finally(() => {
      if (inFlight?.promise === attempt) inFlight = null;
    });
  inFlight = { promise: attempt, owner: deps.getAccessToken, rejectedToken };
  return attempt;
}

/** Test-only: drops all module-scope recovery state. */
export function __resetTokenRecoveryForTests(): void {
  inFlight = null;
  localClockUntrusted = false;
  clearCooldown();
}
