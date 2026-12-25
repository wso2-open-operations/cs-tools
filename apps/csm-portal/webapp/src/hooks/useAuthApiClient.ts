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

import { useCallback } from "react";
import { useAsgardeo } from "@asgardeo/react";
import { apiConfig } from "@config/apiConfig";
import {
  ASGARDEO_UNAUTHENTICATED_CODE,
  AUTH_NOT_READY_ERROR_MESSAGE,
} from "@constants/apiConstants";
import { useLogger } from "@hooks/useLogger";
import { trySilentSignInOnce } from "@hooks/silentSignIn";
import {
  isInFailedRecoveryCooldown,
  isTokenKnownExpired,
  recoverToken,
  whenRecoverySettled,
} from "@hooks/tokenRecovery";
import { useTokenSource } from "@hooks/useTokenSource";
import { CORRELATION_ID_HEADER, newCorrelationId } from "@utils/correlationId";

// Shared across every caller's hook instance. Each useAuthApiClient() call
// creates its own authFetch closure, so this lives at module scope to ensure
// only ONE full sign-in redirect is triggered even when many concurrent calls
// fail authentication at once.
let signInInFlight = false;

// Only the Asgardeo "unauthenticated" code means the token was expired/missing
// when the call ran (e.g. the refresh token itself has expired, so the SDK's
// periodic background refresh can no longer mint a new access token). Anything
// else (network failures, real backend 5xx) must propagate untouched so
// existing error handling and error pages still work. Without this
// classification, a dead refresh token sends the SDK's periodic background
// refresh into an infinite loop of failing refresh-grant requests instead of
// bouncing the user to sign-in.
function isTokenExpiredError(error: unknown): boolean {
  return (
    error != null &&
    typeof error === "object" &&
    "code" in error &&
    (error as { code: string }).code === ASGARDEO_UNAUTHENTICATED_CODE
  );
}

/**
 * True when `getAccessToken()` failed because the Asgardeo SDK had not finished
 * initializing yet (code `SPA-AUTH_CLIENT-VM-NF01`, "The SDK must be
 * initialized first"). This is a transient race on first paint — the silent
 * refresh added in @asgardeo/react 0.25.5 can ask for a token a tick before the
 * SDK is ready — so callers should treat it as "auth not ready, retry", not a
 * hard error.
 */
function isSdkNotInitializedError(error: unknown): boolean {
  if (!(error instanceof Error)) return false;
  if ((error as { code?: string }).code === "SPA-AUTH_CLIENT-VM-NF01") {
    return true;
  }
  return /SDK (?:must be initialized|is not initialized)/i.test(
    `${error.name} ${error.message}`,
  );
}

// sessionStorage marker used to stop the recovery below from redirect-looping
// forever against an account whose 401 genuinely can't be fixed by
// re-authenticating (e.g. a valid token but a backend/upstream-data problem
// on that account). The window has to comfortably outlast one recovery's own
// worst-case duration (up to the 8s token-source poll budget in
// tokenRecovery.ts, run again in full after the redirect) plus the real round
// trip through the identity provider and this app's own full
// reinitialization: a real account with no fixable 401 was observed
// redirect-looping forever with a 10s window. 30s covers that worst case
// while still being far short of "minutes later," the case this guard must
// NOT misfire on (a legitimate, unrelated sign-in) - see
// `recentlyForcedSignIn`/`markForcedSignIn` below.
const FORCED_SIGN_IN_GUARD_KEY = "csm.auth.lastForcedSignInAt";
const FORCED_SIGN_IN_GUARD_WINDOW_MS = 30_000;

function recentlyForcedSignIn(): boolean {
  try {
    const raw = sessionStorage.getItem(FORCED_SIGN_IN_GUARD_KEY);
    if (!raw) return false;
    const lastForcedAt = Number(raw);
    return (
      Number.isFinite(lastForcedAt) &&
      Date.now() - lastForcedAt < FORCED_SIGN_IN_GUARD_WINDOW_MS
    );
  } catch {
    // sessionStorage can throw (private browsing, storage disabled) — fail
    // open so this never blocks a legitimate redirect.
    return false;
  }
}

function markForcedSignIn(): void {
  try {
    sessionStorage.setItem(FORCED_SIGN_IN_GUARD_KEY, String(Date.now()));
  } catch {
    // Best-effort only; if we can't record it, the guard simply can't help
    // this time — the redirect below still proceeds.
  }
}

// Per-call knobs for the returned fetch wrapper's own recovery behavior —
// distinct from `RequestInit`, which configures the actual HTTP request.
export interface AuthFetchOptions {
  /** Skip the full sign-in redirect this hook would otherwise attempt once
   * token recovery has failed, or the single retry after it has failed too,
   * with the call still failing, and surface the failure immediately instead. Use for a call
   * whose own failure needs a fast, decisive answer (e.g. "is this account
   * authorized to use this portal at all") rather than risk hanging forever
   * behind a redirect that assumes the browser is about to navigate away —
   * an assumption that doesn't hold when signIn() has nothing left to fix
   * and silently no-ops. Every other caller keeps the default redirect
   * behavior, which is what's wanted for an arbitrary in-app action failing
   * because the session has gone genuinely dead. */
  skipSignInRedirect?: boolean;
}

// One attempt's outcome, classified so the recovery below can treat "the token
// source threw because the token is expired/missing" and "the fetch resolved
// with a genuine server-side HTTP 401" identically: both are `recoverable`
// (one shared token recovery, then one retry, might fix them). Anything else
// - a successful response, a non-401 error response, or a thrown error that
// isn't a token-expiry - is NOT recoverable here and is returned/rethrown to
// the caller untouched.
type AttemptOutcome =
  | { recoverable: false; response: Response }
  | {
      recoverable: true;
      response?: Response;
      error?: unknown;
      /** The access token that was rejected (or known expired), when there is one. */
      rejectedToken?: string;
      /** Not sent: the request was refused locally because auth is known dead. */
      failFast?: boolean;
    };

interface AttemptResult {
  response: Response;
  token: string;
  /** False when the token was refused locally and nothing went on the wire. */
  sent: boolean;
  failFast?: boolean;
}

interface AttemptOptions {
  /** Use this access token instead of asking the token source (the retry after a recovery). */
  accessToken?: string;
  /** Skip the local expiry and cool-down checks: the single retry is always
   * sent, and so is a call that opted out of the sign-in redirect (the access
   * check), which only the backend may answer 401 to. */
  forceSend?: boolean;
}

// The signal that cancels this call, with fetch's own rules: an explicit
// `signal` in the options wins, and `null` there disables the Request's signal;
// only an omitted (undefined) option inherits the Request's.
function effectiveSignal(
  input: RequestInfo | URL,
  options: RequestInit | undefined,
): AbortSignal | undefined {
  if (options?.signal !== undefined) return options.signal ?? undefined;
  return input instanceof Request ? input.signal : undefined;
}

function abortReason(signal: AbortSignal): unknown {
  return signal.reason ?? new DOMException("The operation was aborted.", "AbortError");
}

// Waits for `promise`, but rejects this caller as soon as its signal aborts.
// The promise itself is left running, so a shared recovery is not cancelled
// for everyone else.
function raceAbort<T>(promise: Promise<T>, signal: AbortSignal | undefined): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) return Promise.reject(abortReason(signal));
  return new Promise<T>((resolve, reject) => {
    const onAbort = (): void => reject(abortReason(signal));
    signal.addEventListener("abort", onAbort, { once: true });
    promise.then(
      (value) => {
        signal.removeEventListener("abort", onAbort);
        resolve(value);
      },
      (error: unknown) => {
        signal.removeEventListener("abort", onAbort);
        reject(error);
      },
    );
  });
}

// Stands in for a response the server never got to give, so callers that
// parse an error body (BackendApiError) see the same shape as a real 401.
function localUnauthorizedResponse(): Response {
  return new Response(JSON.stringify({ message: "Access token is expired or rejected" }), {
    status: 401,
    headers: { "Content-Type": "application/json" },
  });
}

// Origin we are willing to attach the bearer token to. Computed once at module
// load so we don't accidentally send credentials anywhere else.
const trustedBackendOrigin = (() => {
  try {
    return new URL(apiConfig.backendUrl).origin;
  } catch {
    return "";
  }
})();

function resolveRequestUrl(input: RequestInfo | URL): URL {
  if (input instanceof Request) return new URL(input.url, window.location.origin);
  if (input instanceof URL) return input;
  return new URL(input.toString(), window.location.origin);
}

function buildRequestHeaders(
  input: RequestInfo | URL,
  options: RequestInit | undefined,
  token: string,
  idToken: string,
  correlationId: string,
): Headers {
  // When `input` is a Request, `init.headers` on the outer fetch call REPLACES
  // the request's headers wholesale — it does not merge. Seed the headers from
  // the Request and let any explicit option-level headers override.
  const headers =
    input instanceof Request ? new Headers(input.headers) : new Headers();
  if (options?.headers) {
    new Headers(options.headers).forEach((value, key) => {
      headers.set(key, value);
    });
  }

  headers.set("Authorization", `Bearer ${token}`);
  // The ID token travels alongside the access token (same convention as the
  // customer portal): the gateway validates the bearer, while the backend
  // reads the user's identity claims from `x-user-id-token`.
  headers.set("x-user-id-token", idToken);
  // Correlation ID for end-to-end tracing. The backend honours an inbound value
  // and only generates its own when absent, so a caller-supplied header (rare:
  // a retry that wants to reuse an ID) is preserved; otherwise we stamp a fresh
  // per-request UUID.
  if (!headers.has(CORRELATION_ID_HEADER)) {
    headers.set(CORRELATION_ID_HEADER, correlationId);
  }
  if (!headers.has("Accept")) {
    headers.set("Accept", "application/json");
  }

  // Inherit method/body from the Request when callers omit them in `options`.
  const method =
    options?.method?.toUpperCase() ||
    (input instanceof Request ? input.method.toUpperCase() : "GET");
  const body =
    options?.body ?? (input instanceof Request ? input.body : undefined);

  if (["POST", "PUT", "PATCH"].includes(method) && body) {
    const isNonJsonType =
      body instanceof FormData ||
      body instanceof Blob ||
      body instanceof ArrayBuffer ||
      (typeof URLSearchParams !== "undefined" && body instanceof URLSearchParams) ||
      (typeof ReadableStream !== "undefined" && body instanceof ReadableStream) ||
      ArrayBuffer.isView(body);

    if (!isNonJsonType && !headers.has("Content-Type")) {
      headers.set("Content-Type", "application/json");
    }
  }

  return headers;
}

// Fetch wrapper that attaches a fresh IdP access token as the bearer and the
// ID token as `x-user-id-token` (the customer portal's convention). The
// Choreo gateway validates the access token and forwards it upstream as
// `x-jwt-assertion`, which csm-portal-backend reads in its auth middleware;
// `x-user-id-token` passes through to the backend untouched.
// The tokens are only attached when the request origin matches the configured
// backend; calls to any other origin are refused so credentials can't be
// leaked to third-party hosts.
export function useAuthApiClient() {
  const { signIn, signInSilently } = useAsgardeo();
  const { getAccessToken, getIdToken } = useTokenSource();
  const logger = useLogger();

  // Redirect to a full sign-in, single-flighted so concurrent auth failures
  // don't fire multiple redirects. Returns a never-resolving promise so
  // callers don't fall through to an error page while the browser navigates
  // away.
  const redirectToSignIn = useCallback((): Promise<Response> => {
    if (!signInInFlight) {
      signInInFlight = true;
      void Promise.resolve(signIn()).finally(() => {
        signInInFlight = false;
      });
    }
    return new Promise<Response>(() => {});
  }, [signIn]);

  // Before giving up and bouncing the whole tab to a full sign-in redirect
  // (which discards any in-progress work - an open comment draft, an unsaved
  // dialog), try a silent, hidden-iframe re-authentication. If the user's
  // identity provider session (SSO cookie) is still alive, this mints a fresh
  // token without any visible navigation; only a genuinely dead session falls
  // through to `redirectToSignIn`. Single-flighted via the shared
  // `trySilentSignInOnce` so this, AuthGuard's route-mount check and the
  // proactive refresh never run two uncoordinated hidden-iframe attempts.
  const trySilentSignIn = useCallback((): Promise<boolean> => {
    return trySilentSignInOnce(signInSilently, (message) =>
      logger.debug("[auth] silent sign-in failed", message),
    );
  }, [signInSilently, logger]);

  const attemptFetch = useCallback(
    async (
      input: RequestInfo | URL,
      options: RequestInit | undefined,
      attemptOptions: AttemptOptions = {},
    ): Promise<AttemptResult> => {
      const url = resolveRequestUrl(input);
      if (!trustedBackendOrigin || url.origin !== trustedBackendOrigin) {
        throw new Error(
          `Refusing to send access token to untrusted origin ${url.origin}`,
        );
      }

      let token: string | undefined;
      let idToken: string | undefined;
      try {
        [token, idToken] = await Promise.all([
          attemptOptions.accessToken ?? getAccessToken(),
          getIdToken(),
        ]);
      } catch (error) {
        // Normalise the SDK-not-initialized race into the shared "auth not
        // ready" signal so callers warn-and-retry instead of surfacing a raw
        // SDK exception as a hard error.
        if (isSdkNotInitializedError(error)) {
          throw new Error(AUTH_NOT_READY_ERROR_MESSAGE);
        }
        throw error;
      }
      if (!token) {
        throw new Error("Unable to retrieve access token");
      }
      if (!idToken) {
        throw new Error("Unable to retrieve ID token");
      }

      // Auth is known dead for this token: a recovery just failed, or the
      // token's own expiry has passed. Don't spend a request the server will
      // refuse; the caller goes to recovery (or its terminal handling).
      if (!attemptOptions.forceSend) {
        if (isInFailedRecoveryCooldown(token)) {
          return { response: localUnauthorizedResponse(), token, sent: false, failFast: true };
        }
        if (isTokenKnownExpired(token)) {
          return { response: localUnauthorizedResponse(), token, sent: false };
        }
      }

      // One correlation ID per physical request (React Query retries each get a
      // distinct one, matching the backend's per-request unit). A caller that
      // pre-set the header keeps its value; we log whichever ID actually ships.
      const headers = buildRequestHeaders(
        input,
        options,
        token,
        idToken,
        newCorrelationId(),
      );
      const correlationId = headers.get(CORRELATION_ID_HEADER) ?? "";
      const method = (
        options?.method ??
        (input instanceof Request ? input.method : "GET")
      ).toUpperCase();

      // Centralised FE access log, mirroring the backend's request-logging
      // middleware: every backend call is logged once here with the same
      // correlation ID that backend + entity-service stamp on their log lines.
      try {
        // The same `input` can be sent twice (first attempt, then the single
        // retry after a recovery). A `Request`'s body is a single-read
        // stream, so passing the original `input` straight to `fetch()` would
        // consume it on the first attempt and throw "body used already" on
        // the retry. Clone a fresh copy for the actual network call every
        // time instead, leaving `input` itself untouched (and re-clonable)
        // for the next attempt.
        const requestToSend = input instanceof Request ? input.clone() : input;
        const response = await fetch(requestToSend, { ...options, headers });
        const line = `[api] ${method} ${url.pathname} -> ${response.status} correlationID=${correlationId}`;
        if (response.ok) {
          logger.debug(line);
        } else {
          logger.error(line);
        }
        return { response, token, sent: true };
      } catch (error) {
        logger.error(
          `[api] ${method} ${url.pathname} -> network error correlationID=${correlationId}`,
          error,
        );
        throw error;
      }
    },
    [getAccessToken, getIdToken, logger],
  );

  const runAttempt = useCallback(
    async (
      input: RequestInfo | URL,
      options: RequestInit | undefined,
      attemptOptions?: AttemptOptions,
    ): Promise<AttemptOutcome> => {
      try {
        const result = await attemptFetch(input, options, attemptOptions);
        if (result.response.status === 401) {
          return {
            recoverable: true,
            response: result.response,
            rejectedToken: result.token,
            failFast: result.failFast,
          };
        }
        return { recoverable: false, response: result.response };
      } catch (error) {
        if (isTokenExpiredError(error)) {
          return { recoverable: true, error };
        }
        // Non-auth thrown error (network, auth-not-ready, etc.) must surface
        // to existing error handling untouched.
        throw error;
      }
    },
    [attemptFetch],
  );

  return useCallback(
    async (
      input: RequestInfo | URL,
      options?: RequestInit,
      authFetchOptions?: AuthFetchOptions,
    ): Promise<Response> => {
      // The end of the line for a call whose auth could not be fixed: hand the
      // failure back, or redirect to a full sign-in.
      const terminal = (
        last: Extract<AttemptOutcome, { recoverable: true }>,
      ): Promise<Response> => {
        // A caller that opted out of the sign-in redirect gets the failure
        // immediately: the redirect assumes the browser is about to navigate
        // away (that's why it never resolves - see redirectToSignIn's own
        // comment), but that assumption doesn't hold when signIn() has nothing
        // left to do (e.g. the identity provider session is already fully
        // valid, just short of whatever this specific call needs) - it can
        // silently no-op, and the caller would then hang forever waiting on a
        // navigation that never comes. /users/me's own "not authorized"
        // detection opts out for exactly this reason - see AuthGuard.tsx's
        // AuthorizedAppShell.
        if (authFetchOptions?.skipSignInRedirect) {
          if (last.response) return Promise.resolve(last.response);
          return Promise.reject(last.error);
        }

        // Otherwise, guard against redirect-looping forever against an
        // account whose 401 isn't actually fixable by re-authenticating (a
        // valid token, but e.g. a backend/upstream-data problem on that
        // account): if we already forced a sign-in very recently and landed
        // right back on the same failure, let it surface as a normal failure
        // instead of redirecting again.
        if (recentlyForcedSignIn()) {
          if (last.response) return Promise.resolve(last.response);
          return Promise.reject(last.error);
        }
        markForcedSignIn();

        // Recovery failed, or it succeeded but the same 401 persists.
        // Redirect for a full sign-in instead of letting the SDK's periodic
        // refresh (or this caller) keep retrying forever.
        return redirectToSignIn();
      };

      const signal = effectiveSignal(input, options);
      if (signal?.aborted) throw abortReason(signal);
      // The access check (`skipSignInRedirect`) is never answered locally:
      // its 401 decides whether the person has portal access at all, so only
      // the backend may say so.
      const attemptBase: AttemptOptions = authFetchOptions?.skipSignInRedirect
        ? { forceSend: true }
        : {};

      // A recovery already running means every token in hand is suspect: wait
      // for it instead of sending with a token about to be replaced. An abort
      // ends this caller's wait only.
      await raceAbort(whenRecoverySettled(), signal);

      // First attempt. Only a recoverable outcome (thrown token-expiry, or a
      // resolved genuine HTTP 401, or a token known to be dead) continues
      // below; a success, a non-401 error response, or a non-auth thrown error
      // return/throw here.
      const first = await runAttempt(input, options, attemptBase);
      if (!first.recoverable) return first.response;

      // Auth was already declared dead moments ago: no recovery, no network.
      if (first.failFast) return terminal(first);

      // One recovery is shared by every request that failed on this token;
      // the first caller starts it, the rest await the same promise. It talks
      // to the token source only, never the backend.
      const recovery = await raceAbort(
        recoverToken(first.rejectedToken, {
          getAccessToken,
          trySilentSignIn,
          log: (message) => logger.debug(`[auth] ${message}`),
        }),
        signal,
      );
      if (!recovery.ok) return terminal(first);
      if (signal?.aborted) throw abortReason(signal);

      // Exactly one retry with the recovered token. A second recoverable
      // failure goes straight to the terminal handling: recovering again for
      // the same request would just rebuild the burst.
      const retry = await runAttempt(input, options, {
        accessToken: recovery.token,
        forceSend: true,
      });
      if (!retry.recoverable) return retry.response;
      return terminal(retry);
    },
    [runAttempt, getAccessToken, trySilentSignIn, redirectToSignIn, logger],
  );
}
