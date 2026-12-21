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

import type { HostNavItem } from "@context/host/HostContext";
import { loadPortalConfig } from "./portalConfig";

/**
 * The portal's menu, for a host to list before the portal itself is opened
 * (see `exposes` in vite.config.ts). It loads this deployment's config, so
 * sections a deployment hides or marks as work in progress are left out, but
 * nothing about the user: sections that need a portal role are listed too. Once
 * the portal runs it hands the host the exact menu for the user (HostShell's
 * setNav), which replaces this one.
 *
 * @returns The top-level sections, with paths inside the portal.
 */
export default async function loadNav(): Promise<HostNavItem[]> {
  await loadPortalConfig();
  // Imported after the config is in place: the flags read it when evaluated.
  const { featureState, visibleNavSections } = await import("@config/featureFlags");
  return visibleNavSections()
    .filter((section) => featureState(section.id) !== "wip")
    .map((section) => ({ id: section.id, label: section.label, path: section.href, icon: section.icon }));
}
