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

/** Product name shown beside the logo in the header and the browser tab when unconfigured. */
export const DEFAULT_APP_NAME = "CSM Portal";

/** Header/tab-icon logo for the light colour scheme when unconfigured. */
export const DEFAULT_LOGO_LIGHT_MODE_URL = "/logo-dark.svg";

/** Header/tab-icon logo for the dark colour scheme when unconfigured. */
export const DEFAULT_LOGO_DARK_MODE_URL = "/logo-white.svg";

/** The trimmed value, or undefined when it is unset, blank, or not a string. */
function optionalString(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

/**
 * Puts the portal's own origin in front of a root path ("/logo-dark.svg").
 *
 * A root path is resolved against the page's address, and inside a host
 * application the page is the host's, so "/logo-dark.svg" would be asked of
 * the host's site and come back missing. `base` is the address of the code
 * that is running, which is always on the portal's own site. When that is not
 * an http(s) address (under tests it is a file path) the path is returned as
 * it is, which is what a page on the portal's own site needs anyway.
 *
 * @param path - A path starting with "/".
 * @param base - Where the running code was loaded from.
 * @returns The path on the portal's own site.
 */
export function onOwnSite(path: string, base: string = import.meta.url): string {
  if (!path.startsWith("/") || path.startsWith("//")) return path;
  const origin = new URL(base);
  if (origin.protocol !== "http:" && origin.protocol !== "https:") return path;
  return `${origin.origin}${path}`;
}

/**
 * Anchors a configured logo path to the portal's own site root, so it resolves
 * the same way on every route, and inside a host application as well as on its
 * own. A bare path ("logos/acme.svg") is first made a root path. A value with a
 * scheme ("https:", "data:", ...) is returned unchanged.
 */
function resolveLogoUrl(url: string | undefined): string | undefined {
  if (!url) return url;
  if (/^[a-z][a-z0-9+.-]*:/i.test(url)) return url;
  return onOwnSite(url.startsWith("/") ? url : `/${url.replace(/^\.\//, "")}`);
}

/**
 * Product name shown beside the logo in the header and in the browser tab,
 * from `window.config.CSM_PORTAL_APP_NAME`. Defaults to {@link DEFAULT_APP_NAME}
 * when unset. Read at call time so a test can set `window.config` per case.
 */
export function appName(): string {
  return optionalString(window.config?.CSM_PORTAL_APP_NAME) ?? DEFAULT_APP_NAME;
}

/** Company named in the sidebar footer's copyright line when unconfigured. */
export const DEFAULT_COMPANY_NAME = "Choreo Labs LLC";

/**
 * Company named in the sidebar footer's copyright line, from
 * `window.config.CSM_PORTAL_COMPANY_NAME`. Defaults to
 * {@link DEFAULT_COMPANY_NAME} when unset. Read at call time, like `appName`.
 */
export function companyName(): string {
  return optionalString(window.config?.CSM_PORTAL_COMPANY_NAME) ?? DEFAULT_COMPANY_NAME;
}

/**
 * Logo for the light colour scheme (also the light-mode tab icon), from
 * `window.config.CSM_PORTAL_LOGO_LIGHT_MODE_URL`. Defaults to
 * {@link DEFAULT_LOGO_LIGHT_MODE_URL} when unset. Read at call time.
 */
export function logoLightModeUrl(): string {
  return (
    resolveLogoUrl(optionalString(window.config?.CSM_PORTAL_LOGO_LIGHT_MODE_URL)) ??
    onOwnSite(DEFAULT_LOGO_LIGHT_MODE_URL)
  );
}

/**
 * Logo for the dark colour scheme (also the dark-mode tab icon), from
 * `window.config.CSM_PORTAL_LOGO_DARK_MODE_URL`. When that key is unset, falls
 * back to whatever the light-mode logo resolves to (so setting only the light
 * logo covers both colour schemes), and only then to
 * {@link DEFAULT_LOGO_DARK_MODE_URL}. Read at call time.
 */
export function logoDarkModeUrl(): string {
  return (
    resolveLogoUrl(optionalString(window.config?.CSM_PORTAL_LOGO_DARK_MODE_URL)) ??
    resolveLogoUrl(optionalString(window.config?.CSM_PORTAL_LOGO_LIGHT_MODE_URL)) ??
    onOwnSite(DEFAULT_LOGO_DARK_MODE_URL)
  );
}
