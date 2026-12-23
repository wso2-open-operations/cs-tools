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

import { useEffect, useMemo, useState } from "react";
import {
  type RegexFlags,
  type RegexRequest,
  type RegexResponse,
  type RegexRun,
} from "@features/csm-tools/utils/regex";
import { fail, type ToolResult } from "@features/csm-tools/utils/result";
// Inlined into the bundle and started from a blob address, so the worker's
// script belongs to the page that runs it. A worker script fetched from the
// portal's own origin would be refused when the portal runs as a remote inside
// a host on another origin.
import RegexWorker from "../utils/regexWorker?worker&inline";

/** How long a match may run before it is stopped. */
export const REGEX_TIMEOUT_MS = 2000;

export type RegexOutcome =
  | { status: "idle" }
  | { status: "running" }
  | { status: "timeout" }
  | { status: "done"; result: ToolResult<RegexRun> };

interface Settled {
  request: object;
  outcome: { status: "timeout" } | { status: "done"; result: ToolResult<RegexRun> };
}

/**
 * Runs the pattern in a Web Worker, a script of this page that touches no network,
 * so a pattern that backtracks without end cannot freeze the page: after
 * {@link REGEX_TIMEOUT_MS} the worker is terminated and a timeout is reported.
 * A result is only kept for the request that is current; a worker for an
 * earlier input is terminated as soon as the input changes.
 */
export function useRegexRun(pattern: string, flags: RegexFlags, text: string): RegexOutcome {
  const request = useMemo(() => ({ pattern, flags, text }), [pattern, flags, text]);
  const [settled, setSettled] = useState<Settled | null>(null);

  useEffect(() => {
    if (!request.pattern) return undefined;
    if (typeof Worker === "undefined") {
      const result = fail<RegexRun>("Regex testing needs Web Worker support in this browser.");
      const t = window.setTimeout(() => setSettled({ request, outcome: { status: "done", result } }), 0);
      return () => window.clearTimeout(t);
    }
    const id = 1;
    // Known, accepted leak: the inline wrapper owns the blob address and
    // revokes it only from the worker's first statement or on an error event,
    // so a worker terminated before it starts keeps one small Blob until the
    // page unloads. The hook cannot reach that address, and owning it here would
    // mean rebuilding the worker source outside the bundler's inline loading
    // (the cross-origin-safe path above). The cost is bounded by the number of
    // workers cancelled in that startup window and never affects results.
    const worker = new RegexWorker();
    const finish = (outcome: Settled["outcome"]): void => {
      window.clearTimeout(timer);
      worker.terminate();
      setSettled({ request, outcome });
    };
    const timer = window.setTimeout(() => finish({ status: "timeout" }), REGEX_TIMEOUT_MS);
    worker.onmessage = (e: MessageEvent<RegexResponse>) => {
      if (e.data.id === id) finish({ status: "done", result: e.data.result });
    };
    worker.onerror = () => {
      finish({ status: "done", result: fail("The regex could not be run in this browser.") });
    };
    const message: RegexRequest = { id, pattern: request.pattern, flags: request.flags, text: request.text };
    worker.postMessage(message);
    return () => {
      window.clearTimeout(timer);
      worker.terminate();
    };
  }, [request]);

  if (!request.pattern) return { status: "idle" };
  if (settled && settled.request === request) return settled.outcome;
  return { status: "running" };
}
