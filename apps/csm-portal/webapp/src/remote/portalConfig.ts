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

// This file is what a host application loads (see `exposes` in
// vite.config.ts). It is fetched from this portal's own deployment, so its URL
// tells us where that is without the address being built in.
const remoteBase = new URL(import.meta.env.BASE_URL, new URL(import.meta.url).origin);

let configLoaded: Promise<void> | undefined;

/**
 * Loads this portal's own /config.js into the host's page.
 *
 * The portal reads `window.config` while its modules are evaluated, and inside
 * a host that object is the host's. config.js assigns `window.config` outright,
 * so the host's object is put back on top of the portal's keys afterwards: the
 * host keeps everything it had and the portal's keys are added alongside.
 *
 * The file is brought in with `import()`, the same way the host brought in this
 * portal's code and from the same deployment, so the page gets no script
 * element of the portal's making. A plain `window.config = {...}` file runs
 * unchanged as a module.
 */
export function loadPortalConfig(): Promise<void> {
  configLoaded ??= (async () => {
    const hostConfig = window.config;
    const url = new URL("config.js", remoteBase).href;
    try {
      await import(/* @vite-ignore */ url);
      window.config = { ...window.config, ...hostConfig };
    } catch {
      window.config = hostConfig;
      throw new Error(`Could not load ${url}`);
    }
  })();
  return configLoaded;
}
