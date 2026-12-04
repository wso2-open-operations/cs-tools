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

/** What the backend last reported in `GET /users/me`; undefined until then,
 * or when the backend predates the field. */
let backendValue: boolean | undefined;
const listeners = new Set<() => void>();

/**
 * Records the backend's `gitInternalsEnabled` (from `GET /users/me`). Anything
 * but a boolean clears it, which leaves the config key in charge.
 *
 * `/users/me` settles before the app shell renders any page or the sidebar
 * (see `AuthGuard.tsx`), so every reader below sees the value on first render.
 */
export function setGitInternalsFromBackend(value: unknown): void {
  const next = typeof value === "boolean" ? value : undefined;
  if (next === backendValue) return;
  backendValue = next;
  for (const listener of listeners) listener();
}

/** Calls `listener` whenever the backend's value changes. For module-level
 * caches derived from the flag (`featureFlags.ts`). There is no unsubscribe:
 * the only subscriber lives for the whole page, so the set never grows. */
export function onGitInternalsChange(listener: () => void): void {
  listeners.add(listener);
}

/**
 * Whether the internal Git issue / product discussion feature is on for this
 * deployment.
 *
 * The backend decides: `GET /users/me` carries its `GIT_INTERNALS_ENABLED` as
 * `gitInternalsEnabled`, so turning the feature on is one backend setting.
 * Only when the backend does not send the field (an older backend) does the
 * runtime `window.config.CSM_GIT_INTERNALS_ENABLED` key decide: `true` (the
 * boolean, or the string `"true"` for platforms that inject config as
 * strings) turns it on, anything else is off. Off hides the Product
 * discussions dashboard page and the "Product discussion" option of the cases
 * list type filters.
 *
 * Read at call time (not module load). Exposed to the rest of the app through
 * `featureFlags.ts`.
 */
export function isGitInternalsEnabled(): boolean {
  if (backendValue !== undefined) return backendValue;
  const raw = window.config?.CSM_GIT_INTERNALS_ENABLED;
  return raw === true || (typeof raw === "string" && raw.trim().toLowerCase() === "true");
}
