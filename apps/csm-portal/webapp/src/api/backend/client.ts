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

import { useCallback, useMemo } from "react";
import { useAuthApiClient } from "@hooks/useAuthApiClient";
import type { BeErrorPayload } from "@api/backend/types";
import { CORRELATION_ID_HEADER, newCorrelationId, getResponseReferenceId } from "@utils/correlationId";

export function backendBaseUrl(): string {
  const baseUrl = window.config?.CSM_PORTAL_BACKEND_BASE_URL;
  if (!baseUrl) {
    throw new Error("CSM_PORTAL_BACKEND_BASE_URL is not configured");
  }
  return baseUrl;
}

const RESERVED_HEADERS = new Set(["content-type", CORRELATION_ID_HEADER.toLowerCase()]);

/** Caller-supplied headers minus the ones the client owns (matched
 * case-insensitively), so a caller can never override them. */
function safeExtraHeaders(headers: Record<string, string> | undefined): Record<string, string> {
  return Object.fromEntries(
    Object.entries(headers ?? {}).filter(([name]) => !RESERVED_HEADERS.has(name.toLowerCase())),
  );
}

export class BackendApiError extends Error {
  status: number;
  payload?: BeErrorPayload;
  /**
   * Correlation ID for this failed request, read back from the response's
   * `X-CSM-Correlation-ID` header (the backend echoes the ID it logged against).
   * Surface it to users as a support "Reference ID". `undefined` when the
   * gateway does not expose the header on cross-origin responses (it must be
   * listed in `Access-Control-Expose-Headers`); the FE access log still records
   * the ID regardless.
   */
  correlationId?: string;
  constructor(
    status: number,
    message: string,
    payload?: BeErrorPayload,
    correlationId?: string,
  ) {
    super(message);
    this.name = "BackendApiError";
    this.status = status;
    this.payload = payload;
    this.correlationId = correlationId;
  }
}

async function readError(
  response: Response,
  sentCorrelationId?: string,
): Promise<BackendApiError> {
  let payload: BeErrorPayload | undefined;
  try {
    payload = (await response.json()) as BeErrorPayload;
  } catch {
    /* body not JSON */
  }
  const msg =
    payload?.message ??
    response.statusText ??
    `Request failed with status ${response.status}`;
  // Prefer the backend-echoed ID, then the Cloudflare ray ID (the response did
  // not come from the backend), then the ID the frontend sent, so the user
  // always has a traceable reference.
  const correlationId = getResponseReferenceId(response, sentCorrelationId);
  return new BackendApiError(response.status, msg, payload, correlationId);
}

/**
 * Shape of the backend client returned by {@link useBackendApi}. One thin wrapper per
 * HTTP verb that pairs the configured backend base URL with the auth-aware
 * fetch and JSON (de)serialization. 404s on GET resolve to `null` so the
 * common "not found" case can be handled without exceptions.
 */
/** Per-call options accepted by {@link BackendApi.post} on top of its
 * `path`/`body` — currently just an optional `AbortSignal`, forwarded
 * straight through to the underlying `fetch`. Its own object type (rather
 * than a bare `AbortSignal` parameter) so a future addition here doesn't
 * need every existing call site to learn a new positional argument. */
export interface BackendApiPostOptions {
  signal?: AbortSignal;
  /** Extra request headers (e.g. `Idempotency-Key`); the content-type and
   * correlation-id headers set by the client always win. */
  headers?: Record<string, string>;
}

export interface BackendApi {
  get<T>(path: string): Promise<T | null>;
  post<TRequest, TResponse>(
    path: string,
    body: TRequest,
    options?: BackendApiPostOptions,
  ): Promise<TResponse>;
  patch<TRequest, TResponse>(path: string, body: TRequest): Promise<TResponse>;
  delete(path: string, body?: unknown): Promise<void>;
  /**
   * Authenticated PUT. Added for the /customer-health/* endpoints
   * (risk close, action-item status/update) — the only current callers of
   * a full-replace verb in this app; every other mutation here uses PATCH
   * or POST.
   */
  put<TRequest, TResponse>(path: string, body: TRequest): Promise<TResponse>;
  postEmpty<TResponse>(path: string, options?: BackendApiPostOptions): Promise<TResponse>;
  /** Authenticated DELETE. Returns the parsed JSON body (`null` on 204). */
  del<TResponse>(path: string): Promise<TResponse | null>;
  /**
   * Authenticated binary GET. Used for endpoints that stream raw file content
   * (e.g. attachment download) rather than JSON. Unlike {@link BackendApi.get},
   * a 404 throws like any other error — there is no "null" body for a binary.
   */
  getBlob(path: string): Promise<Blob>;
  /**
   * Authenticated PUT of raw bytes (an upload chunk). Resolves when the server
   * answers 2xx; any other status throws a {@link BackendApiError}.
   */
  putBinary(path: string, body: Blob, options?: BackendApiPostOptions): Promise<void>;
  /**
   * Authenticated GET that returns the response itself, so a large body can be
   * read as a stream and a `Range` header sent. A non-2xx answer throws a
   * {@link BackendApiError}.
   */
  getResponse(
    path: string,
    options?: { headers?: Record<string, string>; signal?: AbortSignal },
  ): Promise<Response>;
}

/**
 * Returns a backend API client bound to the current auth session. Use inside a
 * hook's `queryFn` / `mutationFn`. Errors are thrown as {@link BackendApiError}
 * carrying the HTTP status and optional error payload.
 */
export function useBackendApi(): BackendApi {
  const authFetch = useAuthApiClient();

  const buildUrl = useCallback((path: string): string => {
    if (path.startsWith("http")) return path;
    const base = backendBaseUrl();
    const sep = path.startsWith("/") ? "" : "/";
    return `${base}${sep}${path}`;
  }, []);

  return useMemo<BackendApi>(
    () => ({
      async get<T>(path: string): Promise<T | null> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "GET",
          headers: { [CORRELATION_ID_HEADER]: correlationId },
        });
        if (response.status === 404) return null;
        if (!response.ok) throw await readError(response, correlationId);
        if (response.status === 204) return null;
        return (await response.json()) as T;
      },
      async post<TRequest, TResponse>(
        path: string,
        body: TRequest,
        options?: BackendApiPostOptions,
      ): Promise<TResponse> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "POST",
          headers: {
            ...safeExtraHeaders(options?.headers),
            "Content-Type": "application/json",
            [CORRELATION_ID_HEADER]: correlationId,
          },
          body: JSON.stringify(body),
          signal: options?.signal,
        });
        if (!response.ok) throw await readError(response, correlationId);
        // A POST that only records a fact (e.g. assigning a team lead)
        // answers 204 with no body, which response.json() would throw on --
        // same fix as put's own 204 handling just below.
        if (response.status === 204) return null as TResponse;
        return (await response.json()) as TResponse;
      },
      async patch<TRequest, TResponse>(
        path: string,
        body: TRequest,
      ): Promise<TResponse> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "PATCH",
          headers: {
            "Content-Type": "application/json",
            [CORRELATION_ID_HEADER]: correlationId,
          },
          body: JSON.stringify(body),
        });
        if (!response.ok) throw await readError(response, correlationId);
        // A PATCH that only records a change (stopping or restarting auditing
        // for a table) answers 204 with no body, which response.json() would
        // throw on after the change had already been made.
        if (response.status === 204) return null as TResponse;
        return (await response.json()) as TResponse;
      },
      async delete(path: string, body?: unknown): Promise<void> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "DELETE",
          headers: {
            ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
            [CORRELATION_ID_HEADER]: correlationId,
          },
          ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
        });
        if (response.status < 200 || response.status >= 300) throw await readError(response, correlationId);
      },
      async put<TRequest, TResponse>(
        path: string,
        body: TRequest,
      ): Promise<TResponse> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "PUT",
          headers: {
            "Content-Type": "application/json",
            [CORRELATION_ID_HEADER]: correlationId,
          },
          body: JSON.stringify(body),
        });
        if (!response.ok) throw await readError(response, correlationId);
        // A PUT that only records a fact (a rota access grant) answers 204
        // with no body, which response.json() would throw on.
        if (response.status === 204) return null as TResponse;
        return (await response.json()) as TResponse;
      },
      async postEmpty<TResponse>(path: string, options?: BackendApiPostOptions): Promise<TResponse> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            [CORRELATION_ID_HEADER]: correlationId,
          },
          body: "{}",
          signal: options?.signal,
        });
        if (!response.ok) throw await readError(response, correlationId);
        return (await response.json()) as TResponse;
      },
      async del<TResponse>(path: string): Promise<TResponse | null> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "DELETE",
          headers: { [CORRELATION_ID_HEADER]: correlationId },
        });
        if (!response.ok) throw await readError(response, correlationId);
        if (response.status === 204) return null;
        return (await response.json()) as TResponse;
      },
      async getBlob(path: string): Promise<Blob> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "GET",
          headers: { [CORRELATION_ID_HEADER]: correlationId },
        });
        if (!response.ok) throw await readError(response, correlationId);
        return await response.blob();
      },
      async putBinary(path: string, body: Blob, options?: BackendApiPostOptions): Promise<void> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "PUT",
          headers: {
            "Content-Type": "application/octet-stream",
            [CORRELATION_ID_HEADER]: correlationId,
          },
          body,
          signal: options?.signal,
        });
        if (!response.ok) throw await readError(response, correlationId);
      },
      async getResponse(
        path: string,
        options?: { headers?: Record<string, string>; signal?: AbortSignal },
      ): Promise<Response> {
        const correlationId = newCorrelationId();
        const response = await authFetch(buildUrl(path), {
          method: "GET",
          headers: { ...options?.headers, [CORRELATION_ID_HEADER]: correlationId },
          signal: options?.signal,
        });
        if (!response.ok) throw await readError(response, correlationId);
        return response;
      },
    }),
    [authFetch, buildUrl],
  );
}
