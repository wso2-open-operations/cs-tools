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

import { createContext, useContext, type ComponentType } from "react";

/** An icon the host can draw, from the same icon library both use. */
export type HostIcon = ComponentType<{ size?: number | string }>;

/** One top-level section of the portal's menu, for a host that draws the side menu. */
export interface HostNavItem {
  id: string;
  label: string;
  /** Path inside the portal, without the path the host mounts it under. */
  path: string;
  icon?: HostIcon;
  /** Set when only an admin's own feature-preview toggle shows this section. */
  preview?: boolean;
}

/** What a search result points at, so the host can pick an icon for it. */
export type HostSearchResultKind =
  | "case"
  | "incident"
  | "change_request"
  | "problem"
  | "conversation"
  | "pinned"
  | "recent"
  | "page";

/** One result of the portal's own search. */
export interface HostSearchResult {
  key: string;
  kind: HostSearchResultKind;
  label: string;
  sublabel?: string;
  /** Path inside the portal, without the path the host mounts it under. */
  path: string;
}

/** The portal's results for the text in the host's search box. */
export interface HostSearchResults {
  /** The text these results are for. */
  query: string;
  /** True while any of the searches is still running. */
  loading: boolean;
  results: HostSearchResult[];
}

/** An entry the portal adds to the host's account menu. */
export interface HostMenuItem {
  id: string;
  label: string;
  icon?: HostIcon;
  onSelect: () => void;
}

/** What the host shows on its own, read through `subscribe`/`getSnapshot`. */
export interface HostShellView {
  /** Room in the host's top bar for the portal's own buttons; null until drawn. */
  actionsSlot: HTMLElement | null;
  /** What is typed in the host's search box while it searches the portal; "" otherwise. */
  searchQuery: string;
  /**
   * The host's theme, as the name Oxygen UI exports it under ("AcrylicOrangeTheme"),
   * so both draw with one theme. Absent when the host does not say.
   */
  themeName?: string;
}

/**
 * Offered by a host that keeps its own top bar and side menu around the portal.
 * The portal then draws neither: it hands the host its menu, its search results,
 * its page title and its account-menu entries, and draws its own buttons into
 * the room the host keeps for them.
 */
export interface HostShell {
  subscribe: (listener: () => void) => () => void;
  /** The same object until something in it changes. */
  getSnapshot: () => HostShellView;
  setNav: (items: HostNavItem[] | null) => void;
  setSearchResults: (results: HostSearchResults | null) => void;
  setPageTitle: (title: string | null) => void;
  setAccountMenu: (items: HostMenuItem[] | null) => void;
  /** The portal moved to another page; the host's own router should follow. */
  locationChanged: () => void;
}

/** The application the portal is running inside, when it is loaded as a remote. */
export interface Host {
  /** Shown in the link back, e.g. "One WSO2". */
  name: string;
  /** Leaves the portal and returns to the host's own pages. */
  onExit: () => void;
  /** Opens or closes the host application launcher at the supplied button. */
  onToggleAppSwitcher?: (anchor: HTMLElement) => void;
  appSwitcherOpen?: boolean;
  /**
   * Tokens for the portal's backend, exchanged by the host from its own.
   * `idToken` is absent when the identity provider issued none.
   * `rejectedToken` is an access token the backend has just refused, so the
   * host must not answer with it again.
   */
  getTokens: (request: {
    clientId: string;
    scopes: readonly string[];
    rejectedToken?: string;
  }) => Promise<{ accessToken: string; idToken?: string }>;
  /** Present when the host draws the top bar and side menu itself. */
  shell?: HostShell;
}

export const HostContext = createContext<Host | null>(null);

/** The host application, or null when the portal runs on its own. */
export function useHost(): Host | null {
  return useContext(HostContext);
}
